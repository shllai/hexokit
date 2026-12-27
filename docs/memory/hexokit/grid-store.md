---
type: memory
description: "HexoKit plain-file Grid workspace/tab/layout store (`internal/gridstore`), Schema v1 with prefixed ULIDs, per-file flock + CAS expected_rev + idempotency ring + closed undo ring, lazy per-workspace hexomuxd supervision, live reconciliation with manifest.json and agent-state sidecars, and legacy compatibility bridges."
---
# Grid Store (`internal/gridstore`)

**Domain**: hexokit

## Overview

`app/backend/internal/gridstore` implements HexoKit's durable plain-file store for Grid workspaces, ordered tabs, split/stack layout trees, typed surfaces, and backing resources under `$XDG_STATE_HOME/hexokit/grid/`, joined at read time with live `shllai/hexomux` (`hexomuxd`) instances, read-only `manifest.json` fallback, ephemeral `/ws/grid/terminals` viewer registrations, and Constitution X agent-state sidecars. Legacy tmux stores, routes, and `/ws/terminals` remain untouched alongside it (261227-ccfm-grid-workspace-store-legacy-bridge).

## On-Disk Layout

```text
$XDG_STATE_HOME/hexokit/
├── grid/
│   ├── host.json                      # schema_version: 1, rev, workspace_order, workspaces summary
│   ├── host.json.lock                 # persistent flock sidecar
│   ├── workspaces/
│   │   ├── <ws_id>.json               # one file per workspace (atomic cross-tab moves)
│   │   └── <ws_id>.json.lock          # per-workspace flock sidecar
│   ├── idempotency/
│   │   ├── host.json                  # bounded 128-entry op_id ring for host mutations
│   │   └── <ws_id>.json               # bounded 128-entry op_id ring for workspace mutations
│   └── closed/
│       └── <ws_id>/<unix-nanos>.json  # recently-closed tabs/surfaces undo ring (cap 10)
├── mux/
│   └── <mux_id>/                      # per-workspace hexomuxd state dir (hexomux.sock, manifest.json, hexomuxd.pid)
└── agent-state/
    └── <mux_id>/<terminal_id>.json    # Constitution X ephemeral agent-hook telemetry sidecars
```

Leaf directories resolve through `internal/apphome` (`GridDir()`, `MuxDir()`, `AgentStateDir()`).

## Schema v1, Prefixed ULIDs, and Closed-Set Enums

- **Identifiers (`id.go`)**: Monotonic millisecond Crockford Base32 26-char ULIDs (`crypto/rand` + per-ms carry) with entity prefixes `ws_` (`Workspace`), `tab_` (`Tab`), `stk_` (`Stack`), `sfc_` (`Surface`), and `res_` (`Resource`). Strict allowlists (`ValidateID`, `ValidateWorkspaceSlug`, `ValidateTag`, `ValidateOpID`, `ValidateClosedID`, plus `hexomux.ValidateMuxID`) reject `/`, `\`, `..`, NUL, and control characters before any path construction or subprocess call (Constitution §I).
- **Closed-set enums (`types.go`)**: Named Go string types with `String()` and `Parse*` functions enforced via `//exhaustive:enforce` switches:
  - `SurfaceKind`: `terminal | webview | vscode | gui`
  - `LayoutNodeType`: `split | stack`
  - `SplitDir`: `h | v`
  - `TerminalLiveState`: `live | exited | restorable | missing | daemon_unavailable | unattached`
  - `SurfaceLiveState`: `loading | ready | unreachable | blocked | code_server_unavailable | gui_unavailable`
  - `CloseMode`: `detach | terminate`
  - `StoreHealth`: `ok | corrupt`
  - `LayoutAction`: `focus_stack | select_surface | reorder_stack | set_split_weights`
  - `ClosedKind`: `tab | surface`
- **Schema (`schema.go`)**: `HostDoc` indexes `workspace_order` and `workspaces` summaries (`id`, `slug`, `name`, `mux_id`). Each `WorkspaceDoc` stores workspace metadata (`default_cwd`, `agent_preset`, `operator_root`, `plan_project`, `ephemeral`, `protected`, `tag_styles`), `tab_order`, `tabs` (carrying `tags[]`, `color`, `marker`, `flair`, `note`, `role`, `owner`, `origin_group`, `agent_preset`, `plan_issue`, `operator_run`, `operator_workspace`, `legacy_window_id`, `focused_stack_id`, `layout`), `surfaces`, and `resources` (`TerminalResource` with `mux_id`, `terminal_id`, `last_incarnation`, `spawn`, `legacy_pane_id`; `WebviewResource`; `VSCodeResource`; `GuiResource`). Empty workspaces (`tab_order: []`) and zero-terminal tabs are valid first-class states.

## Structural Invariants & Layout Tree Operations

- **Validation (`validate.go`)**: `ValidateHost` enforces schema version 1, non-negative `rev`, `workspace_order` ↔ `workspaces` bijection, valid IDs/slugs/`mux_id`s, and host-wide slug uniqueness. `ValidateWorkspace` enforces schema version 1, `tab_order` ↔ `tabs` bijection, 1:1 `Surface` → `Resource` binding (unattached `Resource` entries left by `CloseDetach` are permitted), 1:1 single-placement of every `surface_id` across all tabs, non-empty `StackNode.surface_ids` containing `active_surface_id`, `SplitNode` children `>= 2` with positive weights summing to `1.0` within `1e-6`, and valid `focused_stack_id` references.
- **Layout mutations (`layout.go`)**: `DFSStacks`, `DFSSurfaces`, `FindStack`, `FindSurfaceStack`, `NormalizeWeights`, `InsertIntoStack`, `SplitStack`, `SplitRoot` (wraps `tab.Layout` in a new root `SplitNode`), `DetachSurface` (prunes empty stacks, collapses single-child `SplitNode`s upward, repairs `focused_stack_id`), `MoveSurface` / `MoveSurfaceWithOptions` (intra-tab or cross-tab stack merge or atomic split-on-move via `SplitDir`/`SplitAfter`/`SplitRatio`/`SplitRoot` using insert-before-remove normalization; resolves empty `TargetStackID` to focused/first stack before same-stack reorder or solo-self split no-op checks), `ReorderStackSurfaces`, `SetSplitWeights`, `SelectSurface`, and `FocusStack`. Stack insertion/move/attach `Index` fields use `*int` (`nil` appends; `0` inserts at front). (261227-tsy9-grid-mixed-surface-stacks-splits-ui)

## Locked Atomic Store, CAS, Idempotency & Undo Ring

- **Crash-safe persistence (`internal/fsatomic`)**: `fsatomic.WriteFileSync` creates `.tmp-<pid>-<attempt>` (`O_WRONLY|O_CREATE|O_EXCL`), writes bytes, calls `f.Sync()`, closes, publishes via `os.Rename()`, and calls `dir.Sync()` on the parent directory; `fsatomic.CleanTempFiles` purges orphaned `.tmp-*` files under lock.
- **Mutation pipeline (`store.go`, `idempotency.go`, `closed.go`)**:
  1. Acquire per-file `flock` (`5s` timeout, `10ms` poll; `MutateWorkspaceWithHost` coordinates host summary/slug updates using fixed lock order `host.json.lock` → `<ws_id>.json.lock`).
  2. Clean orphaned `.tmp-*` siblings and re-read JSON fresh from disk so external writes win (Constitution §II). Corrupt JSON returns `*CorruptError{Path, Err}` and is never overwritten.
  3. If `op_id != ""`, inspect `grid/idempotency/<ws_id|host>.json` (bounded to `128` entries) **before** CAS: matching SHA-256 request digest replays the committed result (`IdempotentReplay: true`); mismatched digest returns `*IdempotencyConflictError`.
  4. Verify `expected_rev == current.rev`, else return `*RevConflictError{ExpectedRev, CurrentRev, CurrentHost|CurrentWorkspace}`.
  5. Apply mutation, validate invariants, increment `rev`, stamp UTC `updated_at`, and persist updated idempotency ring and JSON document via `fsatomic.WriteFileSync` (`0600`) before returning.
- **Recently-closed undo ring (`closed.go`)**: `grid/closed/<ws_id>/<unix-nanos>.json` stores up to `ClosedRingCap = 10` `ClosedEntry` records (`ClosedTab` | `ClosedSurface`) with nanosecond collision bumping and oldest-first pruning.

## Lazy `hexomuxd` Supervision, Live Reconciliation & Two-Phase Lifecycle

- **Lazy `MuxManager` (`daemon.go`)**: Resolves `<state>/mux/<mux_id>/hexomux.sock` via `internal/hexomux`. Empty workspaces and non-terminal-only tabs never start `hexomuxd`. `EnsureRunning` checks socket health and otherwise spawns `hexomuxd --state-dir <dir> --shards 2` (plus `--no-manifest` when `workspace.ephemeral == true`) under `<mux_id>.start.lock` using `exec.CommandContext` with explicit argv and `SysProcAttr{Setsid: true}`, recording `hexomuxd.pid` so `hexomuxd` survives Go daemon restarts and shutdowns (Constitution §II & §VI). `DialExisting` dials without spawning.
- **Agent-state sidecars (`agentstate.go`)**: `$XDG_STATE_HOME/hexokit/agent-state/<mux_id>/<terminal_id>.json` carries ephemeral Constitution §X telemetry (`mux_id`, `terminal_id`, `incarnation`, `pid`, `state`, `state_at`, `agent_session`, `agent_result`, `agent_turn`, `context_usage`, `step_start`, `updated_at`). Missing or corrupt sidecars degrade silently.
- **Live reconciliation (`reconcile.go`)**: `ReconcileHost` and `ReconcileWorkspace` read disk fresh (surfacing `store_state: "corrupt"` without mutating corrupt files), dial each referenced `mux_id` via `DialExisting` (`2s` dial / `3s` RPC timeouts), call `ListTerminals` and `DescribeTerminal` (`CapTerminalMetadata`), read agent sidecars and viewer summaries (`ViewerLookup` over `HexomuxViewerRegistry`), and read `<state>/mux/<mux_id>/manifest.json` read-only when offline. Terminals classify honestly into `live | exited | restorable | missing | daemon_unavailable`; unreferenced `hexomuxd` terminals appear in `unattached_terminals` (`unattached`); detached resources appear in `detached_resources`; non-terminal surfaces classify into `ready | blocked | unreachable | code_server_unavailable | gui_unavailable`.
- **Two-phase lifecycle (`service.go`)**:
  - Terminal creation (`CreateTab`, `AddSurface`, `ReopenClosed`, missing `RespawnResource`) checks `op_id` replay before spawning, runs `EnsureRunning` + `CreateTerminal` + `SetLabels` (`workspace`, `resource`), then commits atomically; on CAS/commit failure or concurrent replay, newly created PTYs are closed best-effort.
  - `CloseDetach` removes `Surface`(s) from layout and `doc.Surfaces` while retaining the `Resource` unattached and keeping the PTY running; `CloseTerminate` closes terminal PTYs best-effort on `hexomuxd`, removes `Surface` + `Resource`, and pushes a `ClosedEntry` (never stopping host `code-server` or `rk-gui`).
  - `RespawnResource` on `restorable`/`exited` calls `RespawnTerminal` preserving `terminal_id` and atomically committing `last_incarnation = incarnation+1`; `missing` recreates from `Spawn` and rebinds `terminal_id` + `last_incarnation`.
  - `UpdateSurface` (`UpdateSurfaceReq`) atomically updates optional `title`, `webview_url` (validated via `validate.ValidateWebTabURL`), `vscode_folder`, and `vscode_workspace_file` (validated via `validate.ValidatePath`) under `expected_rev` CAS and `op_id` idempotency. (261227-tsy9-grid-mixed-surface-stacks-splits-ui)

## Compatibility Bridges

- **URL target bridge (`resolve.go`)**: `ResolveTarget` and `ResolveTerminalOwner` resolve canonical Grid URLs (`/{workspace_slug}/{tab_id}[#<surface_id>]`) and legacy numeric targets (`{N}`, `@{N}` via `tab.legacy_window_id`; `#%P` via `TerminalResource.legacy_pane_id`; `#web/<n>` and `#tty|terminal|code|vscode|web|webview|gui` in DFS order).
- **Presets (`presets.go`)**: `ResolveGridPreset` enforces 2-tier `Tab.agent_preset > Workspace.agent_preset` (`validate.ValidateAgentPresetName`); `ListPresetBindings` / `UpdatePresetBinding` back Settings preset rename/delete sweeps.
- **Operator bridge (`operator_bridge.go`)**: `SpawnOperatorTab` spawns operator terminals into Grid tabs stamped with `tags: [Group]`, `origin_group: Group`, `owner: "operator"`, `marker: "auto"`, `plan_issue`, and `note`, without dummy tmux sessions.
- **Read-only tmux import (`import_tmux.go`)**: `ImportTmuxSnapshot` translates a captured `snapshot.Snapshot` into a Grid `WorkspaceDoc`, preserving `legacy_window_id`/`legacy_pane_id`, session tags + `tag_styles`, and one-time `@rk_ses_agent_preset` propagation onto tabs lacking `@rk_win_agent_preset` without touching tmux or `snapshots/`.

## Requirements

### Requirement: Crash-Safe Plain-File Grid Store with CAS and Idempotency
`internal/gridstore` SHALL persist host and workspace state as plain JSON files under `$XDG_STATE_HOME/hexokit/grid/` using per-file `flock`, fresh disk reads so external writes win, `op_id` idempotency verification before `expected_rev` CAS, corrupt-JSON non-overwrite protection, and `fsatomic.WriteFileSync`.

#### Scenario: Atomic Cross-Tab Move and Conflict Handling
- **GIVEN** a workspace at `rev = 2` with a live terminal in Tab A and a webview in Tab B
- **WHEN** `MoveSurface` moves the terminal to Tab B
- **THEN** `rev` increments to `3` in one atomic file rename, Tab A collapses single-child splits, and the live terminal keeps the identical `(mux_id, terminal_id, incarnation, shell_pid)`
- **AND WHEN** a stale write arrives with `expected_rev = 1`, **THEN** `*RevConflictError` rejects it with disk untouched
- **AND WHEN** a committed `op_id` is retried with matching digest, **THEN** it replays without re-mutating or spawning duplicate terminals (and mismatched digests return `*IdempotencyConflictError`).

### Requirement: Lazy `hexomuxd` Supervision and Honest Reconciliation
`MuxManager` SHALL never start `hexomuxd` for empty workspaces or non-terminal tabs, SHALL spawn per-workspace `hexomuxd` detached (`Setsid: true`) on first terminal creation so terminals survive Go daemon restarts, and `ReconcileWorkspace` SHALL join live `hexomuxd`, `manifest.json`, and agent sidecars into honest live states.

#### Scenario: `hexomuxd` Restart Recovery (`manifest.json` → `restorable` → `respawn`)
- **GIVEN** a non-ephemeral workspace with a running terminal persisted to `manifest.json`
- **WHEN** `hexomuxd` is killed and restarted on the same state directory
- **THEN** `ReconcileWorkspace` reports the terminal as `restorable` (never auto-launched) with saved `cwd`/`argv`
- **AND WHEN** `RespawnResource` runs, **THEN** `terminal_id` is preserved, `incarnation` increments by 1, `WorkspaceDoc.last_incarnation` updates atomically, and reconciliation reports `live`.

## Design Decisions

### Single-File Per-Workspace JSON with Per-File Flock and CAS
**Decision**: Store host summary in `grid/host.json` and each workspace's full tabs, layouts, surfaces, and resources in its own `grid/workspaces/<ws_id>.json` guarded by `<ws_id>.json.lock` (`flock`) + `expected_rev` CAS + `f.Sync()`/`os.Rename()`/`dir.Sync()`.
**Why**: Satisfies Constitution §II (plain files, durable before ack, external writes win, no DB/ORM), makes cross-tab surface moves strictly atomic in one `os.Rename()`, and allows parallel writes across distinct workspaces without global lock contention (~40–80 KB even at 256 streams).
**Rejected**: One file per tab (cannot make cross-tab moves atomic without a WAL/two-phase journal) or one monolithic host file (serializes writes across unrelated workspaces).
*Introduced by*: 261227-ccfm-grid-workspace-store-legacy-bridge

### Idempotency Ring Evaluated Before CAS `expected_rev`
**Decision**: Store a bounded 128-entry `op_id -> {rev, digest, result_json, at}` ring in `grid/idempotency/<ws_id>.json` and check it inside the file lock before checking `expected_rev == current.rev`.
**Why**: If a client's HTTP response drops after disk commit, the client retries the exact same request carrying the original `expected_rev` and `op_id`. Checking `op_id` first replays the committed result idempotently rather than spuriously failing with `409 Conflict`, while a reused `op_id` with a different SHA-256 request digest still fails closed with `409`.
**Rejected**: Checking CAS before `op_id` (defeats retry idempotency after a post-commit drop) or unbounded in-memory dedup maps (violates Constitution §II across daemon restarts).
*Introduced by*: 261227-ccfm-grid-workspace-store-legacy-bridge

### Lazy Detached Per-Workspace `hexomuxd` Daemons (`mux_id`)
**Decision**: Spawn one `hexomuxd` per workspace under `<state>/mux/<mux_id>/` in its own session (`Setsid: true`) lazily when the first terminal is created, storing `mux_id` directly on `TerminalResource`.
**Why**: Empty workspaces and webview/vscode/gui-only tabs consume zero `hexomuxd` processes; per-workspace daemons provide fault isolation and rolling/canary `hexomuxd` upgrades; `Setsid` guarantees `hexomuxd` survives Go daemon restarts; storing `mux_id` on `TerminalResource` enables future cross-workspace moves without schema changes.
**Rejected**: One global host `hexomuxd` (single blast radius, blocks canary upgrades) or eagerly starting `hexomuxd` on workspace creation (wastes processes on empty/webview-only workspaces).
*Introduced by*: 261227-ccfm-grid-workspace-store-legacy-bridge

### Global Lock Order (`host.json.lock` → `<ws_id>.json.lock`) for Slug Updates
**Decision**: Coordinate workspace metadata changes affecting `host.json` (`Slug`, `Name`, `MuxID`) via `Store.MutateWorkspaceWithHost`, acquiring `host.json.lock` before `<ws_id>.json.lock` and validating host-wide slug uniqueness before writing `<ws_id>.json`.
**Why**: Prevents lock-order inversion deadlocks with `CreateWorkspace`/`DeleteWorkspace` and ensures a colliding slug rename returns `ErrDuplicateSlug` (`409 Conflict`) without leaving `<ws_id>.json` and `host.json` diverged.
**Rejected**: Best-effort post-write host sync (silently discards `ErrDuplicateSlug` and leaves disk inconsistent) or nested `host.json.lock` acquisition inside `MutateWorkspace` (lock-order inversion).
*Introduced by*: 261227-ccfm-grid-workspace-store-legacy-bridge

### Insert-Before-Remove Atomic Split-on-Move in `internal/gridstore`
**Decision**: Extend `MoveSurfaceReq` with optional `split_dir`, `split_after`, `split_ratio`, and `split_root` fields handled by `MoveSurfaceWithOptions` inside one locked workspace mutation using insert-before-remove normalization (inserting the new `StackNode` via `SplitStack` / `SplitRoot` and then detaching specifically from the source stack ID).
**Why**: Dragging or keyboard-moving an existing terminal into a split or root-span edge preserves its `(mux_id, terminal_id, last_incarnation)` and collapses any vacated source split atomically in one `rev` increment without risking target-stack collapse before insert.
**Rejected**: Client-side detach + re-attach two-step sequence (non-atomic and increments `rev` twice) or a separate move-split endpoint (duplicates `MoveSurface` validation and idempotency).
*Introduced by*: 261227-tsy9-grid-mixed-surface-stacks-splits-ui
