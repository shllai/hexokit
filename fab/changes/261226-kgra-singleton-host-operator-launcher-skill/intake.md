# Intake: Singleton Host Operator Launcher & Skill (Retiring Conductor)

**Change**: 261226-kgra-singleton-host-operator-launcher-skill
**Created**: 2026-12-26

## Origin

Initiated from Linear issue **SHL-24** (*Build: Singleton Host Operator launcher & skill (retiring Conductor)*) in project **Host-Level Unified Operator** (`7ecdbd410aff`), directly building on upstream **SHL-16** (Decision D1: *Keep Operator*), **SHL-22** (PR #1537, unified host `state.yaml`), and **SHL-23** (PR #1539, decoupled host-level `HostLoop` + bounded-parallel triage runs on `rk-daemon/_rk-operator`).

> **Plan Goal**: Collapse HexoKit's per-workspace Operator and machine-wide Conductor into **one Host-Level, Multi-Host-Aware Operator** on `rk-daemon`, backed by a single host `state.yaml` (zero projection sync), a decoupled deterministic Plan Tick + bounded-parallel headless triage loop, a first-class `PLANS` sidebar section, and federated multi-host operations over `hosts.yaml` + `--host`.
>
> **Issue Brief (SHL-24)**: Unify the conversational Operator and Conductor launchers per D1:
>
> * Singleton Host Operator window on `rk-daemon/_rk-operator` (one per host, surviving `xk daemon restart`, no per-workspace `_rk-operator` chat windows).
> * Update `xk operator` CLI verbs to default to the host-level Operator/state while accepting optional `-L <workspace>` filter/context; retire/deprecate `xk conductor` and `_rk-conductor` per D1.
> * Update `xk skill operator` to cover workspace lifecycle (create, `plan bind`, retire), Plan Machine coordination, and ad-hoc workspace triage.

**Upstream Decision (SHL-16 / D1)**: **Keep Operator** — unify under the Operator name and retire Conductor surfaces (`xk conductor`, `_rk-conductor`, `xk skill conductor`, `conductor-plan`).

**Scope boundary within plan `7ecdbd410aff`**:
- **SHL-22 (shipped)**: Unified host-level `$XDG_STATE_HOME/hexokit/operator/state.yaml`, `operator.CheckHost`, per-workspace `pass-<ws>.lock`, GC, and legacy migration.
- **SHL-23 (shipped)**: Decoupled host-level daemon loop (`HostLoop`), first-class deterministic `PlanTick` + unbound `autopilot.Step`, bounded-parallel triage runs in `rk-daemon/_rk-operator`, single `operator/host.wake` door, `rk-gh-hooks`, and `operator/loop.log`.
- **SHL-29 (shipped)**: Top-level `PLANS` sidebar section, unbound plan discovery (`GET /api/plans?include_unbound=1`), and `WORK` header `◈` badge.
- **SHL-24 (this change)**: Backend + CLI + MCP + embedded skill unification: singleton Host Operator launcher on `rk-daemon/_rk-operator`, host-level default semantics across `xk operator` CLI verbs + HTTP operator routes, deprecation/retirement of `xk conductor` / `_rk-conductor` / `xk skill conductor` / `conductor-plan`, and the rewritten `xk skill operator` covering workspace lifecycle, Plan Machine coordination, and ad-hoc workspace triage.
- **SHL-25 (downstream — out of scope here)**: Frontend SPA migration (removing `FleetStrip`, `/board/conductors`, `/board/operators`, pinned per-workspace `operator` rows; embedding the `Operator` tab inside `/plan/$id`; re-pointing ⌘J Quake Drawer to `rk-daemon/_rk-operator`). To avoid breaking frontend E2E tests before SHL-25 lands, SHL-24 does not modify `app/frontend/` and retains read-only recognition of legacy `RoleConductor`, `_rk-conductor`, and `BoardConductors` in `internal/validate`, `internal/tmux`, and `internal/sessions`.
- **SHL-26 (downstream — out of scope here)**: Multi-host federation over `hosts.yaml` + `--host`.

Interaction mode: one-shot from structured Linear issue brief and upstream results.

## Why

Even after SHL-22 unified operator state into one host `state.yaml` and SHL-23 moved all headless triage runs onto `rk-daemon/_rk-operator`, the conversational orchestration layer is still split across two overlapping launchers, two tmux sessions, and two conflicting skills:

1. **Duplicate conversational launchers (`xk operator` vs. `xk conductor`)**: `xk operator` still enforces a `$TMUX` precondition (unless `-L <ws>` is passed), refuses `-L rk-daemon` (directing users to `xk conductor`), and spawns a separate per-workspace `_rk-operator` chat window in every workspace tmux server. Meanwhile `xk conductor` spawns a separate `_rk-conductor` session on `rk-daemon` with `@rk_win_role=conductor` whose sole purpose was handing plans to per-workspace Operators via `xk operator request conductor-plan`.
2. **Per-workspace defaults break inside `rk-daemon` and outside tmux**: When the Host Operator (or any CLI user outside a workspace pane) runs `xk operator track list`, `xk operator check`, `xk operator wake`, `xk operator brief`, or `xk operator autopilot status` without `-L`, `operatorServer(cmd)` resolves `cliServerLabel($TMUX)` — which evaluates to `"rk-daemon"` inside the Host Operator pane or `"default"` outside tmux — silently filtering out all real workspaces or failing against `rk-daemon`.
3. **Fragmented, stale skills**: `docs/site/skill/operator.md` still describes per-server state files, `depends_on` queues, `operator loop` cron entries, and `conductor-plan` handoffs from a separate Conductor, while `docs/site/skill/conductor.md` teaches workspace creation/retirement, `plan-done` subscriptions, and `xk context save --name conductor` without knowing about Plan Machine (`xk plan bind`/`tick`/`inbox`/`answer`/`propose`).
4. **Why one singleton Host Operator on `rk-daemon/_rk-operator`**: Placing the single conversational Host Operator window (`operator`, `@rk_win_role=operator`) alongside SHL-23's ephemeral triage runs (`run-<ws>-<short>`, `@rk_win_role=operator-run`) in `rk-daemon/_rk-operator` gives the host one restart-surviving orchestrator (Constitution VI), reuses `sessions.agentSessionHidden` cleanly, eliminates per-workspace chat sprawl, and gives the agent one coherent skill covering workspace lifecycle, Plan Machine, and ad-hoc workspace triage.

## What Changes

### 1. Singleton Host Operator Launcher (`internal/tmux/operator_host.go`, `cmd/xk/operator.go`)

- **Refactor `internal/tmux/conductor.go` → `internal/tmux/operator_host.go`** (removing `LaunchConductorWindow` / `FindConductorWindow` or keeping thin internal helpers as needed; no production code creates `_rk-conductor` or stamps `@rk_win_role=conductor`):
  - `FindHostOperatorWindow(ctx, server string) (windowID, paneID string, err error)`: runs bounded `tmux list-panes -a -F` on `server` (`daemon.ServerSocket` = `"rk-daemon"`), matching strictly `@rk_win_role == validate.RoleOperator` (never `RoleOperatorRun`), returning the first role carrier's `windowID` and its lowest-index pane `paneID`. Empty IDs indicate a miss.
  - `LaunchHostOperatorWindow(ctx, server, cwd, shellCmd, requiredSession string) (WindowBirth, error)`:
    - Uses `-N` on every tmux invocation (never spawns a stray `rk-daemon` server when the daemon is down).
    - Snapshots existing windows on `rk-daemon` before launch; chains `has-session -t =<requiredSession> ;` with either `new-session -d -P -F ... -s _rk-operator` (when `_rk-operator` does not exist) or `new-window -d -P -F ... -t =_rk-operator:<lowest-free-idx>` (when `_rk-operator` already exists — e.g. hosting live `operator-run` triage windows), creating window named `operator` in `cwd` running `shellCmd` and stamping `@rk_win_role=operator` in the **same invocation**.
    - Verifies birth receipt (`serverPID`, `windowID`, `session == _rk-operator`, `@rk_win_role == operator`) in one `display-message` read.
    - On launch or verification failure, runs bounded PID-checked rollback (`if-shell -F #{==:#{pid},<serverPID>}`): kills only the newly created window (if absent from pre-launch snapshot) and unsets misplaced `RoleOperator` stamps without ever touching `RoleOperatorRun` windows.
- **Unify `xk operator` (`cmd/xk/operator.go`) onto `rk-daemon/_rk-operator`**:
  - **No `$TMUX` precondition**: works identically inside any workspace pane, inside `rk-daemon`, or outside tmux.
  - **Daemon precondition**: calls `daemon.ProbeRunningSession(setupCtx, daemon.ServerSocket)` first; an absent daemon exits `1` (`riff.ExitPrecondition`) with `"xk operator: daemon is not running. Start it with 'xk daemon start'."`.
  - **Socket-directory `flock`**: acquires exclusive `flock` on `tmux.SocketDir()` from lookup through creation, verification, and cleanup so concurrent callers (CLI, API, different `XDG_STATE_HOME`s) converge on one singleton window (`created: true` once, `created: false` thereafter).
  - **Optional `-L/--server <workspace>`**: validated with `validate.ValidateServerName` when supplied (accepting `rk-daemon` too — removing the old `rk-daemon` refusal!). Treated as optional workspace context/backward-compat; **never** creates a per-workspace `_rk-operator` chat window and never switches the caller's tmux client.
  - **Working directory (`--dir` vs. default)**:
    - If `--dir <path>` is passed (validated absolute existing directory before any subprocess, exit 2 on failure): uses `opts.dir` verbatim (`dir_rung: "explicit"`) and passes `config.FindGitRoot(opts.dir)` (fallback `opts.dir`) to agent resolution.
    - If `--dir` is omitted: uses `<apphome.StateDir()>/operator/chat` (created mode `0700` when missing; `dir_rung: "state"`), giving agent CLIs (Claude Code, etc.) a stable, isolated trust directory separate from `$HOME` and `state.yaml`/`runs/`.
  - **Preset & agent resolution**: resolves preset via `riff.ResolveAgentPreset(lookupCtx, "", daemon.ServerSocket, tmux.OperatorSessionName, "")` and resolves gig's `orchestrator` role (falling back to `session`, error-bearing when gig is absent/fails — no default launcher). Preserves `--workers <provider>` (charset-gated via `operatorWorkersRe`, prefixed as `FAB_AGENT_WORKERS=<provider>` via `operatorShellCommand`).
  - **Receipt & exit codes**:
    - `operatorReceipt`: `{server: "rk-daemon", window: "@N", pane: "%P", created: bool, url: "<canonicalOrigin>/rk-daemon/<N>", dir?, dir_rung?}` (omitting `dir`/`dir_rung` on singleton hit).
    - Human output:
      - Created: `Started Host Operator: window @N, pane %P on rk-daemon.\nOpen it: <url>\n`
      - Existing: `Host Operator already running: window @N, pane %P on rk-daemon.\nOpen it: <url>\n`
    - Exit codes: `0` success (including undelivered kickoff), `1` daemon absent or local setup failure, `2` usage error, `3` tmux/gig subprocess failure.
  - **Typed kickoff delivery**: after releasing the lock and writing the receipt, delivers `operatorKickoff(agent)` (`/`-prefixed `operator` skill when `xk agent setup` placed an rk-owned copy, else `operatorKickoffFallback`) with `inject.ReadyOpts{Deadline: operatorServerDeliverDeadline, WaitThroughWalls: true, IsGone: isPaneGoneErr}` via `deliverAgentKickoff`. On delivery failure, prints human paste guidance + `kickoff: undelivered reason=<reason> prompt=%q dir=%q` to stderr and exits `0`.
  - **Restart survival**: `xk daemon stop` and `xk daemon restart` kill only `=rk-daemon`, leaving `rk-daemon/_rk-operator` (and the Host Operator chat window) alive (Constitution VI). `xk daemon restart --full` kills the server, after which `xk operator` recreates the singleton.

### 2. Retire/Deprecate `xk conductor`, `_rk-conductor`, `xk skill conductor`, and `conductor-plan`

- **Deprecate `xk conductor` (`cmd/xk/conductor.go`)**:
  - Hidden deprecated alias (`cmd.Hidden = true`, `cmd.Deprecated = "use \`xk operator\` instead (Conductor is unified into the Host Operator on rk-daemon)"`), routing Cobra's deprecation line to `cmd.ErrOrStderr()` via the repo's established `aliasOutput` pattern (`cmd/xk/code.go:210`) so `xk conductor --json` keeps stdout strictly valid single-document JSON while warning on stderr.
  - Delegates directly to the Host Operator launcher on `rk-daemon/_rk-operator` (never creating `_rk-conductor` or stamping `@rk_win_role=conductor`) and emits the exact Host Operator receipt `{server: "rk-daemon", window, pane, created, url}`.
  - Update `cmd/xk/help_dump_test.go` (since `conductor` is now hidden/deprecated).
- **Retire `xk skill conductor` (`cmd/xk/skill.go`, `docs/site/skill/`, `scripts/sync-skill.sh`, `internal/mcp/policy.go`)**:
  - Delete `docs/site/skill/conductor.md` and `app/backend/cmd/xk/skill/conductor.md`, and remove its line from `scripts/sync-skill.sh`.
  - Remove `"conductor"` from `skillTopics` (`cmd/xk/skill.go`), `skillTopicIDs` (`internal/mcp/policy.go`), and the Topics list in `docs/site/skill.md`.
  - In `newSkillCmd`'s `RunE`, add a graceful deprecation shim: if `args[0] == "conductor"`, write `"xk skill conductor is deprecated; printing 'xk skill operator' instead.\n"` to stderr and print `skillOperatorTopic` on stdout (exit `0`), so surviving pre-upgrade sessions that compact and run `xk skill conductor` seamlessly transition to the Host Operator skill.
- **Retire `conductor-plan` template (`api/operator.go`, `cmd/xk/operator_request.go`, `internal/mcp/policy.go`)**:
  - Remove `"conductor-plan"` from `operatorTemplates`, `renderConductorPlan`, `checkConductorPlanPath`, and `operatorTemplateIDs` (9 templates remain: `annotate-tab`, `brief-me`, `color-tabs`, `find-discussion`, `fix-tab-name`, `spawn-task`, `update-annotations`, `user-message`, `whats-stuck`).
  - Remove the `--mode` flag from `xk operator request` (or reject cleanly — since `conductor-plan` was the sole `acceptsMode` template; drop `AcceptsMode` from `OperatorTemplateInfo` and `mode` from `operatorRequestBody`, `queuedOperatorRequest`, and MCP `operator_request` row, keeping `internal/mcp` and `api.OperatorTemplateList()` in lockstep).
  - Clean up `docs/site/skill.md`, `docs/site/skill/messaging.md`, `docs/site/skill/cron.md`, `cmd/xk/cron_add.go` help examples, and `cmd/xk/hosts.go` help text to refer to the Host Operator (`--role operator`, `xk operator`) instead of Conductor.
- **Legacy read-only compatibility preserved until SHL-25**:
  - Retain `tmux.ConductorSessionName`, `validate.RoleConductor`, `tmux.SessionRoleConductor`, `tmux.BoardConductors`, and `sessions.agentSessionHidden`'s `_rk-conductor` branch read-only so existing pre-upgrade `_rk-conductor` sessions remain hidden and frontend `FleetStrip`/`/board/conductors` tests stay green until SHL-25 removes them.

### 3. Host-Level Defaults Across `xk operator` CLI Verbs & HTTP Operator Routes

Add a clear helper split in `cmd/xk/operator_track.go` replacing blind `cliServerLabel($TMUX)` defaulting:
- `operatorOptionalWorkspace(cmd) (string, bool, error)`: returns `(ws, true, nil)` when `-L/--server` was explicitly passed (validated via `validate.ValidateServerName`), else `("", false, nil)` when omitted.
- `operatorWorkspaceOrCaller(cmd) (string, error)`: uses explicit `-L/--server` when given; else uses `cliServerLabel($TMUX)` ONLY when inside a non-`rk-daemon` tmux server; otherwise returns a clear usage error (`"pass -L <workspace> to select a target workspace"`).

Apply host-level defaults cleanly across every `xk operator` subcommand:

| Subcommand | Without `-L` (host-level default) | With `-L <workspace>` |
|---|---|---|
| `xk operator` | Starts/finds singleton Host Operator on `rk-daemon/_rk-operator` | Same singleton on `rk-daemon/_rk-operator` (accepts `-L <ws>` or `-L rk-daemon` as optional context) |
| `xk operator track list [--kind k]` | Lists **all** attempts and watches across all workspaces + host-wide (`workspace = ""`) in `state.yaml` (`--json` emits all matching items; human output includes workspace label when host-wide) | Filters to attempts on `<ws>` and watches on `<ws>` or host-wide |
| `xk operator track add <id> --kind <k>` | For `github-pr`, `shell`, `note`: creates a **host-wide** watch (`workspace: ""`). For `pane`: uses caller's workspace if inside a non-`rk-daemon` workspace tmux pane, else usage error requiring `-L <workspace>` (refusing `rk-daemon`) | Scopes the watch to `<ws>` (refusing `rk-daemon` for `kind: pane`) |
| `xk operator track show / note / pause / resume / rm / observe` | Operates directly by ID on host `state.yaml` (no `-L` required) | Same (optional `-L` accepted and validated) |
| `xk operator track update <id>` | Operates by ID on host `state.yaml`; when `--scope` updates `pane`, resolves `pane_pid` on the watch's stored `Workspace` if `-L` was omitted | Uses `-L <ws>` for `pane_pid` lookup when updating `scope.pane` |
| `xk operator check` | Runs host-wide **`operator.CheckHost`** across all live workspace servers (`tmux.ListServers` excluding `rk-daemon`) + host-wide watches (`workspace: ""`), printing per-workspace + host-wide summary (and `HostCheckResult` under `--json`) | Runs `operator.Check(ctx, ws, ...)` for that workspace (or host-wide when `-L _rk-host`) |
| `xk operator wake [--reason r]` | Writes to `operator/host.wake` with scope `operator.HostScope` (`"_rk-host"`) — waking the host loop without targeting `"default"` or `"rk-daemon"` | Writes to `operator/host.wake` with scope `<ws>` |
| `xk operator brief [--changed ...]` | Renders host-wide brief (`server = operator.HostScope` = `"_rk-host"`, or all scopes when `--changed` names workspace items) | Renders narrow workspace brief for `<ws>` |
| `xk operator autopilot status` | Pure read across **all workspaces** present in `state.yaml` (sorted by workspace, showing workspace tag per item in human output and `workspace` field in `--json` items) | Filters to `<ws>`'s attempts (existing single-workspace behavior) |
| `xk operator autopilot queue\|step\|stop\|rm\|resume\|pause` | Uses caller's workspace when inside a non-`rk-daemon` tmux server; outside a workspace (or inside `rk-daemon`) returns usage error requiring `-L <workspace>` (refusing `-L rk-daemon`) | Targets `<ws>` under `pass-<ws>.lock` |
| `xk operator request <tmpl>` | Uses caller's workspace when inside a non-`rk-daemon` tmux server (else `"default"`), delivering to the Host Operator on `rk-daemon` | Scopes facts/subject to `<ws>`, delivering to the Host Operator on `rk-daemon` |
| `xk operator adopt` | Imports legacy fab file for caller's workspace (or `default`, refusing `rk-daemon`) | Imports legacy fab file for `<ws>` |

- **HTTP Operator Routes (`api/operator_start.go`, `api/operator.go`, `api/operator_queue.go`, `api/router.go`, `api/auto_name.go`)**:
  - `POST /api/operator/start`: checks `s.sessions.FetchSessions(ctx, daemon.ServerSocket)` for the singleton Host Operator (`findOperatorWindow`); returns `409 {code: "operator_exists", windowId, server: "rk-daemon"}` if present; otherwise execs `<self> operator [--dir <dir>] --json`, wakes `sseHub.wake(daemon.ServerSocket)` (and `server` if distinct), and returns `202 {windowId, server: "rk-daemon"}`.
  - `POST /api/windows/{windowId}/operator-request` and `POST /api/operator-request` (plus `auto_name.go`):
    - Derive subject/facts from the requested workspace `server` (`?server=<ws>`).
    - Resolve the target operator window by checking `daemon.ServerSocket` (`rk-daemon`) FIRST via `findOperatorWindow`, falling back to `findOperatorWindow(sess)` on `server` only when no Host Operator is running on `rk-daemon` (preserving smooth upgrade and existing single-server tests).
    - Include `Server` (workspace label) on `operatorFacts` / `serverOperatorFacts` and render explicit `-L <server>` on tmux/xk actuation commands inside the rendered templates (`fix-tab-name`, `spawn-task`, `brief-me`, `whats-stuck`, `color-tabs`, `update-annotations`, `annotate-tab`, `user-message`) whenever the operator runs on a different server (`rk-daemon`) than the subject workspace `<ws>`!
    - Update `operatorQueueTracker` (`api/operator_queue.go`, `api/router.go`) so `queuedOperatorRequest` records `subjectServer` and queues under the operator's server (`operatorServer` = `"rk-daemon"` for the Host Operator), draining automatically when `sse.go` observes the Host Operator go `idle` on `rk-daemon`.
- **MCP Policy (`internal/mcp/policy.go`)**:
  - Update the `operator` tool row so `server` (`-L`) is **optional** (no longer `Required: true`), update `operatorDescription` to describe the singleton Host Operator on `rk-daemon/_rk-operator`, remove `"conductor"` from `skillTopicIDs`, and remove `"conductor-plan"` and `mode` from `operatorTemplateIDs` / `operator_request`.

### 4. Rewrite `xk skill operator` (`docs/site/skill/operator.md` + `app/backend/cmd/xk/skill/operator.md`)

Rewrite `docs/site/skill/operator.md` (and sync to `app/backend/cmd/xk/skill/operator.md` via `scripts/sync-skill.sh`) as the single, authoritative skill for the **Singleton Host Operator** on `rk-daemon/_rk-operator`, organized cleanly around its three core jobs:

1. **Role, identity & survival**:
   - One Host Operator per machine, started by `xk operator`, running in `rk-daemon/_rk-operator` (`@rk_win_role=operator`), surviving `xk daemon stop` / `xk daemon restart` (recreated after `--full` or reboot).
   - Never receives ticks directly: the daemon's host-level `HostLoop` runs deterministic `PlanTick` + `autopilot.Step` and bounded-parallel headless triage runs (`rk-daemon/_rk-operator`, `run-<ws>-<short>`). Both read and write the single host `$XDG_STATE_HOME/hexokit/operator/state.yaml`.
   - Durable memory across restarts/compactions: per-item notes (`xk operator track note <id> "<text>" --by chat`) plus host-level standing notes via `xk context load operator` / `xk context save --name operator` (complete save on wake/before going idle, reconciling against live state first — live state always wins).
   - Confirmation tiers (Read-only: no confirmation; Recoverable: create workspace, bind plan, send to idle agent, rebase, set timer — announce then act; Destructive: kill/retire workspace, merge/close PR outside `merge-auto`, delete branch/worktree, remove someone else's cron — always confirm).
   - Speak canonical tab URLs (`https://…/{server}/{N}[#%P]`) and `[host/]{server}/@N` shorthand natively in chat, status replies, and `xk notify` escalations.
2. **Workspace Lifecycle (absorbed from Conductor)**:
   - **Create**: `xk mux new <workspace>` (refuses live-name clash — ask user before reusing or picking another name; never suffix automatically).
   - **Bind to a Linear Plan**: `xk plan bind <project-id> -L <workspace> --json` (and `xk plan unbind -L <workspace> --json`); verify existing attempts with `xk operator autopilot status -L <workspace> --json` before reusing a workspace name.
   - **Timers & event wakes**: one-shot timers on `rk-daemon` targeting `--role operator` (`xk cron add "<wake text>" -L rk-daemon --in 2h --role operator --if-absent respawn --respawn xk --respawn operator --fresh-after 1h --json`) and optional `plan-done` subscriptions (`--once --wake-on plan-done --group <slug> --role operator --target-server rk-daemon ...`) — never create repeating polling crons.
   - **Retire**: confirm with the user first; verify `xk mux inventory -L <workspace> --json` shows zero `active` or `waiting` agents; retire via `tmux -L <workspace> kill-server` (explicit `-L` required by tmux guard; host loop GC cleans up stale workspace entries in `state.yaml` automatically). Never retire a workspace the user asked to reuse without explicit confirmation; never run `kill-server` on `rk-daemon`.
3. **Plan Machine Coordination**:
   - Point to `xk skill plan` for full Plan Machine depth; cover the Host Operator's day-to-day coordination verbs:
     - Discover & inspect plans: `xk plan list --json`, `xk plan show <project-id> [-L <ws>] --json`, `xk plan frontier <project-id> -L <ws> --json`, `/plan/$id` links.
     - Draft & evolve plans: `xk plan init`, `xk plan issue create`, `xk plan issue block`, `xk plan bind`, `xk plan policy`, and `xk plan propose` (always `Backlog` — never self-authorize dispatch).
     - Human blocker clearing: `xk plan inbox [<project-id>] -L <ws> --json`, `xk plan chart <KEY> -L <ws>`, `xk plan answer <KEY> "<decision>" -L <ws> --json`, `xk plan reject <KEY> "<reason>" -L <ws> --json`, `xk plan retry <KEY> [--hint "..."] -L <ws> --json` (never write answers/rejections before human confirmation; never mark AI issues `Done`).
     - Deterministic progression: `xk plan tick [<project-id>] -L <ws> [--dry-run] --json` (automatic every 30s on bound workspaces via `HostLoop`, manual `--dry-run` for preview).
4. **Ad-Hoc Workspace Triage, Spawning, Watches & Merging**:
   - **Ledger (`xk operator track`)**: host-wide default (`xk operator track list [--json]`), workspace filter (`-L <ws>`), kinds `pane`, `github-pr`, `shell`, `note` (no `depends_on`, no retired `linear`/`slack`/`task` kinds), `show`, `note --by chat`, `pause`/`resume`, `rm`, `wake [-L <ws>] [--reason ...]`, `brief [-L <ws>]` (and never run bare `xk operator check` to wake the loop).
   - **Spawning & single-item autopilot attempts**: `xk operator autopilot queue -L <ws>` (single-item / parallel attempts without `depends_on` per D2, honoring `plain`, `base`, `group`, `mode`), `status [-L <ws>]`, `step -L <ws>`, `stop -L <ws>`, `pause`/`resume`/`rm -L <ws>`, and explicit hand spawns (`xk riff -L <ws> -- --base origin/<branch> --fetch` + `xk operator track add ... --kind pane -L <ws>`).
   - **Pre-send checks & composer safety**: `xk mux capture --classify --json` (`ghost: true` vs. draft refusal, `select_menu` answered with `--key`, `waiting` answered with `xk mux send --answer`, bounded retries).
   - **PR merging, conflict routing & red CI**: retain the exact `cherry-pick-ladder` / `stacked-prs` / `merge-auto` merge rules, live `gh pr view` conflict confirmation, authoring-agent routing, and `wt create --temp` / `wt delete --non-interactive` hygiene (preserving `TestOperatorTopicWorktreeCommands`!).
   - **Status frame**: host-wide overview combining `xk mux inventory --json`, `xk plan list --json`, `xk operator track list --json`, and `xk operator autopilot status --json` (grouped by workspace/plan, citing canonical tab URLs).
   - Update `cmd/xk/agent_setup_operator_skill.go` description to reflect the Host Operator on `rk-daemon`.

### 5. Tests & CLI Demo Evidence

- **Backend unit & race tests**:
  - `internal/tmux/operator_host_test.go`: `FindHostOperatorWindow` (ignores `RoleOperatorRun`, picks lowest-index pane), `LaunchHostOperatorWindow` (creates `_rk-operator` when absent, allocates lowest free index when `operator-run` windows already inhabit `_rk-operator`, birth verification, PID-checked rollback leaving `RoleOperatorRun` untouched).
  - `cmd/xk/operator_test.go`: daemon-absent precondition (exit 1 naming `xk daemon start`), concurrent flock singleton convergence, default `<state>/operator/chat` cwd vs. `--dir`, `-L <ws>` and `-L rk-daemon` accepted without creating per-workspace chat windows, `--workers` validation, receipt JSON `{server:"rk-daemon", window, pane, created, url}`, kickoff delivery & undelivered stderr line.
  - `cmd/xk/conductor_test.go`: `xk conductor` deprecation warning strictly on stderr, delegates to Host Operator on `rk-daemon/_rk-operator`, clean `--json` stdout envelope, never creates `_rk-conductor`.
  - `cmd/xk/operator_track_test.go`, `operator_check_test.go`, `operator_wake_test.go`, `operator_brief_test.go`, `operator_autopilot_test.go`, `operator_request_test.go`: host-wide default behavior when `-L` is omitted vs. `-L <ws>` filtering, `rk-daemon` refusal on workspace-scoped mutations (`pane` add, mutating `autopilot`), and removal of `conductor-plan`.
  - `api/operator_start_test.go`, `api/operator_test.go`, `api/operator_queue_test.go`: `POST /api/operator/start` targeting `rk-daemon`, `operator-request` resolving Host Operator on `rk-daemon` first with explicit `-L <ws>` actuation commands + legacy fallback, cross-server queue drain on `rk-daemon` idle.
  - `cmd/xk/skill_test.go`, `cmd/xk/mcp_test.go`, `cmd/xk/help_dump_test.go`, `internal/mcp/policy_test.go`, `internal/mcp/schema_test.go`: every command/flag in the new `operator.md` resolves against the live Cobra tree (`TestSkillTopicCommandsResolve`), new `TestOperatorHostSkillRules` pinning workspace lifecycle + Plan Machine + ad-hoc triage + worktree commands, `xk skill conductor` deprecated redirect to `operator` with stderr warning, `conductor` absent from `skillTopics` / `skillTopicIDs`, `conductor-plan` absent from `operatorTemplates` / `operatorTemplateIDs`.
- **CLI demos (`app/backend/tests/demo/`)**:
  - Replace/retire `conductor.demo`, `conductor-plan.demo`, `conductor-skill.demo` (and update `canonical-tab-identity-t4.demo` / `xk-cli-strings.demo` where they referenced `skill conductor` or old `conductor` output) and add `host-operator.demo` exercising `xk operator`, `xk conductor` deprecation shim, `xk operator track list` / `wake` / `brief` host defaults, and `xk skill operator` so `just demo host-operator --before main` produces clean Before/After CLI transcripts per Constitution § PR Evidence.

## Affected Memory

- `hexokit/conductor`: (modify) Document D1 retirement of the standalone Conductor (`xk conductor` as a hidden deprecated shim to `xk operator`, `_rk-conductor` no longer created, `xk skill conductor` retired with stderr-warning redirect, `conductor-plan` template removed, read-only legacy recognition kept until SHL-25).
- `hexokit/architecture/cli`: (modify) Update `xk operator` launcher contract (singleton on `rk-daemon/_rk-operator`, daemon gate + socket-dir flock, `<state>/operator/chat` default cwd, optional `-L <ws>` context), host-level defaults for `track`/`check`/`wake`/`brief`/`autopilot`, deprecated `xk conductor` alias, and `operator request` without `conductor-plan`/`--mode`.
- `hexokit/operator-actuation`: (modify) Document Host Operator resolution on `rk-daemon` (with legacy per-workspace fallback), explicit `-L <ws>` workspace context in rendered prompts, cross-server queue drain on `rk-daemon`, and retirement of `conductor-plan`.
- `hexokit/operator-state`: (modify) Document host-wide CLI defaults for `xk operator track list`, `track add`, `check`, `wake`, and `brief` alongside `-L <workspace>` filtering.
- `hexokit/operator-autopilot`: (modify) Document host-wide `xk operator autopilot status` default and explicit `-L <workspace>` requirement for mutating autopilot verbs outside a workspace pane.
- `hexokit/mcp`: (modify) Document optional `server` on `operator` tool, removal of `conductor` from `skill_topic` enum, and removal of `conductor-plan`/`mode` from `operator_request`.
- `hexokit/tmux-sessions`: (modify) Document `rk-daemon/_rk-operator` hosting both the singleton Host Operator (`@rk_win_role=operator`) and ephemeral triage run windows (`@rk_win_role=operator-run`), and `_rk-conductor` marked legacy read-only.
- `hexokit/api-and-sockets`: (modify) Update `POST /api/operator/start`, `POST /api/operator-request`, and `POST /api/windows/{windowId}/operator-request` for the singleton Host Operator on `rk-daemon`.

## Impact

- **Backend packages & CLI modified**:
  - `app/backend/internal/tmux/` (`operator_host.go` [new, replacing `conductor.go`], `operator_host_test.go`)
  - `app/backend/internal/autopilot/` (`step.go` — host-wide status helper)
  - `app/backend/internal/mcp/` (`policy.go`, `policy_test.go`, `schema_test.go`)
  - `app/backend/api/` (`operator_start.go`, `operator.go`, `operator_queue.go`, `router.go`, `auto_name.go`, plus tests)
  - `app/backend/cmd/xk/` (`operator.go`, `conductor.go`, `operator_track.go`, `operator_check.go`, `operator_wake.go`, `operator_brief.go`, `operator_autopilot.go`, `operator_request.go`, `operator_adopt.go`, `skill.go`, `agent_setup_operator_skill.go`, `cron_add.go`, `hosts.go`, plus tests)
- **Skills, scripts & demos modified**:
  - `docs/site/skill/operator.md`, `docs/site/skill.md`, `docs/site/skill/messaging.md`, `docs/site/skill/cron.md`
  - `docs/site/skill/conductor.md` (removed) and `app/backend/cmd/xk/skill/conductor.md` (removed)
  - `app/backend/cmd/xk/skill/*.md` (re-synced via `scripts/sync-skill.sh`)
  - `scripts/sync-skill.sh`
  - `app/backend/tests/demo/` (new `host-operator.demo`; retire/update conductor demos)
- **Frontend (`app/frontend/`, `app/desktop/`)**: Unchanged in SHL-24; UI migration is explicitly scoped to SHL-25.

## Open Questions

- None — all design decisions follow SHL-16 (D1), SHL-22, SHL-23, SHL-24, and SHL-29 scope boundaries cleanly.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Singleton Host Operator window lives in `rk-daemon/_rk-operator` named `operator` with `@rk_win_role=operator`, coexisting with SHL-23's `operator-run` triage windows and surviving `xk daemon restart` | Direct from SHL-24 brief, SHL-16 (D1: Keep Operator), SHL-23 `rk-daemon/_rk-operator` layout, and Constitution VI | S:95 R:90 A:95 D:95 |
| 2 | Certain | Keep the `operator` name and retire/deprecate Conductor (`xk conductor`, `_rk-conductor`, `xk skill conductor`) | Explicitly decided by upstream SHL-16 (D1: Keep Operator) and stated in SHL-24 brief | S:95 R:90 A:95 D:95 |
| 3 | Certain | `xk conductor` becomes a hidden deprecated alias routing its deprecation warning to stderr (per `cmd/xk/code.go`'s `aliasOutput` pattern so `--json` stdout stays clean) and delegating to the Host Operator launcher; `xk skill conductor` is removed from `skillTopics`/`skillTopicIDs` while redirecting to `skillOperatorTopic` with a stderr warning | Follows HexoKit's established CLI deprecation pattern and prevents pre-upgrade cron respawns or compacting sessions from breaking abruptly | S:75 R:85 A:85 D:75 |
| 4 | Confident | Default working directory for the Host Operator chat window is `<state home>/operator/chat` (mode `0700`), overridable with `--dir <path>` | Preserves `xk conductor`'s stable state-home trust directory rationale while isolating the chat cwd from `state.yaml`/`loop.log`/`runs/` under `<state home>/operator/` | S:65 R:85 A:80 D:70 |
| 5 | Confident | Retire `conductor-plan` from `operatorTemplates`, `operatorTemplateIDs`, and `xk operator request` (along with `--mode` / `AcceptsMode`) | `conductor-plan` had zero frontend callers and existed solely for Conductor-to-per-workspace-Operator handoffs, which do not exist under the unified Host Operator and D2 Linear-only DAGs | S:75 R:80 A:85 D:75 |
| 6 | Certain | Do not modify `app/frontend/` in SHL-24, and retain read-only recognition of legacy `RoleConductor`, `_rk-conductor`, and `BoardConductors` in `internal/validate`, `internal/tmux`, and `internal/sessions` | SHL-29 explicitly assigns removing `FleetStrip`, `/board/conductors`, `/board/operators`, and per-workspace operator UI rows to SHL-25; keeping read-only recognition keeps all frontend E2E tests green until SHL-25 | S:70 R:85 A:85 D:75 |
| 7 | Confident | HTTP operator routes (`POST /api/operator/start`, `POST /api/operator-request`, `POST /api/windows/{windowId}/operator-request`, `api/auto_name.go`) resolve the Host Operator on `rk-daemon` first (falling back to a legacy per-workspace `RoleOperator` window if no Host Operator is running) and render explicit `-L <ws>` workspace context on prompts | Ensures UI/API actions and queued requests route seamlessly to the singleton Host Operator on `rk-daemon` while preserving graceful transition and existing test coverage | S:75 R:80 A:85 D:75 |
| 8 | Confident | Host-level CLI defaults when `-L` is omitted: `track list` shows all workspaces + host-wide; `track add` creates host-wide watches for `github-pr`/`shell`/`note` and requires a non-daemon workspace for `pane`; `check` runs `CheckHost`; `wake` targets `_rk-host`; `brief` renders `_rk-host`; `autopilot status` aggregates across all workspaces; mutating `autopilot` verbs require `-L <ws>` outside a regular workspace pane | Directly fulfills SHL-24's host-level default + optional `-L <workspace>` contract and prevents bare commands inside `rk-daemon` or outside tmux from silently targeting `rk-daemon` or `default` | S:75 R:85 A:80 D:70 |

8 assumptions (4 certain, 4 confident, 0 tentative, 0 unresolved).
