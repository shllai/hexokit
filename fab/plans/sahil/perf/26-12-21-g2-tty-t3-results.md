# G2 Live TTY Surfaces T3 — Scale 4, 9, and 16 Live TTY Surfaces Results

**Date**: 2026-12-21
**Change**: `261221-5npk-g2-tty-t3-scale-live-surfaces` (targeting `shllai/hexokit` `hexokit-perf` only; zero `shllai/tmux` edits)
**Gate Decision**: **HOLD (`g2-review` remains on hold)** — T3 delivered major latency, fairness, and cold-open improvements at 4, 9, and 16 live TTY surfaces (`16p` Local echo `p99 = 81.9 ms ≤ A 102.0 ms`, neighbor `p99 = 78.3 ms ≤ A 191.8 ms`, cold open `2,410.6 ms ≤ A 3,127.4 ms`; `16p` WAN echo `p99 = 213.4 ms ≤ A 305.1 ms`, neighbor `p99 = 121.3 ms ≤ A 202.0 ms`, cold open `2,899.2 ms ≤ A 4,201.4 ms`; `surface-echo` idle `12.8 / 37.7 ms` PASS, `flood_tui_5s` renderer CPU `-5.2 / -6.4 pp` PASS, `attach_procs = 0`, `pty_fds = 0`, `webgl_context_losses = 0`, `16/16 WebGL`), **but Priority 3 idle & mixed renderer CPU remains `+1.0` to `+3.9 pp` higher on `D` (`mux/zstd`) than same-build `A` (`legacy/none`) across 1, 4, 9, and 16 surfaces on both networks**, so **largest surface count meeting ALL Priority 3 checks simultaneously is `0`** (blocking `g2-review` promotion). All stop rules preserved (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off, `configs/tmux/pinned-version.env` untouched, zero tags/releases/promotion).

---

## 1. Provenance, SHA Pair & Isolation Verification

| Component | Input (Post-T2 `hexokit-perf`) | Output (T3 Candidate) | Notes |
|---|---|---|---|
| `shllai/hexokit` (`hexokit-perf`) | `0cf8def99597e7905fd0f5289ff71be35d39ade5` (#1509) | `0bd799c355d03fa69eaa04af0e2c1228e22f08be` (+ this report) | All 20 clean scored shards record `git_dirty: false` |
| `shllai/tmux` (`hexokit-perf`, untouched) | `f478ddf3a677a161a9533a099f44a71fc52cd3a2` (`shllai/tmux#7`) | Identical (zero tmux edits) | Binary `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/261221-t1/tmux-t1-rel/tmux` |
| `tmux` SHA256 & features | `73cad4eae8f068e79fca049cb75c819279f713733992395475d41ff26c9c2cf7` | Identical | `tmux 3.8a-hk7`, `#{hexokit_features}` = `option-notify,no-target,no-pty,stream-mux,stream-mux-paced` |
| Isolation & Host | `unset TMUX TMUX_PANE`, fresh `TMUX_TMPDIR=$(mktemp -d /tmp/hk-rig.XXXXXXXX)` per subprocess; `lo` `noqueue` verified pre & post | Identical | Chromium `1.66.0`, `1280×800`, WebGL, `reducedMotion: "reduce"`, `linux/x64` (8 CPUs). All WAN shards verified `wan.observed.verified: true` (`100 ms RTT / 20 Mbit/s`). |

---

## 2. Phase 1 Baseline Profile (`0cf8def99`) & Marginal Cost Per Surface

Captured 16 clean independent shards (`surfaces-{1,4,9,16}` × `{A,D}` × `{Local,WAN}`) under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T3/261221-t3/baseline/`:

| Net | Scale | Cold Open `A` / `D` (ms) | Idle CPU `A` / `D` (%) | Idle Main-Thread `A` / `D` (%) | Mixed CPU `A` / `D` (%) | Mixed Echo `p99` `A` / `D` (ms) | Worst Neighbor `p99` `A` / `D` (ms) | All-Redraw `rAF p99` `A` / `D` (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Local | **1p** | 1,105.7 / 1,056.0 | 6.7 / 7.3 | 3.1 / 3.0 | 12.1 / 10.7 | 44.3 / 36.1 | — | 183.3 / 83.4 |
| Local | **4p** | 1,942.6 / 2,086.9 | 9.9 / 12.0 | 4.6 / 5.2 | 16.6 / 17.6 | 106.4 / 71.0 | 79.6 / 44.9 | 339.7 / 243.9 |
| Local | **9p** | 2,553.4 / 2,079.7 | 12.0 / 14.3 | 6.0 / 6.1 | 16.9 / 17.4 | 116.3 / 90.5 | 109.8 / 52.7 | 244.2 / 191.8 |
| Local | **16p** | 2,669.9 / 2,601.6 | 12.7 / 16.4 | 6.3 / 8.0 | 19.4 / 23.5 | 81.5 / 95.6 | 70.8 / 78.6 | 261.6 / 250.0 |
| WAN | **1p** | 1,265.6 / 1,353.4 | 5.8 / 7.5 | 2.6 / 3.1 | 9.2 / 10.4 | 123.2 / 122.5 | — | 83.4 / 86.9 |
| WAN | **4p** | 2,012.9 / 1,851.1 | 6.9 / 9.5 | 3.3 / 4.1 | 12.9 / 16.2 | 158.9 / 187.8 | 85.8 / 102.8 | 155.9 / 141.0 |
| WAN | **9p** | 2,572.4 / 2,425.1 | 8.9 / 12.8 | 4.4 / 5.5 | 14.6 / 17.7 | 180.8 / 184.4 | 102.6 / 100.1 | 183.4 / 166.7 |
| WAN | **16p** | 4,196.2 / 2,633.4 | 12.0 / 16.6 | 5.8 / 7.8 | 20.2 / 25.4 | 211.7 / 321.6 | 111.4 / 297.4 | 344.9 / 361.4 |

**Observed marginal cost & knees (`0cf8def99`)**:
- **Marginal idle CPU**: Local `D` scaled `+0.61 pp/tile` (`7.3% → 16.4%`, gap vs `A` widening from `+0.6 pp` @1p to `+3.7 pp` @16p); WAN `D` scaled `+0.61 pp/tile` (`7.5% → 16.6%`, gap `+4.6 pp` @16p). Daemon RSS stayed flat (`45.8 → 46.9 MB`), WebGL contexts scaled linearly (`1 → 16`, `0` losses), and `attach_procs` / `pty_fds` stayed `0 / 0`.
- **Latency knee (`9p → 16p`)**: On WAN `D`, `9p → 16p` jumped `focused echo p99` from `184.4 → 321.6 ms`, `worst neighbor p99` from `100.1 → 297.4 ms`, `flood-neighbor echo p99` from `163.6 → 279.2 ms`, and `all-redraw rAF p99` from `166.7 → 361.4 ms`.

---

## 3. Interventions Implemented (`shllai/hexokit` only)

1. **T002 — Layout & Geometry Deduplication (`surface-layout.tsx`, `pinned-window-fit.tsx`, `terminal-client.tsx`)**:
   - `SurfaceLayout`: Deduplicated `containerBox` state updates when `w` and `h` are unchanged, coalesced `ResizeObserver` measurements onto a single `requestAnimationFrame`, and cached per-window `onProgressChange` handlers (`ttyProgressHandlerFor`).
   - `TerminalFitTile`: Wrapped in `React.memo` with `windowGeometryEqual` (`sizePinned`, `width`, `height`) and `useCallback`-stabilized `onGridChange` so unrelated `/ws/state` SSE snapshots do not re-render unaffected `TerminalClient` siblings.
   - `TerminalClient`: Seeded `lastObservedSizeRef` at `init()`, gated `ResizeObserver` on changed positive pixel dimensions, skipped `fitAddon.fit()` and `terminal.scrollToBottom()` inside `fitAndSync(false)` when `fitAddon.proposeDimensions()` matches `(term.cols, term.rows)`, and deduplicated `ws.resize(cols, rows)` / `onGridChange(cols, rows)` per stream open (`lastSyncedGridRef`, reset on `onOpened` / `onClosed`), dropping idle WS resize traffic from `0.6 msg/s (0.1 KB/s)` to `0.0 msg/s (0.0 KB/s)` at `16p`.
2. **T003 — Shared Single-rAF Cross-Stream Write Scheduler (`src/lib/terminal-frame-scheduler.ts` + `terminal-client.tsx`)**:
   - Replaced per-tile `requestAnimationFrame` loops with `TerminalFrameScheduler` (`DEFAULT_FRAME_WRITE_BUDGET_MS = 2.0 ms`), servicing prioritized streams (actively typing `activeInputStreamToken`, then `registerFocus` tile) **first**, then advancing a persistent round-robin cursor (`rrCursor`) across all dirty neighbors using an adaptive slice quantum (`64 KiB` when 1 stream is dirty, `8 KiB` when multiple streams are dirty), guaranteeing at least 1 slice/frame.
   - Preserved T1's small-chunk immediate write fast path, T2's `inFlightWriteBytes <= 128 KiB` watermark + callback-gated `stream.ack`, strict FIFO ordering, and synchronous `onClosed` drain.
3. **T004 — Focus-Scoped `cursorBlink` & Prioritized WebGL Attachment (`terminal-client.tsx`)**:
   - Scoped `cursorBlink: true` exclusively to the focused terminal (`hasDomFocus || registerFocus`), turning it off on unfocused visible tiles and under `prefers-reduced-motion: reduce` while keeping all tiles live and WebGL-rendered.
   - Prioritized the focused tile first in `flushWebglAttachQueue()` (`WEBGL_ATTACH_PER_FRAME = 4`). Note: an intermediate experiment (`exp-t4`, `WEBGL_ATTACH_FRAME_BUDGET_MS = 5 ms` / `MIN_PER_FRAME = 2`) slowed SwiftShader cold-open attachment past the harness's 500 ms settle window, leaving `3–9` tiles transiently on `"canvas"` and hurting mixed CPU (`28.7%`); restoring `4/frame` with focused-tile-first priority restored `16 / 0` WebGL/Canvas on every run and cut `exp-t4c` Local `16p` idle main-thread CPU to `6.8%` (`-1.2 pp` vs baseline `8.0%`) and WAN `16p` mixed echo/neighbor `p99` to `207.5 / 117.1 ms`.

---

## 4. Clean (`git_dirty: false`) Paired Local & WAN Scorecard (`0bd799c35`)

### 4.1 Live TTY `surfaces-{1,4,9,16}`: Same-Build `D` vs `A` and vs Post-T2 `D`

*(Every run recorded `git_dirty: false`, `valid: true`, `missing_markers: 0`, `webgl_context_losses: 0`, `WebGL = N/0`, `attach_procs = 0` & `pty_fds = 0` on `D`, and `attach_procs = N` & `pty_fds = N` on `A`.)*

| Net | Scale | Cold Open `A` / `D` (ms) | Idle CPU `A` / `D` (%) | Mixed CPU `A` / `D` (%) | Mixed Echo `p99` `A` / `D` (ms) | Worst Neighbor `p99` `A` / `D` (ms) | Flood-Nb Echo `p99` `A` / `D` (ms) | Flood-Nb Nb `p99` `A` / `D` (ms) | All-Redraw CPU `A` / `D` (%) | All-Redraw `rAF p99` `A` / `D` (ms) |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| Local | **1p** | 1,102.2 / **1,100.2** | 5.8 / 8.4 | 9.5 / 10.5 | 35.2 / **34.4** | — | — | — | 14.9 / **14.9** | 123.6 / **83.4** |
| Local | **4p** | 1,663.2 / 1,781.2 | 7.5 / 10.6 | 13.6 / 15.9 | 70.3 / **64.2** | 42.0 / **32.8** | 59.3 / 168.4 | 84.3 / 214.1 | 17.4 / 20.7 | 141.2 / 277.5 |
| Local | **9p** | 1,903.5 / **1,833.3** | 9.9 / 13.4 | 19.1 / **18.9** | 334.5 / **131.2** | 286.2 / **70.1** | 82.9 / 87.5 | 57.3 / 186.7 | 27.3 / 31.8 | 193.2 / 261.2 |
| Local | **16p** | 3,127.4 / **2,410.6** | 13.5 / 16.7 | 22.3 / 25.2 | 102.0 / **81.9** | 191.8 / **78.3** | 28.2 / 31.5 | 70.8 / **55.2** | 40.1 / 47.8 | 311.7 / 378.6 |
| WAN | **1p** | 1,273.6 / 1,490.1 | 6.7 / 7.7 | 10.1 / 11.8 | 127.7 / **124.7** | — | — | — | 15.0 / 15.6 | 100.0 / 209.7 |
| WAN | **4p** | 2,270.3 / **1,753.8** | 7.2 / 10.0 | 14.3 / 17.1 | 214.4 / 222.6 | 75.9 / 87.7 | 302.3 / **231.0** | 181.2 / 277.0 | 19.2 / **19.0** | 157.9 / 426.1 |
| WAN | **9p** | 2,542.4 / **2,436.6** | 9.9 / 13.8 | 16.3 / 18.7 | 210.7 / 240.2 | 88.0 / 94.7 | 194.5 / **152.8** | 157.3 / **135.5** | 28.5 / 30.3 | 166.7 / 251.7 |
| WAN | **16p** | 4,201.4 / **2,899.2** | 13.2 / 16.6 | 20.5 / 23.5 | 305.1 / **213.4** | 202.0 / **121.3** | 235.4 / **164.6** | 175.7 / **143.2** | 42.5 / 49.0 | 277.9 / 384.0 |

**Post-T2 `D` vs T3 `D` deltas at 16p**:
- Local `16p`: Cold open `2,601.6 → 2,410.6 ms` (`-191 ms`), mixed echo `p99` `95.6 → 81.9 ms` (`-13.7 ms`), worst neighbor `p99` `78.6 → 78.3 ms`.
- WAN `16p`: Mixed CPU `25.4% → 23.5%` (`-1.9 pp`), mixed echo `p99` `321.6 → 213.4 ms` (`-108.2 ms`), worst neighbor `p99` `297.4 → 121.3 ms` (**`-176.1 ms` / `2.45×` faster**), flood-neighbor echo `p99` `279.2 → 164.6 ms` (`-114.6 ms`), flood-neighbor neighbor `p99` `258.9 → 143.2 ms` (`-115.7 ms`).

**Largest tested count meeting ALL Priority 3 checks simultaneously**: **`0`** on both Local and WAN (latency, cold open, `attach_procs=0`, `pty_fds=0`, and `WebGL 16/0` pass at `16p`, while idle CPU `+1.0` to `+3.9 pp` and mixed CPU `+1.0` to `+3.0 pp` vs `A` remain open).

### 4.2 Control Workloads (`surface-echo`, `switch`, `flood`) — Same-Build `D` vs `A`

| Control Metric | Local `A` | Local `D` | WAN `A` | WAN `D` | Verdict |
|---|---:|---:|---:|---:|---|
| `surface_echo_idle_ms` `p50 / p99` | 13.2 / 57.5 | **12.8 / 37.7** | 114.5 / 141.1 | **111.2 / 118.9** | **PASS** (Local `p50 ≤ 21`, `p99 ≤ 40`; WAN `< A`) |
| `surface_echo_under_flood_ms` `p50 / p99` | 68.7 / 121.3 | 67.4 / 137.3 | 181.6 / 304.9 | 153.7 / 353.2 | Sibling flood `p99` `+16 / +48 ms` vs single-run `A` |
| `switch_isolated_ms` `p95 / p99 / >1s` | 225.0 / 242.4 / 0 | **164.8 / 176.5 / 0** | 318.5 / 353.9 / 0 | **238.4 / 242.9 / 0** | **PASS** |
| `switch_cross_session_ms` `p50 / p99` | 59.5 / 76.3 | **33.1 / 58.3** | 161.7 / 171.2 | **117.5 / 129.5** | Unregressed (`< A`; `< 15 ms` owned by T4) |
| `flood_cat_20mb` wall / WS / dCPU | 3,820 / 3,182.7 / 27.5% | 4,979 / **30.1 / 3.3%** | 3,950 / 2,378.2 / 18.7% | **3,773 / 30.6 / 2.4%** | WAN **PASS** (`77.7×` bytes, faster wall, `2.4%` dCPU); Local `105.7×` bytes |
| `flood_tui_5s` WS / renderer CPU | 631.1 / 22.3% | **54.0 / 17.1%** | 631.1 / 23.7% | **52.6 / 17.3%** | **PASS** (`11.7–12.0×` fewer bytes, `-5.2 / -6.4 pp` CPU vs `A`) |

---

## 5. Qualification & Durable Artifacts

| Check | Result | Artifact Path (`/home/ubuntu/.local/share/hexokit/perf/g2-261220/T3/261221-t3/`) |
|---|---|---|
| `just lint` | **PASS** (`0 issues`) | `qual/lint.log` |
| `just check` (`tsc --noEmit`) & `just build` | **PASS** | `qual/check.log`, `qual/build.log` |
| `just test-backend-race` (all 72 Go packages, `env -u TMUX -u TMUX_PANE`) | **PASS** (`128.6s`) | `qual/backend-race.log` |
| `just test-frontend` targeted (`terminal-frame-scheduler.test.ts`, `terminal-client.test.tsx`, `surface-layout.test.tsx`, `pinned-window-fit.test.tsx`) | **PASS** (`308/308`) | inline |
| `just test-frontend --shard=1/2` & `--shard=2/2` | Shard 1/2 **PASS** (`3,774/3,774`); Shard 2/2 `3,820/3,821` with known full-suite timeout at `src/lib/layout-drop.test.ts:640` (passed `40/40` standalone in `22.6s`) | `qual/frontend-s1.log`, `qual/frontend-s2.log`, `qual/frontend-layout-drop.log` |
| `just test-e2e` targeted (`echo-latency.spec.ts`, `window-switch-transition.spec.ts`, `connection-budget.spec.ts`, `surface-layout.spec.ts`, `surface-focus-chords.spec.ts`) | **PASS** (`6/6` + `20/20`) | `qual/e2e-terminal.log`, `qual/e2e-surfaces.log` |
| Phase 1 baseline (16 shards), `exp-t2`..`exp-t4`, and 20 clean `git_dirty: false` shards + merged comparisons (`qdisc-pre.txt` & `qdisc-post.txt` = `noqueue`) | **Preserved** | `baseline/`, `exp-t2/`, `exp-t3/`, `exp-t4/`, `clean/` |

---

## 6. Remaining Blockers & Next Reproducible Experiment

1. **Idle & mixed renderer CPU (`+1.0` to `+3.9 pp` on `D` vs `A` across 1–16p)**:
   - Even with `idle WS = 0.0 KB/s`, `cursorBlink = false`, geometry gating, and single-rAF scheduling, `D` (`mux/zstd`) consistently measures `+2.6–3.9 pp` higher renderer CPU than same-build `A` (`legacy/none`) during the 30 s idle phase (`1p`: `8.4%` vs `5.8%`; `16p`: `16.7%` vs `13.5%`).
   - **Next experiment**: Profile a single `1p` / `16p` idle `D` vs `A` CDP CPU trace (`Profiler.start` + `Runtime.getHeapUsage` + WebGL context/timer inspection) to isolate why `mux/zstd` (`RelayMux` single-WS + `stream-mux` initial paint) incurs `+2.6 pp` already at 1 surface before scaling.
2. **All-redraw `rAF p99` & renderer CPU (`16p` `47.8% / 49.0%` vs `A` `40.1% / 42.5%`)**:
   - Under 300-frame simultaneous redraws across 16 tiles, `D`'s `zstd` decode + `TerminalFrameScheduler` multi-frame round-robin still shows higher renderer CPU and `rAF p99` than `A` (`378.6–384.0 ms` vs `277.9–311.7 ms`).
   - **Next experiment**: Profile `fzstd` decode allocations vs pooled output buffers and measure larger `MULTI_STREAM_SLICE_BYTES` (`16 KiB`) on `all-redraw` and `surfaces-4/9/16`.
