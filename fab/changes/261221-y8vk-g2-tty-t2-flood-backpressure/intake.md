# Intake: G2 Live TTY Surfaces T2 — Flood Backpressure and Browser Work Slicing

**Change**: 261221-y8vk-g2-tty-t2-flood-backpressure
**Created**: 2026-12-21

## Origin

One-shot invocation via `/fab-new`, executing **T2** from `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` on top of the post-T1 `hexokit-perf` tip (`bff85421f9ef45a74a749c4251bff3b3e8c871bf`, PR #1508), targeting `shllai/hexokit` `hexokit-perf` only:

> Execute T2 from /home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md targeting hexokit-perf only.
> Follow the Fast Feedback constitution: independent workload shards (5 min target, hard 6 min max), short targeted verification, durable results, no blind retries.
> Work in a fresh HexoKit worktree based on hexokit-perf and run just setup. In all test/benchmark subprocesses unset TMUX and TMUX_PANE and export a fresh private TMUX_TMPDIR.
> Scope: Fix root cause of zstd dumping 17.2 MB into xterm.js WriteBuffer during heavy flood (WAN cat 20MB and surface-echo under flood). Bound in-flight WriteBuffer backlog via terminal.write callback backpressure / AckBytes gating on xterm write completion (ensuring credit window handles BDP without WAN stalls), and yield/slice browser decode/write work so focused keystrokes and neighbors stay responsive. Never discard terminal data.
> Verify with terminals_ws_test.go, tmuxmux credit backpressure tests, flood_cat_20mb (Local & WAN), surface-echo under flood, flood_tui_5s, and surfaces stress. Record findings and PR on g2-review. Stop rules apply: no speculative changes, default/pin flips, promotion, tags, or releases.
>
> After /skill:fab-new creates the change, run `fab status set-base-branch <new-change> hexokit-perf`.

## Why

1. **The problem (T0 & T1 Priority 2 & sibling-flood misses)**:
   - In the 32-run T0 attribution report (`fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md`) and T1 results (`fab/plans/sahil/perf/26-12-21-g2-tty-t1-results.md`), enabling `zstd` compression on `/ws/terminals` slashes wire bytes by `37.5×–61.2×` on `flood_cat_20mb` (`242–244 KB` vs `9.1–16.9 MB`) and `12×` on `flood_tui_5s` (`52 KB` vs `629 KB`), **yet slows down WAN `flood_cat_20mb` by `+3.4 to +5.9 s` and spikes typing latency under sibling flood**:
     - **WAN `flood_cat_20mb` (T0 4-round median)**: `C` (`mux/none`) = `5,449 ms` (`9,165 KB`), `D` (`mux/zstd`) = **`8,883 ms`** (`244 KB`, `R1` `10,765 ms > A 9,942 ms`; T1 `D` = `7,860 ms`), `A` (`legacy/none`) = `9,680 ms`, `B` (`legacy/zstd`) = **`15,604 ms`**.
     - **Sibling flood echo (`surface_echo_under_flood_ms`)**: T0 Local `D` `p99 = 568.5 ms` vs `A 322.7 ms` (T1 improved Local `D` to `185.8 ms`, but **WAN `D` remained `p99 = 607.4 ms` / clean `681.1 ms` vs `A 338.5 ms`** — failing the T2 safeguard `sibling echo p99 ≤ A` on WAN).
     - **Stress & TUI controls**: T0 `surfaces_stress` flooding-neighbor and all-redraw workloads hit `rAF p99 = 358–398 ms` on `D` (`16p` flooding neighbor `neighbor p99 = 260.4 ms` vs `A 103.4 ms` on local); `flood_tui_5s` renderer CPU was slightly higher on `D` than `A` in 6/8 rounds.

2. **Proven root cause (T0 `xterm-16p-wan-D` vs `wan-C` diagnostics)**:
   - On `wan-D`, `producer_ms = 3,476 ms`, `last_ws_rel_ms = 4,099 ms`, Go `zstd encode = 104.6 ms`, JS `fzstd decode = 175.3 ms` (`2,080` frames, `234 KB` wire → **`17.23 MB` decoded**), and **`xterm_cb_rel_ms = 9,090 ms`** (`5.0 s` spent solely inside `xterm.js`'s `WriteBuffer`!).
   - Go `zstd` CPU (`0.10 s`), JS `fzstd` CPU (`0.18 s`), and WAN wire bandwidth (`0.10 s`) are **ruled out** as the bottleneck.
   - **Why `zstd` dumps `17.23 MB` while `none` only delivers `9.1–12.9 MB`**:
     - In `app/backend/api/terminals_ws.go` (`drainReady()`, lines ~1629 & ~1647), the Go server calls `st.muxHandle.AckBytes(f.creditBytes)` **immediately after `tc.writeFrame(f)` writes to the WebSocket TCP socket buffer** — not when `xterm.js` finishes consuming the bytes.
     - Under `enc=none`, uncompressed `17.2 MB` fills the TCP send buffer on a `20 Mbit/s` WAN link, blocking `conn.WriteMessage` → pausing `drainReady()` → pausing `AckBytes()` → exhausting `c->mux_credit` in tmux → engaging `TTY_BLOCK` so tmux naturally coalesces scrolled-off intermediate lines (delivering `9.1–12.9 MB`, finishing in `5.45 s`).
     - Under `enc=zstd`, `17.23 MB` compresses `70×` to `244 KB`, which drains into the TCP send buffer in `~100 ms`. `conn.WriteMessage` never blocks, `drainReady()` immediately credits all `17.23 MB` back to tmux, tmux never engages `TTY_BLOCK`, and `RelayMux.handleData()` synchronously decompresses and dumps all `17.23 MB` into `TerminalClient` → `xterm.js` `WriteBuffer`.
     - Furthermore, in `app/frontend/src/components/terminal-client.tsx` (`flushToTerminal()`, lines ~2005–2071), every buffered chunk in `binaryBuffers` is drained in a single `requestAnimationFrame` callback via `mergeBinaryBuffers(binaryBuffers)` into unbounded back-to-back `terminal.write(chunk)` calls with zero in-flight `WriteBuffer` watermark and zero per-frame slicing — starving focused keystrokes and sibling terminals while `xterm.js` chews through multi-megabyte backlogs.

3. **Why this HexoKit-only approach (no tmux changes required)**:
   - `shllai/tmux` `stream-mux.c` **already implements** exact per-stream uncompressed byte credit accounting (`args.initial_credit` on `OP_OPEN` up to `STREAM_MUX_MAX_CREDIT = 2 MiB`, `OP_CREDIT` replenishment in `stream_mux_handle_credit()`, and `TTY_BLOCK` + `tty_invalidate`/`CLIENT_ALLREDRAWFLAGS` on credit recovery — verified in `stream-mux.c:44, 699, 1312, 1646–1694`).
   - Moving credit replenishment from **server WebSocket-write time** to **browser `terminal.write` callback completion** (with an explicit backward-compatible client opt-in and a BDP-sized initial credit window) engages tmux's existing `TTY_BLOCK` backpressure identically under `zstd` and `none` without discarding a single byte in HexoKit and without needing any `shllai/tmux` change.
   - Pairing end-to-end credit backpressure with bounded per-frame decode/write slicing in `RelayMux`/`TerminalClient` ensures a flooding pane never monopolizes the browser main thread, keeping focused echo (`surface_echo_under_flood`) and sibling updates (`surfaces_stress`) responsive while preserving exact final grid, cursor, scrollback, and FIFO byte ordering.

## What Changes

### 1. Isolated Worktree, Fast-Feedback Protocol & Pinned Baseline

- Work in a fresh HexoKit worktree based on `hexokit-perf` (`bff85421f`) and run `just setup`.
- In every test and benchmark subprocess, unset `TMUX` and `TMUX_PANE` and export a fresh private `TMUX_TMPDIR` (`mktemp -d /tmp/hk-rig.XXXXXXXX`). Never touch live `xk serve` or user tmux servers.
- Follow Constitution § Fast Feedback: run independent workload shards targeting `≤ 5 min` (`6 min` hard wall-clock max), start with bounded targeted checks (`RK_CHECK_SECONDS=60` / `120`), diagnose before retrying (no blind retries), and store all durable JSON, logs, traces, commands, and metadata outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T2/<session>/`.
- Benchmark against the latest reviewed experimental tmux binary from T1 (`/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/261221-t1/tmux-t1-rel/tmux`, SHA `f478ddf3a677a161a9533a099f44a71fc52cd3a2`, digest `73cad4eae8f068e79fca049cb75c819279f713733992395475d41ff26c9c2cf7`, carrying `stream-mux-paced` + T1 interactive flush fix) with explicit `--tmux-bin` / `--tmux-rev`, recording the exact HexoKit & tmux SHA pair before and after. Do **not** modify `configs/tmux/pinned-version.env`.

### 2. Phase 1 Diagnostic Baseline & Profiling (Measure Before Tuning)

Before finalizing constants (`initialCredit`, `ackBatchThreshold`, browser per-frame write/decode slice budgets), capture a short targeted baseline on `bff85421f` separating `flood_cat_20mb` (Local & WAN) and `surface-echo` under flood (Local & WAN), measuring:
- Generated bytes, tmux `OP_DATA_OUT` updates, uncompressed credit in-flight, queued bytes in `tmuxmux` / `st.queue`, wire bytes, decoded bytes, `fzstd` decode duration, `xterm.js` `WriteBuffer` backlog / callback drain time, and main-thread long tasks.
- Verify whether `WAN` `surface_echo_under_flood` p99 gap (`607–681 ms` on `D` vs `338 ms` on `A` in T1) reproduces cleanly and which stage (credit flood into `WriteBuffer`, synchronous `fzstd` burst, or unbounded `flushToTerminal` rAF drain) dominates.
- Keep any diagnostic instrumentation strictly opt-in and completely disabled during scored benchmark runs.

### 3. End-to-End Credit Backpressure (`terminals_ws.go`, `internal/tmuxmux`, `relay-mux.ts`, `terminal-client.tsx`)

Test and apply one measured intervention at a time, starting with end-to-end `terminal.write` callback backpressure:

#### 3a. Backward-Compatible `/ws/terminals` Flow-Control Protocol

- **Client opt-in**: Add an explicit opt-in flag on client `open` (e.g., `"flowControl": true` in `openOp` / `controlIn`, or `?fc=1` negotiated on upgrade alongside `hello`). Existing clients and Go tests that omit `flowControl` retain today's exact write-time `AckBytes` behavior with zero deadlock risk.
- **Client → Server `ack` control op**:
  ```json
  {"op":"ack","id":7,"bytes":32768}
  ```
  - `controlIn` in `app/backend/api/terminals_ws.go` adds `FlowControl bool` (`json:"flowControl,omitempty"`) and `Bytes uint32` (`json:"bytes,omitempty"`).
  - `RelayStream` in `app/frontend/src/lib/relay-mux.ts` exposes `ack(bytes: number): void` (or batches per-stream `unackedBytes` inside `RelayMux` and emits `{"op":"ack","id":id,"bytes":n}` once a batch threshold is reached or on idle drain).
- **Server-side credit gating (`app/backend/api/terminals_ws.go`)**:
  - Track per-stream `flowControl bool` and `inFlightAckBytes uint32` (guarded safely between `runWriter` and the read loop via atomic or stream mutex) representing uncompressed bytes written to the WebSocket and not yet acknowledged by the browser's `terminal.write` callback.
  - **On `stream-mux` streams (`st.muxHandle != nil`) with `flowControl == true`**:
    - `drainReady()` records `inFlightAckBytes += f.creditBytes` after `tc.writeFrame(f)` succeeds and does **not** call `st.muxHandle.AckBytes(f.creditBytes)` at WS write time.
    - When `{"op":"ack","id":id,"bytes":n}` arrives in `handleTerminalsWS`, clamp `acked = min(n, inFlightAckBytes)` (preventing malicious or buggy clients from inflating tmux credit beyond sent bytes), subtract `acked` from `inFlightAckBytes`, and call `st.muxHandle.AckBytes(acked)`.
  - **Critical `OP_SWITCH` credit-reconciliation invariant (`stream-mux.c:1553–1562`)**:
    - `shllai/tmux` `stream_mux_handle_switch()` does **not** reset `c->mux_credit` on `OP_SWITCH`; if the outgoing window exhausted `c->mux_credit == 0`, tmux sets `c->mux_need_initial_paint = 1` and waits for `OP_CREDIT` before sending the new window's initial redraw!
    - Simultaneously, `TerminalClient`'s `stream.onOpened` discards stale `binaryBuffers` from the outgoing window.
    - Therefore: (1) on the frontend, `TerminalClient.onOpened` MUST immediately acknowledge any discarded `binaryBuffers` / reset stale per-open counters cleanly without double-acking; AND (2) on the backend, when `pumpMux` observes `ev.Opened != nil` (post-switch `OP_OPENED`) or when `switchStream` completes an in-place switch, any remaining pre-switch `inFlightAckBytes` (or `unackedBytes` held below `CreditBatchThreshold` in `tmuxmux.StreamHandle`) MUST be flushed via `AckBytes` / `FlushCredit()` so `c->mux_credit` is guaranteed `> 0` and the new window's initial paint can **never** deadlock at `mux_need_initial_paint = 1`!
  - **Legacy PTY streams (`st.ptmx != nil`) with `flowControl == true`** (covering Cell `B`: `legacy/zstd`):
    - Apply the same per-stream `inFlightAckBytes` budget (`streamCreditWindow`) to Phase 2 bulk writes in `drainReady()`: when a legacy stream with `flowControl == true` has `inFlightAckBytes >= streamCreditWindow`, `drainReady()` leaves its bulk frames in `st.queue` (allowing `st.queue` to fill and pause `pumpPTY`'s `st.ptmx.Read`, exerting native PTY `TTY_BLOCK` backpressure into tmux), while Phase 1 control/short frames (`opened`, `closed`, interactive `<= 256 B` echoes) remain unblocked. When `{"op":"ack"}` brings `inFlightAckBytes < streamCreditWindow`, `tc.signalWake()` resumes `drainReady()`.
    - This ensures Cell `B` (`legacy/zstd`, currently `15.6 s` on WAN) and Cell `D` (`mux/zstd`) both eliminate the 17.2 MB `WriteBuffer` dump without discarding data.

#### 3b. BDP-Aware Credit Window & `tmuxmux` Tuning (`app/backend/internal/tmuxmux/`)

- **WAN BDP math**: At `100 ms` RTT and `20 Mbit/s` (`2.5 MB/s`), `DefaultInitialCredit = 64 KiB` caps uncompressed end-to-end throughput at `64 KiB / 100 ms = 640 KiB/s` (`5.1 Mbit/s`), which would stall WAN floods once `AckBytes` waits for browser `xterm.js` completion + 100 ms RTT.
- Configure `OpenReq.InitialCredit` for `flowControl`-enabled streams (or raise `DefaultInitialCredit` / pass an explicit `InitialCredit` constant in `terminals_ws.go` + `tmuxmux`) to a BDP-sufficient bounded window — target **`256 KiB`–`512 KiB`** (e.g., `256 KiB` = `2.56 MB/s` at 100 ms RTT, `384 KiB` or `512 KiB` for headroom over ack batching + rAF jitter; strictly bounded well below `STREAM_MUX_MAX_CREDIT = 2 MiB` so `xterm.js` `WriteBuffer` backlog stays `< 100 ms` instead of `17.2 MB` / `5–9 s`).
- Add `FlushCredit()` (or ensure `AckBytes` / `CreditBatchThreshold` supports flushing sub-threshold remainder on switch / idle) on `tmuxmux.StreamHandle` so credit can never be stranded below `CreditBatchThreshold` (`16 KiB`) when a stream switches or drains to idle.
- Keep `tmuxmux.DefaultInitialCredit` / `CreditBatchThreshold` behavior well-tested in `app/backend/internal/tmuxmux/tmuxmux_test.go` and `integration_test.go`.

### 4. Browser Decode & Write Slicing / Yielding (`relay-mux.ts`, `terminal-client.tsx`)

Prevent a flooding stream's `256–512 KiB` in-flight window from blocking focused keystrokes or sibling surfaces on the browser main thread:

1. **In-flight `WriteBuffer` tracking & per-frame write slicing (`app/frontend/src/components/terminal-client.tsx`)**:
   - Track `inFlightWriteBytes` (bytes submitted to `terminal.write(chunk, cb)` whose completion callback has not yet fired) and `pendingAckBytes` (completed bytes waiting to send `stream.ack(...)`).
   - Bound each `flushToTerminal()` `requestAnimationFrame` turn to a capped slice budget (e.g., `MAX_WRITE_BYTES_PER_FRAME` such as `32–64 KiB`, keeping `MAX_MERGED_WRITE_BYTES = 16384` per `terminal.write` call) and pause submitting new bulk chunks while `inFlightWriteBytes >= MAX_INFLIGHT_WRITE_BYTES` (e.g., `64–128 KiB`).
   - When `terminal.write(chunk, cb)` completes:
     - Decrement `inFlightWriteBytes` by `chunk.length`.
     - Accumulate `chunk.length` into `pendingAckBytes`; flush `stream.ack(pendingAckBytes)` immediately once `pendingAckBytes >= CLIENT_ACK_BATCH_BYTES` (e.g., `16–32 KiB`) OR when the stream becomes idle (`binaryBuffers.length === 0 && inFlightWriteBytes === 0 && pendingAckBytes > 0`) so small outputs never leave credit unacknowledged.
     - If `binaryBuffers.length > 0` and no `flushRafId` is pending, call `scheduleFlush()` to continue draining on the next frame (never stalling!).
   - **Preserve T1 idle echo fast path**: When `!isBuffering()` and `inFlightWriteBytes === 0`, small interactive chunks (`<= IMMEDIATE_WRITE_MAX_BYTES = 256`, `<= IMMEDIATE_WRITES_PER_FRAME = 4`) and first-paint chunks (`<= FIRST_PAINT_IMMEDIATE_MAX_BYTES = 16384`) continue writing synchronously with completion-callback ack accounting so T1 local idle echo (`p50 ≤ 21 ms`, `p99 ≤ 40 ms`) stays completely unregressed.
   - **Preserve strict FIFO ordering & close-time drain**: Never drop or reorder bytes; `onClosed` drains `binaryBuffers`; `onOpened` resets `binaryBuffers` and reconciles/acks discarded bytes; effect cleanup cancels rAFs and neutralizes stale callbacks (`if (cancelled) return`).
2. **Fair / bounded decode scheduling in `RelayMux` (`app/frontend/src/lib/relay-mux.ts`)**:
   - If Phase 1 profiling shows synchronous `fzstd` decompression bursts on a flooding stream delay a focused stream's frames or `rAF` in the same event-loop turn:
     - Keep `ENC_FLAG_RAW` frames (including all `<= 64 B` interactive echoes, which bypass zstd server-side!) on the zero-delay immediate dispatch path.
     - Queue compressed `ENC_FLAG_ZSTD` frames per stream and drain them round-robin across ready streams with a bounded per-turn decode budget (yielding via `setTimeout(0)` / `MessageChannel` / next macrotask when the budget is exceeded), preserving strict per-stream FIFO ordering (a stream with queued compressed frames queues subsequent frames behind them so raw never overtakes compressed on the same stream!).
   - Only add queued `RelayMux` decode slicing if profiling confirms `fzstd` burst contention (measure independently of `TerminalClient` slicing per T2 "test one intervention at a time").

### 5. Correctness, Regression Tests & Benchmark Verification

- **Never discard terminal data**: Verify final grid contents, cursor position, scrollback (where supported), strict per-stream FIFO ordering, zero duplicate/dropped bytes, and exact credit accounting (no credit leaks, no deadlock on small writes, no deadlock on `OP_SWITCH` away from a credit-exhausted flooding window, no credit inflation from bogus `ack`).
- **Required unit & integration test coverage**:
  - `app/backend/api/terminals_ws_test.go`:
    - Client `flowControl` + `{"op":"ack"}` gating `AckBytes` on `stream-mux` streams (proves server does NOT credit tmux until client acks, credits on ack, clamps over-acks, and preserves backward compatibility when `flowControl` is omitted).
    - `OP_SWITCH` away from a credit-exhausted flooding stream reconciles credit and delivers the new window's initial paint without stalling.
    - Legacy PTY `flowControl` backpressure pauses bulk drain when `inFlightAckBytes >= window` while keeping short/control frames flowing, and resumes on `ack`.
    - Existing HOL scheduler test (`TestScheduler_EchoNotHeadOfLineBlocked`) and all live-tmux `/ws/terminals` tests pass under `-race`.
  - `app/backend/internal/tmuxmux/tmuxmux_test.go` & `integration_test.go`:
    - Credit backpressure tests covering `InitialCredit` propagation, `AckBytes` batching, `FlushCredit` (sub-threshold flush), credit exhaustion → `TTY_BLOCK` → `OP_CREDIT` recovery with intact final grid/cursor/ordering, and fair service of a quiet sibling stream alongside a flooding stream.
  - `app/frontend/src/lib/relay-mux.test.ts` & `app/frontend/src/components/terminal-client.test.tsx`:
    - `stream.ack` wire serialization, opt-in `flowControl` on `open`, `terminal.write` callback gating of `ack`, per-frame write slicing + in-flight watermark continuation, idle ack flush (no stranded credit), `onOpened` discard-and-reconcile, T1 immediate-write fast path preserved, and (if enabled) round-robin zstd decode slicing with per-stream FIFO order.
- **Required paired Before/After benchmarks (Local & `--wan`, bounded `< 6 min` shards)**:
  - `flood_cat_20mb` (Local & WAN): target `≥ 5×` fewer WS bytes, faster completion than `A` (`wall < A`), daemon CPU `≤ 20%`, and close the `+3.4–5.9 s` `zstd` slowdown (`D` vs `C`, `B` vs `A`).
  - `surface-echo` (idle & under flood, Local & WAN): require local idle `p50 ≤ 21 ms` & `p99 ≤ 40 ms` preserved (T1 control) AND sibling flood echo `p99 ≤ A` on both Local and WAN (T2 safeguard).
  - `flood_tui_5s` (Local & WAN): `≥ 5×` fewer WS bytes, `60 fps`, lower/non-regressed renderer CPU.
  - `surfaces` stress (`surfaces-4`, `surfaces-9`, `surfaces-16` flooding-neighbor and all-redraw stress, Local & WAN): `valid: true`, `0` missing markers, `0` WebGL context losses, `0` attach procs / PTY FDs, improved/non-regressed echo & neighbor p99.
  - Required control check: WAN `switch` (`switch_isolated` `p95/p99 ≤ A`, `0` trials `> 1 s`).
- **Qualification & Recording**:
  - Run `just lint`, `just test-backend-race`, `just test-frontend`, `just build`, and targeted E2E (`just test-e2e echo-latency.spec.ts window-switch-transition.spec.ts switch-selection-reversal.spec.ts`).
  - Write T2 findings report under `fab/plans/sahil/perf/26-12-21-g2-tty-t2-results.md`, open PR targeting `hexokit-perf`, and record findings and PR link on `g2-review`.
  - **Hard stop rules**: no speculative changes, no default flips (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off preserved), no pin flips (`configs/tmux/pinned-version.env` untouched), no promotion to `main`, no tags, and no releases.

## Affected Memory

- `hexokit/api-and-sockets`: (modify) Document optional `flowControl` negotiation on `/ws/terminals` `open`, the client → server `{"op":"ack","id":<u32>,"bytes":<u32>}` control op, xterm-completion-gated `AckBytes` / legacy PTY credit windowing, and `OP_SWITCH` credit reconciliation.
- `hexokit/ui/terminal`: (modify) Document `RelayStream.ack`, bounded in-flight `WriteBuffer` watermark, per-frame write slicing in `TerminalClient`, idle/reset ack flushing, and any bounded per-turn `fzstd` decode scheduling in `RelayMux`.
- `hexokit/tmux-sessions`: (modify) Update `stream-mux` credit flow-control window / `OP_CREDIT` replenishment documentation if `InitialCredit` or `FlushCredit` behavior changes.
- `hexokit/architecture/backend-packages`: (modify) Update `internal/tmuxmux` `StreamHandle` API/constants summary if `DefaultInitialCredit` or `FlushCredit` is added/updated.

## Impact

- **Go backend**: `app/backend/api/terminals_ws.go`, `app/backend/api/terminals_ws_test.go`, `app/backend/internal/tmuxmux/protocol.go`, `app/backend/internal/tmuxmux/stream.go`, `app/backend/internal/tmuxmux/tmuxmux_test.go`, `app/backend/internal/tmuxmux/integration_test.go`
- **Frontend**: `app/frontend/src/lib/relay-mux.ts`, `app/frontend/src/lib/relay-mux.test.ts`, `app/frontend/src/components/terminal-client.tsx`, `app/frontend/src/components/terminal-client.test.tsx`
- **Docs & durable evidence**: `fab/plans/sahil/perf/26-12-21-g2-tty-t2-results.md`, durable raw benchmark/trace artifacts under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T2/`
- **No external repo changes**: `shllai/tmux` is untouched (`stream-mux.c` already supports `initial_credit` up to `2 MiB`, `OP_CREDIT`, and `TTY_BLOCK` recovery); `configs/tmux/pinned-version.env` is untouched.

## Open Questions

- Exact tuned values for `InitialCredit` (candidate `256 KiB`–`512 KiB`), `CLIENT_ACK_BATCH_BYTES` (`16 KiB`–`32 KiB`), and `MAX_WRITE_BYTES_PER_FRAME` (`32 KiB`–`64 KiB`) — to be selected empirically during apply from paired Local & WAN `flood_cat_20mb` / `surface-echo` / `flood_tui_5s` measurements so WAN BDP is saturated without stalls while `WriteBuffer` backlog stays bounded.
- Whether `RelayMux` per-turn `fzstd` decode slicing is needed on top of `TerminalClient` write slicing + credit backpressure — to be decided by Phase 1 profiling and one-intervention-at-a-time measurement.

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
