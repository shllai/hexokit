# Intake: Mixed-Surface Tab Stacks and Splits UI (Terminal, Webview, VS Code, GUI)

**Change**: 261227-tsy9-grid-mixed-surface-stacks-splits-ui
**Created**: 2026-12-27

## Origin

Initiated from Linear Plan **The Grid Project (`a8be2eda5241`)**, issue **SHL-100** (`GR3 · Mixed-surface tab stacks and splits UI (Terminal, Webview, VS Code, GUI)`), targeting base branch `grid` in `shllai/hexokit`.

> Implement the approved mixed-surface split/stack workspace UI (from `GR-D1` and `GR-D3`) wired to the live workspace store (`GR1b`) and live `hexomux` terminal renderer (`GR2`).
>
> **Branch target:** `grid` in `shllai/hexokit`.
>
> **Scope:**
> - Mixed-surface layout tree UI supporting Terminal, Webview, VS Code, and GUI surfaces inside arbitrary horizontal/vertical splits and stacks.
> - Drag/keyboard reorder, split, stack, maximize/restore, cross-tab moves preserving live resources without restarting terminals, close-view vs terminate-resource flows, command palette parity (Constitution V), desktop + mobile responsive layouts, empty workspaces, webview-only tabs, and honest unavailable/respawn UI.
>
> **Acceptance:**
> - Unit + Playwright e2e tests covering keyboard/touch interactions, cross-tab resource preservation, empty/recovery states, and desktop + mobile viewports (≤5 min per shard, 6 min wall timeout).
> - One PR to `shllai/hexokit` targeting `grid` with `just demo` desktop + mobile (and shell if desktop bridge touched) PR evidence.

Upstream decisions and shipped dependencies feeding directly into this change:
- **SHL-93 (`GR-D1`)**: Locked the workspace hierarchy `Host -> Workspace -> Tab -> Layout (SplitNode|StackNode|null) -> Stack -> Surface (terminal|webview|vscode|gui) -> Resource` with prefixed ULIDs (`ws_`, `tab_`, `stk_`, `sfc_`, `res_`), flat `workspace.tab_order` + `tab.tags[]` + `workspace.tag_styles`, native empty workspaces and zero-terminal tabs, lazy per-workspace `hexomuxd` daemons (`mux_id`), atomic cross-tab moves without PTY restarts, and distinct detach vs terminate lifetimes.
- **SHL-95 (`GR-P1`) & SHL-96 (`GR-D3`)**: Approved the interactive HTML layout prototype rules (**Smart Hybrid Interaction Model**): `layout-drop.ts`-aligned split+stack drop grammar (`18px` root-span > `clamp(25%, 28px, 110px)` stack edges > center stack-merge, `150×100` tile floor), **Smart Close** (live Terminals detach to the sidebar Detached Resources tray by default; stateless/exited views close cleanly; explicit Terminate via `Shift+×` / menu with confirmation), **Mobile Single-Stack + bottom Stack Switcher Pill Bar** preserving desktop split trees untouched, **Compact `30px` folder-style stack headers**, and explicit **GUI Keyboard Capture** latch with release chord (`Shift+Alt+G` / `⇧⌘G` / `⇧Ctrl+G`).
- **SHL-98 (`GR1b`, PR #1553)**: Shipped `internal/gridstore` plain-file workspace store + lazy detached `hexomuxd` `MuxManager` + live reconciliation (`live|exited|restorable|missing|daemon_unavailable|unattached` + `ready|blocked|unreachable|code_server_unavailable|gui_unavailable`) + uniform `GET/POST /api/grid/*` HTTP API with `expected_rev` CAS, `op_id` idempotency, and closed undo ring.
- **SHL-99 (`GR2`, PR #1552)**: Shipped `<GridTerminal>` (`app/frontend/src/components/grid-terminal/grid-terminal.tsx`), `GridTerminalMux` (`/ws/grid/terminals`), and shared single-context `GridRendererEngine` (`WebGPU → WebGL2 → Canvas2D` glyph atlas).

## Why

With `GR1a` (HMXP v1 Go relay), `GR1b` (durable Grid workspace/tab/layout store and HTTP API), and `GR2` (`<GridTerminal>` shared GPU terminal renderer) now shipped on `grid`, HexoKit has the complete backend and terminal rendering substrate for Grid, but no real React workspace UI connecting them together. Today `<GridTerminal>` is only reachable through the dev-only `/__grid-terminal` harness, and there is no browser UI for creating/managing Grid workspaces, ordering tabs, arranging arbitrary horizontal/vertical splits and tab stacks of Terminal, Webview, VS Code, and GUI surfaces, moving live surfaces across tabs without restarting PTYs, recovering detached/restorable/unavailable resources, or operating Grid on mobile viewports.

Shipping `GR3` directly against the live `/api/grid/*` store and `/ws/grid/terminals` relay unlocks downstream `GR4` (`SHL-101` — real-device, mobile, and WAN qualification at 1–256 live streams) and `GR5` (`SHL-102` — adoption gate), while leaving all existing tmux routes (`/$server`, `/$server/$window`, `/ws/terminals`, `/api/sessions`) completely untouched for zero-regression coexistence prior to adoption.

## What Changes

### 1. Typed Frontend Grid Store Client & State Controller (`app/frontend/src/api/grid-client.ts`, `app/frontend/src/contexts/grid-workspace-context.tsx`)

Create a strict TypeScript API client and workspace state controller speaking every `GET/POST /api/grid/*` endpoint (`app/backend/api/router.go` lines 1662–1680):

- **Data types (`app/frontend/src/types/grid.ts`)**: Mirror `gridstore` Schema v1 verbatim:
  - `SurfaceKind`: `"terminal" | "webview" | "vscode" | "gui"`
  - `LayoutNode`: discriminated union `{ type: "split"; dir: "h" | "v"; weights: number[]; children: LayoutNode[] } | { type: "stack"; id: string; active_surface_id: string; surface_ids: string[] }`
  - `TerminalLiveState`: `"live" | "exited" | "restorable" | "missing" | "daemon_unavailable" | "unattached"`
  - `SurfaceLiveState`: `"loading" | "ready" | "unreachable" | "blocked" | "code_server_unavailable" | "gui_unavailable"`
  - `HostDoc`, `ReconciledHost`, `ReconciledHostWorkspace`, `WorkspaceDoc`, `ReconciledWorkspace`, `Tab`, `Surface`, `Resource`, `ReconciledSurface`, `ReconciledTerminal`, `ReconciledResource`, `DaemonHealth`, `ClosedEntry`, `ResolvedTarget`.
- **Idempotent CAS client (`app/frontend/src/api/grid-client.ts`)**:
  - Wraps all `GET/POST /api/grid/*` endpoints (`fetchGridHost`, `fetchGridWorkspace`, `createGridWorkspace`, `reorderGridWorkspaces`, `updateGridWorkspace`, `deleteGridWorkspace`, `createGridTab`, `reorderGridTabs`, `updateGridTab`, `closeGridTab`, `addGridSurface`, `moveGridSurface`, `updateGridSurface`, `closeGridSurface`, `updateGridLayout`, `respawnGridResource`, `attachGridResource`, `fetchGridClosed`, `reopenGridClosed`, `resolveGridTarget`).
  - Automatically attaches a fresh `op_id` (`crypto.randomUUID()`) per user mutation so transient network retries replay cleanly without duplicating terminals.
  - Parses structured `409 Conflict` responses (`code === "rev_conflict"` returning `current_rev` + `workspace`/`host`, `idempotency_conflict`, `duplicate_slug`, `protected`) and `500 store_corrupt` (`path`, `error`) into typed `GridApiError` instances.
- **Workspace state controller (`GridWorkspaceProvider` / `useGridWorkspace`)**:
  - Holds reconciled host summary (`ReconciledHost`), active reconciled workspace (`ReconciledWorkspace`), recently-closed ring (`ClosedEntry[]`), device-local UI state (`focusedStackId` override synced with persisted restore default, ephemeral `maximizedStackId: string | null`, active mobile stack selection, in-flight mutation serialization queue so rapid clicks never self-conflict on `expected_rev`).
  - On `rev_conflict` from an external writer (CLI, agent hook, second viewer): immediately adopts the authoritative `workspace`/`host` returned in the 409 payload, refreshes reconciled live state, and surfaces a non-blocking toast explaining the external update (Constitution §II: external writes win).
  - Re-reconciles cleanly on navigation, browser `focus`/`visibilitychange`, explicit Refresh, and post-mutation (no `setInterval` client polling per `code-quality.md`).
  - Surfaces `store_state === "corrupt"` with an honest non-destructive error banner showing the corrupt file path without overwriting disk.

### 2. Additive Backend Seams in `internal/gridstore` & `api/grid_store.go`

Add two small, strictly backwards-compatible seams required by the approved `GR-P1`/`GR-D3` interactions (keeping all existing `GR1b` contracts and `SHL-106` SQLite compatibility intact):

1. **Atomic split-on-move in `POST /api/grid/workspaces/{wsId}/surfaces/move`**:
   - Extend `gridstore.MoveSurfaceReq` with optional fields:
     ```go
     SplitDir   string  `json:"split_dir,omitempty"`   // "" -> stack merge; "h" | "v" -> split
     SplitAfter bool    `json:"split_after,omitempty"` // false -> left/top; true -> right/bottom
     SplitRatio float64 `json:"split_ratio,omitempty"` // (0,1), default 0.5
     SplitRoot  bool    `json:"split_root,omitempty"`  // true -> wrap target tab root layout in new split
     ```
   - Implement `MoveSurfaceWithOptions` (called by `Service.MoveSurface`, preserving `MoveSurface` signature unchanged) using **insert-before-remove normalization**:
     - Reject splitting a 1-surface stack with itself as a safe no-op.
     - When `SplitDir != ""`: insert a new `StackNode` holding `surfaceID` either wrapping `dstTab.Layout` (`SplitRoot: true`) or wrapping `targetStackID` (`SplitStack`), then detach `surfaceID` from its source stack (collapsing single-child splits and normalizing remaining weights), all inside one locked atomic workspace mutation (`rev + 1`) without touching any backing PTY or resource.
2. **Durable surface/resource update in `POST /api/grid/workspaces/{wsId}/surfaces/{surfaceId}/update`**:
   - Add `gridstore.UpdateSurfaceReq` (`expected_rev`, `op_id`, optional `*string` fields `title`, `webview_url`, `vscode_folder`, `vscode_workspace_file`) and `Service.UpdateSurface` + `handleGridSurfaceUpdate` in `api/grid_store.go` & `api/router.go` (Constitution §IX uniform `POST`).
   - Allows Webview address-bar navigation, surface title edits, and VS Code folder updates to persist atomically before acknowledgement (Constitution §II).

### 3. Production Grid Workspace Routes (`app/frontend/src/router.tsx`)

Register lazy-loaded Grid workspace routes under `appLayoutRoute` (so they share the persistent `RootTopBar`, `CommandPalette`, `ThemeProvider`, and `Settings` overlay, and remain available in production builds for `GR4` qualification without affecting legacy tmux routes):

- `/grid` → `GridWorkspacePage` (auto-selects first workspace or displays Empty Host / Create Workspace onboarding when zero Grid workspaces exist).
- `/grid/$workspace` → `GridWorkspacePage` (loads workspace by slug or `ws_*` ID; auto-selects first tab or renders the native Empty Workspace view when `tab_order.length === 0`).
- `/grid/$workspace/$tab` → `GridWorkspacePage` (selects `tab_*`, honors optional `#sfc_<ulid>` URL hash to focus/activate a specific surface on arrival, and falls back gracefully if the tab was closed/deleted).
- Preserve all existing routes (`/`, `/$server`, `/$server/$window`, `/board/$name`, `/plan/$id`, dev-only `/__controls` & `/__grid-terminal`) completely untouched.
- Add a clean entry point in the global Command Palette (`Grid: Open Grid Workspace`) and paste-to-jump support for canonical Grid refs (`GET /api/grid/resolve`).

### 4. Mixed-Surface Split/Stack Layout Tree & Drag-Drop Engine (`app/frontend/src/lib/grid-layout.ts`, `app/frontend/src/components/grid/`)

Build the pure layout geometry/drop-zone library and recursive React tree renderer implementing the approved `GR-P1` / `GR-D3` rules:

- **Layout geometry & drop resolver (`app/frontend/src/lib/grid-layout.ts`)**:
  - Pure functions with full unit test coverage: `collectGridStacks(node)`, `findGridStack(node, stackId)`, `findStackForSurface(node, surfaceId)`, `computeGridGeometry(node, rect, splitGapPx)` (returns per-stack rects and per-sash descriptors with `path: number[]` matching `gridstore.SetSplitWeights`), `resolveGridDropTarget(stageRect, stackGeoms, point, sourceSurfaceId, sourceStackId)`.
  - Exact approved geometry constants:
    - `ROOT_EDGE_PX = 18` (outer stage band → `root-split` on `left | right | top | bottom`, highest precedence)
    - `EDGE_BAND_FRACTION = 0.25`, clamped to `28px..110px` (`edgeBand(dim)`) → per-stack `split` (`left | right | top | bottom`)
    - Center interior of another stack → `stack` merge
    - Minimum tile floor `MIN_TILE_W = 150`, `MIN_TILE_H = 100` (disables invalid splits with clear visual indicator; prevents splitting a 1-surface stack with itself).
  - Keyboard navigation helpers: spatial / DFS next & previous stack, cycle active surface within focused stack, reorder surface left/right within stack, move surface to another stack/tab, split active surface out horizontally/vertically.
- **Recursive split/stack stage (`grid-stage.tsx`, `grid-split-sash.tsx`, `grid-stack.tsx`)**:
  - Renders arbitrary nested `SplitNode` (`dir: "h" | "v"`, proportional flex/grid weights) with draggable `6px` split sashes: pointer drag updates live preview smoothly and commits normalized weights once on pointer-up via `POST /layout` (`action: "set_split_weights"`), clamping so no child falls below the `150×100` floor; double-clicking a sash resets equal weights (`1/N`).
  - **Compact `30px` folder-style `GridStack` header**:
    - Horizontal list of surface tab chips (surface kind glyph: `>_` Terminal, globe Webview, `{}` VS Code, window GUI; surface title; live state dot; active folder-tab highlight; focused-stack accent indicator; tooltip showing `sfc_*`, `res_*`, `terminal_id`, `inc #N`).
    - Horizontal pointer drag on surface chips reorders within the stack (`POST /layout` `action: "reorder_stack"`); dragging out of the header enters full-stage drop-zone mode showing translucent drop preview rect + label (`Split right → new stack`, `Stack into …`, `Span left (root split)`, or drop onto a sidebar tab row for cross-tab move).
    - Header right-side cluster: `+` Add Surface menu (`Terminal`, `Webview`, `VS Code`, `GUI`, plus quick-attach of any Detached Resource), Maximize/Restore stack button (`⤢`/`⤡`, ephemeral per-viewer), `⋯` Stack/Surface overflow menu (Split Left/Right/Top/Bottom, Move to Tab…, Detach View, Terminate Resource, Reorder Left/Right, Copy Canonical Link), and `×` Close button.
    - Clicking or focusing inside any stack sets device-local focus and commits `focus_stack` / `select_surface` cleanly; maximizing a stack fills the stage without mutating `WorkspaceDoc` (restored via `Escape`, header button, or palette).

### 5. Four Typed Surface Renderers & Honest Lifecycle / Fault Overlays (`app/frontend/src/components/grid/surfaces/`)

Wire all four immutable `SurfaceKind` types inside `GridSurfaceView`:

- **Terminal (`grid-terminal-surface.tsx`)**:
  - Renders live `<GridTerminal>` (`GR2`) wired directly to `(res.terminal.mux_id, res.terminal.terminal_id, res.terminal.last_incarnation)` via shared `GridTerminalMux` and `GridRendererEngine`.
  - Passes `focused={isFocusedStack && isActiveInStack}`, `priority={isActiveInStack ? (isFocusedStack ? "high" : "normal") : "paused"}`, `fontSize` (from `ChromeContext`), and forwards `onTitleChange`, `onProgressChange`, `onStateChange`, `onOwnershipChange`, `onFocusRequest`.
  - Only mounts `<GridTerminal>` when reconciled `terminal.state === "live"` (or shows frozen/exited view + overlay when `exited`). Inactive stack surfaces unmount/pause subscriptions cleanly while keeping the PTY alive in `hexomuxd`.
  - Cross-tab and intra-tab moves preserve `(mux_id, terminal_id, last_incarnation)` identically — zero PTY restarts, shell PID and scrollback survive intact.
- **Webview (`grid-webview-surface.tsx`)**:
  - Renders a focused single-surface Webview with compact address bar (`Back`, `Forward`, `Reload`, URL input with safe `http:`/`https:`/local-proxy normalization via `toProxySrc`/`classifyAddress`, `Open External`), backed by `WebFrameIframe` (reusing HexoKit's frame-check refusal probe, same-origin chord reclaim, zoom, and find-in-page).
  - Submitting a new URL persists via `POST /api/grid/workspaces/{wsId}/surfaces/{sfcId}/update`.
  - Webview-only tabs and workspaces spawn **zero** `hexomuxd` processes (`daemons` empty / `mux_running: false`).
- **VS Code (`grid-vscode-surface.tsx`)**:
  - Computes `/code/?workspace=...` or `/code/?folder=...` from `resource.vscode` (falling back to `workspace.default_cwd`) and mounts HexoKit's `CodeSurface` with chord reclaim and reload verb when `reconciled.state !== "code_server_unavailable"`.
- **GUI (`grid-gui-surface.tsx`)**:
  - Lazy-loads HexoKit's `GuiSurface` (`@novnc/novnc` over `/ws/gui/host`) when `reconciled.state !== "gui_unavailable"`.
  - Implements the approved **Keyboard Capture** latch toggle in the GUI surface bar/header with an unambiguous visual banner and release chord (`Shift+Alt+G` / `⇧⌘G` / `⇧Ctrl+G`): while capture is active, all other Grid chords pass through to the guest desktop; pressing the release chord immediately releases capture back to Grid.
- **Honest Unavailable / Recovery Overlays (`grid-surface-state-overlay.tsx`)**:
  - Handles every reconciled and transport state honestly (never blank, never silently auto-restarting processes):
    - `restorable`: Shows saved `manifest_cwd` / `manifest_argv`, `terminal_id`, next incarnation `#(inc+1)`, with **Restore PTY** button (`POST /resources/{resId}/respawn`) and **Terminate** button.
    - `exited`: Shows exit code / signal, `cwd`, with **Respawn Process** (`POST /resources/{resId}/respawn`) and **Close View** buttons.
    - `missing`: Explains terminal is absent from live `hexomuxd` and manifest, offering **Recreate from Spawn Spec** (`POST /resources/{resId}/respawn`) or **Terminate**.
    - `daemon_unavailable`: Clearly indicates `hexomuxd` socket is unreachable for `mux_id` while noting non-terminal surfaces (Webview, VS Code, GUI) remain unaffected, with **Retry Reconcile** and **Respawn / Start Daemon** actions.
    - `loading` / `disconnected`: Honest connecting / stream-disconnected veil with **Reconnect** and **Detach View** actions.
    - `blocked` / `unreachable` (Webview), `code_server_unavailable` (VS Code), `gui_unavailable` (GUI): Clear diagnostic copy + **Open External** (for blocked Webview) or **Retry** action.

### 6. Sidebar, Smart Close, Detached Resources, Undo Ring & Empty States (`app/frontend/src/components/grid/`)

- **Grid Workspace Sidebar (`grid-sidebar.tsx`)**:
  - **Workspace switcher**: Lists all Grid workspaces (`host.workspace_order`), showing tab count, `mux_running` status pill (`live` vs `idle / 0 PTYs`), `+ New Workspace` inline/dialog form (creates empty workspace with zero `hexomuxd` started), workspace rename/delete (respecting `protected`).
  - **Ordered Tabs list (`workspace.tab_order`)**:
    - Drag `⋮⋮` handle to reorder tabs (`POST /tabs/order`), inline click/double-click or menu rename (`POST /tabs/{tabId}/update`), tag chips (`tab.tags` styled via `workspace.tag_styles`), surface count / kind summary pills, `+ New Tab` split button (`Terminal`, `Webview`, `VS Code`, `GUI`, `Empty Tab`).
    - Every tab row is a live **cross-tab drop target**: dragging any surface chip onto a sidebar tab row highlights the row and executes `POST /surfaces/move` on drop with zero PTY restart.
  - **Detached Resources & Unattached Terminals tray**:
    - Displays `reconciled.detached_resources` (kept alive by `mode: "detach"`) and `reconciled.unattached_terminals` (`state: "unattached"` running in `hexomuxd`).
    - One-click **Attach** (`POST /resources/{resId}/attach` into active tab/stack, or `resId = "adopt"` for unattached terminals) and **Terminate** (with confirmation).
  - **Recently Closed undo list**:
    - Loads `GET /api/grid/workspaces/{wsId}/closed` and offers one-click **Reopen** (`POST /closed/{closedId}/reopen`).
- **Smart Close & Terminate Flows (`grid-close-dialog.tsx`)**:
  - Default `×` / Close View chord:
    - Live Terminal (`kind === "terminal"` and `state === "live"`): **Detaches** (`mode: "detach"`), moving `res_*` into the sidebar Detached Resources tray with a toast (`Detached <title> — still running in Detached Resources` + `Undo / Attach` action).
    - Stateless or non-running surfaces (Webview, VS Code, GUI, `exited`/`missing` terminals): **Closes cleanly** (`mode: "terminate"`, never stopping host `code-server` or `rk-gui`) and enters the Recently Closed ring.
  - Explicit `Shift+×` / Terminate chord / `⋯ → Terminate Resource`:
    - Opens a confirmation dialog showing exact resource identity (`res_*`, `terminal_id`, `cwd`, live state) with secondary **Detach instead** button (for live terminals) and primary danger **Terminate** button (`mode: "terminate"`).
  - Closing a tab (`×` on tab row or palette): offers Smart Close / Detach all live terminals vs Terminate Tab with confirmation when live terminals exist.
- **Native Empty States**:
  - **Empty Host (0 workspaces)**: Clean onboarding card to create first workspace (optionally empty, terminal, or webview-only).
  - **Empty Workspace (`tab_order.length === 0`)**: Shows workspace name, ID, `hexomuxd: stopped (lazy)` badge, and quick-create buttons (`+ Terminal Tab`, `+ Webview Tab (0 PTYs)`, `+ VS Code Tab`, `+ GUI Tab`). Creating a Webview tab visibly keeps `hexomuxd` stopped.
  - **Empty Tab (`tab.layout === null`)**: Shows tab title and quick-add buttons for all four surface kinds plus any detached resources ready to attach.

### 7. Desktop + Mobile Responsive Layout & Status Bar

- **Desktop (`>= 640px` / fine pointer)**:
  - Persistent sidebar + full arbitrary split/stack stage + compact Grid status footer showing workspace slug, `rev`, active `mux_id` health, focused surface (`sfc_*` / `res_*` / `inc #N`), and shortcut hint (`?`).
- **Mobile (`< 640px` or coarse pointer, verified at `375×812`)**:
  - Sidebar collapses into an `absolute` slide-over drawer inside the main area (preserving top bar visibility and toggle-to-close per `project/context.md`).
  - **Single Active Stack + bottom Stack Switcher Pill Bar**: When a tab has multiple stacks in its split tree, mobile renders ONLY the currently focused stack full-bleed (no crushed `<150px` columns) and renders a single-row scrollable/touch-sized (`coarse:min-h-[36px]`) bottom **Stack Switcher Pill Bar** listing every stack in DFS order (`Stack 1: Terminal`, `Stack 2: VS Code`, `Stack 3: GUI`) plus quick `+` / Move / Close actions. The underlying desktop split tree (`WorkspaceDoc.tabs[tabId].layout`) is **never mutated** by viewing on mobile!
  - Touch-friendly controls (`coarse:` hit targets, no horizontal page overflow at `375px`).

### 8. Keyboard Shortcuts & Complete Command Palette Parity (Constitution §V)

- Register every Grid user-facing action via `useRegisterPaletteActions` into HexoKit's global `Cmd+K` Command Palette (`CommandPalette`):
  - **Workspace**: `Grid: New Workspace`, `Grid: Switch Workspace…`, `Grid: Rename Workspace`, `Grid: Refresh & Reconcile`
  - **Tab**: `Grid: New Terminal Tab`, `Grid: New Webview Tab`, `Grid: New VS Code Tab`, `Grid: New GUI Tab`, `Grid: Switch Previous Tab`, `Grid: Switch Next Tab`, `Grid: Rename Current Tab`, `Grid: Move Tab Up / Down`, `Grid: Close Tab (Detach)` / `Grid: Terminate Tab`
  - **Surface & Stack**: `Grid: Add Surface to Stack…` (Terminal / Webview / VS Code / GUI), `Grid: Split Surface Right / Left / Down / Up…`, `Grid: Focus Previous / Next Stack`, `Grid: Cycle Previous / Next Surface in Stack`, `Grid: Reorder Surface Left / Right in Stack`, `Grid: Move Surface to Tab…` (subList of workspace tabs), `Grid: Move Surface to New Split (Right/Down/Left/Up)`, `Grid: Maximize / Restore Stack`, `Grid: Equalize Split Weights`, `Grid: Close View (Detach Surface)`, `Grid: Terminate Surface Resource`, `Grid: Respawn / Restore Focused Terminal`, `Grid: Attach Detached Resource…`, `Grid: Adopt Unattached Terminal…`, `Grid: Reopen Recently Closed…`, `Grid: Toggle GUI Keyboard Capture`, `Grid: Copy Canonical Surface Link`, `Grid: Show Keyboard Shortcuts`.
- Bind browser-safe Grid keyboard chords (using `e.code` per HexoKit keybindings convention, honoring input focus, `shouldRefuseTerminalChord`, and GUI Keyboard Capture release):
  - `Alt+ArrowLeft` / `Alt+ArrowRight`: Focus prev/next stack
  - `Alt+BracketLeft` / `Alt+BracketRight`: Cycle prev/next surface in focused stack
  - `Alt+ArrowUp` / `Alt+ArrowDown`: Switch prev/next tab
  - `Alt+KeyM`: Maximize / restore focused stack (`Escape` also restores)
  - `Alt+KeyW`: Smart Close / Detach focused surface; `Shift+Alt+KeyW`: Terminate focused surface (with confirm)
  - `Alt+KeyN`: New Tab; `Alt+KeyB`: Toggle Grid sidebar
  - `Shift+Alt+KeyG`: Toggle/Release GUI Keyboard Capture
  - `?` (outside text inputs): Open Grid Keyboard Shortcut Map dialog.

### 9. Verification: Unit Tests, Playwright E2E, and `just demo` PR Evidence

All verification runs through repository `just` recipes on the isolated throwaway rig within the 5-minute target / 6-minute wall-clock limit (Constitution § Fast Feedback & § PR Evidence):

- **Go backend tests (`just test-backend` & race)**: Unit & integration tests in `app/backend/internal/gridstore/` and `app/backend/api/grid_store_test.go` covering atomic split-on-move (`SplitDir`, `SplitAfter`, `SplitRoot`, self-stack no-op, PTY survival), `UpdateSurface` (title, webview URL, CAS 409, idempotency replay).
- **Frontend Vitest unit tests (`just test-frontend`)**:
  - `grid-layout.test.ts`: geometry computation, `18px` root-span vs `clamp(25%,28,110)` edge bands vs center stack merge, `150×100` floor, solo-self no-op, DFS navigation.
  - `grid-client.test.ts`: typed API calls, `op_id` generation, `409 rev_conflict` / `store_corrupt` parsing.
  - `grid-workspace-page.test.tsx`: Smart Close detach vs terminate, command palette registration completeness (Constitution §V), keyboard shortcuts + GUI capture release, empty workspace / webview-only tab / corrupt store / restorable & daemon_unavailable recovery overlays, mobile Single-Stack + Stack Switcher Pill Bar rendering without mutating split tree.
- **Playwright E2E tests (`app/frontend/tests/e2e/grid-workspace.spec.ts`, with Test Intent Comments per Constitution)**:
  - Runs against live Go daemon + real isolated pinned `hexomuxd` binary (zero mocked terminal backend):
    1. Mixed-surface 5-surface / 3-stack workspace (Terminal + Webview + VS Code + GUI): live shell echo in `<GridTerminal>`, stack surface switching, split sash resize + equalize, drag-to-split, drag-to-stack, maximize/restore.
    2. Atomic cross-tab move preserving live terminal resource: start identifiable marker process/state (`$$` PID + shell variable) in Tab A, drag/move terminal surface to Tab B, assert identical `terminal_id`, `incarnation`, and live shell PID (`$$`) with zero PTY restart.
    3. Close-view (detach) vs terminate-resource + undo ring: Smart Close live terminal → appears in Detached Resources tray → re-attach preserves live shell state; explicit Terminate removes resource after confirmation; Reopen Closed works.
    4. Empty workspace & webview-only tab (0 PTYs / `mux_running: false`) + honest recovery states (`exited` → Respawn increments incarnation and restores live shell; `restorable` / unavailable overlays).
    5. Command palette parity (`Cmd+K` executes split, move, maximize, close) & keyboard navigation (`Alt+Arrows`, `Alt+[/]`, `Alt+M`, `Escape`).
    6. Mobile (`375×812`) responsive layout & touch interactions: drawer opens without hiding TopBar, multi-stack tab renders Single Active Stack + bottom Stack Switcher Pill Bar with zero horizontal overflow, switching stacks via pill bar preserves desktop split tree intact on reload.
- **PR Evidence (`app/frontend/tests/demo/grid-workspace.demo.ts`)**:
  - Run `just demo grid-workspace` producing both desktop (`1280×800`) and mobile (`375×812`) `.webm` recordings (no `app/desktop/src/` changes, so web desktop + mobile lanes apply).

## Affected Memory

- `hexokit/ui/grid-workspace`: (new) Mixed-surface Grid workspace UI (`/grid`, `/grid/$workspace`, `/grid/$workspace/$tab`), split/stack layout tree & drop-zone grammar, Smart Close detach vs terminate flows, four surface renderers (Terminal `<GridTerminal>`, Webview, VS Code, GUI with keyboard capture), honest unavailable/respawn overlays, mobile Single-Stack + Pill Switcher, keyboard shortcuts, and Command Palette parity.
- `hexokit/ui/routes-and-shell`: (modify) Document the new `/grid`, `/grid/$workspace`, and `/grid/$workspace/$tab` routes coexisting alongside legacy tmux routes.
- `hexokit/ui/keyboard-and-palette`: (modify) Document the Grid workspace keyboard chords and `useRegisterPaletteActions` Command Palette entries.
- `hexokit/grid-store`: (modify) Document additive `MoveSurfaceReq` split-on-move fields (`split_dir`, `split_after`, `split_ratio`, `split_root`) and `UpdateSurface` (`POST /api/grid/workspaces/{wsId}/surfaces/{surfaceId}/update`).
- `hexokit/api-and-sockets`: (modify) Add `POST /api/grid/workspaces/{wsId}/surfaces/{surfaceId}/update` and document split-on-move fields on `POST /api/grid/workspaces/{wsId}/surfaces/move`.

## Impact

- **Frontend (new modules)**:
  - `app/frontend/src/types/grid.ts`
  - `app/frontend/src/api/grid-client.ts` (+ `.test.ts`)
  - `app/frontend/src/lib/grid-layout.ts` (+ `.test.ts`)
  - `app/frontend/src/contexts/grid-workspace-context.tsx` (+ `.test.tsx`)
  - `app/frontend/src/components/grid/` (`grid-workspace-page.tsx`, `grid-sidebar.tsx`, `grid-stage.tsx`, `grid-stack.tsx`, `grid-split-sash.tsx`, `grid-mobile-stack-bar.tsx`, `grid-close-dialog.tsx`, `grid-shortcuts-dialog.tsx`, `grid-empty-states.tsx`, `grid-status-bar.tsx`, `surfaces/grid-surface-view.tsx`, `surfaces/grid-terminal-surface.tsx`, `surfaces/grid-webview-surface.tsx`, `surfaces/grid-vscode-surface.tsx`, `surfaces/grid-gui-surface.tsx`, `surfaces/grid-surface-state-overlay.tsx`, plus colocated Vitest tests)
- **Frontend (minimal existing file edits)**:
  - `app/frontend/src/router.tsx` (mount lazy `/grid`, `/grid/$workspace`, `/grid/$workspace/$tab` routes)
  - `app/frontend/src/app.tsx` (global palette entry `Grid: Open Grid Workspace` + Paste-to-Jump resolution for Grid canonical URLs)
  - `app/frontend/src/globals.css` (scoped `.rk-grid-*` styles if needed, honoring theme tokens & `prefers-reduced-motion`)
- **Backend (minimal additive edits)**:
  - `app/backend/internal/gridstore/layout.go` (insert-before-remove split-on-move helper)
  - `app/backend/internal/gridstore/service.go` (`MoveSurfaceReq` optional split fields + `UpdateSurfaceReq`/`UpdateSurface`)
  - `app/backend/api/grid_store.go` & `app/backend/api/router.go` (`handleGridSurfaceUpdate` route)
  - `app/backend/internal/gridstore/validate_layout_test.go`, `integration_test.go`, `app/backend/api/grid_store_test.go`
- **E2E & Demo**:
  - `app/frontend/tests/e2e/grid-workspace.spec.ts`
  - `app/frontend/tests/demo/grid-workspace.demo.ts`
- **Untouched**: Legacy tmux routes (`/$server`, `/$server/$window`), `/ws/terminals`, `TerminalClient`/`RelayMux`, `SurfaceLayout`, `app/desktop/src/`.

## Open Questions

None — all workspace hierarchy, storage schema, renderer, and interaction/mobile/focus/close rules were explicitly decided in `GR-D1` (`SHL-93`), `GR-D2` (`SHL-94`), `GR-P1` (`SHL-95`), and `GR-D3` (`SHL-96`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Mount Grid UI on `/grid`, `/grid/$workspace`, `/grid/$workspace/$tab` in production builds while leaving all legacy tmux routes (`/$server`, `/$server/$window`, `/ws/terminals`) untouched | Required so downstream `GR4` (`SHL-101`) can qualify real-device/mobile/WAN builds while preserving zero-regression coexistence ahead of the `GR5` (`SHL-102`) adoption gate | S:90 R:90 A:95 D:90 |
| 2 | Certain | Implement the exact Smart Hybrid Interaction Model approved in `GR-D3` (`SHL-96`) and prototyped in `GR-P1` (`SHL-95`): `18px` root-span + `clamp(25%,28px,110px)` edge split + center stack merge, `150×100` tile floor, Smart Close (live terminals detach, stateless/exited close cleanly, `Shift+×`/menu terminates with confirm), Mobile Single-Stack + bottom Pill Switcher, `30px` folder headers, GUI capture release chord | Directly approved by human decision `SHL-96` ("Approve prototype rules") over `SHL-95`'s recommended Smart Hybrid Interaction Model | S:95 R:85 A:95 D:95 |
| 3 | Certain | Wire Terminal surfaces directly to `<GridTerminal>` (`GR2`) over `/ws/grid/terminals` sharing one `GridRendererEngine` and `GridTerminalMux`, never xterm.js | Mandated by `SHL-100` scope and `GR-D2` (`SHL-94`) / `GR2` (`SHL-99`) | S:95 R:90 A:100 D:100 |
| 4 | Certain | Keep stack maximize/restore state ephemeral per-viewer in React state (restored via `Escape`, button, or tab switch) without mutating `WorkspaceDoc` | `fab/plans/sahil/grid/workspace-model.md` specifies transient local navigation on one device must never alter another viewer's layout or workspace revision | S:85 R:95 A:90 D:90 |
| 5 | Confident | Add two small backwards-compatible backend seams in `internal/gridstore` & `api/grid_store.go`: optional split-on-move fields (`split_dir`, `split_after`, `split_ratio`, `split_root`) on `POST /api/grid/workspaces/{wsId}/surfaces/move` and `POST /api/grid/workspaces/{wsId}/surfaces/{surfaceId}/update` for durable Webview URL / surface title edits | `GR1b`'s `MoveSurfaceReq` currently supports stack-only moves and has no surface update route; additive fields keep existing `GR1b` contracts and parallel `SHL-106` (SQLite) work fully compatible while honoring Constitution §II & §IX | S:70 R:80 A:85 D:75 |
| 6 | Confident | Use `WebFrameIframe` for Grid Webview surfaces without modifying `app/desktop/src/` Electron native web-tile bridge | Reuses HexoKit's existing proxy URL normalization, frame-check probe, zoom, find, and chord reclaim while keeping `app/desktop/src/` untouched (scoped single PR for browser + mobile web UI) | S:70 R:80 A:80 D:75 |
| 7 | Confident | Synchronize Grid workspace state via on-demand `/api/grid/*` reconciliation after mutations, on navigation, on `focus`/`visibilitychange`, and on `409 rev_conflict` responses (no `setInterval` polling) | Matches `code-quality.md` anti-pattern against client polling and keeps `GR3` independent of backend store internals changing in parallel `SHL-106` | S:65 R:80 A:85 D:75 |

7 assumptions (4 certain, 3 confident, 0 tentative, 0 unresolved).
