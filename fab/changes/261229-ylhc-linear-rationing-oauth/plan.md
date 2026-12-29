# Plan: Linear API Call Rationing, Rate-Limit Resilience, and OAuth 2.0 PKCE Auth

**Change**: 261229-ylhc-linear-rationing-oauth
**Intake**: `intake.md`

## Requirements

### Linear Client & Host Cache: Rationing, Batched Probes, and Adaptive Cadence

#### R1: Batched aliased GraphQL revision probes
`(*linear.Client).GetProjectRevisions(ctx, projectIDs)` SHALL probe multiple Linear project IDs in a single HTTP GraphQL request using aliased `project`, `issues(first: 1, orderBy: updatedAt)`, and `comments(first: 1, orderBy: updatedAt)` fields with all IDs passed strictly as GraphQL variables (chunked at `maxRevisionBatchSize = 15`), returning `map[string]time.Time`. For 0 IDs it SHALL issue 0 HTTP requests; for 1 ID it SHALL delegate to `GetProjectRevision`.

- **GIVEN** 5 cached bound Linear projects with distinct UUIDs
- **WHEN** `GetProjectRevisions` is called with all 5 UUIDs against a mock Linear HTTP server
- **THEN** exactly 1 HTTP request is sent containing aliased fields `p0_project`..`p4_comments` and variables `$id0`..`$pid4`
- **AND** the returned map holds the max `updatedAt` across project, issues, and comments for each project ID

#### R2: Adaptive polling cadence tiers
`linear.PollTier` SHALL be a closed-set type (`active`, `hitl_quiescent`, `completed`) with `ParsePollTier`, `ClassifyPollTier(g *PlanGraph) PollTier`, and `PollIntervalFor(tier PollTier) time.Duration` returning `60s` (`PollIntervalActive`), `4m` (`PollIntervalHITLQuiescent`), and `20m` (`PollIntervalCompleted`).

- **GIVEN** three cached `PlanGraph`s: one with an `In Progress` AI issue, one in `HITLQuiescent`, and one with `PlanComplete == true` (or `Project.State == "completed"`)
- **WHEN** `ClassifyPollTier` and `PollIntervalFor` are called on each
- **THEN** they return `PollTierActive` (`60s`), `PollTierHITLQuiescent` (`4m`), and `PollTierCompleted` (`20m`) respectively

#### R3: Shared `HostCache` for `PlanTick`, `HostLoop`, and `planWatcher`
Inside `xk serve`, `runBoundWorkspacePlanTick`, `HostLoop`, and `planWatcher` MUST all share `apiServer.PlanCache()` (`*linear.HostCache`, with `defaultSchemaTTL = 45m` and singleflight schema deduplication). `HostCache.ProbeBatch` SHALL record shared per-project `lastProbedAt`, skip plans not yet due (unless forced by a wake), batch all due cached projects into one `GetProjectRevisions` call, and refetch `GetProjectGraph` only when a project's remote revision advanced past both `GraphRevision(cached)` and `probed[id]`. `HostLoop` SHALL invoke a single batched probe before dispatching per-workspace `PlanTick`s, and on periodic clock passes SHALL skip `PlanTick` for `HITLQuiescent` and `Completed` plans when no Linear change or local wake occurred.

- **GIVEN** 5 bound workspaces (2 active, 2 HITL-quiescent, 1 completed) served by `xk serve` with both `HostLoop` and SSE `planWatcher` running
- **WHEN** multiple 30s clock ticks and 10s watcher passes elapse with no Linear edits
- **THEN** `GetTeamSchema` is called at most once per team within 45m, `GetProjectGraph` is called zero additional times after warm-up, and `HostLoop` + `planWatcher` share one probe schedule issuing at most 1 batched HTTP revision probe per due cycle
- **AND** when a local wake (`plan-answer:*`, `plan-state:*`, `pr:*`, `agent-stop`) arrives for a HITL-quiescent plan, it bypasses the cadence wait and reconciles immediately

### Linear Resilience: Rate-Limit Governor & Stale-While-Error

#### R4: Rate-limit header parsing and `RateLimitGovernor`
Every `(*linear.Client).do` response MUST parse `X-RateLimit-Requests-Limit`, `X-RateLimit-Requests-Remaining`, `X-RateLimit-Requests-Reset` (both Unix milliseconds and Unix seconds), and `Retry-After` into an attached `*linear.RateLimitGovernor`. HTTP `429`, GraphQL `extensions.code == "RATELIMITED"`, or rate-limit messages MUST return `*linear.RateLimitError` wrapping `linear.ErrRateLimited` and pause background polling until `ResetAt` (fallback `now + 60s`). While `Remaining / Limit < 0.20` (and before `ResetAt`), `StretchFactor(now)` MUST return `2`.

- **GIVEN** a mock Linear HTTP server returning `X-RateLimit-Requests-Limit: 2500` and `X-RateLimit-Requests-Remaining: 400`
- **WHEN** a GraphQL call completes
- **THEN** `governor.IsLowBudget(now)` is `true` and `governor.StretchFactor(now)` returns `2`
- **AND** when the mock returns HTTP `429` (or GraphQL `extensions.code == "RATELIMITED"`) with `X-RateLimit-Requests-Reset`, the client returns `*linear.RateLimitError` matching `errors.Is(err, linear.ErrRateLimited)` and `governor.IsPaused(now)` is `true` until reset

#### R5: Stale-while-error fallback across `HostCache`, HTTP API, and UI
`HostCache` MUST retain the last good `PlanGraph` across TTL expiry and `InvalidateGraph`, and when a read (`GetGraph`, `RefreshGraph`, `FetchIfChanged`, `ProbeBatch`) encounters `ErrRateLimited` (or an active cooldown pause) it MUST return a clone marked `Stale: true`, `StaleReason`, and `RateLimitedUntil` with `err == nil` (likewise serving cached `ListProjects` and `GetTeamSchema` stale-while-error on rate limit). Mutating routes (`answer`, `reject`, `state`, `policy`, `bind`) MUST NOT serve stale data and MUST return HTTP `429` with `Retry-After` when rate-limited. `/api/plans` and `/api/plans/{id}` MUST propagate `stale`, `stale_reason`, and `rate_limited_until`, and the sidebar (`plans-section.tsx`) and `/plan/$id` (`plan-page.tsx`, `mobile-plan-view.tsx`) MUST display a quiet non-fatal stale indicator while preserving plan name, counts, Needs You pill, and DAG usability (never turning into a red `!`).

- **GIVEN** a plan graph previously loaded into `HostCache` whose TTL has expired
- **WHEN** the mock Linear server returns HTTP `429` with a reset header and `GET /api/plans` or `GET /api/plans/{id}` is requested
- **THEN** both routes return HTTP `200` with the last cached plan data, empty `error`, `stale: true`, non-empty `stale_reason`, and `rate_limited_until`
- **AND** the sidebar row renders the plan title/counts + non-fatal stale indicator instead of red `!`, and `/plan/$id` renders the full DAG with a non-fatal stale badge

### Linear Auth: OAuth 2.0 PKCE + Bearer Token Support

#### R6: Dual credential resolution, Bearer auth, and automatic token refresh
`internal/linear` SHALL support both Personal API keys (`Authorization: <key>`, `AuthKindAPIKey`) and OAuth 2.0 Bearer tokens (`Authorization: Bearer <token>`, `AuthKindBearer`) with precedence `LINEAR_API_KEY` env (`env`) > `$XDG_STATE_HOME/hexokit/linear-oauth.json` (`oauth`, mode `0600`) > `$XDG_STATE_HOME/hexokit/linear-key` (`file`, mode `0600`) > `none`. When an OAuth token is within 5 minutes of `expires_at` (or on HTTP `401 Unauthorized` with a `refresh_token`), `OAuthTokenSource` SHALL serialize refresh under an in-process mutex and `linear-oauth.json.lock` (`filelock.Exclusive`), re-read disk to avoid racing rotated tokens, POST `grant_type=refresh_token` to the token endpoint, atomically persist updated `0600` credentials, and send the refreshed Bearer token. All secrets (API keys, OAuth access/refresh tokens) MUST be redacted from error messages and never printed in CLI output.

- **GIVEN** a `0600` `linear-oauth.json` whose `expires_at` is 2 minutes in the future and a valid `refresh_token`
- **WHEN** `Client.Viewer(ctx)` runs against a mock OAuth token server and mock GraphQL server
- **THEN** the client refreshes the token first, atomically persists the rotated credentials mode `0600`, and sends `Authorization: Bearer <new_access_token>` to GraphQL
- **AND** if `LINEAR_API_KEY` is exported in the environment, it takes precedence and sends `Authorization: <api_key>` without Bearer prefix

#### R7: `xk plan auth login`, `status`, `clear`, `doctor`, and `linear.oauth_client_id` setting
HexoKit SHALL add `linear.oauth_client_id` to `internal/settings` (category `connectivity`, `live: true`, validated non-whitespace/non-control string ≤128 bytes) and `apphome.LinearOAuthPath()`. `xk plan auth login` SHALL resolve `client_id` from `--client-id` > `LINEAR_OAUTH_CLIENT_ID` > `linear.oauth_client_id`, generate RFC 7636 PKCE (`S256`) + CSRF `state`, bind a loopback-only callback server (`127.0.0.1:0` default, or `--port` / loopback-only `--redirect-uri`), open the browser via `exec.CommandContext` with explicit argv (unless `--no-browser`), verify `state`, exchange `code` + `code_verifier` at the token endpoint, and write `linear-oauth.json` mode `0600`. `xk plan auth status` and `xk doctor` MUST report OAuth auth status (source, auth kind, expiry, refresh availability — never tokens), and `xk plan auth clear` MUST remove both `linear-oauth.json` and `linear-key`.

- **GIVEN** `LINEAR_OAUTH_CLIENT_ID=test-client` (or `linear.oauth_client_id` in `config.yaml`) and a mock OAuth authorize/token server
- **WHEN** `xk plan auth login --no-browser --json` runs and the loopback callback receives a matching `state` and `code`
- **THEN** `linear-oauth.json` is written with mode `0600`, `xk plan auth status --json` reports `source: "oauth"`, `auth_kind: "bearer"`, and `has_refresh_token: true`, and `xk plan auth clear` removes both credential files

### Autopilot & Plan Machine: `integration-branch` Enqueue Fix

#### R8: `merge_mode: integration-branch` enqueues cleanly through Autopilot
`operator.MergeModes` and `settings.OperatorMergeModes` SHALL include `MergeModeIntegrationBranch = "integration-branch"`. `autopilot.ResolveMode`, `autopilot.defaultStackStrategyForMode`, and `operator.Attempt.EffectiveStackStrategy` SHALL accept `integration-branch` (mapping to `StackStrategyNone`, default `auto_merge: false` unless overridden by `Entry.AutoMerge`).

- **GIVEN** a Linear plan with `merge_mode: integration-branch`, `base_branch: feat/integration`, and an AI-ready `build` issue
- **WHEN** `planmachine.Tick` dispatches the issue through real `autopilot.Enqueue`
- **THEN** `Enqueue` succeeds with zero `invalid --mode` error and persists an `Attempt` with `merge_mode: integration-branch`, `stack_strategy: none`, and `base: feat/integration`

### Design Decisions

#### Single shared `HostCache` + `RateLimitGovernor` owned by `api.Server`
**Decision**: `HostCache` owns a `*RateLimitGovernor` and per-project `lastProbedAt` + `lastGood` state; `xk serve` injects that governor into every `linear.Client` and shares `apiServer.PlanCache()` across HTTP routes, `planWatcher`, `HostLoop`'s batched probe, and `runBoundWorkspacePlanTick`.
**Why**: Eliminates the 2× independent polling loop (`HostLoop` vs `planWatcher`) and per-tick uncached clients while preserving the requirement that key/token updates on disk take effect without restarting `xk serve`.
**Rejected**: Caching a single long-lived `*linear.Client` singleton (breaks hot credential rotation) or keeping separate probe timers in `HostLoop` and `planWatcher` (continues double-polling).
*Introduced by*: 261229-ylhc-linear-rationing-oauth

#### Support `integration-branch` directly in `operator.MergeModes`
**Decision**: Add `MergeModeIntegrationBranch = "integration-branch"` to `operator.MergeModes` and `settings.OperatorMergeModes` rather than silently rewriting it to `merge-auto` inside `planmachine.Tick`.
**Why**: Preserves faithful `Attempt.MergeMode` in `state.yaml`, `autopilot status`, and operator briefs, and lets standalone `xk operator autopilot queue --mode integration-branch --base <branch>` work symmetrically with Plan Machine.
**Rejected**: Rewriting `integration-branch` to `merge-auto` in `tick.go` (loses mode fidelity in `state.yaml` and leaves CLI `--mode integration-branch` broken).
*Introduced by*: 261229-ylhc-linear-rationing-oauth

## Tasks

### Phase 1: Setup & Core Primitives

- [x] T001 Add `apphome.LinearOAuthPath()` in `app/backend/internal/apphome/apphome.go` and `linear.oauth_client_id` + `integration-branch` in `app/backend/internal/settings/settings.go` (with unit tests in `app/backend/internal/settings/settings_test.go`) <!-- R7, R8 -->
- [x] T002 [P] Add `MergeModeIntegrationBranch = "integration-branch"` to `app/backend/internal/operator/schema.go` and update `app/backend/internal/autopilot/queue.go` (`defaultStackStrategyForMode`, tests in `app/backend/internal/autopilot/queue_test.go` and `app/backend/internal/planmachine/tick_test.go`) <!-- R8 -->

### Phase 2: Core `internal/linear` Implementation

- [x] T003 Implement `app/backend/internal/linear/ratelimit.go` (`RateLimitError`, `ErrRateLimited`, `RateLimitState`, `RateLimitGovernor`, header & GraphQL `RATELIMITED` parsing) and wire header/error observation + `WithRateLimitGovernor` into `app/backend/internal/linear/client.go` <!-- R4 -->
- [x] T004 [P] Implement `app/backend/internal/linear/cadence.go` (`PollTier`, `ParsePollTier`, `ClassifyPollTier`, `PollIntervalFor`) with table tests <!-- R2 -->
- [x] T005 Implement batched aliased `GetProjectRevisions` and `BatchRevisionFetcher` in `app/backend/internal/linear/client.go` + `app/backend/internal/linear/types.go` (`PlanGraph` stale metadata fields) <!-- R1, R5 -->
- [x] T006 Upgrade `app/backend/internal/linear/cache.go` (45m default schema TTL + singleflight schema dedupe, `HostCache`-owned `RateLimitGovernor`, `lastGood` stale-while-error fallback for `GetGraph`/`RefreshGraph`/`FetchIfChanged`/`ListProjects`/`GetTeamSchema`, `ProbeBatch` with shared `lastProbedAt` + adaptive cadence + rate-limit stretch/pause) and add `app/backend/internal/linear/cached_client.go` (`CachedClient` adapter for `planmachine.LinearClient`) <!-- R1, R2, R3, R5 -->
- [x] T007 Implement dual credential resolution (`AuthKind`, `AuthSourceOAuth`, `OAuthCredentials`, `OAuthTokenSource` with `filelock` + mutex auto-refresh and 401 retry) and PKCE loopback flow in `app/backend/internal/linear/auth.go` and `app/backend/internal/linear/oauth.go`, plus `Authorization` header + secret redaction in `app/backend/internal/linear/client.go` <!-- R6, R7 -->
- [x] T008 Write comprehensive fake/mock `httptest.NewServer` tests across `app/backend/internal/linear/` (`ratelimit_test.go`, `cadence_test.go`, `oauth_test.go`, plus extended `auth_test.go`, `client_test.go`, `cache_test.go`) <!-- R1, R2, R4, R5, R6, R7 -->

### Phase 3: Daemon, API, HostLoop, CLI, and Frontend Integration

- [x] T009 Wire `app/backend/api/plans.go`, `app/backend/api/plans_view.go`, and `app/backend/api/plans_watch.go`: expose `PlanCache()` + `PlanGovernor()`, implement `BatchRevisionFetcher` on `planFetcher`, unify `planWatcher` on `HostCache.ProbeBatch` + adaptive cadence, propagate `stale`/`stale_reason`/`rate_limited_until` onto `planRowSummary` and `planDetail`, map `ErrRateLimited` to HTTP `429` with `Retry-After` on writes, and update `app/backend/api/plans_fake_test.go` + `plans_events_test.go` + `plans_test.go` <!-- R1, R2, R3, R4, R5 -->
- [x] T010 Wire `app/backend/internal/operatorloop/host_loop.go`, `app/backend/cmd/xk/cron_operator_loop.go`, `app/backend/cmd/xk/serve.go`, and `app/backend/cmd/xk/plan_tick.go`: add batched pre-tick probe hook on `HostLoopDeps`, gate periodic `PlanTick` on adaptive cadence / Linear change / local wake, wire daemon `runBoundWorkspacePlanTick` through `apiServer.PlanCache()` + `linear.NewCachedClient` + shared `RateLimitGovernor`, and add tests in `host_loop_test.go` and `plan_tick_test.go` <!-- R1, R2, R3 -->
- [x] T011 Implement `xk plan auth login`, update `xk plan auth status` & `clear`, update `xk doctor` `linear` check, and update `docs/site/skill/plan.md` + `app/backend/cmd/xk/skill/plan.md` (via `scripts/sync-skill.sh`), with mock-HTTP CLI tests in `app/backend/cmd/xk/plan_test.go` <!-- R6, R7 -->
- [x] T012 Update frontend types & non-fatal stale/rate-limited UI in `app/frontend/src/api/client.ts`, `app/frontend/src/components/sidebar/plans-section.tsx`, `app/frontend/src/components/plan/plan-page.tsx`, and `app/frontend/src/components/plan/mobile-plan-view.tsx`, plus Vitest unit tests (`plans-section.test.tsx`, `plan-page.test.tsx`) and Playwright e2e coverage <!-- R5 -->

### Phase 4: Verification & Demo Evidence

- [x] T013 Add CLI demo command list `app/backend/tests/demo/linear-rationing-oauth.demo` (and web demo if needed for stale indicator) and run `just test-backend`, `just test-backend-race`, `just lint`, `just test-frontend`, and targeted Playwright tests via `just` recipes <!-- R1, R2, R3, R4, R5, R6, R7, R8 -->

## Execution Order

- T001 and T002 are independent Phase 1 foundations.
- T003, T004, T005 build the `internal/linear` primitives needed by T006 (`HostCache` + `CachedClient`).
- T007 (`auth.go` + `oauth.go`) builds on `client.go` after T003/T005.
- T008 verifies all `internal/linear` behavior before wiring into `api/`, `operatorloop/`, and `cmd/xk/` (T009–T011).
- T012 builds on T009's API response contract.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `GetProjectRevisions` batches N>1 project IDs into 1 aliased GraphQL HTTP request (chunked at 15) using GraphQL variables, returns 0 calls for 0 IDs, and matches `GetProjectRevision` for 1 ID (`TestClient_GetProjectRevisions_BatchesAliasedQueryAndChunks`)
- [x] A-002 R2: `PollTier` closed-set enum + `ParsePollTier` + `ClassifyPollTier` + `PollIntervalFor` classify Active (60s), HITL-quiescent (4m), and Completed/Canceled (20m) plans accurately (`TestParsePollTierAndIntervals`, `TestClassifyPollTier`)
- [x] A-003 R3: Inside `xk serve`, `runBoundWorkspacePlanTick`, `HostLoop`, and `planWatcher` share `apiServer.PlanCache()` (45m team schema TTL, batched revision probes, shared `lastProbedAt`), eliminating duplicate 30s uncached polling (`TestDaemonPlanTickSharesHostCacheAndBatchedProbes`, `TestPlanWatcherBatchesMultiPlanProbesAndSharesHostCacheSchedule`, `TestHostLoopPlanBatchProbeGatesQuiescentAndHonorsLocalWake`)
- [x] A-004 R4: `Client.do` parses `X-RateLimit-Requests-Limit`/`Remaining`/`Reset` and `Retry-After` into `RateLimitGovernor`, stretches background polling 2× when remaining < 20%, and pauses background polling until reset on HTTP 429 or GraphQL `RATELIMITED` (`TestRateLimitGovernor_HeadersLowBudgetStretchAndPause`, `TestClient_RateLimitHTTP429AndGraphQLRATELIMITED`)
- [x] A-005 R5: `HostCache` returns stale-while-error `PlanGraph` (`Stale: true`, `StaleReason`, `RateLimitedUntil`) on rate limits, API routes propagate stale fields on `GET /api/plans*` and return HTTP `429` + `Retry-After` on rate-limited writes, and sidebar + `/plan/$id` render a quiet non-fatal stale indicator instead of red `!` (`TestHostCache_ProbeBatchAdaptiveCadenceStretchAndStaleWhileError`, `TestPlanRoutes_StaleWhileErrorOnRateLimitAnd429OnWrites`, Vitest `plans-section.test.tsx`/`plan-page.test.tsx`, Playwright `plan-dag.spec.ts`)
- [x] A-006 R6: `internal/linear` resolves `LINEAR_API_KEY` > `linear-oauth.json` (`Bearer`) > `linear-key`, auto-refreshes expiring OAuth tokens under `filelock` + mutex (and retries once on HTTP 401), writes `linear-oauth.json` mode `0600`, and redacts all secrets from errors (`TestResolveCredential_PrecedenceEnvOAuthFile`, `TestOAuthTokenSource_AutoRefresh401RetryAndRedaction`)
- [x] A-007 R7: `xk plan auth login` completes PKCE `S256` loopback flow honoring `--client-id` > `LINEAR_OAUTH_CLIENT_ID` > `linear.oauth_client_id`, `xk plan auth status` & `xk doctor` surface OAuth metadata without secrets, and `xk plan auth clear` removes both `linear-oauth.json` and `linear-key` (`TestRunOAuthPKCELogin_MockFlowAndCSRFRejection`, `TestPlanAuthCLI_OAuthPKCELoginStatusVerifyAndClear`, `TestLinearOAuthClientID`)
- [x] A-008 R8: `merge_mode: integration-branch` with `base_branch` enqueues cleanly through real `autopilot.Enqueue` without `invalid --mode` (`TestEnqueue_IntegrationBranchModeWithBase`, `TestTick_IntegrationBranchDispatchesThroughRealAutopilotEnqueue`)

### Behavioral Correctness

- [x] A-009 R3: Five bound plans across Active/HITL/Completed tiers make zero redundant `GetProjectGraph` or `GetTeamSchema` calls while unchanged, and local wakes bypass adaptive cadence for immediate reconciliation
- [x] A-010 R5: Existing `GET /api/plans` and `GET /api/plans/{id}` responses remain backwards-compatible (`stale` omitted when false)

### Scenario Coverage

- [x] A-011 R1, R2, R3, R4, R5, R6, R7, R8: Every requirement's GIVEN/WHEN/THEN scenario is exercised by automated mock-HTTP tests (`just test-backend`, `just test-backend-race`, `just test-frontend`, Playwright `just test-e2e`) with zero live Linear API calls

### Edge Cases & Error Handling

- [x] A-012 R4, R5: Cold cache (no prior `lastGood`) on HTTP 429 returns an error cleanly (`429`) rather than panicking or serving nil
- [x] A-013 R7: `xk plan auth login` rejects missing client ID, non-loopback `--redirect-uri`, mismatched CSRF `state`, and OAuth error callbacks cleanly without writing credentials

### Code Quality

- [x] A-014 Pattern consistency: Closed-set enums (`PollTier`, `AuthKind`, `AuthSource`) carry constants and `Parse*` helpers; switches pass `exhaustive` (`just lint` — 0 issues)
- [x] A-015 No unnecessary duplication: Existing `apphome`, `fsatomic`, `filelock`, `settings` registry, and `plans_fake_test.go` helpers are reused; unused `HostCache.PeekGraph` and `Client.Governor` removed during parsimony pass
- [x] A-016 Test integrity & clean comments: No live Linear calls; comments explain constraints/invariants only (no change-ID narration)

### Security

- [x] A-017 R6, R7: Browser launch uses `exec.CommandContext` with explicit argv slices and `cmd.Run()` under 5s timeout (Constitution I); OAuth files are mode `0600` in state home (Constitution II); access tokens, refresh tokens, and API keys never appear in logs, stdout, or error text; loopback redirect URI enforces loopback hosts only

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)

## Deletion Candidates

None — this change extends existing `HostCache`, `planWatcher`, `HostLoop`, and `xk plan auth` without leaving redundant files or symbols behind (unused `PeekGraph` and `Client.Governor` helpers were removed during review).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use mock `httptest.NewServer` servers for all GraphQL and OAuth PKCE tests | Mandated by user prompt and Constitution Test Integrity | S:100 R:95 A:100 D:100 |
| 2 | Confident | Raise `defaultSchemaTTL` in `HostCache` from `5m` to `45m` with singleflight deduplication | Satisfies 30–60m requirement and eliminates concurrent schema fanout on cold daemon start | S:85 R:95 A:90 D:90 |
| 3 | Confident | Keep `BatchRevisionFetcher` as an optional interface over `GraphFetcher` so existing minimal test stubs compile unchanged while `*linear.Client` and `planFetcher` always batch | Clean backwards-compatible extension without churn in unrelated test mocks | S:80 R:95 A:95 D:90 |
| 4 | Confident | `xk plan auth clear` removes both `linear-oauth.json` and `linear-key` | Prevents stale hidden fallback credentials from surprising users after clearing auth | S:80 R:90 A:85 D:80 |

4 assumptions (1 certain, 3 confident, 0 tentative).
