# Plan: Grid Top Bar /workspace Mode, Solo-Surface Header Promotion & StatusBar Parity

**Change**: 261229-n0v4-grid-topbar-solo-statusbar-parity
**Intake**: `intake.md`

## Requirements

### Non-Goals

- Modifying unowned files outside the disjoint parallel-build file ownership boundary (`app.tsx`, `top-bar-slot-context.tsx`, `grid-stage.tsx`, `grid-sidebar.tsx`, `status-bar.tsx`, `new-split.ts`, `plan-context.tsx`) — parallel Grid UI Polish PRs own sibling surfaces.
- Backend Go API, SQLite schema, or HMXP relay changes — this change is strictly frontend chrome convergence on `main` primitives.
- Replacing `GridSidebar` internals or adding `SectionRail` inside `grid-sidebar.tsx` — owned by sibling Grid UI Polish work; `GridStatusBar` owns collapsed-state `[⚙ Settings]` + expand `›` reachability in the interim.

### Design Decisions

#### Disjoint TopBar ↔ GridWorkspacePage CustomEvent Seam
**Decision**: Use `document` CustomEvents (`grid-tab:rename` for committing inline tab renames from `TopBar` → `GridWorkspacePage`, alongside the existing `window-heading:rename` event to enter edit mode) and reuse existing `TopBarSlot` fields (`terminalToolbar.paneActions`, `windowName`, `sessionName`, `server`, `onNavigate`) rather than extending `TopBarSlot` or `RootTopBar`.
**Why**: Keeps all production edits strictly inside the five SHL-113-owned files (`use-top-bar-mode.ts`, `top-bar.tsx`, `grid-workspace-page.tsx`, `grid-stack.tsx`, `grid-status-bar.tsx`) and matches HexoKit's established CustomEvent seams (`window-heading:rename`, `palette:open`, `rk:quake-terminal`).
**Rejected**: Adding `onRenameTab` / `gridTabs` props to `TopBarSlot` and forwarding them in `RootTopBar` (`app.tsx`), which would violate disjoint file ownership and risk merge conflicts with parallel GP PRs.
*Introduced by*: 261229-n0v4-grid-topbar-solo-statusbar-parity

#### Solo-Surface Direct Render in GridWorkspacePage
**Decision**: When a desktop tab has a single solo surface (`activeTab.layout?.type === "stack" && activeTab.layout.surface_ids.length === 1`), render `<GridStack solo />` inside a `data-testid="grid-stage"` wrapper directly from `GridWorkspacePage` while delegating all split and multi-surface layouts to `<GridStage />`.
**Why**: Avoids editing unowned `grid-stage.tsx`, keeps `data-testid="grid-stage"` intact for E2E queries, eliminates the redundant 30 px folder header on solo surfaces, and preserves all drag-to-split and sash-resize machinery for splits and multi-surface stacks.
**Rejected**: Threading `isSolo` through `grid-stage.tsx`, which touches an unowned file.
*Introduced by*: 261229-n0v4-grid-topbar-solo-statusbar-parity

#### Self-Contained Expandable GridStatusBar Wrapper
**Decision**: Implement `GridStatusBar` over `useStatusBarExpanded()` (`hexokit-status-bar-expanded`): when expanded, compose `main`'s `<StatusBar>` alongside the `⌘J` `QuakeLauncher` and an on-demand Grid Diagnostics popover; when collapsed, render a compact bottom rail with `[⚙ Settings]`, `[›]` Expand status bar, `⌘J` `QuakeLauncher`, and the diagnostics trigger.
**Why**: Converges directly on `main`'s `StatusBar`, `ClockChip`, `SectionRail`, and measured fold primitives without duplicating fold logic or editing `status-bar.tsx`/`grid-sidebar.tsx`, while keeping `[⚙ Settings]`, expand/collapse, `⌘J`, and diagnostics reachable in both postures.
**Rejected**: Keeping a bespoke Grid-only status bar or hiding `statusBarChildren` completely when collapsed (which would strand `[⚙ Settings]` and expand `›` while `GridSidebar` lacks `SectionRail`).
*Introduced by*: 261229-n0v4-grid-topbar-solo-statusbar-parity

### Top Bar: `/workspace` Mode & Inline Rename

#### R1: Route Mode Derivation for `/workspace` Routes
`useTopBarMode()` in `app/frontend/src/hooks/use-top-bar-mode.ts` SHALL recognize `/workspace`, `/workspace/$workspace`, and `/workspace/$workspace/$tab` routes, returning `mode: "workspace"`, `workspaceParam`, `tabParam`, and populating `serverParam` with `workspaceParam` when no tmux `server` param is present. When `notFound` is true (or reserved `"board"`), `effectiveNotFound` SHALL continue to win and return `mode: "host"` with all params `undefined`.

- **GIVEN** the router matches `/workspace/alpha/tab_1` with `notFound === false`
- **WHEN** `useTopBarMode()` runs
- **THEN** it returns `{ mode: "workspace", serverParam: "alpha", planId: undefined, workspaceParam: "alpha", tabParam: "tab_1" }`
- **AND** `PlanProvider` and `RootTopBar` resolve workspace `"alpha"` synchronously from `serverParam`

- **GIVEN** the router matches bare `/workspace` with `notFound === false`
- **WHEN** `useTopBarMode()` runs
- **THEN** it returns `mode: "workspace"` with `workspaceParam: undefined`, `tabParam: undefined`, `serverParam: undefined`

- **GIVEN** `notFound === true` over retained fuzzy `/workspace/alpha/tab_1` params
- **WHEN** `useTopBarMode()` runs
- **THEN** it returns `{ mode: "host", serverParam: undefined, planId: undefined, workspaceParam: undefined, tabParam: undefined }`

#### R2: Two-Row Desktop Chrome, `+ Tab`, `PlanPill`, and `⋮` Menu on `/workspace`
`TopBar` in `app/frontend/src/components/top-bar.tsx` SHALL support `TopBarMode` including `"workspace"`, rendering full two-row desktop chrome (`32px + 36px`), `+ Tab` (or `+ Workspace` on bare `/workspace` without a workspace), `PlanPill` when a Linear plan is bound to the workspace, and a properly grouped `⋮` overflow menu (`Operator` / `What's new` / `Settings` / `Help` / `Shortcuts` / `Theme…` / `Restart HexoKit…` / version / `App zoom` / `Refresh`, with no tmux-only `split` / `close-pane` / `copy-link` entries).

- **GIVEN** desktop viewport (`1280×800`) on `/workspace/$workspace/$tab`
- **WHEN** `RootTopBar` renders in `mode="workspace"`
- **THEN** Row 1 (`32 px`) and Row 2 (`36 px`) render as seamless two-row chrome (`68 px` total)
- **AND** Row 1 right `toolSlot` renders the accent-green `+ Tab` button (creating a new terminal tab via `grid:new-tab-terminal`), `PlanPill` when a bound plan exists, `RefreshButton`, and vertical `⋮` overflow menu (`More controls`)

- **GIVEN** bare `/workspace` with no active workspace
- **WHEN** `RootTopBar` renders in `mode="workspace"`
- **THEN** the primary creation button renders `+ Workspace` (invoking `grid:new-workspace`) and Row 2 renders a workspace display heading instead of `Host`

#### R3: Tab-Name-First Zero-Shift Inline Rename
On `/workspace/$workspace/$tab`, `TopBar` SHALL render a tab-name-first heading in Row 2 (desktop) and in the single-row top bar (mobile, with `coarse:min-h-[30px]` touch target) with a pinned leading icon outside the button↔input swap so clicking the title (or firing `window-heading:rename` from Command Palette) opens an inline `<input aria-label="Tab name">` with zero horizontal shift. Pressing `Enter` or blurring commits non-empty changed titles by dispatching `grid-tab:rename` (`{ detail: { title } }`) which `GridWorkspacePage` handles via `updateTab(activeTab.id, { title })`; pressing `Escape` cancels without committing; switching tabs mid-edit cancels the stale edit.

- **GIVEN** desktop `/workspace/alpha/tab_1` with active tab `"Build"`
- **WHEN** the user clicks the tab title button (`aria-label="Rename tab Build"`)
- **THEN** an inline `<input aria-label="Tab name">` replaces only the title text at the same `x` coordinate (leading icon unshifted)
- **AND** typing `"Deploy"` and pressing `Enter` dispatches `grid-tab:rename` and persists `"Deploy"` via `updateTab`

- **GIVEN** an active inline tab rename in progress
- **WHEN** the user presses `Escape` (followed by input blur)
- **THEN** the edit cancels without calling `updateTab` and restores the original title

### Grid Stack: Promote-on-Solo, Shared Icons & Single-Border Framing

#### R4: Promote-on-Solo / Delegate-on-Split Stack Header
`GridStack` (`app/frontend/src/components/grid/grid-stack.tsx`) SHALL accept `solo?: boolean`. When `solo === true`, `GridStack` MUST omit the 30 px folder-tab header completely (`0 px` stack header height) and `GridWorkspacePage` (`app/frontend/src/components/grid/grid-workspace-page.tsx`) SHALL promote the solo surface's controls (surface kind/title badge when distinct from tab title, Add Surface `+` menu, Copy Canonical Link, More surface actions menu with Split/Move-to-Tab/Detach/Terminate, and Close View with Shift+Click terminate) into Row 2 via `terminalToolbar.paneActions`. When the tab has a split (`layout.type === "split"`) or a multi-surface stack (`surface_ids.length >= 2`), `GridStack` SHALL keep the compact 30 px folder strip for every stack and Row 2 SHALL NOT duplicate per-stack actions.

- **GIVEN** a tab on `/workspace/$workspace/$tab` with a single stack containing one surface (`layout.type === "stack"` and `surface_ids.length === 1`)
- **WHEN** rendered on desktop or mobile
- **THEN** `GridStack` renders with zero folder header (`0 px` stack header height)
- **AND** on desktop, Row 2 displays the promoted solo-surface action controls (Add Surface, Copy Link, More Actions, Close View)

- **GIVEN** the user adds a second surface to the stack or splits the tab into two stacks
- **WHEN** the layout updates to `surface_ids.length >= 2` or `layout.type === "split"`
- **THEN** each `GridStack` renders its 30 px compact folder header with surface chips and stack actions
- **AND** Row 2 drops the promoted solo-surface `paneActions`

#### R5: Shared SVG Icons & Control Tokens
`GridStack` and the promoted solo-surface Row 2 controls SHALL replace all raw Unicode action glyphs (`+`, `⤢`, `⤡`, `⋯`, `×`) with `main`'s SVG glyphs (`ZoomGlyph`, `MoreGlyph`, `TileCloseGlyph`, `LinkGlyph`, `SplitHorizontalGlyph`, `SplitVerticalGlyph`, `SendHomeGlyph` from `@/components/top-bar-icons`, plus a 14 px SVG plus glyph with `data-icon="add-surface"`) wrapped in `Control` (`variant="icon"`) with `Tip` tooltips and `POPOVER_SHELL` / `POPOVER_SECTION_LABEL` menu tokens.

- **GIVEN** a rendered multi-surface or split `GridStack` header (or promoted Row 2 solo controls)
- **WHEN** inspecting the action buttons
- **THEN** every action button renders an SVG `<svg data-icon="…">` icon inside a `Control` button with `Tip` tooltip and zero raw Unicode `+`, `⤢`, `⤡`, `⋯`, or `×` text glyphs

#### R6: Single-Border Framing
`GridWorkspacePage` and `GridStack` SHALL eliminate the double-border `rounded-sm`-inside-`rounded-md` nesting:
- On desktop solo surfaces (and empty/loading states), `grid-workspace-content` SHALL carry the single outer floating card border (`rounded-md rk-card-border bg-bg-primary`) and solo `GridStack` SHALL render borderless (`border-0 rounded-none`).
- On desktop split or multi-surface layouts, `grid-workspace-content` SHALL drop the outer card border (`rounded-none border-0 bg-bg-chrome`) and each `GridStack` SHALL carry a single `rounded-md border` (`border-accent/80` when focused, `border-border` when unfocused) floating on the `bg-bg-chrome` stage ground.
- On mobile, `grid-workspace-content` SHALL render flat (`rounded-none border-0 bg-bg-primary`) with borderless solo stack.

- **GIVEN** a desktop solo surface on `/workspace/$workspace/$tab`
- **WHEN** inspecting DOM classes on `grid-workspace-content` and `grid-stack-*`
- **THEN** `grid-workspace-content` has `rounded-md rk-card-border` and the solo `GridStack` has `border-0 rounded-none` (single border, no `rounded-sm`)

- **GIVEN** a desktop split layout on `/workspace/$workspace/$tab`
- **WHEN** inspecting DOM classes on `grid-workspace-content` and each `grid-stack-*`
- **THEN** `grid-workspace-content` has no `rk-card-border` and each `GridStack` has `rounded-md border` (no `rounded-sm` double border)

### Status Bar: Expandable StatusBar, Quake Terminal & Diagnostics Popover

#### R7: Expandable StatusBar & `⌘J` Quake Terminal Parity
`GridStatusBar` (`app/frontend/src/components/grid/grid-status-bar.tsx`) wired from `GridWorkspacePage` via `useStatusBarExpanded()` SHALL converge on `main`'s expandable `StatusBar`:
- In expanded state (`expanded === true`), render `main`'s `<StatusBar>` (`[⚙ Settings]` via `showSidebarRail={sidebarOpen}` or collapsed controls, `◷` cron chip, measured priority fold, host/metrics/version/connection dot, `⌘K`, `‹` collapse) paired with the `⌘J` `QuakeLauncher` and the on-demand Grid Diagnostics trigger.
- In collapsed state (`expanded === false`), render a compact footer (`h-[var(--rk-status-bar-height)]`) with `[⚙ Settings]`, `[›]` Expand status bar, `⌘J` `QuakeLauncher`, and the on-demand Grid Diagnostics trigger.
- Clicking the `⌘J` launcher (or pressing `⌘J`) SHALL open/toggle the root-mounted `QuakeTerminal` drawer on `/workspace/...`.

- **GIVEN** desktop `/workspace/$workspace/$tab` with `hexokit-status-bar-expanded` unset (`false`)
- **WHEN** `GridStatusBar` renders
- **THEN** it shows `[⚙ Settings]`, `[›]` Expand status bar (`aria-label="Expand status bar"`), the `⌘J` `QuakeLauncher`, and the Grid Diagnostics trigger (`data-testid="grid-diagnostics-trigger"`)
- **AND** clicking `[›]` expands into `main`'s `<StatusBar>` (`data-testid="status-bar"`) with `[‹]` Collapse status bar (`aria-label="Collapse status bar"`)

- **GIVEN** desktop `/workspace/$workspace/$tab`
- **WHEN** the user clicks the `⌘J` `QuakeLauncher` (or presses `⌘J`)
- **THEN** `rk:quake-terminal` fires and the `QuakeTerminal` drawer opens

#### R8: On-Demand Grid Diagnostics Popover
`GridStatusBar` MUST NOT display raw debug IDs (`mux:`, `rev`, `sfc_*`, `res_*`, `term #`, `inc #`) inline on the resting status bar. Instead, activating `data-testid="grid-diagnostics-trigger"` (`aria-label="Grid diagnostics"`) SHALL toggle an on-demand `POPOVER_SHELL` popover (`data-testid="grid-diagnostics-popover"`, dismissible via outside click or `Escape`) displaying workspace slug & `rev`, mux daemon health & `mux_id`, focused surface/resource/terminal IDs, and the `? Keyboard shortcuts` action (`data-testid="grid-shortcuts-trigger"`).

- **GIVEN** desktop `/workspace/$workspace/$tab` at rest
- **WHEN** inspecting visible text inside `data-testid="grid-status-bar"`
- **THEN** none of `mux:`, `rev `, `sfc_`, or `res_` appear inline on the bar

- **GIVEN** the user clicks `data-testid="grid-diagnostics-trigger"`
- **WHEN** `data-testid="grid-diagnostics-popover"` opens
- **THEN** it displays workspace `slug` & `rev`, mux daemon health, focused `sfc_*` / `res_*` (and `term #` / `inc #` for terminals), and the `data-testid="grid-shortcuts-trigger"` button
- **AND** pressing `Escape` closes the popover

### Verification & Evidence

#### R9: Unit, Playwright E2E, and Before/After Demo Coverage
All changed behaviors SHALL be verified with colocated Vitest unit tests, Playwright E2E tests (with Constitution § Test Intent Comments JSDoc blocks), and a `just demo` Before/After recording spec covering desktop (`1280×800`) and mobile (`375×812`). Existing tests in `grid-workspace-page.test.tsx` and `grid-workspace.spec.ts` SHALL be updated per Constitution § Test Integrity where superseded by solo-surface header promotion or diagnostics popover placement.

- **GIVEN** the completed implementation
- **WHEN** running `just test-frontend` and targeted `just test-e2e` specs (`grid-workspace`, `grid-chrome-parity`)
- **THEN** all unit and Playwright E2E tests pass with zero TypeScript errors (`tsc --noEmit && vite build`)
- **AND** `app/frontend/tests/demo/grid-topbar-statusbar.demo.ts` runs cleanly via `just demo` on desktop (`1280×800`) and mobile (`375×812`)

## Tasks

### Phase 1: Setup

- [x] T001 Bootstrap the fresh worktree environment with `just setup` and verify baseline frontend typecheck/test readiness <!-- R9 -->

### Phase 2: Core Implementation

- [x] T002 [P] Update `app/frontend/src/hooks/use-top-bar-mode.ts` to derive `mode: "workspace"`, `workspaceParam`, `tabParam`, and `serverParam` fallback from `/workspace` routes while preserving `notFound`/`board` precedence, and add unit tests in `app/frontend/src/hooks/use-top-bar-mode.test.tsx` <!-- R1 -->
- [x] T003 Implement `"workspace"` mode in `app/frontend/src/components/top-bar.tsx`: extend `TopBarMode`, enable two-row desktop chrome (`32px + 36px`), add workspace `+ Tab` / `+ Workspace` creation trigger, enable `PlanPill` and clean `⋮` menu entries, and implement `WorkspaceTabHeading` with tab-name-first zero-shift inline rename (`grid-tab:rename` + `window-heading:rename`) for desktop Row 2 and mobile, plus promoted `paneActions` slot <!-- R2 -->
- [x] T004 [P] Update `app/frontend/src/components/grid/grid-stack.tsx` to support `solo?: boolean` (omitting the 30 px folder header and border when solo), replace all raw Unicode glyphs (`+`, `⤢`, `⤡`, `⋯`, `×`) with shared SVG glyphs from `top-bar-icons.tsx` + `Control`/`Tip`/`POPOVER_SHELL` tokens, and use single `rounded-md` border framing when non-solo <!-- R4 --> <!-- rework: export AddSurfaceGlyph and shared Add Surface / Surface Actions menu-section helpers so GridSoloPaneActions reuses them without duplicated logic -->
- [x] T005 [P] Replace debug-ID `app/frontend/src/components/grid/grid-status-bar.tsx` with `main`'s expandable `StatusBar` wrapper (`[⚙ Settings]`, `◷` cron chip, measured fold, `‹`/`›` collapse/expand, `⌘J` `QuakeLauncher`) and on-demand Grid Diagnostics popover (`mux`, `rev`, `sfc_*`, `res_*`, `? shortcuts`) <!-- R7 --> <!-- rework: reuse useQuakeLauncher from @/components/quake-launcher instead of duplicating SessionContext/resolveHostOperatorTarget/chordHintFor -->

### Phase 3: Integration & Edge Cases

- [x] T006 Wire `app/frontend/src/components/grid/grid-workspace-page.tsx`: compute `isSoloSurface`, render borderless `<GridStack solo />` inside `data-testid="grid-stage"` for solo desktop/mobile tabs while delegating splits/multi-surface stacks to `<GridStage />`, fix single-border outer card framing (`grid-workspace-content`), promote solo-surface controls into `topBarSlot.terminalToolbar.paneActions` using shared SVG icons, listen to `grid-tab:rename` + wire `grid:rename-tab` palette action to `window-heading:rename`, and wire `useStatusBarExpanded()` + `sidebarOpen` into `<GridStatusBar>` <!-- R3 --> <!-- rework: remove duplicated SoloAddSurfaceGlyph & menu JSX by importing shared exports from grid-stack.tsx; pass server: workspace?.slug ?? workspaceParam ?? "" and sessionName: workspace?.name ?? "" in topBarSlot; use capture-phase Escape + stopPropagation + trigger focus return in GridSoloPaneActions -->
- [x] T007 Add and update unit tests across `app/frontend/src/components/top-bar.test.tsx`, `app/frontend/src/components/grid/grid-stack.test.tsx`, `app/frontend/src/components/grid/grid-status-bar.test.tsx`, and `app/frontend/src/components/grid/grid-workspace-page.test.tsx` covering all R1–R8 requirements and edge cases, and run `just test-frontend` + TypeScript build <!-- R9 --> <!-- rework: re-run unit tests, tsc/vite build, and affected Playwright E2E specs after deduplication & should-fix cleanup -->

### Phase 4: E2E & Demo Verification

- [x] T008 Add Playwright E2E coverage in `app/frontend/tests/e2e/grid-chrome-parity.spec.ts` (with Constitution § Test Intent Comments) covering `/workspace` two-row top bar, solo (`0 px`) vs split (`30 px`) stack header height, single-border framing, zero-shift inline tab rename, expandable `StatusBar`, diagnostics popover, and `⌘J` Quake Terminal drawer; update affected selectors in `app/frontend/tests/e2e/grid-workspace.spec.ts` and verify both specs pass via `just test-e2e` <!-- R9 -->
- [x] T009 Create `app/frontend/tests/demo/grid-topbar-statusbar.demo.ts` exercising the desktop (`1280×800`) and mobile (`375×812`) `/workspace` chrome, inline tab rename, solo-to-split transition, expandable StatusBar, diagnostics popover, and `⌘J` Quake Terminal drawer, and verify it passes cleanly on the isolated rig <!-- R9 -->

## Execution Order

- T001 runs first to prepare `node_modules` and test binaries.
- T002, T004, T005 are independent `[P]` tasks; T003 depends on T002's `TopBarMode`/`useTopBarMode` contract.
- T006 integrates T003, T004, and T005 inside `grid-workspace-page.tsx`.
- T007 runs after T006 to verify all unit tests and `tsc --noEmit && vite build`.
- T008 and T009 run after T007 once all components and unit tests are green.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `useTopBarMode()` returns `mode: "workspace"`, `workspaceParam`, `tabParam`, and `serverParam` fallback for `/workspace`, `/workspace/$workspace`, and `/workspace/$workspace/$tab` while preserving `notFound` / `"board"` → `"host"` precedence
- [x] A-002 R2: Desktop `/workspace/...` renders two-row chrome (`32px + 36px`), workspace `+ Tab` (or `+ Workspace` on bare `/workspace`), `PlanPill` when bound, and a clean `/workspace` `⋮` menu without tmux-only pane rows
- [x] A-003 R3: Clicking the Row 2 (or mobile) tab title opens a zero-shift inline `<input aria-label="Tab name">` that commits via `grid-tab:rename` → `updateTab` on Enter/blur and cancels cleanly on Escape or tab switch
- [x] A-004 R4: Single solo surface tabs render with `0 px` stack header height and promoted solo-surface controls in desktop Row 2; split and multi-surface stacks retain their 30 px compact folder strip and drop promoted Row 2 actions
- [x] A-005 R5: All action buttons in `GridStack` and promoted Row 2 controls use shared SVG glyphs (`top-bar-icons.tsx` + SVG plus) inside `Control` buttons with `Tip` tooltips and zero raw Unicode `+`/`⤢`/`⤡`/`⋯`/`×` glyphs
- [x] A-006 R6: Solo desktop tabs render a single outer `rounded-md rk-card-border` with borderless `GridStack`; split/multi-surface desktop tabs render individual single-border `rounded-md` `GridStack` cards directly on `bg-bg-chrome` with zero `rounded-sm`-inside-`rounded-md` double borders
- [x] A-007 R7: `GridStatusBar` uses `useStatusBarExpanded()` to toggle between a compact collapsed rail (`[⚙ Settings]`, `[›]` expand, `⌘J` `QuakeLauncher`, diagnostics trigger) and `main`'s full `<StatusBar>` (`[⚙ Settings]`, `◷` cron chip, measured fold, `[‹]` collapse, `⌘J` `QuakeLauncher`, diagnostics trigger), with `⌘J` opening `QuakeTerminal`
- [x] A-008 R8: Raw debug strings (`mux:`, `rev `, `sfc_*`, `res_*`) do not appear inline on the resting status bar and are displayed inside the on-demand `grid-diagnostics-popover` alongside `? shortcuts`

### Behavioral Correctness

- [x] A-009 R1: `PlanProvider` resolves bound Linear plans on `/workspace/$workspace[/$tab]` via `useTopBarMode().serverParam` without editing `plan-context.tsx`
- [x] A-010 R3: Command Palette `Grid: Rename Current Tab` activates inline Row 2 rename via `window-heading:rename` when mounted and falls back gracefully when absent
- [x] A-011 R4: Adding a second surface to a solo tab or splitting a solo tab transitions seamlessly from promoted Row 2 controls (`0 px` stack header) to per-stack 30 px folder headers, and closing back to 1 surface re-promotes to solo

### Scenario Coverage

- [x] A-012 R9: Unit tests pass via `just test-frontend` covering `use-top-bar-mode`, `top-bar` workspace mode, `grid-stack`, `grid-status-bar`, and `grid-workspace-page`
- [x] A-013 R9: Playwright E2E tests (`grid-chrome-parity.spec.ts` and updated `grid-workspace.spec.ts`) carry Constitution § Test Intent Comments and pass via `just test-e2e`
- [x] A-014 R9: Demo spec `app/frontend/tests/demo/grid-topbar-statusbar.demo.ts` runs cleanly on desktop (`1280×800`) and mobile (`375×812`) via `just demo`

### Edge Cases & Error Handling

- [x] A-015 R3: Empty or whitespace-only inline tab rename reverts to the original tab title without calling `updateTab`; switching tabs mid-edit cancels the stale edit
- [x] A-016 R8: Diagnostics popover handles `workspace === null`, stopped/lazy mux daemon (`daemonHealth === undefined`), unavailable mux daemon, and non-terminal focused surfaces without crashing, and dismisses on `Escape` or outside click

### Code Quality

- [x] A-017 Pattern consistency: Production code edits stay strictly inside the five SHL-113 owned files (`use-top-bar-mode.ts`, `top-bar.tsx`, `grid-workspace-page.tsx`, `grid-stack.tsx`, `grid-status-bar.tsx`), reuse `Control`, `Tip`, `top-bar-icons.tsx`, `StatusBar`, and `QuakeLauncher` without duplication, use type narrowing over `as` casts, and follow Constitution & `code-quality.md` rules (no comment narration, no client polling)
- [x] A-018 Typecheck & build: Frontend compiles cleanly with zero TypeScript or Vite build errors (`pnpm --dir app/frontend exec tsc --noEmit && pnpm --dir app/frontend run build`)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality and converges `/workspace` chrome on existing `main` primitives without making pre-existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Reuse `TopBarSlot.terminalToolbar.paneActions` + `grid-tab:rename` CustomEvent instead of editing `app.tsx` or `top-bar-slot-context.tsx` | Enforces SHL-113 disjoint file ownership and matches existing `window-heading:rename` / `palette:open` / `rk:quake-terminal` seams | S:85 R:85 A:90 D:85 |
| 2 | Certain | Render desktop solo surfaces via `<GridStack solo />` inside a `data-testid="grid-stage"` wrapper in `GridWorkspacePage` instead of editing `grid-stage.tsx` | Enforces SHL-113 disjoint file ownership while preserving `data-testid="grid-stage"` for E2E tests | S:85 R:85 A:90 D:85 |
| 3 | Confident | Keep a compact collapsed bar in `GridStatusBar` when `statusBarExpanded === false` containing `[⚙ Settings]`, `[›]` expand, `⌘J` `QuakeLauncher`, and diagnostics trigger | `grid-sidebar.tsx` is outside SHL-113 ownership and lacks `SectionRail`, so `GridStatusBar` ensures controls stay reachable in both expanded and collapsed postures | S:80 R:80 A:80 D:75 |
| 4 | Confident | Use `ZoomGlyph` with `pressed={isMaximized}` for GridStack maximize/restore and a 14 px `ControlGlyph`-style SVG plus (`data-icon="add-surface"`) for Add Surface | Matches `main`'s `top-bar-icons.tsx` glyph vocabulary without editing `top-bar-icons.tsx` | S:75 R:90 A:85 D:80 |

4 assumptions (2 certain, 2 confident, 0 tentative).
