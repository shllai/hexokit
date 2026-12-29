# Intake: Multi-account Linear store, automatic org routing & daemon OAuth/key routes

**Change**: 261229-wbzf-linear-multi-account-routing-oauth
**Created**: 2026-12-29

## Origin

Initiated from Plan Machine issue `SHL-132` (`PG9 · Multi-account Linear store, automatic org routing & daemon OAuth/key routes`) under Plan `Pure HexoMux hexokit-grid (6b716d6d3be3)` targeting base branch `grid`, building on `SHL-131` (PR `#1577`, which merged Linear rationing, `HostCache`, `RateLimitGovernor`, batched probes, and single-account OAuth 2.0 PKCE onto `grid`). One-shot issue brief with full technical scope and acceptance criteria.

> Extend HexoKit's Linear auth and Plan Machine backend on branch `grid` (building on `SHL-131` / `#1568`) to support **multiple simultaneous Linear accounts/workspaces**, **automatic project/issue → account routing**, and **daemon HTTP routes for Settings-driven OAuth 2.0 PKCE + write-only Personal API Key setup**.
>
> Scope:
> 1. Multi-Account Credential Store (`internal/linear`): `$XDG_STATE_HOME/hexokit/linear-accounts.json` (mode `0600`, atomic write via `fsatomic`, cross-process `filelock` on OAuth refresh — Constitution §II compliant), keyed by Linear org `urlKey`, auto-discovered on connect via `viewer { email organization { id urlKey name } }`, full backward compatibility with legacy single-account `LINEAR_API_KEY` env, `linear-oauth.json`, and `linear-key`.
> 2. Per-Account `HostCache` + Rate-Limit Buckets & Automatic Routing: partitioned `HostCache` and `RateLimitGovernor` per account; automatic routing ladder across Linear project URLs, qualified workspace bindings (`org_slug:project_slug`), `GET /api/plans` / `xk plan list` fan-out with `org_slug`/`org_name` and in-memory `slugId → org_slug` & `teamKey → org_slug` index, bare `<slugId>` / `<TEAM-123>` resolution with one cold-start parallel probe and `--account <org>` required only on `teamKey` collision.
> 3. Daemon HTTP Auth Routes (Constitution §IX uniform `GET`/`POST`, write-only secrets): `GET /api/linear/auth/status`, `POST /api/linear/auth/key`, `POST /api/linear/auth/oauth/start`, `GET /api/linear/auth/oauth/callback`, `POST /api/linear/auth/oauth/complete`, `POST /api/linear/auth/remove`, plus `xk plan auth status/login/set/clear` multi-account interoperability (`--account <org>` optional filter).

## Why

HexoKit's Linear integration currently assumes one global credential per host (`LINEAR_API_KEY` > `linear-oauth.json` > `linear-key`), one shared `HostCache` + `RateLimitGovernor`, and CLI-only credential setup (`xk plan auth login|set`). That creates three concrete blockers for multi-org users and the upcoming Settings → Connections UI:

1. **Single-org ceiling**: Engineers working across multiple Linear organizations (e.g., `shllai` and a client or company org `acme`) cannot bind plans from two orgs on the same HexoKit host or inspect projects across both without overwriting credentials.
2. **Cross-org blast radius & routing ambiguity**: A single `RateLimitGovernor` would pause or stretch polling for every org when one org hits HTTP `429`/`RATELIMITED`, and bare slugs/issue keys cannot resolve without org-aware routing and collision detection.
3. **No daemon HTTP auth surface for Settings UI or remote hosts**: `xk plan auth login` binds a loopback-only callback (`127.0.0.1`), which cannot be driven from the web/desktop Settings panel or over a remote Tailscale HTTPS origin (`https://<host>.ts.net`). Adding daemon HTTP routes for OAuth PKCE (with automatic origin-derived callback + manual-paste completion for restricted redirect-URI orgs) and write-only Personal API Key setup enables browser/desktop Settings integration without ever returning secrets over HTTP.

## What Changes

### 1. Multi-Account Credential Store (`internal/apphome`, `internal/linear`)

- **State-home path (`internal/apphome`)**: Add `LinearAccountsPath() (string, error)` returning `stateLeaf("linear-accounts.json")` (`$XDG_STATE_HOME/<ActiveName()>/linear-accounts.json`, resolving to `hexokit/linear-accounts.json` on `ChannelStable` and `hexokit-grid/linear-accounts.json` on `ChannelGrid`). Export `linear.DefaultAccountsPath()`.
- **Viewer organization discovery (`internal/linear/types.go`, `internal/linear/client.go`)**:
  - Add `Organization` struct (`ID string`, `URLKey string`, `Name string`) and attach `Organization *Organization` (`json:"organization,omitempty"`) to `linear.Viewer`.
  - Update `Client.Viewer(ctx)` GraphQL query to `query { viewer { id name email organization { id urlKey name } } }`.
- **Closed-set account auth kind (`internal/linear`)**:
  - Add named type `AccountAuthKind string` with constants `AccountAuthKindOAuth = "oauth"` and `AccountAuthKindAPIKey = "api_key"` plus `ParseAccountAuthKind(raw string) (AccountAuthKind, error)` (matching code-quality closed-set rule; wire `AuthKind` for `Authorization` headers stays `AuthKindBearer` / `AuthKindAPIKey`).
- **Persisted store format (`linear-accounts.json`, mode `0600`, parent dir `0700`)**:
  ```json
  {
    "version": 1,
    "accounts": {
      "shllai": {
        "org_id": "org-uuid-1",
        "org_slug": "shllai",
        "org_name": "shll.ai",
        "viewer_id": "user-uuid-1",
        "viewer_name": "Sahil",
        "viewer_email": "sahil@shll.ai",
        "auth_kind": "oauth",
        "oauth": {
          "access_token": "...",
          "refresh_token": "...",
          "token_type": "Bearer",
          "scope": "read,write",
          "client_id": "...",
          "expires_at": "2026-12-30T00:00:00Z"
        },
        "added_at": "2026-12-29T12:00:00Z",
        "updated_at": "2026-12-29T12:00:00Z"
      },
      "acme": {
        "org_id": "org-uuid-2",
        "org_slug": "acme",
        "org_name": "Acme Corp",
        "viewer_email": "dev@acme.com",
        "auth_kind": "api_key",
        "api_key": "lin_api_...",
        "added_at": "2026-12-29T12:05:00Z",
        "updated_at": "2026-12-29T12:05:00Z"
      }
    }
  }
  ```
- **Store operations & concurrency safety (Constitution §II)**:
  - Atomic writes via `fsatomic.WriteFile(..., 0o600)`.
  - Cross-process `filelock.Exclusive` on `linear-accounts.json.lock` (plus in-process mutex) guarding every read-modify-write (`UpsertAccount`, `RemoveAccount`, `ClearAccounts`) and every OAuth token refresh (`AccountOAuthTokenSource.AuthHeader`). Under the lock, re-read `linear-accounts.json` from disk before refreshing so concurrent daemon and CLI refreshes never overwrite rotated refresh tokens or clobber a sibling account update.
  - Validate `org_slug` (normalized lowercase `[a-z0-9][a-z0-9-]{0,62}`), API keys via `ValidateKey`, and OAuth tokens via `validateTokenString`.
  - Redact all account secrets (API keys, OAuth access/refresh tokens) from errors, responses, and logs.
- **Backward compatibility with legacy single-account sources**:
  - `LINEAR_API_KEY` env var remains supported: when non-empty, it surfaces as a read-only env override account (`source: "env"`, `removable: false`, `auth_kind: "api_key"`). For single-account legacy resolution (`ResolveKey`, `ResolveCredential`, `CheckAuth`, `CheckAuthAll`), precedence remains `LINEAR_API_KEY` > `linear-oauth.json` > `linear-key` (and when `linear-accounts.json` has accounts and no legacy files/env are set, single-account helpers resolve deterministically if there is 1 account or return clear metadata).
  - Legacy `linear-oauth.json` and `linear-key` remain readable whenever present as legacy fallback entries (`source: "legacy_oauth"` / `source: "legacy_key"`) when `linear-accounts.json` is absent or does not already contain the discovered org, ensuring zero breakage for existing installs and tests.
  - Re-connecting an org that already exists in `linear-accounts.json` overwrites that `org_slug` entry cleanly (e.g., upgrading an org from `api_key` to `oauth`).

### 2. Per-Account `HostCache` + `RateLimitGovernor` Partitioning & Automatic Routing (`internal/linear`, `internal/validate`, `internal/gridstore`, `api/`, `cmd/xk/`)

- **Project reference & URL parsing (`internal/linear/parse.go`, `internal/validate/validate.go`)**:
  - Add `ProjectRef{OrgSlug string, SlugID string}` and `ParseProjectRef(raw string) ProjectRef`:
    - Linear project URL `https://linear.app/<orgSlug>/project/...-<slug>` → `{OrgSlug: lower(orgSlug), SlugID: slug}`.
    - Qualified binding string `<org_slug>:<slug_id>` → `{OrgSlug: lower(org_slug), SlugID: slug_id}`.
    - Bare `<slug_id>` or UUID → `{OrgSlug: "", SlugID: raw}`.
  - Keep `ExtractProjectSlug(raw string) string` returning the bare `SlugID` for full compatibility with existing callers (including stripping an `<org_slug>:` prefix when present).
  - Add `FormatBindingRef(orgSlug, slugID string) string`: returns `org_slug + ":" + slugID` when `orgSlug != ""`, else `slugID`.
  - Update `validate.ValidatePlanID` (or add `validate.ValidatePlanBindingRef` used by `gridstore.SetPlanProject` and `api` route param parsing) so both bare `<slug_id>` (`[a-zA-Z0-9-]{1,64}`) and qualified `<org_slug>:<slug_id>` (`org_slug` matching `[a-z0-9][a-z0-9-]{0,62}`) are accepted and validated strictly against injection/traversal.
- **Per-account `HostCache` & `RateLimitGovernor` (`internal/linear`)**:
  - Introduce a multi-account coordinator (e.g., `linear.MultiHostCache` / `linear.AccountRouter`) that maintains one `*HostCache` (each with its own independent `*RateLimitGovernor`) per connected account key (`org_slug`, plus reserved keys for env/legacy fallback when active).
  - A `429`/`RATELIMITED` response or low-budget stretch on account `acme` pauses/stretches ONLY `acme`'s `HostCache` and `RateLimitGovernor`; `shllai` continues polling and serving fresh reads unaffected.
  - Exposes `InvalidateAccount(orgSlug string)`, `DropAccount(orgSlug string)` (used on `POST /api/linear/auth/remove` to drop the cache partition and scrub its index entries), `RateLimitStates() map[string]RateLimitState`, and `CacheFor(orgSlug string) *HostCache`.
- **In-memory routing index & automatic routing ladder**:
  - Maintain thread-safe in-memory indexes rebuilt cleanly on restart (Constitution §II — zero local plan DB):
    - `slugToOrg map[string]string` (maps both `slugId` and project UUID → `org_slug`)
    - `teamToOrgs map[string][]string` (uppercase `teamKey` → sorted unique `[]org_slug`, populated from `ListProjects` / fetched `PlanGraph.Project.Teams` / `ListTeams`)
  - Add `OrgSlug string` (`json:"org_slug,omitempty"`) and `OrgName string` (`json:"org_name,omitempty"`) to `linear.ProjectSummary` (and propagate to `planRow` / `planProjectView` in `/api/plans` and `/api/plans/{id}`).
  - **Fan-out `ListProjectsAll(ctx)`** (used by `GET /api/plans?include_unbound=1` and `xk plan list`):
    - Concurrently queries `HostCache.ListProjects(ctx)` across all connected accounts.
    - Stamps `org_slug` and `org_name` on every returned `ProjectSummary`.
    - Updates `slugToOrg` for every discovered project.
    - Degrades gracefully per-account: if one account errors or is rate-limited without stale data, returns the projects from healthy accounts alongside per-account error/warning context rather than failing the entire fan-out (unless all accounts fail).
  - **Resolution ladder for project refs (`<url>`, `<org>:<slug>`, bare `<slug>`) and issue keys (`<TEAM-123>`)**:
    1. **Explicit `--account <org>` / `?account=<org>`**: route directly to `<org>`; error if `<org>` is not connected.
    2. **Linear project URL** (`https://linear.app/<orgSlug>/project/...-<slug>`): extract `<orgSlug>` directly and route to that account.
    3. **Qualified workspace binding** (`org_slug:project_slug`): extract `<orgSlug>` directly from the binding (`@rk_srv_plan_project` or `workspaces.plan_project_slug`). When binding a workspace (`xk plan bind` / `POST /api/plans/{id}/bind`), persist `org_slug:project_slug` whenever the resolved org is known; continue reading legacy bare `<slug>` bindings transparently.
    4. **Cached in-memory index**: check `slugToOrg[slug]` (for projects) or `teamToOrgs[teamKey]` (for `<TEAM-123>` issue keys, where `teamKey` is the prefix before `-`).
    5. **Cold-start parallel probe (once per miss)**: if unindexed, probe all connected accounts concurrently once (via cached `ListProjects` / `GetProject` for project slugs, or `ListTeams` / `GetIssue` for `<TEAM-123>`), populate the index, and resolve:
       - 1 matching account → route automatically.
       - 0 matching accounts → return `ErrProjectNotFound` / issue not found.
       - ≥2 matching accounts colliding on the same `teamKey` (e.g., `ENG` exists in both `shllai` and `acme`) → return a typed `ErrAmbiguousAccount` listing the colliding `org_slug`s and instructing the caller to pass `--account <org>` (HTTP `409 Conflict` or `400 Bad Request` with clear message on HTTP routes).
  - **Daemon background polling (`api/plans_watch.go`, `cmd/xk/plan_tick.go`)**:
    - `batchProbeBoundPlans` and `planWatcher.probePlans` group bound plan refs by resolved account and invoke `ProbeBatch` on each account's dedicated `*HostCache`, preserving batched aliased GraphQL probes per org with isolated rate-limit budgets.
    - `daemonAwarePlanLinearClient` / `defaultPlanMachineEnv` resolves the account for the bound workspace's plan ref and wires that account's `*HostCache` + `*RateLimitGovernor` into `linear.NewCachedClient`.

### 3. Daemon HTTP Auth Routes (`api/linear_auth.go`, `api/router.go`)

All routes follow Constitution §IX (uniform `GET` / `POST` only) and strict write-only secret handling (never echo raw API keys, OAuth tokens, or PKCE `code_verifier`):

- **`GET /api/linear/auth/status`**:
  - Returns connected account metadata + env override status + OAuth client_id availability + live per-account rate-limit state from each account's `RateLimitGovernor.State()`:
    ```json
    {
      "configured": true,
      "env_override": false,
      "oauth_client_id_configured": true,
      "accounts": [
        {
          "org_id": "org-uuid-1",
          "org_slug": "shllai",
          "org_name": "shll.ai",
          "viewer_email": "sahil@shll.ai",
          "viewer_name": "Sahil",
          "auth_kind": "oauth",
          "source": "accounts",
          "removable": true,
          "expires_at": "2026-12-30T00:00:00Z",
          "has_refresh_token": true,
          "expired": false,
          "rate_limit": {
            "limit": 1500,
            "remaining": 1420,
            "has_quota": true,
            "reset_at": "2026-12-29T15:00:00Z"
          }
        }
      ]
    }
    ```
  - Never includes `api_key`, `access_token`, or `refresh_token` anywhere in the payload.
- **`POST /api/linear/auth/key`**:
  - Body (capped at 64 KiB): `{"api_key": "<key>"}` (reject missing/empty/malformed key with `400`).
  - Calls Linear `Viewer(ctx)` with the candidate key to validate credentials and discover `organization { id urlKey name }` + `email`/`name`.
  - On Linear unauthorized/invalid key → returns `401` (or `502` on upstream transport failure) with all secret substrings redacted.
  - Atomically persists to `linear-accounts.json` (`0600`) under discovered `org_slug`, invalidates that account's cache partition, notifies `plans` SSE subscribers, and returns `200 OK` with the saved account metadata (zero secret echoed).
- **`POST /api/linear/auth/oauth/start`**:
  - Optional body: `{"client_id"?: string, "redirect_uri"?: string, "scope"?: string, "popup"?: bool}`.
  - Resolves `client_id` as body `client_id` > `LINEAR_OAUTH_CLIENT_ID` env > `settings.Load().LinearOAuthClientID`; returns `400` if empty.
  - Generates PKCE (`verifier`, `S256` `challenge`) and CSRF `state`, storing `{verifier, client_id, redirect_uri, popup, expires_at}` in an in-memory bounded pending-flow map on the daemon (TTL 10 minutes, expired entries swept on start/callback).
  - Derives `redirect_uri`: if body supplies `redirect_uri`, validate `http`/`https` URL without userinfo/query/fragment; otherwise derive `<origin>/api/linear/auth/oauth/callback` from the incoming request (`X-Forwarded-Proto` / TLS scheme + `r.Host`, respecting reverse proxy / Tailscale HTTPS origins like `https://<host>.ts.net` as well as `http://127.0.0.1:<port>` and `http://localhost:<port>`).
  - Returns `200 OK`: `{"authorize_url": "...", "state": "...", "redirect_uri": "...", "expires_at": "..."}` (never returns `code_verifier`).
- **`GET /api/linear/auth/oauth/callback`**:
  - Reads `state`, `code`, `error`, `error_description` from query string.
  - Atomically looks up and consumes the single-use pending PKCE flow by `state` (missing/unknown/expired `state` → `400`).
  - If Linear returned `error`, redirects to `/?settings=connections&linear_error=<escaped>` (or renders safe popup close HTML with error status when `popup: true`).
  - Exchanges `code` + stored `verifier` + `redirect_uri` + `client_id` at Linear's OAuth token endpoint for Bearer tokens, queries `Viewer(ctx)` to discover org metadata, atomically persists under `org_slug` (`0600`), invalidates account cache, and notifies `plans` SSE subscribers.
  - Redirects `302 Found` to `/?settings=connections` (or when `popup: true`, returns a minimal self-closing HTML page that signals `window.opener` via `postMessage` with non-secret `{type: "hexokit:linear-oauth", ok: true, org_slug: ...}` and calls `window.close()`, with a fallback link to `/?settings=connections`).
- **`POST /api/linear/auth/oauth/complete`**:
  - Manual-paste completion endpoint for Linear OAuth apps whose registered redirect URI cannot hit this daemon directly.
  - Body: `{"state": "...", "code": "..."}` OR `{"callback_url": "https://...?code=...&state=..."}` (parses `code` and `state` from `callback_url` when provided).
  - Runs the identical single-use state verification, PKCE token exchange, `Viewer` org discovery, `0600` persistence, cache invalidation, and SSE notification, returning `200 OK` with the connected account metadata (never returning secrets).
- **`POST /api/linear/auth/remove`**:
  - Body: `{"org_slug": "<slug>"}`.
  - Validates `org_slug`; returns `409 Conflict` if targeting a read-only `env` override (not stored in `linear-accounts.json`), `404 Not Found` if not present in `linear-accounts.json`.
  - Removes the entry from `linear-accounts.json` atomically under lock, drops its `HostCache` + `RateLimitGovernor` partition and routing index entries, notifies `plans` SSE subscribers, and returns `200 OK` with updated status metadata.

### 4. CLI Updates (`cmd/xk/plan*.go`, `cmd/xk/doctor.go`)

- **`xk plan auth status [--account <org>] [--verify] [--json]`**:
  - Lists all connected accounts (org slug, org name, viewer email, auth kind, source, expiry, refresh availability, env override) without printing secrets.
  - Optional `--account <org>` filters to one account (errors cleanly if unknown).
  - `--verify` runs `Viewer` against each selected account and reports live verified org/viewer metadata.
- **`xk plan auth login [--client-id <id>] [--port <n>] [--redirect-uri <url>] [--no-browser] [--timeout <dur>] [--json]`**:
  - Runs loopback OAuth 2.0 PKCE login, calls `Viewer(ctx)` to discover `org_id`/`org_slug`/`org_name`/`viewer_email`, and saves into `linear-accounts.json` (`0600`) keyed by `org_slug` (preserving existing connected orgs).
- **`xk plan auth set <api-key | -> [--account <org>] [--verify] [--json]`**:
  - Interoperates cleanly with multi-account storage:
    - With `--verify` (or when `--account <org>` is specified): validates and stores into `linear-accounts.json` (`0600`) keyed by discovered `org_slug` (from `Viewer`) or explicit `--account <org>`.
    - Without `--account` or `--verify`: keeps offline CLI workflows (including `app/backend/tests/demo/linear-rationing-oauth.demo`) working without live network calls by writing to `linear-key` (or when `--verify` is passed, auto-discovering org into `linear-accounts.json`).
- **`xk plan auth clear [--account <org>] [--json]`**:
  - With `--account <org>`: removes only that account from `linear-accounts.json`.
  - Without `--account`: clears all accounts in `linear-accounts.json` AND removes legacy `linear-oauth.json` and `linear-key`.
- **`xk plan list [--account <org>] [--json]`**:
  - Fans out across all connected accounts (or filters to `--account <org>`), attaches `org_slug`/`org_name` to every row, and renders an org column when multiple accounts are connected.
- **Routing flag across `xk plan` subcommands**:
  - Support optional `--account <org>` on `show`, `frontier`, `tick`, `bind`, `init`, `inbox`, `answer`, `reject`, `clear`, `result`, `issue`, `propose`, `retry`, `policy`, `map`, `chart`, using the shared automatic routing ladder and surfacing clear collision errors when two connected orgs share a `teamKey`.
- **`xk doctor`**:
  - Update the Linear auth diagnostic row (`cmd/xk/doctor.go`) to reflect connected multi-account count/orgs alongside env/legacy sources without printing secrets.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document multi-account `linear-accounts.json` credential store, `Viewer` org discovery, per-account partitioned `HostCache` + `RateLimitGovernor`, automatic URL/binding/index/probe routing ladder, qualified `org_slug:project_slug` bindings, `xk plan auth`/`list` multi-account CLI, and `teamKey` collision rules.
- `hexokit/api-and-sockets`: (modify) Document the six `/api/linear/auth/*` HTTP routes (`GET /api/linear/auth/status`, `POST /api/linear/auth/key`, `POST /api/linear/auth/oauth/start`, `GET /api/linear/auth/oauth/callback`, `POST /api/linear/auth/oauth/complete`, `POST /api/linear/auth/remove`) and additive `org_slug`/`org_name` fields on `/api/plans` responses.
- `hexokit/configuration`: (modify) Add `LinearAccountsPath` (`linear-accounts.json`) to the `internal/apphome` state-home leaf inventory.

## Impact

- **Backend packages**:
  - `app/backend/internal/apphome/` — `LinearAccountsPath()` leaf resolver + tests
  - `app/backend/internal/linear/` — `Organization` on `Viewer`, multi-account store (`accounts.go`), per-account `AccountOAuthTokenSource`, `MultiHostCache` / `AccountRouter` with per-account `HostCache` + `RateLimitGovernor` + routing index + cold-start parallel probe, `ParseProjectRef` / `FormatBindingRef`, and comprehensive unit + `-race` tests with fake Linear GraphQL & OAuth servers
  - `app/backend/internal/validate/` — accept qualified `<org_slug>:<slug_id>` plan binding refs alongside bare `<slug_id>`
  - `app/backend/internal/gridstore/` — persist/validate qualified `org_slug:project_slug` on `SetPlanProject` (backward-compatible with bare `<slug>`)
  - `app/backend/api/` — new `linear_auth.go` + `linear_auth_test.go`, route registration in `router.go`, multi-account cache & routing integration in `plans.go`, `plans_view.go`, `plans_watch.go`, `plans_artifacts.go`, `plans_chart.go`
  - `app/backend/cmd/xk/` — `serve.go`, `plan.go`, `plan_tick.go`, `plan_clear*.go`, `plan_policy.go`, `plan_propose.go`, `plan_retry.go`, `doctor.go`, and updated CLI tests
- **Testing & Verification**:
  - Go unit & HTTP handler tests (`just test-backend`, plus `go test -race` on touched packages) using fake/mock Linear GraphQL & OAuth servers (zero live Linear calls).
  - Existing CLI demo suite (`just test-demo`, including `linear-rationing-oauth.demo`) and new CLI transcript demo if `xk plan auth` output changes (Constitution § PR Evidence).
  - Targets base branch `grid` (`fab status set-base-branch <change> grid`); single PR referencing `SHL-132`.

## Open Questions

- None blocking — all core contracts (store path, mode `0600`, org `urlKey` keying, routing ladder, exact HTTP route paths, uniform `GET`/`POST`, write-only secrets, and legacy compatibility) are explicitly specified by `SHL-132` and the HexoKit Constitution.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Store multi-account credentials at `apphome.LinearAccountsPath()` (`$XDG_STATE_HOME/<ActiveName()>/linear-accounts.json`), mode `0600`, atomic `fsatomic.WriteFile`, cross-process `filelock.Exclusive` on `linear-accounts.json.lock` | Explicit in SHL-132 Scope #1, Constitution §II, and `internal/apphome` channel isolation (`hexokit` on stable, `hexokit-grid` on grid) | S:95 R:85 A:95 D:95 |
| 2 | Certain | Keep uniform HTTP verbs (`GET` for `/status` and `/oauth/callback`, `POST` for `/key`, `/oauth/start`, `/oauth/complete`, `/remove`) and strict write-only secret redaction | Explicit in SHL-132 Scope #3 and Constitution §IX | S:95 R:90 A:95 D:95 |
| 3 | Certain | Target base branch `grid` and keep `SHL-131` / `SHL-128` Grid SQLite `state.db` plan bindings and `hexomuxd` worker invariants intact | Explicit in Plan Policy and SHL-132 Issue Brief + Direct Upstream Results | S:95 R:90 A:95 D:95 |
| 4 | Confident | Keep `xk plan auth set <key>` offline-compatible when called bare (no `--account` and no `--verify`) so existing offline CLI demo `linear-rationing-oauth.demo` continues passing without network calls, while `--verify` (auto-discover org via `viewer`) and `--account <org>` write to `linear-accounts.json`; `POST /api/linear/auth/key` always validates via `viewer` | `app/backend/tests/demo/linear-rationing-oauth.demo` runs `xk plan auth set - --json` from stdin with zero network access; `POST /api/linear/auth/key` explicitly requires `viewer` validation per SHL-132 Scope #3 | S:70 R:85 A:85 D:70 |
| 5 | Confident | On `GET /api/linear/auth/oauth/callback`, default to `302 Found` redirect to `/?settings=connections` (with `?linear_error=...` on failure), and when `popup: true` was requested on `/oauth/start`, serve a minimal self-closing HTML page that `postMessage`s non-secret status to `window.opener` and calls `window.close()` | Satisfies SHL-132 Scope #3 ("redirects back to `/?settings=connections` (or closes popup cleanly)") for both full-page and popup OAuth flows from Settings UI | S:75 R:85 A:80 D:75 |
| 6 | Certain | Derive the daemon OAuth callback origin on `POST /api/linear/auth/oauth/start` from the incoming request (`X-Forwarded-Proto`/TLS + `r.Host`, falling back to canonical URL if `Host` is empty) unless an explicit `redirect_uri` is provided in the request body | Directly supports remote Tailscale HTTPS hosts (`https://<host>.ts.net/api/linear/auth/oauth/callback`) and localhost/loopback without extra config per SHL-132 Scope #3 | S:80 R:85 A:85 D:80 |
| 7 | Confident | Surface `LINEAR_API_KEY` env var in `GET /api/linear/auth/status` via both top-level `env_override: true` and a non-removable account entry (`source: "env"`, `removable: false`), while keeping connected `linear-accounts.json` accounts visible and routable | Preserves full backward compatibility with `LINEAR_API_KEY` while giving Settings UI and `xk plan auth status` unambiguous visibility into env overrides | S:75 R:80 A:80 D:70 |
| 8 | Certain | Validate qualified `<org_slug>:<slug_id>` binding refs in `internal/validate` and `gridstore.SetPlanProject`, where `org_slug` matches `^[a-z0-9][a-z0-9-]{0,62}$` and `slug_id` matches `^[a-zA-Z0-9-]{1,64}$`, while keeping bare `<slug_id>` valid everywhere | Necessary for persisting `org_slug:project_slug` on both tmux `@rk_srv_plan_project` and Grid SQLite `workspaces.plan_project_slug` with backward compatibility | S:80 R:85 A:90 D:85 |

8 assumptions (5 certain, 3 confident, 0 tentative, 0 unresolved).
