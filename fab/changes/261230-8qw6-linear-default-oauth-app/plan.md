# Plan: Default Linear Public OAuth App & Universal shll.ai Copy-Paste Callback

**Change**: 261230-8qw6-linear-default-oauth-app
**Intake**: `intake.md`

## Requirements

### Design Decisions

#### Single Universal Copy-Paste Callback (`https://shll.ai/oauth/linear/callback/`)
**Decision**: Use `https://shll.ai/oauth/linear/callback/` as HexoKit's sole default OAuth redirect URI across local Web UI, remote/Tailscale VMs, Desktop Shell, and CLI — with no 0-click loopback autocomplete default.
**Why**: Eliminates per-VM Callback URL registration in Linear, SSH `-L` port-forwarding, local port collisions (e.g. `:6123` colliding between a local daemon and a remote VM), and Electron `window.opener` differences while letting HexoKit and Grid share one public PKCE Linear OAuth app.
**Rejected**: Auto-redirecting from `shll.ai` to a dynamic VM origin encoded in `state` (open-redirect / code-theft vector); dual-mode 0-click loopback for `localhost:6123` + paste for remote VMs (unnecessary branching and port-collision edge cases).
*Introduced by*: 261230-8qw6-linear-default-oauth-app

#### Compiled-In Public PKCE Client ID with Full Org-Private Overrides
**Decision**: Compile `DefaultOAuthClientID = "d589592c7c30a8d3e8712eee9bd6f70b"` (public PKCE app, no `client_secret`) as the lowest-precedence fallback below CLI flag / request body, `LINEAR_OAUTH_CLIENT_ID`, and `linear.oauth_client_id`, paired with `linear.oauth_redirect_uri` / `LINEAR_OAUTH_REDIRECT_URI` below the same override ladder.
**Why**: Unblocks normal Linear members immediately even when their workspace restricts `API key creation = Only owners`, while keeping enterprise org-private Linear OAuth apps 100% supported without recompiling.
**Rejected**: Requiring every Linear org admin to create an OAuth app and distribute a `client_id` before any teammate can connect.
*Introduced by*: 261230-8qw6-linear-default-oauth-app

### Linear Auth Substrate (`internal/linear`)

#### R1: Built-in PKCE Defaults, Redirect URI Validation & Manual Paste Login
`internal/linear` SHALL export `DefaultOAuthClientID = "d589592c7c30a8d3e8712eee9bd6f70b"`, `DefaultOAuthRedirectURI = "https://shll.ai/oauth/linear/callback/"`, and `EnvOAuthRedirectURI = "LINEAR_OAUTH_REDIRECT_URI"`. It SHALL provide:
- `ValidateOAuthRedirectURI(raw string) (*url.URL, error)` accepting `https://` URLs with a non-empty host or `http://` loopback URLs (`127.0.0.1`, `localhost`, `::1`), rejecting userinfo, query, fragment, whitespace, control characters, and values exceeding 512 bytes.
- `ParseOAuthCallbackInput(raw, expectedState string) (code, state string, err error)` accepting either a pasted callback URL (checking `?error=`, extracting `code` and `state`, and enforcing `state == expectedState` when `expectedState != ""`) or a bare authorization code string (rejecting empty/whitespace input).
- `RunOAuthPKCEManualLogin(ctx context.Context, cfg OAuthLoginConfig, in io.Reader) (OAuthCredentials, error)` executing RFC 7636 PKCE (`S256`) with `cfg.RedirectURI` (defaulting to `DefaultOAuthRedirectURI`), invoking `cfg.OnAuthURL(authURL)`, reading one line from `in`, parsing and validating `code`/`state` via `ParseOAuthCallbackInput`, and exchanging via `ExchangeOAuthCode`. All error messages MUST scrub PKCE verifiers and codes via `RedactSecrets`.

- **GIVEN** a caller runs `RunOAuthPKCEManualLogin` with `RedirectURI = DefaultOAuthRedirectURI` and pastes `https://shll.ai/oauth/linear/callback/?code=abc&state=<expected>` on `in`
- **WHEN** `state` matches the generated CSRF state
- **THEN** `ExchangeOAuthCode` is called with `client_id`, `code = "abc"`, `redirect_uri = "https://shll.ai/oauth/linear/callback/"`, and the generated PKCE `code_verifier`, returning `OAuthCredentials`
- **GIVEN** the pasted callback URL carries a mismatched `state` or `?error=access_denied`
- **WHEN** `ParseOAuthCallbackInput` runs
- **THEN** it fails closed with a descriptive redacted error and does not call the token endpoint

### Settings Registry (`internal/settings`)

#### R2: `linear.oauth_redirect_uri` Setting
`internal/settings` SHALL add `LinearOAuthRedirectURI string` to `Settings` and register `linear.oauth_redirect_uri` (kind `"string"`, default `""`, category `"connectivity"`, `ui: false`, `live: true`) validated by `linear.ValidateOAuthRedirectURI` (or equivalent strict validation matching R1, ≤ 512 bytes; `null` or empty unsets; malformed YAML values dropped on parse and `400` on apply). `linear.oauth_client_id`'s description SHALL state that empty uses HexoKit's built-in public Linear OAuth app.

- **GIVEN** a client POSTs `{"linear.oauth_redirect_uri": "https://auth.example.com/linear/callback"}` to `/api/settings`
- **WHEN** `settings.ApplyValue` runs
- **THEN** it persists cleanly to `config.yaml`, reads back via `GET /api/settings`, and `null` unsets it cleanly
- **GIVEN** a client POSTs `{"linear.oauth_redirect_uri": "http://example.com/callback"}` (non-loopback HTTP) or a URI with `?query=1`
- **WHEN** `settings.ApplyValue` runs
- **THEN** it is rejected with a validation error (`400`) and nothing is persisted

### Daemon HTTP API (`api/linear_auth.go`)

#### R3: Default Client ID / Redirect URI Precedence & Status Metadata
`api/linear_auth.go` SHALL resolve OAuth `client_id` with precedence: explicit request `client_id` > `LINEAR_OAUTH_CLIENT_ID` > `linear.oauth_client_id` > `linear.DefaultOAuthClientID`, and resolve `redirect_uri` with precedence: explicit request `redirect_uri` > `LINEAR_OAUTH_REDIRECT_URI` > `linear.oauth_redirect_uri` > `linear.DefaultOAuthRedirectURI`. `GET /api/linear/auth/status` SHALL return additive non-secret fields `using_default_oauth_app` (`bool`, `true` when using `DefaultOAuthClientID` without env/setting override) and `oauth_redirect_uri` (`string`, effective resolved redirect URI) alongside `oauth_client_id_configured`. `POST /api/linear/auth/oauth/complete` SHALL use `linear.ParseOAuthCallbackInput` for URL/code extraction and preserve single-use CSRF `state` enforcement.

- **GIVEN** a freshly installed daemon with no `LINEAR_OAUTH_CLIENT_ID`, `LINEAR_OAUTH_REDIRECT_URI`, or `config.yaml` overrides
- **WHEN** a client calls `GET /api/linear/auth/status` and `POST /api/linear/auth/oauth/start`
- **THEN** status reports `oauth_client_id_configured: true`, `using_default_oauth_app: true`, `oauth_redirect_uri: "https://shll.ai/oauth/linear/callback/"`
- **AND** `start` returns an `authorize_url` containing `client_id=d589592c7c30a8d3e8712eee9bd6f70b` and `redirect_uri=https%3A%2F%2Fshll.ai%2Foauth%2Flinear%2Fcallback%2F`
- **GIVEN** an org sets `linear.oauth_client_id` and `linear.oauth_redirect_uri` in settings (or env)
- **WHEN** a client calls `GET /api/linear/auth/status` and `POST /api/linear/auth/oauth/start`
- **THEN** `using_default_oauth_app` is `false` and `start` uses the configured `client_id` and `redirect_uri`

### CLI (`cmd/xk/plan.go`)

#### R4: Zero-Config Copy-Paste `xk plan auth login`
`xk plan auth login` SHALL resolve `client_id` with precedence `--client-id` > `LINEAR_OAUTH_CLIENT_ID` > `linear.oauth_client_id` > `linear.DefaultOAuthClientID`, and resolve `redirect_uri` with precedence `--redirect-uri` > `--port` (loopback `http://127.0.0.1:<port>/callback` when `> 0`) > `LINEAR_OAUTH_REDIRECT_URI` > `linear.oauth_redirect_uri` > `linear.DefaultOAuthRedirectURI`.
- When the resolved `redirect_uri` is non-loopback `https://` (the default `https://shll.ai/oauth/linear/callback/`), `xk plan auth login` SHALL run `RunOAuthPKCEManualLogin`, printing the authorize URL, attempting to open the browser locally only when `!noBrowser` and neither `SSH_CONNECTION` nor `SSH_TTY` is set, prompting for and reading the pasted callback URL or authorization code from `cmd.InOrStdin()`, verifying `state`, exchanging PKCE, discovering org via `Viewer`, and persisting `0600` into `linear-accounts.json`.
- When `--port > 0` or an explicit loopback `--redirect-uri` is provided, `xk plan auth login` SHALL retain the loopback HTTP listener flow (`RunOAuthPKCELogin`).
- Skill documentation (`docs/site/skill/plan.md` synced to `app/backend/cmd/xk/skill/plan.md`) and CLI demo (`app/backend/tests/demo/linear-rationing-oauth.demo`) SHALL reflect the updated default flow.

- **GIVEN** a user runs `xk plan auth login` on a remote VM over SSH with no flags and no `config.yaml` OAuth keys
- **WHEN** they open the printed authorize URL locally, click Copy on `https://shll.ai/oauth/linear/callback/`, and paste the URL into stdin
- **THEN** `xk plan auth login` validates `state`, exchanges the PKCE code directly with Linear, discovers the org via `Viewer`, and saves credentials into `linear-accounts.json` (`0600`) without binding any local port or requiring SSH port-forwarding
- **GIVEN** a user runs `xk plan auth login --port 18765` with an org-private loopback app
- **WHEN** Linear redirects to `http://127.0.0.1:18765/callback`
- **THEN** the loopback listener receives the callback and completes login identically to before

### Web UI (`settings-linear-auth.tsx`)

#### R5: Zero-Config Connect Button, Streamlined Paste Flow & Collapsed Custom OAuth App Toggle
`LinearAuthSettingsCard` (`app/frontend/src/components/settings-linear-auth.tsx`) SHALL:
- Allow clicking **Connect with Linear (OAuth)** immediately with zero prior setup (never gating the primary button behind a Client ID setup form when using the built-in app).
- Upon clicking **Connect with Linear (OAuth)**, call `startLinearOAuth` (passing explicit `client_id`/`redirect_uri` only when the user entered custom overrides), open `authorize_url` in a new browser tab, and immediately display and auto-focus the 2-step **Paste callback URL** panel (*1. Approve HexoKit in Linear → 2. Click Copy on `shll.ai` and paste below*) with Enter submission to `POST /api/linear/auth/oauth/complete`.
- Present `linear.oauth_client_id` and `linear.oauth_redirect_uri` inside a collapsed-by-default **Custom OAuth app** toggle (`linear-oauth-custom-toggle`) so enterprise orgs can still override or reset back to the built-in HexoKit app (`null` unsets).
- Keep the existing `postMessage` listener functional for any custom org app using a direct daemon callback URL and keep **▸ Add Personal API Key** collapsed as the secondary fallback.

- **GIVEN** a user opens Settings → Hosts → Connections on a fresh local or remote HexoKit host (`using_default_oauth_app: true`)
- **WHEN** they view the Linear accounts card
- **THEN** the **Connect with Linear (OAuth)** button is immediately clickable and the Custom OAuth app inputs are collapsed by default
- **WHEN** they click **Connect with Linear (OAuth)**
- **THEN** Linear opens in a new tab and the paste-callback input appears and receives focus, ready to paste the URL from `shll.ai` and complete OAuth
- **WHEN** an enterprise admin opens **Custom OAuth app** and saves a custom Client ID and Redirect URI
- **THEN** both values persist via `commitSetting` (`linear.oauth_client_id`, `linear.oauth_redirect_uri`) and subsequent OAuth starts use the custom overrides

## Tasks

### Phase 1: Core Linear OAuth Substrate & Settings

- [x] T001 Add `DefaultOAuthClientID`, `DefaultOAuthRedirectURI`, `EnvOAuthRedirectURI`, `ValidateOAuthRedirectURI`, `ParseOAuthCallbackInput`, and `RunOAuthPKCEManualLogin` in `app/backend/internal/linear/auth.go` and `app/backend/internal/linear/oauth.go`, with unit tests in `app/backend/internal/linear/oauth_test.go` <!-- R1 -->
- [x] T002 Register `linear.oauth_redirect_uri` (`LinearOAuthRedirectURI`) and update `linear.oauth_client_id` description in `app/backend/internal/settings/settings.go`, updating `app/backend/internal/settings/settings_test.go`, `app/backend/internal/settings/registry_test.go`, and `app/backend/api/settings_test.go` <!-- R2 -->

### Phase 2: Daemon HTTP API & CLI

- [x] T003 Update `app/backend/api/linear_auth.go` for default client_id/redirect_uri precedence, `SetLinearOAuthRedirectURIProvider`, `using_default_oauth_app` + `oauth_redirect_uri` on `GET /api/linear/auth/status`, and shared `ParseOAuthCallbackInput` in `handleLinearOAuthComplete`, updating `app/backend/api/linear_auth_test.go` <!-- R3 -->
- [x] T004 Update `xk plan auth login` in `app/backend/cmd/xk/plan.go` to default to `DefaultOAuthClientID` + `DefaultOAuthRedirectURI` stdin-paste mode (preserving loopback listener when `--port > 0` or loopback `--redirect-uri` is given), update `app/backend/cmd/xk/plan_test.go`, sync `docs/site/skill/plan.md` → `app/backend/cmd/xk/skill/plan.md`, and update `app/backend/tests/demo/linear-rationing-oauth.demo` <!-- R4 -->

### Phase 3: Web UI & Verification

- [x] T005 Update `LinearAuthStatus` in `app/frontend/src/api/client.ts` and `app/frontend/src/api/client.plans.test.ts`, rework `LinearAuthSettingsCard` in `app/frontend/src/components/settings-linear-auth.tsx` (zero-config Connect button, auto-focused 2-step paste panel, collapsed Custom OAuth app disclosure with Client ID + Redirect URI), update `app/frontend/src/components/settings-linear-auth.test.tsx`, and add/verify Playwright demo & e2e coverage <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `DefaultOAuthClientID`, `DefaultOAuthRedirectURI`, `EnvOAuthRedirectURI`, `ValidateOAuthRedirectURI`, `ParseOAuthCallbackInput`, and `RunOAuthPKCEManualLogin` are implemented and covered by unit tests
- [x] A-002 R2: `linear.oauth_redirect_uri` is registered in `internal/settings`, serialized/parsed/validated cleanly, and exposed on `/api/settings`
- [x] A-003 R3: `GET /api/linear/auth/status` returns `oauth_client_id_configured`, `using_default_oauth_app`, and `oauth_redirect_uri`; `POST /api/linear/auth/oauth/start` resolves defaults and overrides in exact precedence order
- [x] A-004 R4: `xk plan auth login` defaults to `DefaultOAuthClientID` + `https://shll.ai/oauth/linear/callback/` stdin-paste login, skips browser launch under SSH/`--no-browser`, and retains loopback mode when `--port > 0` or loopback `--redirect-uri` is passed
- [x] A-005 R5: `LinearAuthSettingsCard` renders an immediately usable Connect button with zero setup, auto-focuses the 2-step paste-callback panel on click, and hides Client ID + Redirect URI overrides under a collapsed Custom OAuth app toggle

### Behavioral Correctness

- [x] A-006 R3: Custom `linear.oauth_client_id` / `linear.oauth_redirect_uri` (or env vars) override the compiled-in defaults and flip `using_default_oauth_app` to `false`
- [x] A-007 R4: `docs/site/skill/plan.md` and `app/backend/cmd/xk/skill/plan.md` are byte-identical (`scripts/sync-skill.sh --check` / skill tests pass)

### Scenario Coverage

- [x] A-008 R1: Unit tests exercise manual PKCE login end-to-end (pasted full callback URL, pasted raw code, mismatched `state`, OAuth `?error=`, and EOF/empty stdin)
- [x] A-009 R5: Frontend unit tests and Playwright E2E/demo verify zero-config OAuth start → paste callback URL → connected org account, plus Custom OAuth app override save/clear

### Edge Cases & Error Handling

- [x] A-010 R1: `ValidateOAuthRedirectURI` rejects non-loopback `http://`, embedded userinfo, query strings, fragments, whitespace/control chars, and values > 512 bytes across both `internal/settings` and `api/linear_auth.go`
- [x] A-011 R1: Error responses from token exchange, manual login, and `/api/linear/auth/oauth/complete` redact PKCE verifiers, authorization codes, and OAuth tokens

### Code Quality

- [x] A-012 Pattern consistency: New Go and TypeScript code follows surrounding conventions (`exec.CommandContext` not applicable here; no god functions; strict type narrowing; no comment narration)
- [x] A-013 No unnecessary duplication: Redirect-URI validation and callback-URL/code parsing are shared in `internal/linear` instead of duplicated across `settings`, `api`, and `cmd/xk`
- [x] A-014 Verification green: `just lint`, `just test-backend`, `just test-demo`, `just test-frontend`, and affected Playwright e2e tests pass

### Security

- [x] A-015 R1: Single-use CSRF `state` verification is enforced for pasted callback URLs in both `RunOAuthPKCEManualLogin` and `POST /api/linear/auth/oauth/complete`, and no `client_secret` is stored or transmitted anywhere

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)

## Deletion Candidates

- `app/backend/internal/linear/oauth.go:302-310` (`IsLoopbackRedirectURI`) — no longer has production callers now that `cmd/xk/plan.go:resolveLinearOAuthRedirectURI` checks `u.Scheme == "http"` on the `*url.URL` returned by `ValidateOAuthRedirectURI` (only unit-tested in `oauth_test.go:336,339`).
- `app/backend/internal/linear/oauth.go:418-452` (`ValidateLoopbackRedirectURI`) — its URL/userinfo/query/fragment/host/port checks now duplicate `ValidateOAuthRedirectURI` + `isLoopbackHost` and can delegate to `ValidateOAuthRedirectURI` plus an `http`-scheme and bind-address check.
- `app/frontend/src/components/settings-linear-auth.tsx:518-524` (`looksLikeURL` branch in `handleCompleteOAuth`) — redundant now that `POST /api/linear/auth/oauth/complete` routes `callback_url` through `linear.ParseOAuthCallbackInput`, which accepts URLs, raw query strings, and bare authorization codes uniformly.
- `app/frontend/tests/e2e/linear-auth.spec.ts:227,314` (`oauthClientIDConfigured: true`) — redundant now that `mockLinearAuth` defaults `oauthClientIDConfigured` to `true` (only `oauthClientIDConfigured: false` in `--before` demo needs to be passed explicitly).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Built-in `DefaultOAuthClientID = "d589592c7c30a8d3e8712eee9bd6f70b"` and `DefaultOAuthRedirectURI = "https://shll.ai/oauth/linear/callback/"` | Locked verbatim in intake from user discussion | S:100 R:95 A:100 D:100 |
| 2 | Certain | Universal 1-click Copy → Paste flow only by default (no automatic 0-click loopback heuristic) | Explicitly locked by user in intake | S:100 R:95 A:100 D:100 |
| 3 | Confident | `internal/settings` validates `linear.oauth_redirect_uri` using `linear.ValidateOAuthRedirectURI` (checking package import graph to ensure no cycle: `internal/linear` does not import `internal/settings`) | Single source of truth for redirect-URI validation across settings, API, and CLI | S:85 R:95 A:95 D:90 |
| 4 | Confident | When a user overrides `linear.oauth_client_id` without setting `linear.oauth_redirect_uri`, `redirect_uri` still defaults to `DefaultOAuthRedirectURI` (`https://shll.ai/oauth/linear/callback/`) rather than deriving per-origin URLs, while explicit `--port` / `redirect_uri` override stays supported | Keeps the resolution precedence flat, predictable, and 100% consistent with the universal Copy → Paste model | S:80 R:95 A:90 D:85 |
| 5 | Confident | In `api/linear_auth.go`, `SetLinearOAuthClientIDProvider` returning `""` still falls back to `DefaultOAuthClientID` unless a dedicated test helper (`SetLinearDefaultOAuthClientID` or passing invalid explicit `client_id`) is used, so production empty settings always get the built-in default | Avoids conflating "setting unset" with "disable default app" while keeping negative validation fully testable | S:80 R:95 A:95 D:90 |

5 assumptions (2 certain, 3 confident, 0 tentative).
