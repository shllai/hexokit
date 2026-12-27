---
type: memory
description: "Mixed-surface Grid workspace UI (/grid, /grid/$workspace, /grid/$workspace/$tab): CAS client and serialized GridWorkspaceProvider, recursive split/stack stage with 18 px root-span and 150x100 tile floor, compact 30 px stack headers, Terminal/Webview/VS Code/GUI renderers with keyboard capture, honest recovery/respawn overlays, Smart Close detach vs terminate, Detached/Closed trays, mobile Pill Switcher, e.code chords, and Command Palette parity."
---
# HexoKit UI — Grid Workspace

**Domain**: hexokit/ui

## Overview

`GridWorkspacePage` (`app/frontend/src/components/grid/grid-workspace-page.tsx`) implements HexoKit's mixed-surface Grid workspace UI on `/grid`, `/grid/$workspace`, and `/grid/$workspace/$tab`, wiring the durable plain-file store ([grid-store](/hexokit/grid-store.md)) and live `<GridTerminal>` shared GPU terminal renderer ([grid-terminal](/hexokit/ui/grid-terminal.md)) together while coexisting alongside legacy tmux routes (`/$server`, `/$server/$window`) and `/ws/terminals` (261227-tsy9-grid-mixed-surface-stacks-splits-ui).

## Client, State Controller & Coexistence Routes (`types/grid.ts`, `api/grid-client.ts`, `contexts/grid-workspace-context.tsx`)

- **Schema v1 client (`grid-client.ts`)**: Typed wrappers for every `GET/POST /api/grid/*` endpoint ([api-and-sockets](/hexokit/api-and-sockets.md)), automatically attaching a fresh `op_id` (`crypto.randomUUID()`) per mutation and parsing structured `409 rev_conflict` (carrying authoritative `workspace`/`host` and `current_rev`), `idempotency_conflict`, `duplicate_slug`, `protected`, and `500 store_corrupt` (`path`, `error`) responses into `GridApiError`.
- **Serialized state controller (`GridWorkspaceProvider` / `useGridWorkspace`)**:
  - Executes workspace and host mutations sequentially through a single promise queue while synchronizing `workspaceRef.current` / `hostRef.current` immediately after each commit so rapid user actions never self-conflict on `expected_rev`.
  - Adopts authoritative `409 rev_conflict` documents from external writers (Constitution §II), triggers live reconciliation, and displays a non-blocking external-update toast.
  - Re-reconciles on mount, navigation, `window` `focus`, and `document` `visibilitychange` (with a 500 ms debounce and zero `setInterval` polling).
  - Surfaces `store_state: "corrupt"` via `GridCorruptBanner` showing the corrupt file path without overwriting disk.
  - Holds viewer-local ephemeral state (`maximizedStackId`, mobile active stack projection, and `guiCapture`) outside `WorkspaceDoc`.
- **Production routes (`router.tsx`)**: Lazy-loaded `/grid`, `/grid/$workspace`, and `/grid/$workspace/$tab` routes mount inside `appLayoutRoute` (sharing `RootTopBar`, `Shell`, `CommandPalette`, and `Settings`), honoring `#sfc_<ulid>` URL fragments to focus/select target surfaces on arrival and falling back gracefully when tabs or workspaces are missing.

## Layout Engine, Drop-Zone Grammar & Split/Stack Stage (`lib/grid-layout.ts`, `grid-stage.tsx`, `grid-stack.tsx`, `grid-split-sash.tsx`)

- **Pure layout geometry (`grid-layout.ts`)**: `computeGridGeometry` calculates stack bounding boxes and `6 px` (`GRID_SPLIT_GAP_PX`) split sashes matching `gridstore.SetSplitWeights` child-index paths. `resolveGridDropTarget` enforces the approved Smart Hybrid drop grammar:
  - `ROOT_EDGE_PX = 18` outer stage band → `root-split` (`left | right | top | bottom`, highest precedence).
  - Per-stack `edgeBand(dim) = clamp(25%, 28px, 110px)` → sibling stack `split` (`left | right | top | bottom`).
  - Center interior of another stack → `stack` merge.
  - Minimum tile floor `MIN_TILE_W = 150`, `MIN_TILE_H = 100` rejects undersized splits visibly, and splitting a 1-surface stack with itself is rejected as a no-op.
- **Stage & sashes (`grid-stage.tsx`, `grid-split-sash.tsx`)**: Renders arbitrary nested horizontal (`h`) and vertical (`v`) `SplitNode` trees. Dragging a `6 px` sash previews clamped weights smoothly and commits once on pointer-up when moved (`>= 2 px`); double-clicking a sash equalizes weights (`1/N`).
- **Compact `30 px` folder-style stack headers (`grid-stack.tsx`)**: Renders surface chips with kind glyph (`>_`, `◎`, `{}`, `▣`), title, live-state dot, and ID tooltip (`sfc_* · res_* · term #T · inc #I`). Pointer drags inside the header strip reorder chips (`reorder_stack`); dragging out enters full-stage drop-preview mode or highlights sidebar tab rows for cross-tab moves. Right-cluster controls provide `+` Add Surface (plus quick-attach of detached resources), ephemeral `⤢`/`⤡` Maximize/Restore (`Escape` restores), `⋯` overflow menu (Split Right/Left/Down/Up, Reorder, Move to Tab, Copy Canonical Link, Detach View, Terminate Resource), and `×` Close (`Shift+Click` opens Terminate confirmation).

## Four Surface Renderers & Honest Recovery Overlays (`components/grid/surfaces/`)

- **Terminal (`grid-terminal-surface.tsx`)**: Mounts `<GridTerminal>` over `/ws/grid/terminals` when reconciled `terminal.state === "live"`, routing `focused={focused && activeInStack}`, `priority={activeInStack ? (focused ? "high" : "normal") : "paused"}`, and `ChromeContext.terminalFontSize`. Moving a live terminal across stacks or tabs preserves `(mux_id, terminal_id, last_incarnation)` and shell `$$` PID with zero PTY restart.
- **Webview (`grid-webview-surface.tsx`)**: Wraps `WebFrameIframe` with a compact address bar (`Back`, `Forward`, `Reload`, URL input normalized via `normalizeAddressInput`/`isAllowedUrl` and persisted via `POST /surfaces/{sfcId}/update`, and `Open External` gated by `isSafeExternalUrl`), spawning zero `hexomuxd` daemons on webview-only tabs or workspaces.
- **VS Code (`grid-vscode-surface.tsx`)**: Mounts `CodeSurface` at `/code/?workspace=...` or `/code/?folder=...` (defaulting to `workspace.default_cwd`), passing `hasReclaimableMatch` chord reclaim and `restartCodeServer`.
- **GUI (`grid-gui-surface.tsx`)**: Lazy-loads `GuiSurface` (`/ws/gui/host`) inside `<Suspense>` with a **Keyboard Capture** bar and banner. When capture is active, all non-release keys pass through to the guest desktop while `Shift+Alt+G` / `⇧⌘G` / `⇧Ctrl+G` (`isGuiCaptureReleaseChord`) immediately releases capture back to Grid.
- **Recovery overlays (`grid-surface-state-overlay.tsx`)**: Renders honest, non-destructive diagnostics and explicit actions (never silently auto-restarting processes) for `restorable` (**Restore PTY** / **Terminate**), `exited` (**Respawn Process** / **Close View**), `missing` (**Recreate from Spawn Spec** / **Terminate**), `daemon_unavailable` (noting non-terminal surfaces remain unaffected; **Retry** / **Respawn / Start Daemon**), `loading`, `disconnected`, `blocked`, `unreachable`, `code_server_unavailable`, and `gui_unavailable`.

## Sidebar, Smart Close, Empty States & Mobile Responsive Layout

- **Sidebar & trays (`grid-sidebar.tsx`, `grid-empty-states.tsx`)**:
  - Workspace switcher (`host.workspace_order`) showing tab counts and `live` vs `idle` `mux_running` badges, `+ Workspace` inline creator, rename, and delete (enforcing backend `protected` checks with `force: false`).
  - Ordered tabs (`workspace.tab_order`) with `⋮⋮` pointer drag reorder, inline double-click rename, styled `tag_styles` chips, `+ New Tab` picker (`Terminal`, `Webview`, `VS Code`, `GUI`, `Empty Tab`), and live `data-grid-tab-drop` cross-tab drop targets.
  - **Detached Resources & Unattached Terminals tray**: One-click **Attach** (`POST /resources/{resId}/attach`), **Adopt** (`resId = "adopt"`), and **Terminate** (`terminateDetachedResource`, handling both populated and 0-tab workspaces cleanly via returned surface IDs).
  - **Recently Closed** undo list with one-click **Reopen** (`POST /closed/{closedId}/reopen`).
  - Native empty host (`GridEmptyHost` with optional starter tab creation), empty workspace (`GridEmptyWorkspace` displaying `hexomuxd: stopped (lazy)`), and empty tab (`GridEmptyTab`) views.
- **Smart Close (`grid-close-dialog.tsx`)**: Default `×` / `Alt+W` detaches live Terminals (`mode: "detach"`) into Detached Resources with an `Undo / Attach` toast and closes stateless/non-live surfaces (`mode: "terminate"`) into Recently Closed. Explicit `Shift+×` / `Shift+Alt+W` / menu Terminate opens `GridCloseDialog` showing resource details and a secondary **Detach instead** escape for live terminals.
- **Mobile (`375×812`) & Status Bar (`grid-mobile-stack-bar.tsx`, `grid-status-bar.tsx`)**: On `< 640px` or coarse-pointer viewports, `<Shell>` collapses the sidebar into an `absolute` slide-over drawer below `RootTopBar`, the stage renders only the single active stack full-bleed, and `GridMobileStackBar` docks a `coarse:min-h-[36px]` bottom Stack Switcher Pill Bar in DFS order with zero horizontal page overflow and zero mutation of `WorkspaceDoc.layout`. Desktop renders `GridStatusBar` (`ws.slug · rev`, daemon health, focused `sfc_*/res_*/term/inc`, and `? shortcuts`).

## Keyboard Shortcuts & Command Palette Parity (`lib/grid-chords.ts`, `grid-shortcuts-dialog.tsx`)

- **Browser-safe `e.code` chords (`matchGridChord`)**: `Alt+ArrowLeft/Right` (focus prev/next stack), `Alt+BracketLeft/Right` (cycle prev/next surface), `Alt+ArrowUp/Down` (switch prev/next tab), `Alt+KeyM` & `Escape` (maximize/restore stack), `Alt+KeyW` (Smart Close), `Shift+Alt+KeyW` (Terminate confirm), `Alt+KeyN` (new terminal tab), `Alt+KeyB` (toggle sidebar), `Shift+Alt+KeyG` / `⇧⌘G` / `⇧Ctrl+G` (toggle/release GUI Keyboard Capture), and `?` (open `GridShortcutsDialog`). `isGridNonTerminalTextInput` suppresses `Alt+*` and `?` inside non-terminal text inputs (Webview URL bar, rename fields) while keeping chords active when `<GridTerminal>`'s IME input (`grid-ime-input`) is focused.
- **Command Palette parity (Constitution §V)**: Every Grid workspace, tab, stack, surface, close/detach/terminate, attach/adopt/reopen, respawn, maximize, equalize, GUI capture, link-copy, and shortcut-help action is registered via `useRegisterPaletteActions`, complemented by global `Grid: Open Grid Workspace` and `GET /api/grid/resolve`-backed Paste-to-Jump (`parseGridCanonicalRef`) in `app.tsx`.

## Requirements

### Requirement: Atomic Cross-Tab & Split Moves Without PTY Restart
Moving a live Terminal surface across stacks, splits, or tabs SHALL preserve identical `(mux_id, terminal_id, last_incarnation)` and shell `$$` PID with zero PTY restarts.

#### Scenario: Dragging a Live Terminal Across Tabs
- **GIVEN** a Grid workspace with a live shell running inside Tab A
- **WHEN** the user drags the terminal surface chip onto Tab B in `GridSidebar`
- **THEN** `POST /surfaces/move` commits in one revision, the terminal renders in Tab B with identical `terminal_id`, `incarnation`, and shell `$$` PID, and Tab A collapses any emptied single-child split.

### Requirement: Smart Close Detach vs Confirmed Terminate
Default close on a live Terminal SHALL detach the view keeping the PTY alive in Detached Resources, while explicit Terminate SHALL kill the PTY only after confirmation.

#### Scenario: Detach, Re-Attach, and Explicit Terminate
- **GIVEN** a tab containing a live Terminal surface
- **WHEN** the user clicks `×` (Smart Close), re-attaches from Detached Resources, then Shift+Clicks `×` and confirms Terminate
- **THEN** the detach keeps the shell process and variables intact across re-attach, and confirmed Terminate kills the PTY and records an entry in Recently Closed.

### Requirement: Mobile Single-Stack Projection Preserves Desktop Splits
Mobile viewports (`375×812`) SHALL present a single full-bleed active stack with a bottom Stack Switcher Pill Bar without mutating `WorkspaceDoc.layout`.

#### Scenario: Switching Stacks on Mobile
- **GIVEN** a 2-stack split tab viewed at `375×812`
- **WHEN** the user switches between stacks via `GridMobileStackBar` and later reloads on desktop (`1280×800`)
- **THEN** mobile shows one full-bleed stack with zero horizontal overflow (`scrollWidth <= 375`) and desktop renders both split stacks intact.

## Design Decisions

### Coexistence Routes (`/grid`, `/grid/$workspace`, `/grid/$workspace/$tab`) in Production Builds
**Decision**: Mount Grid UI on lazy-loaded `/grid`, `/grid/$workspace`, and `/grid/$workspace/$tab` routes inside `appLayoutRoute` in both dev and production builds, leaving `/`, `/$server`, `/$server/$window`, `/board/$name`, and `/plan/$id` untouched.
**Why**: Allows real-device, mobile, and WAN qualification against production builds (`xk serve`) while preserving zero-regression coexistence with legacy tmux routes prior to adoption cutover.
**Rejected**: Dev-only `/__grid` route (blocks production qualification) or conditionally replacing `ServerShell` on `/$server/$window` (violates pre-adoption coexistence).
*Introduced by*: 261227-tsy9-grid-mixed-surface-stacks-splits-ui

### Ephemeral Per-Viewer Maximize & Mobile Single-Stack Projection
**Decision**: Keep `maximizedStackId` and mobile's Single Active Stack projection strictly in viewer-local React state (`GridWorkspaceProvider` / `GridWorkspacePage`) without mutating `WorkspaceDoc.tabs[tabId].layout`.
**Why**: Viewing a multi-stack tab on a phone or temporarily maximizing one tile on a single monitor must never collapse or overwrite another desktop viewer's committed split tree.
**Rejected**: Persisting maximized state or collapsing splits in `WorkspaceDoc` (breaks multi-viewer isolation and causes unwanted layout churn on disk).
*Introduced by*: 261227-tsy9-grid-mixed-surface-stacks-splits-ui

### Synchronous Ref Tracking Inside Serialized Mutation Queue
**Decision**: Update `workspaceRef.current` and `hostRef.current` synchronously inside `GridWorkspaceProvider`'s serialized promise-queue handler alongside React `setState`, and return created `Surface` objects from `attachResource`.
**Why**: Back-to-back mutations (such as rapid layout edits or `terminateDetachedResource` attaching then closing) run before React re-renders; reading stale render-time closures or state would send stale `expected_rev` values or miss newly minted surface IDs.
**Rejected**: Relying solely on React render-cycle ref sync or post-mutation `setTimeout` polling.
*Introduced by*: 261227-tsy9-grid-mixed-surface-stacks-splits-ui
