# Plan: Unified Host-Level Operator State (`state.yaml`)

**Change**: 261226-ki7c-unified-host-operator-state
**Intake**: `intake.md`

## Requirements

### Operator State: Single Host-Level Store

#### R1: Host-Level File Path, Permissions, Locking, and Atomicity
The operator state store MUST persist all host operator state in a single plain YAML file at `<apphome.StateDir()>/operator/state.yaml` (`$XDG_STATE_HOME/hexokit/operator/state.yaml`), exposed via `operator.HostStatePath()`. Directory mode MUST be `0700`, data and lock file modes MUST be `0600`. Every write MUST acquire an exclusive `flock` on the sidecar `<path>.lock` (`state.yaml.lock`, polling up to 5s before returning `ErrBusy`), re-read the data file inside the lock (external writes win per Constitution II), and publish via `fsatomic.WriteFile`. Reads (`operator.Load`) MUST be lock-free, returning an empty initialized `*State` when the file is absent and an error naming the path when unparsable. No subprocess (`git`, `gh`, `wt`, `tmux`) SHALL ever run while holding `state.yaml.lock`.

- **GIVEN** no `state.yaml` exists under `$XDG_STATE_HOME/hexokit/operator/`
- **WHEN** `operator.Load` reads `HostStatePath()`
- **THEN** it returns an empty `*State` with `Version == 2`, empty `Attempts`, empty `Watches`, and empty `BranchMap`, creating no directory or file
- **GIVEN** two concurrent writers call `operator.Mutate` on the same `state.yaml`
- **WHEN** both execute under `go test -race`
- **THEN** writes serialize via `state.yaml.lock`, both mutations survive (re-read inside lock), the resulting file has mode `0600`, and lock-free `Load` readers never observe a partial write

#### R2: Unified `attempts` + `watches` Schema & Canonical Attempt Keys
`state.yaml` (`version: 2`) MUST carry typed top-level sections: `attempts` (`[]Attempt`), `watches` (`[]Watch`), `branch_map` (`map[string]BranchMapEntry`), `last_check_at` (`string`, omitempty), `workspace_last_check_at` (`map[string]string`, omitempty), `workspace_missing_since` (`map[string]string`, omitempty), `plan_done` (`map[string]string`, omitempty), and `migrated_legacy` (`bool`, omitempty), while preserving unknown top-level keys verbatim.

- `Attempt` records MUST be keyed `plan:<ws>:<KEY>` via `operator.AttemptID(workspace, issueKey)` (parsed by `ParseAttemptID`) and MUST carry: identity (`id`, `workspace`, `issue_key`, `group`), orthogonal execution contract (`repo`, `change`, `task`, `plain`, `bare`, `runner`, `deliverable`, `needs_code_from`, `stack_strategy`, `auto_merge`, `merge_mode`, `base`, `stop_stage`, `spawned_by`), crash/retry guards and bindings (`spawning`, `respawned`, `skipped`, `failed_worktree`, `reuse_worktree`, `reuse_branch`, `worktree`, `branch`, `base_sha`, `pane`, `pane_pid`, `session`, `stage`, `agent`, `done_at`, `paused`, `escalated`, `upstream_results` via shared `operator.UpstreamResultSnapshot`), inline PR observation (`pr: *AttemptPR` with `number`, `repo_nwo`, `terminal`, `check_every`, `done_when`, `then`, `last`, `checked_at`, `unchanged`, `failures`), and triage/observation fields (`reported`, `quiet`, `answered_note_at`, `notes`, `checked_at`, `unchanged`, `failures`, `added_at`, `updated_at`).
- `WorktreeNameFor(attempt)` MUST derive a git-safe worktree/branch name (`plan-<lower(KEY)>` for `plan:<ws>:<KEY>` attempts, sanitizing `:` → `-` for non-plan IDs) so `:` never reaches `git`/`wt` branch names.
- `Watch` records MUST use a closed-set `WatchKind` type (`pane`, `github-pr`, `shell`, `note`) with `ParseWatchKind`, carry an optional `workspace` (`""` = host-wide; required for `pane` watches), and hold `probe`, `check_every`, `done_when`, `then`, `scope` (with free-form `memo`), `last`, `seen`, `notes`, `reported`, `answered_note_at`, `quiet`, `checked_at`, `unchanged`, `failures`, `paused`, `done_at`, `added_at`, `updated_at`.
- IDs MUST be unique across `attempts` and `watches` combined. `AddNote`, `SetPaused`, `Show`, `List`, and `RecordRunEnd` MUST operate uniformly across both `Attempts` and `Watches` by ID.

- **GIVEN** an `Attempt` with `AttemptID("host-operator", "SHL-22")` and a `Watch` with `Kind: WatchKindGitHubPR` and `Workspace: ""`
- **WHEN** written via `Mutate` and read back via `Load`
- **THEN** all fields round-trip losslessly, `Attempt.ID == "plan:host-operator:SHL-22"`, `WorktreeNameFor(attempt) == "plan-shl-22"`, and `AddNote` / `RecordRunEnd` update either record cleanly by ID
- **GIVEN** a caller attempts to add a `Watch` with retired kind `linear`, `slack`, or `task` or with an ID colliding with an existing `Attempt`
- **WHEN** `operator.Add` runs
- **THEN** it returns `*operator.InvalidError` and writes nothing

### Autopilot & Check: Zero Projection Sync & Inline PR Observation

#### R3: Direct `Attempt` Execution in `internal/autopilot` (Zero Projection Sync)
`internal/autopilot` MUST read and mutate `operator.Attempt` records directly inside `state.yaml` via `operator.Load` / `operator.Mutate`, filtered to `attempt.Workspace == env.Server`. Separate `<slug>.autopilot.yaml` engine files, `projected: true`, projection sync helpers (`engineView`, `overlayPaneFacts`, `upsertProjection`, `removeProjection`, `projectionScope`, `migrateEngineState`), rule rows `X0` and `X1`, and the `pr_tracked` / separate `pr-<n>` watch projection split MUST be removed.

- Pass serialization MUST use a per-workspace non-blocking `flock` at `<dir>/pass-<ws>.lock` (mode `0600`) so distinct workspaces run passes concurrently without blocking each other while `state.yaml.lock` is never held across subprocesses.
- The rule table MUST consist strictly of `Q1`–`Q5`:
  - `Q1` (`QueueDone` & (`attempt.DoneAt == nil` || `needsPRTrack(attempt)`)): `record-done` writes `done_at` once and populates inline `attempt.PR` directly (`OPEN` → `Number`, `RepoNWO`, `CheckEvery: "5m"`, `DoneWhen: 'state == "MERGED"'`, mode-gated `Then`; `MERGED`/`CLOSED` → `Terminal: "merged"|"closed"`), verifying exact `headRefName == branch`.
  - `Q2` (`QueuePending`): `spawn` writes `spawning`, spawns using `WorktreeNameFor(attempt)`, and attaches `pane`, `pane_pid`, `session`, `worktree`, `branch`, `base_sha` directly onto the `Attempt`.
  - `Q3` (`QueueSpawnUnknown` & not escalated): `escalate` records dedupe key in `attempt.Escalated` and `by: run` note in `attempt.Notes` atomically.
  - `Q4` (`QueueDead` & `!respawned`): `respawn`.
  - `Q5` (`QueueDead` & `respawned`): `skip` + escalate.

- **GIVEN** a pending `Attempt` `plan:ws-a:SHL-22` in `state.yaml`
- **WHEN** `autopilot.Step` spawns and later observes completion with an `OPEN` PR `#1540`
- **THEN** no `.autopilot.yaml` file is created, no separate `pr-1540` watch is created in `watches`, `attempt.DoneAt` and inline `attempt.PR` (`number: 1540`, `repo_nwo`, `then`) are persisted directly on `plan:ws-a:SHL-22`, and `Step` passes on `ws-a` and `ws-b` do not block each other's pass lock

#### R4: Unified `operator.Check` & `CheckHost` over Attempts, Inline PRs, and Watches
`operator.Check(ctx, server, opts)` / `CheckAt(ctx, path, server, opts)` MUST observe both `Attempts` (for `Workspace == server`) and `Watches` (for `Workspace == server`, plus `Workspace == ""` host-wide watches when `server == ""` or via `CheckHost`) in two phases (lock-free Phase 1 observe, single `Mutate` Phase 2 apply):

- For unfinished `Attempts` with a live `Pane` and for `WatchKindPane` watches: run pane diff (`pane_death`, `pane_mismatch`, `agent_exited`, change appear/switch, `branch_map`, built-in completion, `stage_advance`, `review_fail`, `agent_state` with `idleFloor` + sibling rule, `agent_aged` waiting ladder).
- For finished `Attempts` carrying an inline open `Attempt.PR` (`PR != nil && PR.Terminal == ""` and not paused) and for due `WatchKindGitHubPR` / `WatchKindShell` watches: run the argv-only 10s shell probe sequentially under the check budget with `retainUnknownMergeability` before diffing `last`, emitting `changed` (with `first: true` on empty prior `last`) and `done` (when `done_when` holds, setting `PR.Terminal` or `DoneAt`) keyed to the attempt's or watch's own ID.
- Record `LastCheckAt` and `WorkspaceLastCheckAt[server]` in the same atomic `Mutate`.
- `PendingIdleRecheck(st, server, windows)` MUST scan both `Attempts` and `pane` `Watches` for `server` against `WorkspaceLastCheckAt[server]` (falling back to `LastCheckAt`).
- `CheckHost(ctx, path, servers, opts)` MUST sweep all supplied live workspaces plus host-wide watches in one call, returning per-workspace deltas ready for SHL-23.

- **GIVEN** a done `Attempt` `plan:ws-a:SHL-22` with inline `PR{Number: 1540, RepoNWO: "shllai/hexokit"}` whose `mergeStateStatus` transitions from `CLEAN` to `DIRTY`
- **WHEN** `operator.CheckAt` runs for `ws-a`
- **THEN** it probes `gh pr view 1540 --repo shllai/hexokit --json state,mergedAt,mergeable,isDraft,mergeStateStatus`, updates `attempt.PR.Last` and `attempt.PR.CheckedAt` in `state.yaml`, and emits a `DeltaChanged` delta with `ID: "plan:ws-a:SHL-22"` and `Fields["mergeStateStatus"]`

### Decision D2 (`SHL-17`): Retire Standalone `depends_on` Queues

#### R5: Linear-Only DAGs + Single-Item Watches
Per upstream decision SHL-17 (D2), standalone multi-step `depends_on` queues MUST be retired in both `internal/autopilot` and `internal/operator`:

- `autopilot.Enqueue` MUST NOT implicitly chain entries onto predecessors and MUST reject any entry carrying a non-empty `depends_on` with `*operator.InvalidError` naming Linear Plan Machine `blocks` edges. Empty or omitted `depends_on` MUST be accepted cleanly.
- `QueueHeld`, `observeReadiness`, `unmetDep`, `mergeAutoBarrier`, `depPRExists`, `depMerged`, `checkNoDependents`, and the `depends_on` branch fallback in `spawn.go` MUST be removed; code inheritance uses `needs_code_from` + `stack_strategy` exclusively.
- `Watch` MUST carry no `DependsOn` field, `check_conditions.go` MUST emit no `unknown_dep` condition, `listState` MUST emit no `held` state, and `xk operator track add` / `update` MUST remove `--depends-on` (updating help text and `docs/site/skill/operator.md`, synced to `app/backend/cmd/xk/skill/operator.md` via `scripts/sync-skill.sh`).

- **GIVEN** a JSON queue entry with `"depends_on": ["a1"]` piped to `xk operator autopilot queue`
- **WHEN** `autopilot.Enqueue` validates the input
- **THEN** it returns `*operator.InvalidError` (CLI exit 2) pointing to Linear Plan Machine and writes nothing
- **GIVEN** two entries queued without `depends_on`
- **WHEN** `autopilot.Enqueue` persists them
- **THEN** neither entry is chained onto the other and both derive `QueuePending` immediately

### Lifecycle: Workspace GC & One-Time Legacy Migration

#### R6: Automatic GC of Stale Workspace Entries
`internal/operator` MUST provide two atomic workspace GC functions:

- `GCWorkspace(path, workspace string) (GCResult, error)` MUST immediately purge all `Attempts` and `Watches` with `Workspace == workspace`, `WorkspaceLastCheckAt[workspace]`, `WorkspaceMissingSince[workspace]`, `<workspace>:` entries in `PlanDone`, and `BranchMap` entries with `Workspace == workspace`, while NEVER touching host-wide watches (`Workspace == ""`). It MUST be wired into `api/servers.go` (`handleServerKill`) right after `KillServer` succeeds (best-effort warning on error).
- `GCStaleWorkspaces(path string, liveWorkspaces []string, grace time.Duration) (GCResult, error)` MUST clear `WorkspaceMissingSince[ws]` for every workspace in `liveWorkspaces`, stamp `now` on first miss for any non-empty workspace absent from `liveWorkspaces`, and purge workspaces absent for `>= grace` (`grace <= 0` purges immediately; `DefaultStaleWorkspaceGrace = 5 * time.Minute`). It MUST NEVER run when server enumeration fails. It MUST be wired into `cron.Deps.LoopGC` (invoked from `cron.Tick` with its live server list, wired in `cmd/xk/cron_operator_loop.go`).

- **GIVEN** `state.yaml` contains attempts and watches for `ws-old`, watches for `ws-live`, and a host-wide watch (`workspace: ""`)
- **WHEN** `GCWorkspace(path, "ws-old")` runs (or `GCStaleWorkspaces` runs after `grace` elapses with `liveWorkspaces = ["ws-live"]`)
- **THEN** all `ws-old` attempts, watches, and workspace metadata are removed, while `ws-live` entries and the host-wide watch remain untouched
- **GIVEN** `ws-temp` disappears for 2 minutes and then reappears in `liveWorkspaces` before the 5-minute grace expires
- **WHEN** `GCStaleWorkspaces` runs
- **THEN** `workspace_missing_since["ws-temp"]` is cleared and zero `ws-temp` entries are removed

#### R7: One-Time Migration from Legacy `<slug>.yaml` & `<slug>.autopilot.yaml`
`operator.MigrateLegacy(statePath string) (MigrationResult, error)` MUST perform a crash-safe, idempotent, one-time migration of legacy per-workspace files in `filepath.Dir(statePath)` into `state.yaml`, guarded by `migrated_legacy: true` under `state.yaml.lock`:

- `WorkspaceFromSlug(slug string) string` MUST bijectively invert `cron.FabOperatorSlug` (`"default"` → `"default"`; unescape `--` → `-` and single `-` → `/`, prepend `/`, take `filepath.Base`).
- For each discovered `<slug>` (excluding `state.yaml`, `*.lock`, `*.migrated`, `*.notify.json`, subdirs) in sorted order:
  - Merge `<slug>.autopilot.yaml` `queue:` items with their matching `<slug>.yaml` projection (`notes`, `reported`, `quiet`, `answered_note_at`, `stage`, `agent`, `pane_pid`, `change`, `branch`, `paused`, `done_at`, `checked_at`, `unchanged`, `failures`) into `Attempt` records with `Workspace: ws`. Normalize legacy `plan-<key>` IDs to `plan:<ws>:<KEY>` with `IssueKey: <KEY>`. Fold any `pr_tracked` ledger `pr-<n>` item into inline `Attempt.PR` (and consume that ledger item so it is not duplicated into `Watches`); map terminal `pr_tracked` (`merged`/`closed`) to `Attempt.PR.Terminal`. Drop `projected` and `depends_on`.
  - Migrate remaining supported ledger items (`pane`, `github-pr`, `shell`, `note`) into `Watches` with `Workspace: ws` (dropping `depends_on`; disambiguating cross-workspace ID collisions as `<ws>:<id>`). Skip retired kinds (`linear`, `slack`, `task`) and corrupt legacy files with warnings without aborting other workspaces.
  - Merge `branch_map` (adding absent keys with `Workspace: ws`), `workspace_last_check_at[ws]` (advancing `last_check_at`), and `plan_done` (`<ws>:<group>`). Never clobber existing IDs in `state.yaml`.
- Write `state.yaml` atomically with `migrated_legacy: true` FIRST, and ONLY AFTER rename succeeds rename migrated legacy files to `*.migrated` and remove legacy `*.lock` files best-effort.
- Invoked at daemon startup (`cmd/xk/serve.go`) and lazily inside `Mutate` when targeting `state.yaml` with `!st.MigratedLegacy`.

- **GIVEN** legacy files `tmp-tmux--501-my--ws.yaml` (carrying a pane projection with notes, a projected `pr-41` item, an ad-hoc `note` item, and a retired `linear` item) and `tmp-tmux--501-my--ws.autopilot.yaml` (carrying `plan-shl-22` with `pr_tracked: pr-41` and `upstream_results`)
- **WHEN** `MigrateLegacy` runs
- **THEN** `state.yaml` holds `migrated_legacy: true`, `Attempt` `plan:my-ws:SHL-22` with preserved notes, `upstream_results`, and folded inline `PR{Number: 41}`, the ad-hoc `note` in `Watches` with `workspace: my-ws`, a warning for the skipped `linear` item, legacy files renamed to `*.migrated`, and a second `MigrateLegacy` call is a no-op

### Consumer Integration & Concurrency Verification

#### R8: Backend & CLI Consumer Wiring onto Unified `state.yaml`
All existing backend packages and CLI verbs MUST operate cleanly on the unified host `state.yaml` with zero broken surfaces ahead of SHL-23/24:

- `internal/planmachine` (`prompt.go`, `tick.go`) and `cmd/xk/plan_tick.go`: use `operator.AttemptID(workspace, issueKey)` (`plan:<ws>:<KEY>`) and `operator.HostStatePath()`.
- `internal/operatorloop` (`runner.go`, `exec.go`, `judgment.go`, `idle_recheck.go`, `seed.go`, `notes.go`): read/write `operator.HostStatePath()`; `judgmentSet` reads `Attempt` records directly from `*operator.State` (evaluating `prChangeNeedsJudgment` for both `Attempt` inline-PR deltas and `WatchKindGitHubPR` deltas without secondary `.autopilot.yaml` reads); `StateFileExists(ctx, server)` returns `true` only when `state.yaml` exists and holds any `Attempt`, `Watch`, or `WorkspaceLastCheckAt` for `server`.
- `internal/operator/brief.go` & `adopt.go`: `RenderBrief` renders `Attempts` (including their execution metadata directly, without requiring an external `Queue` map) and `Watches`; `Adopt` imports fab's legacy file into `state.yaml` `Watches` for the target workspace (dropping `depends_on` and retired kinds).
- `internal/cron/watchlist.go`, `internal/sessions/operatorstate.go`, `api/operator_notes.go`: tolerant display reader (`ParseOperatorStateForWorkspace`) parses unified `state.yaml` (`attempts` + `watches` matching `workspace`) into `cron.OperatorState` (`[]cron.TrackedItem`), keeping fab fallback only when `state.yaml` does not exist; `GET/POST /api/operator/notes` resolve IDs across both `Attempts` and `Watches`.
- `internal/ghhooks` (`source.go`, `match.go`): loads single host `state.yaml` and matches `Attempt` (inline `PR` + repo/branch) and `Watch` (`github-pr` + `pane`) per live server.
- `cmd/xk` (`operator_track.go`, `operator_check.go`, `operator_brief.go`, `operator_adopt.go`, `operator_autopilot.go`, `operator_autopilot_admin.go`, `operator_run_exec.go`, `cron_operator_loop.go`, `serve.go`): wire `HostStatePath()`, `-L/--server` workspace scoping, startup migration, and GC hooks.

- **GIVEN** a Plan Machine dispatch on workspace `host-operator` for `SHL-22`, followed by `operator.Check`, `operatorloop.Exec`, `sessions.ReadOperatorStateForServer`, `GET/POST /api/operator/notes`, and `ghhooks.Match`
- **WHEN** all execute against the single host `state.yaml`
- **THEN** every consumer reads and writes `plan:host-operator:SHL-22` consistently with zero `.autopilot.yaml` files and all unit + race tests in `just test-backend` pass

#### R9: Concurrency and Race Verification
Concurrent operations against a single host `state.yaml` — parallel `Mutate`, `Load`, `CheckAt`, `AddNote`, `RecordRunEnd`, `GCWorkspace`, and multi-workspace `autopilot.Step` — MUST pass cleanly under `go test -race` (`just test-backend`) with zero data races, zero lost writes, and zero lock deadlocks.

- **GIVEN** 8 goroutines concurrently mutating distinct workspaces (`ws-1`..`ws-4`), appending notes, running `CheckAt`, running `autopilot.Step`, and calling `Load` on one shared `state.yaml`
- **WHEN** executed under `go test -race`
- **THEN** all operations complete with zero race detector warnings, valid YAML on every `Load`, and no lost mutations

### Non-Goals

- Decoupled host-level daemon `PlanTick` + bounded-parallel triage loop (`SHL-23`) — SHL-22 provides `CheckHost` and per-workspace pass locks as clean hooks, but does not rewrite the daemon cron loop yet.
- Singleton Host Operator chat launcher on `rk-daemon/_rk-operator` & Conductor retirement (`SHL-24`).
- Frontend `PLANS` sidebar, `/plan/$id` Operator tab, or `⌘J` Quake Drawer changes (`SHL-25`, `SHL-27`).
- Multi-host `owner_host` fencing & peer federation (`SHL-26`).

### Design Decisions

#### Single Host `state.yaml` with Typed `attempts` + `watches`
**Decision**: Replace per-workspace `<slug>.yaml` + `<slug>.autopilot.yaml` with one host-level `$XDG_STATE_HOME/hexokit/operator/state.yaml` (`version: 2`) holding typed `attempts` (`plan:<ws>:<KEY>`) and `watches` (`pane`, `github-pr`, `shell`, `note`).
**Why**: Eliminates all 2N-file projection sync (`projected: true`, `X0`/`X1`, `engineView`, `overlayPaneFacts`), removes socket-slug fragility on workspace rename/stop, and gives SHL-23's host-level loop one Constitution-II-compliant durable source.
**Rejected**: Keeping two files per workspace or moving to SQLite (violates Constitution II plain-file rule and preserves projection drift).
*Introduced by*: 261226-ki7c-unified-host-operator-state

#### Inline `Attempt.PR` Replaces `pr_tracked` Split
**Decision**: Store an attempt's discovered PR probe state directly on `Attempt.PR` instead of projecting a separate `pr-<n>` watch item linked via `pr_tracked` and `scope.item`.
**Why**: One record owns the attempt's full lifecycle (spawn → pane diff → completion → PR CI/conflict probing → merge) with zero cross-record drift and direct access to `auto_merge`/`merge_mode` in `judgmentSet`.
**Rejected**: Keeping synthetic `pr-<n>` watch projections (retains the exact split SHL-22 removes).
*Introduced by*: 261226-ki7c-unified-host-operator-state

#### Safe Worktree Naming from Canonical `plan:<ws>:<KEY>`
**Decision**: Keep canonical attempt keys as `plan:<ws>:<KEY>` in `state.yaml`, and derive git worktree/branch names via `WorktreeNameFor` (`plan-<lower(KEY)>`).
**Why**: Git forbids `:` in branch names (`git check-ref-format --branch`) and `planmachine` PR probes match `plan-<key>` branches; decoupling state identity from branch name lets multi-workspace keys stay unambiguous without breaking git or macOS paths.
**Rejected**: Using `plan:<ws>:<KEY>` verbatim as a git branch name (rejected by git) or dropping `<ws>` from the state key (collides across workspaces).
*Introduced by*: 261226-ki7c-unified-host-operator-state

#### Per-Workspace Pass Lock Beside Host `state.yaml.lock`
**Decision**: Keep `state.yaml.lock` for brief atomic `Mutate` calls only, and serialize `autopilot` passes per workspace via `<dir>/pass-<ws>.lock`.
**Why**: Subprocesses (`git`/`gh`/`wt`/`tmux`) never hold `state.yaml.lock`, and concurrent workspaces never serialize each other's spawns (preparing directly for SHL-23).
**Rejected**: One global pass lock across all workspaces (serializes unrelated plans) or holding `state.yaml.lock` across subprocesses (starves notes/checks into `ErrBusy`).
*Introduced by*: 261226-ki7c-unified-host-operator-state

### Deprecated Requirements

#### Per-Workspace `<slug>.yaml` + `<slug>.autopilot.yaml` & Projection Sync (`X0`/`X1`, `projected`, `pr_tracked`)
**Reason**: Replaced by single host-level `state.yaml` with direct `Attempt` storage and inline `Attempt.PR`.
**Migration**: Automatic one-time `operator.MigrateLegacy` on daemon startup / first `Mutate`, renaming migrated files to `*.migrated`.

#### Standalone Multi-Step `depends_on` Queues & Retired Watch Kinds (`linear`, `slack`, `task`)
**Reason**: Upstream decision SHL-17 (D2) assigns all multi-step DAGs to Linear Plan Machine and narrows ad-hoc watches to `pane`, `github-pr`, `shell`, `note`.
**Migration**: `MigrateLegacy` drops legacy `depends_on` edges and skips retired kinds with warnings; `autopilot.Enqueue` rejects non-empty `depends_on` with a pointer to Linear Plan Machine.

## Tasks

### Phase 1: Core Unified State Schema & Store

- [x] T001 Implement unified `version: 2` schema (`Attempt`, `AttemptPR`, `UpstreamResultSnapshot`, `Watch`, `WatchKind` + `ParseWatchKind`, `AttemptID`/`ParseAttemptID`/`WorktreeNameFor`, `State`) and host store (`HostStatePath`, `Load`, `Mutate`, `state.yaml.lock`, `0700`/`0600`, `fsatomic`) in `app/backend/internal/operator/schema.go` and `app/backend/internal/operator/store.go` with unit tests in `schema_test.go` and `store_test.go` <!-- R1, R2 --> <!-- rework: remove unused IndexOfWatch helper (zero-call-sites) -->
- [x] T002 Implement one-time legacy migration (`WorkspaceFromSlug`, `MigrateLegacy`, lazy `Mutate` hook for `state.yaml`, `*.migrated` rename) and workspace GC (`GCWorkspace`, `GCStaleWorkspaces`, `DefaultStaleWorkspaceGrace`) in `app/backend/internal/operator/migrate.go` and `app/backend/internal/operator/gc.go` with full unit tests in `migrate_test.go` and `gc_test.go` <!-- R6, R7 --> <!-- rework: guard MigrateLegacy to return early without creating operator/ or writing state.yaml when no legacy files exist and state.yaml is absent (fixes TestHomeMigrationPickupE2E and fab fallback) -->

### Phase 2: Operator Verbs, Check, Brief, and Autopilot Rewrite

- [x] T003 Update `internal/operator` operations (`Add`, `Update`, `Observe`, `Remove`, `List`, `Show`, `AddNote`, `SetPaused`, `RecordRunEnd`, `RenderBrief`, `Adopt`, `export.go`, `scope.go`) to operate uniformly on `State.Attempts` and `State.Watches`, removing `DependsOn`/`unknown_dep`/`held` and retired kinds (`linear`/`slack`/`task`), in `app/backend/internal/operator/track.go`, `run_end.go`, `brief.go`, `adopt.go`, `export.go`, `scope.go` and update their tests and `testdata/` <!-- R2, R5, R8 --> <!-- rework: move recordPanePID out of Mutate in Update so no tmux subprocess runs under state.yaml.lock; remove unused WatchDone helper; update brief_rules.md for inline Attempt.PR -->
- [x] T004 Rewrite `operator.Check`, `CheckAt`, `CheckHost`, and `PendingIdleRecheck` to observe both `Attempts` (pane diff + inline `Attempt.PR` shell probe with `retainUnknownMergeability`) and `Watches` (`pane`, `github-pr`, `shell`, `note`), recording `WorkspaceLastCheckAt`, in `app/backend/internal/operator/check.go`, `check_pane.go`, `check_probe.go`, `check_conditions.go` and update `check*_test.go` <!-- R4, R5 --> <!-- rework: use distinct condition key for inline PR terminal done vs agent done in attemptConditions so PR-merged DeltaDone is never suppressed -->
- [x] T005 Rewrite `internal/autopilot` to read/write `operator.Attempt` records directly in `state.yaml` with per-workspace pass lock (`pass-<ws>.lock`), removing `.autopilot.yaml`, `projected: true`, `X0`/`X1`, `pr_tracked` split (replacing with inline `Attempt.PR`), and standalone `depends_on` queues (D2) across `app/backend/internal/autopilot/autopilot.go`, `passlock.go`, `enginefile.go`, `migrate.go`, `queue.go`, `observe.go`, `gate.go`, `rules.go`, `execute.go`, `spawn.go`, `prtrack.go`, `rm.go`, `step.go`, `status.go`, `plan_done.go` and update all `app/backend/internal/autopilot/*_test.go` <!-- R3, R5 --> <!-- rework: fix buildAttempts loop-outer ws mutation bug in queue.go (use per-iteration entryWS) -->

### Phase 3: Consumer Integration Across Backend, API, and CLI

- [x] T006 Update `internal/planmachine` (`prompt.go`, `tick.go`, `tick_test.go`, `tick_retry_test.go`) and `app/backend/cmd/xk/plan_tick.go` to use canonical `operator.AttemptID(workspace, issueKey)` (`plan:<ws>:<KEY>`) and `operator.HostStatePath()` <!-- R2, R8 -->
- [x] T007 Update `internal/operatorloop` (`runner.go`, `exec.go`, `judgment.go`, `idle_recheck.go`, `seed.go`, `notes.go` and `*_test.go`) to read/write `operator.HostStatePath()`, evaluate `Attempt` + inline-PR judgment directly without `.autopilot.yaml` side-reads, and check workspace presence in `StateFileExists` <!-- R4, R8 --> <!-- rework: normalize server via operator.ServerLabel(server) in StateFileExists -->
- [x] T008 [P] Update tolerant display reader, session projection, notes API, and server-kill GC hook in `app/backend/internal/cron/watchlist.go`, `app/backend/internal/cron/ticker.go` (`LoopGC` seam), `app/backend/internal/sessions/operatorstate.go`, `app/backend/api/operator_notes.go`, `app/backend/api/servers.go`, `app/backend/api/router.go` and their `*_test.go` files <!-- R6, R8 -->
- [x] T009 [P] Update `internal/ghhooks` (`source.go`, `match.go`, `match_test.go`, `receiver_test.go`) to load single host `state.yaml` and match `Attempt` (inline `PR` + repo/branch) and `Watch` (`github-pr` + `pane`) entries per live server <!-- R8 -->
- [x] T010 Update CLI doors and daemon wiring in `app/backend/cmd/xk/operator_track.go`, `operator_check.go`, `operator_brief.go`, `operator_adopt.go`, `operator_autopilot.go`, `operator_autopilot_admin.go`, `operator_run_exec.go`, `cron_operator_loop.go`, `serve.go` (startup `MigrateLegacy`, `LoopGC` wiring), `docs/site/skill/operator.md` + `scripts/sync-skill.sh` (`app/backend/cmd/xk/skill/operator.md`), and all `cmd/xk/*_test.go` <!-- R5, R6, R7, R8 --> <!-- rework: clean stale prose in operator_autopilot.go, operator_brief.go, plan_tick.go and verify TestHomeMigrationPickupE2E -->

### Phase 4: Concurrency / Race Suite & Full Backend Qualification

- [x] T011 Add dedicated multi-workspace `-race` concurrency tests in `app/backend/internal/operator/race_test.go` and `app/backend/internal/autopilot/race_test.go` exercising concurrent `Mutate`, `Load`, `CheckAt`, `AddNote`, `RecordRunEnd`, `GCWorkspace`, and parallel multi-workspace `autopilot.Step` against one shared `state.yaml` <!-- R1, R9 -->
- [x] T012 Run `just lint` and `just test-backend` (which runs `go test -race ./...`) and `just test-demo` (if CLI demos touch operator commands), fixing any remaining lint, `exhaustive`, or test failures <!-- R8, R9 --> <!-- rework: verify TestHomeMigrationPickupE2E, just lint, and full affected -race tests green -->

## Execution Order

- T001 blocks T002, T003, T004, T005
- T003 and T004 block T005
- T005 blocks T006, T007, T010, T011
- T008 and T009 can run in parallel once T001–T004 are complete
- T006, T007, T008, T009, T010 block T011 and T012

## Acceptance

### Functional Completeness

- [x] A-001 R1: `operator.HostStatePath()` resolves `$XDG_STATE_HOME/hexokit/operator/state.yaml`; dir mode `0700`, file/lock mode `0600`; `Mutate` locks `state.yaml.lock`, re-reads inside lock, writes via `fsatomic.WriteFile`; `Load` is lock-free
- [x] A-002 R2: `state.yaml` (`version: 2`) persists typed `attempts` (keyed `plan:<ws>:<KEY>` with all required crash/retry guards, `upstream_results`, inline `pr`, `reported`, `quiet`, `answered_note_at`, `notes`) and `watches` (`WatchKind` closed set: `pane`, `github-pr`, `shell`, `note` with optional `workspace`), plus `WorktreeNameFor` producing git-safe `plan-<lower(KEY)>`
- [x] A-003 R3: `internal/autopilot` reads/writes `Attempt` records directly in `state.yaml` using per-workspace pass lock `pass-<ws>.lock`, populates inline `Attempt.PR` in `Q1`, and creates zero `.autopilot.yaml` or synthetic `pr-<n>` watch items
- [x] A-004 R4: `operator.Check`, `CheckAt`, `CheckHost`, and `PendingIdleRecheck` observe `Attempts` (pane diff + inline `Attempt.PR` probe with `retainUnknownMergeability`) and `Watches`, persisting `WorkspaceLastCheckAt` in one atomic `Mutate`
- [x] A-005 R5: Standalone multi-step `depends_on` queues are rejected in `autopilot.Enqueue` (`*operator.InvalidError` naming Linear Plan Machine) and removed from `Watch` schema, `Check`, and `xk operator track` CLI/skill
- [x] A-006 R6: `GCWorkspace` (wired to `handleServerKill`) and `GCStaleWorkspaces` (wired to `cron.Deps.LoopGC` with fail-closed behavior and grace window) remove retired workspace entries while preserving live workspaces and host-wide (`workspace: ""`) watches
- [x] A-007 R7: `MigrateLegacy` bijectively inverts `FabOperatorSlug` via `WorkspaceFromSlug`, merges legacy `<slug>.autopilot.yaml` + `<slug>.yaml` (folding `pr_tracked` into `Attempt.PR`, normalizing `plan-<key>` → `plan:<ws>:<KEY>`, skipping retired kinds with warnings), writes `state.yaml` atomically with `migrated_legacy: true`, then renames migrated files to `*.migrated`
- [x] A-008 R8: `internal/planmachine`, `internal/operatorloop`, `internal/cron/watchlist.go`, `internal/sessions`, `internal/ghhooks`, `api/operator_notes.go`, `api/servers.go`, and `cmd/xk` all operate on unified `state.yaml` with `just test-backend` and `TestSkillTopicCommandsResolve` passing
- [x] A-009 R9: Dedicated multi-workspace concurrency tests pass under `go test -race` (`just test-backend`) with zero races or lost writes

### Behavioral Correctness

- [x] A-010 R3: `autopilot` rule table has strictly `Q1`–`Q5` with zero unmatched reachable states (verified by table test)
- [x] A-011 R4: Inline `Attempt.PR` field changes (e.g. `mergeStateStatus` → `DIRTY`, `state` → `MERGED`) emit `DeltaChanged`/`DeltaDone` under `plan:<ws>:<KEY>` and route through `operatorloop.judgmentSet` using the attempt's own `auto_merge`/`merge_mode`
- [x] A-012 R7: Re-running `MigrateLegacy` after `migrated_legacy: true` is a zero-write no-op and never clobbers existing IDs in `state.yaml`

### Removal Verification

- [x] A-013 R3: No code path reads or writes `.autopilot.yaml`; `projected: true`, `X0`, `X1`, `engineView`, `overlayPaneFacts`, `upsertProjection`, `removeProjection`, and `pr_tracked` split are completely removed
- [x] A-014 R5: `QueueHeld`, `observeReadiness`, `mergeAutoBarrier`, `depPRExists`, `depMerged`, `unknown_dep`, `--depends-on`, and retired watch kinds (`linear`, `slack`, `task`) are removed from active schema and CLI surface

### Scenario Coverage

- [x] A-015 R2, R3: Plan Machine dispatch + retry (`RemoveDead`/`RemoveRetryable`) + upstream drift detection exercised end-to-end with `plan:<ws>:<KEY>` keys and safe `plan-<lower(KEY)>` worktree names
- [x] A-016 R6: Both immediate retirement (`GCWorkspace` on server kill) and background grace-window expiry + transient-reappearance reset (`GCStaleWorkspaces`) are covered by unit tests
- [x] A-017 R7: Legacy migration covers multi-workspace pairs, `pr_tracked` folding (`pr-<n>`, `merged`, `closed`), projection note/quiet/reported preservation, cross-workspace ID collision disambiguation, corrupt-file resilience, and idempotent re-runs

### Edge Cases & Error Handling

- [x] A-018 R1, R6: `GCStaleWorkspaces` is never called on `ListServers` failure; `operator.Check` errors cleanly on dead tmux server without fabricating `pane_death`
- [x] A-019 R2, R5: Invalid `WatchKind`, invalid `AttemptID`/workspace name, colliding IDs across `attempts` and `watches`, and non-empty `depends_on` return `*operator.InvalidError` (CLI exit 2) with zero state written

### Code Quality

- [x] A-020 Pattern consistency: New code follows naming, error-handling, and package conventions of surrounding Go packages (`internal/operator`, `internal/autopilot`)
- [x] A-021 Closed-set types: `WatchKind` (and any new closed enum) is a named Go type with constants and `Parse*` function; switches pass `exhaustive` (`just lint`)
- [x] A-022 No unnecessary duplication: Existing utilities (`internal/fsatomic`, `internal/filelock`, `internal/apphome`, `internal/validate`, `internal/tmux`) reused rather than duplicated
- [x] A-023 Comment discipline: Comments explain invariants and non-obvious "why" without narrating lines or citing change IDs / PR numbers

### Security

- [x] A-024 R1: All subprocess calls (`git`, `gh`, `wt`, `tmux`) use `exec.CommandContext` with explicit argv slices and timeouts — zero shell strings; workspace names and branch names are validated before reaching paths or argv; state dir is `0700` and state/lock files are `0600`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/internal/operator/schema.go:61` (`KindNames`) — legacy constant alias for `WatchKindNames` with zero remaining call sites in the repository
- `app/backend/internal/autopilot/enginefile.go:56,82-89,106` (`QueueSnapshotItem.PRTracked`) — legacy string field synthesizing `"pr-<n>"` / terminal PR status on `QueueSnapshotItem` with zero readers now that `QueueSnapshotItem.PR` carries `*operator.AttemptPR`

## Deferred Findings

- should-fix — `app/backend/cmd/xk/operator_track.go:630-632` — `xk operator track list --json` returns only `watches` (dropping `attempts`), whereas human `list` prints both attempts and watches

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Single host state file `$XDG_STATE_HOME/hexokit/operator/state.yaml` with `0700` dir, `0600` file, `state.yaml.lock` `flock` sidecar, `fsatomic` writes | Explicitly mandated by SHL-22 brief and Constitution II | S:98 R:70 A:95 D:98 |
| 2 | Certain | Unified `version: 2` schema splits into `attempts` (keyed `plan:<ws>:<KEY>`) and `watches` (`WatchKind`: `pane`, `github-pr`, `shell`, `note` with optional `workspace`) | Directly specified by SHL-22 brief and `code-quality.md` closed-set rule | S:95 R:65 A:95 D:90 |
| 3 | Certain | Retire standalone multi-step `depends_on` queues in `autopilot` and `operator` watches; keep Plan Machine `needs_code_from`/`stack_strategy` | Explicitly decided by upstream SHL-17 (D2) | S:98 R:65 A:95 D:95 |
| 4 | Confident | Inline PR probe state (`Attempt.PR`) replaces `pr_tracked` + separate `pr-<n>` projection | Eliminates projection split while keeping PR conflict/CI delta detection intact | S:75 R:75 A:80 D:75 |
| 5 | Certain | `WorktreeNameFor` maps `plan:<ws>:<KEY>` → `plan-<lower(KEY)>` for git branch/worktree names | `:` is illegal in git branch names and `planmachine` PR probes match `plan-<key>` | S:75 R:85 A:95 D:90 |
| 6 | Confident | Per-workspace pass lock (`pass-<ws>.lock`) beside `state.yaml`, keeping `state.yaml.lock` strictly for brief atomic `Mutate` | Avoids cross-workspace blocking and prepares for SHL-23's per-workspace PlanTick loop | S:70 R:80 A:80 D:75 |
| 7 | Confident | One-time legacy migration bijectively inverts `cron.FabOperatorSlug`, atomically writes `state.yaml` with `migrated_legacy: true` first, then renames legacy files to `*.migrated` | Crash-safe before or after atomic rename and preserves pre-migration files for inspection | S:75 R:75 A:85 D:70 |
| 8 | Confident | Retired legacy watch kinds (`linear`, `slack`, `task`) rejected on new watches and skipped with warnings during migration | SHL-22 and SHL-17 restrict watch kinds to `pane`, `github-pr`, `shell`, `note` | S:75 R:80 A:80 D:70 |
| 9 | Confident | Background stale-workspace GC uses a 5-minute grace window (`workspace_missing_since`) while explicit `POST /api/servers/kill` GCs immediately | Protects against reboot/autorestore races while keeping explicit workspace retirement instant | S:45 R:90 A:75 D:45 |

9 assumptions (4 certain, 5 confident, 0 tentative).
