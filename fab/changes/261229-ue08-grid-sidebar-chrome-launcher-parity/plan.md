# Plan: Grid Sidebar Full-Bleed Tab Rows, Flush Chrome & Plans/Launcher Parity

**Change**: 261229-ue08-grid-sidebar-chrome-launcher-parity
**Intake**: `intake.md`

## Requirements

### Grid Sidebar: Flush Chrome & Layout

#### R1: Flush Stage Chrome and Section Framing
The Grid sidebar `<aside data-testid="grid-sidebar">` SHALL render as a flat `bg-bg-chrome` column with zero right border (`border-r` removed) so it sits seamlessly on `<Shell>`'s `bg-bg-chrome` stage ground, using `main`'s `border-t-[3px] border-border` / `border-b border-border` section dividers and `TypedLabel` uppercase section headers, with zero outer horizontal padding around the workspace and tab row lists. Conditional Detached & Unattached (`grid-detached-tray`) and Recently Closed (`grid-closed-tray`) trays SHALL remain functional with their existing `data-testid` attributes.

- **GIVEN** the user opens `/workspace/$workspace/$tab` on desktop
- **WHEN** `GridSidebar` renders inside `<Shell>`
- **THEN** `<aside data-testid="grid-sidebar">` has computed `borderRightWidth === "0px"` and uses `bg-bg-chrome`
- **AND** workspace and tab row lists span the full horizontal width of the sidebar without outer card borders or horizontal list padding.

### Grid Sidebar: Full-Bleed Compact Rows

#### R2: Full-Bleed Clickable Rows and Compact Vertical Density
Every workspace row (`data-testid="grid-workspace-item-${ws.slug}"`) and tab row (`data-testid="grid-sidebar-tab-${tab.id}"`) SHALL render an edge-to-edge full-height `<button>` inside a `relative group` container with zero click dead zones on the left edge, top/bottom padding, inline tags, or right edge (while hover actions are inert at rest). Row vertical geometry SHALL match `main`'s `WindowRow` (`min-h-[24px] coarse:min-h-[36px] py-px text-xs`), keeping desktop rendered height `<= 32 px` even when `tab.tags` are present by rendering at most 2 compact single-line tags inline inside the `<button>` plus a `+N` overflow badge when more than 2 tags exist.

- **GIVEN** a Grid workspace with multiple workspaces and multiple tabs (including a tab carrying 3 tags)
- **WHEN** the user clicks the far-left edge (`x = box.x + 2`), center, inline tag, or right-edge padding of an inactive tab row or workspace row
- **THEN** the clicked tab or workspace immediately becomes active
- **AND** every tab row and workspace row measures `<= 32 px` tall on desktop fine-pointer viewports (with `>= 36 px` touch height on coarse pointers).

### Grid Sidebar: Status & Attention Parity

#### R3: `StatusDot` and R1 Unread Indicator Parity
`GridSidebar` SHALL reuse `main`'s `<StatusDot>` and `@/lib/tab-unread` store via a pure adapter `gridTabToWindowInfo(tab, workspace, reconciledSurfaces, isActive)` in `app/frontend/src/lib/grid-sidebar-adapter.ts`. Terminal surface state SHALL roll up onto `WindowInfo` with `main`'s exact precedence (`waiting` > `failed` > `working` > `unknown` > `idle`) and CLI icon derivation; non-terminal-only tabs SHALL render their primary surface glyph in an identical `15×15 px` leading slot for vertical title alignment. Unread tabs SHALL display `main`'s R1 fixed rightmost `12 px` unread rail (`data-testid="row-unread-slot"` / `data-testid="row-unread-dot"`) plus bold title text (`font-bold text-text-primary`), hiding the rail on row hover/focus to prevent shift, and clearing unread via `markWindowRead(workspace.slug, tab.id)` when selected.

- **GIVEN** an inactive Grid tab whose terminal surface reports `agent.state === "waiting"` and a new `agent_result`
- **WHEN** `GridSidebar` renders the tab list
- **THEN** the row displays `<StatusDot>` with `data-execution="waiting"` and the rightmost green `data-testid="row-unread-dot"` with bold title text
- **WHEN** the user clicks the tab row to select it
- **THEN** `markWindowRead` clears the unread dot and bold title immediately.

### Grid Sidebar: Hover-Reveal Actions & Inline Rename

#### R4: Hover-Reveal Stroke-SVG Actions and Zero-Shift Inline Rename
Tab rows and workspace rows SHALL replace permanent ASCII `✎`/`×` controls with `sidebar/icons.tsx` stroke SVGs (`NotePencilIcon` for Rename, `CloseIcon` for Close/Delete) inside a trailing overlay following `main`'s One Hover-Reveal Contract (`pointer-events-none group-hover:pointer-events-auto has-[:focus-visible]:pointer-events-auto coarse:pointer-events-auto`, per-button `opacity-0 group-hover:opacity-100 focus-visible:opacity-100 coarse:opacity-100`). Triggering rename via the hover-reveal button or double-clicking the row SHALL swap only the title `<span>` for an inline `<input>` with zero vertical layout shift (`<= 2 px` height delta), committing trimmed non-empty changes on `Enter` and `blur`, canceling without mutation on `Escape`, and disabling row drag while editing. Close button clicks SHALL preserve `e.shiftKey` force-confirm semantics; protected workspaces SHALL omit the delete button.

- **GIVEN** a Grid tab row at rest on a desktop fine-pointer viewport
- **WHEN** the user hovers the row and clicks `grid-sidebar-rename-tab-${tab.id}` (or double-clicks the row)
- **THEN** an inline rename `<input>` replaces only the title span with `<= 2 px` change in row bounding-box height
- **WHEN** the user types a new title and presses `Enter` (or blurs the input)
- **THEN** `onRenameTab(tab.id, trimmedTitle)` is called and edit mode closes
- **WHEN** the user presses `Escape` during rename
- **THEN** edit mode closes without calling `onRenameTab`.

### Grid Sidebar: Grip-Less Drag-to-Reorder

#### R5: Clean HTML5 Drag-to-Reorder Without `⋮⋮` Clutter
`GridSidebar` SHALL remove the permanent `⋮⋮` grip element and make each non-editing tab row root directly draggable via native HTML5 DnD (`application/x-grid-tab-reorder`) whenever `workspace.tab_order.length >= 2`. `onDragOver` SHALL call `e.preventDefault()` and set `dropEffect = "move"` for originating drags even over the dragged row itself (preventing snap-back ghosts), display `opacity-50` on the drag source and `boxShadow: "0 -2px 0 0 var(--color-accent)"` on the drop target, and commit `onReorderTabs(nextOrder)` on `onDrop` without interfering with `grid-stage.tsx`'s pointer-based surface-chip drops onto `[data-grid-tab-drop]`.

- **GIVEN** a Grid workspace with tabs `[A, B, C]`
- **WHEN** the sidebar renders
- **THEN** no `⋮⋮` grip element exists in the DOM
- **WHEN** the user drags tab row `A` onto tab row `C` and drops
- **THEN** `onReorderTabs` is called with `[B, C, A]` and the reordered tab order persists across reload.

### Grid Sidebar: Workflow Continuity (`PlansSection` & Launchers)

#### R6: `PlansSection` Mount and `NewSplitButton` / `⌘N` / `⌘T` Launcher Integration
`GridSidebar` SHALL mount `main`'s real `<PlansSection>` via `app/frontend/src/components/grid/grid-sidebar-plans.tsx` (gated by `useSidebarSectionVisible("plans")`, navigating to `/plan/$id` and `/plan/$id?plan=queue`, and gracefully rendering `null` when `SessionContext` is absent in bare unit tests). `GridSidebar` SHALL wire `+ Workspace` and `+ New ▾` (`+ Tab`) to `main`'s real `<NewSplitButton>`, `<WorkspaceLauncherOverlay>` (`⌘N`), and `<TabLauncherOverlay>` (`⌘T`) via `app/frontend/src/hooks/use-grid-sidebar-launchers.ts` and `app/frontend/src/components/grid/grid-sidebar-launchers.tsx` using a Grid-scoped `<PaletteActionsProvider>` (with safe `TopBarSlotProvider` fallback in bare unit tests) and capture-phase `create-server` (`⌘N`) / `create-window` (`⌘T`) chord handling, while keeping custom empty-workspace slug/name creation reachable via `WorkspaceLauncherOverlay`'s `onOpenNewSheet` / mobile fallback and without modifying files outside SHL-112's file ownership.

- **GIVEN** the user is on `/workspace/$workspace/$tab` with `hexokit-sidebar-section-plans` enabled
- **WHEN** `GridSidebar` renders
- **THEN** `PlansSection` renders at the top of the sidebar with bound/unbound plans and Clear Queue links
- **WHEN** the user clicks `+ Workspace` (or presses `⌘N` / `⇧Ctrl+N`)
- **THEN** Grid's `WorkspaceLauncherOverlay` opens and selecting/creating a workspace invokes Grid's `onCreateWorkspace` / `onSelectWorkspace` rather than creating a tmux server
- **WHEN** the user clicks `+ New ▾` (or taps/holds `⌘T` / `⇧Ctrl+T`)
- **THEN** `NewSplitButton`'s Creation Triad menu / Grid's `TabLauncherOverlay` invokes Grid tab creation, reopen-closed, or workspace creation callbacks.

### Verification & Evidence

#### R7: Unit, Playwright E2E, and Demo Verification
The change SHALL ship unit tests (`grid-sidebar-adapter.test.ts`, `grid-sidebar.test.tsx`), a Playwright E2E spec (`app/frontend/tests/e2e/grid-sidebar.spec.ts` carrying Constitution § Test Intent Comments JSDoc headers and per-test `Proves:`/`Steps:` blocks), and a `just demo` recording spec (`app/frontend/tests/demo/grid-sidebar.demo.ts`) covering desktop (`1280×800`) and mobile (`375×812`) viewports. Existing `grid-workspace-page.test.tsx` and `grid-workspace.spec.ts` suites MUST continue passing without regression.

- **GIVEN** the completed implementation on the isolated throwaway rig
- **WHEN** `just test-frontend` and `just test-e2e "grid-sidebar"` and `just test-e2e "grid-workspace"` execute
- **THEN** all new and existing unit and E2E tests pass within the fast-feedback budget.

### Non-Goals

- Modifying `grid-workspace-page.tsx`, `app.tsx`, `new-split-button.tsx`, `plans-section.tsx`, `window-row.tsx`, or `top-bar.tsx` — excluded to preserve disjoint file ownership across parallel Grid UI Polish builds (`GP3`–`GP6`).
- Adding backend HTTP/SQLite schema changes — Grid sidebar polish consumes existing reconciled host/workspace/plan payloads only.

### Design Decisions

#### Scoped `PaletteActionsProvider` Adapter for `NewSplitButton`
**Decision**: Wrap `main`'s `<NewSplitButton>` inside a local `<PaletteActionsProvider globalActions={gridLauncherActions}>` inside `grid-sidebar-launchers.tsx`, paired with capture-phase `create-server`/`create-window` chord interception in `use-grid-sidebar-launchers.ts`.
**Why**: `NewSplitButton` already resolves and filters its Creation Triad rows against its enclosing `PaletteActionsProvider`, while `GridWorkspacePage` owns the route-level `useRegisterPaletteActions` slot (last-writer-wins) and `app.tsx` owns the layout-level tmux `⌘N` handler. A scoped adapter mounts the real `NewSplitButton`, `WorkspaceLauncherOverlay`, and `TabLauncherOverlay` with zero edits outside SHL-112's file ownership.
**Rejected**: Forking `NewSplitButton` into a Grid-specific button component (duplicates Creation Triad UI and chord badge logic) or editing `app.tsx` / `grid-workspace-page.tsx` (violates parallel-build file ownership).
*Introduced by*: 261229-ue08-grid-sidebar-chrome-launcher-parity

#### Pure `WindowInfo` Projection Adapter for `StatusDot` and `lib/tab-unread`
**Decision**: Project Grid `Tab` + `ReconciledSurface` records onto `WindowInfo` in `app/frontend/src/lib/grid-sidebar-adapter.ts` and render `main`'s `<StatusDot>` and `@/lib/tab-unread` directly.
**Why**: Converges directly on `main`'s two-tier status contract (CLI icon + Execution badge + R1 aligned green unread dot + bold title) so appearance preferences (`hex`/`matrix4`/`matrix3`) and unread clearing behave identically on tmux and Grid workspaces.
**Rejected**: Building a bespoke Grid status dot component (drifts from Settings → Appearance badge styles and `StatusDot` accessibility labels).
*Introduced by*: 261229-ue08-grid-sidebar-chrome-launcher-parity

## Tasks

### Phase 1: Pure Adapter & Launcher Integration

- [x] T001 Create pure Grid-to-`WindowInfo` status/unread adapter (`gridTabToWindowInfo`, `primaryNonTerminalKind`, `isGridTabTerminalBacked`) and Grid launcher action helpers in `app/frontend/src/lib/grid-sidebar-adapter.ts` <!-- R3 -->
- [x] T002 [P] Create `GridSidebarPlans` wrapper in `app/frontend/src/components/grid/grid-sidebar-plans.tsx` mounting `main`'s `PlansSection` gated by `useSidebarSectionVisible("plans")`, wired to `/plan/$id` and Clear Queue navigation, with a safe `SessionContext` guard for bare unit tests <!-- R6 -->
- [x] T003 [P] Create `useGridSidebarLaunchers` in `app/frontend/src/hooks/use-grid-sidebar-launchers.ts` and `GridSidebarLaunchers` (`GridWorkspaceNewButton`, `GridTabNewButton`, `GridSidebarLauncherOverlays`) in `app/frontend/src/components/grid/grid-sidebar-launchers.tsx` mounting `NewSplitButton`, `WorkspaceLauncherOverlay`, and `TabLauncherOverlay` with a Grid-scoped `PaletteActionsProvider`, safe `TopBarSlotProvider` fallback, custom empty-workspace form fallback, and capture-phase `⌘N`/`⌘T` chord handling <!-- R6 -->

### Phase 2: Core `GridSidebar` Implementation

- [x] T004 Refactor `app/frontend/src/components/grid/grid-sidebar.tsx` outer chrome and workspace rows: remove `border-r border-border` on `<aside>`, adopt `TypedLabel` + `border-t-[3px]`/`border-b` section headers, remove outer list horizontal padding, convert workspace rows to full-bleed edge-to-edge compact buttons (`min-h-[24px] coarse:min-h-[36px]`), and keep Detached & Unattached and Recently Closed trays intact with all existing `data-testid`s <!-- R1 -->
- [x] T005 Convert tab rows in `app/frontend/src/components/grid/grid-sidebar.tsx` to full-bleed compact buttons (`min-h-[24px] coarse:min-h-[36px]`, desktop `<= 32 px`) with single-line inline compact tags (max 2 + `+N` overflow badge inside `<button>`), `<StatusDot>` via `gridTabToWindowInfo` (column-aligned surface glyph slot for non-terminal tabs), and R1 rightmost unread rail (`row-unread-slot`/`row-unread-dot` + bold title + `markWindowRead` on select) <!-- R2 -->
- [x] T006 Implement hover-reveal stroke-SVG rename/close action clusters (`NotePencilIcon`, `CloseIcon` from `sidebar/icons.tsx` under One Hover-Reveal Contract) and zero-shift inline rename (`Enter`/blur commit, `Escape` cancel, double-click trigger, drag disabled while editing) on tab and workspace rows in `app/frontend/src/components/grid/grid-sidebar.tsx` <!-- R4 -->
- [x] T007 Remove the permanent `⋮⋮` drag grip and implement native HTML5 drag-to-reorder (`application/x-grid-tab-reorder`) directly on the tab row root in `app/frontend/src/components/grid/grid-sidebar.tsx` (with self-target `preventDefault()`, `opacity-50` source, top accent bar target, and preserved `[data-grid-tab-drop]` surface drop behavior) <!-- R5 -->
- [x] T008 Mount `GridSidebarPlans`, `GridWorkspaceNewButton`, `GridTabNewButton`, and `GridSidebarLauncherOverlays` in `app/frontend/src/components/grid/grid-sidebar.tsx` to complete `PlansSection` and `+ Workspace` / `+ New ▾` / `⌘N` / `⌘T` launcher parity <!-- R6 -->

### Phase 3: Verification & Demo

- [x] T009 [P] Add unit tests in `app/frontend/src/lib/grid-sidebar-adapter.test.ts` and `app/frontend/src/components/grid/grid-sidebar.test.tsx`, and verify `just test-frontend` and TypeScript compilation pass with zero regressions in `grid-workspace-page.test.tsx` <!-- R7 -->
- [x] T010 Stabilize `onMoveSurface`/`onHoverSidebarTabDrop` refs in `app/frontend/src/components/grid/grid-stage.tsx` drag `useEffect` so drops onto compact 24 px sidebar tab rows do not reset `latestHoverTabId`, add Playwright E2E spec `app/frontend/tests/e2e/grid-sidebar.spec.ts` (with mandatory JSDoc file header + `Proves:`/`Steps:` intent comments) and demo spec `app/frontend/tests/demo/grid-sidebar.demo.ts`, and verify `just test-e2e "grid-sidebar"` and `just test-e2e "grid-workspace"` pass on the isolated rig <!-- R7 -->

## Execution Order

- T001, T002, T003 can execute in parallel in Phase 1.
- T004 → T005 → T006 → T007 → T008 edit `app/frontend/src/components/grid/grid-sidebar.tsx` sequentially (T005 depends on T001; T008 depends on T002 and T003).
- T009 depends on T001–T008; T010 depends on T001–T008.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `<aside data-testid="grid-sidebar">` renders flush `bg-bg-chrome` with zero right border (`borderRightWidth === "0px"`), `TypedLabel` section dividers, zero outer horizontal padding on row lists, and working Detached/Closed trays with preserved `data-testid`s
- [x] A-002 R2: Workspace and tab rows render full-bleed edge-to-edge `<button>` hit-areas with zero dead zones (left edge, center, inline tag, and right padding all trigger selection) and compact desktop height (`<= 32 px` even with 3+ tags rendered inline as max 2 + `+N`)
- [x] A-003 R3: `gridTabToWindowInfo` projects Grid terminal/agent states with exact precedence (`waiting` > `failed` > `working` > `unknown` > `idle`), tab rows render `main`'s `<StatusDot>` (or aligned `15×15 px` non-terminal glyph slot) and R1 rightmost unread rail (`row-unread-slot`/`row-unread-dot` + bold title) that clears via `markWindowRead` on select
- [x] A-004 R4: Workspace and tab rows use hover-reveal stroke-SVG actions (`NotePencilIcon`, `CloseIcon` from `sidebar/icons.tsx`) inert at rest on fine pointers, and inline zero-shift rename (`<= 2 px` height delta) via button or double-click committing on `Enter`/`blur` and canceling on `Escape`
- [x] A-005 R5: Permanent `⋮⋮` grip is absent from DOM and tab rows reorder cleanly via native HTML5 DnD (`application/x-grid-tab-reorder`) with self-target `preventDefault()` while preserving `[data-grid-tab-drop]` surface drop highlighting
- [x] A-006 R6: `PlansSection` mounts at the top of `GridSidebar` (visibility-gated by `useSidebarSectionVisible("plans")`, wired to `/plan/$id` and Clear Queue), and `+ Workspace` / `+ New ▾` / `⌘N` / `⌘T` invoke `main`'s `NewSplitButton`, `WorkspaceLauncherOverlay`, and `TabLauncherOverlay` mapped onto Grid workspaces/tabs

### Behavioral Correctness

- [x] A-007 R4: Blurring an inline rename input with a modified non-empty title commits the rename (unlike the prior blur-discard behavior), while pressing `Escape` cancels without firing `onRenameTab` / `onRenameWorkspace`
- [x] A-008 R6: Triggering `⌘N` (`create-server`) or `⌘T` (`create-window`) while on `/workspace/*` invokes Grid's workspace/tab launcher flow without creating a legacy tmux server or double-firing

### Removal Verification

- [x] A-009 R1: Hardcoded `border-r border-border` on `<aside data-testid="grid-sidebar">` is removed
- [x] A-010 R5: Permanent `⋮⋮` drag grip `<span>` and `handleTabGripPointerDown` pointer-grip handler are removed from `grid-sidebar.tsx`
- [x] A-011 R4: Permanent ASCII `✎` and `×` action glyphs on workspace and tab rows are removed in favor of `sidebar/icons.tsx` stroke SVGs

### Scenario Coverage

- [x] A-012 R7: Unit tests in `grid-sidebar-adapter.test.ts` and `grid-sidebar.test.tsx` cover status precedence, unread clearing, full-bleed click targets, inline tags overflow, hover-reveal actions, inline rename commit/cancel, HTML5 drag reorder, `PlansSection`, and `NewSplitButton`/`⌘N`/`⌘T` integration, and `just test-frontend` passes (including `grid-workspace-page.test.tsx`)
- [x] A-013 R7: Playwright E2E spec `app/frontend/tests/e2e/grid-sidebar.spec.ts` carries Constitution-compliant JSDoc intent comments and passes on the isolated rig alongside `grid-workspace.spec.ts`, proving full-row hit-area, compact row height bounds, flush chrome, inline zero-shift rename, drag reorder persistence, `PlansSection` visibility, and launcher flows
- [x] A-014 R7: Demo spec `app/frontend/tests/demo/grid-sidebar.demo.ts` exists and runs cleanly via `just demo grid-sidebar` covering desktop (`1280×800`) and mobile (`375×812`)

### Edge Cases & Error Handling

- [x] A-015 R6: Rendering `GridSidebar` without `SessionProvider` or `TopBarSlotProvider` (as in bare unit tests such as `grid-workspace-page.test.tsx`) degrades gracefully without throwing
- [x] A-016 R2: Empty, protected, single-tab, and multi-tag (>2 tags) workspaces/tabs render cleanly without layout overflow, protected workspaces hide the delete action, and dragging is disabled while inline rename is active

### Code Quality

- [x] A-017 Pattern consistency: New code follows existing HexoKit frontend conventions (Tailwind tokens, `sidebar/icons.tsx` stroke SVGs, `TypedLabel`, `useLocalStorageBoolean` / `useSidebarSectionVisible`, type narrowing over `as` casts)
- [x] A-018 No unnecessary duplication: Reuses `StatusDot`, `lib/tab-unread`, `PlansSection`, `NewSplitButton`, `WorkspaceLauncherOverlay`, `TabLauncherOverlay`, and `sidebar/icons.tsx` directly instead of duplicating UI primitives
- [x] A-019 Disjoint file ownership: Diff strictly respects SHL-112 File Ownership (`grid-sidebar.tsx`, new sidebar adapter/hook/test/demo files, plus the minimal callback-ref bugfix in `grid-stage.tsx` required so surface drops onto compact 24 px sidebar tab rows do not reset `latestHoverTabId`; no edits to `grid-workspace-page.tsx`, `app.tsx`, `new-split-button.tsx`, `plans-section.tsx`, `window-row.tsx`, or `top-bar.tsx`)
- [x] A-020 Comment hygiene: Comments state invariants and cross-file contracts only — no line narration or change-ID provenance comments

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Deferred Findings

- should-fix — `app/frontend/src/components/grid/grid-sidebar-launchers.tsx:180-189` — `WorkspaceLauncherOverlay` receives `hasActiveWorkspace={Boolean(workspace)}` alongside a no-op `onNewGroup={() => {}}`, leaving the Containers rail's "New Group" row enabled but inert; passing `hasActiveWorkspace={false}` disables it cleanly on Grid routes.
- should-fix — `app/frontend/src/components/grid/grid-sidebar-launchers.tsx:128` — `<NewSplitButton mode="terminal" align="end" />` renders `NewSplitMenu` (`min-w-[240px] right-0`) inside `<aside className="... overflow-hidden">` and Shell's `overflow-hidden` sidebar column, clipping the menu's left edge by ~6 px at the default 240 px sidebar width and more when narrowed.
- should-fix — `app/frontend/src/components/grid/grid-sidebar.tsx:139,376` — `group-has-[:focus-visible]:hidden` hides workspace count/status and tab `row-unread-slot` whenever the main row `<button>` has keyboard focus (before focus enters the hover action cluster), whereas `window-row.tsx` scopes the hide to `group-has-[:focus-visible]/icons:hidden`; `GridWorkspaceRow` also reserves `coarse:pr-16` (64 px) against ~72 px of coarse action buttons.
- scope — `app/frontend/src/hooks/use-grid-sidebar-launchers.ts:82-179` — Mounting `useGridSidebarLaunchers` inside `GridSidebar` (per SHL-112 disjoint file ownership) means collapsing the desktop sidebar (`⌘B`) unmounts the capture-phase `⌘N`/`⌘T` listener so `⌘N` falls through to `AppLayout`'s tmux launcher, and `WorkspaceLauncherOverlay`'s selected `path` is not forwarded as `default_cwd`; lift the hook into `grid-workspace-page.tsx` once parallel builds merge.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Wrap `NewSplitButton` in a Grid-scoped `PaletteActionsProvider` (with safe `TopBarSlotProvider` fallback) and guard `PlansSection` on `SessionContext` | Preserves disjoint file ownership for parallel Grid UI Polish builds while mounting `main`'s real components and keeping bare unit tests crash-free | S:90 R:85 A:90 D:85 |
| 2 | Certain | Use native HTML5 DnD (`application/x-grid-tab-reorder`) directly on tab rows with self-target `preventDefault()` | Mirrors `WindowRow` and `useServerReorder`, removes `⋮⋮` click dead zones, and stays completely orthogonal to `grid-stage.tsx`'s pointer surface-chip drops onto `[data-grid-tab-drop]` | S:80 R:85 A:85 D:75 |
| 3 | Certain | Cap inline tags at 2 visible chips + `+N` overflow badge inside the tab `<button>` | Keeps tab rows strictly single-line (`<= 32 px`) and titles readable at 220 px sidebar width while making tag clicks select the tab | S:75 R:90 A:80 D:70 |
| 4 | Confident | Surface custom empty-workspace slug/name creation via `WorkspaceLauncherOverlay`'s `onOpenNewSheet` callback and mobile fallback | Integrates `⌘N` + `hop` repos on desktop without losing 1-click custom slug creation or mobile usability | S:70 R:85 A:80 D:75 |
| 5 | Confident | Intercept `create-server` (`⌘N`) and `create-window` (`⌘T`) in capture phase inside `useGridSidebarLaunchers` | Prevents `app.tsx`'s global tmux workspace launcher from double-firing on `/workspace/*` without modifying `app.tsx` | S:75 R:80 A:75 D:70 |

5 assumptions (3 certain, 2 confident, 0 tentative).
