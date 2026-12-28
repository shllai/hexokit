# Intake: Fix Multi-Pane GridTerminal Perf, Webview Self-Embed Guard & hexomuxd Teardown

**Change**: 261228-vuei-grid-terminal-perf-webview-teardown
**Created**: 2026-12-28

## Origin

Initiated from Linear issue **SHL-107** (*GR4b · Fix multi-pane GridTerminal React/GL perf bottlenecks, webview self-embed guard & hexomuxd teardown*) under Plan **The Grid Project (`a8be2eda5241`)**, following the **SHL-101** (`GR4`) qualification hold on `grid` @ `b972e1d95`.

> Fix the two real frontend multi-pane performance bottlenecks and the webview self-embed guard identified during `SHL-101` (`GR4` qualification) before `SHL-102` (`GR5` adoption decision).
>
> 1. Decouple `<GridTerminal>` canvas painting from React re-renders (`grid-terminal.tsx` + `accessible-layer.tsx`)
> 2. Focused-only high priority & software-GL WebGL2 avoidance (`grid-terminal.tsx`, `grid-terminal-surface.tsx`, `lib/hexomux/renderer/`)
> 3. Webview self-embed guard (`grid-webview-surface.tsx`)
> 4. Teardown hygiene (`app/backend/internal/gridstore/daemon.go` / e2e teardown)

## Why

1. **Multi-pane browser main-thread saturation**: During `SHL-101` qualification on `grid` @ `b972e1d95`, the backend HMXP relay and SQLite store decisively outperformed `main`/tmux from 1–256 streams, but the browser renderer pegged Chromium's main thread to **~97–99% CPU** at 4–16 active visible panes (`V=4` echo p99 `232.9 ms` on Canvas2D / `983.6 ms` on WebGL2; `V=16` echo p99 `1,620 ms` with `241` long tasks on Canvas2D and `20/20` timeouts on WebGL2). Three specific root causes were isolated:
   - `grid-terminal.tsx:494` calls React `setPresented(frame)` inside `GridTerminalState`'s `onPresent` callback on every incoming WebSocket frame, causing full React component reconciliation and `<AccessibleTextLayer>` DOM rebuilding at 10–60 Hz across every visible pane.
   - `grid-terminal-surface.tsx:95` sets `priority={activeInStack ? "high" : "paused"}`, granting every visible split `"high"` stream priority instead of reserving `"high"` for the single focused terminal and using `"normal"` for unfocused visible splits.
   - `WebGL2Backend` renders to an offscreen `WebGL2RenderingContext` and blits onto each pane's `"2d"` canvas via `targetCtx.drawImage(this.canvas, ...)`. On software WebGL2 renderers (e.g., headless Chromium SwiftShader, Mesa `llvmpipe`, Windows Basic Render Driver), that cross-context blit triggers synchronous `GPU stall due to ReadPixels` on every frame.
2. **Recursive SPA self-embedding in webview tiles**: `GridWebviewSurface` currently permits any root-relative `/` path (via `isAllowedUrl`), allowing a user or stored resource to load `/`, `/grid/...`, `/plan/...`, or `/board/...` inside a Grid webview `<iframe>`, recursively embedding the HexoKit SPA inside itself.
3. **Orphaned detached `hexomuxd` processes**: `MuxManager` spawns per-workspace `hexomuxd` with `Setsid: true` so terminals survive Go daemon restarts (Constitution §II & §VI). However, `Service.DeleteWorkspace` closes individual PTYs without terminating the workspace's `hexomuxd` daemon, and `scripts/test-e2e.sh` `cleanup()` deletes `$E2E_STATE_HOME` without reaping `hexomuxd.pid` processes — leaving detached daemons lingering on the host after workspace deletion and E2E runs.
4. **Gate for `SHL-102` (`GR5`)**: Fixing these four items unblocks the opt-in beta / adoption decision without touching legacy tmux paths.

## What Changes

### 1. Decouple `<GridTerminal>` Canvas Painting from Per-Frame React Re-Renders

Files:
- `app/frontend/src/components/grid-terminal/grid-terminal.tsx`
- `app/frontend/src/components/grid-terminal/accessible-layer.tsx`
- `app/frontend/src/components/grid-terminal/accessible-layer.test.tsx`
- `app/frontend/src/components/grid-terminal/grid-terminal.test.tsx` (new or extended unit test)

Concrete changes:
- **Remove `presented` React state from `GridTerminal`**:
  - Delete `const [presented, setPresented] = useState<PresentedGridFrame | null>(null);` and the `visibleRows` `useMemo` that depended on `presented`.
  - In `state.setCallbacks({ onPresent: (frame) => { ... } })`:
    1. Call `sb.onGridState(frame.scrollbackLines, frame.screen === "alternate")`.
    2. Only call `setScrollOffset(sb.offset)` when `sb.offset !== scrollOffsetRef.current` (update `scrollOffsetRef.current = sb.offset`), so steady-state live streaming at offset `0` triggers **zero** React state updates.
    3. Update the hidden IME `<textarea>` anchor position (`textareaRef.current.style.left`/`top`) and preedit overlay position imperatively via a small helper (or when `preeditText` / focus is active) using `gridStateRef.current.getPresentedFrame()` + `engineRef.current?.cellMetrics` + `viewportRef.current` dimensions — never via per-frame `setState`.
    4. Notify `<AccessibleTextLayer>` through an imperative handle/subscription (`accessibleLayerRef.current?.scheduleSync()` or listener callback) without passing a changing `rows` prop from `<GridTerminal>`.
    5. If `findOpenRef.current && findQueryRef.current` is currently active, schedule a throttled search refresh (`setFindRefreshTick` debounced/throttled) so open FindBar results still stay current; when FindBar is closed (normal streaming), trigger zero React state updates.
    6. Call `requestPaneRender()` so the shared `GridRendererEngine` paints directly onto `<canvas>` in its `requestAnimationFrame` loop reading `gridStateRef.current.getPresentedFrame()`.
- **Lazy / throttled `<AccessibleTextLayer>`**:
  - Support both the existing declarative `rows` prop (if external callers/tests pass it, or migrate cleanly with updated tests) and a pull-based/imperative mode (`getSnapshot: () => { rows: readonly GridRow[]; maxVisibleRows: number }` + imperative `scheduleSync(immediate?: boolean)` / `flush()` handle via ref or subscription).
  - Debounce/throttle DOM line-array updates during live output with a minimum interval of **≥250 ms** (e.g., `ACCESSIBLE_SYNC_INTERVAL_MS = 250` trailing timer, coalescing bursts of 10–60 Hz frames into at most 1 DOM update per 250 ms when idle/throttled, or skipping rebuilds when unfocused/unchanged text).
  - Flush promptly on user-initiated focus (`focusTerminal`), scrollback offset changes, or selection/accessibility interaction, and skip `setLines` when the computed string lines are identical to the previous rendered lines (shallow equality guard) so idle or unchanged frames cause zero DOM mutations.
  - Preserve `role="log"`, `aria-label`, `data-testid="grid-accessible-layer"`, bounded `<= maxVisibleRows` child `div[data-row]` nodes, and `role="status"` `aria-live="polite"` `data-testid="grid-accessible-status"`.

### 2. Focused-Only High Priority & Software-GL WebGL2 Avoidance

Files:
- `app/frontend/src/components/grid/surfaces/grid-terminal-surface.tsx`
- `app/frontend/src/components/grid-terminal/grid-terminal.tsx`
- `app/frontend/src/lib/hexomux/renderer/webgl2-backend.ts`
- `app/frontend/src/lib/hexomux/renderer/engine.ts`
- `app/frontend/src/lib/hexomux/renderer/types-renderer.ts` (if diagnostics updated)
- `app/frontend/src/components/grid/surfaces/grid-surface-view.test.tsx`
- `app/frontend/src/lib/hexomux/renderer/engine.test.ts`
- `app/frontend/tests/e2e/grid-terminal.spec.ts`

Concrete changes:
- **Focused-only `"high"` priority in `GridTerminalSurface`**:
  - Replace `priority={activeInStack ? "high" : "paused"}` at `grid-terminal-surface.tsx:95` with:
    ```ts
    const priority: StreamPriority = !activeInStack
      ? "paused"
      : focused
        ? "high"
        : "normal";
    ```
  - Visible focused terminal → `"high"`; visible unfocused split → `"normal"`; hidden/unselected surface in a stack → `"paused"`.
- **Dynamic `setPriority` and `focus()` in `<GridTerminal>` without re-subscribing**:
  - Remove `priority` and `maxFps` from the main `mux.subscribe(...)` `useEffect` dependency array in `grid-terminal.tsx` (read initial values from a ref at subscribe time) so shifting focus between visible splits never tears down and re-subscribes the HMXP stream.
  - Add a dedicated `useEffect` that calls `streamRef.current?.setPriority(priority ?? "high", maxFps)` whenever `priority` or `maxFps` changes on an active stream.
  - Add a `useEffect` that calls `streamRef.current?.focus()` when `focusedProp` transitions to `true`, keeping Lane 2 relay focus priority synchronized with programmatic/keyboard split focus switches.
- **Software WebGL2 detection & avoidance**:
  - Export a pure helper `detectSoftwareWebGLRenderer(gl: WebGL2RenderingContext): { isSoftware: boolean; renderer: string; vendor: string }` in `webgl2-backend.ts`.
  - Query `gl.getExtension("WEBGL_debug_renderer_info")`: when available, read `UNMASKED_RENDERER_WEBGL` and `UNMASKED_VENDOR_WEBGL`; always also inspect `gl.getParameter(gl.RENDERER)` and `gl.getParameter(gl.VENDOR)`.
  - Match known software rasterizers case-insensitively:
    ```ts
    const SOFTWARE_GL_RE =
      /\b(swiftshader|llvmpipe|softpipe|software|basic render driver|mesa offscreen|microsoft basic render)\b/i;
    ```
  - Expose `isSoftwareRenderer: boolean` on `WebGL2Backend` (and optionally in `GridRendererDiagnostics` so E2E/unit tests can inspect it).
  - In `GridRendererEngine.selectSyncBackend(preferred)`:
    - When `preferred === "auto"`, if `WebGL2Backend` detects a software renderer, dispose/skip WebGL2 (so `webglContextCount === 0` and no offscreen WebGL2 → 2D `drawImage` `ReadPixels` stall occurs) and select `this.canvas2d` directly.
    - When `preferred === "webgl2"` (explicit override), still honor WebGL2 even on software GL so explicit testing (including `grid-terminal.spec.ts` WebGL context-loss → Canvas2D fallback → restore on headless Chromium) continues to work.
    - Also guard `WebGPUBackend.create()` against `adapter.isFallbackAdapter === true` under `"auto"` if exposed by the adapter.
  - Update `app/frontend/tests/e2e/grid-terminal.spec.ts` so the WebGL context-loss test explicitly selects `backend=webgl2` before clicking `Lose WebGL` / `Restore WebGL`, and add an assertion verifying default `auto` selects `canvas2d` on headless SwiftShader.

### 3. Webview Self-Embed Guard

Files:
- `app/frontend/src/components/grid/surfaces/grid-webview-surface.tsx`
- `app/frontend/src/lib/web-url.ts` (or a dedicated pure helper exported from `grid-webview-surface.tsx` / `web-url.ts`)
- `app/frontend/src/components/grid/surfaces/grid-surface-view.test.tsx`
- `app/frontend/tests/e2e/grid-workspace.spec.ts` and `app/frontend/tests/demo/grid-workspace.demo.ts` (update test webview fixture URLs from `/api/health` to an allowlisted host-served URL such as `/present/...` or `/files/...` or external URL)

Concrete changes:
- Add a pure validation helper `validateGridWebviewUrl(rawUrl: string, currentOrigin?: string): { allowed: true } | { allowed: false; reason: string }`:
  - First require `isAllowedUrl(rawUrl)` (`http:`, `https:`, or single-leading-`/` root-relative path).
  - Determine if the URL is **same-origin**:
    - Any root-relative path (`rawUrl.startsWith("/")`) is same-origin.
    - Any absolute `http:`/`https:` URL whose `URL.origin` matches `currentOrigin` (defaulting to `window.location.origin` in browser) OR whose `toProxySrc(rawUrl)` rewrites it to `/proxy/...` (which is already under `/proxy/`).
  - For **cross-origin** `http:`/`https:` URLs: allow (`{ allowed: true }`).
  - For **same-origin** URLs: normalize the pathname via `new URL(rawUrl, origin).pathname` (which resolves `/./` and `/../` segments so `/present/../grid/foo` cannot bypass the check!) and require that it matches one of the host-served content prefixes:
    - `/present/` (or exact `/present`? Require `/present/` prefix)
    - `/proxy/`
    - `/files/`
    - `/api/plans/<planId>/artifacts/...` (regex `^\/api\/plans\/[^/]+\/artifacts(\/|$)`)
  - Reject everything else on the same origin — explicitly blocking `/`, `/grid`, `/grid/...`, `/plan`, `/plan/...`, `/board`, `/board/...`, `/api/health`, `/__controls`, etc. — with a clear reason string (e.g., `"Cannot embed HexoKit app routes inside a webview; same-origin URLs must use /present/, /proxy/, /files/, or /api/plans/.../artifacts/"`).
- Enforce at **both** entry points in `GridWebviewSurface`:
  1. **Address bar submit (`handleSubmit`)**: after `normalizeAddressInput(addressDraft)`, run `validateGridWebviewUrl(candidate)`. If disallowed, display `addressError` inline and do NOT call `onUpdateUrl`.
  2. **Stored URL render (`overlayState`)**: evaluate `validateGridWebviewUrl(storedUrl)` (and `normalizedStored`). If disallowed, set `overlayState = "blocked"` with the rejection reason on `GridSurfaceStateOverlay`, never mounting `<WebFrameIframe>`.

### 4. `hexomuxd` Teardown Hygiene (Workspace Delete & E2E Rig)

Files:
- `app/backend/internal/gridstore/daemon.go`
- `app/backend/internal/gridstore/service.go`
- `app/backend/internal/gridstore/daemon_agentstate_test.go` / `integration_test.go`
- `scripts/test-e2e.sh`

Concrete changes:
- **`MuxManager.Stop(muxID string) error` in `app/backend/internal/gridstore/daemon.go`**:
  - Validate `muxID` via `hexomux.ValidateMuxID(muxID)`.
  - Read `<stateDir>/hexomuxd.pid`; if missing (`os.ErrNotExist`), clean up any stale `hexomux.sock` and return `nil`.
  - Parse PID (`> 0`), verify the process belongs to `hexomuxd` or is alive (`syscall.Kill(pid, 0) == nil`), send `SIGTERM` to process group (`-pid`) and `pid`, poll up to `2s` (`20ms` interval) for exit, and escalate to `SIGKILL` (`-pid` and `pid`) if still alive.
  - Remove `hexomuxd.pid` and `hexomux.sock` best-effort after termination so no stale socket/pid files linger.
  - Keep `StopForTest(muxID string)` delegating to `_ = m.Stop(muxID)` for backwards compatibility with existing Go tests.
- **`Service.DeleteWorkspace` in `app/backend/internal/gridstore/service.go`**:
  - Capture the workspace's `doc.MuxID` alongside `terms` prior to `sv.store.DeleteWorkspace(...)`.
  - After `!replay && sv.mux != nil`, close each terminal PTY best-effort, then check whether any remaining workspace in `sv.store` still references `muxID` (either as `ws.MuxID` or on any remaining `TerminalResource.MuxID`, covering cross-workspace moved terminals).
  - If `muxID != ""` and unreferenced by remaining workspaces, call `_ = sv.mux.Stop(muxID)` so both `force: true` and `force: false` workspace deletes cleanly terminate their per-workspace `hexomuxd` daemon.
- **E2E teardown sweep in `scripts/test-e2e.sh`**:
  - Add a helper `reap_hexomuxd_under "$state_home"` invoked in `cleanup()` for `$E2E_STATE_HOME` and every rig's `${RIG_STATE[$i]}` **before** `rm -rf "$E2E_STATE_HOME"`:
    - Iterates `"$state_home"/hexokit/mux/*/hexomuxd.pid`, reads each numeric PID, sends `SIGTERM` to `-$pid` and `$pid`, waits briefly (up to ~1s) for exit, then sends `SIGKILL` if still alive.
    - Guarantees zero lingering detached `hexomuxd` processes after normal completion, test failure, or signal abort.

### 5. Verification & Performance Qualification

- **Unit tests**:
  - Frontend (Vitest):
    - `<GridTerminal>` render-count test proving incoming live HMXP `GRID_UPDATE` ticks trigger **zero** React re-renders of `<GridTerminal>` while still calling `engine.requestRender(paneId)` and painting updated cells.
    - `<AccessibleTextLayer>` test proving ≥250 ms throttled/debounced DOM updates during rapid frame bursts and immediate flush on focus/idle.
    - `<GridTerminalSurface>` test proving `focused && activeInStack` → `priority="high"`, `!focused && activeInStack` → `priority="normal"`, `!activeInStack` → `priority="paused"`, and `<GridTerminal>` calling `handle.setPriority(...)` without re-subscribing when `priority` changes.
    - `GridRendererEngine` / `WebGL2Backend` tests proving software renderer strings (`SwiftShader`, `llvmpipe`, `Software`, `Basic Render Driver`) cause `"auto"` to choose `"canvas2d"` with `webglContextCount === 0`, while hardware strings choose `"webgl2"` and explicit `"webgl2"` override still selects `"webgl2"`.
    - `<GridWebviewSurface>` tests proving same-origin `/present/...`, `/proxy/...`, `/files/...`, `/api/plans/p1/artifacts/report.html` and external `https://example.com` are allowed, while `/`, `/grid`, `/grid/ws_1`, `/plan/p1`, `/board/b1`, same-origin `http://localhost:3000/grid/ws_1`, and traversal `/present/../grid/ws_1` are rejected on both form submit and stored-URL render (`state="blocked"`, zero `<iframe>` mounted).
  - Backend (Go):
    - `gridstore` integration/unit test proving `DeleteWorkspace(force: true)` terminates the workspace's spawned `hexomuxd` process (PID no longer alive via `syscall.Kill(pid, 0)` and socket removed), while a shared `mux_id` referenced by another workspace (cross-workspace moved terminal) is NOT killed prematurely.
- **Playwright multi-pane performance verification (4 & 16 active visible panes)**:
  - Run isolated Playwright multi-pane perf checks on the worktree rig comparing against `SHL-101` baseline (`grid` @ `b972e1d95`: V=4 Canvas2D `97.1%` CPU / `232.9 ms` p99 echo / `50 ms` rAF p99; V=16 Canvas2D `98.7%` CPU / `1,620 ms` p99 echo / `241` long tasks; WebGL2 V=16 `20/20` timeouts), recording before/after measurements (Chromium main-thread CPU, long tasks, rAF p99, focused typing p50/p99, React render count = 0 on live stream ticks, and active backend = `canvas2d` on SwiftShader) for the PR body and `SHL-107` `## Result`.

## Affected Memory

- `hexokit/ui/grid-terminal`: (modify) Document imperative canvas painting decoupled from React `setState` on HMXP frames, debounced/lazy `<AccessibleTextLayer>` synchronization, dynamic `setPriority` updates without re-subscribing, focused-only `high` / unfocused visible `normal` / hidden `paused` stream priority assignment in `GridTerminalSurface`, and software WebGL2 detection routing `"auto"` directly to `Canvas2DBackend`.
- `hexokit/ui/lenses-and-layout`: (modify) Document the Grid webview same-origin self-embed guard restricting same-origin URLs to `/present/`, `/proxy/`, `/files/`, and `/api/plans/.../artifacts/` and blocking recursive SPA embedding.
- `hexokit/grid-store`: (modify) Document `MuxManager.Stop(muxID)`, `Service.DeleteWorkspace` terminating unreferenced per-workspace `hexomuxd` daemons, and `scripts/test-e2e.sh` reaping `hexomuxd.pid` processes during rig teardown.

## Impact

- **Frontend**: `app/frontend/src/components/grid-terminal/` (`grid-terminal.tsx`, `accessible-layer.tsx`), `app/frontend/src/components/grid/surfaces/` (`grid-terminal-surface.tsx`, `grid-webview-surface.tsx`), `app/frontend/src/lib/hexomux/renderer/` (`webgl2-backend.ts`, `webgpu-backend.ts`, `engine.ts`), `app/frontend/src/lib/web-url.ts` (if helper placed there).
- **Backend**: `app/backend/internal/gridstore/` (`daemon.go`, `service.go`, tests).
- **Test / Rig Infrastructure**: `scripts/test-e2e.sh`, `app/frontend/tests/e2e/grid-terminal.spec.ts`, `app/frontend/tests/e2e/grid-workspace.spec.ts`, `app/frontend/tests/demo/grid-workspace.demo.ts`, plus a dedicated Playwright multi-pane perf verification run.
- **Unchanged**: Legacy tmux relay (`/ws/terminals`), `RelayMux`, `TerminalClient`, `/$server/$window`, `/board/$name`, and `state.db` schema remain completely untouched.

## Open Questions

None — all four scope items, acceptance criteria, and baseline numbers are fully specified by `SHL-107` and `SHL-101`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Update `priority` / `maxFps` dynamically via `GridStreamHandle.setPriority(...)` instead of re-subscribing the HMXP stream | `grid-mux.ts` already implements `setPriority(priority, maxFps)`; keeping `priority` in the subscribe `useEffect` deps would trigger full unsubscribe/re-subscribe snapshot churn on every split focus switch | S:90 R:90 A:95 D:95 |
| 2 | Confident | Throttle `<AccessibleTextLayer>` DOM rebuilds with a ≥250 ms trailing timer plus immediate flush on focus/scroll/first snapshot and shallow line-equality skip | Matches SHL-107 scope ("debounced ≥250ms, or on focus/idle") while preserving `grid-terminal.spec.ts` assertions that wait on `grid-accessible-layer` text within Playwright's retry window | S:80 R:85 A:80 D:70 |
| 3 | Certain | Update hidden IME `<textarea>` anchor coordinates imperatively on `textareaRef.current.style` and gate FindBar live refresh on `findOpen && findQuery` | Eliminates the remaining two `presented`-dependent values in `grid-terminal.tsx` so live stream ticks execute zero React `setState` calls during normal operation | S:85 R:90 A:85 D:85 |
| 4 | Confident | Auto-avoid software WebGL2 (`SwiftShader`, `llvmpipe`, `softpipe`, `Software`, `Basic Render Driver`, `Mesa OffScreen`) under `preferredBackend="auto"` while preserving explicit `preferredBackend="webgl2"` | Prevents SwiftShader `ReadPixels` stalls in default production/auto mode while keeping explicit `webgl2` unit tests and WebGL context-loss E2E tests functional on headless Chromium | S:75 R:85 A:80 D:65 |
| 5 | Confident | Enforce the webview self-embed guard via path-normalized `new URL(raw, origin).pathname` against `/present/`, `/proxy/`, `/files/`, and `/api/plans/<id>/artifacts/` on both form submit and stored-URL render, and update existing `grid-workspace` E2E/demo fixture URLs away from `/api/health` | Prevents `..` traversal bypasses and blocks both user-typed and pre-stored SPA self-embeds; existing E2E/demo fixtures used `/api/health` before the allowlist existed and must conform to the new spec (Constitution § Test Integrity) | S:85 R:80 A:80 D:70 |
| 6 | Certain | Promote `MuxManager.Stop(muxID)` for production use and stop a deleted workspace's `hexomuxd` in `Service.DeleteWorkspace` only when no remaining workspace references `muxID`, plus reap `hexomuxd.pid` in `scripts/test-e2e.sh` `cleanup()` | Safely cleans up per-workspace `hexomuxd` on `delete(force: true)` and normal delete without killing a daemon still serving a terminal moved to another workspace; E2E sweep prevents detached daemon leaks on test exit/abort | S:85 R:85 A:85 D:75 |
| 7 | Certain | Open a single PR targeting base branch `grid` referencing `SHL-107` with before/after 4-pane & 16-pane perf measurements and record `xk plan result SHL-107` | Explicitly required by the Plan Policy and Issue Brief Completion & Handoff Rule | S:100 R:95 A:100 D:100 |

7 assumptions (4 certain, 3 confident, 0 tentative, 0 unresolved).
