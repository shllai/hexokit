# Plan: Plan Issue Inspector Artifact Deduplication & Panel Resize

**Change**: 261227-oqbq-plan-inspector-dedupe-resize
**Intake**: `intake.md`

## Requirements

### Plan Artifacts: Preview Link Deduplication

#### R1: Canonical `/api/plans/{slug}/artifacts/*` Deduplication
`extractPlanArtifacts` (`app/frontend/src/lib/plan-artifacts.ts`) SHALL normalize `/api/plans/{slug}/artifacts/<path>` deduplication keys by canonical pathname, non-volatile query parameters (stripping `source` and `v`), and `#fragment`. Two repo-relative artifact candidates for the same canonical path whose `repo` values are compatible (identical, or at least one is empty or equals `defaultRepo`) MUST collapse into a single `PlanArtifact`, preferring the entry with an explicit non-empty `repo` (upgrading an earlier repo-less slot in place while preserving slot order and any non-basename explicit label). Two candidates for the same path with distinct explicit non-empty `repo` values (e.g., `repo=hexokit` vs `repo=shll-cli`) MUST remain separate.

- **GIVEN** an upstream `## Result` with `repo: hexokit` referencing `docs/wiki/gr-p1-grid-layout-prototype.html` and a decision issue without a `repo:` label (and no `defaultRepo`) referencing the same path
- **WHEN** `extractPlanArtifacts` runs across both sources
- **THEN** it returns one `PlanArtifact` whose `previewUrl` carries `repo=hexokit`
- **AND** when two sources reference the same path with distinct explicit repos (`hexokit` vs `shll-cli`), both artifacts are preserved

#### R2: `/present/...` Cache-Buster Deduplication
`extractPlanArtifacts` SHALL normalize `/present/...` deduplication keys by stripping the volatile `v` query parameter while preserving the pathname, other query parameters, and `#fragment`. The retained `PlanArtifact` SHALL preserve its original `previewUrl` and `displayPath`.

- **GIVEN** sources containing `/present/ws/abcdef12/gr-p1-grid-layout-prototype.html?v=1735000001` and `/present/ws/abcdef12/gr-p1-grid-layout-prototype.html?v=1735000999`
- **WHEN** `extractPlanArtifacts` runs
- **THEN** it returns exactly one `PlanArtifact` for that presented URL

#### R3: Cross-Form `/present/.../<basename>` and Repo-Path Collapsing
When sources reference the same file basename via both a `/present/.../<basename>` URL and a repo-relative `/api/plans/{slug}/artifacts/.../<basename>` path, `extractPlanArtifacts` MUST collapse them into a single `PlanArtifact`, preferring the durable `/api/plans/{slug}/artifacts/...` entry regardless of arrival order (upgrading an earlier `/present/` slot in place while preserving slot order and any custom non-basename markdown label). Genuinely distinct artifacts — different basenames, distinct repo-relative paths sharing a basename (e.g., `docs/v1/index.html` and `docs/v2/index.html`), or external `https://` / `/files/` / `/proxy/` URLs — MUST remain separate. `IssueInspector` and Clear Queue `CardView` MUST render a single preview button (`↗ Preview Artifact` for one unique artifact, one `↗ Preview <label>` per unique artifact when multiple distinct artifacts exist).

- **GIVEN** an upstream `## Result` containing both `/present/ws/abcdef12/gr-p1-grid-layout-prototype.html?v=123` and `docs/wiki/gr-p1-grid-layout-prototype.html`
- **WHEN** `extractIssueArtifacts` runs and `IssueInspector` or Clear Queue `CardView` renders
- **THEN** `extractIssueArtifacts` returns one durable `/api/plans/{slug}/artifacts/docs/wiki/gr-p1-grid-layout-prototype.html?...` entry
- **AND** both `IssueInspector` and Clear Queue `CardView` render a single `↗ Preview Artifact` button

### Plan Page: Resizable Issue Inspector Right Panel

#### R4: Desktop Pointer-Capture Resize Handle & Clamping
On desktop `/plan/$id` (`>= lg` / `1024px` DAG view), `PlanPage` (`app/frontend/src/components/plan/plan-page.tsx`) SHALL replace the hardcoded `342px` right column with a dynamic `--plan-inspector-width` CSS custom property (`lg:grid-cols-[minmax(0,1fr)_var(--plan-inspector-width)]`) and a desktop-only (`hidden lg:block`) `col-resize` drag handle (`rk-divider` / `rk-sash rk-sash-v` / `rk-grips rk-grips-v`, `role="separator"`, `aria-orientation="vertical"`, `aria-label="Resize issue inspector"`, `data-testid="issue-inspector-resize-handle"`) positioned along the left border of `<aside aria-label="Issue Inspector">`. The inspector width SHALL default to `342px` and clamp to `[280, Math.max(280, Math.min(680, Math.floor(containerWidth * 0.6)))]`, updating dynamically on `ResizeObserver` and `window` `resize` events. Dragging MUST capture the pointer (`setPointerCapture`), light `rk-sash-lit`, register `useOccludes("transient", isDragging)`, set `document.body.style.cursor = "col-resize"`, suppress text selection (`select-none`) and canvas pointer interference (`pointer-events-none`) while dragging, widen on leftward drag (`startWidth + (startX - clientX)`), and clean up all listeners on release/cancel/unmount. Below `lg` and on mobile (`MobilePlanView`), the handle MUST remain hidden and stacking/mobile layout MUST remain unchanged.

- **GIVEN** a desktop `/plan/$id` DAG view at `1280×800`
- **WHEN** the user drags `issue-inspector-resize-handle` left by `150px`
- **THEN** `<aside aria-label="Issue Inspector">` widens by `150px` (clamped within `[280, min(680, 60% of container)]`) while `DagCanvas` continues rendering smoothly beside it
- **AND** on mobile (`375×812`) or narrow (`< lg`) viewports, the resize handle is not visible

#### R5: Per-Viewer Width Persistence & Reset
`usePlanInspectorResize` (`app/frontend/src/components/plan/use-plan-inspector-resize.ts`) SHALL persist the viewer's preferred width in `localStorage` under `"hexokit-plan-inspector-width"` (wrapped in `try/catch` for both reads and writes per Constitution IV), restoring and clamping stored values on mount and falling back to `342px` on missing, non-numeric, or unreadable values. Double-clicking the resize handle MUST reset the width to `342px` and persist the reset. Window/container shrink clamping MUST clamp the rendered width without corrupting the stored preference when the user is not actively committing a resize.

- **GIVEN** the user drags the Issue Inspector to `500px` and reloads `/plan/$id`
- **WHEN** `PlanPage` mounts
- **THEN** `localStorage.getItem("hexokit-plan-inspector-width")` equals `"500"` and the Issue Inspector renders at `500px`
- **AND** double-clicking the resize handle resets the width to `342px` and updates `localStorage` to `"342"`

#### R6: Keyboard Accessibility & Command Palette Parity
The resize handle (`tabIndex={0}`) SHALL support keyboard adjustment (`ArrowLeft` widens by `24px` or `48px` with `Shift`, `ArrowRight` narrows by `24px` or `48px` with `Shift`, `Home` sets `280px`, `End` sets current max, `Enter` resets to `342px`) with clamping and persistence, and expose live `aria-valuenow`, `aria-valuemin`, and `aria-valuemax`. `buildPlanPageActions` (`app/frontend/src/lib/palette/plan.ts`) SHALL accept an optional `onResetInspectorWidth` callback registering `"Plan: Reset inspector width"` on desktop `/plan/$id` DAG view (Constitution V).

- **GIVEN** focus is on the `role="separator"` resize handle on desktop `/plan/$id`
- **WHEN** the user presses `ArrowLeft`, `ArrowRight`, `Home`, `End`, or `Enter`
- **THEN** the inspector width updates, clamps, persists to `localStorage`, and reflects in `aria-valuenow`
- **AND** the desktop DAG command palette registers `"Plan: Reset inspector width"`

### Design Decisions

#### Cross-Form Artifact Deduplication Prefers Durable `/api/plans/{id}/artifacts/*` URLs
**Decision**: Collapse `/present/.../<basename>` and `/api/plans/{slug}/artifacts/.../<basename>` pairs inside `extractPlanArtifacts()` in favor of the durable `/api/plans/{slug}/artifacts/...` entry while keeping first-seen slot order and any explicit custom label.
**Why**: Ephemeral `/present/` URLs expire when worktrees or presentation hashes rotate, whereas `GET /api/plans/{id}/artifacts/*` resolves across live worktrees, the base repo checkout, and git object blobs; deduplicating at extraction time fixes `IssueInspector`, Clear Queue `CardView`, and palette preview together.
**Rejected**: Deduplicating by raw `label` inside React components (would hide genuinely distinct files with identical labels like `docs/v1/index.html` vs `docs/v2/index.html` and would have to be duplicated across `IssueInspector` and `CardView`).
*Introduced by*: 261227-oqbq-plan-inspector-dedupe-resize

#### CSS Custom Property `--plan-inspector-width` + Zero-Column Overlay Divider
**Decision**: Drive the `lg:` grid track via `lg:grid-cols-[minmax(0,1fr)_var(--plan-inspector-width)]` and mount the `rk-divider` handle as a `hidden lg:block absolute top-0 bottom-0` overlay on the `relative` split container positioned at `right: ${width}px` with `translate-x-1/2`.
**Why**: Preserves `grid-cols-1` stacking below `lg` without JS media-query flash, avoids adding a third grid track, and keeps the full-height handle pinned while `<aside>` scrolls vertically.
**Rejected**: Inline `gridTemplateColumns` style (overrides `grid-cols-1` below `lg`) or placing the handle inside `<aside>` (scrolls away with long inspector content).
*Introduced by*: 261227-oqbq-plan-inspector-dedupe-resize

## Tasks

### Phase 2: Core Implementation

- [x] T001 Implement canonical `/api/plans/{slug}/artifacts/*`, `/present/` `?v=` stripping, and cross-form basename deduplication in `app/frontend/src/lib/plan-artifacts.ts` and add unit tests in `app/frontend/src/lib/plan-artifacts.test.ts` <!-- R1, R2, R3 --> <!-- rework: distinguish explicit source/query repo from defaultRepo so non-default explicit repo collapses with repo-less source inheriting defaultRepo in both arrival orders -->
- [x] T002 [P] Create `app/frontend/src/components/plan/use-plan-inspector-resize.ts` implementing pointer-capture drag resize, `useOccludes("transient", isDragging)`, `ResizeObserver` + window resize clamping (`[280, min(680, 60%)]`), `try/catch` `localStorage["hexokit-plan-inspector-width"]` persistence, double-click reset, and keyboard (`ArrowLeft`/`ArrowRight`/`Home`/`End`/`Enter`) controls <!-- R4, R5, R6 --> <!-- rework: guard pointerup persistence behind moved flag so zero-movement clicks do not overwrite stored wider preference -->
- [x] T003 Wire `usePlanInspectorResize` into `app/frontend/src/components/plan/plan-page.tsx` (`--plan-inspector-width`, `hidden lg:block` `rk-divider` handle, drag `select-none`/`pointer-events-none`) and add optional `onResetInspectorWidth` (`"Plan: Reset inspector width"`) to `app/frontend/src/lib/palette/plan.ts` and `app/frontend/src/lib/palette/plan.test.ts` <!-- R4, R5, R6 -->

### Phase 3: Verification & Evidence

- [x] T004 Add unit tests in `app/frontend/src/components/plan/plan-page.test.tsx` and `app/frontend/src/components/plan-clear-queue/drawer.test.tsx` covering deduplicated single-button artifact previews in `IssueInspector` and Clear Queue plus Issue Inspector drag resize, bounds clamping, `localStorage` persistence/error-safety, double-click reset, keyboard resize, window resize clamping, and palette reset <!-- R1, R2, R3, R4, R5, R6 --> <!-- rework: add zero-movement pointerup click test preserving stored wider preference on narrowed viewport -->
- [x] T005 Add Playwright E2E tests (with Constitution JSDoc intent comments) in `app/frontend/tests/e2e/plan-dag.spec.ts` / `app/frontend/tests/e2e/_plan-dag-mock.ts` and PR-evidence demo spec `app/frontend/tests/demo/plan-inspector-dedupe-resize.demo.ts`, then run frontend unit tests and Playwright E2E via `just` <!-- R1, R2, R3, R4, R5 -->

## Execution Order

- T002 blocks T003; T001 is independent and can proceed alongside T002.
- T001 and T003 block T004 and T005.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `extractPlanArtifacts` collapses `/api/plans/{slug}/artifacts/<path>` URLs differing only by `source=`, `v=`, or empty/default `repo=` while keeping distinct explicit non-empty repos separate, preferring the explicit-repo entry
- [x] A-002 R2: `extractPlanArtifacts` collapses `/present/...` URLs differing only by `?v=` cache-buster query param while preserving the retained entry's `previewUrl` and `displayPath`
- [x] A-003 R3: `extractPlanArtifacts` collapses `/present/.../<basename>` and `/api/plans/{slug}/artifacts/.../<basename>` pairs into one durable `/api/plans/.../artifacts/...` entry regardless of order, while preserving distinct basenames, distinct repo paths sharing a basename, and external/`/files/`/`/proxy/` URLs
- [x] A-004 R4: Desktop `/plan/$id` renders a `col-resize` pointer-capture `rk-divider` handle along the left border of `<aside aria-label="Issue Inspector">`, dynamically resizing `--plan-inspector-width` within `[280px, min(680px, 60% of container)]`, with `useOccludes("transient", isDragging)`, `select-none`, and `hidden lg:block` (unchanged below `lg` and on mobile)
- [x] A-005 R5: Inspector width persists in `localStorage["hexokit-plan-inspector-width"]` (try/catch guarded), restores clamped on reload, and resets to `342px` on double-click
- [x] A-006 R6: Resize handle exposes `role="separator"`, `aria-orientation="vertical"`, `aria-valuenow`/`min`/`max`, keyboard `ArrowLeft`/`ArrowRight`/`Home`/`End`/`Enter`, and desktop DAG palette registers `"Plan: Reset inspector width"`

### Behavioral Correctness

- [x] A-007 R3: `IssueInspector` and Clear Queue `CardView` render a single `↗ Preview Artifact` button (never two duplicate `↗ Preview <filename>` buttons) when an issue references the same artifact via presented URL and repo-relative path
- [x] A-008 R4: Dragging the right-side Issue Inspector handle left widens the panel and dragging right narrows it without interfering with `DagCanvas` pan or leaving leaked document listeners or body cursor styles on unmount/cancel

### Scenario Coverage

- [x] A-009 R1, R2, R3: Unit tests in `plan-artifacts.test.ts`, `plan-page.test.tsx`, and `drawer.test.tsx` verify all deduplication cases and single-button rendering
- [x] A-010 R4, R5, R6: Unit tests in `plan-page.test.tsx` and `palette/plan.test.ts` verify resize drag, clamping, persistence, double-click reset, keyboard navigation, window resize clamping, and palette action
- [x] A-011 R3, R4, R5: Playwright E2E tests in `plan-dag.spec.ts` pass via `just test-e2e` proving deduplicated preview buttons and persistent inspector resize across reload (and hidden handle on mobile)

### Edge Cases & Error Handling

- [x] A-012 R5: Corrupt, non-numeric, out-of-range, or throwing `localStorage` access degrades gracefully to clamped bounds / `342px` default without throwing
- [x] A-013 R4: Narrowing the viewport/container below the stored width clamps the rendered panel width cleanly so the DAG canvas retains at least 40% space

### Code Quality

- [x] A-014 Pattern consistency: New resize hook and divider markup follow `useSidebarResize` (`rk-divider`/`rk-sash`/`rk-grips`, `useOccludes`, pointer capture) and TypeScript type-narrowing conventions
- [x] A-015 No unnecessary duplication: Artifact deduplication lives solely in `plan-artifacts.ts` (shared by `IssueInspector`, `CardView`, and palette); no duplicated dedupe logic in components
- [x] A-016 Test intent comments: Every new/modified Playwright `test()` in `plan-dag.spec.ts` and demo spec carries a Constitution-compliant JSDoc block with **Proves:** and **Steps:**
- [x] A-017 Frontend typecheck and tests pass cleanly via `just test-frontend` and `just lint` / `tsc --noEmit`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)

## Deletion Candidates

- None — this change replaces `artifactDedupeKey` and the fixed `342px` grid track in place without making other existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Colocate the new hook at `app/frontend/src/components/plan/use-plan-inspector-resize.ts` | Only `PlanPage` mounts the Issue Inspector split; colocation keeps plan-specific constants and logic self-contained | S:90 R:95 A:95 D:90 |
| 2 | Confident | Keyboard step on `role="separator"` is `24px` (`48px` with `Shift`), `Home` = min (`280px`), `End` = max, `Enter` = default (`342px`) | Standard WAI-ARIA Window Splitter semantics with clean keyboard reset parity alongside double-click | S:80 R:95 A:90 D:85 |

2 assumptions (1 certain, 1 confident, 0 tentative).
