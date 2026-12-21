# Intake: G2 Live TTY Surfaces T0 Benchmark Fixture, 32-Run Matrix & Attribution Report

**Change**: 261221-g2xq-g2-tty-t0-surface-benchmarks
**Created**: 2026-12-21

## Origin

> Execute T0 ONLY from `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` (revised Dec 21 live TTY surfaces). Read the full plan including isolation protocol. In fresh HexoKit worktree run `just setup`. Base and PR target `hexokit-perf` only. Include this exact plan in `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning.md`. Implement and test benchmark-only surfaces and surface-echo workloads using real split TTYs, not Board. No production edits. Current experimental tip `4e0573c36` differs from `2d1ef94e3` only by docs and Fab metadata. Verify code equivalence, commit fixture before measurement and use clean candidate. Pin `/home/ubuntu/code/shllai/tmux` archive `b2eb1b7504f97863175de261dd8ead21b8380305`. In test/demo/benchmark subshells only unset `TMUX` `TMUX_PANE` and export fresh private `TMUX_TMPDIR`. Do not touch live daemons or sessions. Execute all 32 serial local/WAN T0 runs per plan with durable raw evidence in `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/`. Write `fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md` in this PR. Include counts, validity, artifact paths, first delayed stage, reproducible evidence and ranked actionable T1-T4 tasks with owning repo, scope, retests and blockers. Summarize findings in PR body and final agent output. No speculative fixes or threshold changes, no queue changes, tags, releases, promotion, pin or default changes. Stop after T0. Human G2 stays on hold.

One-shot specification against `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` (revised 2026-12-21). Base branch explicitly pinned to `hexokit-perf`.

## Why

1. **Problem**: The 2026-12-20 G2 evidence report (`fab/plans/sahil/perf/26-12-19-phase2-stabilization-results.md`, PR #1497) passed only 2 of 6 targets, sampled cells `B` and `C` only once per network, and measured multi-terminal scaling and sibling-flood echo through the Board route (`/board/$name`) rather than the live split-TTY `SurfaceLayout` route (`/$server/$window` → `SurfaceLayout` → `TerminalFitTile` → `TerminalClient`). Consequently, there is no statistically balanced A–D attribution of interactive echo, WAN 20 MB output under load, local cross-session switching, or simultaneous live TTY surface scaling (1/4/9/16 real split TTYs).
2. **Consequence of skipping T0**: Starting T1–T4 tuning without a frozen, clean, balanced 32-run baseline on real split TTYs risks optimizing the wrong layer (HexoKit vs `shllai/tmux`, mux vs zstd), conflating Board artifacts with `SurfaceLayout` behavior, or masking regressions behind dirty builds or unverified WAN shaping.
3. **Why this approach**: Execute **T0 only** with zero production edits — copy the revised Dec 21 plan into the repo, build and commit a benchmark-only fixture (`surfaces` and `surface-echo` on real split TTYs, preserving legacy workloads and schema), verify code equivalence between `4e0573c36` and `2d1ef94e3`, build a pinned clean `shllai/tmux` binary (`b2eb1b7504f97863175de261dd8ead21b8380305`), execute all 32 serial local/WAN runs under strict socket/qdisc isolation, run separate trace diagnostics for suspect misses to attribute the first delayed stage, and publish `fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md` with ranked actionable T1–T4 tasks. Stop after T0 while human G2 remains on hold.

## What Changes

### 1. Worktree Setup, Code-Equivalence Verification & Pinned Clean `shllai/tmux` Build

- Run `just setup` in the fresh HexoKit worktree before running any tests or benchmarks.
- Verify code equivalence between current `hexokit-perf` tip `4e0573c36db33d0d5d9ca8ba89b289ff9700a5a0` and `2d1ef94e3f751b19fd5affed55faa24f3ce706b1` (`git diff --stat 2d1ef94e3..4e0573c36` — already confirmed to touch only 5 files under `fab/changes/261219-1lka-p2s-review-g2-evidence-report/` and `fab/plans/sahil/perf/26-12-19-phase2-stabilization-results.md`, zero code files). Record the exact diff stat in the T0 report.
- Preserve existing historical evidence under `~/.local/share/hexokit/perf/g2-261219/results/p2s-review/` untouched.
- Build a clean release `tmux` binary from an exported git archive of `/home/ubuntu/code/shllai/tmux` at exact SHA `b2eb1b7504f97863175de261dd8ead21b8380305` into a private temporary build directory (never mutating `/home/ubuntu/code/shllai/tmux` or any installed system/cached `tmux` binary):
  ```sh
  git -C /home/ubuntu/code/shllai/tmux archive b2eb1b7504f97863175de261dd8ead21b8380305 | tar -x -C "$tmux_src"
  (cd "$tmux_src" && sh autogen.sh && ./configure && make -j4)
  ```
- Record the `tmux` SHA (`b2eb1b7504f97863175de261dd8ead21b8380305`), release binary path, SHA256 digest (`sha256sum`), `tmux -V`, and observed `#{hexokit_features}` confirming `stream-mux-paced` using an isolated ephemeral `TMUX_TMPDIR` (with `TMUX` and `TMUX_PANE` unset). Reuse that exact release binary across all 32 T0 runs.

### 2. Commit Exact Plan Document

- Copy `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` verbatim into `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning.md` (byte-for-byte match verified with `diff -u`).

### 3. Benchmark-Only `surfaces` and `surface-echo` Workloads (Zero Production Edits)

**Hard constraint**: Do **not** modify any production code under `app/backend/`, `app/frontend/src/`, `app/desktop/src/`, or `configs/`. All fixture edits stay strictly inside benchmark/test/report files (`scripts/bench-terminal.sh`, `scripts/bench-terminal-report.mjs`, `scripts/bench-terminal-report.test.mjs`, `app/frontend/playwright.bench.config.ts`, `app/frontend/tests/bench/terminal-bench.spec.ts`, plus any benchmark-only helper/unit test files under `app/frontend/tests/bench/` or `scripts/`).

#### 3a. CLI & Config Wiring (`scripts/bench-terminal.sh`, `app/frontend/playwright.bench.config.ts`)

- Extend `--only` validation in `scripts/bench-terminal.sh` to accept opt-in browser workload tokens `surfaces` and `surface-echo` alongside existing `switch,echo,flood,board,go`. Keep the default `--only` value (`switch,echo,flood,board,go`) unchanged so legacy callers remain unaffected, while supporting the T0 invocations `--only switch,surface-echo,flood,surfaces,go` and `--only switch,surface-echo,flood,surfaces`.
- Support optional env passthrough (e.g., `BENCH_SURFACES_FOCUS_INDEX` or deriving focus rotation deterministically from `--label` / round index) for rotating the focused tile across runs in `surfaces`.
- Configure `app/frontend/playwright.bench.config.ts` and the new benchmark browser contexts per Isolation Protocol #3:
  - Viewport: `1280×800`
  - WebGL enabled (full `channel: "chromium"`)
  - Reduced motion (`reducedMotion: "reduce"`)
  - Adequate test timeout (e.g., `test.setTimeout(1_200_000)` on `surfaces` and matching config timeout) so 1/4/9/16 × (cold open + 30 s idle + 60 s mixed + stress cases) never hits the 5-minute default timeout.

#### 3b. `surface-echo` Workload (`app/frontend/tests/bench/terminal-bench.spec.ts`)

- Preserves the single-terminal idle echo trial (`cat`, Enter + 25 ms wait + measured key `'x'`/`'o'`, **30 idle trials**) and pure-tmux baseline (`30` trials) + echo tax computation.
- Replaces Board with **two real split TTY tiles** on a normal terminal window route (`/${TMUX_SERVER}/${encodeURIComponent(homeWinId)}`) rendered through `SurfaceLayout` → `TerminalFitTile` → `TerminalClient`:
  - One home TTY (`cat`) and one isolated borrowed TTY (`@<floodWinId>/tty`) from a distinct window on the same server running the original sibling flood script (`32` ANSI lines every `16 ms`, `BENCH_SIBLING_FLOOD`), composed via `@rk_win_layout` = `h(tty,@<floodWinId>/tty)` (set via `setWindowOption(homeWinId, "@rk_win_layout", ...)`).
  - Verifies both tiles are visible, non-overlapping, and displaying distinct markers/live streams over the real shared `/ws/terminals` relay.
  - Emits **25 loaded trials** at the original cadence (`Enter`, 25 ms wait, `measureEcho` on focused home TTY) while the sibling TTY floods.
- Emits distinct JSON fields (e.g., `surface_echo_idle_ms`, `surface_echo_baseline_ms`, `surface_echo_tax_ms`, `surface_echo_under_flood_ms`) — never overwriting or mixing with legacy `echo_*` fields.

#### 3c. `surfaces` Workload (`app/frontend/tests/bench/terminal-bench.spec.ts`)

- Tests surface counts **`[1, 4, 9, 16]`** using real split TTYs in a normal terminal window (`SurfaceLayout` → `TerminalFitTile` → `TerminalClient`, never Board):
  - One home TTY and `N - 1` isolated borrowed TTYs from distinct windows on the same server (`@<id>/tty`), resolving actual tmux `@N` IDs at runtime.
  - Layout trees serialized into `@rk_win_layout` (all well within `MAX_LAYOUT_LEN = 512`):
    - `1`: `tty`
    - `4`: `v(h(tty,@w2/tty),h(@w3/tty,@w4/tty))` (2×2 grid)
    - `9`: `v(h(tty,@w2/tty,@w3/tty),h(@w4/tty,@w5/tty,@w6/tty),h(@w7/tty,@w8/tty,@w9/tty))` (3×3 grid)
    - `16`: 4×4 `v(h(...),h(...),h(...),h(...))`
  - Single `1280×800` browser viewport, WebGL enabled, reduced motion, real shared `/ws/terminals` relay.
  - Note: `MAX_LIVE_RELAY_PANES` lives only in `board-page.tsx`, not `SurfaceLayout`, so all 1/4/9/16 tiles stay live on the normal route without needing Board's HTTPS workaround; verify every tile is connected and live.
- **Geometry & Identity Verification (every surface count)**:
  - Verify all `N` terminal containers have positive visible bounding boxes inside the viewport with zero pairwise overlap (non-overlapping bounds check) and each tile displays its own unique source marker (`BENCH_SURF_<idx>`), never another tile's marker (misrouted-marker check).
- **Measurements per surface count (`1, 4, 9, 16`)**:
  1. **Cold open**: elapsed ms from navigation start until the first correct visible marker appears in **every** surface (`cold_open_ms`), plus `daemon_rss_mb`, `attach_procs` (excluding `-C`/`-CC` control clients; target 0 on mux), `pty_fds` (target 0 on mux), per-tile renderer type (`webgl_count`, `canvas_count` / `dom_fallback_count`, `renderer_by_tile`, `webgl_context_losses`).
  2. **30 s idle phase**: sample CDP renderer CPU %, main-thread task %, `/ws/terminals` msg/s and KB/s over 30 s with all `N` surfaces open and idle (`idle_renderer_cpu_pct`, `idle_main_thread_pct`, `idle_ws_msg_per_sec`, `idle_ws_kb_per_sec`).
  3. **60 s mixed phase**:
     - Select one focused echo target (running `cat`; rotate focus index across runs/rounds so not always tile 0) and emit **≥75 measured keys** at a fixed cadence over the 60 s window (`focused_echo_ms`: `{ p50, p95, p99, n, min, max, gt_500ms, gt_1000ms, trials_ms }`, `focus_tile_index`).
     - Every neighbor (`N - 1` tiles; 0 neighbors for the 1-surface control) emits a small numbered update every **250 ms** containing tile ID, monotonic sequence number, and host emission timestamp (correlated to browser monotonic time via bracketed RTT-midpoint clock alignment).
     - Record mixed-phase CDP renderer CPU % separately (`mixed_renderer_cpu_pct`, `mixed_main_thread_pct`, `mixed_ws_msg_per_sec`, `mixed_ws_kb_per_sec`).
     - Measure each neighbor's update delay from host emission to first animation frame (`requestAnimationFrame`) showing that sequence in the tile's active xterm buffer. Report **worst neighbor p99** (`worst_neighbor_update_p99_ms`), per-neighbor `{ tile_index, window_id, expected_updates, observed_updates, missing_markers, p50, p95, p99, max }`, and total missing/stalled markers.
  4. **Separate stress cases** (reported separately under distinct fields, e.g., `surfaces_stress`, never folded into idle/mixed numbers):
     - **One flooding neighbor**: at multi-surface scale (4, 9, 16), one neighbor floods continuously while typing in the focused tile and remaining neighbors continue 250 ms numbered updates — capture focused echo distribution, worst non-flooding neighbor update delay p99, missing markers, renderer CPU %, WS KB/s, and failure checks.
     - **All terminals redrawing together**: all `N` surfaces redraw simultaneously at a fixed frame cadence — capture renderer CPU %, main-thread %, long tasks, rAF p99, WS KB/s, completion/sync markers, and failure checks.
- **Failure Detection & Mandatory Self-Verification**:
  - Any stalled tile (no expected updates / missing final marker), blank tile, hidden/zero-area tile, overlapping tile bounds, or wrong/misrouted marker sets `valid: false` with explicit structured `failures[]` entries (`kind`: `"stalled" | "blank" | "hidden" | "overlap" | "misrouted"`, tile ID, detail).
  - **Before scoring**, run explicit detector self-verification tests proving the detector fails when given (a) a deliberately stalled surface and (b) a misrouted marker (both unit tests on the detector logic and a live or harness-level self-check logged into the T0 evidence folder).

#### 3d. Reporter & Schema Dual-Compatibility (`scripts/bench-terminal-report.mjs`, `scripts/bench-terminal-report.test.mjs`)

- Keep `schema: 1` and all legacy JSON fields (`echo_idle_ms`, `echo_baseline_ms`, `echo_tax_ms`, `echo_under_flood_ms`, `board_scale`, `switch_*`, `flood_*`, `go`) readable and formatted identically for legacy snapshots.
- Add distinct fields for the new fixtures (`surface_echo_idle_ms`, `surface_echo_baseline_ms`, `surface_echo_tax_ms`, `surface_echo_under_flood_ms`, `surfaces_scale`, `surfaces_stress`) and format dedicated Markdown sections in `renderMarkdownReport()` when present (omitted cleanly when reading legacy JSON).
- Extend `validateComparison()` to flag invalid `surfaces_scale` entries (`valid: false` / non-empty `failures`) while keeping legacy schema comparisons passing.
- Expand `scripts/bench-terminal-report.test.mjs` with unit tests verifying:
  - Legacy Schema v1 snapshots still parse, render, and validate cleanly.
  - New `surface-echo` and `surfaces` snapshots parse, render, compare, and validate cleanly.
  - Mixed/cross-schema comparisons handle missing fields gracefully without mixing `echo_*` and `surface_echo_*` samples.
  - Surface failure detector catches deliberately stalled, blank, hidden, overlapping, and misrouted-marker cases.

### 4. Commit Benchmark Fixture Before Measurement (Clean Candidate)

- Verify `git status` shows ONLY benchmark/test/report/plan files (zero production edits).
- Run pre-measurement checks (`node --test scripts/bench-terminal-report.test.mjs`, detector self-check, `just lint`, `just test-backend-race`, `just test-frontend`, `just test-e2e`, `just build`, plus a quick smoke test of `--only surface-echo,surfaces`).
- Commit the benchmark-only fixture and exact plan file cleanly to the working branch so every one of the 32 scored T0 runs records `git_dirty: false` against that exact frozen fixture commit SHA.

### 5. Execute All 32 Serial Local/WAN T0 Runs Under Strict Isolation

- **Isolation protocol (subshells ONLY)**:
  - In every test/demo/benchmark subshell ONLY: `unset TMUX TMUX_PANE` and `export TMUX_TMPDIR="$(mktemp -d /tmp/hk-rig.XXXXXXXX)"`.
  - Verify isolation before starting (no connection to live `xk serve` or live user tmux sockets; clean up only the rig's own sockets/processes).
  - Verify loopback `tc qdisc show dev lo` and `tc filter show dev lo` before and after runs; stop immediately on foreign shaping or failed cleanup.
- **Matrix (32 serial invocations total)**:
  - Cells: `A` (`--relay legacy --enc none`), `B` (`--relay legacy --enc zstd`), `C` (`--relay mux --enc none`), `D` (`--relay mux --enc zstd`).
  - Networks: `local` (unshaped) and `wan` (`--wan`, 100 ms RTT, 20 Mbit/s port-scoped).
  - Round order on **each** network:
    - Round 1: `A B D C` — `--only switch,surface-echo,flood,surfaces,go`
    - Round 2: `B C A D` — `--only switch,surface-echo,flood,surfaces`
    - Round 3: `C D B A` — `--only switch,surface-echo,flood,surfaces`
    - Round 4: `D A C B` — `--only switch,surface-echo,flood,surfaces`
  - Exact command template (appending `--wan` for WAN runs):
    ```sh
    just bench-terminal --tmux-bin "$tmux_bin" --tmux-rev "b2eb1b7504f97863175de261dd8ead21b8380305" \
      --relay "$relay" --enc "$encoding" --only "$workloads" --label "$label" --save "$out/$label.json"
    ```
- **Durable raw evidence**: Save all 32 JSON snapshots, stdout/stderr logs, exact command list (`commands.txt`), environment & host metadata, `tmux` build digest & `#{hexokit_features}`, qdisc before/after snapshots, detector self-verification logs, paired round-by-round diffs, and any invalid runs/failures under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/<session>/`.
- **Validity enforcement**: Reject dirty builds, degraded/unverified WAN shaping, unverified transport/encoding or unexpected fallback, or surface failure-detector trips; retain all invalid artifacts and explain any gaps. Never drop a slow trial or selectively rerun to force a pass.
- **Diagnostic attribution traces (separate from scored runs)**: Repeat suspect miss cases in `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/<session>/diagnostics/` with opt-in tracing (`--trace-switch` and, where needed for echo/flood/surfaces attribution, read-only stage timing probes or an ephemeral diagnostic build strictly outside the committed PR tree) correlating stream/navigation/sequence events with aligned clocks (counts and timestamps only) to pinpoint the **first delayed stage** and rule out alternative hypotheses.

### 6. Publish T0 Results Report & Ranked T1–T4 Action Plan

- Write `fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md` committed in this PR, containing:
  1. **Provenance & Validity Audit**: Frozen HexoKit base SHA (`4e0573c36`), code-equivalence proof vs `2d1ef94e3`, committed benchmark-fixture SHA, pinned `shllai/tmux` SHA (`b2eb1b7504f97863175de261dd8ead21b8380305`), binary SHA256, observed `stream-mux-paced`, declared vs executed counts (32/32), per-run validity matrix (clean tree, transport/encoding, qdisc/WAN verification, detector pass), detector self-verification evidence (stalled + misrouted), and full durable artifact paths under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/`.
  2. **Pooled & Per-Run Scorecards (Local & WAN)**:
     - Pooled raw trial samples within each cell (`A`, `B`, `C`, `D`) per network for p50/p95/p99, plus per-run values, maxima, counts >500 ms and >1 s, and run medians & ranges for CPU, bytes, and elapsed time (compared before rounding).
     - Complete fresh A–D baselines for `surface-echo` and `surfaces` (1, 4, 9, 16 surfaces — cold open, idle CPU, mixed CPU, focused echo, worst-neighbor update delay p99, missing markers, renderer/WebGL/canvas/context-loss counts, `attach_procs`, `pty_fds`, plus separate flooding-neighbor and all-redrawing stress tables), alongside `switch`, `flood`, and `go`. Preserve frozen A vs D comparison.
  3. **2×2 Factor Decomposition & Round-by-Round Paired Diffs**:
     - `A→C` and `B→D` (mux effect), `A→B` and `C→D` (encoding effect), explicit factor-interaction analysis, and round-by-round paired variation (explicitly flagging noise-sensitive or inconsistent wins such as TUI CPU as inconclusive).
  4. **Per-Miss Attribution Table**:
     - For every missed target: frequency, **first stage showing the delay**, reproducible evidence (timestamps/counts/traces) and evidence against alternative causes, smallest reproducer, proposed fix, and owning repository (`shllai/hexokit` or `shllai/tmux`).
  5. **Ranked Actionable T1–T4 Tasks**:
     - Priority-ordered T1–T4 tasks with owning repo, exact scope, required regression tests & cross-workload controls/retests, and explicit blockers/uncertainties.
  6. **Gate Status**: Explicit statement that T0 is complete, no production/default/pin/release/queue changes were made, and **human G2 remains on hold**.
- Summarize findings concisely in the PR body (targeting `hexokit-perf`) and final agent output.

## Affected Memory

- `hexokit/architecture/testing`: (modify) Document the new opt-in `surfaces` and `surface-echo` workloads in `just bench-terminal`, the `1280×800` / reduced-motion bench viewport config, the distinct Schema v1 JSON fields (`surface_echo_*`, `surfaces_scale`, `surfaces_stress`), surface failure detection, and dual-schema reporter compatibility in `scripts/bench-terminal-report.mjs`.

## Impact

- **Benchmark & reporting scripts**: `scripts/bench-terminal.sh`, `scripts/bench-terminal-report.mjs`, `scripts/bench-terminal-report.test.mjs`
- **Playwright bench harness**: `app/frontend/playwright.bench.config.ts`, `app/frontend/tests/bench/terminal-bench.spec.ts` (and any bench-only helper/test module under `app/frontend/tests/bench/`)
- **Perf plans & results docs**: `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning.md` (new, exact copy of plan), `fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md` (new)
- **Durable external artifacts (untracked)**: `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/`
- **Production code (`app/backend/`, `app/frontend/src/`, `app/desktop/src/`, `configs/`)**: **Untouched** (verified via `git diff` against `4e0573c36`)
- **Non-goals / Hard Stops**: No production edits, no speculative fixes or threshold changes, no queue/tag/release/promotion/pin/default changes; stop after T0 with human G2 on hold.

## Open Questions

None — all requirements, SHAs, isolation rules, workload specifications, matrix round orders, and output paths are fully specified by the user prompt and `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Base and PR target branch is `hexokit-perf` only | Explicitly mandated by user prompt and plan § Execution order; post-creation `fab status set-base-branch <change> hexokit-perf` records it | S:100 R:95 A:100 D:100 |
| 2 | Certain | Execute T0 only with zero production edits; stop after T0 with human G2 on hold | Explicitly mandated by user prompt ("No production edits", "No speculative fixes or threshold changes, no queue changes, tags, releases, promotion, pin or default changes. Stop after T0. Human G2 stays on hold.") | S:100 R:95 A:100 D:100 |
| 3 | Certain | Pin clean `shllai/tmux` build to git archive of `b2eb1b7504f97863175de261dd8ead21b8380305` and verify code equivalence between `4e0573c36` and `2d1ef94e3` | Explicitly required by prompt and plan; `git diff --stat 2d1ef94e3..4e0573c36` already verified only 5 docs/Fab files differ | S:100 R:95 A:100 D:100 |
| 4 | Certain | Copy `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` verbatim to `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning.md`, write results to `fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md`, and save raw artifacts under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/` | Exact file and directory paths specified in user prompt | S:100 R:95 A:100 D:100 |
| 5 | Certain | Commit the benchmark-only fixture before running the 32 T0 measurements so every scored run records `git_dirty: false` against one frozen fixture SHA | Explicitly mandated by prompt ("commit fixture before measurement and use clean candidate") and Protocol #5 ("Reject dirty builds") | S:100 R:90 A:95 D:95 |
| 6 | Certain | Configure bench viewport to `1280×800` with WebGL enabled and `reducedMotion: "reduce"`, and raise the `surfaces` Playwright test timeout to fit 1/4/9/16 × (cold open + 30 s idle + 60 s mixed + stress) | Isolation Protocol #3 specifies `1280×800`, WebGL, and reduced motion; current `playwright.bench.config.ts` uses `1440×900` and a 300 s timeout that would abort the full `surfaces` workload | S:90 R:90 A:90 D:85 |
| 7 | Certain | Keep legacy `--only` default (`switch,echo,flood,board,go`) and legacy Schema v1 fields unchanged while adding opt-in `surfaces` / `surface-echo` tokens and distinct fields (`surfaces_scale`, `surfaces_stress`, `surface_echo_*`) | Plan requires opt-in workloads, distinct fields, legacy JSON readability, and reporter tests covering both schemas | S:85 R:85 A:90 D:85 |
| 8 | Confident | Rotate the focused tile across runs/rounds in `surfaces` deterministically from the run label/round index (with optional env override) | Plan requires rotating focus between runs; deterministic label/round-based rotation ensures reproducibility across A–D cells | S:70 R:85 A:80 D:75 |
| 9 | Confident | Measure `surfaces` neighbor update delay using host-emitted monotonic sequence + timestamp aligned via RTT-midpoint Node↔Browser clock offset to the first `requestAnimationFrame` showing that sequence in the tile's xterm buffer | Plan requires emission-to-first-frame sequence delay using aligned clocks; matches the existing `switch-trace` RTT-midpoint clock alignment pattern in `terminal-bench.spec.ts` | S:75 R:80 A:80 D:70 |
| 10 | Confident | Run diagnostic attribution traces for suspect misses strictly separately under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/<session>/diagnostics/` without leaving any diagnostic/production edits in the PR | Plan requires repeating suspect cases with opt-in timing traces on a separate diagnostic build while keeping tracing out of scored runs and zero production edits in the T0 PR | S:75 R:80 A:75 D:75 |
| 11 | Certain | Use `No evidence: benchmark-only fixture, plan copy, and T0 evidence report; no production UI, desktop shell, or CLI changes` for Constitution § PR Evidence while including full T0 tables, test logs, and durable artifact paths in the PR body | Constitution § PR Evidence applies to user-visible UI/shell/CLI behavior changes; this PR explicitly makes zero production edits | S:80 R:90 A:85 D:85 |

11 assumptions (8 certain, 3 confident, 0 tentative, 0 unresolved).
