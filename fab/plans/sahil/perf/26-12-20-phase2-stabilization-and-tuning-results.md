# Phase 2 Stabilization & Live TTY Surfaces — Interim Precheck HOLD Report

**Status**: **INTERIM PRECHECK HOLD — DO NOT PROMOTE (`g2-review` remains on HOLD)**  
**Date**: 2026-12-22  
**Change**: `261221-ke8i-g2-tty-qualification-t5-t6` (targeting `shllai/hexokit:hexokit-perf` only; documentation-only PR)  
**Revised G2 Precheck Verdict (`D: mux/zstd` vs `A: legacy/none`)**: **2 / 6 PASS, 4 / 6 FAIL** *(Historical `p2s-review` `#1497` verdict of **2 / 6 PASS** on the original Board-based scorecard is preserved separately.)*

> **Precheck Gate Enforcement (`plan.md` § T5):** Because four of the six revised G2 targets failed the complete four-round precheck matrix on the frozen post-T4 revision pair (`f675efbdf` + `f478ddf3`), execution **STOPPED at the precheck gate**. Zero overnight endurance soak (2 hr + 8 hr), zero T5 failure exercises, and zero T6 two-session (`2 × 76`-run) budget were spent on a failing candidate. All stop rules remain intact: `hexokit-perf` base only, `RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, switch tracing off, `configs/tmux/pinned-version.env` (`3.8a-hk5`) untouched, zero production code changes, zero promotion, tags, releases, default flips, or pin flips.

---

## 1. Frozen Pair Provenance, Environment & Rig Audit

| Component | Value | Notes |
|---|---|---|
| `shllai/hexokit` (`hexokit-perf`) | `f675efbdfde2a819444d7504cfa7a04e4cde81ec` | Clean tip integrating T0 `#1507`, T1 `#1508`, T2 `#1509`, T3 `#1510`, T4 `#1511` |
| `shllai/tmux` (tuned candidate) | `f478ddf3a677a161a9533a099f44a71fc52cd3a2` | Head of [`shllai/tmux#7`](https://github.com/shllai/tmux/pull/7) (`g2-tty-t1-echo-pacing`, stacked on `b2eb1b750` `#6`). **Note:** `shllai/tmux#7` is still `OPEN` against `shllai/tmux:hexokit-perf` (see § 8 Known Gaps). |
| Release `tmux` build & SHA-256 | `73cad4eae8f068e79fca049cb75c819279f713733992395475d41ff26c9c2cf7` | Built cleanly from `git archive f478ddf3...` (`sh autogen.sh && ./configure && make -j4`); bit-for-bit identical to T1–T4 build (`tmux 3.8a-hk7`). |
| Observed `#{hexokit_features}` | `option-notify,no-target,no-pty,stream-mux,stream-mux-paced` | Verified in isolated subshell (`unset TMUX TMUX_PANE`, fresh `TMUX_TMPDIR`). |
| Frozen T0 Reference | HexoKit `60ed1f4a9` + tmux `b2eb1b750` | `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/261221-t0/aggregate-t0.json` (`fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md`). |
| Host & Browser | `aws-01`, Linux `7.0.0-1021-aws` `x86_64`, 8 CPUs, Go `1.27.5`, Node `v24.24.0` | Chromium `1280×800`, WebGL, `reducedMotion: "reduce"`, serial execution on idle host. |
| Matrix Execution & Fast Feedback | **32 / 32 valid cells** (`160 / 160` shards `VALID`, `0` retries/errors/timeouts) | Every cell split into 5 independent shards (`core`, `surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16`); observed shard durations **`52–134 s`** (well under 5 min target / 6 min hard limit); merged via `scripts/bench-terminal-report.mjs --merge --strict`. |
| Clean-Tree & Isolation Verification | `git_dirty: false` on `32/32` cells; `fallback: false` on `32/32` cells | Executed from clean detached temporary worktree `/tmp/hk-g2-qualify-clean-f675efbdf` (removed post-run). Every shard ran with `unset TMUX TMUX_PANE` + fresh `TMUX_TMPDIR=$(mktemp -d /tmp/hk-rig.XXXXXXXX)`. |
| WAN Shaping Verification | `wan.observed.verified: true` (`100 ms RTT / 20 Mbit/s`) on `16/16` WAN cells | `tc qdisc show dev lo` verified `qdisc noqueue 0: root` with zero filters on **`160/160`** pre/post WAN shard checks (`wan-qdisc.log`). |
| Defaults & Pin Preservation | `RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off, `TMUX_VERSION=3.8a-hk5` | `git diff origin/hexokit-perf -- app/ scripts/ configs/` is completely empty. |

**Run Order (Balanced Latin Square per Network):**
- **Round 1**: `A B D C` (`--only switch,surface-echo,flood,go` + independent `surfaces-{1,4,9,16}`)
- **Round 2**: `B C A D` (`--only switch,surface-echo,flood` + independent `surfaces-{1,4,9,16}`)
- **Round 3**: `C D B A` (`--only switch,surface-echo,flood` + independent `surfaces-{1,4,9,16}`)
- **Round 4**: `D A C B` (`--only switch,surface-echo,flood` + independent `surfaces-{1,4,9,16}`)

---

## 2. Revised G2 Precheck Scorecard (`D` vs `A`)

*(All comparisons performed mechanically before rounding from raw pooled trials and per-run medians in `aggregate.json`. Historical `p2s-review` verdict of **2 / 6 PASS** on the prior Board-based matrix remains preserved in [`26-12-19-phase2-stabilization-results.md`](26-12-19-phase2-stabilization-results.md).)*

| Priority & Target | Required Outcome (`D` vs `A`) | Precheck Observed (`D` vs `A`) | Verdict |
|---|---|---|---|
| **1. Typing** | Local idle `surface_echo_idle_ms`: `p50 ≤ 21 ms` and `p99 ≤ 40 ms` | `D` `p50 = 12.80 ms` (PASS), **`p99 = 41.09 ms`** (**FAIL by `+1.09 ms`**, `n = 120`, `3/120 > 40 ms`, max `48.2 ms`). Still lowest `p99` of all 4 cells (`A 53.88`, `B 44.65`, `C 50.63 ms`). | **FAIL** |
| **2. Output under load** | Local & WAN `flood_cat_20mb`: `≥ 5×` fewer WS bytes, faster completion than `A`, daemon CPU `≤ 20%` | **Local**: `79.0×` fewer bytes (`31.4` vs `2,484.7 KB`), faster (`3,892.1 < 4,059.7 ms`), dCPU `3.35% ≤ 20%`. **WAN**: `83.7×` fewer bytes (`29.3` vs `2,453.1 KB`), faster (`3,656.3 < 4,088.5 ms`), dCPU `2.50% ≤ 20%`. *(Additional safeguard `surface_echo_under_flood_ms` `p99 ≤ A`: Local **PASS** `165.72 ≤ 209.35 ms`; WAN **FAIL** `312.47 > 245.86 ms`.)* | **PASS** *(WAN safeguard FAIL)* |
| **3. Simultaneous TTY surfaces** | At 4, 9, 16 surfaces on Local & WAN: idle CPU, mixed CPU, cold open, focused echo `p99`, and worst-neighbor `p99` each `≤ A`; `0` attach children, `0` PTY FDs, all live | **0 / 6 scale×network points pass** (max passing count = `0`). `0` attach children, `0` PTY FDs, `0` WebGL context losses, `100%` valid/live, and strong cold-open wins at 9/16p (`-643 ms` Local 16p, `-1,204 ms` WAN 16p). **Blocked by**: idle & mixed renderer CPU `+1.90` to `+4.90 pp > A` at all 6 points (`mux`-caused); focused echo `p99 > A` at Local 16p (`131.6 > 107.8 ms`) & WAN 4/9/16p (`185.7 > 166.3`, `196.5 > 195.8`, `304.1 > 253.5 ms`); Local 4p cold open (`1,490.5 > 1,479.1 ms`) & WAN 4p neighbor `p99` (`88.7 > 81.6 ms`). | **FAIL** |
| **4. Switching** | Local `switch_cross_session_ms`: `p50 < 15 ms` AND strictly faster than `A` at `p50`, `p95`, `p99` (unmodified rAF assertion) | **`p50 = 23.80 ms` vs `< 15 ms` (FAIL)**. Strictly faster than `A` at all three percentiles (`23.80 / 34.57 / 47.00` vs `A 54.95 / 78.80 / 90.23 ms`, `2.31× / 2.28× / 1.92×`, `n = 80`, max `51.9 ms`). | **FAIL** |
| **5. Protect WAN switching** | WAN `switch_isolated_ms`: `p95 ≤ A`, `p99 ≤ A`, zero trials `> 1 s` | `D` `p95 = 220.70 ≤ A 279.25 ms`, `p99 = 250.17 ≤ A 286.26 ms`, max `299.7 ms`, **`0` trials `> 500 ms`**, **`0` trials `> 1 s`** (`n = 80`). | **PASS** |
| **6. Protect TUI redraws** | `flood_tui_5s` (5 s @ 60 fps): `≥ 5×` fewer WS bytes and strictly lower renderer CPU than `A` on both Local & WAN | Bytes **PASS**: `11.91×` Local (`52.9` vs `629.6 KB`), `11.92×` WAN (`52.7` vs `628.1 KB`). Renderer CPU **FAIL**: Local `D 17.40% == A 17.40%` (tie; requires lower); WAN `D 17.25% > A 16.55%` (`+0.70 pp`). | **FAIL** |

---

## 3. Full Four-Configuration Matrix (`A`, `B`, `C`, `D`)

### 3.1 Core Switching & Interactive Echo (Pooled Raw Trials Across 4 Rounds)

| Net | Cell | `switch_same` `p50/p95/p99` (max, `n=80`) | `switch_cross` `p50/p95/p99` (max, `n=80`) | `switch_isolated` `p50/p95/p99` (max, `>500/>1s`, `n=80`) | `surface_echo_idle` `p50/p95/p99` (max, `n=120`) | `surface_echo_under_flood` `p50/p99` (max, `n=100`) |
|---|---|---:|---:|---:|---:|---:|
| Local | **A** (`legacy/none`) | 33.40 / 48.53 / 52.35 (52.9) | 54.95 / 78.80 / 90.23 (100.9) | 158.90 / 217.48 / 248.57 (271.4, 0/0) | 13.05 / 37.01 / 53.88 (57.3) | 71.25 / 209.35 (234.0) |
| Local | **B** (`legacy/zstd`) | 33.15 / 49.44 / 59.32 (62.8) | 52.40 / 66.27 / 71.26 (77.9) | 159.95 / 200.61 / 251.56 (267.6, 0/0) | 14.05 / 35.43 / 44.65 (50.9) | 70.50 / 191.09 (220.1) |
| Local | **C** (`mux/none`) | 34.85 / 52.03 / 73.11 (93.1) | **23.50 / 32.55 / 39.28** (42.2) | **123.30 / 160.17 / 193.55** (197.5, 0/0) | **11.85** / 34.16 / 50.63 (61.5) | **70.85 / 146.00** (146.2) |
| Local | **D** (`mux/zstd`) | 33.95 / 49.29 / 56.73 (73.0) | **23.80 / 34.57 / 47.00** (51.9) | 130.80 / 167.80 / 193.70 (201.6, 0/0) | 12.80 / 36.02 / **41.09** (48.2) | 73.40 / 165.72 (197.3) |
| WAN | **A** (`legacy/none`) | 217.15 / 222.73 / 234.02 (240.1) | 153.10 / 160.07 / 170.27 (184.1) | 252.15 / 279.25 / 286.26 (288.0, 0/0) | 114.00 / 124.14 / 146.58 (153.5) | **159.50 / 245.86** (252.2) |
| WAN | **B** (`legacy/zstd`) | 217.15 / 226.24 / 228.83 (229.7) | 152.05 / 161.31 / 165.27 (168.9) | 262.85 / 301.39 / 403.72 (436.9, 0/0) | 115.10 / 121.63 / 130.22 (138.4) | 175.45 / 357.97 (394.5) |
| WAN | **C** (`mux/none`) | 216.75 / 223.51 / 228.52 (236.5) | 114.90 / 122.60 / 125.09 (128.8) | 192.60 / 251.30 / 268.19 (278.7, 0/0) | 113.95 / 124.45 / 134.39 (144.7) | 161.60 / 344.79 (393.0) |
| WAN | **D** (`mux/zstd`) | **216.00 / 222.61 / 226.02** (226.1) | **114.05 / 121.30 / 124.39** (127.0) | **189.30 / 220.70 / 250.17** (299.7, 0/0) | 114.40 / **121.40 / 127.39** (149.3) | 184.50 / 312.47 (319.7) |

**Per-run Local `D` `surface_echo_idle_ms` detail (`n = 30/round`, `120` total):**
- Round 1: `p50 = 12.15`, `p99 = 45.82`, `max = 48.2` (`1` trial `> 40 ms`: trial `#21 = 48.2 ms`)
- Round 2: `p50 = 14.40`, `p99 = 40.98`, `max = 41.3` (`2` trials `> 40 ms`: trial `#0 = 41.3 ms`, `#2 = 40.2 ms`)
- Round 3: `p50 = 12.85`, `p99 = 28.18`, `max = 30.7` (`0` trials `> 40 ms`)
- Round 4: `p50 = 12.30`, `p99 = 26.14`, `max = 26.4` (`0` trials `> 40 ms`)

### 3.2 Flood (`cat` 20 MB) & TUI Redraw (5 s @ 60 fps) — Medians & `[min..max]` Spreads

| Net | Cell | `cat20` Wall ms (`[min..max]`) | `cat20` WS KB | `cat20` Daemon CPU % (`[min..max]`) | `cat20` tmux CPU % | `tui5s` WS KB | `tui5s` Renderer CPU % (`[r1, r2, r3, r4]`) | `tui5s` rAF `p99` ms |
|---|---|---:|---:|---:|---:|---:|---:|---:|
| Local | **A** | 4,059.7 `[3813..4300]` | 2,484.7 | 25.45 `[23.2..25.9]` | 67.3 | 629.6 | 17.40 `[16.1, 19.3, 17.5, 17.3]` | 93.0 |
| Local | **B** | 3,984.8 `[3781..5500]` | 118.3 | 25.50 `[21.0..28.0]` | 68.8 | 55.3 | 17.40 `[17.6, 17.2, 16.9, 19.0]` | 119.2 |
| Local | **C** | 4,059.0 `[3709..5098]` | 1,779.1 | **3.35** `[3.1..3.9]` | 62.0 | 625.0 | 17.40 `[16.6, 17.5, 17.3, 18.8]` | 91.6 |
| Local | **D** | **3,892.1** `[3736..4164]` | **31.4** (`79.0×`) | **3.35** `[2.9..3.6]` | **60.3** | **52.9** (`11.9×`) | 17.40 `[17.4, 17.9, 17.2, 17.4]` | 108.1 |
| WAN | **A** | 4,088.5 `[3947..4219]` | 2,453.1 | 19.45 `[18.4..22.1]` | 66.2 | 628.1 | **16.55** `[17.9, 16.4, 16.4, 16.7]` | 109.4 |
| WAN | **B** | 4,073.2 `[3791..4305]` | 113.5 | 23.10 `[17.5..24.3]` | 69.6 | 55.0 | 19.20 `[21.9, 17.9, 17.3, 20.5]` | 125.0 |
| WAN | **C** | 3,767.9 `[3429..4316]` | 1,658.3 | 2.60 `[2.3..3.2]` | 64.0 | 629.3 | 17.60 `[17.9, 17.9, 17.3, 16.1]` | 93.1 |
| WAN | **D** | **3,656.3** `[3440..3723]` | **29.3** (`83.7×`) | **2.50** `[2.4..2.7]` | 64.5 | **52.7** (`11.9×`) | 17.25 `[18.0, 17.7, 16.8, 16.6]` | 104.0 |

### 3.3 Backend Go Microbenchmarks (Round 1 Local, Cell `D`)

| Package & Benchmark | `ns/op` | `B/op` | `allocs/op` |
|---|---:|---:|---:|
| `internal/tmux` `FetchSessions/Before_PerSessionSubprocess` | 84,757,240 | 1,096,024 | 2,124 |
| `internal/tmux` `FetchSessions/After_GlobalSubprocess` | 22,746,336 | 305,053 | 597 |
| `internal/tmux` `FetchSessions/After_GlobalCmdPipe` | 6,795,659 | 110,922 | 458 |
| `internal/tmuxmux` `BenchmarkFrameEncodeDecode` | 4,598 | 8,976 | 3 |
| `internal/tmuxmux` `BenchmarkMuxDataThroughput` | 23,542 | 22,096 | 8 |

---

## 4. Simultaneous Live TTY Surfaces Capacity Table (`1`, `4`, `9`, `16` Surfaces)

*(All 32 cells recorded `valid: true`, `0` missing markers, `webgl_count == N`, `webgl_context_losses == 0`, and on `C`/`D` `attach_procs == 0` & `pty_fds == 0` vs `N` on `A`/`B`. Stress runs are reported separately on the right.)*

### 4.1 Local Network (`1280×800`, WebGL)

| Scale | Cell | Cold Open ms (`[min..max]`) | Idle CPU % (`[min..max]`) | Mixed CPU % (`[min..max]`) | Focused Echo `p50/p99` ms | Worst Neighbor `p99` ms | Daemon RSS MB | Attach / FDs | Stress Flood `e99 / nb99 / CPU%` | Stress All-Redraw `wall / CPU%` | `D ≤ A` Gate |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| **1p** *(ctrl)* | A | 1,095 `[1015..1384]` | 5.80 `[5.3..6.9]` | 8.70 `[8.4..9.2]` | 27.9 / 32.6 | — | 45.0 | 1 / 1 | — | 5,077 / 15.6 | *(control)* |
| **1p** | B | 1,027 `[961..1067]` | 5.75 `[5.6..6.0]` | 8.45 `[8.4..8.5]` | 29.8 / 40.6 | — | 46.1 | 1 / 1 | — | 5,067 / 14.7 | |
| **1p** | C | 1,046 `[1013..1147]` | 7.60 `[7.3..7.8]` | 10.10 `[9.9..10.6]` | 30.8 / 35.6 | — | 45.0 | 0 / 0 | — | 4,974 / 16.3 | |
| **1p** | **D** | 1,077 `[1037..1108]` | **7.35** `[7.2..8.0]` | **10.25** `[9.8..10.9]` | 29.8 / 34.8 | — | 46.1 | 0 / 0 | — | 5,068 / 14.8 | *(idle `+1.55 pp`)* |
| **4p** | A | 1,479 `[1436..1500]` | 7.50 `[7.3..7.8]` | 12.20 `[12.1..12.3]` | 23.6 / 67.9 | 42.8 | 45.3 | 4 / 4 | 148.7 / 131.5 / 19.1 | 5,202 / 18.8 | |
| **4p** | B | 1,575 `[1443..1648]` | 7.00 `[6.8..7.5]` | 12.30 `[12.0..12.9]` | 23.4 / 67.3 | 37.1 | 46.3 | 4 / 4 | 140.6 / 126.1 / 18.4 | 5,142 / 20.4 | |
| **4p** | C | 1,450 `[1370..1620]` | 9.70 `[9.2..10.0]` | 14.10 `[13.8..14.6]` | 23.3 / 57.3 | 38.8 | 45.2 | 0 / 0 | 170.4 / 112.5 / 20.4 | 5,142 / 19.2 | |
| **4p** | **D** | 1,491 `[1355..1586]` | **9.45** `[9.1..9.7]` | **14.95** `[14.7..15.4]` | 23.3 / **60.3** | **38.8** | 46.3 | **0 / 0** | **77.7** / 129.5 / 19.1 | 5,149 / 20.4 | **FAIL** (idle, mix, open) |
| **9p** | A | 1,821 `[1714..1902]` | 8.70 `[8.0..9.3]` | 14.50 `[14.2..15.7]` | 26.4 / 99.5 | 53.8 | 45.9 | 9 / 9 | 86.7 / 81.2 / 24.8 | 5,183 / 27.0 | |
| **9p** | B | 1,955 `[1907..2094]` | 8.20 `[7.9..8.8]` | 14.30 `[13.9..14.6]` | 24.4 / 85.5 | 58.0 | 47.5 | 9 / 9 | 89.2 / 80.0 / 25.6 | 5,191 / 30.1 | |
| **9p** | C | 1,764 `[1734..1930]` | 11.20 `[10.7..12.1]` | 17.75 `[17.3..18.5]` | 26.4 / 141.1 | 72.9 | 45.4 | 0 / 0 | 92.8 / 72.4 / 26.6 | 5,193 / 27.6 | |
| **9p** | **D** | **1,791** `[1717..1871]` | **12.05** `[11.6..12.3]` | **17.25** `[17.0..17.5]` | 26.1 / **92.1** | **53.2** | 46.5 | **0 / 0** | 133.5 / 91.2 / 27.8 | 5,170 / 29.3 | **FAIL** (idle, mix) |
| **16p** | A | 2,860 `[2374..3078]` | 10.40 `[10.0..10.7]` | 17.75 `[17.7..18.6]` | 26.3 / 107.8 | 82.5 | 46.7 | 16 / 16 | 108.6 / 83.9 / 26.9 | 5,251 / 39.0 | |
| **16p** | B | 2,894 `[2761..3858]` | 9.90 `[9.4..10.5]` | 17.25 `[16.8..18.1]` | 23.2 / 117.9 | 78.1 | 48.3 | 16 / 16 | 78.7 / 81.6 / 27.6 | 5,268 / 45.3 | |
| **16p** | C | 2,210 `[2135..2314]` | 14.15 `[14.0..15.6]` | 21.15 `[20.8..21.6]` | 22.8 / 102.3 | 73.3 | 45.9 | 0 / 0 | 55.1 / 64.2 / 29.3 | 5,227 / 38.8 | |
| **16p** | **D** | **2,218** `[2047..2419]` | **14.40** `[13.8..14.6]` | **21.35** `[21.0..22.3]` | 24.9 / **131.6** | **79.0** | 47.4 | **0 / 0** | **88.1 / 78.3** / 31.6 | 5,242 / 45.4 | **FAIL** (idle, mix, e99) |

### 4.2 WAN Network (`100 ms RTT / 20 Mbit/s`, `1280×800`, WebGL)

| Scale | Cell | Cold Open ms (`[min..max]`) | Idle CPU % (`[min..max]`) | Mixed CPU % (`[min..max]`) | Focused Echo `p50/p99` ms | Worst Neighbor `p99` ms | Daemon RSS MB | Attach / FDs | Stress Flood `e99 / nb99 / CPU%` | Stress All-Redraw `wall / CPU%` | `D ≤ A` Gate |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| **1p** *(ctrl)* | A | 1,272 `[1262..1379]` | 6.05 `[5.9..6.2]` | 8.40 `[8.3..8.5]` | 108.1 / 123.5 | — | 44.6 | 1 / 1 | — | 5,122 / 14.8 | *(control)* |
| **1p** | B | 1,392 `[1234..1734]` | 5.65 `[5.5..6.1]` | 8.65 `[8.5..8.7]` | 108.6 / 123.9 | — | 45.8 | 1 / 1 | — | 5,145 / 15.4 | |
| **1p** | C | 1,400 `[1335..1641]` | 7.50 `[7.4..7.9]` | 10.50 `[10.0..11.0]` | 115.7 / 128.7 | — | 44.9 | 0 / 0 | — | 5,092 / 15.6 | |
| **1p** | **D** | 1,376 `[1286..1561]` | **7.95** `[7.8..8.1]` | **10.20** `[10.2..10.5]` | 111.4 / **122.7** | — | 45.9 | 0 / 0 | — | 5,110 / 15.6 | *(idle `+1.90 pp`)* |
| **4p** | A | 1,803 `[1634..2396]` | 7.45 `[7.1..7.6]` | 11.95 `[11.7..12.2]` | 118.8 / 166.3 | 81.6 | 45.0 | 4 / 4 | 204.3 / 164.6 / 19.0 | 5,250 / 18.6 | |
| **4p** | B | 1,968 `[1695..2159]` | 7.15 `[7.0..7.2]` | 12.40 `[11.8..14.3]` | 114.5 / 173.2 | 82.1 | 46.6 | 4 / 4 | 231.7 / 176.7 / 18.0 | 5,214 / 20.1 | |
| **4p** | C | 1,633 `[1582..1733]` | 9.50 `[9.2..9.9]` | 14.40 `[14.3..15.2]` | 116.3 / 164.5 | 75.5 | 45.1 | 0 / 0 | 214.8 / 153.8 / 20.9 | 5,237 / 18.9 | |
| **4p** | **D** | **1,715** `[1702..1748]` | **9.35** `[9.2..9.9]` | **15.00** `[14.7..15.4]` | 118.1 / **185.7** | **88.7** | 46.0 | **0 / 0** | 215.9 / 179.4 / 19.3 | 5,205 / 20.3 | **FAIL** (idle, mix, e99, nb99) |
| **9p** | A | 2,513 `[2289..2612]` | 7.95 `[7.5..8.2]` | 14.35 `[14.0..14.6]` | 126.4 / 195.8 | 98.2 | 46.0 | 9 / 9 | 169.5 / 129.0 / 24.2 | 5,205 / 27.4 | |
| **9p** | B | 2,391 `[2308..2568]` | 8.25 `[7.8..8.8]` | 14.45 `[13.9..14.5]` | 131.6 / 209.8 | 93.4 | 47.3 | 9 / 9 | 175.6 / 137.5 / 26.4 | 5,301 / 30.1 | |
| **9p** | C | 2,412 `[2341..2552]` | 11.40 `[11.2..11.7]` | 17.25 `[17.0..17.8]` | 135.4 / 211.0 | 94.4 | 45.4 | 0 / 0 | 176.4 / 126.3 / 26.6 | 5,216 / 27.5 | |
| **9p** | **D** | **2,212** `[2126..2336]` | **11.95** `[10.7..12.2]` | **17.35** `[17.0..17.6]` | 129.6 / **196.5** | **96.9** | 47.0 | **0 / 0** | 209.8 / 141.6 / 26.6 | 5,239 / 30.3 | **FAIL** (idle, mix, e99) |
| **16p** | A | 3,893 `[2767..4105]` | 9.75 `[9.2..10.4]` | 17.80 `[17.7..18.1]` | 154.3 / 253.5 | 145.3 | 46.5 | 16 / 16 | 210.3 / 164.4 / 26.4 | 5,314 / 40.9 | |
| **16p** | B | 4,026 `[3746..4463]` | 9.40 `[8.4..9.7]` | 17.30 `[17.0..18.0]` | 150.0 / 228.1 | 129.9 | 48.5 | 16 / 16 | 303.4 / 186.9 / 28.2 | 5,319 / 46.3 | |
| **16p** | C | 2,635 `[2492..2777]` | 14.95 `[14.6..15.4]` | 21.10 `[21.0..21.5]` | 149.4 / 239.8 | 141.6 | 45.9 | 0 / 0 | 152.2 / 147.6 / 28.4 | 5,495 / 40.6 | |
| **16p** | **D** | **2,689** `[2522..3060]` | **14.65** `[14.3..14.8]` | **21.10** `[21.0..21.9]` | 150.0 / **304.1** | **136.1** | 46.9 | **0 / 0** | **195.8** / 180.3 / 29.3 | 5,335 / 45.3 | **FAIL** (idle, mix, e99) |

---

## 5. 2×2 Factorial Attribution & Round-by-Round Paired Variation

### 5.1 Factor Isolation (`A→C` / `B→D` = Mux Effect; `A→B` / `C→D` = Encoding Effect)

| Metric | Net | `A→B` (enc on legacy) | `C→D` (enc on mux) | `A→C` (mux on none) | `B→D` (mux on zstd) | `A→D` (combined) | Attribution |
|---|---|---:|---:|---:|---:|---:|---|
| `surfaces-1` Idle CPU (pp) | Local | -0.05 | -0.25 | **+1.80** | **+1.60** | +1.55 | **100% `mux`** (present at 1 idle tile) |
| `surfaces-16` Idle CPU (pp) | Local | -0.50 | +0.25 | **+3.75** | **+4.50** | +4.00 | **100% `mux`** (scales linearly with N) |
| `surfaces-16` Idle CPU (pp) | WAN | -0.35 | -0.30 | **+5.20** | **+5.25** | +4.90 | **100% `mux`** (`zstd` slightly lowers CPU) |
| `surfaces-16` Mixed CPU (pp) | Local | -0.50 | +0.20 | **+3.40** | **+4.10** | +3.60 | **100% `mux`** (`+3.4..+4.1 pp` on all 4 rounds) |
| `surfaces-16` All-Redraw Stress CPU (pp) | Local | **+6.30** | **+6.60** | -0.20 | +0.10 | +6.40 | **100% `zstd`** (main-thread JS/WASM decode) |
| `flood_tui_5s` Renderer CPU (pp) | WAN | **+2.65** | -0.35 | +1.05 | -1.95 | +0.70 | Mixed: `zstd` hurts `legacy` (+2.65); `mux` adds +1.05 |
| `switch_cross_session` `p50` (ms) | Local | -2.55 | +0.30 | **-31.45** | **-28.60** | -31.15 | **100% `mux`** (`2.31×` speedup) |
| `flood_cat_20mb` Daemon CPU (pp) | Local | +0.05 | 0.00 | **-22.10** | **-22.15** | -22.10 | **100% `mux`** (`7.6×` lower daemon CPU) |
| `surface_echo_under_flood` `p99` (ms) | WAN | **+112.11** | -32.32 | **+98.93** | -45.50 | +66.61 | Both `zstd` (+112) and `mux` (+99) raise WAN sibling flood `p99`, partially offsetting when combined |

### 5.2 Round-by-Round Paired Variation (Key Noise-Sensitive Metrics)

| Round | Local `tui5s` rCPU `A / B / C / D` (`D-A`) | WAN `tui5s` rCPU `A / B / C / D` (`D-A`) | Local 16p Idle CPU `A / B / C / D` (`A→C` / `B→D`) | WAN 16p Idle CPU `A / B / C / D` (`A→C` / `B→D`) |
|---|---|---|---|---|
| R1 (`A B D C`) | 16.1 / 17.6 / 16.6 / 17.4 (`+1.3`) | 17.9 / 21.9 / 17.9 / 18.0 (`+0.1`) | 10.4 / 9.5 / 15.6 / 14.6 (`+5.2` / `+5.1`) | 10.4 / 9.6 / 14.9 / 14.7 (`+4.5` / `+5.1`) |
| R2 (`B C A D`) | 19.3 / 17.2 / 17.5 / 17.9 (`-1.4`) | 16.4 / 17.9 / 17.9 / 17.7 (`+1.3`) | 10.4 / 9.4 / 14.2 / 14.2 (`+3.8` / `+4.8`) | 9.2 / 9.7 / 15.0 / 14.6 (`+5.8` / `+4.9`) |
| R3 (`C D B A`) | 17.5 / 16.9 / 17.3 / 17.2 (`-0.3`) | 16.4 / 17.3 / 17.3 / 16.8 (`+0.4`) | 10.0 / 10.3 / 14.1 / 14.6 (`+4.1` / `+4.3`) | 10.1 / 8.4 / 14.6 / 14.3 (`+4.5` / `+5.9`) |
| R4 (`D A C B`) | 17.3 / 19.0 / 18.8 / 17.4 (`+0.1`) | 16.7 / 20.5 / 16.1 / 16.6 (`-0.1`) | 10.7 / 10.5 / 14.0 / 13.8 (`+3.3` / `+3.3`) | 9.4 / 9.2 / 15.4 / 14.8 (`+6.0` / `+5.6`) |

**Key takeaway:** The 16-surface idle CPU `mux` gap is **100% consistent across all 8 Local & WAN rounds** (`+3.3` to `+6.0 pp`, zero overlap between `{A,B}` and `{C,D}`). By contrast, `flood_tui_5s` Local renderer CPU fluctuates across `±1.5 pp` (`D-A` sign flips across rounds: `+1.3, -1.4, -0.3, +0.1`), making Local `tui5s` CPU indistinguishable from a tie (`17.40%` across all four cells), while WAN `tui5s` CPU stays slightly above `A` in 3 of 4 rounds (`+0.70 pp` median).

---

## 6. Comparison vs Frozen T0 Reference & Baseline Drift Analysis

| Metric (`D: mux/zstd`) | Frozen T0 (`60ed1f4a9` + `b2eb1b750`) | Post-T4 Precheck (`f675efbdf` + `f478ddf3`) | Delta (`T0 → Precheck`) |
|---|---:|---:|---|
| Local `surface_echo_idle_ms` `p50 / p99` | 14.60 / 68.63 ms | **12.80 / 41.09 ms** | **`-1.80 / -27.54 ms`** (`-40.1%` p99; `1.09 ms` from ≤40) |
| Local `surface_echo_under_flood_ms` `p99` | 568.50 ms | **165.72 ms** | **`-402.78 ms` (`-70.8%`)** |
| WAN `surface_echo_under_flood_ms` `p99` | 558.84 ms | **312.47 ms** | **`-246.37 ms` (`-44.1%`)** |
| Local `flood_cat_20mb` wall | 8,631.8 ms | **3,892.1 ms** | **`-4,739.7 ms` (`-54.9%`)** |
| WAN `flood_cat_20mb` wall | 8,882.7 ms | **3,656.3 ms** | **`-5,226.4 ms` (`-58.8%`)** |
| Local `switch_cross_session_ms` `p50 / p99` | 35.30 / 84.16 ms | **23.80 / 47.00 ms** | **`-11.50 / -37.16 ms` (`-32.6% / -44.2%`)** |
| WAN `switch_isolated_ms` `p95 / p99` | 276.82 / 292.41 ms | **220.70 / 250.17 ms** | **`-56.12 / -42.24 ms`** |
| Local `surfaces-16` open / idle / mix / e99 / nb99 | 3,471 / 18.7% / 27.9% / 212.7 / 272.9 ms | **2,218 / 14.4% / 21.4% / 131.6 / 79.0 ms** | **`-36%` open, `-4.3/-6.6 pp` CPU, `-38%` e99, `-71%` nb99** |
| WAN `surfaces-16` open / idle / mix / e99 / nb99 | 2,690 / 17.0% / 23.4% / 308.5 / 146.9 ms | **2,689 / 14.7% / 21.1% / 304.1 / 136.1 ms** | **`-2.3/-2.3 pp` CPU, `-10.7 ms` nb99** |

**Baseline `A` (`legacy/none`) Drift Explained:** Shared frontend and protocol improvements landed in T1–T4 (T1 WebGL commit batching, T2 WS ack/flow-control & xterm write slicing, T3 `SurfaceLayout` geometry dedup + `TerminalFrameScheduler`, T4 lazy `<Tip>` + `AppShell` route pruning) improved **`A`** and **`B`** as well as `D`:
- Local `A` `flood_cat_20mb` wall dropped from `16,551 ms` (T0) → `4,060 ms` (`-75.5%`).
- Local `A` `switch_cross_session` `p50` dropped from `65.30 ms` → `54.95 ms` (`-15.8%`).
- Local `A` `surfaces-16` idle/mixed CPU dropped from `12.35% / 19.65%` → `10.40% / 17.75%` (`-1.95 / -1.90 pp`), keeping the `mux`-only `+3.6..+4.9 pp` gap fully exposed.
- Local `A` `flood_tui_5s` renderer CPU shifted from `15.75%` → `17.40%` (`+1.65 pp`, matching `B`, `C`, `D` at `17.40%`).

---

## 7. Alternative Configurations Assessment (`B` and `C`)

- **B (`legacy/zstd`, current experimental default)**: Passes `surfaces` idle/mixed CPU vs `A` (`-0.3 to -0.5 pp` lower than `A` at 4/9/16p!), saves `~21×` flood bytes and `~11.4×` TUI bytes, and requires zero `shllai/tmux` changes — **but** keeps `N` attach children & `N` PTY FDs, keeps `25.5%` daemon CPU on `cat20`, fails Local idle echo `p99` (`44.65 ms`), fails WAN `tui5s` CPU (`19.20%`, `+2.65 pp` vs `A`), fails WAN sibling flood `p99` (`358.0 ms`), and gets zero cross-session switching speedup (`52.4 ms`).
- **C (`mux/none`)**: Delivers the fastest Local switching (`23.50 / 32.55 / 39.28 ms`), fastest Local sibling-flood echo (`146.0 ms`), `0` attach children/PTY FDs, `3.35%` daemon CPU on `cat20`, and avoids `zstd`'s `+6.4 pp` 16p all-redraw CPU tax — **but** carries the exact same `+1.8..+5.2 pp` `mux` idle/mixed surface CPU regression, misses Local idle echo `p99` (`50.63 ms`), and lacks `≥ 5×` wire compression (`1.4×` flood / `1.0×` TUI bytes).

---

## 8. Known Gaps

1. **Conditional T5 failure & endurance exercises intentionally NOT executed (Precheck HOLD):**
   - 2-hour mixed workload soak and 8-hour overnight endurance soak (skipped per `plan.md` § T5 and Procedure #3 — do not spend overnight budget on a failing candidate).
   - 100 disconnect/reconnect cycles across idle and active streams.
   - Compatibility & fallback matrix (older tmux, missing mux, unavailable zstd, mixed client versions, forced `legacy`/`none`).
   - Isolated installation rollback rehearsal.
2. **Conditional T6 two-session reversed-order human review packet (`2 × 76` runs) intentionally NOT executed (Precheck HOLD).**
3. **Real-device & real-WAN observation gap:** Headless Linux host (`aws-01`) has no physical hardware-accelerated desktop client, lower-powered mobile client, or authorized dedicated remote WAN test endpoint; real-device/WAN coverage remains open.
4. **Unmerged paired tmux dependency:** [`shllai/tmux#7`](https://github.com/shllai/tmux/pull/7) (`f478ddf3a677a161a9533a099f44a71fc52cd3a2`) remains `OPEN` against `shllai/tmux:hexokit-perf` (`origin/hexokit-perf` is still at `b2eb1b750`). Before final T5/T6 qualification, `shllai/tmux#7` (and any follow-up tmux fixes) must be reviewed and merged onto `shllai/tmux:hexokit-perf`.
5. **Four Precheck Target Misses + WAN Sibling-Flood Safeguard Miss:** Targets 1 (`41.09 > 40 ms`), 3 (`0/6` scale points passing), 4 (`23.80 ms` vs `< 15 ms` animation-frame p50), and 6 (`17.40 == 17.40%` Local, `17.25 > 16.55%` WAN), plus Target 2 WAN safeguard (`312.47 > 245.86 ms`).

---

## 9. Reproducible Next Actions (Ordered by Leverage)

1. **Isolate and eliminate the `relay=mux` `+1.8..+5.2 pp` idle/mixed renderer CPU tax (Target 3 primary blocker + likely Target 6 contributor) — `shllai/hexokit` (and verify `shllai/tmux`)**:
   - **Smallest reproducer**: Run `just bench-terminal --tmux-bin "$tmux_bin" --relay legacy --enc none --only surfaces-1` vs `--relay mux --enc none --only surfaces-1` (takes ~112 s each) while capturing a 10 s Chromium CDP V8 CPU profile + WebSocket frame count during the **30 s idle phase**.
   - **Hypothesis**: Even with **1 completely idle terminal**, `mux` (`C`: `7.60%`, `D`: `7.35%`) burns `+1.80 pp` more renderer CPU than `legacy` (`A`: `5.80%`, `B`: `5.75%`), growing linearly to `+3.8..+5.2 pp` at 16 idle surfaces. Audit `app/frontend/src/lib/relay-mux.ts`, `app/frontend/src/components/terminal-client.tsx`, and `app/backend/api/terminals_ws.go` for per-stream idle timers, flow-control ack timers, heartbeat/keepalive frames, rAF polling, or `stream-mux` cursor/redraw heartbeats executing when streams are idle.
2. **Audit WAN `surfaces` focused echo (`185–304 ms` vs `166–253 ms`) and WAN `surface_echo_under_flood` (`312.5` vs `245.9 ms`) — `shllai/hexokit`**:
   - **Smallest reproducer**: `just bench-terminal --wan --tmux-bin "$tmux_bin" --relay mux --enc zstd --only surface-echo` vs `--relay legacy --enc none` (~70 s), inspecting WS ack cadence and zstd frame flush sizing under 100 ms RTT when one stream floods alongside a focused typing stream.
3. **Investigate Local `surface_echo_idle_ms` `p99` tail (`41.09 ms`, `3/120 > 40 ms`) — `shllai/hexokit` / `shllai/tmux`**:
   - **Smallest reproducer**: Run 4 repeats of `--only surface-echo` on Local `D` with opt-in timing trace to confirm whether the `3/120` `40–48 ms` spikes (`r1 #21`, `r2 #0/#2`) are Chromium GC/SwiftShader frame-boundary misses (same root cause as `A 53.88 ms`) or residual tmux/credit batching.
4. **Reduce `flood_tui_5s` & 16p `all_redraw` browser `zstd` decode cost (Target 6) — `shllai/hexokit`**:
   - **Smallest reproducer**: `just bench-terminal --wan --tmux-bin "$tmux_bin" --relay mux --enc none|zstd --only flood` (~60 s) with CDP profile during `flood_tui_5s` and `surfaces-16` `all_redraw`. Evaluate offloading zstd decompression or batching/reusing decode buffers to eliminate the `+6.4 pp` 16p redraw tax and push `flood_tui_5s` renderer CPU strictly below `A`.
5. **Human G2 policy decision on Target 4 (`< 15 ms` Local `switch_cross_session_ms` `p50`)**:
   - T4 (`#1511`) proved `click → xterm_write_complete` is **`6.90 ms`**, `route_update` is **`16.10 ms`**, and 60 Hz SwiftShader animation-frame cadence (`20.2 ms` interval) bounds the unmodified rAF assertion at **`23.5–24.9 ms`** (`23.80 ms` in this 4-round precheck, **`2.31×` faster than `A`** at `54.95 ms`). Decide at `g2-review` whether to keep `< 15 ms` open as a hard blocker (requiring a deeper architectural bypass of React/TanStack Router serial mount on tab switch) or evaluate `D` against a frame-bounded threshold paired with click-to-buffer `< 10 ms`.
6. **Merge `shllai/tmux#7` (plus any T1/T3 follow-ups) onto `shllai/tmux:hexokit-perf`**, then re-run this exact 4-round precheck before unlocking conditional T5 (2 hr + 8 hr soak, 100 reconnects, fallback, rollback) and T6 (`2 × 76` runs).

---

## 10. Related PRs, CI/Test Provenance & Durable Artifact Index

### Tuning & Stabilization PRs (Base: `hexokit-perf`)
- **T0**: [`shllai/hexokit#1507`](https://github.com/shllai/hexokit/pull/1507) (`60ed1f4a9`) — Surface benchmark fixture & 32-run baseline (`fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md`)
- **T1**: [`shllai/hexokit#1508`](https://github.com/shllai/hexokit/pull/1508) (`bff85421f`) + [`shllai/tmux#7`](https://github.com/shllai/tmux/pull/7) (`f478ddf3a6`, **OPEN**; release & ASan `tests/hexokit-features.sh` + `tests/stream-mux.sh` logs archived in `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/261221-t1/`)
- **T2**: [`shllai/hexokit#1509`](https://github.com/shllai/hexokit/pull/1509) (`0cf8def99`) — Flood backpressure & browser work slicing (`fab/plans/sahil/perf/26-12-21-g2-tty-t2-results.md`)
- **T3**: [`shllai/hexokit#1510`](https://github.com/shllai/hexokit/pull/1510) (`b64f44489`) — Scale 4, 9, 16 live TTY surfaces (`fab/plans/sahil/perf/26-12-21-g2-tty-t3-results.md`)
- **T4**: [`shllai/hexokit#1511`](https://github.com/shllai/hexokit/pull/1511) (`f675efbdf`) — Cross-session switching reduction & 28/28 E2E replay tests (`fab/plans/sahil/perf/26-12-21-g2-tty-t4-results.md`)
- **Historical `p2s-review`**: [`shllai/hexokit#1497`](https://github.com/shllai/hexokit/pull/1497) (`4e0573c36`) — Prior 2/6 HOLD report (`fab/plans/sahil/perf/26-12-19-phase2-stabilization-results.md`)

### Durable Raw Artifacts (`/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5-precheck/261221-precheck/`)
- `manifest.json` — Complete SHA/digest provenance, audit of all 32 cells & 160 units (`git_dirty: false`, `fallback: false`, `surf_valid: true`, durations `52–134 s`)
- `aggregate.json` & `analyze-precheck.mjs` — Reproducible mechanical pooling, 2×2 factorial tables, round-by-round paired diffs, T0 deltas, and 6-target scorecard
- `run-precheck.sh`, `commands.txt`, `progress.jsonl`, `batch.log` — Exact coordinator, all 160 commands, per-shard JSONL telemetry, and live batch transcript
- `local-r{1..4}-{A,B,C,D}-*.{json,log}` & `wan-r{1..4}-{A,B,C,D}-*.{json,log}` — All 32 merged cell-round Schema v1 JSONs and strict validator logs
- `units/<label>/{core,surfaces-1,surfaces-4,surfaces-9,surfaces-16}.{json,log}` — All 160 raw per-shard JSONs and full logs
- `wan-qdisc.log`, `qdisc-pre.txt`, `qdisc-post-*.txt` — Loopback `noqueue` verification before and after all 80 WAN shards (`160/160` clean)
- `tmux-rel-f478ddf3/tmux`, `tmux-build.log`, `tmux.sha256`, `tmux-features.txt`, `env-metadata.txt` — Frozen release tmux build and environment record
