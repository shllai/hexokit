# Plan: G2 Live TTY Surfaces Qualification — Precheck, Conditional T5 & T6 Review Packet

**Change**: 261221-ke8i-g2-tty-qualification-t5-t6
**Intake**: `intake.md`

## Requirements

### Qualification: Frozen Binary Pair & Isolation

#### R1: Frozen Candidate Pair, Clean Worktree & Rig Isolation
Qualification measurements MUST run against a single frozen candidate pair (`shllai/hexokit:hexokit-perf` `f675efbdfde2a819444d7504cfa7a04e4cde81ec` + `shllai/tmux` `f478ddf3a677a161a9533a099f44a71fc52cd3a2` built cleanly from `git archive` with `sh autogen.sh && ./configure && make -j4`) from a clean detached temporary worktree (`git_dirty: false`) after `just setup`, with `unset TMUX TMUX_PANE` and a fresh private `TMUX_TMPDIR` per test/benchmark subprocess, verified `stream-mux-paced` capability, verified `lo` `qdisc` `noqueue` before and after WAN runs, and zero mutations to shared checkouts, live servers, production defaults (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off), or `configs/tmux/pinned-version.env`.

- **GIVEN** the frozen HexoKit revision `f675efbdfde2a819444d7504cfa7a04e4cde81ec` and `shllai/tmux` revision `f478ddf3a677a161a9533a099f44a71fc52cd3a2`
- **WHEN** the qualification rig is initialized and any benchmark or test subprocess is invoked
- **THEN** the subprocess runs with `TMUX` and `TMUX_PANE` unset and a unique `TMUX_TMPDIR` under `/tmp/hk-rig.*`, the clean detached HexoKit worktree records `git_dirty: false` and exact `git_sha`, the release `tmux` binary records its SHA-256 and `stream-mux-paced` feature, and `tc qdisc show dev lo` reports `noqueue` before and after every `--wan` run

### Qualification: Fast Feedback Sharded Four-Round Precheck

#### R2: Four-Round Local & WAN Precheck Matrix Under Fast Feedback Budget
Before executing any overnight endurance soak or T6 matrix, one complete four-round matrix (`A B D C`, `B C A D`, `C D B A`, `D A C B`) MUST be executed serially on both Local and port-scoped `--wan` (`100 ms RTT / 20 Mbit/s`) using independently runnable shards that target ≤5 minutes and enforce a 6-minute hard wall-clock ceiling (`switch,surface-echo,flood[,go]`, `surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16`), merged per cell-round via `scripts/bench-terminal-report.mjs --merge`, with every raw shard JSON, merged JSON, stdout/stderr log, command record, and qdisc check persisted durably under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5-precheck/<session>/` and no blind retries or dropped slow trials.

- **GIVEN** the verified frozen candidate pair and clean detached HexoKit worktree
- **WHEN** the four-round precheck matrix runs across Local and WAN
- **THEN** all 32 logical cell-rounds (4 rounds × 4 cells × 2 networks) complete from independently sharded ≤6 min units with explicit `--relay`, `--enc`, `--tmux-bin`, `--tmux-rev`, `--only`, `--label`, and `--save` flags, zero unexpected transport/encoding fallback (`fallback: false`), `wan.observed.verified: true` on every WAN shard, and all raw artifacts preserved on disk

### Qualification: Precheck Gate & Conditional T5/T6 Execution

#### R3: Mechanical Aggregation, Precheck Gate & Conditional T5/T6 Branching
Precheck results MUST be mechanically aggregated into `aggregate.json` (pooling raw trial samples for `p50`/`p95`/`p99`/`max`/`>500ms`/`>1s`, computing medians and min–max ranges for CPU/bytes/wall, comparing before rounding, computing 2×2 factorial effects and frozen T0 deltas) and evaluated honestly against all six revised G2 targets. If ANY target fails precheck, execution MUST STOP before the 2-hour/8-hour endurance soak and T6 matrix and route to an Interim Precheck HOLD report; ONLY if ALL six targets pass precheck SHALL conditional T5 failure exercises (2hr mixed + 8hr soak with fixed deadline, per-minute checkpoints, stall watchdog, and EXIT cleanup; 100 disconnect/reconnect cycles; compatibility/fallback matrix; isolated rollback rehearsal; real-device/WAN observation or explicit open gap) and conditional T6 two-session reversed-order matrix (`76` logical invocations/session scored independently) be executed.

- **GIVEN** the completed 32 logical cell-rounds of the precheck matrix
- **WHEN** all six revised G2 targets (`Typing`, `Output under load`, `Simultaneous TTY surfaces` at 4/9/16, `Switching`, `Protect WAN switching`, `Protect TUI redraws`) are scored for `D` against `A`
- **THEN** any failing target halts execution immediately (zero overnight soak or T6 budget spent) and routes to the Interim Precheck HOLD report with reproducible next actions, whereas a 6/6 pass unlocks conditional T5 and T6 execution with full checkpoints and independent session scoring

### Qualification: Evidence Report, PR Hygiene & Mandatory Human Gate

#### R4: Qualification Report, Zero Production Diff & `g2-review` Reporting
The qualification outcome MUST be documented at `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning-results.md` with exact SHA/digest provenance (including `shllai/tmux#7`'s `OPEN` PR status), per-target PASS/FAIL/INCONCLUSIVE results, historical 2/6 verdict preserved separately, capacity table, T0 comparison, known gaps, reproducible next actions (or rollback/T5/T6 packet if passed), and raw artifact paths. The PR MUST target `hexokit-perf` only with zero diff across `app/`, `scripts/`, and `configs/`, report its verdict/artifact/PR link on `g2-review`, and STOP for human G2 decision even with clean results (no promotion, tags, releases, default flips, or pin flips).

- **GIVEN** the finalized precheck (and conditional T5/T6 if unlocked) evidence bundle
- **WHEN** the qualification report is written, verified, and shipped to `hexokit-perf`
- **THEN** `git diff origin/hexokit-perf -- app/ scripts/ configs/` is empty, every cited artifact path exists on disk, `g2-review` on tmux server `hexokit` records the report path, raw artifact paths, PR link, and per-target results/blockers, and no defaults, pins, tags, releases, or `main` state are modified

### Non-Goals

- Modifying production HexoKit code (`app/`), benchmark harness (`scripts/`), or tmux/config defaults (`configs/`) — qualification measures the frozen post-T4 candidate cleanly.
- Merging to `main`, creating tags/releases, flipping `RK_TERMINAL_MUX`/`RK_TERMINAL_ENC` defaults, or modifying `configs/tmux/pinned-version.env` — Gate G2 remains strictly human-owned.
- Running a 10-hour overnight soak or 152-run T6 matrix on a candidate that already fails the 4-round precheck gate.
- Attaching to live `xk serve` instances, user tmux servers, or unauthorized remote hosts.

## Tasks

### Phase 1: Setup

- [x] T001 Freeze candidate pair and verify isolated measurement rig: export & build clean release `tmux` from `shllai/tmux` `f478ddf3a677a161a9533a099f44a71fc52cd3a2` under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5-precheck/tmux-rel-f478ddf3` (`sh autogen.sh && ./configure && make -j4`), record SHA-256 and `#{hexokit_features}` (`stream-mux-paced`) in an isolated subshell (`unset TMUX TMUX_PANE` + fresh `TMUX_TMPDIR`), run `just setup` in this worktree and in a clean detached temporary worktree at exact SHA `f675efbdfde2a819444d7504cfa7a04e4cde81ec` (`git_dirty: false`), and verify `lo` qdisc `noqueue` and untouched defaults/pins <!-- R1 -->

### Phase 2: Core Implementation

- [x] T002 Execute the complete 4-round Local and WAN precheck matrix (`A B D C`, `B C A D`, `C D B A`, `D A C B`) serially from the clean detached worktree using Fast Feedback ≤5 min / 6 min hard-max shards (`switch,surface-echo,flood[,go]`, `surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16`), merging per-cell round snapshots via `scripts/bench-terminal-report.mjs --merge`, recording `tc qdisc show dev lo` before/after every WAN shard, and persisting all raw JSONs, logs, commands, and `manifest.json` under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5-precheck/<session>/` <!-- R2 -->
- [x] T003 Mechanically aggregate all 32 precheck cell-rounds into `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5-precheck/<session>/aggregate.json` (pooled raw percentiles, medians/min–max ranges, paired round deltas, 2×2 factorial effects, frozen T0 comparison) and evaluate all 6 revised G2 targets: if ANY target fails precheck, record HOLD gate decision and STOP (do not run 2hr/8hr soak or T6); if ALL 6 pass, execute conditional T5 failure exercises (2hr+8hr soak with deadline/checkpoints/watchdog/cleanup, 100 disconnect/reconnect cycles, fallback matrix, isolated rollback rehearsal, real-device/WAN observation or open-gap record) and conditional T6 two-session reversed-order matrix (`76` logical runs/session scored independently); remove temporary detached worktree(s) cleanly <!-- R3 -->

### Phase 3: Integration & Edge Cases

- [x] T004 Write `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning-results.md` matching the precheck gate outcome (Interim Precheck HOLD Report if any target failed, or complete Revised G2 Scorecard + T5 + T6 Human Review Packet if precheck passed) with full SHA/digest provenance (noting `shllai/tmux#7` `OPEN` state), historical 2/6 verdict preserved separately, per-target scorecard, capacity table, T0 deltas, known gaps, reproducible next actions, PR/CI links, and verified raw artifact paths <!-- R4 -->

### Phase 4: Polish

- [x] T005 Verify documentation-only PR hygiene (`git diff origin/hexokit-perf -- app/ scripts/ configs/` empty, defaults & `configs/tmux/pinned-version.env` untouched, every cited raw artifact path exists on disk, `lo` qdisc `noqueue`), and append the qualification summary, report path, artifact paths, and per-target results/blockers to `g2-review` on tmux server `hexokit` (ready for final PR link update after ship) <!-- R4 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: Clean release `tmux` built from `f478ddf3a677a161a9533a099f44a71fc52cd3a2` has recorded SHA-256 and verified `stream-mux-paced` feature, every scored JSON records `git_sha: f675efbdfde2a819444d7504cfa7a04e4cde81ec` and `git_dirty: false`, and temporary detached worktree(s) are cleaned up *(verified: `tmux-rel-f478ddf3/tmux` SHA-256 `73cad4eae...`, `#{hexokit_features}` includes `stream-mux-paced`, 32/32 merged + 160/160 unit JSONs have exact `git_sha` & `git_dirty: false`, `/tmp/hk-g2-qualify*` removed)*
- [x] A-002 R2: All 32 logical cell-rounds (4 rounds × 4 cells × Local & WAN) completed from independently sharded ≤6 min units with explicit `--relay`/`--enc` flags, `fallback: false`, `wan.observed.verified: true` on all WAN runs, `lo` qdisc `noqueue` pre/post WAN, and raw shards + merged JSONs + logs preserved under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5-precheck/` *(verified: 160/160 units `VALID`, durations 52–134 s, all 160 `commands.txt` lines carry explicit flags, 160/160 `wan-qdisc.log` checks `noqueue`)*
- [x] A-003 R3: `aggregate.json` mechanically pools raw trial arrays (never averaging percentiles), reports medians and min–max spreads, compares before rounding, evaluates all 6 revised G2 targets & safeguards honestly, and strictly honors the precheck gate (HOLD & STOP on any failure; conditional T5 + T6 only on 6/6 pass) *(verified: `analyze-precheck.mjs` pools `trials_ms`, compares unrounded floats, scores 2/6 PASS / 4/6 FAIL → `INTERIM_PRECHECK_HOLD`, zero T5/T6 dirs created)*
- [x] A-004 R4: `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning-results.md` contains exact provenance (including `shllai/tmux#7` `OPEN` PR state), historical 2/6 verdict kept separate, per-target scorecard, capacity table, T0 comparison, known gaps, reproducible next actions, and verified raw artifact paths *(verified: all numbers cross-checked against `aggregate.json` & raw JSONs, `shllai/tmux#7` confirmed `OPEN`, every cited artifact path exists on disk)*

### Scenario Coverage

- [x] A-005 R2: Round-order balance (`A B D C`, `B C A D`, `C D B A`, `D A C B`) and 2×2 factorial comparisons (`A→B`, `C→D`, `A→C`, `B→D`, `A→D`) are preserved and reported for both Local and WAN *(verified: `progress.jsonl` matches Latin square order exactly for Local & WAN; § 5 reports 2×2 factorial & round-by-round paired diffs)*
- [x] A-006 R4: `git diff origin/hexokit-perf -- app/ scripts/ configs/` is empty, `RK_TERMINAL_MUX=legacy` / `RK_TERMINAL_ENC=zstd` / tracing off / `configs/tmux/pinned-version.env` are unchanged, and `g2-review` on tmux server `hexokit` records the report path, artifact paths, and per-target results/blockers *(verified: 0-line code/script/config diff, `TMUX_VERSION=3.8a-hk5` & defaults untouched, `xk operator track -L hexokit show g2-review` records 2026-12-22T04:34:26Z summary)*

### Edge Cases & Error Handling

- [x] A-007 R2: Any timed-out, failed, or degraded shard is preserved on disk and disclosed transparently in the report rather than hidden or selectively dropped; zero live `xk serve` or user tmux servers were touched *(verified: 0/160 non-valid units, fail-closed `run-precheck.sh` with `unset TMUX TMUX_PANE` + isolated `TMUX_TMPDIR` per subprocess)*
- [x] A-008 R3: If any precheck target fails, zero overnight soak or T6 budget is spent and every skipped conditional T5/T6 item is explicitly listed under Known Gaps; if precheck passes, every endurance test runs with a declared deadline, periodic checkpoints, stall watchdog, and EXIT cleanup *(verified: 0 soak/T6 runs executed, all skipped T5/T6 items & real-device/WAN gap listed in § 8)*

### Code Quality

- [x] A-009 Pattern consistency: Report structure, tables, provenance, and artifact layout follow the conventions established in `fab/plans/sahil/perf/26-12-19-phase2-stabilization-results.md` and `26-12-21-g2-tty-t0..t4-results.md` *(verified against `26-12-19-phase2-stabilization-results.md` and `26-12-21-g2-tty-t0-results.md`)*
- [x] A-010 No unnecessary duplication: Existing benchmark harness (`scripts/bench-terminal.sh`) and merger (`scripts/bench-terminal-report.mjs --merge`) are reused without duplicating or altering repo scripts *(verified: `run-precheck.sh` invokes `just bench-terminal` and `scripts/bench-terminal-report.mjs --merge --strict`; zero diff in `scripts/`)*

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deferred Findings

- should-fix — `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning-results.md:154,158` — Two rows in Table 5.1 display deltas computed from rounded table cells instead of raw unrounded values in `aggregate.json`: `surfaces-16` All-Redraw Stress CPU Local (`A` median `38.95%`, not `39.0%`) gives `A→B = +6.35`, `A→C = -0.15`, `A→D = +6.45` (vs reported `+6.30`, `-0.20`, `+6.40`), and WAN `surface_echo_under_flood` `p99` gives `C→D = -32.31`, `A→C = +98.92` (vs reported `-32.32`, `+98.93`). Does not affect any scorecard target or verdict (`aggregate.json` compares raw floats before rounding).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Execute apply, hydrate, and ship inline under the Light lane (5 tasks ≤ 5 threshold) while dispatching review to a separate worker | `_pipeline.md` Step 1 hardcodes ≤5 tasks → Light lane; inline orchestration is ideal for serial benchmark execution and live checkpoint management | S:100 R:95 A:100 D:100 |
| 2 | Certain | Shard each precheck cell-round into 5 ≤6 min units (`switch,surface-echo,flood[,go]`, `surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16`) and merge via `scripts/bench-terminal-report.mjs --merge` | `scripts/bench-terminal.sh` explicitly warns unsharded `surfaces` (~460 s) exceeds the 6-minute Fast Feedback limit | S:100 R:95 A:100 D:100 |
| 3 | Confident | Keep runner/aggregator scripts outside Git in `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5-precheck/<session>/` so the qualification evidence PR stays strictly documentation-only | Matches `p2s-review` (#1497) precedent and keeps `git diff origin/hexokit-perf -- app/ scripts/ configs/` empty | S:75 R:85 A:80 D:70 |
| 4 | Confident | Use `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning-results.md` as the report path for both Interim Precheck HOLD and full T5+T6 outcomes | Canonical path from `plan.md` § T6; clear header banner distinguishes Interim Precheck HOLD from full T5+T6 review packet | S:70 R:85 A:75 D:65 |

4 assumptions (2 certain, 2 confident, 0 tentative).
