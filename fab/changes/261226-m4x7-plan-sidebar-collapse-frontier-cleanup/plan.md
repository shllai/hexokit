# Plan: `/plan/$id` Sidebar-Collapse Fix, Frontier Strip Option A & Plan Header Cleanup

**Change**: 261226-m4x7-plan-sidebar-collapse-frontier-cleanup
**Intake**: `intake.md`

## Requirements

### Plan UI: Shell Grid Area & Sidebar Collapse

#### R1: Explicit Content Grid Area on `/plan/$id`
`<main>` rendered inside `<Shell>` by `PlanPage` (`app/frontend/src/components/plan/plan-page.tsx`) MUST set `style={{ gridArea: "content" }}` so it always occupies the `1fr` `content` track on desktop even when the sidebar collapses and `<aside style={{ gridArea: "sidebar" }}>` unmounts from the `0px` column 1.

- **GIVEN** a desktop viewport (`1280×800`) viewing `/plan/$id` with the sidebar open
- **WHEN** the user collapses the sidebar (via top-bar toggle or `Cmd+B`)
- **THEN** `<main>`, `[data-testid="dag-viewport"]`, and `[data-testid="issue-inspector"]` remain visible with non-zero bounding box widths
- **AND** `<main>` and `[data-testid="dag-viewport"]` expand horizontally to fill the space freed by the collapsed sidebar
- **WHEN** the user re-expands the sidebar
- **THEN** `<main>`, `[data-testid="dag-viewport"]`, and `[data-testid="issue-inspector"]` remain visible and shrink back to accommodate the sidebar

### Plan UI: Frontier Filter Strip (Option A)

#### R2: Semantic Tiered Frontier Strip with Zero-Count Disclosure
The Frontier Filter Strip (`[data-testid="frontier-strip"]`) in `PlanPage` MUST organize lifecycle status filter chips using Option A:

1. Exclude `CONTAINER` from the status filter chips (preserving `DagCanvas` behavior where matching sub-issues keep their parent `CONTAINER` frame visible, and keeping `PLAN_BUCKETS_ORDER` / `BUCKET_META` intact for all 10 buckets).
2. Group the 9 remaining status buckets into 3 semantic tiers (`FRONTIER_FILTER_GROUPS` in `app/frontend/src/components/plan/plan-buckets.ts`):
   - **Active**: `HITL_ACTIONABLE` (`Needs You`), `AI_RUNNING` (`Running`), `IN_REVIEW` (`In Review`), `AI_READY` (`AI Ready`)
   - **Queued**: `WAITING_CAPACITY` (`Wait Cap`), `BLOCKED` (`Blocked`), `BACKLOG` (`Backlog`)
   - **Terminal**: `DONE` (`Done`), `CANCELED` (`Canceled`)
3. Render subtle vertical hairline dividers (`border-l border-border`, `data-testid="frontier-group-divider"`) strictly between adjacent non-empty visible groups — never leading, trailing, or doubled.
4. Hide zero-count buckets by default behind a compact `+N empty` toggle button (`data-testid="frontier-empty-toggle"`, `aria-expanded`) so only `All` and non-zero buckets (plus the currently selected `filterBucket`, even if its count drops to `0`) render at rest. Clicking the toggle reveals the zero-count buckets inline in their proper semantic tiers and changes the toggle to collapse them back (`aria-expanded="true"`).
5. Preserve `data-testid="bucket-chip-${bk}"` and `aria-pressed` on every rendered status chip and fit `All <total>` + visible grouped chips + empty toggle + right-aligned `[data-testid="plan-capacity-pill"]` cleanly on a single row at desktop width (`1280px`).

- **GIVEN** a plan at `1280×800` with issues in `HITL_ACTIONABLE`, `AI_RUNNING`, and `DONE`, and zero issues in the remaining 6 status buckets (plus a `CONTAINER` parent issue)
- **WHEN** `/plan/$id` renders at rest
- **THEN** `bucket-chip-CONTAINER` is not rendered
- **AND** only `All`, `bucket-chip-HITL_ACTIONABLE`, `bucket-chip-AI_RUNNING`, `bucket-chip-DONE`, one vertical divider (between Active and Terminal, since Queued has no visible chips), and `+6 empty` (`aria-expanded="false"`) render alongside `plan-capacity-pill` on a single horizontal row
- **WHEN** the user clicks `+6 empty`
- **THEN** all 6 zero-count status chips appear inline in their semantic tiers with 2 dividers (Active | Queued | Terminal), and the toggle updates to `aria-expanded="true"`
- **WHEN** the user selects a zero-count chip (or a selected chip's count drops to `0`) and collapses empty chips
- **THEN** the selected chip remains rendered while the other zero-count chips hide

### Plan UI: Plan Header Cleanup

#### R3: Compact Plan Header & Quiet Zero-Count `Needs You`
`[data-testid="plan-header"]` in `PlanPage` (and its mobile twin `[data-testid="mobile-plan-pill"]` in `MobilePlanView`) MUST keep header chrome compact and scannable:

1. Workspace link chips MUST NOT display the raw internal tmux option name `@rk_srv_plan_project · ` inline; each chip displays a clean workspace label (`⊞ <ws>`, `data-testid="plan-workspace-chip-<ws>"`) linking to `/$server` with a tooltip naming the binding (`Bound workspace <ws> (@rk_srv_plan_project)`).
2. Remove the redundant `Plan: <project name>` heading inside `[data-testid="plan-header"]` on desktop (the persistent TopBar center heading already renders `Plan: <project name>`).
3. Render `Needs You (0)` on `[data-testid="plan-header-needs-you"]` and `[data-testid="mobile-plan-pill"]` in a quiet neutral style (`border-border text-text-secondary`), reserving the yellow accent (`border-signal-yellow text-signal-yellow`) strictly for `needsYouCount > 0`.

- **GIVEN** a bound plan loaded on desktop `/plan/$id`
- **WHEN** `[data-testid="plan-header"]` renders
- **THEN** no inline text `@rk_srv_plan_project` appears and no duplicate `Plan:` heading appears inside `plan-header`
- **AND** the workspace link chip shows `⊞ <ws>` with `title` referencing `@rk_srv_plan_project`
- **AND** when `clear_queue.length === 0`, `plan-header-needs-you` (and mobile `mobile-plan-pill`) uses neutral styling (`border-border text-text-secondary`) rather than `border-accent-green`

### Design Decisions

#### Option A Semantic Tiers + Zero-Count Folding for Frontier Strip
**Decision**: Drop `CONTAINER` from `[data-testid="frontier-strip"]`, group the 9 status buckets into Active / Queued / Terminal tiers separated by hairline dividers rendered only between non-empty visible groups, and hide zero-count buckets behind a `+N empty` (`aria-expanded`) toggle while always pinning the active `filterBucket`.
**Why**: Keeps the filter strip scannable and single-row at 1280px alongside `plan-capacity-pill` on realistic plans where most buckets are empty, while keeping all 9 lifecycle filters one click away and preserving `DagCanvas`'s automatic parent `CONTAINER` frame visibility.
**Rejected**: Keeping all 11 flat peer chips always visible (wraps `plan-capacity-pill` onto a second row and buries active counts under zero-count noise) or moving empty buckets into a separate dropdown menu (extra popover chrome and breaks inline semantic tier scanning).
*Introduced by*: 261226-m4x7-plan-sidebar-collapse-frontier-cleanup

## Tasks

### Phase 2: Core Implementation

- [x] T001 Add `FRONTIER_FILTER_GROUPS` semantic tier definitions (`Active`, `Queued`, `Terminal`, excluding `CONTAINER`) in `app/frontend/src/components/plan/plan-buckets.ts` while keeping `PLAN_BUCKETS_ORDER` and `BUCKET_META` intact <!-- R2 -->
- [x] T002 Fix `<main style={{ gridArea: "content" }}>`, implement the Option A grouped Frontier Filter Strip (`+N empty` disclosure, hairline dividers between non-empty visible groups, single-row 1280px fit), and clean up `plan-header` + neutral `Needs You (0)` in `app/frontend/src/components/plan/plan-page.tsx` and `app/frontend/src/components/plan/mobile-plan-view.tsx` <!-- R1, R2, R3 -->

### Phase 3: Verification & Demo

- [x] T003 Update and expand Vitest unit tests in `app/frontend/src/components/plan/plan-page.test.tsx` covering `gridArea: "content"`, 3 semantic tiers + dividers, excluded `CONTAINER` chip, `+N empty` expand/collapse + selected zero-count persistence, clean workspace chip + tooltip, removed duplicate `Plan:` heading, and neutral `Needs You (0)` on desktop and mobile <!-- R1, R2, R3 -->
- [x] T004 Update and expand Playwright E2E tests in `app/frontend/tests/e2e/plan-dag.spec.ts` (including sidebar collapse/re-expand bounding-width check, Option A strip + `+N empty` toggle + single-row 1280px assertion, and header cleanup) and update `app/frontend/tests/demo/plan-dag.demo.ts` (with `Proves:`/`Steps:` JSDoc intent comments) <!-- R1, R2, R3 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `<main>` in `app/frontend/src/components/plan/plan-page.tsx` sets `style={{ gridArea: "content" }}` and remains visible with expanded bounding width when the sidebar collapses on desktop `/plan/$id`
- [x] A-002 R2: `FRONTIER_FILTER_GROUPS` in `app/frontend/src/components/plan/plan-buckets.ts` defines Active (`HITL_ACTIONABLE`, `AI_RUNNING`, `IN_REVIEW`, `AI_READY`), Queued (`WAITING_CAPACITY`, `BLOCKED`, `BACKLOG`), and Terminal (`DONE`, `CANCELED`), excluding `CONTAINER`
- [x] A-003 R2: `[data-testid="frontier-strip"]` renders no `bucket-chip-CONTAINER`, places hairline dividers (`border-l border-border`) only between non-empty visible groups, hides zero-count buckets behind `[data-testid="frontier-empty-toggle"]` (`aria-expanded`), and fits on a single row with `[data-testid="plan-capacity-pill"]` at `1280px`
- [x] A-004 R3: `[data-testid="plan-header"]` renders clean workspace link chips (`⊞ <ws>` with `@rk_srv_plan_project` only in tooltip), omits the duplicate desktop `Plan: <project name>` heading, and styles `Needs You (0)` neutrally (`border-border text-text-secondary`) on both desktop (`plan-header-needs-you`) and mobile (`mobile-plan-pill`)

### Behavioral Correctness

- [x] A-005 R1: Collapsing and re-expanding the sidebar on `/plan/$id` keeps `<main>`, `[data-testid="dag-viewport"]`, and `[data-testid="issue-inspector"]` visible with non-zero bounding width and expands `<main>`/`dag-viewport` when collapsed
- [x] A-006 R2: Clicking `+N empty` reveals zero-count chips inline in their proper semantic tiers (`aria-expanded="true"`), clicking again collapses them, and filtering by a sub-issue bucket still keeps its parent `CONTAINER` frame visible in `DagCanvas`

### Removal Verification

- [x] A-007 R2: `data-testid="bucket-chip-CONTAINER"` is never rendered in `[data-testid="frontier-strip"]`
- [x] A-008 R3: Inline `@rk_srv_plan_project · ` text and duplicate `Plan:` heading are absent from `[data-testid="plan-header"]`

### Scenario Coverage

- [x] A-009 R1, R2, R3: Unit tests in `plan-page.test.tsx` and Playwright E2E tests in `plan-dag.spec.ts` exercise sidebar collapse/expand, Option A tier grouping & `+N empty` disclosure, single-row 1280px layout, and header/zero-count cleanup, and pass via `just test-frontend` and `just test-e2e`

### Edge Cases & Error Handling

- [x] A-010 R2: When the currently selected `filterBucket` has count `0` (either selected while expanded then collapsed, or count drops to `0` after refetch), that chip stays visible and active, and when zero-count buckets equal `0` no empty toggle button renders

### Code Quality

- [x] A-011 Pattern consistency: Changes follow existing Tailwind/control primitives, TypeScript type narrowing without unsafe `as` casts, and Constitution § Test Intent Comments (`Proves:` + `Steps:` JSDoc) on every added/modified Playwright `test()`
- [x] A-012 No unnecessary duplication: Existing `BUCKET_META`, `computeBucketCounts`, and `controlClass` utilities are reused without duplicating bucket metadata or layout constants

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/frontend/src/components/plan/plan-buckets.ts:3` (`export` on `PLAN_BUCKETS_ORDER`) — no external callers remain after `plan-page.tsx` switched to `FRONTIER_FILTER_GROUPS`; still used internally to seed `VALID_BUCKETS` (kept exported per R2).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | 4 tasks (T001–T004) placing this run in the LIGHT lane (≤ 5 tasks) | Natural decomposition by file responsibility (bucket defs, page/mobile UI, unit tests, E2E/demo); light lane runs apply, hydrate, and ship inline with dispatched pane review | S:95 R:95 A:98 D:95 |
| 2 | Confident | Use `flex-nowrap` with compact chip padding (`px-1.5 py-0.5 text-[10.5px]`) on `frontier-strip` at `lg+` (or `flex-wrap` with tight chips that never wrap at `1280px` even with all 9 non-zero buckets) | Ensures all 9 chips + `All` + 2 dividers + `plan-capacity-pill` stay on one single horizontal row at `1280px` even when every bucket is non-zero (as in the 10-bucket E2E fixture) | S:85 R:95 A:92 D:85 |

2 assumptions (1 certain, 1 confident, 0 tentative).
