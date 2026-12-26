# Plan: Hide Canceled Issues Behind Show Canceled Toggle in /plan/$id

**Change**: 261226-thob-plan-hide-canceled-toggle
**Intake**: `intake.md`

## Requirements

### Plan Machine: Canceled Issue Visibility in /plan/$id

#### R1: Pure Visibility Filter & DAG Layout Compaction
`filterVisiblePlanIssues(issues, showCanceled)` and `computeDagLayout(issues, policy, options)` in `app/frontend/src/components/plan/dag-layout.ts` MUST filter `CANCELED` issues (`normalizeBucket(issue) === "CANCELED"`) when `showCanceled` is `false` while preserving fail-closed safety and clean wave compaction:
- Any `CANCELED` issue referenced in `blocked_by` or `canceled_blockers` of an open non-terminal issue (`normalizeBucket !== "DONE"` and `normalizeBucket !== "CANCELED"`, and `canonical_state` not `"Done"`, `"Canceled"`, or `"Duplicate"`) MUST remain visible.
- Any `CANCELED` issue that blocks nothing, or only blocks `DONE` / `CANCELED` issues, MUST be excluded.
- Any `CONTAINER` parent that has sub-issues in `issues` whose sub-issues are ALL excluded MUST also be excluded so no empty container frame remains; containers with at least one visible child (or 0 children in `issues`) MUST remain visible with `doneCount`/`totalCount` reflecting visible children.
- `computeDagLayout` MUST default `options?.showCanceled` to `true` when omitted so direct callers remain backward-compatible, and when `showCanceled` is `false` MUST compute waves, container bounds, and SVG edges strictly over the visible issues so waves compact without empty gaps or dangling edges.

- **GIVEN** a plan graph with unlinked `CANCELED` issue `SHL-19`, a `CANCELED` blocker `SHL-1` blocking only `DONE` issue `SHL-2`, a `CONTAINER` `SHL-30` whose only child `SHL-31` is `CANCELED`, and a fail-closed `CANCELED` gate `SHL-18` blocking open `HITL_ACTIONABLE` issue `SHL-17`
- **WHEN** `computeDagLayout(issues, policy, { showCanceled: false })` runs
- **THEN** `SHL-19`, `SHL-1`, `SHL-30`, and `SHL-31` are excluded from `nodes` and `containers`
- **AND** `SHL-2` compacts to Wave 0 with no dangling edge from `SHL-1`
- **AND** `SHL-18` remains visible with its red dashed `canceled` edge to `SHL-17`

#### R2: Desktop `/plan/$id` Ephemeral Toggle, Frontier Strip & Empty State
`PlanPageContent` (`app/frontend/src/components/plan/plan-page.tsx`) MUST hold `showCanceled` as ephemeral React state defaulting to `false` (no localStorage, URL parameter, or settings registry key — Constitution IV) and render a compact `Show canceled (N)` toggle button (`data-testid="frontier-show-canceled-toggle"`, `aria-pressed={showCanceled}`, styled via `controlClass({ variant: "toggle", ... })`) in `[data-testid="frontier-strip"]` whenever `counts.CANCELED > 0` (`N = counts.CANCELED`). The toggle MUST be omitted when `counts.CANCELED === 0`. The `All` chip MUST display `visibleIssues.length`, and at `1280x800` desktop width with all 9 buckets populated `[data-testid="frontier-strip"]` MUST keep `All`, bucket chips, `Show canceled (N)`, and `[data-testid="plan-capacity-pill"]` aligned on a single row (`Math.abs(capBox.y - allBox.y) < 10`). When all issues in a plan are hidden canceled issues, `DagCanvas` (`app/frontend/src/components/plan/dag-canvas.tsx`) MUST display an informative empty state directing the user to enable `Show canceled`.

- **GIVEN** a plan loaded on `/plan/$id` with 1 unlinked `CANCELED` issue (`SHL-19`) and open non-canceled issues
- **WHEN** the page initially renders on desktop (`1280x800`)
- **THEN** `dag-node-SHL-19` is not rendered, `frontier-show-canceled-toggle` displays `Show canceled (1)` with `aria-pressed="false"`, and `All` and `plan-capacity-pill` sit on the same row
- **WHEN** the user clicks `frontier-show-canceled-toggle`
- **THEN** `aria-pressed` becomes `"true"`, `dag-node-SHL-19` renders in the DAG, and `All` increases by 1

#### R3: Auto-Reveal on Navigation & Valid Inspector Selection Fallback
`PlanPageContent` MUST route issue selection clicks from `DagCanvas`, `IssueInspector` (`Blocked By`, `Blocks`, `Sub-Issues`, `parent`), and `MobilePlanView` through a handler that automatically sets `showCanceled = true` when the clicked issue exists in `detail.issues` but is currently hidden. Clicking `bucket-chip-CANCELED` to activate `filterBucket = "CANCELED"` MUST automatically set `showCanceled = true`. Toggling `showCanceled` off MUST reset `filterBucket` to `"ALL"` when `filterBucket === "CANCELED"` and MUST clear `selectedKey` if the selected issue becomes hidden; `selectedIssue` MUST derive from `visibleIssues` so selection always falls back cleanly to the first visible `clear_queue`/`human_queue` issue or `visibleIssues[0]`.

- **GIVEN** `showCanceled` is `false` and `SHL-19` is hidden
- **WHEN** the user clicks `bucket-chip-CANCELED` or clicks a `Blocked By` / `Blocks` reference to `SHL-19` in `IssueInspector`
- **THEN** `showCanceled` automatically turns `true` and `SHL-19` becomes visible (and selected when clicked via Inspector reference)
- **WHEN** `SHL-19` is selected in `IssueInspector` and the user toggles `Show canceled` back off
- **THEN** `SHL-19` disappears from the DAG, `filterBucket` resets to `"ALL"` if it was `"CANCELED"`, and `IssueInspector` falls back to the next visible issue

#### R4: Mobile 375 px View Parity
`MobilePlanView` (`app/frontend/src/components/plan/mobile-plan-view.tsx`) MUST accept `visibleIssues`, `canceledCount`, `showCanceled`, and `onToggleShowCanceled`, mirror the `Show canceled (N)` toggle (`data-testid="mobile-show-canceled-toggle"`, `aria-pressed={showCanceled}`, `controlClass({ variant: "toggle", ... })`) when `canceledCount > 0` with zero horizontal overflow at `375px` width, render `Frontier` bucket sections strictly from `visibleIssues`, and render `Graph` from the filtered `layout`.

- **GIVEN** `/plan/$id` rendered at `375x812` mobile viewport with 1 unlinked `CANCELED` issue (`SHL-19`)
- **WHEN** `MobilePlanView` loads on `Frontier` or switches to `Graph`
- **THEN** `SHL-19` is hidden by default, `mobile-show-canceled-toggle` renders `Show canceled (1)` with `aria-pressed="false"`, and `document.documentElement.scrollWidth <= window.innerWidth`
- **WHEN** the user taps `mobile-show-canceled-toggle`
- **THEN** `aria-pressed` becomes `"true"` and `SHL-19` appears in both `Frontier` and `Graph`

#### R5: Command Palette Parity (Constitution V)
`buildPlanPageActions` in `app/frontend/src/lib/palette/plan.ts` MUST accept optional `onToggleCanceled?: () => void` and emit `{ id: "plan-toggle-canceled", label: "Plan: Toggle canceled issues", onSelect: opts.onToggleCanceled }` when provided. `PlanPageContent` MUST wire `onToggleCanceled` whenever `detail` is loaded and `counts.CANCELED > 0`.

- **GIVEN** `/plan/$id` is mounted with `counts.CANCELED > 0`
- **WHEN** the user opens `Cmd+K` and triggers `Plan: Toggle canceled issues`
- **THEN** `showCanceled` toggles and updates the DAG and `Show canceled (N)` button's `aria-pressed` state identically to clicking the button

#### R6: Tests & PR Evidence
Unit tests (`dag-layout.test.ts`, `plan-page.test.tsx`, `lib/palette/plan.test.ts`), Playwright E2E coverage (`app/frontend/tests/e2e/plan-dag.spec.ts` with Constitution JSDoc `Proves:` / `Steps:` comments), and a desktop + mobile `just demo` spec (`app/frontend/tests/demo/plan-hide-canceled.demo.ts`) MUST verify all new behaviors and pass on the isolated worktree rig.

- **GIVEN** the updated frontend code and tests
- **WHEN** unit tests, targeted Playwright E2E tests, frontend build/typecheck, and `just demo plan-hide-canceled --before` run
- **THEN** all unit, E2E, and build checks pass and desktop + mobile Before/After demo recordings succeed

### Design Decisions

#### Default-Hidden Ephemeral Canceled Filter with Fail-Closed Retention
**Decision**: Hold `showCanceled` as ephemeral component state (`false` by default) in `PlanPageContent`, exclude non-blocking `CANCELED` issues and canceled-only `CONTAINER` frames via pure `filterVisiblePlanIssues` before wave assignment in `computeDagLayout`, keep fail-closed `CANCELED` blockers of open non-terminal issues visible, and auto-enable `showCanceled` on `Canceled` bucket or Inspector reference clicks.
**Why**: Eliminates superseded-issue DAG clutter and empty container frames while preserving Constitution IV's zero-settings-creep rule, Plan Machine's fail-closed `canceled_edge` visibility, and dead-end-free navigation across desktop, mobile, and `Cmd+K`.
**Rejected**: Dimming canceled nodes in CSS while keeping them in the layout (leaves wave gaps, dangling edges, and empty containers), or persisting `showCanceled` to localStorage/settings (unnecessary viewer state for a per-inspection toggle, contradicting `filterBucket`/`mapOpen`).
*Introduced by*: 261226-thob-plan-hide-canceled-toggle

## Tasks

### Phase 1: Core Layout & Filter

- [x] T001 Implement `filterVisiblePlanIssues` and `ComputeDagLayoutOptions` (`showCanceled`) in `app/frontend/src/components/plan/dag-layout.ts` and add unit tests in `app/frontend/src/components/plan/dag-layout.test.ts` <!-- R1 -->

### Phase 2: Desktop, Mobile & Palette UI

- [x] T002 Wire ephemeral `showCanceled` state, Frontier Strip `Show canceled (N)` toggle (`controlClass`), auto-reveal (`handleSelectIssue` & `bucket-chip-CANCELED`), selection fallback, and all-canceled empty state in `app/frontend/src/components/plan/plan-page.tsx` and `app/frontend/src/components/plan/dag-canvas.tsx` <!-- R2, R3 -->
- [x] T003 Mirror `Show canceled (N)` toggle and `visibleIssues` filtering in `app/frontend/src/components/plan/mobile-plan-view.tsx` and add `Plan: Toggle canceled issues` to `buildPlanPageActions` in `app/frontend/src/lib/palette/plan.ts` <!-- R4, R5 -->

### Phase 3: Tests, E2E & Demo Spec

- [x] T004 Add unit tests in `app/frontend/src/components/plan/plan-page.test.tsx` and `app/frontend/src/lib/palette/plan.test.ts` covering default hiding, toggle on/off, fail-closed retention, auto-reveal, selection fallback, mobile parity, and palette registration <!-- R2, R3, R4, R5, R6 -->
- [x] T005 Add Playwright E2E test in `app/frontend/tests/e2e/plan-dag.spec.ts` and demo spec `app/frontend/tests/demo/plan-hide-canceled.demo.ts`, then run `just setup`, frontend unit tests, Playwright E2E tests, and frontend typecheck/build <!-- R6 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `filterVisiblePlanIssues` and `computeDagLayout(..., { showCanceled: false })` exclude unlinked and terminal-only `CANCELED` issues, retain `CANCELED` issues blocking open non-terminal issues (`blocked_by` or `canceled_blockers`), prune canceled-only `CONTAINER` frames, and compact waves with no empty gaps or dangling edges
- [x] A-002 R2: `/plan/$id` defaults `showCanceled` to `false` (ephemeral React state), renders `Show canceled (N)` (`aria-pressed`, `controlClass`) in `[data-testid="frontier-strip"]` strictly when `counts.CANCELED > 0`, displays `visibleIssues.length` on `All`, fits single-row at `1280x800`, and shows an all-canceled empty message in `DagCanvas` when all issues are hidden
- [x] A-003 R3: Clicking `bucket-chip-CANCELED` or any hidden canceled reference in `IssueInspector` (`Blocked By`, `Blocks`, `Sub-Issues`, `parent`) auto-enables `showCanceled`; toggling `showCanceled` off resets `filterBucket === "CANCELED"` to `"ALL"` and falls back `selectedIssue` to the next visible issue
- [x] A-004 R4: `MobilePlanView` mirrors `Show canceled (N)` (`aria-pressed`, `controlClass`) when `canceledCount > 0` with zero horizontal overflow at `375px`, and filters `Frontier` and `Graph` via `visibleIssues`/`layout`
- [x] A-005 R5: `buildPlanPageActions` in `app/frontend/src/lib/palette/plan.ts` registers `Plan: Toggle canceled issues` (`id: "plan-toggle-canceled"`) and `PlanPage` wires it when `counts.CANCELED > 0`

### Behavioral Correctness

- [x] A-006 R1: `computeDagLayout(issues, policy)` with omitted options retains default `showCanceled: true` so existing direct layout callers and tests remain backward-compatible
- [x] A-007 R3: Rejecting gate `SHL-18` (which blocks open `SHL-17`) keeps `dag-node-SHL-18` visible fail-closed with its `canceled` edge even while `showCanceled` is `false`

### Scenario Coverage

- [x] A-008 R6: Unit tests in `dag-layout.test.ts`, `plan-page.test.tsx`, and `lib/palette/plan.test.ts` pass via `just test-frontend`
- [x] A-009 R6: Playwright E2E tests in `app/frontend/tests/e2e/plan-dag.spec.ts` (including new `Show canceled` desktop + mobile coverage with Constitution JSDoc intent comments) pass via `just test-e2e`
- [x] A-010 R6: Demo spec `app/frontend/tests/demo/plan-hide-canceled.demo.ts` exists and passes desktop + mobile capture

### Edge Cases & Error Handling

- [x] A-011 R1: A `CONTAINER` with 0 children in `detail.issues` (no canceled children) is not wrongly pruned, while a `CONTAINER` with 1 visible child and 1 hidden canceled child displays accurate `doneCount`/`totalCount` for its visible child
- [x] A-012 R2: A plan whose only issues are unlinked `CANCELED` issues renders cleanly without throwing and recovers immediately when `Show canceled` is toggled on

### Code Quality

- [x] A-013 Pattern consistency: New code follows existing TypeScript/React naming, `controlClass` toggle vocabulary, and test patterns of surrounding `components/plan/` and `lib/palette/` modules
- [x] A-014 No unnecessary duplication: Visibility filtering lives in one shared pure helper (`filterVisiblePlanIssues`) consumed by `computeDagLayout`, `PlanPageContent`, and `MobilePlanView`
- [x] A-015 Type narrowing & comment hygiene: Prefers type narrowing over `as` casts and avoids comment narration or history citations (`fab/project/code-quality.md`)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Default `computeDagLayout`'s `options?.showCanceled` to `true` when omitted while `PlanPageContent` passes `{ showCanceled }` (default `false`) | Keeps direct unit tests and any standalone layout callers backward-compatible while `/plan/$id` defaults to hiding canceled issues | S:85 R:95 A:90 D:85 |
| 2 | Certain | Keep `Show canceled (N)` count `N = counts.CANCELED` (total canceled issues in the plan) across both desktop and mobile | Matches the `Canceled` bucket chip count and prevents the button from vanishing when toggled ON | S:80 R:90 A:85 D:80 |
| 3 | Certain | Pass `onToggleCanceled` to `buildPlanPageActions` when `counts.CANCELED > 0` | Matches `onPreviewArtifact`'s conditional registration pattern and avoids a no-op palette command on plans with 0 canceled issues | S:75 R:95 A:85 D:75 |

3 assumptions (3 certain, 0 confident, 0 tentative).
