# Intake: Default Linear Public OAuth App & Universal shll.ai Copy-Paste Callback

**Change**: 261230-8qw6-linear-default-oauth-app
**Created**: 2026-12-30

## Origin

Conversational (`/fab-discuss` → `/fab-proceed`). User reported that normal Linear team members in an org where **API key creation = Only owners** could not connect HexoKit to Linear, and specifically needed a flow that works cleanly on remote VMs (such as `aws-01` over Tailscale) without per-VM Callback URL registration or SSH port-forwarding.

> Normal team members aren't able to connect hexokit to linear. What are the correct steps here?
> ...
> the callback URL is local. What about hexokit running on a remote VM ? like you are running on aws-01
> ...
> Lets do this- but with shll.ai domain (we have a shll.ai repo also - that controls that domain). This is so that even "grid" can reuse the same infrastructure. 1,2 and 3. So only one app needs to be created per linear - ever. WIth smart defaults.
> ...
> Lets build only " 1-click Copy → Paste (zero SSH tunnels, zero per-VM registration)" -> there's no need to support 0-click autocomplete.
> ...
> d589592c7c30a8d3e8712eee9bd6f70b

Key decisions locked in conversation:
- Ship ONE compiled-in public PKCE Linear OAuth application (`client_id`: `d589592c7c30a8d3e8712eee9bd6f70b`, Public = ON, Client credentials = OFF, Webhooks = OFF, no `client_secret`) so normal members in any Linear workspace can connect out of the box with zero org admin setup and with `API key creation` still restricted to owners.
- Use `https://shll.ai/oauth/linear/callback/` (trailing slash, matching GitHub Pages `dist/oauth/linear/callback/index.html` with HTTP 200 and zero redirects; built in parallel in `sahil87/shll.ai`) as the universal default OAuth redirect URI across HexoKit Web UI, Desktop Shell, and CLI (and reusable by Grid).
- Build **only** the universal 1-click Copy → Paste flow by default (no 0-click loopback autocomplete heuristics needed — eliminates loopback port collisions, per-VM Tailscale Callback URL registration, SSH `-L` tunnels, and Desktop Shell `window.opener` differences).
- Keep full org-private override support via `linear.oauth_client_id` / `LINEAR_OAUTH_CLIENT_ID` and a new `linear.oauth_redirect_uri` / `LINEAR_OAUTH_REDIRECT_URI` setting so strict orgs can still run a private Linear OAuth app.

## Why

1. **Normal team members are completely locked out today.** In Linear orgs with `API key creation = Only owners`, members cannot create Personal API keys (`lin_api_...`), and HexoKit currently ships with `linear.oauth_client_id = ""`, requiring every org to create and configure its own OAuth app before the OAuth button even works.
2. **Remote VMs (`aws-01`, Tailscale hosts, ephemeral devboxes) fail Linear's exact-match Redirect URI check.** Today `POST /api/linear/auth/oauth/start` derives `redirect_uri` from the daemon's request origin (`https://<host>.<tailnet>.ts.net/api/linear/auth/oauth/callback`), and the frontend exposes no redirect-URI override. Unless an admin pre-registers every VM's unique hostname in Linear, Linear rejects the authorize request before login — so the user never even reaches the existing paste-callback box.
3. **CLI OAuth on remote VMs requires SSH port-forwarding.** `xk plan auth login` currently insists on binding a loopback TCP listener (`127.0.0.1:<port>/callback`) and rejects `https://` redirect URIs via `ValidateLoopbackRedirectURI`, forcing SSH `-L` tunnels on remote VMs.
4. **Why Copy → Paste on `https://shll.ai/oauth/linear/callback/` over alternatives:**
   - Rejected registering per-VM Tailscale URLs in Linear (unbounded admin toil as teammates spin up VMs).
   - Rejected auto-redirecting from `shll.ai` to an encoded target origin in `state` (open-redirect / authorization-code theft vector; breaks across Electron system browser and headless SSH).
   - Rejected maintaining a separate 0-click loopback path for `localhost:6123` / `127.0.0.1:18765` (user explicitly chose one universal 1-click Copy → Paste flow to minimize moving parts and avoid local-daemon port collisions).

## What Changes

### 1. Built-in Public PKCE Defaults & Validation (`app/backend/internal/linear/`)
- Add constants in `app/backend/internal/linear/oauth.go` and `auth.go`:
  - `DefaultOAuthClientID = "d589592c7c30a8d3e8712eee9bd6f70b"`
  - `DefaultOAuthRedirectURI = "https://shll.ai/oauth/linear/callback/"`
  - `EnvOAuthRedirectURI = "LINEAR_OAUTH_REDIRECT_URI"`
- Add a shared redirect-URI validator (`ValidateOAuthRedirectURI(raw string) (*url.URL, error)`) accepting `https://` (any valid host) or loopback `http://` (`127.0.0.1`, `localhost`, `::1`), with no userinfo, query, fragment, whitespace, or control chars (reused by `internal/settings`, `api/linear_auth.go`, and `cmd/xk/plan.go`).
- Add a helper (`ParseOAuthCallbackInput(raw, expectedState string) (code, state string, err error)`) that accepts either a full pasted callback URL (`https://shll.ai/oauth/linear/callback/?code=…&state=…`, checking `?error=` and verifying `state == expectedState` when `expectedState != ""`) or a raw authorization code string, so Web UI and CLI share identical parsing and error handling.
- Add `RunOAuthPKCEManualLogin(ctx, cfg, in io.Reader)` (or support manual paste in `RunOAuthPKCELogin` when `RedirectURI` is non-loopback `https://` or `Manual: true`) that generates PKCE (`S256`) + CSRF `state`, calls `OnAuthURL(authURL)`, reads the pasted callback URL or code from `in`, validates `state`, and exchanges the code via `ExchangeOAuthCode`. Retain loopback listener mode when `--port > 0` or an explicit loopback `--redirect-uri` is provided.

### 2. Settings Registry (`app/backend/internal/settings/`)
- Add `LinearOAuthRedirectURI string` to `Settings` and register `linear.oauth_redirect_uri` (kind `"string"`, default `""`, category `"connectivity"`, `ui: false`, `live: true`) right beside `linear.oauth_client_id`.
- Validate via a non-empty validator matching `ValidateOAuthRedirectURI` (max 512 bytes, `https://` or loopback `http://`, no whitespace/control chars, no userinfo/query/fragment).
- Update `linear.oauth_client_id` description to reflect that empty uses HexoKit's built-in public Linear OAuth app.

### 3. Daemon HTTP API (`app/backend/api/linear_auth.go`)
- Update `resolveLinearOAuthClientID(override)`:
  - Precedence: explicit `override` > `LINEAR_OAUTH_CLIENT_ID` > `oauthClientIDFn` / `settings.Load().LinearOAuthClientID` > `linear.DefaultOAuthClientID`.
  - Keep a test hook (`SetLinearOAuthClientIDProvider`) cleanly testable: if a test provider explicitly returns a value it overrides settings, and add a helper or keep `defaultOAuthClientID` overridable for negative tests if needed.
- Add `resolveLinearOAuthRedirectURI(r, override)` (with `SetLinearOAuthRedirectURIProvider` test hook):
  - Precedence: explicit `override` > `LINEAR_OAUTH_REDIRECT_URI` > `settings.Load().LinearOAuthRedirectURI` > `linear.DefaultOAuthRedirectURI` (`https://shll.ai/oauth/linear/callback/`).
  - Validate the resolved URI with `linear.ValidateOAuthRedirectURI`.
- Extend `GET /api/linear/auth/status` (`linearAuthStatusResponse`) with non-secret metadata:
  - `oauth_client_id_configured: bool` (`true` whenever resolved client ID is non-empty, so `true` out of the box)
  - `using_default_oauth_app: bool` (`true` when using `linear.DefaultOAuthClientID` and no custom `client_id` override is set)
  - `oauth_redirect_uri: string` (the resolved effective redirect URI, e.g. `https://shll.ai/oauth/linear/callback/`)
- Keep `POST /api/linear/auth/oauth/start`, `POST /api/linear/auth/oauth/complete`, and `GET /api/linear/auth/oauth/callback` working cleanly; `complete` continues to accept `{ callback_url, state? }` or `{ state, code }` and verifies single-use `state` against `pendingOAuth`.

### 4. Web UI (`app/frontend/src/components/settings-linear-auth.tsx`, `app/frontend/src/api/client.ts`)
- Update `LinearAuthStatus` TypeScript interface with optional `using_default_oauth_app?: boolean` and `oauth_redirect_uri?: string`.
- Make **Connect with Linear (OAuth)** work immediately with zero configuration:
  - Never block the user with a Client ID setup prompt by default.
  - Clicking **Connect with Linear (OAuth)** calls `startLinearOAuth()` (passing custom `client_id`/`redirect_uri` only if the user edited them in the advanced panel), opens Linear in a new browser tab (`window.open(res.authorize_url, "_blank", "noopener,noreferrer")`), and immediately displays + auto-focuses the streamlined 2-step paste panel:
    1. Approve HexoKit in Linear (`Open Linear authorization ↗`)
    2. Click **Copy callback URL** on `shll.ai` and paste it below → **Complete OAuth** (with Enter submit).
  - When a user pastes a callback URL into the input, preserve clear validation and success feedback (`Connected <Org> via OAuth.`).
- Replace the always-visible Client ID box with a collapsed-by-default **Custom OAuth app** toggle (`linear-oauth-custom-toggle`) exposing both:
  - **Linear OAuth Client ID** (`linear.oauth_client_id`, blank = built-in HexoKit app)
  - **Linear OAuth Redirect URI** (`linear.oauth_redirect_uri`, blank = `https://shll.ai/oauth/linear/callback/`)
  - Showing clearly when the built-in HexoKit OAuth app vs. a custom org app is active.
- Keep **▸ Add Personal API Key** collapsed below as the secondary option.
- Keep the existing `postMessage` listener intact for any custom org app using a direct daemon callback URL.

### 5. CLI (`app/backend/cmd/xk/plan.go`)
- Update `resolveLinearOAuthClientID(flagVal)` to fall back to `linear.DefaultOAuthClientID` (`d589592c7c30a8d3e8712eee9bd6f70b`).
- Add `resolveLinearOAuthRedirectURI(flagVal, port)` with precedence: `--redirect-uri` > `LINEAR_OAUTH_REDIRECT_URI` > `linear.oauth_redirect_uri` > (loopback `127.0.0.1:<port>/callback` if `--port > 0`, else `linear.DefaultOAuthRedirectURI`).
- Update `xk plan auth login`:
  - Default flow uses `https://shll.ai/oauth/linear/callback/` (manual paste mode): prints the Linear authorize URL, attempts to open the browser locally unless `--no-browser` or SSH (`SSH_CONNECTION` / `SSH_TTY` set), prompts on stderr/stdout for the pasted callback URL or code read from `cmd.InOrStdin()`, validates `state`, exchanges PKCE, discovers org via `Viewer`, and persists into `linear-accounts.json` (`0600`).
  - If `--port > 0` or an explicit loopback `--redirect-uri` (`http://127.0.0.1:...` / `http://localhost:...`) is passed, run the existing loopback HTTP listener flow (`RunOAuthPKCELogin`).
  - Keep `--json` working cleanly (in `--json` mode, emits the structured JSON envelope after reading the callback URL/code from stdin or loopback, or returns a clear usage error if stdin is empty/EOF without a callback).
- Update help text and `app/backend/cmd/xk/skill/plan.md` + `docs/site/skill/plan.md` (and `scripts/sync-skill.sh` check) + `app/backend/tests/demo/linear-rationing-oauth.demo` if its output changes.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document built-in default Linear Public OAuth app (`DefaultOAuthClientID`, `DefaultOAuthRedirectURI = https://shll.ai/oauth/linear/callback/`), `linear.oauth_redirect_uri` / `LINEAR_OAUTH_REDIRECT_URI` override precedence, universal copy-paste UI & CLI login flow, and loopback opt-in via `--port` / loopback `--redirect-uri`.
- `hexokit/configuration`: (modify) Add `linear.oauth_redirect_uri` to the settings registry table and update `linear.oauth_client_id` description (empty falls back to built-in HexoKit public OAuth app).
- `hexokit/api-and-sockets`: (modify) Document new non-secret fields on `GET /api/linear/auth/status` (`using_default_oauth_app`, `oauth_redirect_uri`) and updated default `redirect_uri` resolution on `POST /api/linear/auth/oauth/start`.
- `hexokit/ui/dialogs-and-state`: (modify) Note zero-config Linear OAuth connect card with immediate 2-step `shll.ai` copy-paste completion and collapsed Custom OAuth app override disclosure.

## Impact

- Backend:
  - `app/backend/internal/linear/auth.go`, `oauth.go`, `oauth_test.go`, `auth_test.go`
  - `app/backend/internal/settings/settings.go`, `settings_test.go`, `registry_test.go`
  - `app/backend/api/linear_auth.go`, `linear_auth_test.go`, `settings_test.go`
  - `app/backend/cmd/xk/plan.go`, `plan_test.go`, `skill/plan.md`, `docs/site/skill/plan.md`
  - `app/backend/tests/demo/linear-rationing-oauth.demo` (check transcript expectations)
- Frontend:
  - `app/frontend/src/api/client.ts`, `client.plans.test.ts`
  - `app/frontend/src/components/settings-linear-auth.tsx`, `settings-linear-auth.test.tsx`
- Verification:
  - Backend unit tests (`just test-backend`), lint (`just lint`), CLI demo (`just test-demo`), frontend unit tests (`just test-frontend`), and Playwright E2E + `just demo` PR evidence recording (web desktop + mobile + CLI transcript).

## Open Questions

None — all design decisions were resolved during discussion.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Default public Linear OAuth Client ID is `d589592c7c30a8d3e8712eee9bd6f70b` | Explicitly created and provided by user in discussion | S:100 R:95 A:100 D:100 |
| 2 | Certain | Default universal OAuth Redirect URI is `https://shll.ai/oauth/linear/callback/` with 1-click Copy → Paste everywhere (no 0-click loopback autocomplete default) | Explicitly requested by user ("build only 1-click Copy → Paste", trailing slash registered in Linear and built in `sahil87/shll.ai`) | S:100 R:95 A:100 D:100 |
| 3 | Certain | Override precedence for both `client_id` and `redirect_uri` is explicit flag/body > env (`LINEAR_OAUTH_CLIENT_ID` / `LINEAR_OAUTH_REDIRECT_URI`) > `config.yaml` (`linear.oauth_client_id` / `linear.oauth_redirect_uri`) > compiled-in default | Matches Constitution IV override layering and existing `linear.oauth_client_id` contract | S:90 R:95 A:100 D:95 |
| 4 | Confident | Keep loopback listener mode in `xk plan auth login` only when `--port > 0` or an explicit loopback `--redirect-uri` is passed, while defaulting bare `xk plan auth login` to the `https://shll.ai/oauth/linear/callback/` stdin-paste flow | Preserves backward compatibility for org-private loopback setups while making default CLI auth work identically locally and over SSH without port forwarding | S:80 R:90 A:90 D:85 |
| 5 | Confident | Custom org OAuth overrides (`linear.oauth_client_id` and `linear.oauth_redirect_uri`) sit behind a collapsed "Custom OAuth app" toggle in Settings → Hosts → Connections, and `GET /api/linear/auth/status` returns `using_default_oauth_app` + `oauth_redirect_uri` | Keeps default UX zero-config (one Connect button) while retaining full admin override power for enterprise orgs | S:80 R:90 A:90 D:85 |
| 6 | Confident | Existing unit tests asserting empty-default `oauth_client_id_configured: false` are updated to either test the built-in default or inject an empty test override where negative validation is tested | Built-in default intentionally makes OAuth ready out of the box; negative validation remains covered via explicit empty/invalid overrides | S:75 R:95 A:95 D:90 |

6 assumptions (3 certain, 3 confident, 0 tentative, 0 unresolved).
