# Intake: Compact Sidebar PLANS Section to 1 Row per Plan + Row-Hover Flyout Card

**Change**: 261227-1i6e-plans-sidebar-single-row
**Created**: 2026-12-27

## Origin

User request (one-shot, full Fab pipeline):

> Compact Sidebar `PLANS` Section to 1 Row per Plan + Row-Hover Flyout Card:
> - Problem (`app/frontend/src/components/sidebar/plans-section.tsx`): Currently each plan renders as a 2-row block with `divide-y` hairlines (~50 px per plan), breaking the single-row visual rhythm of `BOARDS` and `WORK` and leaving Row 2 unhighlighted when selected.
> - Target Design:
>   1. Single ~24 px fine / ~36 px coarse row per plan (drop Row 2 and `divide-y` hairlines): leading `◈` (`text-accent-green`, bound) or `◇` (`text-text-secondary`, unbound); middle truncated plan title (`text-xs`, `font-semibold` when active, `font-medium` otherwise) navigating to `/plan/<slugId>` with full single-row active/hover fill (`bg-bg-chrome-raised`); trailing single compact slot where highest priority wins (`{needsYou}` compact yellow pill, red `!` error indicator, green `✓` plan complete, quiet muted tabular `{done}/{total}`, or quiet hover-revealed `Bind ▾` on unbound plans following the One Hover-Reveal Contract and always reachable on `coarse:` pointers and while open, using an anchored/portalled popover so it doesn't get clipped by panel scroll).
>   2. Row-Hover Flyout Card reusing `useRowFlyout` + `PopupTitleBar` + `CardActionList`/`CardActionRow` on fine pointers (suppressed on coarse pointers and while the Bind popover is open) showing full untruncated name (`Plan · <name>`), facts line, and action rows (`Open DAG`, `Clear Queue (<N>)`, `Open workspace (<ws>)`, `Bind workspace…`, `+ Create workspace`).
>   3. Proportional `CollapsiblePanel` `defaultHeight` (`280` -> `160` with `autoHeightWhenUnset` retained).
>   4. Updated unit tests, Playwright e2e tests (desktop + mobile), and `just demo` PR evidence (desktop + mobile).

## Why

1. **Vertical density & visual rhythm**: Rendering every plan as a 2-row block (~50 px) separated by `divide-y` hairlines doubles the `PLANS` section's height relative to `BOARDS` and `WORK` (`WindowRow`), crowding the sidebar above `BOARDS` and `WORK`.
2. **Broken active-row highlight**: The active highlight (`bg-bg-chrome-raised`) currently applies only to Row 1 while leaving Row 2 unhighlighted, making the active plan look visually split.
3. **Verbose inline chrome**: Repeating `Needs You (N)`, `done` suffixes, `→ <workspace>`, and dashed `Unbound` badges inline truncates plan titles in narrow (~220 px) sidebars.
4. **Consistency with HexoKit sidebar architecture**: HexoKit's sidebar follows **Row Minimalism** (single ~24 px fine / ~36 px coarse rows, full-bleed `bg-bg-chrome-raised` hover/active fill, no `divide-y` hairlines), **One Hover-Reveal Contract** for secondary row controls, portalled `useAnchoredPopoverPos` popovers that escape `CollapsiblePanel` scroll clipping, and `useRowFlyout` + `PopupTitleBar` + `CardActionRow` for rich hover/focus detail and actions.

## What Changes

### 1. Single-Row Plan Layout (`app/frontend/src/components/sidebar/plans-section.tsx`)

- Drop the second sub-row (`→ <workspace>` / `done` and dashed `Unbound` / `Bind / Create ▾`) and drop `divide-y divide-border/40` on the `<ul>` so plan rows sit flush like `BoardsSection` (`<ul className="flex flex-col">`).
- Each plan renders as a single full-bleed row (`data-testid="sidebar-plan-item-${plan.slug_id}"`) with `min-h-[24px] coarse:min-h-[36px]`, `group/plan relative`, and unified active/hover fill (`bg-bg-chrome-raised`) across the whole row.
- **Leading**: `◈` (`text-accent-green`, when `isBound`) or `◇` (`text-text-secondary`, when unbound), `aria-hidden="true"`, `shrink-0`. The glyph communicates bound vs. unbound without a separate `Unbound` badge (`sidebar-plan-unbound-*` is removed from the sidebar; Host Overview retains `host-plan-unbound-*`).
- **Middle**: `<a href="/plan/${encodeURIComponent(plan.slug_id)}">` (`aria-current={isActive ? "page" : undefined}`) with truncated plan title (`text-xs`, `font-semibold` when active, `font-medium` otherwise). Clicking calls `onOpenPlan(plan.slug_id)`.
- **Trailing (single compact slot, highest priority wins)**:
  - **Bound plans** (`isBound === true`):
    1. `needsYou > 0`: compact yellow pill button **`{needsYou}`** (`data-testid="sidebar-plan-needs-${plan.slug_id}"`, `aria-label="Plan Needs You (${needsYou})"`, `title="Open Clear Queue"`), clicking opens Clear Queue via `onOpenPlanQueue(plan.slug_id)`.
    2. Else `plan.error`: compact red **`!`** indicator (`data-testid="sidebar-plan-error-${plan.slug_id}"`, `aria-label={plan.error}`, `title={plan.error}`, `text-signal-red font-bold text-xs`), with full error text shown in the flyout card.
    3. Else `plan.plan_complete`: compact green **`✓`** indicator (`data-testid="sidebar-plan-complete-${plan.slug_id}"`, `aria-label="Plan Complete"`, `title="Plan Complete"`, `text-accent-green font-semibold text-xs`).
    4. Else `plan.counts`: quiet muted tabular **`{done}/{total}`** (`data-testid="sidebar-plan-progress-${plan.slug_id}"`, `text-[10.5px] font-mono text-text-secondary tabular-nums`, e.g., `11/12` — no `"done"` suffix).
  - **Unbound plans** (`isBound === false`):
    - When `needsYou > 0`: renders the compact yellow **`{needsYou}`** pill button (`data-testid="sidebar-plan-needs-${plan.slug_id}"`, `aria-label="Plan Needs You (${needsYou})"`) at rest in the trailing slot.
    - Quiet inline **`Bind ▾`** button (`data-testid="sidebar-plan-bind-${plan.slug_id}"`, `aria-expanded={bindOpen}`, `aria-label="Bind workspace for ${title}"`) follows the sidebar's **One Hover-Reveal Contract**:
      - On fine pointers: unreachable and invisible at rest (`pointer-events-none opacity-0`), revealed on row hover (`group-hover/plan:opacity-100 group-hover/plan:pointer-events-auto`), keyboard focus (`focus-visible:opacity-100 focus-visible:pointer-events-auto`), or while `bindOpen` is true (`opacity-100 pointer-events-auto`). Positioned as an edge overlay (`absolute right-0` when `needsYou === 0`, `absolute right-full mr-1` inside the trailing wrapper when `needsYou > 0`, with `bg-bg-chrome-raised` backing) so at rest the plan title retains full horizontal width with zero invisible reserved space.
      - On coarse pointers (`coarse:`): switches into normal flex flow (`coarse:static coarse:mr-0 coarse:translate-y-0 coarse:opacity-100 coarse:pointer-events-auto coarse:min-h-[36px]`) so it never overlaps the title, stays always reachable on touch (including when `needsYou > 0`), and causes zero horizontal overflow at 375 px.

### 2. Anchored / Portalled Bind Popover (`app/frontend/src/components/sidebar/plans-section.tsx`)

- Replace the inline row-expanding bind disclosure with a fixed-position portalled popover (`createPortal(..., document.body)`) using the existing `useAnchoredPopoverPos` helper from `app/frontend/src/components/sidebar/anchored-popover.tsx`, anchored to the plan row (`align="end"`, measured height on mount, `zIndex: 100`) so it is never clipped by `CollapsiblePanel`'s `overflow-y-auto` scroller.
- Preserve existing testids and behavior:
  - Popover container: `data-testid="sidebar-plan-bind-popover-${plan.slug_id}"`
  - Lists live non-`rk-daemon` workspaces (`Bind existing: ${ws.name}` → `bindPlan(plan.slug_id, ws.name)`, disabling buttons while binding, closing and toasting on success, keeping open and toasting error on failure) or `No live workspaces` when none exist.
  - `+ Create workspace` button (`data-testid="sidebar-plan-create-ws-${plan.slug_id}"`) → closes popover and calls `newSheet?.openNewSheet({ level: "workspace", bindPlanSlug: plan.slug_id })`.
  - Dismisses on `Escape` keydown or `pointerdown` outside both the anchor row and the portalled popover element.

### 3. Row-Hover Flyout Card (`app/frontend/src/components/sidebar/plans-section.tsx`, `app/frontend/src/components/sidebar/index.tsx`)

- Extract a dedicated `PlanRowItem` (and `PlanCardContent`) sub-component so each row owns its local `useRowFlyout` hook (per Sidebar § Render Performance — no lifted flyout state, card body mounts only while open).
- Wire `useRowFlyout({ suppressed: coarse || bindOpen, content: ({ close }) => <PlanCardContent ... /> })`:
  - Fine pointers: opens on whole-row hover / keyboard focus at the sidebar's right edge (`placement: "right"` via `useRowFlyout`).
  - Suppressed on coarse pointers (`coarse`) and while the row's Bind popover is open (`bindOpen` — popover-over-card precedence).
  - Dismisses on row link / pill click so clicks are never intercepted.
- `PlanCardContent` reuses `PopupTitleBar` + `PopupTitleBarSecondary` + `CardActionList` + `CardActionRow` with stroke SVGs from `sidebar/icons.tsx`:
  - **Title**: `<PopupTitleBar><PopupTitleBarSecondary>Plan · </PopupTitleBarSecondary>{title}</PopupTitleBar>` (full untruncated plan name).
  - **Facts line** (`data-testid="plan-flyout-facts"`):
    - Bound plans: `workspace: ${plan.workspaces.join(", ")}` plus ` · ${done}/${total} done` (when `plan.counts`), plus ` · ${needsYou} needs you` (when `needsYou > 0`), ` · complete` (when `plan.plan_complete`), or error text (`plan.error`, rendered in `text-signal-red`).
    - Unbound plans: `Unbound · Linear project` plus ` · ${done}/${total} done` (when `plan.counts` and total > 0), plus ` · ${needsYou} needs you` (when `needsYou > 0`), or `plan.error` (if present).
  - **Action rows** (`CardActionList`):
    - `Open DAG` (`testid="plan-flyout-open-dag"`, `PlansSectionIcon`) → closes card and calls `onOpenPlan(plan.slug_id)`.
    - `Clear Queue (${needsYou})` (`testid="plan-flyout-clear-queue"`, `ComposeIcon`, rendered when `needsYou > 0`) → closes card and calls `onOpenPlanQueue(plan.slug_id)`.
    - `Open workspace (${ws})` (`testid="plan-flyout-open-ws-${ws}"`, `PopOutIcon`, rendered for each workspace in `plan.workspaces` when `isBound` and `onOpenWorkspace` is provided) → closes card and calls `onOpenWorkspace(ws)`.
    - When unbound (`!isBound`):
      - `Bind workspace…` (`testid="plan-flyout-bind-action"`, `PlugIcon`) → close-then-open idiom (`close(); onOpenBindPopover(plan.slug_id)`).
      - `+ Create workspace` (`testid="plan-flyout-create-ws"`, `PlusIcon`) → closes card and calls `onCreateWorkspace(plan.slug_id)`.
- Thread `onOpenWorkspace={openServerOverview}` from `Sidebar` (`app/frontend/src/components/sidebar/index.tsx`) into `<PlansSection />`.

### 4. `CollapsiblePanel` Sizing (`app/frontend/src/components/sidebar/plans-section.tsx`)

- Change `PlansSection`'s `<CollapsiblePanel>` `defaultHeight` from `280` to `160` while keeping `minHeight={48}` and `autoHeightWhenUnset` enabled so the panel hugs its natural single-row height neatly when no manual height is stored.

### 5. Tests & PR Evidence

- **Unit tests** (`app/frontend/src/components/sidebar/plans-section.test.tsx`, `app/frontend/src/components/sidebar/index.core.test.tsx`):
  - Update expectations for single-row layout (no `→ <workspace>` sub-row, no `sidebar-plan-unbound-*` badge, compact `{needsYou}` pill text with `aria-label="Plan Needs You (${needsYou})"`, `{done}/{total}` progress without `"done"`, green `✓` for `plan_complete`, red `!` for `plan.error`).
  - Verify trailing slot priority (`needsYou > 0` > `error` > `plan_complete` > `counts`).
  - Verify One Hover-Reveal Contract classes on `Bind ▾` (`opacity-0`, `pointer-events-none`, `group-hover/plan:opacity-100`, `group-hover/plan:pointer-events-auto`, `focus-visible:opacity-100`, `focus-visible:pointer-events-auto`, `coarse:opacity-100`, `coarse:pointer-events-auto`) and stay-visible while open.
  - Verify portalled Bind popover renders outside the list in `document.body`, excludes `rk-daemon`, binds existing workspace, triggers `+ Create workspace` via `NewSheet`, toasts errors, and dismisses on Escape and outside pointerdown (while not dismissing on clicks inside the portalled popover).
  - Verify `PlanCardContent` / `useRowFlyout` opens on row hover/focus on fine pointers, displays title (`Plan · <name>`), facts line (bound, unbound, error, complete, needsYou), and executes action rows (`Open DAG`, `Clear Queue (N)`, `Open workspace (<ws>)`, `Bind workspace…` close-then-open, `+ Create workspace`), and stays suppressed on coarse pointers and while the Bind popover is open.
- **Playwright E2E tests** (`app/frontend/tests/e2e/plan-dag.spec.ts`):
  - Update existing desktop and 375 px mobile assertions to match the 1-row layout (compact `{needsYou}` pill, `{done}/{total}` progress, no `sidebar-plan-unbound-*`, row height ≤ 32 px on desktop fine pointers, single-row full-height active highlight).
  - Add E2E assertions verifying desktop row-hover flyout card facts + actions (`Open DAG`, `Clear Queue`, `Open workspace`, `Bind workspace…`) and portalled Bind popover without scroll clipping or 375 px horizontal overflow.
  - Update test intent JSDoc blocks per Constitution § Test Intent Comments.
- **PR Evidence (`just demo`)** (`app/frontend/tests/demo/plans-sidebar.demo.ts`):
  - Update `plans-sidebar.demo.ts` to showcase the single-row `PLANS` layout, desktop row-hover flyout card, portalled `Bind ▾` popover binding, and 375 px mobile drawer interaction; record desktop + mobile Before/After evidence via `just demo plans-sidebar --before`.

## Affected Memory

- `hexokit/ui/sidebar`: (modify) Update `§ Top-level PLANS Section & Workspace Header Plan Badge`, the `plans-section.tsx` file bullet, and the `PlansSection` Design Decision to document the 1-row layout, priority-ordered compact trailing slot, One Hover-Reveal `Bind ▾` with portalled `useAnchoredPopoverPos` popover, row-hover `PlanCardContent` flyout card, and `defaultHeight={160}`.

## Impact

- **Frontend source**: `app/frontend/src/components/sidebar/plans-section.tsx`, `app/frontend/src/components/sidebar/index.tsx`
- **Frontend unit tests**: `app/frontend/src/components/sidebar/plans-section.test.tsx`, `app/frontend/src/components/sidebar/index.core.test.tsx`
- **Frontend E2E & demo**: `app/frontend/tests/e2e/plan-dag.spec.ts`, `app/frontend/tests/demo/plans-sidebar.demo.ts`
- **Memory**: `docs/memory/hexokit/ui/sidebar.md`
- **No backend, API, route, or desktop-shell changes.**

## Open Questions

None — requirements and existing HexoKit sidebar patterns specify all behaviors clearly.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Reuse `useRowFlyout`, `PopupTitleBar`, `CardActionList`, `CardActionRow`, and `useAnchoredPopoverPos` from sibling sidebar modules | Prompt explicitly specifies reusing existing sidebar flyout/popover patterns; Constitution & `code-quality.md` mandate reusing existing utilities | S:95 R:95 A:95 D:95 |
| 2 | Certain | Drop `sidebar-plan-unbound-${slug}` from `PlansSection` while keeping `host-plan-unbound-${slug}` on Host Overview | Prompt states `◇` glyph communicates unbound without a sub-row or `Unbound` badge; Host Overview is out of scope | S:95 R:90 A:95 D:95 |
| 3 | Confident | On unbound plans with `needsYou > 0`, show compact `{needsYou}` pill at rest and hover-reveal `Bind ▾` to its left on fine pointers (`coarse:static` inline beside it on touch) | Ensures unbound plans with pending HITL items (exercised in existing e2e/demo fixtures) remain bindable on both desktop and 375 px mobile without adding a second row or crowding rest state | S:80 R:90 A:90 D:80 |
| 4 | Confident | Wire `Open workspace (<ws>)` in the flyout card to `openServerOverview` from `Sidebar` (`onOpenWorkspace?: (ws: string) => void`), rendering one row per bound workspace | Matches `Sidebar`'s workspace-overview navigation pattern and cleanly handles plans bound to one or more workspaces | S:80 R:95 A:90 D:85 |
| 5 | Confident | Use `sidebar/icons.tsx` stroke SVGs (`PlansSectionIcon`, `ComposeIcon`, `PopOutIcon`, `PlugIcon`, `PlusIcon`) for flyout card action rows | Matches Sidebar Row Icon System (stroke SVG only, 24-unit viewBox, 13px default) with zero new icon definitions needed | S:85 R:95 A:95 D:90 |
| 6 | Certain | Update `defaultHeight` on `PlansSection`'s `CollapsiblePanel` from `280` to `160` with `autoHeightWhenUnset` kept | Explicitly specified in prompt; preserves natural-height hugging when no manual height is stored | S:95 R:95 A:95 D:95 |

6 assumptions (3 certain, 3 confident, 0 tentative, 0 unresolved).
