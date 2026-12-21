# Plan: G2 Live TTY Surfaces T0 Benchmark Fixture, 32-Run Matrix & Attribution Report

**Change**: 261221-g2xq-g2-tty-t0-surface-benchmarks
**Intake**: `intake.md`

## Requirements

### Provenance & Plan Capture

#### R1: Clean Environment, Code Equivalence & Pinned Clean `shllai/tmux` Binary
The worktree MUST be bootstrapped with `just setup`, MUST verify code equivalence between current `hexokit-perf` tip `4e0573c36db33d0d5d9ca8ba89b289ff9700a5a0` and `2d1ef94e3f751b19fd5affed55faa24f3ce706b1` (only docs and Fab metadata differ), and MUST build a single clean release `tmux` binary from an exported git archive of `/home/ubuntu/code/shllai/tmux` at `b2eb1b7504f97863175de261dd8ead21b8380305` using `sh autogen.sh && ./configure && make -j4`, recording its SHA256 digest and observed `stream-mux-paced` feature without touching live daemons, shared checkouts, installed binaries, or `~/.local/share/hexokit/perf/g2-261219/results/p2s-review/`.

- **GIVEN** a fresh HexoKit worktree at `4e0573c36` and `/home/ubuntu/code/shllai/tmux` containing commit `b2eb1b7504f97863175de261dd8ead21b8380305`
- **WHEN** setup, code-equivalence diff, and clean tmux archive build complete in a private build directory
- **THEN** `git diff --stat 2d1ef94e3..4e0573c36` shows zero production or test code diffs
- **AND** the built `tmux` binary reports `stream-mux-paced` in `#{hexokit_features}` on an isolated `TMUX_TMPDIR` socket and its SHA256 digest is recorded for reuse across all 32 T0 runs.

#### R2: Exact Plan Inclusion
The revised Dec 21 plan MUST be committed verbatim at `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning.md` matching `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` byte-for-byte.

- **GIVEN** `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md`
- **WHEN** copied into `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning.md`
- **THEN** `diff -u /home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning.md` exits `0` with empty output.

### Benchmark-Only Live TTY Surface Fixtures

#### R3: Opt-In CLI Tokens & Protocol-Compliant Bench Browser Config
`scripts/bench-terminal.sh` MUST accept opt-in `--only` workload tokens `surfaces` and `surface-echo` alongside existing `switch,echo,flood,board,go` while keeping legacy defaults unchanged, and `app/frontend/playwright.bench.config.ts` MUST configure `1280×800` viewport, WebGL-capable Chromium, `reducedMotion: "reduce"`, and sufficient test timeout for multi-surface runs. Zero production files (`app/backend/`, `app/frontend/src/`, `app/desktop/src/`, `configs/`) SHALL be modified.

- **GIVEN** `just bench-terminal` invoked with `--only switch,surface-echo,flood,surfaces,go` or `--only switch,surface-echo,flood,surfaces`
- **WHEN** `scripts/bench-terminal.sh` validates flags and launches `RK_E2E_LANE=bench`
- **THEN** both new workload tokens are forwarded via `BENCH_ONLY` without breaking legacy `--only switch,echo,flood,board,go` invocations
- **AND** browser workloads execute at `1280×800` viewport with WebGL and reduced motion enabled.

#### R4: `surface-echo` Split-TTY Workload
`app/frontend/tests/bench/terminal-bench.spec.ts` MUST implement the opt-in `surface-echo` workload reusing the single-terminal idle echo trial (Enter + 25 ms wait + measured key, 30 idle trials, plus pure-tmux baseline and echo tax) and replacing Board with two real split TTY tiles (`SurfaceLayout` → `TerminalFitTile` → `TerminalClient` via `@rk_win_layout` = `h(tty,@<flood>/tty)`) running the original sibling flood rate (32 ANSI lines every 16 ms) for 25 loaded echo trials, emitting distinct JSON keys (`surface_echo_idle_ms`, `surface_echo_baseline_ms`, `surface_echo_tax_ms`, `surface_echo_under_flood_ms`) without mixing samples with legacy `echo_*` keys.

- **GIVEN** `BENCH_ONLY=surface-echo` on an isolated rig
- **WHEN** the workload runs on a normal terminal window route (never `/board/`)
- **THEN** both split TTY tiles render with visible, non-overlapping bounds over the shared `/ws/terminals` relay
- **AND** 30 idle trials, 30 baseline trials, and 25 sibling-flood trials are recorded under `surface_echo_*` fields while legacy `echo` remains intact and readable.

#### R5: `surfaces` Live Multi-TTY Scaling Workload & Stress Cases
`app/frontend/tests/bench/terminal-bench.spec.ts` MUST implement the opt-in `surfaces` workload for 1, 4, 9, and 16 live TTYs in a normal terminal window (`SurfaceLayout` → `TerminalFitTile` → `TerminalClient`: one home TTY plus `N-1` isolated borrowed `@<id>/tty` tiles resolved at runtime over one `1280×800` viewport and the shared `/ws/terminals` relay), measuring per scale point:
1. Cold open through the first correct visible marker on every surface (`cold_open_ms`), plus `daemon_rss_mb`, `attach_procs`, `pty_fds`, per-tile renderer kind (`webgl_count`, `canvas_count`/`dom_fallback_count`, `renderer_by_tile`), and WebGL context losses;
2. 30 s idle phase (`idle_renderer_cpu_pct`, `idle_main_thread_pct`, `idle_ws_msg_per_sec`, `idle_ws_kb_per_sec`);
3. 60 s mixed phase with one deterministically rotated focused echo target emitting ≥75 measured keys at a fixed cadence and every neighbor emitting a small numbered update every 250 ms (`mixed_renderer_cpu_pct`, `focused_echo_ms`, aligned-clock emission-to-first-frame `worst_neighbor_update_p99_ms`, per-neighbor stats, and missing markers; 1-surface control has 0 neighbors);
4. Separate stress cases reported in distinct fields (`surfaces_stress`): (a) one flooding neighbor while typing in the focused tile and keeping remaining neighbors live, and (b) all terminals redrawing together.

- **GIVEN** `BENCH_ONLY=surfaces` at counts 1, 4, 9, and 16
- **WHEN** the browser opens the split-TTY layout on the normal terminal route
- **THEN** every tile is verified to have positive, non-overlapping viewport bounds and its own unique source marker
- **AND** cold open, 30 s idle CPU, 60 s mixed CPU/echo/neighbor-delay, and separate stress metrics are written under distinct `surfaces_scale` and `surfaces_stress` schema fields.

#### R6: Surface Failure Detection & Mandatory Detector Self-Verification
Any stalled, blank, hidden/zero-area, overlapping, or wrong/misrouted terminal tile MUST be recorded as a failure (`valid: false` with structured `failures[]` diagnostics) in `surfaces`. Before taking scored measurements, the failure detector MUST be verified with a deliberately stalled surface and a misrouted marker proving both conditions trigger failure detection.

- **GIVEN** a surface-health evaluation run against tile bounds, marker observations, and expected update sequences
- **WHEN** a tile is deliberately stalled (no updates / missing marker) or renders a marker belonging to another tile (misrouted)
- **THEN** the detector marks the entry `valid: false` and emits a structured failure entry naming the failure kind (`stalled` / `misrouted`) and offending tile.

#### R7: Dual-Schema Reporter Compatibility & Unit Tests
`scripts/bench-terminal-report.mjs` MUST assemble, format, and validate both legacy Schema v1 JSON (`echo_*`, `board_scale`) and the new live-TTY fields (`surface_echo_*`, `surfaces_scale`, `surfaces_stress`) without mixing fixture samples, and `scripts/bench-terminal-report.test.mjs` MUST verify both schemas, mixed-schema handling, and surface failure validation.

- **GIVEN** legacy Schema v1 JSON snapshots and new `surface-echo`/`surfaces` Schema v1 JSON snapshots
- **WHEN** `node --test scripts/bench-terminal-report.test.mjs` runs
- **THEN** all unit tests pass covering legacy rendering, new-fixture rendering, comparison validity (including `surfaces` `valid: false` failures), and failure-detector unit cases.

### Clean Fixture Commit, 32-Run Isolated Execution & Attribution

#### R8: Pre-Measurement Verification & Clean Committed Fixture
Before starting the 32 T0 runs, the benchmark-only fixture and plan copy MUST pass verification (`node --test scripts/bench-terminal-report.test.mjs`, detector self-check, `just lint`, `just test-backend-race`, `just test-frontend`, `just test-e2e`, `just build`), contain zero production diffs against `4e0573c36`, and be committed cleanly so every scored run records `git_dirty: false` against one frozen fixture SHA.

- **GIVEN** the completed benchmark-only fixture and exact plan file
- **WHEN** all verification gates pass and the fixture is committed to the branch
- **THEN** `git status --porcelain` is empty and `git diff --name-only 4e0573c36..HEAD` contains zero files under `app/backend/`, `app/frontend/src/`, `app/desktop/src/`, or `configs/`.

#### R9: 32 Serial Local/WAN T0 Runs Under Strict Isolation & Separate Diagnostic Traces
All 32 serial T0 benchmark invocations MUST run on an idle host using the single clean committed fixture and single pinned `shllai/tmux` binary: 4 rounds per network (`local` and `--wan` at 100 ms RTT / 20 Mbit/s) in Latin-square order (`A B D C`, `B C A D`, `C D B A`, `D A C B`) across cells `A` (`legacy`/`none`), `B` (`legacy`/`zstd`), `C` (`mux`/`none`), and `D` (`mux`/`zstd`), with Round 1 running `--only switch,surface-echo,flood,surfaces,go` and Rounds 2–4 running `--only switch,surface-echo,flood,surfaces`. Every test/demo/benchmark subshell MUST `unset TMUX TMUX_PANE` and export a fresh private `TMUX_TMPDIR` from `mktemp -d /tmp/hk-rig.XXXXXXXX`, verify loopback `tc` qdisc before/after shaping, and save all durable raw artifacts under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/`. Suspect misses MUST be repeated with opt-in timing traces strictly outside scored runs (under `diagnostics/`) to isolate the first delayed stage.

- **GIVEN** the clean committed fixture SHA and pinned clean `tmux` binary
- **WHEN** all 32 serial runs execute under isolated subshells and verified qdisc state
- **THEN** all 32 raw JSONs, logs, `commands.txt`, environment/binary metadata, qdisc snapshots, detector self-verification logs, and paired round diffs are durably persisted under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/`
- **AND** invalid runs (dirty builds, degraded shaping, unverified transport/fallback, detector failures) are rejected from valid scoring while retained and explained, with zero dropped slow trials or selective reruns.

#### R10: T0 Evidence Report & Ranked T1–T4 Action Plan
`fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md` MUST be authored and committed in this PR with: provenance and code-equivalence verification, declared vs executed counts, per-run validity audit, durable raw artifact paths, detector self-verification evidence, pooled p50/p95/p99 and per-run values/maxima/>500 ms/>1 s counts, run medians/ranges for CPU/bytes/elapsed time (compared before rounding), fresh A–D baselines for `surface-echo` and `surfaces` (1/4/9/16 + stress), 2×2 factor decomposition (`A→C`/`B→D` mux, `A→B`/`C→D` encoding, interactions, round-by-round paired diffs flagging noise-sensitive wins), per-miss attribution tables identifying the **first delayed stage** and reproducible evidence against alternatives, and **ranked actionable T1–T4 tasks** with owning repo, exact scope, retests/controls, and blockers. Human G2 MUST remain on hold.

- **GIVEN** the completed 32 scored T0 runs and separate diagnostic traces
- **WHEN** `fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md` is generated
- **THEN** every target, subcheck, validity audit row, miss attribution, and ranked T1–T4 task is backed by traceable artifact paths under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/`.

### Non-Goals

- Production code edits under `app/backend/`, `app/frontend/src/`, `app/desktop/src/`, or `configs/` — T0 is strictly measurement, reproduction, and attribution.
- Speculative fixes, threshold changes, queue changes, tags, releases, promotion, pin updates, or default changes (`RK_TERMINAL_MUX`, `RK_TERMINAL_ENC`, tracing defaults stay untouched).
- Board-specific rendering changes, deprecation, or removal — out of scope of the Dec 21 revised plan.
- Executing T1–T6 tuning, soak, or human G2 qualification — stop after T0 with human G2 on hold.

### Design Decisions

#### Live Split-TTY Fixture on Normal Route Without Production Edits
**Decision**: Compose 1/4/9/16 live TTYs and the 2-TTY `surface-echo` sibling flood on the normal terminal route (`/$server/$window`) by setting `@rk_win_layout` to the canonical tree grammar (`h(tty,@id/tty)` / `v(h(...),...)`) using isolated borrowed windows on the same server, keeping `app/frontend/src/` and `app/backend/` completely untouched.
**Why**: `SurfaceLayout` → `TerminalFitTile` → `TerminalClient` already parses canonical split trees up to `MAX_LAYOUT_LEN = 512` (16 surfaces ≈ 170 chars) and has no `MAX_LIVE_RELAY_PANES` HTTP cap (that cap exists only in `board-page.tsx`), allowing authentic multi-TTY measurement with zero production edits.
**Rejected**: Adding a benchmark-only route or modifying `SurfaceLayout`/`board-page.tsx` — violates the strict zero-production-edits rule for T0.
*Introduced by*: 261221-g2xq-g2-tty-t0-surface-benchmarks

#### Distinct Schema v1 Keys for New Live-TTY Workloads
**Decision**: Keep `schema: 1` and all legacy keys (`echo_*`, `board_scale`) untouched while writing the new fixtures into distinct keys (`surface_echo_idle_ms`, `surface_echo_baseline_ms`, `surface_echo_tax_ms`, `surface_echo_under_flood_ms`, `surfaces_scale`, `surfaces_stress`).
**Why**: Guarantees historical G2 JSON snapshots remain 100% readable and comparable in `scripts/bench-terminal-report.mjs` and prevents accidental pooling across Board-based `echo` and split-TTY `surface-echo` fixtures.
**Rejected**: Reusing `echo_under_flood_ms` or `board_scale` for split-TTY results — risks silently mixing samples across incompatible fixtures.
*Introduced by*: 261221-g2xq-g2-tty-t0-surface-benchmarks

## Tasks

### Phase 1: Setup & Provenance

- [x] T001 Bootstrap fresh worktree (`just setup`), verify code equivalence (`git diff --stat 2d1ef94e3..4e0573c36`), build clean pinned `shllai/tmux` from git archive `b2eb1b7504f97863175de261dd8ead21b8380305` (`sh autogen.sh && ./configure && make -j4`), and record binary path, SHA256, and `stream-mux-paced` feature under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/` (strictly isolated `TMUX_TMPDIR`, `TMUX`/`TMUX_PANE` unset in probe subshell) <!-- R1 -->
- [x] T002 [P] Copy `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` verbatim to `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning.md` and verify zero byte diff <!-- R2 -->

### Phase 2: Core Implementation (Benchmark-Only Fixture)

- [x] T003 Extend `scripts/bench-terminal.sh` to accept opt-in `--only` tokens `surfaces` and `surface-echo` (preserving legacy defaults and flags, plus optional focus-rotation env passthrough) and update `app/frontend/playwright.bench.config.ts` to `1280×800` viewport, WebGL Chromium, `reducedMotion: "reduce"`, and adequate timeout for multi-surface runs <!-- R3 -->
- [x] T004 Implement the opt-in `surface-echo` workload in `app/frontend/tests/bench/terminal-bench.spec.ts` reusing the single-terminal idle echo trial (30 idle + 30 baseline + echo tax) and running the 25-trial sibling flood on two real split TTY tiles (`SurfaceLayout` → `TerminalFitTile` → `TerminalClient` via `@rk_win_layout` = `h(tty,@<flood>/tty)`), writing distinct `surface_echo_*` fields <!-- R4 -->
- [x] T005 Implement the opt-in `surfaces` workload (1, 4, 9, 16 real split TTYs on `SurfaceLayout` → `TerminalFitTile` → `TerminalClient`) and modular surface-health failure detector in `app/frontend/tests/bench/terminal-bench.spec.ts` (and optional bench-only helper under `app/frontend/tests/bench/`), capturing cold open, 30 s idle CPU, 60 s mixed CPU + ≥75 rotated-focus echo trials + 250 ms aligned-clock neighbor update delay (worst neighbor p99 + missing markers), separate flooding-neighbor and all-redrawing stress cases, bounds/overlap/marker/stall failure checks, and per-tile WebGL/fallback/context-loss/attach/FD telemetry <!-- R5, R6 -->
- [x] T006 Update `scripts/bench-terminal-report.mjs` to assemble, format, and validate both legacy Schema v1 fields and new `surface_echo_*`, `surfaces_scale`, and `surfaces_stress` fields without mixing fixtures, and expand `scripts/bench-terminal-report.test.mjs` with dual-schema and surface failure-detector unit tests (including deliberately stalled and misrouted cases) <!-- R6, R7 -->

### Phase 3: Verification, Clean Fixture Commit & 32 Serial T0 Runs

- [x] T007 Run pre-measurement verification gates in isolated subshells (`node --test scripts/bench-terminal-report.test.mjs`, live/harness detector self-verification proving deliberately stalled and misrouted surfaces fail detection, `just lint`, `just test-backend-race`, `just test-frontend`, `just test-e2e`, `just build`, smoke test of `surface-echo` and `surfaces`), confirm zero production diffs against `4e0573c36`, and commit the clean benchmark-only fixture + plan copy so all scored runs record `git_dirty: false` <!-- R6, R8 -->
- [x] T008 Execute all 32 serial local and `--wan` T0 runs (4 Latin-square rounds `A B D C`, `B C A D`, `C D B A`, `D A C B` per network; Round 1 `--only switch,surface-echo,flood,surfaces,go`, Rounds 2–4 `--only switch,surface-echo,flood,surfaces`) using the single clean committed fixture and pinned `shllai/tmux` binary under strict subshell-only tmux isolation (`unset TMUX TMUX_PANE`, fresh private `TMUX_TMPDIR`) and loopback `tc` qdisc verification before/after each run, saving all durable raw artifacts under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/` <!-- R9 -->
- [x] T009 Execute separate diagnostic trace runs for every suspect miss under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/<session>/diagnostics/` (strictly outside the 32 scored runs, leaving zero diagnostic/production edits in the repo) using aligned clocks and payload-free counts/timestamps to isolate the first delayed stage and test alternative hypotheses <!-- R9 -->

### Phase 4: Evidence Report & Ranked T1–T4 Action Plan

- [x] T010 Write `fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md` containing full provenance, code-equivalence proof, counts, validity audit, detector self-verification proof, durable artifact paths, pooled & per-run local/WAN tables, 2×2 factor decomposition & paired round diffs, per-miss attribution table (first delayed stage + reproducible evidence), and ranked actionable T1–T4 tasks (owning repo, scope, retests, blockers), keeping human G2 on hold <!-- R10 -->

## Execution Order

- T001 and T002 run first (T002 parallelizable with T001).
- T003 blocks T004 and T005; T004 and T005 precede T006 (or share schema contract with T006).
- T007 MUST commit the clean benchmark-only fixture (zero production edits) BEFORE T008 starts any of the 32 scored measurements.
- T008 runs all 32 runs strictly serially and blocks T009 (diagnostics target observed T0 misses) and T010.
- T009 blocks T010 (first delayed stage attribution feeds the T0 report and ranked T1–T4 tasks).

## Acceptance

### Functional Completeness

- [x] A-001 R1: Worktree ran `just setup`, code equivalence between `4e0573c36` and `2d1ef94e3` is verified with zero code diffs, and the pinned `shllai/tmux` binary built cleanly from archive `b2eb1b7504f97863175de261dd8ead21b8380305` has recorded SHA256 and observed `stream-mux-paced` feature without touching live daemons or `~/.local/share/hexokit/perf/g2-261219/results/p2s-review/`
- [x] A-002 R2: `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning.md` matches `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` byte-for-byte
- [x] A-003 R3: `scripts/bench-terminal.sh` accepts opt-in `--only` tokens `surfaces` and `surface-echo` without breaking legacy defaults, and `app/frontend/playwright.bench.config.ts` uses `1280×800`, WebGL Chromium, `reducedMotion: "reduce"`, and adequate timeout
- [x] A-004 R4: `surface-echo` executes 30 idle trials, 30 pure-tmux baseline trials, and 25 sibling-flood trials over two real split TTY tiles on `SurfaceLayout` (never Board) and emits distinct `surface_echo_*` fields
- [x] A-005 R5: `surfaces` executes 1, 4, 9, and 16 real split TTYs on `SurfaceLayout` capturing cold open, 30 s idle CPU, 60 s mixed CPU + ≥75 rotated-focus echo trials + 250 ms aligned-clock neighbor updates (worst neighbor p99 + missing markers), per-tile bounds/renderer/context-loss/attach/FD telemetry, and separate flooding-neighbor and all-redrawing stress tables
- [x] A-006 R6: Surface failure detector flags stalled, blank, hidden, overlapping, and misrouted tiles (`valid: false` + `failures[]`), and self-verification evidence proves detection on both a deliberately stalled surface and a misrouted marker before scoring
- [x] A-007 R7: `scripts/bench-terminal-report.mjs` and `scripts/bench-terminal-report.test.mjs` pass `node --test` and handle both legacy and new Schema v1 JSON without mixing fixture samples
- [x] A-008 R8: Zero production files (`app/backend/`, `app/frontend/src/`, `app/desktop/src/`, `configs/`) are modified vs `4e0573c36`, all required verification gates pass, and the benchmark-only fixture was committed cleanly before measurement so every scored run records `git_dirty: false`
- [x] A-009 R9: All 32 serial local/WAN T0 runs completed in exact Latin-square round order using the single clean fixture SHA and pinned `tmux` binary under verified subshell-only tmux/qdisc isolation, with durable raw artifacts under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/` and separate diagnostic attribution traces for suspect misses
- [x] A-010 R10: `fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md` is complete with provenance, counts, validity audit, artifact paths, pooled/per-run scorecards, 2×2 factor diffs, first delayed stage per miss with reproducible evidence, ranked actionable T1–T4 tasks (owning repo, scope, retests, blockers), and explicit G2 hold status

### Behavioral Correctness

- [x] A-011 R3, R4, R7: Legacy `just bench-terminal` workloads (`switch`, `echo`, `flood`, `board`, `go`) and historical Schema v1 JSON snapshots remain fully readable and unaffected
- [x] A-012 R8, R9: Zero speculative fixes, threshold changes, queue changes, tags, releases, promotion, pin, or default changes exist in the PR diff

### Scenario Coverage

- [x] A-013 R6, R7: Unit tests and pre-scoring self-check explicitly exercise deliberately stalled and misrouted surfaces plus both legacy and new reporter schemas
- [x] A-014 R8: Verification gates (`node --test scripts/bench-terminal-report.test.mjs`, `just lint`, `just test-backend-race`, `just test-frontend`, `just test-e2e`, `just build`) ran cleanly in isolated subshells

### Edge Cases & Error Handling

- [x] A-015 R9: Every scored run's transport (`observed_relay`, `observed_encoding`, fallback flags), clean tree (`git_dirty: false`), loopback qdisc/WAN verification (`wan.observed.verified`), and surface validity (`valid: true`) are audited; any invalid run is retained and documented rather than silently dropped
- [x] A-016 R1, R9: Subprocess/benchmark execution never touches live `xk serve` daemons, live user tmux servers, shared checkouts, or foreign loopback qdiscs

### Code Quality

- [x] A-017 Pattern consistency: Benchmark specs, helpers, and reporter changes match existing TypeScript/ESM/Bash style, use `execFileSync` with explicit argument arrays and timeouts (never shell strings), and avoid code duplication
- [x] A-018 Comment discipline: Comments state constraints/invariants only — no narration or change-ID/PR citations

## Notes

- Base branch is explicitly `hexokit-perf` (never `main`).
- Do NOT modify any production code under `app/backend/`, `app/frontend/src/`, `app/desktop/src/`, or `configs/`.
- In every test/demo/benchmark subshell ONLY: `unset TMUX TMUX_PANE` and `export TMUX_TMPDIR="$(mktemp -d /tmp/hk-rig.XXXXXXXX)"`. Never unset `TMUX` in the interactive agent shell itself.
- Stop after T0; human G2 remains on hold.

## Deletion Candidates

- None — this change adds opt-in live-TTY benchmark fixtures and reporting while intentionally preserving legacy workloads and Schema v1 compatibility.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Base and PR target branch is `hexokit-perf` only | Explicitly mandated by user prompt and plan; recorded via `fab status set-base-branch` | S:100 R:95 A:100 D:100 |
| 2 | Certain | Zero production edits; benchmark-only fixture committed cleanly before 32 T0 measurements | Explicitly mandated by prompt and Protocol #5 (`git_dirty: false`) | S:100 R:95 A:100 D:100 |
| 3 | Certain | Compose 1/4/9/16 split TTYs and 2-TTY `surface-echo` on the normal route via `@rk_win_layout` canonical tree grammar | `SurfaceLayout` supports `MAX_LAYOUT_LEN = 512` (16 tiles ≈ 170 chars) and has no `MAX_LIVE_RELAY_PANES` HTTP cap | S:95 R:90 A:95 D:95 |
| 4 | Certain | Configure bench viewport to `1280×800`, WebGL Chromium, `reducedMotion: "reduce"`, and sufficient `surfaces` timeout | Matches Isolation Protocol #3 and prevents false 5-minute timeouts on 1/4/9/16 multi-phase runs | S:90 R:90 A:90 D:85 |
| 5 | Certain | Store new fixture outputs under distinct Schema v1 keys (`surface_echo_*`, `surfaces_scale`, `surfaces_stress`) while keeping legacy keys intact | Prevents mixing fixtures and keeps legacy snapshots readable in `bench-terminal-report.mjs` | S:85 R:85 A:90 D:85 |
| 6 | Confident | Derive focused tile rotation across runs deterministically from run label/round index (with optional env override) | Satisfies focus rotation between runs while keeping A–D round comparisons deterministic | S:70 R:85 A:80 D:75 |
| 7 | Confident | Measure neighbor update delay from host emission timestamp (RTT-midpoint clock-aligned to browser monotonic time) to first `requestAnimationFrame` showing the sequence in xterm's active buffer | Satisfies aligned-clock emission-to-first-frame measurement using the same clock-alignment pattern already in `terminal-bench.spec.ts` | S:75 R:80 A:80 D:70 |
| 8 | Confident | Run diagnostic attribution traces for suspect misses strictly outside scored runs under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/<session>/diagnostics/`, discarding any temporary diagnostic instrumentation outside the repo | Satisfies plan's separate diagnostic build/trace requirement while keeping PR production-edit-free | S:75 R:80 A:75 D:75 |

8 assumptions (5 certain, 3 confident, 0 tentative).
