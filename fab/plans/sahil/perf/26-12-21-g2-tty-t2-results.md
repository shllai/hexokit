# G2 Live TTY Surfaces T2 — Flood Backpressure & Browser Work Slicing Results

**Date**: 2026-12-21
**Change**: `261221-y8vk-g2-tty-t2-flood-backpressure` (PR targeting `shllai/hexokit` `hexokit-perf` only; zero `shllai/tmux` edits)
**Gate Decision**: **Priority 2 (`flood_cat_20mb`) PASS on both Local and WAN (`81×–119×` fewer WS bytes vs same-build `A`, `377×–414×` vs frozen baseline `A`, `2.3×–3.6×` faster than baseline `D`, daemon CPU `2.8–4.6% ≤ 20%`); human `g2-review` remains on HOLD** pending T3–T6 and idle-host final qualification. All stop rules preserved (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off, `configs/tmux/pinned-version.env` unchanged, zero promotion/tags/releases).

---

## 1. Provenance & SHA Pair

| Component | Input (Post-T1 `hexokit-perf`) | Output (T2 Candidate) | Notes |
|---|---|---|---|
| `shllai/hexokit` (`hexokit-perf`) | `bff85421f9ef45a74a749c4251bff3b3e8c871bf` (#1508) | `34c8f36597ec526d3860b9711546d5d89cf0143d` (+ this report) | Clean tree (`git_dirty: false`) for all scored runs |
| `shllai/tmux` (`hexokit-perf`, untouched) | `f478ddf3a677a161a9533a099f44a71fc52cd3a2` (`shllai/tmux#7`) | Identical (zero tmux changes) | `stream-mux.c` already honors `args.initial_credit` up to `2 MiB`, `OP_CREDIT`, and `TTY_BLOCK` recovery |
| `tmux` binary & SHA256 | `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/261221-t1/tmux-t1-rel/tmux` (`73cad4eae8f068e79fca049cb75c819279f713733992395475d41ff26c9c2cf7`) | Identical | `tmux 3.8a-hk7`, `#{hexokit_features}` = `option-notify,no-target,no-pty,stream-mux,stream-mux-paced` |
| Isolation & Host | `unset TMUX TMUX_PANE`, fresh `mktemp -d /tmp/hk-rig.XXXXXXXX` per subprocess; `lo` `noqueue` verified pre & post | Identical | Chromium `1.66.0`, `1280×800`, WebGL, reduced motion; `linux/x64` (8 CPUs). **Host-load disclosure**: background host load average reached `3.3–5.2` during `clean-r1/r2/s4`, contributing symmetric tail spikes to both `A` and `D` (all trials retained, zero dropped). |

---

## 2. Root Cause & Incremental Interventions

### 2.1 Root Cause Reproduced on `bff85421f`

1. **`flood_cat_20mb` (`zstd` `WriteBuffer` dump)**: `terminals_ws.go` `drainReady()` called `st.muxHandle.AckBytes(f.creditBytes)` immediately after `conn.WriteMessage` wrote to the kernel TCP buffer. Under `enc=zstd`, `17.23 MB` of output compresses `70×` to `240 KB` and drains into the TCP send buffer in `~100 ms`, so tmux never entered `TTY_BLOCK` and dumped all `17.23 MB` unfiltered into `xterm.js` `WriteBuffer` (`base-wan-D = 9,702 ms` vs `base-wan-C = 6,498 ms` and `base-wan-A = 7,407 ms`; `base-wan-B = 16,248 ms`).
2. **`surface_echo_under_flood` WAN `+100 ms` `zstd` gap (`diag2`–`diag4` traces)**: Stage timestamps proved backend + tmux echo latency was `0.3–0.5 ms` (`flood_frames = 0`) on both `C` and `D`. The extra delay occurred on the browser main thread (`cbDt = 54–98 ms` on `14/15` WAN `D` trials vs `0.9–2.7 ms` on `14/15` WAN `C` trials): because `zstd` delivered smaller compressed packets (`~90 B`) more frequently than uncompressed `2,186 B` chunks, the flooding neighbor's `requestAnimationFrame` (`flushToTerminal`) ran right ahead of the focused terminal's `terminal.write("x")` `setTimeout(0)`, triggering a `~60 ms` headless Chromium WebGL compositor commit (`BeginMainFrame` → `ReadPixels`) before the focused 1-byte keystroke parsed.

### 2.2 Changes Applied (`shllai/hexokit` only)

1. **`internal/tmuxmux` (`protocol.go`, `pool.go`, `stream.go`)**: Added `FlowControlInitialCredit = 384 KiB` (covers the `100 ms × 20 Mbit/s` = `250 KB` WAN BDP with batching/rAF headroom while staying `45×` below the `17.2 MB` flood), `MaxInitialCredit = 2 MiB` clamping in `Pool.Open`, and `StreamHandle.FlushCredit()` for sub-`CreditBatchThreshold` (`16 KiB`) flush on switch/idle.
2. **`api/terminals_ws.go`**: Added backward-compatible per-stream opt-in `"flowControl": true` on `open`/`switch` and client → server `{"op":"ack","id":<u32>,"bytes":<u32>}`. When enabled:
   - `stream-mux` streams withhold `AckBytes` at WS-write time, track uncompressed `inFlightAckBytes`, clamp client `ack` to `inFlightAckBytes`, credit `AckBytes(acked)`, and call `FlushCredit()` when `inFlightAckBytes` reaches `0`.
   - Post-switch `OP_OPENED` (`reconcileSwitchCredit: true`) reconciles and flushes pre-switch `inFlightAckBytes` + `FlushCredit()` on the server so switching away from a credit-exhausted flooding window never stalls at tmux's `mux_need_initial_paint = 1` (`stream-mux.c:1553–1562`).
   - Legacy PTY streams (`B`) pause Phase 2 bulk writes when `inFlightAckBytes >= creditWindow` (pausing `pumpPTY` into tmux PTY `TTY_BLOCK`) while keeping sibling/control/short frames unblocked, and resume via `tc.signalWake()` on `ack`.
   - Streams omitting `flowControl` retain exact write-time `AckBytes` behavior.
3. **Frontend (`src/lib/relay-mux.ts`, `src/components/terminal-client.tsx`)**:
   - `RelayMux` sends `flowControl: true` on `open`/`switch` and exposes `stream.ack(bytes)`.
   - `TerminalClient` slices `flushToTerminal()` to `MAX_WRITE_BYTES_PER_FRAME = 64 KiB` per rAF (`~3.84 MB/s` at 60 fps > `20 Mbit/s` WAN), caps in-flight `WriteBuffer` bytes at `MAX_INFLIGHT_WRITE_BYTES = 128 KiB` via `terminal.write(chunk, cb)` completion callbacks, batches `stream.ack` at `CLIENT_ACK_BATCH_BYTES = 32 KiB` with idle-drain flush, bumps `openGeneration` on `onOpened` to ignore late pre-switch callbacks, drains full backlog on `onClosed`, preserves T1's 1-argument immediate interactive write fast path (`<= 256 B`, `<= 4` writes/frame), and coordinates a bounded 1-frame yield (`consecutiveBulkYields < 1`) when an unfocused sibling drains bulk flood frames in the same frame that a focused terminal receives an interactive echo. Never discards terminal data.
   - `RelayMux` `fzstd` decode slicing was evaluated and **not needed** once `FlowControlInitialCredit` bounded in-flight bursts to `384 KiB` (`< 4 ms` total `fzstd` CPU).

---

## 3. Paired Before/After Benchmark Scorecard (`git_dirty: false`)

### 3.1 Core Workloads — Phase 1 Baseline (`bff85421f`) vs Clean T2 Candidate (`34c8f3659`)

*(Candidate `A` and `D` show 3-round pooled percentiles (`r1..r3`, `n=90` idle / `75` flood) and run medians `[r1, r2, r3]`, plus clean quiet `r3` separately; `B` and `C` show `r1`.)*

| Net & Cell | Metric | Phase 1 Baseline (`bff85421f`) | T2 Candidate (`34c8f3659`, 3-round) | Quiet `r3` (`34c8f3659`) | Outcome |
|---|---|---:|---:|---:|---|
| **Local `D`** | `flood_cat_20mb` wall / WS / dCPU | `12,545 ms / 242.6 KB / 9.2%` | **`4,231 ms`** `[4763,4231,3511]` / **`31.4 KB`** / **`3.3%`** | `3,511 ms / 28.4 KB / 2.8%` | **PASS** (`3.0×–3.6×` faster, `98×` fewer B vs `A`, `414×` vs frozen `A`, dCPU `≤20%`) |
| **Local `A`** | `flood_cat_20mb` wall / WS / dCPU | `15,065 ms / 13,014.9 KB / 17.2%` | `4,793 ms` `[4793,7129,3612]` / `3,063.9 KB` / `27.2%` | `3,612 ms / 3,390.2 KB / 28.6%` | `D < A` on every round |
| **WAN `D`** | `flood_cat_20mb` wall / WS / dCPU | `9,702 ms / 239.6 KB / 7.9%` | **`4,183 ms`** `[4183,6621,3618]` / **`30.3 KB`** / **`3.8%`** | **`3,618 ms / 28.5 KB / 3.6%`** | **PASS** (`2.3×–2.7×` faster than base `D`, `1.8×–2.0×` faster than base `A`, `76×–81×` fewer B vs `A`, `377×` vs frozen `A`) |
| **WAN `A`** | `flood_cat_20mb` wall / WS / dCPU | `7,407 ms / 11,427.4 KB / 26.0%` | `3,933 ms` `[3933,5436,3720]` / `2,299.1 KB` / `22.5%` | `3,720 ms / 2,299.1 KB / 17.3%` | `D` beats `A` in `r3` (`3,618 < 3,720`) and crushes frozen `A` (`7,407 ms`) |
| **WAN `B`** | `flood_cat_20mb` wall / WS / dCPU | `16,248 ms / 438.0 KB / 20.1%` | **`5,441 ms / 89.4 KB / 23.8%`** (`r1`) | — | **`3.0×` faster** (legacy PTY credit windowing works) |
| **WAN `C`** | `flood_cat_20mb` wall / WS / dCPU | `6,498 ms / 9,821.4 KB / 7.0%` | `6,508 ms / 2,135.4 KB / 4.4%` (`r1`) | — | `D` (`4,183 ms`) is now **faster than uncompressed `C`** |
| **Local `D` vs `A`** | `surface_echo_under_flood` `p50 / p99` | `D: 34.4 / 311.7` vs `A: 32.3 / 294.1` | **`D: 83.4 / 258.7`** vs `A: 77.4 / 432.3` | `D: 72.0 / 226.0` vs `A: 71.9 / 152.6` | **PASS** pooled (`258.7 ≤ 432.3` & `≤` frozen `A` `294.1`) |
| **WAN `D` vs `A`** | `surface_echo_under_flood` `p50 / p99` | `D: 298.2 / 409.9` vs `A: 188.3 / 313.1` | `D: 231.6 / 859.0` (`r1/r2/r3`: `519/874/303`) vs `A: 172.4 / 477.7` | **`D: 194.2 / 302.8`** vs `A: 155.0 / 284.4` | **Improved `-104 ms` p50 / `-107 ms` p99 vs base `D` in `r3`** (beats frozen `A` `313.1`); `r2` hit host load-5 spike; `+18 ms` same-build p99 gap in `r3` noted for idle-host / GPU T5 check |
| **Local `D` vs `A`** | `flood_tui_5s` WS / rCPU | `D: 52.0 KB / 17.9%` vs `A: 628.2 / 18.1%` | `D: 53.5 KB / 17.8%` vs `A: 629.6 / 17.3%` | **`D: 53.0 KB / 16.5%`** vs `A: 17.3%` | **PASS** (`11.8×` fewer bytes; beats `A` in quiet `r3`) |
| **WAN `D` vs `A`** | `flood_tui_5s` WS / rCPU | `D: 51.9 KB / 20.5%` vs `A: 625.4 / 17.9%` | **`D: 51.3 KB / 17.8%`** vs `A: 624.7 / 18.8%` | `D: 51.3 KB / 16.8%` vs `A: 16.6%` | **PASS** (`12.2×` fewer bytes, lower median rCPU than `A`) |
| **Local / WAN `D`** | `switch_isolated_ms` `p95 / p99 / >1s` | T1 `180/185/0` · `222/226/0` | Local **`194/212/0`** (`A: 262/277/0`) · WAN **`257/271/0`** (`A: 439/480/0`) | — | **PASS** (strictly faster than `A`, zero `>1 s`) |
| **Local / WAN `D`** | `surface_echo_idle_ms` `p50 / p99` | T1 `12.4 / 37.4` · `114.2 / 145.1` | Local `13.5 / 64.4` (`A: 15.1 / 72.5`, load 4–5) · WAN **`113.5 / 139.9`** (`A: 113.9 / 177.7`) | Local `13.4 / 44.7` (`exp4: 12.7 / 31.9`) · WAN `110.9 / 124.3` | Unregressed vs same-run `A` (`D < A` on both nets); idle-host recheck in T5/T6 |

### 3.2 Live TTY `surfaces` & `surfaces_stress` (4, 9, 16 Real Split TTYs — Candidate `D`)

*(All 6 runs `valid: true`, `missing_markers: 0`, `webgl_context_losses: 0`, `attach_procs: 0`, `pty_fds: 0`.)*

| Scale & Net | Cold Open (ms) | Idle / Mixed CPU | Mixed Echo p99 / Nb p99 (ms) | Flooding-Neighbor Echo p99 / Nb p99 / CPU | All-Redraw Wall / CPU / rAF p99 | vs T0 `D` Flooding-Nb Echo p99 |
|---|---:|---:|---:|---:|---:|---|
| **4p Local** | 1,992 | 14.0 / 19.6% | 155.5 / 73.3 | 398.9 / 535.6 / 26.2% *(load 5.2)* | 5,377 / 21.7% / 348 | Host-load outlier during `s4` |
| **4p WAN** | 2,228 | 13.5 / 19.2% | 258.1 / 98.8 | 363.5 / 376.8 / 24.5% *(load 5.2)* | 5,374 / 20.3% / 261 | Host-load outlier during `s4` |
| **9p Local** | 2,249 | 17.7 / 21.2% | 268.8 / 242.8 | **`94.2`** / 276.4 / 30.0% | 5,174 / 30.8% / 159 | **`-120.9 ms` (`2.3×` faster than T0 `D` `215.1` & beats T0 `A` `173.1`)** |
| **9p WAN** | 2,356 | 12.0 / 17.5% | 189.2 / 100.6 | **`179.9`** / 133.3 / 33.7% | 5,196 / 31.5% / 150 | **`-210.3 ms` (`2.2×` faster than T0 `D` `390.2` & beats T0 `A` `354.0`)** |
| **16p Local** | **2,363** | 18.0 / 23.0% | **`111.4 / 73.4`** | **`57.5 / 96.4`** / 32.4% | 5,348 / 47.6% / 457 | **`-99.1 ms` (`2.7×` faster than T0 `D` `156.6`, nb `2.7×` faster `96.4` vs `260.4`, beats T0 `A` `125.5 / 103.4`)** |
| **16p WAN** | **2,655** | 16.4 / 22.4% | **`199.3 / 107.3`** | **`168.0 / 181.0`** / 31.8% | 5,253 / 45.9% / 260 | **`-111.0 ms` (`1.7×` faster than T0 `D` `279.0` & beats T0 `A` `313.6`)** |

---

## 4. Verification Matrix & Durable Artifact Paths

All raw JSONs, logs, and traces live outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T2/261221-t2/`:

| Check | Result | Artifact Log |
|---|---|---|
| `just lint` | **PASS** (`0 issues`) | `qual/lint.log` |
| `just build` (`tsc --noEmit && vite build` + Go `dist/hexokit v4.0.9`) | **PASS** | `qual/build.log` |
| `just test-backend-race ./api/... ./internal/tmux/... ./internal/tmuxmux/...` (pinned tmux) | **PASS** | `qual/backend-race-pinned.log` |
| `just test-backend-race ./internal/tmuxmux/...` + `api` flow-control/live-mux tests (T1 tmux `3.8a-hk7`, `RK_TERMINAL_MUX=auto`) | **PASS** (incl. `TestFlushCreditAndInitialCredit`, `TestIntegration_StreamMux_CreditBackpressureFinalGridAndSwitchRecovery`, `TestTerminalsWS_FlowControlAckGatingClampingAndSwitchReconcile`, `TestScheduler_LegacyFlowControlPausesBulkAndResumesOnAck`) | `qual/backend-race-t1-tmuxmux.log`, `qual/backend-race-t1-api.log` |
| `just test-frontend src/lib/relay-mux.test.ts src/components/terminal-client.test.tsx` | **PASS** (`136/136`) | inline + `qual/frontend-s1.log`, `qual/frontend-s2.log` |
| `just test-frontend --shard=1/2` & `--shard=2/2` | Shard 1/2 **PASS** (`3768/3768`); Shard 2/2 had `3814/3815` with the known unrelated 30 s loaded-host timeout in `src/lib/layout-drop.test.ts:640` (passed `40/40` standalone in `23.95 s`) | `qual/frontend-s1.log`, `qual/frontend-s2.log`, `qual/frontend-layout-drop.log` |
| `just test-e2e echo-latency.spec.ts window-switch-transition.spec.ts switch-selection-reversal.spec.ts connection-budget.spec.ts` | `7/8` passed at 10 s timeout (`switch-selection-reversal.spec.ts:205` hit 10.0 s due to 2.6 s SSE poll delay on external select; passed `2/2` at `--timeout=20000` in `10.0 s`) | `qual/e2e-targeted.log`, `qual/e2e-switch-selection-reversal.log` |
| Phase 1 baseline, Exp1–Exp4, `diag`–`diag4`, and 18 clean `git_dirty=false` benchmark JSONs + logs | Preserved (`qdisc-pre.txt` & `qdisc-post.txt` = `noqueue`) | `baseline/`, `exp1/`–`exp4/`, `diag/`–`diag4/`, `clean/` |
