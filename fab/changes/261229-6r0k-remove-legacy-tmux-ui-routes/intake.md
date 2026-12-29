# Intake: Remove Legacy Tmux Workspace UI Routes & Make `/` Pure Grid-Native

**Change**: 261229-6r0k-remove-legacy-tmux-ui-routes
**Created**: 2026-12-29

## Origin

Initiated from Linear Plan Machine issue **SHL-127** (`PG4 · Remove legacy tmux workspace UI routes & make / pure Grid-native`, part of Plan `Pure HexoMux hexokit-grid` / `6b716d6d3be3`, targeting base branch `grid`). Upstream approval **SHL-125** (`PG2`) locked the **Pragmatic Cutover** plan and file-disjoint parallel wave split from **SHL-124** (`docs/wiki/hexokit-grid-logo-studies.html`, commit `ee578abd2`), running `PG3` (`SHL-126`, Grid logo), `PG4` (`SHL-127`, this change), and `PG5` (`SHL-128`, Plan Machine / `xk riff` / Host Operator backend & `<GridTerminal>` cutover) concurrently before `PG6` (`SHL-129`, dead plumbing & `@xterm/*` teardown).

> **Issue Brief (SHL-127)**: Remove the legacy tmux workspace UI from branch `grid` so `hexokit-grid` is a single, cohesive HexoMux-only UI with zero split-brain tmux/Grid navigation.
> - Remove `/$server` and `/$server/$window` tmux workspace routes from the `grid` router (keep `/`, `/workspace`, `/workspace/$workspace`, `/workspace/$workspace/$tab`, `/plan/$id`, and dev-only harnesses).
> - Make `/` a pure Grid-native Host Overview (Grid workspaces list + create, `hop` repos launchpad, Plans section, system health, and optional one-way `Import from tmux` action).
> - Ensure shared chrome (`TopBar`, `StatusBar`, `PlanPage`, `Settings`, Command Palette) has zero dead links to removed tmux routes and never lists tmux servers as primary workspaces.
> - Frontend typecheck, unit tests, and Playwright E2E pass with `/` and `/workspace/...` pure Grid-native and zero broken tmux route links.
> - Include `just demo` Before/After recording (desktop 1280×800 + mobile 375×812) in PR body.
> - Targets branch `grid`.

## Why

On branch `grid` (`hexokit-grid` / `xk-grid`), the HexoMux Grid workspace UI (`/workspace`, `/workspace/$workspace`, `/workspace/$workspace/$tab`) has reached full sidebar, top-bar, status-bar, and surface-polish parity (`SHL-112`, `SHL-113`, `SHL-114`). However, the app still ships the entire legacy tmux workspace shell (`ServerShell` / `AppShell` at `/$server` and `/$server/$window`) alongside it, and `/` (`HostOverviewPage`) still renders tmux servers as primary workspaces, auto-redirects to `/home/@N`, mounts the legacy tmux `<Sidebar>`, and routes `+ New workspace`, `Repos (hop)`, `PlanPage` links, `SystemCard` View buttons, and Command Palette navigation to `/$server` / `/$server/$window`.

Leaving both UI surfaces mounted causes split-brain navigation: users opening `/` or launching a `hop` repo land in legacy tmux workspaces instead of HexoMux Grid workspaces, while TopBar, StatusBar, Settings, and Command Palette advertise removed/legacy tmux concepts. Removing the legacy tmux workspace routes now—while respecting the file-disjoint boundary with parallel `PG3` (`SHL-126`) and `PG5` (`SHL-128`) and deferring shared `<TerminalClient>` / `@xterm/*` deletion to `PG6` (`SHL-129`)—makes `hexokit-grid` a single cohesive Grid-native UI without merge conflicts across the parallel wave.

## What Changes

### 1. Router & App Shell Cutover (`router.tsx`, `app.tsx`)

- **`app/frontend/src/router.tsx`**:
  - Remove `serverLayoutRoute` (`/$server`), `serverIndexRoute`, `terminalRoute` (`/$server/$window`), and the `ServerShell` import.
  - Keep:
    - `/` (`indexRoute` → `HostOverviewPage`)
    - `/workspace`, `/workspace/$workspace`, `/workspace/$workspace/$tab` (`GridWorkspacePage`)
    - `/grid`, `/grid/$workspace`, `/grid/$workspace/$tab` (`beforeLoad` `replace: true` redirects to `/workspace*`)
    - `/plan/$id` (`PlanPage`)
    - Dev-only harnesses under `import.meta.env.DEV`: `/__controls` (`ControlGalleryPage`) and `/__grid-terminal` (`GridTerminalHarnessPage`)
    - `appLayoutRoute.notFoundComponent = NotFoundPage` — any unmatched legacy URL (`/<server>`, `/<server>/<window>`, `/board/...`) falls through cleanly to `NotFoundPage` inside `AppLayout` below the persistent `TopBar` with zero redirect loops.
  - Update the canonical page-name glossary comment above `routeTree`.
- **`app/frontend/src/app.tsx`**:
  - Remove `ServerShell` and `AppShell` (lines ~1442–8605) along with their exclusively-legacy imports (`SurfaceLayout`, `SessionTiles`, `TmuxCommandsDialog`, `Sidebar`, `StatusBar`, `BottomBar`, `ComposeStrip`, `TerminalActivityTabs`, `buildFitWindowActions`, `relayMux`, tmux `selectWindow`/`killWindow`/etc.).
  - Keep `RootWrapper`, `AppLayout`, `AppLayoutContent`, and `RootTopBar`.
  - Remove `<ServerDialogsProvider>` / `<ServerDialogs />` tmux create/kill server dialog mount (Grid workspace create/delete is handled via Grid APIs).
  - Update the root `TERMINAL_LINK_EVENT` listener in `AppLayoutContent`:
    - Same-origin Grid canonical tab URLs (`/workspace/{ws}/{tab_id}#...`) navigate in-app to `/workspace/$workspace/$tab` preserving hash fragments; remote Grid URLs in Electron shell use `openShellHostPath`.
    - Same-origin SPA routes (`/`, `/workspace*`, `/grid*`, `/plan/*`) navigate via `navigateToClassifiedSpaRoute`.
    - Legacy tmux tab URLs (`/{server}/{N}`) and legacy tmux file/web-tile fallbacks no longer call `navigate({ to: "/$server/$window" })` — non-Grid external/unresolved URLs open via `window.open(..., "_blank", "noopener,noreferrer")` (and file links without a Grid handler toast cleanly with Copy).
  - Update `WorkspaceLauncherOverlay` (`⌘N`) wiring in `AppLayoutContent` so it lists and jumps to Grid workspaces (`/workspace/$workspace`) and creates Grid workspaces via `useCreateWorkspace` / `useCloneHopWorkspace` (no `handleLauncherNewGroup` tmux group creation or `/$server` jump).
  - Update `hideTopBar` zen check so it applies to `/workspace/$workspace/$tab` (or removes dead `zenWindowParam` tmux check while preserving `popoutChromeless`).

### 2. Pure Grid-Native Host Overview `/` (`host-overview-page.tsx` + `grid_import.go`)

- **Shell & Chrome**:
  - Mount `HostOverviewPage` inside `<Shell>` with `<GridSidebar />` (wired to Grid host data from `fetchGridHost()`, selecting/creating/renaming/deleting Grid workspaces and navigating to `/workspace/$workspace`) and expandable `<GridStatusBar />`.
  - Register `useRegisterTopBarSlot` with Grid host connection state and sidebar toggle.
  - Remove the `DEFAULT_HOME_SERVER` auto-redirect to `/home/@N` (`lib/initial-landing.ts` tmux home redirect) and remove the tmux `RecoverySection` (`components/recovery-section.tsx`) and its recovery palette actions.
- **Page Zones (in user-intent order)**:
  1. **Workspaces (Grid-native)**:
     - Fetches `ReconciledHost` via `fetchGridHost()` (`GET /api/grid/host`) on mount and refreshes after mutations.
     - Renders Grid workspaces in `host.workspace_order` order with drag-to-reorder via `reorderGridWorkspaces` (`POST /api/grid/workspaces/order`).
     - Each card displays workspace `name` (with `ShieldGlyph` when `protected` and `scratch` badge when `ephemeral`), `{tab_count} tab(s)` + live `mux_running` dot, and abbreviated `default_cwd`. Clicking navigates directly to `/workspace/$workspace` (using `ws.slug`).
     - Includes `+ New workspace` dashed card opening a Grid workspace creation flow (`CreateWorkspaceDialog` → `createGridWorkspace` + initial terminal tab via `createGridTab` → navigate to `/workspace/$slug/$tab`).
  2. **Plans** (conditional on 1+ plans from `usePlanQueue` / `usePlanList({ includeUnbound: true })`):
     - Keeps existing bound `◈` / unbound `◇` cards, counts pills (`Needs You`, `Running`, `In Review`, `Waiting Cap`, `Blocked`, `Done`, `HITL Quiescent`, `Plan Complete`), and navigation to `/plan/$id`.
  3. **Repos (hop)** (conditional on `hopData.status === "ready" | "unconfigured"`):
     - Retains `Scan repos with hop` onboarding card (`unconfigured`), `↻ Scan` collapsible preview/apply bar (`ready`), inline filter when `repos.length > 6`, and open-workspace badge matching Grid workspaces' `default_cwd` against `repo.path`.
     - Clicking `+ New` creates a Grid workspace (`default_cwd: repo.path`) with an initial terminal tab and navigates to `/workspace/$slug/$tab`.
     - Clicking `Clone & new` creates a Grid workspace whose initial terminal surface runs `hop clone <repo.name>` (or `git clone`) visibly in `<GridTerminal>` and navigates to `/workspace/$slug/$tab`.
  4. **Import from tmux** (optional, one-way read-only bridge):
     - Queries live tmux servers on mount via existing `GET /api/servers`, filtering out infrastructure servers (`!isInfraServer(s.name)`).
     - **Zero footprint when empty**: if zero user tmux servers exist (or the fetch fails), the section renders nothing.
     - When 1+ user tmux servers exist, renders a secondary `Import from tmux` section (`data-testid="host-import-tmux-section"`) clearly labeled as a one-way read-only import (source tmux servers are never modified and never listed in the primary Workspaces grid).
     - Each row displays the tmux server name, group/tab counts, and an `Import` button calling `importTmuxWorkspace` (`POST /api/grid/import-tmux`). On success, toasts the imported workspace summary, refreshes `fetchGridHost()`, and offers/navigates to `/workspace/$slug`.
  5. **Host Health**:
     - Renders `<SystemCard />` (daemon version/uptime/port + Restart + autostart + Settings + live status of `jobs` and `code-server` sibling services, **without** dead `/$server/$window` `View` buttons) and `<HostMetrics />`.
  6. **Services**:
     - Renders listening TCP ports from `useHostServices()`. Clicking `Open in tab` creates a `webview` surface pointing to `/proxy/<port>/` inside the first non-protected Grid workspace (or creates a `services` Grid workspace if none exists) via `createGridTab` and navigates to `/workspace/$slug/$tab`.
- **Backend HTTP Bridge (`app/backend/api/grid_import.go` + `app/backend/api/router.go`)**:
  - Register `r.Post("/api/grid/import-tmux", s.handleGridImportTmux)` (Constitution IX: uniform `POST` for mutations).
  - Request JSON: `{ "server": string, "slug"?: string, "name"?: string }`.
  - Validates `server` with `validate.ValidateServerName`, captures the read-only tmux snapshot with `snapshot.CaptureServer(ctx, req.Server)` under a 10 s timeout (`context.WithTimeout`), and calls `gridstore.ImportTmuxSnapshot(svc.Store(), snap, gridstore.ImportTmuxOptions{ Slug: req.Slug, Name: req.Name })` (auto-uniquing the slug with `-2`, `-3`, … if the caller omitted `slug` and the normalized server name already exists in `state.db`, or returning `409 duplicate_slug` when an explicit `slug` collides).
  - Returns `200 OK` with `{ "workspace": WorkspaceDoc, "host": HostDoc }`.
  - Add corresponding frontend client function `importTmuxToGrid` in `app/frontend/src/api/grid-client.ts` and Go unit tests in `app/backend/api/grid_import_test.go`.

### 3. Shared Chrome, PlanPage, Settings & Command Palette Cleanup

- **`TopBar` & `useTopBarMode`** (`components/top-bar.tsx`, `hooks/use-top-bar-mode.ts`):
  - Narrow `TopBarMode` to `"host" | "workspace" | "plan"` (drop `"terminal"` and `"server"`).
  - Remove legacy `server` / `terminal` breadcrumb, heading, surface-toggle, and `/$server` navigation branches in `top-bar.tsx`.
  - Update `useTopBarMode.ts` to derive `"plan"` (`/plan/$id`), `"workspace"` (`/workspace*`), or `"host"` (`/` and `NotFoundPage`) with zero `serverParam` / `windowParam` legacy tmux logic.
- **`PlanPage` & Plan navigation** (`components/plan/plan-page.tsx`, `mobile-plan-view.tsx`, `issue-inspector.tsx`, `plan-clear-queue/drawer.tsx`, `plan-clear-queue/use-sweep.ts`):
  - Replace legacy `<Sidebar>` and `<StatusBar>` in `PlanPage` with `<GridSidebar>` and `<GridStatusBar>` wired to `fetchGridHost()`.
  - Update bound workspace chips from `<Link to="/$server" params={{ server: ws }}>` to `<Link to="/workspace/$workspace" params={{ workspace: ws }}>`.
  - Update issue tab focus / chart navigation in `issue-inspector.tsx`, `mobile-plan-view.tsx`, `plan-clear-queue/drawer.tsx`, and `plan-clear-queue/use-sweep.ts` to navigate to `/workspace/$workspace/$tab` (falling back to `/workspace/$workspace` when tab ID is absent).
  - **Disjointness guard (PG5)**: leave `<PlanOperatorPane>` internals and `<QuakeTerminal>`'s `<TerminalClient>` mount untouched for `SHL-128`; update ONLY their `navigate({ to: "/$server..." })` call sites (1 site in `plan-operator-pane.tsx`, 4 sites in `quake-terminal.tsx`) to Grid routes so TypeScript's strict TanStack Router type registry compiles cleanly.
- **Command Palette & Global Hooks** (`hooks/use-global-palette-actions.ts`, `hooks/use-create-workspace.ts`, `hooks/use-agent-link-notice.ts`, `hooks/use-update-click.ts`, `lib/palette/nav.ts`, `components/compose-strip.tsx`, `components/grid/surfaces/grid-terminal-surface.tsx`):
  - `lib/palette/nav.ts` & `use-global-palette-actions.ts`: remove `onTmuxServer` / `Go: Workspace` (`/$server`) and tmux `Workspace: Overview {name}` / tmux server-switch actions. Add Grid workspace palette navigation (`Go: Host` → `/`, `Go: Workspaces` → `/workspace`, `Workspace: Switch to <name>` → `/workspace/$slug` from `fetchGridHost()`).
  - `hooks/use-create-workspace.ts`: rewrite `useCreateWorkspace` and `useCloneHopWorkspace` to create Grid workspaces via `createGridWorkspace` + `createGridTab` and navigate directly to `/workspace/$workspace/$tab`.
  - `hooks/use-agent-link-notice.ts` & `hooks/use-update-click.ts`: remove `/$server/$window` route navigation; route Grid targets to `/workspace/$workspace/$tab` (or `/workspace`).
  - `components/grid/surfaces/grid-terminal-surface.tsx` & `components/compose-strip.tsx`: remove legacy `/$server/$window` fallback navigation.
- **`Settings` (`components/settings-shortcuts-panel.tsx`)**:
  - Remove the legacy tmux `GET /api/keybindings` section and `"tmux"` jump chip from the Shortcuts panel (there is no current tmux server route on `grid`), updating placeholder copy (`"filter all shortcuts — app & custom…"`). Verify all other Settings tabs (`General`, `Appearance`, `Hosts`, `Agents`, `Shortcuts`, `Advanced`) carry zero dead `/$server` links.
- **Legacy Tmux-Only Route Component Removal (PG4 scope; PG6 deletes remaining dead plumbing)**:
  - Delete tmux-only route components that have zero remaining callers after `AppShell`/`HostOverviewPage`/`PlanPage` cutover:
    - `components/session-tiles/*`
    - `components/recovery-section.tsx`
    - `components/server-dialogs.tsx`
    - `components/pinned-window-fit.tsx`
    - `components/tmux-commands-dialog.tsx`
    - `components/surface-layout.tsx`
    - Legacy tmux sidebar modules (`components/sidebar/index.tsx`, `window-row.tsx`, `session-row.tsx`, `server-card.tsx`, `host-panel.tsx`, `status-panel.tsx`, `work-filter-bar.tsx`, `kill-dialog.tsx`) while **explicitly preserving** all shared leaf primitives (`sidebar/icons.tsx`, `sidebar/plans-section.tsx`, `sidebar/registers.ts`, `sidebar/row-flyout-card.tsx`, `sidebar/section-rail.tsx`, `sidebar/agent-preset-chooser.tsx`, `sidebar/marker-pad.tsx`, `sidebar/anchored-popover.tsx`, `sidebar/collapsible-panel.tsx`).
  - **Deferred to PG6 (`SHL-129`)**: keep `components/terminal-client.tsx`, `lib/relay-mux.ts`, `@xterm/*` packages in `package.json`, and `SessionContext` until `PG5` (`SHL-128`) migrates `QuakeTerminal` and `PlanOperatorPane` to `<GridTerminal>`.
  - **Zero overlap with PG3 (`SHL-126`)**: do NOT touch `logo-spinner.tsx`, `pwa.go`, `icontint.go`, `health.go`, `instance-name-context.tsx`, or icon assets.

### 4. Tests & PR Evidence (`just demo`)

- Update affected frontend unit tests (`use-top-bar-mode.test.tsx`, `top-bar.test.tsx`, `host-overview-page` tests, `settings-shortcuts-panel.test.tsx`, `plan-clear-queue/drawer.test.tsx`, `use-global-palette-actions` / `nav` tests, etc.) and remove unit tests exclusively covering deleted legacy tmux components.
- Add Go unit tests in `app/backend/api/grid_import_test.go` covering `POST /api/grid/import-tmux` (happy path, slug auto-uniquing, explicit slug conflict `409`, invalid server name `400`, missing server error).
- E2E suite (`app/frontend/tests/e2e/`):
  - Remove legacy tmux-route-only specs that exclusively test deleted `/$server` and `/$server/$window` routes (matching the `SHL-109` board-retirement precedent on branch `grid`).
  - Update surviving shared specs (`host-health-home.spec.ts`, `host-system-card.spec.ts`, `plan-dag.spec.ts`, `plan-clear-queue.spec.ts`, `settings-*.spec.ts`, `top-bar-*.spec.ts`, `announcements.spec.ts`, `telemetry*.spec.ts`, etc.) to target `/` and `/workspace/...` with zero `/$server` navigation.
  - Add pure-Grid Host Overview & legacy-route NotFound E2E coverage proving `/` renders Grid workspaces, workspace creation, `hop` launchpad, Plans, Host Health, optional `Import from tmux` one-way import, and `/<legacy-server>` → `NotFoundPage`.
- **PR Evidence**: Add `app/frontend/tests/demo/grid-host-overview.demo.ts` and generate Before/After recordings via `just demo grid-host-overview --before grid` covering both desktop (`1280×800`) and mobile (`375×812`) viewports, embedded in the PR body.

## Affected Memory

- `hexokit/ui/routes-and-shell`: (modify) Remove `/$server` and `/$server/$window` route rows, `AppShell`/`ServerShell` URL-as-bookmark/SessionTiles/RecoverySection/Home-redirect prose; document pure Grid-native Host Overview `/` (Grid workspaces, Plans, hop launchpad, optional `Import from tmux` bridge, Host Health, Services) and unmatched legacy paths falling through to `NotFoundPage`.
- `hexokit/ui/top-bar`: (modify) Narrow `TopBarMode` to `host | workspace | plan` and remove legacy `server`/`terminal` mode documentation.
- `hexokit/ui/sidebar`: (modify) Document `<GridSidebar>` as the sole workspace sidebar across `/`, `/workspace*`, and `/plan/$id`, replacing the retired legacy tmux `<Sidebar>`.
- `hexokit/ui/status-signals`: (modify) Document `<GridStatusBar>` across `/`, `/workspace*`, and `/plan/$id` and removal of legacy tmux `tmx %id` status-bar segments.
- `hexokit/ui/keyboard-and-palette`: (modify) Update global navigation, workspace switch/create, and `hop` palette entries to target Grid `/workspace*` routes; remove tmux server overview/switch/recovery entries and Settings Shortcuts tmux section.
- `hexokit/api-and-sockets`: (modify) Document `POST /api/grid/import-tmux` read-only tmux-to-Grid workspace import endpoint.

## Impact

- **Frontend routing & core shell**: `app/frontend/src/router.tsx`, `app/frontend/src/app.tsx`, `app/frontend/src/hooks/use-top-bar-mode.ts`, `app/frontend/src/components/top-bar.tsx`
- **Host Overview & Grid client**: `app/frontend/src/components/host-overview-page.tsx`, `app/frontend/src/components/system-card.tsx`, `app/frontend/src/api/grid-client.ts`, `app/frontend/src/hooks/use-create-workspace.ts`
- **Plan & shared chrome**: `app/frontend/src/components/plan/{plan-page,mobile-plan-view,issue-inspector,plan-operator-pane}.tsx`, `app/frontend/src/components/plan-clear-queue/{drawer,use-sweep}.ts`, `app/frontend/src/components/quake-terminal.tsx` (minimal route-target typing updates only), `app/frontend/src/components/settings-shortcuts-panel.tsx`, `app/frontend/src/hooks/{use-global-palette-actions,use-agent-link-notice,use-update-click}.ts`, `app/frontend/src/lib/palette/nav.ts`, `app/frontend/src/components/grid/surfaces/grid-terminal-surface.tsx`, `app/frontend/src/components/compose-strip.tsx`
- **Backend HTTP bridge**: `app/backend/api/grid_import.go`, `app/backend/api/grid_import_test.go`, `app/backend/api/router.go`
- **Removed legacy UI components**: `components/session-tiles/*`, `components/recovery-section.tsx`, `components/server-dialogs.tsx`, `components/pinned-window-fit.tsx`, `components/tmux-commands-dialog.tsx`, `components/surface-layout.tsx`, legacy tmux sidebar modules (`components/sidebar/{index,window-row,session-row,server-card,host-panel,status-panel,work-filter-bar,kill-dialog}.tsx`)
- **Constitution IV**: `fab/project/constitution.md` § IV Minimal Surface Area notes transitional tmux routes "until GR5" — now retired on branch `grid`; hydrate updates memory (and constitution note if appropriate, or leave constitution untouched unless needed).
- **Tests & demos**: frontend Vitest unit tests, Go API tests, Playwright E2E suite, and `app/frontend/tests/demo/grid-host-overview.demo.ts`.

## Open Questions

None — all scope boundaries, file-disjoint ownership splits, and cutover choices were locked in upstream approval **SHL-125** (`PG2`) and the `SHL-124` migration blueprint.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Remove `/$server` and `/$server/$window` routes so legacy URLs fall through to `NotFoundPage` inside `AppLayout`, while keeping `/`, `/workspace*`, `/grid*` redirects, `/plan/$id`, and dev-only harnesses | Explicitly specified by SHL-127 issue brief and SHL-125/SHL-124 blueprint | S:95 R:85 A:95 D:95 |
| 2 | Certain | Respect parallel wave disjointness: do not edit PG3 (`logo-spinner.tsx`, `pwa.go`, `icontint.go`, `health.go`, `instance-name-context.tsx`) or PG5 backend/operator internals (`plans*.go`, `riff.go`, `operator*.go`, `<TerminalClient>` mounts); update only `navigate({ to: "/$server..." })` call sites in `quake-terminal.tsx` and `plan-operator-pane.tsx` required by TanStack Router's strict type registry | SHL-125 approved parallel PG3/PG4/PG5 split; TanStack Router `Register` fails `tsc --noEmit` on any removed route literal | S:90 R:80 A:95 D:85 |
| 3 | Certain | Defer deletion of `terminal-client.tsx`, `relay-mux.ts`, `@xterm/*` packages, and `SessionContext` teardown to PG6 (`SHL-129`), while deleting zero-caller legacy tmux UI route components (`AppShell`, `ServerShell`, `session-tiles`, `recovery-section`, `server-dialogs`, `pinned-window-fit`, `tmux-commands-dialog`, `surface-layout`, legacy tmux `sidebar/index.tsx` & tmux-only sub-modules) in PG4 | `QuakeTerminal` and `PlanOperatorPane` still mount `<TerminalClient>` until PG5 lands; SHL-124 explicitly assigns `@xterm/*` teardown to PG6 | S:90 R:80 A:90 D:85 |
| 4 | Certain | Add `POST /api/grid/import-tmux` in `app/backend/api/grid_import.go` wrapping existing `snapshot.CaptureServer` + `gridstore.ImportTmuxSnapshot`, and enumerate live non-infra tmux servers via existing `GET /api/servers` only for the conditional `Import from tmux` card on `/` (zero footprint when none exist) | Follows Constitution III (wrap existing store/snapshot helpers) and IX (uniform `POST` for mutations) and SHL-124/SHL-125 pragmatic cutover | S:85 R:85 A:90 D:80 |
| 5 | Confident | Remove legacy tmux-route-only Playwright E2E specs (`/$server` & `/$server/$window`) on branch `grid` while updating shared specs and adding Grid Host Overview + legacy-route NotFound E2E coverage | Matches `SHL-109` (Retire Legacy Boards on Grid, `6ad884da3`) precedent so `just test-e2e` and CI pass cleanly with zero broken tmux routes | S:75 R:70 A:80 D:65 |
| 6 | Confident | Services section `Open in tab` on `/` adds a `/proxy/<port>/` webview tab to the first non-protected Grid workspace (or creates a `services` Grid workspace if none exists) and navigates to `/workspace/$slug/$tab` | Preserves existing `/` Services port-open workflow on pure Grid without requiring a tmux server | S:65 R:90 A:80 D:70 |
| 7 | Certain | Drop the legacy tmux keybinding section (`GET /api/keybindings`) from `Settings → Shortcuts` since no tmux server route exists on `grid` | Eliminates dead tmux chrome/copy in Settings while keeping app, global, terminal, and custom shortcut bindings intact | S:75 R:85 A:85 D:75 |
| 8 | Certain | Record `just demo` Before/After video (`grid-host-overview.demo.ts`) against `grid` on both desktop (1280×800) and mobile (375×812) viewports | Explicitly required by SHL-127 acceptance criteria and Constitution § PR Evidence | S:95 R:90 A:95 D:95 |

8 assumptions (6 certain, 2 confident, 0 tentative, 0 unresolved).
