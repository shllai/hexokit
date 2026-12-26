# Intake: Unified Host-Level Operator State (`state.yaml`)

**Change**: 261226-ki7c-unified-host-operator-state
**Created**: 2026-12-26

## Origin

Initiated as a one-shot `/fab-new` invocation for Linear issue **SHL-22** in project **Host-Level Unified Operator** (`7ecdbd410aff`), following upstream decision **SHL-17** (D2: *Linear-only DAGs + single-item watches*).

> **Plan Goal**: Collapse HexoKit's per-workspace Operator and machine-wide Conductor into **one Host-Level, Multi-Host-Aware Operator** on `rk-daemon`, backed by a single host `state.yaml` (zero projection sync), a decoupled deterministic Plan Tick + bounded-parallel headless triage loop, a first-class `PLANS` sidebar section, and federated multi-host operations over `hosts.yaml` + `--host`.
>
> **Issue Brief (SHL-22)**: Replace per-workspace `operator/<slug>.yaml` + `operator/<slug>.autopilot.yaml` with a single host-level `$XDG_STATE_HOME/hexokit/operator/state.yaml` (mode `0600`, `flock` sidecar, `fsatomic` writes; Constitution II):
>
> * Unified schema holding `attempt` records (keyed `plan:<ws>:<KEY>`: local crash/retry guards `spawning`, `respawned`, `failed_worktree`, `reuse_worktree`, `worktree`, `branch`, `base_sha`, `done_at`, `escalated`, `upstream_results`, plus `reported`, `quiet`, `answered_note_at`, `notes`) and ad-hoc `watch` records (`pane`, `github-pr`, `shell`, `note` with optional `workspace`).
> * Remove projection-syncing scaffolding (`projected: true`, `X0`/`X1`, `pr_tracked` split) and follow D2 regarding standalone `depends_on` queues.
> * Add automatic GC of stale workspace entries when a workspace is retired, plus one-time migration from legacy `<slug>.yaml` / `<slug>.autopilot.yaml` files.
> * Full unit + race tests.
>
> **Upstream Decision (SHL-17 / D2)**: **Linear-only DAGs + single-item watches** — Retire standalone `autopilot` `depends_on` queues so Linear Plan Machine owns all multi-step DAGs; keep lightweight ad-hoc `watch` items (`pane`, `github-pr`, `shell`, `note`) in host `state.yaml` for unbound workspaces.

**Scope boundary within plan `7ecdbd410aff`**: SHL-22 owns the unified host-level state store, schema, projection-sync removal, D2 `depends_on` retirement, workspace GC, legacy migration, and wiring all existing backend/CLI consumers cleanly onto `state.yaml` so `main` stays 100% green. Downstream issues own the decoupled host-level daemon loop & bounded-parallel triage runs (**SHL-23**), the singleton Host Operator launcher & Conductor retirement (**SHL-24**), the frontend `PLANS` sidebar & drawer (**SHL-25**), and multi-host federation (**SHL-26**).

## Why

Today, every tmux workspace maintains two separate YAML files under `$XDG_STATE_HOME/hexokit/operator/`:
1. `<slug>.yaml` (owned by `internal/operator`) — the tracked-item ledger read by `operator.Check`, `operator.RenderBrief`, `sessions.FetchSessions`, `GET/POST /api/operator/notes`, and `ghhooks.Match`.
2. `<slug>.autopilot.yaml` (owned by `internal/autopilot`) — the queue engine's execution intent, crash/retry guards, and `upstream_results`.

Because state is split across two files per workspace (2N files on a host with N workspaces), `internal/autopilot` carries hundreds of lines of fragile projection-sync scaffolding:
- `projected: true`, `upsertProjection`, `removeProjection`, `projectionScope`, `engineView`, `overlayPaneFacts`, `applyEngineItem`, and rules `X0` (projection-removed escalation) / `X1` (re-project missing ledger item).
- A second projection split for PRs (`pr_tracked` on the engine item pointing to a synthetic `pr-<n>` `github-pr` item in `<slug>.yaml` with `scope.item` pointing back to the engine item).
- Per-workspace socket-path slug resolution (`FabOperatorSlug(socketPath)`) that breaks whenever a workspace is stopped or renamed, leaving orphaned `<slug>.yaml` and `<slug>.autopilot.yaml` files on disk forever.
- Standalone multi-step `depends_on` queue machinery (`observeReadiness`, `mergeAutoBarrier`, `depPRExists`, `depMerged`, `QueueHeld`, implicit predecessor chaining) that duplicates Linear Plan Machine's DAG and contradicts decision **SHL-17 (D2)**.

Replacing the 2N per-workspace files with a single host-level `$XDG_STATE_HOME/hexokit/operator/state.yaml` eliminates the entire class of projection-drift bugs, removes the `pr_tracked` split, deletes standalone `depends_on` queue logic per D2, adds automatic GC for retired workspaces, and provides the exact single-file durable substrate (Constitution II) required by SHL-23's host-level loop.

## What Changes

### 1. Host-Level Store, Path, Locking, and Atomic Writes (`internal/operator/store.go`)

- **Canonical path**: Add `HostStatePath() (string, error)` returning `filepath.Join(apphome.StateDir(), "operator", "state.yaml")` (`const HostStateFileName = "state.yaml"`).
- **Permissions & durability** (Constitution II): Directory `0700`, data file `0600`, sidecar lock `<path>.lock` (`state.yaml.lock`, mode `0600`), exclusive `flock` via `internal/filelock.Exclusive` with `lockTimeout = 5s` (`ErrBusy`), atomic writes via `internal/fsatomic.WriteFile`.
- **Lock-free reads / locked re-read writes**:
  - `Load(path string) (*State, error)` remains lock-free; missing file returns an empty initialized `*State`, unparsable file returns a hard error naming `path`.
  - `Mutate(path string, fn func(*State) error) error` acquires `<path>.lock`, runs one-time legacy migration when `filepath.Base(path) == HostStateFileName` and `!st.MigratedLegacy`, re-reads the file inside the lock (external writes win), applies `fn`, and writes atomically (no write on `ErrNoWrite` or error).
  - Never hold `state.yaml.lock` across subprocesses (`git`, `gh`, `wt`, `tmux`).
- **Path helper cleanup**: Replace per-server `StatePath(socketPath)` / `StatePathFor(server, socketPath)` / `StatePathForServer(ctx, server)` lookups with `HostStatePath()` across callers (retaining a pure `WorkspaceFromSlug(slug string) string` helper for legacy migration). All library functions continue to accept an explicit `path string` so unit tests stay hermetic under `t.TempDir()`.

### 2. Unified `state.yaml` Schema (`internal/operator/schema.go`)

Top-level YAML structure (`version: 2`, unknown top-level keys preserved verbatim in `extra`):

```yaml
version: 2
migrated_legacy: true
attempts:
  - id: "plan:host-operator:SHL-22"
    workspace: "host-operator"
    issue_key: "SHL-22"
    group: "hexokit"
    repo: "/Users/sahil/code/shllai/hexokit"
    change: "261226-ki7c-unified-host-operator-state"
    task: "..."
    runner: "fab"             # fab | plain
    deliverable: "pr"         # pr | result
    needs_code_from: []
    stack_strategy: "none"    # none | stacked | cherry-pick
    auto_merge: true
    merge_mode: "merge-auto"
    base: ""
    stop_stage: ""
    spawned_by: "autopilot"
    # Local crash/retry guards & runtime bindings
    spawning: ""
    respawned: false
    skipped: false
    failed_worktree: ""
    reuse_worktree: ""
    reuse_branch: ""
    worktree: "/Users/sahil/code/shllai/hexokit.worktrees/plan-shl-22"
    branch: "plan-shl-22"
    base_sha: "415b8a182..."
    pane: "%42"
    pane_pid: 12345
    session: "hexokit"
    stage: "apply"
    agent: "active"
    done_at: null
    paused: false
    escalated: {}
    upstream_results:
      SHL-17:
        hash: "f1744a6e..."
        summary: "Linear-only DAGs + single-item watches"
    # Inline PR probe state (replaces pr_tracked + separate pr-<n> projection)
    pr:
      number: 1540
      repo_nwo: "shllai/hexokit"
      terminal: ""            # "" | "merged" | "closed"
      check_every: "5m"
      done_when: 'state == "MERGED"'
      then: "merge-auto: ready and merge this PR when its required checks are green"
      last: {}
      checked_at: null
      unchanged: 0
      failures: 0
    # Observation & triage state
    reported: []
    quiet: null
    answered_note_at: ""
    notes: []
    checked_at: null
    unchanged: 0
    failures: 0
    added_at: "2026-12-26T17:20:00Z"
    updated_at: "2026-12-26T17:25:00Z"
watches:
  - id: "pr-1540"
    workspace: ""             # optional: "" = host-wide; required for kind: pane
    kind: "github-pr"         # closed set: pane | github-pr | shell | note
    probe:
      mode: "shell"
      argv: ["gh", "pr", "view", "1540", "--repo", "shllai/hexokit", "--json", "state,mergedAt,mergeable"]
      fields: ["state", "mergedAt", "mergeable"]
    check_every: "5m"
    done_when: 'state == "MERGED"'
    then: null
    scope:
      pr: 1540
      repo: "/Users/sahil/code/shllai/hexokit"
    last: {}
    seen: []
    notes: []
    reported: []
    answered_note_at: ""
    quiet: null
    checked_at: null
    unchanged: 0
    failures: 0
    paused: false
    done_at: null
    added_at: "2026-12-26T17:20:00Z"
    updated_at: "2026-12-26T17:20:00Z"
branch_map:
  261226-ki7c-unified-host-operator-state:
    branch: "261226-ki7c-unified-host-operator-state"
    repo: "/Users/sahil/code/shllai/hexokit"
    workspace: "host-operator"
last_check_at: "2026-12-26T17:25:00Z"
workspace_last_check_at:
  host-operator: "2026-12-26T17:25:00Z"
workspace_missing_since: {}
plan_done: {}
```

Key schema rules:
- **Closed-set `WatchKind`** (`code-quality.md`): `WatchKindPane = "pane"`, `WatchKindGitHubPR = "github-pr"`, `WatchKindShell = "shell"`, `WatchKindNote = "note"`, with `ParseWatchKind(string) (WatchKind, error)`. Retired kinds (`linear`, `slack`, `task`) are rejected on `Add` / `Update`.
- **Canonical attempt key `plan:<ws>:<KEY>`**:
  - `AttemptID(workspace, issueKey string) string` → `"plan:" + workspace + ":" + strings.ToUpper(strings.TrimSpace(issueKey))` (e.g., `plan:host-operator:SHL-22`).
  - `ParseAttemptID(id string) (workspace, issueKey string, ok bool)`.
  - `WorktreeNameFor(attempt Attempt) string`: because `:` is illegal in git branch names (`git check-ref-format --branch`) and problematic on macOS paths, a `plan:<ws>:<KEY>` attempt derives worktree/branch name `plan-<lower(KEY)>` (e.g., `plan-shl-22`), matching `planmachine`'s existing PR branch matching; non-plan attempt IDs sanitize `:` → `-`.
- **Shared `UpstreamResultSnapshot`** (`{Hash, Summary}`) moves into `internal/operator` (re-exported via type alias in `internal/autopilot`) so `Attempt` owns it directly with zero import cycle.
- **No `depends_on` anywhere** in `Attempt` or `Watch` (per D2 / SHL-17).
- **Unique ID namespace across `attempts` and `watches`**: adding a watch whose ID collides with an existing attempt (or vice versa) is rejected.
- **Shared observation/note helpers**: `Note`, `PendingInstruction`, `PendingFailure`, `QuietStreak`, `QuietReset`, `RecordRunEnd`, `AddNote`, `SetPaused`, `Show`, `List` operate uniformly across both `Attempts` and `Watches` by ID (with optional workspace filter).

### 3. Zero Projection Sync & Inline PR Tracking (`internal/autopilot`, `internal/operator`)

- **Delete `.autopilot.yaml` & all projection scaffolding**:
  - Remove `enginefile.go`'s `.autopilot.yaml` load/write, `engineState`, `engineItem`, `engineView`, `overlayPaneFacts`, `applyEngineItem`, `upsertProjection`, `removeProjection`, `projectionScope`, `migrateEngineState`, `scopeProjected`, `scopePRTracked`, `scopeEngineDone`, `ActPRTracked` (or keep `ActPRTracked` for inline PR attach reporting), and rule rows `X0` and `X1`.
  - `internal/autopilot` reads and mutates `operator.Attempt` records directly inside `state.yaml` via `operator.Load(env.StatePath)` / `operator.Mutate(env.StatePath, ...)`, filtered to `attempt.Workspace == env.Server`.
- **Per-workspace pass lock**:
  - `passLockPath(statePath, server)` uses `<dir>/pass-<server>.lock` (mode `0600`, non-blocking `flock`), where `<server>` defaults to `"default"` and is validated with `validate.ValidateServerName`.
  - Concurrent workspaces run `autopilot.Step` / `Enqueue` without blocking each other (aligned with SHL-23), while `state.yaml.lock` is held only for brief atomic state writes (never across `git`/`gh`/`wt`/`tmux` subprocesses).
- **Simplified rule table (`Q1`–`Q5` only)**:
  - `Q1` (`QueueDone` & (`attempt.DoneAt == nil` || `needsPRTrack(attempt)`)): `ActionRecordDone` — writes `attempt.DoneAt` once, then (for `deliverable != result`) runs `gh pr view <branch> --json number,url,state,headRefName`, verifies `headRefName == branch`, and writes `attempt.PR` directly on the `Attempt` record (`OPEN` → `Number`, `RepoNWO`, `CheckEvery: "5m"`, `DoneWhen: 'state == "MERGED"'`, mode-gated `Then`; `MERGED`/`CLOSED` → `Terminal: "merged"|"closed"`). Zero separate `pr-<n>` watch item created; zero `pr_tracked` split!
  - `Q2` (`QueuePending`): `ActionSpawn` — writes `attempt.Spawning`, spawns via `riff` using `WorktreeNameFor(attempt)`, and attaches `Pane`, `PanePID`, `Session`, `Worktree`, `Branch`, `BaseSHA`, clearing `Spawning`, directly on the `Attempt` in one `Mutate`.
  - `Q3` (`QueueSpawnUnknown` & not escalated): `ActionEscalate` — writes dedupe key into `attempt.Escalated` and appends `by: run` note into `attempt.Notes` in the same `Mutate`.
  - `Q4` (`QueueDead` & `!attempt.Respawned`): `ActionRespawn`.
  - `Q5` (`QueueDead` & `attempt.Respawned`): `ActionSkip` + escalate.
- **Direct observation of `Attempt` in `operator.Check`**:
  - Phase 1 (lock-free) observes both `Attempt` records (pane snapshot for unfinished attempts with `Pane != ""`, plus due shell probe on inline `Attempt.PR` when `DoneAt != nil && PR != nil && PR.Terminal == ""` and not paused) and `Watch` records (`pane`, `github-pr`, `shell`, `note`).
  - Phase 2 (single `Mutate`) applies pane baselines (updating `attempt.Change`, `attempt.Stage`, `attempt.Agent`, `attempt.DoneAt`, `BranchMap`), inline `Attempt.PR` probe results (with `retainUnknownMergeability`), watch probe results, condition sets (`reported`), `LastCheckAt`, and `WorkspaceLastCheckAt[server]`.
  - Expose `CheckHost(ctx, path, servers, opts) (HostCheckResult, error)` alongside workspace-scoped `Check(ctx, server, opts)` / `CheckAt(ctx, path, server, opts)` so SHL-23 can sweep all live workspaces in one call with zero schema changes.

### 4. Follow D2 (`SHL-17`): Retire Standalone `depends_on` Queues

- **`internal/autopilot`**:
  - Remove implicit predecessor chaining (`prevSameRepo` / `prevAny`) in `Enqueue`.
  - Reject any stdin JSON entry with non-empty `depends_on` (`*operator.InvalidError`: `"standalone autopilot depends_on queues are retired; use Linear Plan Machine blocks edges for multi-step DAGs"`). Empty/omitted `depends_on` is accepted cleanly so callers like `planmachine` continue working smoothly.
  - Delete `QueueHeld`, `observeReadiness`, `unmetDep`, `mergeAutoBarrier`, `depPRExists`, `depMerged`, `checkNoDependents`, and the `depends_on` fallback in `spawn.go` (`prepareWorktree` / `stackedBase` use `needs_code_from` + `stack_strategy` exclusively).
  - `RemoveDead` / `RemoveRetryable` / `Remove` drop the unfinished-dependents check (Linear owns DAG edges).
- **`internal/operator` & `cmd/xk`**:
  - Remove `DependsOn` from `Watch` schema, remove `unknown_dep` condition from `check_conditions.go`, remove `held` state from `listState`, and remove `--depends-on` from `xk operator track add` / `update` (returning a clear usage error if passed or removing the flag — let's remove the flag cleanly and update `cmd/xk/operator_track.go` help text + `docs/site/skill/operator.md`, synced to `cmd/xk/skill/operator.md` via `scripts/sync-skill.sh` so `TestSkillTopicCommandsResolve` passes).

### 5. Automatic GC of Stale Workspace Entries (`internal/operator/gc.go`)

- **`GCWorkspace(path, workspace string) (GCResult, error)`** — immediate atomic removal inside `Mutate` when a workspace is explicitly retired:
  - Removes all `Attempts` with `Workspace == workspace`.
  - Removes all `Watches` with `Workspace == workspace`. Host-wide watches (`Workspace == ""`) are **never** removed.
  - Removes `WorkspaceLastCheckAt[workspace]`, `WorkspaceMissingSince[workspace]`, `PlanDone` entries prefixed `<workspace>:`, and `BranchMap` entries with `Workspace == workspace`.
  - Returns `GCResult{RemovedAttempts, RemovedWatches}` and returns `errNoWrite` when nothing matched.
  - Wired into `api/servers.go` (`handleServerKill`) right after `s.tmux.KillServer(body.Name)` succeeds (best-effort warning on error so GC never breaks server kill).
- **`GCStaleWorkspaces(path string, liveWorkspaces []string, grace time.Duration) (GCResult, error)`** — automatic background sweep for workspaces retired outside the HTTP API (e.g., `tmux -L ws kill-server`, `xk mux reap`):
  - **Fail-closed**: never called when `ListServers` fails; if `liveWorkspaces` is trusted:
    - For every workspace present in `liveWorkspaces`: delete `WorkspaceMissingSince[ws]`.
    - For every non-empty workspace referenced in `Attempts`, `Watches`, `WorkspaceLastCheckAt`, `PlanDone`, or `BranchMap` that is NOT in `liveWorkspaces`:
      - If `grace <= 0`: purge immediately (same logic as `GCWorkspace`).
      - If `grace > 0` (default `DefaultStaleWorkspaceGrace = 5 * time.Minute`): record `WorkspaceMissingSince[ws] = now` on first miss; once `now - missing_since >= grace`, purge the workspace and remove its `WorkspaceMissingSince` entry.
  - Wired into `cron.Deps.LoopGC` (invoked from `cron.Tick` with its already-fetched `live` server list; wired in `cmd/xk/cron_operator_loop.go` to `operator.GCStaleWorkspaces`).

### 6. One-Time Migration from Legacy `<slug>.yaml` / `<slug>.autopilot.yaml` (`internal/operator/migrate.go`)

- **`WorkspaceFromSlug(slug string) string`**: exact bijection inverting `cron.FabOperatorSlug`: `"default"` → `"default"`; otherwise unescape `--` → `-` and single `-` → `/`, prepend `/`, and return `filepath.Base(socketPath)`.
- **`MigrateLegacy(statePath string) (MigrationResult, error)`**:
  - Acquires `state.yaml.lock`; loads `state.yaml`; if `st.MigratedLegacy` is already `true`, returns immediately with no write.
  - Scans `filepath.Dir(statePath)` for legacy `<slug>.yaml` and `<slug>.autopilot.yaml` files (excluding `state.yaml`, `*.lock`, `*.migrated`, `*.notify.json`, and subdirectories), grouped by `<slug>` in deterministic sorted order.
  - For each `<slug>` (with `ws := WorkspaceFromSlug(slug)`):
    - Reads `<slug>.autopilot.yaml` (if present) and `<slug>.yaml` (if present). A corrupt legacy file records a warning in `MigrationResult.Warnings` and is skipped without aborting other workspaces.
    - **Attempts**: each `queue` entry in `<slug>.autopilot.yaml` merges with its matching projection in `<slug>.yaml` (carrying over `notes`, `reported`, `quiet`, `answered_note_at`, `stage`, `agent`, `pane_pid`, `change`, `branch`, `paused`, `done_at`, `checked_at`, `unchanged`, `failures`). Legacy `plan-<key>` IDs normalize to `plan:<ws>:<KEY>` with `IssueKey: <KEY>`. If `pr_tracked` named a `pr-<n>` ledger item in `<slug>.yaml`, fold that item's PR fields into inline `attempt.PR` and mark the ledger item consumed; if `pr_tracked` was `"merged"` or `"closed"`, set `attempt.PR = &AttemptPR{Terminal: pr_tracked}`. Drop `projected` and `depends_on`. Never clobber an ID already present in `state.yaml`.
    - **Watches**: remaining items in `<slug>.yaml` of kind `pane`, `github-pr`, `shell`, or `note` migrate into `st.Watches` with `Workspace: ws` (dropping `depends_on`; disambiguating cross-workspace ID collisions as `<ws>:<id>`). Retired kinds (`linear`, `slack`, `task`) or invalid items are skipped with a warning.
    - **Auxiliary state**: merge `branch_map` (adding absent keys with `Workspace: ws`), set `workspace_last_check_at[ws]` (advancing host `last_check_at` to the max timestamp), and copy `plan_done` under `<ws>:<group>`.
  - Sets `st.MigratedLegacy = true` and writes `state.yaml` atomically (`fsatomic.WriteFile`, mode `0600`).
  - **Only after** the atomic rename succeeds, renames each migrated legacy file `<f>` → `<f>.migrated` and removes legacy `<slug>.yaml.lock` / `<slug>.autopilot.lock` best-effort. Crash-safe before or after the rename.
- Invoked automatically at daemon startup (`cmd/xk/serve.go`) and lazily inside `Mutate` when targeting `state.yaml` with `!st.MigratedLegacy`.

### 7. Consumer Integration Across Backend & CLI

- **`internal/planmachine`**:
  - `AutopilotItemID(workspace, issueKey)` (or `AttemptID(workspace, issueKey)`) uses `operator.AttemptID(workspace, issueKey)` (`plan:<ws>:<KEY>`).
  - `cmd/xk/plan_tick.go` passes `operator.HostStatePath()` as `apEnv.StatePath` with `Server: server`.
  - Remove empty `DependsOn` wiring where no longer needed.
- **`internal/operatorloop`**:
  - `runner.go`, `exec.go`, `judgment.go`, `idle_recheck.go`, `seed.go`, `notes.go` read/write `operator.HostStatePath()`.
  - `judgmentSet` reads `Attempt` records directly from `*operator.State` (removing the separate `OwnedIDs` / `QueueEntries` `.autopilot.yaml` file reads) and evaluates `prChangeNeedsJudgment` for both `Attempt` inline-PR `changed` deltas and `Watch{Kind: github-pr}` `changed` deltas.
  - `StateFileExists(ctx, server)` returns `true` when `state.yaml` exists and holds any `Attempt`, `Watch`, or `WorkspaceLastCheckAt` entry for `server` (so unrelated workspaces do not spuriously seed `operator-loop` cron entries).
- **`internal/cron/watchlist.go` & `internal/sessions/operatorstate.go` & `api/operator_notes.go`**:
  - `cron.ParseOperatorStateForWorkspace(data, workspace)` parses unified `state.yaml` (`attempts:` + `watches:` matching `workspace`) into `cron.OperatorState` (`[]cron.TrackedItem`), while `ParseOperatorState` preserves tolerant legacy `tracked:`/`monitored:` parsing for fab's fallback file.
  - `sessions.ReadOperatorStateForServer(ctx, server)` reads `operator.HostStatePath()` whenever `state.yaml` exists on disk (no fallback to fab's file once `state.yaml` exists; fab's file read only while `state.yaml` does not exist).
  - `GET /api/operator/notes` and `POST /api/operator/notes` read/write `state.yaml` and resolve IDs across both `Attempts` and `Watches`.
- **`internal/ghhooks`**:
  - `DefaultSource()` loads `operator.HostStatePath()` once and matches `Attempt` (inline `PR` + repo/branch) and `Watch` (`github-pr` + `pane`) entries per live server.
- **`cmd/xk`**:
  - `operator_track.go`, `operator_check.go`, `operator_brief.go`, `operator_adopt.go`, `operator_autopilot.go`, `operator_run_exec.go`: route through `operator.HostStatePath()` with `-L/--server` scoping the workspace (`Workspace` field on new watches/attempts, filter on `list`/`check`/`brief`/`autopilot`).
  - Update `docs/site/skill/operator.md` and sync `app/backend/cmd/xk/skill/operator.md` via `scripts/sync-skill.sh` to remove `--depends-on` references and keep `TestSkillTopicCommandsResolve` green.

### 8. Unit & Race Tests

- Full unit tests for:
  - Unified `state.yaml` schema round-trip, `0600`/`0700` modes, `flock` sidecar locking, `ErrBusy`, unknown top-level key preservation, `AttemptID`/`ParseAttemptID`/`WorktreeNameFor`, `ParseWatchKind`.
  - `operator.Check` & `CheckHost` across `Attempt` pane diffs, inline `Attempt.PR` shell probes + `retainUnknownMergeability`, `Watch` probes (`pane`, `github-pr`, `shell`, `note`), `PendingIdleRecheck`, `RecordRunEnd`, `RenderBrief`.
  - `autopilot` `Q1`–`Q5` on unified `state.yaml` (zero `.autopilot.yaml`, zero `X0`/`X1`, inline `Attempt.PR`, per-workspace pass lock, D2 rejection of `depends_on`, safe `WorktreeNameFor` with `plan:<ws>:<KEY>`).
  - `GCWorkspace` and `GCStaleWorkspaces` (immediate kill GC, grace-window recording/reset/expiry, host-wide watch preservation, fail-closed on empty/errored server list).
  - `MigrateLegacy` (`WorkspaceFromSlug` round-trip, merging `<slug>.yaml` + `<slug>.autopilot.yaml`, `plan-<key>` → `plan:<ws>:<KEY>`, PR projection folding, retired-kind skipping with warnings, idempotency, crash safety, `*.migrated` rename).
  - Updated tests across `internal/planmachine`, `internal/operatorloop`, `internal/cron`, `internal/sessions`, `internal/ghhooks`, `api`, and `cmd/xk`.
- Explicit `-race` concurrency tests exercising concurrent `Mutate`, `Load`, `Check`, `AddNote`, `RecordRunEnd`, `GCWorkspace`, and multi-workspace `autopilot.Step` against one shared `state.yaml`, verified via `just test-backend` (which runs `go test -race`).

## Affected Memory

- `hexokit/operator-state`: (modify) Document single host-level `$XDG_STATE_HOME/hexokit/operator/state.yaml`, unified `attempts` (`plan:<ws>:<KEY>`, inline `pr`) + `watches` (`pane`, `github-pr`, `shell`, `note`, optional `workspace`) schema, retirement of `depends_on` and `linear`/`slack`/`task` kinds (D2), automatic workspace GC (`GCWorkspace`, `GCStaleWorkspaces`), and one-time legacy `<slug>.yaml` / `<slug>.autopilot.yaml` migration.
- `hexokit/operator-autopilot`: (modify) Remove `<slug>.autopilot.yaml`, projection-sync rules (`X0`/`X1`, `projected: true`, `pr_tracked` split), and standalone `depends_on` queues (D2); document direct `Attempt` writes to `state.yaml`, per-workspace pass lock, inline `Attempt.PR`, and `WorktreeNameFor`.
- `hexokit/operator-loop`: (modify) Document host `state.yaml` path, direct `Attempt` reads in `judgmentSet` (no `.autopilot.yaml` side-reads), inline-PR judgment transitions, and workspace-aware `StateFileExists` seeding.
- `hexokit/plan-machine`: (modify) Update attempt key format from `plan-<key>` to `plan:<ws>:<KEY>` and host `state.yaml` wiring (worktree/branch name remains `plan-<lower(key)>`).
- `hexokit/cron`: (modify) Document tolerant unified `state.yaml` parsing in `watchlist.go` and the `LoopGC` stale-workspace GC seam on `cron.Deps`.
- `hexokit/operator-triggers`: (modify) Document `ghhooks` reading single host `state.yaml` and matching `Attempt.PR` + `Watch` entries.
- `hexokit/api-and-sockets`: (modify) Note `handleServerKill` workspace GC hook and `GET/POST /api/operator/notes` resolving both `Attempt` and `Watch` IDs in host `state.yaml`.

## Impact

- **Go backend packages**:
  - `app/backend/internal/operator/` — `schema.go`, `store.go`, `track.go`, `check.go`, `check_pane.go`, `check_probe.go`, `check_conditions.go`, `brief.go`, `run_end.go`, `adopt.go`, `export.go`, new `gc.go`, new `migrate.go`, plus `*_test.go` and `testdata/`.
  - `app/backend/internal/autopilot/` — remove `enginefile.go` `.autopilot.yaml` I/O and `migrate.go` projection logic; update `autopilot.go`, `passlock.go`, `queue.go`, `observe.go`, `gate.go`, `rules.go`, `execute.go`, `spawn.go`, `prtrack.go`, `rm.go`, `step.go`, `status.go`, `plan_done.go`, plus `*_test.go`.
  - `app/backend/internal/planmachine/` — `prompt.go`, `tick.go`, `tick_test.go`, `tick_retry_test.go`.
  - `app/backend/internal/operatorloop/` — `runner.go`, `exec.go`, `judgment.go`, `idle_recheck.go`, `seed.go`, `notes.go`, plus `*_test.go`.
  - `app/backend/internal/cron/` — `watchlist.go`, `ticker.go` (`LoopGC` seam), `watchlist_test.go`.
  - `app/backend/internal/sessions/` — `operatorstate.go`, `operatorstate_test.go`, `sessions_test.go`.
  - `app/backend/internal/ghhooks/` — `source.go`, `match.go`, `match_test.go`, `receiver_test.go`.
  - `app/backend/api/` — `servers.go` (`handleServerKill` GC hook), `operator_notes.go`, `operator_notes_test.go`, `operator_activity.go`, `router.go`.
  - `app/backend/cmd/xk/` — `operator_track.go`, `operator_check.go`, `operator_brief.go`, `operator_adopt.go`, `operator_autopilot.go`, `operator_autopilot_admin.go`, `operator_run_exec.go`, `plan_tick.go`, `cron_operator_loop.go`, `serve.go`, `skill/operator.md` (synced from `docs/site/skill/operator.md`), plus `*_test.go`.
- **No frontend UI changes in SHL-22** (display payload shape `OperatorTrackedItem` stays compatible; UI changes live in SHL-25).
- **No MCP schema changes** (operator track/check/autopilot verbs remain CLI-only).
- **CLI transcript evidence**: Because `xk operator track` / `xk operator autopilot` help text and `--depends-on` behavior change, check Constitution § PR Evidence (`just demo` CLI transcript if CLI output/exit changes).

## Open Questions

- None blocking; minor defaults (such as the automatic background stale-workspace GC grace period) are recorded as Tentative assumptions below and can be tuned via `/fab-clarify` if desired.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Single host state file at `$XDG_STATE_HOME/hexokit/operator/state.yaml` with `0700` dir, `0600` file, `state.yaml.lock` `flock` sidecar, and `fsatomic` writes | Explicitly mandated by SHL-22 brief and Constitution II | S:98 R:70 A:95 D:98 |
| 2 | Certain | Unified schema splits into typed `attempts` (keyed `plan:<ws>:<KEY>`) and `watches` (`pane`, `github-pr`, `shell`, `note` with optional `workspace`), removing `.autopilot.yaml`, `projected: true`, `X0`/`X1`, and `pr_tracked` split | Directly specified by SHL-22 brief | S:95 R:65 A:95 D:90 |
| 3 | Certain | Retire standalone multi-step `depends_on` queues in both `autopilot` and `operator` watches; keep single-item watches and Plan Machine `needs_code_from`/`stack_strategy` | Explicitly decided by upstream SHL-17 (D2: Linear-only DAGs + single-item watches) | S:98 R:65 A:95 D:95 |
| 4 | Confident | Inline PR probe state (`Attempt.PR`) lives directly on the `Attempt` record instead of projecting a separate `pr-<n>` watch item | Eliminates the `pr_tracked` split requested by SHL-22 while keeping PR conflict/CI delta detection intact for `operator.Check` and `operatorloop.judgmentSet` | S:75 R:75 A:80 D:75 |
| 5 | Certain | Derive safe git worktree/branch name `plan-<lower(KEY)>` from canonical attempt key `plan:<ws>:<KEY>` via `WorktreeNameFor` | `:` is illegal in git branch names (`git check-ref-format --branch`) and `planmachine` PR probes already match `plan-<key>` branches | S:75 R:85 A:95 D:90 |
| 6 | Confident | Per-workspace pass lock (`pass-<ws>.lock`) beside `state.yaml`, while `state.yaml.lock` is held only during brief atomic `Mutate` calls | Prevents cross-workspace serialization during `git`/`gh`/`wt` subprocesses and aligns directly with SHL-23's per-workspace PlanTick loop | S:70 R:80 A:80 D:75 |
| 7 | Confident | One-time legacy migration recovers `<ws>` by bijectively inverting `cron.FabOperatorSlug`, writes `state.yaml` with `migrated_legacy: true` atomically first, then renames legacy files to `*.migrated` | Preserves pre-migration state for rollback/inspection, avoids re-reading migrated files, and stays crash-safe before or after the atomic rename | S:75 R:75 A:85 D:70 |
| 8 | Confident | Retired legacy watch kinds (`linear`, `slack`, `task`) are rejected for new watches and skipped with a warning during legacy migration | SHL-22 and SHL-17 enumerate the watch kind set as `pane`, `github-pr`, `shell`, `note` | S:75 R:80 A:80 D:70 |
| 9 | Confident | Background stale-workspace GC uses a 5-minute grace window (`workspace_missing_since`) while explicit `POST /api/servers/kill` GCs the workspace immediately | Protects against transient reboot/autorestore races for externally stopped servers while keeping explicit server retirement instant; easily tuned via constant/parameter | S:45 R:90 A:75 D:45 |

9 assumptions (4 certain, 5 confident, 0 tentative, 0 unresolved).
