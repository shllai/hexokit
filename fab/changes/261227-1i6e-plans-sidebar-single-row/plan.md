# Plan: Compact Sidebar PLANS Section to 1 Row per Plan + Row-Hover Flyout Card

**Change**: 261227-1i6e-plans-sidebar-single-row
**Intake**: `intake.md`

## Requirements

### Sidebar: Single-Row `PLANS` Section & Flyout Card

#### R1: Single-Row Plan Layout & Panel Sizing
`PlansSection` (`app/frontend/src/components/sidebar/plans-section.tsx`) MUST render each plan as a single full-bleed row (`data-testid="sidebar-plan-item-${plan.slug_id}"`, `min-h-[24px] coarse:min-h-[36px]`) inside a hairline-free `<ul className="flex flex-col">` (no `divide-y` dividers, no second sub-row, and no `sidebar-plan-unbound-*` badge). Leading glyph MUST be `◈` (`text-accent-green`) for bound plans (`plan.workspaces.length > 0`) and `◇` (`text-text-secondary`) for unbound plans. Middle link `<a href="/plan/${encodeURIComponent(plan.slug_id)}">` MUST truncate the plan title (`text-xs`, `font-semibold` when `isActive`, `font-medium` otherwise), set `aria-current="page"` when active, and apply full single-row active/hover fill (`bg-bg-chrome-raised`). `PlansSection`'s `<CollapsiblePanel>` MUST use `defaultHeight={160}` while keeping `minHeight={48}` and `autoHeightWhenUnset`.

- **GIVEN** `PlansSection` renders bound and unbound plans with one plan active
- **WHEN** the user views the sidebar on desktop (fine pointer) or mobile (coarse pointer)
- **THEN** each plan occupies a single row (~24 px fine / ~36 px coarse) with no `divide-y` hairlines, no `→ <workspace>` sub-row, and no `sidebar-plan-unbound-*` badge
- **AND** the active plan's `bg-bg-chrome-raised` fill covers the entire row.

#### R2: Priority-Ordered Compact Trailing Slot
Each plan row MUST render a compact trailing slot where highest priority wins:
1. When `needsYou > 0` (bound or unbound): compact yellow pill button **`{needsYou}`** (`data-testid="sidebar-plan-needs-${plan.slug_id}"`, `aria-label="Plan Needs You (${needsYou})"`, `title="Open Clear Queue"`), clicking calls `onOpenPlanQueue(plan.slug_id)` without triggering row navigation. Zero `(0)` pills MUST NEVER render.
2. Else when bound and `plan.error`: compact red **`!`** indicator (`data-testid="sidebar-plan-error-${plan.slug_id}"`, `aria-label={plan.error}`).
3. Else when bound and `plan.plan_complete`: compact green **`✓`** indicator (`data-testid="sidebar-plan-complete-${plan.slug_id}"`, `aria-label="Plan Complete"`).
4. Else when bound and `plan.counts`: quiet muted tabular **`{done}/{total}`** (`data-testid="sidebar-plan-progress-${plan.slug_id}"`, no `"done"` suffix).

- **GIVEN** bound plans covering `needsYou > 0`, `error`, `plan_complete`, and normal `counts` states
- **WHEN** `PlansSection` renders
- **THEN** each row displays only the single highest-priority compact trailing indicator (`{needsYou}` > `!` > `✓` > `{done}/{total}`)
- **AND** clicking `{needsYou}` opens Clear Queue via `onOpenPlanQueue`.

#### R3: One Hover-Reveal `Bind ▾` & Portalled Anchored Popover
Unbound plan rows (`!isBound`) MUST expose a quiet inline **`Bind ▾`** button (`data-testid="sidebar-plan-bind-${plan.slug_id}"`, `aria-expanded={bindOpen}`) following the sidebar's One Hover-Reveal Contract: unreachable and invisible at rest on fine pointers (`opacity-0 pointer-events-none`), revealed on row hover (`group-hover/plan:opacity-100 group-hover/plan:pointer-events-auto`), keyboard focus (`focus-visible:opacity-100 focus-visible:pointer-events-auto`), or while open (`bindOpen`), and always visible and reachable on coarse pointers (`coarse:static coarse:opacity-100 coarse:pointer-events-auto coarse:min-h-[36px]`) including when the unbound plan also has `needsYou > 0`. Clicking `Bind ▾` MUST open a portalled fixed-position popover (`createPortal(..., document.body)` placed with `useAnchoredPopoverPos` from `anchored-popover.tsx`, `data-testid="sidebar-plan-bind-popover-${plan.slug_id}"`) listing non-daemon workspaces (`Bind existing: ${ws.name}` → `bindPlan`) and `+ Create workspace` (`data-testid="sidebar-plan-create-ws-${plan.slug_id}"` → `openNewSheet({ level: "workspace", bindPlanSlug })`), dismissing on `Escape` or outside `pointerdown` without clipping inside `CollapsiblePanel`.

- **GIVEN** an unbound plan row inside `PlansSection`
- **WHEN** the user hovers/focuses the row on desktop (or views on mobile) and clicks `Bind ▾`
- **THEN** the portalled popover opens in `document.body` aligned to the row without scroll clipping, excludes `rk-daemon`, binds an existing workspace (disabling while in flight, toasting success or error, staying open on error), or opens `NewSheet` with `bindPlanSlug`
- **AND** `Escape` or clicking outside both row and popover closes it.

#### R4: Row-Hover Flyout Card (`useRowFlyout` + `PopupTitleBar` + `CardActionRow`)
Each plan row MUST host a row-local `useRowFlyout` card (`suppressed: coarse || bindOpen`) opening on fine-pointer hover/focus at the sidebar's right edge with:
- Title: `PopupTitleBar` reading `Plan · <full untruncated name>` (`PopupTitleBarSecondary` on `Plan · `).
- Facts line (`data-testid="plan-flyout-facts"`): bound plans display `workspace: <workspaces>` with optional `· <done>/<total> done`, `· <N> needs you`, `· complete`, or red error text; unbound plans display `Unbound · Linear project` with optional counts / `needs you` / error.
- Action rows (`CardActionList` + `CardActionRow` using `sidebar/icons.tsx` stroke SVGs): `Open DAG` (`plan-flyout-open-dag`), `Clear Queue (<N>)` (`plan-flyout-clear-queue`, when `needsYou > 0`), `Open workspace (<ws>)` (`plan-flyout-open-ws-<ws>`, when bound and `onOpenWorkspace` is provided, wired to `openServerOverview` in `sidebar/index.tsx`), and `Bind workspace…` (`plan-flyout-bind-action`, close-then-open into the portalled Bind popover) + `+ Create workspace` (`plan-flyout-create-ws`) when unbound.

- **GIVEN** a desktop fine-pointer user hovers or focuses a bound or unbound plan row while its bind popover is closed
- **WHEN** the flyout card opens at the sidebar's right edge
- **THEN** it shows the full untruncated `Plan · <name>` title, accurate facts line, and working action rows
- **AND** opening the Bind popover suppresses the flyout card (and coarse pointers suppress hover flyouts).

#### R5: Automated Tests & PR Evidence Parity
Colocated unit tests (`plans-section.test.tsx`, `index.core.test.tsx`), Playwright E2E tests (`plan-dag.spec.ts`, desktop + 375 px mobile with updated JSDoc intent comments), and the PR-evidence demo spec (`plans-sidebar.demo.ts`) MUST cover the 1-row layout, trailing slot priorities, hover-reveal `Bind ▾` + portalled popover, flyout card facts/actions, and zero horizontal overflow on 375 px mobile.

- **GIVEN** the updated frontend unit, E2E, and demo test suites
- **WHEN** run via `just test-frontend`, `just test-e2e "plan-dag"`, and `just demo plans-sidebar --before`
- **THEN** all tests pass on desktop and 375 px mobile with zero horizontal page overflow.

### Non-Goals

- Changing `HostOverviewPage`'s `host-plans-section` tiles or `host-plan-unbound-*` badges — Host Overview is a separate tile grid, not a compact sidebar list.
- Backend API or SSE payload changes — all required fields (`name`, `slug_id`, `workspaces`, `counts`, `error`, `plan_complete`) already exist on `PlanRow`.

### Design Decisions

#### Single-Row `PLANS` Layout with Row-Hover Flyout Card and Portalled Bind Popover
**Decision**: Collapse each `PlansSection` entry to one full-bleed ~24 px fine / ~36 px coarse row with a priority-ordered trailing indicator, move secondary metadata (workspace name, full error, `done/total done`) and actions (`Open DAG`, `Clear Queue`, `Open workspace`, `Bind workspace…`, `+ Create workspace`) into a `useRowFlyout` card, and portal the `Bind ▾` workspace picker to `document.body` via `useAnchoredPopoverPos`.
**Why**: Restores single-row visual rhythm matching `BOARDS` and `WORK`, gives active plan selection a unified full-row `bg-bg-chrome-raised` highlight, preserves title room in ~220 px sidebars, and prevents bind menus from clipping inside `CollapsiblePanel`'s `overflow-y-auto` scroller (with `defaultHeight={160}`).
**Rejected**: Keeping the 2-row block with inline expanding bind disclosure (doubles height, splits active highlight across two rows, clips inside constrained panel heights).
*Introduced by*: 261227-1i6e-plans-sidebar-single-row

### Deprecated Requirements

#### Two-Row `PlansSection` Sub-Row & Inline Bind Disclosure
**Reason**: Replaced by the single-row layout, row-hover flyout card, and portalled anchored bind popover.
**Migration**: Workspace/progress details live in the row-hover flyout card and compact trailing slot; unbound status is signaled by the hollow `◇` glyph (`sidebar-plan-unbound-*` removed from sidebar, retained on Host Overview as `host-plan-unbound-*`).

## Tasks

### Phase 1: Core Implementation

- [x] T001 Refactor `app/frontend/src/components/sidebar/plans-section.tsx` into single-row `PlanRowItem` rows (no `divide-y`, no Row 2, `defaultHeight={160}`), priority-ordered compact trailing slot (`{needsYou}` > `!` > `✓` > `{done}/{total}`), One Hover-Reveal `Bind ▾` button with portalled `useAnchoredPopoverPos` bind popover, and `PlanCardContent` row-hover flyout card via `useRowFlyout` <!-- R1, R2, R3, R4 -->
- [x] T002 Wire `onOpenWorkspace={openServerOverview}` into `<PlansSection />` in `app/frontend/src/components/sidebar/index.tsx` <!-- R4 -->

### Phase 2: Verification & Demo

- [x] T003 Update and expand unit tests in `app/frontend/src/components/sidebar/plans-section.test.tsx` and `app/frontend/src/components/sidebar/index.core.test.tsx` for 1-row layout, trailing priority, One Hover-Reveal contract, portalled bind popover, and flyout card facts/actions/suppression <!-- R5 -->
- [x] T004 Update and expand desktop + 375 px mobile Playwright E2E tests and JSDoc intent comments in `app/frontend/tests/e2e/plan-dag.spec.ts` <!-- R5 -->
- [x] T005 Update `app/frontend/tests/demo/plans-sidebar.demo.ts` to showcase the single-row `PLANS` layout, desktop flyout card, portalled bind popover, and 375 px mobile drawer <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: Each plan in `PlansSection` renders as a single full-bleed row (`min-h-[24px] coarse:min-h-[36px]`, no `divide-y` hairlines, full-row active/hover `bg-bg-chrome-raised` fill) with `◈`/`◇` glyph and truncated title, and `<CollapsiblePanel>` uses `defaultHeight={160}` with `autoHeightWhenUnset`.
- [x] A-002 R2: Trailing slot follows strict priority (`{needsYou}` compact yellow pill > red `!` error > green `✓` complete > muted tabular `{done}/{total}`), with `aria-label="Plan Needs You (${needsYou})"` and zero `(0)` pills.
- [x] A-003 R3: Unbound rows render `Bind ▾` (`sidebar-plan-bind-${slug}`) obeying the One Hover-Reveal Contract on fine pointers and always reachable on coarse pointers (even when `needsYou > 0`), opening a `document.body`-portalled `useAnchoredPopoverPos` popover (`sidebar-plan-bind-popover-${slug}`) with existing-workspace binding and `+ Create workspace`.
- [x] A-004 R4: Fine-pointer row hover/focus opens a `useRowFlyout` card (`PopupTitleBar` `Plan · <name>`, `plan-flyout-facts`, and `CardActionRow`s for `Open DAG`, `Clear Queue`, `Open workspace`, `Bind workspace…`, `+ Create workspace`), suppressed on coarse pointers and while the Bind popover is open.

### Behavioral Correctness

- [x] A-005 R2: Clicking the compact `{needsYou}` pill opens Clear Queue without triggering row link navigation.
- [x] A-006 R3: Portalled Bind popover stays open and toasts error on `bindPlan` rejection, closes and toasts info on success, disables actions while in flight, and dismisses on `Escape` and outside `pointerdown` without dismissing on clicks inside the portal.
- [x] A-007 R4: Clicking `Bind workspace…` in the flyout card closes the flyout card before opening the portalled Bind popover (close-then-open idiom), and `Open workspace (<ws>)` calls `openServerOverview(ws)`.

### Removal Verification

- [x] A-008 R1: Row 2 (`→ <workspace>`, `done` suffix, `sidebar-plan-unbound-*` badge) and `divide-y divide-border/40` are removed from `plans-section.tsx` while Host Overview's `host-plan-unbound-*` remains intact.

### Scenario Coverage

- [x] A-009 R5: Unit tests (`just test-frontend` on `plans-section.test.tsx` and `index.core.test.tsx`) and Playwright E2E tests (`just test-e2e "plan-dag"`, desktop + 375 px mobile) pass with updated JSDoc intent comments.
- [x] A-010 R5: `plans-sidebar.demo.ts` runs cleanly under `just demo plans-sidebar` on desktop and mobile with zero horizontal overflow at 375 px.

### Edge Cases & Error Handling

- [x] A-011 R3: Unbound plan with `needsYou > 0` keeps both `{needsYou}` and `Bind ▾` reachable on desktop (via hover-reveal) and 375 px mobile (inline `coarse:static`) without overlapping text or causing horizontal overflow.
- [x] A-012 R4: Bound plan with `plan.error` shows red `!` on the row and full error text inside the flyout card facts line.

### Code Quality

- [x] A-013 Pattern consistency: Reuses `useRowFlyout`, `PopupTitleBar`, `CardActionList`, `CardActionRow`, `useAnchoredPopoverPos`, and `sidebar/icons.tsx` stroke SVGs without duplicating utilities or adding type-assertion casts.
- [x] A-014 Component modularity: `PlansSection`, `PlanRowItem`, `PlanCardContent`, and `AnchoredPlanBindPopover` remain focused without god functions or comment narration.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Reuse `useRowFlyout`, `PopupTitleBar`, `CardActionList`, `CardActionRow`, `useAnchoredPopoverPos`, and `sidebar/icons.tsx` SVGs | Mirrors sibling sidebar cards (`server-card.tsx`, `work-filter-bar.tsx`, `anchored-popover.tsx`) and project code-quality principles | S:95 R:95 A:95 D:95 |
| 2 | Confident | Position `Bind ▾` with `absolute right-0` (or `right-full mr-1` when `needsYou > 0`) on fine pointers and `coarse:static` on touch | Preserves 100% rest-state title width on fine pointers while keeping `Bind ▾` inline and non-overlapping on 375 px touch drawers | S:85 R:90 A:90 D:85 |
| 3 | Confident | Anchor portalled Bind popover to the plan row (`align="end"`, width `216`, measured height) with outside-click check covering both row and portal wrapper refs | Prevents `CollapsiblePanel` scroll clipping and prevents clicks inside the portalled popover from triggering the outside-click dismiss handler | S:85 R:95 A:95 D:90 |

3 assumptions (1 certain, 2 confident, 0 tentative).

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Deferred Findings

- should-fix — `app/frontend/src/components/sidebar/plans-section.tsx:366-418` — Clicking an unbound row's plan link (`<a>`) or `{needsYou}` pill while that row's portalled Bind popover is open does not close the popover because both targets sit inside `rowAnchorRef` (`anchorRef.current?.contains(target)` is true), leaving the `zIndex: 100` popover floating above `/plan/$id` or `ClearQueueDrawer` (`z-40`) until `Escape` or another outside click; call `onCloseBindPopover()` in those `onClick` handlers or narrow the `pointerdown` exemption to the `Bind ▾` trigger ref.
- should-fix — `app/frontend/src/components/sidebar/plans-section.tsx:163-267` — `AnchoredPlanBindPopover` portals to `document.body` without moving focus into the popover on mount (unlike sibling portalled popovers `SwatchPopover` and `AgentPresetChooser`), so pressing `Tab` after opening via keyboard moves to the next sidebar row rather than into the workspace bind buttons.
