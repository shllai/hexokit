# Phase 2 stabilization and tuning for live TTY surfaces

**Scope revised 2026-12-21.** Optimize one live TTY surface and the ability to use many simultaneously on one screen. A user should be able to type in one terminal, see the others keep updating and move focus instantly without sending input to the wrong window. Use the existing split layout. Board-specific rendering, deprecation and removal are outside this work order.

**Decision on 2026-12-20 — HOLD.** The [G2 evidence report](https://github.com/shllai/hexokit/blob/4e0573c36db33d0d5d9ca8ba89b289ff9700a5a0/fab/plans/sahil/perf/26-12-19-phase2-stabilization-results.md) passed two of six targets. Keep both repositories on their experimental `hexokit-perf` branches. Preserve `RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd` and tracing off. No promotion, default changes, releases, tags, version or pin changes. Defer history/search, observer sizing and renderer replacement.

This is a proposed work order. Once authorized, the operator runs the experiments, prepares scoped PRs and produces evidence. **The human reviewer owns `g2-review`.** Even a clean result ends at that gate. A missing check, unexplained failure or conflicting repeat keeps the hold in place.

## What has to change

Retain five [original G2 targets](26-12-19-phase1b-fixes-and-phase2-plan.md#target-outcomes-exit-criteria-before-considering-promotion-to-main) and replace the Board row with a new live TTY surface comparison for this plan. Preserve the historical 2/6 verdict. The new row starts **unmeasured**. Score D against A on the same revision pair using the same layout and workload. The repeatability and reliability checks below are proposed additional safeguards.

| Priority | Last result for D | Required outcome |
|---|---|---|
| 1. Typing | Local idle echo p50/p99 of 25.45/63.45 ms | p50 ≤21 ms and p99 ≤40 ms |
| 2. Output under load | WAN 20 MB took 12.33 s vs 10.26 s despite 35.2× fewer bytes | On both networks, ≥5× fewer WebSocket bytes, faster completion and daemon CPU ≤20% |
| 3. Simultaneous TTY surfaces | No direct baseline yet | At 4, 9 and 16 visible terminals on both networks, renderer CPU, time until all terminals show correct content, focused echo p99 and background update delay p99 must each be ≤A. Zero per-viewer attach children and PTY FDs. Every surface stays live |
| 4. Switching | Local cross-session p50 37.90 ms, p99 89.81 ms vs A 87.17 ms | p50 <15 ms and strictly faster than A at p50, p95 and p99 using the existing animation-frame observation |
| Protect WAN switching | Passed with a 361.9 ms maximum in 100 isolated switches | Isolated p95 and p99 ≤A, zero trials >1 s |
| Protect TUI redraws | Passed with 11.9× fewer bytes. Local renderer CPU advantage was only 0.2 percentage points | 5 s at 60 fps, ≥5× fewer WebSocket bytes and lower renderer CPU on both networks |

## Execution order

Use explicit base `hexokit-perf` for every experimental PR. Work serially from the latest reviewed experimental tip. Record the input and output SHA pair for each step. Start with **T0 only**, including the surface benchmark. Its report identifies which changes have a reproducer and which repository owns them. Run T1 through T4 in priority order for confirmed problems. Leave an unresolved item open with its evidence if the cause remains uncertain. Independent investigations can continue.

Each tuning PR needs a failing case, a regression test, a single measured change and paired before/after results on the affected workload on both networks. Check single-surface latency, typing with three busy neighbors, WAN switching, TUI CPU and bytes after each change. Revert an experiment that breaks correctness or trades one regression for another. Keep each fix independently reversible. Recheck the relevant controls after any change to the shared transport.

### T0 — Reproduce and attribute the regressions

Use the [previous run](26-12-19-phase2-stabilization.md) as the reference for unchanged workloads. Start from HexoKit `2d1ef94e3f751b19fd5affed55faa24f3ce706b1` and tmux `b2eb1b7504f97863175de261dd8ead21b8380305`. Preserve the original data in `~/.local/share/hexokit/perf/g2-261219/results/p2s-review/`. First prepare a benchmark-only commit on top of the frozen code and record its SHA. Use the same fixture for the baseline and every subsequent candidate. Verify no production behavior changed. Then run the matrix below. The last report sampled B and C only once per network. Treat the suspected causes as hypotheses.

| Cell | Relay | Encoding | Comparison |
|---|---|---|---|
| A | legacy | none | Uncompressed reference |
| B | legacy | zstd | Current experimental defaults |
| C | mux | none | Mux in isolation |
| D | mux | zstd | Full candidate |

#### Build the surface fixture before taking measurements

- Add an opt-in `surfaces` workload to `scripts/bench-terminal.sh`, `app/frontend/tests/bench/terminal-bench.spec.ts` and the report tooling. Add a `surface-echo` workload that reuses the single-terminal idle trial and moves the sibling flood to two TTY tiles. The existing `echo` fixture opens a Board for that second case. Keep legacy workloads and JSON readable. Give new results distinct fields and test the reporter against both schemas.
- Open a normal window using `SurfaceLayout` → `TerminalFitTile` → `TerminalClient`. Use one home TTY and isolated borrowed TTYs from distinct windows on the same server. For example, `v(h(tty,@12/tty),h(@15/tty,@19/tty))` shows four windows using illustrative IDs. Resolve actual IDs at runtime. Use one browser viewport and the real shared relay. Verify visible, non-overlapping terminal bounds and a distinct source marker in each tile.
- At 1, 4, 9 and 16 surfaces, capture cold open, 30 seconds idle, then 60 seconds with one focused echo target and every neighbor emitting a small numbered update every 250 ms. Rotate focus between runs. Emit at least 75 measured keys per mixed run at a fixed cadence. Also stress one flooding neighbor and all terminals redrawing together. Report those stress cases separately. The one-surface control has no neighbors.
- Time cold open through the first correct visible marker on **every** surface. Record idle and mixed renderer CPU separately. Measure each neighbor’s update delay from emission to the first frame showing its sequence using aligned clocks. Report the worst neighbor’s p99 and any missing markers. Count a stalled, blank, hidden or wrong terminal as a failure. Verify the detector with a deliberately stalled surface and a misrouted marker before scoring.
- In `surface-echo`, preserve the original idle cadence, sibling flood rate and 30 idle / 25 loaded trials. Establish fresh A–D baselines for both new fixtures. Historical sibling echo numbers are only a diagnostic lead. Never mix samples across fixtures.

Compare A→C and B→D for mux, A→B and C→D for encoding. Report when a change depends on the other factor. Archive the paired differences by round. Repeat suspect cases with opt-in timing traces on a separate diagnostic build. Correlate events by stream, navigation and sequence with aligned clocks. Capture counts and timestamps only. Keep tracing out of scored runs.

**Deliverable** — A short table for each miss with its frequency, first stage showing the delay, evidence against alternative causes, smallest reproducer, proposed fix and target repository. Preserve a frozen A and D comparison so slowing down the baseline cannot create a win.

### T1 — Restore interactive echo

Trace key dispatch, tmux input, output enqueue and flush, relay write, browser decode, xterm write and frame observation. The fixture sends Enter 25 ms before the measured key. Keep that case and add truly idle input, rapid typing and a sweep around 15/16/17 ms since the previous flush. Compare small writes around 256 bytes, synchronized redraws and concurrent bulk output. Separate the tmux pacing timer from browser batching.

If the timer causes the delay, open a scoped `shllai/tmux` PR with direct timing and ordering tests. Try a bounded fast path for small interactive output while keeping bulk pacing, synchronized frames and fair service across streams. If the delay starts in HexoKit, fix that stage instead. Require both idle thresholds and verify no duplicated keys, reordered output or flood starvation.

### T2 — Keep typing responsive during heavy output

Measure the 20 MB transfer and the two-surface sibling flood separately. Check whether the earlier WAN sibling echo gap (738 ms p99 on D vs 269 ms on C) reproduces on the new fixture. Count generated bytes, tmux updates, uncompressed credit, queued bytes, wire bytes, decoded bytes and xterm backlog through the last correct marker. Profile decoder time, long tasks and queue drain time. Check whether compression admits more intermediate redraws or whether one busy stream blocks its siblings.

Test one intervention at a time where the queue grows. Candidates include bounded batching before compression, fair scheduling across streams, and smaller slices of browser work. Compare repeated ANSI output with mixed text and redraws. Verify final grid, cursor, scrollback where supported, per-stream ordering, credit accounting and bounded queues. Never discard terminal data to finish sooner. Require the original flood and TUI targets plus sibling echo p99 ≤A on both networks as an additional safeguard.

### T3 — Scale live TTY surfaces on one screen

Start with the single-surface cost. For 4, 9 and 16 surfaces, show total cost and the extra CPU, memory, GPU contexts, queued bytes and frame time per additional live terminal. Identify the first count where latency or resource use jumps. Probe nearby counts to isolate the cause. Report the largest tested count meeting every check on each device and network.

| Symptom | Measure first | Experiment if confirmed |
|---|---|---|
| Opening many terminals delays first content | Stream open, first data, size negotiation, xterm setup, WebGL attachment and first correct frame per tile | Bound concurrent initialization and spread expensive renderer setup across frames |
| Idle cost grows with tile count | Redundant layout, fit, resize messages, timers and React renders | Skip unchanged geometry and limit updates to the affected tile |
| A busy neighbor delays typing or freezes other terminals | Per-stream queue age, decode and write durations, focus-to-echo time and longest gap between updates | Bound work per turn and prioritize focused input while giving every visible stream regular service |
| Adding or removing a tile disrupts existing terminals | Remounts, stream churn, lost contexts and leaked subscriptions | Preserve stable tile identity, reuse unaffected streams and dispose removed resources |

Require each scale point to pass independently. Compare the worst neighbor and both CPU phases separately. Record actual renderer choice and context loss per tile. Keep fallback results separate. Never improve a score by hiding, pausing, snapshotting or silently downgrading visible terminals. Exercise split, resize, reorder, close, reopen and focus changes during output. Verify input reaches only the intended window and borrowed windows keep their own state. Keep single-terminal typing and switching within their targets.

### T4 — Reduce time to the correct visible window

Earlier traces showed roughly 6–8 ms to the target buffer. Measure route commit, focus, first fresh target glyph, animation-frame observation and actual paint separately. Examine the slowest trials. Reduce demonstrated waits in route or render scheduling. Keep the original `switch_cross_session_ms` assertion. If display cadence limits it, document the frame distribution and leave the target open.

Replay delayed selection replies, rapid A→B→A, external tmux changes, back/forward, borrowed windows, close and reconnect. Check the first visible content and the destination of every test keystroke. Any stale selection reversal, wrong-pane input or stale content presented as fresh blocks the candidate. Investigate every WAN switch above 500 ms.

### T5 — Exercise failures and rehearse recovery

Freeze one clean HexoKit/tmux pair after tuning. Run one complete four-round matrix as a precheck before the overnight soak. If any target still fails, publish an interim hold report and return to the relevant tuning step before spending the overnight and T6 budgets. Run these checks on disposable sessions with synthetic data. Record exact versions, test seeds, event counts, recovery times, graphs and failure logs. A fix invalidates the affected evidence. Repeat final qualification on the new pair.

| Exercise | Proposed acceptance check |
|---|---|
| Run a 2-hour mixed workload, then an 8-hour overnight soak with idle periods, typing, redraws, floods, repeatedly adding and removing live TTY surfaces, and multiple viewers | No crashes, hangs, corrupted output or misdirected input. Sample memory, FDs, children, goroutines and queue depth every minute. After warmup, compare equivalent quiet periods hourly. Investigate persistent growth. All viewers and their resources must drain on close |
| Run 100 disconnect/reconnect cycles across idle and active streams. Include delayed replies, jitter, loss, slow readers, tab suspension, socket closure and disposable daemon restarts | No stale credit, deadlock, duplicate input or silent data loss. Verify fresh state after reconnection and explicit errors for unrecoverable sessions. Preserve sessions when only the client disconnects |
| Exercise supported older tmux, missing mux capability, unavailable zstd, mixed client versions and forced legacy/none | Confirm documented negotiation or explicit refusal. Verify usable fallback where supported and correct reporting. Keep forced fallback tests separate from scored runs |
| Rehearse rollback on an isolated installation | Disable both experimental paths, then separately restore the previous known-good binaries and configuration. Verify session access, switching, typing and output. Document exact steps, interruptions and recovery time |
| Repeat switching, typing under load and simultaneous TTY viewing on a hardware-accelerated desktop and a lower-powered mobile client over a real WAN. Record how many surfaces each device can actually display | Record device, renderer, RTT, loss and observed behavior. Use a dedicated test endpoint. Missing device or network coverage remains open |

### T6 — Produce the human review packet

Run the matrix twice on the same frozen pair in separate sessions with fresh processes and clean worktrees. Reverse the round order in session two. Score each session independently. Include the T5 results for those exact binaries. Compare against the frozen T0 references and explain any drift in A or the default B. Do not pool sessions to rescue a miss.

Write `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning-results.md` with five retained G2 rows and one new TTY scaling row per session, a capacity table by surface count, device and network, all subchecks, stability results, raw artifact paths, PRs, test and CI links, worst traces, rollback instructions and remaining risks. Record the link on `g2-review`. Label this the revised scorecard and keep the original verdict separate. Recommend human consideration only when the five retained targets and the new TTY scaling target pass in both sessions and every additional safeguard passes. Otherwise list the blockers and the next reproducible experiment. **Stop in either case.**

## Measurement and isolation protocol for T0, T5 precheck and T6

1. Use a clean private HexoKit worktree and `just setup`. Build tmux from a clean archive of the chosen SHA with `sh autogen.sh && ./configure && make -j4`. Record both SHAs, binary digest and observed `stream-mux-paced` feature. Use the same release binary throughout each matrix. Leave shared checkouts and installed binaries untouched.
2. In test subprocesses only, unset `TMUX` and `TMUX_PANE` and export a unique `TMUX_TMPDIR` from `mktemp -d /tmp/hk-rig.XXXXXXXX`. Verify isolation before starting. Use a disposable worker for tests that clear this environment. Never attach to live servers. Clean up only the rig's own processes and sockets.
3. Run serially on an idle host with the same Chromium build, 1280×800 viewport, WebGL and reduced motion. Use local and port-scoped `--wan` at 100 ms RTT and 20 Mbit/s. Verify observed shaping and loopback qdisc before and after. Stop on foreign shaping or failed cleanup.
4. On each network run four rounds in order `A B D C`, `B C A D`, `C D B A`, `D A C B`. After the T0 benchmark change, run `--only switch,surface-echo,flood,surfaces,go` in the first round and `--only switch,surface-echo,flood,surfaces` thereafter. For T6 add 11 alternating A/D pairs per network with `--only switch,surface-echo` to reach 300 switches per category, 450 idle echoes and 375 sibling-flood echoes **per A and D per network per session**. This totals 32 benchmark invocations for T0 and 76 per T6 session. Declare counts before running.
5. Use the command below with explicit flags for every cell. Set `$workloads` to the explicit comma-separated list for each round. Append `--wan` for shaped runs. The new workload names require the T0 fixture first. Save raw JSON, logs, commands, environment, run order and all failures under `~/.local/share/hexokit/perf/g2-261220/<task>/<session>/`. Reject dirty builds, degraded shaping, unverified transport or unexpected fallback. Retain invalid results and explain gaps. Never drop a slow trial or rerun selectively for a pass.

```sh
just bench-terminal --tmux-bin "$tmux_bin" --tmux-rev "$tmux_sha" \
  --relay "$relay" --enc "$encoding" --only "$workloads" --label "$label" --save "$out/$label.json"
```

6. Pool raw trial samples within each cell and session for p50/p95/p99. Include per-run values, maxima and counts above 500 ms and 1 s. Report run medians and ranges for CPU, bytes and elapsed time. Compare before rounding. Show paired variation across rounds, especially TUI CPU. Flag inconsistent or noise-sensitive wins as inconclusive.
7. For HexoKit changes run `just lint`, `just test-backend-race`, `just test-frontend`, `just test-e2e`, `just build`, affected desktop/mobile demos and CI. For tmux changes also build separately with `--enable-debug --enable-asan` and run `sh tests/hexokit-features.sh`, `sh tests/stream-mux.sh` and the new regression cases. Attach the logs even when branch CI does not run. Keep sanitizer timing out of the scorecard.
