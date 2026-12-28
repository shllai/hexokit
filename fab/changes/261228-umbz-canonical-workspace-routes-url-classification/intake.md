# Intake: Canonical /workspace/{ws}/{tab_id} Routes & First-Segment URL Classification

**Change**: 261228-umbz-canonical-workspace-routes-url-classification
**Created**: 2026-12-28

## Origin

> Issue Brief: **SHL-108** — *GR4c · Canonical `/workspace/{ws}/{tab_id}` routes and first-segment Router vs Web Tile URL classification* (Linear Project: *The Grid Project* `a8be2eda5241`, base branch `grid`, authority `deliver`, merge mode `merge-auto`).
>
> Adopt the fixed `/workspace/{ws}[/{tab_id}]` top-level route prefix for Grid workspaces and tabs (matching `/plan/{id}` and `/board/{name}`) so workspace names can never collide with top-level routes and internal SPA routes vs. host-served web-tile URLs classify unambiguously by their first path segment.
>
> Interaction mode: one-shot autonomous intake from the SHL-108 issue brief and codebase inspection.

## Why

1. **Top-level route collision and inconsistent Grid addressing**: Currently, the Grid SPA routes live at `/grid`, `/grid/$workspace`, and `/grid/$workspace/$tab` (`app/frontend/src/router.tsx`), while backend `tabaddr.FormatCanonicalGridURL` (`app/backend/internal/tabaddr/ref.go`) and `gridstore.Store.ResolveTargetWithOrigin` (`app/backend/internal/gridstore/resolve.go`) emit 2-segment root paths `/{workspace_slug}/{tab_id}` and `tabaddr.ParseRef` only accepts 2-segment URLs. Bare root-level `/{workspace_slug}/...` URLs collide with top-level routes (`/plan`, `/board`, `/present`, `/proxy`, `/files`, `/api`, `/ws`, `/$server`), and `/grid` diverges from the domain noun (`Workspace`) used alongside `/plan/{id}` and `/board/{name}`.
2. **Fragmented URL classification across Webview and Terminal links**: SHL-107 introduced a same-origin allowlist inside `validateGridWebviewUrl` (`app/frontend/src/lib/web-url.ts`), but terminal link classification (`app/frontend/src/lib/terminal-links.ts`) and `TERMINAL_LINK_EVENT` handlers (`app/frontend/src/app.tsx`) do not share that classifier and do not parse Grid `/workspace/{ws}/{tab_id}` (or `/grid/...`) URLs or top-level SPA routes (`/`, `/plan/...`, `/board/...`). As a result, clicking a same-origin `/workspace/...` link in a terminal tries to open it inside a Web Tile instead of navigating in-app via TanStack Router, and `tab-ref.ts` has no Grid URL support (forcing ad-hoc regex parsing in `lib/grid-chords.ts`).
3. **Why a fixed `/workspace` prefix + single first-segment classifier**: Adopting `/workspace/{ws}[/{tab_id}]` aligns Grid URLs with `/plan/{id}` and `/board/{name}` and makes every same-origin URL classify deterministically from its first path segment: SPA routes (`/`, `/workspace/...`, `/grid/...`, `/plan/...`, `/board/...`) go to TanStack Router, host-served content (`/present/...`, `/proxy/...`, `/files/...`, `/api/plans/.../artifacts/...`) goes to Webview tiles, and every other `http(s)://` origin is external web content. Keeping `/grid*` as clean redirects preserves existing links and bookmarks during the transition.

## What Changes

### 1. Frontend Router & `/grid*` Transition Redirects (`app/frontend/src/router.tsx`)

- Register canonical Grid routes under `appLayoutRoute` (matching `/plan/$id` and `/board/$name` static-before-dynamic precedence ahead of `/$server`):
  - `/workspace` (`workspaceIndexRoute`) → `GridWorkspacePage`
  - `/workspace/$workspace` (`workspaceDetailRoute`, `parseParams: (params) => ({ workspace: params.workspace })`) → `GridWorkspacePage`
  - `/workspace/$workspace/$tab` (`workspaceTabRoute`, `parseParams: (params) => ({ workspace: params.workspace, tab: params.tab })`) → `GridWorkspacePage`
- Keep `/grid`, `/grid/$workspace`, and `/grid/$workspace/$tab` as clean redirects via TanStack Router `beforeLoad` (`throw redirect({ to: ..., params, search, hash, replace: true })`), preserving search params (e.g. `?settings=`) and hash fragments (`#sfc_<ulid>`, `#terminal|webview|vscode|gui`):
  - `/grid` → `/workspace`
  - `/grid/$workspace` → `/workspace/$workspace`
  - `/grid/$workspace/$tab` → `/workspace/$workspace/$tab`
- Update the canonical page-names glossary comment beside `routeTree` in `router.tsx`.
- Leave existing legacy tmux routes (`/$server`, `/$server/$window`), `/board/$name`, `/plan/$id`, and dev-only harnesses (`/__controls`, `/__grid-terminal`) unchanged.

### 2. Grid Internal Navigation, Copy-Link Actions & Fragment Arrival

- **`app/frontend/src/components/grid/grid-workspace-page.tsx`**:
  - Update `handleNavigateGrid` to emit `to: "/workspace/$workspace/$tab"`, `to: "/workspace/$workspace"`, and `to: "/workspace"`.
  - Update `handleCopySurfaceLink` to format canonical Grid URLs via `buildCanonicalGridUrl` from `@/lib/tab-ref` (using `useTabLinkContext()`'s `canonicalUrl` with `window.location.origin` fallback), emitting `<origin>/workspace/{ws}/{tab_id}#<surface_id>`.
  - Extend fragment parsing (`location.hash`) to handle both `#sfc_<ulid>` and surface-kind fragments `#terminal`, `#webview`, `#vscode`, `#gui` (plus legacy aliases `#tty`, `#web`, `#code`): when a kind fragment arrives, resolve to the first matching surface of that kind in DFS order of `activeTab.layout`, focus its stack and select it, then strip the hash via `handleClearFragment`.
- **`app/frontend/src/hooks/use-global-palette-actions.ts`**:
  - Update `gridOpenEntry` (`Grid: Open Grid Workspace`) to navigate `to: "/workspace"`.
- **`app/frontend/src/app.tsx`**:
  - Update `resolveQueryAction` (Command Palette Paste-to-Jump) to navigate to `to: "/workspace/$workspace"` / `to: "/workspace/$workspace/$tab"` and resolve `/workspace/...`, `/grid/...`, and `{ws}/{tab_id}` references cleanly.
- **`app/frontend/src/lib/grid-chords.ts`**:
  - Update `parseGridCanonicalRef` to accept canonical `/workspace/{ws}[/{tab_id}][#<frag>]` (with optional `http(s)://origin`), legacy `/grid/{ws}[/{tab_id}][#<frag>]`, and bare/2-segment `{ws}/{tab_id}[#<frag>]`.

### 3. Backend URL Addressing (`app/backend/internal/tabaddr/ref.go`, `app/backend/internal/gridstore/resolve.go`, `app/backend/cmd/xk/tab_url.go`)

- **`app/backend/internal/tabaddr/ref.go`**:
  - Update `FormatCanonicalGridURL(origin, workspaceSlug, tabID, surfaceID string) (string, error)` to emit:
    ```text
    <normalizedOrigin>/workspace/{workspace_slug}/{tab_id}[#<surface_id>]
    ```
    (And if a surface-kind fragment helper is needed, validate `terminal|webview|vscode|gui` or `sfc_<ulid>` cleanly while preserving the existing `FormatCanonicalGridURL` signature.)
  - Update `parseURLRef` in `ParseRef` to parse all canonical and legacy URL shapes:
    - **Canonical 3-segment Grid URL**: `<origin>/workspace/{ws}/{tab_id}[#<sfc_id> | #<terminal|webview|vscode|gui|tty|web|code> | #web/<n> | #%P]` → `Ref{Kind: RefURL, Origin, Host, Server: ws, TabID: tab_id, SurfaceID, PaneID, Surface, Index, IsGrid: true}`
    - **Legacy 3-segment `/grid` URL**: `<origin>/grid/{ws}/{tab_id}[#<frag>]` → identical `Ref` with `IsGrid: true`
    - **Legacy 2-segment Grid URL**: `<origin>/{ws}/{tab_id}[#<frag>]` → identical `Ref` with `IsGrid: true`
    - **Legacy 2-segment numeric tmux URL**: `<origin>/{ws}/{N}[#<frag>]` (and `/%40N`) → unchanged `Ref{Kind: RefURL, Server: ws, WindowID: "@N", IsGrid: false}`
    - Reject malformed 3-segment URLs whose first segment is neither `"workspace"` nor `"grid"`, or whose workspace/tab segment fails `isValidGridWorkspaceSeg` / `isValidPrefixedULID("tab_", ...)`.
  - Keep `FormatShortGrid` returning `[<host>/]<workspace_slug>/<tab_id>[#<surface_id>]` and keep shorthand/bare Grid refs (`hexokit/tab_...#sfc_...`, `tab_...`, `sfc_...`) working unchanged.
- **`app/backend/internal/gridstore/resolve.go`**:
  - Update `ResolveTargetWithOrigin` so `CanonicalPath` is `"/workspace/" + doc.Slug + "/" + tab.ID` (with optional `"#" + sfc.ID`), making `GET /api/grid/resolve` and `CanonicalURL` match `tabaddr.FormatCanonicalGridURL`.
- **`app/backend/cmd/xk/tab_url.go`**:
  - Verify `runGridTabURLSelf` and `runGridTabURLRef` emit `<origin>/workspace/{ws}/{tab_id}[#<surface_id>]` (via `tabaddr.FormatCanonicalGridURL`) and accept `/workspace/{ws}/{tab_id}`, `/grid/{ws}/{tab_id}`, `/{ws}/{tab_id}`, and shorthand `{ws}/{tab_id}`. Update command `Long` help text to document the canonical `/workspace/{ws}/{tab_id}` form alongside legacy `/{server}/{N}`.

### 4. Frontend URL Addressing (`app/frontend/src/lib/tab-ref.ts`)

- Extend `TabRef` with optional Grid fields (`tabId?: string`, `surfaceId?: string`, `isGrid?: boolean`), populated only on Grid refs so existing legacy tmux `TabRef` objects and callers remain backward-compatible.
- Teach `parseTabRef` to parse:
  - Canonical Grid URLs: `<origin>/workspace/{ws}/{tab_id}[#<sfc_id> | #<terminal|webview|vscode|gui|tty|web|code> | #web/<n> | #%P]`
  - Legacy `/grid` URLs: `<origin>/grid/{ws}/{tab_id}[#<frag>]`
  - Legacy 2-segment Grid URLs: `<origin>/{ws}/{tab_id}[#<frag>]`
  - Grid shorthand & bare refs: `[host/]{ws}/{tab_id}[#<frag> | /<sfc_id> | /<surface>]`, `{tab_id}[#<frag>]`, `{sfc_id}`
  - Existing legacy numeric `<origin>/{ws}/{N}[#<frag>]` and shorthand `[host/]{ws}/(@N|%N)` unchanged.
- Add canonical Grid formatting helpers mirroring Go `tabaddr`:
  - `buildCanonicalGridUrl({ canonicalUrl?, windowOrigin?, workspace, tabId, surfaceId?, surface? }): string | null` → `<origin>/workspace/{ws}/{tab_id}[#<surfaceId|surface>]`
  - `buildShortGridAddr({ hostName?, workspace, tabId, surfaceId? }): string` → `[<host>/]<workspace>/<tabId>[#<surfaceId>]`
  - `gridRoutePath(workspace: string, tabId?: string | null, fragment?: string | null): string` → `/workspace/{ws}[/{tab_id}][#<fragment>]`
- Update `tabRefFragment` to also return `surfaceId` when present.

### 5. Unified First-Segment Router vs. Web Tile URL Classifier (`app/frontend/src/lib/web-url.ts`, `GridWebviewSurface`, Terminal Links)

- Add a single pure shared classifier in `app/frontend/src/lib/web-url.ts` (e.g. `classifyUrlTarget(rawUrl: string, selfOrigins?: ReadonlyArray<string | null | undefined>)` + `classifySameOriginPath(pathname: string)`):
  - Normalizes the URL against the current/self origin, rejects backslashes and percent-encoded dot-segment traversal (`..`, e.g. `/present/../workspace/ws_1`), and inspects the first normalized path segment for same-origin URLs:
    - **`spa-route`** (Internal SPA app routes — TanStack Router):
      - `/` (empty first segment)
      - first segment `"workspace"` (`/workspace`, `/workspace/...`)
      - first segment `"grid"` (`/grid`, `/grid/...`)
      - first segment `"plan"` (`/plan`, `/plan/...`)
      - first segment `"board"` (`/board`, `/board/...`)
      - Also recognizes same-origin legacy tmux tab URLs (`/{server}/{N}` via `parseTabRef`) as SPA routes when classifying links.
      - Carries `{ kind: "spa-route", pathname, search, hash, fullPath }` so router callers can navigate directly.
    - **`host-web-tile`** (Host-served Web Tile content — Go handlers):
      - first segment `"present"` (`/present/...`)
      - first segment `"proxy"` (`/proxy/...`)
      - first segment `"files"` (`/files/...`)
      - `/api/plans/<id>/artifacts` or `/api/plans/<id>/artifacts/...`
    - **`external-web-tile`**:
      - Any valid `http://` or `https://` URL whose normalized origin is not in `selfOrigins` (loopback URLs normalized via `toProxySrc` ride `/proxy/{port}/...`, which is `host-web-tile`).
    - **`same-origin-blocked`**:
      - Any other same-origin path (e.g. `/api/servers`, `/ws/state`, `/__controls`, arbitrary non-allowlisted paths) — never embeddable in a Webview tile.
    - **`invalid`**:
      - Empty, non-`http(s)` scheme (`javascript:`, `file:`, `data:`, `//evil.com`), malformed URL, or backslash/traversal violation.
- **Refactor `validateGridWebviewUrl` (`app/frontend/src/lib/web-url.ts`)** to delegate to `classifyUrlTarget`:
  - Returns `{ allowed: true }` strictly for `host-web-tile` and `external-web-tile`.
  - Returns `{ allowed: false, reason }` for `spa-route` (blocking `/`, `/workspace`, `/workspace/...`, `/grid`, `/grid/...`, `/plan/...`, `/board/...`, and traversal attempts), `same-origin-blocked`, and `invalid`.
  - `GridWebviewSurface` continues validating both stored URLs (render-time overlay) and submitted address-bar URLs through `validateGridWebviewUrl` with zero recursive self-embedding possible.
- **Unify terminal link classification & click routing**:
  - Update `classifyTerminalLink` (`app/frontend/src/lib/terminal-links.ts`) to use the shared classifier + updated `parseTabRef`:
    - Same-origin or registered-remote Grid tab URLs (`/workspace/{ws}/{tab_id}`, legacy `/grid/{ws}/{tab_id}`, legacy `/{ws}/{tab_id}`) classify as `kind: "tab"` (carrying `isGrid: true`, `tabId`, `surfaceId`, `surface`, `scope: "self" | "remote"`, `chip: "{ws} / {tab_id}"`).
    - Other same-origin internal SPA routes (`/`, `/workspace`, `/workspace/{ws}`, `/grid`, `/grid/{ws}`, `/plan/{id}`, `/board/{name}`) classify as `kind: "app-route"` (with `pathname`, `search`, `hash`, `chip` label e.g. `"workspace"` / `"plan"` / `"board"` / `"host"`).
    - Host-served Web Tile URLs (`/present/...`, `/proxy/...`, `/files/...`, `/api/plans/.../artifacts/...`) and external `http(s)://` URLs continue classifying as `proxy` / `external` (eligible for Web Tile).
  - Update `TerminalLinkCard` (`app/frontend/src/components/terminal-link-card.tsx`) to render `kind: "app-route"` with the green accent chip and `"Open in app"` primary button label (and show URI header for `app-route`).
  - Update `app/frontend/src/app.tsx` (`AppLayout` bubble `TERMINAL_LINK_EVENT` listener and `AppShell` capture `TERMINAL_LINK_EVENT` listener):
    - When `classification.kind === "tab"` with `isGrid === true`: for `scope === "self"`, navigate in-app via TanStack Router to `to: "/workspace/$workspace/$tab"` (`params: { workspace, tab }`, `hash: frag || undefined`); for `scope === "remote"` in Desktop Shell, open `/workspace/{ws}/{tab_id}[#<frag>]` on the target host; otherwise open externally.
    - When `classification.kind === "app-route"`: navigate in-app via TanStack Router (`navigate({ to: classification.pathname, search, hash })`, preventing default and never calling `addWebTab`).
    - Guard `addWebTab` fallback with `validateGridWebviewUrl` (or `classifyUrlTarget`) so no SPA route is ever embedded into a web tile on terminal click.
  - Update `GridTerminal` (`app/frontend/src/components/grid-terminal/grid-terminal.tsx`) to pass `[tabLinkCtx?.canonicalUrl, window.location.origin]` (when context available, safely falling back to `[window.location.origin]`) into `classifyTerminalLink`.

### 6. Tests & Memory Hydration

- **Go tests**:
  - `app/backend/internal/tabaddr/ref_test.go`: test `FormatCanonicalGridURL` emitting `/workspace/{ws}/{tab_id}[#<sfc_id>]`, `ParseRef` accepting `/workspace/{ws}/{tab_id}`, `/grid/{ws}/{tab_id}`, `/{ws}/{tab_id}`, numeric `/{ws}/{N}`, all Grid/legacy fragments (`#sfc_...`, `#terminal|#webview|#vscode|#gui`, `#web/<n>`, `#%P`), and rejecting invalid 3-segment prefixes.
  - `app/backend/internal/gridstore/resolve_test.go`: verify `CanonicalPath` (`/workspace/{ws}/{tab_id}[#<sfc_id>]`) and `CanonicalURL`.
  - `app/backend/cmd/xk/tab_url_test.go`: verify `xk tab url` (self HexoMux, `--pane`, `--short`, explicit shorthand, explicit `/workspace/...` and `/grid/...` URLs) emits `<origin>/workspace/{ws}/{tab_id}[#<sfc_id>]`.
- **Frontend unit tests**:
  - `app/frontend/src/lib/tab-ref.test.ts`: Grid canonical `/workspace/...`, legacy `/grid/...`, legacy 2-segment `/{ws}/{tab_id}`, numeric `/{ws}/{N}`, `buildCanonicalGridUrl`, `buildShortGridAddr`, `gridRoutePath`.
  - `app/frontend/src/lib/web-url.test.ts`: `classifyUrlTarget` / `classifySameOriginPath` across all three buckets (`spa-route`, `host-web-tile`, `external-web-tile`, plus `same-origin-blocked` and traversal/backslash rejection) and `validateGridWebviewUrl`.
  - `app/frontend/src/lib/terminal-links.test.ts`: `classifyTerminalLink` for `/workspace/{ws}/{tab_id}`, `/grid/{ws}/{tab_id}`, `/workspace/{ws}`, `/plan/{id}`, `/board/{name}`, `/`, `/present/...`, `/proxy/...`, external URLs.
  - `app/frontend/src/components/grid/grid-workspace-page.test.tsx`: `/workspace/...` URL sync, copy-surface-link emitting `/workspace/{ws}/{tab_id}#<sfc_id>`, `#<kind>` fragment resolution.
  - `app/frontend/src/components/grid/surfaces/grid-surface-view.test.tsx`: `GridWebviewSurface` blocking `/workspace`, `/workspace/ws_1`, `/workspace/ws_1/tab_1`, `/grid/ws_1`, `/plan/p1`, `/board/b1`, `/`, `/present/../workspace/ws_1` on submit & stored render while permitting `/present/...`, `/proxy/...`, `/files/...`, `/api/plans/p1/artifacts/...`, and external URLs.
  - `app/frontend/src/app.test.tsx`: `TERMINAL_LINK_EVENT` in-app navigation for same-origin `/workspace/{ws}/{tab_id}`, `/grid/{ws}/{tab_id}`, `/plan/{id}`, `/board/{name}` (without calling `addWebTab`) and palette paste-to-jump for `/workspace/...` and `/grid/...`.
- **Playwright E2E tests** (following Constitution § Test Intent Comments — `Proves:` and `Steps:` JSDoc blocks):
  - `app/frontend/tests/e2e/grid-workspace.spec.ts`: migrate Grid E2E flows to `/workspace`, `/workspace/{ws}`, `/workspace/{ws}/{tab}`, add explicit test verifying `/grid`, `/grid/{ws}`, `/grid/{ws}/{tab}#<sfc_id>` redirect cleanly to `/workspace...` preserving fragment, verify `GridWebviewSurface` blocks `/workspace/...` self-embed, and verify clicking a same-origin `/workspace/...` OSC 8 terminal link in `GridTerminal` navigates in-app via TanStack Router.
  - `app/frontend/tests/e2e/grid-terminal-perf.spec.ts` and `app/frontend/tests/demo/grid-workspace.demo.ts`: update `/grid/...` paths to `/workspace/...`.
- **Memory docs**:
  - Hydrate `docs/memory/hexokit/ui/routes-and-shell.md` and `docs/memory/hexokit/grid-store.md`.

## Affected Memory

- `hexokit/ui/routes-and-shell`: (modify) Document canonical `/workspace`, `/workspace/$workspace`, `/workspace/$workspace/$tab` Grid routes, `/grid/*` transition redirects, and unified first-segment Router vs. Web Tile URL classification (shared by `GridWebviewSurface` and terminal link clicks).
- `hexokit/grid-store`: (modify) Update `ResolveTarget` / `CanonicalPath` / `CanonicalURL` compatibility bridge documentation to `/workspace/{workspace_slug}/{tab_id}[#<surface_id>]`.

## Impact

- **Backend**: `app/backend/internal/tabaddr/ref.go`, `app/backend/internal/tabaddr/ref_test.go`, `app/backend/internal/gridstore/resolve.go`, `app/backend/internal/gridstore/resolve_test.go`, `app/backend/cmd/xk/tab_url.go`, `app/backend/cmd/xk/tab_url_test.go` (and `api/grid_store_test.go` if it asserts `canonical_path`).
- **Frontend**: `app/frontend/src/router.tsx`, `app/frontend/src/lib/tab-ref.ts`, `app/frontend/src/lib/web-url.ts`, `app/frontend/src/lib/terminal-links.ts`, `app/frontend/src/lib/grid-chords.ts`, `app/frontend/src/components/grid/grid-workspace-page.tsx`, `app/frontend/src/components/grid/surfaces/grid-webview-surface.tsx`, `app/frontend/src/components/grid-terminal/grid-terminal.tsx`, `app/frontend/src/components/terminal-link-card.tsx`, `app/frontend/src/hooks/use-global-palette-actions.ts`, `app/frontend/src/app.tsx`, plus colocated unit tests, `app/frontend/tests/e2e/grid-workspace.spec.ts`, `app/frontend/tests/e2e/grid-terminal-perf.spec.ts`, and `app/frontend/tests/demo/grid-workspace.demo.ts`.
- **Out of scope**: `app/desktop/src/` (Electron shell deep-link parser is not in SHL-108 scope and stays untouched), legacy tmux `/$server` and `/$server/$window` routes, and `/api/grid/*` backend API paths (which remain under `/api/grid/*`).
- **Qualification**: Backend (`just test-backend`), frontend (`just test-frontend`), lint (`just lint`), and Playwright E2E (`just test-e2e` for affected specs + PR evidence via `just demo`) within the 5 min target / 6 min wall timeout per shard; single PR targeting `grid` referencing `SHL-108`.

## Open Questions

None — all route prefixes, redirect behaviors, URL formats, and first-segment classification buckets are explicitly specified by SHL-108 and consistent with existing codebase patterns.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Serve Grid workspaces/tabs at `/workspace`, `/workspace/$workspace`, `/workspace/$workspace/$tab` with `/grid*` redirecting cleanly to `/workspace*` | Explicitly specified in SHL-108 Scope §1 | S:95 R:90 A:95 D:95 |
| 2 | Certain | Implement `/grid*` → `/workspace*` redirects via TanStack Router `beforeLoad` + `redirect({ ..., replace: true })` preserving search params and hash fragment | Standard TanStack Router v1 pattern; prevents flash, double-mount, and broken back-button history | S:80 R:90 A:85 D:80 |
| 3 | Certain | Format canonical Grid URLs as `<origin>/workspace/{ws}/{tab_id}[#<surface_id or kind>]` in `tabaddr.FormatCanonicalGridURL`, `gridstore.ResolveTargetWithOrigin`, `xk tab url`, and TS `tab-ref.ts` while accepting legacy `/grid/{ws}/{tab_id}`, `/{ws}/{tab_id}`, and numeric `/{ws}/{N}` | Explicitly specified in SHL-108 Scope §2; keeping `gridstore` `CanonicalPath` aligned prevents API/CLI/UI drift | S:95 R:85 A:95 D:90 |
| 4 | Certain | Classify URLs by first normalized path segment into `spa-route` (`/`, `/workspace/...`, `/grid/...`, `/plan/...`, `/board/...`), `host-web-tile` (`/present/...`, `/proxy/...`, `/files/...`, `/api/plans/.../artifacts/...`), and `external-web-tile` (any other `http(s)://` origin), failing closed for other same-origin paths in Webviews | Explicitly specified in SHL-108 Scope §2 and builds directly on SHL-107's self-embed guard | S:95 R:90 A:95 D:95 |
| 5 | Certain | Keep legacy tmux `/$server`, `/$server/$window` routes and `/api/grid/*` backend HTTP endpoints unchanged | SHL-108 scopes top-level SPA page routes and canonical Grid tab URLs; legacy tmux routes and `/api/grid/*` remain untouched | S:95 R:90 A:95 D:95 |
| 6 | Confident | Keep `FormatShortGrid` / `buildShortGridAddr` as `[<host>/]<workspace_slug>/<tab_id>[#<surface_id>]` (no `workspace/` prefix) | Matches existing `[<host>/]<server>/@N` short-address grammar and `xk tab url --short` contract | S:70 R:85 A:80 D:75 |
| 7 | Confident | Add optional Grid fields (`tabId?`, `surfaceId?`, `isGrid?`) to TS `TabRef` (populated only on Grid refs) plus dedicated `buildCanonicalGridUrl` / `buildShortGridAddr` / `gridRoutePath` helpers | Preserves 100% compatibility with existing tmux `parseTabRef` callers and `toEqual` tests while unifying Grid URL parsing in `tab-ref.ts` | S:70 R:85 A:80 D:70 |
| 8 | Confident | Resolve `#terminal`, `#webview`, `#vscode`, `#gui` (and legacy `#tty`, `#web`, `#code`) fragments on `/workspace/{ws}/{tab_id}` to the first matching surface in DFS layout order in `GridWorkspacePage` | Mirrors `gridstore/resolve.go`'s `resolveFragmentInTab` DFS resolution and satisfies SHL-108 Scope §1 optional kind fragments | S:75 R:85 A:75 D:75 |
| 9 | Confident | Keep `app/desktop/src/` untouched in SHL-108 | Not listed in SHL-108 Scope; avoids expanding scope into Electron shell-demo recording lane | S:70 R:85 A:75 D:70 |

9 assumptions (5 certain, 4 confident, 0 tentative, 0 unresolved).
