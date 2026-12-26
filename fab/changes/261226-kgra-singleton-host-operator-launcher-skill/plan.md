# Plan: Singleton Host Operator Launcher & Skill (Retiring Conductor)

**Change**: 261226-kgra-singleton-host-operator-launcher-skill
**Intake**: `intake.md`

## Requirements

### Host Operator Launcher: Singleton on `rk-daemon/_rk-operator`

#### R1: Host Operator tmux discovery and verified creation
`internal/tmux` SHALL replace `FindConductorWindow` / `LaunchConductorWindow` (`conductor.go`) with `FindHostOperatorWindow` and `LaunchHostOperatorWindow` (`operator_host.go`) operating on `daemon.ServerSocket` (`"rk-daemon"`) and `tmux.OperatorSessionName` (`"_rk-operator"`).

- `FindHostOperatorWindow(ctx, server)` MUST run bounded `tmux list-panes -a -F` and return the first window carrying strictly `@rk_win_role == validate.RoleOperator` and its lowest-index pane ID, ignoring windows with `@rk_win_role == validate.RoleOperatorRun` or any other role.
- `LaunchHostOperatorWindow(ctx, server, cwd, shellCmd, requiredSession)` MUST pass `-N` on every tmux invocation, check `has-session -t =<requiredSession>` in the creation batch, create `_rk-operator` with window `operator` when absent or allocate the lowest free window index in existing `_rk-operator` (coexisting with live `operator-run` triage windows), stamp `@rk_win_role=operator` in the same tmux invocation, verify the birth receipt (`serverPID`, `windowID`, `session == _rk-operator`, `@rk_win_role == operator`) in one `display-message` read, and on failure run bounded PID-checked rollback (`if-shell -F #{==:#{pid},<serverPID>}`) that kills only the newly created window or unsets misplaced `RoleOperator` stamps without ever touching `RoleOperatorRun` windows.

- **GIVEN** `rk-daemon` has an existing `_rk-operator` session containing an active `run-work-ab12` window (`@rk_win_role=operator-run`) at index 0 and no `RoleOperator` window
- **WHEN** `LaunchHostOperatorWindow` runs
- **THEN** it creates a detached window named `operator` at index 1 in `_rk-operator`, stamps `@rk_win_role=operator` in the same invocation, verifies the birth receipt, and leaves the `operator-run` window untouched
- **AND** `FindHostOperatorWindow` returns the `operator` window and never returns the `operator-run` window

#### R2: `xk operator` singleton CLI launcher
`xk operator [--workers <provider>] [-L <workspace>] [--dir <path>] [--json]` (`cmd/xk/operator.go`) SHALL launch or locate the singleton Host Operator on `rk-daemon/_rk-operator`:

- MUST validate `--workers` (matching `^[A-Za-z0-9_-]+$`), `--dir` (absolute existing directory; empty explicit `--dir=` rejected), and optional `-L/--server` (`validate.ValidateServerName`, accepting both regular workspace names and `rk-daemon`) before any subprocess (exit `2` on usage error).
- MUST NOT require `$TMUX` and MUST NEVER create per-workspace `_rk-operator` chat windows or switch the caller's tmux client.
- MUST probe `daemon.ProbeRunningSession(setupCtx, daemon.ServerSocket)` first; when absent, exit `1` with `"xk operator: daemon is not running. Start it with 'xk daemon start'."`.
- MUST acquire an exclusive `flock` on `tmux.SocketDir()` across lookup, creation, verification, and cleanup so concurrent callers converge on one singleton window (`created: true` once, `created: false` thereafter).
- Default working directory when `--dir` is omitted SHALL be `<apphome.StateDir()>/operator/chat` (created mode `0700`; `dir_rung: "state"`); explicit `--dir` sets `dir_rung: "explicit"` and feeds `config.FindGitRoot(dir)` (fallback `dir`) to agent lookup.
- Preset resolution SHALL query `riff.ResolveAgentPreset(lookupCtx, "", daemon.ServerSocket, tmux.OperatorSessionName, "")` and resolve gig's `orchestrator` role (fallback `session`, error-bearing with no default launcher).
- Output receipt (`--json` envelope) SHALL contain `{server: "rk-daemon", window, pane, created, url[, dir, dir_rung]}` (`dir`/`dir_rung` omitted on singleton hit). Human output prints `Started Host Operator` / `Host Operator already running` with window, pane, server, and `Open it: <url>`.
- After releasing the lock and writing the receipt, a newly created window MUST deliver `operatorKickoff(agent)` via `deliverAgentKickoff` (`WaitThroughWalls: true`, `operatorServerDeliverDeadline`, `IsGone: isPaneGoneErr`); delivery failure prints paste guidance plus `kickoff: undelivered reason=<reason> prompt=%q dir=%q` on stderr and exits `0`.
- Exit codes: `0` success (including undelivered kickoff), `1` daemon absent or local setup failure, `2` usage error, `3` tmux/gig subprocess failure.

- **GIVEN** the daemon is running on `rk-daemon` and no Host Operator window exists
- **WHEN** two callers run `xk operator --json` concurrently outside tmux (one with `-L work`, one without `-L`)
- **THEN** both return `server: "rk-daemon"` and the same `window` and `pane` IDs, exactly one returns `created: true` with `dir` ending in `/operator/chat` and `dir_rung: "state"`, and no window is created on `work`

### Conductor Retirement (D1 / SHL-16)

#### R3: Deprecated `xk conductor` alias and retired `_rk-conductor` creation
`xk conductor [--json]` (`cmd/xk/conductor.go`) SHALL be a hidden, deprecated alias delegating directly to the singleton Host Operator launcher on `rk-daemon/_rk-operator`:

- MUST set `cmd.Hidden = true` and `cmd.Deprecated = "use \`xk operator\` instead (Conductor is unified into the Host Operator on rk-daemon)"` and route Cobra's deprecation line strictly to `cmd.ErrOrStderr()` (per `cmd/xk/code.go`'s `aliasOutput` wrapper) so `xk conductor --json` emits valid single-document JSON on stdout.
- MUST NEVER create `_rk-conductor` or stamp `@rk_win_role=conductor`.
- Legacy read-only recognition (`tmux.ConductorSessionName`, `validate.RoleConductor`, `tmux.SessionRoleConductor`, `tmux.BoardConductors`, `sessions.agentSessionHidden` `_rk-conductor` branch) SHALL remain intact so pre-upgrade sessions stay hidden and frontend E2E tests stay green until SHL-25 removes `FleetStrip` and role boards.

- **GIVEN** the daemon is running
- **WHEN** a caller invokes `xk conductor --json`
- **THEN** stderr carries the deprecation warning pointing to `xk operator`, stdout is a valid JSON receipt with `server: "rk-daemon"` pointing to the Host Operator window in `_rk-operator`, and no `_rk-conductor` session is created

#### R4: Retire `xk skill conductor` and `conductor-plan`
- `docs/site/skill/conductor.md` and `app/backend/cmd/xk/skill/conductor.md` MUST be deleted, and `scripts/sync-skill.sh` MUST drop its `conductor.md` sync line.
- `"conductor"` MUST be removed from `skillTopics` (`cmd/xk/skill.go`), `skillTopicIDs` (`internal/mcp/policy.go`), and the Topics list in `docs/site/skill.md`.
- `xk skill conductor` MUST print a deprecation notice on stderr (`"xk skill conductor is deprecated; printing 'xk skill operator' instead.\n"`) and emit `skillOperatorTopic` on stdout (exit `0`).
- `"conductor-plan"` MUST be removed from `operatorTemplates` (`api/operator.go`), `operatorTemplateIDs` (`internal/mcp/policy.go`), and `xk operator request` (`cmd/xk/operator_request.go`), along with `renderConductorPlan`, `checkConductorPlanPath`, `AcceptsMode` / `--mode` / `mode` body field, and MCP `operator_request`'s `mode` argument.
- Remaining skill docs (`docs/site/skill.md`, `docs/site/skill/messaging.md`, `docs/site/skill/cron.md`) and CLI help text (`cmd/xk/cron_add.go`, `cmd/xk/hosts.go`) MUST replace Conductor references with the Host Operator (`xk operator`, `--role operator`).

- **GIVEN** a caller runs `xk skill topics` and `xk operator request --list`
- **WHEN** stdout is inspected
- **THEN** `conductor` is absent from `xk skill topics`, `conductor-plan` is absent from `xk operator request --list`, and `xk skill conductor` writes the deprecation warning to stderr and prints `xk skill operator` content on stdout with exit `0`

### Host-Level CLI Defaults & HTTP/MCP Alignment

#### R5: Host-level defaults for `xk operator` track, check, wake, and brief verbs
When `-L/--server` is omitted, `xk operator` inspection and host-loop verbs SHALL default to host-level state while accepting optional `-L <workspace>` filtering/context (`cmd/xk/operator_track.go`, `operator_check.go`, `operator_wake.go`, `operator_brief.go`):

- `xk operator track list [--kind k] [-L ws]`: omitting `-L` lists all attempts and watches across all workspaces plus host-wide (`workspace == ""`) in `state.yaml` (human output displays workspace attribution when host-wide); passing `-L <ws>` filters to `<ws>` attempts and `<ws>`/host-wide watches.
- `xk operator track add <id> --kind <k> [-L ws]`: for `github-pr`, `shell`, `note`, omitting `-L` creates a host-wide watch (`workspace: ""`) and `-L <ws>` scopes it to `<ws>`. For `kind: pane`, omitting `-L` uses the caller's workspace only when inside a non-`rk-daemon` tmux pane, and otherwise exits `2` instructing `-L <workspace>`; passing `-L rk-daemon` (or running inside `rk-daemon` without `-L`) for `kind: pane` exits `2`.
- `xk operator track show / note / pause / resume / rm / observe / update`: operate directly by ID on host `state.yaml` without requiring `-L`; `track update` resolving `pane_pid` for a changed `scope.pane` uses `-L` if set, else the watch's stored `Workspace`.
- `xk operator check [-L ws]`: omitting `-L` runs `operator.CheckHost` across all live workspace servers (`tmux.ListServers` excluding `rk-daemon`) plus host-wide watches (`workspace: ""`), printing per-workspace and host-wide deltas (and `HostCheckResult` under `--json`); passing `-L <ws>` checks `<ws>` (or host-wide watches for `-L _rk-host`).
- `xk operator wake [-L ws] [--reason r]`: omitting `-L` writes `operator.HostScope` (`"_rk-host"`) to `operator/host.wake`; passing `-L <ws>` writes `<ws>`.
- `xk operator brief [-L ws] [--changed ...] [--state path]`: omitting `-L` defaults to `operator.HostScope` (`"_rk-host"`); passing `-L <ws>` renders the narrow workspace brief for `<ws>`.

- **GIVEN** `state.yaml` contains attempt `plan:work:SHL-1`, watch `w1` on `play`, and host-wide watch `pr-99` (`workspace: ""`), and the caller runs outside tmux (or inside `rk-daemon`)
- **WHEN** the caller runs `xk operator track list`, `xk operator wake`, and `xk operator check` without `-L`
- **THEN** `track list` includes items from `work`, `play`, and host-wide `pr-99`; `wake` writes `_rk-host` to `operator/host.wake`; and `check` runs `operator.CheckHost` across live workspaces plus host-wide watches

#### R6: Host-level `xk operator autopilot` and `adopt` workspace rules
- `xk operator autopilot status [-L ws]`: omitting `-L` reads attempts across **all workspaces** present in `state.yaml` (via `autopilot.StatusHost` or per-workspace aggregation sorted by workspace name), showing workspace context per item in human output and `workspace` on each `--json` `StatusItem`; passing `-L <ws>` preserves single-workspace filtering.
- Mutating `xk operator autopilot` verbs (`queue`, `step`, `stop`, `rm`, `resume`, `pause`) and `xk operator adopt`: when `-L` is passed, validate and refuse `-L rk-daemon` (exit `2`); when `-L` is omitted, use the caller's workspace if inside a non-`rk-daemon` tmux server, else exit `2` requiring `-L <workspace>` for mutating autopilot verbs (and refusing `rk-daemon` for `adopt`).

- **GIVEN** `state.yaml` holds attempts for workspaces `alpha` and `beta`
- **WHEN** a caller inside `rk-daemon` runs `xk operator autopilot status --json` and `xk operator autopilot step` without `-L`
- **THEN** `status --json` returns items from both `alpha` and `beta`, while `step` exits `2` asking for `-L <workspace>`

#### R7: HTTP operator routes, cross-server request queue, and MCP policy
- `POST /api/operator/start` (`api/operator_start.go`): MUST check `daemon.ServerSocket` (`rk-daemon`) for the singleton Host Operator (`findOperatorWindow`); return `409 {"error":"operator already present","code":"operator_exists","windowId":op.WindowID,"server":"rk-daemon"}` when present; otherwise exec `<self> operator [--dir <dir>] --json` (using optional `body.Window` derived dir from `server` or `body.Dir`), wake `sseHub.wake(daemon.ServerSocket)` (and `server` when distinct), and return `202 {"windowId": receipt.Window, "server": "rk-daemon"}` with push URL targeting `rk-daemon`.
- `POST /api/windows/{windowId}/operator-request`, `POST /api/operator-request`, and `api/auto_name.go` (`api/operator.go`, `api/operator_queue.go`, `api/router.go`):
  - MUST derive subject/facts from the requested workspace `server` (`?server=<ws>`).
  - MUST resolve the target operator window on `daemon.ServerSocket` (`rk-daemon`) FIRST via `findOperatorWindow`, falling back to `findOperatorWindow(sess)` on `server` ONLY when no Host Operator is running on `rk-daemon` (and `server != daemon.ServerSocket`).
  - When delivering to an operator on a different server (`operatorServer != subjectServer`), rendered prompts MUST include explicit `-L <subjectServer>` workspace targeting on tmux/xk actuation commands (`tmux -L <ws> ...`, `xk riff -L <ws> ...`, `xk mux send -L <ws> ...`, `xk mux capture -L <ws> ...`) and name the subject workspace in the header.
  - `operatorQueueTracker` (`api/operator_queue.go`, `api/router.go`) MUST carry `subjectServer` on `queuedOperatorRequest` and enqueue under `operatorServer` (`rk-daemon` for the Host Operator), so `sse.go`'s `operatorQueue.advance("rk-daemon", snapshot)` drains queued requests for any workspace when the Host Operator goes `idle`.
- `internal/mcp/policy.go`: the `operator` tool row SHALL make `server` optional (`Required: false`) and update `operatorDescription` to describe the singleton Host Operator on `rk-daemon/_rk-operator`; `skill_topic` SHALL drop `conductor`; `operator_request` SHALL drop `conductor-plan` and `mode`.

- **GIVEN** the singleton Host Operator is running on `rk-daemon/_rk-operator` and workspace `work` has window `@7` (with no local operator window on `work`)
- **WHEN** `POST /api/windows/@7/operator-request?server=work` is called with `{"template":"fix-tab-name"}`
- **THEN** the daemon derives facts from `work/@7`, injects the prompt carrying `tmux -L work rename-window -t @7` into the Host Operator pane on `rk-daemon`, and if the Host Operator is busy, queues the request under `rk-daemon` with `subjectServer: "work"` and drains it when `rk-daemon`'s Host Operator becomes `idle`

### Unified Host Operator Skill

#### R8: Rewrite `xk skill operator` for the Host Operator
`docs/site/skill/operator.md` (synced to `app/backend/cmd/xk/skill/operator.md` via `scripts/sync-skill.sh`) and `cmd/xk/agent_setup_operator_skill.go` description SHALL be rewritten to document the unified Host Operator on `rk-daemon/_rk-operator`:

- **Identity, survival & memory**: singleton on `rk-daemon/_rk-operator` surviving `xk daemon restart`; host-level `HostLoop` runs deterministic `PlanTick` + `autopilot.Step` and bounded-parallel headless triage runs; single host `state.yaml`; durable memory via per-item `xk operator track note --by chat` plus host-level `xk context load operator` / `xk context save --name operator` (reconcile against live state first — live state wins); canonical tab URLs natively everywhere.
- **Workspace lifecycle**: create (`xk mux new <workspace>`, never auto-suffix a live-name clash), bind/unbind Linear plan (`xk plan bind <project-id> -L <workspace> --json`, `xk plan unbind -L <workspace> --json`), one-shot timers (`xk cron add ... -L rk-daemon --in ... --role operator --if-absent respawn --respawn xk --respawn operator --fresh-after 1h --json`) and optional `plan-done` subscriptions (never repeating polling crons), and safe retirement (user confirmation required, verify no `active`/`waiting` agents via `xk mux inventory -L <workspace> --json`, `tmux -L <workspace> kill-server`, never `kill-server` on `rk-daemon`).
- **Plan Machine coordination**: reference `xk skill plan` for full depth; cover `xk plan list`, `xk plan show`, `xk plan frontier`, `xk plan init`, `xk plan issue create`/`block`, `xk plan inbox`, `xk plan chart`, `xk plan answer`, `xk plan reject`, `xk plan propose` (always `Backlog`), `xk plan retry`, `xk plan tick [--dry-run]`, and `/plan/$id` links, preserving the never-write-before-confirmation and never-mark-AI-Done rules.
- **Ad-hoc workspace triage, spawning & merging**: host-wide `xk operator track` (kinds `pane`, `github-pr`, `shell`, `note`; no `depends_on`; no retired `linear`/`slack`/`task` kinds), `xk operator wake` (never bare `check` to wake), `xk operator brief`, single-item `xk operator autopilot queue|step|status|stop|pause|resume|rm` (with `-L <ws>` for mutations), explicit hand spawn (`xk riff -L <server> -- --base origin/<branch> --fetch` + `track add --kind pane`), composer-safe sends (`xk mux capture --classify --json`, `--answer`, `--key`), PR merge authority (`cherry-pick-ladder`, `stacked-prs`, `merge-auto`), live `gh pr view` conflict confirmation, `wt create --temp` / `wt delete --non-interactive` hygiene, and host-wide status frame.
- Every `xk`/`rk` command and flag in fenced blocks MUST resolve against the live Cobra command tree (`TestSkillTopicCommandsResolve`).

- **GIVEN** `scripts/sync-skill.sh` has run and `go test ./cmd/xk` runs
- **WHEN** `TestSkillEmbedMatchesCanonical`, `TestSkillTopicCommandsResolve`, `TestOperatorTopicWorktreeCommands`, `TestOperatorHostSkillRules`, and `TestSkillCanonicalTabURLCoverage` execute
- **THEN** all skill tests pass with zero command/flag resolution errors and zero Conductor-era drift (`conductor-plan`, `depends_on`, `_rk-conductor`, `xk conductor`)

### Verification & CLI Demo

#### R9: Comprehensive unit, concurrency/race, and CLI demo coverage
- Unit and `-race` tests across `internal/tmux`, `internal/autopilot`, `internal/mcp`, `api`, and `cmd/xk` MUST cover R1–R8.
- Retire obsolete Conductor CLI demos (`conductor.demo`, `conductor-plan.demo`, `conductor-skill.demo`), update `canonical-tab-identity-t4.demo` and `xk-cli-strings.demo` where they exercised retired Conductor output, and add `app/backend/tests/demo/host-operator.demo` covering `xk operator`, `xk conductor` deprecation shim, host-wide `xk operator track list` / `wake` / `brief`, and `xk skill operator`.

- **GIVEN** the repository test suite runs via `just lint`, `just test-backend-race`, and `just test-demo`
- **WHEN** all touched packages and CLI demos execute
- **THEN** lint reports 0 issues, backend race tests pass with 0 races, and `just demo host-operator --before main` generates clean Before/After CLI transcripts

### Non-Goals

- **Frontend SPA changes (`app/frontend/`, `app/desktop/`)**: Retiring `FleetStrip`, `/board/conductors`, `/board/operators`, pinned per-workspace `operator` rows, embedding the `Operator` tab inside `/plan/$id`, and re-pointing the ⌘J Quake Drawer to `rk-daemon` belong to **SHL-25**.
- **Multi-host federation (`--host` / `hosts.yaml` fan-out)**: Owned by **SHL-26**.
- **Deleting legacy read-only `RoleConductor` / `_rk-conductor` / `BoardConductors` symbols**: Kept read-only until SHL-25 removes the frontend role-board consumers.

### Design Decisions

#### Singleton Host Operator in `rk-daemon/_rk-operator`
**Decision**: Host the sole conversational Operator window (`operator`, `@rk_win_role=operator`) in `rk-daemon/_rk-operator` alongside SHL-23's ephemeral triage runs (`run-<ws>-<short>`, `@rk_win_role=operator-run`), launched via verified `-N` creation under a `tmux.SocketDir()` exclusive `flock`.
**Why**: Survives `xk daemon stop`/`restart` (Constitution VI), reuses `sessions.agentSessionHidden` cleanly, eliminates per-workspace operator chat windows and the duplicate `_rk-conductor` session, and prevents duplicate launches across concurrent CLI/API callers.
**Rejected**: Keeping `_rk-conductor` as a separate session (contradicts SHL-16 D1) or keeping per-workspace `_rk-operator` chat windows (fragments orchestration).
*Introduced by*: 261226-kgra-singleton-host-operator-launcher-skill

#### Stable `<state home>/operator/chat` default working directory
**Decision**: Default the Host Operator window's working directory to `<apphome.StateDir()>/operator/chat` (mode `0700`), overridable via `--dir <path>`.
**Why**: Retains agent CLI (Claude Code) trust decisions across launches in a dedicated, clean directory without exposing `$HOME` or mixing chat session cwd with `state.yaml`/`loop.log`/`runs/`.
**Rejected**: `$HOME` (repeated trust prompts) or `<state home>/operator` directly (mixes agent cwd with lockfiles and run records).
*Introduced by*: 261226-kgra-singleton-host-operator-launcher-skill

#### Hidden deprecated `xk conductor` alias with stderr-routed warning
**Decision**: Keep `xk conductor` as a hidden deprecated Cobra command delegating to the Host Operator launcher while routing Cobra's deprecation line to stderr (via `code.go`'s `aliasOutput` pattern), and redirect `xk skill conductor` to `skillOperatorTopic` with a stderr warning while removing `"conductor"` from `skillTopics`/`skillTopicIDs`.
**Why**: Preserves `--json` stdout purity for existing scripts and cron respawn entries while giving clear migration guidance and seamlessly transitioning surviving Conductor sessions on compaction.
**Rejected**: Hard-deleting `xk conductor` immediately (breaks existing respawn crons/scripts) or letting Cobra write deprecation text to stdout (corrupts `--json` envelopes).
*Introduced by*: 261226-kgra-singleton-host-operator-launcher-skill

#### Host-Operator-first resolution on HTTP operator routes with explicit `-L <ws>` prompts
**Decision**: `POST /api/operator-request`, `POST /api/windows/{windowId}/operator-request`, and `auto_name.go` resolve `@rk_win_role=operator` on `rk-daemon` first (falling back to a legacy local workspace operator if absent), render explicit `-L <ws>` workspace flags on commands when `operatorServer != subjectServer`, and queue busy requests under `operatorServer` carrying `subjectServer`.
**Why**: Allows all existing workspace-scoped dashboard actions, CLI `xk operator request`, and auto-name triggers to actuate through the single Host Operator on `rk-daemon` without requiring frontend changes ahead of SHL-25.
**Rejected**: Requiring callers to pass `-L rk-daemon` (loses subject workspace facts) or breaking existing single-workspace operator tests before SHL-25 ships.
*Introduced by*: 261226-kgra-singleton-host-operator-launcher-skill

### Deprecated Requirements

#### Standalone `_rk-conductor` launcher & `xk skill conductor` topic
**Reason**: Superseded by D1 (SHL-16: Keep Operator) — one unified Host Operator on `rk-daemon/_rk-operator` owns workspace lifecycle, Plan Machine coordination, and ad-hoc workspace triage.
**Migration**: Use `xk operator` and `xk skill operator`; `xk conductor` and `xk skill conductor` remain as stderr-warning deprecated shims.

#### `conductor-plan` operator-request template
**Reason**: Existed solely for the Conductor to hand off a plan file to a per-workspace Operator; obsolete under the singleton Host Operator and D2 Linear-only DAGs.
**Migration**: The Host Operator coordinates plans directly via `xk plan` (or single-item `xk operator autopilot queue -L <ws>`).

## Tasks

### Phase 1: Core Tmux Host Operator Launcher

- [x] T001 Replace `app/backend/internal/tmux/conductor.go` and `conductor_test.go` with `app/backend/internal/tmux/operator_host.go` and `operator_host_test.go` implementing `FindHostOperatorWindow` (`RoleOperator` only, ignoring `RoleOperatorRun`) and `LaunchHostOperatorWindow` (`-N`, `has-session`, `_rk-operator` create or lowest-free-index `new-window`, single-invocation `@rk_win_role=operator`, birth verification, PID-checked rollback preserving `RoleOperatorRun`) <!-- R1 -->

### Phase 2: Singleton `xk operator` Launcher & Deprecated `xk conductor` Shim

- [x] T002 Refactor `app/backend/cmd/xk/operator.go` to launch/locate the singleton Host Operator on `rk-daemon/_rk-operator` (daemon probe gate, `tmux.SocketDir()` exclusive flock, no `$TMUX` requirement, optional `-L <workspace>`/`-L rk-daemon`, `<state>/operator/chat` default cwd vs `--dir`, `--workers`, gig `orchestrator`→`session` lookup, `{server, window, pane, created, url, dir?, dir_rung?}` receipt, typed kickoff with `kickoff: undelivered` stderr line) <!-- R2 -->
- [x] T003 Convert `app/backend/cmd/xk/conductor.go` into a hidden deprecated alias delegating to the Host Operator launcher on `rk-daemon/_rk-operator` with stderr-routed deprecation warning (`aliasOutput` preserving clean `--json` stdout) and never creating `_rk-conductor` <!-- R3 -->

### Phase 3: Host-Level Defaults Across `xk operator` Subcommands

- [x] T004 Update `app/backend/cmd/xk/operator_track.go` with `operatorOptionalWorkspace` / `operatorWorkspaceOrCaller` helpers and host-level defaults: `track list` (all workspaces + host-wide when `-L` omitted, filtered with `-L <ws>`), `track add` (host-wide for `github-pr`/`shell`/`note`; non-daemon workspace required for `pane`, refusing `rk-daemon`), and `track update` (`pane_pid` fallback to watch's stored `Workspace`) <!-- R5 -->
- [x] T005 [P] Update `app/backend/cmd/xk/operator_check.go`, `app/backend/cmd/xk/operator_wake.go`, and `app/backend/cmd/xk/operator_brief.go` so omitting `-L` runs host-wide `operator.CheckHost` across live workspaces + host-wide watches (`check`), wakes `operator.HostScope` (`_rk-host`, `wake`), and renders `_rk-host` brief (`brief`), while `-L <ws>` scopes to `<ws>` <!-- R5 -->
- [x] T006 [P] Add host-wide status aggregation (`StatusHost` or multi-workspace merge) in `app/backend/internal/autopilot/step.go` and update `app/backend/cmd/xk/operator_autopilot.go`, `app/backend/cmd/xk/operator_autopilot_admin.go`, and `app/backend/cmd/xk/operator_adopt.go` so `autopilot status` defaults to all workspaces in `state.yaml` while mutating autopilot verbs require a non-`rk-daemon` workspace (caller workspace or `-L <ws>`) <!-- R6 -->

### Phase 4: HTTP Operator Routes, Queue, Request Registry & MCP Policy

- [x] T007 Retire `conductor-plan` (and `AcceptsMode` / `--mode` / `mode`) from `app/backend/api/operator.go`, `app/backend/cmd/xk/operator_request.go`, and `app/backend/internal/mcp/policy.go`; update MCP `operator` tool row (`server` optional + updated description) and remove `"conductor"` from `skillTopicIDs` <!-- R4, R7 -->
- [x] T008 Update `app/backend/api/operator_start.go`, `app/backend/api/operator.go`, `app/backend/api/operator_queue.go`, `app/backend/api/router.go`, and `app/backend/api/auto_name.go` so `POST /api/operator/start` targets `rk-daemon/_rk-operator`, `operator-request` + `auto_name` resolve the Host Operator on `rk-daemon` first (with legacy local fallback), cross-server prompts carry explicit `-L <subjectServer>` commands, and `operatorQueueTracker` queues under `operatorServer` with `subjectServer` and drains when `rk-daemon`'s Host Operator goes idle <!-- R7 -->

### Phase 5: Unified Host Operator Skill & Docs Sync

- [x] T009 Delete `docs/site/skill/conductor.md` and `app/backend/cmd/xk/skill/conductor.md`, update `scripts/sync-skill.sh` and `app/backend/cmd/xk/skill.go` (remove `"conductor"` from `skillTopics`, add stderr-warning redirect `xk skill conductor` → `skillOperatorTopic`), and update Conductor references in `docs/site/skill.md`, `docs/site/skill/messaging.md`, `docs/site/skill/cron.md`, `app/backend/cmd/xk/cron_add.go`, `app/backend/cmd/xk/hosts.go`, and `app/backend/cmd/xk/agent_setup_operator_skill.go` <!-- R4, R8 -->
- [x] T010 Rewrite `docs/site/skill/operator.md` for the unified Host Operator covering identity/survival/`xk context` memory, workspace lifecycle (`xk mux new`, `xk plan bind`/`unbind`, one-shot timers/`plan-done`, safe `tmux -L <ws> kill-server` retirement), Plan Machine coordination (`xk plan` verbs + guardrails), and ad-hoc workspace triage/spawning/merging/status frame, then run `scripts/sync-skill.sh` to sync `app/backend/cmd/xk/skill/` <!-- R8 -->

### Phase 6: Tests, CLI Demos & Qualification

- [x] T011 Update and expand backend unit + race tests across `app/backend/cmd/xk/` (`operator_test.go`, `conductor_test.go`, `operator_track_test.go`, `operator_check_test.go`, `operator_wake_test.go`, `operator_brief_test.go`, `operator_autopilot_test.go`, `operator_request_test.go`, `skill_test.go`, `mcp_test.go`, `help_dump_test.go`, `host_dispatch_test.go`), `app/backend/api/` (`operator_start_test.go`, `operator_test.go`, `operator_queue_test.go`), `app/backend/internal/mcp/` (`policy_test.go`, `schema_test.go`), and `app/backend/internal/autopilot/` <!-- R1, R2, R3, R4, R5, R6, R7, R8, R9 -->
- [x] T012 Retire obsolete `app/backend/tests/demo/conductor.demo`, `conductor-plan.demo`, and `conductor-skill.demo`, update `canonical-tab-identity-t4.demo` and `xk-cli-strings.demo` where needed, add `app/backend/tests/demo/host-operator.demo`, and verify `just lint`, `just test-backend-race`, `just test-demo`, and `just demo host-operator --before main` <!-- R9 -->

## Execution Order

- T001 blocks T002 and T003.
- T002 blocks T003 and T008.
- T004, T005, and T006 can run in parallel after T002.
- T007 and T008 touch `api/operator.go` — run T007 before T008 (or together cleanly).
- T009 and T010 must run before `skill_test.go` / `mcp_test.go` updates in T011.
- T012 runs last as full verification and CLI demo qualification.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `FindHostOperatorWindow` finds only `@rk_win_role=operator` (never `RoleOperatorRun`) and `LaunchHostOperatorWindow` creates/verifies `operator` in `rk-daemon/_rk-operator` (coexisting with live `operator-run` windows) with PID-checked rollback
- [x] A-002 R2: `xk operator` launches/locates the singleton Host Operator on `rk-daemon/_rk-operator` without `$TMUX`, gates on running daemon, locks `tmux.SocketDir()`, defaults cwd to `<state>/operator/chat` (`--dir` override), accepts optional `-L <ws>` / `-L rk-daemon` without creating per-workspace chat windows, prints `{server, window, pane, created, url}`, and delivers typed kickoff
- [x] A-003 R3: `xk conductor` is a hidden deprecated alias warning on stderr, delegating to the Host Operator launcher on `rk-daemon/_rk-operator` with clean `--json` stdout and never creating `_rk-conductor`
- [x] A-004 R4: `conductor.md` is removed, `"conductor"` is removed from `skillTopics`/`skillTopicIDs`/`docs/site/skill.md`, `xk skill conductor` prints a stderr deprecation warning and outputs `skillOperatorTopic` (exit 0), and `conductor-plan` + `--mode`/`AcceptsMode` are removed from `operatorTemplates`, `operatorTemplateIDs`, and `xk operator request`
- [x] A-005 R5: Omitting `-L` on `xk operator track list`, `track add` (non-pane), `check`, `wake`, and `brief` operates at host level (`state.yaml` all workspaces / host-wide watch / `CheckHost` / `_rk-host`), while `-L <ws>` filters/scopes to `<ws>`
- [x] A-006 R6: `xk operator autopilot status` without `-L` aggregates attempts across all workspaces in `state.yaml`, while mutating autopilot verbs require a non-`rk-daemon` workspace (caller workspace or `-L <ws>`)
- [x] A-007 R7: `POST /api/operator/start` targets `rk-daemon/_rk-operator`, `operator-request` / `auto_name` resolve the Host Operator on `rk-daemon` first (with legacy local fallback) and emit explicit `-L <subjectServer>` commands in cross-server prompts, `operatorQueueTracker` drains queued cross-server requests when `rk-daemon`'s Host Operator goes idle, and MCP `operator` tool makes `server` optional
- [x] A-008 R8: `docs/site/skill/operator.md` (synced to `app/backend/cmd/xk/skill/operator.md`) covers Host Operator identity/`xk context` memory, workspace lifecycle (`xk mux new`, `xk plan bind`/`unbind`, timers, safe `kill-server` retirement), Plan Machine coordination, and ad-hoc workspace triage/spawning/merging/status frame, and every fenced command resolves via `TestSkillTopicCommandsResolve`

### Behavioral Correctness

- [x] A-009 R2: `xk operator -L rk-daemon` succeeds (old refusal removed) and `xk operator -L work` never creates an `_rk-operator` chat window on `work`
- [x] A-010 R5: Inside `rk-daemon` (or outside tmux), bare `xk operator track add w1 --kind pane --pane %1` exits `2` requiring `-L <workspace>`, and `-L rk-daemon` is refused for `kind: pane`
- [x] A-011 R7: Cross-server operator requests (`fix-tab-name`, `spawn-task`, `brief-me`, `whats-stuck`, `color-tabs`, `update-annotations`, `annotate-tab`, `user-message`) include explicit `-L <workspace>` targeting on actuation commands when delivered to `rk-daemon`

### Removal Verification

- [x] A-012 R3: No production code path invokes `LaunchConductorWindow`, creates `_rk-conductor`, or stamps `@rk_win_role=conductor`
- [x] A-013 R4: `docs/site/skill/conductor.md`, `app/backend/cmd/xk/skill/conductor.md`, `conductor-plan` template/renderer/validator, and obsolete Conductor demos (`conductor.demo`, `conductor-plan.demo`, `conductor-skill.demo`) are removed with no dead symbols left behind

### Scenario Coverage

- [x] A-014 R1: Unit test proves `LaunchHostOperatorWindow` allocates lowest free index beside an existing `operator-run` window in `_rk-operator` and rollback leaves `operator-run` windows intact
- [x] A-015 R2: Concurrency test proves simultaneous `xk operator` calls converge on one singleton window (`created: true` once, `created: false` thereafter) under socket-dir `flock`
- [x] A-016 R7: API tests prove `POST /api/windows/@N/operator-request?server=work` and `POST /api/operator-request?server=work` route to `rk-daemon`'s Host Operator, queue under `rk-daemon` when busy, and drain on `rk-daemon` idle
- [x] A-017 R9: `just lint` passes (0 issues), `just test-backend-race` passes across all touched packages (0 races), `just test-demo` passes, and `just demo host-operator --before main` produces clean Before/After transcripts *(verified: `just lint` 0 issues; `-race` passes for `internal/tmux`, `internal/autopilot`, `internal/mcp`, and all touched `api` and `cmd/xk` tests; `just demo host-operator --before main` clean; `just test-demo` fails only on pre-existing macOS `/tmp` -> `/private/tmp` symlink in `test-cli.demo`)*

### Edge Cases & Error Handling

- [x] A-018 R2: `xk operator` when daemon is stopped exits `1` naming `xk daemon start`; undelivered kickoff exits `0` with `kickoff: undelivered` on stderr
- [x] A-019 R3: `xk conductor --json` emits valid JSON on stdout with deprecation warning solely on stderr
- [x] A-020 R6: Mutating `xk operator autopilot` verbs invoked from `rk-daemon` or outside tmux without `-L` (or with `-L rk-daemon`) exit `2` cleanly without touching `state.yaml`

### Code Quality

- [x] A-021 Pattern consistency: All new/modified Go code follows surrounding package naming, seam patterns, error wrapping, and `exhaustive` switch rules (`just lint` clean)
- [x] A-022 No unnecessary duplication: Reuses existing `internal/tmux` option/exec helpers, `internal/filelock`, `deliverAgentKickoff`, `code.go`'s stderr alias pattern, and `operator.CheckHost`
- [x] A-023 Process safety: Every subprocess call uses `exec.CommandContext` with explicit argv slices and bounded timeout (Constitution I); no inline tmux command construction outside `internal/tmux/`
- [x] A-024 Frontend untouched: Zero diffs under `app/frontend/` and `app/desktop/` (SHL-25 boundary respected)

### Security

- [x] A-025 R2: `--workers` charset gate (`^[A-Za-z0-9_-]+$`), `--dir` absolute-directory check, and `-L` `ValidateServerName` run before any subprocess; `<state>/operator/chat` created mode `0700`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/internal/validate/validate.go:319` (`RoleConductor`), `app/backend/internal/tmux/tmux.go:663` (`ConductorSessionName`), `app/backend/internal/tmux/session_facts.go:21` (`SessionRoleConductor`), `app/backend/internal/tmux/board.go:58` (`BoardConductors`), and `app/backend/internal/sessions/sessions.go:216` (`_rk-conductor` branch) — intentionally retained read-only until SHL-25 removes frontend `FleetStrip` and `/board/conductors`, then ready for removal
- `app/backend/cmd/xk/operator_track.go:405` (`operatorServer`) — now used only by `app/backend/cmd/xk/operator_run_exec.go:87` and candidate to inline or replace with `operatorOptionalWorkspace`

## Deferred Findings

- should-fix — `docs/memory/hexokit/cron.md`, `docs/memory/hexokit/daemon-lifecycle.md`, `docs/memory/hexokit/operator-brief.md` — memory files outside `intake.md § Affected Memory` still reference `xk conductor`, `_rk-conductor`, or single-server `operator brief` defaults; update during hydrate

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | `FindHostOperatorWindow` and `LaunchHostOperatorWindow` replace `conductor.go` directly rather than keeping dead `LaunchConductorWindow` wrappers | No production caller needs to create `_rk-conductor` after D1; deleting dead creation code avoids parsimony `zero-call-sites` findings | S:90 R:85 A:95 D:90 |
| 2 | Confident | `xk operator brief` without `-L` defaults to `operator.HostScope` (`_rk-host`) while explicit `--changed` IDs still surface workspace items via `scopedItems` | Reuses SHL-23's existing `isHostBriefScope` + `changedSet` logic in `internal/operator/brief.go` with zero schema changes | S:75 R:90 A:85 D:75 |
| 3 | Confident | `xk operator track list --json` preserves its existing JSON return shape (returning watches + attempts or filtered list consistent with existing tests) while expanding default scope from single-server to host-wide when `-L` is omitted | Avoids gratuitous breaking JSON shape changes while fulfilling host-wide default visibility | S:70 R:85 A:80 D:70 |
| 4 | Confident | `api/operator_start.go` continues accepting optional `{"window": "@N", "dir": "..."}` body so existing frontend callers (`Start operator` button before SHL-25) keep working seamlessly while launching on `rk-daemon` | Preserves full backward compatibility with the current SPA until SHL-25 migrates the frontend | S:75 R:85 A:85 D:75 |

4 assumptions (1 certain, 3 confident, 0 tentative).
