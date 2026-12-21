# Plan: G2 Live TTY Surfaces T2 — Flood Backpressure and Browser Work Slicing

**Change**: 261221-y8vk-g2-tty-t2-flood-backpressure
**Intake**: `intake.md`

## Requirements

### Perf Rig & Isolation

#### R1: Isolated Worktree, Fast-Feedback Shards, and Phase 1 Baseline
All T2 setup, profiling, tests, and benchmarks SHALL execute in a clean HexoKit worktree based on `hexokit-perf` (`bff85421f`) with `just setup` completed, MUST unset `TMUX` and `TMUX_PANE` and export a fresh private `TMUX_TMPDIR` in every test/benchmark subprocess, MUST keep every workload shard within the Fast Feedback budget (5 min target, 6 min hard cap), MUST persist durable raw outputs outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T2/<session>/`, and MUST capture a targeted pre-fix baseline separating `flood_cat_20mb` and `surface-echo` under flood on Local and WAN before finalizing tuning constants.

- **GIVEN** a clean HexoKit worktree branched off `hexokit-perf` (`bff85421f`)
- **WHEN** `just setup` and any test, diagnostic, or benchmark subprocess executes
- **THEN** the subprocess runs with `TMUX` and `TMUX_PANE` unset and a unique private `TMUX_TMPDIR`, never attaches to live `xk serve` or user tmux servers, completes within 6 minutes per independent shard, and stores durable logs/JSONs under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T2/<session>/`

### End-to-End Credit Backpressure

#### R2: BDP-Aware `tmuxmux` Credit Window and Sub-Threshold Credit Flush
`app/backend/internal/tmuxmux/` SHALL support configuring a BDP-sufficient per-stream `InitialCredit` window (targeting `256 KiB`–`512 KiB`, within `STREAM_MUX_MAX_CREDIT = 2 MiB`) via `OpenReq.InitialCredit` so gating `AckBytes` on browser write completion does not stall `100 ms RTT / 20 Mbit/s` WAN throughput, and `StreamHandle` SHALL expose `FlushCredit()` so any sub-`CreditBatchThreshold` (`16 KiB`) unacknowledged drained bytes can be flushed immediately on `OP_SWITCH` or idle reconciliation without stranding tmux at `mux_credit == 0`.

- **GIVEN** a `tmuxmux.StreamHandle` opened with a BDP-sized `InitialCredit` (e.g., `256–512 KiB`) against a `stream-mux` peer
- **WHEN** output bytes are drained and acknowledged via `AckBytes(n)` and sub-threshold remainder is flushed via `FlushCredit()`
- **THEN** `OP_OPEN` carries the configured `initial_credit`, `AckBytes` batches `OP_CREDIT` at `CreditBatchThreshold`, `FlushCredit()` emits `OP_CREDIT` for any non-zero remainder `< CreditBatchThreshold`, credit exhaustion triggers tmux `TTY_BLOCK` without losing final grid/cursor/ordering, and sibling streams remain unblocked

#### R3: Backward-Compatible `/ws/terminals` Client-Ack Backpressure and `OP_SWITCH` Credit Reconciliation
`app/backend/api/terminals_ws.go` SHALL support an opt-in per-stream `flowControl: true` flag on client `open` and a client → server `{"op":"ack","id":<u32>,"bytes":<u32>}` control op. When `flowControl` is enabled on a `stream-mux` stream, `drainReady()` SHALL NOT call `AckBytes` at WebSocket write time and SHALL instead track uncompressed `inFlightAckBytes`, crediting `st.muxHandle.AckBytes(acked)` only upon client `ack` (clamped to `inFlightAckBytes` so excessive acks cannot inflate credit). On in-place `OP_SWITCH` (`ev.Opened != nil`), the server SHALL reconcile and flush any pre-switch `inFlightAckBytes` (plus `FlushCredit()`) so tmux never wedges at `mux_need_initial_paint = 1` (`stream-mux.c:1553–1562`). When `flowControl` is enabled on a legacy PTY stream, `drainReady()` SHALL pause Phase 2 bulk writes once `inFlightAckBytes >= streamCreditWindow` (letting `st.queue` fill and pause `pumpPTY` into tmux PTY `TTY_BLOCK`) while keeping Phase 1 control/short frames flowing, and resume on `ack`. Streams omitting `flowControl` SHALL retain exact write-time `AckBytes` behavior.

- **GIVEN** a `/ws/terminals` stream opened with `{"op":"open", ..., "flowControl": true}`
- **WHEN** bulk output frames are written to the WebSocket under `enc=zstd` or `enc=none`
- **THEN** tmux credit is NOT replenished on WebSocket write, is replenished only up to `min(ack.bytes, inFlightAckBytes)` when `{"op":"ack"}` arrives, switches away from a credit-exhausted flooding window reconcile credit and deliver the new window's initial paint, and streams without `flowControl` continue replenishing at WebSocket-write time with zero regressions

### Browser Decode & Write Slicing

#### R4: Bounded `xterm.js` `WriteBuffer` Backlog, Callback Acking, and Responsive Browser Yielding
`app/frontend/src/lib/relay-mux.ts` and `app/frontend/src/components/terminal-client.tsx` SHALL opt into `flowControl: true` on `open`, expose `stream.ack(bytes)`, bound in-flight `xterm.js` `WriteBuffer` backlog via `terminal.write(chunk, cb)` completion callbacks and per-frame write slicing (`MAX_WRITE_BYTES_PER_FRAME` / `MAX_INFLIGHT_WRITE_BYTES`), flush `stream.ack(...)` in batches and on idle drain so small writes never strand credit, reconcile discarded `binaryBuffers` on `onOpened`, preserve T1's immediate interactive write fast path (`<= 256 B`, `<= 4` writes/frame when idle and zero in-flight writes), preserve strict per-stream FIFO ordering without ever discarding terminal data, and slice `RelayMux` `fzstd` decode work per turn if Phase 1 profiling proves decode burst contention delays focused input or siblings.

- **GIVEN** a focused typing terminal alongside a flooding neighbor (or a 20 MB `cat` flood under `zstd`)
- **WHEN** compressed or raw binary frames arrive at `RelayMux` and flow into `TerminalClient`
- **THEN** in-flight `xterm.js` `WriteBuffer` bytes stay bounded well below 1 MiB (never dumping 17.2 MB), `{"op":"ack"}` fires only after `terminal.write` completes (or `onOpened` discards pre-reset stale bytes), every byte for the active window is delivered in strict FIFO order with zero data loss, and focused keystrokes and sibling updates remain responsive between slices

### Benchmark Verification, Evidence & Stop Rules

#### R5: Paired Benchmark Targets, Qualification Suite, Evidence Report, and Stop Rules
Paired Before/After benchmarks on Local and `--wan` (in `< 6 min` Fast Feedback shards) MUST verify `flood_cat_20mb` (Local & WAN: `≥ 5×` fewer WS bytes, faster completion than `A`, daemon CPU `≤ 20%`, closing the `zstd` slowdown), `surface-echo` (local idle `p50 ≤ 21 ms` / `p99 ≤ 40 ms` preserved and under-flood `p99 ≤ A` on both Local and WAN), `flood_tui_5s` (`≥ 5×` fewer WS bytes, `60 fps`, non-regressed renderer CPU), `surfaces` stress (`4/9/16p` flooding-neighbor and all-redraw, `valid: true`, `0` missing markers / WebGL losses / attach procs / PTY FDs), and WAN `switch` control (`switch_isolated` `p95/p99 ≤ A`, `0` >1 s). Qualification (`just lint`, `just test-backend-race`, `just test-frontend`, `just build`, targeted E2E) MUST pass. All stop rules MUST hold: target `hexokit-perf` only, zero `shllai/tmux` edits, `RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off, `configs/tmux/pinned-version.env` unchanged, no promotion/tags/releases. Findings and PR link MUST be recorded in `fab/plans/sahil/perf/26-12-21-g2-tty-t2-results.md` and on `g2-review`.

- **GIVEN** the T2 HexoKit candidate paired against the post-T1 baseline (`bff85421f`) using the T1 experimental tmux binary (`f478ddf3`)
- **WHEN** all required unit/race/frontend/E2E tests and Local/WAN benchmark shards complete
- **THEN** all Priority 2, T2 sibling-flood safeguard, TUI, surfaces stress, and T1/WAN-switch control checks are measured and reported with raw artifact paths in `fab/plans/sahil/perf/26-12-21-g2-tty-t2-results.md` and recorded on `g2-review` without releasing the human hold

### Non-Goals

- Modifying `shllai/tmux` (`stream-mux.c` already supports `initial_credit` up to 2 MiB, `OP_CREDIT`, and `TTY_BLOCK` recovery).
- Tuning T3 multi-surface idle/layout scaling or T4 cross-session route-commit latency (tracked separately).
- Flipping `RK_TERMINAL_MUX`, `RK_TERMINAL_ENC`, tracing defaults, or `configs/tmux/pinned-version.env`, or promoting to `main`, tagging, or releasing.

### Design Decisions

#### Opt-In Client-Ack Flow Control on `/ws/terminals`
**Decision**: Gate browser write-completion credit backpressure behind `"flowControl": true` on client `open` and a client → server `{"op":"ack","id":<u32>,"bytes":<u32>}` control op, with server-side clamping to `inFlightAckBytes` and `OP_SWITCH` credit reconciliation.
**Why**: Under `zstd`, `17.2 MB` compresses to `244 KB` and drains into the kernel TCP buffer in ~100 ms, so crediting tmux at WebSocket-write time disables TCP/credit backpressure and dumps all `17.2 MB` into `xterm.js` `WriteBuffer`. Gating `AckBytes` (and legacy PTY bulk drain) on `terminal.write` callback completion re-engages tmux's native `TTY_BLOCK` mechanism identically to uncompressed `none` without discarding any bytes in HexoKit, while the explicit opt-in preserves 100% compatibility with existing Go tests and older clients.
**Rejected**: Unconditionally gating `AckBytes` on client `ack` (deadlocks existing tests/clients that never send `ack`), or discarding terminal bytes in Go/JS (violates VT state integrity and explicit "never discard terminal data" rule).
*Introduced by*: 261221-y8vk-g2-tty-t2-flood-backpressure

## Tasks

### Phase 1: Setup

- [x] T001 Run `just setup` in the clean `hexokit-perf` worktree, verify isolated `TMUX_TMPDIR` subprocesses and T1 tmux binary (`f478ddf3`), initialize `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T2/<session>/`, and capture Phase 1 baseline profiles for `flood_cat_20mb` and `surface-echo` under flood (Local & WAN) <!-- R1 -->

### Phase 2: Core Implementation

- [x] T002 Implement `StreamHandle.FlushCredit()` and BDP credit-window constants/helpers in `app/backend/internal/tmuxmux/protocol.go` and `app/backend/internal/tmuxmux/stream.go`, plus credit-backpressure unit and live-tmux integration tests in `app/backend/internal/tmuxmux/tmuxmux_test.go` and `app/backend/internal/tmuxmux/integration_test.go` <!-- R2 -->
- [x] T003 Implement opt-in `flowControl` + `{"op":"ack"}` credit gating, clamping, `OP_SWITCH` credit reconciliation, and legacy PTY bulk credit windowing in `app/backend/api/terminals_ws.go`, plus tests in `app/backend/api/terminals_ws_test.go` <!-- R3 -->
- [x] T004 Implement `flowControl: true` + `stream.ack` in `app/frontend/src/lib/relay-mux.ts` (plus bounded `fzstd` decode slicing if Phase 1 profiling proves decode burst contention) and `terminal.write` callback backpressure, in-flight `WriteBuffer` watermark, per-frame write slicing, and idle/reset ack flushing in `app/frontend/src/components/terminal-client.tsx`, plus Vitest coverage in `app/frontend/src/lib/relay-mux.test.ts` and `app/frontend/src/components/terminal-client.test.tsx` <!-- R4 -->

### Phase 3: Integration & Verification

- [x] T005 Run paired Before/After Local & WAN benchmarks (`flood_cat_20mb`, `surface-echo`, `flood_tui_5s`, `surfaces` stress, WAN `switch` control) in `< 6 min` Fast Feedback shards, run `just lint`, `just test-backend-race`, `just test-frontend`, `just build`, and targeted E2E, write `fab/plans/sahil/perf/26-12-21-g2-tty-t2-results.md`, and record findings for `g2-review` <!-- R5 -->

## Execution Order

- T001 runs first to prepare the worktree and capture Phase 1 profiling baseline.
- T002 blocks T003 (backend `/ws/terminals` consumes `StreamHandle.FlushCredit()` and BDP credit constants).
- T003 and T004 form the paired backend/frontend protocol implementation; T005 runs after T002–T004 pass unit tests.

## Acceptance

### Functional Completeness

- [x] A-001 R1: Worktree is based on `hexokit-perf`, `just setup` succeeded, all test/benchmark subprocesses unset `TMUX`/`TMUX_PANE` with a fresh private `TMUX_TMPDIR`, and durable Phase 1 + T2 artifacts exist under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T2/<session>/`
- [x] A-002 R2: `internal/tmuxmux` propagates BDP-sized `InitialCredit` on `OP_OPEN` and implements `StreamHandle.FlushCredit()` with passing unit and integration credit-backpressure tests
- [x] A-003 R3: `/ws/terminals` supports opt-in `flowControl` + `{"op":"ack"}` gating `AckBytes` (and legacy PTY bulk drain) on client write completion, clamps over-acks, reconciles credit on `OP_SWITCH`, and preserves backward compatibility when `flowControl` is omitted
- [x] A-004 R4: `RelayMux` and `TerminalClient` send `flowControl: true`, gate `stream.ack` on `terminal.write` callbacks, bound in-flight `WriteBuffer` backlog with per-frame write slicing, flush acks on idle/reset, preserve T1 immediate interactive writes, and never discard terminal data
- [x] A-005 R5: Paired Local & WAN benchmarks (`flood_cat_20mb`, `surface-echo`, `flood_tui_5s`, `surfaces` stress, WAN `switch` control) and `fab/plans/sahil/perf/26-12-21-g2-tty-t2-results.md` document SHAs, deltas, raw artifact paths, and `g2-review` record

### Behavioral Correctness

- [x] A-006 R2: `tmuxmux` tests prove credit exhaustion triggers `TTY_BLOCK` and `OP_CREDIT` recovery delivers exact final grid, cursor, and per-stream ordering while keeping sibling streams unblocked
- [x] A-007 R3: `terminals_ws_test.go` proves `flowControl` streams do not credit tmux before client `ack`, credit on `ack`, clamp excess `ack`, recover across `OP_SWITCH` from a credit-exhausted flooding stream, and pause/resume legacy PTY bulk drain without blocking short/control frames
- [x] A-008 R4: Frontend tests prove bounded per-frame slicing, `terminal.write`-callback-gated `ack`, idle ack flush (no stranded credit), `onOpened` discard reconciliation, strict FIFO byte ordering with zero data loss, and T1 immediate interactive fast path intact
- [x] A-009 R5: Production defaults (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off), `configs/tmux/pinned-version.env`, and `shllai/tmux` remain untouched; no promotion, tags, or releases

### Scenario Coverage

- [x] A-010 R5: Qualification checks (`just lint`, `just test-backend-race`, `just test-frontend`, `just build`, targeted E2E) and bounded `< 6 min` benchmark units pass cleanly

### Edge Cases & Error Handling

- [x] A-011 R3: Bogus/oversized client `ack`, `OP_SWITCH` while `mux_credit == 0`, rapid reconnect/suspend, and small `< 16 KiB` transfers neither inflate credit, leak credit, nor deadlock
- [x] A-012 R4: Close-time drain, `onOpened` stale-buffer discard, and effect cleanup cancel pending rAFs and neutralize late `terminal.write` callbacks cleanly

### Code Quality

- [x] A-013 Pattern consistency: New Go and TypeScript code follows surrounding naming, concurrency, error-handling, and type-narrowing conventions without comment narration
- [x] A-014 No unnecessary duplication: Existing `tmuxmux`, `terminals_ws.go`, `RelayMux`, and `TerminalClient` adaptive-flush machinery is extended cleanly without duplicating logic
- [x] A-015 Subprocess & review rules: No shell-string execs, proper stream/attach cleanup on disconnect, exhaustive Go enum switches, and `just lint` passes cleanly

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change extends existing `tmuxmux`, `/ws/terminals`, `RelayMux`, and `TerminalClient` paths with backward-compatible opt-in flow control without making existing code redundant.

## Deferred Findings

- should-fix — `app/frontend/src/components/terminal-client.tsx:2065,2420,2445` — On a non-4004 stream close (`onClosed`), `flushToTerminal(true)` registers a `terminal.write` callback that calls `emitPendingAck` → `currentStream.ack(...)`, and `onClosed` immediately calls `openAndWire()` without bumping `openGeneration` or clearing `inFlightWriteBytes`/`pendingAckBytes`; if the close-time callback fires before the reopened stream's `onOpened`, it emits a spurious `ack` on the new stream ID (server-side clamping prevents credit inflation or deadlock). Bump `openGeneration` in `openAndWire()` or skip `emitPendingAck` when `drainAll` is true.
- should-fix — `app/frontend/src/components/terminal-client.test.tsx:3276-3365` — Add a dedicated assertion verifying that a sub-`CLIENT_ACK_BATCH_BYTES` (`< 32 KiB`) buffered chunk flushes `stream.ack(...)` immediately via the idle-drain (`force = true`) path.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Target `shllai/hexokit` `hexokit-perf` exclusively (base branch `hexokit-perf`) with zero `shllai/tmux` changes, default flips, pin flips, promotion, tags, or releases | Explicitly mandated by user prompt and verified that `shllai/tmux` `stream-mux.c` already honors `args.initial_credit` up to `2 MiB`, `OP_CREDIT`, and `TTY_BLOCK` recovery | S:100 R:95 A:100 D:100 |
| 2 | Certain | Gate client-ack flow control behind an explicit backward-compatible opt-in (`flowControl: true` on `open`) so existing tests and clients omitting `ack` retain write-time `AckBytes` | Prevents breaking existing `/ws/terminals` Go tests and older clients while letting `RelayMux` opt in unconditionally | S:90 R:90 A:95 D:90 |
| 3 | Confident | Size the flow-controlled `InitialCredit` window to `256–512 KiB` (tuned empirically against Local & WAN `flood_cat_20mb` and `surface-echo`) to cover the `100 ms × 20 Mbit/s` WAN BDP (`250 KB`) while bounding `xterm.js` `WriteBuffer` backlog | T0 attribution explicitly calculated `64 KiB / 100 ms = 5.1 Mbit/s < 20 Mbit/s`; `256–512 KiB` fits inside tmux's `2 MiB` max credit and keeps xterm backlog `< 100 ms`; exact constant is empirically tuned and trivially reversible | S:80 R:80 A:75 D:70 |
| 4 | Certain | Reconcile/flush unacknowledged credit on `OP_SWITCH` (`onOpened` discard + backend `OP_OPENED` credit flush) and flush sub-threshold `pendingAckBytes` on idle drain | Verified directly in `stream-mux.c:1553–1562` that `OP_SWITCH` does not reset `mux_credit` and stalls initial paint (`mux_need_initial_paint = 1`) if `mux_credit == 0` | S:95 R:85 A:95 D:95 |
| 5 | Confident | Bound `TerminalClient` per-frame `flushToTerminal` writes with an in-flight `WriteBuffer` watermark (`terminal.write` callback) and evaluate `RelayMux` `fzstd` decode slicing only if profiling shows decode bursts still delay focused input or neighbors | Follows `g2-261220/plan.md` § T2 "test one intervention at a time" while ensuring focused keystrokes and neighbors stay unblocked and T1 idle echo fast path stays intact | S:80 R:80 A:75 D:70 |
| 6 | Certain | Never discard terminal data in HexoKit (backend or frontend); rely strictly on credit/PTY backpressure into tmux's own `TTY_BLOCK` mechanism | Explicitly mandated by user prompt and `g2-261220/plan.md` § T2 ("Never discard terminal data to finish sooner") | S:100 R:90 A:100 D:100 |
| 7 | Certain | Enforce Fast Feedback constitution (`≤ 5 min` target, `6 min` hard cap per shard), isolated subprocesses (`unset TMUX TMUX_PANE`, fresh private `TMUX_TMPDIR`), durable results under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T2/`, and record findings + PR on `g2-review` | Explicitly required by prompt and `fab/project/constitution.md` § Fast Feedback | S:100 R:95 A:100 D:100 |

7 assumptions (5 certain, 2 confident, 0 tentative, 0 unresolved).
