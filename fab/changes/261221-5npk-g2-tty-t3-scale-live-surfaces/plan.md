# Plan: G2 Live TTY Surfaces T3 — Scale 4, 9, and 16 Live TTY Surfaces

**Change**: 261221-5npk-g2-tty-t3-scale-live-surfaces
**Intake**: `intake.md`

## Requirements

### Measurement & Isolation: Phase 1 Scaling Profile

#### R1: Isolated Worktree Setup & Post-T2 Per-Surface Cost Baseline
All T3 setup, profiling, tests, and benchmarks SHALL execute in this fresh `hexokit-perf`-based worktree (`just setup`) with `TMUX` and `TMUX_PANE` unset and a fresh private `TMUX_TMPDIR` (`mktemp -d /tmp/hk-rig.XXXXXXXX`) in every test/benchmark subprocess, using the reviewed experimental `shllai/tmux` binary from T1 (`/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/261221-t1/tmux-t1-rel/tmux`, SHA `f478ddf3a677a161a9533a099f44a71fc52cd3a2`, SHA256 `73cad4eae8f068e79fca049cb75c819279f713733992395475d41ff26c9c2cf7`). Every benchmark shard MUST target `≤ 5 min` and enforce the `6 min` Fast Feedback wall-clock limit, saving raw artifacts outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T3/<session>/`. Before locking tuning constants, Phase 1 MUST capture a clean post-T2 (`0cf8def99`) scaling profile across 1, 4, 9, and 16 live surfaces (`D` vs `A`) measuring total and marginal cost per additional live terminal (idle CPU, mixed CPU, memory, active WebGL contexts, queued bytes, `Layout/RecalcStyle` passes, and frame time / `rAF p99`) and identifying the first surface count where latency or resource use jumps.

- **GIVEN** a clean post-T2 worktree (`0cf8def99`) with `just setup` completed and loopback `qdisc` verified `noqueue`
- **WHEN** independent `surfaces-{1,4,9,16}` shards run for cells `A` and `D` with `unset TMUX TMUX_PANE` and a fresh private `TMUX_TMPDIR`
- **THEN** each shard finishes within 6 minutes with `valid: true` and durable JSON/logs saved under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T3/`
- **AND** the Phase 1 profile quantifies marginal per-surface CPU/memory/WebGL/frame-time cost and identifies the dominant idle and mixed bottlenecks before tuning begins

### Frontend Layout & Geometry: Redundant Pass Skipping

#### R2: Deduplicate `SurfaceLayout` Measurement, Stabilize Tile Callbacks & Gate Unchanged `TerminalClient` Geometry
`SurfaceLayout` (`app/frontend/src/components/surface-layout.tsx`) MUST compare measured container `(width, height)` against the previous `containerBox` before calling `setContainerBox` so identical dimensions return `prev` without triggering a re-render across all `N` tiles, and MUST pass stable callbacks to a memoized `TerminalFitTile` (`app/frontend/src/components/pinned-window-fit.tsx`) whose `onGridChange` callback is `useCallback`-stabilized so unrelated SSE snapshots, focus shifts, or sibling progress ticks do not re-render unaffected `TerminalClient` mounts. `TerminalClient` (`app/frontend/src/components/terminal-client.tsx`) MUST gate `ResizeObserver` callbacks on changed positive container pixel dimensions, gate `fitAndSync()` so `fitAddon.fit()` and `terminal.scrollToBottom()` are skipped when proposed `(cols, rows)` already match `(term.cols, term.rows)` (unless forced), deduplicate wire `ws.resize(cols, rows)` and `onGridChange(cols, rows)` per stream open (resetting last-synced dims on `onOpened`/`onClosed`), and skip redundant mount-time `fitAndSync()` calls in `hideTmuxStatus` / `terminalFontSize` effects when their values match the values already applied during `init()`.

- **GIVEN** 4, 9, or 16 mounted `TerminalClient` tiles in `SurfaceLayout` at steady container dimensions
- **WHEN** `ResizeObserver` re-fires with unchanged pixel dimensions, or an unrelated `/ws/state` SSE snapshot or sibling tile progress update arrives
- **THEN** `SurfaceLayout` does not allocate a new `containerBox` object or re-render unaffected `TerminalFitTile`/`TerminalClient` siblings
- **AND** `TerminalClient` invokes neither `fitAddon.fit()`, `terminal.scrollToBottom()`, nor `ws.resize()` when geometry and proposed grid `(cols, rows)` are unchanged
- **AND** when a tile's container dimensions, `terminalFontSize`, or `hideTmuxStatus` genuinely change — or a fresh stream emits `onOpened` — `TerminalClient` fits and syncs the updated `(cols, rows)` to the backend immediately

### Frontend Write Scheduling: Cross-Stream Per-Frame Slicing

#### R3: Shared Cross-Stream `<= 1–2 ms/frame` `xterm.write` Scheduler with Focused-Input Priority & Fair Neighbor Service
Buffered coalesced `xterm.write` flushes across all mounted `TerminalClient` instances MUST be coordinated by a single shared per-frame scheduler (`app/frontend/src/lib/terminal-frame-scheduler.ts` wired into `app/frontend/src/components/terminal-client.tsx`) running one `requestAnimationFrame` pass with a `<= 1–2 ms` wall-time budget per frame (measured via `performance.now()`, executing at least one slice per frame so progress is guaranteed). The scheduler SHALL service the focused / actively-typing stream (`activeInputStreamToken` or `registerFocus`) **first**, then service all other visible dirty streams in fair round-robin order using a persistent rotating cursor (`rrCursor`) across frames with an adaptive per-turn slice quantum (using a smaller slice when multiple streams are dirty while retaining `MAX_WRITE_BYTES_PER_FRAME = 64 KiB` when a single stream is flushing so Priority 2 `flood_cat_20mb` throughput is unregressed). T1's immediate small-chunk echo fast path (`<= 256 B`, `<= 4` writes/frame), strict per-stream FIFO ordering, zero dropped/discarded bytes, T2's `inFlightWriteBytes <= MAX_INFLIGHT_WRITE_BYTES` watermark, completion-callback-gated `stream.ack(...)`, `openGeneration` switch guard, and `onClosed` synchronous full drain MUST remain completely intact.

- **GIVEN** 4, 9, or 16 live TTY surfaces where one focused terminal receives user keystrokes while neighbors emit periodic updates or flood/redraw concurrently
- **WHEN** multiple streams accumulate buffered data in the same animation frame
- **THEN** a single shared `requestAnimationFrame` pass services the focused stream first and advances through dirty neighbors in round-robin order until the `<= 1–2 ms` per-frame budget is exhausted, deferring remaining dirty streams to the next animation frame starting at the next neighbor cursor
- **AND** no visible neighbor is starved across frames, no terminal bytes are dropped or reordered, `stream.ack` accounting remains exact, and single-stream `flood_cat_20mb` retains full slice throughput

### Frontend Idle Rendering & WebGL: Zero Downgrade Scaling

#### R4: Focus-Scoped `cursorBlink`, Frame-Budgeted WebGL Attachment & Zero-Downgrade Live Surface Invariants
`TerminalClient` MUST enable `cursorBlink: true` only on the currently focused terminal (and disable `cursorBlink` on unfocused live tiles or when `prefers-reduced-motion: reduce` applies), keeping a visible non-blinking cursor and immediate live output rendering on every unfocused tile. Cold-open `WebglAddon` attachment (`flushWebglAttachQueue`) SHOULD prioritize the focused tile and spread context + texture-atlas creation across animation frames using a bounded per-frame budget so opening 9 or 16 terminals does not stall first-paint markers or trigger context loss. Implementation MUST NEVER hide, pause, snapshot, or silently downgrade visible terminals to canvas/DOM to improve scores; every tile MUST report its actual renderer (`window.__rkRenderer[windowId]`) and `webgl_context_losses`, and `stream-mux` MUST maintain `attach_procs = 0` and `pty_fds = 0` across 1, 4, 9, and 16 live surfaces.

- **GIVEN** 9 or 16 visible live TTY surfaces mounted in `SurfaceLayout`
- **WHEN** the surfaces sit idle or receive background updates while one tile holds focus
- **THEN** only the focused tile runs `cursorBlink: true` while all unfocused visible tiles keep `cursorBlink: false` with live WebGL rendering and immediate output updates
- **AND** moving focus to another tile immediately toggles `cursorBlink` onto the newly focused tile and off the previously focused tile
- **AND** all visible tiles remain live with `webgl_context_losses: 0`, `attach_procs: 0`, `pty_fds: 0`, and explicit per-tile renderer reporting

### Multi-Tile Lifecycle Stability

#### R5: Stable Tile Identity & Clean Resource Disposal Across Layout Mutations
Split, resize, reorder, close, reopen, and focus changes in `SurfaceLayout` during active terminal output MUST preserve stable React tile identity for unaffected tiles (zero unnecessary remounts, zero stream churn, zero lost WebGL contexts), keep borrowed `@N/tty` windows bound to their own isolated tmux state, route keyboard input exclusively to the focused window, and dispose all removed tile resources (stream, `ResizeObserver`, rAF/scheduler registration, `WebglAddon`, and DOM listeners) cleanly on close.

- **GIVEN** a multi-tile `SurfaceLayout` containing a home TTY and borrowed `@N/tty` tiles receiving continuous output
- **WHEN** the user splits a new tile, resizes dividers, reorders tiles, closes a tile, reopens a tile, or shifts focus between tiles
- **THEN** unaffected tiles keep their existing `TerminalClient` mount, `RelayMux` stream, WebGL context, and buffer intact
- **AND** closed tiles unregister from the shared frame scheduler, close their stream, disconnect their `ResizeObserver`, and dispose their xterm/WebGL instances with zero leaked handles
- **AND** keyboard input typed after each focus change reaches only the newly focused window

### Verification, Reporting & Stop Rules

#### R6: Paired Local & WAN Verification, Qualification Suite, T3 Findings Report & Stop Rules
Every code intervention MUST be verified with unit/component tests, qualification checks (`just lint`, `just test-backend-race`, `just test-frontend` sharded, `just build`, and targeted Playwright E2E), and clean (`git_dirty: false`) paired Local & `--wan` independent benchmark shards covering `surfaces-{1,4,9,16}` (cold open, 30 s idle, 60 s mixed, flooding neighbor, all redraw), `surface-echo`, `switch`, and a `flood` control (`D` vs same-build `A` and vs frozen post-T2 baseline). Each scale point (1, 4, 9, 16) MUST be scored independently with `valid: true`, `missing_markers: 0`, `webgl_context_losses: 0`, `attach_procs: 0`, `pty_fds: 0`, and worst-neighbor + idle/mixed CPU reported separately. Results MUST be published to `fab/plans/sahil/perf/26-12-21-g2-tty-t3-results.md` with per-surface marginal cost, largest passing surface count per network, raw artifact paths under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T3/`, and remaining blockers if any target still misses. Stop rules MUST be enforced: zero `shllai/tmux` edits, zero default flips (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off), zero `configs/tmux/pinned-version.env` flips, and zero promotions, tags, or releases.

- **GIVEN** the T3 candidate on `hexokit-perf` with all unit, qualification, and paired Local & WAN benchmark shards complete
- **WHEN** `fab/plans/sahil/perf/26-12-21-g2-tty-t3-results.md` is reviewed alongside `git diff origin/hexokit-perf`
- **THEN** every scale point 1, 4, 9, and 16 has clean (`git_dirty: false`) Local & WAN `D` vs `A` evidence plus `surface-echo`, `switch`, and `flood` control evidence, with `lo` `qdisc` verified `noqueue` pre & post
- **AND** `configs/tmux/pinned-version.env`, default relay/encoding/tracing flags, and `shllai/tmux` remain completely untouched

### Non-Goals

- Changes to `shllai/tmux` or `configs/tmux/pinned-version.env` — T3 targets `shllai/hexokit` `hexokit-perf` exclusively.
- Board-specific rendering, deprecation, or removal — explicitly outside `g2-261220/plan.md`.
- Local cross-session switching route-commit latency (`< 15 ms` p50) — owned by T4.
- Overnight soak, 100-cycle disconnect/reconnect chaos, or real-hardware mobile/desktop WAN matrix — owned by T5.
- Default/pin flips, promotion to `main`, tags, or releases — prohibited by stop rules.

### Design Decisions

#### Single Shared rAF Write Scheduler with Adaptive Slice Quantum
**Decision**: Coordinate all mounted `TerminalClient` coalesced flushes through one module-level `TerminalFrameScheduler` (`app/frontend/src/lib/terminal-frame-scheduler.ts`) with a `<= 1–2 ms/frame` `performance.now()` budget, focused-stream-first priority, persistent round-robin neighbor cursor, and adaptive multi-stream slice quantum (`64 KiB` for a single dirty stream vs smaller per-turn slice when `dirtyCount > 1`).
**Why**: Eliminates `N` uncoordinated rAF callbacks dumping up to `16 × 64 KiB = 1 MiB` into `xterm.js` in one frame (which spiked `rAF p99` to `358–457 ms` on 4/9/16p all-redraw and flooding-neighbor runs) while guaranteeing focused keystrokes land first, every visible neighbor makes forward progress without starvation, and single-stream `flood_cat_20mb` throughput from T2 is preserved.
**Rejected**: Per-tile independent rAF loops with fixed global byte caps (cannot prevent `N` simultaneous tiles from overrunning a single 16.67 ms frame or enforce fair round-robin ordering across tiles) and throttling/pausing unfocused tiles (violates T3's "every surface stays live" invariant).
*Introduced by*: 261221-5npk-g2-tty-t3-scale-live-surfaces

#### Focus-Scoped `cursorBlink` Without Paused or Downgraded Tiles
**Decision**: Set `terminal.options.cursorBlink = true` only on the focused terminal (updating dynamically on focus/blur and `registerFocus` transitions, and forcing `false` under `prefers-reduced-motion`), keeping unfocused visible terminals live with a static cursor and active WebGL rendering.
**Why**: Unfocused terminals do not accept keystrokes, so blinking 15 idle cursors wakes timers and triggers WebGL cursor-cell repaints/composites on idle canvases with zero user benefit; turning blink off on unfocused tiles cuts idle renderer CPU while every tile remains live, visible, and WebGL-accelerated.
**Rejected**: Hiding, pausing, snapshotting, or silently downgrading unfocused tiles to the canvas/DOM renderer (explicitly prohibited by T3 and degrades live visibility).
*Introduced by*: 261221-5npk-g2-tty-t3-scale-live-surfaces

## Tasks

### Phase 1: Setup & Baseline Profile

- [x] T001 Run `just setup` in this worktree, verify isolated subprocess protocol (`unset TMUX TMUX_PANE`, fresh private `TMUX_TMPDIR`, `lo` `noqueue`, T1 tmux binary `73cad4eae...`), and capture Phase 1 post-T2 (`0cf8def99`) scaling profile across `surfaces-{1,4,9,16}` (`D` vs `A`, Local & WAN bounded `< 6 min` shards) recording per-surface marginal cost and idle/mixed bottleneck breakdown under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T3/` <!-- R1 -->

### Phase 2: Core Implementation

- [x] T002 Deduplicate `containerBox` measurements and stabilize `onProgressChange` in `app/frontend/src/components/surface-layout.tsx`, memoize `TerminalFitTile` with stable `onGridChange` in `app/frontend/src/components/pinned-window-fit.tsx`, and gate redundant `ResizeObserver` / `fitAndSync()` / mount-time `fit()` & `ws.resize()` passes in `app/frontend/src/components/terminal-client.tsx`; measure geometry/idle-CPU impact on targeted shard <!-- R2 -->
- [x] T003 Create `app/frontend/src/lib/terminal-frame-scheduler.ts` implementing the shared single-rAF `<= 1–2 ms/frame` write scheduler (focused-first priority, rotating round-robin neighbor cursor, adaptive multi-stream slice quantum) and wire it into `app/frontend/src/components/terminal-client.tsx` preserving T1 immediate echo fast path, T2 `inFlightWriteBytes`/`stream.ack` backpressure, FIFO order, and `onClosed` drain; measure mixed/stress impact on targeted `surfaces-9`/`surfaces-16` shards <!-- R3 -->
- [x] T004 Implement focus-scoped `cursorBlink` (respecting focus/blur, `registerFocus`, and `prefers-reduced-motion`) and frame-budgeted `WebglAddon` cold-open attachment (focused-tile priority, explicit `__rkRenderer` & `webgl_context_losses` reporting, zero hiding/pausing/silent downgrading) in `app/frontend/src/components/terminal-client.tsx`; verify idle CPU, cold open, and `attach_procs = 0` / `pty_fds = 0` on targeted shards <!-- R4 -->

### Phase 3: Integration & Tests

- [x] T005 Add/update unit and component tests in `app/frontend/src/lib/terminal-frame-scheduler.test.ts`, `app/frontend/src/components/terminal-client.test.tsx`, and `app/frontend/src/components/surface-layout.test.tsx` covering unchanged-geometry gating, cross-stream `<= 1–2 ms` scheduling fairness & FIFO/ack invariants, focus-scoped `cursorBlink` & WebGL attach/context-loss handling, and stable tile identity + resource cleanup across split/resize/reorder/close/reopen/focus during output <!-- R5 -->

### Phase 4: Verification & Report

- [x] T006 Run clean (`git_dirty: false`) paired Local & `--wan` independent benchmark shards (`surfaces-{1,4,9,16}`, `surface-echo`, `switch`, and `flood` control; `D` vs same-build `A` and vs frozen post-T2 baseline), verify `lo` `qdisc` clean pre/post, run qualification (`just lint`, `just test-backend-race`, `just test-frontend` sharded, `just build`, targeted Playwright E2E), and write `fab/plans/sahil/perf/26-12-21-g2-tty-t3-results.md` enforcing all stop rules <!-- R6 -->

## Execution Order

- T001 precedes T002–T004 so every intervention is grounded in measured Phase 1 per-surface cost data.
- T002, T003, and T004 execute sequentially (one measured intervention at a time, confirming each change helps without trading regressions).
- T005 runs after T002–T004 settle exact APIs and constants.
- T006 runs last on a clean committed tree (`git_dirty: false`) after T005 passes.

## Acceptance

### Functional Completeness

- [x] A-001 R1: Phase 1 post-T2 (`0cf8def99`) scaling profile across 1, 4, 9, and 16 surfaces (`D` vs `A`) is saved under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T3/` with marginal per-surface cost and isolated subprocess verification (`unset TMUX TMUX_PANE`, fresh `TMUX_TMPDIR`, T1 tmux binary `73cad4eae...`)
- [x] A-002 R2: `SurfaceLayout` deduplicates unchanged `containerBox` rects and passes stable callbacks to memoized `TerminalFitTile`; `TerminalClient` skips redundant `fitAddon.fit()`, `scrollToBottom()`, and `ws.resize()` when container dims / proposed grid `(cols, rows)` are unchanged and skips redundant mount-time `fitAndSync()` calls
- [x] A-003 R3: Shared single-rAF `TerminalFrameScheduler` budgets coalesced `xterm.write` work to `<= 1–2 ms/frame` across mounted streams, prioritizes focused input first, services all visible dirty neighbors fairly via rotating round-robin, and preserves T1 fast path, T2 `inFlightWriteBytes`/`stream.ack`, FIFO order, single-stream `64 KiB` slice throughput, and `onClosed` drain
- [x] A-004 R4: `cursorBlink` is active only on the focused terminal (disabled on unfocused tiles and under `prefers-reduced-motion`), `WebglAddon` attachment is frame-budgeted without hiding/pausing/downgrading visible tiles, actual `__rkRenderer` and `webgl_context_losses` are recorded per tile, and `attach_procs = 0` / `pty_fds = 0` hold under `stream-mux`
- [x] A-005 R5: Split, resize, reorder, close, reopen, and focus changes during active output preserve stable `TerminalClient` identity on unaffected tiles, keep borrowed `@N/tty` windows bound to their own state, direct input exclusively to the focused window, and dispose removed tile resources cleanly
- [x] A-006 R6: Clean (`git_dirty: false`) paired Local & `--wan` benchmarks (`surfaces-{1,4,9,16}`, `surface-echo`, `switch`, `flood` control), qualification suite (`just lint`, `just test-backend-race`, `just test-frontend`, `just build`, targeted Playwright E2E), and `fab/plans/sahil/perf/26-12-21-g2-tty-t3-results.md` are complete with all stop rules intact

### Behavioral Correctness

- [x] A-007 R2: Genuine container resizes, font-size changes, `hideTmuxStatus` toggles, and fresh `stream.onOpened` events still trigger `fitAddon.fit()` and emit `ws.resize(cols, rows)` immediately without stale geometry
- [x] A-008 R3: Under multi-surface mixed, flooding-neighbor, and all-redraw workloads, zero bytes are dropped or reordered, `stream.ack` matches written bytes exactly, and focused keystrokes are not starved by busy neighbors
- [x] A-009 R4: Moving focus between live TTY tiles dynamically enables `cursorBlink` on the newly focused tile and disables it on the previously focused tile while all unfocused tiles continue rendering incoming bytes live on WebGL

### Scenario Coverage

- [x] A-010 R5: Unit and component tests in `terminal-frame-scheduler.test.ts`, `terminal-client.test.tsx`, and `surface-layout.test.tsx` pass and cover unchanged-geometry skip, cross-stream round-robin & budget deferral, focus-scoped `cursorBlink`, WebGL attach/context-loss cleanup, and split/resize/reorder/close/reopen/focus tile identity
- [x] A-011 R6: Paired Local & WAN `surfaces-{1,4,9,16}` shards pass validity checks (`valid: true`, `missing_markers: 0`, `webgl_context_losses: 0`, `attach_procs: 0`, `pty_fds: 0`) alongside `surface-echo`, `switch`, and `flood` controls, with per-scale `D` vs `A` comparison and largest passing count documented in `fab/plans/sahil/perf/26-12-21-g2-tty-t3-results.md`

### Edge Cases & Error Handling

- [x] A-012 R3: A single chunk larger than the multi-stream slice cap or a slow frame exceeding `FRAME_WRITE_BUDGET_MS` still executes at least one chunk per frame (zero live-lock/starvation), and closing/switching a stream cancels its scheduler registration and flushes/reconciles cleanly
- [x] A-013 R4: WebGL context loss on any tile disposes the failed `WebglAddon`, reports fallback via `__rkRenderer` without freezing the terminal or leaking contexts, and unmounting before deferred WebGL attach cancels the queued task cleanly
- [x] A-014 R6: Loopback `qdisc` is verified `noqueue` before and after WAN runs, zero `shllai/tmux` files or `configs/tmux/pinned-version.env` or default `RK_TERMINAL_MUX`/`RK_TERMINAL_ENC`/tracing flags are altered

### Code Quality

- [x] A-015 Pattern consistency: New code in `terminal-frame-scheduler.ts`, `terminal-client.tsx`, `pinned-window-fit.tsx`, and `surface-layout.tsx` follows TypeScript narrowing (no unnecessary `as` casts), focused function sizing, named constants (no magic numbers), and comment discipline (invariants/"why" only, no change-ID narration)
- [x] A-016 No unnecessary duplication: Existing utilities (`takeBinarySlice`, `mergeBinaryBuffers`, `React.memo`, `useCallback`) are reused rather than duplicated

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/frontend/src/components/terminal-client.tsx:248` (`MAX_WRITE_BYTES_PER_FRAME`) — pass-through alias to `SINGLE_STREAM_SLICE_BYTES` now referenced only as the default parameter of `flushToTerminal`, whose callers pass `maxBytes` explicitly via `terminalFrameScheduler` or `drainAll = true`.

## Deferred Findings

- should-fix — `app/frontend/src/components/pinned-window-fit.tsx:104-117` — `areTerminalFitTilePropsEqual` checks `prevKeys.length === nextKeys.length` and `Object.is(prev[key], next[key])` without `Object.prototype.hasOwnProperty.call(next, key)`; if a future caller passes conditional spread props of equal key count where a key in `prev` is `undefined` and a different key in `next` is defined, the comparator would skip a needed re-render.
- should-fix — `app/frontend/src/lib/terminal-frame-scheduler.test.ts:183-226` — test `"handles yield, backpressure, clearDirty, and unregister with clean rAF cancellation"` names `clearDirty` in its title but never calls or asserts `clearDirty()` directly (used by `terminal-client.tsx` on `onOpened` and `onClosed`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Extract the shared cross-stream `<= 1–2 ms/frame` write coordinator into `app/frontend/src/lib/terminal-frame-scheduler.ts` with colocated unit tests | Keeps `terminal-client.tsx` (already >2,500 lines) modular and lets round-robin, budget-exhaustion, and focused-priority logic be unit-tested deterministically with synthetic clocks | S:95 R:95 A:95 D:90 |
| 2 | Confident | Use an adaptive per-turn byte slice quantum (`64 KiB` when 1 stream is dirty vs `4–16 KiB` when `dirtyCount > 1`, tuned from Phase 1/T003 measurements) under a `1.5–2.0 ms/frame` `performance.now()` budget | Preserves T2's single-stream `flood_cat_20mb` WAN throughput while preventing any single busy neighbor from monopolizing a multi-surface frame; exact values empirically validated in T003 | S:80 R:85 A:80 D:75 |
| 3 | Confident | Track container pixel dimensions via `ResizeObserver` `contentRect` (with element fallback for jsdom) and compare `fitAddon.proposeDimensions()` against `(term.cols, term.rows)` plus per-open `(lastSyncedCols, lastSyncedRows)` in `TerminalClient` | Avoids redundant DOM layout reads and tmux resize storms without breaking jsdom unit tests where `contentRect` may be zero/mocked | S:85 R:85 A:85 D:80 |
| 4 | Certain | Never modify `shllai/tmux`, `configs/tmux/pinned-version.env`, or default `RK_TERMINAL_MUX`/`RK_TERMINAL_ENC`/tracing flags; report any remaining target miss transparently rather than hiding/pausing/downgrading tiles | Explicitly mandated by `g2-261220/plan.md` § T3 and prompt stop rules | S:100 R:95 A:100 D:100 |

4 assumptions (2 certain, 2 confident, 0 tentative).
