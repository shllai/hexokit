# Intake: Plan DAG Canvas Zoom and Container Drag Ergonomics

**Change**: 261228-f4d8-plan-dag-zoom-container-drag
**Created**: 2026-12-28

## Origin

Initiated via `/fab-proceed` with a concrete four-part specification targeting `app/frontend/src/components/plan/dag-canvas.tsx` and its unit, e2e, and PR-evidence tests.

> Improve Plan DAG canvas zoom and pan ergonomics in `app/frontend/src/components/plan/dag-canvas.tsx`.
>
> Three concrete UX issues to fix:
> 1. Zoom anchored at mouse cursor (not top-left `(0, 0)`), and `+` / `−` zoom control buttons anchored around the viewport center.
> 2. Reduce zoom sensitivity & make it proportional to wheel/pinch delta using a non-passive `wheel` event listener, `deltaMode` normalization, and clamped smooth exponential scaling (`Math.exp(-clampedDelta * k)`).
> 3. Allow dragging/panning the canvas from the container body — restrict container selection (`pointer-events-auto`, `data-dag-interactive="true"`, `role="button"`, `tabIndex={0}`, `cursor-pointer`, `aria-label`, `onClick`, `onKeyDown`) to the container's title/header bar while making the outer container frame non-interactive for pointer drag (`pointer-events-none`, keeping `data-testid="container-frame-${key}"`).
> 4. Verification & PR evidence: targeted unit tests (`just test-frontend`), Playwright `plan-dag` e2e tests (`just test-e2e plan-dag`), and `just demo` PR evidence per Constitution § PR Evidence.

## Why

The desktop `/plan/$id` DAG canvas (`DagCanvas`) currently has three ergonomic defects that make inspecting multi-wave plans frustrating on both trackpads and mice:

1. **Top-left zoom drift**: `handleWheel` and the `+`/`−` buttons only mutate `scale` while leaving `pan` untouched on an `origin-top-left` transform (`translate(pan.x, pan.y) scale(scale)`). Zooming pulls the node under the pointer toward or away from `(0, 0)`, forcing constant manual re-panning.
2. **Hyper-sensitive fixed-step wheel zoom**: `handleWheel` uses a fixed `±0.06` step regardless of `e.deltaY` magnitude (`const step = e.deltaY > 0 ? -0.06 : 0.06`) and attaches via React's passive `onWheel`. Trackpads emitting dozens of tiny wheel events per second slam immediately into `MIN_SCALE` or `MAX_SCALE`, and trackpad pinch (`ctrlKey: true`) fights browser page zoom because `preventDefault()` cannot fire on a passive listener.
3. **Un-draggable container bodies**: Parent `CONTAINER` frames span large areas of the DAG and currently put `data-dag-interactive="true"`, `role="button"`, `cursor-pointer`, and `onClick` on the entire outer `<div>`. Starting a drag anywhere in the empty background of a container is intercepted by `[data-dag-interactive]`, preventing canvas pan and accidentally selecting the container instead.

Fixing all three together restores standard graph-canvas ergonomics (cursor-pinned smooth zoom, center-anchored button zoom, full-background panning including through container bodies) while preserving keyboard and pointer container selection through the container title bar.

## What Changes

### 1. Cursor-Anchored Wheel Zoom & Center-Anchored Button Zoom (`app/frontend/src/components/plan/dag-canvas.tsx`)

- Combine `scale` and `pan` (`x`, `y`) into a single atomic transform state (`{ scale, x, y }`, keeping floating-point precision in state and rounding only for `dag-zoom-pct` display `Math.round(scale * 100)%`) so rapid wheel events update `scale` and `pan` in lockstep without stale closures or quantization drift.
- Implement a pure anchor-zoom helper `zoomViewportAt(view, targetScale, anchorX, anchorY)`:
  - Clamps `targetScale` to `[MIN_SCALE, MAX_SCALE]` (`0.45` .. `1.5`).
  - If `nextScale === view.scale`, returns `view` unchanged.
  - Maps the viewport-relative anchor `(anchorX, anchorY)` into world coordinates:
    - `worldX = (anchorX - view.x) / view.scale`
    - `worldY = (anchorY - view.y) / view.scale`
  - Computes `nextX = anchorX - worldX * nextScale` and `nextY = anchorY - worldY * nextScale` so the exact world point under `(anchorX, anchorY)` stays pinned.
- On wheel events, compute `(mx, my)` relative to `viewportRef.current.getBoundingClientRect()` (`e.clientX - rect.left`, `e.clientY - rect.top`) and apply `zoomViewportAt(prev, nextScale, mx, my)`.
- On `+` and `−` zoom buttons, compute viewport center `(cx, cy)` from `viewportRef.current.getBoundingClientRect()` (falling back to `clientWidth`/`clientHeight` or `760`/`540`) and apply `zoomViewportAt(prev, targetScale, cx, cy)` with a `±0.1` step.

### 2. Non-Passive, Delta-Proportional Exponential Wheel/Pinch Zoom (`app/frontend/src/components/plan/dag-canvas.tsx`)

- Replace React's `onWheel` prop on `dag-viewport` with a native `wheel` event listener registered in `useEffect` on `viewportRef.current` with `{ passive: false }` (cleaned up on unmount).
- Normalize `deltaMode` cleanly via a helper `normalizeWheelDelta(deltaY, deltaMode, pageHeight)`:
  - `DOM_DELTA_PIXEL` (0): `deltaY`
  - `DOM_DELTA_LINE` (1): `deltaY * 16`
  - `DOM_DELTA_PAGE` (2): `deltaY * pageHeight`
- Ignore events with normalized delta `=== 0` (leaving purely horizontal scroll untouched without `preventDefault()`). For non-zero zoom deltas, call `e.preventDefault()` so browser pinch-zoom and ancestor scroll containers do not fight canvas zoom.
- Clamp normalized delta to `[-MAX_WHEEL_DELTA_PX, MAX_WHEEL_DELTA_PX]` (`MAX_WHEEL_DELTA_PX = 80`) and compute exponential scaling via `prevScale * Math.exp(-clampedDelta * sensitivity)`:
  - Use gentle scroll sensitivity (`WHEEL_ZOOM_SENSITIVITY = 0.0012`) for regular scroll/wheel events so a small 4px trackpad tick scales by ~0.5% (instead of ±6%) and a notched mouse wheel detent (`±100px`, clamped to `±80px`) scales by ~10%.
  - Use pinch sensitivity (`PINCH_ZOOM_SENSITIVITY = 0.004`) when `e.ctrlKey || e.metaKey` (trackpad pinch gesture, which emits smaller pixel totals per gesture) so pinch feels smooth and responsive while tiny 2–4px pinch ticks remain gentle (~0.8%–1.6%) and bounded.

### 3. Container Body Drag-Pan & Title-Bar-Only Container Selection (`app/frontend/src/components/plan/dag-canvas.tsx`)

- Outer container frame (`data-testid="container-frame-${key}"`):
  - Remove `role="button"`, `tabIndex`, `data-dag-interactive`, `cursor-pointer`, `aria-label`, `onClick`, and `onKeyDown`.
  - Add `pointer-events-none` so pointer-down anywhere inside a container's empty body passes through to `dag-viewport` and initiates smooth canvas panning without selecting the container.
  - Keep `data-testid="container-frame-${key}"`, dimensions, background, dimmed opacity (`opacity-25` / `opacity-100`), and selected border/ring styling intact.
- Container title/header bar (`data-testid="container-header-${key}"`):
  - Wrap the top strip (`▭ {key}`, bucket badge, `{doneCount}/{totalCount} sub-issues Done`, container title, and progress bar) in an interactive header `<div>` carrying `pointer-events-auto`, `data-dag-interactive="true"`, `role="button"`, `tabIndex={0}`, `cursor-pointer`, `aria-label="Container ${key}: ${cont.issue.title} (${cont.doneCount}/${cont.totalCount} sub-issues Done)"`, `onClick={(e) => { e.stopPropagation(); onSelectIssue(key); }}`, and `onKeyDown` (`Enter` / `Space`).
  - Add subtle hover (`hover:bg-signal-purple/10`) and keyboard focus-visible ring styling on the title bar.
- Pointer pan polish on `dag-viewport`:
  - Only initiate drag on primary button (`e.button === 0`) when the target is not inside `[data-dag-interactive]`.
  - Handle `onPointerCancel={stopDrag}` alongside `onPointerUp` / `onPointerLeave`.

### 4. Tests & PR Evidence

- Update existing container selection clicks to target `container-header-SHL-9`:
  - `app/frontend/src/components/plan/plan-page.test.tsx`
  - `app/frontend/tests/e2e/plan-dag.spec.ts`
  - `app/frontend/tests/demo/plan-dag.demo.ts`
- Add dedicated colocated unit tests in `app/frontend/src/components/plan/dag-canvas.test.tsx` proving:
  - Wheel zoom preserves the world point under the cursor across zoom-in and zoom-out at non-origin cursor positions.
  - `+` and `−` zoom buttons preserve the world point at the center of the viewport.
  - Small trackpad wheel/pinch deltas produce gentle, bounded scale steps (far smaller than ±6% per tick), large deltas clamp cleanly, `deltaMode` (pixel/line/page) normalizes accurately, and the native non-passive listener calls `preventDefault()`.
  - Dragging inside a container body (`container-frame-SHL-9` / viewport) pans the canvas without selecting the container, while clicking or keyboard-activating `container-header-SHL-9` selects `SHL-9`.
- Add a dedicated Playwright e2e test in `app/frontend/tests/e2e/plan-dag.spec.ts` (with Constitution-compliant JSDoc **Proves:** and **Steps:** comment) verifying cursor-anchored wheel zoom, gentle bounded trackpad scale deltas, dragging inside `container-frame-SHL-9` body panning the canvas without selecting `SHL-9`, and clicking `container-header-SHL-9` selecting `SHL-9`.
- Add a Playwright demo spec `app/frontend/tests/demo/plan-dag-zoom-pan.demo.ts` that runs cleanly on both `--before` (base branch) and `--after` (PR branch) via `just demo plan-dag-zoom-pan --before --desktop-only` (desktop-only because `DagCanvas` does not render on mobile, where `MobilePlanView` renders unchanged) to capture Before/After PR evidence.

## Affected Memory

- `hexokit/plan-machine`: (modify) Update `DAG Layout & Canvas` bullet under `Requirement: Dedicated /plan/$id DAG view & policy switcher` to document cursor-anchored delta-proportional wheel/pinch zoom, viewport-center `+`/`−` button zoom, non-interactive `pointer-events-none` container frame bodies for drag-panning, and title-bar-only container selection (`container-header-${key}`).

## Impact

- `app/frontend/src/components/plan/dag-canvas.tsx` — primary implementation (atomic transform state, anchor-zoom math, non-passive wheel listener, container frame/header split).
- `app/frontend/src/components/plan/dag-canvas.test.tsx` — new colocated Vitest unit tests.
- `app/frontend/src/components/plan/plan-page.test.tsx` — update container click target to `container-header-SHL-9`.
- `app/frontend/tests/e2e/plan-dag.spec.ts` — update container click target and add zoom/pan/container-drag e2e test.
- `app/frontend/tests/demo/plan-dag.demo.ts` — update container click target to `container-header-SHL-9`.
- `app/frontend/tests/demo/plan-dag-zoom-pan.demo.ts` — new desktop-only Before/After PR evidence demo spec.
- `docs/memory/hexokit/plan-machine.md` — hydrate DAG canvas interaction contract.

## Open Questions

None — all requirements, math, element structure, and test expectations are specified cleanly.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Store `scale` and `pan` (`x`, `y`) as one atomic floating-point state object and round only the displayed percentage (`dag-zoom-pct`) | Prevents stale-closure desync between `scale` and `pan` on rapid wheel ticks and eliminates rounding quantization deadzones on small trackpad deltas | S:90 R:95 A:95 D:95 |
| 2 | Confident | Use `MAX_WHEEL_DELTA_PX = 80`, `WHEEL_ZOOM_SENSITIVITY = 0.0012` for regular wheel/scroll, and `PINCH_ZOOM_SENSITIVITY = 0.004` when `ctrlKey` or `metaKey` is set | Produces ~0.5% per 4px trackpad scroll tick, ~1.6% per 4px trackpad pinch tick, and ~10% per notched mouse wheel detent — smooth and controllable across both input devices | S:75 R:95 A:80 D:75 |
| 3 | Certain | Keep `data-testid="container-frame-${key}"` on the `pointer-events-none` outer frame and add `data-testid="container-header-${key}"` on the interactive title/header bar wrapping the top strip (`▭ key`, bucket badge, done/total count, title, progress bar) | Preserves existing visibility/opacity/text assertions on `container-frame-*` while isolating pointer and keyboard selection to the container title bar per user spec | S:95 R:95 A:95 D:90 |
| 4 | Certain | Record desktop-only Before/After PR evidence via `just demo plan-dag-zoom-pan --before --desktop-only` | `DagCanvas` renders only on desktop (`!isMobile`); mobile renders `MobilePlanView` unchanged, matching Constitution § PR Evidence's desktop-only carve-out for surfaces that do not render on mobile | S:90 R:95 A:95 D:95 |

4 assumptions (3 certain, 1 confident, 0 tentative, 0 unresolved).
