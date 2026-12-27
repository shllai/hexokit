# Plan: HexoKit Plain-File Workspace/Tab Store and Legacy Bridge

**Change**: 261227-ccfm-grid-workspace-store-legacy-bridge
**Intake**: `intake.md`

## Requirements

### Storage Primitives: Atomic Durability & State-Home Paths

#### R1: Crash-Safe Atomic File Writes and State-Home Resolvers
`internal/fsatomic` SHALL provide `WriteFileSync(path, data, perm)` that writes to a sibling `.tmp-<pid>-<attempt>` file (`O_WRONLY|O_CREATE|O_EXCL`), calls `f.Sync()` before `Close()`, atomically publishes via `os.Rename()`, and calls `dir.Sync()` on the parent directory, plus `CleanTempFiles(path)` to purge orphaned `.tmp-*` siblings under lock. `internal/apphome` SHALL expose `GridDir()` (`<state>/grid`), `MuxDir()` (`<state>/mux`), and `AgentStateDir()` (`<state>/agent-state`).

- **GIVEN** a target path inside an existing directory with stale `.tmp-*` litter from a prior crashed PID
- **WHEN** a locked writer runs `fsatomic.CleanTempFiles(path)` followed by `fsatomic.WriteFileSync(path, data, 0600)`
- **THEN** orphaned `.tmp-*` files are removed and `path` atomically contains `data` with file and parent directory synced to disk
- **AND** existing `fsatomic.WriteFile` behavior for other callers remains unchanged.

### Grid Store: Schema, IDs, Validation, CAS, Idempotency & Undo Ring

#### R2: Schema v1, Prefixed ULIDs, Closed-Set Enums, and Single-Placement Invariants
`internal/gridstore` SHALL implement Schema v1 plain-file JSON models (`HostDoc`, `WorkspaceDoc`, `Tab`, `LayoutNode`, `Surface`, `Resource`, `TerminalResource`, `WebviewResource`, `VSCodeResource`, `GuiResource`) using prefixed Crockford Base32 ULIDs (`ws_`, `tab_`, `stk_`, `sfc_`, `res_`), closed-set named Go enum types with `Parse*` and `String()` (`SurfaceKind`, `LayoutNodeType`, `SplitDir`, `TerminalLiveState`, `SurfaceLiveState`, `CloseMode`, `StoreHealth`), strict input allowlists (`ValidateID`, `ValidateWorkspaceSlug`, `ValidateTag`, `ValidateOpID`, `hexomux.ValidateMuxID`), and `ValidateWorkspace(doc)` enforcing the 1:1 live single-placement invariant, `tab_order`/`tabs` bijection, valid `StackNode`/`SplitNode` weights summing to 1.0, and first-class empty workspaces (`tab_order: []`) and zero-terminal tabs.

- **GIVEN** a `WorkspaceDoc` containing an empty `tab_order: []` or a tab containing only `webview`, `vscode`, and `gui` surfaces
- **WHEN** `ValidateWorkspace` validates the document
- **THEN** validation succeeds with zero terminal resources required
- **AND** any document placing the same `surface_id` in two stacks, referencing the same `resource_id` from two surfaces, or carrying an invalid path/ID token is rejected before write.

#### R3: Per-File Locking, External-Writes-Win, CAS `expected_rev`, Idempotency Ring, Corrupt-File Safety, and Closed-Tab Undo Ring
Every `Store` mutation (`MutateHost`, `MutateWorkspace`) SHALL acquire a persistent per-file `flock` sidecar (5s timeout), clean orphaned `.tmp-*` files, re-read JSON fresh from disk so external writes win, check the bounded 128-entry `idempotency/<ws_id|host>.json` ring by `op_id` BEFORE CAS (returning the committed prior result on matching SHA-256 request digest or `*IdempotencyConflictError` on mismatched digest), verify `expected_rev == current.rev` (returning `*RevConflictError` with `current_rev` and fresh document on mismatch), validate invariants, increment `rev`, and atomically persist idempotency and document files via `fsatomic.WriteFileSync` (`0600`) before returning. Corrupt JSON SHALL return `*CorruptError{Path, Err}` and MUST NEVER be overwritten. `grid/closed/<ws_id>/<unix-nanos>.json` SHALL retain up to 10 recently-closed entries (oldest pruned, nanosecond collision bump).

- **GIVEN** a workspace at `rev = 5` on disk
- **WHEN** a mutation arrives with `expected_rev = 4`
- **THEN** the store rejects the write with `*RevConflictError` carrying `CurrentRev = 5` and leaves disk unchanged
- **WHEN** a mutation succeeds with `op_id = "op-1"` and `expected_rev = 5` (advancing to `rev = 6`) and the client retries the same `op_id = "op-1"` with the same payload digest and `expected_rev = 5`
- **THEN** the store returns the original committed result (`IdempotentReplay: true`) without re-applying the mutation
- **WHEN** `op_id = "op-1"` is retried with a different payload digest
- **THEN** the store rejects the request with `*IdempotencyConflictError`
- **WHEN** an external process edits `<ws_id>.json` directly to `rev = 7` or writes corrupt JSON
- **THEN** the next read/mutation observes `rev = 7` (external edit wins), and corrupt JSON surfaces `*CorruptError` without being overwritten.

#### R4: Atomic Layout Tree Operations, Cross-Tab Moves, and Separate View-vs-Resource Lifetimes
`internal/gridstore` SHALL support layout tree operations (`InsertIntoStack`, `SplitStack`, `DetachSurface`, `MoveSurface`, `ReorderStackSurfaces`, `SetSplitWeights`, `SelectSurface`, `FocusStack`) and deterministic DFS ordering (`DFSStacks`, `DFSSurfaces`). `MoveSurface` between two tabs in the same workspace SHALL detach from source (pruning empty stacks and collapsing single-child `SplitNode`s upward) and insert into target within a single atomic `<ws_id>.json` write without restarting or signaling any `hexomuxd` terminal. Closing with `CloseDetach` SHALL remove the `Surface` while keeping the `Resource` in `workspace.resources` (unattached); closing with `CloseTerminate` SHALL close terminal PTYs on `hexomuxd`, remove `Surface` and `Resource`, and push an entry to `grid/closed/<ws_id>/`, while never terminating host `code-server` or `rk-gui`.

- **GIVEN** a workspace with Tab A holding a live terminal surface (in a 2-way split) and Tab B holding a webview surface
- **WHEN** `MoveSurface` moves the terminal surface from Tab A into Tab B
- **THEN** Tab A collapses its single-child split, Tab B gains the terminal surface, `workspace.rev` increments by exactly 1 in a single atomic rename, and the live terminal retains the identical `(mux_id, terminal_id, incarnation, shell_pid)`
- **WHEN** the terminal surface is closed with `CloseDetach`
- **THEN** the surface disappears from Tab B while the `Resource` remains in `workspace.resources` and its PTY stays running in `hexomuxd`.

### Live Runtime: Lazy `hexomuxd` Supervisor, Agent Sidecars & Reconciliation

#### R5: Lazy Per-Workspace `hexomuxd` Supervisor & Go Daemon Restart Survival
`MuxManager` SHALL resolve `<state>/mux/<mux_id>/hexomux.sock` via `hexomux.SocketResolver` (validating `mux_id`), MUST NOT start `hexomuxd` for empty workspaces or non-terminal tabs, and SHALL lazily spawn `hexomuxd --state-dir <dir> --shards 2` (plus `--no-manifest` when `workspace.ephemeral == true`) via `exec.CommandContext` with explicit argv and `SysProcAttr{Setsid: true}` under a `<state>/mux/<mux_id>.start.lock` flock only when a workspace creates its first terminal. `DialExisting` SHALL dial without spawning. Shutting down or restarting the Go server SHALL leave all `hexomuxd` processes and PTYs running.

- **GIVEN** an empty workspace and a workspace with only a webview tab
- **WHEN** both workspaces are created and reconciled
- **THEN** zero `hexomuxd` processes are spawned
- **WHEN** a terminal surface is created in a workspace, and the Go server subsequently shuts down and restarts against the same state directory
- **THEN** `hexomuxd` remains alive with the exact same `(terminal_id, incarnation, shell_pid)` and the restarted Go server reconnects cleanly.

#### R6: Live Reconciliation (`hexomuxd` + `manifest.json` + Agent Sidecars) & Two-Phase Lifecycle
`ReconcileWorkspace` and `ReconcileHost` SHALL read `WorkspaceDoc` fresh from disk (surfacing `store_state: "corrupt"` on corrupt JSON without mutating disk), dial each referenced `mux_id` via `DialExisting` with bounded timeouts, call `ListTerminals` (and `DescribeTerminal` when `CapTerminalMetadata` is negotiated), read `$XDG_STATE_HOME/hexokit/agent-state/<mux_id>/<terminal_id>.json` sidecars, and fall back to read-only `manifest.json` inspection only when `hexomuxd` is unreachable. Every terminal resource SHALL classify honestly into `live | exited | restorable | missing | daemon_unavailable`, unreferenced `hexomuxd` terminals SHALL appear in `unattached_terminals`, detached `workspace.resources` entries SHALL appear in `detached_resources`, and non-terminal surfaces SHALL classify honestly (`ready | blocked | unreachable | code_server_unavailable | gui_unavailable`). Two-phase terminal create SHALL best-effort close leaked PTYs on store-commit failure; respawn on `restorable`/`exited` SHALL preserve `terminal_id` and atomically record `incarnation+1` in `WorkspaceDoc`.

- **GIVEN** a real `hexomuxd` running with manifest persistence enabled and a workspace tab bound to a running terminal
- **WHEN** `hexomuxd` is killed and restarted on the same state directory
- **THEN** `ReconcileWorkspace` reports the terminal as `restorable` (never auto-launched) with saved `cwd`/`argv` metadata
- **WHEN** `RespawnResource` is invoked on that restorable resource
- **THEN** `hexomuxd` respawns the same `terminal_id` with `incarnation + 1`, `WorkspaceDoc.resources[resId].terminal.last_incarnation` updates atomically, and subsequent reconciliation reports `live`.

### HTTP Surface: Uniform `/api/grid/*` Endpoints

#### R7: Uniform GET/POST Grid HTTP API Coexisting with Legacy Tmux Routes
`app/backend/api/grid_store.go` and `api/router.go` SHALL register uniform `GET`/`POST` endpoints under `/api/grid/*` (Constitution §IX) covering host listing, workspace CRUD/order, reconciled workspace reads (by `ws_id` or `slug`), tab CRUD/order/close, surface add/move/close, layout updates, resource respawn/attach, recently-closed list/reopen, and `/api/grid/resolve`. Stale `expected_rev` SHALL return HTTP `409 Conflict` with `{error, code: "rev_conflict", current_rev, workspace|host}`; mismatched `op_id` digest SHALL return HTTP `409 Conflict` with `{error, code: "idempotency_conflict"}`. Existing tmux `/api/*` and `/ws/terminals` routes SHALL remain untouched.

- **GIVEN** an `api.Server` wired with a `gridstore.Service`
- **WHEN** clients issue `POST` mutations with valid `expected_rev` and `op_id`, stale `expected_rev`, or duplicate `op_id`
- **THEN** valid writes succeed durably (`200`), stale revisions return `409` with `current_rev` and current state, matching `op_id` retries replay cleanly (`200`), and legacy tmux routes continue serving unchanged.

### Legacy Compatibility Bridge

#### R8: Canonical & Legacy Tab URL Bridge
`internal/tabaddr` SHALL parse and format Grid canonical URLs (`<origin>/{workspace_slug}/{tab_id}[#<surface_id>|<kind>|web/<n>|%P]`) alongside existing numeric tmux URLs without breaking existing tmux parsing tests. `gridstore.ResolveTarget` and `GET /api/grid/resolve` SHALL bridge `tab_<ulid>` directly, numeric `{N}` / `@{N}` via `tab.legacy_window_id`, `#sfc_<ulid>` directly, `#%P` via `TerminalResource.legacy_pane_id`, `#web/<n>` to the n-th webview surface in DFS order, and `#tty|#terminal|#code|#vscode|#web|#webview|#gui` to the first matching surface kind in DFS order. `xk tab url` SHALL resolve `(HEXOMUX_SOCKET -> mux_id, HEXOMUX_TERMINAL_ID)` against `grid/workspaces/*.json` when invoked inside a HexoMux terminal outside `$TMUX_PANE`.

- **GIVEN** a Grid workspace `hexokit` with a tab `tab_01...` carrying `legacy_window_id: "@12"`, a terminal resource with `legacy_pane_id: "%7"`, and two webview surfaces
- **WHEN** `ResolveTarget` resolves `hexokit/@12#%7`, `hexokit/12#web/2`, and `hexokit/tab_01...#sfc_01...`
- **THEN** each resolves to the exact `{workspace_id, tab_id, surface_id, resource_id, canonical_url}`
- **AND** existing tmux `tabaddr` unit tests remain green.

#### R9: Agent Hook Sidecars, Operator `--group` Destinations, and 2-Tier Agent Presets
1. `xk agent hook` SHALL detect `HEXOMUX_TERMINAL_ID` + `HEXOMUX_SOCKET` (when `$TMUX_PANE` is absent) and atomically update `$XDG_STATE_HOME/hexokit/agent-state/<mux_id>/<terminal_id>.json` while preserving its strict exit-0 never-fail contract.
2. `internal/autopilot` and `internal/gridstore` SHALL provide a Grid spawn bridge that stamps spawned Grid tabs with `tags: [a.Group]` and `origin_group: a.Group` (plus `owner: "operator"`, `plan_issue`, `note`) with zero tmux session required, while keeping `Attempt.Group` in `operator/state.yaml` and `PlanDone` completion tracking untouched.
3. Grid agent presets SHALL resolve with 2-tier precedence `Tab.agent_preset > Workspace.agent_preset` (`"none"` → gig built-in default); `xk gig-context` SHALL check `HEXOMUX_TERMINAL_ID` + `HEXOMUX_SOCKET` against `grid/workspaces/*.json` first (falling back to `$TMUX_PANE`/`$TMUX`); and `api/gig_presets.go` rename/delete SHALL atomically sweep `grid/workspaces/*.json` alongside tmux options.

- **GIVEN** a process running with `HEXOMUX_SOCKET=<state>/mux/ws_01.../hexomux.sock` and `HEXOMUX_TERMINAL_ID=1001` (no `$TMUX_PANE`)
- **WHEN** `xk agent hook` fires and `xk gig-context` runs
- **THEN** `agent-state/ws_01.../1001.json` is atomically written (exit 0) and `xk gig-context` emits the resolved `Tab > Workspace` preset JSON
- **WHEN** an operator attempt with `Group: "plan-grid"` spawns into a Grid workspace
- **THEN** the created Grid tab carries `tags: ["plan-grid"]` and `origin_group: "plan-grid"` while `Attempt.Group` and `PlanDone` remain intact.

#### R10: `xk mux`, `xk riff`, and Read-Only Tmux Import Integration
1. `xk mux` SHALL dispatch `send`, `capture`, `kill`, `await`, and `panes` over `internal/hexomux` when targeting a HexoMux/Grid terminal (via `--mux <mux_id>`, `HEXOMUX_SOCKET`/`HEXOMUX_TERMINAL_ID` outside `$TMUX`, or a `tab_`/`sfc_`/`res_` target), keeping all tmux paths intact.
2. `xk riff` SHALL support Grid spawn (`--grid` or Grid workspace target / inside HexoMux terminal), creating worktrees via `wt create` (Constitution §III), lazily starting the workspace `hexomuxd`, spawning N `TERMINAL_CREATE` terminals, and committing one Grid `Tab` with a `SplitNode` matching `autoLayout(N)` and one `Stack` per agent terminal (mapping `--session`/`--group` to `tags` + `origin_group` and resolving `Tab > Workspace` presets).
3. `xk grid import-tmux <server>` (`gridstore.ImportTmuxSnapshot`) SHALL perform a read-only import of a tmux server's sessions/windows/panes/`@rk_*` options into a Grid workspace (recording `legacy_window_id`/`legacy_pane_id`, session-name tags, and one-time `@rk_ses_agent_preset` propagation onto tabs lacking `@rk_win_agent_preset`) without modifying tmux or `snapshots/`.

- **GIVEN** a Grid workspace backed by a real isolated `hexomuxd`
- **WHEN** `xk mux send`, `xk mux capture`, `xk mux panes`, and `xk mux kill` run against a Grid terminal target
- **THEN** text is injected via `INPUT_TEXT`/`INPUT_KEY`, live grid/scrollback text is returned via `GRID_SNAPSHOT`/`SCROLLBACK_GET`, `panes` lists live terminal metadata, and `kill` closes the terminal
- **WHEN** `xk riff --grid` spawns a 2-pane layout in a Grid workspace
- **THEN** one Grid `Tab` is persisted with a 2-child `SplitNode` and two live `hexomuxd` terminals
- **WHEN** `ImportTmuxSnapshot` imports a legacy tmux snapshot with a session preset `@rk_ses_agent_preset`
- **THEN** tabs without `@rk_win_agent_preset` inherit the session preset and the source tmux server is untouched.

### Non-Goals

- Frontend React mixed-surface layout UI and browser terminal renderer — owned by `SHL-99` (`GR2`) and `SHL-100` (`GR3`).
- Removing or mutating legacy tmux routes (`/api/servers`, `/api/sessions`, `/api/windows`, `/ws/terminals`) or `internal/snapshot` — kept intact for zero-loss rollback.
- Cross-workspace zero-restart terminal migration — schema stores `mux_id` on `TerminalResource` to enable it later without schema changes, but v1 moves are scoped within a single workspace file.
- First-class `Group` entities or Boards v2 — flattened to `tab.tags[]` + `workspace.tag_styles` per `SHL-93` (`GR-D1`).

### Design Decisions

#### Single-File Per-Workspace JSON with Per-File Flock and CAS
**Decision**: Store host summary in `grid/host.json` and each workspace's full tabs, layouts, surfaces, and resources in its own `grid/workspaces/<ws_id>.json` guarded by `<ws_id>.json.lock` (`flock`) + `expected_rev` CAS + `f.Sync()`/`os.Rename()`/`dir.Sync()`.
**Why**: Satisfies Constitution §II (plain files, durable before ack, external writes win, no DB/ORM), makes cross-tab surface moves strictly atomic in one `os.Rename()`, and allows parallel writes across distinct workspaces without global lock contention (~40–80 KB even at 256 streams).
**Rejected**: One file per tab (cannot make cross-tab moves atomic without a WAL/two-phase journal) or one monolithic host file (serializes writes across unrelated workspaces).
*Introduced by*: 261227-ccfm-grid-workspace-store-legacy-bridge

#### Idempotency Ring Evaluated Before CAS `expected_rev`
**Decision**: Store a bounded 128-entry `op_id -> {rev, digest, result_json, at}` ring in `grid/idempotency/<ws_id>.json` and check it inside the file lock before checking `expected_rev == current.rev`.
**Why**: If a client's HTTP response drops after disk commit, the client retries the exact same request carrying the original `expected_rev` and `op_id`. Checking `op_id` first replays the committed result idempotently rather than spuriously failing with `409 Conflict`, while a reused `op_id` with a different SHA-256 request digest still fails closed with `409`.
**Rejected**: Checking CAS before `op_id` (defeats retry idempotency after a post-commit drop) or unbounded in-memory dedup maps (violates Constitution §II across daemon restarts).
*Introduced by*: 261227-ccfm-grid-workspace-store-legacy-bridge

#### Lazy Detached Per-Workspace `hexomuxd` Daemons (`mux_id`)
**Decision**: Spawn one `hexomuxd` per workspace under `<state>/mux/<mux_id>/` in its own session (`Setsid: true`) lazily when the first terminal is created, storing `mux_id` directly on `TerminalResource`.
**Why**: Empty workspaces and webview/vscode/gui-only tabs consume zero `hexomuxd` processes; per-workspace daemons provide fault isolation and rolling/canary `hexomuxd` upgrades; `Setsid` guarantees `hexomuxd` survives Go daemon restarts; storing `mux_id` on `TerminalResource` enables future cross-workspace moves without schema changes.
**Rejected**: One global host `hexomuxd` (single blast radius, blocks canary upgrades) or eagerly starting `hexomuxd` on workspace creation (wastes processes on empty/webview-only workspaces).
*Introduced by*: 261227-ccfm-grid-workspace-store-legacy-bridge

## Tasks

### Phase 1: Setup

- [x] T001 Add `WriteFileSync` (`f.Sync()` + `os.Rename()` + parent `dir.Sync()`) and `CleanTempFiles` in `app/backend/internal/fsatomic/fsatomic.go` with unit tests in `app/backend/internal/fsatomic/fsatomic_test.go` <!-- R1 -->
- [x] T002 [P] Add `GridDir()`, `MuxDir()`, and `AgentStateDir()` path resolvers in `app/backend/internal/apphome/apphome.go` with unit tests in `app/backend/internal/apphome/apphome_test.go` <!-- R1 -->

### Phase 2: Core Implementation

- [x] T003 Create prefixed Crockford Base32 ULID generator/validators (`ws_`, `tab_`, `stk_`, `sfc_`, `res_`), slug/tag/op_id allowlists, closed-set enums (`Parse*`/`String()`), and Schema v1 structs in `app/backend/internal/gridstore/id.go`, `types.go`, and `schema.go` <!-- R2 -->
- [x] T004 Implement structural invariant validation (`ValidateWorkspace`, `ValidateHost`) and layout tree operations (`InsertIntoStack`, `SplitStack`, `DetachSurface`, `MoveSurface`, `ReorderStackSurfaces`, `SetSplitWeights`, `SelectSurface`, `FocusStack`, `DFSStacks`, `DFSSurfaces`) in `app/backend/internal/gridstore/validate.go` and `layout.go` with comprehensive unit tests <!-- R2, R4 -->
- [x] T005 Implement plain-file locked `Store` with per-file `flock`, orphan `.tmp-*` cleanup, external-writes-win fresh reads, bounded 128-entry `op_id` idempotency ring (checked before CAS with SHA-256 digest verification), CAS `expected_rev` conflict detection, corrupt-JSON fail-closed protection, and bounded 10-entry recently-closed undo ring in `app/backend/internal/gridstore/store.go`, `idempotency.go`, and `closed.go` with unit tests <!-- R3 --> <!-- rework: prevent host/workspace slug divergence on UpdateWorkspace slug collision; type ClosedEntry.Kind -->
- [x] T006 Implement `MuxManager` (lazy detached `Setsid` per-workspace `hexomuxd` startup under start-lock flock, `--shards 2`, `--no-manifest` for ephemeral workspaces, `DialExisting` without spawning) and `AgentStateSidecar` (`agent-state/<mux_id>/<terminal_id>.json` read/write) in `app/backend/internal/gridstore/daemon.go` and `agentstate.go` <!-- R5, R6 -->
- [x] T007 Implement live reconciliation (`ReconcileWorkspace`, `ReconcileHost` joining `WorkspaceDoc` + `hexomuxd` `ListTerminals`/`DescribeTerminal` + read-only `manifest.json` offline fallback + `HexomuxViewerRegistry` + agent-state sidecars) and two-phase terminal lifecycle service (`CreateWorkspace`, `CreateTab`, `AddSurface`, `MoveSurface`, `CloseSurface`, `CloseTab`, `UpdateLayout`, `RespawnResource`, `AttachResource`, `ReopenClosed`) in `app/backend/internal/gridstore/reconcile.go` and `service.go` <!-- R4, R5, R6 --> <!-- rework: fix ReopenClosed op_id idempotent retry before LoadClosed + close spawned PTY on replay/rollback; remove zero-call-site Service.Mux(); type UpdateLayoutReq.Action; fix MoveSurface self-stack no-op and index-0 handling -->

### Phase 3: Integration & Edge Cases

- [x] T008 Implement uniform `GET`/`POST` `/api/grid/*` HTTP handlers in `app/backend/api/grid_store.go` and wire them (plus `SetGridService` / default initialization) into `app/backend/api/router.go` without altering legacy tmux routes <!-- R7 --> <!-- rework: fix data race on Server.gridService lazy init in grid_store.go and gig_presets.go -->
- [x] T009 Extend `app/backend/internal/tabaddr/ref.go` and `tabaddr.go` for Grid canonical URLs (`/{workspace_slug}/{tab_id}[#<surface_id>|<kind>|web/<n>|%P]`), implement `gridstore.ResolveTarget` in `app/backend/internal/gridstore/resolve.go`, and update `app/backend/cmd/xk/tab_url.go` for `HEXOMUX_TERMINAL_ID`/`HEXOMUX_SOCKET` resolution with tests <!-- R8 -->
- [x] T010 Implement `xk agent hook` `HEXOMUX_*` sidecar path in `app/backend/cmd/xk/agent_hook.go`, Grid 2-tier `Tab > Workspace` preset resolution + rename/delete sweep in `app/backend/internal/gridstore/presets.go`, `app/backend/cmd/xk/gig_context.go`, and `app/backend/api/gig_presets.go`, and operator `--group` Grid spawner bridge in `app/backend/internal/gridstore/operator_bridge.go` and `app/backend/internal/autopilot/grid_spawn.go` (preserving `Attempt.Group` & `PlanDone`) with tests <!-- R9 --> <!-- rework: remove unused SweepPresetRename/SweepPresetDelete or wire them; clean up hexomuxd PID in presets_operator_test.go and autopilot/grid_spawn_test.go -->
- [x] T011 Implement `xk mux` HexoMux backend dispatch (`send`, `capture`, `kill`, `await`, `panes`) in `app/backend/cmd/xk/mux_grid.go` and existing `mux*.go` entrypoints, `xk riff` Grid split-tab spawn (`--grid` / Grid workspace / `HEXOMUX_*`) in `app/backend/internal/riff/grid.go` and `app/backend/cmd/xk/riff.go`, and read-only `xk grid import-tmux <server>` in `app/backend/internal/gridstore/import_tmux.go`, `app/backend/cmd/xk/grid.go`, and `app/backend/cmd/xk/root.go` with tests <!-- R10 --> <!-- rework: clean up hexomuxd PID in riff/grid_test.go and cmd/xk/grid_test.go; reuse tmux.FormatAgentDuration in mux_grid.go -->
- [x] T012 Write real isolated `hexomuxd` integration test suites in `app/backend/internal/gridstore/integration_test.go` and `app/backend/api/grid_store_test.go` verifying atomic cross-tab moves (unchanged `terminal_id`/`incarnation`/`shell_pid`), stale-revision `409` conflicts, external-edit wins, idempotent retries & digest mismatch `409`, empty workspaces & webview-only tabs (zero `hexomuxd`), `CloseDetach` vs `CloseTerminate`, corrupt JSON preservation, Go daemon restart survival, and `hexomuxd` restart `manifest.json` → `restorable` → `respawn` recovery <!-- R3, R4, R5, R6, R7 --> <!-- rework: add tests for ReopenClosed idempotent retry, UpdateWorkspace slug collision atomicity, and CAS rollback PTY cleanup -->

### Phase 4: Polish

- [x] T013 Run `just lint`, `just test-backend`, and `just test-backend-race` (enforcing ≤5 min target, 6 min wall timeout) and fix any lint, exhaustive-switch, race, or test issues across all touched packages <!-- R1, R2, R3, R4, R5, R6, R7, R8, R9, R10 --> <!-- rework: re-verify full lint, test-backend, and test-backend-race after rework -->

## Execution Order

- T001 and T002 run first (parallel) and unblock T005 and T006.
- T003 → T004 → T005 → T006 → T007 form the core `internal/gridstore` dependency chain.
- T008, T009, T010, and T011 depend on T007 and can be built cleanly in sequence or parallel.
- T012 validates the full stack against real isolated `hexomuxd` binaries; T013 runs full backend qualification (`just lint`, `just test-backend`, `just test-backend-race`).

## Acceptance

### Functional Completeness

- [x] A-001 R1: `fsatomic.WriteFileSync` syncs file and parent directory across atomic rename, `fsatomic.CleanTempFiles` purges `.tmp-*` litter, and `apphome.{GridDir,MuxDir,AgentStateDir}` resolve under the active state home
- [x] A-002 R2: `internal/gridstore` defines Schema v1 structs, prefixed ULIDs (`ws_`, `tab_`, `stk_`, `sfc_`, `res_`), closed-set `Parse*`/`String()` enums, strict allowlist validators, and `ValidateWorkspace` enforcing 1:1 single-placement and normalized split weights
- [x] A-003 R3: `Store` mutations use per-file `flock`, fresh disk reads (external edits win), bounded 128-entry `op_id` idempotency ring before CAS, `expected_rev` CAS conflict rejection, corrupt-JSON non-overwrite protection, and bounded 10-entry `grid/closed/<ws_id>/` undo ring
- [x] A-004 R4: Layout tree operations execute intra-tab and cross-tab moves atomically in one workspace file rename without restarting terminals, and separate `CloseDetach` (keep running unattached) from `CloseTerminate` (close PTY + push closed ring)
- [x] A-005 R5: `MuxManager` lazily spawns detached (`Setsid`) per-workspace `hexomuxd` daemons only when the first terminal is created (`--shards 2`, `--no-manifest` when ephemeral) and never terminates them on Go server shutdown
- [x] A-006 R6: `ReconcileWorkspace` and `ReconcileHost` join disk state with live/restarted `hexomuxd`, `manifest.json` offline fallback, `HexomuxViewerRegistry`, and agent-state sidecars into honest `live | exited | restorable | missing | daemon_unavailable | unattached` and non-terminal surface states
- [x] A-007 R7: Uniform `GET`/`POST` `/api/grid/*` endpoints are registered in `api/router.go` with `409 Conflict` CAS/idempotency contracts while leaving all legacy tmux endpoints and `/ws/terminals` untouched
- [x] A-008 R8: `internal/tabaddr`, `gridstore.ResolveTarget`, `GET /api/grid/resolve`, and `xk tab url` support Grid canonical URLs (`/{workspace_slug}/{tab_id}[#<frag>]`) and bridge legacy numeric `/{ws}/{N}`, `#%P`, `#web/<n>`, and `#<kind>` targets without breaking tmux URL tests
- [x] A-009 R9: `xk agent hook` writes `agent-state/<mux_id>/<terminal_id>.json` under `HEXOMUX_*` (exit 0), `autopilot` Grid spawn bridge tags tabs with `Attempt.Group` while preserving `PlanDone`, `xk gig-context` resolves `Tab > Workspace` presets under `HEXOMUX_*`, and `api/gig_presets.go` rename/delete sweeps `grid/workspaces/*.json`
- [x] A-010 R10: `xk mux` (`send`, `capture`, `kill`, `await`, `panes`) dispatches to `internal/hexomux` for Grid targets, `xk riff` spawns N terminals into one split Grid tab via `wt create` + `autoLayout(N)`, and `xk grid import-tmux` performs read-only legacy tmux import with `@rk_ses_agent_preset` propagation

### Scenario Coverage

- [x] A-011 R4: Real-`hexomuxd` integration test verifies atomic cross-tab move increments `rev` once, prunes/collapses source layout, and keeps live `(terminal_id, incarnation, shell_pid)` unchanged
- [x] A-012 R3: Tests verify stale `expected_rev` returns `409 Conflict` with `{current_rev, workspace}` without mutating disk, and external file edits win on subsequent reads/writes
- [x] A-013 R3: Tests verify idempotent `op_id` retries replay the committed result after `rev` advances and mismatched `op_id` payload digests return `409 Conflict`
- [x] A-014 R2: Tests verify empty workspaces (`tab_order: []`) and webview/vscode/gui-only tabs work with zero `hexomuxd` processes started
- [x] A-015 R5: Real-`hexomuxd` integration test verifies Go `api.Server` shutdown and restart rebuilds full workspace state from plain files while keeping running `hexomuxd` terminals live with identical `(terminal_id, incarnation, shell_pid)`
- [x] A-016 R6: Real-`hexomuxd` integration test (with manifest persistence enabled) verifies killing and restarting `hexomuxd` surfaces honest `restorable` state (never auto-launched), and respawning preserves `terminal_id`, increments `incarnation`, and updates `WorkspaceDoc.last_incarnation` atomically

### Edge Cases & Error Handling

- [x] A-017 R3: Corrupt workspace JSON surfaces `store_state: "corrupt"` with parse error and path and is never overwritten by reads or mutations
- [x] A-018 R4: `CloseDetach` leaves the terminal resource running in `detached_resources` (re-attachable without PTY restart), while `CloseTerminate` closes the PTY and records an undo entry in `grid/closed/<ws_id>/`; closing `vscode`/`gui` never stops host services
- [x] A-019 R6: Two-phase terminal create best-effort closes the created PTY if the subsequent CAS store commit fails, and unreferenced live terminals in `hexomuxd` surface in `unattached_terminals`
- [x] A-020 R9: `xk agent hook` preserves its strict exit-0 never-fail contract on invalid/unwritable `HEXOMUX_*` inputs

### Security

- [x] A-021 R2: All user-supplied IDs (`ws_id`, `tab_id`, `stk_id`, `sfc_id`, `res_id`, `mux_id`, `slug`, `op_id`, `closed_id`) are validated against strict allowlists rejecting `/`, `\`, `..`, NUL, and control characters before any filesystem path construction or subprocess execution (Constitution §I)
- [x] A-022 R5: Every `hexomuxd`, `wt`, and `tmux` subprocess call uses `exec.CommandContext` with explicit argument slices and bounded timeouts — zero shell strings (Constitution §I)

### Code Quality

- [x] A-023 Pattern consistency: New Go packages follow surrounding HexoKit conventions, named closed-set types with `Parse*` functions, and `//exhaustive:enforce` switches where appropriate
- [x] A-024 No unnecessary duplication: Reuses `internal/hexomux`, `internal/fsatomic`, `internal/apphome`, `internal/tabaddr`, `internal/wt`, and `internal/validate` instead of reimplementing utilities
- [x] A-025 Verification & Fast Feedback: `just lint`, `just test-backend`, and `just test-backend-race` all pass cleanly within the 5-minute target (6-minute wall limit) with zero database/ORM imports

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant (legacy tmux routes and snapshot code remain intentionally active for zero-loss rollback).

## Deferred Findings

- should-fix — `app/backend/cmd/xk/mux_grid.go:605-690` — `runMuxGridAwait` ignores targets beyond `args[0]` and dials a fresh `hexomuxd` socket every 150ms instead of reusing a single client / `WaitTerminal` (`TERMINAL_WAIT`).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Store workspace state in single-file-per-workspace JSON (`grid/workspaces/<ws_id>.json`) with `flock` + CAS `expected_rev` + `WriteFileSync` | Locked by `SHL-93` (`GR-D1`) and Constitution §II | S:95 R:85 A:95 D:95 |
| 2 | Confident | Place `gridstore` in `app/backend/internal/gridstore/` with HTTP handlers in `app/backend/api/grid_store.go` and CLI importer in `app/backend/cmd/xk/grid.go` | Mirrors existing package boundaries (`internal/hexomux` + `api/hexomux_ws.go`, `internal/snapshot` + `api/recovery.go`) | S:80 R:85 A:90 D:85 |
| 3 | Confident | Use `WorkspaceDoc.mux_id` defaulting to `WorkspaceDoc.id` (valid under `hexomux.ValidateMuxID`) and store `mux_id` redundantly on every `TerminalResource` | Directly satisfies `SHL-93` (`GR-D1`) per-workspace `hexomuxd` isolation and future cross-workspace tab move compatibility | S:85 R:85 A:90 D:85 |
| 4 | Confident | Keep `api/grid_store.go` non-terminal availability probes (`code-server`, `gui`) as injectable functions on `gridstore.Service` defaulting to lightweight host availability checks | Keeps `internal/gridstore` unit-testable without live `code-server` or `rk-gui` while reporting honest `code_server_unavailable` / `gui_unavailable` states | S:75 R:90 A:85 D:85 |
| 5 | Confident | Expose `xk mux` HexoMux dispatch via `--mux <mux_id>` flag, `HEXOMUX_SOCKET`/`HEXOMUX_TERMINAL_ID` auto-detection (when `$TMUX` is absent), or `tab_`/`sfc_`/`res_` target IDs | Avoids colliding with tmux `-L <server>` / `%N` targets while enabling seamless CLI usage inside and outside HexoMux terminals | S:75 R:80 A:80 D:80 |

5 assumptions (1 certain, 4 confident, 0 tentative).
