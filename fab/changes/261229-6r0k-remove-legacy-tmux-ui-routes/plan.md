# Plan: Remove Legacy Tmux Workspace UI Routes & Make `/` Pure Grid-Native

**Change**: 261229-6r0k-remove-legacy-tmux-ui-routes
**Intake**: `intake.md`

## Requirements

### Routing & Shell: Pure Grid Route Table

#### R1: Retire Legacy Tmux Workspace Routes
`app/frontend/src/router.tsx` SHALL remove `serverLayoutRoute` (`/$server`), `serverIndexRoute`, and `terminalRoute` (`/$server/$window`) from `routeTree`, keeping only `/`, `/workspace`, `/workspace/$workspace`, `/workspace/$workspace/$tab`, `/grid*` (`replace: true` redirects to `/workspace*`), `/plan/$id`, and dev-only harnesses (`/__controls`, `/__grid-terminal`). Unmatched paths (including legacy `/<server>` and `/<server>/<window>` URLs) MUST fall through to `appLayoutRoute.notFoundComponent` (`NotFoundPage`) inside `AppLayout` below the persistent `TopBar` with zero redirect loops.

- **GIVEN** a user navigates to `/legacy-server` or `/legacy-server/0`
- **WHEN** TanStack Router matches `routeTree`
- **THEN** `NotFoundPage` renders inside `AppLayout` below the persistent `TopBar`
- **AND** `TopBar` displays `Host` mode with no unhandled console errors or navigation loops

#### R2: Remove `ServerShell` & `AppShell` From Root Shell
`app/frontend/src/app.tsx` SHALL remove `ServerShell`, `AppShell`, and the `<ServerDialogsProvider>` / `<ServerDialogs />` tmux server dialog mount while preserving `RootWrapper`, `AppLayout`, `AppLayoutContent`, and `RootTopBar`. The root `TERMINAL_LINK_EVENT` listener and `⌘N` `WorkspaceLauncherOverlay` wiring in `AppLayoutContent` MUST route Grid canonical tab links and workspace jumps exclusively to `/workspace/$workspace` or `/workspace/$workspace/$tab` (never calling `navigate` to `/$server` or `/$server/$window`), falling back to `window.open(..., "_blank", "noopener,noreferrer")` for external/non-Grid URLs.

- **GIVEN** a Grid canonical tab link `/workspace/demo/tab_01#sfc_01` is plain-clicked in a terminal
- **WHEN** `AppLayoutContent`'s `TERMINAL_LINK_EVENT` listener handles it
- **THEN** the SPA navigates in-app to `/workspace/$workspace/$tab` preserving the hash fragment
- **GIVEN** a user opens the `⌘N` `WorkspaceLauncherOverlay` on any route
- **WHEN** they select an existing workspace or create a new workspace
- **THEN** it lists Grid workspaces from `fetchGridHost()` and navigates to `/workspace/$workspace` or `/workspace/$workspace/$tab`

### Host Overview (`/`): Pure Grid-Native Home

#### R3: Pure Grid Workspaces, Plans, `hop` Launchpad, Host Health & Services on `/`
`app/frontend/src/components/host-overview-page.tsx` SHALL render `/` inside `<Shell>` with `<GridSidebar />` and expandable `<GridStatusBar />`, registering its sidebar toggle and Grid host connection state via `useRegisterTopBarSlot`. It MUST remove tmux server tiles, the `DEFAULT_HOME_SERVER` auto-redirect to `/home/@N`, and tmux `RecoverySection`, and render zones in order:
1. **Workspaces**: Grid workspaces from `fetchGridHost()` ordered by `workspace_order`, supporting drag-to-reorder (`reorderGridWorkspaces`), workspace status (`tab_count`, `mux_running` indicator, `protected` shield, `ephemeral` scratch badge, abbreviated `default_cwd`), click-to-open `/workspace/$workspace`, and `+ New workspace` creating a Grid workspace + initial terminal tab and navigating to `/workspace/$workspace/$tab`.
2. **Plans** (conditional on 1+ plans): bound/unbound plan cards linking to `/plan/$id`.
3. **Repos (`hop`)** (conditional on `ready` | `unconfigured`): scan/preview/filter cards whose `+ New` creates a Grid workspace with `default_cwd: repo.path` + initial terminal tab and whose `Clone & new` creates a Grid workspace with an initial terminal surface running `hop clone <repo>` visibly in `<GridTerminal>`.
4. **Import from tmux** (conditional — see R4).
5. **Host Health**: `<SystemCard />` (daemon version/uptime/port, Restart, autostart, Settings, and live sibling service status for `jobs`/`code-server` with zero dead `/$server/$window` View buttons) plus `<HostMetrics />`.
6. **Services**: listening TCP ports from `useHostServices()` whose `Open in tab` creates a `/proxy/<port>/` `webview` tab inside the first non-protected Grid workspace (or creates a `services` Grid workspace when none exists) and navigates to `/workspace/$workspace/$tab`.

- **GIVEN** a host with Grid workspaces `alpha` and `beta` and one `hop` repo `hexokit`
- **WHEN** the user opens `/`
- **THEN** `/` renders `alpha` and `beta` from `GET /api/grid/host` inside the Workspaces zone and `<GridSidebar />`, never listing tmux servers as primary workspaces
- **AND** clicking `alpha` navigates to `/workspace/alpha`, and clicking `+ New` on `hexokit` creates a Grid workspace rooted at `hexokit`'s path and navigates to `/workspace/<slug>/<tab>`

#### R4: Optional One-Way Read-Only `Import from tmux` Bridge
`app/backend/api/grid_import.go` SHALL register `POST /api/grid/import-tmux` in `app/backend/api/router.go` accepting `{"server": "<name>", "slug"?: "<slug>", "name"?: "<name>"}`. It MUST validate `server` via `validate.ValidateServerName`, capture the tmux server read-only via `snapshot.CaptureServer` under a bounded `context.WithTimeout` (10 s), and import it via `gridstore.ImportTmuxSnapshot` (auto-uniquing the slug `-2`, `-3`, … when `slug` is omitted and collides, or returning `409` with `code: "duplicate_slug"` when an explicit `slug` collides), returning `200 OK` with `{"workspace": WorkspaceDoc, "host": HostDoc}` without modifying the source tmux server. `HostOverviewPage` SHALL fetch live tmux servers via `GET /api/servers` filtered to `!isInfraServer(name)` and render the `Import from tmux` section (`data-testid="host-import-tmux-section"`) ONLY when 1+ user tmux servers exist (zero footprint otherwise), with per-server `Import` buttons calling `importTmuxToGrid` in `app/frontend/src/api/grid-client.ts`.

- **GIVEN** one live non-infra tmux server `legacy-dev` exists on the host
- **WHEN** the user clicks `Import` on `legacy-dev` in `/` → `Import from tmux`
- **THEN** `POST /api/grid/import-tmux` creates a new Grid workspace from the read-only snapshot, refreshes Grid workspaces, and navigates to `/workspace/<imported-slug>`
- **AND** the source tmux server `legacy-dev` is left untouched
- **GIVEN** zero non-infra tmux servers exist on the host
- **WHEN** `/` renders
- **THEN** `host-import-tmux-section` is omitted completely

### Shared Chrome, PlanPage, Settings & Palette

#### R5: Narrow `TopBar` Modes & Cut Over `PlanPage`, Settings, and Command Palette to Pure Grid
- `app/frontend/src/components/top-bar.tsx` and `app/frontend/src/hooks/use-top-bar-mode.ts` SHALL narrow `TopBarMode` to `"host" | "workspace" | "plan"` (removing `"terminal"` and `"server"` modes and all `/$server` links/branches).
- `app/frontend/src/components/plan/plan-page.tsx` SHALL mount `<GridSidebar />` and `<GridStatusBar />` instead of legacy tmux `<Sidebar>` / `<StatusBar>`, and link bound workspace chips to `/workspace/$workspace`.
- Plan navigation helpers (`issue-inspector.tsx`, `mobile-plan-view.tsx`, `plan-clear-queue/drawer.tsx`, `plan-clear-queue/use-sweep.ts`) and shared hooks (`use-create-workspace.ts`, `use-global-palette-actions.ts`, `use-agent-link-notice.ts`, `use-update-click.ts`, `lib/palette/nav.ts`, `compose-strip.tsx`, `grid-terminal-surface.tsx`) MUST contain zero `navigate({ to: "/$server..." })` or `<Link to="/$server...">` calls; global palette navigation SHALL expose `Go: Host`, `Go: Workspaces` (`/workspace`), and `Workspace: Switch to <name>` (`/workspace/$slug`) from Grid workspaces.
- `app/frontend/src/components/settings-shortcuts-panel.tsx` SHALL remove the legacy tmux `GET /api/keybindings` section and `"tmux"` jump chip while preserving app, global, terminal, and custom shortcut bindings.
- `app/frontend/src/components/quake-terminal.tsx` and `app/frontend/src/components/plan/plan-operator-pane.tsx` SHALL update ONLY their `navigate({ to: "/$server..." })` call sites to Grid workspace navigation so strict TanStack Router typing compiles without overlapping PG5 (`SHL-128`)'s `<TerminalClient>` → `<GridTerminal>` migration.

- **GIVEN** the user opens `/plan/$id`, Settings (`?settings=shortcuts`), or Command Palette (`Cmd+K`)
- **WHEN** they inspect workspace navigation links, sidebar rows, or palette actions
- **THEN** zero links target `/$server` or `/$server/$window`, zero tmux servers are listed as primary workspaces, and `TopBar` / `GridStatusBar` render cleanly across desktop and mobile

#### R6: Delete Zero-Caller Legacy Tmux Route Components & Respect Parallel Ownership
PG4 SHALL delete zero-caller legacy tmux UI route modules:
- `app/frontend/src/components/session-tiles/`
- `app/frontend/src/components/recovery-section.tsx`
- `app/frontend/src/components/server-dialogs.tsx`
- `app/frontend/src/components/pinned-window-fit.tsx`
- `app/frontend/src/components/tmux-commands-dialog.tsx`
- `app/frontend/src/components/surface-layout.tsx`
- Legacy tmux sidebar modules (`components/sidebar/{index,window-row,session-row,server-card,host-panel,status-panel,work-filter-bar,kill-dialog}.tsx` and their exclusive tests) while preserving shared leaf primitives (`sidebar/icons.tsx`, `plans-section.tsx`, `registers.ts`, `row-flyout-card.tsx`, `section-rail.tsx`, `agent-preset-chooser.tsx`, `marker-pad.tsx`, `anchored-popover.tsx`, `collapsible-panel.tsx`).

PG4 MUST NOT modify PG3 (`SHL-126`) files (`logo-spinner.tsx`, `pwa.go`, `icontint.go`, `health.go`, `instance-name-context.tsx`, icon assets) or PG5 (`SHL-128`) backend plan/riff/operator packages, and MUST retain `terminal-client.tsx`, `relay-mux.ts`, and `@xterm/*` packages for PG6 (`SHL-129`).

- **GIVEN** `tsc --noEmit`, `just test-frontend`, `just test-backend`, and `vite build` run after removal
- **WHEN** the build and test suites execute
- **THEN** zero dangling imports or type errors exist, and `git diff --name-only` touches zero PG3 or PG5 backend files

### Verification & PR Evidence

#### R7: Unit, E2E & `just demo` Verification
- Frontend typecheck (`tsc --noEmit`), Vitest unit tests (`just test-frontend`), Go backend tests (`just test-backend` including `api/grid_import_test.go`), and Playwright E2E tests (`just test-e2e`) SHALL pass with `/` and `/workspace/...` pure Grid-native and zero broken tmux route links.
- Legacy tmux-route-only Playwright E2E specs (specs exclusively testing retired `/$server` and `/$server/$window` routes) SHALL be removed on branch `grid`; surviving shared specs SHALL be updated to `/` and `/workspace/...`; new E2E coverage SHALL verify `/` Grid workspaces, workspace creation, `hop` launchpad, Plans, Host Health, conditional `Import from tmux`, and legacy `/<server>` → `NotFoundPage`. Every Playwright `test()` MUST include a JSDoc `Proves:` + `Steps:` intent comment per Constitution § Test Intent Comments.
- `app/frontend/tests/demo/grid-host-overview.demo.ts` SHALL exercise `/` pure Grid Host Overview + `/workspace/$slug` navigation + legacy route `NotFoundPage` so `just demo grid-host-overview --before grid` produces Before/After recordings at both desktop (1280×800) and mobile (375×812).

- **GIVEN** the isolated test rig via `just` recipes
- **WHEN** `just test-backend`, `just test-frontend`, `just test-e2e`, and `just demo grid-host-overview --before grid` run
- **THEN** all suites pass and desktop + mobile Before/After demo videos are generated

### Non-Goals

- Deleting `terminal-client.tsx`, `relay-mux.ts`, `@xterm/*` npm dependencies, or shrinking `SessionContext` — deferred to `PG6` (`SHL-129`) after `PG5` migrates `QuakeTerminal` and `PlanOperatorPane`.
- Changing brand/logo SVG assets, `logo-spinner.tsx`, `pwa.go`, `icontint.go`, or `health.go` — owned by parallel `PG3` (`SHL-126`).
- Migrating backend Plan Machine (`api/plans*.go`), `xk riff` (`api/riff.go`, `cmd/xk/riff.go`), or Host Operator (`api/operator*.go`, `internal/operatorloop/*`) onto `state.db` / `hexomuxd` — owned by parallel `PG5` (`SHL-128`).

### Design Decisions

#### Reuse `snapshot.CaptureServer` + `gridstore.ImportTmuxSnapshot` Behind `POST /api/grid/import-tmux`
**Decision**: Implement the `/` `Import from tmux` HTTP bridge in a dedicated `app/backend/api/grid_import.go` calling existing `snapshot.CaptureServer` and `gridstore.ImportTmuxSnapshot`, while reading live non-infra tmux server names from existing `GET /api/servers`.
**Why**: Preserves Constitution III (wrap existing primitives, zero duplicated translation logic) and Constitution IX (uniform `POST` for mutations), avoids adding a second tmux-listing endpoint, and keeps tmux servers strictly isolated to the conditional one-way import section.
**Rejected**: Building a separate tmux-to-Grid converter in the API layer or adding a new `GET /api/grid/tmux-servers` endpoint — unnecessary duplication of `gridstore.ImportTmuxSnapshot` and `GET /api/servers`.
*Introduced by*: 261229-6r0k-remove-legacy-tmux-ui-routes

#### Minimal Route-Type Update in `quake-terminal.tsx` and `plan-operator-pane.tsx`
**Decision**: Update only the 5 `navigate({ to: "/$server..." })` calls inside `quake-terminal.tsx` (4 sites) and `plan-operator-pane.tsx` (1 site) to Grid routes while leaving their `<TerminalClient>` mounts and operator data logic completely untouched.
**Why**: TanStack Router's `declare module "@tanstack/react-router" { interface Register { router: typeof router } }` fails `tsc --noEmit` globally if any file in the project still references a removed route literal; narrowing the edit strictly to those route targets keeps typecheck green with near-zero conflict surface against parallel `PG5` (`SHL-128`).
**Rejected**: Leaving dead `/$server` routes registered in `router.tsx` or using `as any` casts on `navigate` — violates both R1 and `code-quality.md` (no `as` casts over type narrowing).
*Introduced by*: 261229-6r0k-remove-legacy-tmux-ui-routes

### Deprecated Requirements

#### Legacy `/$server` and `/$server/$window` Tmux Workspace UI Routes
**Reason**: Branch `grid` (`hexokit-grid`) is a pure HexoMux application; shipping tmux workspace UI routes alongside `/workspace*` causes split-brain navigation.
**Migration**: Users use `/` (pure Grid Host Overview) and `/workspace[/$workspace[/$tab]]`; existing tmux servers on the host can be migrated one-way via `/` → `Import from tmux` (`POST /api/grid/import-tmux`) or `xk grid import-tmux <server>`.

#### Legacy `Settings → Shortcuts` Tmux Keybindings Section
**Reason**: With no tmux workspace route or active tmux server context on branch `grid`, `GET /api/keybindings` has no target tmux server.
**Migration**: App, global, terminal, and custom shortcuts remain in `Settings → Shortcuts`.

## Tasks

### Phase 1: Backend Import Bridge & Grid Client

- [x] T001 Implement `POST /api/grid/import-tmux` handler in `app/backend/api/grid_import.go` (wrapping `validate.ValidateServerName`, 10 s timeout `snapshot.CaptureServer`, and `gridstore.ImportTmuxSnapshot` with omitted-slug auto-uniquing), register it in `app/backend/api/router.go`, and add Go unit tests in `app/backend/api/grid_import_test.go` <!-- R4 -->
- [x] T002 [P] Add `importTmuxToGrid` client method and request/response types in `app/frontend/src/api/grid-client.ts` with unit test coverage in `app/frontend/src/api/grid-client.test.ts` <!-- R4 -->

### Phase 2: Core Routing, TopBar & Shared Hooks Cutover

- [x] T003 Remove `serverLayoutRoute`, `serverIndexRoute`, and `terminalRoute` from `app/frontend/src/router.tsx` and update the route glossary comment so unmatched legacy paths fall through to `NotFoundPage` <!-- R1 -->
- [x] T004 Narrow `TopBarMode` to `"host" | "workspace" | "plan"` in `app/frontend/src/hooks/use-top-bar-mode.ts` and `app/frontend/src/components/top-bar.tsx`, removing legacy `terminal`/`server` branches and `/$server` links, and update `app/frontend/src/hooks/use-top-bar-mode.test.tsx` and `app/frontend/src/components/top-bar.test.tsx` <!-- R5 -->
- [x] T005 Remove `ServerShell`, `AppShell`, and `<ServerDialogsProvider>` / `<ServerDialogs />` from `app/frontend/src/app.tsx`; update root `TERMINAL_LINK_EVENT` and `⌘N` `WorkspaceLauncherOverlay` wiring in `AppLayoutContent` to use Grid workspaces and `/workspace*` routes <!-- R2 -->
- [x] T006 Rewrite `app/frontend/src/hooks/use-create-workspace.ts` (`useCreateWorkspace` and `useCloneHopWorkspace`) to create Grid workspaces + initial terminal tabs (`createGridWorkspace` + `createGridTab`) and navigate to `/workspace/$workspace/$tab` <!-- R3 -->
- [x] T007 Update `app/frontend/src/lib/palette/nav.ts`, `app/frontend/src/hooks/use-global-palette-actions.ts`, `app/frontend/src/hooks/use-agent-link-notice.ts`, `app/frontend/src/hooks/use-update-click.ts`, `app/frontend/src/components/grid/surfaces/grid-terminal-surface.tsx`, and `app/frontend/src/components/compose-strip.tsx` to remove all `/$server` / `/$server/$window` navigation and surface Grid workspace palette entries (`Go: Host`, `Go: Workspaces`, `Workspace: Switch to <name>`) <!-- R5 -->

### Phase 3: Pure Grid Host Overview, PlanPage & Settings Cutover

- [x] T008 Rewrite `app/frontend/src/components/host-overview-page.tsx` as pure Grid-native Host Overview inside `<Shell>` with `<GridSidebar />` and `<GridStatusBar />`: Grid Workspaces (list, drag-reorder, create, navigate to `/workspace/$slug`), Plans, `Repos (hop)` (Grid workspace launch & clone), conditional one-way `Import from tmux` (`data-testid="host-import-tmux-section"`), Host Health, and Services (`Open in tab` adding `/proxy/<port>/` webview tab to Grid workspace); remove dead `/$server/$window` View buttons from `app/frontend/src/components/system-card.tsx` <!-- R3 -->
- [x] T009 Cut over `app/frontend/src/components/plan/plan-page.tsx` to `<GridSidebar />` + `<GridStatusBar />` and `/workspace/$workspace` workspace chips; update plan navigation calls in `app/frontend/src/components/plan/issue-inspector.tsx`, `app/frontend/src/components/plan/mobile-plan-view.tsx`, `app/frontend/src/components/plan-clear-queue/drawer.tsx`, and `app/frontend/src/components/plan-clear-queue/use-sweep.ts`, plus minimal route-target typing updates in `app/frontend/src/components/quake-terminal.tsx` and `app/frontend/src/components/plan/plan-operator-pane.tsx` <!-- R5 -->
- [x] T010 Remove the legacy tmux `GET /api/keybindings` section and `"tmux"` jump chip from `app/frontend/src/components/settings-shortcuts-panel.tsx` and update `app/frontend/src/components/settings-shortcuts-panel.test.tsx` (and `settings-dialog.test.tsx` if impacted) <!-- R5 -->

### Phase 4: Delete Legacy Tmux Route Components, Update Tests & Demo

- [x] T011 Delete zero-caller legacy tmux UI route components (`app/frontend/src/components/session-tiles/`, `recovery-section.tsx`, `server-dialogs.tsx`, `pinned-window-fit.tsx`, `tmux-commands-dialog.tsx`, `surface-layout.tsx`, and legacy tmux sidebar modules `components/sidebar/{index,window-row,session-row,server-card,host-panel,status-panel,work-filter-bar,kill-dialog}.tsx` plus their exclusive unit tests) while preserving all shared sidebar leaf primitives; verify `tsc --noEmit`, `vite build`, and `just test-frontend` pass cleanly <!-- R6 -->
- [x] T012 Prune legacy tmux-route-only Playwright E2E specs in `app/frontend/tests/e2e/`, update surviving shared specs to `/` and `/workspace/...` with zero `/$server` references, and add `app/frontend/tests/e2e/grid-host-overview.spec.ts` (with JSDoc `Proves:` + `Steps:` intent comments) covering `/` Grid workspaces, create, `hop` launchpad, Plans, Host Health, conditional `Import from tmux`, and `/<legacy-server>` → `NotFoundPage`; run `just test-backend`, `just test-frontend`, and `just test-e2e` <!-- R7 -->
- [x] T013 Add `app/frontend/tests/demo/grid-host-overview.demo.ts` exercising pure Grid `/` Host Overview, workspace creation, `/workspace/$slug` navigation, shared chrome, and legacy route `NotFoundPage` on desktop (1280×800) and mobile (375×812), and verify it passes via `just demo grid-host-overview` <!-- R7 -->

## Execution Order

- T001 and T002 can run in parallel (Phase 1) and unblock T008 (`Import from tmux` UI).
- T003–T007 (Phase 2) establish the pure-Grid router, TopBar modes, AppLayout shell, workspace creation hook, and global palette actions before T008–T010 (Phase 3) complete page cutovers.
- T011 removes dead legacy tmux UI components once T005, T008, and T009 have removed all callers, guaranteeing a clean `tsc --noEmit` + `just test-frontend`.
- T012 and T013 run after T011 so E2E and demo specs validate the final pure-Grid bundle.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `app/frontend/src/router.tsx` has no `/$server` or `/$server/$window` routes; `/`, `/workspace`, `/workspace/$workspace`, `/workspace/$workspace/$tab`, `/grid*` redirects, `/plan/$id`, and dev-only harnesses remain registered
- [x] A-002 R2: `app/frontend/src/app.tsx` has no `ServerShell`, `AppShell`, or `<ServerDialogs />`; root `TERMINAL_LINK_EVENT` and `⌘N` `WorkspaceLauncherOverlay` target Grid workspaces and `/workspace*` routes
- [x] A-003 R3: `/` (`HostOverviewPage`) mounts `<GridSidebar />` + `<GridStatusBar />` inside `<Shell>` and renders Grid Workspaces (list, reorder, create, open `/workspace/$slug`), Plans, `Repos (hop)` (Grid launch & clone), Host Health (`SystemCard` without dead View links + `HostMetrics`), and Services (`Open in tab` → Grid webview tab)
- [x] A-004 R4: `POST /api/grid/import-tmux` (`app/backend/api/grid_import.go`) validates server name, captures tmux snapshot read-only with a 10 s timeout, imports via `gridstore.ImportTmuxSnapshot` (auto-uniquing omitted slug, `409` on explicit duplicate slug), and `/` renders `Import from tmux` conditionally only when live non-infra tmux servers exist
- [x] A-005 R5: `TopBarMode` is `"host" | "workspace" | "plan"`, `PlanPage` mounts `<GridSidebar />` + `<GridStatusBar />` and links bound workspaces to `/workspace/$workspace`, `Settings → Shortcuts` omits the legacy tmux section, and Command Palette has zero dead `/$server` links and never lists tmux servers as primary workspaces

### Behavioral Correctness

- [x] A-006 R1: Navigating directly to a legacy tmux URL (e.g., `/legacy-ws` or `/legacy-ws/0`) renders `NotFoundPage` inside `AppLayout` below the persistent `TopBar` with no errors or redirect loops
- [x] A-007 R3: Creating a workspace from `/` (`+ New workspace`), `Repos (hop)`, or `⌘N` creates a Grid workspace in `state.db` and navigates directly to `/workspace/$slug/$tab` without creating any tmux server
- [x] A-008 R4: Importing a tmux server from `/` → `Import from tmux` creates a Grid workspace preserving sessions/windows as tags/tabs and navigates to `/workspace/$slug` while leaving the source tmux server untouched

### Removal Verification

- [x] A-009 R1: Zero occurrences of `to: "/$server"` or `to="/$server"` remain anywhere in `app/frontend/src/`
- [x] A-010 R6: Zero-caller legacy tmux UI route modules (`session-tiles/`, `recovery-section.tsx`, `server-dialogs.tsx`, `pinned-window-fit.tsx`, `tmux-commands-dialog.tsx`, `surface-layout.tsx`, legacy tmux `sidebar/index.tsx` & tmux-only sub-modules) are removed while shared sidebar leaf primitives and `terminal-client.tsx` / `@xterm/*` remain intact for PG5/PG6
- [x] A-011 R6: Diff touches zero PG3 (`logo-spinner.tsx`, `pwa.go`, `icontint.go`, `health.go`, `instance-name-context.tsx`) or PG5 backend (`plans*.go`, `riff.go`, `operator*.go`, `internal/planmachine/*`, `internal/riff/*`, `internal/operator*/*`) files

### Scenario Coverage

- [x] A-012 R4: `app/backend/api/grid_import_test.go` verifies `POST /api/grid/import-tmux` happy path, omitted-slug auto-uniquing, explicit duplicate slug `409`, and invalid server name `400`
- [x] A-013 R7: `just test-backend`, `just test-frontend`, `tsc --noEmit`, `vite build`, and `just test-e2e` (including `grid-host-overview.spec.ts`) all pass on the isolated rig
- [x] A-014 R7: `app/frontend/tests/demo/grid-host-overview.demo.ts` runs cleanly via `just demo grid-host-overview` at desktop (1280×800) and mobile (375×812)

### Edge Cases & Error Handling

- [x] A-015 R4: When zero non-infra tmux servers exist (or `GET /api/servers` fails), `/` omits `Import from tmux` completely with zero footprint and no error banner
- [x] A-016 R3: Clicking `Open in tab` on a listening Service port when zero Grid workspaces exist creates a `services` Grid workspace with the `/proxy/<port>/` webview tab and navigates to it cleanly

### Code Quality

- [x] A-017 Pattern consistency: New Go and TypeScript code follows existing `api/grid_store.go`, `api/grid-client.ts`, and `components/grid/*` naming, error-handling, and control-primitive patterns
- [x] A-018 No unnecessary duplication: `grid_import.go` wraps existing `snapshot.CaptureServer` and `gridstore.ImportTmuxSnapshot` (Constitution III); frontend reuses `<GridSidebar />`, `<GridStatusBar />`, and `api/grid-client.ts`
- [x] A-019 Uniform HTTP verb & subprocess safety: `POST /api/grid/import-tmux` uses `POST` (Constitution IX) and `context.WithTimeout` (Constitution I), with no `as` type-assertion workarounds in frontend code (`code-quality.md`)
- [x] A-020 Test intent comments: Every new or modified Playwright `test()` in `app/frontend/tests/e2e/*.spec.ts` carries a JSDoc `Proves:` + `Steps:` header block per Constitution § Test Intent Comments

### Security

- [x] A-021 R4: `POST /api/grid/import-tmux` validates `server` via `validate.ValidateServerName` and `slug` via `gridstore.ValidateWorkspaceSlug` before invoking any tmux capture subprocess (Constitution I)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/frontend/src/lib/initial-landing.ts` — Legacy `/` → `/home/@N` auto-redirect flag; zero non-test callers after pure Grid Host Overview cutover (PG6 `SHL-129` cleanup candidate).
- `app/frontend/src/lib/palette/recovery.ts` — Legacy tmux recovery palette action builder; zero non-test callers after `RecoverySection` deletion.
- `app/frontend/src/lib/crumb-collapse.ts` — Legacy terminal/server top-bar breadcrumb collapse calculator; zero non-test callers after `TopBarMode` narrowed to `host | plan | workspace`.
- `app/frontend/src/lib/switch-overlay.ts` — Legacy tmux window-switch URL overlay state machine; zero non-test callers after `AppShell` removal.
- `app/frontend/src/lib/window-cycle.ts` — Legacy tmux window/session arrow-cycle resolver; zero non-test callers after `AppShell` removal.
- `app/frontend/src/lib/tile-chord.ts` — Legacy tmux surface-tile chord state machine; zero non-test callers after `AppShell` removal.
- `app/frontend/src/lib/zen-mode.ts` — Legacy tmux terminal zen-mode helper; zero non-test callers after `AppShell` removal.
- `app/frontend/src/lib/navigation.ts` — Legacy tmux kill-redirect / tab navigation helper (`computeKillRedirect`); zero non-test callers after `AppShell` removal.
- `app/frontend/src/components/bottom-bar.tsx` — Legacy tmux mobile bottom bar; zero non-test callers after `AppShell` removal.
- `app/frontend/src/components/breadcrumb-dropdown.tsx` — Legacy top-bar window/crumb dropdown; zero non-test callers after `TopBar` cutover.
- `app/frontend/src/components/open-button.tsx` — Legacy tmux terminal top-bar Open-in-App split button; zero non-test callers after `TopBar` cutover.
- `app/frontend/src/components/layout-chip.tsx` — Legacy tmux terminal top-bar ▦ layout template chip; zero non-test callers after `TopBar` cutover.
- `app/frontend/src/components/iframe-window.tsx` — Legacy tmux web-tile iframe wrapper; zero non-test callers after `SurfaceLayout` deletion.
- `app/frontend/src/contexts/server-dialogs-context.tsx` — Context for deleted `ServerDialogs`; zero non-test callers.
- `app/frontend/src/hooks/use-dialog-state.ts` — Legacy `AppShell` dialog/kill state hook; zero non-test callers.
- `app/frontend/src/hooks/use-server-reorder.ts` — Legacy tmux server drag-reorder hook; zero non-test callers after `HostOverviewPage` and `WorkFilterBar` cutover.
- `app/frontend/src/hooks/use-workspace-filter.ts` and `sessionsScopeToggleEntry` in `app/frontend/src/hooks/use-global-palette-actions.ts:857-884` — Legacy tmux `WorkFilterBar` filter state; no mounted Grid component reads it.

## Deferred Findings

- should-fix — `app/frontend/src/app.tsx:404` — `gridSessionsRecord` uses `ws.default_cwd || ws.path`, but `ReconciledHostWorkspace.path` is only set for `store_state === "corrupt"` (the corrupt file path); narrow to `ws.default_cwd`.
- should-fix — `app/frontend/src/hooks/use-global-palette-actions.ts:857-884` — `sessionsScopeToggleEntry` (`Work: Show current workspace only` / `Work: Show all workspaces`) still mutates legacy `useWorkspaceFilter` localStorage over `SessionContext.servers` even though `WorkFilterBar` and legacy `Sidebar` were removed.
- should-fix — `app/frontend/src/components/host-overview-page.tsx:406-470` — Host-level `GridSidebar` workspace CRUD handlers (`handleSidebarSelectWorkspace`, `handleSidebarCreateWorkspace`, `handleSidebarRenameWorkspace`, `handleSidebarDeleteWorkspace`) are duplicated verbatim in `app/frontend/src/components/plan/plan-page.tsx:463-529`; extract a shared `useGridSidebarHost` hook.
- should-fix — `app/frontend/src/components/plan-clear-queue/drawer.tsx:362-377` — The `resolveGridTarget(...).then(navigate /workspace/$workspace/$tab).catch(navigate /workspace/$workspace)` helper is repeated across 6 sites (`drawer.tsx`, `use-sweep.ts`, `issue-inspector.tsx`, `mobile-plan-view.tsx`, `compose-strip.tsx`, `use-agent-link-notice.ts`); extract a shared navigation helper.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Remove `/$server` and `/$server/$window` routes so legacy URLs fall through to `NotFoundPage` inside `AppLayout`, keeping `/`, `/workspace*`, `/grid*` redirects, `/plan/$id`, and dev-only harnesses | Explicitly specified by SHL-127 issue brief and SHL-125/SHL-124 blueprint | S:95 R:85 A:95 D:95 |
| 2 | Certain | Update only the 5 `navigate({ to: "/$server..." })` call sites in `quake-terminal.tsx` and `plan-operator-pane.tsx` to Grid routes without altering their `<TerminalClient>` mounts or PG5 operator logic | Strict TanStack Router typing fails `tsc --noEmit` on any removed route literal; minimal targeted change preserves parallel PG5 disjointness | S:90 R:80 A:95 D:85 |
| 3 | Certain | Delete zero-caller legacy tmux route components in PG4 while retaining `terminal-client.tsx`, `relay-mux.ts`, `@xterm/*`, and `SessionContext` for PG6 (`SHL-129`) | `QuakeTerminal` and `PlanOperatorPane` still render `<TerminalClient>` until PG5 lands | S:90 R:80 A:90 D:85 |
| 4 | Certain | Implement `POST /api/grid/import-tmux` in `app/backend/api/grid_import.go` wrapping `snapshot.CaptureServer` + `gridstore.ImportTmuxSnapshot` with omitted-slug auto-uniquing | Reuses existing CLI/store helpers (Constitution III), obeys POST-only mutations (Constitution IX), and makes repeated `/` imports frictionless | S:85 R:85 A:90 D:80 |
| 5 | Confident | Remove legacy tmux-route-only Playwright E2E specs on branch `grid`, update shared specs to `/` and `/workspace*`, and add `grid-host-overview.spec.ts` | Matches `SHL-109` precedent on branch `grid` so `just test-e2e` and CI pass cleanly | S:75 R:70 A:80 D:65 |
| 6 | Confident | Services `Open in tab` on `/` adds a `/proxy/<port>/` webview tab to the first non-protected Grid workspace (or creates a `services` Grid workspace when none exists) | Keeps `/` Services port-open workflow functional on pure Grid with zero tmux dependency | S:65 R:90 A:80 D:70 |
| 7 | Certain | Drop the legacy tmux keybinding section from `Settings → Shortcuts` | No tmux server route exists on `grid`; eliminates dead tmux chrome while preserving app/global/terminal/custom shortcuts | S:75 R:85 A:85 D:75 |

7 assumptions (5 certain, 2 confident, 0 tentative).
