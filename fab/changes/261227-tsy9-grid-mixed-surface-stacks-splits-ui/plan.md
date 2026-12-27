# Plan: Mixed-Surface Tab Stacks and Splits UI (Terminal, Webview, VS Code, GUI)

**Change**: 261227-tsy9-grid-mixed-surface-stacks-splits-ui
**Intake**: `intake.md`

## Requirements

### Grid Store & API: Additive Split-on-Move and Surface Update Seams

#### R1: Atomic Split-on-Move Preserving Live Resources
`POST /api/grid/workspaces/{wsId}/surfaces/move` (`internal/gridstore` `MoveSurfaceReq` / `Service.MoveSurface`) SHALL accept optional `split_dir` (`"h"|"v"`), `split_after` (`bool`), `split_ratio` (`float64`), and `split_root` (`bool`) fields and execute the split-and-detach move atomically in one workspace revision (`rev + 1`) using insert-before-remove normalization without touching or restarting any backing PTY or resource. Moving or splitting a sole surface onto its own stack SHALL be a safe no-op returning the valid document unchanged.

- **GIVEN** a workspace with a live terminal surface `sfc_a` in Stack 1 and a webview surface `sfc_b` in Stack 2 (same tab or another tab)
- **WHEN** `POST /api/grid/workspaces/{wsId}/surfaces/move` is called with `surface_id: sfc_a`, `target_stack_id: stk_2`, `split_dir: "h"`, `split_after: true` (or `split_root: true`)
- **THEN** `rev` increments by 1 in a single atomic write, `sfc_a` sits in a new `StackNode` wrapped beside `stk_2` (or wrapping the tab root), the vacated source stack collapses any single-child parent split, and `(mux_id, terminal_id, last_incarnation, shell_pid)` remain identical.

#### R2: Durable Surface & Webview Resource Updates
`POST /api/grid/workspaces/{wsId}/surfaces/{surfaceId}/update` (`internal/gridstore` `UpdateSurfaceReq` / `Service.UpdateSurface`, `api/grid_store.go` `handleGridSurfaceUpdate`) SHALL atomically update optional `title`, `webview_url`, `vscode_folder`, and `vscode_workspace_file` fields under `expected_rev` CAS and `op_id` idempotency, validating URL/field kinds and persisting via `fsatomic.WriteFileSync` before returning `200 OK` (Constitution §II & §IX).

- **GIVEN** a workspace containing a webview surface `sfc_web` at `rev = 3`
- **WHEN** `POST /api/grid/workspaces/{wsId}/surfaces/{sfc_web}/update` is called with `expected_rev: 3`, `op_id`, and `webview_url: "https://example.com/docs"`
- **THEN** `resource.webview.url` updates durably to `"https://example.com/docs"`, `rev` advances to `4`, retrying the same `op_id` replays idempotently, and stale `expected_rev` returns `409 rev_conflict`.

### Grid Frontend: Client, State Controller & Production Routes

#### R3: Typed Grid API Client, CAS Recovery & Production Coexistence Routes
The frontend SHALL provide a strict TypeScript client (`app/frontend/src/api/grid-client.ts`) and state controller (`app/frontend/src/contexts/grid-workspace-context.tsx`) covering every `/api/grid/*` route with fresh `op_id` per mutation, serialized in-flight workspace mutations, automatic adoption of authoritative `409 rev_conflict` documents with a non-blocking external-edit toast (no `setInterval` polling), and non-destructive `store_corrupt` banners. `app/frontend/src/router.tsx` SHALL mount lazy-loaded production routes `/grid`, `/grid/$workspace`, and `/grid/$workspace/$tab` (honoring `#sfc_<ulid>` surface focus fragments and `GET /api/grid/resolve`) inside `appLayoutRoute` while leaving `/`, `/$server`, `/$server/$window`, `/board/$name`, `/plan/$id`, and `/ws/terminals` untouched.

- **GIVEN** a browser navigating to `/grid/<workspace-slug>/<tab_id>#<sfc_id>` in a production or dev build
- **WHEN** the page loads or an external writer advances `rev` before a UI mutation
- **THEN** the workspace reconciles via `/api/grid/workspaces/{wsId}`, focuses `<sfc_id>`, adopts any `409 rev_conflict` workspace state cleanly without corrupting disk, and legacy `/$server/$window` routes remain unaffected.

### Grid Layout Tree, Drag-Drop Grammar & Stack Chrome

#### R4: Arbitrary Splits, Draggable Sashes, Drop-Zone Grammar & Compact Stack Headers
The Grid stage (`app/frontend/src/lib/grid-layout.ts`, `app/frontend/src/components/grid/grid-stage.tsx`, `grid-stack.tsx`, `grid-split-sash.tsx`) SHALL render arbitrary nested `SplitNode` (`h`/`v`, proportional weights) and `StackNode` leaves using the approved `GR-D3` rules:
- `ROOT_EDGE_PX = 18` outer stage band → `root-split` (`left|right|top|bottom`, highest precedence)
- Per-stack `clamp(25%, 28px, 110px)` edge band → stack `split` (`left|right|top|bottom`)
- Center interior of another stack → `stack` merge
- Tile minimum floor `150×100px` (disabling invalid splits visibly; never splitting a 1-surface stack with itself)
- Draggable `6px` split sashes committing normalized weights once on pointer-up (`action: "set_split_weights"`), double-click equalizing weights (`1/N`)
- Compact `30px` folder-style stack headers with surface kind glyph, title, state indicator, horizontal chip reorder (`action: "reorder_stack"`), drag-to-split/stack/cross-tab move, `+` Add Surface menu, ephemeral per-viewer Maximize/Restore (`⤢`/`⤡`, cleared on `Escape` or tab switch without mutating `WorkspaceDoc`), `⋯` overflow menu, and `×` close button.

- **GIVEN** a Grid tab with 5 mixed surfaces across 3 stacks
- **WHEN** a user drags a surface chip to another stack's right edge band, drags a chip to another stack's center, reorders chips within a stack, drags a split sash, double-clicks a sash, or clicks Maximize then presses `Escape`
- **THEN** each persistent edit commits atomically to `/api/grid/*` with live drop-preview feedback, sash double-click equalizes weights, and Maximize/Restore toggles full-stage display locally without changing `WorkspaceDoc.rev`.

### Four Typed Surfaces & Honest Lifecycle / Recovery UI

#### R5: Live Terminal, Webview, VS Code & GUI Surface Renderers
`GridSurfaceView` (`app/frontend/src/components/grid/surfaces/`) SHALL render all four immutable `SurfaceKind` types:
- **Terminal**: Mounts live `<GridTerminal>` (`GR2`) wired to `(mux_id, terminal_id, last_incarnation)` via shared `GridTerminalMux` and `GridRendererEngine`, routing focus/priority cleanly and preserving live PTY identity (`terminal_id`, `incarnation`, `shell_pid`) across intra-tab and cross-tab moves without restarting the terminal.
- **Webview**: Mounts `WebFrameIframe` with compact address bar (`Back`, `Forward`, `Reload`, URL submit persisting via `POST /surfaces/{sfcId}/update`, `Open External`) and spawns zero `hexomuxd` processes.
- **VS Code**: Mounts `CodeSurface` pointed at `/code/?workspace=...` or `/code/?folder=...` (falling back to `workspace.default_cwd`) when `code-server` is reachable.
- **GUI**: Lazy-loads `GuiSurface` (`/ws/gui/host`) with an explicit **Keyboard Capture** latch toggle and unambiguous release chord (`Shift+Alt+G` / `⇧⌘G` / `⇧Ctrl+G`) so Grid shortcuts pass through to the guest desktop while latched and release immediately on the chord.

- **GIVEN** a tab containing Terminal, Webview, VS Code, and GUI surfaces
- **WHEN** the user types in the live Terminal, moves that Terminal to another tab, navigates the Webview address bar, and toggles GUI Keyboard Capture on and off via `Shift+Alt+G`
- **THEN** the Terminal echoes live output and keeps the identical `terminal_id`, `incarnation`, and shell `$$` PID after the cross-tab move, the Webview URL persists across reload, and GUI capture releases cleanly on `Shift+Alt+G`.

#### R6: Honest Unavailable, Fault-Isolated & Respawn Recovery UI
`GridSurfaceStateOverlay` (`app/frontend/src/components/grid/surfaces/grid-surface-state-overlay.tsx`) SHALL render honest, non-destructive overlays with explicit recovery actions for every non-ready state (`restorable`, `exited`, `missing`, `daemon_unavailable`, `loading`, `disconnected`, `blocked`, `unreachable`, `code_server_unavailable`, `gui_unavailable`) without ever auto-relaunching arbitrary commands. When `hexomuxd` is unavailable (`daemon_unavailable`), non-terminal surfaces in the same workspace SHALL remain live and usable. Clicking **Restore PTY** / **Respawn** SHALL call `POST /api/grid/workspaces/{wsId}/resources/{resId}/respawn` and transition back to a live `<GridTerminal>` with incremented incarnation.

- **GIVEN** a terminal surface in `exited`, `restorable`, `missing`, or `daemon_unavailable` state alongside a Webview surface
- **WHEN** the user views the tab and clicks **Respawn Process** / **Restore PTY** on an exited or restorable terminal
- **THEN** the Webview remains unaffected, the overlay honestly displays exit status / manifest `cwd` & `argv` / daemon error, and clicking Respawn/Restore calls `/resources/{resId}/respawn`, increments incarnation, and mounts the live `<GridTerminal>`.

### Sidebar, Smart Close, Detached Resources, Undo Ring & Empty States

#### R7: Workspace Sidebar, Ordered Tabs, Cross-Tab Drops, Detached Tray & Empty States
`GridSidebar` (`app/frontend/src/components/grid/grid-sidebar.tsx`) and `GridEmptyStates` (`grid-empty-states.tsx`) SHALL provide:
- Workspace switcher (`host.workspace_order`) with `mux_running` indicator, Create Workspace (empty by default, zero `hexomuxd` started), rename, and delete (respecting `protected`)
- Ordered tabs (`workspace.tab_order`) with `⋮⋮` drag reorder (`POST /tabs/order`), inline rename, tag chips, `+ New Tab` picker (`Terminal`, `Webview`, `VS Code`, `GUI`, `Empty Tab`), and live cross-tab surface drop targets
- **Detached Resources & Unattached Terminals tray** listing `detached_resources` and `unattached_terminals` with one-click **Attach** (`POST /resources/{resId}/attach` or `"adopt"`) and **Terminate**
- **Recently Closed** undo list (`GET /closed`, `POST /closed/{closedId}/reopen`)
- Native empty host (0 workspaces), empty workspace (0 tabs, `hexomuxd: stopped` — adding a Webview tab keeps `mux_running: false`), and empty tab (`layout: null`) states.

- **GIVEN** an empty workspace (`tab_order: []`) and a populated workspace with two tabs
- **WHEN** a user creates a Webview-only tab in the empty workspace, drags a live Terminal surface chip onto Tab 2 in the sidebar, and reopens a closed surface from Recently Closed
- **THEN** the empty workspace's `mux_running` remains `false`, the cross-tab drop moves the Terminal into Tab 2 with zero PTY restart, and Reopen restores the closed entry.

#### R8: Smart Close (Close-View vs Terminate-Resource)
Default surface close (`×` or `Alt+W`) SHALL apply **Smart Close**: live Terminal surfaces (`kind === "terminal"` and `state === "live"`) SHALL detach (`mode: "detach"`) into the Detached Resources tray with a toast offering instant Re-attach, while stateless or non-running surfaces (Webview, VS Code, GUI, `exited`/`missing` terminals) SHALL close cleanly (`mode: "terminate"`, never stopping host `code-server` or `rk-gui`) into the Recently Closed ring. Explicit Terminate (`Shift+×`, `Shift+Alt+W`, or `⋯ → Terminate Resource`) SHALL open a confirmation dialog showing `res_*` / `terminal_id` / state with a secondary **Detach instead** action for live terminals and primary danger **Terminate** (`mode: "terminate"`). Both `Detach View` and `Terminate Resource` SHALL always be reachable from the surface overflow menu and Command Palette.

- **GIVEN** a tab with a live Terminal surface and a Webview surface
- **WHEN** the user clicks `×` on the live Terminal, then re-attaches it from Detached Resources, then presses `Shift+×` and confirms Terminate
- **THEN** the first `×` detaches the Terminal keeping its PTY running and shell state intact on re-attach, while confirmed Terminate kills the PTY and removes the resource.

### Mobile Responsive Layout, Keyboard Shortcuts & Command Palette Parity

#### R9: Mobile (`375×812`) Single Active Stack + Bottom Stack Switcher Pill Bar
On mobile viewports (`< 640px` or coarse pointer), `GridWorkspacePage` SHALL collapse the sidebar into an `absolute` slide-over drawer inside the main area (preserving `TopBar` visibility), render ONLY the currently focused stack full-bleed (no crushed multi-column splits), and dock a single-row touch-sized (`coarse:min-h-[36px]`) bottom **Stack Switcher Pill Bar** (`grid-mobile-stack-bar.tsx`) listing every stack in DFS order with zero horizontal page overflow. Viewing or switching stacks on mobile SHALL NEVER mutate the underlying desktop split tree (`WorkspaceDoc.tabs[tabId].layout`).

- **GIVEN** a tab with 3 split stacks opened at `375×812` mobile viewport
- **WHEN** the user opens/closes the sidebar drawer and taps stack pills in the bottom Stack Switcher Pill Bar, then reloads on desktop (`1280×800`)
- **THEN** mobile displays one full-bleed stack with zero horizontal page overflow and `TopBar` remains visible over the drawer, and desktop still renders all 3 split stacks identically.

#### R10: Complete Command Palette Parity & Keyboard Shortcuts (Constitution §V)
`GridWorkspacePage` SHALL register every user-facing Grid workspace, tab, stack, surface, close/detach/terminate, attach/adopt/reopen, respawn, maximize, equalize, GUI capture, link-copy, and shortcut-help action into the global `Cmd+K` Command Palette via `useRegisterPaletteActions`, plus global `Grid: Open Grid Workspace` and Grid canonical ref Paste-to-Jump in `app.tsx`. `GridWorkspacePage` SHALL bind `e.code`-based browser-safe chords (`Alt+ArrowLeft/Right`, `Alt+BracketLeft/Right`, `Alt+ArrowUp/Down`, `Alt+KeyM`, `Escape`, `Alt+KeyW`, `Shift+Alt+KeyW`, `Alt+KeyN`, `Alt+KeyB`, `Shift+Alt+KeyG`, `?`) respecting text inputs, `shouldRefuseTerminalChord`, and GUI Keyboard Capture.

- **GIVEN** a focused Grid workspace tab
- **WHEN** the user opens `Cmd+K` and searches `"Grid:"`, or presses `Alt+ArrowRight`, `Alt+BracketRight`, `Alt+KeyM`, `Escape`, `Alt+KeyW`, or `?`
- **THEN** every Grid action is discoverable and executable via `Cmd+K`, and each keyboard chord routes cleanly without leaking into unfocused inputs or trapping GUI capture.

### Qualification & PR Evidence

#### R11: Unit Tests, Real-`hexomuxd` Playwright E2E & `just demo` Evidence
The change SHALL ship with Go unit/integration tests (`just test-backend`, race-clean), Frontend Vitest unit tests (`just test-frontend`), real-`hexomuxd` Playwright E2E tests (`app/frontend/tests/e2e/grid-workspace.spec.ts` with Constitution Test Intent Comments) covering desktop (`1280×800`) and mobile (`375×812`) viewports within the 5-minute target / 6-minute wall-clock budget, and a `just demo` spec (`app/frontend/tests/demo/grid-workspace.demo.ts`) producing desktop + mobile `.webm` recordings.

- **GIVEN** the isolated worktree test rig with pinned `hexomuxd`
- **WHEN** `just lint`, `just test-backend`, `just test-frontend`, `just pw test grid-workspace`, and `just demo grid-workspace` run
- **THEN** every test and build passes within the 6-minute unit deadline and desktop + mobile `.webm` recordings are produced in `.demo/`.

### Non-Goals

- Replacing or altering legacy tmux routes (`/$server`, `/$server/$window`), `/ws/terminals`, `TerminalClient`, or `SurfaceLayout` — coexistence is required until `GR5` (`SHL-102`) approves adoption.
- Modifying `app/desktop/src/` Electron shell code or native web-tile bridge — browser `WebFrameIframe` covers Grid Webviews in `GR3`.
- Replacing `internal/gridstore`'s plain-file persistence backend — SQLite WAL upgrade is owned by parallel issue `SHL-106` (`GR1c`).
- Running 256-stream WAN/hardware benchmarks — owned by downstream `SHL-101` (`GR4`).

### Design Decisions

#### Coexistence Routes (`/grid`, `/grid/$workspace`, `/grid/$workspace/$tab`) in Production Builds
**Decision**: Mount Grid UI on lazy-loaded `/grid`, `/grid/$workspace`, and `/grid/$workspace/$tab` routes inside `appLayoutRoute` in both dev and production builds, leaving `/`, `/$server`, `/$server/$window`, `/board/$name`, and `/plan/$id` untouched.
**Why**: Downstream `GR4` (`SHL-101`) qualifies real desktop/mobile/WAN performance against production builds (`xk serve`), while `GR5` (`SHL-102`) gates production cutover — dev-only routes would block `GR4`, and swapping `/$server/$window` prematurely would break legacy tmux workflows.
**Rejected**: Dev-only `/__grid` route (blocks `GR4` production qualification) or conditionally replacing `ServerShell` on `/$server/$window` (violates pre-GR5 coexistence).
*Introduced by*: 261227-tsy9-grid-mixed-surface-stacks-splits-ui

#### Insert-Before-Remove Atomic Split-on-Move in `internal/gridstore`
**Decision**: Extend `MoveSurfaceReq` with optional `split_dir`, `split_after`, `split_ratio`, and `split_root` fields handled by `MoveSurfaceWithOptions` inside one locked workspace mutation using insert-before-remove normalization.
**Why**: Dragging or keyboard-moving an existing terminal into a split or root-span edge must preserve its `(mux_id, terminal_id, last_incarnation)` and collapse any vacated source split atomically in one `rev` increment; adding optional fields keeps all existing `GR1b` callers and parallel `SHL-106` SQLite work backwards-compatible.
**Rejected**: Client-side detach + re-attach two-step sequence (non-atomic across crashes/races and increments `rev` twice) or a separate move-split endpoint (duplicates `MoveSurface` validation and idempotency).
*Introduced by*: 261227-tsy9-grid-mixed-surface-stacks-splits-ui

#### Ephemeral Per-Viewer Maximize & Mobile Single-Stack Projection
**Decision**: Keep `maximizedStackId` and mobile's Single Active Stack projection strictly in viewer-local React state (`GridWorkspaceProvider`) without mutating `WorkspaceDoc.tabs[tabId].layout`.
**Why**: Viewing a 3-stack tab on a `375×812` phone or temporarily maximizing a terminal on one monitor must never collapse or overwrite another desktop viewer's committed split tree (`workspace-model.md` § Placement and lifetime rules).
**Rejected**: Persisting maximized state or collapsing splits in `WorkspaceDoc` (breaks multi-viewer isolation and causes unwanted layout churn on disk).
*Introduced by*: 261227-tsy9-grid-mixed-surface-stacks-splits-ui

## Tasks

### Phase 1: Backend Additive Seams & Frontend Contracts

- [x] T001 Implement insert-before-remove `MoveSurfaceWithOptions` in `app/backend/internal/gridstore/layout.go` and extend `MoveSurfaceReq` / `Service.MoveSurface` in `app/backend/internal/gridstore/service.go` with optional `SplitDir`, `SplitAfter`, `SplitRatio`, `SplitRoot` fields plus Go unit & real-`hexomuxd` integration tests in `app/backend/internal/gridstore/validate_layout_test.go` and `integration_test.go` <!-- R1 --> <!-- rework: resolve empty TargetStackID to focused/first stack before same-stack reorder and solo-self split no-op checks, and add unit tests for both -->
- [x] T002 Implement `UpdateSurfaceReq` / `Service.UpdateSurface` in `app/backend/internal/gridstore/service.go` and wire `POST /api/grid/workspaces/{wsId}/surfaces/{surfaceId}/update` in `app/backend/api/grid_store.go` and `app/backend/api/router.go` with HTTP handler tests in `app/backend/api/grid_store_test.go` <!-- R2 -->
- [x] T003 [P] Create strict TypeScript Grid Schema v1 types in `app/frontend/src/types/grid.ts` and the idempotent CAS HTTP client in `app/frontend/src/api/grid-client.ts` with unit tests in `app/frontend/src/api/grid-client.test.ts` <!-- R3 --> <!-- rework: remove unused GridErrorCode export in grid-client.ts -->
- [x] T004 [P] Create the pure Grid layout geometry, drop-zone resolver (`ROOT_EDGE_PX = 18`, `clamp(25%, 28px, 110px)`, `150×100` floor, solo-self guard), and keyboard navigation helpers in `app/frontend/src/lib/grid-layout.ts` with unit tests in `app/frontend/src/lib/grid-layout.test.ts` <!-- R4 --> <!-- rework: remove unused EDGE_BAND_FRACTION/MAX/MIN exports in grid-layout.ts -->

### Phase 2: Workspace State Controller & Typed Surface Renderers

- [x] T005 Implement `GridWorkspaceProvider` and `useGridWorkspace` in `app/frontend/src/contexts/grid-workspace-context.tsx` (serialized mutation queue, `409 rev_conflict` adoption + toast, `store_corrupt` state, ephemeral `maximizedStackId`, focus/visibility refresh, detached/closed state) with unit tests in `app/frontend/src/contexts/grid-workspace-context.test.tsx` <!-- R3 --> <!-- rework: replace duplicated findStackForSurfaceOrStack with findGridStack, remove unused setGuiCapture, and ensure attachResource returns the created Surface so Detached Terminate does not read stale React closure -->
- [x] T006 Implement `GridSurfaceStateOverlay` in `app/frontend/src/components/grid/surfaces/grid-surface-state-overlay.tsx` covering `restorable`, `exited`, `missing`, `daemon_unavailable`, `loading`, `disconnected`, `blocked`, `unreachable`, `code_server_unavailable`, and `gui_unavailable` with honest copy and Respawn/Restore/Reconnect/Detach/Terminate actions <!-- R6 --> <!-- rework: deduplicate safe external URL check with grid-webview-surface.tsx via shared helper -->
- [x] T007 Implement the four surface renderers and dispatcher under `app/frontend/src/components/grid/surfaces/` (`grid-terminal-surface.tsx` wrapping live `<GridTerminal>`, `grid-webview-surface.tsx` wrapping `WebFrameIframe` with durable URL bar, `grid-vscode-surface.tsx` wrapping `CodeSurface`, `grid-gui-surface.tsx` lazy-loading `GuiSurface` with Keyboard Capture latch + release banner, and `grid-surface-view.tsx`) with unit tests in `app/frontend/src/components/grid/surfaces/grid-surface-view.test.tsx` <!-- R5 --> <!-- rework: share safe external URL helper with overlay and pass activeInStack ? (focused ? "high" : "normal") : "paused" priority in grid-terminal-surface.tsx -->

### Phase 3: Split/Stack Stage, Sidebar, Smart Close, Mobile & Palette Integration

- [x] T008 Implement the recursive split/stack stage (`app/frontend/src/components/grid/grid-stage.tsx`, `grid-split-sash.tsx`, `grid-stack.tsx`) supporting arbitrary nested `h`/`v` splits, draggable + double-click-equalizing sashes, compact `30px` folder-style stack headers, horizontal chip reorder, drag-to-split/stack/root-span previews, add-surface menu, overflow menu, and ephemeral Maximize/Restore <!-- R4 -->
- [x] T009 Implement `GridSidebar` (`app/frontend/src/components/grid/grid-sidebar.tsx`), `GridEmptyStates` (`grid-empty-states.tsx`), `GridCloseDialog` (`grid-close-dialog.tsx`), and `GridStatusBar` (`grid-status-bar.tsx`) covering workspace switcher + create/rename/delete, ordered tabs with `⋮⋮` reorder + cross-tab surface drop targets + inline rename + tags, Smart Close (live terminal detach vs stateless close vs confirmed terminate), Detached Resources & Unattached Terminals tray, Recently Closed undo list, and empty host/workspace/tab states <!-- R7 -->
- [x] T010 Implement `GridMobileStackBar` (`app/frontend/src/components/grid/grid-mobile-stack-bar.tsx`) and `GridShortcutsDialog` (`grid-shortcuts-dialog.tsx`) for `<640px` / coarse-pointer Single Active Stack + bottom Stack Switcher Pill Bar (without mutating `WorkspaceDoc.layout`) and the `?` shortcut reference modal <!-- R9 -->
- [x] T011 Assemble `GridWorkspacePage` in `app/frontend/src/components/grid/grid-workspace-page.tsx` wiring TopBar slot, responsive desktop/mobile drawer shell, `useRegisterPaletteActions` (complete Constitution §V Command Palette parity), `e.code` keyboard chord dispatcher (respecting inputs, `shouldRefuseTerminalChord`, and GUI capture release `Shift+Alt+KeyG`), and `#sfc_<ulid>` fragment focus, plus register `/grid`, `/grid/$workspace`, `/grid/$workspace/$tab` in `app/frontend/src/router.tsx`, global palette + Paste-to-Jump in `app/frontend/src/app.tsx`, and any scoped styles in `app/frontend/src/globals.css` <!-- R10 --> <!-- rework: fix onTerminateDetached (handle 0-tab workspace and use returned surface ID, never stale closure), match Shift+Alt+G / Shift+Meta+G / Shift+Ctrl+G in grid-chords.ts, suppress Alt+* chords inside non-terminal text inputs, implement GridEmptyHost starter tab creation, pass force=false to deleteWorkspace, and include bindingHost.platform in shouldReclaimChord deps -->
- [x] T012 Add comprehensive Vitest component & interaction tests in `app/frontend/src/components/grid/grid-workspace-page.test.tsx` covering Smart Close detach vs terminate, Command Palette action completeness, keyboard chords + GUI capture release, empty workspace / webview-only tab / corrupt store / recovery overlays, and mobile Single-Stack + Pill Switcher non-mutation <!-- R8 --> <!-- rework: add regression tests for Detached Terminate (including 0-tab workspace), ⇧⌘G/⇧Ctrl+G GUI capture release, Alt+* suppressed in text inputs, and GridEmptyHost starter tab creation -->

### Phase 4: Real-`hexomuxd` E2E, `just demo` PR Evidence & Full Verification

- [x] T013 Author real-`hexomuxd` Playwright E2E spec in `app/frontend/tests/e2e/grid-workspace.spec.ts` (with Constitution Test Intent Comments) covering mixed 5-surface / 3-stack workspace, drag/keyboard split/stack/reorder/resize/maximize, atomic cross-tab move asserting identical `terminal_id`/`incarnation`/shell `$$` PID, Smart Close detach vs terminate + undo reopen, empty workspace & webview-only 0-PTY tab + exited/respawn recovery, `Cmd+K` palette parity, and mobile (`375×812`) drawer + Single-Stack Pill Switcher <!-- R11 -->
- [x] T014 Author `just demo` recording spec in `app/frontend/tests/demo/grid-workspace.demo.ts` exercising desktop (`1280×800`) and mobile (`375×812`) Grid workflows against real `hexomuxd` <!-- R11 -->
- [x] T015 Run full scoped verification (`just lint`, `just test-backend`, `just test-backend-race`, `just test-frontend`, `pnpm --dir app/frontend build`, `just pw test grid-workspace`, and `just demo grid-workspace`) confirming every unit passes within the 6-minute budget and `.demo/grid-workspace-{desktop,mobile}.webm` are produced cleanly <!-- R11 --> <!-- rework: re-verify all checks after Cycle 1 fixes -->

## Execution Order

- T001 and T002 establish the backend additive seams; T003 and T004 are parallelizable frontend foundations.
- T005 depends on T003; T006 and T007 depend on T003 and T005.
- T008, T009, and T010 depend on T004–T007 and converge in T011 (`GridWorkspacePage` + router/palette wiring).
- T012–T015 verify the integrated stack against live `hexomuxd`.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `POST /api/grid/workspaces/{wsId}/surfaces/move` atomically performs split-on-move (`split_dir`, `split_after`, `split_ratio`, `split_root`) using insert-before-remove normalization in one revision with zero PTY restarts and safe solo-self no-op — Verified in `layout.go:459-560`, `validate_layout_test.go` (including empty `TargetStackID` reorder & solo-self split no-op cases), and `TestIntegration_AtomicSplitOnMovePreservesLivePTY`.
- [x] A-002 R2: `POST /api/grid/workspaces/{wsId}/surfaces/{surfaceId}/update` atomically persists surface title, webview URL, and VS Code folder/workspace updates under CAS `expected_rev` and `op_id` idempotency — Verified in `service.go:660-747`, `api/grid_store.go:429-450`, and `TestGridAPI_SurfaceUpdateAndSplitMove`.
- [x] A-003 R3: `app/frontend/src/api/grid-client.ts` and `GridWorkspaceProvider` cover all `/api/grid/*` routes with `op_id` generation, serialized mutations, `409 rev_conflict` adoption, and `store_corrupt` non-destructive reporting; `/grid`, `/grid/$workspace`, `/grid/$workspace/$tab` render in production and dev builds while legacy tmux routes remain untouched — Verified in `grid-client.ts`, `grid-workspace-context.tsx`, `router.tsx`, unit tests, and `pnpm build`.
- [x] A-004 R4: Recursive `GridStage`, `GridSplitSash`, and `GridStack` support arbitrary nested horizontal/vertical splits, `18px` root-span / `clamp(25%,28px,110px)` edge split / center stack merge with `150×100` floor, horizontal chip reorder, draggable & double-click-equalizing sashes, `30px` compact headers, and ephemeral per-viewer Maximize/Restore — Verified in `grid-layout.ts`, `grid-stage.tsx`, `grid-split-sash.tsx`, `grid-stack.tsx`, `grid-layout.test.ts`, and E2E test 1.
- [x] A-005 R5: All four `SurfaceKind` types render live — Terminal via `<GridTerminal>` (`/ws/grid/terminals`), Webview via `WebFrameIframe` with durable URL bar (0 `hexomuxd` spawned), VS Code via `CodeSurface`, and GUI via lazy `GuiSurface` with explicit Keyboard Capture latch & `Shift+Alt+G` release — Verified in `surfaces/`, `grid-chords.ts` (`Shift+Alt+G`, `⇧⌘G`, `⇧Ctrl+G` release chords), `grid-surface-view.test.tsx`, `grid-workspace-page.test.tsx`, and E2E tests.
- [x] A-006 R6: `GridSurfaceStateOverlay` displays honest non-destructive recovery states for `restorable`, `exited`, `missing`, `daemon_unavailable`, `loading`, `disconnected`, `blocked`, `unreachable`, `code_server_unavailable`, and `gui_unavailable`, isolates `daemon_unavailable` terminals from non-terminal surfaces, and executes `/resources/{resId}/respawn` on Restore/Respawn — Verified in `grid-surface-state-overlay.tsx`, `grid-surface-view.test.tsx`, and E2E test 4.
- [x] A-007 R7: `GridSidebar` and `GridEmptyStates` implement workspace create/switch/rename/delete, ordered tabs with `⋮⋮` reorder and cross-tab drop targets, Detached Resources & Unattached Terminals tray with Attach/Adopt/Terminate, Recently Closed Reopen, and native empty host/workspace/tab states — Verified in `grid-sidebar.tsx`, `grid-empty-states.tsx`, `grid-workspace-context.tsx` (`terminateDetachedResource` for populated + 0-tab workspaces), `grid-workspace-page.tsx` (`GridEmptyHost` starter tab creation), and Vitest/E2E tests.
- [x] A-008 R8: Smart Close detaches live Terminal surfaces to Detached Resources on default `×`/`Alt+W` (with undo toast), closes stateless/exited surfaces cleanly, and gates explicit Terminate (`Shift+×`/`Shift+Alt+W`/menu) behind a confirmation modal with a Detach-instead option — Verified in `grid-workspace-page.tsx`, `grid-close-dialog.tsx`, `grid-workspace-page.test.tsx`, and E2E test 3.
- [x] A-009 R9: Mobile (`375×812`) renders an `absolute` slide-over sidebar drawer below `TopBar`, displays a single full-bleed active stack with a touch-sized (`coarse:min-h-[36px]`) bottom Stack Switcher Pill Bar, has zero horizontal page overflow, and never mutates `WorkspaceDoc.layout` — Verified in `grid-mobile-stack-bar.tsx`, `grid-workspace-page.test.tsx`, and E2E test 6.
- [x] A-010 R10: Every user-facing Grid action is registered in the global `Cmd+K` Command Palette via `useRegisterPaletteActions` (Constitution §V) and all documented `e.code` keyboard shortcuts route cleanly without leaking into inputs or trapping GUI capture — Verified in `grid-chords.ts` (`isGridNonTerminalTextInput`, `isGuiCaptureReleaseChord`), `grid-workspace-page.tsx`, `grid-workspace-page.test.tsx`, and E2E test 5.
- [x] A-011 R11: Go tests (including `-race`), Vitest tests, real-`hexomuxd` Playwright E2E (`grid-workspace.spec.ts`), `pnpm build`, `just lint`, and `just demo grid-workspace` (desktop + mobile `.webm`) all pass within the 6-minute unit budget — Verified (`just lint` 0 issues; `just test-backend-race` PASS; Grid Vitest specs 57/57 PASS; `pnpm build` PASS; `just test-e2e grid-workspace` 6/6 PASS in 44.3s; `.demo/grid-workspace-{desktop,mobile}.webm` present).

### Behavioral Correctness

- [x] A-012 R5: Moving a live Terminal surface between stacks or across tabs preserves identical `(mux_id, terminal_id, last_incarnation)` and running shell `$$` PID with zero PTY restart — Verified in `TestIntegration_AtomicSplitOnMovePreservesLivePTY` and E2E test 2.
- [x] A-013 R7: Creating an empty workspace or webview-only tab spawns zero `hexomuxd` processes (`mux_running: false`); creating the first Terminal lazy-starts `hexomuxd` — Verified in E2E test 4 and `grid-workspace-page.test.tsx`.
- [x] A-014 R8: Detaching a live Terminal via Smart Close leaves its shell process running and re-attaching it from Detached Resources resumes the exact live session; confirmed Terminate kills the PTY — Verified in E2E test 3.
- [x] A-015 R6: Respawning an exited or restorable Terminal preserves `terminal_id`, increments `incarnation`, and transitions cleanly back to interactive `<GridTerminal>` — Verified in E2E test 4 and `grid-surface-view.test.tsx`.

### Scenario Coverage

- [x] A-016 R11: `app/frontend/tests/e2e/grid-workspace.spec.ts` exercises desktop (`1280×800`) and mobile (`375×812`) viewports against a real isolated `hexomuxd`, carries JSDoc Test Intent Comments (`Proves:` + numbered `Steps:`) on every `test()`, and covers mixed surfaces, cross-tab PTY preservation, detach vs terminate, empty/webview-only/recovery states, Command Palette, and mobile stack switching — Verified in `grid-workspace.spec.ts` (6/6 PASS).
- [x] A-017 R11: Vitest tests cover `grid-layout.ts`, `grid-client.ts`, `grid-workspace-context.tsx`, `grid-surface-view.tsx`, and `grid-workspace-page.tsx` — Verified all 5 test suites pass.

### Edge Cases & Error Handling

- [x] A-018 R3: Stale `expected_rev` (`409 rev_conflict`) reconciles cleanly to the server's authoritative workspace state without overwriting external edits, and `store_corrupt` displays an honest non-destructive error banner — Verified in `grid-workspace-context.test.tsx` and `grid-workspace-page.test.tsx`.
- [x] A-019 R4: Dropping a surface onto an edge that would produce a tile smaller than `150×100px`, or splitting a 1-surface stack with itself, is visibly rejected without mutating workspace state — Verified in `grid-layout.ts`, `grid-stage.tsx`, and `grid-layout.test.ts`.
- [x] A-020 R5: GUI Keyboard Capture releases reliably via `Shift+Alt+KeyG` even while all other shortcuts are captured by the guest desktop — Verified in `grid-chords.ts` and `grid-workspace-page.test.tsx`.

### Code Quality

- [x] A-021 Pattern consistency: Go code uses `//exhaustive:enforce` on closed-set switches and `exec.CommandContext` with timeouts; TypeScript code prefers type narrowing over `as` casts and reuses existing HexoKit primitives (`Control`, `Dialog`, `GridTerminal`, `WebFrameIframe`, `CodeSurface`, `GuiSurface`, `useRegisterPaletteActions`, `useCoarsePointer`) — Verified across all Go and TS files (`just lint` 0 issues).
- [x] A-022 No client polling: Grid state synchronization uses event/mutation-driven reconciliation with zero `setInterval` polling loops (`fab/project/code-quality.md`) — Verified zero `setInterval` occurrences.
- [x] A-023 Zero legacy regression: Legacy tmux routes (`/$server`, `/$server/$window`), `/ws/terminals`, `TerminalClient`, `SurfaceLayout`, and `app/desktop/src/` remain untouched and existing test suites stay green — Verified via `git diff --name-only` and backend/frontend test runs.
- [x] A-024 Uniform HTTP verb & security: All new Grid backend mutation endpoints use `POST` (Constitution §IX) and validate all IDs/inputs before path/resource operations (Constitution §I) — Verified in `api/router.go:1675`, `api/grid_store.go:429-450`, and `internal/gridstore/service.go:672-700`.

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant

## Deferred Findings

- should-fix — `app/frontend/src/components/grid/grid-workspace-page.tsx:119-1080` — `GridWorkspacePageInner` (~960 lines) combines layout projection, keyboard chord dispatch, palette action registration, and modals in one function; extracting `buildGridPaletteActions` and `useGridChords` would align with `code-quality.md` function-size guidance.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Mount Grid UI on `/grid`, `/grid/$workspace`, `/grid/$workspace/$tab` in production builds leaving legacy tmux routes untouched | Required for `GR4` (`SHL-101`) production qualification and pre-`GR5` (`SHL-102`) coexistence | S:90 R:90 A:95 D:90 |
| 2 | Certain | Implement approved `GR-D3` (`SHL-96`) Smart Hybrid rules (`18px` root-span, `clamp(25%,28,110)` edges, `150×100` floor, Smart Close, Mobile Single-Stack + Pill Bar, `30px` headers, GUI capture release) | Human decision `SHL-96` approved `GR-P1` prototype rules verbatim | S:95 R:85 A:95 D:95 |
| 3 | Certain | Terminal surfaces mount `<GridTerminal>` (`GR2`) directly over `/ws/grid/terminals` with shared `GridRendererEngine` | Mandated by `SHL-100` and `GR-D2` | S:95 R:90 A:100 D:100 |
| 4 | Certain | Maximize/Restore and Mobile Single-Stack projection are viewer-local ephemeral React state, never persisted to `WorkspaceDoc` | Preserves multi-viewer isolation per `workspace-model.md` | S:85 R:95 A:90 D:90 |
| 5 | Confident | Add backwards-compatible `SplitDir`/`SplitAfter`/`SplitRatio`/`SplitRoot` to `MoveSurfaceReq` and `POST /api/grid/workspaces/{wsId}/surfaces/{surfaceId}/update` | Required for atomic drag-to-split on existing surfaces and durable Webview URL navigation while staying compatible with `GR1b` and parallel `SHL-106` | S:70 R:80 A:85 D:75 |
| 6 | Confident | Render Grid Webviews via `WebFrameIframe` without editing `app/desktop/src/` | Reuses HexoKit's proxy normalization, frame-check probe, zoom, find, and chord reclaim within one scoped web PR | S:70 R:80 A:80 D:75 |
| 7 | Confident | Reconcile Grid state on mutations, navigation, `focus`/`visibilitychange`, and `409 rev_conflict` without `setInterval` polling | Follows `code-quality.md` anti-pattern against client polling and avoids coupling to backend store internals | S:65 R:80 A:85 D:75 |

7 assumptions (4 certain, 3 confident, 0 tentative).
