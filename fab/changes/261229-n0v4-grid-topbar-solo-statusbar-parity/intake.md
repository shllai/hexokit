# Intake: Grid Top Bar /workspace Mode, Solo-Surface Header Promotion & StatusBar Parity

**Change**: 261229-n0v4-grid-topbar-solo-statusbar-parity
**Created**: 2026-12-29

## Origin

> Issue Brief: SHL-113 — GP4 · Top bar /workspace mode, solo-surface header promotion & StatusBar parity
> Plan: Grid UI Polish (`f47309bbb2b7`), base branch `grid`, authority `deliver`, merge mode `merge-auto`.
> Upstream GP2 (`SHL-111`) outcome: **Converge on main chrome primitives**.
>
> Disjoint file ownership for parallel builds:
> - `app/frontend/src/hooks/use-top-bar-mode.ts`, `app/frontend/src/components/top-bar.tsx` (workspace mode wiring)
> - `app/frontend/src/components/grid/grid-workspace-page.tsx`, `grid-stack.tsx`, `grid-status-bar.tsx`

Initiated as a one-shot build issue from Linear `SHL-113` under the Grid UI Polish plan.

## Why

On branch `grid`, the `/workspace` Grid UI currently falls back to broken/mismatched chrome compared to `main`'s polished two-row desktop chrome and status bar:

1. **`useTopBarMode()` is unaware of `/workspace` routes.** It only inspects `params.server`, `params.window`, and `params.id`. On `/workspace`, `/workspace/$workspace`, and `/workspace/$workspace/$tab`, it returns `mode: "host"`, causing `RootTopBar` to render a solo `Host` heading, `+ Workspace` instead of `+ Tab`, no `PlanPill` (which gates on `mode` and `serverParam`), no inline tab rename, and an incomplete `⋮` overflow menu.
2. **Redundant 30 px stack header on solo surfaces.** `GridStack` unconditionally renders a 30 px folder-tab header even when a tab holds a single solo surface, duplicating the tab identity already shown in the top bar and wasting vertical terminal height.
3. **Raw Unicode glyphs and double-border framing.** `GridStack` uses raw Unicode glyphs (`+`, `⤢`, `⤡`, `⋯`, `×`) instead of `main`'s shared `top-bar-icons.tsx` SVGs and `Control` tokens, and `GridWorkspacePage` wraps `GridStage`/`GridStack` (`border rounded-sm`) inside `grid-workspace-content` (`rounded-md rk-card-border`), creating a mismatched double border.
4. **Debug-ID `GridStatusBar` lacks `main`'s StatusBar & Quake Terminal parity.** `GridStatusBar` currently displays raw internal diagnostics (`slug · rev`, `mux: ...`, `sfc_* · res_*`) in a non-expandable footer with no `[⚙ Settings]`, no `◷` cron chip, no measured priority fold, and no `⌘J` Quake Terminal launcher.

Converging on `main`'s chrome primitives (`RootTopBar` two-row layout, `top-bar-icons.tsx`, `Control`, `StatusBar`, `useStatusBarExpanded`, `QuakeLauncher`) brings `/workspace` to visual, interaction, and keyboard parity without inventing parallel chrome implementations.

## What Changes

All production edits MUST remain strictly within the disjoint file-ownership boundary (`use-top-bar-mode.ts`, `top-bar.tsx`, `grid-workspace-page.tsx`, `grid-stack.tsx`, `grid-status-bar.tsx`) plus colocated unit tests, Playwright E2E tests, and a `just demo` spec.

### 1. Top Bar `/workspace` Mode (`use-top-bar-mode.ts`, `top-bar.tsx`, `grid-workspace-page.tsx`)

- **Extend `TopBarMode`** in `app/frontend/src/components/top-bar.tsx`:
  ```ts
  export type TopBarMode = "terminal" | "server" | "host" | "plan" | "workspace";
  ```
- **Teach `useTopBarMode()` about `/workspace` routes** (`app/frontend/src/hooks/use-top-bar-mode.ts`):
  - Walk `useMatches()` deepest-first for `workspace?: string`, `tab?: string` alongside `server`, `window`, `id`.
  - Detect bare `/workspace` index routes (`match.pathname === "/workspace"` or matching workspace route id) as well as parameterized `/workspace/$workspace` and `/workspace/$workspace/$tab`.
  - Return `{ mode, serverParam, planId, workspaceParam, tabParam }`:
    - When `effectiveNotFound` is true (`notFound || serverParam === "board"`), keep existing behavior: `mode: "host"` with all params `undefined`.
    - When `workspaceParam !== undefined` or on `/workspace` index: `mode: "workspace"`, `workspaceParam`, `tabParam`, and `serverParam: workspaceParam` (so `RootTopBar`'s `server={slot?.server ?? serverParam ?? ""}` AND `PlanProvider`'s `useTopBarMode().serverParam` automatically resolve the workspace's bound Linear plan synchronously from the URL without editing `app.tsx` or `plan-context.tsx`).
- **Two-row desktop chrome (`32px + 36px`) on `/workspace/...`** (`app/frontend/src/components/top-bar.tsx`):
  - Add `"workspace"` to the `modes` arrays in `rightItems` for:
    - `plan` (`PlanPill` + `PlanMenuRow`) — renders when a Linear plan is bound to the Grid workspace.
    - `new-split` — in `mode === "workspace"`, render a workspace-native `+ Tab` button (when a workspace is active, invoking `grid:new-tab-terminal` via `usePaletteActionsApi()`, with a dropdown or primary click + `+ Workspace` fallback on bare `/workspace` invoking `grid:new-workspace`) styled with the same accent-green chip tokens as `NewSplitButton` (`border-accent-green bg-accent-green/10 text-accent-green`), keeping `top-bar.tsx` self-contained without editing `new-split.ts`.
    - `quake-terminal`, `update-chip`, `refresh`, `whats-new`, `settings`, `help`, `shortcuts`, `theme`, `restart`, `version`, and `app-zoom` — ensuring a clean, properly grouped `⋮` menu on `/workspace` without tmux-only `split` / `close-pane` / `copy-link` menu items.
  - **Row 2 Tab-name-first zero-shift inline rename (`WorkspaceTabHeading` inside `top-bar.tsx`)**:
    - On desktop `/workspace` with an active tab (`showWorkspaceTab = mode === "workspace" && !!terminalToolbar && !!windowName && !isMobile`), render Row 2 with the exact same `flex h-[36px] min-w-0 items-center gap-[18px]` layout as `showAgentTab`:
      - Left: pinned leading icon/status indicator outside the button↔input swap, followed by the clickable tab title (`font-mono text-[13px] font-semibold leading-[18px]`, `aria-label="Rename tab <title>"`, `data-testid="workspace-tab-heading"`).
      - Clicking the title (or dispatching `window-heading:rename` from the Command Palette) swaps ONLY the title text to an identically-styled inline `<input aria-label="Tab name">` sized in `ch` (`Math.max(draft.length + 1, 3)ch`) with `border-b border-accent-green` — zero horizontal shift of the leading icon or text baseline.
      - Pressing `Enter` or blurring commits non-empty changed titles by dispatching `new CustomEvent("grid-tab:rename", { detail: { title: trimmed } })` on `document` (no edits required to `app.tsx` or `top-bar-slot-context.tsx`). `GridWorkspacePage` listens to `grid-tab:rename` and calls `updateTab(activeTab.id, { title })`. Pressing `Escape` cancels and restores the original title without committing on blur (same `keyHandledRef` guard as `WindowHeading`). Navigating to another tab while editing cancels the stale edit.
      - Right: when `terminalToolbar.paneActions` is provided (solo surface promoted into Row 2), render `{paneActions}` in `flex shrink-0 items-center gap-2.5` (matching `showAgentTab`).
    - On desktop `/workspace` without an active tab (empty workspace or bare `/workspace`): render `PageHeadingDisplay` (`Workspace: <workspace>` when `server` is present, or solo `Workspace` / `Grid` on bare `/workspace`) in the standard 3-column `grid h-[36px] grid-cols-[1fr_auto_1fr]`.
    - On mobile (`isMobile`) for `mode === "workspace"`: render the editable tab title (with `coarse:min-h-[30px]` touch target and zero-shift inline rename via the same `grid-tab:rename` event) + optional tab switcher dropdown when `windowName` is present, or `PageHeadingDisplay` when no tab is active.
  - **`GridWorkspacePage` slot registration** (`app/frontend/src/components/grid/grid-workspace-page.tsx`):
    - Register `terminalToolbar` when `activeTab` is present on desktop:
      - `connected: daemonHealth ? daemonHealth.reachable : true` (or host state connectivity)
      - `showTelemetry: false`
      - `splitActive: !isSoloSurface`
      - `paneActions`: populated when `isSoloSurface && focusedSurface` with the promoted solo-surface controls (surface kind/title pill if distinct from tab title, `+` Add Surface menu, `LinkGlyph` Copy Canonical Link, `MoreGlyph` surface actions menu with Split/Move-to-Tab/Detach/Terminate, `TileCloseGlyph` Close View with Shift+Click terminate).
    - Wire `grid:rename-tab` palette action to dispatch `window-heading:rename` when Row 2 inline heading is active (falling back to the modal dialog only when no inline heading is mounted).

### 2. Promote-on-Solo / Delegate-on-Split (`grid-stack.tsx`, `grid-workspace-page.tsx`)

- **Solo predicate** in `grid-workspace-page.tsx`:
  ```ts
  const isSoloSurface =
    activeTab?.layout?.type === "stack" &&
    activeTab.layout.surface_ids.length === 1;
  ```
- **Add `solo?: boolean` prop to `GridStack`** (`app/frontend/src/components/grid/grid-stack.tsx`):
  - When `solo === true`:
    - Omit the 30 px folder header (`headerRef` bar) completely (`0 px` header height inside the stack), letting the active `GridSurfaceView` occupy 100% of the tile height.
    - Render the stack container borderless (`border-0 rounded-none`) so the outer floating card in `GridWorkspacePage` supplies the single crisp border.
  - When `solo` is false/omitted (splits with `>= 2` stacks, or any stack with `>= 2` surfaces):
    - Keep the compact 30 px folder strip with surface chips, drag-to-reorder / drag-to-stage, and the right-side action cluster.
    - Render the stack container with a single `rounded-md` border (`border-accent/80` when focused, `border-border` when unfocused).
- **Avoid editing unowned `grid-stage.tsx`**:
  - On desktop (`!isMobile`), when `isSoloSurface && activeTab.layout?.type === "stack"`, `GridWorkspacePage` renders `<div data-testid="grid-stage" className="h-full w-full min-h-0 min-w-0 relative overflow-hidden bg-bg-primary"><GridStack stack={activeTab.layout} ... solo /></div>` directly.
  - On desktop when split or multi-surface (`!isSoloSurface`), `GridWorkspacePage` renders `<GridStage ... />` as before.
  - On mobile (`isMobile`), when `stacks.length === 1 && mobileStack.surface_ids.length === 1`, pass `solo={true}` so mobile solo tabs also reclaim the 30 px header height (tab identity is already in the mobile top bar); when `mobileStack.surface_ids.length > 1` or `stacks.length > 1`, keep `solo={false}` so surface chips and actions remain accessible.

### 3. Shared Icons & Single-Border Framing (`grid-stack.tsx`, `grid-workspace-page.tsx`)

- **Replace raw Unicode glyphs** in `grid-stack.tsx` and promoted Row 2 actions in `grid-workspace-page.tsx`:
  - Replace `+` → crisp 14 px SVG plus glyph (matching `top-bar-icons.tsx` `ControlGlyph` / `NewSplitButton` `PLUS_GLYPH`, `data-icon="add-surface"`).
  - Replace `⤢` / `⤡` → `ZoomGlyph` (from `@/components/top-bar-icons`, using `pressed={isMaximized}` + `aria-label` to carry maximize/restore state, matching `main`'s ZoomGlyph contract).
  - Replace `⋯` → `MoreGlyph` (from `@/components/top-bar-icons`).
  - Replace `×` → `TileCloseGlyph` (from `@/components/top-bar-icons`).
  - Use `LinkGlyph`, `SplitHorizontalGlyph`, `SplitVerticalGlyph`, `SendHomeGlyph` (from `@/components/top-bar-icons`) for promoted Row 2 and overflow menu rows.
  - Use `Control` (`variant="icon"`, `h-[24px] w-[24px] coarse:h-[30px] coarse:w-[30px]` matching `VERB_BUTTON_BASE` in `main`'s tile headers) with `Tip` tooltips and `POPOVER_SHELL` / `POPOVER_SECTION_LABEL` tokens from `@/components/controls`.
- **Single-border framing** (`grid-workspace-page.tsx` + `grid-stack.tsx`):
  - Remove the double-border `rounded-sm`-inside-`rounded-md` nesting:
    - When `isSoloSurface` (or non-stage empty/loading states on desktop): `grid-workspace-content` keeps `rounded-md rk-card-border bg-bg-primary` and the solo `GridStack` renders borderless (`border-0 rounded-none`).
    - When split or multi-surface (`!isSoloSurface` with active layout on desktop): `grid-workspace-content` drops its outer card border (`rounded-none border-0 bg-bg-chrome` — no `rk-card-border`), so individual `GridStack` tiles float directly on the `bg-bg-chrome` stage ground with their own single `rounded-md` border and `6px` split sash gaps, matching `main`'s `SurfaceLayout`.
    - On mobile: `grid-workspace-content` renders flat (`rounded-none border-0 bg-bg-primary`) with no outer card border, matching `main` mobile posture.

### 4. Expandable StatusBar & Quake Terminal Parity (`grid-status-bar.tsx`, `grid-workspace-page.tsx`)

- **Replace debug-ID `GridStatusBar` with `main`'s expandable `StatusBar`** (`app/frontend/src/components/grid/grid-status-bar.tsx` and `grid-workspace-page.tsx`):
  - Use `useStatusBarExpanded()` in `GridWorkspacePage` (sharing the persisted `hexokit-status-bar-expanded` state with `main`).
  - **Expanded posture (`expanded === true`)**:
    - Render `main`'s real `<StatusBar>` (`@/components/status-bar`) with `window={null}`, `server={workspace?.slug ?? null}`, `isConnected={Boolean(daemonHealth ? daemonHealth.reachable : true)}`, `showSidebarRail={sidebarOpen}`, and `onCollapseStatusBar={() => setStatusBarExpanded(false)}` — delivering `[⚙ Settings]`, `◷` cron chip (`ClockChip`), live host/metrics/version/connection dot, `⌘K` command palette chip, and measured priority fold (`computeStatusBarFold`) directly from `main`'s primitive.
    - Pair with the `⌘J` Quake Terminal launcher (`QuakeLauncher` / `requestQuakeTerminal({ action: "toggle" })`) and a compact on-demand **Grid Diagnostics** trigger (`data-testid="grid-diagnostics-trigger"`, `aria-label="Grid diagnostics"`).
  - **Collapsed posture (`expanded === false`, default on `main`)**:
    - Because `grid-sidebar.tsx` is outside SHL-113's disjoint file ownership and does not yet host `SectionRail`, `GridStatusBar` renders a compact collapsed footer (`data-testid="grid-status-bar"`, `data-expanded="false"`, `h-[var(--rk-status-bar-height)] bg-bg-chrome border-t border-border`) containing:
      - Left: `[⚙ Settings]` (opens/toggles `useSettingsDialog()`) + `[›]` Expand status bar button (`aria-label="Expand status bar"`, calls `onToggleExpanded(true)`).
      - Right: `⌘J` Quake Terminal launcher (`QuakeLauncher`, opening the root-mounted `QuakeTerminal` drawer) + compact on-demand **Grid Diagnostics** trigger (`data-testid="grid-diagnostics-trigger"`).
    - Raw debug strings (`mux:`, `rev`, `sfc_*`, `res_*`, `term #`, `inc #`) NEVER appear inline on the resting bar in either collapsed or expanded posture.
  - **On-demand Grid Diagnostics popover** (`data-testid="grid-diagnostics-popover"`):
    - Clicking (or activating via keyboard) `grid-diagnostics-trigger` opens a `POPOVER_SHELL` popover anchored above the status bar (`bottom-full mb-1 right-0 z-40`), closing on outside click or `Escape`, displaying:
      - Workspace slug & document revision (`workspace.slug`, `rev {workspace.rev}`)
      - Mux daemon health (`live` / `stopped (lazy)` / `unavailable`, `mux_id`)
      - Focused surface & resource IDs (`sfc_*`, `res_*`, and for terminals `term #{id} · inc #{incarnation}`)
      - `? Keyboard shortcuts` button (`data-testid="grid-shortcuts-trigger"`, invoking `onOpenShortcuts`).

### 5. Tests & PR Evidence

- **Unit tests**:
  - `app/frontend/src/hooks/use-top-bar-mode.test.tsx`: cover `/workspace`, `/workspace/$workspace`, `/workspace/$workspace/$tab` (`mode: "workspace"`, `workspaceParam`, `tabParam`, `serverParam` population for `PlanProvider`), and `notFound` override precedence.
  - `app/frontend/src/components/top-bar.test.tsx`: cover `mode="workspace"` two-row desktop chrome, `+ Tab` button, `PlanPill` visibility when bound, zero-shift inline tab rename (`Enter` commits `grid-tab:rename`, `Escape` cancels, blur commits, `window-heading:rename` event opens edit), promoted `paneActions`, and `⋮` menu contents.
  - `app/frontend/src/components/grid/grid-stack.test.tsx` (or in `grid-workspace-page.test.tsx`): cover `solo={true}` hiding the 30 px folder header + borderless framing, `solo={false}` keeping the 30 px header + SVG icons (`data-icon="zoom"`, `data-icon="more"`, `data-icon="tile-close"`, `data-icon="add-surface"` — zero raw Unicode glyphs `⤢`/`⋯`/`×`).
  - `app/frontend/src/components/grid/grid-status-bar.test.tsx`: cover collapsed/expanded toggle (`useStatusBarExpanded`), `[⚙ Settings]`, `StatusBar` rendering (`◷` cron chip / measured fold), `⌘J` Quake Terminal launcher dispatching `rk:quake-terminal`, absence of inline `sfc_*`/`mux:`/`rev` debug strings at rest, and on-demand diagnostics popover contents + `? shortcuts` trigger.
  - Update existing `grid-workspace-page.test.tsx` assertions that assumed the old always-visible solo stack header or inline debug status bar.
- **Playwright E2E tests** (with Constitution § Test Intent Comments JSDoc blocks):
  - Cover `/workspace/$workspace/$tab` two-row top bar (`32px + 36px`), solo-vs-split stack header height (`0 px` on solo vs `30 px` on split/multi-surface), single-border framing, zero-shift inline tab rename (persisted across reload), and expandable `StatusBar` (`[⚙ Settings]`, expand/collapse, diagnostics popover, and `⌘J` Quake Terminal drawer open/close).
  - Update any affected selectors in `app/frontend/tests/e2e/grid-workspace.spec.ts` to conform to the new solo-surface header promotion & StatusBar contract.
- **PR Evidence (`just demo`)**:
  - Add/run a Playwright demo spec (`app/frontend/tests/demo/grid-topbar-statusbar.demo.ts`) with `just demo grid-topbar-statusbar --before grid` recording both desktop (`1280×800`) and mobile (`375×812`) Before/After videos and embed them in the PR body targeting `base_branch: grid`.

## Affected Memory

- `hexokit/ui/top-bar`: (modify) Document `TopBarMode` `"workspace"` mode, `useTopBarMode()` `/workspace` + `workspace`/`tab` param derivation (`serverParam` sharing for `PlanProvider`), `+ Tab`, `PlanPill`, Row 2 zero-shift inline tab rename (`grid-tab:rename`), solo-surface promoted `paneActions`, and `/workspace` `⋮` menu.
- `hexokit/ui/routes-and-shell`: (modify) Update `/workspace` route table entry to reflect expandable `StatusBar` parity (replacing debug-ID `GridStatusBar`), solo-surface header promotion, and single-border floating card framing.
- `hexokit/ui/status-signals`: (modify) Document `GridStatusBar` convergence on `main`'s expandable `StatusBar` (`[⚙ Settings]`, `◷` cron chip, measured fold, `⌘J` launcher) with `mux`/`rev`/`sfc_*` diagnostics moved into an on-demand popover.

## Impact

- **Owned frontend files**:
  - `app/frontend/src/hooks/use-top-bar-mode.ts`
  - `app/frontend/src/components/top-bar.tsx`
  - `app/frontend/src/components/grid/grid-workspace-page.tsx`
  - `app/frontend/src/components/grid/grid-stack.tsx`
  - `app/frontend/src/components/grid/grid-status-bar.tsx`
- **Tests & Demo**:
  - `app/frontend/src/hooks/use-top-bar-mode.test.tsx`
  - `app/frontend/src/components/top-bar.test.tsx`
  - `app/frontend/src/components/grid/grid-workspace-page.test.tsx`
  - `app/frontend/src/components/grid/grid-stack.test.tsx` (new)
  - `app/frontend/src/components/grid/grid-status-bar.test.tsx` (new)
  - `app/frontend/tests/e2e/grid-workspace.spec.ts` (updated + new parity cases, or dedicated `app/frontend/tests/e2e/grid-chrome-parity.spec.ts`)
  - `app/frontend/tests/demo/grid-topbar-statusbar.demo.ts` (new)
- **Zero backend / API / schema changes** — purely frontend UI chrome convergence on `main` primitives.
- **Parallel-build safety**: Strictly avoids modifying `app.tsx`, `top-bar-slot-context.tsx`, `grid-stage.tsx`, `grid-sidebar.tsx`, `status-bar.tsx`, `new-split.ts`, or `plan-context.tsx`.

## Open Questions

- None — all scope items, file boundaries, and convergence choices are specified by `SHL-113` and `GP2` (`SHL-111`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Add `"workspace"` to `TopBarMode` and derive `workspaceParam`/`tabParam` in `useTopBarMode()`, setting `serverParam = serverParam ?? workspaceParam` | Explicitly requested by SHL-113; verified `PlanProvider` (`plan-context.tsx:56`) and `RootTopBar` (`app.tsx:1405`) both consume `serverParam`, enabling `PlanPill` and synchronous workspace display without editing unowned files | S:90 R:85 A:95 D:90 |
| 2 | Certain | Strictly respect disjoint file ownership (`use-top-bar-mode.ts`, `top-bar.tsx`, `grid-workspace-page.tsx`, `grid-stack.tsx`, `grid-status-bar.tsx` + tests/demo) | Explicitly mandated by SHL-113 for parallel GP builds; avoids merge conflicts with sibling Grid UI Polish PRs | S:95 R:90 A:95 D:90 |
| 3 | Certain | Use a `document` CustomEvent seam (`grid-tab:rename`) for zero-shift inline tab rename from `TopBar` to `GridWorkspacePage`, alongside existing `window-heading:rename` | Matches HexoKit's established CustomEvent pattern (`window-heading:rename`, `palette:open`, `rk:quake-terminal`) and keeps `top-bar-slot-context.tsx` and `app.tsx` untouched | S:75 R:85 A:85 D:80 |
| 4 | Certain | Render desktop solo surfaces (`layout.type === "stack" && surface_ids.length === 1`) via `<GridStack solo />` inside a `data-testid="grid-stage"` wrapper in `GridWorkspacePage` rather than editing `grid-stage.tsx`, promoting actions into `terminalToolbar.paneActions` | Preserves `data-testid="grid-stage"` contract, avoids touching unowned `grid-stage.tsx`, and hides the 30 px stack header while delegating splits and multi-surface stacks to `GridStage` | S:85 R:85 A:85 D:80 |
| 5 | Certain | Single-border framing: solo surface uses outer `rounded-md rk-card-border` on `grid-workspace-content` with borderless `GridStack`; split/multi-surface drops outer card border so each `GridStack` floats as a single `rounded-md` card on `bg-bg-chrome` | Matches `main`'s `AppShell` + `SurfaceLayout` single-border card model and eliminates the `rounded-sm`-inside-`rounded-md` double border | S:85 R:90 A:90 D:85 |
| 6 | Confident | `GridStatusBar` handles both collapsed (`!statusBarExpanded`: snug `[⚙ Settings]` + `[›]` expand + `⌘J` launcher + diagnostics trigger) and expanded (`statusBarExpanded`: `main`'s `<StatusBar>` + `⌘J` launcher + diagnostics popover) states via `useStatusBarExpanded()` | Because `grid-sidebar.tsx` is outside SHL-113 ownership and lacks `SectionRail`, rendering the collapsed rail inside `GridStatusBar` guarantees `[⚙ Settings]`, expand/collapse, `⌘J`, and diagnostics remain reachable in both states | S:80 R:80 A:80 D:70 |
| 7 | Confident | Hide the 30 px stack header on mobile solo tabs (`stacks.length === 1 && surface_ids.length === 1`), keeping it when `>= 2` surfaces or stacks exist | Matches `main` mobile bare-tty posture (reclaiming 30 px on 375×812) while keeping surface-chip switching intact for multi-surface tabs | S:60 R:90 A:80 D:70 |
| 8 | Certain | Update existing `grid-workspace.spec.ts` and `grid-workspace-page.test.tsx` assertions that depended on always-visible solo stack headers or inline debug status-bar text | Constitution § Test Integrity requires tests to conform to the updated spec rather than preserving superseded debug UI | S:75 R:90 A:90 D:85 |
| 9 | Certain | Target base branch `grid` and include `(SHL-113)` in PR title + `Closes SHL-113` in PR body | Explicit plan policy and completion rule in SHL-113 brief | S:100 R:95 A:100 D:100 |

9 assumptions (7 certain, 2 confident, 0 tentative, 0 unresolved).
