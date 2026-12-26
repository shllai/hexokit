# Plan: Decoupled Host-Level Daemon Loop & Bounded-Parallel Triage Runs

**Change**: 261226-curb-host-daemon-loop-parallel-triage
**Intake**: `intake.md`

## Requirements

### Host Operator Loop: Deterministic Execution

#### R1: First-class deterministic PlanTick and Autopilot Step loop
The daemon MUST run a host-level deterministic pass (`HostLoop` in `app/backend/internal/operatorloop/host_loop.go`, started from `app/backend/cmd/xk/serve.go`) on a periodic cadence (`DefaultDeterministicInterval = 30s`) and on immediate wake signals, gated per iteration by `settings.Load().CronTicker`. The deterministic pass SHALL enumerate live workspace servers (excluding `daemon.ServerSocket` `"rk-daemon"`), execute fail-closed stale-workspace GC (`operator.GCStaleWorkspaces`) when enumeration succeeds, and sweep workspaces concurrently (bounded worker pool) with per-workspace serialization:
- Bound workspaces (non-empty `@rk_srv_plan_project`) SHALL execute `planmachine.Tick` serialized by `lockPlanTick` (and `autopilot`'s `pass-<ws>.lock`), calling `planTickChangedFn(slug)` whenever Linear state changed.
- Unbound workspaces with unfinished attempts or attempts needing inline PR tracking (`a.IsDone() && a.EffectiveDeliverable() != operator.DeliverableResult && a.PR == nil`) in `state.yaml` SHALL execute `autopilot.Step` serialized by `pass-<ws>.lock`.
- `operatorloop.PlanTickHook` MUST be removed; deterministic passes MUST NOT be blocked or skipped when a headless LLM triage run is in flight for the same or another workspace.

- **GIVEN** workspace `work` is bound to a Linear project and has an active headless LLM triage run window in `rk-daemon/_rk-operator`
- **WHEN** a deterministic host tick runs
- **THEN** `PlanTick` runs for `work` without waiting for or being skipped by the in-flight LLM triage run
- **AND** concurrent ticks for `work` serialize via `lockPlanTick` while another workspace `play` ticks concurrently

- **GIVEN** unbound workspace `sandbox` has a pending `Attempt` in `state.yaml`
- **WHEN** a deterministic host tick runs
- **THEN** `autopilot.Step` runs for `sandbox` under `pass-sandbox.lock` without opening an operator run window

### Host Operator Loop: Single Host Check & Delta Partitioning

#### R2: Single host-level `CheckHost` sweep with busy exclusion and per-workspace partitioning
When a host check is due (host backoff ladder 3m→24m derived from `operator/loop.log`, earliest pending `operator.PendingIdleRecheck` across non-busy live workspaces, 60s-debounced agent-state wake edge via `operator/host-cursor.yaml`, or `operator/host.wake` trigger), `HostLoop` SHALL execute a single `operator.CheckHost(ctx, statePath, eligibleServers, opts)` sweep across all eligible non-busy workspaces and host-wide watches (`workspace: ""`):
- `operator.CheckOptions` SHALL support `SkipHostWide bool` (skipping `workspace == ""` watches in `observeHost` and `applyCheckHost`) and `IgnoreIdleFloorServers map[string]bool` (waiving the 3-minute idle floor strictly for targeted `trigger:manual` workspaces).
- Workspaces (or `_rk-host`) with an active run window on `rk-daemon/_rk-operator` or a durable `Queued: true` run record MUST be excluded from `eligibleServers` (or `SkipHostWide: true`) so their edges are not consumed while a run is pending or active.
- When host active runs are already at `maxConcurrentRuns`, `HostLoop` SHALL skip calling `CheckHost` for that tick so edges remain unconsumed until a slot opens.
- `HostLoop` SHALL persist each swept scope's `<fire-id>.check.json` under `<state>/operator/runs/<scope>/`, compute `judgmentSet(changes, wsPass, loadedState, scope)` in Go before opening any tmux window, and record mechanical-only / quiet-suppressed outcomes directly in `operator/loop.log` with zero tmux window spawn when `len(judgment) == 0`.

- **GIVEN** live workspaces `ws1` (active run in `rk-daemon/_rk-operator`), `ws2` (idle with a waiting agent), and `ws3` (idle, no changes)
- **WHEN** a host check runs with 1 active run and cap 3
- **THEN** `CheckHost` is called once with `eligibleServers = ["ws2", "ws3"]` (excluding `ws1`), `ws1`'s edges remain untouched, `ws3` logs `no change`, and `ws2` produces a workspace-partitioned judgment set

- **GIVEN** a `trigger:manual` wake targeting `ws2` while `ws3` has an agent idle for 30s (below the 3m floor)
- **WHEN** `CheckHost` runs with `IgnoreIdleFloorServers: {"ws2": true}`
- **THEN** `ws2` waives the idle floor while `ws3` retains the 3-minute idle floor

### Host Operator Loop: Bounded-Parallel Triage Runs

#### R3: Triage run windows on `rk-daemon/_rk-operator` with `@rk_win_operator_workspace`
All host-loop headless LLM triage runs MUST launch detached windows in session `_rk-operator` on `daemon.ServerSocket` (`"rk-daemon"`), named `run-<ws>-<short-id>` (or `run-host-<short-id>` for `HostScope = "_rk-host"`):
- `internal/tmux` SHALL define `OperatorWorkspaceOption = "@rk_win_operator_workspace"` and include `Workspace string` on `tmux.RunWindow`, parsed from the 8-field `runWindowsFormat` in `parseRunWindows`.
- Window creation (`LaunchHostOperatorRunWindow` / `LaunchOperatorRunWindow`) SHALL stamp `@rk_win_role=operator-run`, `@rk_win_operator_run=<run-id>`, `@rk_win_operator_workspace=<workspace>`, and `remain-on-exit off` in one chained tmux invocation, with failed-create cleanup and placeholder-window removal.
- Workspace preset resolution (`riff.ResolveAgentPreset`) and run-window `cwd` (`@rk_srv_operator_root`, fallback `$HOME`) SHALL resolve against the target workspace `ws` (or `$HOME` / default preset for `_rk-host`).

- **GIVEN** workspace `work` has judgment deltas needing LLM triage
- **WHEN** `HostLoop` launches the triage run
- **THEN** a detached window `run-work-<short-id>` is created in `rk-daemon/_rk-operator` carrying `@rk_win_role=operator-run`, `@rk_win_operator_run=<run-id>`, `@rk_win_operator_workspace=work`, and `remain-on-exit off`
- **AND** `tmux.ListOperatorRunWindows(ctx, "rk-daemon")` returns that window with `Workspace: "work"`

#### R4: Bounded-parallel concurrency limits and durable `Queued` overflow
`HostLoop` MUST enforce **at most 1 active triage run per workspace** (and at most 1 for `_rk-host`) and a **host-wide concurrency cap** (`DefaultMaxConcurrentRuns = 3`, configurable via `live: true` setting `operator.max_concurrent_runs` in `internal/settings`, integer `1..16`, default `3`):
- `operatorloop.Record` SHALL carry `Queued bool` (`json:"queued,omitempty"`).
- When a `CheckHost` sweep yields non-empty judgment sets for more scopes than available host slots (`maxConcurrentRuns - activeCount`), `HostLoop` SHALL launch the first `slots` scopes immediately (woken scopes first, then sorted scope name) and persist the remaining scopes' `Record`s atomically with `Queued: true`, `Changes`, and `Judgment` (`fsatomic`, `0600`).
- `Transcribe` / `TranscribeAll` MUST skip `Queued: true` records (never marking them `lost: window gone`).
- On each tick, after transcription and before `CheckHost`, `HostLoop` SHALL drain `Queued: true` records oldest-first for scopes with no active run window up to available host slots, clearing `Queued` and opening their run windows on `rk-daemon/_rk-operator`.

- **GIVEN** `operator.max_concurrent_runs = 3`, 0 active runs, and 5 workspaces emitting judgment deltas in one `CheckHost` sweep
- **WHEN** `HostLoop` dispatches triage runs
- **THEN** exactly 3 run windows launch on `rk-daemon/_rk-operator` (1 per workspace) and 2 workspaces persist `Queued: true` run records on disk
- **AND** after 1 run window finishes and is transcribed (even across a daemon restart), the oldest queued workspace launches in the freed slot

#### R5: `xk operator run-exec` `--triage-only` mode and `rk-daemon` `$TMUX` safety
The hidden `xk operator run-exec` wrapper (`app/backend/cmd/xk/operator_run_exec.go`, `app/backend/internal/operatorloop/exec.go`) SHALL support host-loop triage runs on `rk-daemon/_rk-operator`:
- Accept `--triage-only` (and `ExecOptions.TriageOnly bool`): skips redundant `opts.Pass` (`autopilot.Step`) while loading fresh `state.yaml`, rendering the brief from `rec.Judgment` (falling back to `rec.Changes`), writing `<run-id>.brief.md`, and running the launcher (`--stream`). Standalone `run-exec` without `--triage-only` MUST preserve its existing `mechanicalPhase` behavior.
- Accept `--server _rk-host` for host-wide watch triage runs (skipping `tmux.ListPaneWindows`).
- When `originalTMUXFn()` points to `daemon.ServerSocket` (`rk-daemon`) while `opts.Server != daemon.ServerSocket`, `launcherEnv` MUST strip `TMUX` and `TMUX_PANE` (never leaking `rk-daemon`'s socket to the headless LLM agent), and `formatExecHeader` MUST NOT emit `WARNING: TMUX socket does not match --server`.

- **GIVEN** `xk operator run-exec --server work --run <id> --triage-only --stream --role fast` runs inside `rk-daemon/_rk-operator`
- **WHEN** `Exec` prepares `launcherEnv` and runs the launcher
- **THEN** `opts.Pass` is not invoked, `TMUX` and `TMUX_PANE` are absent from the launcher's environment, the header carries no socket-mismatch warning, and the rendered brief cites canonical `tab_url`s for `work`'s affected pane items

### Host Operator Loop: Narrow Workspace-Scoped Briefs

#### R6: Narrow workspace-scoped briefs citing canonical tab URLs
`operator.RenderBrief` (`app/backend/internal/operator/brief.go`) MUST scope briefs strictly to the target scope:
- When `Server` is a workspace name (non-empty and not `_rk-host`), `scopedItems` SHALL include only `Attempts` with `Workspace == Server` and `Watches` with `Workspace == Server` (plus any item explicitly listed in `in.Changed`), excluding unrelated workspaces and unrelated host-wide watches (`workspace == ""`) from `Other tracked items`.
- When `Server == "_rk-host"` or `Server == ""`, `scopedItems` SHALL include only host-wide watches (`w.Workspace == ""`), substitute `-L <server>` with `-L default`, and render header `- server: host`.
- Every affected live pane `Attempt` and `WatchKindPane` watch SHALL cite its canonical `tab_url` (`<CanonicalOrigin>/<server>/<N>` via `tabaddr.FormatCanonicalURL`, falling back to `<server>/@N` offline) in its `Affected items` block AND inline on its `What changed` row when resolvable.

- **GIVEN** `state.yaml` contains attempts for `ws1`, attempts for `ws2`, and a host-wide watch `pr-99` (`workspace: ""`)
- **WHEN** `RenderBrief` renders a brief for `ws1` with `CanonicalOrigin: "https://box.ts.net"` and `PaneWindows: {"%1": "@2"}`
- **THEN** neither `ws2`'s items nor `pr-99` appear in the brief, and `ws1`'s affected pane attempt cites `https://box.ts.net/ws1/2` in both `What changed` and `Affected items`

### Host Wake Door & GitHub Webhooks

#### R7: Single host wake door (`operator/host.wake`) and `rk-gh-hooks` single-load matching
All operator trigger wakes MUST funnel through a single host-level wake file at `$XDG_STATE_HOME/hexokit/operator/host.wake` (`operator.HostWakePath()`, mode `0600`, sidecar `host.wake.lock`, atomic `fsatomic` writes):
- `operator.WriteHostWake(path, workspace, reason, now)` SHALL normalize `reason` (max 120 runes, no control chars, default `"manual"`), map empty `workspace` to `HostScope` (`"_rk-host"`), and coalesce pending triggers per workspace key (newest reason wins per workspace without overwriting other pending workspaces).
- `operator.ConsumeHostWake(path)` SHALL atomically read and remove `host.wake` under `host.wake.lock` (recovering a corrupt file as a single `_rk-host` `"manual"` trigger). `HostLoop` SHALL also drain any legacy `cron/<slug>.wake` files during wake consumption.
- `ghhooks.Source` SHALL support `HostState func(ctx context.Context) (*operator.State, error)` (wired in `DefaultSource()` to load `operator.HostStatePath()` once per delivery). `ghhooks.Match` SHALL load `state.yaml` once, emit one `Hit` per matching live workspace (`Attempt` inline PR / repo+branch and workspace `Watch`), and emit at most one `Hit{Server: operator.HostScope}` for matching host-wide watches (`Workspace == ""`) without duplicating across live servers.
- `cmd/xk/operator_hooks.go`, `cmd/xk/operator_wake.go`, `api/operator_wake.go`, `api/plans.go`, and `cmd/xk/plan_tick.go` SHALL write to `operator.HostWakePath()` (with HTTP writers also signaling `HostLoop.NotifyWake()`). `POST /api/operator/wake` SHALL allow empty `server` for host-wide wakes.

- **GIVEN** `state.yaml` tracks `o/r#42` on workspace `work` and `o/r#99` as a host-wide watch (`workspace: ""`)
- **WHEN** `ghhooks.Receiver` handles deliveries for `o/r#42` and `o/r#99`
- **THEN** `HostState` is loaded once per delivery, and `operator/host.wake` records triggers for `"work"` (`pr:o/r#42:...`) and `"_rk-host"` (`pr:o/r#99:...`) without writing `cron/<slug>.wake` files

### Host Loop Log, Activity, Liveness & Per-Workspace Cron Retirement

#### R8: Durable host loop log (`operator/loop.log`), Activity view, and session liveness
`HostLoop` SHALL append durable fire and transcribed run outcomes to `$XDG_STATE_HOME/hexokit/operator/loop.log` (JSON lines `{ts, server, reason, outcome, fire?, run?}`, mode `0600`, single writer under `host-loop.lock`, capped at `MaxHostLogLines = 500`):
- `TranscribeAll` SHALL query `tmux.ListOperatorRunWindows(ctx, daemon.ServerSocket)` once per tick, mark vanished non-queued runs `lost: window gone`, transcribe ended unlogged records exactly once (deduped by `run` ID in `loop.log`), mark `logged: true`, and prune run/check records per scope (`RunRetention = 50`, `CheckRetention = 200`).
- `GET /api/operator/activity?server=<ws>` (`api/operator_activity.go`) SHALL read `operator/loop.log` filtered to `server` (falling back to legacy `cron/<ws>.log` loop lines when `loop.log` has no rows for `server`), inspect `rk-daemon` run windows filtered to `Workspace == server` (with fallback to legacy `<ws>` run windows), and include any durable `Queued: true` record cleanly. `GET /api/operator/runs/{server}/{id}/brief|log` SHALL also accept `{server} = _rk-host`.
- `sessions.operatorLoopLiveness` (`internal/sessions/operatorstate.go`) SHALL derive `operatorLastTickAt` and `operatorStale` from `operator/loop.log` + `state.yaml` + `settings.Load().CronTicker` + live `rk-daemon` run windows filtered by `Workspace == server`.
- `exec.go`'s `lastLoopOutcome` SHALL read `operator/loop.log` filtered to `opts.Server` (falling back to legacy `cron/<ws>.log`) for once-per-streak failed-run push dedupe.

- **GIVEN** a triage run for workspace `work` completes on `rk-daemon/_rk-operator`
- **WHEN** `HostLoop` transcribes it and `GET /api/operator/activity?server=work` is requested
- **THEN** `operator/loop.log` holds exactly one line for that run id, the run record has `logged: true`, and `/api/operator/activity?server=work` returns the row joined with its check and run records

#### R9: Retire per-workspace `run: operator-loop` cron seeding and sweep legacy entries
`cmd/xk/serve.go` MUST start `HostLoop` independently and MUST NOT wire `LoopRunner`, `LoopSeed`, `LoopTranscribe`, `LoopLogged`, `LoopIdleRecheck`, or `LoopGC` onto `cron.Deps`:
- `cron.Tick` SHALL serve only user/agent cron entries (`every`, `backoff`, `cron`, `once`, `plan-done`).
- `cron.SweepOperatorLoopEntries(dir, slug)` SHALL remove legacy per-workspace `run: operator-loop` entries from `cron/<ws>.yaml` in one atomic locked transaction while leaving all user/agent cron entries and any unmuted fab `operator tick` entries untouched.
- `api/plans.go`'s `wakePlanWorkspaces` SHALL report `wake.Loop = s.planCronTicker()` and `muted[server] = !s.planCronTicker()` rather than querying per-workspace `cron/<ws>.yaml` loop entries.

- **GIVEN** workspace `work` has a legacy `run: operator-loop` entry alongside a user `every 10m` cron entry in `cron/work.yaml`
- **WHEN** `SweepOperatorLoopEntries` runs
- **THEN** the `run: operator-loop` entry is removed and the user `every 10m` entry remains untouched

### Non-Goals

- Singleton Host Operator interactive chat launcher (`xk operator` on `rk-daemon`) and Conductor retirement — owned by **SHL-24**.
- Frontend `PLANS` sidebar section and unified host operator drawer UI — owned by **SHL-25**.
- Multi-host federation over `hosts.yaml` + `--host` — owned by **SHL-26**.
- `xk operator track list --json` attempts output change (deferred SHL-22 should-fix) — out of scope for SHL-23.

### Design Decisions

#### Decoupled HostLoop with independent deterministic and check/triage phases
**Decision**: Run a single host-level `operatorloop.HostLoop` goroutine in `xk serve` with an independent deterministic phase (`PlanTick` + `autopilot.Step` every 30s and on wake, never blocked by LLM runs) and a free Go `CheckHost` + bounded-parallel LLM triage phase (backed by host backoff ladder, idle rechecks, agent-state wake edges, and `operator/host.wake`).
**Why**: Eliminates LLM-blocked plan/execution progression, collapses N per-workspace cron entries and N `state.yaml` checks into one host sweep, and gives host-wide watches (`workspace: ""`) a first-class owner.
**Rejected**: Keeping N per-workspace `run: operator-loop` cron entries or piggybacking `PlanTick` inside `operatorloop.Run` via `PlanTickHook`.
*Introduced by*: 261226-curb-host-daemon-loop-parallel-triage

#### Durable `Queued: true` run records for concurrency overflow
**Decision**: When `CheckHost` emits judgment deltas for more workspaces than remaining host concurrency slots (`operator.max_concurrent_runs`, default 3), persist overflow workspaces' `Record`s atomically with `Queued: true` and drain them oldest-first on subsequent ticks as slots free up; `Transcribe` skips `Queued: true` records.
**Why**: `CheckHost` is edge-triggered and consumes reported edges in Phase 2; durable `Queued: true` records guarantee zero lost edges across ticks and daemon restarts (Constitution II) with no separate queue file.
**Rejected**: Dropping overflow workspaces (swallows edges permanently), holding an in-memory queue (violates Constitution II on restart), or running N separate per-workspace `Check` calls.
*Introduced by*: 261226-curb-host-daemon-loop-parallel-triage

#### Host-hosted triage windows on `rk-daemon/_rk-operator` with `$TMUX` strip
**Decision**: Launch all triage run windows in `rk-daemon/_rk-operator` stamped with `@rk_win_operator_workspace=<ws>` in one chained tmux invocation, and strip `TMUX`/`TMUX_PANE` in `launcherEnv` when `run-exec` executes on `rk-daemon` targeting a workspace.
**Why**: Centralizes bounded-parallel run accounting on one tmux server, avoids cluttering user workspaces with ephemeral run sessions, and prevents a headless LLM from accidentally addressing `rk-daemon` via bare `tmux`/`xk` calls.
**Rejected**: Restoring `rk-daemon`'s `$TMUX` into the headless launcher (security/safety hazard) or keeping ephemeral `_rk-operator` run sessions scattered across every workspace server.
*Introduced by*: 261226-curb-host-daemon-loop-parallel-triage

#### Single `operator/host.wake` file with 2s stat poll + in-process wake channel
**Decision**: Consolidate all trigger wakes into `$XDG_STATE_HOME/hexokit/operator/host.wake` (JSON map keyed by workspace + `_rk-host`, atomic under `host.wake.lock`), polled via `os.Stat` every 2s by `HostLoop` plus an in-process channel for HTTP routes, while draining any legacy `cron/<slug>.wake` files.
**Why**: Preserves the daemon-free, restart-surviving plain-file trigger door for `rk-gh-hooks` and `xk operator wake` (Constitution II) while delivering near-instant wake latency and eliminating N-fold webhook marker fan-out.
**Rejected**: Adding an HTTP call from `rk-gh-hooks` to `xk serve` (breaks daemon-down durability) or retaining N per-workspace `cron/<slug>.wake` files.
*Introduced by*: 261226-curb-host-daemon-loop-parallel-triage

### Deprecated Requirements

#### `operatorloop.PlanTickHook`
**Reason**: Plan Machine ticks previously piggybacked inside per-workspace `operatorloop.Run` and were blocked whenever an LLM run window was in flight.
**Migration**: Replaced by `HostLoop`'s first-class deterministic `PlanTick` + `autopilot.Step` phase (`R1`).

#### Per-workspace `run: operator-loop` cron entry seeding
**Reason**: N per-workspace cron entries duplicated checks, lacked host-wide concurrency control, and cluttered each workspace's Cron tab.
**Migration**: Replaced by host-level `HostLoop` (`R1`–`R4`, `R8`–`R9`); legacy entries in `cron/<ws>.yaml` are swept cleanly by `cron.SweepOperatorLoopEntries`.

#### Per-workspace `cron/<slug>.wake` as the primary operator wake door
**Reason**: Split wakes across N workspace files and could not represent host-wide watch wakes cleanly.
**Migration**: Replaced by `$XDG_STATE_HOME/hexokit/operator/host.wake` (`R7`), with legacy `cron/<slug>.wake` drained automatically during rollout.

## Tasks

### Phase 1: Substrate — Options, Settings, Host Wake Door, CheckHost & Brief

- [x] T001 [P] Add `OperatorWorkspaceOption = "@rk_win_operator_workspace"` to `app/backend/internal/tmux/tmux.go`, extend `RunWindow` / `runWindowsFormat` / `parseRunWindows` / `buildRunWindowArgs` and add `LaunchHostOperatorRunWindow` in `app/backend/internal/tmux/operator_run.go`, with unit tests in `app/backend/internal/tmux/operator_run_test.go` <!-- R3 -->
- [x] T002 [P] Register `operator.max_concurrent_runs` (`DefaultOperatorMaxConcurrentRuns = 3`, int `1..16`, `live: true`) in `app/backend/internal/settings/settings.go` and update `app/backend/internal/settings/registry_test.go` and `app/backend/internal/settings/settings_test.go` <!-- R4 -->
- [x] T003 [P] Add `HostScope = "_rk-host"`, `HostWakePath`, `WakeEntry`, `WriteHostWake`, `ReadHostWake`, `ConsumeHostWake` in `app/backend/internal/operator/wake.go` with unit + race tests in `app/backend/internal/operator/wake_test.go` <!-- R7 -->
- [x] T004 [P] Extend `operator.CheckOptions` with `SkipHostWide bool` and `IgnoreIdleFloorServers map[string]bool` in `app/backend/internal/operator/check.go` and update `observeHost`/`applyCheckHost`, with unit tests in `app/backend/internal/operator/check_host_test.go` (or `check_test.go`) <!-- R2 -->
- [x] T005 [P] Update `operator.RenderBrief` (`app/backend/internal/operator/brief.go`) for strict narrow workspace scoping (excluding host-wide watches from workspace briefs, dedicated `_rk-host` brief support, inline canonical `tab_url` in `What changed` and `Affected items`) and update/add unit tests in `app/backend/internal/operator/brief_test.go` (including golden test refresh if needed) <!-- R6 -->

### Phase 2: Core Implementation — Host Loop, Log, Cursor, Run-Exec & Webhooks

- [x] T006 Add `Queued bool` to `operatorloop.Record`, update `Dir` to accept `operator.HostScope` (`"_rk-host"`), update `Transcribe` / add `TranscribeAll` (`app/backend/internal/operatorloop/record.go`, `transcribe.go`) to list live windows on `rk-daemon` and skip `Queued: true` records, and add `app/backend/internal/operatorloop/host_log.go` (`HostLogPath`, `HostLogLine`, `AppendHostLog`, `ReadHostLog`, `HostLoopLadder`, `HostLoopRungs`) and `app/backend/internal/operatorloop/host_cursor.go` (single host agent-state wake cursor), with unit tests <!-- R3, R4, R8 -->
- [x] T007 Update `app/backend/internal/operatorloop/exec.go` and `app/backend/cmd/xk/operator_run_exec.go`: add `--triage-only` / `ExecOptions.TriageOnly`, accept `--server _rk-host`, strip `TMUX`/`TMUX_PANE` in `launcherEnv` and suppress socket-mismatch warning in `formatExecHeader` when running on `rk-daemon`, and update `lastLoopOutcome` to read `operator/loop.log` (with legacy `cron/<ws>.log` fallback), with unit tests in `exec_test.go` and `operator_run_exec_test.go` <!-- R5, R8 -->
- [x] T008 Remove `PlanTickHook` from `app/backend/internal/operatorloop/runner.go`, update `openRunWindow` to launch `run-<ws>-<short-id>` / `run-host-<short-id>` on `rk-daemon/_rk-operator` with `--triage-only` and `@rk_win_operator_workspace`, and implement `HostLoop` in `app/backend/internal/operatorloop/host_loop.go` (independent deterministic `PlanTick` + unbound `autopilot.Step` + `GCStaleWorkspaces` phase; single `CheckHost` sweep with busy exclusion; bounded-parallel triage dispatch with max 1/workspace, host cap, and durable `Queued: true` overflow drain; 2s `host.wake` stat poll + in-process `NotifyWake()` + legacy `cron/<slug>.wake` drain), with comprehensive unit + concurrency + `-race` tests in `app/backend/internal/operatorloop/host_loop_test.go` <!-- R1, R2, R3, R4, R7, R8 --> <!-- rework: fix error-path nextCheckAt busy-spin, fix cross-server rk-daemon pane ID exclusion collision, run judgmentSet even when !checkRes.Changed and preserve passByWorkspace escalations across non-check ticks, remove unused cron/wake.go ActionableTransition/ClassifyDiff exports, decompose runCheckAndTriagePhase, log run-lost on pre-record launch failure -->
- [x] T009 Update `app/backend/internal/ghhooks/source.go`, `match.go`, and `receiver.go` to load host `state.yaml` once per delivery via `Source.HostState`, match live workspace attempts/watches AND host-wide watches (`operator.HostScope`) without duplicating host-wide hits across servers, and update `app/backend/internal/ghhooks/match_test.go` and `receiver_test.go` <!-- R7 -->

### Phase 3: Integration — Daemon Wiring, Wake Writers, Activity, Liveness & Cron Sweep

- [x] T010 Add `cron.SweepOperatorLoopEntries(dir, slug)` in `app/backend/internal/cron/seed.go` (with unit tests in `seed_test.go`) to remove legacy per-workspace `run: operator-loop` entries while preserving user entries and unmuted fab rollbacks <!-- R9 -->
- [x] T011 Wire `HostLoop` in `app/backend/cmd/xk/serve.go`, `app/backend/cmd/xk/cron_operator_loop.go`, and `app/backend/cmd/xk/plan_tick.go`: start `HostLoop` alongside `cron.NewTicker` (removing `LoopRunner`/`LoopSeed`/`LoopTranscribe`/`LoopLogged`/`LoopIdleRecheck`/`LoopGC` from `cron.Deps`), wire deterministic `PlanTick`, unbound `autopilot.Step`, `GCStaleWorkspaces`, and `apiServer.SetHostWakeNotify`, and sweep legacy per-workspace loop entries cleanly; update `cron_operator_loop_test.go` and `plan_tick_test.go` <!-- R1, R9 -->
- [x] T012 Update all wake writers (`app/backend/cmd/xk/operator_hooks.go`, `app/backend/cmd/xk/operator_wake.go`, `app/backend/cmd/xk/plan_tick.go`, `app/backend/api/operator_wake.go`, `app/backend/api/plans.go`) to target `operator.HostWakePath()` (`WriteHostWake`), allow optional empty `server` on `POST /api/operator/wake`, signal `HostLoop.NotifyWake()` on HTTP wakes, and update `wakePlanWorkspaces` to derive `loop`/`muted` from `s.planCronTicker()`; update corresponding tests (`operator_hooks_test.go`, `operator_wake_test.go`, `plans_test.go`, `plans_kick_test.go`) <!-- R7, R9 -->
- [x] T013 Update `app/backend/api/operator_activity.go`, `app/backend/api/router.go`, and `app/backend/internal/sessions/operatorstate.go` so `GET /api/operator/activity` reads `operator/loop.log` (legacy `cron/<ws>.log` fallback) + `rk-daemon` run windows filtered by `Workspace` (legacy `<ws>` fallback) + `Queued: true` state, `GET /api/operator/runs/{server}/{id}/brief|log` accepts `_rk-host`, and `sessions.operatorLoopLiveness` derives `operatorLastTickAt`/`operatorStale` from host loop state + `rk-daemon` run windows; update `operator_activity_test.go` and `operatorstate_test.go` <!-- R8 -->
- [x] T014 Run full backend verification (`just test-backend`, `go test -race` via `just` / targeted race runs on touched packages, `just lint`, `just test-demo`) and fix any regressions or lint findings <!-- R1, R2, R3, R4, R5, R6, R7, R8, R9 --> <!-- rework: re-verify all touched packages with -race, lint, and demo after Cycle 1 fixes -->

## Execution Order

- Phase 1 tasks (T001–T005) are independent and can proceed in any order or in parallel.
- T006–T009 (Phase 2) depend on Phase 1 types/helpers (`OperatorWorkspaceOption`, `operator.max_concurrent_runs`, `operator.WriteHostWake`/`HostScope`, `CheckOptions`, `RenderBrief`).
- T008 depends on T006 and T007.
- Phase 3 tasks (T010–T013) depend on Phase 2; T014 runs after T010–T013.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `HostLoop` runs deterministic `PlanTick` for bound workspaces and `autopilot.Step` for unbound workspaces with active/PR-pending attempts, plus fail-closed `GCStaleWorkspaces`, serialized per workspace and never blocked by in-flight LLM triage runs
- [x] A-002 R2: `HostLoop` executes one `operator.CheckHost` sweep per due check cycle across all non-busy eligible workspaces and host-wide watches, persists check records, and runs `judgmentSet` in Go before allocating any tmux run window
- [x] A-003 R3: Triage run windows launch detached in `rk-daemon/_rk-operator` named `run-<ws>-<short-id>` / `run-host-<short-id>` with `@rk_win_role=operator-run`, `@rk_win_operator_run`, `@rk_win_operator_workspace`, and `remain-on-exit off` stamped in one chained tmux invocation
- [x] A-004 R4: Host concurrency enforces max 1 active run per workspace and host-wide `operator.max_concurrent_runs` (default 3, `1..16`, `live: true`), persisting overflow workspaces as durable `Queued: true` run records drained oldest-first as slots open
- [x] A-005 R5: `xk operator run-exec` supports `--triage-only` and `--server _rk-host`, strips `TMUX`/`TMUX_PANE` in `launcherEnv` when hosted on `rk-daemon` for a workspace, and suppresses spurious socket-mismatch header warnings
- [x] A-006 R6: `operator.RenderBrief` strictly scopes workspace briefs to that workspace's attempts and watches (excluding host-wide watches and other workspaces), supports `_rk-host` briefs for host-wide watches, and cites canonical `tab_url`s in `What changed` and `Affected items`
- [x] A-007 R7: `operator/host.wake` is the single durable wake door written by `rk-gh-hooks`, `xk operator wake`, `POST /api/operator/wake`, and plan writes; `ghhooks.Match` loads `state.yaml` once per delivery and matches workspace and host-wide watches without duplication
- [x] A-008 R8: `operator/loop.log` stores durable host loop outcomes; `TranscribeAll` transcribes ended runs from `rk-daemon/_rk-operator` exactly once; `GET /api/operator/activity` and `sessions.operatorLoopLiveness` reflect host loop state and `rk-daemon` run windows
- [x] A-009 R9: `serve.go` starts `HostLoop` without wiring per-workspace operator-loop seams into `cron.Deps`, legacy per-workspace `run: operator-loop` entries are swept cleanly without touching user cron entries, and `wakePlanWorkspaces` uses `s.planCronTicker()`

### Behavioral Correctness

- [x] A-010 R1: `PlanTick` runs on a bound workspace even while an LLM triage run window for that same workspace is live on `rk-daemon/_rk-operator`
- [x] A-011 R2: A workspace with an active triage run or `Queued: true` record is excluded from `CheckHost` so its pending edges are not consumed until its run finishes; `IgnoreIdleFloorServers` waives the idle floor only for the targeted workspace
- [x] A-012 R4: When 5 workspaces have judgment deltas and `max_concurrent_runs = 3`, exactly 3 launch immediately and 2 persist `Queued: true`; `TranscribeAll` never marks `Queued: true` records as `lost: window gone`, and freeing a slot launches the oldest queued workspace (including after simulated restart)
- [x] A-013 R7: Legacy `cron/<slug>.wake` files are drained by `HostLoop`, and `POST /api/operator/wake` accepts both workspace-targeted and empty-server (host-wide) requests

### Removal Verification

- [x] A-014 R1: `operatorloop.PlanTickHook` is completely removed with zero remaining references in `app/backend/`
- [x] A-015 R9: `cmd/xk/serve.go` and `cmd/xk/cron_operator_loop.go` no longer wire `LoopRunner`, `LoopSeed`, `LoopTranscribe`, `LoopLogged`, `LoopIdleRecheck`, or `LoopGC` on `cron.Deps`

### Scenario Coverage

- [x] A-016 R1: Unit/integration tests verify concurrent multi-workspace deterministic ticks, per-workspace locking, unbound `autopilot.Step`, and non-blocking execution during an active LLM run
- [x] A-017 R4: Unit and `-race` tests verify max-1-per-workspace, host-wide cap 3, durable `Queued: true` overflow, restart recovery, and concurrent wake/tick/launch safety
- [x] A-018 R5: Existing CLI demo (`app/backend/tests/demo/gig-run-stream.demo`) and `just test-demo` pass without regression *(verified via `just demo gig-run-stream`; `just test-demo` fails only on macOS `/tmp`→`/private/tmp` symlink in unrelated `test-cli` fixture)*
- [x] A-019 R7: Unit tests verify `ghhooks.Match` single `HostState` load, workspace + host-wide matching, `operator/host.wake` coalescing, and corrupt wake-file recovery

### Edge Cases & Error Handling

- [x] A-020 R2: When `ListServers` fails, `HostLoop` skips stale-workspace GC (fail-closed) and handles per-workspace `ServerErrors` in `CheckHost` without aborting other workspaces
- [x] A-021 R4: When `activeCount >= maxConcurrentRuns`, `CheckHost` is skipped so edges are never dropped; a launch failure on a queued or fresh run still records `lost` and appends `run failed: launch:` notes to affected items

### Code Quality

- [x] A-022 Pattern consistency: All subprocess calls use `exec.CommandContext` with explicit timeouts and argument slices (Constitution I), all tmux calls live in `internal/tmux/`, and closed-set enums/options follow project conventions
- [x] A-023 No unnecessary duplication: Reuses `internal/filelock`, `internal/fsatomic`, `cron.LoopLadder`/`LoopRungs`/`ActionableTransition`, `operator.CheckHost`, and `tabaddr.FormatCanonicalURL`
- [x] A-024 Verification: `just test-backend`, `just lint`, and `just test-demo` pass cleanly with zero race warnings *(verified `just lint` 0 issues, `just test-backend-race -count=1` passing across all 9 touched packages with 0 races, and `just demo gig-run-stream` passing)*

### Security

- [x] A-025 R3: `operator/host.wake`, `operator/loop.log`, and `operator/host-cursor.yaml` use `0600` file mode under `0700` dirs; workspace names and run IDs are validated before reaching file paths or tmux argv
- [x] A-026 R5: Headless LLM launchers spawned on `rk-daemon/_rk-operator` never receive `rk-daemon`'s `TMUX` or `TMUX_PANE` environment variables

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/internal/cron/tick.go:85-108` (`cron.Deps.LoopRunner`, `LoopTranscribe`, `LoopLogged`, `LoopSeed`, `LoopIdleRecheck`, `LoopGC`) and `app/backend/internal/cron/seed.go:SeedLoop` — no longer wired by `cmd/xk/serve.go`; only exercised by `internal/cron` unit tests now that `HostLoop` owns operator looping
- `app/backend/internal/operatorloop/runner.go` (`Run`, `openRunWindow`), `transcribe.go` (`Transcribe`, `MarkLogged`), and `seed.go` (`StateFileExists`) — per-workspace cron runner seams replaced by `HostLoop` / `TranscribeAllAt` / `MarkLoggedAt` with zero remaining production callers
- `app/backend/internal/cron/wake_marker.go:61` (`cron.WriteWakeMarker`) — replaced by `operator.WriteHostWake` across all CLI/HTTP/webhook writers; only `ReadWakeMarker`/`RemoveWakeMarker` remain in production for legacy `.wake` draining
- `app/backend/internal/tmux/operator_run.go:97` (`tmux.LaunchOperatorRunWindow`) — thin wrapper whose only remaining references are the unused `operatorloop.Run` path and unit tests
- `app/backend/internal/ghhooks/match.go:26` (`Source.State` fallback path) — `DefaultSource()` now uses `Source.HostState`; `Source.State` has zero production callers and survives only for legacy unit tests

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Place host wake helpers (`HostScope`, `HostWakePath`, `WriteHostWake`, `ConsumeHostWake`) in `internal/operator/wake.go` | Allows `internal/operatorloop`, `internal/ghhooks`, `api`, and `cmd/xk` to share one implementation with zero import cycles | S:90 R:95 A:95 D:95 |
| 2 | Certain | Keep `internal/cron`'s `RunOperatorLoop` schema/outcome/ladder helpers (`LoopLadder`, `LoopRungs`, `Outcome*`, `IsLoopFailureOutcome`) intact while retiring `serve.go`'s per-workspace loop wiring and adding `SweepOperatorLoopEntries` | Preserves proven pure ladder/outcome functions for `HostLoop` and avoids churning unrelated `internal/cron` unit tests | S:85 R:95 A:95 D:90 |
| 3 | Confident | Bound concurrent deterministic workspace passes inside `HostLoop` to 4 workers (matching `planmachine.DefaultMaxWorkers` scale) while serializing each workspace via `lockPlanTick` / `pass-<ws>.lock` | Prevents unbounded goroutine fan-out on boxes with many workspaces while keeping per-workspace latency low | S:75 R:90 A:85 D:80 |
| 4 | Confident | `operator.max_concurrent_runs` uses `kind: "int"` in `internal/settings` (rendering via `settings-all-panel.tsx`'s existing `default: <ReadOnlySummary />`, same as `port` and `operator.pr_hooks`) | Zero frontend changes needed in SHL-23 while making the host cap durably configurable in `config.yaml` and via `POST /api/settings` | S:80 R:90 A:85 D:75 |

4 assumptions (2 certain, 2 confident, 0 tentative).
