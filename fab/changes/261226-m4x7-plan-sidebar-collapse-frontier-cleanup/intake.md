# Intake: `/plan/$id` Sidebar-Collapse Fix, Frontier Strip Option A & Plan Header Cleanup

**Change**: 261226-m4x7-plan-sidebar-collapse-frontier-cleanup
**Created**: 2026-12-26

## Origin

One-shot user specification requesting end-to-end execution through the Fab pipeline covering three tightly scoped `/plan/$id` UI fixes and refinements:

> ## Scope: `/plan/$id` Sidebar-Collapse Fix & Frontier Strip Option A Cleanup
>
> ### 1. Bug Fix: `/plan/$id` disappears when the sidebar is collapsed
> - Root cause: In `app/frontend/src/components/plan/plan-page.tsx`, `<main>` inside `<Shell>` is missing `style={{ gridArea: "content" }}`.
> - Fix: Add `style={{ gridArea: "content" }}` to `<main>` in `plan-page.tsx`.
> - Verification: Add unit + Playwright e2e coverage asserting that collapsing and re-expanding the sidebar on `/plan/$id` keeps `<main>`, `[data-testid="dag-viewport"]`, and `[data-testid="issue-inspector"]` visible with non-zero bounding width and expanding to fill the freed space.
>
> ### 2. Reorganize Frontier Filter Strip (Option A)
> - Drop `CONTAINER` from the status filter chips (preserve existing DAG behavior where matching sub-issues keep their parent container frame visible).
> - Group the remaining 9 status buckets into 3 semantic tiers separated by subtle vertical hairline dividers (`border-l border-border`, only rendered between non-empty visible groups):
>   - Active: `HITL_ACTIONABLE` (`Needs You`), `AI_RUNNING` (`Running`), `IN_REVIEW` (`In Review`), `AI_READY` (`AI Ready`)
>   - Queued: `WAITING_CAPACITY` (`Wait Cap`), `BLOCKED` (`Blocked`), `BACKLOG` (`Backlog`)
>   - Terminal: `DONE` (`Done`), `CANCELED` (`Canceled`)
> - Hide zero-count buckets by default behind a compact `+N empty` toggle button (`aria-expanded`), so only `All` and non-zero buckets (plus the currently selected `filterBucket`, even if its count drops to 0) render at rest. Clicking `+N empty` reveals the zero-count chips inline (in their proper semantic groups) with a toggle to collapse them back.
> - Keep `All <total>` + visible grouped chips + `+N empty` + right-aligned `Workers X/4 · Review Cap Y/Z` pill fitting cleanly on a single row at desktop width (`1280px`).
> - Preserve existing `data-testid="bucket-chip-${bk}"` attributes on rendered chips and ensure keyboard accessibility (`aria-pressed`, `aria-expanded`).
>
> ### 3. Plan Header Cleanup (`data-testid="plan-header"`)
> - Remove the raw internal tmux option name `@rk_srv_plan_project · ` from workspace chips — show a clean workspace link chip (e.g., workspace name `p2p`, optionally with a subtle workspace indicator/tooltip mentioning the binding).
> - Remove redundant `Plan: <project name>` duplication right underneath the TopBar center heading (`Plan to Plan`) on desktop, keeping the header compact and scannable.
> - Tone down `Needs You (0)` when count is `0` to a quiet neutral style (keep the yellow accent strictly when `needsYouCount > 0`) so a zero-count state isn't shouting in green across multiple bars.

## Why

1. **Critical layout bug on sidebar collapse**: `Shell` (`app/frontend/src/components/shell/shell.tsx`) defines desktop stage columns `sidebarVisible ? "${sidebarWidth}px 1fr" : "0 1fr"` with areas `"sidebar content" "sidebar bottombar" "sidebar ."`. When the user collapses the sidebar (`Cmd+B` or the top-bar toggle), `<aside style={{ gridArea: "sidebar" }}>` unmounts, freeing column 1 (`0px`). Because `plan-page.tsx` omitted `style={{ gridArea: "content" }}` on `<main>` (unlike `app.tsx` and `board-page.tsx`), CSS Grid auto-places `<main>` into the `0px` column 1 and the entire `/plan/$id` page vanishes until the sidebar is reopened.
2. **Cluttered, multi-row Frontier Filter Strip**: `data-testid="frontier-strip"` currently renders 11 flat peer chips (`All` + all 10 `PLAN_BUCKETS_ORDER` buckets, including structural `CONTAINER` frames and zero-count buckets). On real plans where most buckets are `0`, the strip becomes visual noise and pushes `data-testid="plan-capacity-pill"` (`Workers X/4 · Review Cap Y/Z`) onto a second wrapped line at `1280px`. Grouping the 9 lifecycle status buckets into 3 semantic tiers (Active · Queued · Terminal) and folding zero-count buckets behind a `+N empty` disclosure keeps the strip scannable and single-row at desktop width while keeping every bucket accessible on demand.
3. **Noisy Plan Header**: `data-testid="plan-header"` currently exposes raw tmux plumbing (`@rk_srv_plan_project · <ws>`), duplicates `Plan: <project name>` directly below the persistent TopBar's center heading (`Plan: <project name>`), and renders `Needs You (0)` with bright green accent chrome (`border-accent-green text-accent-green`), competing visually across desktop header and mobile control strip when nothing requires attention.

## What Changes

### 1. Fix `<main>` Grid Area Placement in `PlanPage`

- **File**: `app/frontend/src/components/plan/plan-page.tsx`
- Add `style={{ gridArea: "content" }}` to `<main>` inside `<Shell>` (matching `app/frontend/src/app.tsx` and `app/frontend/src/components/board/board-page.tsx`).
- While `sidebarResizing` is true, optionally keep existing layout behavior intact (no regression to resize or mobile view).
- **Verification**:
  - Unit test in `app/frontend/src/components/plan/plan-page.test.tsx` asserting `<main>` carries `style.gridArea === "content"`.
  - Playwright E2E test in `app/frontend/tests/e2e/plan-dag.spec.ts` asserting that toggling the sidebar closed and open on `/plan/$id` at `1280×800` keeps `<main>`, `[data-testid="dag-viewport"]`, and `[data-testid="issue-inspector"]` visible with non-zero bounding box widths, and `<main>` / `[data-testid="dag-viewport"]` expand in width when the sidebar collapses and return when re-expanded.

### 2. Reorganize Frontier Filter Strip (Option A)

- **Files**: `app/frontend/src/components/plan/plan-buckets.ts`, `app/frontend/src/components/plan/plan-page.tsx`
- Keep `PLAN_BUCKETS_ORDER` / `BUCKET_META` / `computeBucketCounts` intact for all 10 `PlanBucket` values (so `DagCanvas`, `MobilePlanView`, `IssueInspector`, and `isPlanBucket` continue working without change).
- Add an exported semantic tier structure in `plan-buckets.ts` for status filter chips (excluding `CONTAINER`):
  ```ts
  export interface FrontierBucketGroup {
    id: "active" | "queued" | "terminal";
    label: string;
    buckets: readonly PlanBucket[];
  }

  export const FRONTIER_FILTER_GROUPS: readonly FrontierBucketGroup[] = [
    {
      id: "active",
      label: "Active",
      buckets: ["HITL_ACTIONABLE", "AI_RUNNING", "IN_REVIEW", "AI_READY"],
    },
    {
      id: "queued",
      label: "Queued",
      buckets: ["WAITING_CAPACITY", "BLOCKED", "BACKLOG"],
    },
    {
      id: "terminal",
      label: "Terminal",
      buckets: ["DONE", "CANCELED"],
    },
  ] as const;
  ```
- In `PlanPage` (`data-testid="frontier-strip"`):
  - Track `const [showEmptyBuckets, setShowEmptyBuckets] = useState(false);` (reset on `planId` switch if appropriate; component already remounts via `key={params.id}`).
  - A bucket `bk` in `FRONTIER_FILTER_GROUPS` is **empty** when `counts[bk] === 0 && filterBucket !== bk`.
  - Compute `emptyCount` across all 9 buckets in `FRONTIER_FILTER_GROUPS` (the count of buckets with `counts[bk] === 0 && filterBucket !== bk`).
  - A bucket `bk` is **visible** when `showEmptyBuckets || counts[bk] > 0 || filterBucket === bk`.
  - Filter `FRONTIER_FILTER_GROUPS` to groups that have at least one visible bucket.
  - Render `All <total>` chip first (`aria-pressed={filterBucket === "ALL"}`).
  - Render each visible group's chips in order, placing a subtle vertical hairline divider (`<span aria-hidden="true" data-testid="frontier-group-divider" className="mx-0.5 h-3.5 border-l border-border" />`) **only between** adjacent visible groups (never before the first group or after the last, and never when only one group has visible chips).
  - Preserve `data-testid={`bucket-chip-${bk}`}` and `aria-pressed={active}` on every rendered status chip. Never render `bucket-chip-CONTAINER`.
  - Dim zero-count chips slightly when revealed (e.g., `opacity-65 hover:opacity-100` when `counts[bk] === 0 && !active`) so active counts remain scannable.
  - When `emptyCount > 0` (or when `showEmptyBuckets` is true and there are zero-count buckets to collapse back — compute `zeroCountBuckets` as buckets with `counts[bk] === 0 && filterBucket !== bk`), render a compact toggle button (`data-testid="frontier-empty-toggle"`, `aria-expanded={showEmptyBuckets}`):
    - Collapsed label: `+${zeroCountBuckets} empty`
    - Expanded label: `Hide empty` (or `−${zeroCountBuckets} empty` — use `Hide empty` with `aria-label="Hide empty status buckets"` and collapsed `+${zeroCountBuckets} empty` with `aria-label="Show ${zeroCountBuckets} empty status buckets"`).
  - Keep `All <total>` + visible grouped chips + empty toggle + right-aligned `data-testid="plan-capacity-pill"` fitting cleanly on a **single row** at `1280px` desktop width (compact chip padding/gap, `whitespace-nowrap`, `shrink-0` on capacity pill).
  - Preserve existing `DagCanvas` filtering behavior: matching sub-issues keep their parent `CONTAINER` frame un-dimmed (`if (node.parentKey) vis.add(node.parentKey)`).

### 3. Clean Up Plan Header (`data-testid="plan-header"`) & Zero-Count `Needs You` Pill

- **Files**: `app/frontend/src/components/plan/plan-page.tsx`, `app/frontend/src/components/plan/mobile-plan-view.tsx`
- **Workspace chips** (`plan-page.tsx`):
  - Replace `@rk_srv_plan_project · {ws}` text with a clean workspace link chip showing a subtle workspace indicator + workspace name (e.g., `◈ {ws}` or `⊞ {ws}` — use `⊞ {ws}` or plain workspace label with `title={`Bound workspace ${ws} (@rk_srv_plan_project)`}` and `data-testid={`plan-workspace-chip-${ws}`}` so the internal tmux option name is only in the hover tooltip, never visible inline).
- **Remove redundant `Plan: <project name>` duplication on desktop** (`plan-page.tsx`):
  - Delete `<span className="text-text-secondary">Plan:</span>` and `<h1 className="text-[12.5px] font-bold text-text-primary">{detail.project.name}</h1>` from `data-testid="plan-header"`. The persistent TopBar already renders `Plan: <project name>` in the center heading (`topBarSlot.planName`), so removing the duplicate keeps `plan-header` compact and single-purpose (workspace chip · `merge_mode` · `authority` on the left; actions on the right).
- **Quiet neutral `Needs You (0)`** (`plan-page.tsx` and `mobile-plan-view.tsx`):
  - On `data-testid="plan-header-needs-you"` (`plan-page.tsx`) and `data-testid="mobile-plan-pill"` (`mobile-plan-view.tsx`):
    - When `needsYouCount > 0`: keep yellow accent (`border-signal-yellow text-signal-yellow`).
    - When `needsYouCount === 0`: use quiet neutral style (`border-border text-text-secondary`) instead of `border-accent-green text-accent-green`.
  - Keep TopBar `PlanPill` (`plan-pill.tsx`) untouched (its memory contract distinguishes green `0` from neutral `?` unknown).

### 4. Tests & PR Evidence Demo

- **Unit tests** (`app/frontend/src/components/plan/plan-page.test.tsx`):
  - Update existing assertions for removed `bucket-chip-CONTAINER`, removed `@rk_srv_plan_project · ` inline text, and removed duplicate `Plan:` heading.
  - Add coverage for:
    - `<main>` has `gridArea: "content"`.
    - 3 semantic tiers (`Active`, `Queued`, `Terminal`) with dividers rendered strictly between non-empty visible groups.
    - Zero-count buckets hidden behind `+N empty` (`aria-expanded="false"` → `"true"`), revealing zero-count chips inline in their proper semantic tiers, and collapsing back.
    - Currently selected `filterBucket` stays visible even if its count drops to `0` across a refetch.
    - Workspace chip shows clean workspace name (`plan-to-plan`) with binding tooltip and links to `/$server`.
    - `Needs You (0)` uses neutral styling (`text-text-secondary`) while `Needs You (N > 0)` uses yellow (`text-signal-yellow`), on both desktop and mobile.
- **Playwright E2E tests** (`app/frontend/tests/e2e/plan-dag.spec.ts`):
  - Update the initial DAG test for the 9-bucket grouped strip (no `CONTAINER` chip, dividers, single-row layout assertion at `1280×800`).
  - Add a dedicated test proving sidebar collapse & re-expand on `/plan/$id` keeps `<main>`, `[data-testid="dag-viewport"]`, and `[data-testid="issue-inspector"]` visible with non-zero bounding widths and expands `<main>` / `[data-testid="dag-viewport"]` to fill the freed space.
  - Add E2E coverage for the `+N empty` toggle (hiding zero-count buckets, expanding them in semantic groups, collapsing back, and single-row fit with `plan-capacity-pill`).
  - Follow Constitution § Test Intent Comments (`Proves:` + `Steps:` JSDoc on every added/modified `test()`).
- **Demo spec** (`app/frontend/tests/demo/plan-dag.demo.ts`):
  - Showcase the sidebar collapse/re-expand fix, clean Plan Header, and grouped Frontier Strip (`+N empty` toggle + single-row capacity pill) on desktop (`1280×800`) alongside the mobile (`375×812`) workflow for `just demo plan-dag --before` PR evidence.

## Affected Memory

- `hexokit/plan-machine`: (modify) Update `Requirement: Dedicated /plan/$id DAG view & policy switcher` to reflect the cleaned-up Plan Header (no duplicate `Plan: <name>`, clean workspace chips with binding tooltip, neutral `Needs You (0)`), the reorganized Option A Frontier Filter Strip (9 status buckets in Active/Queued/Terminal semantic tiers with hairline dividers, `CONTAINER` excluded from filter chips, zero-count buckets folded behind `+N empty`), and `<main style={{ gridArea: "content" }}>` inside `Shell`.

## Impact

- **Frontend source**: `app/frontend/src/components/plan/plan-buckets.ts`, `app/frontend/src/components/plan/plan-page.tsx`, `app/frontend/src/components/plan/mobile-plan-view.tsx`.
- **Frontend tests & demo**: `app/frontend/src/components/plan/plan-page.test.tsx`, `app/frontend/tests/e2e/plan-dag.spec.ts`, `app/frontend/tests/demo/plan-dag.demo.ts` (and `_plan-dag-mock.ts` if a zero-count scenario helper is needed — check existing mock first).
- **Backend / API / CLI**: Zero changes. All data structures (`PlanDetail`, `PlanIssue`, `PlanBucket`) remain unchanged.
- **Mobile**: Neutral `Needs You (0)` parity on `mobile-plan-pill`; `MobilePlanView` keeps its existing `Frontier | Graph` layout intact with zero horizontal overflow.

## Open Questions

None — all requirements, tier groupings, test expectations, and UI treatments are fully specified.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Add `style={{ gridArea: "content" }}` directly to `<main>` in `plan-page.tsx` | Explicitly specified in user scope and matches `app.tsx`, `board-page.tsx`, and `shell.tsx` contract | S:98 R:95 A:100 D:98 |
| 2 | Certain | Exclude `CONTAINER` from Frontier Filter Strip while keeping `PLAN_BUCKETS_ORDER` and `BUCKET_META.CONTAINER` intact | Explicitly specified in Option A; `DagCanvas`, `MobilePlanView`, and `isPlanBucket` still need `CONTAINER` metadata | S:95 R:95 A:98 D:95 |
| 3 | Certain | Group the 9 filter buckets into Active (`HITL_ACTIONABLE`, `AI_RUNNING`, `IN_REVIEW`, `AI_READY`), Queued (`WAITING_CAPACITY`, `BLOCKED`, `BACKLOG`), Terminal (`DONE`, `CANCELED`) | Exact tier definitions provided in user scope | S:98 R:95 A:98 D:98 |
| 4 | Confident | Show clean workspace chip text as `⊞ {ws}` with `title="Bound workspace {ws} (@rk_srv_plan_project)"` and `data-testid="plan-workspace-chip-{ws}"` | User requested clean workspace link chip (e.g. `p2p`), optionally with a subtle workspace indicator/tooltip mentioning the binding; matches HexoKit monospace symbol idiom | S:80 R:95 A:90 D:80 |
| 5 | Confident | Collapse toggle renders `+N empty` when collapsed and `Hide empty` when expanded (`aria-expanded`, `data-testid="frontier-empty-toggle"`) | Clear, compact labels that fit single-row 1280px budget and satisfy keyboard accessibility | S:82 R:95 A:90 D:82 |
| 6 | Confident | Tone down `Needs You (0)` to neutral (`border-border text-text-secondary`) on both desktop `plan-header-needs-you` and mobile `mobile-plan-pill`, while leaving TopBar `PlanPill` untouched | User specified `plan-header` cleanup so zero-count isn't shouting in green across multiple bars; `mobile-plan-pill` is the mobile twin of `plan-header-needs-you`, whereas TopBar `PlanPill` has a documented memory contract distinguishing green `0` from neutral `?` unknown | S:78 R:95 A:90 D:78 |
| 7 | Confident | Keep `All` count as `detail.issues.length` (unchanged) and exclude `CONTAINER` only from the status filter chips | Preserves total issue count semantics on `All` while removing `CONTAINER` as a lifecycle status filter | S:80 R:95 A:92 D:85 |

7 assumptions (3 certain, 4 confident, 0 tentative, 0 unresolved).
