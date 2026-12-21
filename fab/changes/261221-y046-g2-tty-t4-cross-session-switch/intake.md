# Intake: G2 Live TTY Surfaces T4 — Cut Local Cross-Session Switching Below 15ms

**Change**: 261221-y046-g2-tty-t4-cross-session-switch
**Created**: 2026-12-21

## Origin

One-shot invocation via `/fab-new`, executing **T4** from `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` on top of the post-T3 `hexokit-perf` tip (`b64f444896c44c751537e994afb9bd9e6f3492f6`, PR #1510), targeting `shllai/hexokit` `hexokit-perf` only:

> Execute T4 from /home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md targeting hexokit-perf only.
> Follow the Fast Feedback constitution: independent workload shards (5 min target, hard 6 min max), short targeted verification, durable results, no blind retries.
> Work in a fresh HexoKit worktree based on hexokit-perf and run just setup. In all test/benchmark subprocesses unset TMUX and TMUX_PANE and export a fresh private TMUX_TMPDIR.
> Scope: Cut local cross-session switch_cross_session_ms below 15ms (from 35.3ms down to <15ms). In app.tsx / terminal-client.tsx eliminate unnecessary scheduling delay between xterm_write_complete (7.7ms p50) and route_update (commit on first animation frame). Replay delayed selection replies, rapid A->B->A, borrowed windows, close/reconnect. Zero stale selection reversals or misdirected keystrokes.
> Verify with switch-selection-reversal.spec.ts, switch --trace-switch on Local and WAN. Record findings and PR on g2-review. Stop rules apply: no speculative changes, default/pin flips, promotion, tags, or releases.
>
> After /skill:fab-new creates the change, run `fab status set-base-branch <new-change> hexokit-perf`.

## Why

1. **The problem (Priority 4 switching miss in T0 & post-T3 state)**:
   - Priority 4 in `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` requires local cross-session switching (`switch_cross_session_ms`, using the existing `requestAnimationFrame` observation in `app/frontend/tests/bench/terminal-bench.spec.ts`) to achieve **`p50 < 15 ms`** and remain **strictly faster than `A` (`legacy/none`) at `p50`, `p95`, and `p99`**, while protecting WAN switching (`switch_isolated_ms` `p95/p99 ≤ A`, zero trials `> 1 s`, and investigating every WAN switch above `500 ms`).
   - In the 32-run T0 attribution report (`fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md`), `D` (`mux/zstd`) beat `A` across all three percentiles (`35.3 / 63.0 / 84.2 ms` vs `A` `65.3 / 87.0 / 104.6 ms`; post-T3 single-run `33.1 / 58.3 ms` vs `A` `59.5 / 76.3 ms`), **but missed the `p50 < 15 ms` threshold by ~18–20 ms**.
   - Correlated `--trace-switch` diagnostics from T0 (`diag-local-D-switch-trace.json`, `n = 20`) prove the data plane and terminal buffer write are **already well below 15 ms**, while **~28–45 ms** is lost in frontend route/render scheduling after the write finishes:
     - `write_complete_ms`: **`p50 = 7.7 ms`** (`min = 5.9 ms`, `p95 = 18.21 ms`, `max = 20.3 ms`)
     - `raf_wait_ms`: **`p50 = 33.55 ms`** (`min = 27.9 ms`, `p95 = 43.68 ms`, `max = 45.2 ms`)
     - `switch_cross_session_ms`: `p50 = 40.5 ms` (`min = 33.8 ms`, `p95 = 59.7 ms`, `max = 61.6 ms`)
     - Representative traced trial (`Trial 2`, `duration = 39.7 ms`):
       ```text
       +0.0 ms   click (browser)
       +0.0 ms   stream_switch_send (browser)
       +0.9 ms   backend_stream_switch_start (backend)
       +1.0 ms   select_post_start (browser)
       +2.5 ms   backend_stream_switch_done & backend_stream_first_data (992 B)
       +3.6 ms   stream_opened_recv (browser)
       +4.2 ms   first_matching_data (992 B)
       +4.8 ms   xterm_write_start (immediate)
       +6.8 ms   xterm_write_complete (992 B)        <-- target bytes parsed into xterm buffer!
       --- ~19.7 ms scheduling delay ---
       +26.4 ms  selected_window_update (browser)
       +26.5 ms  route_update (browser)
       --- ~14.0 ms wait to next animation frame ---
       +40.6 ms  first_raf_observed (browser)
       ```

2. **Root causes confirmed in code inspection (`app.tsx` & `terminal-client.tsx`)**:
   - **Deferred `navigate()` + async router/React commit chain (`app/frontend/src/app.tsx:4043–4080`)**:
     - On an eager cross-session click, `navigateToWindow` dispatches `primarySwitchDispatchRef.current.dispatch(...)` with `onFirstPaintComplete: finishEagerRoute` and defers `commitRoute()` (`navigate({ to: "/$server/$window", ... })`) until `onFirstPaintComplete` fires (with a `20 ms` fallback timer `setTimeout(finishEagerRoute, 20)`).
     - As a result, `navigate()` does not even **start** until `xterm_write_complete` (`~6.8–8.3 ms`), and once started, TanStack Router's async navigation + React commit + passive `useEffect` flush consumes another **`~17–20 ms`** before `route_update` fires (`+24.7–36.9 ms`), missing the first post-write animation frame and pushing `first_raf_observed` / `switch_cross_session_ms` out by two full 60 Hz frames (`+38–51 ms`).
   - **Passive-effect test/runtime handoff (`app/frontend/src/components/terminal-client.tsx:1499–1503`, `1723–1890`, `2420–2465`)**:
     - `TerminalClient` binds `window.__rkTerminals[windowId]` only inside a passive `useEffect([terminalReady, windowId])`, which cannot execute until React finishes committing the deferred `navigate()` and flushing passive effects. Even though the live mounted `Terminal` already parsed the target window's bytes at `+6.8–8.3 ms` (inside `handleInbound` → `terminal.write(chunk, cb)`), both the route/focus state and the target window's committed visibility lag until `route_update` finishes two frames later.
   - **Correctness sensitivity around eager switch & selection ownership**:
     - Any reduction in route/render scheduling delay MUST preserve every `p2s-wan` and `p2s-local` guard in `app.tsx`, `lib/switch-overlay.ts`, and `terminal-client.tsx`: causal `selectRev`/`selectEpoch` ordering, `supersededWindowIds` across rapid `A → B → A` and multi-hop switches, borrowed (`isolate: true`, `@N/tty`) tile independence, focus/keystroke routing (never sending a keystroke to the outgoing pane or presenting stale outgoing buffer content as fresh), external `tmux select-window` follow, browser Back/Forward, and stream close/reconnect recovery.

3. **Why this approach over alternatives**:
   - Eliminating the demonstrated ~19–33 ms scheduling gap in `app.tsx` / `terminal-client.tsx` directly attacks the measured bottleneck proven by T0's correlated traces while keeping the original `switch_cross_session_ms` animation-frame assertion untouched.
   - Per `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` § T4, we measure route commit, focus, first fresh target glyph, animation-frame observation, and actual paint separately; reduce every demonstrated wait in route/render scheduling; never weaken target checks or fake readiness before fresh target bytes are committed; and if 60 Hz display cadence still bounds the animation-frame metric after software waits are removed, document the exact frame distribution honestly and leave the target open for human `g2-review`.

## What Changes

### 1. Isolated Worktree, Fast-Feedback Protocol & Frozen Post-T3 Baseline

- Work in this fresh HexoKit worktree based on `hexokit-perf` (`b64f444896c44c751537e994afb9bd9e6f3492f6`) and run `just setup`.
- In every test and benchmark subprocess, unset `TMUX` and `TMUX_PANE` and export a fresh private `TMUX_TMPDIR` (`mktemp -d /tmp/hk-rig.XXXXXXXX`). Never attach to live `xk serve` or user tmux servers.
- Follow Constitution § Fast Feedback: run independent workload shards (`switch`, `surface-echo`, `surfaces-*`, `flood`, targeted Playwright specs) targeting `≤ 5 min` (`6 min` hard wall-clock limit), start with targeted checks (`RK_CHECK_SECONDS=60`/`120`), diagnose before retrying (no blind retries), and save all durable JSON, logs, traces, commands, and metadata outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T4/<session>/`.
- Benchmark against the reviewed experimental `shllai/tmux` binary from T1 (`/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/261221-t1/tmux-t1-rel/tmux`, SHA `f478ddf3a677a161a9533a099f44a71fc52cd3a2`, binary SHA256 `73cad4eae8f068e79fca049cb75c819279f713733992395475d41ff26c9c2cf7`, features `option-notify,no-target,no-pty,stream-mux,stream-mux-paced`) via explicit `--tmux-bin` / `--tmux-rev`. Do **not** edit `configs/tmux/pinned-version.env` or `shllai/tmux`.

### 2. Phase 1 Stage-by-Stage Switch Profile & Slowest-Trial Diagnosis (Measure Before Tuning)

Before modifying production code, run a clean post-T3 baseline (`b64f44489`) using `just bench-terminal --only switch --trace-switch` on **both Local and `--wan`** for `A` (`legacy/none`) and `D` (`mux/zstd`) (and `C` `mux/none` if needed to isolate encoding), plus targeted opt-in timing breakdown covering every stage required by `plan.md` § T4:
1. **Click → `stream_switch_send` → `backend_stream_switch_done` → `first_matching_data` → `xterm_write_start` → `xterm_write_complete`** (first fresh target glyph in buffer).
2. **Route commit (`route_update`)**: isolate why `navigate()` takes ~17–20 ms after `xterm_write_complete` (TanStack Router async matching/transition vs React render/commit cost vs `useEffect` deferral vs `setTimeout(..., 20)`).
3. **Focus handoff (`focus_applied`)**: measure when keyboard focus targets the incoming terminal/pane (confirming zero window where keystrokes route to the outgoing pane).
4. **Animation-frame observation (`first_raf_observed` / `switch_cross_session_ms`)** and **actual paint** (double-rAF / compositor paint timing & 60 Hz frame-interval distribution).
5. **Slowest-trial autopsy**: examine the slowest local cross-session trials (`p95`/`p99`/`max`, e.g., why `write_complete_ms` occasionally jumps from `6–8 ms` to `17–20 ms` in Trial 3) and **every WAN switch trial above `500 ms`** (`switch_same_session`, `switch_cross_session`, `switch_isolated`).

Keep any added diagnostic stage recording strictly opt-in behind `isSwitchTraceEnabled()` (zero overhead when tracing is off, preserving the disabled fast path in `src/lib/switch-trace.ts`).

### 3. Eliminate Unnecessary Scheduling Delay Between `xterm_write_complete` and `route_update` (`app.tsx` & `terminal-client.tsx`)

Apply one measured, reversible optimization at a time based on Phase 1 findings so `route_update`, focus, and target buffer commit land on the **first animation frame** after `xterm_write_complete` (`~7.7 ms p50` → targeting `switch_cross_session_ms p50 < 15 ms` and strictly faster than `A` at `p50/p95/p99`):

- **Eliminate the `20 ms` timer + post-write route deferral stall (`app/frontend/src/app.tsx`, `app/frontend/src/router.tsx` if implicated)**:
  - Investigate and eliminate why `commitRoute()` / `navigate()` adds ~17–29 ms after `xterm_write_complete`:
    - Measure whether overlapping/starting route commitment with the in-flight `OP_SWITCH` (or triggering synchronous/urgent non-deferred state & history commit once `xterm_write_complete` fires, avoiding unnecessary React concurrent transition deferral or heavy synchronous re-render work in `AppShell` / `Sidebar` / `TopBar` during the switch frame) cuts `route_update` from `+25–37 ms` down to `≤ +8–12 ms`.
    - Identify and remove any main-thread long task triggered by `navigate()` (e.g., redundant `AppShell`/router/context work, synchronous layout reads, or double commits between `beginSwitch` and `navigate`) that blocks the browser's first post-write animation frame.
- **Coordinate eager first-paint commit with target readiness & focus (`app/frontend/src/components/terminal-client.tsx`)**:
  - Ensure that when an eager cross-session `stream.switchWindow` receives `opened` and finishes writing its **fresh** first-paint chunk (`consumePendingReset()` + `terminal.write(chunk, cb)` — strictly AFTER the old buffer is reset and fresh target bytes are committed, **never** before!), the handoff to `route_update` (`onFirstPaintComplete`), target focus, and test-registry alignment (`window.__rkTerminals`) happens without waiting for an extra passive-effect / animation-frame round-trip.
  - **Strict freshness & anti-cheat rule**: NEVER register/expose stale outgoing content under the target `windowId` before `consumePendingReset()` + fresh target bytes have been written; NEVER weaken or modify the real target-marker `requestAnimationFrame` assertion in `terminal-bench.spec.ts`.
  - If `revert()` fires (rejected select, `post-mismatch`, `other-window`, unconfirmed deadline, unmount, or route leave), cleanly revert `connectedSessionRef`, `connectedWindowIdRef`, `windowIdRef`, focus, and any eager registration back to the origin window with zero leaked callbacks or timers.
- **Frame-cadence honesty clause (`plan.md` § T4)**:
  - Measure and report click-to-buffer (`write_complete_ms`), route commit (`route_update`), focus, animation-frame observation (`switch_cross_session_ms`), and actual paint side by side, along with the full 60 Hz frame-interval distribution.
  - If after eliminating all demonstrated software scheduling waits, display vsync cadence still prevents `switch_cross_session_ms` `p50` from staying `< 15 ms`, document the exact frame distribution and leave the target open rather than loosening the assertion.

### 4. Selection Reversal, Borrowed-Window, Focus/Keystroke & Lifecycle Replay Hardening

Verify and harden every edge case mandated by `plan.md` § T4 across unit tests (`app.test.tsx`, `terminal-client.test.tsx`, `switch-overlay.test.ts`) and real-tmux Playwright E2E (`app/frontend/tests/e2e/switch-selection-reversal.spec.ts` + targeted switch specs):

1. **Delayed & out-of-order selection replies**: delayed `POST /api/windows/:id/select` for B settling after A's newer select (both same-session and cross-session) must never reverse selection or revert an eager switch back to stale B.
2. **Rapid `A → B → A` (and multi-hop `A → B → C → A`)**: rapid alternating clicks across sessions and within the same session settle cleanly on the final target with fresh buffer content and zero stale reversals.
3. **External tmux changes**: external `tmux select-window` / `xk riff` updates continue to follow immediately via SSE writeback once no live user overlay supersedes them.
4. **Browser Back / Forward**: history traversal across same-session and cross-session tabs aligns tmux, commits the target route and buffer cleanly, and never leaves a dangling eager switch or stale selection.
5. **Borrowed windows (`@N/tty` isolated tiles)**: home tabs borrowing foreign `@N/tty` tiles preserve independent stream identity (`isolate: true`), keep their own buffer/focus state across host switches, and never cross-wire eager `primarySwitchDispatchRef` onto a borrowed tile.
6. **Close & reconnect**: closing the target or outgoing window mid-switch (`4004`), transient `/ws/terminals` drop/reconnect (`onOpened` / `onClosed` while `inPlaceSwitchPendingRef` or eager switch is active), and daemon reconnect recover cleanly without wedged overlays, stale buffers, or leaked listeners.
7. **First visible content & keystroke destination**: verify on every replay scenario that (a) the first visible content after switch is the fresh target window's real content (never stale outgoing content presented as fresh), and (b) every test keystroke typed immediately after switching lands **exclusively** in the intended target tmux pane (zero misdirected keystrokes into the outgoing or borrowed pane).

### 5. Verification, Paired Benchmarks, Findings Report & Stop Rules

- **Mandatory Playwright & unit verification**:
  - `just test-e2e "switch-selection-reversal"` (including expanded T4 replay coverage for cross-session rapid `A → B → A`, delayed replies, external tmux change, Back/Forward, borrowed windows, close/reconnect, and keystroke destination verification).
  - Additional switch & terminal E2E specs: `window-switch-transition.spec.ts`, `window-switch-waiting.spec.ts`, `external-switch-follow.spec.ts`, `connection-budget.spec.ts`, `echo-latency.spec.ts`.
  - Unit tests: `just test-frontend` (both shards, plus targeted `app.test.tsx`, `terminal-client.test.tsx`, `switch-overlay.test.ts`, `window-transition.test.ts`, `switch-trace.test.ts`).
- **Paired Local & WAN benchmarks (`git_dirty: false`, bounded `< 6 min` shards)**:
  - `just bench-terminal --tmux-bin "$tmux_bin" --tmux-rev "$tmux_sha" --only switch --trace-switch` on **Local** and **`--wan`** for `A` (`legacy/none`) and `D` (`mux/zstd`), plus clean non-traced `--only switch` paired `A` vs `D` runs (keeping tracing out of scored runs per `plan.md`!).
  - Investigate every WAN switch trial above `500 ms` (if any) and verify `switch_isolated_ms` `p95/p99 ≤ A` with `0` trials `> 1 s`.
  - Required control checks on **Local** and **`--wan`** (after any shared switching/terminal change):
    - `surface-echo` (single-surface idle echo `p50 ≤ 21 ms`, `p99 ≤ 40 ms` locally; sibling flood unregressed)
    - `flood` (`flood_tui_5s` renderer CPU & bytes, `flood_cat_20mb` unregressed)
    - `surfaces-4` / `surfaces-16` spot-check (confirm multi-surface scaling unregressed)
- **Full qualification**: `just lint`, `just test-backend-race`, `just test-frontend`, `just build`, and applicable Playwright E2E checks inside isolated `TMUX_TMPDIR` subshells.
- **Reporting & PR**:
  - Write T4 evidence report at `fab/plans/sahil/perf/26-12-21-g2-tty-t4-results.md` containing input/output SHA pair, stage breakdown (route commit, focus, first fresh glyph, rAF observation, actual paint), slowest-trial & WAN `> 500 ms` audit, replay test results, paired Local & WAN Before/After and `D` vs `A` scorecards, frame-interval distribution, and durable artifact paths under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T4/`.
  - Open PR targeting `hexokit-perf` and record findings and PR link on `g2-review`.
  - **Hard stop rules**: no speculative changes, no default flips (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off preserved), no pin flips (`configs/tmux/pinned-version.env` untouched), no promotion to `main`, no tags, and no releases.

## Affected Memory

- `hexokit/ui/terminal`: (modify) Document the updated cross-session eager-switch commit / first-paint handoff timing, focus/freshness invariants, and any opt-in switch trace stage additions in `TerminalClient` and `switch-trace.ts`.
- `hexokit/ui/routes-and-shell`: (modify) Document updated click-to-route commit scheduling in `app.tsx` (`navigateToWindow`, eager switch handoff, and preserved `switch-overlay` / `selectRev` / borrowed-window / Back-Forward invariants).

## Impact

- **Frontend switching & terminal**: `app/frontend/src/app.tsx`, `app/frontend/src/components/terminal-client.tsx`, `app/frontend/src/components/surface-layout.tsx` (if prop/focus handoff touched), `app/frontend/src/lib/switch-overlay.ts`, `app/frontend/src/lib/switch-trace.ts`, `app/frontend/src/router.tsx` (only if profiling implicates router transition scheduling)
- **Frontend tests & E2E**: `app/frontend/src/app.test.tsx`, `app/frontend/src/components/terminal-client.test.tsx`, `app/frontend/src/lib/switch-overlay.test.ts`, `app/frontend/src/lib/switch-trace.test.ts`, `app/frontend/tests/e2e/switch-selection-reversal.spec.ts`
- **Docs & durable evidence**: `fab/plans/sahil/perf/26-12-21-g2-tty-t4-results.md`, durable raw benchmark/trace/profile artifacts under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T4/`
- **Explicit non-impacts**: `shllai/tmux` untouched, `configs/tmux/pinned-version.env` untouched, `terminal-bench.spec.ts` `switch_cross_session_ms` assertion untouched (never weakened), production defaults (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off) untouched, no tags/releases/promotion.

## Open Questions

- Which exact stage accounts for the ~17–20 ms gap between `xterm_write_complete` (`+6.8–8.3 ms`) and `route_update` (`+24.7–36.9 ms`) on post-T3 HEAD — TanStack Router's async `navigate()` transition, `AppShell`/sidebar render work, passive `useEffect` deferral, or `setTimeout(finishEagerRoute, 20)` fallback — and does starting/committing route + focus without deferring behind `onFirstPaintComplete` interfere with `onmessage` / `xterm.write`? (To be measured first in Phase 1 profiling before choosing the exact fix.)
- After removing demonstrated software scheduling delays in `app.tsx` / `terminal-client.tsx`, does `switch_cross_session_ms` reach `p50 < 15 ms` on 60 Hz animation-frame observation, or does the `0–16.67 ms` vsync quantization floor constrain it? (Per `plan.md` § T4, measure honestly and leave the target open with full frame distribution if display cadence limits it.)

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Target `shllai/hexokit` `hexokit-perf` exclusively (base branch `hexokit-perf`, starting from post-T3 SHA `b64f44489`) with zero `shllai/tmux` edits, default flips, pin flips, promotion, tags, or releases | Explicitly mandated by user prompt and `g2-261220/plan.md` stop rules | S:100 R:95 A:100 D:100 |
| 2 | Certain | Keep the original `switch_cross_session_ms` animation-frame assertion in `terminal-bench.spec.ts` unmodified and never present stale outgoing content as fresh; if 60 Hz display cadence limits `< 15 ms` after removing software waits, document the frame distribution and leave the target open | Explicitly mandated by `g2-261220/plan.md` § T4 and Constitution § Test Integrity | S:100 R:95 A:100 D:100 |
| 3 | Certain | Focus optimization strictly on the demonstrated `app.tsx` / `terminal-client.tsx` scheduling delay between `xterm_write_complete` (`7.7 ms p50`) and `route_update` / first animation frame, guided by Phase 1 stage profiling (route commit, focus, first fresh glyph, rAF observation, actual paint) | Explicitly scoped by user prompt and backed by T0 `diag-local-D-switch-trace.json` evidence | S:95 R:90 A:95 D:95 |
| 4 | Certain | Use the reviewed T1 experimental `shllai/tmux` binary (`f478ddf3a677a161a9533a099f44a71fc52cd3a2`, `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/261221-t1/tmux-t1-rel/tmux`) via `--tmux-bin` / `--tmux-rev` for all Local & WAN switch benchmarks, matching T2 and T3 | Consistent with the serial T1 → T2 → T3 chain on `hexokit-perf`; easily switched if another reviewed binary is requested | S:85 R:95 A:90 D:90 |
| 5 | Certain | Replay and verify delayed selection replies, rapid `A → B → A`, external tmux changes, back/forward, borrowed `@N/tty` windows, and close/reconnect with zero stale selection reversals, zero misdirected keystrokes, and zero stale content presented as fresh | Explicitly mandated by user prompt and `g2-261220/plan.md` § T4 | S:100 R:95 A:100 D:100 |
| 6 | Certain | Enforce Fast Feedback constitution (`≤ 5 min` target, `6 min` hard wall-clock max per independent shard), isolated subprocesses (`unset TMUX TMUX_PANE`, fresh private `TMUX_TMPDIR`), durable results under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T4/`, and record findings + PR on `g2-review` | Explicitly required by user prompt and `fab/project/constitution.md` § Fast Feedback | S:100 R:95 A:100 D:100 |

6 assumptions (6 certain, 0 confident, 0 tentative, 0 unresolved).
