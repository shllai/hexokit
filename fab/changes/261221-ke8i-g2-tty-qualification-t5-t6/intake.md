# Intake: G2 Live TTY Surfaces Qualification — Precheck, Conditional T5 & T6 Review Packet

**Change**: 261221-ke8i-g2-tty-qualification-t5-t6
**Created**: 2026-12-21

## Origin

> Execute HexoKit qualification task (precheck, then conditional T5 and T6) from /home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md targeting hexokit-perf only.
> Follow the Fast Feedback constitution: independent workload shards (5 min target, hard 6 min max), durable results, no blind retries. Only genuine endurance tests may exceed this with checkpoints, watchdog, fixed deadline and cleanup.
> Work in a fresh HexoKit worktree based on hexokit-perf and run just setup. In all test/benchmark subprocesses unset TMUX and TMUX_PANE and export a fresh private TMUX_TMPDIR. Rig isolation and synthetic data only, no live sessions or unauthorized remote access.
> Procedure:
> 1. Freeze the clean HexoKit/tmux pair after tuning.
> 2. Run one complete four-round matrix as a precheck before any overnight soak.
> 3. If any target still fails precheck, publish an interim HOLD report with reproducible next actions, notify, and STOP (no long soak on a failing candidate).
> 4. If precheck passes, execute conditional T5 failure exercises (2hr mixed + 8hr soak with checkpoints/watchdog, 100 disconnect/reconnect cycles, fallback, rollback rehearsal, real device/WAN observation) and T6 human review packet.
> 5. Produce qualification evidence PR with known gaps, raw artifact paths, and per-target results. Report PR link on g2-review. Stop for human G2 decision even with clean results. No promotion, tags, releases, default or pin flips.
>
> After /skill:fab-new creates the change, run `fab status set-base-branch <new-change> hexokit-perf`.

One-shot invocation of `/fab-new` executing the qualification stage (T5 precheck, conditional T5 failure/endurance exercises, and conditional T6 two-session human review packet) of `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md` (committed at `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning.md`) on the `hexokit-perf` experimental branch.

Prior tuning tasks T0–T4 are merged on `shllai/hexokit:hexokit-perf` tip **`f675efbdfde2a819444d7504cfa7a04e4cde81ec`**:
- **T0** (`#1507`, `60ed1f4a9`): Surface benchmark fixture, 32-run baseline matrix & attribution report (`fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md`)
- **T1** (`#1508`, `bff85421f` + `shllai/tmux#7` `f478ddf3a677a161a9533a099f44a71fc52cd3a2`): Interactive echo latency fixes (`fab/plans/sahil/perf/26-12-21-g2-tty-t1-results.md`)
- **T2** (`#1509`, `0cf8def99`): Flood backpressure and browser work slicing (`fab/plans/sahil/perf/26-12-21-g2-tty-t2-results.md`)
- **T3** (`#1510`, `b64f44489`): Scale 4, 9, and 16 live TTY surfaces (`fab/plans/sahil/perf/26-12-21-g2-tty-t3-results.md`)
- **T4** (`#1511`, `f675efbdf`): Cross-session switching reduction and replay tests (`fab/plans/sahil/perf/26-12-21-g2-tty-t4-results.md`)

Paired tuned `shllai/tmux` revision: **`f478ddf3a677a161a9533a099f44a71fc52cd3a2`** (`shllai/tmux#7`, branch `g2-tty-t1-echo-pacing`, stacked on `b2eb1b7504f97863175de261dd8ead21b8380305` `shllai/tmux#6`; note `shllai/tmux#7` is currently `OPEN` against `shllai/tmux:hexokit-perf` — record this explicitly in provenance and known gaps).

## Why

Gate **G2** (`g2-review`) is the human-owned decision gate before considering any promotion of `stream-mux` + pacing + streaming zstd (`hexokit-perf` + paired `shllai/tmux`) toward `main` or flipping defaults. While T1–T4 each validated their own targeted workloads and controls on intermediate commits, no complete, order-balanced four-round matrix (`A`, `B`, `C`, `D` on both Local and WAN) has yet been run on the single frozen post-T4 revision pair (`f675efbdf` + `f478ddf3`).

Running a disciplined, gated qualification sequence prevents two costly failures:
1. **Wasting 10+ hours of soak and 152+ T6 benchmark runs on a failing candidate**: T3 and T4 reports already flagged open blockers (`surfaces` idle/mixed renderer CPU vs A in T3, and Local `switch_cross_session_ms` `p50` ~23.5–24.9 ms vs `< 15 ms` in T4). Executing one complete four-round precheck matrix first gives an authoritative, clean-tree (`git_dirty: false`) verdict across all six revised G2 targets on the integrated candidate before committing to overnight endurance soaks and T6.
2. **Promoting or holding without complete, reproducible evidence**: Whether the precheck triggers an **interim HOLD** or unlocks **conditional T5 + T6**, human reviewers on `g2-review` need exact SHA/digest provenance, mechanically pooled percentiles (never averaged percentiles), paired round-by-round variation, raw artifact paths, known gaps, and concrete next reproducible experiments — without touching production defaults, pins, tags, releases, or `main`.

## What Changes

This is a **qualification, measurement, and documentation-only change** targeting `hexokit-perf`. **Zero production code, benchmark harness, config, default, or `shllai/tmux` edits** are permitted in this PR. All benchmark, aggregation, and (if triggered) soak helper scripts live outside Git under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/` alongside raw artifacts, keeping `git diff hexokit-perf -- app/ scripts/ configs/` empty.

### 1. Frozen Binary Pair, Clean-Tree Worktree & Isolation Verification

1. **Freeze exact revisions**:
   - `shllai/hexokit`: `f675efbdfde2a819444d7504cfa7a04e4cde81ec` (`hexokit-perf` tip post-T4 `#1511`).
   - `shllai/tmux`: `f478ddf3a677a161a9533a099f44a71fc52cd3a2` (`shllai/tmux#7` head; explicitly note its `OPEN` PR state vs `origin/hexokit-perf` `b2eb1b750`).
   - Frozen T0 reference for comparison: HexoKit `60ed1f4a9` + tmux `b2eb1b750` (`/home/ubuntu/.local/share/hexokit/perf/g2-261220/T0/261221-t0/`, `fab/plans/sahil/perf/26-12-21-g2-tty-t0-results.md`).
2. **Build clean release `tmux` from archive** (leave `/home/ubuntu/code/shllai/tmux` untouched):
   ```bash
   tmux_dir="/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5-precheck/tmux-rel-f478ddf3"
   rm -rf "$tmux_dir" && mkdir -p "$tmux_dir"
   git -C /home/ubuntu/code/shllai/tmux archive f478ddf3a677a161a9533a099f44a71fc52cd3a2 | tar -x -C "$tmux_dir"
   (cd "$tmux_dir" && sh autogen.sh && ./configure && make -j4)
   sha256sum "$tmux_dir/tmux"
   ```
   Verify `#{hexokit_features}` includes `stream-mux-paced` inside an isolated subshell (`unset TMUX TMUX_PANE`, fresh `TMUX_TMPDIR=$(mktemp -d /tmp/hk-rig.XXXXXXXX)`, EXIT cleanup). Use this single release binary throughout the entire precheck (and T5/T6 if unlocked).
3. **Clean HexoKit worktrees (`git_dirty: false`)**:
   - Run `just setup` in this fresh `hexokit-perf` worktree.
   - Because `fab/changes/261221-ke8i-g2-tty-qualification-t5-t6/` makes this worktree dirty for `scripts/bench-terminal.sh` (`git_dirty: true`), execute every scored benchmark shard from a clean temporary detached worktree checked out at exact SHA `f675efbdfde2a819444d7504cfa7a04e4cde81ec` (e.g., `/tmp/hk-g2-qualify-clean-f675efbdf`) after running `just setup` there, verifying `git rev-parse HEAD == f675efbdfde2a819444d7504cfa7a04e4cde81ec` and `git status --porcelain` is empty. Remove the temporary detached worktree via `git worktree remove` when measurements finish. (For conditional T6 Session 2, create a fresh clean detached worktree and fresh processes per `plan.md` § T6.)
4. **Strict isolation & network shaping checks**:
   - Every test/benchmark subprocess MUST execute with `unset TMUX TMUX_PANE` and a fresh `export TMUX_TMPDIR="$(mktemp -d /tmp/hk-rig.XXXXXXXX)"` cleaned up on exit. Verify isolation before starting; never attach to live `xk serve` or user tmux servers.
   - Run serially on an idle host with the same Chromium build, `1280×800` viewport, WebGL, and `reducedMotion: "reduce"`.
   - Before and after every `--wan` shard (`100 ms RTT / 20 Mbit/s` port-scoped shaping), record `tc qdisc show dev lo` (`noqueue`). Stop immediately on foreign shaping or failed cleanup. Verify `wan.observed.verified == true` on every WAN JSON.
   - Verify defaults remain untouched (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, tracing off, `configs/tmux/pinned-version.env` unchanged).

### 2. Precheck — Complete Four-Round Matrix (Fast Feedback Sharded)

Run **one complete four-round matrix** across all four configurations (`A`: `legacy/none`, `B`: `legacy/zstd`, `C`: `mux/none`, `D`: `mux/zstd`) on both **Local** and **WAN** in exact order:
- **Round 1**: `A B D C` (`switch,surface-echo,flood,go` + `surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16`)
- **Round 2**: `B C A D` (`switch,surface-echo,flood` + `surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16`)
- **Round 3**: `C D B A` (`switch,surface-echo,flood` + `surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16`)
- **Round 4**: `D A C B` (`switch,surface-echo,flood` + `surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16`)

**Fast Feedback sharding rule** (Constitution § Fast Feedback — 5 min target, 6 min hard max per unit):
- Never run unsharded `--only surfaces` (~460 s, exceeds 6 min). Split each cell-round into independently runnable, independently logged shards that each finish well under 5 min:
  - Core shard: `--only switch,surface-echo,flood,go` (Round 1) or `--only switch,surface-echo,flood` (Rounds 2–4)
  - Scale shards: `--only surfaces-1`, `--only surfaces-4`, `--only surfaces-9`, `--only surfaces-16`
- Run each shard with explicit flags:
  ```sh
  just bench-terminal --tmux-bin "$tmux_bin" --tmux-rev "f478ddf3a677a161a9533a099f44a71fc52cd3a2" \
    --relay "$relay" --enc "$encoding" --only "$shard_workloads" --label "$label" --save "$out/$label.json"
  ```
  (appending `--wan` for WAN shards).
- Merge the 5 shards per `(network, round, cell)` into one logical cell-round JSON via `node scripts/bench-terminal-report.mjs --merge` while retaining all raw per-shard JSONs and logs under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5-precheck/<session>/`.
- **No blind retries**: if any shard times out (>6 min), hits `fallback: true`, degrades WAN shaping, or fails an assertion, retain the artifact, release resources, diagnose the cause, and document it honestly — never drop a slow trial or selectively rerun for a pass.
- **Statistical aggregation** (saved to `aggregate.json` with reproducible command/script):
  - Pool raw trial arrays per `(network, cell)` for `p50`/`p95`/`p99`/`max`/`n`/`>500ms`/`>1s` (never average percentiles).
  - Report run medians and min–max ranges for CPU %, WS bytes, and elapsed time. Compare before rounding.
  - Show round-by-round paired variation (especially TUI renderer CPU and surfaces CPU), plus 2×2 factorial effects (`A→B`, `C→D` encoding; `A→C`, `B→D` mux; `A→D` combined) and comparison vs frozen T0 baseline.

### 3. Precheck Gate Evaluation & Branching Decision

Evaluate all **six revised G2 targets** (plus safeguards) for **D (`mux/zstd`) vs A (`legacy/none`)** on the precheck matrix:

| # | Target | Required outcome (D vs A) |
|---|---|---|
| 1 | **Typing** | Local idle `surface_echo_idle_ms`: `p50 ≤ 21 ms` and `p99 ≤ 40 ms` |
| 2 | **Output under load** | Local & WAN `flood_cat_20mb`: `≥ 5×` fewer WS bytes, faster completion than A, daemon CPU `≤ 20%` (safeguard: `surface_echo_under_flood_ms` `p99 ≤ A` on both networks) |
| 3 | **Simultaneous TTY surfaces** | At 4, 9, and 16 visible surfaces on both Local & WAN: idle renderer CPU, mixed renderer CPU, cold open to all correct markers, focused echo `p99`, and worst-neighbor update delay `p99` each `≤ A`; `attach_procs == 0`, `pty_fds == 0`, every surface live (`valid == true`) |
| 4 | **Switching** | Local `switch_cross_session_ms`: `p50 < 15 ms` AND strictly faster than A at `p50`, `p95`, `p99` (unmodified animation-frame observation) |
| 5 | **Protect WAN switching** | WAN `switch_isolated_ms`: `p95 ≤ A`, `p99 ≤ A`, zero trials `> 1 s` |
| 6 | **Protect TUI redraws** | `flood_tui_5s` (5 s at 60 fps): `≥ 5×` fewer WS bytes and lower renderer CPU than A on both Local & WAN |

#### Branch A — Any target FAILS precheck (Interim HOLD & STOP)
- **STOP before spending overnight soak or T6 budget.** Do NOT run the 2-hour/8-hour soak or the 2×76-run T6 matrix on a failing candidate.
- Publish an **Interim Precheck HOLD Report** at `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning-results.md` clearly labeled **INTERIM PRECHECK HOLD** (preserving the historical 2/6 verdict separately), containing:
  - Frozen SHA/digest provenance (including `shllai/tmux#7` `OPEN` PR status)
  - Full 4-round Local & WAN tables (pooled percentiles, medians, min–max spreads, per-round paired deltas, 2×2 factor analysis, T0→Precheck delta)
  - Explicit per-target PASS/FAIL/INCONCLUSIVE scorecard across all 6 revised targets and safeguards
  - Known gaps (including every failed target, why T5 endurance soaks & T6 two-session matrix were intentionally not executed on a failing candidate, and any unmerged tmux PR / hardware gaps)
  - Reproducible next actions (exact smallest experiment / target repo / owner hypothesis per failing target)
  - Complete raw artifact index under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5-precheck/<session>/` and links to T0–T4 PRs (`#1507`–`#1511`, `shllai/tmux#6`, `#7`)
- Proceed directly to Section 6 (Qualification Evidence PR, `g2-review` update & notification, STOP).

#### Branch B — ALL six targets PASS precheck (Execute Conditional T5 & T6)
Proceed sequentially to Section 4 (T5) and Section 5 (T6), then Section 6.

### 4. Conditional T5 — Failure Exercises & Recovery Rehearsal *(only if Precheck PASSES)*

All exercises run on disposable sessions with synthetic data, private `TMUX_TMPDIR`, and durable logs under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5/<session>/`. Record exact versions, seeds, event counts, recovery times, metrics series, and failure logs.

1. **Endurance soaks (2-hour mixed workload, then 8-hour overnight soak)**:
   - Mix idle periods, typing, redraws, floods, repeatedly adding/removing live TTY surfaces, and multiple concurrent viewers.
   - Sample memory (daemon RSS + browser renderer), open FDs, child processes, Go goroutines, and queue depth every minute to durable JSONL/CSV checkpoints.
   - Enforce Constitution § Fast Feedback endurance contract: declared fixed deadline, periodic durable progress checkpoints, an independent stall watchdog that aborts and captures diagnostics if progress stalls, and guaranteed EXIT cleanup of all rig processes and sockets.
   - After warmup, compare equivalent quiet periods hourly for persistent growth; verify zero crashes, hangs, corrupted output, or misdirected input, and confirm all viewers and resources drain cleanly on close.
2. **100 disconnect/reconnect cycles**:
   - Run 100 cycles across idle and active streams covering delayed replies, network jitter, packet loss, slow readers, tab suspension, socket closure, and disposable daemon restarts.
   - Verify no stale credit, deadlock, duplicate input, or silent data loss; verify fresh terminal state on reconnect, explicit errors for unrecoverable sessions, and tmux session preservation when only the client disconnects.
3. **Compatibility & fallback matrix** *(strictly separate from scored runs)*:
   - Exercise supported older tmux (lacking `stream-mux-paced` / `stream-mux`), missing mux capability, unavailable zstd, mixed client versions, and forced `legacy`/`none`.
   - Confirm documented negotiation or explicit refusal, usable fallback where supported, and accurate transport/fallback reporting.
4. **Isolated rollback rehearsal**:
   - On an isolated installation/state root, first disable both experimental paths (`legacy`/`none`), then separately restore previous known-good binaries and configuration.
   - Verify session access, switching, typing, and output after each step; document exact commands, interruption windows, and measured recovery times.
5. **Real device & WAN observation**:
   - Repeat switching, typing under load, and simultaneous TTY viewing on a hardware-accelerated desktop and a lower-powered mobile client over a real WAN against a dedicated test endpoint, recording device, renderer, RTT, loss, and max clean surface count.
   - If a physical desktop/mobile client or authorized dedicated WAN endpoint is unavailable from this headless host, do NOT use live sessions or unauthorized remote access; document the exact missing device/network coverage honestly as an open gap (`plan.md`: "Missing device or network coverage remains open").

### 5. Conditional T6 — Two-Session Human Review Packet *(only if Precheck & T5 PASS)*

- Run the full benchmark matrix **twice** (`Session 1` and `Session 2`) on the exact same frozen pair in separate sessions with fresh processes and fresh clean detached worktrees, saving raw artifacts under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T6/session-1/` and `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T6/session-2/`.
- **Session 1 round order**: `A B D C`, `B C A D`, `C D B A`, `D A C B`.
- **Session 2 reversed round order**: `D A C B`, `C D B A`, `B C A D`, `A B D C`.
- On each network in each session, add **11 alternating A/D pairs** with `--only switch,surface-echo` (each shard well under 5 min) so every session reaches **300 switches/category**, **450 idle echoes**, and **375 sibling-flood echoes** per A and D per network (76 logical invocations per session, sharded ≤6 min each).
- Score each session **independently** — never pool Session 1 and Session 2 to rescue a miss.
- Write `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning-results.md` with:
  - Revised scorecard per session (5 retained G2 rows + 1 live TTY scaling row; historical 2/6 verdict preserved separately)
  - Capacity table by surface count (1/4/9/16), device, and network
  - All subchecks, T5 stability/failure/fallback/rollback results, T0 baseline comparison and drift explanation for A or B
  - Raw artifact paths, PR/test/CI links (including `shllai/tmux#7` release + ASan logs), worst traces, rollback instructions, and remaining risks
  - Recommendation: recommend human G2 consideration ONLY when all 6 revised targets pass in BOTH sessions and every safeguard passes; otherwise list blockers and next reproducible experiment.

### 6. Qualification Evidence PR, `g2-review` Notification & Mandatory Human Stop

- Verify `git diff hexokit-perf -- app/ scripts/ configs/` is empty (documentation-only qualification PR; defaults, pins, tags, releases, and `main` untouched).
- Open the qualification evidence PR targeting `hexokit-perf` only, including known gaps, raw artifact paths, and per-target results in the PR body (with `No evidence: documentation-only qualification report PR` per Constitution § PR Evidence since zero UI/CLI/runtime code changes).
- Record the report path, raw artifact path, PR link, and explicit per-target verdicts / blockers on operator item `g2-review` (`tmux -L hexokit`):
  ```bash
  xk operator track -L hexokit note g2-review "<verdict, report path, PR URL, artifact path, and blockers/next actions>"
  ```
- Notify and **STOP** for human G2 decision even if all results are clean. No promotion, tags, releases, default flips, or pin flips.

## Affected Memory

None — this change produces qualification measurements outside Git and a qualification evidence report under `fab/plans/sahil/perf/`. It introduces no production behavior, CLI, API, or architectural changes requiring `docs/memory/` updates.

## Impact

- **Committed repository files**:
  - `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning-results.md` (new — either Interim Precheck HOLD Report or complete T5+T6 Human Review Packet depending on precheck gate outcome)
  - `fab/changes/261221-ke8i-g2-tty-qualification-t5-t6/*` (fab change artifacts)
- **Durable external artifacts (outside Git)**:
  - `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5-precheck/<session>/` (precheck per-shard JSONs, merged cell-round JSONs, logs, `qdisc` checks, `commands.txt`, `manifest.json`, `aggregate.json`, clean tmux build)
  - Conditionally (only if precheck passes): `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T5/<session>/` and `/home/ubuntu/.local/share/hexokit/perf/g2-261220/T6/{session-1,session-2}/`
- **Operator ledger**:
  - Note appended to existing `g2-review` item on tmux server `hexokit`
- **Explicitly untouched**:
  - All production code, tests, scripts, and configs (`app/`, `scripts/`, `configs/`)
  - Shared `shllai/tmux` checkout (`/home/ubuntu/code/shllai/tmux`)
  - Defaults (`RK_TERMINAL_MUX=legacy`, `RK_TERMINAL_ENC=zstd`, switch tracing off) and `configs/tmux/pinned-version.env`
  - `main` branch, tags, releases, and promotions

## Open Questions

None — `/home/ubuntu/.local/share/hexokit/perf/g2-261220/plan.md`, the user's procedure, and the Fast Feedback constitution fully specify the frozen pair, sharding constraints, isolation rules, precheck gate, conditional T5/T6 exercises, evidence PR requirements, `g2-review` reporting, and stop rules.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Target branch is `hexokit-perf` only via `fab status set-base-branch`; no promotion to `main`, tags, releases, default flips, or pin flips | Explicitly mandated in user prompt and `plan.md`; G2 stays human-owned even with clean results | S:100 R:95 A:100 D:100 |
| 2 | Certain | Freeze HexoKit `f675efbdfde2a819444d7504cfa7a04e4cde81ec` (`hexokit-perf` tip post-T4 `#1511`) paired with `shllai/tmux` `f478ddf3a677a161a9533a099f44a71fc52cd3a2` (`shllai/tmux#7`), built cleanly from `git archive` without touching `/home/ubuntu/code/shllai/tmux`, and record `shllai/tmux#7`'s `OPEN` PR status in provenance/gaps | Verified directly via git and `gh pr view 7 -R shllai/tmux`; matches the exact tuned pair validated across T1–T4 | S:95 R:95 A:95 D:100 |
| 3 | Certain | Execute all scored benchmark shards from a clean detached temporary worktree at `f675efbdf` (`git_dirty: false`) and enforce `unset TMUX TMUX_PANE` + fresh private `TMUX_TMPDIR` per subprocess | Required by `plan.md` measurement protocol and `scripts/bench-terminal-report.mjs` dirty-tree validation; mirrors `p2s-review` and T0–T4 | S:100 R:95 A:100 D:100 |
| 4 | Certain | Shard every matrix cell-round into ≤5 min target / 6 min hard-max units (`switch,surface-echo,flood[,go]` plus independent `surfaces-1`, `surfaces-4`, `surfaces-9`, `surfaces-16`) and merge via `scripts/bench-terminal-report.mjs --merge` | Constitution § Fast Feedback and `scripts/bench-terminal.sh` explicitly require sharding `surfaces` (~460 s unsharded) into per-scale runs | S:100 R:95 A:100 D:100 |
| 5 | Certain | Strictly honor the precheck gate: if ANY of the 6 revised G2 targets fails the 4-round precheck matrix, publish an interim HOLD report, open the evidence PR to `hexokit-perf`, record on `g2-review`, notify, and STOP without executing the 2hr/8hr soak or T6 | Explicitly specified in prompt Procedure #3 and `plan.md` § T5 ("publish an interim hold report ... before spending the overnight and T6 budgets") | S:100 R:95 A:100 D:100 |
| 6 | Confident | Keep the qualification evidence PR strictly documentation-only (`fab/plans/sahil/perf/` + `fab/changes/`) and store any runner/aggregator/soak helper scripts alongside raw artifacts under `/home/ubuntu/.local/share/hexokit/perf/g2-261220/` | Matches `p2s-review` (`#1497`) precedent and preserves zero diff across `app/`, `scripts/`, `configs/`; easily reversible if a helper were ever needed in Git | S:75 R:85 A:80 D:70 |
| 7 | Confident | Write the qualification report to `fab/plans/sahil/perf/26-12-20-phase2-stabilization-and-tuning-results.md` in both branches (clearly labeled **INTERIM PRECHECK HOLD** on Branch A, or full **Revised G2 Scorecard — T5 + T6 Human Review Packet** on Branch B) | `plan.md` § T6 designates this exact canonical filename; using it for either outcome keeps one authoritative location for `g2-review` reviewers | S:70 R:85 A:75 D:65 |
| 8 | Certain | If conditional T5 runs on this headless host without an authorized dedicated remote WAN endpoint or physical mobile client, document real-device/WAN observation honestly as an open gap rather than touching live sessions or unauthorized remote hosts | Prompt forbids live sessions and unauthorized remote access; `plan.md` § T5 explicitly states "Missing device or network coverage remains open" | S:85 R:90 A:90 D:90 |
| 9 | Certain | No `just demo` UI/CLI recordings are required because this PR changes zero observable UI, shell, or CLI code (`No evidence: documentation-only qualification report PR`) | Constitution § PR Evidence scopes demo recordings to observable UI/shell/CLI behavior changes; matches `p2s-review` (`#1497`) | S:90 R:95 A:95 D:95 |

9 assumptions (7 certain, 2 confident, 0 tentative, 0 unresolved).
