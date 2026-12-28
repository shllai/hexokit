# Plan: Fix Multi-Pane GridTerminal Perf, Webview Self-Embed Guard & hexomuxd Teardown

**Change**: 261228-vuei-grid-terminal-perf-webview-teardown
**Intake**: `intake.md`

## Requirements

### Grid Terminal: Imperative Rendering & Accessible Layer

#### R1: Decouple `<GridTerminal>` Canvas Painting from Per-Frame React Re-Renders
`<GridTerminal>` (`app/frontend/src/components/grid-terminal/grid-terminal.tsx`) SHALL paint incoming HMXP `GRID_SNAPSHOT` and `GRID_UPDATE` frames directly through `GridRendererEngine`'s `requestAnimationFrame` loop without invoking React `setState` (`setPresented`) on steady-state frames. `scrollOffset` state SHALL update only when the numeric scroll offset changes, hidden IME `<textarea>` anchor coordinates SHALL update imperatively on the DOM element's `style`, and FindBar live search refresh SHALL trigger only while `findOpen && findQuery` is active.

- **GIVEN** a mounted `<GridTerminal>` subscribed to an active HMXP stream with FindBar closed and `scrollOffset === 0`
- **WHEN** 20 consecutive `GRID_UPDATE` frames arrive on the WebSocket
- **THEN** `<GridTerminal>` incurs zero React component re-renders while scheduling and painting updated frames through `GridRendererEngine.requestRender(paneId)`
- **AND** IME `<textarea>` anchor coordinates stay aligned with the terminal cursor on focus/composition and FindBar still refreshes matches when `findOpen && findQuery` is non-empty.

#### R2: Lazy / Throttled `<AccessibleTextLayer>` Synchronization
`<AccessibleTextLayer>` (`app/frontend/src/components/grid-terminal/accessible-layer.tsx`) SHALL NOT rebuild its DOM row tree on every incoming terminal frame. It SHALL support pull-based imperative synchronization (`getSnapshot` + `scheduleSync`) that coalesces live stream bursts with a trailing debounce/throttle of at least `250 ms` (`ACCESSIBLE_SYNC_INTERVAL_MS = 250`), skips `setLines` when computed row strings are shallowly equal to the prior rendered lines, and flushes promptly on initial snapshot, terminal focus, or scrollback offset changes while preserving `role="log"`, `aria-label`, `data-testid="grid-accessible-layer"`, bounded `<= maxVisibleRows` child rows, and `aria-live="polite"` status.

- **GIVEN** a mounted `<GridTerminal>` receiving 10–60 Hz live stream updates
- **WHEN** rapid `GRID_UPDATE` bursts arrive over 200 ms
- **THEN** `<AccessibleTextLayer>` performs at most one debounced DOM text-mirror update after the ≥250 ms interval rather than rebuilding DOM nodes per frame
- **AND** when text stabilizes or the user focuses/scrolls the terminal, the semantic `role="log"` text mirror reflects the current viewport rows with `<= maxVisibleRows` children.

### Grid Terminal: Priority Scheduling & Software-GL Avoidance

#### R3: Focused-Only High Stream Priority & Non-Disruptive Priority Switching
`GridTerminalSurface` (`app/frontend/src/components/grid/surfaces/grid-terminal-surface.tsx`) SHALL assign `priority="high"` exclusively when `activeInStack && focused`, `priority="normal"` when `activeInStack && !focused`, and `priority="paused"` when `!activeInStack`. `<GridTerminal>` SHALL apply changes to `priority` and `maxFps` on an active stream via `GridStreamHandle.setPriority(...)` and synchronize `focused` becoming `true` via `handle.focus()` without unsubscribing or re-subscribing the HMXP stream.

- **GIVEN** a Grid tab with two visible split terminals (Pane A focused, Pane B unfocused) and one hidden stacked terminal (Pane C)
- **WHEN** the surfaces render and focus then moves from Pane A to Pane B
- **THEN** initially Pane A has `priority="high"`, Pane B has `priority="normal"`, and Pane C has `priority="paused"`
- **AND** moving focus to Pane B calls `setPriority("normal")` on Pane A and `setPriority("high")` + `focus()` on Pane B without calling `unsubscribe()` or issuing a new `subscribe` op.

#### R4: Software WebGL2 Detection & Direct Canvas2D Fallback
`WebGL2Backend` (`app/frontend/src/lib/hexomux/renderer/webgl2-backend.ts`) and `GridRendererEngine` (`app/frontend/src/lib/hexomux/renderer/engine.ts`) SHALL detect software WebGL2 rasterizers (`SwiftShader`, `llvmpipe`, `softpipe`, `Software`, `Basic Render Driver`, `Mesa OffScreen`, `Microsoft Basic Render`) via `WEBGL_debug_renderer_info` (`UNMASKED_RENDERER_WEBGL` / `UNMASKED_VENDOR_WEBGL`) and `gl.RENDERER` / `gl.VENDOR`. When `preferredBackend === "auto"`, `GridRendererEngine` SHALL skip software WebGL2 (disposing any probe context so `webglContextCount === 0`) and select `Canvas2DBackend` directly, and `WebGPUBackend` SHALL skip software fallback adapters (`adapter.isFallbackAdapter === true`) under `"auto"`. Hardware WebGL2/WebGPU and explicit `preferredBackend="webgl2"` overrides SHALL continue to select their requested GPU backend.

- **GIVEN** a Chromium environment reporting `Google SwiftShader` (or `llvmpipe` / `Microsoft Basic Render Driver`) via `WEBGL_debug_renderer_info` or `gl.RENDERER`
- **WHEN** `GridRendererEngine` initializes with `preferredBackend="auto"`
- **THEN** `activeBackend` is `"canvas2d"`, `webglContextCount` is `0`, and zero offscreen WebGL2 → 2D `drawImage` readback stalls occur
- **AND WHEN** a hardware GPU renderer string is reported, `preferredBackend="auto"` selects `"webgl2"` (or `"webgpu"` if available)
- **AND WHEN** `preferredBackend="webgl2"` is explicitly requested, `activeBackend` is `"webgl2"` so explicit context-loss testing remains functional.

### Grid Webview: Self-Embed Guard

#### R5: Restrict Same-Origin Webview URLs to Host-Served Content Prefixes
`GridWebviewSurface` (`app/frontend/src/components/grid/surfaces/grid-webview-surface.tsx`) SHALL validate webview URLs with a pure helper (`validateGridWebviewUrl`) that permits cross-origin `http:`/`https:` URLs and restricts any same-origin URL (root-relative `/` or absolute matching current origin, after path normalization via `new URL(raw, origin).pathname`) strictly to `/present/`, `/proxy/`, `/files/`, and `/api/plans/<id>/artifacts/` (`^/api/plans/[^/]+/artifacts(/|$)`). Same-origin HexoKit SPA routes (`/`, `/grid`, `/grid/...`, `/plan/...`, `/board/...`), other non-content same-origin paths, and path-traversal bypasses (`/present/../grid/...`) SHALL be rejected both at address-bar submission (inline error, `onUpdateUrl` not invoked) and when rendering a stored `resource.webview.url` (`GridSurfaceStateOverlay` with `state="blocked"`, zero `<WebFrameIframe>` mounted).

- **GIVEN** a mounted `<GridWebviewSurface>`
- **WHEN** a user submits or the workspace stores `/`, `/grid/ws_1`, `/plan/p1`, `/board/b1`, `http://<same-origin>/grid/ws_1`, or `/present/../grid/ws_1`
- **THEN** form submission displays an inline error without calling `onUpdateUrl`, and a stored disallowed URL renders the `"blocked"` overlay without mounting an `<iframe>`
- **AND WHEN** `/present/doc.html`, `/proxy/3000/`, `/files/out.png`, `/api/plans/p1/artifacts/report.html`, or `https://example.com` is submitted or stored, it is permitted normally.

### Grid Store & E2E Rig: `hexomuxd` Teardown Hygiene

#### R6: Terminate Orphaned Per-Workspace `hexomuxd` on Workspace Delete & E2E Teardown
`MuxManager` (`app/backend/internal/gridstore/daemon.go`) SHALL provide `Stop(muxID string) error` to validate `muxID`, gracefully terminate the detached `hexomuxd` recorded in `hexomuxd.pid` (`SIGTERM` to `-pid` and `pid`, polling up to `2s`, escalating to `SIGKILL` if still alive), and best-effort remove stale `hexomuxd.pid` and `hexomux.sock` (`StopForTest` delegating to `Stop`). `Service.DeleteWorkspace` (`app/backend/internal/gridstore/service.go`) SHALL call `sv.mux.Stop(muxID)` after a non-replay delete succeeds if and only if no remaining workspace in `state.db` references `muxID` (either as `ws.MuxID` or on any remaining `TerminalResource.MuxID`). `scripts/test-e2e.sh` `cleanup()` SHALL reap every `hexomuxd.pid` under `$E2E_STATE_HOME` and all multi-rig `${RIG_STATE[*]}` directories before removing temp state directories.

- **GIVEN** a Grid workspace with a running per-workspace `hexomuxd` daemon (`hexomuxd.pid` alive)
- **WHEN** `Service.DeleteWorkspace` runs with `force: true` (and no other workspace references that `mux_id`)
- **THEN** the workspace is removed from `state.db`, the `hexomuxd` PID exits (no longer alive), and `hexomux.sock`/`hexomuxd.pid` are cleaned up
- **AND GIVEN** another workspace still references that `mux_id` (e.g., after a cross-workspace terminal move), **WHEN** the first workspace is deleted, **THEN** that `hexomuxd` daemon remains running
- **AND WHEN** `scripts/test-e2e.sh` exits (normally or via error/signal), all `hexomuxd.pid` processes spawned under `$E2E_STATE_HOME` are terminated before `rm -rf`.

### Verification & Qualification

#### R7: Unit Coverage, Spec-Aligned E2E & Multi-Pane Perf Verification
Automated unit tests (Vitest + Go) SHALL cover R1–R6, existing E2E/demo specs (`grid-terminal.spec.ts`, `grid-workspace.spec.ts`, `grid-workspace.demo.ts`) SHALL conform to R4 and R5, and a Playwright multi-pane performance verification at 4 and 16 active visible panes SHALL confirm zero per-frame React re-renders and materially lower Chromium main-thread CPU, long tasks, rAF p99, and focused typing p99 compared to `SHL-101` (`b972e1d95`).

- **GIVEN** the updated implementation on the isolated worktree rig
- **WHEN** unit tests, affected E2E specs, and the 4-pane & 16-pane Playwright multi-pane perf verification run
- **THEN** all unit and E2E checks pass and the recorded before/after metrics show dramatic reduction in main-thread saturation and focused typing p99 with zero per-frame React re-renders.

### Design Decisions

#### Imperative Ref-Backed `<GridTerminal>` Frame Pipeline with Pull-Based `<AccessibleTextLayer>`
**Decision**: Store presented grid frames exclusively in `gridStateRef` (never React `useState`), trigger canvas repaints via `GridRendererEngine.requestRender(paneId)`, update IME `<textarea>` position via direct DOM `style` writes, and drive `<AccessibleTextLayer>` via an imperative `scheduleSync` handle with a `250 ms` trailing debounce and shallow line-equality check.
**Why**: Eliminates 10–60 Hz React reconciliation and DOM tree rebuilds per pane, which saturated Chromium's main thread to ~98% at 4–16 active panes during `SHL-101`.
**Rejected**: Throttling `setPresented` in React state (still re-renders the entire `<GridTerminal>` component tree and children unnecessarily during active streams) or removing `<AccessibleTextLayer>` (breaks screen-reader accessibility and Playwright accessible text assertions).
*Introduced by*: 261228-vuei-grid-terminal-perf-webview-teardown

#### Software-GL Avoidance Scoped to `preferredBackend="auto"`
**Decision**: Detect software WebGL2 rasterizers (`SwiftShader`, `llvmpipe`, `softpipe`, `Software`, `Basic Render Driver`, `Mesa OffScreen`) via `WEBGL_debug_renderer_info` + `gl.RENDERER` and skip WebGL2 in `GridRendererEngine` when `preferredBackend === "auto"`, while still honoring explicit `preferredBackend === "webgl2"`.
**Why**: Eliminates Chromium's `GPU stall due to ReadPixels` on offscreen WebGL2 → 2D `drawImage` blits on software GL environments without breaking hardware GPU rendering or explicit WebGL2 context-loss E2E/unit tests running in headless Chromium.
**Rejected**: Unconditionally banning WebGL2 on software GL even for explicit overrides (breaks headless WebGL context-loss testing) or removing the shared offscreen blit architecture (hits Chromium's ~16-context WebGL eviction limit on hardware GPUs).
*Introduced by*: 261228-vuei-grid-terminal-perf-webview-teardown

#### Reference-Checked `MuxManager.Stop(muxID)` on Workspace Delete
**Decision**: Promote `MuxManager.Stop(muxID)` for production teardown and invoke it from `Service.DeleteWorkspace` only after verifying no remaining workspace in `state.db` references `muxID` (either as workspace `mux_id` or on any `TerminalResource.MuxID`).
**Why**: Prevents detached `Setsid` `hexomuxd` daemons from leaking after workspace deletion while preserving live PTYs that were atomically moved to a sibling workspace.
**Rejected**: Killing `doc.MuxID` unconditionally (would kill terminals moved to another workspace) or relying on OS process-group teardown (violates Constitution §II/§VI restart survival for active workspaces).
*Introduced by*: 261228-vuei-grid-terminal-perf-webview-teardown

## Tasks

### Phase 1: Core Frontend Performance Fixes

- [x] T001 Refactor `<AccessibleTextLayer>` (`app/frontend/src/components/grid-terminal/accessible-layer.tsx`) to support imperative pull-based sync (`AccessibleTextLayerHandle` / `getSnapshot`) with ≥250 ms trailing debounce (`ACCESSIBLE_SYNC_INTERVAL_MS = 250`), immediate flush option, and shallow line-equality skip <!-- R2 -->
- [x] T002 Decouple `<GridTerminal>` (`app/frontend/src/components/grid-terminal/grid-terminal.tsx`) from per-frame React `setPresented` state: remove `presented` state & `visibleRows` memo, guard `setScrollOffset` via ref, update IME `<textarea>` anchor imperatively on `style`, gate FindBar live refresh on `findOpen && findQuery`, wire `<AccessibleTextLayer>` imperative sync (flushing on initial snapshot, focus, and scroll), move `priority`/`maxFps` out of `mux.subscribe` deps into a `streamRef.current?.setPriority(...)` effect, and sync `focused` changes via `streamRef.current?.focus()` <!-- R1, R2, R3 -->
- [x] T003 [P] Update `GridTerminalSurface` (`app/frontend/src/components/grid/surfaces/grid-terminal-surface.tsx`) to assign `priority="high"` only when `activeInStack && focused`, `priority="normal"` when `activeInStack && !focused`, and `priority="paused"` when `!activeInStack` <!-- R3 -->
- [x] T004 [P] Add software WebGL2 detection (`detectSoftwareWebGLRenderer`) in `app/frontend/src/lib/hexomux/renderer/webgl2-backend.ts`, fallback-adapter check in `app/frontend/src/lib/hexomux/renderer/webgpu-backend.ts`, and auto-mode software-GL avoidance (disposing probe context so `webglContextCount === 0`) in `app/frontend/src/lib/hexomux/renderer/engine.ts` <!-- R4 --> <!-- rework: explicitly lose/dispose rejected software-GL probe context and zero canvas dimensions; also cap Canvas2DBackend.colorCssCache and reset ctx.letterSpacing before non-ASCII glyphs -->

### Phase 2: Webview Self-Embed Guard & Backend/E2E Teardown Hygiene

- [x] T005 [P] Add pure `validateGridWebviewUrl` helper (in `app/frontend/src/lib/web-url.ts` or `app/frontend/src/components/grid/surfaces/grid-webview-surface.tsx`) restricting same-origin normalized paths to `/present/`, `/proxy/`, `/files/`, and `/api/plans/<id>/artifacts/`, and enforce it on both form submit and stored-URL render (`state="blocked"`, no `<iframe>`) in `app/frontend/src/components/grid/surfaces/grid-webview-surface.tsx` <!-- R5 -->
- [x] T006 [P] Implement production `MuxManager.Stop(muxID string) error` in `app/backend/internal/gridstore/daemon.go` (delegating `StopForTest` to it), update `Service.DeleteWorkspace` in `app/backend/internal/gridstore/service.go` to terminate `doc.MuxID` when unreferenced by remaining workspaces, and add `reap_hexomuxd_under` in `scripts/test-e2e.sh` `cleanup()` before `rm -rf` <!-- R6 -->

### Phase 3: Unit Tests, Spec-Aligned E2E & Multi-Pane Performance Verification

- [x] T007 Add/update Vitest unit tests covering zero per-frame React re-renders in `<GridTerminal>` (`app/frontend/src/components/grid-terminal/grid-terminal.test.tsx`), ≥250 ms debounced `<AccessibleTextLayer>` (`app/frontend/src/components/grid-terminal/accessible-layer.test.tsx`), focused-only `priority="high"` / unfocused `priority="normal"` / non-resubscribing `setPriority` and webview self-embed rejection (`app/frontend/src/components/grid/surfaces/grid-surface-view.test.tsx`), and software WebGL2 detection/avoidance (`app/frontend/src/lib/hexomux/renderer/engine.test.ts`) <!-- R1, R2, R3, R4, R5, R7 --> <!-- rework: assert probe context loseContext() disposal on software GL in engine.test.ts -->
- [x] T008 [P] Add Go unit/integration tests in `app/backend/internal/gridstore/integration_test.go` (and/or `daemon_agentstate_test.go`) verifying `DeleteWorkspace(force: true)` terminates the workspace's `hexomuxd` daemon and removes its socket/pid while preserving a `mux_id` still referenced by another workspace <!-- R6, R7 --> <!-- rework: wait for TERM trap installation in TestMuxManagerStopEdgeCases before calling mgr.Stop so SIGTERM->SIGKILL escalation is deterministically exercised -->
- [x] T009 Update affected E2E/demo specs (`app/frontend/tests/e2e/grid-terminal.spec.ts` for explicit `backend=webgl2` on context-loss test + default `auto` software-GL check; `app/frontend/tests/e2e/grid-workspace.spec.ts` and `app/frontend/tests/demo/grid-workspace.demo.ts` replacing `/api/health` webview fixtures with an allowlisted host-served URL), run affected unit & E2E tests via `just`, and execute a Playwright multi-pane performance verification (4 & 16 active visible panes) recording before/after metrics vs `SHL-101` (`b972e1d95`) <!-- R4, R5, R7 -->

## Execution Order

- T001 blocks T002 (`GridTerminal` wires `<AccessibleTextLayer>`'s imperative handle).
- T003, T004, T005, and T006 are independent of T001–T002 and can proceed in parallel.
- T007 depends on T001–T005; T008 depends on T006; T009 runs after T001–T008 pass.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `<GridTerminal>` paints incoming HMXP frames onto `<canvas>` via `GridRendererEngine`'s rAF loop with zero per-frame React `setState` calls (`presented` state removed)
- [x] A-002 R2: `<AccessibleTextLayer>` updates its DOM text mirror lazily/throttled (≥250 ms trailing debounce, shallow equality skip, prompt flush on initial snapshot/focus/scroll) while maintaining `role="log"` and `aria-live="polite"`
- [x] A-003 R3: `GridTerminalSurface` passes `priority="high"` only to the focused visible terminal, `priority="normal"` to unfocused visible splits, and `priority="paused"` to hidden stacked surfaces, and `<GridTerminal>` applies priority changes via `handle.setPriority(...)` without re-subscribing
- [x] A-004 R4: `WebGL2Backend` detects software WebGL2 rasterizers (`SwiftShader`, `llvmpipe`, `softpipe`, `Software`, `Basic Render Driver`, `Mesa OffScreen`) and `GridRendererEngine` with `preferredBackend="auto"` selects `Canvas2DBackend` directly with `webglContextCount === 0` while preserving hardware WebGL2/WebGPU and explicit `preferredBackend="webgl2"`
- [x] A-005 R5: `GridWebviewSurface` permits cross-origin `http:`/`https:` URLs and restricts same-origin normalized paths strictly to `/present/`, `/proxy/`, `/files/`, and `/api/plans/<id>/artifacts/`, rejecting `/`, `/grid/...`, `/plan/...`, `/board/...`, and traversal bypasses on both submit and stored-URL render
- [x] A-006 R6: `MuxManager.Stop(muxID)` cleanly terminates detached `hexomuxd`, `Service.DeleteWorkspace` stops an unreferenced workspace's `hexomuxd`, and `scripts/test-e2e.sh` `cleanup()` reaps `hexomuxd.pid` daemons under `$E2E_STATE_HOME` before `rm -rf`

### Behavioral Correctness

- [x] A-007 R1: Focused IME composition (`compositionstart`/`update`/`end`), FindBar live search (when open), and scrollback `Jump to bottom` continue working accurately without per-frame React re-renders
- [x] A-008 R3: Focusing an unfocused split sends `setPriority` + `focus` over the existing stream ID without tearing down or resetting `GridTerminalState`
- [x] A-009 R4: Explicit `preferredBackend="webgl2"` still runs WebGL2 context-loss → Canvas2D fallback → WebGL2 restore cleanly in `grid-terminal.spec.ts`
- [x] A-010 R6: Deleting Workspace A does not terminate a `hexomuxd` daemon whose `mux_id` is still referenced by a live terminal moved into Workspace B

### Scenario Coverage

- [x] A-011 R7: Vitest unit tests verify zero `<GridTerminal>` re-renders on live stream ticks, ≥250 ms `<AccessibleTextLayer>` throttling, unfocused split `priority="normal"` + non-resubscribing `setPriority`, software-GL detection/avoidance, and webview self-embed rejection
- [x] A-012 R7: Go tests verify `DeleteWorkspace(force: true)` terminates `hexomuxd` and cleans up `hexomux.sock`/`hexomuxd.pid`, and preserves shared `mux_id` daemons
- [x] A-013 R7: Playwright multi-pane perf verification (4 & 16 active visible panes) runs on the isolated worktree rig and records dramatically lower Chromium main-thread CPU / long tasks / focused typing p99 vs `SHL-101` (`b972e1d95`), alongside passing `grid-terminal.spec.ts` and `grid-workspace.spec.ts`

### Edge Cases & Error Handling

- [x] A-014 R5: Same-origin path-traversal attempts (e.g., `/present/../grid/ws_1`) and absolute same-origin URLs (`http://<origin>/grid/ws_1`) are normalized and rejected cleanly without mounting an `<iframe>`
- [x] A-015 R6: `MuxManager.Stop` handles missing `hexomuxd.pid`, already-exited PIDs, and `SIGTERM`-resistant processes (`SIGKILL` escalation) without panicking or failing workspace deletion

### Code Quality

- [x] A-016 Pattern consistency: Frontend uses TypeScript type narrowing (no unsafe `as` casts), Go uses `exec.CommandContext` / explicit validation (`ValidateMuxID`) with no shell strings, and comments state invariants rather than narrating lines
- [x] A-017 No unnecessary duplication: Existing helpers (`isAllowedUrl`, `toProxySrc`, `GridStreamHandle.setPriority`, `hexomux.ValidateMuxID`) are reused cleanly
- [x] A-018 Verification hygiene: All tests and Playwright runs execute exclusively via `just` recipes on the isolated worktree rig within the Constitution § Fast Feedback time budget

### Security

- [x] A-019 R5: Recursive same-origin SPA embedding in Grid webview tiles is blocked fail-closed for both interactive edits and persisted workspace documents

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

### Multi-Pane Performance Verification (`SHL-101` @ `b972e1d95` vs `SHL-107`)

Measured on the isolated worktree rig (`RK_E2E_PERF=1 just test-e2e grid-terminal-perf`, desktop `1440×900`, headless Chromium SwiftShader, 1 focused `cat` pane + `V-1` neighbor panes streaming 10 Hz ANSI lines):

| Scenario | Variant / Backend | WebGL Ctxs | Renderer CPU | Main Thread | Long Tasks | rAF p99 ms | Echo p50 / p99 ms |
|---|---|---:|---:|---:|---:|---:|---:|
| **V=4 active visible** | Before (`SHL-101` Canvas2D) | ≤1 | 97.1% | — | 0 | 50.0 | 131.4 / 232.9 |
| **V=4 active visible** | Before (`SHL-101` WebGL2) | 1 | 98.8% | — | — | 183.4 | 581.3 / 983.6 |
| **V=4 active visible** | **After (`auto` → `canvas2d`)** | **0** | **23.3%** | **16.1%** | **0** | **16.8** | **46.5 / 63.2** |
| **V=16 active visible** | Before (`SHL-101` Canvas2D) | ≤1 | 98.7% | — | 241 | 383.3 | 736.8 / 1,620.0 |
| **V=16 active visible** | Before (`SHL-101` WebGL2) | 1 | 99.3% | — | — | 1,117.0 | 20/20 timeouts |
| **V=16 active visible** | **After (`auto` → `canvas2d`)** | **0** | **82.1%** | **71.2%** | **0** | **33.4** | **52.7 / 121.3** |

Unit verification (`grid-terminal.test.tsx`) confirms **0** React component re-renders of `<GridTerminal>` across 20 consecutive live `GRID_UPDATE` ticks.

## Deletion Candidates

- `app/frontend/src/components/grid-terminal/accessible-layer.tsx:25-26, 117-126` — Declarative `rows`/`maxVisibleRows` props and compatibility `useEffect` in `AccessibleTextLayer` are now unused by `<GridTerminal>` (retained only for legacy unit-test compatibility).
- `app/backend/internal/gridstore/daemon.go:309-313` — `MuxManager.StopForTest(muxID)` is now a one-line wrapper over production `MuxManager.Stop(muxID)` (9 test call sites could call `_ = mgr.Stop(muxID)` directly if consolidated later).
- `app/frontend/src/lib/hexomux/renderer/webgl2-backend.ts:199` — `WebGL2Backend.rendererInfo` public readonly field is populated on construction with no callers reading it (only `isSoftwareRenderer` is read by `GridRendererEngine`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Move `priority`/`maxFps` out of `mux.subscribe` deps and use `handle.setPriority(...)` + `handle.focus()` | Avoids full HMXP stream teardown/snapshot on split focus switches; API already exists on `GridStreamHandle` | S:90 R:90 A:95 D:95 |
| 2 | Confident | Use `ACCESSIBLE_SYNC_INTERVAL_MS = 250` trailing debounce in `<AccessibleTextLayer>` with immediate flush on first snapshot, focus, and scroll | Satisfies ≥250 ms throttle while keeping accessibility mirrors fresh and Playwright `toContainText` assertions fast and deterministic | S:80 R:85 A:80 D:70 |
| 3 | Confident | Keep explicit `preferredBackend="webgl2"` bypassing the software-GL auto-skip | Required so headless SwiftShader unit/E2E tests can still exercise WebGL2 context loss & restore while `"auto"` defaults to `canvas2d` on software GL | S:75 R:85 A:80 D:65 |
| 4 | Confident | Update `grid-workspace.spec.ts` and `grid-workspace.demo.ts` webview fixture URLs from `/api/health` to an allowlisted host-served URL | `/api/health` is outside the new same-origin allowlist (`/present/`, `/proxy/`, `/files/`, `/api/plans/.../artifacts/`); Constitution § Test Integrity requires updating fixtures to match the spec | S:85 R:80 A:80 D:70 |
| 5 | Certain | Guard `MuxManager.Stop(muxID)` in `Service.DeleteWorkspace` with a remaining-workspace `mux_id` reference check | Prevents killing a `hexomuxd` daemon still backing a terminal moved cross-workspace into another workspace | S:85 R:85 A:85 D:75 |

5 assumptions (2 certain, 3 confident, 0 tentative).
