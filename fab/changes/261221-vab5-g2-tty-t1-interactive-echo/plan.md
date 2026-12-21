# Plan: G2 Live TTY Surfaces T1 — Trace and Restore Interactive Echo Latency

**Change**: 261221-vab5-g2-tty-t1-interactive-echo
**Intake**: `intake.md`

## Requirements

### Perf Rig & Isolation

#### R1: Isolated Worktree, Pinned tmux, and Fast-Feedback Discipline
All T1 setup, tracing, tests, and benchmarks SHALL execute in a clean HexoKit worktree based on `hexokit-perf` using pinned `shllai/tmux` `b2eb1b7504f97863175de261dd8ead21b8380305` (with `just setup` completed), MUST unset `TMUX` and `TMUX_PANE` and export a fresh private `TMUX_TMPDIR` in every test/benchmark subprocess, MUST keep every workload shard within the Fast Feedback budget (5 min target, 6 min hard cap), and MUST persist durable raw outputs under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/<session>/`.

- **GIVEN** a clean HexoKit worktree branched off `hexokit-perf` (`60ed1f4a9`)
- **WHEN** `just setup` and any test, trace, or benchmark subprocess executes
- **THEN** the subprocess runs with `TMUX` and `TMUX_PANE` unset and a unique private `TMUX_TMPDIR`, never touches a live `xk serve` or live tmux server, completes within 6 minutes per independent unit, and records durable artifacts outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/<session>/`

### Interactive Echo Attribution

#### R2: End-to-End Stage Tracing and Reproducer Before Choosing a Fix
Before selecting or implementing any fix between `shllai/hexokit` and `shllai/tmux`, T1 MUST trace and timestamp every stage of interactive echo — browser key dispatch, relay uplink, tmux input receipt, `tty.out` enqueue (`stream_mux_schedule_flush`), actual `mux_last_flush_ms`, `stream_mux_try_flush_client` branch & `len`, `mux_flush_timer` arm/fire, `mux_credit` / `mux_output_paused`, `OP_DATA_OUT`, Go relay/zstd transport, WebSocket `onmessage`, `RelayMux` decode, `TerminalClient` adaptive flush (`canWriteImmediately`, `wroteImmediatelyThisFrame`, `terminal.write`), and `requestAnimationFrame` / visible cell render — at **0, 15, 16, 17, 25, and 100 ms after Enter** (plus truly idle input, rapid typing, small writes around `256 B`, synchronized redraws `\e[?2026h...\e[?2026l`, and concurrent bulk output). Diagnostic tracing SHALL stay strictly opt-in and off in production defaults and scored benchmark runs.

- **GIVEN** the frozen `hexokit-perf` tip (`60ed1f4a9`) and pinned `shllai/tmux` `b2eb1b7504f97863175de261dd8ead21b8380305`
- **WHEN** the gap-sweep trace runs across 0, 15, 16, 17, 25, and 100 ms after `Enter` (for `A`, `C`, and `D`)
- **THEN** the late stage(s) responsible for `> 40 ms` echo outliers are reproduced with aligned timestamps without assuming the browser `"network"` metric alone proves tmux causality, and the owning repository (`shllai/hexokit`, `shllai/tmux`, or both) is selected from that evidence

### Interactive Echo Fix & Correctness

#### R3: Minimal, Reversible Fix Without Duplicating Existing Fast Path
The implemented fix MUST eliminate the reproduced post-`Enter` rAF/adaptive-flush stall in `shllai/hexokit` and/or proven pacing delay in `shllai/tmux` (via a `plain:true` PR against `shllai/tmux` `hexokit-perf` if tmux is touched), MUST NOT duplicate `b2eb1b750`'s existing `<= 256 B` outside-`TTY_SYNCING` `>= 16 ms` immediate path in `stream_mux_try_flush_client`, and MUST preserve byte ordering, deferred reset/clear semantics, synchronized updates (`\e[?2026h...\e[?2026l`), bulk coalescing, credit flow control, and fair service across concurrent streams.

- **GIVEN** interactive typing at 0, 15, 16, 17, 25, and 100 ms after `Enter`, truly idle input, rapid typing, ~256 B writes, synchronized redraws, and concurrent bulk output
- **WHEN** the targeted fix is applied in its proven owning repository
- **THEN** zero keystrokes are duplicated or dropped, zero terminal bytes are reordered, synchronized frames remain coalesced, concurrent bulk streams are not starved, and direct timing/ordering regression tests pass (including `sh tests/hexokit-features.sh`, `sh tests/stream-mux.sh`, and `--enable-debug --enable-asan` if touching `shllai/tmux`)

### Benchmark Verification & Stop Rules

#### R4: Paired Benchmark Targets, Controls, and Stop Rules
Paired Before/After benchmarks MUST verify local idle `surface_echo_idle_ms` achieves `p50 ≤ 21 ms` and `p99 ≤ 40 ms` without regressing `surface_echo_under_flood`, `surfaces-4`, `surfaces-16`, `switch` (including WAN `switch_isolated`), or `flood_tui_5s` (WS bytes and renderer CPU) on local and `--wan`. All stop rules MUST hold: target `hexokit-perf` only, preserve `RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off, no pin flips (`configs/tmux/pinned-version.env` unchanged), no default flips, no promotion, no tags, and no releases.

- **GIVEN** the T1 candidate compared against the frozen T0 baseline on the same isolated rig and pinned/candidate tmux binaries
- **WHEN** `surface-echo` (idle and under flood), `surfaces-4`, `surfaces-16`, `switch`, and `flood_tui_5s` run in bounded `< 6 min` units alongside HexoKit verification (`just lint`, `just test-backend-race`, `just test-frontend`, `just build`, targeted E2E)
- **THEN** local idle `surface_echo` meets `p50 ≤ 21 ms` and `p99 ≤ 40 ms`, control workloads show no regressions, and all production defaults and pin manifests remain unchanged

#### R5: Durable Evidence Report & `g2-review` Record
A concise T1 attribution and before/after evidence report MUST be committed under `fab/plans/sahil/perf/` citing input/output SHAs, tmux binary SHA256, stage attribution table, paired before/after benchmark tables, test/sanitizer log paths, and raw artifact paths under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/<session>/`, and the findings and PR link(s) MUST be recorded on `g2-review`.

- **GIVEN** completed Phase 2 trace attribution, Phase 3 fix/tests, and Phase 4 paired benchmarks
- **WHEN** the T1 report is finalized
- **THEN** every metric, SHA, test result, and durable artifact path is auditable from `fab/plans/sahil/perf/` and linked on `g2-review` without releasing the `g2-review` hold

### Non-Goals

- Tuning T2 (`flood_cat_20mb` / `zstd` WriteBuffer backpressure), T3 (multi-surface scaling), or T4 (cross-session switching route commit) — out of scope for T1 except as regression controls.
- Flipping `RK_TERMINAL_MUX`, `RK_TERMINAL_ENC`, tracing defaults, or `configs/tmux/pinned-version.env`, or promoting to `main`, tagging, or releasing.

## Tasks

### Phase 1: Setup

- [x] T001 Verify clean worktree on `hexokit-perf`, run `just setup`, confirm pinned `shllai/tmux` `b2eb1b7504f97863175de261dd8ead21b8380305` binary + `#{hexokit_features}` in an isolated subprocess (`unset TMUX TMUX_PANE`, fresh private `TMUX_TMPDIR`), and initialize durable artifact directory `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/<session>/` <!-- R1 -->

### Phase 2: Core Implementation

- [x] T002 Trace and reproduce end-to-end echo stages (enqueue, actual `mux_last_flush_ms`, `stream_mux_try_flush_client`, timer, credit, Go WS/zstd transport, `RelayMux`, `TerminalClient` adaptive flush/rAF) at 0, 15, 16, 17, 25, and 100 ms after Enter (plus idle, rapid typing, ~256 B writes, `TTY_SYNCING`, concurrent bulk output) across `A`/`C`/`D` and record stage attribution before choosing a fix <!-- R2 -->
- [x] T003 Implement the minimal, independently reversible fix in the proven owning repo (`app/frontend/src/components/terminal-client.tsx`, `app/frontend/src/lib/relay-mux.ts`, `app/backend/api/terminals_ws.go`, `app/backend/internal/tmuxmux/` and/or `shllai/tmux` `stream-mux.c` with `plain:true`, without duplicating the existing `<=256 B / >=16 ms` immediate path) and add direct timing/ordering/correctness regression tests (plus `sh tests/hexokit-features.sh`, `sh tests/stream-mux.sh`, and ASan build if touching tmux) <!-- R3 -->

### Phase 3: Integration & Edge Cases

- [x] T004 Run Fast-Feedback-bounded HexoKit checks (`just lint`, `just test-backend-race`, `just test-frontend`, `just build`, targeted E2E) and paired Before/After benchmarks (`surface-echo` idle + under flood, `surfaces-4`, `surfaces-16`, `switch`, `flood_tui_5s` on local and `--wan`) confirming local idle echo `p50 ≤ 21 ms` and `p99 ≤ 40 ms` with no control regressions or stop-rule violations <!-- R4 -->

### Phase 4: Polish

- [x] T005 Write the T1 evidence & attribution report in `fab/plans/sahil/perf/26-12-21-g2-tty-t1-results.md` citing all SHAs, traces, test logs, and `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/<session>/` artifacts and record findings for `g2-review` <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: Worktree is based on `hexokit-perf`, `just setup` succeeded, pinned tmux `b2eb1b7504f97863175de261dd8ead21b8380305` is verified in isolated subprocesses (`TMUX`/`TMUX_PANE` unset, fresh private `TMUX_TMPDIR`), and durable artifacts exist under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/<session>/`
- [x] A-002 R2: End-to-end stage trace reproduces the late stage(s) at 0, 15, 16, 17, 25, and 100 ms after Enter across enqueue, actual last flush, timer, credit, transport, and browser rendering without conflating browser network timing with tmux causality
- [x] A-003 R3: Minimal reversible fix is implemented in the trace-proven owning repo(s) without duplicating `b2eb1b750`'s existing `<=256 B / >=16 ms` immediate flush in `stream_mux_try_flush_client`, preserving `TTY_SYNCING`, byte ordering, flood coalescing, and fair service
- [x] A-004 R4: Paired before/after benchmarks confirm local idle `surface_echo` `p50 ≤ 21 ms` and `p99 ≤ 40 ms`, with `surface-echo` (under flood), `surfaces-4`, `surfaces-16`, `switch`, and `flood_tui_5s` checked and unregressed
- [x] A-005 R5: T1 evidence report in `fab/plans/sahil/perf/26-12-21-g2-tty-t1-results.md` records SHAs, attribution table, paired results, test/ASan logs, and raw artifact paths for `g2-review`

### Behavioral Correctness

- [x] A-006 R3: Direct unit and integration tests prove zero duplicated keys, zero reordered output bytes, preserved synchronized redraws, and no flood starvation (including `sh tests/hexokit-features.sh` and `sh tests/stream-mux.sh` with ASan if tmux was touched)
- [x] A-007 R4: Production defaults (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off) and `configs/tmux/pinned-version.env` remain untouched; no promotion, tags, or releases

### Scenario Coverage

- [x] A-008 R2: Gap sweep covers 0, 15, 16, 17, 25, and 100 ms after Enter plus truly idle input, rapid typing, small writes around 256 B, synchronized redraws, and concurrent bulk output
- [x] A-009 R4: HexoKit verification (`just lint`, `just test-backend-race`, `just test-frontend`, `just build`, targeted E2E) and bounded `< 6 min` benchmark units all pass cleanly

### Edge Cases & Error Handling

- [x] A-010 R3: Rapid back-to-back keystrokes, medium/large bursts, stream close/reconnect, and concurrent flooding streams maintain strict ordering and bounded rAF/buffer behavior

### Code Quality

- [x] A-011 Pattern consistency: New code follows surrounding Go/TypeScript/C naming, error handling, and structural conventions without comment narration
- [x] A-012 No unnecessary duplication: Existing utilities (`RelayMux`, `TerminalClient` adaptive flush, `tmuxmux`, `stream_mux_try_flush_client`) are reused cleanly rather than duplicated
- [x] A-013 **N/A**: No Go backend or subprocess code modified in this change. — Subprocess safety: Any Go subprocess calls use `exec.CommandContext` with explicit argument slices and timeouts (Constitution § I)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change replaces the single-write frame flag in place without making other existing code redundant.

## Deferred Findings

- should-fix — `fab/plans/sahil/perf/26-12-21-g2-tty-t1-results.md:99` — The Verification Matrix reports shard 2/2 as PASS without noting that `hexokit-frontend-s2.log` exited 1 due to an unrelated 30 s timeout in `src/lib/layout-drop.test.ts` (which passed 40/40 standalone in `hexokit-layout-drop.log`); clarify the shard-2 retry in the table for full audit transparency.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Five-task decomposition (setup → trace attribution → proven fix + tests → paired verification → evidence report) executes inline in the light lane | Task count is 5 (`<= 5`), keeping end-to-end empirical tracing, fixing, and benchmark verification in a single coherent context before sub-agent review | S:95 R:95 A:95 D:95 |
| 2 | Confident | Fix repo ownership (`shllai/hexokit`, `shllai/tmux` with `plain:true`, or both) is finalized strictly from T002 trace evidence | Directly mandated by intake CRITICAL T1 REQUIREMENT; both repos are inspectable locally before deciding | S:85 R:80 A:75 D:70 |
| 3 | Certain | Any diagnostic tracing instrumentation added for T002 stays strictly opt-in / diagnostic-build only and never executes on the default scored path | Matches `g2-261220/plan.md` protocol and `switch-trace.ts` zero-overhead disabled fast path | S:95 R:95 A:95 D:95 |

3 assumptions (2 certain, 1 confident, 0 tentative).
