# Intake: Grid Sidebar Full-Bleed Tab Rows, Flush Chrome & Plans/Launcher Parity

**Change**: 261229-ue08-grid-sidebar-chrome-launcher-parity
**Created**: 2026-12-29

## Origin

Initiated from Linear issue **SHL-112** (`GP3 · Grid sidebar full-bleed tab rows, flush chrome & Plans/launcher parity`) under plan **Grid UI Polish (`f47309bbb2b7`)**, targeting base branch `grid`, following upstream human UX approval in **SHL-111 (`GP2`)** whose settled outcome is: **Converge on `main` chrome primitives**.

> Implement the approved Grid sidebar polish from `GP1`/`GP2` in a standalone PR targeting `base_branch: grid`.
>
> **File Ownership (disjoint for parallel builds)**
> - `app/frontend/src/components/grid/grid-sidebar.tsx` (and its unit/e2e tests)
> - Sidebar integration hooks/adapters connecting `PlansSection` and `⌘N`/`⌘T` launchers to Grid workspaces/tabs.
>
> **Scope**
> - **Full-bleed clickable rows:** entire tab row and workspace row (edge-to-edge, full height) activates selection — zero dead zones on outer padding or drag grips.
> - **Compact row height & density:** match `main`'s `WindowRow` vertical rhythm and spacing (no 36–56 px bloated boxes; tags stay inline/compact without doubling row height).
> - **Flush stage chrome:** remove hardcoded `border-r border-border` on `<aside>` to match `main`'s seamless `bg-bg-chrome` stage.
> - **Status & affordance parity:** adopt `StatusDot` + unread indicator, hover-reveal rename/close actions (inline zero-shift rename), clean drag-to-reorder without permanent `⋮⋮` clutter.
> - **Workflow continuity:** mount `PlansSection` in the Grid sidebar and wire `+ Workspace` / `+ Tab` to `main`'s `NewSplitButton` / `⌘N` / `⌘T` launcher flows.

## Why

The initial `/workspace` Grid sidebar (`app/frontend/src/components/grid/grid-sidebar.tsx`) was built as a standalone prototype while the Grid backend and mixed-surface stage were landing. As a result, it visibly and behaviorally diverges from `main`'s polished sidebar chrome (`app/frontend/src/components/sidebar/`):

1. **Click dead zones on rows**: Both the workspace list and tab list sit inside `p-2.5` padded wrappers with bordered cards (`rounded border px-1.5 py-1`), a permanent left `⋮⋮` drag grip (`<span>`), a right `×` button, and a second-line tag block outside the `<button>`. Clicking the row's left edge, outer padding, grip area, or tag area fails to select the workspace or tab.
2. **Bloated vertical density**: Bordered cards with `space-y-1` gaps and wrapped multi-line tags inflate tab rows to 36–56 px, cutting visible tab density roughly in half compared to `main`'s 24 px `WindowRow` rhythm.
3. **Broken stage seam**: Hardcoded `border-r border-border` on `<aside data-testid="grid-sidebar">` draws a stray vertical line inside `<Shell>`'s seamless `bg-bg-chrome` stage, violating HexoKit's two-family chrome model (flat chrome sidebar + floating rounded content cards).
4. **Missing status & affordance parity**: Grid tab rows show no `StatusDot` (CLI icon + working/waiting/failed execution badge) and no R1 rightmost unread dot + bold-title attention cue; rename/close controls render permanent ASCII `✎`/`×` glyphs instead of `sidebar/icons.tsx` stroke SVGs under the One Hover-Reveal Contract; inline rename discards edits on blur and shifts row geometry; and the permanent `⋮⋮` grip clutters every row.
5. **Broken workflow continuity**: Switching onto `/workspace` loses the top-level `PlansSection` (Linear Plan Machine awareness and Clear Queue access) and replaces `main`'s `NewSplitButton` / `⌘N` (`WorkspaceLauncherOverlay` + `hop` repos) / `⌘T` (`TabLauncherOverlay`) creation flows with bespoke inline forms and dropdowns.

Converging `GridSidebar` directly onto `main`'s real shared primitives (`StatusDot`, `lib/tab-unread`, `sidebar/icons.tsx`, `PlansSection`, `NewSplitButton`, `WorkspaceLauncherOverlay`, `TabLauncherOverlay`) — via focused Grid adapters that respect the disjoint file-ownership boundary for parallel Grid UI Polish builds — eliminates drift and guarantees visual, interaction, and keyboard parity without duplicating UI code.

## What Changes

### 1. Flush Stage Chrome (`app/frontend/src/components/grid/grid-sidebar.tsx`)

- Remove `border-r border-border` from `<aside data-testid="grid-sidebar">`:
  ```tsx
  <aside
    data-testid="grid-sidebar"
    aria-label="Grid navigation"
    className="h-full w-full flex flex-col bg-bg-chrome font-mono text-xs select-none overflow-hidden"
  >
  ```
- Adopt `main`'s `Sidebar` vertical section framing:
  - Mount `PlansSection` at the top (gated by `useSidebarSectionVisible("plans")`).
  - Separate Workspaces and Tabs sections with `border-t-[3px] border-border` and `border-b border-border` hairlines using `TypedLabel` uppercase section headers (`pl-2 pr-1.5 py-1 text-xs text-text-secondary`), matching `sidebar/index.tsx`'s `Work` header rhythm.
  - Remove outer horizontal padding (`p-2.5`) from the workspace and tab list containers so every selectable row spans full sidebar width edge-to-edge.
- Preserve the conditional **Detached & Unattached** (`data-testid="grid-detached-tray"`) and **Recently Closed** (`data-testid="grid-closed-tray"`) trays at the bottom of the scrollable body with compact flat-chrome styling and all existing `data-testid` attributes (`grid-attach-btn-${res.id}`, `grid-detached-terminate-btn-${res.id}`, `grid-adopt-btn-${ut.terminal_id}`, `grid-reopen-btn-${entry.id}`).

### 2. Full-Bleed Clickable Rows & Compact Row Height (`grid-sidebar.tsx`)

- **Zero dead zones**: Both workspace rows and tab rows use the exact `WindowRow` DOM structure — a `relative group` row wrapper containing a single full-width `<button type="button" className="w-full ...">` spanning edge-to-edge horizontally (`left: 0` to `right: 0`) and full row height (`top: 0` to `bottom: 0`). Hover-reveal action buttons sit in an `absolute` trailing overlay that is `pointer-events-none` at rest on fine pointers, so clicks anywhere on the left edge, top/bottom padding, center, inline tags, or right edge select the row.
- **Compact vertical rhythm**:
  - Tab rows (`data-testid="grid-sidebar-tab-${tab.id}"`, preserving `data-grid-tab-drop={tab.id}` and `data-drop-hover`):
    - Button geometry: `w-full text-left flex items-center gap-1.5 py-px pl-2 pr-11 coarse:pr-14 text-xs transition-colors min-h-[24px] coarse:min-h-[36px]`.
    - Desktop fine-pointer rendered row height stays within `24–28 px` (strictly `<= 32 px`, never 36–56 px boxed cards); coarse pointers keep the `36 px` touch target floor.
    - No `rounded border` card boxes or `space-y-1` gaps between rows. Active row uses `bg-bg-chrome-raised text-text-primary font-medium`; inactive rows use `text-text-secondary hover:text-text-primary hover:bg-bg-chrome-raised`; stage surface-drop hover uses `bg-accent/20 text-text-primary ring-1 ring-inset ring-accent`; tab drag-reorder drop target uses `boxShadow: "0 -2px 0 0 var(--color-accent)"`.
  - **Compact inline tags**: When `tab.tags?.length`, render up to 2 tags inline INSIDE the full-bleed `<button>` after the truncated title span (`shrink-0 flex items-center gap-1`), plus a `+N` overflow badge if `tab.tags.length > 2`:
    - Each tag: `px-1 py-0 rounded-sm border border-border bg-bg-inset text-[9.5px] leading-[13px] text-text-muted max-w-[64px] truncate` (honoring `workspace.tag_styles?.[tag]?.color` when set).
    - Because tags are single-line inline children of the `<button>`, they never double row height and clicking a tag selects the tab.
  - Surface count badge: render a compact tabular count (`text-[10px] leading-none text-text-muted tabular-nums shrink-0`) when `sfcIds.length > 1` so single-surface tabs stay visually clean.
  - Workspace rows (`data-testid="grid-workspace-item-${ws.slug}"`):
    - Button geometry: `w-full text-left flex items-center justify-between gap-1.5 py-px pl-2 pr-2 text-xs transition-colors min-h-[24px] coarse:min-h-[36px]`.
    - Single-line content: workspace name (`truncate font-medium`), compact inline right-side summary (`{ws.tab_count}t` + a `6px` live/idle status dot `bg-accent-green` / `bg-text-muted/40`) that hides via display-swap (`group-hover:hidden group-has-[:focus-visible]/icons:hidden`) on fine pointers while the hover-reveal action cluster is active, avoiding text overlap or width shift.

### 3. `StatusDot` + Unread Indicator Adapter (`app/frontend/src/lib/grid-sidebar-adapter.ts`)

Create a pure adapter module `app/frontend/src/lib/grid-sidebar-adapter.ts` that maps Grid `Tab` + `WorkspaceDoc` + `ReconciledSurface` records to `main`'s `WindowInfo` shape so `GridSidebar` renders the real `<StatusDot>` and shares `lib/tab-unread`:

```ts
export function gridTabToWindowInfo(
  tab: Tab,
  workspace: WorkspaceDoc,
  reconciledSurfaces?: Record<string, ReconciledSurface>,
  isActive?: boolean,
): WindowInfo
```

- **Surface & pane projection**:
  - Collect surface IDs in `tab.layout` via `collectGridSurfaces(tab.layout)`.
  - For each `terminal` surface, inspect `reconciledSurfaces?.[sfcId]?.terminal`:
    - Map `agent?.state` (`"waiting"` / `"active"` / `"idle"`) and foreground process (`foreground_comm`, `argv`, `state === "live"` / `"exited"` with `exit_code !== 0`) into `PaneInfo` entries (`paneId: sfcId`, `command`, `commandRunning`, `agentProvider`, `agentSessionRef: agent?.agent_session`, `agentResultId: agent?.agent_result`, `isActive`).
    - Roll up `agentState` across the tab's terminal surfaces with `main`'s exact precedence: `"waiting"` > `"active"` > `"idle"`.
    - Set `agentFailed: true` when a terminal surface has `agent?.state === "failed"` or `state === "exited"` with non-zero `exit_code`.
    - Derive `agentProvider` from `agent` sidecar / `foreground_comm` / `argv` so `<StatusDot>` renders the matching Lobe CLI icon (`claude`, `codex`, `pi`, `gemini`, etc.) or `>_` terminal icon.
  - For tabs with zero terminal surfaces (pure `webview` / `vscode` / `gui` / empty tabs), render the tab's primary surface glyph (`surfaceKindMeta(kind).glyph` or `□`) inside an identical `w-[15px] h-[15px]` leading icon slot so every tab title stays column-aligned with terminal tabs.
- **Unread indicator parity (`@/lib/tab-unread`)**:
  - Each tab row subscribes via `useWindowUnread(workspace.slug, tab.id)` and computes `isUnread = resolveUnreadState(workspace.slug, winInfo, isActive)`.
  - Clicking/selecting a tab calls `markWindowRead(workspace.slug, tab.id)`.
  - Unread tab rows render `main`'s **R1** fixed rightmost `12px` unread rail (`data-testid="row-unread-slot"`, `absolute right-1.5 top-1/2 -translate-y-1/2 w-3 min-h-[24px] flex items-center justify-center pointer-events-none group-hover:hidden group-has-[:focus-visible]/icons:hidden`) holding the `6px` green unread dot (`data-testid="row-unread-dot"`, `w-1.5 h-1.5 rounded-full bg-accent-green`), paired with bold title text (`font-bold text-text-primary`) that remains bold on hover.

### 4. Hover-Reveal Actions, Zero-Shift Inline Rename & Clean Drag-to-Reorder

- **Hover-reveal action clusters (One Hover-Reveal Contract)**:
  - Replace all permanent ASCII `✎` and `×` buttons with `sidebar/icons.tsx` stroke SVGs (`NotePencilIcon` for Rename, `CloseIcon` for Close/Delete).
  - Trailing overlay container: `group/icons absolute right-1.5 top-1/2 -translate-y-1/2 flex items-center gap-0.5 z-10 pointer-events-none group-hover:pointer-events-auto has-[:focus-visible]:pointer-events-auto coarse:pointer-events-auto`.
  - Individual buttons: `inline-flex items-center justify-center min-w-[22px] min-h-[22px] coarse:min-w-[32px] coarse:min-h-[32px] rounded text-text-secondary hover:text-text-primary opacity-0 group-hover:opacity-100 focus-visible:opacity-100 coarse:opacity-100 transition-opacity` (Close/Delete uses `hover:text-signal-red`).
  - Tab cluster `data-testid`s: `grid-sidebar-rename-tab-${tab.id}`, `grid-sidebar-close-tab-${tab.id}` (preserving `e.shiftKey` force-confirm close semantics).
  - Workspace cluster `data-testid`s: `grid-sidebar-rename-ws-${ws.slug}`, `grid-sidebar-delete-ws-${ws.slug}` (omitted when workspace is `protected`).
- **Zero-shift inline rename**:
  - Activated via the hover-reveal Rename button OR double-click on the row.
  - Replaces ONLY the title `<span>` inside the existing row layout — leading icon, padding, and `min-h-[24px]` box stay identical so row height delta during edit is `0 px` (verified `<= 2 px` in E2E).
  - `<input>` classes: `flex-1 min-w-0 h-[18px] text-xs leading-none bg-transparent border border-accent-green rounded px-1 outline-none text-text-primary`.
  - Key/blur contract (matching `main`'s `WindowRow` / `useWindowRename`):
    - `Enter`: commits trimmed title if non-empty and changed, exits edit mode.
    - `Escape`: cancels without mutating, exits edit mode.
    - `onBlur`: commits trimmed title if non-empty and changed (unless already cancelled by Escape via a `cancelledRef` guard), exits edit mode.
    - `onClick` / `onMouseDown`: `stopPropagation()` so editing clicks do not re-trigger row selection.
- **Clean drag-to-reorder without `⋮⋮` clutter**:
  - Remove the permanent `<span ...>⋮⋮</span>` element completely.
  - Enable native HTML5 DnD directly on the tab row root (`draggable={!isEditing && workspace.tab_order.length >= 2}`), using custom MIME `application/x-grid-tab-reorder` (so it never collides with `grid-stage.tsx`'s pointer-based surface-chip drop onto `[data-grid-tab-drop]` or legacy tmux `WINDOW_DRAG_MIME`).
  - Implement `main`'s drag invariants (`WindowRow` / `useServerReorder`):
    - `onDragStart`: store dragged `tabId` in ref + state (`opacity-50` on drag source), set `dataTransfer.effectAllowed = "move"` and MIME payload.
    - `onDragOver`: verify originating drag ref + MIME, ALWAYS call `e.preventDefault()` and set `dropEffect = "move"` even on self-target (preventing browser snap-back ghost), track `dragReorderTargetId`.
    - `onDrop`: splice `draggedId` to target index in `workspace.tab_order` and invoke `onReorderTabs(nextOrder)` when order changed; clear drag state.
    - `onDragEnd`: always reset drag source and target state.

### 5. Workflow Continuity: `PlansSection` & `NewSplitButton` / `⌘N` / `⌘T` Launcher Integration

All integration glue lives in dedicated sidebar adapter files within SHL-112's file ownership — zero edits to `grid-workspace-page.tsx`, `app.tsx`, `new-split-button.tsx`, or `plans-section.tsx`:

- **`app/frontend/src/components/grid/grid-sidebar-plans.tsx`**:
  - Thin adapter mounting `main`'s real `<PlansSection>` gated by `useSidebarSectionVisible("plans")`.
  - Connects `onOpenPlan(slug)` → `navigate({ to: "/plan/$id", params: { id: slug } })` and `onOpenPlanQueue(slug)` → `navigate({ to: "/plan/$id", params: { id: slug }, search: { [PLAN_SEARCH_KEY]: PLAN_QUEUE } })` (matching `sidebar/index.tsx` verbatim).
  - Reads `useContext(SessionContext)` and `usePlanQueue()`; when `SessionContext` is absent (bare unit tests rendering `GridWorkspacePage` without `SessionProvider`), renders `null` safely instead of throwing.
- **`app/frontend/src/hooks/use-grid-sidebar-launchers.ts`** & **`app/frontend/src/components/grid/grid-sidebar-launchers.tsx`**:
  - Mounts `main`'s real `<NewSplitButton>`:
    - In the Workspaces section header: `<NewSplitButton mode="host" />` (`+ Workspace`, wired to `create-server`) wrapped in a Grid-scoped `<PaletteActionsProvider>` (with a safe fallback `TopBarSlotProvider` if bare-rendered in unit tests).
    - In the Tabs section header: `<NewSplitButton mode="terminal" align="end" />` (`+ New ▾`, wired to `create-window`, `tab-launcher-open`, `reopen-window`, `create-server`, `create-iframe-window`) wrapped in the same Grid-scoped `<PaletteActionsProvider>` so every Creation Triad row invokes Grid callbacks and displays the user's real keybinding hints (`⌘T`, `hold ⌘T`, `⌘N`).
  - Mounts Grid-bound instances of `main`'s `<WorkspaceLauncherOverlay>` (`⌘N`) and `<TabLauncherOverlay>` (`⌘T`):
    - **Grid `WorkspaceLauncherOverlay`**: lists existing Grid workspaces (`hostData?.workspaces`) + `hop` repos; `onCreateWorkspace(name, path)` calls Grid `onCreateWorkspace(slugifyWorkspaceName(name), name)` (and forwards `default_cwd: path` when `useGridWorkspace` is available); `onJumpWorkspace(slug)` calls `onSelectWorkspace(slug)`; `onOpenNewSheet` toggles the compact custom-workspace quick-create dialog/form so non-`hop` empty workspaces with custom slugs remain 1 click away (and serves as the mobile fallback).
    - **Grid `TabLauncherOverlay`**: opens on `hold ⌘T` or clicking `New tab… (launcher)` in `+ New ▾`; maps launched actions onto Grid `onCreateTab` (`terminal`, `webview`, `vscode`, `gui`, `empty`) and surface creation.
  - **Capture-phase `⌘N` / `⌘T` keyboard wiring**:
    - While `GridSidebar` is mounted on `/workspace/*`, `useGridSidebarLaunchers` listens in capture phase for the user's live `create-server` (`⌘N` / `⇧Ctrl+N`) and `create-window` (`⌘T` / `⇧Ctrl+T`) bindings from `useKeybindings()` (respecting `shouldSuppressChord` and modal-open guards).
    - `create-server` (`⌘N`): drives Grid's `WorkspaceLauncherOverlay` (hold-dial / bloom on desktop, custom workspace form on mobile) and stops propagation so `app.tsx`'s legacy tmux workspace launcher does not double-fire.
    - `create-window` (`⌘T`): short tap creates a new Grid terminal tab via `onCreateTab("terminal")`; hold (`>= TAB_LAUNCHER_HOLD_MS`) blooms Grid's `TabLauncherOverlay`.

### 6. Verification: Unit Tests, Playwright E2E & `just demo` Recording

- **Unit tests**:
  - `app/frontend/src/lib/grid-sidebar-adapter.test.ts` — `gridTabToWindowInfo` state precedence (`waiting` > `failed` > `working` > `unknown` > `idle`), CLI icon derivation, multi-surface rollup, non-terminal tab handling, launcher action builders.
  - `app/frontend/src/components/grid/grid-sidebar.test.tsx` — full-bleed click hit-area on tab & workspace rows, compact row classes, inline tags (+ overflow pill), `StatusDot` + R1 unread dot + clear-on-select, hover-reveal stroke-SVG rename/close buttons, zero-shift inline rename (Enter/blur commit, Escape cancel, double-click trigger), grip-less HTML5 drag-to-reorder, flush `<aside>` without `border-r`, `PlansSection` mount/visibility/navigation, `NewSplitButton` + `⌘N`/`⌘T` launcher triggers, and detached/closed trays.
- **Playwright E2E tests (`app/frontend/tests/e2e/grid-sidebar.spec.ts`)**:
  - Full JSDoc file header + per-test `Proves:` and `Steps:` intent comments (Constitution § Test Intent Comments).
  - Verifies on the isolated throwaway rig:
    1. Full-bleed row click hit-area (clicking left edge at `x = box.x + 2`, center, inline tag, and right padding selects the tab and workspace).
    2. Compact row height bounds (`<= 32 px` on desktop fine pointer, even with tags; flush `<aside>` computed `borderRightWidth === "0px"`).
    3. Inline zero-shift rename (hover-reveal pencil button + double-click, height delta `<= 2 px`, Enter commits, Escape cancels).
    4. Clean drag-to-reorder (no `⋮⋮` text in sidebar; dragging tab row reorders `tab_order` and persists across page reload).
    5. `PlansSection` visibility (renders in Grid sidebar when `plans` section is enabled; hides when toggled off) and `NewSplitButton` / `⌘N` / `⌘T` launcher flows.
- **PR Evidence (`app/frontend/tests/demo/grid-sidebar.demo.ts`)**:
  - Recorded via `just demo grid-sidebar --before grid` across desktop (`1280×800`) and mobile (`375×812`) viewports, attached and embedded in the PR body targeting `grid`.

## Affected Memory

- `hexokit/ui/sidebar`: (modify) Document `GridSidebar` convergence on `main` sidebar chrome primitives (full-bleed compact rows, flush `bg-bg-chrome` aside, `StatusDot` + R1 unread rail via `grid-sidebar-adapter`, hover-reveal stroke-SVG actions, zero-shift inline rename, grip-less HTML5 drag-to-reorder, `PlansSection` mount, and `NewSplitButton` / `⌘N` / `⌘T` launcher integration).
- `hexokit/ui/routes-and-shell`: (modify) Note Grid `/workspace/*` sidebar parity with `PlansSection` and `⌘N`/`⌘T` launcher integration.

## Impact

- **Modified files**:
  - `app/frontend/src/components/grid/grid-sidebar.tsx`
- **New files** (strictly within SHL-112 File Ownership):
  - `app/frontend/src/lib/grid-sidebar-adapter.ts`
  - `app/frontend/src/lib/grid-sidebar-adapter.test.ts`
  - `app/frontend/src/hooks/use-grid-sidebar-launchers.ts`
  - `app/frontend/src/components/grid/grid-sidebar-plans.tsx`
  - `app/frontend/src/components/grid/grid-sidebar-launchers.tsx`
  - `app/frontend/src/components/grid/grid-sidebar.test.tsx`
  - `app/frontend/tests/e2e/grid-sidebar.spec.ts`
  - `app/frontend/tests/demo/grid-sidebar.demo.ts`
- **Untouched files** (disjoint from parallel Grid UI Polish builds):
  - `app/frontend/src/components/grid/grid-workspace-page.tsx`, `app/frontend/src/app.tsx`, `app/frontend/src/components/new-split-button.tsx`, `app/frontend/src/components/sidebar/window-row.tsx`, `app/frontend/src/components/sidebar/plans-section.tsx`, `app/frontend/src/components/top-bar.tsx`.
- **Backend / API**: None — uses existing Grid API endpoints and SSE/plan endpoints unchanged.

## Open Questions

None — all visual, interaction, and architectural choices are settled by SHL-112 and upstream SHL-111 (`Converge on main chrome primitives`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Mount `main`'s real `NewSplitButton` and `PlansSection` via local Grid adapter wrappers (`PaletteActionsProvider` + safe `SessionContext` guard) without modifying `grid-workspace-page.tsx`, `app.tsx`, or `new-split-button.tsx` | SHL-112 explicitly scopes file ownership to `grid-sidebar.tsx` and sidebar integration hooks/adapters for parallel-build disjointness; `NewSplitButton` already filters rows against its enclosing `PaletteActionsProvider`, and guarding on `SessionContext` prevents bare unit tests from throwing | S:90 R:85 A:90 D:85 |
| 2 | Certain | Use native HTML5 DnD (`application/x-grid-tab-reorder`) directly on the full tab row root and remove the permanent `⋮⋮` grip | Matches `main`'s `WindowRow` and `useServerReorder` pattern (including self-target `preventDefault()` to prevent snap-back), eliminates left-edge click dead zones, and does not collide with `grid-stage.tsx`'s pointer-based surface-chip drop onto `[data-grid-tab-drop]` | S:80 R:85 A:85 D:75 |
| 3 | Certain | Render up to 2 `tab.tags` inline inside the single-line row `<button>` with a `+N` overflow badge when more than 2 tags exist | Brief requires tags to stay inline/compact without doubling row height; capping at 2 + `+N` preserves readable tab titles at the 220 px default sidebar width and ensures clicking a tag still selects the tab | S:75 R:90 A:80 D:70 |
| 4 | Certain | Project Grid `Tab` + reconciled terminal surface state onto `WindowInfo` via `gridTabToWindowInfo` and reuse `StatusDot` + `lib/tab-unread` directly | Upstream SHL-111 approved converging on `main` chrome primitives; reusing `StatusDot` and `lib/tab-unread` preserves identical two-tier Execution + Attention semantics without forking status rendering | S:80 R:85 A:85 D:80 |
| 5 | Confident | Keep custom empty-workspace slug/name creation reachable via `WorkspaceLauncherOverlay`'s `onOpenNewSheet` callback and mobile fallback | Wires `+ Workspace` to `main`'s `WorkspaceLauncherOverlay` (`⌘N` + `hop` repos) while keeping custom-named non-`hop` Grid workspace creation 1 click away on both desktop and mobile | S:70 R:85 A:80 D:75 |
| 6 | Certain | Inline zero-shift rename commits on `Enter` and `blur` and cancels on `Escape` | Matches `main`'s `WindowRow` / `useWindowRename` and `WindowHeading` inline rename contract; replaces old `grid-sidebar.tsx` blur-discard behavior | S:75 R:95 A:90 D:80 |
| 7 | Confident | Intercept `create-server` (`⌘N`) and `create-window` (`⌘T`) chords in capture phase inside `useGridSidebarLaunchers` while mounted on `/workspace/*` | `app.tsx`'s layout-level `⌘N` handler creates tmux workspaces; capture-phase handling inside the Grid sidebar integration hook routes `⌘N`/`⌘T` to Grid's `WorkspaceLauncherOverlay`/`TabLauncherOverlay` without modifying `app.tsx` or `grid-workspace-page.tsx` | S:75 R:80 A:75 D:70 |

7 assumptions (5 certain, 2 confident, 0 tentative, 0 unresolved).
