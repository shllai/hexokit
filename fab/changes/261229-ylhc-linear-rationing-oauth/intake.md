# Intake: Linear API Call Rationing, Rate-Limit Resilience, and OAuth 2.0 PKCE Auth

**Change**: 261229-ylhc-linear-rationing-oauth
**Created**: 2026-12-29

## Origin

> /fab-proceed Implement Linear API call rationing, rate-limit resilience, and OAuth 2.0 PKCE auth support for HexoKit Plan Machine (PR targeting main; do NOT hit live Linear API — all tests must use fake/mock Linear HTTP servers).

One-shot invocation with a fully audited root-cause list and five explicit requirements covering shared `HostCache` + batched revision probes, adaptive polling cadence, rate-limit governor + stale-while-error fallback, Linear OAuth 2.0 PKCE + Bearer authentication, and the `integration-branch` Autopilot enqueue mismatch.

## Why

1. **Idle rate-limit exhaustion (~2,400+ req/hr with 5 bound plans against Linear's 2,500 req/hr limit)**:
   - `app/backend/cmd/xk/plan_tick.go` (`runBoundWorkspacePlanTick`) builds a brand-new uncached `*linear.Client` on every 30s `HostLoop.PlanTick`, completely bypassing `apiServer.planCache()` (`*linear.HostCache`) and making 3+ uncached GraphQL calls per bound workspace every 30s (`GetProject` + `fetchProjectIssuesPage` + `GetTeamSchema`).
   - `app/backend/api/plans_watch.go` (`planWatcher`) independently polls `GetProjectRevision` every 30s for every bound plan in parallel with `HostLoop`.
   - Completed and HITL-quiescent plans are polled at the exact same 30s cadence as active plans with running AI workers or open PRs.
2. **Brittle failure mode under rate limits**:
   - `app/backend/internal/linear/client.go` ignores `X-RateLimit-Requests-Remaining` and `X-RateLimit-Requests-Reset`, has no 429 / GraphQL `RATELIMITED` cooldown, and `HostCache` lacks stale-while-error fallback — causing transient rate limits to wipe out plan rows into red `!` errors in the sidebar and break `/plan/$id`.
3. **Enterprise Linear workspaces disabling Personal API Keys**:
   - `app/backend/internal/linear/auth.go` and `client.go` only support Personal API keys (`Authorization: <key>`), blocking enterprise workspaces that require OAuth 2.0 Bearer tokens (`Authorization: Bearer <token>`).
4. **Broken `merge_mode: integration-branch` dispatch**:
   - `linear/parse.go` and `xk plan tick --dry-run` accept `merge_mode: integration-branch`, but `planmachine.Tick` passes `effMode = "integration-branch"` to `autopilot.Enqueue` → `autopilot.ResolveMode`, which fails with `invalid --mode "integration-branch"` because `operator.MergeModes` omits `integration-branch`.

Fixing all five together cuts idle Linear traffic for 5 bound plans by >40× (from ~2,400+ req/hr to ≤60 req/hr active / ~15 req/hr HITL-quiescent / ~3 req/hr completed), degrades gracefully on 429 without breaking the UI, unlocks OAuth 2.0 PKCE for enterprise Linear workspaces, and makes `integration-branch` plans enqueue cleanly.

## What Changes

### 1. Shared `HostCache` for `PlanTick` + Batched Aliased Revision Probes

- **Expose shared cache & cached Plan Machine client**:
  - Expose `(*api.Server).PlanCache() *linear.HostCache` and `(*api.Server).PlanGovernor() *linear.RateLimitGovernor` (owned by `HostCache` and injected into every `linear.Client` built by `servePlanLinear` via `linear.WithRateLimitGovernor`).
  - Add a cached `planmachine.LinearClient` adapter (`linear.NewCachedClient(cache, writer)`) whose `GetProjectGraph` reads from `HostCache` (using revision-gated `FetchIfChanged` or fresh cached graph when already probed within the cycle) and whose `GetTeamSchema` reads from `HostCache.GetTeamSchema` (default schema TTL raised from `5m` to `45m`, with concurrent singleflight deduplication). Write methods (`GetIssue`, `UpdateIssueState`, `CreateComment`, `UpdateProjectStatus`) delegate to the underlying authenticated client.
  - Wire `cmd/xk/serve.go` + `cmd/xk/plan_tick.go` so `runBoundWorkspacePlanTick` inside `xk serve` uses the shared `HostCache` adapter instead of constructing an uncached `*linear.Client` per tick. Standalone `xk plan tick` CLI invocations continue using a direct client (no daemon required).
- **Batched aliased GraphQL revision probe (`GetProjectRevisions`)**:
  - Add `(*linear.Client).GetProjectRevisions(ctx context.Context, projectIDs []string) (map[string]time.Time, error)` and optional interface `linear.BatchRevisionFetcher`.
  - When `len(projectIDs) == 0`, return empty map with zero HTTP calls. When `len(projectIDs) == 1`, delegate to `GetProjectRevision` (preserving single-project query shape). When `len(projectIDs) > 1`, batch up to `maxRevisionBatchSize = 15` projects per HTTP request using aliased GraphQL fields (`p0_project`, `p0_issues`, `p0_comments`, `p1_project`, ...) with all IDs passed strictly as GraphQL variables (`$id0`, `$pid0`, ...).
  - Add `(*linear.HostCache).ProbeBatch(ctx context.Context, refs []string, opts ProbeBatchOptions) map[string]ProbeOutcome` that:
    - Dedupes `refs`, classifies each cached project's adaptive cadence tier, skips plans not yet due (unless forced by wake), skips background probes while the rate-limit governor is paused,
    - Batches all due cached projects (known UUIDs) into one `GetProjectRevisions` HTTP request,
    - Refreshes `GetGraph` only for projects whose remote revision moved past both `GraphRevision(cached)` and `probed[id]` (or that are uncached),
    - Records per-project `lastProbedAt` in `HostCache` so both `HostLoop` and `planWatcher` share one probe timestamp and never duplicate probes within an interval.
- **Unify `HostLoop` + `planWatcher` on `HostCache`**:
  - Add optional `PlanBatchProbe func(ctx context.Context, refs []string, forcedRefs map[string]bool) map[string]bool` (or `PlanPreTick`) on `operatorloop.HostLoopDeps` so `HostLoop.runDeterministicPhase` probes all due bound projects in ONE batched GraphQL call before running per-workspace `PlanTick`s.
  - Skip `PlanTick` on periodic clock passes (`reason == ""` or `"clock"`) for HITL-quiescent and Completed/Canceled plans unless the batched probe observed a Linear change or a local wake arrived; Active plans continue reconciling local PRs/panes using the cached `PlanGraph` and cached `TeamSchema` with zero extra Linear calls when unchanged.
  - Update `app/backend/api/plans_watch.go` (`planWatcher`) to probe all due bound plans through the shared `HostCache.ProbeBatch` (respecting shared `lastProbedAt`, adaptive cadence, and rate-limit pause) so SSE clients never trigger a second independent 30s polling loop.

### 2. Adaptive Polling Cadence

- Define closed-set `linear.PollTier` (`active`, `hitl_quiescent`, `completed`) with `ParsePollTier`, `ClassifyPollTier(g *PlanGraph) PollTier`, and `PollIntervalFor(tier PollTier) time.Duration`:
  - `PollTierActive` (active AI workers `Running`, `InReview`, or `AIFrontier` non-empty; or uncached `g == nil`): `60s` (`PollIntervalActive`, plus immediate local wakes on agent-stop / PR / UI / CLI mutations).
  - `PollTierHITLQuiescent` (`HITLQuiescent` or zero active AI / In Review / AI Ready with non-terminal issues remaining): `4m` (`PollIntervalHITLQuiescent`).
  - `PollTierCompleted` (terminal project state `completed`/`canceled`/`cancelled`, or `PlanComplete`, or all non-container issues terminal): `20m` (`PollIntervalCompleted`; skipped on background ticks until explicit refresh, wake, or 20m backstop probe).
- Local wakes (`plan-answer:*`, `plan-reject:*`, `plan-state:*`, `plan-policy:*`, `plan-result:*`, `plan-bind`, `manual`, `kick`, `agent-stop`, `pr:*`) bypass the cadence wait.

### 3. Rate-Limit Governor & Stale-While-Error Fallback

- **Typed rate-limit error & response header tracking (`app/backend/internal/linear/ratelimit.go`)**:
  - Parse `X-RateLimit-Requests-Limit`, `X-RateLimit-Requests-Remaining`, `X-RateLimit-Requests-Reset` (handling both Unix milliseconds `>= 1e11` and Unix seconds `< 1e11`), and `Retry-After` (delta seconds or HTTP date) on every HTTP response in `(*Client).do`.
  - Detect rate-limiting on HTTP `429`, GraphQL error with `extensions.code == "RATELIMITED"` (parsing `extensions` on `gqlError`), or error message containing `"rate limit"` (case-insensitive). Return `*linear.RateLimitError` wrapping sentinel `linear.ErrRateLimited` with `ResetAt` and `Message`.
  - Thread-safe `linear.RateLimitGovernor` tracks `Limit`, `Remaining`, `ResetAt`, `PausedUntil`, and `UpdatedAt`:
    - When `Remaining / Limit < 0.20` (and before `ResetAt`), `StretchFactor(now)` returns `2` (stretching background polling intervals 2×).
    - On 429 / `RATELIMITED` (or `Remaining == 0`), `PausedUntil` pauses background polling until `ResetAt` (fallback `now + 60s` when no reset header is present).
- **Stale-while-error in `HostCache` + HTTP API + UI**:
  - Retain `lastGood` cached `PlanGraph` entries even across TTL expiry and `InvalidateGraph` so a subsequent rate-limited fetch never blanks out cached data.
  - When `GetGraph`, `RefreshGraph`, `FetchIfChanged`, or `ProbeBatch` encounters `ErrRateLimited` (or the governor is paused during a read) and a cached graph exists, return a clone marked `Stale: true`, `StaleReason: ...`, `RateLimitedUntil: &resetAt` with `err == nil`.
  - Similarly serve cached `ListProjects` and `GetTeamSchema` stale-while-error on `ErrRateLimited` when a prior snapshot exists.
  - Writes (`answer`, `reject`, `state`, `policy`, `bind`) never serve stale data; `planErrorStatus` maps `ErrRateLimited` to HTTP `429 Too Many Requests` (setting `Retry-After` header when `ResetAt` is known).
  - Propagate `stale`, `stale_reason`, and `rate_limited_until` onto `api.planRowSummary` (`GET /api/plans`), `api.planDetail` (`GET /api/plans/{id}`), and frontend `PlanRow` / `PlanDetail` (`app/frontend/src/api/client.ts`).
  - Surface a quiet, non-fatal amber stale/rate-limited indicator in `app/frontend/src/components/sidebar/plans-section.tsx` (row badge + flyout note, keeping plan name, counts, and Needs You pill intact instead of red `!`) and `app/frontend/src/components/plan/plan-page.tsx` + `mobile-plan-view.tsx` (compact amber `Cached · rate-limited` chip in the header/frontier strip).

### 4. Linear OAuth 2.0 PKCE + Bearer Auth

- **Dual auth support in `internal/linear`**:
  - Add closed-set `linear.AuthKind` (`api_key`, `bearer` + `ParseAuthKind`), extend `linear.AuthSource` with `AuthSourceOAuth = "oauth"` (`ParseAuthSource`), and add `apphome.LinearOAuthPath()` (`$XDG_STATE_HOME/hexokit/linear-oauth.json`).
  - Define `OAuthCredentials` (`access_token`, `refresh_token`, `token_type`, `scope`, `client_id`, `expires_at`), atomic mode `0600` read/write/clear (`WriteOAuthCredentials`, `ReadOAuthCredentials`, `ClearOAuthCredentials`).
  - Resolution precedence (`ResolveCredential` / `CheckAuth`):
    1. `LINEAR_API_KEY` env var → `AuthSourceEnv`, `AuthKindAPIKey` (`Authorization: <key>`)
    2. `$XDG_STATE_HOME/hexokit/linear-oauth.json` → `AuthSourceOAuth`, `AuthKindBearer` (`Authorization: Bearer <token>`)
    3. `$XDG_STATE_HOME/hexokit/linear-key` → `AuthSourceFile`, `AuthKindAPIKey` (`Authorization: <key>`)
    4. Else `AuthSourceNone` / `ErrNoAPIKey`.
  - Support automatic OAuth token refresh before expiry (`oauthRefreshMargin = 5m`) and single-retry refresh on HTTP `401 Unauthorized` via an `OAuthTokenSource` serialized with an in-process mutex + `filelock.Exclusive` (`linear-oauth.json.lock`), re-reading disk under lock so concurrent daemon/CLI refreshes never lose rotated refresh tokens.
  - Ensure `Client.redact` strips both API keys and active OAuth access/refresh tokens from all error text.
- **PKCE loopback OAuth flow (`app/backend/internal/linear/oauth.go`)**:
  - Configurable client ID precedence: `--client-id` flag > `LINEAR_OAUTH_CLIENT_ID` env var (`linear.EnvOAuthClientID`) > `linear.oauth_client_id` setting (`internal/settings` registry entry, `category: "connectivity"`, `live: true`, validated non-whitespace/non-control string ≤128 bytes).
  - Generate RFC 7636 PKCE `code_verifier` (32 random bytes, base64url no-pad) + `code_challenge` (`S256`) + 16-byte random CSRF `state`.
  - Bind loopback listener (`127.0.0.1:0` by default, or `--port` / loopback-only `--redirect-uri` for org apps with fixed callback URIs), serve `/callback`, verify `state`, exchange `code` + `code_verifier` at `https://api.linear.app/oauth/token` (overridable in tests), and persist `linear-oauth.json` mode `0600`.
- **CLI & Doctor updates (`app/backend/cmd/xk/plan.go`, `doctor.go`, `docs/site/skill/plan.md`)**:
  - Add `xk plan auth login [--client-id <id>] [--port <n>] [--redirect-uri <url>] [--no-browser] [--timeout <dur>] [--json]`.
  - Update `xk plan auth status [--verify] [--json]` to report `source`, `auth_kind`, `oauth_path`, `expires_at`, `has_refresh_token`, `expired` without ever printing secrets.
  - Update `xk plan auth clear [--json]` to clear both `linear-oauth.json` and `linear-key`.
  - Update `xk doctor` `linear` check to recognize OAuth credentials cleanly.
  - Update `docs/site/skill/plan.md` and sync `app/backend/cmd/xk/skill/plan.md` via `scripts/sync-skill.sh`.

### 5. Fix `integration-branch` Enqueue Mismatch

- Add `MergeModeIntegrationBranch = "integration-branch"` to `operator.MergeModes` (`app/backend/internal/operator/schema.go`) and `settings.OperatorMergeModes` (`app/backend/internal/settings/settings.go`).
- Update `operator.Attempt.EffectiveStackStrategy()` and `autopilot.defaultStackStrategyForMode` so `integration-branch` maps to `StackStrategyNone` (and `defaultAutoMergeForMode` returns `false`, while `planmachine.Tick` continues passing explicit `AutoMerge: &autoMerge` and `Base: policy.BaseBranch`).
- Add regression tests in `internal/autopilot/queue_test.go` and `internal/planmachine/tick_test.go` (wired to real `autopilot.Enqueue`) proving `merge_mode: integration-branch` with `base_branch` enqueues and stamps `Attempt` cleanly without `invalid --mode`.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document shared `HostCache` wiring for `PlanTick`, batched aliased revision probes (`GetProjectRevisions` / `ProbeBatch`), unified `HostLoop` + `planWatcher` polling, adaptive cadence (`PollTier`), `RateLimitGovernor` + stale-while-error (`stale`/`stale_reason`/`rate_limited_until`), and OAuth 2.0 PKCE + Bearer auth (`xk plan auth login`, `linear-oauth.json`).
- `hexokit/operator-loop`: (modify) Document `HostLoopDeps.PlanBatchProbe` and adaptive cadence gating of background `PlanTick` passes.
- `hexokit/operator-autopilot`: (modify) Document `integration-branch` in `operator.MergeModes` and `ResolveMode` / `defaultStackStrategyForMode`.
- `hexokit/configuration`: (modify) Document `linear.oauth_client_id` in the settings registry, `LINEAR_OAUTH_CLIENT_ID`, `apphome.LinearOAuthPath()`, and `integration-branch` in `operator.merge_mode` options.

## Impact

- **Backend (`app/backend/`)**:
  - `internal/apphome/apphome.go` (`LinearOAuthPath`)
  - `internal/settings/settings.go` (`linear.oauth_client_id`, `OperatorMergeModes`)
  - `internal/linear/` (`auth.go`, `oauth.go` [new], `ratelimit.go` [new], `cadence.go` [new], `client.go`, `cache.go`, `cached_client.go` [new], `types.go` + thorough mock-HTTP tests)
  - `internal/operator/schema.go` (`MergeModeIntegrationBranch`)
  - `internal/autopilot/queue.go` (`defaultStackStrategyForMode`, tests)
  - `internal/operatorloop/host_loop.go` (`PlanBatchProbe` / adaptive gating, tests)
  - `internal/planmachine/tick_test.go` (`integration-branch` real-Enqueue regression test)
  - `api/plans.go`, `api/plans_view.go`, `api/plans_watch.go` (shared governor, batched probe, stale fields, 429 status mapping, tests)
  - `cmd/xk/plan.go`, `cmd/xk/plan_tick.go`, `cmd/xk/serve.go`, `cmd/xk/cron_operator_loop.go`, `cmd/xk/doctor.go`, `cmd/xk/skill/plan.md` (+ `docs/site/skill/plan.md`)
- **Frontend (`app/frontend/`)**:
  - `src/api/client.ts` (`stale`, `stale_reason`, `rate_limited_until` on `PlanRow` and `PlanDetail`)
  - `src/components/sidebar/plans-section.tsx` (non-fatal stale indicator + flyout note + unit tests)
  - `src/components/plan/plan-page.tsx`, `src/components/plan/mobile-plan-view.tsx` (non-fatal stale badge + unit tests)
  - Playwright e2e + demo coverage for stale/rate-limited UI + CLI demo transcript (`app/backend/tests/demo/linear-rationing-oauth.demo`)

## Open Questions

None — all requirements, root causes, and constraints are explicitly specified.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | All tests use fake/mock `httptest.NewServer` Linear endpoints and never contact live Linear API | Explicitly mandated by user prompt and Constitution Test Integrity | S:100 R:95 A:100 D:100 |
| 2 | Certain | Store OAuth credentials in `$XDG_STATE_HOME/hexokit/linear-oauth.json` mode `0600` (never under `~/.config`) | Matches Constitution II (secrets live in state home, not dotfiles-managed config home) and mirrors `linear-key` | S:95 R:90 A:95 D:95 |
| 3 | Certain | Use `exec.CommandContext` with explicit argv slices for browser opening during `xk plan auth login` | Constitution I (Security First — never shell strings) | S:90 R:95 A:100 D:100 |
| 4 | Confident | Credential precedence is `LINEAR_API_KEY` env > `linear-oauth.json` OAuth Bearer > `linear-key` file | Preserves Constitution IV env-override rule while letting `xk plan auth login` take effect immediately over a legacy fallback key file | S:80 R:85 A:85 D:80 |
| 5 | Confident | Adaptive polling defaults are 60s (Active), 4m (HITL-quiescent), 20m (Completed/Canceled), with 2× stretch when rate-limit remaining < 20% and pause until reset on 429/`RATELIMITED` | Directly centered inside user's requested ranges (45–60s, 3–5m, 15–30m) and keeps 5-plan idle traffic ≤60 req/hr | S:90 R:90 A:90 D:85 |
| 6 | Confident | Support `integration-branch` directly in `operator.MergeModes` (mapping to `StackStrategyNone`, default `auto_merge: false`, overridden by explicit `Entry.AutoMerge`) | Preserves accurate `Attempt.MergeMode` in `state.yaml`/status/briefs and fixes `autopilot.ResolveMode` cleanly for both Plan Machine and CLI callers | S:85 R:85 A:90 D:85 |
| 7 | Confident | Default `HostCache` team schema TTL to 45m (within 30–60m requirement) and batch up to 15 projects per aliased revision probe query | Centered in 30–60m requirement; 15 projects × 3 `first: 1` fields stays far under Linear's 10,000 complexity limit | S:85 R:95 A:90 D:90 |
| 8 | Confident | Loopback OAuth server defaults to `127.0.0.1:0` (RFC 8252 ephemeral port) with optional `--port` and loopback-validated `--redirect-uri` for org apps requiring a fixed callback URL | Covers both dynamic RFC 8252 loopback and enterprise Linear OAuth apps that require an exact registered redirect URI | S:75 R:90 A:85 D:80 |

8 assumptions (3 certain, 5 confident, 0 tentative, 0 unresolved).
