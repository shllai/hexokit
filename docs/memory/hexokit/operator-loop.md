---
type: memory
description: "The decoupled host-level operator loop (`HostLoop`) and `xk operator run-exec` wrapper. Covers deterministic PlanTick and unbound autopilot passes, single `CheckHost` sweeps, bounded-parallel triage runs on `rk-daemon/_rk-operator`, durable `Queued` overflow, `operator/loop.log`, `--triage-only`, `rk-daemon` `$TMUX` safety, judgment selection, quiet streaks, Activity, and restart survival."
---
# Operator Loop

**Domain**: run-kit

## Overview

The host operator loop (`internal/operatorloop/host_loop.go`, `HostLoop`) runs as a decoupled host-level goroutine started in `cmd/xk/serve.go` alongside `cron.NewTicker` and gated per iteration by `settings.Load().CronTicker`. It separates deterministic execution from headless LLM triage:

1. **Deterministic phase** (every `DefaultDeterministicInterval = 30s` and on immediate wake signals, never blocked by in-flight LLM triage runs): enumerates live workspace servers (excluding `daemon.ServerSocket` `"rk-daemon"`), runs fail-closed `operator.GCStaleWorkspaces`, and sweeps workspaces concurrently in a bounded 4-worker pool serialized per workspace — running `planmachine.Tick` for bound workspaces (`@rk_srv_plan_project`) and `autopilot.Step` for unbound workspaces with unfinished or inline-PR-pending attempts in host `state.yaml`, preserving any `PassRecord` escalations in `pendingPasses` until consumed by `judgmentSet`.
2. **Check & triage phase**: transcribes finished runs from `rk-daemon/_rk-operator` into `$XDG_STATE_HOME/hexokit/operator/loop.log`, drains durable `Queued: true` overflow records oldest-first as host concurrency slots open, and — when a check is due via the host backoff ladder (`3m→24m`), earliest `operator.PendingIdleRecheck`, `60s`-debounced agent-state wake edge (`operator/host-cursor.yaml`), pending deterministic escalations, or `operator/host.wake` — runs a single `operator.CheckHost` sweep over non-busy eligible workspaces and host-wide watches (`workspace: ""`), skipping `CheckHost` when host concurrency is saturated. It evaluates `judgmentSet` in Go for every swept scope (including unchanged checks when escalations or unanswered notes exist) and launches bounded-parallel headless triage runs (`--triage-only`) on `rk-daemon/_rk-operator` (max 1 active run per workspace, host cap `operator.max_concurrent_runs`, default `3`), persisting overflow scopes with `Queued: true`.

Each run executes inside its own tmux window via `xk operator run-exec` and writes durable records on disk, so a fresh daemon rebuilds state from files and tmux alone (Constitution II) and running windows survive daemon restarts (Constitution VI). `internal/operatorloop` imports `cron`, `daemon`, `operator`, `tmux`, `riff`, `settings`, `selfpath`, `shellq`, and `validate`.

## Requirements

### Requirement: HostLoop decision and dispatch order

On each step (when `settings.Load().CronTicker` is true), `HostLoop` executes in order and advances `nextCheckAt` past `now` on any early error return (preventing 50ms busy-spins on `ListServers`, `ListRunWindows`, `operator.Load`, or `CheckHost` failures):

1. Consume pending wakes from `$XDG_STATE_HOME/hexokit/operator/host.wake` (and drain any legacy `cron/<slug>.wake` files) into `pendingWakes`, preserving triggers while host concurrency is saturated or a workspace is busy.
2. Transcribe finished non-queued runs across all run directories via `TranscribeAllAt` into `operator/loop.log` and mark each `logged: true`.
3. Enumerate live tmux servers (`ListServers`, excluding `rk-daemon`). If enumeration fails, skip stale-workspace GC and workspace passes (fail-closed); otherwise run `operator.GCStaleWorkspaces` with `DefaultStaleWorkspaceGrace`.
4. On deterministic ticks or wakes, when `HostLoopDeps.PlanBatchProbe` is wired (production `batchProbeBoundPlans`), probe all due bound Linear project refs once in a single batched aliased GraphQL request via `HostCache.ProbeBatch` (passing `forcedRefs` for workspaces carrying a local wake) and gate periodic `PlanTick` passes so unchanged `HITLQuiescent` and `Completed` plans skip background ticks while `Active` plans, changed plans, and woken plans proceed. Run eligible `PlanTick` (bound workspaces) and `autopilot.Step` (unbound active/PR-pending workspaces) passes concurrently up to `DefaultMaxDeterministicWorkers` (4), serialized per workspace, merging returned `PassRecord`s into `pendingPasses`.
5. List live run windows on `rk-daemon` once (`ListOperatorRunWindows`). Drain any durable `Queued: true` records oldest-first up to `operator.max_concurrent_runs` (clamped `1..16`, default `3`) for scopes with no live run window. If `activeCount >= maxConcurrent`, skip `CheckHost` so edges stay unconsumed.
6. Collect window/pane snapshots on eligible non-busy workspaces (excluding only local `RoleOperatorRun` panes on `ws` itself — never `rk-daemon` pane IDs, preventing cross-server `%N` collisions) and evaluate check readiness: `pendingWakes`, `EvaluateAgentWakeEdges` via `operator/host-cursor.yaml`, `HostLoopLadder` (`3m→24m`), earliest `operator.PendingIdleRecheck`, or `hasPendingEscalations`.
7. When due, run `operator.CheckHost` once with `SkipHostWide` (when `_rk-host` is active or queued) and `IgnoreIdleFloorServers` (for workspaces carrying a `manual` wake). On `CheckHost` error, append `check-failed: <err>` to `loop.log` and back off.
8. Reload `state.yaml` and evaluate `judgmentSet(changes, wsPass, postState, scope)` for every swept scope (not skipping `!checkRes.Changed`, so deterministic escalations and unanswered instructions still reach triage). When `len(judgment) == 0`, persist `<fire-id>.check.json` (plus a minimal `logged: true` `Record` when `len(suppressed) > 0`) and append `no change` or `ran · mechanical · <n> actions · 0s` to `loop.log` with zero tmux window spawn.
9. Sort scopes needing triage (woken scopes first, then sorted scope name) and dispatch up to remaining host slots: persist `Record` + `<fire-id>.check.json` atomically (`0600`) and open `run-<ws>-<short-id>` (or `run-host-<short-id>`) on `rk-daemon/_rk-operator` with `--triage-only`; persist remaining overflow scopes with `Queued: true`. Pre-record launch failures (`DirForStatePath`/`EnsureDir`/`WriteRecord`) append `run-lost: launch: <err>` to `loop.log` alongside `NoteFailure`; post-record launch failures mark the record `lost: launch: <err>` and call `NoteFailure`.

#### Scenario: Deterministic passes proceed while an LLM run is active
- **GIVEN** bound workspace `work` has an active triage window on `rk-daemon/_rk-operator` and unbound workspace `play` has a pending attempt
- **WHEN** a deterministic host tick runs
- **THEN** `PlanTick` runs for `work` and `autopilot.Step` runs for `play` without being blocked or skipped by the active LLM run

#### Scenario: Quiet check costs nothing and saturated cap preserves edges
- **GIVEN** `operator.max_concurrent_runs` is 3 and 3 triage windows are live on `rk-daemon/_rk-operator`
- **WHEN** a host step runs
- **THEN** `CheckHost` is skipped so edges remain unconsumed until a slot opens

#### Scenario: Overflow queues durably across restarts
- **GIVEN** `operator.max_concurrent_runs` is 3 and 5 workspaces emit judgment deltas in one `CheckHost` sweep
- **WHEN** `HostLoop` dispatches runs
- **THEN** 3 windows open on `rk-daemon/_rk-operator` and 2 workspaces persist `Queued: true` run records on disk
- **AND** after 1 run finishes and is transcribed (including across a daemon restart), the oldest queued workspace launches in the freed slot

### Requirement: Run window

A triage run SHALL execute in a detached window of the `_rk-operator` session on `daemon.ServerSocket` (`"rk-daemon"`), named `run-<ws>-<short-id>` (or `run-host-<short-id>` for `operator.HostScope = "_rk-host"`). Working directory (`cwd`) resolves to `@rk_srv_operator_root` on target workspace `ws` when valid, else `$HOME` (always `$HOME` for `_rk-host`). Agent preset (`riff.ResolveAgentPreset`) resolves against target workspace `ws` (or default for `_rk-host`). The window runs `xk operator run-exec --server <scope> --run <id> --triage-only --stream --role fast [--preset <preset>]` directly — no `; exec $SHELL` tail — so the window dies when the wrapper exits. All tmux interaction goes through `internal/tmux` argv-slice helpers under `TmuxTimeout` (`LaunchHostOperatorRunWindow`); `internal/operatorloop` and `cmd/xk` build no tmux commands inline.

- **One-invocation create + stamp.** The `new-window -d -P` that creates the window is chained with the `set-option -w` calls stamping `@rk_win_role=operator-run`, `@rk_win_operator_run=<run-id>`, `@rk_win_operator_workspace=<scope>`, and `remain-on-exit off`, each targeting the new window by its unique name. A failed invocation kills any window of that name on a fresh context bound.
- **Detached & placeholder handling.** Detached creation never switches an attached `_rk-operator` client; creating `_rk-operator` kills tmux's placeholder window via `ensureSessionCapturingPlaceholder`, leaving only run windows so the session stays hidden.

#### Scenario: First run on rk-daemon
- **GIVEN** `rk-daemon` has no `_rk-operator` session
- **WHEN** a triage run launches for workspace `work`
- **THEN** `_rk-operator` exists on `rk-daemon` with one window `run-work-<short-id>` carrying `@rk_win_role=operator-run`, `@rk_win_operator_run=<id>`, `@rk_win_operator_workspace=work`, and `remain-on-exit off`

### Requirement: In-flight definition

A run counts as in flight only when a window on `rk-daemon/_rk-operator` carries `@rk_win_role=operator-run`, a valid `@rk_win_operator_run` (`validate.ValidRunID`), and at least one live pane (`#{pane_dead}` = 0). `tmux.ListOperatorRunWindows` parses all 8 fields (`runWindowsFormat`) including `RunWindow.Workspace` from `#{@rk_win_operator_workspace}` (tolerating 7-field lines with empty workspace). Workspace wake-cursor exclusion (`collectWorkspaceSnapshots`) excludes only panes on `ws` itself carrying `RoleOperatorRun`, never `rk-daemon`'s pane IDs.

#### Scenario: Role without a run id or dead pane
- **GIVEN** a window carrying `@rk_win_role=operator-run` with no valid `@rk_win_operator_run` or all panes dead
- **WHEN** `ListOperatorRunWindows` parses it
- **THEN** it is excluded from active run windows

### Requirement: Run records, brief, and log

Per run, under `<state home>/operator/runs/<scope>/` (dir 0700, files 0600; `<scope>` is the workspace name or `_rk-host`), up to three files exist: `<run-id>.json` (the record), `<run-id>.brief.md` (the rendered brief, present only for a run that reached a model), and `<run-id>.log` (the wrapper's header line and tee'd launcher output, plus self-log records). The record schema adds `queued` (`bool`, `omitempty`) alongside `{id, server, entry, fired_at, reason, changed, changes, pass, judgment, suppressed, window, started_at, ended_at, exit_code, outcome, lost, transcript, stream, logged}`. Durable host loop outcomes append as JSON lines (`{ts, server, reason, outcome, fire?, run?}`, mode `0600`, single writer under `host-loop.lock`, capped at `MaxHostLogLines = 500`) to `$XDG_STATE_HOME/hexokit/operator/loop.log`.

A `changes[]` entry with a `changed` delta carries its optional `fields` map of `{from, to}` pairs and an explicit `first` boolean copied from the delta.

- The record is written atomically (`fsatomic`) BEFORE the window is created (or persisted with `queued: true` when host slots are full).
- `Dir` and `DirForStatePath` validate the server/scope via `validate.ValidateServerName` (`_rk-host` is valid) and check the `state.yaml` stem before building paths.
- **Retention.** Transcription prunes each scope to the newest 50 run records (`RunRetention`, never deleting unlogged or `queued: true` records) and newest 200 check records (`CheckRetention`).

### Requirement: Check records

Every fire on which `operator.Check` returned a result SHALL persist `<fire-id>.check.json` in the run directory beside the run records (dir 0700, file 0600, written atomically) — a `no change` fire and a changed fire alike, whether or not the launch then succeeds. The record is `{fired_at, reason, checked_at, changed, changes, open, notices}` plus `run`, present only when the fire persisted a run record; `changes`, `open` and `notices` are `operator.CheckResult`'s slices marshalled as-is (the pinned `CheckDelta` JSON) and always arrays. The fire id is generated per fire in the run-id format (`NewRunID`), and a fire that launches a run uses it as the run id, so `<id>.check.json` sits beside `<id>.json`, `<id>.brief.md` and `<id>.log`. A `skipped-busy` fire (no check ran) and a `check-failed` fire (the check errored; its log line carries the error) write none. A write failure is a warning and never changes the fire's outcome. Retention is the newest `CheckRetention` (200) per server, pruned by the same `Prune` pass `Transcribe` calls and independent of the run retention of 50; a check record never counts toward, nor is deleted with, a run record. The two kinds list through one suffix-parameterized lister over run-id-shaped stems; a run listing ignores `<id>.check.json` because its stem `<id>.check` is not a run id.

#### Scenario: A quiet fire leaves its record
- **GIVEN** a fire whose check reports no change
- **WHEN** `Run` returns `no change`
- **THEN** one `<id>.check.json` exists with `changed: false`, the fire's reason, and no `run` key
- **AND** a changed fire's record carries `run: <id>` equal to its run record's id

#### Scenario: Retention
- **GIVEN** 205 check records in a run directory
- **WHEN** `Prune` runs
- **THEN** the 200 newest remain and run records are untouched

### Requirement: Activity — the read view over loop lines, check records and run records

The operator's work SHALL be readable as one row per fire, newest first, joined at request time from plain-file sources: `operator/loop.log` filtered by `server` (falling back to legacy `cron/<ws>.log` loop lines when `loop.log` holds no rows for `server`), the fire's check record, and its run record under `<state>/operator/runs/<server>/`. The join id is `fire`, else `run`. A run window live on `rk-daemon/_rk-operator` matching `Workspace == server` leads as `in_flight` and a synthetic `running` row; a waiting overflow record with `queued: true` leads as a synthetic `queued` row when no run is in flight. `GET /api/operator/activity` and `GET /api/operator/runs/{server}/{id}/brief|log` ([api-and-sockets](/hexokit/api-and-sockets.md)) also accept `{server} = _rk-host`. Activity holds no state of its own: it is a view, not a second log.

#### Scenario: A quiet trigger fire is explained
- **GIVEN** a `trigger:manual` fire whose check found nothing
- **WHEN** Activity reads the server
- **THEN** the row's reason is `trigger:manual`, its outcome `no change`, and its `check` carries the record's changes, open items and notices
- **AND** a transcribed `ran · …` row joins both its check record and its run record through `run`

### Requirement: The `xk operator run-exec` wrapper

`xk operator run-exec --server S --run <run-id> [--triage-only] (--stream [--role <role>] [--preset <preset>] [--cli <cli>] [--model <model>] [--effort <effort>] [--approval <bypass|ask|plan>] | -- <launcher argv…>)` (hidden; `cmd/xk/operator_run_exec.go`, body in `operatorloop.Exec`; excluded from the MCP policy table) runs inside the run window, so the wrapper — not the daemon — is the run's parent and the only writer of the run's end state. `--server _rk-host` is valid for host-wide watch triage runs (skipping `tmux.ListPaneWindows`). `--stream` and `-- <launcher argv…>` are mutually exclusive (exit 2 when both or neither are given, or when `--role`/`--preset`/`--cli`/`--model`/`--effort`/`--approval` fails validation). It SHALL:

1. Record `started_at`, before anything that can fail.
2. When `ExecOptions.TriageOnly` (`--triage-only`, the `HostLoop` launch mode) is set, skip `opts.Pass` (`autopilot.Step`) because `HostLoop` already ran the deterministic step and precomputed `rec.Judgment`; load `state.yaml` fresh, render the brief from `rec.Judgment` (falling back to `rec.Changes`), and proceed to launch when non-empty. Otherwise, run the **mechanical phase** through `ExecOptions.Pass`, compute `judgmentSet`, and exit `mechanical · <n> actions` when empty.
3. Write one header line (`formatExecHeader`) to the run log and the window, then execute either `--stream` mode (`riff.RunStream`) or legacy raw-argv mode (`ExecOptions.Argv`), capturing the last valid `outcome:` line from assistant stdout.
4. On non-zero exit or missing outcome: append `run failed:` note on each changed item still in `state.yaml` and send a once-per-streak push (`lastLoopOutcome` reads `operator/loop.log` filtered to `opts.Server`, falling back to legacy `cron/<ws>.log`).
5. On a clean run, call `operator.RecordRunEnd` to advance `answered_note_at` and update quiet streaks, then record `ended_at`, `exit_code`, `outcome`, and `stream`/`transcript`.

**Launcher environment and `rk-daemon` `$TMUX` safety.** When `originalTMUXFn()` points to `daemon.ServerSocket` (`rk-daemon`) while `opts.Server != daemon.ServerSocket`, `launcherEnv` strips `TMUX` and `TMUX_PANE` instead of restoring `rk-daemon`'s `$TMUX` (preventing a headless agent from accidentally addressing `rk-daemon`), and `formatExecHeader` records `host=rk-daemon` without emitting `WARNING: TMUX socket does not match --server`. For non-daemon runs, `launcherEnv` restores `$TMUX` via `tmux.ChildEnv`, and every run sets `RK_OPERATOR_RUN_LOG`, `RK_OPERATOR_RUN`, and `RK_OPERATOR_SERVER` for self-logging and `xk notify` dedupe.

### Requirement: Exactly-once transcription

`TranscribeAllAt` inspects all scopes under `<state>/operator/runs/`, queries `tmux.ListOperatorRunWindows(ctx, daemon.ServerSocket)` once per tick, skips `logged: true` and `queued: true` records, marks vanished non-queued unended runs as `lost: window gone` (only while re-read shows no `ended_at` and when window listing succeeded), appends one line to `$XDG_STATE_HOME/hexokit/operator/loop.log` (deduped by `run` ID under `host-loop.lock`), marks `logged: true`, and prunes per scope (`RunRetention = 50`, `CheckRetention = 200`).

| Record | Line |
|---|---|
| `lost` set | `run-lost: <reason>` |
| `exit_code == 0` and an outcome | `ran · <outcome> · <duration>` |
| `exit_code != 0` | `run-failed: exit <n> · <duration>` |
| ended, no outcome line | `run-failed: no outcome line · <duration>` |

#### Scenario: A trigger-launched run keeps its reason
- **GIVEN** a run launched by a `trigger:note` fire
- **WHEN** its record is transcribed
- **THEN** the `loop.log` line carries `reason: "trigger:note"` and `run: <id>`

#### Scenario: Restart mid-run
- **GIVEN** the daemon stops mid-run and the wrapper records `ended_at` while it is down
- **WHEN** a fresh daemon's first `HostLoop` step runs
- **THEN** one `ran · … · …` line is appended to `operator/loop.log` and the record reads `logged: true`

### Requirement: Launcher resolution

The daemon SHALL resolve headless launch eligibility with `riff.ResolveHeadlessPreset(ctx, <run window cwd>, "fast", <preset>)` — `gig who fast [--preset <name>] --json` as the pre-launch check, verifying `can.run && len(command.run) > 0` and returning the accepted preset name ([rk-riff](/hexokit/xk-riff.md) § Launcher Resolution). The resolver is error-bearing and there is no fallback launcher: a failure (gig absent — the install hint, a non-zero exit after the stale-preset retry, timeout, malformed envelope, a role that cannot run headless) fails that loop run, recorded with the resolver's message — no `claude -p` floor runs. `<preset>` is the agent preset the engine ladder picks for the run (`riff.ResolveAgentPreset` with session `_rk-operator` on S): the hidden operator session never carries its own `@rk_ses_agent_preset`, so in practice the workspace's `@rk_srv_agent_preset` applies, else none. `openRunWindow` invokes `<self> operator run-exec --server S --run <id> --stream --role fast [--preset <usedPreset>]` directly with no `sh -c` shell hop (using `selfpath.Stable`, the running executable's stable path, never the launcher-or-stable variant), and the run window carries **no environment** (its `new-window` has no `-e`), because gig's context hook answers from the workspace option for any `gig` lookup inside the window. The `xk operator` chat window resolves the same ladder under role `session`, launches `gig start session [--preset <name>] --`, and has no operator-specific preset; its provider comes from the same `gig who` metadata answer. The brief's allowed-tool list stays declarative. (261221-ca7r-gig-run-stream-headless)

#### Scenario: gig absent
- **GIVEN** gig is not on PATH
- **WHEN** a run launches
- **THEN** that run is recorded failed with the install hint and no window is created

### Requirement: Restart-survival invariants

Every daemon-originated write is durable before a run launches, and the daemon holds no run state in memory. A fresh daemon rebuilds run state from the run records (outcome, exit, `logged`), the cron delivery log (ladder position and dedupe by run id), and tmux (the stamped run windows supply the in-flight signal). The operator ledger and tmux pane epochs supply any pending idle-floor crossing. A run survives its daemon because the wrapper lives in a tmux window; a run whose window vanished is reported once as `run-lost: window gone`. Run windows are never captured by layout snapshots and a restore never re-stamps the role ([layout-snapshots](/hexokit/layout-snapshots.md) § Capture set), so a restored shell window cannot read as a run in flight forever. A Go integration test on an isolated tmux socket directory (the test binary re-exec'd as the window's wrapper) launches a stub run through the runner and wrapper, drops all in-memory daemon state, and asserts one `ran · stub acted · …` line plus the item note after a fresh tick, and a mechanical-only run (a changed set the engine fully handles) that exits without invoking the stub launcher and leaves one `ran · mechanical · … actions · …` line; it never touches the live daemon or a user's tmux server.

## Design Decisions

### Probe before spend
**Decision**: The loop runs `operator.Check` on every fire and launches a model run only when it reports a change; a busy fire skips the check entirely.
**Why**: Checks are deterministic and free, a run is a paid model call, and a check consumes the edges it reports — so a check performed while a run is in flight would swallow changes that run is already handling or about to be told about.
**Rejected**: Launching a run per fire; checking while busy and queueing the result (edges consumed with no run to act on them).
*Introduced by*: 261112-xxvq-operator-loop-check-run-note

### Mechanical pass in the wrapper, model only for judgment
**Decision**: The `xk operator run-exec` wrapper runs `autopilot.Step` before any launcher and launches a model only when the judgment set is non-empty.
**Why**: A tick costs a model call only when judgment is needed; the wrapper already lives in a restart-surviving tmux window, owns the run's end state and can take minutes without blocking the daemon tick.
**Rejected**: Running the pass in the daemon tick (blocks the tick under tmux's timeout budget); prose-driven model runs for mechanical work.
*Introduced by*: 261116-rxic-autopilot-own-state-mechanical-runs

### The brief is rendered after the pass
**Decision**: The daemon persists the record with structured changes and reasons; the wrapper renders the brief from a fresh ledger load and the judgment set.
**Why**: A brief rendered before the pass would describe items the pass is about to change and list items needing no judgment; rendering afterwards shows the notes and inline PR state the pass just wrote and only the items that need a model.
**Rejected**: Rendering in the daemon and re-rendering after the pass (two renders, one stale); passing the pass result to a launcher-side renderer.
*Introduced by*: 261116-rxic-autopilot-own-state-mechanical-runs

### PR field changes travel in the run record
**Decision**: The wrapper gets a changed delta’s `fields` and `first` from the run record. The check’s rendered reasons keep their string format.
**Why**: The daemon persists the run record before creating the window, so the wrapper can read the field transitions as soon as it starts.
**Rejected**: Reading the separate check record races with launch because the daemon can write it after creating the window. Encoding values in the reason strings would couple rendering and parsing.
*Introduced by*: 261202-dt2l-operator-conflict-sweep

### A run record without a first mark uses the legacy inference
**Decision**: Each changed entry writes `first` as `true` or `false`. For records with field data and no `first`, the wrapper checks whether every `from` is null.
**Why**: During rollout a daemon can write an older record and a newer wrapper can read it. The check has already stored the observation, so losing the first-probe reason can leave it unseen until another change.
**Rejected**: A boolean with `omitempty` conflates an explicit `false` with an absent mark.
*Introduced by*: 261202-4lv2-conflict-sweep-review-followups

### Wrapper in the window, not a daemon child
**Decision**: The run is the hidden `xk operator run-exec` wrapper executing inside its own tmux window, which writes the run's start and end into the record.
**Why**: tmux holds the process across a daemon restart (Constitution VI), the wrapper is the only party that knows when the child exits, and the record it leaves is all a fresh daemon needs.
**Rejected**: The daemon spawning and awaiting the launcher (the run dies or is orphaned with the daemon); the wrapper writing the cron log directly (see the single-writer decision in [cron](/hexokit/cron.md)).
*Introduced by*: 261112-xxvq-operator-loop-check-run-note

### Busy is defined by live, stamped, valid run windows
**Decision**: In flight means role `operator-run` plus a valid run id plus a live pane, created with `remain-on-exit off`, with create-and-stamp in one tmux invocation, and never captured or re-stamped by snapshots.
**Why**: A busy signal that outlives its run silently disables the loop forever: a user's `remain-on-exit on` leaves a dead husk, a restore re-stamps the role onto a fresh shell, and a crash between create and stamp strands an unstamped wrapper.
**Rejected**: Treating any `operator-run`-role window as busy; stamping after creation; capturing run windows as inert history.
*Introduced by*: 261112-xxvq-operator-loop-check-run-note

### The run launcher keeps its tmux server
**Decision**: The wrapper hands the launcher its own captured `$TMUX` (via `tmux.ChildEnv`) and exports `RK_OPERATOR_RUN_LOG`; the brief also renders `-L <server>` on every server-addressed command.
**Why**: `internal/tmux`'s `init()` strips `$TMUX` process-wide, so a child of any rk binary loses its server unless it is restored, and every bare tmux/rk/fab call in the run then targets `default` — it cannot capture panes and reads another server's ledger while still exiting 0. The restore fixes bare commands, including tools rk does not own; the explicit `-L` keeps a later environment regression from silently retargeting a run.
**Rejected**: Brief `-L` alone (bare `fab` and `tmux` calls still need `$TMUX`); env restore alone (one regression from the same silent failure).
*Introduced by*: 261114-qxos-operator-run-explicit-server

### Direct `--stream` mode on `xk operator run-exec`
**Decision**: `openRunWindow` launches `xk operator run-exec --stream --role fast [--preset P]` directly via `riff.RunStream` (`gig run --stream` NDJSON) while keeping legacy `-- <launcher argv…>` mode functional.
**Why**: Eliminates the `sh -c` shell hop on production operator runs, captures structured CLI/model/transport/tool/usage/error telemetry on `Record.Stream` and `Record.Transcript`, keeps reasoning traces out of `outcome:` matching, and preserves upgrade compatibility for in-flight windows and shell-stub integration tests.
**Rejected**: Wrapping `gig run --stream` inside `sh -c` and parsing raw NDJSON out of a generic child stdout pipe — retains an unnecessary shell hop and couples generic argv execution to gig's wire schema.
*Introduced by*: 261221-ca7r-gig-run-stream-headless

### rk self-logs into the run log
**Decision**: Diagnostics come from rk itself — each rk tool invocation inside a run appends its argv, exit code, error, and capped streams to the run log, while ambient harness and gig hooks (`xk agent hook`, `xk agent-hook`, `rk gig-context`) skip self-logging — not from rendering the launcher's output.
**Why**: Provider-neutral and deterministic: the run's tools are mostly rk verbs, a plain headless launcher's log holds only its final prose, and skipping ambient hooks keeps `session_end` / `idle` hook telemetry from burying launcher startup errors in the failure tail.
**Rejected**: Stream-json rendering for Claude launchers (Claude-only, breaks the provider-opaque launcher rule); a brief rule to quote errors (depends on model compliance); logging ambient hooks (overwrites the failure tail on exit).
*Introduced by*: 261114-qxos-operator-run-explicit-server; 261212-epi2-operator-runlog-skip-hooks

### Failure notes at the wrapper and launch, because the check consumed the edges
**Decision**: A failed launch, a failed mechanical phase and a failed run (non-zero exit or no outcome line) each append a `--by run` failure note (`operator.FailureNotePrefix` + detail) to each changed item, and `PendingInstruction` skips those notes, so a failure never answers an instruction. The note is also the `failed@<at>` condition: the next fire re-offers each noted item as a `failed` judgment reason ([operator-state](/hexokit/operator-state.md) § Conditions).
**Why**: `Check` is edge-triggered and has already recorded the changes as reported, so without a note a failed run would be invisible until the condition changed again. A run that failed before acting has not read the user's note, so the instruction must stay pending for the next run that actually starts.
**Rejected**: Relying on the log line and the push alone (the item's own notes are what the next run and the drawer read); a forced re-run in place of the re-offered condition; letting a failure note clear a pending instruction (the instruction would be silently dropped).
*Introduced by*: 261112-xxvq-operator-loop-check-run-note

### Quiet streak suppresses repeats by kind
**Decision**: After three consecutive clean runs with no run note, notification or autopilot action for an item, its reason kind drops from judgment until it gets a new condition key or a newer user or chat note. The run record and Activity show the suppression. Quiet-streak suppression lists the exempt reasons.
**Why**: "No note, no action, no notify" is a mechanical definition of a no-op given the exit contract; a condition then reaches a model run once per new fact, and the check itself is untouched so the suppression stays visible per fire.
**Rejected**: Suppressing in `operator.Check` (the check would need run outcomes, and the dropped reason would vanish from the check record); suppressing every kind (a user must still hear of a failure, a prompt, a merged PR or a dead pane).
*Introduced by*: 261202-wkzm-operator-condition-lifecycle

### Direct `Attempt` reads in `judgmentSet`
**Decision**: `judgmentSet` reads `Attempt` records (inline `PR`, `MergeMode`, `Notes`, `Reported`, `Quiet`) and `Watch` records directly from `*operator.State`, and `StateFileExists` checks workspace presence inside `state.yaml` rather than file existence alone.
**Why**: Eliminates secondary `.autopilot.yaml` side-reads, evaluates inline-PR transitions (`BEHIND` under `merge-auto`, terminal `PR` `done` edges) with zero cross-file lookups, and prevents a single host `state.yaml` from spuriously seeding `operator-loop` entries on unrelated workspaces.
**Rejected**: Keeping `OwnedIDs` / `QueueEntries` `.autopilot.yaml` parameters on `ExecOptions` or gating `StateFileExists` on `os.Stat(state.yaml)` alone.
*Introduced by*: 261226-ki7c-unified-host-operator-state

### Actionable PR changes bypass the quiet streak
**Decision**: Every `changed` reason that reaches judgment on a `github-pr` watch or an `Attempt` with inline `PR` is exempt from quiet-streak suppression.
**Why**: A `changed` event adds no condition key to `reported`, so the event itself cannot reset the quiet streak. The transition table filters routine moves while the exemption lets a later conflict or merge point reach the run.
**Rejected**: Exempting conflict rows alone can suppress a real merge opportunity and stall the queue.
*Introduced by*: 261202-dt2l-operator-conflict-sweep; 261226-ki7c-unified-host-operator-state

### Notify dedupe is env-gated inside `xk notify`
**Decision**: `xk notify` dedupes only inside an operator run (both run env vars and `--title`), on a 30m · 1h · 2h · 4h ladder per server, title and normalised message.
**Why**: The brief and the chat skill keep their one `xk notify` command, and outside a run nothing changes; a model that re-notifies on every reminder cannot spam the user's phone.
**Rejected**: A separate `xk operator notify` command (changes the brief's and the chat skill's command surface); deduping in the push server (it cannot tell a run's repeat from a distinct caller).
*Introduced by*: 261202-wkzm-operator-condition-lifecycle

### Bounded capture of the launcher outcome
**Decision**: Keep the last parseable stdout outcome in the wrapper. Accept harness decoration and splits in the label with a bounded physical-line buffer. The brief asks the launcher for one plain outcome line.
**Why**: Provider harnesses can decorate or fragment output even when the launcher completes its work. The wrapper already reads the launcher stream, and a bounded buffer limits memory for long physical lines.
**Rejected**: An outcome-reporting command would require the launcher to make an additional tool call to complete its exit contract.
*Introduced by*: 261206-g5vb-operator-loop-outcome-idle-recheck

### Push once per failure streak by reading the cron log
**Decision**: The wrapper skips the failed-run push when the loop entry's newest own cron log line is already a failure; the failure note is written regardless.
**Why**: The log already holds the streak, so there is no second file to keep in sync, and a dead launcher backs off on the ladder instead of notifying every fire. An unreadable log pushes: a missed alert costs more than a repeated one.
**Rejected**: A streak marker beside the run records (a second source of truth).
*Introduced by*: 261120-pgns-operator-trigger-door-failure-streaks

### Activity is a view over existing files, not a second log
**Decision**: Activity joins the cron log's loop lines with check records and run records at request time; the cron log stays the single delivery log and the loop's `no change` outcome gains a fire id so its check record can be named.
**Why**: The cron log is the one delivery log (Constitution II — durable files, the daemon derives); a separate operator log would duplicate lines and drift. The loop's rows are drowned in the Cron segment's deliveries by heartbeats, so the loop gets its own view of the same file rather than its own file.
**Rejected**: A dedicated operator activity log written beside the cron log (two writers of one fact); guessing a `no change` line's check record by timestamp.
*Introduced by*: 261120-ny0u-operator-activity-tab-check-now

### A check record per fire, shared id with the run
**Decision**: Every fire whose check ran persists `<fire-id>.check.json`, and a launched run reuses the fire id as its run id.
**Why**: The check's changes, open conditions and notices otherwise exist only in memory for a `no change` fire; persisting them lets a reader explain why a fire did nothing, and the shared id makes joining a check to its run trivial. A separate suffix and retention keep run-record listing, pruning and transcription unchanged.
**Rejected**: Recording only changed fires (a `no change` row would be unexplainable); a check section inside the run record (a quiet fire has no run record).
*Introduced by*: 261120-pgns-operator-trigger-door-failure-streaks

### Decoupled HostLoop with independent deterministic and check/triage phases
**Decision**: Run a single host-level `operatorloop.HostLoop` goroutine in `xk serve` with an independent deterministic phase (`PlanTick` + `autopilot.Step` every 30s and on wake, never blocked by LLM runs) and a free Go `CheckHost` + bounded-parallel LLM triage phase (backed by host backoff ladder, idle rechecks, agent-state wake edges, and `operator/host.wake`).
**Why**: Eliminates LLM-blocked plan/execution progression, collapses N per-workspace cron entries and N `state.yaml` checks into one host sweep, and gives host-wide watches (`workspace: ""`) a first-class owner.
**Rejected**: Keeping N per-workspace `run: operator-loop` cron entries or piggybacking `PlanTick` inside `operatorloop.Run` via `PlanTickHook`.
*Introduced by*: 261226-curb-host-daemon-loop-parallel-triage

### Durable `Queued: true` run records for concurrency overflow
**Decision**: When `CheckHost` emits judgment deltas for more workspaces than remaining host concurrency slots (`operator.max_concurrent_runs`, default 3), persist overflow workspaces' `Record`s atomically with `Queued: true` and drain them oldest-first on subsequent ticks as slots free up; `Transcribe`/`TranscribeAllAt` skip `Queued: true` records.
**Why**: `CheckHost` is edge-triggered and consumes reported edges in Phase 2; durable `Queued: true` records guarantee zero lost edges across ticks and daemon restarts (Constitution II) with no separate queue file.
**Rejected**: Dropping overflow workspaces (swallows edges permanently), holding an in-memory queue (violates Constitution II on restart), or running N separate per-workspace `Check` calls.
*Introduced by*: 261226-curb-host-daemon-loop-parallel-triage

### Host-hosted triage windows on `rk-daemon/_rk-operator` with `$TMUX` strip
**Decision**: Launch all triage run windows in `rk-daemon/_rk-operator` stamped with `@rk_win_operator_workspace=<ws>` in one chained tmux invocation, and strip `TMUX`/`TMUX_PANE` in `launcherEnv` when `run-exec` executes on `rk-daemon` targeting a workspace.
**Why**: Centralizes bounded-parallel run accounting on one tmux server, avoids cluttering user workspaces with ephemeral run sessions, and prevents a headless LLM from accidentally addressing `rk-daemon` via bare `tmux`/`xk` calls.
**Rejected**: Restoring `rk-daemon`'s `$TMUX` into the headless launcher (security/safety hazard) or keeping ephemeral `_rk-operator` run sessions scattered across every workspace server.
*Introduced by*: 261226-curb-host-daemon-loop-parallel-triage
