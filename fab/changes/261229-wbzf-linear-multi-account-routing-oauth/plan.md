# Plan: Multi-account Linear store, automatic org routing & daemon OAuth/key routes

**Change**: 261229-wbzf-linear-multi-account-routing-oauth
**Intake**: `intake.md`

## Requirements

### Multi-Account Storage (`internal/apphome`, `internal/linear`)

#### R1: Multi-Account Credential Store (`linear-accounts.json`)
HexoKit SHALL store connected Linear accounts in `$XDG_STATE_HOME/<ActiveName()>/linear-accounts.json` (resolved through `apphome.LinearAccountsPath()` and exported via `linear.DefaultAccountsPath()`), written atomically with `fsatomic.WriteFile` at mode `0600` (parent dir `0700`) and guarded by cross-process `filelock.Exclusive` (`linear-accounts.json.lock`) on every read-modify-write and OAuth token refresh (Constitution §II). Each account MUST be keyed by its normalized lowercase Linear organization `urlKey` (`org_slug`, validated against `^[a-z0-9][a-z0-9-]{0,62}$`) and record `org_id`, `org_slug`, `org_name`, `viewer_email` (plus optional `viewer_id`/`viewer_name`), closed-set `auth_kind` (`AccountAuthKind`: `"oauth"` | `"api_key"`, parsed by `ParseAccountAuthKind`), credentials (`api_key` or `*OAuthCredentials`), and `added_at`/`updated_at` timestamps. `Client.Viewer(ctx)` SHALL query `viewer { id name email organization { id urlKey name } }` and populate `Viewer.Organization`.

- **GIVEN** two Linear organizations `shllai` (OAuth) and `acme` (Personal API key) are connected
- **WHEN** `UpsertAccount` writes both entries to `linear-accounts.json`
- **THEN** the file is mode `0600` on disk, retains both entries keyed by `shllai` and `acme`, and concurrent OAuth refreshes for `shllai` re-read disk under `filelock.Exclusive` without losing rotated refresh tokens or clobbering `acme`

#### R2: Legacy Single-Account Backward Compatibility
HexoKit SHALL remain fully backward-compatible with `LINEAR_API_KEY` env var, legacy `$XDG_STATE_HOME/<ActiveName()>/linear-oauth.json`, and legacy `$XDG_STATE_HOME/<ActiveName()>/linear-key`. Existing helpers (`ResolveKey`, `ResolveCredential`, `CheckAuth`, `CheckAuthAll`) MUST preserve their existing behavior and precedence (`LINEAR_API_KEY` > `linear-oauth.json` > `linear-key`, falling back cleanly to `linear-accounts.json` when legacy files and env are absent). In multi-account listings and status views, an active `LINEAR_API_KEY` env var SHALL surface as a non-removable env override (`env_override: true`, `source: "env"`, `removable: false`), and legacy `linear-oauth.json` / `linear-key` files SHALL remain readable when `linear-accounts.json` has no entry superseding them.

- **GIVEN** a host with only `LINEAR_API_KEY` set (or only legacy `linear-key` / `linear-oauth.json` on disk) and no `linear-accounts.json`
- **WHEN** `GET /api/plans`, `GET /api/linear/auth/status`, or `xk plan list` runs
- **THEN** authentication succeeds transparently using the legacy credential and `GET /api/linear/auth/status` reports `configured: true` without ever echoing the secret

### Per-Account Caching, Rate-Limit Isolation & Routing (`internal/linear`, `internal/validate`, `internal/gridstore`, `api/`, `cmd/xk/`)

#### R3: Per-Account `HostCache` and `RateLimitGovernor` Isolation
HexoKit SHALL partition `HostCache` and `RateLimitGovernor` per connected account via a multi-account coordinator (`linear.AccountRouter` / `linear.MultiHostCache`) so each Linear org owns an independent in-memory cache and rate-limit governor. A `429 Too Many Requests`, GraphQL `RATELIMITED`, or low-budget stretch on one account MUST pause or stretch only that account's partition and SHALL NOT throttle, pause, or degrade reads or probes for any other connected account. Disconnecting an account via `DropAccount(orgSlug)` MUST drop its cache partition, governor, and routing index entries.

- **GIVEN** two connected accounts `shllai` and `acme` sharing one daemon
- **WHEN** `acme` returns HTTP `429` (`RATELIMITED`) and enters cooldown
- **THEN** `acme`'s governor reports paused (serving stale-while-error where cached), while `shllai`'s `HostCache` and `RateLimitGovernor` remain unpaused and serve fresh Linear queries immediately

#### R4: Project URL Parsing & Qualified Workspace Bindings (`org_slug:project_slug`)
`internal/linear` SHALL provide `ParseProjectRef(raw string) ProjectRef` (`{OrgSlug, SlugID}`) and `FormatBindingRef(orgSlug, slugID string) string`:
- Linear project URL `https://linear.app/<orgSlug>/project/...-<slug>` extracts both `OrgSlug` (normalized lowercase) and `SlugID`.
- Qualified binding `<org_slug>:<slug_id>` extracts both `OrgSlug` and `SlugID`.
- Bare `<slug_id>` or UUID extracts `SlugID` with empty `OrgSlug`.
`ExtractProjectSlug(raw string) string` SHALL remain backward-compatible and strip any `<org_slug>:` prefix or URL path to return the bare `SlugID`.
`internal/validate`, `gridstore.SetPlanProject`, `tmux.SetPlanProject` callers, and HTTP plan routes SHALL accept both bare `<slug_id>` and qualified `<org_slug>:<slug_id>` refs, validating `org_slug` against `^[a-z0-9][a-z0-9-]{0,62}$` and `slug_id` against `^[a-zA-Z0-9-]{1,64}$`. When binding a workspace (`xk plan bind` / `POST /api/plans/{id}/bind`), HexoKit SHALL persist `org_slug:project_slug` whenever the org is known while remaining 100% backward-compatible with legacy bare `<slug>` bindings on read, join, watch, and tick.

- **GIVEN** a workspace bound via `https://linear.app/acme/project/roadmap-a1b2c3d4e5f6` and another workspace with a legacy bare binding `573761b6c268`
- **WHEN** both bindings are saved and read back across tmux or Grid SQLite `state.db`
- **THEN** the new binding persists as `acme:a1b2c3d4e5f6`, routes directly to `acme` without probing other accounts, and the legacy bare binding `573761b6c268` continues to validate and resolve cleanly

#### R5: Fan-Out Project Listing & Automatic Org Routing Ladder
`MultiHostCache.ListProjectsAll(ctx)` (backing `GET /api/plans?include_unbound=1` and `xk plan list`) SHALL concurrently fan out cached `ListProjects` calls across all connected accounts, attach `org_slug` and `org_name` to every `ProjectSummary` (and `planRow` / `planProjectView` on `/api/plans` and `/api/plans/{id}`), degrade gracefully per-account if one account fails while others succeed, and update an in-memory thread-safe routing index mapping `slugId` / `projectID` → `org_slug` and `teamKey` → sorted unique `[]org_slug`.
For bare `<slugId>` or `<TEAM-123>` lookups without an explicit account or URL org:
1. Prefer an explicit `--account <org>` / `?account=<org>` when supplied (failing if unknown).
2. Prefer `<orgSlug>` extracted from a Linear project URL or a bound workspace's qualified `org_slug:project_slug`.
3. Consult the in-memory `slugId → org_slug` or `teamKey → []org_slug` index.
4. On cold-start index miss, run a bounded parallel probe across connected accounts **once**, populate the index, and route automatically when exactly one account matches.
5. When two or more connected accounts collide on the same `teamKey` (e.g., `ENG` in both `shllai` and `acme`), MUST fail closed with a typed `ErrAmbiguousAccount` naming the colliding orgs and instructing the caller to pass `--account <org>`.

- **GIVEN** two connected accounts `shllai` (team `SHL`, team `ENG`) and `acme` (team `ACM`, team `ENG`) on a cold daemon
- **WHEN** a caller resolves `ACM-42` or bare project slug `a1b2c3d4e5f6` (owned by `acme`) without `--account`
- **THEN** a single parallel cold-start probe populates the index and routes directly to `acme`, and subsequent calls hit the index with zero extra probe requests
- **AND** when a caller resolves `ENG-7` without `--account`, it returns `ErrAmbiguousAccount` listing `acme, shllai` and requiring `--account <org>`

#### R6: Daemon Background Polling & Tick Partitioning
`api/plans_watch.go` (`planWatcher.probePlans`) and `cmd/xk/plan_tick.go` (`batchProbeBoundPlans`, `daemonAwarePlanLinearClient`) SHALL resolve each bound plan's account and batch `ProbeBatch` per account partition on that account's `*HostCache`, so each org batches its own aliased GraphQL revision probes under its own `RateLimitGovernor`.

- **GIVEN** two bound workspaces whose plans belong to `shllai` and `acme` respectively
- **WHEN** `planWatcher` or `HostLoop` runs a batch probe pass
- **THEN** `shllai` plans probe through `shllai`'s `HostCache`/`RateLimitGovernor` and `acme` plans probe through `acme`'s `HostCache`/`RateLimitGovernor`

### Daemon HTTP Auth Routes (`api/linear_auth.go`, `api/router.go`)

#### R7: Write-Only Secret Status, API Key Setup, and Account Removal Routes
The daemon SHALL expose uniform `GET`/`POST` routes (Constitution §IX) that NEVER return raw API keys, OAuth access tokens, refresh tokens, or PKCE verifiers in any response body, error message, or log line:
- `GET /api/linear/auth/status`: returns `configured`, `env_override`, `oauth_client_id_configured`, and `accounts[]` containing `org_id`, `org_slug`, `org_name`, `viewer_email`, `viewer_name`, `auth_kind` (`"oauth"` | `"api_key"`), `source` (`"accounts"` | `"env"` | `"legacy_oauth"` | `"legacy_key"`), `removable`, optional OAuth `expires_at`/`has_refresh_token`/`expired`, and live per-account `rate_limit` (`RateLimitState`).
- `POST /api/linear/auth/key`: accepts `{"api_key": "<key>"}` (64 KiB body cap), validates key syntax, verifies it against Linear `viewer { id name email organization { id urlKey name } }`, saves `0600` in `linear-accounts.json` under discovered `org_slug`, invalidates that account's cache partition, notifies `plans` SSE subscribers, and returns `200 OK` with the saved account metadata (zero secret echoed; `400` on invalid syntax, `401` on Linear auth rejection, `502` on upstream failure).
- `POST /api/linear/auth/remove`: accepts `{"org_slug": "<slug>"}`, removes the account from `linear-accounts.json` under lock, drops its `HostCache`/`RateLimitGovernor` partition and index entries, notifies `plans` SSE subscribers, and returns `200 OK` with updated status (`404` if not found, `409` if targeting the read-only `LINEAR_API_KEY` env override).

- **GIVEN** a running daemon with mock Linear GraphQL server
- **WHEN** a client sends `POST /api/linear/auth/key` with a valid Personal API key, then `GET /api/linear/auth/status`, then `POST /api/linear/auth/remove`
- **THEN** the account is saved `0600` under its discovered `org_slug`, `status` returns org metadata + live rate-limit state with zero raw secrets anywhere in responses, and `remove` deletes the account and drops its cache partition

#### R8: Daemon OAuth 2.0 PKCE Start, Callback, and Manual Completion Routes
The daemon SHALL expose three OAuth 2.0 PKCE (`S256`) routes (Constitution §IX uniform `GET`/`POST`, write-only secrets):
- `POST /api/linear/auth/oauth/start`: resolves `client_id` as request body `client_id` > `LINEAR_OAUTH_CLIENT_ID` > `settings.Load().LinearOAuthClientID` (`400` if absent), generates RFC 7636 PKCE (`verifier`, `S256` `challenge`) and CSRF `state`, records a bounded, TTL-expiring (10 min), single-use pending flow in memory, derives callback `redirect_uri` as explicit validated body `redirect_uri` else `<origin>/api/linear/auth/oauth/callback` from the incoming request (`X-Forwarded-Proto`/TLS + `r.Host`, working for both `https://<host>.ts.net` and localhost), and returns `{"authorize_url", "state", "redirect_uri", "expires_at"}` (never returning `code_verifier`).
- `GET /api/linear/auth/oauth/callback`: atomically consumes single-use `state` (`400` on missing/unknown/expired state), exchanges `code` + `code_verifier` + `redirect_uri` + `client_id` at Linear's OAuth token endpoint, queries `Viewer` for org metadata, persists `0600` in `linear-accounts.json` under `org_slug`, invalidates caches, notifies `plans` SSE subscribers, and responds with `302 Found` to `/?settings=connections` (or clean self-closing popup HTML posting non-secret status to `window.opener` when `popup: true` was requested on start; safe error redirect/HTML on OAuth error).
- `POST /api/linear/auth/oauth/complete`: accepts `{"state", "code"}` or `{"callback_url"}` for restricted redirect-URI orgs, executes the identical state verification, PKCE token exchange, `Viewer` org discovery, `0600` persistence, cache invalidation, and SSE notification, returning `200 OK` with the connected account metadata (zero secrets).

- **GIVEN** a daemon behind a remote Tailscale HTTPS origin `https://box.ts.net` (or localhost)
- **WHEN** a client calls `POST /api/linear/auth/oauth/start` (with `Host: box.ts.net`, `X-Forwarded-Proto: https`) and completes via either `GET /api/linear/auth/oauth/callback?code=...&state=...` or `POST /api/linear/auth/oauth/complete`
- **THEN** `authorize_url` contains `redirect_uri=https://box.ts.net/api/linear/auth/oauth/callback` and `code_challenge_method=S256`, callback exchanges the code with the stored `code_verifier`, stores tokens `0600` under discovered `org_slug`, rejects any replay of the consumed `state`, and redirects to `/?settings=connections` (or returns safe popup close HTML / JSON metadata)

### CLI Interoperability (`cmd/xk/plan*.go`, `cmd/xk/doctor.go`)

#### R9: Multi-Account `xk plan auth`, `xk plan list`, `--account`, and `xk doctor`
`xk plan auth` subcommands SHALL interoperate cleanly with `linear-accounts.json` and legacy credentials without ever printing raw secrets:
- `xk plan auth status [--account <org>] [--verify] [--json]`: reports connected accounts (org slug/name, viewer email, auth kind, source, expiry, refresh status, env override), optionally filtered by `--account <org>` and live-verified with `--verify`.
- `xk plan auth login [--client-id <id>] [--port <n>] [--redirect-uri <url>] [--no-browser] [--timeout <dur>] [--json]`: runs loopback OAuth 2.0 PKCE, queries `Viewer` to discover org metadata, and saves into `linear-accounts.json` keyed by `org_slug` (preserving other connected accounts).
- `xk plan auth set <api-key | -> [--account <org>] [--verify] [--json]`: saves into `linear-accounts.json` when `--verify` (discovering `org_slug` via `Viewer`) or `--account <org>` is passed, and preserves offline compatibility with `linear-key` when called bare with no `--account`/`--verify` (so offline demo `linear-rationing-oauth.demo` continues passing).
- `xk plan auth clear [--account <org>] [--json]`: removes only `<org>` from `linear-accounts.json` when `--account` is specified; removes all accounts in `linear-accounts.json` AND clears legacy `linear-oauth.json` and `linear-key` when omitted.
- `xk plan list [--account <org>] [--json]`: fans out across all connected accounts (or filters to `--account <org>`), attaches `org_slug`/`org_name`, and renders an org column when multiple accounts exist.
- Plan read/write subcommands (`show`, `frontier`, `tick`, `bind`, `init`, `inbox`, `answer`, `reject`, `clear`, `result`, `issue`, `propose`, `retry`, `policy`, `map`, `chart`) SHALL support optional `--account <org>` and route automatically via the routing ladder.
- `xk doctor` SHALL report multi-account Linear auth status cleanly without printing secrets.

- **GIVEN** two connected accounts `shllai` and `acme` in `linear-accounts.json`
- **WHEN** running `xk plan auth status --json`, `xk plan auth status --account acme --json`, `xk plan list --json`, and `xk plan auth clear --account acme --json`
- **THEN** `status` lists both orgs with zero secret leakage, `--account acme` filters to `acme`, `plan list` returns projects from both orgs tagged with `org_slug`/`org_name`, and `clear --account acme` removes only `acme` while leaving `shllai` intact

### Testing & Verification

#### R10: Race-Clean Unit & HTTP Handler Test Suite (Zero Live Linear Calls)
Every new and modified package (`internal/apphome`, `internal/linear`, `internal/validate`, `internal/gridstore`, `api`, `cmd/xk`) SHALL have thorough Go unit and HTTP handler tests using fake/mock Linear GraphQL & OAuth `httptest` servers (zero live Linear calls), passing `just test-backend` and `go test -race` on all touched packages, plus `just test-demo` and `just lint`.

- **GIVEN** the complete implementation on branch `261229-wbzf-linear-multi-account-routing-oauth`
- **WHEN** running `just test-backend`, `go test -race ./internal/apphome/... ./internal/linear/... ./internal/validate/... ./internal/gridstore/... ./api/... ./cmd/xk/...`, `just test-demo`, and `just lint`
- **THEN** all tests and lint checks pass with zero races and zero live Linear network calls

### Design Decisions

#### Partitioned MultiHostCache over Single-Tenant HostCache
**Decision**: Wrap existing `HostCache` inside a per-account coordinator (`MultiHostCache` / `AccountRouter`) rather than refactoring `HostCache`'s internal maps to composite keys.
**Why**: Preserves `HostCache`'s well-tested singleflight, TTL, `ProbeBatch`, and `RateLimitGovernor` invariants intact per org, guarantees strict cross-org rate-limit isolation by construction, and keeps existing `HostCache` unit tests passing unchanged.
**Rejected**: Composite `(org, key)` maps inside one `HostCache` with a shared governor — risked leaking rate-limit cooldowns across orgs and complicating single-account callers.
*Introduced by*: 261229-wbzf-linear-multi-account-routing-oauth

#### Qualified `org_slug:project_slug` Bindings with Legacy Bare-Slug Compatibility
**Decision**: Persist `org_slug:project_slug` in tmux `@rk_srv_plan_project` and Grid SQLite `workspaces.plan_project_slug` when the org is known, while continuing to accept and resolve legacy bare `<slug>` strings everywhere.
**Why**: Eliminates cold-start probing for bound workspaces and avoids any SQLite schema migration or breaking change to existing tmux options and snapshots.
**Rejected**: Adding a separate `plan_org_slug` SQLite column and a second `@rk_srv_plan_org` tmux option — doubles storage touchpoints, breaks snapshot equality/restore parity, and requires migration code.
*Introduced by*: 261229-wbzf-linear-multi-account-routing-oauth

#### Daemon-Owned In-Memory PKCE Pending-Flow Table
**Decision**: Hold pending OAuth 2.0 PKCE `{state → verifier, client_id, redirect_uri, popup, expires_at}` strictly in daemon memory with a 10-minute TTL and single-use consumption.
**Why**: Complies with Constitution §II (ephemeral in-flight process state dies cleanly on restart; never writes short-lived PKCE verifiers to disk) and guarantees one-time CSRF state verification across both `/oauth/callback` and `/oauth/complete`.
**Rejected**: Persisting pending PKCE verifiers to disk — unnecessarily expands secret surface on disk for a 10-minute interactive flow.
*Introduced by*: 261229-wbzf-linear-multi-account-routing-oauth

## Tasks

### Phase 1: Setup & Path/Validation Primitives

- [x] T001 [P] Add `LinearAccountsPath()` (`stateLeaf("linear-accounts.json")`) in `app/backend/internal/apphome/apphome.go` and tests in `app/backend/internal/apphome/apphome_test.go` <!-- R1 -->
- [x] T002 [P] Extend `app/backend/internal/validate/validate.go` (and `validate_test.go`) with `ValidateOrgSlug` and qualified `<org_slug>:<slug_id>` support in `ValidatePlanID` / `ValidatePlanBindingRef`, plus `ParseProjectRef` and `FormatBindingRef` (with backward-compatible `ExtractProjectSlug`) in `app/backend/internal/linear/parse.go` and `parse_test.go` <!-- R4 -->
- [x] T003 [P] Add `Organization` struct on `Viewer` in `app/backend/internal/linear/types.go`, `OrgSlug`/`OrgName` on `ProjectSummary`, and update `Client.Viewer` GraphQL query in `app/backend/internal/linear/client.go` (and `client_test.go`) to fetch `organization { id urlKey name }` <!-- R1 -->

### Phase 2: Core Implementation (`internal/linear`)

- [x] T004 Implement multi-account credential store in `app/backend/internal/linear/accounts.go` (`AccountAuthKind`, `ParseAccountAuthKind`, `AccountEntry`, `AccountMetadata`, `AccountStore` with mode `0600` atomic `fsatomic.WriteFile`, cross-process `filelock.Exclusive` on `linear-accounts.json.lock`, `AccountOAuthTokenSource` auto-refresh with disk re-read under lock, secret redaction, and full legacy `LINEAR_API_KEY` / `linear-oauth.json` / `linear-key` compatibility) + thorough unit & `-race` tests in `app/backend/internal/linear/accounts_test.go` <!-- R1 --> <!-- rework: deduplicate RunOAuthPKCELogin to call ExchangeOAuthCode in oauth.go; remove zero-call-site KeyPath/OAuthPath/WithAccountHTTPClient -->
- [x] T005 Implement per-account partitioned `MultiHostCache` & automatic routing coordinator in `app/backend/internal/linear/router.go` (per-account `*HostCache` + `*RateLimitGovernor` isolation, concurrent `ListProjectsAll` fan-out with graceful per-account degradation, thread-safe in-memory `slugId → org_slug` & `teamKey → []org_slug` routing index, routing ladder across explicit org / URL / qualified binding / index / single cold-start parallel probe, `ErrAmbiguousAccount` on `teamKey` collision, `InvalidateAccount` & `DropAccount`) + unit & `-race` tests in `app/backend/internal/linear/router_test.go` <!-- R3 --> <!-- rework: fix ResolveIssueAccount partial teamToOrgs early return before all active accounts have teamsProbed + regression test; remove zero-call-site WithRouterAccountsOverride and NewAccountRouter; clean up minor dead branches -->

### Phase 3: Integration — Daemon HTTP Routes, Plan Join, Bindings & CLI

- [x] T006 Update `app/backend/internal/gridstore/plan_links.go` (and `plan_links_test.go`) so `SetPlanProject` / `GetPlanProject` / `ListPlanBindings` validate and persist qualified `org_slug:project_slug` bindings alongside legacy bare slugs <!-- R4 -->
- [x] T007 Implement daemon HTTP auth routes in `app/backend/api/linear_auth.go` (`GET /api/linear/auth/status`, `POST /api/linear/auth/key`, `POST /api/linear/auth/oauth/start`, `GET /api/linear/auth/oauth/callback`, `POST /api/linear/auth/oauth/complete`, `POST /api/linear/auth/remove`, origin derivation for Tailscale HTTPS & localhost, single-use TTL PKCE flow table, strict write-only secret redaction) and register them in `app/backend/api/router.go` <!-- R7 --> <!-- rework: remove zero-call-site planDeps.accountStoreFn and planDeps.linearHTTPClient + dead branches in linear_auth.go -->
- [x] T008 Wire multi-account `MultiHostCache` / `AccountRouter` into `app/backend/api/plans.go`, `app/backend/api/plans_view.go`, `app/backend/api/plans_watch.go`, `app/backend/api/plans_artifacts.go`, and `app/backend/api/plans_chart.go` (fan-out `GET /api/plans`, `org_slug`/`org_name` on `planRow` & `planProjectView`, qualified `org_slug:project_slug` on `bindPlan`, automatic routing + `?account=` query support, per-account `ProbeBatch` in `planWatcher`, cache invalidation & SSE broadcast on auth mutations, backward compatibility with existing single-client `SetPlanLinear` test seams) <!-- R5 --> <!-- rework: fix handlePlanBind cache invalidation for env/legacy partition key; fix plans_view.go mixed bare+qualified dedupe merging Workspaces when unconfigured -->
- [x] T009 Write comprehensive HTTP handler tests in `app/backend/api/linear_auth_test.go` and extend `app/backend/api/plans_test.go` / `plans_grid_test.go` covering `/api/linear/auth/*` (status, key validation + write-only redaction, OAuth PKCE start/callback/complete with Tailscale HTTPS & localhost origins, popup vs redirect, state replay rejection, remove + partition drop), multi-org `/api/plans` fan-out, rate-limit isolation across orgs, qualified bindings, and `LINEAR_API_KEY` backward compatibility <!-- R8 -->
- [x] T010 Update daemon wiring and CLI commands in `app/backend/cmd/xk/serve.go`, `app/backend/cmd/xk/plan.go`, `app/backend/cmd/xk/plan_tick.go`, `app/backend/cmd/xk/plan_clear*.go`, `app/backend/cmd/xk/plan_policy.go`, `app/backend/cmd/xk/plan_propose.go`, `app/backend/cmd/xk/plan_retry.go`, and `app/backend/cmd/xk/doctor.go` (`xk plan auth status/login/set/clear` with `--account <org>`, `xk plan list` fan-out with org display, `--account` flag & automatic routing ladder on plan verbs, qualified `org_slug:project_slug` binding persistence on `bind`, per-account `batchProbeBoundPlans` & `daemonAwarePlanLinearClient`, `xk doctor` multi-account summary) <!-- R9 --> <!-- rework: remove or wire zero-call-site planAccountsPathFn in cmd/xk/plan.go -->
- [x] T011 Add thorough CLI unit tests in `app/backend/cmd/xk/plan_test.go`, `app/backend/cmd/xk/plan_tick_test.go`, and `app/backend/cmd/xk/doctor_test.go` covering multi-account `auth status/login/set/clear`, `plan list` fan-out, automatic routing & `teamKey` collision error, qualified workspace bindings, and backward compatibility with `LINEAR_API_KEY` / legacy files <!-- R9 -->

### Phase 4: Verification & Polish

- [x] T012 Run full backend test suite (`just test-backend`), race detector (`go test -race` on all touched packages), CLI demos (`just test-demo`), and linter (`just lint`), fixing any issues until completely green <!-- R10 --> <!-- rework: re-verify after Cycle 1 rework fixes -->

## Execution Order

- Phase 1 (T001, T002, T003) can execute in parallel and unlocks Phase 2.
- T004 blocks T005 (router consumes `AccountStore` / `AccountOAuthTokenSource`).
- T005 blocks T007, T008, and T010.
- T006 depends on T002; T009 depends on T007 and T008; T011 depends on T010.
- T012 runs last after all implementation and tests are complete.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `apphome.LinearAccountsPath()` resolves `$XDG_STATE_HOME/<ActiveName()>/linear-accounts.json`, `Client.Viewer` queries `organization { id urlKey name }`, and `linear.AccountStore` persists multiple org-keyed accounts atomically at mode `0600` under cross-process `filelock.Exclusive`
- [x] A-002 R2: Legacy `LINEAR_API_KEY` env, `linear-oauth.json`, and `linear-key` remain fully functional across single-account helpers, daemon routes, and CLI commands
- [x] A-003 R3: `MultiHostCache` / `AccountRouter` partitions `HostCache` and `RateLimitGovernor` per account so rate-limiting one org never pauses or stretches another, and `DropAccount` removes the account's partition and index entries
- [x] A-004 R4: `ParseProjectRef` extracts `<orgSlug>` and `<slugId>` from Linear project URLs and `<org_slug>:<slug_id>` refs, `ExtractProjectSlug` stays backward-compatible, and tmux + Grid SQLite `state.db` workspace bindings persist `org_slug:project_slug` while reading legacy bare slugs seamlessly
- [x] A-005 R5: `GET /api/plans` and `xk plan list` fan out cached `ListProjects` across all connected accounts, attach `org_slug`/`org_name`, maintain in-memory `slugId → org_slug` and `teamKey → []org_slug` indexes, probe cold-start misses in parallel once, and return `ErrAmbiguousAccount` only when ≥2 connected orgs collide on a `teamKey`
- [x] A-006 R6: `planWatcher.probePlans`, `batchProbeBoundPlans`, and `daemonAwarePlanLinearClient` partition probes and cached reads per account's `HostCache` and `RateLimitGovernor`
- [x] A-007 R7: `GET /api/linear/auth/status`, `POST /api/linear/auth/key`, and `POST /api/linear/auth/remove` are registered on chi router using uniform `GET`/`POST`, validate keys via `viewer`, expose live per-account rate-limit state, invalidate caches on mutation, and never return raw secrets
- [x] A-008 R8: `POST /api/linear/auth/oauth/start`, `GET /api/linear/auth/oauth/callback`, and `POST /api/linear/auth/oauth/complete` implement PKCE (`S256`) with single-use TTL state, origin-derived callback URLs (supporting Tailscale HTTPS and localhost), redirect/popup completion, and manual-paste completion
- [x] A-009 R9: `xk plan auth status/login/set/clear` (`--account <org>`), `xk plan list`, `--account` routing on plan subcommands, and `xk doctor` interoperate cleanly with multi-account storage

### Behavioral Correctness

- [x] A-010 R1: Concurrent OAuth token refresh for one account in `linear-accounts.json` re-reads disk under `filelock.Exclusive`, preserves rotated refresh tokens, and never clobbers sibling accounts
- [x] A-011 R5: Binding a workspace via a Linear project URL or resolved project stores `org_slug:project_slug`, and subsequent reads/ticks route straight to that org without cross-org probing
- [x] A-012 R7: `POST /api/linear/auth/remove` returns `409` for the read-only `LINEAR_API_KEY` env override, `404` for an unknown `org_slug`, and `200` + dropped cache partition for a stored account

### Scenario Coverage

- [x] A-013 R3: Test proves HTTP `429` / `RATELIMITED` on account `acme` leaves account `shllai` unpaused and serving fresh queries
- [x] A-014 R5: Test proves cold-start bare `<slugId>` and `<TEAM-123>` resolve in one parallel probe, cache hits skip probing, and colliding `teamKey` across two orgs fails with an ambiguity error resolved by `--account <org>`
- [x] A-015 R8: Test proves OAuth PKCE start/callback and start/complete flows end-to-end against mock Linear OAuth + GraphQL servers (both `https://<host>.ts.net` and localhost origins, popup vs redirect, and replayed/expired state rejection)
- [x] A-016 R2: Test proves `LINEAR_API_KEY` env override and legacy `linear-oauth.json` / `linear-key` continue working cleanly alongside multi-account code
- [x] A-017 R10: `just test-backend`, `go test -race` on all touched packages, `just test-demo`, and `just lint` all pass with zero live Linear calls

### Edge Cases & Error Handling

- [x] A-018 R5: When one connected account fails or is rate-limited during `ListProjectsAll`, healthy accounts' projects are still returned without failing the whole list
- [x] A-019 R8: `GET /api/linear/auth/oauth/callback` handles Linear `?error=...` responses and missing/unknown/expired `state` safely without panicking or leaking secrets
- [x] A-020 R4: Invalid `org_slug` or traversal/control-char strings in `<org_slug>:<slug_id>` or `POST /api/linear/auth/remove` are rejected with `400`

### Code Quality

- [x] A-021 Pattern consistency: New code follows existing Go backend naming, error-wrapping, closed-set typed enum (`Parse*` + `exhaustive` compliance), and package layout conventions
- [x] A-022 No unnecessary duplication: Existing `fsatomic.WriteFile`, `filelock.Exclusive`, `HostCache`, `RateLimitGovernor`, `GeneratePKCE`, `GenerateOAuthState`, `postOAuthToken`, and `redactSecrets` utilities are reused rather than duplicated
- [x] A-023 Disposable daemon (Constitution §II): All account credentials persist atomically to `$XDG_STATE_HOME/<app>/linear-accounts.json` before HTTP/CLI acknowledgement; all caches, governors, routing indexes, and pending PKCE flows remain strictly in memory with no database server
- [x] A-024 Uniform HTTP verbs (Constitution §IX): Every new endpoint under `/api/linear/auth/*` uses only `GET` or `POST`

### Security

- [x] A-025 R7: Automated tests assert that no raw API key, OAuth `access_token`, OAuth `refresh_token`, or PKCE `code_verifier` appears in any HTTP response, error message, or CLI stdout/stderr across `/api/linear/auth/*` and `xk plan auth`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/cmd/xk/plan_tick.go:799` (`servePlanLinear`) and legacy `daemonPlanCacheFn` fallback branches — no longer wired in production `xk serve` now that `daemonPlanRouterFn = apiServer.PlanRouter` owns multi-account caching and probing; kept only for legacy single-cache test seams.
- `app/backend/api/plans.go:129` (`Server.SetPlanLinear`, `planDeps.linear`, `planDeps.cache`, `Server.PlanCache`, `Server.PlanGovernor`) — no longer wired in production `xk serve`; retained solely for legacy single-client `api/plans*_test.go` test seams.
- `app/backend/cmd/xk/plan_policy.go:125-131` (`writePlanPolicy`, `writePlanPolicyWithWorkspace`) — thin compatibility wrappers superseded by `writePlanPolicyWithAccount`, referenced only by existing `plan_policy_test.go`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Reuse `HostCache` and `RateLimitGovernor` unchanged per org inside a new `MultiHostCache` / `AccountRouter` wrapper in `internal/linear/router.go` | Keeps existing single-tenant cache tests green and guarantees per-org rate-limit isolation by construction | S:90 R:85 A:95 D:90 |
| 2 | Certain | Keep `SetPlanLinear` test seam working in `api/plans.go` alongside the new multi-account router seam so all existing `plans*_test.go` tests continue passing without churn | Avoids breaking 60+ existing API tests while letting production `xk serve` and new multi-account tests wire the full `AccountRouter` | S:85 R:90 A:95 D:90 |
| 3 | Confident | Accept `"api_key"` (and optionally `"key"` fallback if `"api_key"` is empty) on `POST /api/linear/auth/key`, rejecting when both are empty or malformed | Clear primary contract (`api_key`) with zero friction if a caller sends `key` like `/api/openai-mcp/key` | S:70 R:90 A:85 D:75 |
| 4 | Confident | Cap in-memory pending PKCE OAuth flows on the daemon at 64 entries with a 10-minute TTL, evicting expired entries on insert/lookup | Prevents unbounded memory growth from abandoned starts while comfortably supporting concurrent browser tabs | S:75 R:95 A:90 D:85 |
| 5 | Confident | When `xk plan auth set` runs bare (without `--account` or `--verify`), write to legacy `linear-key` without making a live network call; when `--verify` or `--account <org>` is passed, write to `linear-accounts.json` | Keeps offline `app/backend/tests/demo/linear-rationing-oauth.demo` green while giving CLI users full multi-account key management | S:75 R:85 A:85 D:75 |

5 assumptions (2 certain, 3 confident, 0 tentative).
