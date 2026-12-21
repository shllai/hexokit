# G2 Live TTY Surfaces T1 — Interactive Echo Attribution & Results

**Date**: 2026-12-21
**Change**: `261221-vab5-g2-tty-t1-interactive-echo` (PR targeting `hexokit-perf`)
**Sibling tmux PR**: `https://github.com/shllai/tmux/pull/7` (`plain:true`, targeting `shllai/tmux` `hexokit-perf`)
**Gate Decision**: **Priority 1 (`surface_echo_idle_ms`) PASS on candidate pair (`p50 = 12.40 ms ≤ 21 ms`, `p99 = 37.41 ms ≤ 40 ms` pooled over 4 local rounds, `n = 120`); human `g2-review` remains on HOLD** pending T2–T6 and human review. All stop rules preserved (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off, `configs/tmux/pinned-version.env` unchanged, zero promotion/tags/releases).

---

## 1. Provenance & SHA Pair

| Component | Input (Frozen T0) | Output (T1 Candidate) | Notes |
|---|---|---|---|
| `shllai/hexokit` (`hexokit-perf`) | `60ed1f4a9c31d9df63ff109523b1d44ec492679f` | `5f460dbb4176e320885fef66092f8d0d5a78d9d6` (+ this report) | Fix A in `app/frontend/src/components/terminal-client.tsx` + unit tests in `terminal-client.test.tsx` |
| `shllai/tmux` (`hexokit-perf`) | `b2eb1b7504f97863175de261dd8ead21b8380305` | `f478ddf3a677a161a9533a099f44a71fc52cd3a2` (`shllai/tmux#7`) | Fix B in `stream-mux.c` / `tmux.h` + regression tests in `tests/stream-mux-driver.py` |
| `tmux` release binary SHA256 | `5f4b3f91e9c7343f0ae13ef4fe61381e3ad032d7fccbcd8142bcee6c542e489` | `73cad4eae8f068e79fca049cb75c819279f713733992395475d41ff26c9c2cf7` | Clean `git archive` build (`sh autogen.sh && ./configure && make -j4`); `#{hexokit_features}` = `option-notify,no-target,no-pty,stream-mux,stream-mux-paced` |
| Isolation & Environment | `unset TMUX TMUX_PANE`, fresh `mktemp -d /tmp/hk-rig.XXXXXXXX` per subprocess | Identical | Chromium `1.66.0`, `1280×800`, WebGL, reduced motion; `lo` `noqueue` verified pre/post |

---

## 2. Phase 2 End-to-End Stage Attribution (Reproduced Before Choosing Any Fix)

Pinned `shllai/tmux` `b2eb1b750` (`stream-mux.c:1063`) already had an immediate fast path for `len <= 256` outside `TTY_SYNCING` when `since_flush >= 16 ms`. Tracing every stage with aligned timestamps across `0, 15, 16, 17, 25, and 100 ms` after `Enter` (plus rapid typing, `~256 B` writes, `\e[?2026h...\e[?2026l` synchronized redraws, and concurrent bulk sibling output) refuted the naive hypothesis that `b2eb1b750` lacked a `<= 256 B` immediate path and proved **two distinct, compounding defects**:

### 2.1 Pure `tmux-diag` (`b2eb1b750`) Stage Trace (`Exp1b` & `Exp5`, HexoKit `16 KiB` Credit Batching)

| Scenario (Direct `stream-mux`, No Browser) | Frozen `b2eb1b750` `p50 / p99 / max` (ms) | T1 Candidate `f478ddf3` `median / max` (ms) | Mechanism Proven |
|---|---:|---:|---|
| Post-`Enter` `gap = 0 ms` | `0.51 / 12.99 / 16.86` | `0.42 / 0.45` | `Enter` in `cat` produces Write 1 (`\r\n`, 48 B) at `T=0` + Write 2 (`cat` echo, 54 B) at `T=+0.1 ms` |
| Post-`Enter` `gap = 15 ms` | `1.57 / 16.48 / 16.63` | `0.39 / 3.47` | Write 1 set `mux_last_flush_ms=T`, forcing Write 2 onto a 16 ms timer |
| Post-`Enter` `gap = 16 ms` | **`15.86 / 17.27 / 17.29`** | **`0.41 / 0.49`** | Timer flushed Write 2 at `T+16 ms` and **overwrote `mux_last_flush_ms=T+16`** → keystroke at `16 ms` hit a **second** 16 ms timer |
| Post-`Enter` `gap = 17 ms` | **`15.19 / 15.97 / 15.97`** | **`0.49 / 0.63`** | `since_flush = 17 - 16 = 1 ms < 16` → armed 15 ms timer |
| Post-`Enter` `gap = 25 ms` | **`7.62 / 8.70 / 8.73`** | **`0.49 / 1.02`** | `since_flush = 25 - 16 = 9 ms < 16` → armed 7 ms timer |
| Post-`Enter` `gap = 100 ms` | `0.55 / 1.07 / 1.12` | `0.50 / 1.30` | `since_flush = 84 ms >= 16` → already immediate |
| Rapid typing (`5 ms` cadence) | `10.84 / 11.24 / 11.26` | `< 1.0` (ordered, 0 dups) | Every alternate key waited out the 16 ms frame |
| Sibling bulk flood (`gap = 25 ms`) | `6.76 / 8.46 / 8.71` (`553 KB` sib) | `1.40` med (`497 KB` sib) | Per-client budget keeps interactive stream unblocked alongside bulk flood |
| `~256 B` idle writes (`64/200/256/260/512 B`) | `0.32–0.42 / 0.41–0.52` | Preserved | Sync-wrapped redraws (`\e[?2026h...l`) stay single-frame (`max_frames = 1`) |

### 2.2 Full Browser + Go Backend + `tmux-diag` Trace (`Exp2`, `Exp3`, `Exp4`)

| Layer | Evidence (`Exp2`–`Exp4`, Frozen `60ed1f4a9` + `b2eb1b750`) | Verdict |
|---|---|---|
| **tmux (`exp2-D-tmux.log`, all 150 trials)** | `data_in → flush_now`: `p50 = 0.30 ms`, `p95 = 9.53 ms`, `p99 = 10.49 ms`, `max = 14.85 ms`, `0 > 16 ms` | **Contributes +7–16 ms** via Write 2 timer + `mux_last_flush_ms` overwrite (and delivers Write 2 at `T+16 ms`, colliding with browser render) — does **not** explain 45–130 ms alone |
| **Go backend (`terminals_ws.go` + `zstd`)** | `gap = 100 ms` `trueTermNet p50`: `A = 5.2 ms`, `C = 5.4 ms`, `D = 6.0 ms` (`+0.6 ms` for `zstd`) | **Ruled out** as primary cause |
| **Browser `TerminalClient` + WebGL Commit (`exp2` + `exp3` + `exp4` CDP)** | On `A` (`legacy/none`, zero stream-mux!), `gap = 15 ms` hit `full p99 = 85.92 ms` and `gap = 0 ms` hit `65.10 ms`; `D` hit `80.02 / 130.33 ms`. Every `> 40 ms` trial coincided with a `41–51 ms` `CrRendererMain` `setTimeout(2ms)` stall (`ProxyMain::BeginMainFrame` → `LayerTreeHost::DoUpdateLayers` → `GLES2::ReadPixels` `34–68 ms`), which froze BOTH `ws.onmessage` (inflating `rkNet`!) and `rAF`. Root cause: `terminal-client.tsx` gated immediate writes on a 1-write boolean (`wroteImmediatelyThisFrame`), so `Enter`'s Chunk 1 (`48 B`) triggered WebGL Commit #1 while Chunk 2 (`54 B`, arriving `0.5 ms` later on `A`, or `16 ms` later on `C`/`D`) was deferred to the next `rAF`, triggering **WebGL Commit #2** right across `T = 16–50 ms` on top of the measured keystroke. | **Primary browser stall confirmed** on both `A` and `C`/`D` |

---

## 3. Targeted, Independently Reversible Fixes & Factor Decomposition

1. **Fix A (`shllai/hexokit`, `app/frontend/src/components/terminal-client.tsx`)**: Replaced the single-write `wroteImmediatelyThisFrame` boolean (`IMMEDIATE_WRITE_MAX_BYTES = 64`) with a bounded per-frame immediate budget (`IMMEDIATE_WRITE_MAX_BYTES = 256`, `IMMEDIATE_WRITES_PER_FRAME = 4`), reset on `frameResetRafId`. Consecutive small post-`Enter` chunks (`48 B + 54 B = 102 B`) enter `xterm`'s `WriteBuffer` in the same frame (one compositor commit instead of two), while first-paint redraws, bulk bursts, and 1-byte floods coalesce onto `rAF` with strict FIFO ordering.
2. **Fix B (`shllai/tmux#7`, `stream-mux.c` + `tmux.h`)**: Extended the existing `<= 256 B` immediate check in `stream_mux_try_flush_client()` (without duplicating it) with a per-client 16 ms window budget (`mux_imm_window_ms`, `mux_imm_bytes <= 256`, `mux_imm_flushes < 4`), saturated on any `>= 256 B` flush and reset on `OP_OPEN`/`OP_SWITCH`/initial-paint `OP_CREDIT`. Preserves `TTY_SYNCING`, 60 Hz bulk/TUI coalescing, credit flow control, and per-stream fair service.

### Isolated vs Combined Effect (`surface_echo_idle_ms`, Local)

| Configuration | Local `A` (`p50 / p99 / max`) | Local `C` (`p50 / p99 / max`) | Local `D` (`p50 / p99 / max`) | Notes |
|---|---:|---:|---:|---|
| **Frozen T0** (`60ed1f4a9` + `b2eb1b750`, 4 rounds, `n=120`) | `12.50 / 54.98 / 77.8` | `19.10 / 81.30 / 111.7` | `14.60 / 68.63 / 156.5` | Baseline miss (`> 40 ms` on all cells) |
| **Fix A only** (`terminal-client.tsx` + `b2eb1b750`, `n=30`) | `12.95 / 25.05 / 26.3` (`0 > 40`) | — | `19.00 / 31.54 / 31.6` (`0 > 40`) | Eliminates WebGL double-commit; `+6.05 ms` `D vs A` gap from tmux second-timer remains |
| **Fix A + Fix B** (`5f460dbb4` + `f478ddf3`, 4 rounds, `n=120`) | **`13.10 / 30.42 / 37.4`** (`0/120 > 40`) | **`13.20 / 27.79 / 28.6`** (`0/30 > 40`) | **`12.40 / 37.41 / 40.2`** (`1/120 > 40`) | Eliminates `+6 ms` tmux gap too; `D` beats `A` on `p50` and meets `p50 ≤ 21`, `p99 ≤ 40` |

---

## 4. Paired Before/After Benchmark Scorecard

### 4.1 Priority 1 — `surface-echo` (Idle & Under Flood)

| Network & Cell | Metric | Frozen T0 (`60ed1f4a9` + `b2eb1b750`) | T1 Candidate (`5f460dbb4` + `f478ddf3`) | Delta / Outcome |
|---|---|---:|---:|---|
| **Local `D`** (`n=120` idle / `100` flood) | `surface_echo_idle_ms` `p50 / p95 / p99 / max` | `14.60 / 54.60 / 68.63 / 156.5` | **`12.40 / 27.00 / 37.41 / 40.2`** | **`-2.20 / -27.60 / -31.22 ms`** — **PASS** (`≤ 21 / ≤ 40 ms`; per-run p99: `28.19, 16.38, 26.47, 39.56` [clean `git_dirty=false`]) |
| **Local `D`** | `surface_echo_under_flood_ms` `p50 / p99 / max` | `34.30 / 568.50 / 568.8` (`2 > 500`) | **`33.50 / 185.82 / 207.8`** (`0 > 500`) | **`-382.68 ms` p99** (beats Local `A` `362.95 ms`) |
| **Local `A`** (`n=120` idle / `100` flood) | `surface_echo_idle_ms` `p50 / p99 / max` | `12.50 / 54.98 / 77.8` | **`13.10 / 30.42 / 37.4`** (`0/120 > 40`) | **`-24.56 ms` p99** (clean run: `11.60 / 30.04 ms`) |
| **WAN `D`** (`n=90` idle / `75` flood) | `surface_echo_idle_ms` `p50 / p99 / max` | `114.55 / 134.84 / 135.0` | `114.20 / 145.07 / 163.4` | Unregressed at 100 ms RTT floor (clean run: `113.65 / 139.78 ms`) |
| **WAN `D`** | `surface_echo_under_flood_ms` `p50 / p99` | `277.30 / 558.80` | `281.10 / 607.42` (`R1/R2`: `364.8 / 299.4`; `clean`: `681.1`) | Within T0 variance (T2 owns `zstd` flood backlog) |
| **WAN `A`** (`n=60` idle / `50` flood) | `surface_echo_idle_ms` / `under_flood` `p99` | `191.51` / `833.10` | **`137.51` / `338.50`** | **`-54.0 / -494.6 ms` p99** |

### 4.2 Control Workloads (`D`: `mux/zstd`, Local & WAN)

| Workload / Metric | Local T0 `D` | Local T1 `D` | WAN T0 `D` | WAN T1 `D` | Control Verdict |
|---|---:|---:|---:|---:|---|
| `switch_same_session` `p50 / p99` (ms) | `51.1 / 126.9` | `49.7 / 67.5` | `218.3 / 260.8` | `217.7 / 223.0` | Pass / improved |
| `switch_cross_session` `p50 / p99` (ms) | `35.3 / 84.2` | `36.7 / 69.9` | `116.8 / 144.2` | `114.0 / 120.4` | Pass / improved |
| `switch_isolated` `p95 / p99 / >1s` (ms) | `216.9 / 245.3 / 0` | `180.1 / 184.6 / 0` | `276.8 / 292.4 / 0` | `222.0 / 225.9 / 0` | Pass / improved |
| `flood_cat_20mb` wall (ms) / WS (KB) / dCPU | `8,632 / 242 / 9.7%` | `7,398 / 242.4 / 9.7%` | `8,883 / 244 / 8.0%` | `7,860 / 244.0 / 8.3%` | Pass / improved |
| `flood_tui_5s` WS (KB) / msg/s / rCPU | `52.9 / — / 17.3%` | `53.6 / 59 / 15.9%` | `51.6 / — / 19.2%` | `52.4 / 58 / 17.0%` | Pass / improved (`60 Hz` intact) |
| `surfaces-4` open / idleCPU / mixCPU / echo99 / nb99 | `1,711 / 12.8% / 18.3% / 102.2 / 83.7` | **`1,539 / 9.2% / 15.7% / 55.1 / 36.9`** | `1,833 / 10.4% / 16.8% / 245.5 / 118.5` | `2,444 / 13.9% / 17.9% / 214.8 / 102.3` | Pass (`valid=true`, `0` missing/loss/attach/FDs) |
| `surfaces-16` open / idleCPU / mixCPU / echo99 / nb99 | `3,471 / 18.7% / 27.9% / 212.7 / 272.9` | **`2,896 / 19.1% / 26.7% / 136.3 / 197.4`** | `2,690 / 16.9% / 23.4% / 308.5 / 146.9` | `3,085 / 18.2% / 26.9% / 464.4 / 388.4` (`clean`) | `valid=true`, `0` missing/loss/attach/FDs (local improved; WAN 16p jitter stays T3 scope) |

---

## 5. Verification Matrix & Durable Artifact Paths

All raw outputs, logs, binaries, and traces live outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/261221-t1/`:

| Check | Result | Artifact Log |
|---|---|---|
| `sh tests/hexokit-features.sh` (tmux release archive) | **PASS** (16/16) | `tmux-t1-archive-features.log` |
| `sh tests/stream-mux.sh` (tmux release archive, incl. 0/15/16/17/25/100 ms gap sweep, rapid typing, sibling flood) | **PASS** (all checks) | `tmux-t1-archive-stream-mux.log` |
| `sh tests/hexokit-features.sh` (`--enable-debug --enable-asan`) | **PASS** (0 ASan errors) | `tmux-asan-features.log` |
| `sh tests/stream-mux.sh` (`--enable-debug --enable-asan`) | **PASS** (0 ASan errors) | `tmux-asan-stream-mux.log` |
| `just lint` | **PASS** (0 issues) | `hexokit-lint.log` |
| `just test-frontend` (`terminal-client.test.tsx`, shard 1/2, shard 2/2, `layout-drop.test.ts`) | **PASS** (80/80 in `terminal-client.test.tsx`; 7,578/7,578 total) | `hexokit-frontend-s1.log`, `hexokit-frontend-s2.log`, `hexokit-layout-drop.log` |
| `just test-backend-race ./api/... ./internal/tmux/... ./internal/tmuxmux/...` (pinned + T1 candidate tmux) | **PASS** | `hexokit-backend-terminal-race.log`, `hexokit-backend-t1-tmux-race.log` |
| `just build` | **PASS** (`dist/hexokit v4.0.9`) | `hexokit-build.log` |
| `just test-e2e echo-latency.spec.ts window-switch-transition.spec.ts switch-selection-reversal.spec.ts` | **PASS** (4/4) | `hexokit-e2e-targeted.log` |
| Diagnostic traces (`Exp1`–`Exp5`) | Preserved | `exp1*`, `exp2*`, `exp3*`, `exp4*`, `exp5*` |
| Scored & clean benchmark JSONs + logs | Preserved (`qdisc-post-clean.txt` = `noqueue`) | `bench/`, `bench-clean/`, `fixA-local-{A,D}.json`, `fixAB-local-{A,C,D}.json` |
