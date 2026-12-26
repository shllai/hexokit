# Intake: Hide Canceled Issues Behind Show Canceled Toggle in /plan/$id

**Change**: 261226-thob-plan-hide-canceled-toggle
**Created**: 2026-12-26

## Origin

Initiated via `/fab-new` from Linear issue **SHL-87** (`Build: Hide Canceled issues by default behind a Show canceled toggle in /plan/$id`) under project **Host-Level Unified Operator** (`7ecdbd410aff`, policy `authority: build`, `merge_mode: merge-auto`).

> Reduce DAG clutter when plans get reshaped by hiding `CANCELED` issues by default in `/plan/$id` behind an explicit `Show canceled` toggle:
>
> * **Default hidden**: `showCanceled` defaults to `false` (ephemeral view state alongside `filterBucket` / `mapOpen`, Constitution IV). When `false`, `CANCELED` issues are excluded from the DAG layout (`computeDagLayout`) so waves compact cleanly without empty gaps or dangling edges (and a `CONTAINER` whose only children are hidden canceled issues is not left as an empty frame).
> * **Fail-closed safety**: Keep any `CANCELED` issue that currently blocks an open non-terminal issue (fail-closed `canceled_edge`) visible—or clearly linked—and if the user clicks a canceled issue reference in the Issue Inspector (`Blocked By` / `Blocks`) or clicks the `Canceled` bucket filter chip, automatically turn `showCanceled` on so no click ever dead-ends.
> * **Toggle UI & keyboard parity**:
>   * Render a compact `Show canceled (N)` toggle button (`aria-pressed`) in the `/plan/$id` Frontier Strip (when `N > 0`, styled with `controlClass`), and mirror it in the mobile 375 px `MobilePlanView` (`Frontier | Graph`).
>   * Register a `Cmd+K` palette action (`Plan: Toggle canceled issues`) in `lib/palette/plan.ts` (Constitution V).
>   * Keep the Issue Inspector selection valid when toggling `Show canceled` off (if the selected issue becomes hidden, fall back to the next visible issue).
> * **Tests & PR evidence**: Unit tests (`dag-layout.test.ts`, `plan-page.test.tsx`), Playwright e2e test toggling `Show canceled` on `/plan/$id`, and `just demo` desktop + mobile recordings.

## Why

1. **Problem**: As Linear-backed plans get reshaped (superseded spikes, rejected proposals, replaced subtasks), `CANCELED` issues accumulate in the project graph. Today `/plan/$id` unconditionally passes every issue in `detail.issues` into `computeDagLayout` and `MobilePlanView`, rendering superseded canceled cards in wave columns, inflating container frames, and adding visual noise across both desktop and mobile views.
2. **Consequence of not fixing**: Active plans quickly become cluttered with struck-through canceled nodes that steal horizontal/vertical DAG real estate, push active waves wider, and leave canceled-only parent containers as dead frames.
3. **Why this approach over alternatives**:
   - **Default-hidden ephemeral toggle** (`showCanceled = false` alongside `filterBucket`, `showEmptyBuckets`, `mapOpen`) satisfies Constitution IV (no new persisted setting, localStorage key, or URL parameter) while keeping canceled history one click or `Cmd+K` away.
   - **Excluding hidden canceled issues before topological wave layout** (rather than merely CSS-hiding or dimming nodes) ensures waves compact cleanly with zero empty gaps, zero dangling SVG edges, and no empty canceled-only `CONTAINER` frames.
   - **Fail-closed retention + auto-reveal on click** preserves Plan Machine's safety invariant: any `CANCELED` issue currently blocking an open non-terminal issue (`canceled_edge`, e.g., a rejected gate blocking a downstream leaf) stays visible in the DAG with its red dashed fail-closed edge even when `showCanceled` is `false`, and clicking any hidden canceled issue reference (`Blocked By`, `Blocks`, `Sub-Issues`, `parent`) or the `Canceled` bucket filter chip automatically enables `showCanceled` so navigation never dead-ends.

## What Changes

### 1. Pure Issue Visibility Filter & DAG Layout Integration (`app/frontend/src/components/plan/dag-layout.ts`)

Add an exported pure visibility helper and optional `ComputeDagLayoutOptions` parameter to `computeDagLayout`:

```ts
export interface ComputeDagLayoutOptions {
  /** When false, hides CANCELED issues except fail-closed blockers of open non-terminal issues,
   *  and prunes CONTAINER parents whose only children in the graph are hidden canceled issues.
   *  Defaults to true when omitted so direct callers remain backward-compatible. */
  showCanceled?: boolean;
}

export function filterVisiblePlanIssues(
  issues: readonly PlanIssue[],
  showCanceled: boolean,
): PlanIssue[];
```

Exact rules when `showCanceled === false`:
1. **Identify canceled issues**: an issue `i` is canceled iff `normalizeBucket(i) === "CANCELED"`.
2. **Identify open non-terminal issues**: an issue `dep` is open/non-terminal iff `normalizeBucket(dep) !== "DONE" && normalizeBucket(dep) !== "CANCELED"` (and `dep.canonical_state` is not `"Done"`, `"Canceled"`, or `"Duplicate"`).
3. **Fail-closed `canceled_edge` retention**: compute `retainedCanceledKeys` = every canceled issue `c.identifier` that is referenced in `dep.blocked_by` OR `dep.canceled_blockers` of at least one open non-terminal issue `dep`. Any canceled issue in `retainedCanceledKeys` stays visible even when `showCanceled === false`. Canceled issues that block nothing, or only block `DONE`/`CANCELED` issues, are excluded.
4. **Canceled-only `CONTAINER` pruning**: build the raw `childrenByParent` map from the unfiltered `issues` list (only counting children whose `parent_key` resolves to another issue in `issues`). A parent `CONTAINER` (whether `bucket === "CONTAINER"`, `has_sub_issues`, or having children in `issues`) that has `rawChildren.length > 0` where **all** of its raw children are excluded (hidden canceled issues) is also excluded, so it is not left as an empty container frame. A `CONTAINER` with at least one remaining visible child (including a retained fail-closed canceled child) stays visible and wraps only its visible children (`doneCount`/`totalCount` reflect visible children); a `CONTAINER` that already had `0` children in `issues` is unaffected.
5. **Wave & edge compaction**: `computeDagLayout(issues, policy, options)` calls `filterVisiblePlanIssues(issues, options?.showCanceled ?? true)` before building `byKey`, `childrenByParent`, `waveMemo`, `containers`, `nodes`, `edges`, and `waves`. Because hidden canceled nodes are absent from `byKey`, `computeWave` skips them cleanly — downstream `DONE` nodes compact to earlier waves with no empty wave columns and no dangling SVG edges.

### 2. Desktop `/plan/$id` View State, Frontier Strip Toggle, Auto-Reveal & Selection Fallback (`app/frontend/src/components/plan/plan-page.tsx`)

- **Ephemeral state**: add `const [showCanceled, setShowCanceled] = useState(false);` alongside `filterBucket`, `showEmptyBuckets`, and `mapOpen` inside `PlanPageContent` (which already keys on `params.id`, so state resets cleanly when switching plans).
- **Derived visible list & layout**:
  - `visibleIssues = useMemo(() => filterVisiblePlanIssues(detail?.issues ?? [], showCanceled), [detail?.issues, showCanceled])`
  - `visibleIssueKeys = useMemo(() => new Set(visibleIssues.map((i) => i.identifier)), [visibleIssues])`
  - `layout = useMemo(() => computeDagLayout(detail?.issues ?? [], detail?.project.policy, { showCanceled }), [detail?.issues, detail?.project.policy, showCanceled])`
  - `canceledCount = counts.CANCELED` (total `CANCELED` issues in `detail.issues` from `computeBucketCounts(detail?.issues ?? [])`).
- **Toggle handler (`handleToggleShowCanceled`)**:
  - When toggling `showCanceled` from `true` → `false`:
    - Compute `nextVisibleKeys` for `filterVisiblePlanIssues(detail?.issues ?? [], false)`.
    - If `selectedKey && !nextVisibleKeys.has(selectedKey)`, clear `selectedKey` (`setSelectedKey(null)`) so selection falls back to the next visible issue and does not snap back if re-toggled later.
    - If `filterBucket === "CANCELED"`, reset `setFilterBucket("ALL")`.
  - When toggling `showCanceled` from `false` → `true`: sets `setShowCanceled(true)`.
- **Auto-reveal on issue reference click (`handleSelectIssue`)**:
  - Pass `handleSelectIssue` (instead of raw `setSelectedKey`) to `DagCanvas`, `IssueInspector`, and `MobilePlanView`.
  - When `handleSelectIssue(key)` is called: if `key` exists in `detail?.issues` and `!visibleIssueKeys.has(key)`, automatically call `setShowCanceled(true)` before `setSelectedKey(key)` so clicking any hidden canceled issue reference (`Blocked By`, `Blocks`, `Sub-Issues`, or parent link) never dead-ends.
- **Auto-reveal on `Canceled` bucket chip click**:
  - When clicking `bucket-chip-CANCELED` to activate `filterBucket = "CANCELED"` (i.e. when `filterBucket !== "CANCELED"`), also call `setShowCanceled(true)`.
- **Valid Inspector selection fallback**:
  - Derive `selectedIssue` from `visibleIssues` (instead of `detail.issues`):
    1. If `selectedKey` matches an issue in `visibleIssues`, return it.
    2. Else if `detail.clear_queue[0]?.key ?? detail.human_queue?.[0]` matches an issue in `visibleIssues`, return it.
    3. Else return `visibleIssues[0] ?? null`.
  - This ensures selection also recovers automatically if a live `event: plans` update or Inspector `Cancel issue` moves the selected issue into a hidden `CANCELED` state.
- **Frontier Strip UI**:
  - `All` chip shows `visibleIssues.length` so its count reflects the currently displayed issues.
  - When `canceledCount > 0`, render a compact toggle button in `[data-testid="frontier-strip"]`:
    - `data-testid="frontier-show-canceled-toggle"`
    - `aria-pressed={showCanceled}`
    - Styled with `controlClass({ variant: "toggle", base: "inline-flex items-center gap-1 whitespace-nowrap rounded border px-1.5 py-0.5 font-mono text-[10px] tracking-[-0.02em] transition-colors", pressed: showCanceled })`
    - Label: `Show canceled (${canceledCount})`
  - Single-row desktop fit: at `1280x800` with the sidebar open and all 9 status buckets populated, `[data-testid="frontier-strip"]` MUST still keep `All`, the filter chips, `Show canceled (N)`, and `[data-testid="plan-capacity-pill"]` aligned on a single row (`Math.abs(capBox.y - allBox.y) < 10`), tightening strip horizontal spacing/padding slightly if needed without breaking readability.
- **All-canceled empty DAG message (`app/frontend/src/components/plan/dag-canvas.tsx`)**:
  - Optional prop `hiddenCanceledCount?: number` on `DagCanvas` so if `layout.nodes.length === 0 && layout.containers.length === 0 && hiddenCanceledCount > 0`, it renders a clear message (`All issues in this plan are canceled. Enable Show canceled to view them.`) instead of `No issues found in this plan.`.

### 3. Mobile 375 px View Parity (`app/frontend/src/components/plan/mobile-plan-view.tsx`)

Extend `MobilePlanView` props with:
- `visibleIssues: readonly PlanIssue[]`
- `canceledCount: number`
- `showCanceled: boolean`
- `onToggleShowCanceled: () => void`

Behavior:
- Render the mirrored compact `Show canceled (N)` toggle button (`data-testid="mobile-show-canceled-toggle"`, `aria-pressed={showCanceled}`, styled with `controlClass({ variant: "toggle", base: "inline-flex min-h-[28px] coarse:min-h-[36px] items-center gap-1 whitespace-nowrap rounded border px-2 font-mono text-[10.5px] font-semibold transition-colors", pressed: showCanceled })`) when `canceledCount > 0` in a zero-overflow layout at `375px` width (available across both `Frontier` and `Graph` tabs).
- `Frontier` tab renders `MOBILE_BUCKET_ORDER` sections from `visibleIssues` (instead of `detail.issues`), hiding non-blocking canceled issues and canceled-only containers when `showCanceled === false` while keeping fail-closed canceled blockers visible.
- `Graph` tab renders from `layout` (which already reflects `showCanceled`).
- Clicking any `Blocked By` / `Blocks` / `Sub-Issues` / parent link inside the Mobile Issue Inspector sheet routes through `onSelectIssue` (`handleSelectIssue`), automatically turning `showCanceled` ON when targeting a hidden canceled issue.

### 4. Command Palette Parity (`app/frontend/src/lib/palette/plan.ts`)

Add optional `onToggleCanceled?: () => void` to `buildPlanPageActions` in `app/frontend/src/lib/palette/plan.ts`:

```ts
...(opts.onToggleCanceled
  ? [
      {
        id: "plan-toggle-canceled",
        label: "Plan: Toggle canceled issues",
        onSelect: opts.onToggleCanceled,
      },
    ]
  : []),
```

Wire `onToggleCanceled: detail && canceledCount > 0 ? handleToggleShowCanceled : undefined` in `PlanPageContent`'s `useMemo` for `paletteActions` (Constitution V parity — matches `onPreviewArtifact`'s conditional registration pattern when the corresponding UI control is present).

### 5. Unit Tests, Playwright E2E Tests & `just demo` Evidence

- **Unit tests (`app/frontend/src/components/plan/dag-layout.test.ts`)**:
  - `filterVisiblePlanIssues` / `computeDagLayout(..., { showCanceled: false })` excludes unlinked `CANCELED` issues and `CANCELED` issues that only block `DONE`/`CANCELED` issues, compacting downstream waves without empty gaps or dangling edges.
  - Keeps `CANCELED` issues that block open non-terminal issues (`blocked_by` or `canceled_blockers`) visible with their red dashed `canceled` edge.
  - Prunes a `CONTAINER` whose only children are hidden canceled issues; retains a `CONTAINER` that has at least one visible child (with accurate `doneCount`/`totalCount`) or legitimately 0 children.
  - `showCanceled: true` (and omitted options) restores all canceled issues and containers.
- **Unit tests (`app/frontend/src/components/plan/plan-page.test.tsx` & `app/frontend/src/lib/palette/plan.test.ts`)**:
  - Default `showCanceled = false` hides unlinked `CANCELED` (`SHL-19`) from the DAG and shows `Show canceled (1)` with `aria-pressed="false"`; omits toggle when `counts.CANCELED === 0`.
  - Toggling `Show canceled (1)` on/off shows and hides `SHL-19`; if `SHL-19` is selected when toggling off, Issue Inspector falls back to the next visible issue.
  - Clicking `bucket-chip-CANCELED` automatically enables `showCanceled` and reveals `SHL-19`; toggling `Show canceled` off while `filterBucket === "CANCELED"` resets `filterBucket` to `"ALL"`.
  - Clicking a hidden canceled issue reference in `IssueInspector` (`Blocked By` / `Blocks`) automatically enables `showCanceled` and selects that issue.
  - Fail-closed retention: a `CANCELED` issue blocking an open non-terminal issue remains visible when `showCanceled` is `false`.
  - Mobile 375px `MobilePlanView` renders `Show canceled (N)` when `N > 0`, hides unlinked canceled issues in `Frontier` and `Graph` by default, and reveals them on toggle.
  - `buildPlanPageActions` registers `Plan: Toggle canceled issues` (`id: "plan-toggle-canceled"`) when `onToggleCanceled` is provided and invokes it on select.
- **Playwright E2E tests (`app/frontend/tests/e2e/plan-dag.spec.ts`)**:
  - Add a desktop + mobile e2e test (with required Constitution JSDoc `Proves:` / `Steps:` intent comment) verifying:
    - Unlinked `SHL-19` is hidden by default on `/plan/$id`, `Show canceled (1)` renders with `aria-pressed="false"`, and single-row Frontier Strip alignment holds at `1280x800`.
    - Toggling `Show canceled (1)` reveals `dag-node-SHL-19`, selecting `SHL-19` and toggling off falls back selection to a visible issue.
    - Clicking `bucket-chip-CANCELED` or invoking `Cmd+K` → `Plan: Toggle canceled issues` turns `showCanceled` on and reveals `SHL-19`.
    - Rejecting gate `SHL-18` (which blocks open `SHL-17`) keeps `dag-node-SHL-18` visible fail-closed even while `showCanceled` is `false`.
    - Mobile `375x812` toggles `Show canceled (1)` cleanly with zero horizontal overflow across `Frontier` and `Graph`.
- **PR Evidence (`app/frontend/tests/demo/plan-hide-canceled.demo.ts`)**:
  - Dedicated demo spec run via `just demo plan-hide-canceled --before` producing desktop (`1280x800`) and mobile (`375x812`) Before/After recordings.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document default-hidden `CANCELED` issues behind the `Show canceled (N)` toggle in `/plan/$id` Frontier Strip and `MobilePlanView`, fail-closed `canceled_edge` retention, canceled-only `CONTAINER` pruning, Inspector/bucket auto-reveal, and selection fallback.
- `hexokit/ui/keyboard-and-palette`: (modify) Add `Plan: Toggle canceled issues` to `/plan/$id` route actions (`buildPlanPageActions` in `lib/palette/plan.ts`).

## Impact

- **Frontend source files**:
  - `app/frontend/src/components/plan/dag-layout.ts`
  - `app/frontend/src/components/plan/dag-canvas.tsx`
  - `app/frontend/src/components/plan/plan-page.tsx`
  - `app/frontend/src/components/plan/mobile-plan-view.tsx`
  - `app/frontend/src/lib/palette/plan.ts`
- **Frontend tests & demos**:
  - `app/frontend/src/components/plan/dag-layout.test.ts`
  - `app/frontend/src/components/plan/plan-page.test.tsx`
  - `app/frontend/src/lib/palette/plan.test.ts`
  - `app/frontend/tests/e2e/plan-dag.spec.ts`
  - `app/frontend/tests/demo/plan-hide-canceled.demo.ts` (new)
- **Backend / API / CLI**: None — pure frontend view-state and layout change over existing `GET /api/plans/{id}` payload (`PlanIssue.bucket`, `canonical_state`, `blocked_by`, `canceled_blockers`, `parent_key`).

## Open Questions

None.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | `showCanceled` defaults to `false` as ephemeral React state in `PlanPageContent` (no localStorage, URL param, or settings key) | Explicitly specified in SHL-87 brief and Constitution IV (alongside `filterBucket` / `mapOpen`) | S:95 R:95 A:95 D:95 |
| 2 | Certain | Keep a `CANCELED` issue visible when `showCanceled` is `false` iff any open non-terminal issue (`DONE`/`CANCELED` excluded) references it in `blocked_by` or `canceled_blockers` | Matches SHL-87 fail-closed `canceled_edge` requirement and works identically for both live API payloads (`canceled_blockers`) and synthetic unit-test graphs (`blocked_by`) | S:85 R:85 A:90 D:85 |
| 3 | Certain | Prune a `CONTAINER` parent when `showCanceled` is `false` iff it had children in `detail.issues` and all of them were excluded as hidden canceled issues | Explicitly specified in SHL-87 brief; preserves containers with visible children or legitimately 0 children | S:90 R:85 A:90 D:85 |
| 4 | Certain | Display total `counts.CANCELED` as `N` in `Show canceled (N)` and render the toggle whenever `counts.CANCELED > 0` | Matches the `Canceled` bucket count in the same strip and ensures the button stays visible when toggled ON so the user can toggle it back OFF | S:75 R:90 A:85 D:80 |
| 5 | Certain | Keep `bucket-chip-CANCELED` in the Terminal group when `counts.CANCELED > 0`, auto-enable `showCanceled` on activating `filterBucket = "CANCELED"`, reset `filterBucket` to `"ALL"` if toggling `showCanceled` off while filtering by `CANCELED`, and show `visibleIssues.length` on `All` | Brief specifies clicking `Canceled` chip auto-enables `showCanceled`; resetting `filterBucket` avoids an empty dimmed graph on toggle-off; existing e2e expects `bucket-chip-CANCELED` in Terminal group | S:80 R:90 A:85 D:75 |
| 6 | Certain | Style desktop and mobile toggles with `controlClass({ variant: "toggle", base, pressed: showCanceled })`, preserving single-row 1280px Frontier Strip fit and zero-overflow 375px mobile layout | Brief specifies `controlClass` + `aria-pressed`; `control.tsx` defines `variant: "toggle"` for latching buttons with call-site geometry; `plan-dag.spec.ts` asserts 1280px single-row strip fit | S:80 R:90 A:90 D:80 |
| 7 | Certain | Register `Plan: Toggle canceled issues` (`id: "plan-toggle-canceled"`) via optional `onToggleCanceled` in `buildPlanPageActions`, wired by `PlanPage` whenever `counts.CANCELED > 0` | Mirrors the `N > 0` UI toggle and matches `onPreviewArtifact`'s conditional registration pattern in `buildPlanPageActions` (Constitution V) | S:75 R:95 A:85 D:70 |
| 8 | Certain | Route all Inspector issue clicks (`Blocked By`, `Blocks`, `Sub-Issues`, parent) through `handleSelectIssue` which auto-enables `showCanceled` when targeting a hidden issue; derive `selectedIssue` from `visibleIssues` and clear `selectedKey` if hidden on toggle-off | Explicitly required by SHL-87 brief so no reference click dead-ends and Inspector selection always stays valid | S:90 R:90 A:90 D:85 |

8 assumptions (8 certain, 0 confident, 0 tentative, 0 unresolved).
