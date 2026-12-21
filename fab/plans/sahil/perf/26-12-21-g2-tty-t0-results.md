# G2 Live TTY Surfaces T0 Evidence & Attribution Report

**Date**: 2026-12-21
**Change**: `261221-g2xq-g2-tty-t0-surface-benchmarks` (PR against `hexokit-perf`)
**Gate Decision**: **HOLD — T0 complete; human `g2-review` remains on hold.** Zero production code, threshold, queue, tag, release, promotion, pin, or default changes (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off).

---

## 1. Provenance, Code Equivalence & Validity Audit

### 1.1 Code-Equivalence Proof & Frozen SHAs

| Component | SHA / Digest | Notes |
|---|---|---|
| Historical baseline reference | `2d1ef94e3f751b19fd5affed55faa24f3ce706b1` | Last production code commit on `hexokit-perf` before PR #1497 |
| Frozen `hexokit-perf` tip | `4e0573c36db33d0d5d9ca8ba89b289ff9700a5a0` | `git diff --stat 2d1ef94e3..4e0573c36` touches **only 5 docs/Fab files** (751 insertions, 0 code files): `fab/changes/261219-1lka-p2s-review-g2-evidence-report/{.history.jsonl,.status.yaml,intake.md,plan.md}` and `fab/plans/sahil/perf/26-12-19-phase2-stabilization-results.md` |
| Measured pre-split fixture SHA | `f4520e7c4d232ef2772ab00be8830b890578fd5b` (rebased: `21404ab14`) | Benchmark-only fixture + verbatim plan copy; used for `local-r1-{A,B,D,C}` (4 runs) |
| Measured split-unit fixture SHA | `e3436a9cf3ec99ebe616a636fdd4fd33c4d02973` (rebased: `a384e0f66`) | Splits `surfaces` into independent `<6 min` `surfaces-{1,4,9,16}` units + `--merge`; used for `local-r2..r4` and `wan-r1..r4` (28 runs) |
| Final PR base / head | `958fd4f6d` (`hexokit-perf`) / report commit on `a384e0f66` | Rebased at matrix boundary onto `f4fdc1105` + `958fd4f6d` (#1501); zero production diffs (`app/backend/`, `app/frontend/src/`, `app/desktop/src/`, `configs/` untouched) |
| Pinned `shllai/tmux` revision | `b2eb1b7504f97863175de261dd8ead21b8380305` | Exported via `git archive` and built cleanly (`sh autogen.sh && ./configure && make -j4`) |
| Pinned `tmux` binary & SHA256 | `5f4b3f91e9c7343f0ae13ef4fe061381e3ad032d7fccbcd8142bcee6c542e489` | `tmux 3.8a-hk7`, isolated `#{hexokit_features}` = `option-notify,no-target,no-pty,stream-mux,stream-mux-paced` |
| Browser & Host | Chromium `1.66.0` (`1280×800`, WebGL, `reducedMotion: "reduce"`) | `linux/x64`, 8 CPUs (AMD EPYC 7571), 31 GiB RAM |

### 1.2 Pre-Split (`f4520e7c4`) vs Split (`e3436a9cf`) Comparability Disclosure

- **What changed between `f4520e7c4` and `e3436a9cf`**: Only the Playwright test grouping (`surfaces` split into independent `surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16` tests with `--merge`), Playwright config timeout (`1,500,000 ms` → `300,000 ms`), and `timeout -k 15s 345s` per unit. Zero test logic, sample counts, cadence, viewport, or production code changed.
- **Comparability differences observed**:
  1. `local-r1` (`f4520e7c4`, all 4 runs) ran with `focus_tile_index = 0` (`r1`), whereas `local-r2..4` (`e3436a9cf`) rotated focus across `1`, `floor(N/2)`, and `N-1`. On localhost `16p`, `local-r1` recorded lower `worst_neighbor_p99_ms` (A `73.3`, B `64.2`, C `90.7`, D `78.9 ms`) than `local-r2..4` (A `71.2–368.2`, B `76.8–114.8`, C `76.0–602.5`, D `269.5–958.6 ms`), reflecting both focus rotation and occasional round-level scheduler spikes (`local-r3`).
  2. Each split unit starts a fresh Go daemon + Vite preview rig, so `daemon_rss_mb` on `surfaces-16` reflects single-scale RSS (`~46–49 MB`) identically to `local-r1` (`46.5–48.8 MB`, which also used a fresh `browser.newContext()` per scale).
  3. All WAN runs (`wan-r1..r4`, 16 runs) and `local-r2..r4` (12 runs) share the exact same split-unit SHA `e3436a9cf`. Both pre-split (`local-r1`) and split (`local-r2..4`) rows are shown separately in §3.4 alongside the 4-round pooled local metrics.

### 1.3 Declared vs Executed Counts & Validity Audit

- **Declared matrix**: 32 serial invocations — 4 rounds × 4 cells (`A`: `legacy/none`, `B`: `legacy/zstd`, `C`: `mux/none`, `D`: `mux/zstd`) × 2 networks (`local`, `--wan`), in Latin-square round order (`R1: A B D C`, `R2: B C A D`, `R3: C D B A`, `R4: D A C B`).
- **Executed & valid**: **32 / 32 runs valid (`100%`)**, `0` dropped trials, `0` selective reruns.
  - Per cell per network: `switch_same_session` = 80 trials, `switch_cross_session` = 80 trials, `switch_isolated` = 80 trials, `surface_echo_idle` = 120 trials, `surface_echo_under_flood` = 100 trials, `surfaces-1/4/9/16` focused echo = 320 trials per scale (1,280 trials total per cell per network), `flood_cat_20mb` = 4 runs, `flood_tui_5s` = 4 runs, `go_bench` = Round 1 (3 iterations × 5 benchmarks per cell per network).
- **Per-run integrity**: All 32 JSONs record `git_dirty: false`, `tmux_sha256: 5f4b3f91...`, exact requested→observed `relay` and `encoding` (`fallback: false`), `wan.observed.verified: true` (`100 ms RTT / 20 Mbit/s` port-scoped on all 16 WAN runs; `noqueue` clean on all 16 local runs and post-WAN `lo` checks), and `valid: true` (`failures: []`) on every `surfaces_scale` and `surfaces_stress` entry.

### 1.4 Detector Self-Verification Evidence

- **Unit tests** (`node --test scripts/bench-terminal-report.test.mjs`): **14 / 14 passed**, explicitly verifying `evaluateSurfaceHealth` catches `stalled`, `misrouted`, `blank`, `hidden`, and `overlap` tiles (plus prefix-safe marker matching `BENCH_SURF_01` vs `BENCH_SURF_10`) and `validateComparison` flags `surfaces_failure` and blocks mixing `echo_*` with `surface_echo_*`.
- **Live `SurfaceLayout` self-check** (`BENCH_SELF_CHECK_DETECTOR=1 --only surfaces`): Passed in `5.9 s` on a real 4-tile split:
  - Deliberately stalled neighbor (`tile 3` silent while `tiles 1, 2` emit 8 updates): `valid=false`, `failures=[{"kind":"stalled","tile_index":3,"leaf_id":"@4/tty","window_id":"@4","detail":"neighbor updates stalled: observed 0/8 (missing=8)"}]`.
  - Deliberately misrouted marker (`tile 1` renders `BENCH_SURF_02_READY`): `valid=false`, `failures=[{"kind":"misrouted","tile_index":1,"leaf_id":"@2/tty","window_id":"@2","detail":"observed foreign marker BENCH_SURF_02_READY from tile 2 (@3)"}]`.

### 1.5 Durable Artifact Paths

All raw evidence is preserved outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/261221-t0/`:
- **32 cell JSONs & logs**: `<net>-r<1..4>-<A|B|C|D>-<relay>-<enc>.{json,log}`
- **140 split-unit JSONs & logs** (28 split cells × 5 units `core`, `surfaces-{1,4,9,16}`): `units/<label>/<unit>.{json,log}`
- **Provenance & environment**: `commands.txt`, `env-metadata.txt`, `code-equivalence.txt`, `qdisc-pre-t0.txt`, `qdisc-post-all.txt`, `progress.jsonl`, `batch.log`, `aggregate-t0.json`
- **Pinned tmux build**: `tmux-build/tmux`, `tmux-build.log`, `tmux-sha256.txt`, `tmux-version.txt`, `tmux-features.txt`
- **Verification & self-check logs**: `detector-self-verification.{json,log}`, `reporter-unit-tests.log`, `lint.log`, `test-backend-race.log`, `test-frontend.log`, `build.log`
- **Separate T009 diagnostics**: `diagnostics/diag-local-{A,D}-switch-trace.{json,log}`, `diagnostics/diag-wan-{C,D}-flood.{json,log}`, `diagnostics/stages-{local-A,local-D,wan-C,wan-D}.{json,log}`, `diagnostics/xterm-16p-{wan-C,wan-D,local-A}.{json,log}`

---

## 2. Executive Scorecard (Frozen `D` vs `A`)

| Priority / Safeguard | Target Outcome | Local (`A` vs `D`) | WAN (`A` vs `D`) | T0 Verdict |
|---|---|---|---|---|
| 1. Typing (`surface_echo_idle_ms`) | Local `p50 ≤ 21 ms`, `p99 ≤ 40 ms` | `p50` `12.50` vs `14.60` ms · `p99` `54.98` vs `68.63` ms | `p50` `120.40` vs `114.55` ms · `p99` `191.51` vs `134.84` ms | **MISS** (`p50` pass, `p99 > 40 ms` on both `A` and `D`) |
| 2. Output under load (`flood_cat_20mb` + T2 `surface_echo_under_flood`) | Both nets: `≥5×` fewer WS bytes, `wall < A`, daemon CPU `≤20%`; T2 safeguard sibling echo `p99 ≤ A` | `16,551` vs `8,632` ms (`61.2×` fewer B, dcpu `9.7%`); sibling flood `p99` `322.73` vs **`568.50` ms** | `9,680` vs `8,883` ms (`37.5×` fewer B, dcpu `8.0%`, `R1` `10,765 > 9,942` ms); sibling flood `p50` `215.4` vs `277.3`, `p99` `833.1` vs `558.8` ms | **MISS** (Local sibling flood `p99` `568.5 > 322.7`; WAN `cat20` `zstd` adds `+3.4–5.9 s` vs uncompressed `C` `5,449 ms`) |
| 3. Simultaneous TTY surfaces (`surfaces` 4, 9, 16) | Both nets: CPU, cold open, focused echo `p99`, neighbor `p99 ≤ A`; `0` attach procs & PTY FDs; all live | `attach=0`, `fds=0`, `valid=true`; **MISSES** on idle/mixed CPU (`18.7/27.9%` vs `12.3/19.6%` @16p), echo `p99` (`212.7` vs `179.3` @16p), neighbor `p99` (`272.9` vs `79.9` ms @16p) | `attach=0`, `fds=0`, `valid=true`; `D` beats `A` on cold open & `9/16p` echo/neighbor `p99`; **MISSES** on idle/mixed CPU (`16.9/23.4%` vs `12.9/22.6%` @16p) & `4p` neighbor `p99` (`118.5` vs `97.8` ms) | **MISS** (Local `4/9/16p` CPU & latency regressions; WAN `idle/mixed` CPU & `4p` neighbor) |
| 4. Switching (`switch_cross_session_ms`) | Local `p50 < 15 ms` and strictly faster than `A` at `p50/p95/p99` | `65.30/87.02/104.62` vs `35.30/63.03/84.16` ms | `164.10/205.66/251.48` vs `116.80/129.20/144.17` ms | **MISS** (`D < A` at `p50/p95/p99`, but `p50 = 35.30 ms > 15 ms`) |
| Protect WAN switching (`switch_isolated_ms`) | `p95/p99 ≤ A`, `0` trials `>1 s` | `p95` `252.3` vs `216.9`, `p99` `378.9` vs `245.3` ms (`0 > 1s`) | `p95` `376.0` vs `276.8`, `p99` `399.2` vs `292.4` ms (`0 > 1s`) | **PASS** |
| Protect TUI redraws (`flood_tui_5s`) | `≥5×` fewer WS bytes & lower renderer CPU on both nets | `630.3` vs `52.9` KB (`11.9×`), CPU **`15.8%` vs `17.3%`** | `628.2` vs `51.6` KB (`12.2×`), CPU **`17.0%` vs `19.2%`** | **MISS** (bytes pass, renderer CPU higher on `D` on both nets) |

---

## 3. Pooled & Per-Run Scorecards

### 3.1 Core Workloads — Pooled Across 4 Rounds (Local & WAN)

*(Distributions pool all raw `trials_ms` per cell per network; scalar metrics report run medians `[min..max]`.)*

| Workload / Metric | Local A | Local B | Local C | Local D | WAN A | WAN B | WAN C | WAN D |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| `switch_same_session` p50 / p95 / p99 (ms) | 48.8 / 60.6 / 63.9 | 51.7 / 68.1 / 75.0 | 50.6 / 64.5 / 71.8 | 51.1 / 75.8 / 126.9 | 217.9 / 224.5 / 226.1 | 217.7 / 226.8 / 230.3 | 217.9 / 226.2 / 237.4 | 218.3 / 238.1 / 260.8 |
| `switch_same_session` max (ms) | 64.8 | 75.9 | 81.7 | 128.8 | 227.8 | 232.9 | 238.5 | 266.6 |
| `switch_cross_session` p50 / p95 / p99 (ms) | 65.3 / 87.0 / 104.6 | 67.2 / 90.8 / 102.2 | 36.5 / 79.4 / 116.2 | 35.3 / 63.0 / 84.2 | 164.1 / 205.7 / 251.5 | 158.8 / 180.6 / 193.7 | 116.7 / 121.3 / 123.2 | 116.8 / 129.2 / 144.2 |
| `switch_cross_session` max / >500 / >1s | 107.7 / 0 / 0 | 126.7 / 0 / 0 | 124.7 / 0 / 0 | 99.8 / 0 / 0 | 279.6 / 0 / 0 | 210.4 / 0 / 0 | 123.4 / 0 / 0 | 145.2 / 0 / 0 |
| `switch_isolated` p50 / p95 / p99 (ms) | 192.8 / 252.3 / 378.9 | 184.3 / 292.9 / 365.8 | 141.9 / 204.4 / 329.9 | 155.5 / 216.9 / 245.3 | 274.2 / 376.0 / 399.2 | 270.9 / 379.5 / 464.6 | 209.0 / 251.1 / 289.1 | 215.9 / 276.8 / 292.4 |
| `switch_isolated` max / >500 / >1s | 510.0 / 1 / 0 | 370.1 / 0 / 0 | 331.6 / 0 / 0 | 254.5 / 0 / 0 | 411.3 / 0 / 0 | 526.1 / 1 / 0 | 339.6 / 0 / 0 | 292.8 / 0 / 0 |
| `surface_echo_idle` p50 / p95 / p99 (ms) | 12.5 / 34.6 / 55.0 | 13.6 / 37.9 / 64.7 | 19.1 / 50.8 / 81.3 | 14.6 / 54.6 / 68.6 | 120.4 / 163.9 / 191.5 | 115.0 / 135.5 / 147.7 | 115.1 / 134.7 / 146.7 | 114.6 / 130.4 / 134.8 |
| `surface_echo_idle` max / >500 | 77.8 / 0 | 65.7 / 0 | 111.7 / 0 | 156.5 / 0 | 317.7 / 0 | 149.7 / 0 | 178.7 / 0 | 135.0 / 0 |
| `surface_echo_under_flood` p50 / p95 / p99 | 31.6 / 193.9 / 322.7 | 55.1 / 161.2 / 225.9 | 29.0 / 148.0 / 292.7 | 34.3 / 223.8 / 568.5 | 215.4 / 516.6 / 833.1 | 282.7 / 457.6 / 588.4 | 183.5 / 405.6 / 618.0 | 277.3 / 381.9 / 558.8 |
| `surface_echo_under_flood` max / >500 / >1s | 405.3 / 0 / 0 | 229.0 / 0 / 0 | 415.6 / 0 / 0 | 568.8 / 2 / 0 | 984.0 / 6 / 0 | 752.3 / 4 / 0 | 765.1 / 4 / 0 | 562.9 / 2 / 0 |
| `flood_cat_20mb` wall (ms) | 16,551 [14,554..17,700] | 15,959 [15,112..18,253] | 8,535 [7,975..9,800] | 8,632 [4,911..14,578] | 9,680 [9,258..16,433] | 15,604 [15,166..16,175] | 5,449 [5,163..6,533] | 8,883 [7,573..10,765] |
| `flood_cat_20mb` WS (KB) | 14,822 [12,560..16,962] | 467 [436..496] | 16,955 [16,940..16,973] | 242 [228..243] | 9,146 [8,530..11,465] | 455 [357..491] | 9,165 [8,902..9,557] | 244 [243..246] |
| `flood_cat_20mb` daemon CPU (%) | 16.4 | 16.3 | 8.6 | 9.7 | 14.0 | 17.2 | 6.6 | 8.0 |
| `flood_tui_5s` WS (KB) | 630.3 | 55.2 | 629.2 | 52.9 | 628.2 | 55.1 | 628.3 | 51.6 |
| `flood_tui_5s` renderer CPU (%) | 15.8 [14.8..15.9] | 15.9 [15.5..21.8] | 19.0 [17.8..21.5] | 17.3 [15.8..17.9] | 17.0 [16.1..17.6] | 16.7 [15.7..19.5] | 16.4 [16.2..24.5] | 19.2 [16.3..21.9] |

### 3.2 Fresh A–D Live TTY `surfaces` Baselines (1, 4, 9, 16 Real Split TTYs)

*(All counts `valid: true`, `missing_markers: 0`, `webgl_context_losses: 0`, WebGL active on `N/N` tiles. `attach_procs` & `pty_fds`: `N`/`N` on `A`/`B`, `0`/`0` on `C`/`D`.)*

| Scale | Metric | Local A | Local B | Local C | Local D | WAN A | WAN B | WAN C | WAN D |
|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| **1p** | Cold open (ms) | 1,125 | 1,128 | 1,168 | 1,098 | 1,299 | 1,293 | 1,303 | 1,440 |
| **1p** | Idle / Mixed CPU (%) | 5.8 / 9.7 | 6.1 / 9.5 | 7.9 / 11.6 | 7.5 / 11.4 | 6.5 / 11.1 | 6.6 / 9.7 | 7.7 / 11.0 | 9.3 / 13.1 |
| **1p** | Focused echo p50 / p99 (ms) | 27.3 / 34.1 | 28.8 / 39.4 | 30.8 / 35.7 | 30.3 / 35.6 | 112.7 / 151.4 | 111.8 / 127.5 | 112.7 / 125.5 | 110.8 / 145.8 |
| **4p** | Cold open (ms) | 1,572 | 1,610 | 1,643 | 1,711 | 2,678 | 2,052 | 1,877 | 1,833 |
| **4p** | Idle / Mixed CPU (%) | 7.5 / 13.4 | 7.3 / 13.5 | 10.0 / 16.0 | 12.8 / 18.3 | 8.6 / 14.1 | 7.3 / 13.4 | 10.3 / 15.8 | 10.4 / 16.8 |
| **4p** | Focused echo p50 / p99 (ms) | 24.5 / 57.6 | 25.6 / 57.1 | 28.1 / 60.2 | 26.6 / 102.2 | 120.0 / 277.6 | 115.3 / 213.4 | 114.8 / 184.8 | 117.3 / 245.5 |
| **4p** | Worst neighbor p99 (ms) | 51.6 [41..69] | 61.4 [60..63] | 62.2 [45..90] | 83.7 [54..115] | 97.8 [87..217] | 97.2 [87..168] | 89.8 [88..98] | 118.5 [93..145] |
| **9p** | Cold open (ms) | 2,162 | 1,970 | 1,824 | 2,509 | 2,801 | 2,654 | 2,285 | 2,633 |
| **9p** | Idle / Mixed CPU (%) | 10.1 / 15.4 | 9.8 / 15.5 | 13.1 / 19.3 | 17.0 / 22.2 | 10.5 / 17.6 | 9.9 / 16.6 | 13.0 / 18.6 | 13.6 / 18.5 |
| **9p** | Focused echo p50 / p99 (ms) | 26.6 / 85.8 | 25.0 / 92.9 | 25.9 / 165.4 | 25.8 / 182.1 | 135.1 / 336.1 | 133.3 / 246.9 | 126.2 / 258.5 | 123.6 / 277.4 |
| **9p** | Worst neighbor p99 (ms) | 65.4 [58..133] | 60.8 [59..66] | 63.3 [40..272] | 193.1 [56..221] | 214.1 [88..376] | 121.2 [87..185] | 108.6 [92..323] | 103.2 [97..239] |
| **16p** | Cold open (ms) | 3,754 | 2,855 | 2,456 | 3,471 | 4,529 | 4,139 | 2,858 | 2,690 |
| **16p** | Idle / Mixed CPU (%) | 12.3 / 19.6 | 12.6 / 20.0 | 17.4 / 23.9 | 18.7 / 27.9 | 12.9 / 22.6 | 11.6 / 22.3 | 17.3 / 23.8 | 16.9 / 23.4 |
| **16p** | Focused echo p50 / p99 (ms) | 23.3 / 179.3 | 23.4 / 104.5 | 24.6 / 175.1 | 30.1 / 212.7 | 156.0 / 393.5 | 148.7 / 412.2 | 139.3 / 299.0 | 133.1 / 308.5 |
| **16p** | Worst neighbor p99 (ms) | 79.9 [71..368] | 77.4 [64..115] | 118.0 [76..603] | 272.9 [79..959] | 188.4 [125..473] | 220.9 [127..334] | 145.5 [115..357] | 146.9 [122..240] |

### 3.3 Separate `surfaces_stress` Tables (One Flooding Neighbor & All Redrawing)

| Stress Case | Scale | Metric | Local A | Local B | Local C | Local D | WAN A | WAN B | WAN C | WAN D |
|---|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Flooding neighbor | **4p** | Echo p99 / Neighbor p99 / CPU | 194.2 / 119.9 / 19.0% | 103.2 / 135.5 / 18.8% | 280.2 / 139.6 / 21.6% | 208.1 / 355.9 / 22.2% | 357.4 / 225.8 / 18.3% | 409.1 / 183.0 / 18.8% | 254.3 / 168.6 / 20.1% | 302.5 / 197.4 / 20.9% |
| Flooding neighbor | **9p** | Echo p99 / Neighbor p99 / CPU | 173.1 / 97.1 / 26.0% | 73.5 / 80.5 / 24.7% | 91.8 / 89.6 / 25.4% | 215.1 / 238.5 / 29.3% | 354.0 / 198.5 / 25.6% | 228.5 / 182.9 / 25.9% | 298.0 / 121.9 / 25.6% | 390.2 / 124.8 / 27.1% |
| Flooding neighbor | **16p** | Echo p99 / Neighbor p99 / CPU | 125.5 / 103.4 / 29.4% | 117.7 / 106.3 / 29.9% | 112.6 / 109.1 / 31.3% | 156.6 / 260.4 / 34.0% | 313.6 / 223.7 / 30.0% | 662.1 / 185.1 / 29.8% | 266.4 / 187.2 / 31.9% | 279.0 / 159.4 / 31.1% |
| All redraw (300f) | **1p** | Wall / CPU / rAF p99 | 5,073 / 15.0% / 122 | 5,047 / 13.7% / 92 | 5,073 / 15.3% / 100 | 5,168 / 14.1% / 148 | 5,147 / 14.1% / 155 | 5,194 / 14.5% / 152 | 5,070 / 14.8% / 92 | 5,122 / 13.7% / 117 |
| All redraw (300f) | **4p** | Wall / CPU / rAF p99 | 5,125 / 17.3% / 154 | 5,081 / 18.5% / 137 | 5,124 / 17.8% / 154 | 5,288 / 20.6% / 358 | 5,278 / 17.2% / 205 | 5,147 / 18.8% / 146 | 5,229 / 17.1% / 162 | 5,332 / 19.1% / 197 |
| All redraw (300f) | **9p** | Wall / CPU / rAF p99 | 5,102 / 27.2% / 172 | 5,139 / 29.3% / 194 | 5,191 / 26.3% / 190 | 5,297 / 30.9% / 252 | 5,227 / 27.2% / 222 | 5,273 / 27.7% / 205 | 5,265 / 27.6% / 201 | 5,211 / 28.9% / 175 |
| All redraw (300f) | **16p** | Wall / CPU / rAF p99 | 5,251 / 39.4% / 312 | 5,198 / 45.0% / 272 | 5,193 / 38.5% / 272 | 5,421 / 46.0% / 398 | 5,390 / 39.2% / 336 | 5,418 / 47.9% / 455 | 5,327 / 39.2% / 285 | 5,263 / 44.2% / 257 |

### 3.4 Pre-Split (`f4520e7c4`) vs Split (`e3436a9cf`) & Per-Run Summary (All 32 Runs)

| Run Label | Fixture SHA | Switch Cross p50/p99 | S-Echo Idle p50/p99 | S-Echo Flood p99 | Cat 20MB (ms / KB) | TUI CPU (%) | 16p Open / IdleCPU / MixCPU / Echo99 / Nb99 |
|---|---|---:|---:|---:|---:|---:|---|
| `local-r1-A` | `f4520e7c4` | 59.7 / 88.4 | 13.2 / 38.3 | 187.5 | 16,733 / 15,883 | 15.6 | 3,889 / 11.6% / 19.8% / 98.4 / 73.3 |
| `local-r1-B` | `f4520e7c4` | 67.4 / 83.6 | 13.0 / 28.3 | 152.8 | 15,112 / 466 | 15.7 | 4,011 / 8.9% / 20.1% / 81.9 / 64.2 |
| `local-r1-D` | `f4520e7c4` | 35.2 / 60.6 | 14.2 / 33.4 | 140.8 | 9,816 / 243 | 17.1 | 2,259 / 14.5% / 24.2% / 105.4 / 78.9 |
| `local-r1-C` | `f4520e7c4` | 33.4 / 59.8 | 14.1 / 47.3 | 257.0 | 8,181 / 16,973 | 17.8 | 2,388 / 18.0% / 23.9% / 80.2 / 90.7 |
| `local-r2-B` | `e3436a9cf` | 63.5 / 92.7 | 12.9 / 33.1 | 212.6 | 15,503 / 436 | 15.5 | 2,782 / 13.1% / 19.4% / 79.7 / 78.0 |
| `local-r2-C` | `e3436a9cf` | 37.0 / 64.1 | 14.4 / 33.7 | 153.4 | 7,975 / 16,946 | 19.1 | 2,523 / 16.9% / 23.9% / 103.7 / 145.4 |
| `local-r2-A` | `e3436a9cf` | 63.7 / 86.5 | 12.8 / 33.1 | 180.1 | 14,554 / 13,760 | 14.8 | 2,647 / 12.5% / 19.4% / 96.1 / 71.2 |
| `local-r2-D` | `e3436a9cf` | 32.6 / 46.9 | 16.3 / 58.1 | 162.8 | 4,911 / 228 | 17.4 | 3,825 / 18.9% / 28.2% / 152.3 / 276.4 |
| `local-r3-C` | `e3436a9cf` | 58.0 / 122.7 | 30.1 / 103.5 | 364.4 | 9,800 / 16,965 | 18.8 | 2,822 / 24.7% / 28.8% / 334.4 / 602.5 |
| `local-r3-D` | `e3436a9cf` | 44.6 / 96.0 | 23.9 / 131.2 | 568.7 | 14,578 / 242 | 17.9 | 4,432 / 21.2% / 29.9% / 359.0 / 958.6 |
| `local-r3-B` | `e3436a9cf` | 74.2 / 120.8 | 15.5 / 65.7 | 196.5 | 18,253 / 467 | 21.8 | 2,533 / 12.9% / 22.1% / 125.1 / 76.8 |
| `local-r3-A` | `e3436a9cf` | 71.1 / 107.0 | 12.8 / 46.1 | 66.6 | 17,700 / 16,962 | 15.9 | 3,619 / 12.2% / 19.5% / 106.1 / 86.6 |
| `local-r4-D` | `e3436a9cf` | 31.8 / 50.9 | 12.6 / 36.5 | 155.7 | 7,447 / 242 | 15.8 | 3,116 / 18.5% / 27.6% / 161.0 / 269.5 |
| `local-r4-A` | `e3436a9cf` | 69.7 / 83.9 | 12.0 / 71.6 | 385.3 | 16,370 / 12,560 | 15.9 | 4,303 / 14.8% / 23.9% / 194.6 / 368.2 |
| `local-r4-C` | `e3436a9cf` | 34.3 / 48.4 | 18.5 / 65.0 | 123.8 | 8,889 / 16,940 | 21.5 | 2,338 / 15.7% / 23.2% / 79.3 / 76.0 |
| `local-r4-B` | `e3436a9cf` | 65.3 / 91.7 | 12.6 / 33.9 | 208.1 | 16,416 / 496 | 16.1 | 2,928 / 12.2% / 19.8% / 145.8 / 114.8 |
| `wan-r1-A` | `e3436a9cf` | 163.4 / 170.2 | 130.9 / 185.1 | 494.6 | 9,942 / 9,447 | 16.8 | 4,743 / 14.5% / 24.7% / 368.1 / 237.5 |
| `wan-r1-B` | `e3436a9cf` | 166.0 / 206.4 | 114.2 / 147.0 | 712.6 | 15,783 / 357 | 19.5 | 3,761 / 13.9% / 23.9% / 404.9 / 333.8 |
| `wan-r1-D` | `e3436a9cf` | 121.2 / 144.0 | 114.8 / 133.9 | 561.9 | 10,765 / 243 | 19.6 | 2,812 / 17.2% / 23.5% / 224.2 / 122.0 |
| `wan-r1-C` | `e3436a9cf` | 116.9 / 120.5 | 115.4 / 135.2 | 294.0 | 5,266 / 8,902 | 16.2 | 2,927 / 17.2% / 23.4% / 207.2 / 134.1 |
| `wan-r2-B` | `e3436a9cf` | 155.9 / 177.3 | 116.7 / 138.5 | 308.9 | 15,166 / 491 | 15.7 | 4,545 / 11.5% / 23.7% / 450.1 / 309.7 |
| `wan-r2-C` | `e3436a9cf` | 118.2 / 123.4 | 114.2 / 134.4 | 729.4 | 6,533 / 9,058 | 24.5 | 3,015 / 19.5% / 25.7% / 399.2 / 356.8 |
| `wan-r2-A` | `e3436a9cf` | 162.8 / 182.9 | 116.1 / 147.2 | 440.5 | 9,417 / 8,844 | 17.2 | 3,844 / 11.8% / 20.3% / 196.8 / 139.4 |
| `wan-r2-D` | `e3436a9cf` | 114.1 / 141.8 | 111.8 / 126.2 | 335.3 | 7,573 / 246 | 16.3 | 2,568 / 16.4% / 22.9% / 210.1 / 152.2 |
| `wan-r3-C` | `e3436a9cf` | 114.5 / 119.9 | 116.0 / 131.1 | 276.1 | 5,163 / 9,273 | 16.4 | 2,788 / 17.1% / 23.2% / 214.9 / 115.1 |
| `wan-r3-D` | `e3436a9cf` | 116.7 / 125.0 | 112.9 / 133.9 | 372.2 | 9,759 / 243 | 21.9 | 2,546 / 16.7% / 23.2% / 201.9 / 141.5 |
| `wan-r3-B` | `e3436a9cf` | 155.8 / 162.2 | 115.4 / 144.9 | 310.1 | 16,175 / 469 | 17.3 | 3,867 / 11.7% / 19.3% / 199.9 / 132.1 |
| `wan-r3-A` | `e3436a9cf` | 160.4 / 190.0 | 118.5 / 137.6 | 300.7 | 9,258 / 8,530 | 17.6 | 4,315 / 10.9% / 20.5% / 205.0 / 124.7 |
| `wan-r4-D` | `e3436a9cf` | 117.7 / 127.7 | 116.2 / 134.6 | 326.2 | 8,007 / 244 | 18.8 | 3,167 / 20.6% / 26.9% / 402.5 / 239.8 |
| `wan-r4-A` | `e3436a9cf` | 174.5 / 272.8 | 128.3 / 281.5 | 947.4 | 16,433 / 11,465 | 16.1 | 4,946 / 14.0% / 26.3% / 436.6 / 473.1 |
| `wan-r4-C` | `e3436a9cf` | 114.8 / 119.9 | 115.4 / 169.5 | 323.9 | 5,631 / 9,557 | 16.4 | 2,711 / 17.3% / 24.1% / 298.6 / 157.0 |
| `wan-r4-B` | `e3436a9cf` | 163.4 / 185.7 | 114.4 / 135.3 | 439.1 | 15,424 / 442 | 16.1 | 4,411 / 10.9% / 20.8% / 269.6 / 127.2 |

*(Go microbenchmarks from Round 1: `BenchmarkFetchSessions.../After_GlobalCmdPipe` ~6.6–7.8 ms / 458 allocs, `BenchmarkFrameEncodeDecode` ~4.2–8.4 µs / 3 allocs, `BenchmarkMuxDataThroughput` ~23.3–46.6 µs / 8 allocs across A–D.)*

---

## 4. 2×2 Factor Decomposition & Round-by-Round Paired Diffs

| Metric | Net | `mux` (`A→C`) | `mux` (`B→D`) | `zstd` (`A→B`) | `zstd` (`C→D`) | Interaction | Attribution |
|---|---|---:|---:|---:|---:|---:|---|
| `switch_cross` p50 (ms) | Local | **-28.80** | **-31.90** | +1.90 | -1.20 | -3.10 | Pure `mux` win (`OP_SWITCH` eliminates fork), still >15 ms |
| `switch_cross` p50 (ms) | WAN | **-47.40** | **-41.95** | -5.35 | +0.10 | +5.45 | Pure `mux` win |
| `secho_idle` p99 (ms) | Local | **+26.32** | +3.94 | +9.71 | -12.66 | -22.37 | `mux` adds `>40 ms` outliers (`17/120` C, `10/120` D vs `5/120` A) |
| `secho_flood` p99 (ms) | Local | -29.99 | **+342.57** | -96.80 | **+275.76** | **+372.56** | Strong `mux × zstd` interaction (R3 spike) |
| `cat20` wall (ms) | WAN | **-4,231** | **-6,721** | **+5,924** | **+3,434** | -2,490 | `mux` cuts time 44%; **`zstd` adds +3.4 to +5.9 s** on both relays |
| `tui_cpu` (%) | Local | **+3.20** | +1.35 | +0.15 | -1.70 | -1.85 | Noise-sensitive / inconsistent across rounds (`R1–R4` sign flips) — **inconclusive** |
| `tui_cpu` (%) | WAN | -0.60 | **+2.50** | -0.30 | **+2.80** | +3.10 | Noise-sensitive (`R2` C=24.5% vs D=16.3%; `R3` C=16.4% vs D=21.9%) — **inconclusive / miss** |
| `16p` idle CPU (%) | Local | **+5.10** | **+6.15** | +0.20 | +1.25 | +1.05 | `mux` (`C`/`D`) consistently +4.4 to +6.2 pp higher on both nets |
| `16p` mixed CPU (%) | Local | **+4.25** | **+7.95** | +0.30 | **+4.00** | +3.70 | Both `mux` and `mux×zstd` raise local 16p mixed CPU |
| `16p` neighbor p99 (ms) | Local | **+38.13** | **+195.53** | -2.52 | **+154.89** | **+157.41** | Strong `mux × zstd` interaction (driven by R2/R3/R4 16KB bursts) |
| `16p` neighbor p99 (ms) | WAN | **-42.92** | **-74.03** | +32.47 | +1.36 | -31.11 | On WAN `mux` helps (`146 ms` vs `188–221 ms`) |

**Paired round variation flag**: `flood_tui_5s` renderer CPU varies strongly across rounds (`local B` 15.5–21.8%, `local C` 17.8–21.5%, `wan C` 16.2–24.5%, `wan D` 16.3–21.9%); `D` wins only in `wan R2` (`16.3` vs `17.2%`) and `local R4` (`15.8` vs `15.9%`), losing 6 of 8 rounds — flagged **inconclusive / regressed**.

---

## 5. Per-Miss Attribution Table (First Delayed Stage & Reproducible Evidence)

| Missed Target | Frequency | First Stage Showing Delay | Reproducible Evidence & Evidence Against Alternatives | Smallest Reproducer | Proposed Fix & Owning Repo |
|---|---|---|---|---|---|
| **Priority 4: Local `switch_cross_session` p50 < 15 ms** (`D = 35.3 ms`) | 4/4 local rounds (`31.8–44.6 ms`) | **Frontend route commit & terminal registration (`20 ms` deferred navigate + React commit)** (`route_update` at `24.7–36.9 ms` + `13 ms` rAF = `38–50 ms`) | `--trace-switch` (`diag-local-D`): `click: 0.0` → `stream_switch_send: 0.1` → `backend_switch_done: 3.0` → `xterm_write_complete: 7.7 ms p50`! **Rules out tmux/backend/mux**: data-plane switch + xterm write ALREADY finishes in **7.7 ms**; `app.tsx:4077` `setTimeout(finishEagerRoute, 20)` + `TerminalClient` waiting for `route_update` (`24.7–36.9 ms`) to register `window.__rkTerminals[target]` accounts for **`27–33 ms` (`raf_wait_ms` p50 `33.55 ms`)** | `--only switch --trace-switch --relay mux --enc zstd` | Call `onFirstPaintComplete` synchronously before/at `xterm_write_complete` (or lift `20 ms` timer when eager write completes) & remove redundant route wait — **`shllai/hexokit`** |
| **Priority 1: Local `surface_echo_idle` p99 ≤ 40 ms** (`D = 68.6 ms`, `A = 55.0 ms`) | `D` 10/120 >40 ms (2/4 rounds: `r2`, `r3`); `C` 17/120; `A` 5/120 | **Two distinct stages**: (1) **`mux` `server_client_loop` pacing (`network` p99 `48.8–91.2 ms` at `gap=15–25 ms`)**; (2) **Browser rAF/xterm render tail (`render` p99 `46–50 ms`)** | Gap sweep (`stages-local-D`): at `gap=100 ms` (truly idle), `D` `network p99 = 5.47 ms`, `full p99 = 30.77 ms` (**0/20 >40 ms!**). At `gap=15/16/25 ms` after `Enter`, `D` `network p99` jumps to `91.2 / 58.2 / 48.8 ms` (vs `A` `10.6 ms` at `25 ms`), because `stream_mux_schedule_flush` (`stream-mux.c:920`) only flushes `<4096 B` immediately when `>= 16384 B` and otherwise defers to `server_client_loop()`. Meanwhile `render p99` is `46–48 ms` on both `A` and `D` at `gap=25 ms` (rules out `zstd` as sole cause; `A` has `0` zstd) | `surface-echo` or `diag-stages` (`gap=15/16/25 ms`) | Bounded interactive fast-flush for small (`≤256 B`) `tty.out` writes in `stream-mux.c` + verify rAF/xterm scheduling after `Enter` — **`shllai/tmux`** & **`shllai/hexokit`** |
| **Priority 2: WAN `flood_cat_20mb` (`zstd` +3.4–5.9 s slowdown) & Local `surface_echo_under_flood` p99** (`D = 568.5 ms`) | 4/4 WAN rounds (`C` 5.4 s vs `D` 8.9 s; `A` 9.7 s vs `B` 15.6 s); `local-r3-D` `568.7 ms` | **Browser `xterm.js` `WriteBuffer` backlog (`17.23 MB` uncompressed delivered vs `9.1–12.9 MB` on `none`)** | `xterm-16p-wan-D` vs `wan-C`: on `wan-D`, `producer_ms = 3,476 ms`, `last_ws_rel_ms = 4,099 ms`, Go `zstd encode = 104.6 ms`, JS `fzstd decode = 175.3 ms` (`2,080` frames, `234 KB` wire → `17.23 MB` decoded), and **`xterm_cb_rel_ms = 9,090 ms`** (`5.0 s` inside `xterm.js`!). **Rules out Go zstd CPU (`0.10 s`), JS `fzstd` CPU (`0.18 s`), and WAN wire bandwidth (`0.10 s`)**: compression removes TCP backpressure so `tmux` sends all `17.2 MB` instead of discarding scrolled-off intermediate lines (`12.9 MB` on `C`), overloading `xterm.js` and starving `rAF` (causing `local-r3-D` `surface_echo_under_flood` `568.7 ms`) | `--only flood --wan --relay mux --enc zstd` vs `none` | Coalesce / bound `WriteBuffer` slices + allow tmux dirty-screen/scroll-region skipping under client backlog without dropping final grid; yield between `xterm.write` slices so keystrokes/neighbors aren't starved — **`shllai/hexokit`** & **`shllai/tmux`** |
| **Priority 3: Local `surfaces` 4/9/16p CPU, echo p99 & neighbor p99 (`D` `272.9 ms` vs `A` `79.9 ms` @16p)** | 3/4 local rounds (`r2, r3, r4`); 4/4 rounds on idle CPU (`17–19%` vs `12%`) | **(1) Idle CPU**: extra initial `Layout/RecalcStyle` + Fit/Resize settle (`11–17` vs `3` in `idle16p` diag) + `cursorBlink` on 16 WebGL canvases; **(2) Neighbor p99**: `mux` `16 KB` chunk bursts + main-thread `xterm.write`/WebGL contention (`rAF p99` `398 ms` on `D` vs `312 ms` on `A`)** | `idle16p` diag (`1000 ms` settle vs `500 ms` in scored runs): `wan-D` idle CPU dropped from `16.9%` to `11.5%` (below `local-A` `15.8%`), showing `500 ms` post-open layout/style settle (`11–17` layouts vs `3`) leaked into the idle window; meanwhile `B` (`legacy+zstd`) kept `16p` neighbor p99 at `77.4 ms` while `C` (`118.0 ms`) and `D` (`272.9 ms`) regressed under `mux` `16 KB` bursts + `zstd` (`all_redraw` `rAF p99` `358/398 ms` on `D`) | `--only surfaces-16 --relay mux --enc zstd` | Gate unchanged `ResizeObserver`/`fit()` layout churn, optimize idle `cursorBlink` / WebGL scheduling, and slice browser work per frame across N streams — **`shllai/hexokit`** |
| **Protect TUI: `flood_tui_5s` renderer CPU (`D` `17.3%/19.2%` vs `A` `15.8%/17.0%`)** | 6/8 rounds (noisy: `15.8–21.9%`) | **Browser main thread (`fzstd` + `16 KB` mux burst scheduling + WebGL redraws)** | `zstd` cuts wire bytes `12×` (`630 → 52 KB`), but `fzstd` decompression + `mux` `16 KB` frame coalescing leaves renderer CPU `~1.5–2.2 pp` higher than `A` (with high inter-round variance) | `--only flood --relay mux --enc zstd` vs `legacy/none` | Batch/slice `fzstd` + `xterm.write` per rAF and verify across ≥4 paired rounds — **`shllai/hexokit`** |

---

## 6. Ranked Actionable T1–T4 Action Plan

1. **Rank 1 — T1 (`shllai/tmux` + `shllai/hexokit`): Restore Interactive Echo (`p99 ≤ 40 ms`)**
   - **Scope**: (a) `shllai/tmux` `stream-mux.c`: add a bounded interactive fast-flush path for small `tty.out` writes (`≤ 256 B`, e.g., when not `TTY_SYNCING` and no flood backlog) so `Enter + 15–25 ms + key` never waits on `server_client_loop` pacing; (b) `shllai/hexokit` `terminal-client.tsx`: trace/eliminate `render p99` `46–48 ms` post-`Enter` rAF stall.
   - **Regression tests & controls**: `sh tests/hexokit-features.sh`, `sh tests/stream-mux.sh` (`--enable-debug --enable-asan`), direct 0/15/16/17/25/100 ms gap-sweep timing & ordering tests (no duplicated/reordered bytes); retest `surface-echo` (idle + under flood), `surfaces-4/16`, WAN `switch`, and `flood_tui_5s`.
   - **Blockers / uncertainties**: Must not bypass `TTY_SYNCING` synchronized frames or starve concurrent bulk streams.

2. **Rank 2 — T2 (`shllai/hexokit` + `shllai/tmux`): Keep Typing & Bulk Output Responsive Under `zstd`**
   - **Scope**: Fix the root cause of `zstd` dumping `17.2 MB` unfiltered into `xterm.js` `WriteBuffer` (`5–9 s` main-thread stall on WAN `cat 20MB` and `568.5 ms` `surface-echo` flood p99): bound in-flight `xterm` `WriteBuffer` backlog (via `terminal.write` callback backpressure / `AckBytes` gating on **xterm write completion** rather than WS send!) so `tmux` `TTY_BLOCK` / scroll-skipping engages identically to uncompressed `none`, AND yield/slice browser decode+write work so focused keystrokes and neighbors stay unblocked.
   - **Regression tests & controls**: Go `terminals_ws_test.go` + `tmuxmux` credit-backpressure tests verifying final grid/cursor/ordering/zero data loss; retest `flood_cat_20mb` (Local & WAN), `surface-echo` under flood, `flood_tui_5s`, and `surfaces-4/9/16` flooding-neighbor stress.
   - **Blockers / uncertainties**: Gating `AckBytes` on `terminal.write` callback must ensure `STREAM_MUX_DEFAULT_CREDIT` (`64 KB`) doesn't stall WAN throughput by forcing 100 ms RTT credit waits (`64 KB / 100 ms = 5.1 Mbit/s < 20 Mbit/s`! May need larger initial credit window e.g. `256–512 KB` tuned to BDP while keeping backpressure bounded).

3. **Rank 3 — T3 (`shllai/hexokit`): Scale 4/9/16 Live TTY Surfaces (`CPU`, `echo p99`, `neighbor p99 ≤ A`)**
   - **Scope**: (a) Skip redundant `FitAddon`/`ResizeObserver` geometry passes and settle layout churn in `SurfaceLayout`/`TerminalClient` (investigate `11–17` idle layouts vs `3`); (b) slice per-frame `xterm.write` work across streams (`≤ 1–2 ms` budget per frame, prioritizing focused stream input/echo while serving every visible neighbor every frame); (c) reduce idle `cursorBlink` / WebGL overhead at 9/16 surfaces without hiding/pausing live tiles.
   - **Regression tests & controls**: `surfaces-{1,4,9,16}` (idle, mixed, flooding-neighbor, all-redraw) on both Local & WAN, verifying `valid: true`, `0` missing markers, `0` WebGL losses, plus `surface-echo` and `switch`.
   - **Blockers / uncertainties**: Chromium's 16-context WebGL cap sits right at `16p` (`0` losses on headless Chromium, real desktop/mobile GPUs must still be tested in T5).

4. **Rank 4 — T4 (`shllai/hexokit`): Cut Local Cross-Session `switch_cross_session_ms` Below `15 ms` (`35.3 → <15 ms`)**
   - **Scope**: In `app.tsx` / `terminal-client.tsx`, eliminate the `20–36 ms` wait between `xterm_write_complete` (`7.7 ms p50`) and `route_update` (`24.7–36.9 ms` caused by `setTimeout(finishEagerRoute, 20)` + TanStack Router transition + `window.__rkTerminals` re-keying), so the target buffer and `route_update` commit on the very first animation frame after `7.7 ms` write completion.
   - **Regression tests & controls**: `switch-selection-reversal.spec.ts`, rapid `A→B→A`, borrowed/isolated tiles, `--only switch --trace-switch` on Local & WAN (`0` stale reversals, `0` >1 s WAN trials).
   - **Blockers / uncertainties**: Display 60 Hz (`16.67 ms`) rAF quantization means `7.7 ms` write completion + `0..16.7 ms` rAF wait averages `~16 ms` unless `route_update` commits synchronously before the first rAF tick (`p50 ~8–15 ms`).
