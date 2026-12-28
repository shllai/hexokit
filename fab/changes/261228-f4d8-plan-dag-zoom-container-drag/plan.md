# Plan: Plan DAG Canvas Zoom and Container Drag Ergonomics

**Change**: 261228-f4d8-plan-dag-zoom-container-drag
**Intake**: `intake.md`

## Requirements

### Plan Machine: DAG Canvas Zoom & Pan Ergonomics

#### R1: Cursor-Anchored Wheel Zoom & Viewport-Center Button Zoom
`DagCanvas` (`app/frontend/src/components/plan/dag-canvas.tsx`) MUST anchor wheel/pinch zoom at the mouse cursor position relative to `viewportRef.current.getBoundingClientRect()`, and MUST anchor `+` / `−` zoom button clicks at the center of the viewport, updating `scale` and `pan` (`x`, `y`) atomically in a single transform state so the exact world coordinate under the anchor point remains pinned.

- **GIVEN** the DAG canvas is rendered at `{ scale: s, x: px, y: py }` and the pointer is at viewport-relative coordinates `(mx, my)` with world point `worldX = (mx - px) / s`, `worldY = (my - py) / s`
- **WHEN** a wheel zoom event changes scale to `s'` (clamped within `[0.45, 1.5]`)
- **THEN** the updated pan coordinates satisfy `px' = mx - worldX * s'` and `py' = my - worldY * s'`
- **AND** the world point under `(mx, my)` after zoom equals `(worldX, worldY)`

- **GIVEN** the DAG canvas is rendered inside a viewport of width `W` and height `H`
- **WHEN** the user clicks the `+` (`Zoom in`) or `−` (`Zoom out`) control button
- **THEN** `scale` adjusts by `±0.1` (clamped within `[0.45, 1.5]`) anchored at `(W / 2, H / 2)` so the world point at viewport center remains pinned

#### R2: Non-Passive Delta-Proportional Exponential Wheel/Pinch Zoom
`DagCanvas` MUST attach a native `wheel` event listener to `viewportRef.current` with `{ passive: false }` (cleaned up on unmount), normalize `e.deltaMode` (`DOM_DELTA_PIXEL`, `DOM_DELTA_LINE`, `DOM_DELTA_PAGE`), clamp the normalized delta, call `e.preventDefault()` for non-zero zoom deltas, and compute the next scale using smooth delta-proportional exponential scaling `prevScale * Math.exp(-clampedDelta * k)` with gentle sensitivity for both trackpad scroll/pinch and notched mouse wheels.

- **GIVEN** the DAG canvas is mounted at scale `1.0`
- **WHEN** a small trackpad wheel event (`deltaY = ±4`, `DOM_DELTA_PIXEL`, with or without `ctrlKey`) fires on `dag-viewport`
- **THEN** `e.preventDefault()` is called and the scale changes smoothly by far less than `±6%` (gentle, bounded, proportional to delta)

- **GIVEN** a wheel event fires with `deltaMode === DOM_DELTA_LINE` or `DOM_DELTA_PAGE` or an extreme pixel magnitude (e.g. `deltaY = 500`)
- **WHEN** the wheel handler normalizes and clamps the delta
- **THEN** line and page deltas convert cleanly into pixel equivalents before clamping to `[-80, 80]` so no single event jumps abruptly across the entire zoom range

- **GIVEN** a wheel event fires with `deltaY === 0` (e.g. pure horizontal scroll)
- **WHEN** the wheel handler runs
- **THEN** scale and pan are unchanged and `e.preventDefault()` is not called

#### R3: Container Body Drag-Pan & Title-Bar-Only Container Selection
`DagCanvas` MUST allow pointer-drag panning from anywhere inside a `CONTAINER` frame's empty body without selecting the container, while restricting container selection (pointer click and keyboard `Enter` / `Space`) exclusively to the container's title/header bar (`data-testid="container-header-${key}"`).

- **GIVEN** a `CONTAINER` parent issue frame (`data-testid="container-frame-${key}"`) is rendered on the DAG canvas
- **WHEN** the user presses pointer-down and drags inside the container's empty body (outside leaf cards and outside the title bar)
- **THEN** the outer container frame has `pointer-events-none` and no `data-dag-interactive` / `onClick`, so the canvas pans smoothly (`translate(x, y)` updates)
- **AND** `onSelectIssue` is NOT called for the container

- **GIVEN** a `CONTAINER` parent issue frame is rendered on the DAG canvas
- **WHEN** the user clicks or activates with `Enter` / `Space` the container's title/header bar (`data-testid="container-header-${key}"`, carrying `pointer-events-auto`, `data-dag-interactive="true"`, `role="button"`, `tabIndex={0}`, `cursor-pointer`, and `aria-label`)
- **THEN** `onSelectIssue(key)` is called to select the container and open it in the Issue Inspector
- **AND** canvas drag-panning is not initiated

#### R4: Regression Coverage & Before/After PR Evidence
Existing unit, e2e, and demo tests that selected a container by clicking `container-frame-SHL-9` MUST be updated to target `container-header-SHL-9` while preserving visibility/content checks on `container-frame-SHL-9`; dedicated Vitest unit tests, Playwright e2e tests (with Constitution-compliant JSDoc intent comments), and a desktop-only `just demo` Before/After recording MUST verify all three ergonomics fixes.

- **GIVEN** the updated `DagCanvas` implementation
- **WHEN** `just test-frontend` and `just test-e2e plan-dag` run on the isolated worktree rig
- **THEN** all existing and newly added unit and Playwright e2e tests pass, proving cursor-anchored wheel zoom, gentle bounded trackpad deltas, container-body drag panning without selection, and title-bar container selection

- **GIVEN** the new desktop-only demo spec `app/frontend/tests/demo/plan-dag-zoom-pan.demo.ts`
- **WHEN** `just demo plan-dag-zoom-pan --before --desktop-only` runs
- **THEN** both Before (base branch) and After (PR branch) recordings complete and visibly show the zoom/pan/container-drag improvement

### Design Decisions

#### Atomic floating-point transform state (`{ scale, x, y }`)
**Decision**: Store `scale`, `x`, and `y` in one `useState` object without rounding intermediate values, rounding only `Math.round(scale * 100)%` for the zoom readout.
**Why**: Keeps `scale` and `pan` synchronized across rapid wheel events and avoids quantization deadzones where small trackpad deltas (< 0.01) would be swallowed by `toFixed(2)`.
**Rejected**: Separate `scale` and `pan` states with `toFixed(2)` rounding, which caused stale closures on rapid wheel events and deadzones for gentle trackpad scaling.
*Introduced by*: 261228-f4d8-plan-dag-zoom-container-drag

#### Separate `pointer-events-none` outer frame and `pointer-events-auto` header button
**Decision**: Keep `data-testid="container-frame-${key}"` on the `pointer-events-none` outer container frame and place interactive selection attributes (`data-testid="container-header-${key}"`, `data-dag-interactive="true"`, `role="button"`, `tabIndex={0}`, `pointer-events-auto`, `onClick`, `onKeyDown`) exclusively on the top title/header bar.
**Why**: Preserves existing frame visibility, opacity, and sub-issue progress assertions while letting pointer-down anywhere in the container body pass through to `dag-viewport` for smooth panning.
**Rejected**: Filtering container clicks by mouse-drag distance threshold on the outer frame, which still blocked `[data-dag-interactive]` pan initiation and felt ambiguous when clicking empty space.
*Introduced by*: 261228-f4d8-plan-dag-zoom-container-drag

## Tasks

### Phase 2: Core Implementation

- [x] T001 Implement atomic transform state (`{ scale, x, y }`), cursor-anchored wheel zoom + viewport-center `+`/`−` button zoom (`zoomViewportAt`), and non-passive delta-proportional exponential wheel listener with `deltaMode` normalization (`normalizeWheelDelta`, `computeWheelZoomScale`) in `app/frontend/src/components/plan/dag-canvas.tsx` <!-- R1, R2 -->
- [x] T002 Refactor container frames in `app/frontend/src/components/plan/dag-canvas.tsx` so the outer `container-frame-${key}` div is `pointer-events-none` (non-interactive for drag-panning) and only the top title/header bar (`container-header-${key}`) carries `pointer-events-auto`, `data-dag-interactive="true"`, `role="button"`, `tabIndex={0}`, `cursor-pointer`, `aria-label`, `onClick`, and `onKeyDown`; harden primary-button + pointer-cancel pan handling <!-- R3 -->

### Phase 3: Integration & Verification

- [x] T003 [P] Add colocated Vitest unit tests in `app/frontend/src/components/plan/dag-canvas.test.tsx` covering cursor-anchored wheel zoom, viewport-center `+`/`−` button zoom, gentle bounded trackpad deltas, `deltaMode` normalization, non-passive `preventDefault()`, container-body drag-pan without selection, and title-bar pointer/keyboard selection; update the container click in `app/frontend/src/components/plan/plan-page.test.tsx` to `container-header-SHL-9` <!-- R1, R2, R3, R4 -->
- [x] T004 [P] Update container click in `app/frontend/tests/e2e/plan-dag.spec.ts` to `container-header-SHL-9` and add a Constitution-documented Playwright e2e test proving cursor-anchored wheel zoom, gentle bounded trackpad scale steps, container-body drag panning without selection, and title-bar selection <!-- R1, R2, R3, R4 -->
- [x] T005 [P] Update container click in `app/frontend/tests/demo/plan-dag.demo.ts` to `container-header-SHL-9` and create `app/frontend/tests/demo/plan-dag-zoom-pan.demo.ts` for Before/After desktop PR evidence via `just demo plan-dag-zoom-pan --before --desktop-only` <!-- R4 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: Wheel zoom anchors at the mouse cursor relative to `viewportRef` (`(mx - x) / scale` preserved before and after zoom) and `+`/`−` zoom buttons anchor at the viewport center — verified in `dag-canvas.tsx` (`zoomViewportAt`, `zoomByButton`, `onWheel`), `dag-canvas.test.tsx`, and `plan-dag.spec.ts`
- [x] A-002 R2: `dag-viewport` uses a native `{ passive: false }` `wheel` listener that normalizes `deltaMode` (pixel/line/page), clamps delta, calls `preventDefault()` when zooming, and applies smooth delta-proportional exponential scaling (`Math.exp(-clampedDelta * k)`) — verified in `dag-canvas.tsx` and `dag-canvas.test.tsx`
- [x] A-003 R3: Outer `container-frame-${key}` is `pointer-events-none` with no `data-dag-interactive` or `onClick`, allowing smooth canvas drag-panning from inside a container body without selecting the container, while `container-header-${key}` carries `pointer-events-auto`, `data-dag-interactive="true"`, `role="button"`, `tabIndex={0}`, `cursor-pointer`, `aria-label`, `onClick`, and `onKeyDown` — verified in `dag-canvas.tsx`, `dag-canvas.test.tsx`, and `plan-dag.spec.ts`

### Behavioral Correctness

- [x] A-004 R2: Small trackpad wheel/pinch deltas (e.g., `deltaY = ±4`) produce gentle, bounded scale steps well below `±6%` instead of fixed `±0.06` jumps — verified in `dag-canvas.test.tsx` and `plan-dag.spec.ts`
- [x] A-005 R3: Existing container visibility/opacity/text assertions on `container-frame-SHL-9` remain intact while container selection tests target `container-header-SHL-9` — verified across `plan-page.test.tsx`, `plan-dag.spec.ts`, and `plan-dag.demo.ts`

### Scenario Coverage

- [x] A-006 R4: `app/frontend/src/components/plan/dag-canvas.test.tsx` and `app/frontend/src/components/plan/plan-page.test.tsx` pass via `just test-frontend` — 26/26 passed (`tsc --noEmit && vite build` clean)
- [x] A-007 R4: `app/frontend/tests/e2e/plan-dag.spec.ts` passes via `just test-e2e plan-dag`, including the new zoom/pan/container-drag Playwright test with valid JSDoc **Proves:** and **Steps:** intent comments — all 17 tests passed via `just test-e2e tests/e2e/plan-dag.spec.ts`
- [x] A-008 R4: `just demo plan-dag-zoom-pan --before --desktop-only` succeeds and produces Before/After desktop recordings — `.demo/plan-dag-zoom-pan-before-desktop.webm` (7.1M) and `.demo/plan-dag-zoom-pan-after-desktop.webm` (7.7M)

### Edge Cases & Error Handling

- [x] A-009 R1: Wheel zoom at `MIN_SCALE` (`0.45`) or `MAX_SCALE` (`1.5`) boundary clamps cleanly without drifting `pan` coordinates — verified in `dag-canvas.test.tsx`
- [x] A-010 R2: Zero `deltaY` wheel events do not alter transform or call `preventDefault()`, and non-primary pointer buttons (`e.button !== 0`) do not initiate drag pan — verified in `dag-canvas.test.tsx`

### Code Quality

- [x] A-011 Pattern consistency: New helpers, constants, and tests follow existing frontend TypeScript/React/Vitest/Playwright patterns with no magic numbers or unguarded type assertions — verified in diff review
- [x] A-012 No unnecessary duplication: Shared `zoomViewportAt` helper drives both wheel zoom and `+`/`−` button zoom; comments state only non-obvious contracts/invariants per `fab/project/code-quality.md` — verified in diff review

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change replaces the old React `onWheel` handler and moves container interactivity to the title bar without leaving redundant code.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Export pure math helpers (`normalizeWheelDelta`, `computeWheelZoomScale`, `zoomViewportAt`) directly from `dag-canvas.tsx` | Keeps the zoom logic colocated with `DagCanvas` without introducing an extra file while enabling direct unit testing alongside component DOM tests | S:90 R:95 A:95 D:95 |
| 2 | Confident | Use `LINE_HEIGHT_PX = 16`, `MAX_WHEEL_DELTA_PX = 80`, `WHEEL_ZOOM_SENSITIVITY = 0.0012`, `PINCH_ZOOM_SENSITIVITY = 0.004`, and `BUTTON_ZOOM_STEP = 0.1` as named module constants | Avoids magic numbers (per `code-quality.md`) and calibrates gentle trackpad scroll (~0.5% per 4px tick), smooth trackpad pinch (~1.6% per 4px tick), and familiar mouse-wheel detents (~10% per notch) | S:75 R:95 A:85 D:80 |

2 assumptions (1 certain, 1 confident, 0 tentative).
