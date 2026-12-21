# Plan: G2 Live TTY Surfaces T4 — Cut Local Cross-Session Switching Below 15ms

**Change**: 261221-y046-g2-tty-t4-cross-session-switch
**Intake**: `intake.md`

## Requirements

### Measurement & Isolation: Phase 1 Switch Stage Profile

#### R1: Isolated Worktree Setup & Post-T3 Stage-by-Stage Switch Baseline
All T4 setup, profiling, tests, and benchmarks SHALL execute in this fresh `hexokit-perf`-based worktree (`just setup`) with `TMUX` and `TMUX_PANE` unset and a fresh private `TMUX_TMPDIR` (`mktemp -d /tmp/hk-rig.XXXXXXXX`) in every test/benchmark subprocess, using the reviewed experimental `shllai/tmux` binary from T1 (`/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/261221-t1/tmux-t1-rel/tmux`, SHA `f478ddf3a677a161a9533a099f44a71fc52cd3a2`, SHA256 `73cad4eae8f068e79fca049cb75c819279f713733992395475d41ff26c9c2cf7`). Every benchmark shard MUST target `≤ 5 min` and enforce the `6 min` Fast Feedback wall-clock limit, saving raw artifacts outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T4/<session>/`. Before modifying production code, Phase 1 MUST capture a clean post-T3 (`b64f44489`) baseline (`--only switch --trace-switch` on Local and `--wan` for `A` and `D`) separating route commit (`route_update`), focus handoff, first fresh target glyph (`xterm_write_complete`), animation-frame observation (`first_raf_observed` / `switch_cross_session_ms`), and actual paint, while inspecting the slowest local trials and every WAN switch trial above `500 ms`.

- **GIVEN** a clean post-T3 worktree (`b64f44489`) with `just setup` completed and loopback `qdisc` verified `noqueue`
- **WHEN** bounded `--only switch --trace-switch` shards run on Local and `--wan` for `A` (`legacy/none`) and `D` (`mux/zstd`) with `unset TMUX TMUX_PANE` and a fresh private `TMUX_TMPDIR`
- **THEN** each shard completes within 6 minutes with durable JSON/logs saved under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T4/`
- **AND** Phase 1 identifies the exact millisecond breakdown between `click`, `xterm_write_complete`, `route_update`, focus, `first_raf_observed`, and actual paint, plus slowest-trial and WAN `> 500 ms` causes

### Frontend Switch Scheduling: First-Frame Route & Terminal Commit

#### R2: Eliminate Unnecessary Scheduling Delay Between `xterm_write_complete` and `route_update`
In `app/frontend/src/app.tsx` and `app/frontend/src/components/terminal-client.tsx`, the cross-session eager switch path MUST eliminate demonstrated scheduling delays between `xterm_write_complete` (~`7.7 ms` p50) and `route_update` / target readiness / focus so `route_update`, target focus, and the first fresh target glyph commit on the **first animation frame** after the fresh target bytes are written — targeting local `switch_cross_session_ms p50 < 15 ms` and strictly faster than `A` (`legacy/none`) at `p50`, `p95`, and `p99`. The implementation MUST:
- Keep the original `switch_cross_session_ms` `requestAnimationFrame` assertion in `app/frontend/tests/bench/terminal-bench.spec.ts` completely unmodified (never weaken target checks).
- Never expose or present stale outgoing window buffer content as fresh target content (any target readiness / test-registry alignment MUST occur strictly after `consumePendingReset()` and fresh target bytes have been written to xterm).
- Preserve `revert()` symmetry so any rejected, mismatched, superseded, or abandoned eager switch restores stream, identity refs, focus, and registry state cleanly to the origin window with zero leaked timers or callbacks.
- Keep any diagnostic stage additions in `app/frontend/src/lib/switch-trace.ts` strictly opt-in behind `isSwitchTraceEnabled()` with zero overhead when disabled.
- If 60 Hz display cadence still bounds the animation-frame metric after demonstrated software scheduling waits are removed, document the exact frame distribution honestly and leave the target open rather than loosening assertions.

- **GIVEN** a desktop terminal session on `stream-mux` (`D`: `mux/zstd`) switching cross-session from window `A` to window `B` on localhost
- **WHEN** the user clicks target window `B` in the sidebar
- **THEN** `OP_SWITCH` dispatches immediately, `consumePendingReset()` + fresh target bytes commit in `xterm_write_complete`, and `route_update`, focus, and target readiness land on the first animation frame without waiting an extra `20 ms` fallback or multi-frame passive deferral
- **AND** `switch_cross_session_ms` is strictly faster than `A` at `p50`, `p95`, and `p99` while keeping `terminal-bench.spec.ts` unmodified
- **AND** if `selectWindow` rejects or mismatches before confirmation, `revert()` cleanly restores the origin stream, URL, and terminal state

### Correctness & Lifecycle Replay Hardening

#### R3: Zero Stale Selection Reversals, Zero Misdirected Keystrokes & Full Replay Coverage
Cross-session and same-session switching MUST preserve strict correctness across all edge-case replays, verified by both unit tests (`app/frontend/src/app.test.tsx`, `app/frontend/src/components/terminal-client.test.tsx`, `app/frontend/src/lib/switch-overlay.test.ts`, `app/frontend/src/lib/switch-trace.test.ts`) and real-tmux Playwright E2E (`app/frontend/tests/e2e/switch-selection-reversal.spec.ts`):
- **Delayed / out-of-order selection replies** (`POST /api/windows/:id/select` for B settling after A's newer select) MUST never reverse selection or revert an eager switch back to stale B.
- **Rapid `A → B → A`** (same-session and cross-session) MUST settle cleanly on the final target with fresh content and zero stale reversals.
- **External tmux changes** (`tmux select-window`) MUST continue to move the active tab via SSE writeback when no live user overlay supersedes them.
- **Browser Back / Forward** MUST align tmux, commit the target route and buffer cleanly, and leave no dangling eager switch state.
- **Borrowed windows (`@N/tty` isolated tiles)** MUST keep independent `isolate: true` stream identity and never cross-wire eager `primarySwitchDispatchRef` onto borrowed tiles.
- **Close & reconnect** (target window killed `4004`, `/ws/terminals` socket drop/reconnect during switch) MUST recover cleanly without wedged overlays, stale buffers, or leaked listeners.
- **First visible content & keystroke destination**: every replayed switch MUST verify fresh target content (never stale outgoing content presented as fresh) and verify keystrokes typed immediately after switching land exclusively in the intended target tmux pane.

- **GIVEN** real tmux sessions exercising delayed `POST /select` replies, rapid `A → B → A` (same-session & cross-session), external `tmux select-window`, browser Back/Forward, home tabs with borrowed `@N/tty` tiles, and window close / socket reconnect
- **WHEN** the user switches tabs and immediately sends test keystrokes
- **THEN** zero stale selection reversals occur, zero stale outgoing content is presented as fresh, borrowed tiles keep their own state, and 100% of test keystrokes arrive exclusively in the intended target tmux pane

### Verification, Controls, Findings Report & Stop Rules

#### R4: Paired Local & WAN Verification, Qualification, T4 Report & Stop Rules
Before merge to `hexokit-perf`, the candidate MUST pass:
- Clean (`git_dirty: false`) paired Local and `--wan` bounded benchmark shards (`--only switch` without tracing for scored `D` vs `A`, plus `--only switch --trace-switch` for stage breakdown & frame distribution) verifying `switch_isolated_ms` `p95/p99 ≤ A` with `0` trials `> 1 s` and auditing every WAN switch `> 500 ms` (if any).
- Required control checks on Local and `--wan`: `surface-echo` (Local idle `p50 ≤ 21 ms`, `p99 ≤ 40 ms` preserved), `flood` (`flood_tui_5s` & `flood_cat_20mb`), and `surfaces` spot-check (`surfaces-4` / `surfaces-16`) confirming no regressions.
- Full qualification inside isolated `TMUX_TMPDIR` subshells: `just lint`, `just test-backend-race`, `just test-frontend` (sharded), `just build`, and targeted Playwright E2E (`switch-selection-reversal.spec.ts`, `window-switch-transition.spec.ts`, `window-switch-waiting.spec.ts`, `external-switch-follow.spec.ts`, `connection-budget.spec.ts`, `echo-latency.spec.ts`).
- Durable findings report at `fab/plans/sahil/perf/26-12-21-g2-tty-t4-results.md` containing input/output SHA pair, stage breakdown (route commit, focus, first fresh glyph, rAF observation, actual paint), slowest-trial & WAN `> 500 ms` audit, 60 Hz frame distribution, replay test results, paired Local & WAN scorecards, raw artifact paths under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T4/`, and PR link recorded on `g2-review`.
- Strict stop rules: zero `shllai/tmux` edits, zero `configs/tmux/pinned-version.env` edits, zero default flips (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off), zero promotions to `main`, zero tags, and zero releases.

- **GIVEN** the T4 candidate committed cleanly on `hexokit-perf`
- **WHEN** all paired Local & WAN shards, controls, and qualification checks finish and `fab/plans/sahil/perf/26-12-21-g2-tty-t4-results.md` is reviewed alongside `git diff origin/hexokit-perf`
- **THEN** every scored run records `git_dirty: false` and `lo` `qdisc` `noqueue` pre & post, all replay and qualification checks pass, and all stop rules remain intact

### Non-Goals

- Changes to `shllai/tmux` or `configs/tmux/pinned-version.env` — T4 targets `shllai/hexokit` `hexokit-perf` exclusively.
- Weakening or altering the `switch_cross_session_ms` `requestAnimationFrame` assertion in `app/frontend/tests/bench/terminal-bench.spec.ts` — explicitly prohibited by `g2-261220/plan.md` § T4 and Constitution § Test Integrity.
- Multi-surface idle CPU / all-redraw tuning — tracked under T3.
- Overnight soak, 100-cycle chaos, or real-hardware mobile/desktop WAN matrix — owned by T5.
- Default/pin flips, promotion to `main`, tags, or releases — prohibited by stop rules.

### Design Decisions

#### Measure-First Stage Attribution Before Removing Eager-Route Delay
**Decision**: Capture a post-T3 Local & WAN `--trace-switch` baseline separating `xterm_write_complete`, `route_update`, focus, `first_raf_observed`, and actual paint before editing `app.tsx` / `terminal-client.tsx`, and optimize only the demonstrated scheduling waits.
**Why**: T0 traces already localized ~20 ms to the `xterm_write_complete → route_update` gap and ~14 ms to the post-`route_update` rAF wait, but confirming whether the ~20 ms is inside TanStack Router's transition, React's commit/effect queue, or `finishEagerRoute` deferral prevents speculative edits that could trade off `onmessage` blocking or selection-reversal races.
**Rejected**: Speculatively bypassing TanStack Router or registering stale terminal buffers under the target window ID before fresh bytes commit (violates freshness and correctness invariants).
*Introduced by*: 261221-y046-g2-tty-t4-cross-session-switch

## Tasks

### Phase 1: Setup & Baseline Profile

- [x] T001 Run `just setup` in this worktree, verify isolated subprocess protocol (`unset TMUX TMUX_PANE`, fresh private `TMUX_TMPDIR`, `lo` `noqueue`, T1 tmux binary `73cad4eae...`), and capture Phase 1 post-T3 (`b64f44489`) baseline switch profile (`--only switch --trace-switch` and non-traced `--only switch` on Local & `--wan` for `A` and `D`) separating route commit, focus, first fresh target glyph, rAF observation, actual paint, slowest local trials, and any WAN `> 500 ms` trials under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T4/` <!-- R1 -->

### Phase 2: Core Implementation

- [x] T002 Eliminate demonstrated scheduling delay between `xterm_write_complete` and `route_update` / first animation frame in `app/frontend/src/app.tsx` and `app/frontend/src/components/terminal-client.tsx` (plus any opt-in stage timestamps in `app/frontend/src/lib/switch-trace.ts` gated behind `isSwitchTraceEnabled()`), preserving `switch_cross_session_ms` assertions, fresh-content-only handoff, focus routing, and `revert()` cleanup; verify targeted Local `--only switch --trace-switch` and non-traced `--only switch` improvement <!-- R2 -->

### Phase 3: Integration & Replay Tests

- [x] T003 Add/update unit tests in `app/frontend/src/app.test.tsx`, `app/frontend/src/components/terminal-client.test.tsx`, `app/frontend/src/lib/switch-overlay.test.ts`, and `app/frontend/src/lib/switch-trace.test.ts` covering optimized eager cross-session route/paint commit, `revert()`, delayed/out-of-order selection replies, rapid `A → B → A`, external tmux changes, Back/Forward, borrowed `@N/tty` windows, close/reconnect, and zero-overhead disabled tracing <!-- R3 -->
- [x] T004 Expand and run real-tmux Playwright E2E replay tests in `app/frontend/tests/e2e/switch-selection-reversal.spec.ts` (delayed selection replies, rapid `A → B → A` cross-session & same-session, external tmux changes, browser Back/Forward, borrowed `@N/tty` windows, window close/reconnect, fresh first-visible content, and keystroke destination into the intended target tmux pane) alongside targeted switch/echo E2E specs (`window-switch-transition.spec.ts`, `window-switch-waiting.spec.ts`, `external-switch-follow.spec.ts`, `connection-budget.spec.ts`, `echo-latency.spec.ts`) <!-- R3 -->

### Phase 4: Verification & Report

- [x] T005 Run clean (`git_dirty: false`) paired Local & `--wan` independent benchmark shards (`--only switch` non-traced + `--only switch --trace-switch` for `A` vs `D`, plus Local & WAN controls `surface-echo`, `flood`, and `surfaces` spot-check), verify `lo` `qdisc` clean pre/post, run qualification (`just lint`, `just test-backend-race`, `just test-frontend` sharded, `just build`), and write `fab/plans/sahil/perf/26-12-21-g2-tty-t4-results.md` enforcing all stop rules <!-- R4 -->

## Execution Order

- T001 precedes T002 so the route/render scheduling fix targets the exact measured bottleneck on post-T3 HEAD.
- T003 and T004 run after T002 settles the `app.tsx` / `terminal-client.tsx` scheduling contract.
- T005 runs last on a clean committed tree (`git_dirty: false`) after T003 and T004 pass.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `just setup` completed, isolated subprocess protocol (`unset TMUX TMUX_PANE`, fresh private `TMUX_TMPDIR`, `lo` `noqueue`, T1 tmux binary `73cad4eae...`) verified, and Phase 1 post-T3 (`b64f44489`) stage-by-stage switch baseline (Local & WAN, `A` vs `D`) saved under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T4/`
- [x] A-002 R2: Demonstrated scheduling delay between `xterm_write_complete` and `route_update` / first animation frame is reduced in `app/frontend/src/app.tsx` / `app/frontend/src/components/terminal-client.tsx`, with `switch_cross_session_ms` strictly faster than `A` at `p50/p95/p99` and either `< 15 ms` p50 achieved or 60 Hz frame-interval distribution documented honestly with the target left open
- [x] A-003 R3: Unit and real-tmux Playwright E2E replay tests (`switch-selection-reversal.spec.ts` + frontend unit specs) cover delayed selection replies, rapid `A → B → A`, external tmux changes, Back/Forward, borrowed `@N/tty` windows, close/reconnect, fresh first-visible content, and keystroke destination with zero stale reversals or misdirected keystrokes
- [x] A-004 R4: Clean (`git_dirty: false`) paired Local & WAN benchmarks (`switch`, `switch --trace-switch`, `surface-echo`, `flood`, `surfaces` spot-check), full qualification (`just lint`, `just test-backend-race`, `just test-frontend`, `just build`, targeted E2E), and `fab/plans/sahil/perf/26-12-21-g2-tty-t4-results.md` are complete

### Behavioral Correctness

- [x] A-005 R2: `app/frontend/tests/bench/terminal-bench.spec.ts` `switch_cross_session_ms` animation-frame assertion is untouched, and stale outgoing terminal content is never registered or presented as fresh target content
- [x] A-006 R2: Opt-in switch tracing remains disabled by default (`isSwitchTraceEnabled() === false`) with zero overhead on the disabled fast path
- [x] A-007 R4: `switch_isolated_ms` WAN `p95/p99 ≤ A` with `0` trials `> 1 s`, every WAN switch `> 500 ms` (if any) is investigated in the report, and Local `surface_echo_idle_ms` (`p50 ≤ 21 ms`, `p99 ≤ 40 ms`) plus `flood` and `surfaces` controls show no regression

### Scenario Coverage

- [x] A-008 R3: `switch-selection-reversal.spec.ts` passes on the isolated rig verifying delayed selection replies, rapid `A → B → A` (same-session & cross-session), external tmux changes, Back/Forward, borrowed `@N/tty` tiles, close/reconnect, fresh visible content, and exact target-pane keystroke delivery
- [x] A-009 R3: Existing switch and terminal E2E specs (`window-switch-transition.spec.ts`, `window-switch-waiting.spec.ts`, `external-switch-follow.spec.ts`, `connection-budget.spec.ts`, `echo-latency.spec.ts`) pass with zero regressions

### Edge Cases & Error Handling

- [x] A-010 R2: Rejected, mismatched, superseded, unmounted, or route-left eager switches invoke `revert()` cleanly, restoring origin stream, identity refs, focus, and registry state with zero leaked timers or callbacks
- [x] A-011 R4: Stop rules are strictly observed — `git diff origin/hexokit-perf` contains zero edits to `shllai/tmux`, `configs/tmux/pinned-version.env`, default `RK_TERMINAL_MUX=legacy` / `RK_TERMINAL_ENC=zstd` / tracing-off flags, and zero tags, releases, or promotions

### Code Quality

- [x] A-012 Pattern consistency: New and modified TypeScript follows surrounding naming, type-narrowing (no unnecessary `as` casts), and hook/ref patterns in `app.tsx` and `terminal-client.tsx`
- [x] A-013 No unnecessary duplication: Existing helpers (`switch-overlay.ts`, `switch-trace.ts`, `terminal-client.tsx` registry/stream seams) are reused without duplicating logic
- [x] A-014 Test Intent Comments: Any added or modified Playwright `test()` in `app/frontend/tests/e2e/switch-selection-reversal.spec.ts` carries a JSDoc block with **Proves:** and numbered **Steps:** matching Constitution § Test Intent Comments
- [x] A-015 Comment discipline: Comments state invariants/contracts/non-obvious "why" only — no narration or change-ID provenance comments

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Target `shllai/hexokit` `hexokit-perf` exclusively starting from post-T3 SHA `b64f44489`, keeping `shllai/tmux`, `configs/tmux/pinned-version.env`, production defaults (`legacy`/`zstd`/tracing off), and `terminal-bench.spec.ts` switch assertions untouched | Explicitly mandated by intake and `g2-261220/plan.md` stop rules | S:100 R:95 A:100 D:100 |
| 2 | Certain | Use the reviewed T1 experimental `shllai/tmux` binary (`f478ddf3a677a161a9533a099f44a71fc52cd3a2`, SHA256 `73cad4eae8f068e79fca049cb75c819279f713733992395475d41ff26c9c2cf7`) via `--tmux-bin` / `--tmux-rev` for all Local & WAN switch benchmarks | Matches T2 and T3 benchmark provenance on `hexokit-perf` | S:90 R:95 A:95 D:95 |
| 3 | Confident | Implement the latency fix strictly within `app.tsx` / `terminal-client.tsx` (and opt-in `switch-trace.ts` stages if needed), selecting the exact scheduling mechanism empirically after Phase 1 post-T3 stage profiling | Confirmed in intake; exact choice between earlier route commit, synchronous/urgent commit, or post-write registry/focus handoff depends on Phase 1 measurements and is easily reversible | S:85 R:85 A:85 D:80 |
| 4 | Certain | Run all test/benchmark subprocesses with `unset TMUX TMUX_PANE` and a fresh private `TMUX_TMPDIR` under the 6-minute Fast Feedback shard budget, saving durable artifacts under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T4/` | Explicitly required by intake and Constitution § Fast Feedback | S:100 R:95 A:100 D:100 |

4 assumptions (3 certain, 1 confident, 0 tentative).
