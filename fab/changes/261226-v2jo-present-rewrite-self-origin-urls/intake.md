# Intake: Rewrite self-origin canonical URLs to same-origin paths in xk present

**Change**: 261226-v2jo-present-rewrite-self-origin-urls
**Created**: 2026-12-26

## Origin

> Issue Brief: SHL-28 — Build: Rewrite self-origin canonical URLs to same-origin paths in xk present
> Plan: Host-Level Unified Operator (7ecdbd410aff)
> Issue URL: https://linear.app/shllai/issue/SHL-28/build-rewrite-self-origin-canonical-urls-to-same-origin-paths-in-xk
>
> Fix the loopback 403 hit when an agent passes this host's own canonical Tailscale HTTPS URL (from `xk whoami -q`, as instructed by `xk skill plan`) to `xk present` / `xk tab web add`:
>
> * When normalizing a web-tab URL in `xk present` / `xk tab web add` (and frontend web-tab rendering if needed), detect self-origin URLs using the existing `IsSelf` / canonical-origin resolution (matching `internal/tabaddr` / daemon `tailscale` origin, just as `http://127.0.0.1:<port>/...` is already normalized).
> * Rewrite matching self-origin URLs (e.g. `https://hk-mac-mini.bat-ordinal.ts.net/plan/<slugId>`) to same-origin relative paths (`/plan/<slugId>`, preserving query and fragment) so local viewers on tagged Tailscale nodes never loop out over Tailscale and hit a 403.
> * Non-self remote host URLs continue to open as external URLs unchanged.
> * Add unit tests covering loopback, self canonical Tailscale URL (with path/query/fragment), and remote peer URLs.

One-shot invocation via `/fab-new` from the SHL-28 issue brief. Completion requires 1 scoped PR referencing `SHL-28` (`(SHL-28)` in PR title and `Closes SHL-28` in PR body) and a concise `<10`-line `## Result` handoff via `xk plan result SHL-28 "..."`.

## Why

`xk skill plan` instructs agents to derive `<origin>` at use-time from `xk whoami -q` (the host's canonical Tailscale HTTPS URL, e.g. `https://hk-mac-mini.bat-ordinal.ts.net`) when building UI links such as `<origin>/plan/<slugId>` or `<origin>/<workspace>?plan=queue`. When an agent passes that URL to `xk present` or `xk tab web add`, four gaps cause it to be stored and loaded as an external absolute URL instead of a same-origin relative path:

1. **CLI omits canonical and alias origins**: `app/backend/cmd/xk/present.go` and `app/backend/cmd/xk/tab_web.go` call `present.ParseTargetWithOrigins(arg, cwd, []string{resolveOrigin(ctx)})`, passing only the local loopback bind origin (e.g. `http://127.0.0.1:6123`). They pass neither loopback aliases (`localhost`, `[::1]`) nor the daemon's canonical Tailscale HTTPS origin (`resolveLocalHostIdentity(ctx).canonicalURL`).
2. **Daemon HTTP endpoints omit canonical and local self origins**: `app/backend/api/windows_web.go` (`POST /api/windows/{windowId}/web`) and `app/backend/api/open_url.go` (`POST /api/windows/{windowId}/open-url`) call `present.ParseTargetWithOrigins` with only `[]string{requestOrigin(r)}`. When a local viewer on `http://127.0.0.1:6123` submits or `xk browse`-es this host's canonical `https://<node>.ts.net/...` URL, `requestOrigin(r)` does not match.
3. **Origin matching lacks normalization and drops `#fragment`**: `internal/present/present.go`'s `matchesOrigin` compares raw `target.Host == origin.Host` without stripping default ports (`:443`/`:80`) or using `internal/hosts.IsSelf`, and `KindSiteRelative` builds `PathQuery` via `u.RequestURI()`, which strips `#fragment` (losing hash routes/anchors).
4. **Frontend web-tile rendering does not normalize self-origin canonical URLs**: `app/frontend/src/lib/web-url.ts` (`toProxySrc`, `toNativeSrc`, `classifyAddress`) only rewrites loopback URLs (`localhost`/`127.0.0.1`/`[::1]`). If a self-origin canonical URL is already stored in `@rk_win_web_<n>` or pasted into the address bar, `WebFrameIframe` classifies it as `"external"`, triggers an outbound daemon `checkFrame(url)` probe against the host's own `.ts.net` URL, and loads the absolute `.ts.net` URL directly in the iframe/guest.

**Consequence**: On tagged Tailscale nodes, a local viewer (browser or Electron shell) loading its own `https://<node>.ts.net/...` URL loops out over Tailscale and hits a **403** (Tailscale WhoIs / ACL rejection on self-loopback over tailnet). Rewriting matching self-origin URLs to root-relative paths (`/plan/<slugId>?query#fragment`) matches how `http://127.0.0.1:<port>/...` is already normalized, keeps viewers same-origin across local loopback, Tailscale HTTPS, and Electron `direct`/`proxy` modes, and leaves non-self remote peer URLs completely untouched as external URLs.

## What Changes

### 1. `internal/present` — `hosts.IsSelf` matching and fragment preservation

In `app/backend/internal/present/present.go`:

- Import `hexokit/internal/hosts` (pure leaf package — zero import cycles).
- Accept HTTP(S) URLs case-insensitively on scheme (`strings.HasPrefix(strings.ToLower(arg), "http://") || strings.HasPrefix(strings.ToLower(arg), "https://")`).
- Replace `matchesOrigin(u, origins)` with `hosts.IsSelf(arg, "", "", origins)` so origin comparison normalizes scheme and host casing, strips default ports (`:80` for `http`, `:443` for `https`), brackets IPv6 literals, and rejects credentials or control characters.
- Preserve both query and fragment when constructing the relative path+query+fragment for `KindSiteRelative` (and `KindLocalURL` for parity with frontend `toProxySrc` and `api/open_url.go`):
  ```go
  pathQuery := u.RequestURI()
  if pathQuery == "" || pathQuery[0] != '/' {
      pathQuery = "/" + pathQuery
  }
  if u.Fragment != "" {
      pathQuery += "#" + u.EscapedFragment()
  }
  ```
- Concrete behavior matrix:
  - `https://hk-mac-mini.bat-ordinal.ts.net/plan/7ecdbd410aff` (with self canonical origin `https://hk-mac-mini.bat-ordinal.ts.net`) → `KindSiteRelative`, URL `/plan/7ecdbd410aff`, `NeedsProbe() == false`, `NeedsRoot() == false`.
  - `https://HK-MAC-MINI.bat-ordinal.ts.net:443/plan/7ecdbd410aff?tab=graph&filter=ready#SHL-28` → `KindSiteRelative`, URL `/plan/7ecdbd410aff?tab=graph&filter=ready#SHL-28`.
  - `https://hk-mac-mini.bat-ordinal.ts.net` → `KindSiteRelative`, URL `/`.
  - `http://127.0.0.1:6123/plan/7ecdbd410aff?a=1#frag` or `http://localhost:6123/plan/7ecdbd410aff#frag` (with local self origins for `:6123`) → `KindSiteRelative`, URL `/plan/7ecdbd410aff?a=1#frag` (precedes localhost proxy rule, no port probe).
  - `http://127.0.0.1:5173/app?x=1#top` (mismatched loopback port when daemon is on `:6123`) → `KindLocalURL`, URL `/proxy/5173/app?x=1#top`, `NeedsProbe() == true`.
  - `https://hk-peer.bat-ordinal.ts.net/plan/7ecdbd410aff?tab=graph#SHL-28` (non-self remote peer) → `KindExternalURL`, verbatim `https://hk-peer.bat-ordinal.ts.net/plan/7ecdbd410aff?tab=graph#SHL-28`.
- Update `TestParseTargetWithOrigins_siteRelative` in `app/backend/internal/present/present_test.go` (updating the existing `"matching https origin is site-relative"` assertion for `https://example.test/docs/start#section` from `"/docs/start"` to `"/docs/start#section"`) and add cases for canonical Tailscale HTTPS origin (path, query, fragment, explicit `:443`, mixed case, root-only), loopback aliases, mismatched loopback port proxying, and non-self remote peer URLs.

### 2. CLI `xk present` and `xk tab web add` — canonical + loopback self-origin resolution

In `app/backend/cmd/xk/present.go` and `app/backend/cmd/xk/tab_web.go`:

- Add a shared helper `resolvePresentSelfOrigins(ctx context.Context, arg string) []string`:
  - Fast-path: if `arg` is not an `http://` or `https://` URL (case-insensitive), return `nil` immediately so file, directory, and `:PORT` targets incur zero `/api/health` probe overhead and work identically when the daemon is stopped.
  - Otherwise, call `self := resolveLocalHostIdentity(ctx)` (the existing canonical-origin + local-origin resolver shared by `target_resolve.go`, `tab_url.go`, and `origin.go`). Collect `origins := append([]string(nil), self.selfOrigins...)` (which contains `resolveOrigin(ctx)` plus its `127.0.0.1`, `localhost`, and `[::1]` loopback aliases on the same port) and append `self.canonicalURL` when non-empty.
  - Offline / local-only fallback: when `/api/health` is unreachable or returns empty `canonicalUrl`, `self.selfOrigins` still matches loopback self URLs with no error.
- Replace `[]string{resolveOrigin(ctx)}` with `resolvePresentSelfOrigins(ctx, arg)` in both `runPresent` (`present.go`) and `runTabWebAdd` (`tab_web.go`).
- Update `present.go` Long help text and `app/backend/cmd/xk/skill/display.md` to document that canonical URLs (`$(xk whoami -q)/path`) rewrite to `/path` alongside `$(xk url)/path`.
- Stub `targetSelfHealthFn` in `installPresentFakes` (`app/backend/cmd/xk/present_test.go`) so unit tests never probe an ambient local daemon, and add unit tests in `present_test.go` and `tab_test.go` covering:
  - Loopback self URL (`http://127.0.0.1:<port>/...` and `http://localhost:<port>/...`) rewritten to same-origin path with query/fragment and zero port probe.
  - Self canonical Tailscale URL (`https://hk-mac-mini.bat-ordinal.ts.net/plan/<slugId>?tab=graph#frag`) rewritten to `/plan/<slugId>?tab=graph#frag` in both `xk present` (stdout + stored slot) and `xk tab web add` (stderr `url:` + `--json` receipt + stored slot).
  - Non-self remote peer Tailscale URL (`https://hk-peer.bat-ordinal.ts.net/plan/<slugId>`) preserved verbatim as an external URL.
  - Non-URL targets (`./file.html`, `:5173`) never invoke `targetSelfHealthFn`.

### 3. Daemon HTTP API — `POST /api/windows/{windowId}/web` and `POST /api/windows/{windowId}/open-url`

In `app/backend/api/hosts.go`, `app/backend/api/windows_web.go`, and `app/backend/api/open_url.go`:

- Add a `Server` helper `s.webTargetOrigins(r *http.Request) []string` combining `requestOrigin(r)`, `s.canonicalURL()` (when non-empty), and `s.selfOrigins()`.
- Pass `s.webTargetOrigins(r)` to `present.ParseTargetWithOrigins` in both:
  - `handleWindowWebAdd` (`app/backend/api/windows_web.go`)
  - `handleOpenURL` (`app/backend/api/open_url.go`)
- In `app/backend/api/open_url.go`'s `restoreBrowserURLParts(webURL string, original *url.URL) string`: guard against duplicate fragment appending (`if original.Fragment != "" && !strings.Contains(webURL, "#")`), so `KindSiteRelative` / `KindLocalURL` URLs that already carry their fragment from `present` are never double-fragmented while `file://` URLs continue restoring their fragment onto `/present/...?v=...`.
- Add unit tests in `app/backend/api/windows_web_test.go` and `app/backend/api/open_url_test.go` verifying self canonical Tailscale URLs rewrite to same-origin relative paths (preserving query and fragment) even on a `http://127.0.0.1:<port>` inbound request, while remote peer URLs stay verbatim.

### 4. Frontend web-tab URL normalization & rendering

In `app/frontend/src/lib/web-url.ts`, `app/frontend/src/components/web-frame-iframe.tsx`, `app/frontend/src/components/web-frame-native.tsx`, and `app/frontend/src/components/iframe-window.tsx`:

- Add a pure helper in `app/frontend/src/lib/web-url.ts`:
  ```ts
  export function rewriteSelfOriginUrl(
    url: string,
    selfOrigins?: ReadonlyArray<string | null | undefined>,
  ): string
  ```
  - Normalizes each non-empty origin in `selfOrigins` via `normalizeTabOrigin` (from `./tab-ref` — lowercases scheme/host, strips default `:80`/`:443`, strips path/query/fragment).
  - Parses `url` as an absolute `http:`/`https:` URL; if its normalized origin matches any entry in `selfOrigins`, returns `${parsed.pathname}${parsed.search}${parsed.hash}` (preserving path, query, and fragment).
  - Non-matching origins, relative paths, and unparseable strings return `url` unchanged. Never throws.
- Wire `selfOrigins` from `useTabLinkContext()` (`[canonicalUrl, windowOrigin]`) into web-tab rendering and submission:
  - **`WebFrameIframe`** (`web-frame-iframe.tsx`): resolve `const effectiveUrl = rewriteSelfOriginUrl(url, selfOrigins)` for `classifyAddress(effectiveUrl)`, `proxyPortOf(effectiveUrl)`, and `<iframe src={toProxySrc(effectiveUrl)}>`. This ensures already-stored self-origin canonical URLs do not classify as `"external"`, never trigger an outbound `checkFrame(url)` probe over Tailscale, and load same-origin in the iframe. Keep `registerHandle` / `onState` / `onLoad` keyed on the raw `url` prop so tab-family identity and unmount destroy guards stay untouched.
  - **`WebFrameNative`** (`web-frame-native.tsx`): resolve `const effectiveUrl = rewriteSelfOriginUrl(url, selfOrigins)` before calling `toNativeSrc(effectiveUrl, mode, daemonOrigin)` so native Electron guests resolve self-origin canonical URLs against `daemonOrigin` (in `proxy` mode) or `window.location.origin` (in `direct` mode) instead of looping out over Tailscale. Pass `selfOrigins` (or canonical origin) into `toTrackedLocation` so guest navigation back to the host's canonical URL tracks as a relative path.
  - **`IframeWindow`** (`iframe-window.tsx`): rewrite `route.url` via `rewriteSelfOriginUrl(route.url, selfOrigins)` before `onWriteUrl` in `handleSubmit`'s write lane (so pasting a self-origin canonical URL into the address bar persists the same-origin path), and pass the rewritten display URL to `classifyAddress` / `displayForm` / `webKindChip` / `webTabTitle` so legacy-stored self-origin URLs render cleanly as same-origin paths rather than `external` chips.
- Add Vitest unit tests in `app/frontend/src/lib/web-url.test.ts` (and component tests for `web-frame-iframe` / `web-frame-native` / `iframe-window`) covering loopback, self canonical Tailscale URLs (with path, query, fragment, `:443`, mixed case), and non-self remote peer URLs remaining external.

## Affected Memory

- `hexokit/architecture/cli`: (modify) Update `present` and `tab web add` self-origin resolution (`resolveLocalHostIdentity` + `hosts.IsSelf` including canonical Tailscale HTTPS origin, query+fragment preservation, non-URL fast-path) and the "Same-origin present targets use site-relative slot URLs" design decision.
- `hexokit/api-and-sockets`: (modify) Document that `POST /api/windows/{windowId}/web` and `POST /api/windows/{windowId}/open-url` match self-origin targets against `requestOrigin`, `canonicalURL`, and `selfOrigins` via `hosts.IsSelf`.
- `hexokit/ui/lenses-and-layout`: (modify) Document `rewriteSelfOriginUrl` in `lib/web-url.ts` and its integration in `WebFrameIframe`, `WebFrameNative`, and `IframeWindow` so stored or pasted self-origin canonical URLs load same-origin without looping over Tailscale.

## Impact

- **Backend packages**:
  - `app/backend/internal/present/present.go`, `app/backend/internal/present/present_test.go`
  - `app/backend/cmd/xk/present.go`, `app/backend/cmd/xk/tab_web.go`, `app/backend/cmd/xk/present_test.go`, `app/backend/cmd/xk/tab_test.go`, `app/backend/cmd/xk/skill/display.md`
  - `app/backend/api/hosts.go`, `app/backend/api/windows_web.go`, `app/backend/api/open_url.go`, `app/backend/api/windows_web_test.go`, `app/backend/api/open_url_test.go`
- **Frontend**:
  - `app/frontend/src/lib/web-url.ts`, `app/frontend/src/lib/web-url.test.ts`
  - `app/frontend/src/components/web-frame-iframe.tsx`, `app/frontend/src/components/web-frame-native.tsx`, `app/frontend/src/components/iframe-window.tsx` (and colocated `.test.tsx` suites)
- **No schema / route / dependency changes**: tmux option format (`@rk_win_web_<n>`) already accepts root-relative paths with query and fragment (`validate.ValidateWebTabURL` passes them); `internal/hosts` is already a leaf package; `app/desktop/src/` is untouched.
- **Verification**: `just test-backend`, `just test-frontend`, `just lint`, plus PR evidence per Constitution § PR Evidence for the changed `xk present` stdout behavior and web-tile rendering.

## Open Questions

None.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use `hosts.IsSelf` (`internal/hosts`) inside `internal/present` for self-origin matching | `internal/hosts` is a pure leaf package explicitly built for cycle-free reuse across CLI/API/internal, and the brief specifies using existing `IsSelf` / canonical-origin resolution | S:90 R:90 A:95 D:95 |
| 2 | Certain | Reuse `resolveLocalHostIdentity(ctx)` in `cmd/xk` (`present.go`, `tab_web.go`) and `Server.canonicalURL()` + `Server.selfOrigins()` in `api/` (`windows_web.go`, `open_url.go`) | Matches existing `IsSelf` / canonical-origin plumbing in `target_resolve.go`, `tab_url.go`, `api/hosts.go`, and `api/push.go`, degrading cleanly to local origins when offline | S:90 R:90 A:95 D:90 |
| 3 | Certain | Skip `/api/health` probing in `xk present` and `xk tab web add` for non-HTTP(S) targets (`file`, `dir`, `:PORT`) | Non-URL targets never consult `origins`; guarding avoids unnecessary daemon probes on offline or local file/port presents with zero behavior change for URLs | S:70 R:95 A:90 D:90 |
| 4 | Certain | Preserve `#fragment` on both `KindSiteRelative` and `KindLocalURL` in `internal/present` and guard `api/open_url.go`'s `restoreBrowserURLParts` against double-appending `#` | Brief explicitly requires preserving query and fragment for rewritten self-origin URLs; extending to `KindLocalURL` aligns backend with frontend `toProxySrc` and `open_url.go` while preventing duplicate `#fragment` suffixes | S:80 R:90 A:90 D:80 |
| 5 | Certain | Normalize self-origin canonical URLs on the frontend via `rewriteSelfOriginUrl` in `lib/web-url.ts`, wired into `WebFrameIframe`, `WebFrameNative`, and `IframeWindow` using `useTabLinkContext()` | Brief calls out frontend web-tab rendering if needed; normalizing at render and address-bar write prevents already-stored or pasted self-origin canonical URLs from firing `checkFrame` or looping out over Tailscale, while leaving remote peer URLs external | S:75 R:85 A:85 D:80 |

5 assumptions (5 certain, 0 confident, 0 tentative, 0 unresolved).
