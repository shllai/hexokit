# Plan: Canonical /workspace/{ws}/{tab_id} Routes & First-Segment URL Classification

**Change**: 261228-umbz-canonical-workspace-routes-url-classification
**Intake**: `intake.md`

## Requirements

### Frontend Routing: Canonical `/workspace` Routes & `/grid` Transition Redirects

#### R1: Canonical `/workspace` Top-Level Grid Routes
`app/frontend/src/router.tsx` SHALL register `/workspace`, `/workspace/$workspace`, and `/workspace/$workspace/$tab` under `appLayoutRoute` (rendering `GridWorkspacePage` with static-before-dynamic precedence ahead of `/$server`) so workspace slugs can never collide with top-level routes (`/plan`, `/board`, `/present`, `/proxy`, `/files`, `/api`, `/ws`).

- **GIVEN** a running HexoKit SPA
- **WHEN** the user navigates to `/workspace`, `/workspace/alpha`, or `/workspace/alpha/tab_01J...` (with optional `#sfc_...` or `#terminal|#webview|#vscode|#gui` fragment)
- **THEN** TanStack Router matches the corresponding `/workspace*` route and renders `GridWorkspacePage` with the parsed `workspace` and `tab` params
- **AND** a workspace whose slug equals a reserved word such as `plan`, `board`, or `present` routes cleanly under `/workspace/plan` without colliding with `/plan/$id` or `/present/*`.

#### R2: Clean `/grid/*` Transition Redirects
`app/frontend/src/router.tsx` SHALL keep `/grid`, `/grid/$workspace`, and `/grid/$workspace/$tab` as `beforeLoad` redirects (`replace: true`) to `/workspace`, `/workspace/$workspace`, and `/workspace/$workspace/$tab`, preserving search parameters (such as `?settings=`) and hash fragments (`#sfc_<ulid>`, `#terminal`, etc.).

- **GIVEN** an existing link or bookmark pointing to `/grid`, `/grid/alpha`, or `/grid/alpha/tab_01J...?settings=general#sfc_01J...`
- **WHEN** the browser opens that URL
- **THEN** TanStack Router redirects in place (`replace: true`) to `/workspace`, `/workspace/alpha`, or `/workspace/alpha/tab_01J...?settings=general#sfc_01J...` without leaving the legacy `/grid*` entry in history.

#### R3: Grid Internal Navigation, Copy-Link Actions & Fragment Arrival
Grid navigation hooks, palette actions, copy-link actions, and `GridWorkspacePage` URL sync SHALL emit `/workspace`, `/workspace/{ws}`, and `/workspace/{ws}/{tab_id}` paths (and `<origin>/workspace/{ws}/{tab_id}#<surface_id>` when copying surface links). `GridWorkspacePage` SHALL resolve `#sfc_<ulid>` directly and SHALL resolve surface-kind fragments (`#terminal`, `#webview`, `#vscode`, `#gui`, plus legacy `#tty`, `#web`, `#code`) to the first matching surface in DFS layout order of the active tab, focusing its stack and selecting it before clearing the fragment.

- **GIVEN** an open Grid workspace `alpha` on tab `tab_01J...` containing a terminal surface `sfc_term` and a webview surface `sfc_web`
- **WHEN** the user switches workspaces/tabs, triggers `Grid: Open Grid Workspace`, pastes a Grid link in `⌘K`, or clicks `Copy Surface Link`
- **THEN** the router navigates to `/workspace/...` and the copied link is `<origin>/workspace/alpha/tab_01J...#sfc_term`
- **AND WHEN** the browser lands on `/workspace/alpha/tab_01J...#webview`, **THEN** `sfc_web` is focused/selected and the hash fragment is cleared cleanly.

### URL Addressing: Backend & Frontend Parity

#### R4: Backend Canonical Grid URL Formatting & Legacy-Compatible Parsing
`app/backend/internal/tabaddr/ref.go` (`FormatCanonicalGridURL`, `ParseRef`), `app/backend/internal/gridstore/resolve.go` (`ResolveTargetWithOrigin`), and `app/backend/cmd/xk/tab_url.go` (`xk tab url`) SHALL emit canonical Grid URLs in the form `<origin>/workspace/{ws}/{tab_id}[#<surface_id>]` (and `CanonicalPath: "/workspace/{ws}/{tab_id}[#<surface_id>]"`), while `tabaddr.ParseRef` SHALL continue accepting legacy `/grid/{ws}/{tab_id}`, legacy 2-segment `/{ws}/{tab_id}`, and legacy numeric `/{ws}/{N}` URLs (plus existing shorthand/bare refs and `#sfc_<ulid>`, `#terminal|#webview|#vscode|#gui`, `#tty|#web|#code`, `#web/<n>`, `#%P` fragments).

- **GIVEN** a Grid workspace `hexokit.v1`, tab `tab_01JH...`, and surface `sfc_01JH...`
- **WHEN** `tabaddr.FormatCanonicalGridURL`, `gridstore.ResolveTargetWithOrigin`, or `xk tab url` formats the URL
- **THEN** it produces `https://<origin>/workspace/hexokit.v1/tab_01JH...[#sfc_01JH...]`
- **AND WHEN** `tabaddr.ParseRef` parses `/workspace/hexokit.v1/tab_01JH...#webview`, `/grid/hexokit.v1/tab_01JH...#sfc_01JH...`, `/hexokit.v1/tab_01JH...`, or `/hexokit/12#%7`, **THEN** each parses into its expected `Ref` without error
- **AND WHEN** `tabaddr.ParseRef` receives an unknown 3-segment prefix such as `/other/hexokit/tab_01JH...`, **THEN** it returns an error.

#### R5: Frontend TypeScript `tab-ref.ts` Grid URL Parity
`app/frontend/src/lib/tab-ref.ts` SHALL parse canonical `/workspace/{ws}/{tab_id}[#<frag>]`, legacy `/grid/{ws}/{tab_id}[#<frag>]`, legacy 2-segment `/{ws}/{tab_id}[#<frag>]`, Grid shorthand `[host/]{ws}/{tab_id}[#<frag>]`, and existing numeric `/{ws}/{N}` URLs, and SHALL expose `buildCanonicalGridUrl`, `buildShortGridAddr`, and `gridRoutePath` helpers mirroring Go `tabaddr`.

- **GIVEN** canonical, legacy `/grid`, legacy 2-segment Grid, and legacy numeric tmux tab URLs
- **WHEN** `parseTabRef` parses each string
- **THEN** Grid URLs yield `kind: "url", isGrid: true, server, tabId, surfaceId/surface/paneId/index` while legacy numeric tmux refs preserve their exact existing 8-field `TabRef` shape
- **AND** `buildCanonicalGridUrl` formats `<origin>/workspace/{ws}/{tab_id}[#<surfaceId|surface>]`.

### URL Classification: Unified First-Segment Router vs. Web Tile Classifier

#### R6: Unified First-Segment URL Classification for Webview Guard & Terminal Links
`app/frontend/src/lib/web-url.ts` SHALL expose a single pure first-segment URL classifier (`classifySameOriginPath` / `classifyUrlTarget`) classifying URLs into:
- **Internal SPA app routes (`spa-route`)**: same-origin `/`, `/workspace`, `/workspace/...`, `/grid`, `/grid/...`, `/plan`, `/plan/...`, `/board`, `/board/...` (plus legacy same-origin tmux tab routes `/{server}/{N}` when applicable)
- **Host-served Web Tile content (`host-web-tile`)**: same-origin `/present/...`, `/proxy/...`, `/files/...`, `/api/plans/<id>/artifacts` or `/api/plans/<id>/artifacts/...`
- **External Web Tile content (`external-web-tile`)**: any other valid `http://` or `https://` origin
- **Fail-closed rejections (`same-origin-blocked` / `invalid`)**: any other same-origin path (e.g. `/api/servers`, `/ws/state`), backslash/dot-segment traversal (`/present/../workspace/alpha`), or non-`http(s)` scheme.

Both `validateGridWebviewUrl` (used by `GridWebviewSurface` on submit and stored render) and terminal link classification/click routing (`app/frontend/src/lib/terminal-links.ts`, `app/frontend/src/components/terminal-link-card.tsx`, `app/frontend/src/components/grid-terminal/grid-terminal.tsx`, `app/frontend/src/app.tsx`) SHALL use this shared classifier so SPA routes are never embedded inside a webview tile and plain-clicking a same-origin `/workspace/...`, `/grid/...`, `/plan/...`, `/board/...`, or `/` terminal link navigates in-app via TanStack Router.

- **GIVEN** a `GridWebviewSurface` or a terminal displaying links
- **WHEN** a same-origin URL `/workspace/alpha/tab_01J...`, `/grid/alpha`, `/plan/p1`, `/board/ops`, `/`, or `/present/../workspace/alpha` is submitted or stored in `GridWebviewSurface`
- **THEN** `validateGridWebviewUrl` rejects it with `{ allowed: false }` and `GridWebviewSurface` renders the blocked overlay (never mounting an `<iframe>`)
- **AND WHEN** `/present/doc.html`, `/proxy/3000/`, `/files/out.png`, `/api/plans/p1/artifacts/report.html`, or `https://example.com` is submitted or stored, **THEN** it is allowed and mounted in the webview
- **AND WHEN** a user plain-clicks a same-origin `/workspace/alpha/tab_01J...#sfc_01J...` or `/plan/p1` link in a terminal (`TerminalClient` or `GridTerminal`), **THEN** the app navigates in-app via TanStack Router and never attempts to embed it in a web tile.

### Non-Goals

- `app/desktop/src/` Electron shell deep-link parser — out of scope for SHL-108 (keeps change scoped to web frontend + Go backend without requiring desktop shell recordings).
- Legacy tmux routes (`/$server`, `/$server/$window`) and `/api/grid/*` backend HTTP endpoints — remain untouched.

### Design Decisions

#### Fixed `/workspace/{ws}[/{tab_id}]` Top-Level Prefix with First-Segment Classification
**Decision**: Mount Grid workspaces/tabs at `/workspace`, `/workspace/$workspace`, and `/workspace/$workspace/$tab` (keeping `/grid*` as `beforeLoad` `replace` redirects) and unify same-origin URL routing around a single first-segment classifier in `app/frontend/src/lib/web-url.ts`.
**Why**: Eliminates root-level collisions between workspace slugs and top-level SPA or Go-handler prefixes (`/plan`, `/board`, `/present`, `/proxy`, `/files`, `/api`) and ensures `GridWebviewSurface` and terminal link clicks always agree on Router vs. Web Tile ownership.
**Rejected**: Keeping bare `/{ws}/{tab_id}` root paths (ambiguous with top-level routes and Go handlers) or maintaining separate allowlists in `GridWebviewSurface` and `terminal-links.ts` (risks self-embed drift and broken terminal clicks).
*Introduced by*: 261228-umbz-canonical-workspace-routes-url-classification

## Tasks

### Phase 1: Core URL Addressing & Classification

- [x] T001 Update Go canonical Grid URL formatting/parsing in `app/backend/internal/tabaddr/ref.go`, `app/backend/internal/gridstore/resolve.go`, and `app/backend/cmd/xk/tab_url.go` to emit `<origin>/workspace/{ws}/{tab_id}[#<surface_id>]` while accepting legacy `/grid/{ws}/{tab_id}`, `/{ws}/{tab_id}`, and `/{ws}/{N}`; update/add Go tests in `app/backend/internal/tabaddr/ref_test.go`, `app/backend/internal/gridstore/resolve_test.go`, `app/backend/cmd/xk/tab_url_test.go`, and `app/backend/api/grid_store_test.go` <!-- R4 -->
- [x] T002 [P] Extend `app/frontend/src/lib/tab-ref.ts` (and unify `app/frontend/src/lib/grid-chords.ts`) with Grid canonical `/workspace/{ws}/{tab_id}` + legacy `/grid/...` / `/{ws}/{tab_id}` parsing and formatting helpers (`buildCanonicalGridUrl`, `buildShortGridAddr`, `gridRoutePath`), and implement the unified first-segment classifier (`classifySameOriginPath`, `classifyUrlTarget`) backing `validateGridWebviewUrl` in `app/frontend/src/lib/web-url.ts`; add Vitest unit tests in `app/frontend/src/lib/tab-ref.test.ts` and `app/frontend/src/lib/web-url.test.ts` <!-- R5, R6 -->

### Phase 2: Router, Grid Navigation & Terminal/Webview Integration

- [x] T003 Register canonical `/workspace`, `/workspace/$workspace`, `/workspace/$workspace/$tab` routes and `/grid*` `beforeLoad` redirects in `app/frontend/src/router.tsx`, and update Grid navigation, copy-link, palette paste-to-jump, and `#<surface_id>|<kind>` fragment handling in `app/frontend/src/components/grid/grid-workspace-page.tsx`, `app/frontend/src/hooks/use-global-palette-actions.ts`, and `app/frontend/src/app.tsx`; update/add tests in `app/frontend/src/components/grid/grid-workspace-page.test.tsx` <!-- R1, R2, R3 -->
- [x] T004 Wire the unified first-segment classifier into `app/frontend/src/lib/terminal-links.ts`, `app/frontend/src/components/terminal-link-card.tsx`, `app/frontend/src/components/grid-terminal/grid-terminal.tsx`, `app/frontend/src/components/grid/surfaces/grid-webview-surface.tsx`, and `app/frontend/src/app.tsx` (`TERMINAL_LINK_EVENT` handlers) so SPA routes never embed in webviews and same-origin `/workspace/...`, `/grid/...`, `/plan/...`, `/board/...`, `/` terminal link clicks navigate in-app via TanStack Router; update/add unit tests in `app/frontend/src/lib/terminal-links.test.ts`, `app/frontend/src/components/grid/surfaces/grid-surface-view.test.tsx`, and `app/frontend/src/app.test.tsx` <!-- R6 -->

### Phase 3: Playwright E2E, Demo Specs & Qualification

- [x] T005 Update `app/frontend/tests/e2e/grid-workspace.spec.ts` (including JSDoc `Proves:`/`Steps:` intent comments for `/workspace/{ws}/{tab_id}`, `/grid*` redirects preserving fragments, webview `/workspace/...` self-embed guard, and same-origin `/workspace/...` terminal link in-app navigation), `app/frontend/tests/e2e/grid-terminal-perf.spec.ts`, and `app/frontend/tests/demo/grid-workspace.demo.ts`, then run bounded backend, frontend, lint, and E2E checks via `just` recipes <!-- R1, R2, R3, R4, R5, R6 -->

## Execution Order

- T001 and T002 are independent and can execute in parallel.
- T003 and T004 depend on T002 (relying on `tab-ref.ts` Grid helpers and `web-url.ts` first-segment classifier).
- T005 runs after T001–T004 are complete.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `app/frontend/src/router.tsx` serves Grid workspaces/tabs at `/workspace`, `/workspace/$workspace`, and `/workspace/$workspace/$tab` ahead of `/$server`.
- [x] A-002 R2: `/grid`, `/grid/$workspace`, and `/grid/$workspace/$tab` redirect cleanly (`replace: true`) to `/workspace...` preserving search params and hash fragments.
- [x] A-003 R3: `GridWorkspacePage`, `useGlobalPaletteActions`, `app.tsx` paste-to-jump, and copy-link actions emit `/workspace/{ws}[/{tab_id}]` URLs and resolve `#<surface_id>` and `#terminal|#webview|#vscode|#gui` fragments.
- [x] A-004 R4: Go `tabaddr.FormatCanonicalGridURL`, `gridstore.ResolveTargetWithOrigin`, and `xk tab url` emit `<origin>/workspace/{ws}/{tab_id}[#<surface_id>]` while `tabaddr.ParseRef` parses canonical `/workspace/...`, legacy `/grid/...`, legacy 2-segment `/{ws}/{tab_id}`, and legacy numeric `/{ws}/{N}` URLs.
- [x] A-005 R5: TypeScript `tab-ref.ts` parses canonical `/workspace/...`, legacy `/grid/...`, legacy `/{ws}/{tab_id}`, and numeric `/{ws}/{N}` URLs and exports `buildCanonicalGridUrl`, `buildShortGridAddr`, and `gridRoutePath`.
- [x] A-006 R6: `web-url.ts` exports a single shared first-segment URL classifier (`spa-route` vs. `host-web-tile` vs. `external-web-tile`) consumed by both `GridWebviewSurface` (`validateGridWebviewUrl`) and terminal link classification/click routing (`terminal-links.ts`, `app.tsx`, `grid-terminal.tsx`).

### Behavioral Correctness

- [x] A-007 R6: Plain-clicking a same-origin `/workspace/{ws}/{tab_id}`, `/grid/...`, `/plan/...`, `/board/...`, or `/` terminal link navigates in-app via TanStack Router and never attempts to open it inside a Web Tile.
- [x] A-008 R6: `GridWebviewSurface` blocks `/workspace`, `/workspace/...`, `/grid/...`, `/plan/...`, `/board/...`, `/`, and path-traversal attempts (e.g. `/present/../workspace/ws_1`) on both submit and stored render while permitting `/present/...`, `/proxy/...`, `/files/...`, `/api/plans/<id>/artifacts/...`, and cross-origin `http(s)://` URLs.

### Scenario Coverage

- [x] A-009 R4: Go tests (`just test-backend`) pass covering `internal/tabaddr`, `internal/gridstore`, `cmd/xk` (`tab_url`), and `api` (`grid_store`).
- [x] A-010 R1: Frontend unit tests (`just test-frontend`) and typecheck/lint (`just lint`) pass covering `tab-ref`, `web-url`, `terminal-links`, `grid-workspace-page`, `grid-surface-view`, and `app`.
- [x] A-011 R2: Playwright E2E tests (`just test-e2e "grid-workspace"`) pass covering `/workspace/{ws}/{tab_id}`, `/grid*` redirects, webview self-embed blocking, and terminal link in-app navigation, with Constitution-compliant `Proves:`/`Steps:` JSDoc comments.

### Edge Cases & Error Handling

- [x] A-012 R4: Malformed 3-segment URLs with unknown prefixes, invalid ULIDs, backslashes, or encoded `..` traversal segments are rejected fail-closed in both Go `tabaddr.ParseRef` and frontend `web-url.ts` classification.
- [x] A-013 R5: Existing legacy tmux `parseTabRef` callers and tests remain 100% backward-compatible with unchanged `TabRef` shapes on non-Grid references.

### Code Quality

- [x] A-014 Pattern consistency: New code follows existing Go and TypeScript naming, type-narrowing (no unnecessary `as` casts), and error-handling conventions from `fab/project/code-quality.md`.
- [x] A-015 No unnecessary duplication: `GridWebviewSurface` and terminal link handlers delegate to the single shared first-segment classifier in `app/frontend/src/lib/web-url.ts`, and `grid-chords.ts` avoids divergent Grid URL parsing logic.
- [x] A-016 Comment hygiene: Comments state invariants and constraints without narrating code or citing change IDs / PR numbers.

### Security

- [x] A-017 R6: No recursive SPA self-embedding is possible in `GridWebviewSurface` or terminal link clicks via path normalization, percent-decoding, backslash, or scheme tricks.

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality and cleans up its superseded helpers/regexes in place without making other existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Serve Grid workspaces/tabs at `/workspace`, `/workspace/$workspace`, `/workspace/$workspace/$tab` with `/grid*` redirecting via `beforeLoad` + `redirect({ replace: true })` preserving search and hash | Specified in SHL-108 Scope §1 and standard TanStack Router v1 redirect pattern | S:95 R:90 A:95 D:95 |
| 2 | Certain | Emit `<origin>/workspace/{ws}/{tab_id}[#<surface_id>]` from `tabaddr.FormatCanonicalGridURL`, `gridstore.ResolveTargetWithOrigin`, `xk tab url`, and TS `buildCanonicalGridUrl` while accepting `/grid/...`, `/{ws}/{tab_id}`, and `/{ws}/{N}` | Specified in SHL-108 Scope §2; aligns Go CLI, API resolve, and TS frontend | S:95 R:85 A:95 D:90 |
| 3 | Certain | Use a single pure first-segment classifier in `app/frontend/src/lib/web-url.ts` distinguishing `spa-route`, `host-web-tile`, `external-web-tile`, `same-origin-blocked`, and `invalid` | Specified in SHL-108 Scope §2; eliminates duplicate allowlists between `GridWebviewSurface` and terminal links | S:95 R:90 A:95 D:95 |
| 4 | Confident | Keep `FormatShortGrid` / `buildShortGridAddr` as `[<host>/]<ws>/<tab_id>[#<surface_id>]` (no `workspace/` prefix) | Consistent with legacy `[<host>/]<server>/@N` short slash addresses | S:70 R:85 A:80 D:75 |
| 5 | Confident | Keep `TabRef` Grid fields optional (`tabId?`, `surfaceId?`, `isGrid?`) and populated only on Grid refs | Preserves backward compatibility for all existing tmux `parseTabRef` callers and `toEqual` tests | S:70 R:85 A:80 D:70 |
| 6 | Confident | Resolve `#terminal`, `#webview`, `#vscode`, `#gui` (and legacy `#tty`, `#web`, `#code`) fragments in `GridWorkspacePage` to the first matching DFS surface in the active tab | Mirrors `gridstore/resolve.go`'s `resolveFragmentInTab` behavior | S:75 R:85 A:75 D:75 |
| 7 | Confident | Keep `app/desktop/src/` untouched | Outside SHL-108 Scope; avoids unnecessary Electron shell demo scope | S:70 R:85 A:75 D:70 |

7 assumptions (3 certain, 4 confident, 0 tentative).
