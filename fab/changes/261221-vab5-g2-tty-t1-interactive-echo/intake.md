# Intake: G2 Live TTY Surfaces T1 — Trace and Restore Interactive Echo Latency

**Change**: 261221-vab5-g2-tty-t1-interactive-echo
**Created**: 2026-12-21

## Origin

One-shot invocation via `/fab-new`, executing **T1** from `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` on top of the frozen T0 baseline (`60ed1f4a9`, `fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md`), targeting `hexokit-perf` only:

> Execute T1 from /home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md targeting hexokit-perf only.
> Follow the Fast Feedback constitution: independent workload shards (5 min target, hard 6 min max), short targeted verification, durable results, no blind retries.
> Work in a fresh HexoKit worktree based on hexokit-perf and run just setup. Use pinned tmux b2eb1b7504f97863175de261dd8ead21b8380305. In all test/benchmark subprocesses unset TMUX and TMUX_PANE and export a fresh private TMUX_TMPDIR.
> CRITICAL T1 REQUIREMENT: Pinned tmux b2eb1b750 already has an immediate path for <=256 bytes in stream_mux_try_flush_client when outside TTY_SYNCING and >=16ms since last flush. You must NOT duplicate the existing fast path or assume the network metric alone proves tmux causality. Trace enqueue, actual last flush, timer, credit, transport, and browser rendering at 0, 15, 16, 17, 25, and 100ms after Enter. Reproduce the late stage before choosing a fix between shllai/hexokit and shllai/tmux (plain:true if tmux). Eliminate post-Enter rAF stalls in terminal-client.tsx or pacing delays while preserving synchronization, fair service, and test coverage.
> Verify with sh tests/hexokit-features.sh and sh tests/stream-mux.sh if touching tmux, and bench tests on surface-echo (idle and under flood), surfaces-4/16, switch, and flood_tui_5s. Record findings and PR on g2-review. Stop rules apply: no speculative changes, default/pin flips, promotion, tags, or releases.

## Why

1. **The problem (T0 Priority 1 miss)**: In the 32-run T0 matrix (`60ed1f4a9`, `fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md`), local idle typing echo (`surface_echo_idle_ms`) missed the G2 target (`p50 ≤ 21 ms` and `p99 ≤ 40 ms`):
   - `D` (`mux/zstd`): local `p50 = 14.60 ms`, **`p99 = 68.63 ms`** (`max = 156.5 ms`, `10/120` trials `> 40 ms`).
   - `C` (`mux/none`): local `p50 = 19.10 ms`, **`p99 = 81.30 ms`** (`max = 111.7 ms`, `17/120` trials `> 40 ms`).
   - `A` (`legacy/none` baseline): local `p50 = 12.50 ms`, **`p99 = 54.98 ms`** (`max = 77.8 ms`, `5/120` trials `> 40 ms`).
   - `B` (`legacy/zstd`): local `p50 = 13.60 ms`, **`p99 = 64.70 ms`**.
   - Meanwhile, T0's preliminary gap-sweep diagnostics (`diagnostics/stages-local-{A,D}.json`) showed that at `gap = 100 ms` after `Enter` (truly idle), `D` achieved `network p99 = 5.47 ms` and `full p99 = 30.77 ms` (`0/20 > 40 ms`), whereas at `gap = 0, 15, 16, 17, 25 ms` after `Enter`:
     - `D` `network p99` jumped to `47.55 / 91.18 / 58.24 / 43.11 / 48.76 ms` (vs `A` `42.14 / 32.59 / 37.37 / 27.79 / 10.60 ms`).
     - `D` `render p99` reached `93.28 / 100.47 / 65.15 / 41.09 / 46.16 ms`, while `A` also hit `render p99 = 46.05 ms` at `17 ms` and `47.71 ms` at `25 ms`.

2. **Consequence of not fixing**: Interactive keystroke echo exhibits >40 ms tail stalls after `Enter` and during rapid typing across both `mux` and browser rendering, leaving Priority 1 red and keeping human `g2-review` on hold.

3. **Why trace-first before choosing a repo/fix**:
   - **Critical existing-code fact**: Pinned `shllai/tmux` `b2eb1b7504f97863175de261dd8ead21b8380305` (`stream-mux.c:1019–1082`) **already contains** an immediate fast path in `stream_mux_try_flush_client()`:
     ```c
     idle_window = (since_flush >= STREAM_MUX_FRAME_MS); /* 16 ms */
     ...
     if (len <= STREAM_MUX_IMMEDIATE_MAX && idle_window) { /* 256 B */
         stream_mux_flush_client_now(c, 1);
         return;
     }
     ```
   - Likewise, HexoKit's `app/frontend/src/components/terminal-client.tsx` (`1946–2106`) already has an adaptive immediate write path (`IMMEDIATE_WRITE_MAX_BYTES = 64`, gated on `!isBuffering() && !wroteImmediatelyThisFrame`).
   - Therefore, T0's browser-measured `"network"` bucket alone does **not** prove tmux pacing causality — e.g., post-`Enter` shell prompt redraws could exceed `256 B`, shift `mux_last_flush_ms` later than `Enter`, trigger `TTY_SYNCING`, hit credit/transport scheduling in Go (`terminals_ws.go` / `tmuxmux`), or stall on the browser main thread / `wroteImmediatelyThisFrame` / `rAF` before `onmessage` or `xterm.write` runs. Reproducing and timestamping every stage first prevents duplicating existing logic or shipping a speculative fix in the wrong repository.

## What Changes

### 1. Isolated Environment, Pinned Binary & Fast-Feedback Protocol

- Work in a clean HexoKit worktree based on `hexokit-perf` (`60ed1f4a9`) and run `just setup`.
- Build/use pinned `shllai/tmux` revision `b2eb1b7504f97863175de261dd8ead21b8380305` (verified SHA256 and isolated `#{hexokit_features}` including `stream-mux-paced`).
- In every test and benchmark subprocess, unset `TMUX` and `TMUX_PANE` and export a fresh private `TMUX_TMPDIR` (`mktemp -d /tmp/hk-rig.XXXXXXXX`). Never attach to live tmux servers or live `xk serve`.
- Enforce Constitution § Fast Feedback: independent workload shards targeting `≤ 5 min` with a hard `6 min` wall-clock cap; start with bounded hypothesis checks (`RK_CHECK_SECONDS=60`) and targeted regressions (`RK_CHECK_SECONDS=120`); diagnose bottlenecks before retrying (no blind retries).
- Save all durable raw JSON, logs, trace captures, commands, and metadata outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/<session>/`.

### 2. End-to-End Stage Tracing & Reproducer (Mandatory Gate Before Fixing)

Add opt-in diagnostic tracing (strictly disabled in production defaults and scored benchmark runs — zero overhead when off, payload-free timestamps/counts only) and a reproducible gap-sweep harness exercising **0, 15, 16, 17, 25, and 100 ms after Enter**, plus truly idle input, rapid typing, small writes around `256 B`, synchronized redraws (`\e[?2026h...\e[?2026l`), and concurrent bulk output:

1. **Key dispatch** (browser input send timestamp).
2. **Relay uplink**: `RelayMux.send` → Go `/ws/terminals` (`app/backend/api/terminals_ws.go`) → `tmuxmux` `OP_DATA_IN` write (`app/backend/internal/tmuxmux/`).
3. **tmux `stream-mux` stage** (diagnostic build of `b2eb1b750` if needed to inspect internals):
   - Input receipt and `tty.out` enqueue (`stream_mux_schedule_flush`, `EVBUFFER_LENGTH(c->tty.out)`).
   - Actual `c->mux_last_flush_ms` and `since_flush` / `since_hold` at `stream_mux_try_flush_client()` entry (separating the `Enter` prompt flush timestamp from `Enter` keystroke dispatch!).
   - Decision branch taken (`TTY_SYNCING`, `>= STREAM_MUX_CHUNK_SIZE`, `<= 256 && idle_window`, `mux_saw_sync_end`, or timer deferral), armed `mux_flush_timer` `delay_ms` vs actual callback fire time, `mux_credit`, and `mux_output_paused`.
   - `OP_DATA_OUT` frame emission timestamp.
4. **Relay downlink**: Go `tmuxmux` read → optional `zstd` encode → WebSocket write (`terminals_ws.go`).
5. **Browser receive & render**:
   - WebSocket `onmessage` → `RelayMux` demux / `fzstd` decompress.
   - `TerminalClient.handleInbound` (`app/frontend/src/components/terminal-client.tsx`): `chunk.length`, `isBuffering()`, `wroteImmediatelyThisFrame`, `flushRafId`, immediate vs coalesced path, `terminal.write` start and completion callback, and `requestAnimationFrame` / visible glyph observation.

Produce a concise stage-by-stage attribution table proving which stage(s) first introduce `> 40 ms` latency at `0/15/16/17/25/100 ms` across `A` (`legacy/none`), `C` (`mux/none`), and `D` (`mux/zstd`). **Do not choose or implement a fix until the late stage is reproduced.**

### 3. Targeted, Independently Reversible Fix (`shllai/hexokit` and/or `shllai/tmux`)

Apply only the minimal fix(es) proven by Phase 2 trace evidence:

- **If HexoKit (`shllai/hexokit`, PR against `hexokit-perf`)**:
  - Eliminate proven post-`Enter` rAF stalls, adaptive write-batching bottlenecks (`IMMEDIATE_WRITE_MAX_BYTES`, `wroteImmediatelyThisFrame` per-frame reset interaction with post-`Enter` prompt echo, `flushToTerminal` coalescing), or Go relay/transport buffering delays in `app/frontend/src/components/terminal-client.tsx`, `app/frontend/src/lib/relay-mux.ts`, `app/backend/api/terminals_ws.go`, or `app/backend/internal/tmuxmux/`.
  - Preserve strict byte ordering, deferred reset/clear flicker-free semantics, flood coalescing (`cat 20 MB` and 60 fps TUI redraws), and existing test contracts.
- **If tmux (`shllai/tmux`, `plain:true` PR against `shllai/tmux` `hexokit-perf`)**:
  - Only touch `shllai/tmux` if Phase 2 proves tmux scheduling/pacing causes the delay.
  - **MUST NOT** duplicate `stream_mux_try_flush_client`'s existing `<= 256 B` / outside-`TTY_SYNCING` / `>= 16 ms` immediate path.
  - Preserve `TTY_SYNCING` (`\e[?2026h...l` atomic frame coalescing + 32 ms hard cap), bulk burst pacing, credit flow control, and fair service across concurrent streams.
  - Keep changes independently reversible and strictly scoped.
- If trace evidence proves **both** a tmux pacing stage and a HexoKit browser/transport stage independently exceed budget, fix each in its owning repository as a separate, independently reversible, individually measured change.

### 4. Regression Tests, Controls & `g2-review` Evidence

- **Unit & direct regression tests**:
  - Timing and ordering tests covering `0, 15, 16, 17, 25, 100 ms` gaps after `Enter`, truly idle input, rapid typing, small writes around `256 B`, synchronized redraws, and concurrent bulk output — verifying zero duplicated keys, zero reordered output, and zero flood starvation.
  - If touching `shllai/tmux`: build separately with `--enable-debug --enable-asan`, run `sh tests/hexokit-features.sh` and `sh tests/stream-mux.sh` plus the new regression tests, and attach logs (keep sanitizer timings out of scored benchmarks).
  - For HexoKit changes: run `just lint`, `just test-backend-race`, `just test-frontend`, `just build`, and affected E2E tests in bounded `< 6 min` units.
- **Paired Before/After benchmarks (`just bench-terminal`, local and `--wan`)**:
  - `surface-echo` (idle and under flood): require local idle `p50 ≤ 21 ms` and `p99 ≤ 40 ms` with no regression on under-flood or WAN.
  - Required control workloads: `surfaces-4`, `surfaces-16`, `switch` (including WAN `switch_isolated`), and `flood_tui_5s` (WS bytes and renderer CPU).
  - Revert any change that breaks correctness or trades one regression for another.
- **Recording & Stop Rules**:
  - Record findings, paired before/after tables, SHAs/digests, raw artifact paths, and PR link(s) on `g2-review`.
  - **Hard stop rules**: no speculative changes, no default flips (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off preserved), no pin flips (`configs/tmux/pinned-version.env` unchanged), no promotion to `main`, no tags, and no releases.

## Affected Memory

- `hexokit/ui/terminal`: (modify) Update Terminal Write Batching / adaptive flush documentation if `terminal-client.tsx` or `relay-mux.ts` write-scheduling semantics change.
- `hexokit/tmux-sessions`: (modify) Update stream-mux relay transport/pacing documentation if backend `tmuxmux` or `stream-mux` contract behavior changes.

## Impact

- **HexoKit frontend**: `app/frontend/src/components/terminal-client.tsx`, `app/frontend/src/components/terminal-client.test.tsx`, `app/frontend/src/lib/relay-mux.ts`, `app/frontend/src/lib/relay-mux.test.ts`
- **HexoKit backend**: `app/backend/api/terminals_ws.go`, `app/backend/api/terminals_ws_test.go`, `app/backend/internal/tmuxmux/`
- **Benchmark & evidence**: `app/frontend/tests/bench/terminal-bench.spec.ts` (if adding gap-sweep/idle/rapid-typing diagnostic assertions without altering frozen T0 workload schemas), `fab/plans/sahil/perf/` (T1 findings report), durable artifacts under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/`
- **External sibling repo (conditional on trace proof)**: `shllai/tmux` (`stream-mux.c`, `tests/stream-mux.sh`, `tests/hexokit-features.sh`) via separate `plain:true` PR targeting `hexokit-perf`

## Open Questions

- None blocking intake — the repository ownership decision (`shllai/hexokit` vs `shllai/tmux` vs both) is explicitly gated on Phase 2 end-to-end trace attribution.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Target `hexokit-perf` exclusively with base branch `hexokit-perf` and zero promotion, default/pin flips, tags, or releases | Explicitly mandated by user prompt and `g2-261220/plan.md` hold decision (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off) | S:100 R:95 A:100 D:100 |
| 2 | Certain | Use pinned `shllai/tmux` `b2eb1b7504f97863175de261dd8ead21b8380305` and do not duplicate its existing `<=256 B / >=16 ms` immediate flush in `stream_mux_try_flush_client` | Explicitly stated in CRITICAL T1 REQUIREMENT and verified directly in `b2eb1b750:stream-mux.c:1063` | S:100 R:95 A:100 D:100 |
| 3 | Confident | Choose fix ownership (`shllai/hexokit`, `shllai/tmux` with `plain:true`, or both as separate reversible PRs) strictly from Phase 2 end-to-end trace attribution at 0/15/16/17/25/100 ms after Enter | Prompt explicitly specifies trace-first attribution before selecting the owning repo; exact late stage is an empirical outcome of Phase 2 | S:85 R:80 A:70 D:65 |
| 4 | Certain | Enforce Fast Feedback constitution (`<=5 min` target, `6 min` hard cap per shard) and isolated subprocesses (`unset TMUX TMUX_PANE`, fresh private `TMUX_TMPDIR`) | Explicitly required by prompt and `fab/project/constitution.md` § Fast Feedback | S:100 R:95 A:100 D:100 |
| 5 | Certain | Store durable T1 raw outputs and logs under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T1/<session>/` outside Git and keep diagnostic tracing strictly opt-in / out of scored runs | Matches `g2-261220/plan.md` § Measurement and isolation protocol and T0 artifact layout | S:95 R:95 A:95 D:95 |
| 6 | Certain | Verify fixes with paired before/after `surface-echo` (idle + under flood), `surfaces-4/16`, `switch`, and `flood_tui_5s` benchmarks, plus `sh tests/hexokit-features.sh` and `sh tests/stream-mux.sh` (with ASan build) if touching `shllai/tmux`, and record findings/PR on `g2-review` | Explicitly required by prompt and `g2-261220/plan.md` | S:95 R:90 A:95 D:95 |

6 assumptions (5 certain, 1 confident, 0 tentative, 0 unresolved).
