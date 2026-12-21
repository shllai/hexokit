# Intake: G2 Live TTY Surfaces T3 — Scale 4, 9, and 16 Live TTY Surfaces

**Change**: 261221-5npk-g2-tty-t3-scale-live-surfaces
**Created**: 2026-12-21

## Origin

One-shot invocation via `/fab-new`, executing **T3** from `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` on top of the post-T2 `hexokit-perf` tip (`0cf8def99597e7905fd0f5289ff71be35d39ade5`, PR #1509), targeting `shllai/hexokit` `hexokit-perf` only:

> Execute T3 from /home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md targeting hexokit-perf only.
> Follow the Fast Feedback constitution: independent workload shards (5 min target, hard 6 min max), short targeted verification, durable results, no blind retries.
> Work in a fresh HexoKit worktree based on hexokit-perf and run just setup. In all test/benchmark subprocesses unset TMUX and TMUX_PANE and export a fresh private TMUX_TMPDIR.
> Scope: Scale 4, 9, and 16 live TTY surfaces. Skip redundant FitAddon/ResizeObserver geometry passes and settle layout churn in SurfaceLayout/TerminalClient; slice per-frame xterm.write work across streams (budget <=1-2ms/frame prioritizing focused input while serving all visible neighbors); reduce idle cursorBlink/WebGL overhead at 9/16 surfaces without hiding, pausing, or silently downgrading visible tiles. Zero per-viewer attach children and PTY FDs.
> Verify with surfaces-{1,4,9,16} (idle, mixed, flooding neighbor, all redraw) on Local & WAN, surface-echo, and switch. Record findings and PR on g2-review. Stop rules apply: no speculative changes, default/pin flips, promotion, tags, or releases.
>
> After /skill:fab-new creates the change, run `fab status set-base-branch <new-change> hexokit-perf`.

## Why

1. **The problem (Priority 3 multi-surface scaling misses in T0 & post-T2 state)**:
   - Priority 3 in `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` requires that at **4, 9, and 16 visible live TTY surfaces on both Local and WAN**, renderer CPU (idle and mixed separately), cold-open time until all terminals show correct content, focused echo `p99`, and worst-neighbor update delay `p99` must each be `≤ A`, with **zero per-viewer attach children and PTY FDs** (`attach_procs = 0`, `pty_fds = 0`), `valid: true`, `missing_markers: 0`, `webgl_context_losses: 0`, and every visible tile kept live.
   - In the 32-run T0 attribution report (`fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md`), `D` (`mux/zstd`) achieved `0` attach procs / `0` PTY FDs and beat `A` on WAN cold open (`2,690 ms` vs `4,529 ms` @16p), but **missed** on:
     - **Idle & mixed renderer CPU across all multi-surface counts**: Local `16p` idle/mixed CPU `18.7% / 27.9%` on `D` vs `12.3% / 19.6%` on `A` (`+6.4 / +8.3 pp`); WAN `16p` idle/mixed CPU `16.9% / 23.4%` vs `12.9% / 22.6%`; `9p` Local `17.0% / 22.2%` vs `10.1% / 15.4%`; `4p` Local `12.8% / 18.3%` vs `7.5% / 13.4%`.
     - **Local focused echo `p99` & worst-neighbor `p99`**: Local `4p` echo `102.2` vs `57.6 ms`, neighbor `83.7` vs `51.6 ms`; `9p` echo `182.1` vs `85.8 ms`, neighbor `193.1` vs `65.4 ms`; `16p` echo `212.7` vs `179.3 ms`, neighbor `272.9` vs `79.9 ms`.
     - **All-redraw 300-frame stress**: `16p` Local `D` renderer CPU `46.0%` vs `A` `39.4%` and `rAF p99 = 398 ms` vs `312 ms` (`4p` `358 ms` vs `154 ms`).
   - Post-T2 (`0cf8def99`, `fab/plans/sahil/perf/26-12-21-g2-tty-t2-results.md`) already closed the worst `zstd` `WriteBuffer` backlog regressions on flooding-neighbor stress (`9p` Local `94.2 ms` vs T0 `D` `215.1 ms`; `16p` Local `57.5 ms` / neighbor `96.4 ms` vs T0 `D` `156.6 / 260.4 ms`), **yet idle/mixed CPU (`16p` Local `18.0% / 23.0%`, `9p` Local `17.7% / 21.2%`) and all-redraw contention (`16p` Local `47.6%` CPU, `rAF p99 = 457 ms`) remain elevated**, and `D` vs same-build `A` has not yet been brought to `≤ A` independently across 1, 4, 9, and 16 surfaces.

2. **Root causes confirmed in code inspection & T0 diagnostics**:
   - **Redundant geometry & layout churn (`SurfaceLayout` + `TerminalFitTile` + `TerminalClient`)**:
     - `app/frontend/src/components/surface-layout.tsx:2092–2104`: `measure()` calls `setContainerBox({ x: 0, y: 0, w: r.width, h: r.height })` with a fresh object reference on every `ResizeObserver` fire without comparing `prev?.w === w && prev?.h === h`, forcing full `SurfaceLayout` re-renders of all `N` tiles on unchanged measurements.
     - `app/frontend/src/components/surface-layout.tsx:2968–2997` & `app/frontend/src/components/pinned-window-fit.tsx:92–113`: `renderContent` passes an inline closure `onProgressChange={(state, value) => handleTtyProgress(tileWinId, state, value)}` to `<TerminalFitTile>`, and `TerminalFitTile` passes an un-memoized `onGridChange` closure to `React.memo(TerminalClient)` — breaking memoization so every SSE snapshot or layout/focus state change re-renders all `N` `TerminalClient` instances.
     - `app/frontend/src/components/terminal-client.tsx:904–924, 1246–1253, 1322, 1362`: `ResizeObserver` ignores entry `contentRect` dimensions and schedules `fitAndSync()` unconditionally; `fitAndSync()` unconditionally runs `fitAddon.fit()` (which triggers synchronous layout/style reads via `getComputedStyle`/`clientWidth`), `terminal.scrollToBottom()`, `ws.resize(cols, rows)`, and `onGridChange(cols, rows)` even when container pixel bounds and proposed `(cols, rows)` are unchanged — and mount-time `hideTmuxStatus` / `terminalFontSize` effects also invoke `fitAndSync()` alongside `ResizeObserver` and `stream.onOpened`. In T0's `idle16p` diagnostic, this produced `11–17` `Layout/RecalcStyle` passes (vs `3` after settle) leaking straight into the idle CPU window.
   - **Uncoordinated per-tile `requestAnimationFrame` write bursts (`terminal-client.tsx:2069–2175`)**:
     - Each `TerminalClient` schedules its own independent `requestAnimationFrame(() => flushToTerminal(false))` with its own `MAX_WRITE_BYTES_PER_FRAME = 65536`. With 9 or 16 active streams (`mixed`, `flooding neighbor`, `all redraw`), up to `N × 64 KiB` of `xterm.write` work executes in a single animation frame with no shared `<= 1–2 ms/frame` time budget — causing `rAF p99 = 358–457 ms` spikes and starving focused echo or quiet neighbors.
   - **Idle `cursorBlink` & WebGL overhead across 9/16 mounted surfaces (`terminal-client.tsx:228–280, 1033, 1164–1188`)**:
     - All `N` mounted terminals initialize with `cursorBlink: true`, running blink timers and WebGL redraw/composite work on unfocused tiles at 9 and 16 surfaces, while `WEBGL_ATTACH_PER_FRAME = 4` attaches 4 WebGL contexts + texture atlases per frame during cold open without a frame-time budget.

3. **Why this approach over alternatives**:
   - Skipping unchanged geometry, stabilizing tile/callback identities, budgeting cross-stream `xterm.write` work to `<= 1–2 ms/frame` with focused-first + fair round-robin neighbor service, and eliminating unfocused idle `cursorBlink`/WebGL churn directly attacks the measured bottlenecks while keeping **every visible tile live, visible, and WebGL-rendered** — strictly honoring T3's rule against hiding, pausing, snapshotting, or silently downgrading visible terminals.
   - All changes live strictly in `shllai/hexokit` (`hexokit-perf`), requiring zero `shllai/tmux` edits, zero default/pin flips, and preserving `stream-mux`'s zero-attach-child / zero-PTY-FD invariant.

## What Changes

### 1. Isolated Worktree, Fast-Feedback Protocol & Frozen Post-T2 Baseline

- Work in a fresh HexoKit worktree based on `hexokit-perf` (`0cf8def99597e7905fd0f5289ff71be35d39ade5`) and run `just setup`.
- In every test and benchmark subprocess, unset `TMUX` and `TMUX_PANE` and export a fresh private `TMUX_TMPDIR` (`mktemp -d /tmp/hk-rig.XXXXXXXX`). Never touch live `xk serve` or user tmux servers.
- Follow Constitution § Fast Feedback: run independent workload shards (`surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16`, `surface-echo`, `switch`) targeting `≤ 5 min` (`6 min` hard wall-clock limit), start with targeted checks (`RK_CHECK_SECONDS=60`/`120`), diagnose before retrying (no blind retries), and save all durable JSON, logs, traces, commands, and metadata outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T3/<session>/`.
- Benchmark against the reviewed experimental `shllai/tmux` binary from T1 (`/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/261221-t1/tmux-t1-rel/tmux`, SHA `f478ddf3a677a161a9533a099f44a71fc52cd3a2`, binary SHA256 `73cad4eae8f068e79fca049cb75c819279f713733992395475d41ff26c9c2cf7`, features `option-notify,no-target,no-pty,stream-mux,stream-mux-paced`) with explicit `--tmux-bin` / `--tmux-rev`. Do **not** edit `configs/tmux/pinned-version.env`.

### 2. Phase 1 Scaling Profile & Per-Surface Cost Breakdown (Measure Before Tuning)

Before coding each intervention, capture a clean post-T2 baseline (`0cf8def99`) across `surfaces-1`, `surfaces-4`, `surfaces-9`, and `surfaces-16` (comparing `D` vs `A` on the same revision pair) to establish:
- Total cost and **marginal cost per additional live terminal** (idle CPU, mixed CPU, heap/RSS memory, active GPU/WebGL contexts, queued bytes, `Layout/RecalcStyle` count, and frame time / `rAF p99`) at 1, 4, 9, and 16 surfaces.
- The **first surface count where latency or resource use jumps** (probing nearby counts if a knee appears between 4→9 or 9→16 to isolate the cause).
- Exact breakdown of idle CPU contributors (post-open layout/fit churn vs `cursorBlink` timers vs WebGL repaint/composite vs SSE React re-renders) and mixed/stress latency contributors (cross-stream write bursts vs WebGL uploads).
- Keep any diagnostic instrumentation strictly opt-in and disabled in scored runs.

### 3. Skip Redundant `FitAddon` / `ResizeObserver` Geometry Passes & Settle Layout Churn (`SurfaceLayout`, `TerminalFitTile`, `TerminalClient`)

Test and apply one measured intervention at a time:

1. **Deduplicate `SurfaceLayout` container measurement & stabilize tile props (`app/frontend/src/components/surface-layout.tsx`, `app/frontend/src/components/pinned-window-fit.tsx`)**:
   - In `SurfaceLayout`'s `measure()` (`surface-layout.tsx:2092–2104`), compare rounded/exact `(width, height)` against `prev` in `setContainerBox((prev) => ...)` so identical dimensions return `prev` without triggering a re-render across all `N` tiles; also coalesce rapid `ResizeObserver` ticks onto a single `requestAnimationFrame` if layout churn occurs during mount/resize.
   - Stabilize `onProgressChange` passed from `SurfaceLayout` to `TerminalFitTile` (e.g., pass `leafId`/`tileWinId` + stable callback or per-window cached callback map) and wrap `TerminalFitTile` in `React.memo` with a `useCallback`-stabilized `onGridChange` so unrelated SSE ticks, focus shifts, or progress updates on one tile never re-render unaffected sibling `TerminalClient` mounts.
   - Verify stable React keys and tile identity across split, resize, reorder, close, reopen, and focus changes so adding/removing/reordering one tile never remounts unaffected `TerminalClient` instances, never churns their `RelayMux` streams, never drops their WebGL contexts, and cleans up removed tile resources cleanly.
2. **Gate unchanged geometry in `TerminalClient` (`app/frontend/src/components/terminal-client.tsx`)**:
   - Track the last observed container pixel size (`lastObservedWidth`, `lastObservedHeight`), last fitted grid (`lastFitCols`, `lastFitRows`), and last wire-synced grid per stream open (`lastSyncedCols`, `lastSyncedRows`, reset on `onOpened` / `onClosed` / reconnect so a fresh stream always learns the current grid).
   - In the container `ResizeObserver`, inspect `entries[entries.length - 1]?.contentRect` (falling back to element size when absent in jsdom): skip scheduling `fitAndSync()` when `width <= 0 || height <= 0` or when pixel dimensions match `(lastObservedWidth, lastObservedHeight)` (unless forced by a font-size or `hideTmuxStatus` change).
   - In `fitAndSync(force = false)`:
     - Check `fitAddon.proposeDimensions()` before calling `fitAddon.fit()` (or only call `fit()` + `scrollToBottom()` when proposed `(cols, rows)` differs from `(term.cols, term.rows)` or `force` is true), eliminating redundant DOM/canvas reflows and unnecessary `scrollToBottom()` work when geometry is unchanged.
     - Only emit `ws.resize(term.cols, term.rows)` and `onGridChange(term.cols, term.rows)` when `(term.cols, term.rows)` differs from `(lastSyncedCols, lastSyncedRows)` (or on fresh stream open), eliminating redundant resize control frames and tmux `SIGWINCH`/redraw storms at 9 and 16 tiles.
   - Skip mount-time duplicate `fitAndSync()` calls from `hideTmuxStatus` and `terminalFontSize` effects when their values have not changed since `init()` already configured and fitted the terminal (tracking previous applied values via refs).

### 4. Shared Cross-Stream Per-Frame `xterm.write` Scheduler (`terminal-client.tsx`)

Replace per-tile independent `requestAnimationFrame` write loops with a shared cross-stream scheduler (`TerminalFrameScheduler` in `app/frontend/src/components/terminal-client.tsx` or a dedicated helper `app/frontend/src/lib/terminal-frame-scheduler.ts` with colocated unit tests):

- **Single rAF coordinator & `<= 1–2 ms/frame` time budget**:
  - Maintain a shared set/ring of mounted dirty streams waiting to flush buffered `Uint8Array[]` chunks, driven by **one** `requestAnimationFrame` callback per frame instead of up to 16 independent rAF callbacks.
  - Budget total `xterm.write` dispatch time per animation frame to **`<= 1–2 ms`** (measured via `performance.now()`, e.g., `FRAME_WRITE_BUDGET_MS = 1.5` or `2.0`, tuned empirically from Phase 1 profiling; always executing at least one slice per frame so progress is guaranteed even on a slow host).
- **Focused-input priority + fair service for every visible neighbor**:
  - **Priority 1 (Focused stream)**: If the focused / actively-typing stream (`activeInputStreamToken` or `registerFocus`) has pending data (and is below `MAX_INFLIGHT_WRITE_BYTES`), service it **first** at the start of the frame so focused typing echo and interactive output never wait behind busy neighbors. Keep T1's immediate small-chunk interactive fast path (`<= 256 B`, `<= 4` writes/frame) intact when the focused stream is idle/not buffering.
  - **Priority 2 (All visible neighbors, fair round-robin)**: Service all remaining dirty visible streams in round-robin order starting from a rotating cursor (`rrCursor`) that advances across frames. Cap each non-focused stream's per-turn slice when multiple streams are active (e.g., adaptive slice size `4–16 KiB` when `dirtyCount > 1` vs `MAX_WRITE_BYTES_PER_FRAME = 64 KiB` for a single flooding stream so Priority 2 single-stream `flood_cat_20mb` throughput stays unregressed!).
  - When the frame's `<= 1–2 ms` budget is exhausted and dirty streams remain, stop the loop and schedule the next animation frame — resuming from the next neighbor in round-robin order so no visible tile is starved, stalled, or skipped.
- **Preserved invariants**:
  - Strict per-stream FIFO byte ordering (never drop, reorder, or discard terminal bytes).
  - Full compatibility with T2's `inFlightWriteBytes <= MAX_INFLIGHT_WRITE_BYTES` watermark, `terminal.write(chunk, cb)` completion-gated `stream.ack(...)`, `openGeneration` switch guard, and `onClosed` synchronous `drainAll = true` tail flush.

### 5. Reduce Idle `cursorBlink` & WebGL Overhead at 9/16 Surfaces (Zero Hiding, Pausing, or Silent Downgrading)

- **Focus-scoped `cursorBlink` (`app/frontend/src/components/terminal-client.tsx`)**:
  - Only enable `terminal.options.cursorBlink = true` on the currently focused terminal (`registerFocus` / actual textarea focus state, updated dynamically on focus/blur and `registerFocus` transitions — keeping `cursorBlink: false` when unfocused, or when `prefers-reduced-motion` is active).
  - Unfocused visible tiles still render a live static cursor and receive/paint every incoming byte immediately — eliminating up to 15 unnecessary 530 ms cursor-blink wakeups and WebGL canvas repaints/composites per second at 16 surfaces without hiding, pausing, or downgrading any visible tile.
- **Frame-budgeted WebGL attachment during cold open (`terminal-client.tsx:228–280`)**:
  - Evaluate budgeting `flushWebglAttachQueue()` by frame time (e.g., `<= 4–6 ms` or tuned `WEBGL_ATTACH_PER_FRAME` with focused tile prioritized first) so opening 9 or 16 terminals spreads expensive WebGL context + texture-atlas creation smoothly across frames without stalling first-paint marker arrival or causing context loss.
  - Record actual renderer choice (`__rkRenderer[windowId]` = `"webgl" | "canvas"`) and `webgl_context_losses` per tile; never silently downgrade to canvas/DOM to inflate scores (keep any fallback results strictly separate if a GPU hits its context cap).
- **Zero per-viewer attach children and PTY FDs**:
  - Confirm `stream-mux` holds `attach_procs = 0` and `pty_fds = 0` across 1, 4, 9, and 16 live surfaces, including after split/resize/reorder/close/reopen churn (no leaked streams, subscriptions, timers, or WebGL contexts).

### 6. Correctness, Lifecycle Tests & Full Benchmark Verification

- **Unit & component tests (`app/frontend/src/`)**:
  - `terminal-client.test.tsx` (and `terminal-frame-scheduler.test.ts` if extracted):
    - Unchanged-geometry `ResizeObserver` / `fitAndSync` skip (no redundant `fit()` or `ws.resize()` when dims unchanged; still resizes immediately when container dims or font size genuinely change, and always syncs on fresh `onOpened`).
    - Cross-stream `<= 1–2 ms/frame` write scheduler: focused stream serviced first; round-robin fairness across 4/9/16 active streams with rotating cursor; budget exhaustion defers remaining streams to next rAF without starving any stream; single-stream bulk slice preserves full `MAX_WRITE_BYTES_PER_FRAME` throughput; strict FIFO order, `inFlightWriteBytes` watermark, `stream.ack`, and `onClosed` drain preserved.
    - Focus-scoped `cursorBlink`: enabled on focused terminal, disabled on unfocused siblings, toggled cleanly on focus/blur without losing live rendering; `WebglAddon` attach stagger + `onContextLoss` disposal + cleanup on unmount.
  - `surface-layout.test.tsx`:
    - `containerBox` equality guard skips redundant re-renders on identical `ResizeObserver` rects.
    - Split, resize, reorder, close, reopen, and focus changes during active output preserve stable `TerminalClient` identity on unaffected tiles, keep borrowed `@N/tty` windows bound to their own state, route input strictly to the focused window, and dispose removed tile resources.
- **Required paired Before/After benchmarks (Local & `--wan`, bounded `< 6 min` shards)**:
  - `surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16` (each covering cold open, 30 s idle, 60 s mixed with focused echo + 250 ms neighbor updates, flooding-neighbor stress, and all-redraw 300-frame stress) on **both Local and WAN**, scoring `D` vs same-build `A` AND vs frozen post-T2 baseline `D`:
    - Require each scale point (1, 4, 9, 16) to pass independently: `valid: true`, `missing_markers: 0`, `webgl_context_losses: 0`, `attach_procs: 0`, `pty_fds: 0`, renderer CPU (idle & mixed separately), cold open, focused echo `p99`, and worst-neighbor `p99` each `≤ A`.
    - Report per-surface marginal cost table (CPU, memory, WebGL contexts, queued bytes, frame time) and the largest tested count meeting every check on each network.
  - Required control checks on **both Local and WAN**:
    - `surface-echo` (idle `p50 ≤ 21 ms` / `p99 ≤ 40 ms` on Local preserved; sibling flood `p99 ≤ A` preserved).
    - `switch` (Local & WAN `switch_isolated` `p95/p99 ≤ A`, `0` trials `> 1 s`; `switch_cross_session` unregressed).
    - Spot-check `flood` (`flood_cat_20mb` & `flood_tui_5s`) to verify T2 single-stream throughput and TUI CPU remain unregressed.
- **Qualification & Reporting**:
  - Run `just lint`, `just test-backend-race`, `just test-frontend` (sharded), `just build`, and targeted Playwright E2E covering multi-tile `SurfaceLayout` split/resize/reorder/close/reopen/focus + `echo-latency.spec.ts` + `window-switch-transition.spec.ts` + `connection-budget.spec.ts`.
  - Write T3 findings report at `fab/plans/sahil/perf/26-12-21-g2-tty-t3-results.md`, open PR targeting `hexokit-perf`, and record findings and PR link on `g2-review`.
  - **Hard stop rules**: no speculative changes, no default flips (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off preserved), no pin flips (`configs/tmux/pinned-version.env` untouched), no promotion to `main`, no tags, and no releases.

## Affected Memory

- `hexokit/ui/terminal`: (modify) Document unchanged-geometry `ResizeObserver`/`fitAndSync` gating, the shared cross-stream `<= 1–2 ms/frame` write scheduler (focused-first priority + fair round-robin neighbor service), focus-scoped `cursorBlink`, and frame-budgeted `WebglAddon` attachment.
- `hexokit/ui/lenses-and-layout`: (modify) Document `SurfaceLayout` `containerBox` equality deduplication and memoized `TerminalFitTile` callback/identity stability across split, resize, reorder, close, reopen, and focus updates.

## Impact

- **Frontend components & scheduling**: `app/frontend/src/components/surface-layout.tsx`, `app/frontend/src/components/pinned-window-fit.tsx`, `app/frontend/src/components/terminal-client.tsx`, optional new helper `app/frontend/src/lib/terminal-frame-scheduler.ts`
- **Frontend tests**: `app/frontend/src/components/terminal-client.test.tsx`, `app/frontend/src/components/surface-layout.test.tsx`, optional `app/frontend/src/lib/terminal-frame-scheduler.test.ts`, targeted Playwright e2e verification
- **Docs & durable evidence**: `fab/plans/sahil/perf/26-12-21-g2-tty-t3-results.md`, durable raw benchmark/profile artifacts under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T3/`
- **Untouched surfaces**: `shllai/tmux` untouched, `configs/tmux/pinned-version.env` untouched, Go backend untouched unless Phase 1 profiling reveals a backend-side scaling bug (none currently indicated; `attach_procs = 0` and `pty_fds = 0` already verified under `stream-mux`).

## Open Questions

- Exact tuned `FRAME_WRITE_BUDGET_MS` (`1.0–2.0 ms`) and multi-stream per-turn byte slice quantum (`4–16 KiB` when `dirtyCount > 1`) — to be selected empirically during apply from paired Local & WAN `surfaces-{4,9,16}` (mixed, flooding-neighbor, all-redraw) and `flood_cat_20mb` measurements.
- Exact share of the `+4.4–6.2 pp` idle CPU delta on `D` vs `A` attributable to `ResizeObserver`/`fitAndSync` layout settle vs unfocused `cursorBlink` vs WebGL/rAF timers — to be isolated first in Phase 1 profiling before locking each intervention.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Target `shllai/hexokit` `hexokit-perf` exclusively (base branch `hexokit-perf`, starting from post-T2 SHA `0cf8def99`) with zero `shllai/tmux` edits, default flips, pin flips, promotion, tags, or releases | Explicitly mandated by user prompt and `g2-261220/plan.md` stop rules | S:100 R:95 A:100 D:100 |
| 2 | Certain | Never hide, pause, snapshot, or silently downgrade visible terminals to improve scaling scores; preserve `attach_procs = 0`, `pty_fds = 0`, `valid: true`, `missing_markers: 0`, and explicit per-tile renderer / context-loss reporting | Explicitly mandated by user prompt and `g2-261220/plan.md` § T3 | S:100 R:95 A:100 D:100 |
| 3 | Certain | Skip redundant `FitAddon`/`ResizeObserver` geometry passes in `TerminalClient` and deduplicate unchanged `containerBox` + stabilize `TerminalFitTile` callbacks in `SurfaceLayout` | Directly confirmed in `surface-layout.tsx:2092–2104`, `pinned-window-fit.tsx:92–113`, and `terminal-client.tsx:904–924, 1246–1253` and explicitly scoped in user prompt | S:95 R:90 A:95 D:95 |
| 4 | Confident | Coordinate per-frame `xterm.write` across all mounted `TerminalClient` instances via a shared single-rAF scheduler budgeted at `<= 1–2 ms/frame`, prioritizing focused input first and round-robin servicing every visible neighbor with an adaptive slice quantum that keeps single-stream `flood_cat_20mb` throughput at `64 KiB/frame` | Explicitly scoped in user prompt; exact `1.0–2.0 ms` threshold and multi-stream slice quantum are empirically tuned against `surfaces-{4,9,16}` and `flood` and trivially reversible | S:80 R:80 A:75 D:70 |
| 5 | Confident | Scope `cursorBlink: true` to the focused terminal only (keeping a live static cursor on unfocused visible tiles) and evaluate frame-budgeted `WebglAddon` attachment after Phase 1 idle/cold-open profiling | Reduces idle repaint/timer overhead at 9/16 surfaces without hiding, pausing, or downgrading visible tiles; easily reversible and validated empirically in Phase 1 | S:80 R:80 A:75 D:70 |
| 6 | Certain | Enforce Fast Feedback constitution (`≤ 5 min` target, `6 min` hard wall-clock max per independent shard), isolated subprocesses (`unset TMUX TMUX_PANE`, fresh private `TMUX_TMPDIR`), durable results under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T3/`, and record findings + PR on `g2-review` | Explicitly required by user prompt and `fab/project/constitution.md` § Fast Feedback | S:100 R:95 A:100 D:100 |

6 assumptions (4 certain, 2 confident, 0 tentative, 0 unresolved).
