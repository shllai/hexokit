# Intake: Decoupled Host-Level Daemon Loop & Bounded-Parallel Triage Runs

**Change**: 261226-curb-host-daemon-loop-parallel-triage
**Created**: 2026-12-26

## Origin

Initiated as a one-shot `/fab-new` invocation for Linear issue **SHL-23** in project **Host-Level Unified Operator** (`7ecdbd410aff`), directly building on upstream **SHL-22** (PR #1537, `261226-ki7c-unified-host-operator-state`).

> **Plan Goal**: Collapse HexoKit's per-workspace Operator and machine-wide Conductor into **one Host-Level, Multi-Host-Aware Operator** on `rk-daemon`, backed by a single host `state.yaml` (zero projection sync), a decoupled deterministic Plan Tick + bounded-parallel headless triage loop, a first-class `PLANS` sidebar section, and federated multi-host operations over `hosts.yaml` + `--host`.
>
> **Issue Brief (SHL-23)**: Refactor the daemon's orchestration loop from N per-workspace cron entries into a decoupled host-level architecture:
>
> * First-class deterministic `PlanTick` + execution step loop per bound workspace (no longer piggybacking inside `operatorloop.PlanTickHook`, never blocked by an in-flight LLM run, locked per plan/workspace).
> * Single host-level free Go `Check` sweeping all workspaces' attempts, PRs, and ad-hoc watches, partitioning judgment deltas by workspace.
> * Bounded-parallel headless LLM triage runs on `rk-daemon/_rk-operator` (max 1 active run per workspace, host-wide concurrency cap e.g. 3) with narrow workspace-scoped briefs citing canonical tab URLs.
> * Update `rk-gh-hooks` webhook receiver and trigger wake marker to target the single host state + wake door.

**Scope boundary within plan `7ecdbd410aff`**:
- **SHL-22 (shipped)**: Unified host-level `$XDG_STATE_HOME/hexokit/operator/state.yaml`, `operator.CheckHost`, per-workspace `pass-<ws>.lock`, GC, and legacy migration.
- **SHL-23 (this change)**: Decoupled host-level daemon orchestration loop, first-class deterministic `PlanTick` + execution step loop, single host-level `CheckHost` sweep, bounded-parallel headless LLM triage runs hosted on `rk-daemon/_rk-operator` with narrow workspace-scoped briefs citing canonical tab URLs, and single host wake door (`operator/host.wake`) + `rk-gh-hooks` update.
- **Downstream (out of scope here)**: Singleton Host Operator chat launcher & Conductor retirement (**SHL-24**), frontend `PLANS` sidebar & drawer (**SHL-25**), and multi-host federation (**SHL-26**).

## Why

Even after SHL-22 unified operator state into one host `state.yaml`, the daemon's orchestration loop still runs as **N independent per-workspace `run: operator-loop` cron entries** seeded into `cron/<ws>.yaml` and driven serially by `cron.Tick`. That architecture has four concrete failure modes:

1. **In-flight LLM runs block deterministic plan & execution progress.** Inside `operatorloop.Run`, an active run window causes an immediate `skipped-busy` return *before* `operatorloop.PlanTickHook` or `autopilot.Step` runs. While a headless model takes minutes triaging a conflict or prompt on workspace `ws`, Plan Machine cannot reconcile merged PRs, promote human blockers, or dispatch newly unblocked issues, and Autopilot cannot advance ready attempts.
2. **N separate checks and N separate cron entries over one shared file.** With N live workspaces, `cron.Tick` seeds N `operator loop` entries, runs `operator.Check` N separate times (N full loads and atomic rewrites of `state.yaml`), and has no clean owner for host-wide watches (`workspace: ""`).
3. **Unbounded per-workspace run windows scattered across workspace servers.** Each workspace hosts its own hidden `_rk-operator` session for ephemeral run windows, with no host-wide concurrency cap across workspaces. Ten active workspaces waking simultaneously can spawn ten concurrent headless LLM processes at once, and a workspace's ephemeral run windows clutter its own tmux server instead of living cleanly on `rk-daemon/_rk-operator`.
4. **Per-workspace wake files and N-fold webhook matching.** `ghhooks.Match` reloads `state.yaml` once per live tmux server and writes N separate `cron/<ws>.wake` markers (skipping host-wide watches when no workspace matches or duplicating them across every live workspace). Plan writes (`api/plans.go`) also check whether a per-workspace `operator-loop` cron entry exists to decide `woke[].loop` and background kick gating.

Replacing N per-workspace cron entries with a decoupled host-level daemon loop eliminates LLM-blocked deterministic execution, collapses N checks into one `operator.CheckHost` sweep, centralizes bounded-parallel triage runs on `rk-daemon/_rk-operator`, and funnels all triggers through one durable host wake door (`operator/host.wake`) while staying 100% compliant with Constitution II (disposable daemon, plain-file durable state) and Constitution VI (run windows survive daemon restarts in tmux).

## What Changes

### 1. First-Class Deterministic `PlanTick` + Execution Step Loop (`internal/operatorloop/host_loop.go`, `cmd/xk/plan_tick.go`, `cmd/xk/serve.go`)

- **Retire `operatorloop.PlanTickHook`**: Delete the `PlanTickHook` package var and its invocation from `operatorloop.Run`. Plan Machine never piggybacks inside the LLM operator loop again.
- **Dedicated deterministic phase on `HostLoop`** (never blocked by in-flight LLM runs):
  - Runs on every host deterministic tick (`DefaultDeterministicInterval = 30s`) and immediately when woken by `host.wake` or `kickPlanTick`, gated per iteration by `settings.Load().CronTicker`.
  - Enumerates live workspace servers via `ListServers` (filtering out `daemon.ServerSocket` = `"rk-daemon"` so the daemon socket itself is never swept as a workspace).
  - Runs fail-closed stale-workspace GC (`operator.GCStaleWorkspaces(statePath, liveWorkspaces, operator.DefaultStaleWorkspaceGrace)`) right after `ListServers` succeeds (moved out of `cron.Deps.LoopGC`).
  - Sweeps workspaces concurrently (bounded worker pool, e.g. up to 4 concurrent workspace passes, each serialized per workspace):
    - **Bound workspaces** (`@rk_srv_plan_project` non-empty): runs `runBoundWorkspacePlanTick(ctx, ws, reason)` serialized by `lockPlanTick(ctx, ws)`. `planmachine.Tick` performs zero-LLM reconcile/promote/dispatch and calls `StepAutopilot`/`Enqueue` under `pass-<ws>.lock`. On `res.Changed`, calls `planTickChangedFn(slug)` to invalidate `linear.HostCache` and broadcast `event: plans`.
    - **Unbound active workspaces** (no `@rk_srv_plan_project`, but `state.yaml` holds at least one attempt for `ws` that is unfinished or needs inline PR tracking `a.IsDone() && a.EffectiveDeliverable() != DeliverableResult && a.PR == nil`): runs `autopilot.Step` under `pass-<ws>.lock` directly so standalone/unbound execution attempts progress deterministically without opening a tmux window or waiting on an LLM run.
  - Captures any per-workspace `PassRecord` (actions + escalation item IDs) from the deterministic step so escalations can be fed into that workspace's judgment evaluation when eligible.
  - `api/plans_kick.go` (`SetPlanKick` / `kickBoundWorkspacePlanTick`) continues to run immediate coalesced per-workspace ticks after human `answer`/`reject`/`state`/`policy` writes, sharing `lockPlanTick` with the periodic deterministic loop so the two never overlap on the same workspace.

### 2. Single Host-Level Free Go `CheckHost` Sweep & Delta Partitioning (`internal/operator/check.go`, `internal/operatorloop/host_loop.go`)

- **Extend `operator.CheckOptions` surgically** (in `internal/operator/check.go`):
  - `SkipHostWide bool`: when `true`, `observeHost` and `applyCheckHost` skip `workspace == ""` watches so their edges are not consumed while a host-wide triage run is already in flight.
  - `IgnoreIdleFloorServers map[string]bool`: allows a workspace-targeted `trigger:manual` wake (e.g. `Check now` on workspace `ws1`) to waive the 3-minute idle floor strictly for `ws1` during a host-wide `CheckHost` sweep without waiving it for `ws2` (`IgnoreIdleFloor: true` continues to waive for all swept scopes, including host-wide).
- **Host-level check scheduling & triggers** (preserving all four trigger sources from `operator-triggers.md`):
  1. **Host backoff ladder**: `min: 3m`, `max: 24m`, derived purely from `<state>/operator/loop.log` via `cron.LoopLadder` rules (climbs on `no change`, non-zero exit, lost run, check failure; resets on clean runs or `no outcome line`).
  2. **Pending idle-floor recheck**: computes the earliest `operator.PendingIdleRecheck(st, ws, windows)` across all non-busy live workspaces; if earlier than the ladder deadline, triggers the check at that crossing.
  3. **Agent-state wake edge**: single host wake cursor `<state>/operator/host-cursor.yaml` (Constitution II seed-cache class; absent/corrupt = cold start) tracks per-workspace pane agent-state fingerprints (excluding any pane belonging to live run windows), applying the existing `cron.ActionableTransition` rule (`waiting`/`idle`) with `60s` debounce.
  4. **Host wake door**: `<state>/operator/host.wake` (polled via lightweight `os.Stat` every `2s` plus an in-process non-blocking notify channel for HTTP endpoints) — fires immediately with `trigger:<reason>`.
- **Busy-workspace exclusion before probing** ("probe before spend"):
  - Before calling `operator.CheckHost`, list live run windows on `rk-daemon` (`tmux.ListOperatorRunWindows(ctx, daemon.ServerSocket)`) and check any durable `queued: true` run records on disk.
  - Build `eligibleServers`: live workspaces that have neither a live run window on `rk-daemon/_rk-operator` nor a durable `queued: true` run record.
  - Set `SkipHostWide = true` if `_rk-host` already has a live run window or queued run record.
  - If no host concurrency slots are free (`activeRunCount >= maxConcurrentRuns`) and no `queued` slots should be expanded: skip `CheckHost` for this tick so edges are not consumed while the host cap is saturated (re-evaluated on the next tick as soon as a run finishes).
- **Single sweep & partitioning**:
  - Call `operator.CheckHost(ctx, statePath, eligibleServers, opts)` **once** per check cycle (one lock-free Phase 1 observe across all eligible workspaces + host-wide watches, one locked Phase 2 `Mutate` of `state.yaml`).
  - For each workspace `ws` in `ByServer` (and `_rk-host` for `HostWide` when not skipped):
    - Persist the check record `<fire-id>.check.json` under `<state>/operator/runs/<scope>/` (same `CheckRetention = 200` pruning).
    - If `!res.Changed` (and no pending deterministic escalation or unanswered user/chat instruction): append `no change` line to `<state>/operator/loop.log` with `server: ws`, `fire: fireID`.
    - If changed: map deltas via `changeRecords(res.Changes)` and compute `judgment, suppressed := judgmentSet(changes, wsPass, loadedState, wsScope)` **in Go before allocating a tmux window**.
    - If `len(judgment) == 0`: append `ran · mechanical · <n> actions · 0s` (or `no change` when no mechanical actions occurred and all deltas were mechanical-only/suppressed; persist a minimal run record when `len(suppressed) > 0` so Activity still renders `suppressed: <kind> after 3 quiet runs`) without spawning a tmux window or calling a model.
    - If `len(judgment) > 0`: allocate a bounded-parallel triage slot (or persist `Queued: true` if remaining slots are exhausted).

### 3. Bounded-Parallel Headless LLM Triage Runs on `rk-daemon/_rk-operator` (`internal/tmux/operator_run.go`, `internal/operatorloop/`, `internal/settings/settings.go`, `cmd/xk/operator_run_exec.go`)

- **Host-level run window placement (`rk-daemon/_rk-operator`)**:
  - Add window-scoped tmux option `OperatorWorkspaceOption = "@rk_win_operator_workspace"` in `internal/tmux/tmux.go` (following HexoKit's `@rk_<scope>_<name>` convention).
  - Update `tmux.RunWindow` to include `Workspace string` (parsed from `#{@rk_win_operator_workspace}` in `parseRunWindows`, expanding `runWindowsFormat` to 8 fields).
  - Update `tmux.LaunchOperatorRunWindow` (or add `LaunchHostOperatorRunWindow(ctx, hostServer, workspace, name, cwd, shellCmd, runID)` keeping `LaunchOperatorRunWindow` as a thin wrapper) to create the detached window on **`daemon.ServerSocket` (`"rk-daemon"`)** in session **`_rk-operator`**, stamping ALL FOUR options in one chained tmux invocation:
    - `@rk_win_role=operator-run`
    - `@rk_win_operator_run=<run-id>`
    - `@rk_win_operator_workspace=<workspace>` (`"_rk-host"` for host-wide watch runs)
    - `remain-on-exit off`
  - Window name: `run-<workspace>-<short-id>` (or `run-host-<short-id>` for host-wide), guaranteeing uniqueness across concurrent workspaces on `rk-daemon/_rk-operator` and clear operator visibility.
  - Working directory (`cwd`): target workspace's `@rk_srv_operator_root` when valid absolute directory (for workspace runs), else `$HOME`.
  - Agent preset resolution: resolved against the target workspace `ws` (`riff.ResolveAgentPreset(ctx, "", ws, tmux.OperatorSessionName, "")`) so workspace-level `@rk_srv_agent_preset` overrides continue to apply even though the window runs on `rk-daemon`.
- **Bounded-parallel concurrency policy**:
  - **Max 1 active run per workspace** (and max 1 active run for `_rk-host`).
  - **Host-wide concurrency cap**: `DefaultMaxConcurrentRuns = 3`, configurable via `internal/settings` key `operator.max_concurrent_runs` (`kind: "int"`, `live: true`, default `3`, validated `1..16`).
  - **Durable overflow queue (`Record.Queued`)**:
    - Add `Queued bool` (`json:"queued,omitempty"`) to `operatorloop.Record` (plus `HostScope = "_rk-host"` constant).
    - When `CheckHost` yields non-empty `judgment` sets for more workspaces than remaining host slots (`slots = maxConcurrentRuns - activeCount`), the first `slots` workspaces (deterministic order: woken workspaces first, then sorted workspace name) launch immediately; remaining workspaces persist their `Record` with `Queued: true`, `Changes`, and `Judgment` atomically to disk (`fsatomic`, `0600`) without opening a window yet.
    - `Transcribe` skips records with `Queued == true` (never marking them `lost: window gone`).
    - On each tick, after transcription and before `CheckHost`, `HostLoop` drains any `Queued: true` records (oldest `FiredAt` first) whose workspace has no active run window, up to available host slots: clears `Queued = false`, writes the record, and opens its run window on `rk-daemon/_rk-operator`. Survives daemon restarts with zero lost edges (Constitution II).
- **`xk operator run-exec` updates (`cmd/xk/operator_run_exec.go`, `internal/operatorloop/exec.go`)**:
  - Add `--triage-only` boolean flag on hidden `xk operator run-exec`: skips redundant in-window `autopilot.Step` (because `HostLoop` already ran the deterministic step and precomputed `rec.Judgment`), loads fresh `state.yaml` to render the narrow brief (with live `CanonicalOrigin` and `PaneWindows` for target workspace `--server`), writes `<run-id>.brief.md`, and runs `gig run fast --stream`. Standalone `xk operator run-exec` without `--triage-only` keeps its existing `mechanicalPhase` behavior so existing CLI demos (`gig-run-stream.demo`) and unit tests stay green.
  - Accept `--server _rk-host` for host-wide watch triage runs (skipping `tmux.ListPaneWindows` for `_rk-host` since host-wide watches are non-pane `github-pr`/`shell`/`note` items).
  - **Daemon-socket safety in `launcherEnv` & `formatExecHeader`**: when `originalTMUXFn()` points to `daemon.ServerSocket` (`rk-daemon`) while `opts.Server != daemon.ServerSocket`:
    - `launcherEnv` strips `TMUX` and `TMUX_PANE` instead of restoring `rk-daemon`'s `$TMUX`, ensuring a headless LLM agent can never accidentally send bare `tmux`/`xk` commands to the daemon server (every command in the brief carries explicit `-L <ws>`).
    - `formatExecHeader` logs `host=rk-daemon` without emitting a spurious `WARNING: TMUX socket does not match --server`.
- **Narrow workspace-scoped briefs citing canonical tab URLs (`internal/operator/brief.go`)**:
  - Update `scopedItems(st, server)`:
    - When `server == "_rk-host"` or `server == ""`: include only host-wide watches (`w.Workspace == ""`), zero workspace attempts/watches.
    - When `server` is a workspace name (e.g. `"work"`): include only `a.Workspace == server` attempts and `w.Workspace == server` watches (plus any item explicitly named in `in.Changed`), **excluding** unrelated workspaces and unrelated host-wide watches from `Other tracked items`.
  - Keep `- tab_url: <CanonicalOrigin>/<server>/<N>` (or `<server>/@N` offline fallback) on every affected live pane attempt and pane watch, and also include the canonical `tab_url` inline on `What changed` rows when resolvable so the LLM sees the canonical link at the very top of the brief as well as in `Affected items`.
  - For `_rk-host` briefs, substitute `-L <server>` with `-L default` (since `xk operator track show/note` targets host `state.yaml` regardless of `-L`) and omit workspace-pane-only guidance cleanly.

### 4. Single Host Wake Door & `rk-gh-hooks` Receiver Update (`internal/operatorloop/host_wake.go`, `internal/ghhooks/`, `cmd/xk/operator_wake.go`, `cmd/xk/operator_hooks.go`, `api/operator_wake.go`, `api/plans.go`)

- **Single host wake marker (`$XDG_STATE_HOME/hexokit/operator/host.wake`)**:
  - Mode `0600` under `<state>/operator/` (dir `0700`), serialized via sidecar `host.wake.lock` (`filelock.Exclusive`), written atomically via `fsatomic.WriteFile`.
  - Schema (JSON):
    ```json
    {
      "triggers": {
        "work": {"at": 1735230000, "reason": "pr:shllai/hexokit#42:pull_request"},
        "_rk-host": {"at": 1735230005, "reason": "pr:shllai/other#9:check_suite"}
      }
    }
    ```
  - Helpers (`internal/operatorloop/host_wake.go` or `internal/operator/wake.go` — placing in `internal/operator` lets `internal/ghhooks`, `internal/operatorloop`, `api`, and `cmd/xk` all import it cleanly with zero import cycles!):
    - `HostWakePath() (string, error)` → `<state>/operator/host.wake`
    - `WriteHostWake(path, workspace, reason string, now time.Time) error` — validates/normalizes reason (`cron.NormalizeWakeReason` rules: max 120 runes, no control chars, default `"manual"`), coalesces per workspace key (`""` normalized to `"_rk-host"` for host-wide, newest reason wins per workspace without clobbering other pending workspaces' triggers).
    - `ConsumeHostWake(path string) (map[string]WakeEntry, error)` — atomically reads and deletes `host.wake` under `host.wake.lock` (absent file ⇒ nil, nil; corrupt file ⇒ treated as a host-wide `"manual"` trigger and removed so a bad file never wedges wakes).
  - **Legacy `cron/<slug>.wake` drain**: during each `HostLoop` wake check, also drain any legacy `cron/<slug>.wake` files (removing each after merging into the wake map) so an older CLI binary or in-flight upgrade still wakes the host loop seamlessly.
- **`internal/ghhooks` single-load host matching**:
  - Update `ghhooks.Source` to add `HostState func(ctx context.Context) (*operator.State, error)` (keeping `State` supported as a test fallback so existing tests migrate cleanly). `DefaultSource()` wires `HostState` to load `operator.HostStatePath()` **once per webhook delivery** (instead of N times across N servers).
  - Update `ghhooks.Match` / add `MatchHost`:
    - Loads `state.yaml` once.
    - Matches live workspace `Attempts` (inline `PR.Number` + `PR.RepoNWO`, or `Repo` + branch + `git remote get-url origin`) and live workspace `Watches` (`github-pr`, `pane`), emitting one `Hit` per matching live workspace.
    - ALSO matches **host-wide `Watches`** (`Workspace == ""`), emitting a `Hit{Server: operator.HostScope, ...}` once even when no workspace server tracks it (never duplicating host-wide watches across N workspace servers!).
  - Update `cmd/xk/operator_hooks.go` (`newHooksReceiver`) so `Receiver.Wake` writes to `operator.WriteHostWake(hostWakePath, hit.Server, reason, hooksNowFn())` instead of `cron.WriteWakeMarker`.
- **Update all remaining wake writers to the single host wake door**:
  - `cmd/xk/operator_wake.go` (`xk operator wake [-L <server>] [--reason <text>] [--json]`): writes `operator.WriteHostWake` (accepting `-L <server>` as today; when `-L` is omitted outside `$TMUX` or passed explicitly, writes that workspace key; exit codes and receipt `{server, reason}` preserved).
  - `api/operator_wake.go` (`POST /api/operator/wake`): accepts `{"server": "<name>", "reason": "<text>"}` (also permitting empty `server` for host-wide wake), writes `operator.WriteHostWake`, and signals the daemon's in-process `HostLoop.NotifyWake()` channel so the loop reacts immediately without polling delay.
  - `api/plans.go` (`wakePlanWorkspaces`) & `cmd/xk/plan_tick.go` (`wakeWorkspacePlanLoop`): write `operator.WriteHostWake` and signal `HostLoop.NotifyWake()`. `wakePlanWorkspaces` reports `wake.Loop = s.planCronTicker()` and `muted[server] = !s.planCronTicker()` (no longer looking for a per-workspace `run: operator-loop` entry in `cron/<ws>.yaml`).

### 5. Host-Level Loop Log, Activity View, Liveness & Per-Workspace Cron Cleanup (`internal/operatorloop/host_log.go`, `api/operator_activity.go`, `internal/sessions/operatorstate.go`, `internal/cron/seed.go`, `cmd/xk/serve.go`)

- **Host-level loop log (`$XDG_STATE_HOME/hexokit/operator/loop.log`)**:
  - JSON lines (`{ts, server, reason, outcome, fire?, run?}`), mode `0600`, single writer (`HostLoop` under `host-loop.lock`), capped at `MaxHostLogLines = 500` via atomic trim.
  - `HostLoop` runs `TranscribeAll(ctx, liveScopes)` before every check evaluation: inspects `<state>/operator/runs/<scope>/` across every scope with records, checks live windows on `rk-daemon/_rk-operator` once via `tmux.ListOperatorRunWindows(ctx, daemon.ServerSocket)`, marks vanished non-queued runs `lost: window gone`, appends exactly one line to `loop.log` per ended unlogged run (deduped by `run` ID), marks `logged: true`, and prunes old run/check records (`RunRetention = 50`, `CheckRetention = 200` per scope).
  - Update `exec.go`'s `lastLoopOutcome` (used for once-per-streak failed-run push deduplication) to read `<state>/operator/loop.log` filtered to `opts.Server` (falling back to legacy `cron/<ws>.log` if absent).
- **`GET /api/operator/activity` (`api/operator_activity.go`)**:
  - Reads `<state>/operator/loop.log` filtered to `server` (falling back to legacy `cron/<server>.log` `IsLoop()` lines when `loop.log` has no rows for `server`, preserving pre-upgrade history).
  - Queries `listRunWindows(ctx, daemon.ServerSocket)` filtered to `w.Workspace == server` (with fallback to legacy `listRunWindows(ctx, server)` if none found on `rk-daemon`) to build `in_flight` and the synthetic `running` row!
  - Surfaces `queued: true` records cleanly if a workspace is waiting on a host concurrency slot.
  - `GET /api/operator/runs/{server}/{id}/brief|log` continues serving `<state>/operator/runs/<server>/<id>.brief.md|log` unchanged (and supports `{server} = _rk-host`).
- **Sessions payload liveness (`internal/sessions/operatorstate.go`)**:
  - `operatorLoopLiveness(ctx, server, now)` derives `operatorLastTickAt` and `operatorStale` from `<state>/operator/loop.log` + `state.yaml`'s `WorkspaceLastCheckAt[server]`/`LastCheckAt` + `settings.Load().CronTicker` + live `rk-daemon/_rk-operator` run windows filtered by `Workspace == server` (never marking stale while `cron_ticker` is off or a triage run is in flight for `server`).
- **Retire per-workspace `run: operator-loop` cron seeding (`cmd/xk/serve.go`, `cmd/xk/cron_operator_loop.go`, `internal/cron/seed.go`)**:
  - `cmd/xk/serve.go` starts `operatorloop.NewHostLoop(...)` alongside `cron.NewTicker(deps)` (keeping `cron.NewTicker` solely for user/agent cron entries: `every`, `backoff`, `cron`, `once`, `plan-done` subscriptions).
  - `cron.Deps` no longer receives `LoopRunner`, `LoopSeed`, `LoopTranscribe`, `LoopLogged`, `LoopIdleRecheck`, or `LoopGC` from `serve.go`.
  - Add a clean one-time sweep (`cron.SweepOperatorLoopEntries` called on `cron.Tick` or at `HostLoop` startup) that removes legacy per-workspace `run: operator-loop` entries from `cron/<ws>.yaml` (leaving all user/agent cron entries and any unmuted fab `operator tick` rollback untouched) so workspaces don't retain dead `operator loop` rows in `GET /api/cron`.

### 6. Unit, Concurrency & Race Tests

- **`internal/operatorloop`**:
  - Deterministic `PlanTick` + `autopilot.Step` runs while an LLM triage run window is live on `rk-daemon/_rk-operator` for the same workspace (proving zero LLM-blocking of deterministic execution).
  - Single `CheckHost` sweep excludes busy workspaces (`ws` with live run window or `Queued: true` record) and sets `SkipHostWide` when `_rk-host` is busy, leaving their edges unconsumed until the active run completes.
  - Bounded-parallel triage concurrency test: with `MaxConcurrentRuns = 3` and 5 workspaces emitting judgment deltas simultaneously, launches exactly 3 windows on `rk-daemon/_rk-operator` (max 1 per workspace), persists 2 durable `Queued: true` records, `Transcribe` never marks queued records lost, and freeing a slot launches the next queued workspace in FIFO order (including across a simulated daemon restart!).
  - `launcherEnv` strips `TMUX`/`TMUX_PANE` when running inside `rk-daemon` targeting workspace `ws` and `formatExecHeader` emits no socket-mismatch warning.
  - `--triage-only` skips `opts.Pass` while rendering the workspace-scoped brief with `CanonicalOrigin` + `PaneWindows` (`tab_url`).
  - Race tests (`go test -race`) covering concurrent deterministic ticks, wake writes/consumes, and bounded-parallel run launches.
- **`internal/operator`**:
  - `CheckHost` with `SkipHostWide: true` and `IgnoreIdleFloorServers` per-workspace manual wake.
  - `HostWake` atomic write/coalesce/consume, corrupt-file recovery, and concurrent writer race test.
  - `RenderBrief` narrow workspace scoping (excluding host-wide watches from workspace briefs, rendering `_rk-host` briefs for host-wide watches, canonical `tab_url` citation in `What changed` and `Affected items`).
- **`internal/tmux`**:
  - `parseRunWindows` and `buildRunWindowArgs` with `@rk_win_operator_workspace` (8-field format, single chained invocation, backward-tolerant empty workspace).
- **`internal/ghhooks`**:
  - Single `HostState` load per delivery, matching workspace `Attempts` + `Watches` AND host-wide `Watches` (`_rk-host`) without duplicating host-wide hits across N servers, writing to the single host wake door.
- **`api` & `cmd/xk`**:
  - `GET /api/operator/activity` reading `loop.log` + `rk-daemon` run windows filtered by `Workspace`.
  - `POST /api/operator/wake` + `xk operator wake` writing `operator/host.wake` (workspace and host-wide).
  - `api/plans.go` `wakePlanWorkspaces` reporting `loop: true` based on `cron_ticker` without requiring per-workspace `cron/<ws>.yaml` loop entries.
  - `cron.SweepOperatorLoopEntries` removing legacy per-workspace `run: operator-loop` entries while preserving user entries.

## Affected Memory

- `hexokit/operator-loop`: (modify) Replace per-workspace `run: operator-loop` runner with the decoupled host-level `HostLoop` (first-class deterministic `PlanTick` + `autopilot.Step` phase, single `CheckHost` sweep, bounded-parallel triage runs on `rk-daemon/_rk-operator` with max 1 per workspace and `operator.max_concurrent_runs` default 3, durable `Queued` overflow records, `operator/loop.log`, `--triage-only`, and `rk-daemon` `$TMUX` strip).
- `hexokit/operator-state`: (modify) Document `CheckOptions.SkipHostWide`, `CheckOptions.IgnoreIdleFloorServers`, and the single host wake door (`operator/host.wake`, `HostScope = "_rk-host"`).
- `hexokit/operator-triggers`: (modify) Update the one-door rule from per-workspace `cron/<slug>.wake` to single `$XDG_STATE_HOME/hexokit/operator/host.wake`, update `ghhooks.Match` single-load host state + host-wide watch matching, and document the 2s stat poll + in-process wake channel.
- `hexokit/operator-brief`: (modify) Document narrow workspace-scoped brief isolation (excluding host-wide watches from workspace briefs, dedicated `_rk-host` briefs) and canonical `tab_url` citation.
- `hexokit/cron`: (modify) Document retirement of per-workspace `run: operator-loop` seeding from `cron.Tick` (and one-time sweep of legacy per-workspace loop entries), leaving `cron.Tick` dedicated to user/agent cron entries.
- `hexokit/plan-machine`: (modify) Document removal of `operatorloop.PlanTickHook` in favor of the first-class deterministic `PlanTick` loop (never blocked by LLM runs, locked per workspace) and updated `wakePlanWorkspaces` host-loop reporting.
- `hexokit/tmux-sessions`: (modify) Register `@rk_win_operator_workspace` in § Server-Scoped User Options and document `rk-daemon/_rk-operator` as the host triage run session.
- `hexokit/configuration`: (modify) Document `operator.max_concurrent_runs` setting (int, default 3, `live: true`).
- `hexokit/api-and-sockets`: (modify) Update `GET /api/operator/activity` (reading `operator/loop.log` + `rk-daemon` run windows filtered by workspace) and `POST /api/operator/wake` (optional `server`, writing `operator/host.wake` + signaling `HostLoop`).

## Impact

- **Backend packages modified**:
  - `app/backend/internal/operator/` (`check.go`, `brief.go`, `wake.go` [new])
  - `app/backend/internal/operatorloop/` (`host_loop.go` [new], `host_log.go` [new], `host_cursor.go` [new], `runner.go`, `exec.go`, `record.go`, `transcribe.go`, `judgment.go`, `seed.go`, `idle_recheck.go`)
  - `app/backend/internal/tmux/` (`tmux.go`, `operator_run.go`)
  - `app/backend/internal/ghhooks/` (`match.go`, `receiver.go`, `source.go`)
  - `app/backend/internal/cron/` (`seed.go`, `tick.go`)
  - `app/backend/internal/sessions/` (`operatorstate.go`)
  - `app/backend/internal/settings/` (`settings.go`)
  - `app/backend/api/` (`operator_activity.go`, `operator_wake.go`, `plans.go`, `plans_kick.go`, `router.go`)
  - `app/backend/cmd/xk/` (`serve.go`, `cron_operator_loop.go`, `plan_tick.go`, `operator_run_exec.go`, `operator_wake.go`, `operator_hooks.go`)
- **Frontend**: No breaking UI/API contract changes (`GET /api/operator/activity?server=<ws>`, `GET /api/operator/runs/{server}/{id}/brief|log`, `POST /api/operator/wake`, and `ProjectSession.operatorLastTickAt`/`operatorStale` preserve their existing wire shapes). Frontend `PLANS` sidebar & unified host drawer belong to SHL-25.
- **CLI / Demo verification**: `xk operator wake` and `xk operator run-exec` preserve existing flags and exit codes; `just test-backend` (with `-race`), `just test-demo`, and `just lint` validate all backend and CLI contracts.

## Open Questions

None — all architectural boundaries, invariants, and seams are settled by the SHL-23 brief, the Host-Level Unified Operator plan (`7ecdbd410aff`), SHL-22's shipped `state.yaml`/`CheckHost`/`pass-<ws>.lock` substrate, and HexoKit's constitution.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Single host wake door lives at `$XDG_STATE_HOME/hexokit/operator/host.wake` (`0600`, atomic `fsatomic` + sidecar `host.wake.lock`), coalescing pending triggers by workspace key (`"_rk-host"` for host-wide) while also draining any legacy `cron/<slug>.wake` files during rollout | Directly satisfies SHL-23's single host state + wake door requirement and Constitution II plain-file durability without adding an HTTP dependency to `rk-gh-hooks` or CLI verbs | S:95 R:95 A:95 D:95 |
| 2 | Certain | All headless LLM triage run windows launch on `rk-daemon/_rk-operator` (`daemon.ServerSocket`) named `run-<ws>-<short-id>` (or `run-host-<short-id>`) with `@rk_win_operator_workspace` stamped atomically alongside `@rk_win_role=operator-run`, `@rk_win_operator_run=<id>`, and `remain-on-exit off` | Explicitly required by SHL-23 brief (`rk-daemon/_rk-operator`) and follows HexoKit's `@rk_<scope>_<name>` option convention and one-invocation create+stamp invariant | S:95 R:90 A:95 D:95 |
| 3 | Certain | Remove `operatorloop.PlanTickHook` and run deterministic `PlanTick` (bound workspaces) and `autopilot.Step` (unbound workspaces with active/PR-pending attempts) in a first-class host loop phase serialized per workspace (`lockPlanTick` + `pass-<ws>.lock`), completely decoupled from in-flight LLM triage runs | Explicitly required by SHL-23 brief so in-flight LLM runs never block deterministic plan/execution progression | S:90 R:95 A:95 D:95 |
| 4 | Certain | When `xk operator run-exec` executes inside `rk-daemon/_rk-operator` targeting workspace `--server <ws>`, `launcherEnv` strips `TMUX`/`TMUX_PANE` instead of restoring `rk-daemon`'s `$TMUX`, and `formatExecHeader` suppresses the socket-mismatch warning | Prevents a headless LLM agent from accidentally addressing the `rk-daemon` tmux server via bare `tmux`/`xk` calls while every brief command already carries explicit `-L <ws>` | S:80 R:85 A:90 D:80 |
| 5 | Certain | Retire per-workspace `run: operator-loop` cron seeding in `serve.go` and sweep legacy per-workspace `run: operator-loop` entries from `cron/<ws>.yaml`, leaving `cron.Tick` exclusively for user/agent cron entries | Directly implements SHL-23's refactor from N per-workspace cron entries into one host-level loop without disturbing user cron schedules or unmuted fab rollbacks | S:85 R:80 A:85 D:75 |
| 6 | Certain | Narrow workspace-scoped briefs (`RenderBrief`) strictly exclude host-wide watches (`workspace: ""`) from workspace briefs and render host-wide watches in dedicated `_rk-host` briefs, citing canonical `tab_url` (`<CanonicalOrigin>/<server>/<N>` / `<server>/@N` fallback) on affected pane items and `What changed` | Directly fulfills SHL-23's narrow workspace-scoped briefs citing canonical tab URLs while preserving `RenderBrief`'s pure deterministic contract | S:85 R:85 A:85 D:80 |
| 7 | Certain | Add `--triage-only` flag to hidden `xk operator run-exec` for host-loop-launched triage windows (skipping redundant in-window `autopilot.Step` while still rendering fresh brief from `state.yaml`), preserving default standalone `run-exec` behavior for existing CLI demos (`gig-run-stream.demo`) and tests | Avoids double-executing `autopilot.Step` or contending on `pass-<ws>.lock` during triage while preserving 100% backwards compatibility on existing CLI tests and demos | S:75 R:85 A:85 D:75 |
| 8 | Confident | Host-wide concurrency cap defaults to `3` (`DefaultMaxConcurrentRuns = 3`) and is exposed as a `live: true` `operator.max_concurrent_runs` setting (`1..16`) in `internal/settings` | Matches SHL-23 brief ("host-wide concurrency cap e.g. 3") and Constitution IV/VII (every key has a working default in the single settings registry) | S:80 R:85 A:80 D:70 |
| 9 | Confident | When `CheckHost` yields judgment deltas for more workspaces than remaining host concurrency slots, overflow workspaces persist a durable `queued: true` run `Record` on disk (skipped by `Transcribe`) and launch oldest-first as slots open | Prevents consumed check edges from being lost when host concurrency is full and survives daemon restarts per Constitution II without adding a separate queue file | S:75 R:75 A:85 D:70 |
| 10 | Confident | Host loop appends its durable fire/run outcomes to `$XDG_STATE_HOME/hexokit/operator/loop.log` (single writer under `host-loop.lock`, capped at 500 JSON lines with `server` field), feeding the host backoff ladder, `GET /api/operator/activity?server=<ws>` (with legacy `cron/<ws>.log` fallback), and `sessions.operatorLoopLiveness` | Preserves single-writer Constitution II durability, avoids per-workspace cron log sprawl, and maintains seamless Activity UI compatibility ahead of SHL-25 | S:75 R:75 A:85 D:70 |
| 11 | Confident | `HostLoop` polls `operator/host.wake` via lightweight `os.Stat` every 2s (plus an in-process wake channel for HTTP routes), runs deterministic `PlanTick`/step passes every 30s, and runs `CheckHost` on the 3m→24m host backoff ladder, idle-floor crossings, 60s-debounced agent-state wakes, or `host.wake` triggers — gated by `settings.Load().CronTicker` | Delivers near-instant webhook/CLI wakes without adding HTTP dependencies to `rk-gh-hooks` or `xk operator wake`, while honoring the existing `cron_ticker` kill switch | S:75 R:80 A:80 D:70 |

11 assumptions (7 certain, 4 confident, 0 tentative, 0 unresolved).
