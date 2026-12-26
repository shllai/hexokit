# Plan: Rewrite self-origin canonical URLs to same-origin paths in xk present

**Change**: 261226-v2jo-present-rewrite-self-origin-urls
**Intake**: `intake.md`

## Requirements

### Backend Present Resolution: Self-Origin Normalization

#### R1: Normalized Self-Origin Matching via `hosts.IsSelf`
`internal/present.ParseTargetWithOrigins` SHALL detect HTTP(S) targets matching any supplied self origin using `hosts.IsSelf` (normalizing scheme and host casing, stripping default `:80`/`:443` ports, bracketing IPv6 literals, and rejecting userinfo/control characters), and SHALL classify matching URLs as `KindSiteRelative` ahead of the localhost proxy rule.

- **GIVEN** `origins` contains `http://127.0.0.1:6123`, `http://localhost:6123`, and `https://hk-mac-mini.bat-ordinal.ts.net`
- **WHEN** `ParseTargetWithOrigins` parses `https://HK-MAC-MINI.bat-ordinal.ts.net:443/plan/7ecdbd410aff`
- **THEN** it returns `KindSiteRelative` with URL `/plan/7ecdbd410aff`, `NeedsProbe() == false`, and `NeedsRoot() == false`
- **AND** `https://hk-peer.bat-ordinal.ts.net/plan/7ecdbd410aff` returns `KindExternalURL` verbatim unchanged
- **AND** `http://127.0.0.1:5173/app` (non-self loopback port) still returns `KindLocalURL` with URL `/proxy/5173/app` and `NeedsProbe() == true`

#### R2: Preserve Query and Fragment on Rewritten Relative URLs
When `ParseTargetWithOrigins` rewrites a URL to `KindSiteRelative` (or `KindLocalURL`), it SHALL preserve the URL's path, query string, and `#fragment` (using `u.EscapedFragment()` when `u.Fragment != ""`), defaulting an empty path to `/`.

- **GIVEN** a matching self origin `https://hk-mac-mini.bat-ordinal.ts.net`
- **WHEN** `ParseTargetWithOrigins` parses `https://hk-mac-mini.bat-ordinal.ts.net/plan/7ecdbd410aff?tab=graph&filter=ready#SHL-28`
- **THEN** `Target.URL(...)` returns `/plan/7ecdbd410aff?tab=graph&filter=ready#SHL-28`
- **AND** `https://hk-mac-mini.bat-ordinal.ts.net` (empty path) returns `/`
- **AND** `http://127.0.0.1:5173/app?x=1#top` (mismatched loopback port) returns `/proxy/5173/app?x=1#top`

### CLI & Daemon API: Self-Origin Resolution Wiring

#### R3: `xk present` and `xk tab web add` Resolve Canonical and Local Self Origins
`xk present` and `xk tab web add` SHALL pass this host's local self origins (`127.0.0.1`, `localhost`, `[::1]` on the resolved bind port) AND canonical Tailscale HTTPS origin (from `resolveLocalHostIdentity(ctx)`) to `present.ParseTargetWithOrigins` for HTTP(S) URL targets, while skipping `/api/health` probing for non-URL targets (`file`, `dir`, `:PORT`) and falling back cleanly to local origins when offline.

- **GIVEN** a local daemon reporting `canonicalUrl: "https://hk-mac-mini.bat-ordinal.ts.net"` and `localOrigin: "http://127.0.0.1:6123"`
- **WHEN** an agent runs `xk present https://hk-mac-mini.bat-ordinal.ts.net/plan/abc?tab=graph#n1` or `xk tab web add https://hk-mac-mini.bat-ordinal.ts.net/plan/abc?tab=graph#n1`
- **THEN** the stored `@rk_win_web_<n>` slot URL is `/plan/abc?tab=graph#n1`, no TCP port probe runs, and `xk present` prints `/plan/abc?tab=graph#n1` on stdout
- **AND** running `xk present https://hk-peer.bat-ordinal.ts.net/plan/abc` stores and prints the external URL verbatim
- **AND** running `xk present ./file.html` or `xk present :5173` does not probe `/api/health`

#### R4: Daemon Web-Tab HTTP Endpoints Resolve Self Canonical and Local Origins
`POST /api/windows/{windowId}/web` (`handleWindowWebAdd`) and `POST /api/windows/{windowId}/open-url` (`handleOpenURL`) SHALL pass `requestOrigin(r)`, `s.canonicalURL()` (when non-empty), and `s.selfOrigins()` to `present.ParseTargetWithOrigins`. `handleOpenURL`'s `restoreBrowserURLParts` SHALL NOT double-append `#fragment` when the normalized relative URL already carries a fragment.

- **GIVEN** a daemon listening on `http://127.0.0.1:6123` with tailnet `CanonicalURL: "https://hk-mac-mini.bat-ordinal.ts.net"`
- **WHEN** a local viewer posts `{"target":"https://hk-mac-mini.bat-ordinal.ts.net/plan/abc?x=1#s"}` to `POST /api/windows/@5/web` or opens that URL via `POST /api/windows/@5/open-url`
- **THEN** the stored slot URL is `/plan/abc?x=1#s` (single `#s`, never `#s#s`)
- **AND** posting a remote peer URL `https://hk-peer.bat-ordinal.ts.net/plan/abc` stores the external URL verbatim

### Frontend Web Tile: Same-Origin Rendering & Address Normalization

#### R5: Frontend Pure Self-Origin Rewriting Helper
`app/frontend/src/lib/web-url.ts` SHALL export `rewriteSelfOriginUrl(url, selfOrigins)` using `normalizeTabOrigin` to rewrite any `http:`/`https:` URL whose normalized origin matches any non-empty entry in `selfOrigins` to `${parsed.pathname}${parsed.search}${parsed.hash}`, leaving non-self remote URLs, relative paths, and unparseable strings untouched without throwing. `toTrackedLocation` SHALL also accept optional extra `selfOrigins` (or normalize against `canonicalUrl`) so navigated guest URLs on this host's canonical origin track as root-relative paths.

- **GIVEN** `selfOrigins = ["https://hk-mac-mini.bat-ordinal.ts.net", "http://127.0.0.1:6123"]`
- **WHEN** `rewriteSelfOriginUrl("https://HK-MAC-MINI.bat-ordinal.ts.net:443/plan/abc?q=1#frag", selfOrigins)` is called
- **THEN** it returns `"/plan/abc?q=1#frag"`
- **AND** `rewriteSelfOriginUrl("https://hk-peer.bat-ordinal.ts.net/plan/abc", selfOrigins)` returns `"https://hk-peer.bat-ordinal.ts.net/plan/abc"` unchanged

#### R6: Web-Tile Renderers and Address Bar Consume Self-Origin Normalization
`WebFrameIframe`, `WebFrameNative`, and `IframeWindow` SHALL derive `selfOrigins` from `useTabLinkContext()` (`[canonicalUrl, windowOrigin]`) and apply `rewriteSelfOriginUrl`:
- `WebFrameIframe` SHALL classify, probe, and set `<iframe src>` from `toProxySrc(rewriteSelfOriginUrl(url, selfOrigins))` so already-stored self-origin canonical URLs never fire outbound `checkFrame` probes or loop out over Tailscale, while keeping frame handle/state keys on the raw `url` prop.
- `WebFrameNative` SHALL resolve `toNativeSrc(rewriteSelfOriginUrl(url, selfOrigins), mode, daemonOrigin)` and pass `selfOrigins` into `toTrackedLocation`.
- `IframeWindow` SHALL normalize `route.url` with `rewriteSelfOriginUrl` before `onWriteUrl` on address-bar submit and use the rewritten URL for address classification/chip/display derivation.

- **GIVEN** a window with `@rk_win_web_1` holding `https://hk-mac-mini.bat-ordinal.ts.net/plan/abc?tab=graph#s` on a viewer whose `useTabLinkContext()` reports `canonicalUrl: "https://hk-mac-mini.bat-ordinal.ts.net"`
- **WHEN** `WebFrameIframe` renders that tab
- **THEN** `<iframe src>` is `/plan/abc?tab=graph#s` and `checkFrame` is NOT called
- **AND** a remote peer tab `https://hk-peer.bat-ordinal.ts.net/plan/abc` still renders with `src="https://hk-peer.bat-ordinal.ts.net/plan/abc"` and runs `checkFrame`

### Design Decisions

#### Use `hosts.IsSelf` in `internal/present` and `normalizeTabOrigin` in `lib/web-url.ts`
**Decision**: Reuse `internal/hosts.IsSelf` on the Go side and `normalizeTabOrigin` (`lib/tab-ref.ts`) on the TypeScript side for self-origin comparison rather than writing custom origin comparators.
**Why**: Both packages already own the canonical origin-normalization rules (default port stripping `:80`/`:443`, host/scheme lowercasing, IPv6 brackets, credential/control-char rejection) and are cycle-free leaf dependencies, guaranteeing CLI, API, tabaddr, and frontend agree on what constitutes self.
**Rejected**: Extending `present.go`'s ad-hoc `matchesOrigin` string compare — would diverge on `:443`, IPv6, and userinfo handling.
*Introduced by*: 261226-v2jo-present-rewrite-self-origin-urls

## Tasks

### Phase 2: Core Implementation

- [x] T001 Update `app/backend/internal/present/present.go` to import `hexokit/internal/hosts`, accept HTTP(S) schemes case-insensitively, replace `matchesOrigin` with `hosts.IsSelf`, preserve `#fragment` on `KindSiteRelative` and `KindLocalURL`, and expand unit tests in `app/backend/internal/present/present_test.go` covering loopback, canonical Tailscale HTTPS (path/query/fragment/`:443`/mixed case/root-only), mismatched loopback port proxying, and remote peer URLs <!-- R1, R2 -->
- [x] T002 Add `resolvePresentSelfOrigins` (with non-URL fast-path skipping `/api/health` and using `resolveLocalHostIdentity(ctx)`) and wire it in `app/backend/cmd/xk/present.go` and `app/backend/cmd/xk/tab_web.go`; update help copy in `app/backend/cmd/xk/present.go` and `app/backend/cmd/xk/skill/display.md`; stub `targetSelfHealthFn` in `installPresentFakes` and add unit tests in `app/backend/cmd/xk/present_test.go` and `app/backend/cmd/xk/tab_test.go` <!-- R3 -->
- [x] T003 [P] Add `Server.webTargetOrigins(r)` in `app/backend/api/hosts.go` combining `requestOrigin(r)`, `s.canonicalURL()`, and `s.selfOrigins()`, wire it in `app/backend/api/windows_web.go` and `app/backend/api/open_url.go`, guard `restoreBrowserURLParts` against double `#fragment`, and add unit tests in `app/backend/api/windows_web_test.go` and `app/backend/api/open_url_test.go` <!-- R4 -->
- [x] T004 [P] Add `rewriteSelfOriginUrl(url, selfOrigins)` (using `normalizeTabOrigin`) and optional `selfOrigins` support in `toTrackedLocation` in `app/frontend/src/lib/web-url.ts`, with unit tests in `app/frontend/src/lib/web-url.test.ts` covering loopback, self canonical Tailscale URLs (path/query/fragment/`:443`/mixed case), and remote peer URLs <!-- R5 -->

### Phase 3: Integration & Edge Cases

- [x] T005 Wire `useTabLinkContext()` `[canonicalUrl, windowOrigin]` + `rewriteSelfOriginUrl` into `app/frontend/src/components/web-frame-iframe.tsx`, `app/frontend/src/components/web-frame-native.tsx`, and `app/frontend/src/components/iframe-window.tsx`, and add unit tests in `app/frontend/src/components/web-frame-iframe.test.tsx`, `app/frontend/src/components/web-frame-native.test.tsx`, and `app/frontend/src/components/iframe-window.test.tsx` <!-- R6 -->

## Execution Order

- T001 blocks T002 and T003 (they depend on `internal/present` using `hosts.IsSelf` and preserving fragments)
- T004 blocks T005 (`WebFrameIframe`, `WebFrameNative`, `IframeWindow` consume `rewriteSelfOriginUrl`)
- T004 can run in parallel with T001–T003

## Acceptance

### Functional Completeness

- [x] A-001 R1: `present.ParseTargetWithOrigins` uses `hosts.IsSelf` to match self origins (handling scheme/host casing, default `:80`/`:443`, IPv6) and classifies matches as `KindSiteRelative` before the localhost proxy rule
- [x] A-002 R2: Rewritten `KindSiteRelative` and `KindLocalURL` URLs preserve path, query string, and `#fragment` verbatim (defaulting empty path to `/`)
- [x] A-003 R3: `xk present` and `xk tab web add` resolve local + canonical Tailscale self origins via `resolveLocalHostIdentity(ctx)` for HTTP(S) URLs, skip `/api/health` for non-URL targets, and rewrite self canonical URLs to same-origin relative paths
- [x] A-004 R4: `POST /api/windows/{windowId}/web` and `POST /api/windows/{windowId}/open-url` pass `requestOrigin(r)`, `s.canonicalURL()`, and `s.selfOrigins()` to `ParseTargetWithOrigins` and never double-append `#fragment`
- [x] A-005 R5: `rewriteSelfOriginUrl` in `app/frontend/src/lib/web-url.ts` rewrites self-origin URLs (including canonical Tailscale HTTPS with path/query/fragment) via `normalizeTabOrigin` and leaves remote peer URLs unchanged
- [x] A-006 R6: `WebFrameIframe`, `WebFrameNative`, and `IframeWindow` apply `rewriteSelfOriginUrl` using `useTabLinkContext()` so stored or submitted self-origin canonical URLs render same-origin without triggering `checkFrame` or Tailscale loopback

### Behavioral Correctness

- [x] A-007 R1: Non-self remote peer Tailscale URLs (e.g. `https://hk-peer.bat-ordinal.ts.net/plan/<slugId>`) remain `KindExternalURL` verbatim across CLI, API, and frontend
- [x] A-008 R2: Mismatched loopback port URLs (e.g. `http://127.0.0.1:5173/app?x=1#top` when daemon is on `:6123`) continue proxying to `/proxy/5173/app?x=1#top` with `NeedsProbe() == true`

### Scenario Coverage

- [x] A-009 R1: Unit tests in `internal/present/present_test.go`, `cmd/xk/present_test.go`, `cmd/xk/tab_test.go`, `api/windows_web_test.go`, `api/open_url_test.go`, `lib/web-url.test.ts`, and web-frame component tests pass via `just test-backend` and `just test-frontend`

### Edge Cases & Error Handling

- [x] A-010 R3: When the local daemon is offline or has no `canonicalUrl`, `xk present` and `xk tab web add` still rewrite loopback self origins cleanly without erroring
- [x] A-011 R4: `open_url.go`'s `restoreBrowserURLParts` preserves `#fragment` for `file://` URLs and never duplicates `#fragment` for self-origin or localhost HTTP(S) URLs

### Code Quality

- [x] A-012 Pattern consistency: New code follows existing Go (`exec.CommandContext` discipline, `//exhaustive:enforce`, leaf-package boundaries) and TypeScript (pure DOM-free `web-url.ts`, type narrowing without `as` casts) conventions, and passes `just lint`
- [x] A-013 No unnecessary duplication: Reuses `internal/hosts.IsSelf`, `resolveLocalHostIdentity`, `Server.canonicalURL`/`selfOrigins`, `normalizeTabOrigin`, and `useTabLinkContext` without duplicating origin-normalization logic

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change replaces `matchesOrigin` in place without making other existing code redundant.

## Deferred Findings

- should-fix — `app/frontend/src/components/iframe-window.tsx:615` — The `WEB_OPEN_EXTERNAL_EVENT` command-palette listener uses `trackedLocation ?? url` instead of `rawAddress` (`trackedLocation ?? effectiveUrl`, matching `handleOpenExternal` at line 700), so opening a legacy-stored self-origin canonical URL via the palette before `trackedLocation` is set would open the absolute `.ts.net` URL.
- should-fix — `app/frontend/src/components/iframe-window.tsx:755` — In `submitViaAdd`'s bare-domain `fallback` branch (`draftId === null`), `onWriteUrl?.(fallback)` writes the `https://<bare-domain>` fallback without passing it through `rewriteSelfOriginUrl(fallback, selfOrigins)`, so submitting a bare self `.ts.net` hostname without a scheme on a declared tab persists the absolute URL.
- should-fix — `app/frontend/src/components/web-frame-native.tsx:135,377` — `identity` is keyed on raw `url` while `effectiveUrl` is in the mount `useEffect` dependency array; if `canonicalUrl` resolves asynchronously after cold mount on a legacy-stored self-origin canonical URL, cleanup parks the initial external guest under `identity` and the re-run's `createShellWebView` adopts the parked guest without loading the rewritten `effectiveUrl`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use `hosts.IsSelf` in `internal/present` and `normalizeTabOrigin` in `lib/web-url.ts` | Leaf-package origin normalizers already own default-port stripping, casing, IPv6, and userinfo rejection | S:90 R:90 A:95 D:95 |
| 2 | Certain | Guard `resolvePresentSelfOrigins` on HTTP(S) prefix so file/dir/`:PORT` targets skip `/api/health` | Non-URL targets never match origins; avoids unnecessary HTTP probe overhead on offline/local presents | S:75 R:95 A:90 D:90 |
| 3 | Certain | Preserve `#fragment` on both `KindSiteRelative` and `KindLocalURL` and guard `restoreBrowserURLParts` against duplicate `#` | Matches `toProxySrc` and `open_url.go` while fulfilling the brief's fragment-preservation requirement | S:80 R:90 A:90 D:85 |

3 assumptions (3 certain, 0 confident, 0 tentative).
