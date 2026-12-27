# Intake: HexoKit Plain-File Workspace/Tab Store and Legacy Bridge

**Change**: 261227-ccfm-grid-workspace-store-legacy-bridge
**Created**: 2026-12-27

## Origin

Initiated from Linear Plan **The Grid Project (`a8be2eda5241`)**, issue **SHL-98** (`GR1b · HexoKit plain-file workspace/tab store and legacy bridge`), targeting base branch `grid` in `shllai/hexokit` (one-shot plan-machine invocation, with design decisions locked in `SHL-93` / `GR-D1` and research spec `SHL-91` / `GR-R1`).

> Implement HexoKit's durable plain-file workspace/tab/layout store (per `GR-D1` and Constitution II) and join it with live `hexomuxd` terminals and `manifest.json`.
>
> **Scope:**
> - Atomic revisioned plain-file store under `$XDG_STATE_HOME/hexokit/` for workspaces, tabs (and groups if kept in `GR-D1`), split/stack layout trees, typed surface references (Terminal, Webview, VS Code, GUI), and idempotent operation retries (durable before acknowledgment).
> - Live reconciliation against `hexomuxd`: live terminals attach immediately; exited/manifest-only terminals surface honest `restorable` state; empty workspaces and webview-only tabs work with zero terminals.
> - Legacy compatibility bridge: canonical tab URLs, operator `--group` destinations, agent presets, `xk mux` / `xk riff` integration.
>
> **Acceptance:**
> - Tests verify atomic cross-tab moves, stale-revision conflict rejection, idempotent retries, empty workspaces, webview-only tabs, Go daemon restart, and `hexomuxd` restart recovery (≤5 min, 6 min wall timeout).
> - One PR to `shllai/hexokit` targeting `grid`.

**Locked Upstream Decisions (`SHL-93` · GR-D1, `SHL-91` · GR-R1, `SHL-97` · GR1a):**
- **Hierarchy (`GR-D1`)**: **Workspace → ordered Tabs (+ optional tags)** (flattening tmux-era Groups), paired with **lazy-started per-workspace `hexomuxd` daemons** addressed via `mux_id`.
- **Entities & IDs (`GR-D1`)**: `Host -> Workspace -> Tab -> Layout (SplitNode | StackNode | null) -> Stack -> Surface (terminal | webview | vscode | gui) -> Resource` with prefixed opaque ULIDs (`ws_`, `tab_`, `stk_`, `sfc_`, `res_`), 1:1 live placement, flat `workspace.tab_order` + `tab.tags[]` + `workspace.tag_styles`, native empty workspaces and zero-terminal tabs, atomic single-file cross-tab moves without PTY restarts, and distinct close-view (`detach`) vs terminate-resource (`terminate`) lifetimes.
- **HexoMux Transport (`SHL-97` · GR1a)**: `app/backend/internal/hexomux` and `GET /ws/grid/terminals` are already shipped on `grid`, pinned to `shllai/hexomux` `v0.1.3` (which includes `HEXOMUX_TERMINAL_ID`/`HEXOMUX_INCARNATION`/`HEXOMUX_SOCKET` env injection, `TerminalStateRestorable`, `CapTerminalMetadata`, `CapOwnershipTakeover`, `CapLifecycleEvents`, and `manifest.json` durability).

## Why

Today, HexoKit's workspace, group, tab, layout, web-tab, preset, and agent-hook state is scattered across tmux server/session/window/pane user options (`@rk_srv_*`, `@rk_ses_*`, `@rk_win_*`, `@rk_pane_*`). That coupling forces dummy tmux sessions (`"main"`, `"0"`, `_rk-*`) to exist before a workspace or webview-only tab can be created, makes cross-tab surface moves transiently non-atomic across two tmux windows, caps web tabs at 16 slots per window, and ties UI layout state to tmux rather than the new `shllai/hexomux` terminal engine.

`SHL-97` (`GR1a`) established the authenticated Go HMXP v1 client (`internal/hexomux`) and multiplexed `/ws/grid/terminals` relay, while `hexomuxd` deliberately owns only running PTYs, VT grids, scrollback, and lightweight `manifest.json` process descriptors — zero UI/workspace/tab metadata.

`SHL-98` (`GR1b`) builds HexoKit's own Constitution II-compliant plain-file store (`$XDG_STATE_HOME/hexokit/grid/`), live reconciliation engine joining durable store state with live/restarted `hexomuxd` instances and agent-hook sidecars, HTTP API (`/api/grid/*`), and the legacy compatibility bridge (`tabaddr` canonical URLs, `operator --group`, `Tab > Workspace` agent presets & `gig-context`, `xk agent hook`, `xk mux`, `xk riff`, and read-only tmux import) — unblocking `GR3` (`SHL-100`) while keeping existing tmux routes and state completely untouched for zero-loss rollback.

## What Changes

### 1. Durable Atomic Write Primitive & State-Home Path Resolvers

- **`app/backend/internal/fsatomic/fsatomic.go`**:
  - Add `WriteFileSync(path string, data []byte, perm os.FileMode) error` implementing full crash-safe durability: create sibling `.tmp-<pid>-<attempt>` (`O_WRONLY|O_CREATE|O_EXCL`, `perm`), write all bytes, **`f.Sync()`**, `f.Close()`, **`os.Rename(tmp, path)`**, and **`dir.Sync()`** on the parent directory. Existing `WriteFile` remains intact for non-fsync callers.
  - Add `CleanTempFiles(path string) error` wrapping `TempFiles(path)` to remove orphaned `.tmp-*` files while the caller holds the file lock.
- **`app/backend/internal/apphome/apphome.go`**:
  - Add leaf path resolvers under the resolved state home (`${XDG_STATE_HOME:-$HOME/.local/state}/hexokit/`):
    - `GridDir()` → `<state>/grid`
    - `MuxDir()` → `<state>/mux`
    - `AgentStateDir()` → `<state>/agent-state`

### 2. Plain-File Grid Store (`app/backend/internal/gridstore/`)

Create `app/backend/internal/gridstore/` with zero database/ORM dependencies and zero new external Go module dependencies:

#### On-Disk Directory Layout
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
│   └── <mux_id>/                      # per-workspace hexomuxd state dir (hexomux.sock, manifest.json)
└── agent-state/
    └── <mux_id>/<terminal_id>.json    # Constitution X ephemeral agent-hook telemetry sidecars
```

#### Prefixed ULIDs & Closed-Set Types (`id.go`, `types.go`)
- Prefixed opaque ULIDs (`ws_`, `tab_`, `stk_`, `sfc_`, `res_`): 26-char Crockford Base32 ULID generated via `crypto/rand` + monotonic millisecond timestamp (`NewWorkspaceID()`, `NewTabID()`, `NewStackID()`, `NewSurfaceID()`, `NewResourceID()`).
- Strict allowlist validators (Constitution §I — reject `/`, `\`, `..`, NUL, control chars before any filesystem path construction): `ValidateID(prefix, id)`, `ValidateWorkspaceSlug(slug)` (`^[a-z0-9][a-z0-9._-]{0,63}$`), `ValidateTag(tag)`, `ValidateOpID(opID)`.
- Closed-set named types with `String()` and `Parse*` functions (enforced by `exhaustive`):
  - `SurfaceKind`: `SurfaceTerminal ("terminal")`, `SurfaceWebview ("webview")`, `SurfaceVSCode ("vscode")`, `SurfaceGUI ("gui")`
  - `LayoutNodeType`: `LayoutSplit ("split")`, `LayoutStack ("stack")`
  - `SplitDir`: `SplitHorizontal ("h")`, `SplitVertical ("v")`
  - `TerminalLiveState`: `TerminalLive ("live")`, `TerminalExited ("exited")`, `TerminalRestorable ("restorable")`, `TerminalMissing ("missing")`, `TerminalDaemonUnavailable ("daemon_unavailable")`, `TerminalUnattached ("unattached")`
  - `SurfaceLiveState`: `SurfaceLoading ("loading")`, `SurfaceReady ("ready")`, `SurfaceUnreachable ("unreachable")`, `SurfaceBlocked ("blocked")`, `SurfaceCodeServerUnavailable ("code_server_unavailable")`, `SurfaceGUIUnavailable ("gui_unavailable")`
  - `CloseMode`: `CloseDetach ("detach")`, `CloseTerminate ("terminate")`
  - `StoreHealth`: `StoreOK ("ok")`, `StoreCorrupt ("corrupt")`

#### Schema v1 (`schema.go`)
- **`HostDoc`** (`schema_version: 1`):
  ```json
  {
    "schema_version": 1,
    "rev": 3,
    "updated_at": "2026-12-27T12:00:00Z",
    "workspace_order": ["ws_01JH..."],
    "workspaces": {
      "ws_01JH...": { "id": "ws_01JH...", "slug": "hexokit", "name": "HexoKit", "mux_id": "ws_01JH..." }
    }
  }
  ```
- **`WorkspaceDoc`** (`schema_version: 1`):
  ```json
  {
    "schema_version": 1,
    "rev": 42,
    "updated_at": "2026-12-27T12:00:00Z",
    "id": "ws_01JH...",
    "slug": "hexokit",
    "name": "HexoKit",
    "mux_id": "ws_01JH...",
    "default_cwd": "/home/ubuntu/code/shllai/hexokit",
    "agent_preset": "claude-codex",
    "operator_root": "/home/ubuntu/code/shllai/hexokit",
    "plan_project": "a8be2eda5241",
    "ephemeral": false,
    "protected": false,
    "tag_styles": { "plan-grid": { "color": "4", "flair": "" } },
    "tab_order": ["tab_01JH..."],
    "tabs": {
      "tab_01JH...": {
        "id": "tab_01JH...",
        "title": "grid-dev",
        "tags": ["plan-grid"],
        "color": "5",
        "marker": "auto:2",
        "flair": "",
        "note": { "text": "wiring store", "at": 1766797200 },
        "role": "",
        "owner": "operator",
        "origin_group": "plan-grid",
        "agent_preset": "",
        "plan_issue": "SHL-98",
        "operator_run": "",
        "operator_workspace": "",
        "legacy_window_id": "@12",
        "focused_stack_id": "stk_01JH...",
        "layout": {
          "type": "split",
          "dir": "h",
          "weights": [0.55, 0.45],
          "children": [
            { "type": "stack", "id": "stk_01JH...", "active_surface_id": "sfc_01JH...", "surface_ids": ["sfc_01JH...", "sfc_01JL..."] },
            { "type": "stack", "id": "stk_01JM...", "active_surface_id": "sfc_01JM...", "surface_ids": ["sfc_01JM..."] }
          ]
        }
      }
    },
    "surfaces": {
      "sfc_01JH...": { "id": "sfc_01JH...", "kind": "terminal", "resource_id": "res_01JH...", "title": "" },
      "sfc_01JL...": { "id": "sfc_01JL...", "kind": "webview",  "resource_id": "res_01JL...", "title": "Docs" },
      "sfc_01JM...": { "id": "sfc_01JM...", "kind": "vscode",   "resource_id": "res_01JM...", "title": "" }
    },
    "resources": {
      "res_01JH...": { "id": "res_01JH...", "kind": "terminal", "terminal": { "mux_id": "ws_01JH...", "terminal_id": 1001, "last_incarnation": 1, "spawn": { "cwd": "/path", "argv": ["/bin/zsh"], "cols": 120, "rows": 36 }, "legacy_pane_id": "%7" } },
      "res_01JL...": { "id": "res_01JL...", "kind": "webview",  "webview": { "url": "/present/hexokit/a1b2c3d4e5f6/index.html", "present_root": "/path/dist" } },
      "res_01JM...": { "id": "res_01JM...", "kind": "vscode",   "vscode": { "folder": "/path", "workspace_file": "" } }
    }
  }
  ```

#### Structural Invariants & Layout Tree Operations (`validate.go`, `layout.go`)
- `ValidateWorkspace(doc)` enforces on every write:
  - `schema_version == 1`, valid `id`, `slug`, `mux_id` (`hexomux.ValidateMuxID`).
  - `tab_order` is an exact duplicate-free bijection with keys of `tabs` (empty `tab_order: []` is valid).
  - Every `Surface` references an existing `Resource` of matching `SurfaceKind`.
  - **1:1 Single-Placement Invariant**: every `surface_id` appears in at most one `Stack` across all `Tabs`, and every `resource_id` is referenced by at most one `Surface`. Unattached `Resource` entries (0 referencing surfaces, left behind by `CloseDetach`) are explicitly permitted.
  - Every `StackNode` has `len(surface_ids) >= 1` and `active_surface_id` is a member of `surface_ids`.
  - Every `SplitNode` has `len(children) >= 2`, `len(weights) == len(children)`, every weight `> 0`, and weights sum to `1.0` (normalized within `1e-6`).
  - `Tab.focused_stack_id` is `""` when `layout == nil`, else names a `StackNode` present in `Tab.layout`.
  - Deterministic DFS reading order (`DFSStacks`, `DFSSurfaces`) for keyboard focus, `#web/<n>`, and `#<kind>` resolution.
- Layout tree mutations:
  - `InsertIntoStack`, `SplitStack` (horizontal/vertical, before/after, equal or explicit ratio), `DetachSurface` (updates `active_surface_id`, prunes empty stack, collapses single-child `SplitNode` upward, clears `layout` if tab becomes empty, repairs `focused_stack_id`), `MoveSurface` (intra-tab or cross-tab detach + insert in ONE atomic workspace file mutation with zero PTY restart), `ReorderStackSurfaces`, `SetSplitWeights`, `SelectSurface`, `FocusStack`.

#### Atomic Locked Mutations, CAS `expected_rev`, Idempotency & Undo Ring (`store.go`, `idempotency.go`, `closed.go`)
- **Mutation pipeline** (both `MutateHost` and `MutateWorkspace`):
  1. Acquire per-file `flock` (`<ws_id>.json.lock` or `host.json.lock`, 5s timeout, 10ms poll via `fsatomic.AcquireLock`).
  2. Best-effort `fsatomic.CleanTempFiles` to clear any crashed `.tmp-*` litter while holding the lock.
  3. Re-read the JSON document fresh from disk (Constitution II: **external writes always win**; corrupt JSON returns `*CorruptError{Path, Err}` and is **never** overwritten).
  4. **Idempotency check** (when `op_id != ""`): load `grid/idempotency/<ws_id>.json` (or `host.json`), look up `op_id`:
     - If found and SHA-256 request `digest` matches: return the stored prior result immediately (`IdempotentReplay: true`) without re-applying or failing CAS (handles client retries after network drop post-commit).
     - If found with a different `digest`: return `*IdempotencyConflictError` (HTTP `409 Conflict`).
  5. **CAS revision check**: require `expected_rev == current.rev` (else return `*RevConflictError{ExpectedRev, CurrentRev, Current}` → HTTP `409 Conflict` with `{error, code: "rev_conflict", current_rev, workspace}` or `host`).
  6. Apply domain mutation, validate all invariants, increment `rev`, stamp UTC `updated_at`.
  7. Persist updated idempotency ring (bounded to 128 newest entries, oldest evicted) via `fsatomic.WriteFileSync` (`0600`), then persist `<ws_id>.json` (or `host.json`) via `fsatomic.WriteFileSync` (`0600`, `f.Sync()` → `os.Rename()` → `dir.Sync()`).
  8. Durable before acknowledged: return the committed document only after `WriteFileSync` succeeds.
- **Recently-Closed Undo Ring (`closed.go`)**:
  - `grid/closed/<ws_id>/<unix-nanos>.json` (cap `ClosedRingCap = 10`, oldest pruned on push, nanosecond collision bump matching `internal/snapshot/closed.go`). Stores closed tab/surface/resource metadata for reopen (`Cmd+Shift+T`).

### 3. Lazy Per-Workspace `hexomuxd` Supervisor & Live Reconciliation (`app/backend/internal/gridstore/daemon.go`, `reconcile.go`, `agentstate.go`)

- **Lazy `hexomuxd` Supervisor (`MuxManager`)**:
  - Resolves `<stateDir>/mux/<mux_id>/` via `hexomux.SocketResolver` (always validating `mux_id` via `hexomux.ValidateMuxID`).
  - **Zero-terminal guarantee**: empty workspaces and webview/vscode/gui-only tabs never start `hexomuxd`.
  - `EnsureRunning(ctx, muxID, ephemeral)`: checks if `hexomux.sock` accepts `Dial` + `Ping`; if not, acquires `<stateDir>/mux/<mux_id>.start.lock` (`flock`), re-checks socket, and spawns `hexomuxd --state-dir <dir> --shards 2` (plus `--no-manifest` when `ephemeral == true`) via `exec.CommandContext` with explicit argv and `SysProcAttr{Setsid: true}` so `hexomuxd` runs independently and **survives Go daemon restarts/shutdowns** (Constitution II & VI). Polls socket readiness with bounded 5s timeout.
  - `DialExisting(ctx, muxID)`: dials existing socket only, never spawns a daemon — used by read-only reconciliation.
- **Agent-Hook Sidecars (`agentstate.go`)**:
  - `$XDG_STATE_HOME/hexokit/agent-state/<mux_id>/<terminal_id>.json` written atomically (`fsatomic.WriteFile`) with `{mux_id, terminal_id, incarnation, pid, state, state_at, agent_session, agent_result, agent_turn, context_usage, step_start, updated_at}`.
  - Read during reconciliation; corrupt or missing sidecars degrade silently (ephemeral telemetry per Constitution X).
- **Live Reconciliation (`ReconcileWorkspace`, `ReconcileHost`)**:
  - Re-reads `WorkspaceDoc` fresh from disk. On corrupt JSON, returns `{store_state: "corrupt", error, path}` without mutating disk.
  - Collects all `mux_id`s referenced by `TerminalResource`s (plus `workspace.mux_id` when its socket/dir exists).
  - For each `mux_id`, dials `hexomuxd` via `DialExisting` (bounded 2s timeout), runs `ListTerminals` (and `DescribeTerminal` when `CapTerminalMetadata` is negotiated, bounded timeout), and reads `agent-state/<mux_id>/*.json`.
  - When `hexomuxd` is unreachable, optionally reads `<stateDir>/mux/<mux_id>/manifest.json` read-only (never mutating it) to surface saved `cwd`/`argv` metadata alongside `daemon_unavailable`.
  - Classifies every `TerminalResource` into exact GR-D1 live states:
    - `live`: `TerminalStateRunning` and `terminal_id` matches (`incarnation`, `cols`, `rows`, `title`, live metadata `cwd`/`shell_pid`/`foreground_pid`/`foreground_comm`/`argv`/`labels`, viewers from `HexomuxViewerRegistry`, agent state sidecar).
    - `exited`: `TerminalStateExited` (`exit_code`, `signal`, `incarnation`).
    - `restorable`: `TerminalStateRestorable` (loaded from `manifest.json` on `hexomuxd` restart — never auto-launched; includes saved `cwd`/`argv`/`agent_session`).
    - `missing`: `hexomuxd` reachable, `terminal_id` absent from `TERMINAL_LIST` (includes saved `spawn` spec for recreate & rebind).
    - `daemon_unavailable`: `hexomuxd` unreachable / socket absent.
  - Surfaces two recovery lists in the reconciled response:
    - `unattached_terminals`: terminals returned by `hexomuxd` (`live`/`exited`/`restorable`) not referenced by any `Resource` in the workspace (`state: "unattached"` — Adopt or Terminate).
    - `detached_resources`: `Resource` entries present in `workspace.resources` with no referencing `Surface` (from close-view `detach`), with their reconciled live state (Re-attach without restart or Terminate).
  - Classifies non-terminal surfaces honestly:
    - `webview`: `ready` (or `blocked`/`unreachable` when URL invalid/empty).
    - `vscode`: `ready` or `code_server_unavailable` (via injectable availability probe).
    - `gui`: `ready` or `gui_unavailable` (via injectable availability probe).
- **Two-Phase Terminal Lifecycle Operations (`service.go`)**:
  - **Create terminal**: `EnsureRunning` → `CreateTerminal` (setting `HEXOMUX_LABEL_workspace=<ws_id>` / `HEXOMUX_LABEL_resource=<res_id>`) → atomic CAS store commit. If store commit fails (e.g. `RevConflictError`), best-effort `CloseTerminal` to prevent leaked PTYs.
  - **Close surface/tab**: `CloseDetach` removes `Surface`(s) from `Stack`/`Tab` without closing PTYs; `CloseTerminate` issues `CloseTerminal` (tolerant of `TerminalNotFound` / `daemon_unavailable`), removes `Surface` + `Resource`, and pushes a `ClosedEntry` to `grid/closed/<ws_id>/`. Closing a `vscode` or `gui` surface never terminates `code-server` or `rk-gui`.
  - **Respawn / Recreate**: `RespawnTerminal` on `restorable`/`exited` preserves `terminal_id` and records `incarnation+1` atomically in `WorkspaceDoc`; `missing` runs `CreateTerminal` from saved `spawn` spec and rebinds `terminal_id` + `last_incarnation` atomically.

### 4. HTTP API Surface (`app/backend/api/grid_store.go`, `router.go`)

Uniform HTTP verb per Constitution §IX (`GET` reads, `POST` mutations; `409 Conflict` with `{error, code: "rev_conflict", current_rev, workspace|host}` on stale `expected_rev`, `409 Conflict` with `code: "idempotency_conflict"` on mismatched `op_id` digest):

- `GET /api/grid/host` — host workspace list, order, and per-workspace store health (`ok` | `corrupt`).
- `POST /api/grid/workspaces` — create workspace (empty by default; `expected_rev`, `op_id`).
- `POST /api/grid/workspaces/order` — reorder `host.workspace_order` (`expected_rev`, `op_id`).
- `GET /api/grid/workspaces/{wsId}` — reconciled workspace document (accepts `ws_id` or `slug`).
- `POST /api/grid/workspaces/{wsId}/update` — partial-merge workspace metadata (`expected_rev`, `op_id`).
- `POST /api/grid/workspaces/{wsId}/delete` — delete workspace (`expected_rev`, `op_id`; rejects `protected: true` unless `force: true`).
- `POST /api/grid/workspaces/{wsId}/tabs` — create tab (empty, webview/vscode/gui-only with zero terminals, or terminal tab; `expected_rev`, `op_id`).
- `POST /api/grid/workspaces/{wsId}/tabs/order` — reorder `workspace.tab_order` (`expected_rev`, `op_id`).
- `POST /api/grid/workspaces/{wsId}/tabs/{tabId}/update` — update tab metadata (`title`, `tags`, `color`, `marker`, `flair`, `note`, `role`, `owner`, `agent_preset`, `plan_issue`; `expected_rev`, `op_id`).
- `POST /api/grid/workspaces/{wsId}/tabs/{tabId}/close` — close tab (`mode: "detach"|"terminate"`, `expected_rev`, `op_id`).
- `POST /api/grid/workspaces/{wsId}/surfaces/add` — add typed surface into a tab's stack or split (`expected_rev`, `op_id`).
- `POST /api/grid/workspaces/{wsId}/surfaces/move` — atomic intra-tab or cross-tab surface move (`expected_rev`, `op_id`, zero PTY restart).
- `POST /api/grid/workspaces/{wsId}/surfaces/{surfaceId}/close` — close surface (`mode: "detach"|"terminate"`, `expected_rev`, `op_id`).
- `POST /api/grid/workspaces/{wsId}/layout` — focus stack, select active surface, reorder stack, or update split weights (`expected_rev`, `op_id`).
- `POST /api/grid/workspaces/{wsId}/resources/{resId}/respawn` — respawn `restorable`/`exited` or recreate `missing` terminal (`expected_rev`, `op_id`).
- `POST /api/grid/workspaces/{wsId}/resources/{resId}/attach` — attach detached resource or adopt unattached `hexomuxd` terminal into a tab/stack (`expected_rev`, `op_id`).
- `GET /api/grid/workspaces/{wsId}/closed` & `POST /api/grid/workspaces/{wsId}/closed/{closedId}/reopen` — recently-closed undo ring.
- `GET /api/grid/resolve` — canonical & legacy URL bridge (`?ref=...` or `?workspace=...&tab=...&fragment=...`).

All existing tmux endpoints (`/api/servers`, `/api/sessions`, `/api/windows`, `/ws/terminals`) remain completely untouched.

### 5. Legacy Compatibility Bridge

- **Canonical Tab URLs (`app/backend/internal/tabaddr/`, `app/backend/cmd/xk/tab_url.go`)**:
  - Extend `tabaddr.ParseRef` and formatting helpers so Grid canonical URLs (`<origin>/{workspace_slug}/{tab_id}[#<surface_id>|<kind>|web/<n>|%P]`) parse cleanly alongside legacy numeric tmux URLs (`<origin>/{server}/{N}[#%P|<surface>|web/<n>]`) with zero regressions on existing tmux refs.
  - Add `gridstore.ResolveTarget(wsSlugOrID, tabOrLegacyWindow, fragment)`:
    - `tab_<ulid>` → direct tab lookup; numeric `{N}` or `@{N}` → match `tab.legacy_window_id == "@N"`.
    - `#sfc_<ulid>` → direct surface lookup; `#%P` → match `TerminalResource.legacy_pane_id == "%P"`; `#web/<n>` → n-th webview surface in DFS order; `#tty|#terminal|#code|#vscode|#web|#webview|#gui` → first matching surface kind in DFS order.
  - `xk tab url`: when invoked inside a HexoMux terminal (`HEXOMUX_TERMINAL_ID` + `HEXOMUX_SOCKET`, no `$TMUX_PANE`), resolve `(mux_id, terminal_id)` against `grid/workspaces/*.json` and print `<origin>/{workspace_slug}/{tab_id}[#<surface_id>]` (and short form `{workspace_slug}/{tab_id}` with `--short`).
- **Agent Hook Sidecars (`app/backend/cmd/xk/agent_hook.go`)**:
  - When `HEXOMUX_TERMINAL_ID` + `HEXOMUX_SOCKET` are present (and `$TMUX_PANE` is empty), extract `mux_id` from `HEXOMUX_SOCKET` (`filepath.Base(filepath.Dir(socket))`, validated via `hexomux.ValidateMuxID`), parse `terminal_id`/`incarnation`, and update `$XDG_STATE_HOME/hexokit/agent-state/<mux_id>/<terminal_id>.json` atomically while preserving the strict exit-0 never-fail contract.
- **Operator `--group` Destinations (`app/backend/internal/autopilot/`, `app/backend/internal/gridstore/operator_bridge.go`)**:
  - `Attempt.Group` in `operator/state.yaml` and `PlanDone` completion tracking in `internal/autopilot/plan_done.go` remain 100% untouched.
  - Provide a Grid spawn adapter (`gridstore.SpawnOperatorTab` / `autopilot.GridSpawner`) that spawns an attempt's terminal directly into the target Grid workspace's `Tab` stamped with `tags: [a.Group]` and `origin_group: a.Group` (plus `plan_issue`, `owner: "operator"`, `note`) with zero dummy tmux session required. Existing tmux workspace spawning continues unchanged.
- **Agent Presets & `gig-context` (`app/backend/cmd/xk/gig_context.go`, `app/backend/api/gig_presets.go`, `app/backend/internal/gridstore/presets.go`, `app/backend/internal/riff/agentpreset.go`)**:
  - 2-tier Grid preset precedence: `Tab.agent_preset > Workspace.agent_preset` (`"none"` → gig built-in default).
  - `xk gig-context`: check `HEXOMUX_TERMINAL_ID` + `HEXOMUX_SOCKET` first (direct read of `grid/workspaces/*.json`, <5ms, no daemon/tmux dependency), falling back to `$TMUX_PANE`/`$TMUX` seamlessly.
  - `api/gig_presets.go` (`handleRenameGigPreset`, `handleDeleteGigPreset`): sweep and atomically update/clear matching `Workspace.agent_preset` and `Tab.agent_preset` across `grid/workspaces/*.json` alongside the existing tmux sweep.
- **`xk mux` & `xk riff` Integration (`app/backend/cmd/xk/mux*.go`, `app/backend/internal/riff/`, `app/backend/cmd/xk/riff.go`, `app/backend/cmd/xk/grid.go`)**:
  - `xk mux`: add HexoMux backend path (triggered when targeting a Grid terminal via `HEXOMUX_SOCKET`/`HEXOMUX_TERMINAL_ID`, `--mux <mux_id>`, or `tab_`/`sfc_`/`res_` target) supporting `send` (`INPUT_TEXT`/`INPUT_PASTE`/`INPUT_KEY`), `capture` (`GRID_SNAPSHOT`/`SCROLLBACK_GET`), `kill` (`TERMINAL_SIGNAL`/`TERMINAL_CLOSE`), `await` (`TERMINAL_WAIT` + agent-state sidecar), and `panes` (`TERMINAL_LIST` + `TERMINAL_DESCRIBE`) — existing tmux behavior untouched.
  - `xk riff`: add Grid spawn support (`--grid` / Grid workspace target / inside HexoMux terminal) that runs `wt create` (Constitution III) → lazy-starts workspace `hexomuxd` → spawns N `TERMINAL_CREATE` calls → commits ONE Grid `Tab` with `SplitNode` matching `autoLayout(N)` and one `Stack` per agent terminal, mapping `--session`/`--group` to `tags` + `origin_group` and resolving `Tab > Workspace` presets.
  - One-shot read-only tmux importer (`xk grid import-tmux <server>` / `gridstore.ImportTmuxSnapshot`): translates a tmux server's sessions/windows/panes/`@rk_*` options into a Grid `WorkspaceDoc` (setting `legacy_window_id`/`legacy_pane_id`, session-name tags, and propagating non-empty `@rk_ses_agent_preset` onto tabs lacking `@rk_win_agent_preset`) without modifying tmux or `snapshots/`.

### 6. Verification Suite (Unit + Real Isolated `hexomuxd` Integration Tests)

All tests live under `app/backend/internal/gridstore/*_test.go`, `app/backend/api/grid_store_test.go`, `app/backend/internal/tabaddr/*_test.go`, `app/backend/cmd/xk/*_test.go` and run via `just test-backend` and `just test-backend-race` (targeting ≤5 min, 6 min wall timeout):
1. **Atomic cross-tab moves**: move a live terminal surface between two tabs in one workspace; verify single atomic revision increment, 1:1 placement invariant, pruned source stack/collapsed split, and unchanged live `terminal_id`, `incarnation`, and shell PID (zero PTY restart).
2. **Stale-revision conflict rejection**: concurrent/stale `expected_rev` mutations return `RevConflictError` / HTTP `409 Conflict` with `{current_rev, workspace}` and leave disk untouched; external direct file edits are observed and win on next read/write.
3. **Idempotent retries**: repeating a mutation with the same `op_id` and digest after commit returns the original result without double-creating tabs/surfaces/terminals or failing CAS; reusing an `op_id` with a different payload digest returns `409 Conflict`.
4. **Empty workspaces & webview-only tabs**: creating an empty workspace and a tab with only Webview/VS Code/GUI surfaces succeeds with zero `hexomuxd` processes started and reconciles honestly.
5. **Close-view (detach) vs terminate-resource**: detaching removes the surface while keeping the PTY running in `detached_resources` (re-attachable without restart); terminating closes the PTY on `hexomuxd` and records an entry in `grid/closed/<ws_id>/`.
6. **Corrupt JSON safety**: corrupt workspace JSON surfaces `store_state: "corrupt"` with parse error and path and is never overwritten.
7. **Go daemon restart survival**: shutting down and instantiating a brand-new Go `api.Server` against the same state dir rebuilds full workspace/tab/layout state from disk, keeps `hexomuxd` terminals running with identical `(terminal_id, incarnation, shell_pid)`, and reconciles them as `live`.
8. **`hexomuxd` restart recovery (`manifest.json` → `restorable` → `respawn`)**: starting a real `hexomuxd` WITH manifest persistence (no `--no-manifest`), creating terminals, killing and restarting `hexomuxd` on the same state dir, verifying reconciliation reports honest `restorable` state (never auto-launched) with saved `cwd`/`argv`, then calling respawn and verifying `terminal_id` is preserved, `incarnation` increments (`+1`), and `WorkspaceDoc.last_incarnation` updates atomically.
9. **Legacy compatibility bridge**: canonical & legacy URL resolution (`/{ws}/{tab_id}`, `/{ws}/{N}`, `#sfc_...`, `#%P`, `#web/<n>`, `#code`), `operator --group` tagging + `PlanDone` preservation, `Tab > Workspace` preset resolution + `gig-context` under `HEXOMUX_*` + preset rename/delete sweep, `xk agent hook` sidecar writes, `xk mux` HexoMux verbs, `xk riff` multi-terminal split tab spawn, and read-only tmux import.

## Affected Memory

- `hexokit/grid-store`: (new) Durable plain-file Grid workspace/tab/layout store (`internal/gridstore`), schema v1, atomic CAS/flock/idempotency/closed-ring rules, lazy per-workspace `hexomuxd` supervisor, live reconciliation states, and agent-state sidecars.
- `hexokit/api-and-sockets`: (modify) Document the `/api/grid/*` uniform GET/POST endpoints, `409 Conflict` CAS/idempotency contracts, and `/api/grid/resolve` URL bridge.
- `hexokit/architecture/backend-packages`: (modify) Register `internal/gridstore`, `fsatomic.WriteFileSync`, and `apphome` Grid/Mux/AgentState path helpers.
- `hexokit/agent-messaging`: (modify) Document `xk mux` HexoMux backend dispatch alongside tmux.
- `hexokit/xk-riff`: (modify) Document `xk riff` Grid split-tab spawn path and `Tab > Workspace` preset ladder.
- `hexokit/agent-state`: (modify) Document `xk agent hook` `HEXOMUX_*` sidecar path (`agent-state/<mux_id>/<terminal_id>.json`).
- `hexokit/configuration`: (modify) Document `$XDG_STATE_HOME/hexokit/{grid,mux,agent-state}` state-home layout and `gig-context` / preset sweep Grid integration.

## Impact

- **New packages/files**:
  - `app/backend/internal/gridstore/` (`id.go`, `types.go`, `schema.go`, `validate.go`, `layout.go`, `store.go`, `idempotency.go`, `closed.go`, `daemon.go`, `reconcile.go`, `service.go`, `agentstate.go`, `presets.go`, `resolve.go`, `operator_bridge.go`, `import_tmux.go`, plus unit & real-`hexomuxd` integration `*_test.go`)
  - `app/backend/api/grid_store.go`, `app/backend/api/grid_store_test.go`
  - `app/backend/cmd/xk/grid.go`, `app/backend/cmd/xk/grid_test.go`
- **Modified files**:
  - `app/backend/internal/fsatomic/fsatomic.go` (+ tests)
  - `app/backend/internal/apphome/apphome.go` (+ tests)
  - `app/backend/api/router.go`, `app/backend/api/gig_presets.go`
  - `app/backend/internal/tabaddr/ref.go`, `app/backend/internal/tabaddr/tabaddr.go` (+ tests)
  - `app/backend/cmd/xk/tab_url.go`, `app/backend/cmd/xk/gig_context.go`, `app/backend/cmd/xk/agent_hook.go`, `app/backend/cmd/xk/mux*.go`, `app/backend/cmd/xk/riff.go`, `app/backend/cmd/xk/root.go`
  - `app/backend/internal/riff/` (Grid spawn adapter + preset ladder helper)
  - `app/backend/internal/autopilot/` (Grid spawner adapter preserving `Attempt.Group` & `PlanDone`)
- **Non-impact / safety**: Zero changes to existing tmux `/api/servers`, `/api/sessions`, `/api/windows`, `/ws/terminals`, `internal/snapshot`, or frontend UI (`GR2`/`GR3` own frontend).

## Open Questions

None — `SHL-93` (`GR-D1`) and `SHL-91` (`GR-R1`) locked the workspace hierarchy, schema, durability model, reconciliation states, and legacy migration rules.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Flatten Groups to `Workspace -> ordered Tabs (+ optional tags)` with lazy per-workspace `hexomuxd` daemons addressed via `mux_id` | Locked by human decision `SHL-93` (`GR-D1`) and research spec `SHL-91` (`GR-R1`) | S:95 R:80 A:95 D:95 |
| 2 | Certain | Plain-file JSON store under `$XDG_STATE_HOME/hexokit/grid/` using per-file `flock`, CAS `expected_rev`, `f.Sync()`, `os.Rename()`, and `dir.Sync()` — no SQLite/ORM | Mandated by Constitution §II and locked by `SHL-93` (`GR-D1`) | S:95 R:85 A:95 D:95 |
| 3 | Certain | Uniform HTTP verbs (`GET` reads, `POST` mutations) under `/api/grid/*` while leaving legacy tmux `/api/*` and `/ws/terminals` untouched | Mandated by Constitution §IX and `SHL-97`/`SHL-93` zero-loss rollback requirement | S:90 R:90 A:95 D:95 |
| 4 | Certain | Use `shllai/hexomux` `v0.1.3` HMXP v1 `TerminalStateRestorable`, `CapTerminalMetadata`, and `HEXOMUX_*` env injection as primary live reconciliation source, with read-only `manifest.json` fallback only when `hexomuxd` is unreachable | Verified in `internal/hexomux` (`SHL-97`) and `configs/hexomux/pinned-version.env` (`v0.1.3`) | S:90 R:85 A:95 D:90 |
| 5 | Confident | Implement Crockford Base32 prefixed ULIDs (`ws_`, `tab_`, `stk_`, `sfc_`, `res_`) in Go stdlib (`crypto/rand` + monotonic ms) rather than adding an external ULID module | Keeps `go.mod` dependency surface minimal while strictly satisfying `GR-D1`'s prefixed ULID contract | S:65 R:80 A:75 D:70 |
| 6 | Confident | Evaluate `op_id` idempotency ring BEFORE CAS `expected_rev` inside the file lock, returning the prior committed result on matching digest and `409 Conflict` on digest mismatch | Standard idempotent-retry semantics: lets a client safely retry after a post-commit network drop even though `rev` already incremented | S:70 R:75 A:80 D:75 |
| 7 | Confident | Add `fsatomic.WriteFileSync` (with `f.Sync()` + `dir.Sync()`) alongside existing `fsatomic.WriteFile` instead of changing all unrelated callers | Delivers strict crash durability for `gridstore` without regressing latency of existing non-critical cache writers | S:65 R:80 A:75 D:75 |
| 8 | Confident | Spawn lazy per-workspace `hexomuxd` processes detached (`Setsid: true`) via `exec.CommandContext` with `--state-dir <state>/mux/<mux_id> --shards 2` (plus `--no-manifest` when `ephemeral: true`) | Matches `GR-D1` and ensures `hexomuxd` terminals survive Go daemon restarts/shutdowns per Constitution §II & §VI | S:75 R:75 A:75 D:75 |
| 9 | Confident | Coexist legacy tmux and Grid CLI paths in `tab url`, `gig-context`, `agent hook`, `mux`, and `riff` by detecting `HEXOMUX_TERMINAL_ID`/`HEXOMUX_SOCKET` or explicit Grid targets while preserving `$TMUX` paths unchanged | Preserves 100% backward compatibility and zero-loss rollback while fulfilling all GR1b legacy bridge requirements | S:70 R:75 A:75 D:75 |

9 assumptions (4 certain, 5 confident, 0 tentative, 0 unresolved).
