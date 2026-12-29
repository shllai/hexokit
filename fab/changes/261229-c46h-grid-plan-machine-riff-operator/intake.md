# Intake: Migrate Plan Machine, xk riff & Operator onto Native Grid Workspaces

**Change**: 261229-c46h-grid-plan-machine-riff-operator
**Created**: 2026-12-29

## Origin

Initiated from Linear Plan Machine issue **SHL-128** (`PG5 · Migrate Plan Machine binding, xk riff & Operator onto native Grid workspaces (hexomuxd)`) under project **Pure HexoMux hexokit-grid** (`6b716d6d3be3`), executing the **C3 · Stock-Floor Bright + Pragmatic Cutover** plan approved in `SHL-125` (`PG2`). One-shot invocation via `/fab-new`; base branch targets `grid`.

> Migrate the user-facing agent orchestration loops on branch `grid` from tmux windows/options onto Grid workspaces + `hexomuxd` per `PG1`/`PG2`.
>
> File Ownership (disjoint for parallel builds):
> - `app/backend/internal/gridstore/` (schema/columns for workspace plan binding & issue links)
> - `app/backend/internal/planmachine/`, `app/backend/internal/riff/`, `app/backend/cmd/xk/plan*.go`, `app/backend/cmd/xk/riff.go`, `app/backend/api/plans*.go`
>
> Scope:
> - Persist Plan Machine workspace bindings (`plan_project_slug`) and tab/surface issue links (`plan_issue_key`) in Grid SQLite `state.db` instead of requiring `@rk_srv_plan_project` / `@rk_win_plan_issue` tmux options.
> - Teach `xk-grid plan bind/unbind/show/tick/chart` and `xk-grid riff` to spawn and track worker terminals directly in `hexomuxd` Grid workspaces, emitting canonical `/workspace/{ws}/{tab_id}#{sfc_id}` links.
> - Wire `PlanPage` (`Chart in Tab`, live tab badges, Operator pane) to navigate to Grid `/workspace/...` tabs instead of `/$server/$window`.
>
> Acceptance:
> - Go unit & integration tests (with `-race` and pinned `hexomuxd`) cover Grid-backed plan bind, tick dispatch, chart tab creation, and `xk riff` spawn without requiring a user tmux server.
> - Targets branch `grid`.

## Why

On branch `grid`, `hexokit-grid` (`xk-grid`) is being cut over to a pure, standalone HexoMux application that runs side-by-side with tmux-based `hexokit` with zero reliance on user tmux servers. While the embedded SQLite Grid store (`internal/gridstore`), `hexomuxd` relay (`internal/hexomux`), canonical `/workspace/{ws}/{tab_id}` routes, and basic `riff.SpawnGrid` scaffolding already exist, the user-facing agent orchestration loops still assume tmux is the durable backing store:

1. **Plan Machine bindings & issue links are tmux-bound**: `cmd/xk/plan*.go`, `api/plans*.go`, and `cmd/xk/plan_tick.go` hardcode `tmux.GetPlanProject`, `tmux.SetPlanProject`, `tmux.ClearPlanProject`, `tmux.ListPlanIssueWindows`, `tmux.SetWindowPlanIssue`, `tmux.ListServersStrict`, `tmux.GetOperatorRoot`, `tmux.CapturePanePlainCtx`, and `autopilot.RiffSpawner`. In `gridstore/sqlite.go`, `PlanProject` and `PlanIssue` exist only inside `doc_json` with no indexed SQLite columns/tables or dedicated store query methods.
2. **CLI & daemon spawn paths fail without tmux**: Running `xk-grid plan bind/unbind/show/tick/chart` or `xk-grid riff` on a machine without a user tmux server fails precondition checks (`$TMUX unset` or missing tmux sockets), does not stamp `plan_issue_key` onto Grid tabs/surfaces, and fails to emit canonical `/workspace/{ws}/{tab_id}#{sfc_id}` links.
3. **Plan UI routes still point to legacy tmux URLs**: `PlanPage`, `IssueInspector`, `MobilePlanView`, `PlanClearQueueDrawer`, `useSweep`, `StuckPaneTail`, and `PlanOperatorPane` still navigate to `/$server/$window` when focusing live worker tabs or opening `Chart in Tab`, and `PlanOperatorPane`'s workspace-bind picker only lists tmux `servers`.

Without this migration, `hexokit-grid` cannot bind plans, dispatch workers, chart issues, or run `xk-grid riff` without falling back to legacy tmux servers — blocking pure-HexoMux cutover and `PG6` (`SHL-129`) dead-code deletion.

## What Changes

### 1. Grid SQLite Schema, Indexed Columns & Query Helpers (`app/backend/internal/gridstore/`)

Extend `state.db` (`sqlite.go`, `schema.go`, `store.go`, `import_legacy.go`) in-place (pure-Go `modernc.org/sqlite`, zero ORM/migration framework per Constitution §II) so Plan Machine workspace bindings and tab/surface issue links are first-class indexed SQLite state kept atomically in sync with `WorkspaceDoc`:

- **SQLite DDL (`sqlite.go`)**:
  - Add column `plan_project_slug TEXT NOT NULL DEFAULT ''` to `workspaces` and partial index:
    ```sql
    CREATE INDEX IF NOT EXISTS idx_workspaces_plan_project
        ON workspaces(plan_project_slug) WHERE plan_project_slug != '';
    ```
  - Add table `plan_issue_links` with cascading workspace foreign key and lookup index:
    ```sql
    CREATE TABLE IF NOT EXISTS plan_issue_links (
        workspace_id   TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
        tab_id         TEXT NOT NULL,
        surface_id     TEXT NOT NULL DEFAULT '',
        plan_issue_key TEXT NOT NULL,
        PRIMARY KEY (workspace_id, tab_id, surface_id)
    );
    CREATE INDEX IF NOT EXISTS idx_plan_issue_links_ws_key
        ON plan_issue_links(workspace_id, plan_issue_key);
    ```
  - In `bootstrapSchema`, handle idempotent schema upgrade for pre-existing v1 `state.db` files: inspect `PRAGMA table_info(workspaces)`; if `plan_project_slug` is missing, execute `ALTER TABLE workspaces ADD COLUMN plan_project_slug TEXT NOT NULL DEFAULT ''` and backfill both `workspaces.plan_project_slug` and `plan_issue_links` from existing `workspaces.doc_json` rows before creating the index.
- **Document schema (`schema.go`)**:
  - Retain `WorkspaceDoc.PlanProject` (`json:"plan_project,omitempty"`) and `Tab.PlanIssue` (`json:"plan_issue,omitempty"`).
  - Add optional `Surface.PlanIssue string` (`json:"plan_issue,omitempty"`) so surface-level issue links round-trip cleanly alongside tab-level links.
- **Atomic synchronization (`store.go`, `import_legacy.go`)**:
  - Update `CreateWorkspace`, `updateWorkspaceRowTx`, `MutateTwoWorkspaces`, and `importLegacyIntoDB` to write `doc.PlanProject` into `workspaces.plan_project_slug` and replace `plan_issue_links` rows for `doc.ID` (`DELETE FROM plan_issue_links WHERE workspace_id = ?` + inserts for each `Tab.PlanIssue != ""` with `surface_id = ''` and each `Surface.PlanIssue != ""` with its owning `tab_id` and `surface_id`) inside the SAME `BEGIN IMMEDIATE` transaction.
- **Store query & mutation methods (`plan_links.go` in `internal/gridstore`)**:
  - `type PlanIssueTab struct { WorkspaceID, WorkspaceSlug, MuxID, TabID, TabTitle, SurfaceID, ResourceID, IssueKey, Cwd string; TerminalID uint64 }`
  - `GetPlanProject(wsIDOrSlug string) (string, error)` — reads `plan_project_slug` for a workspace (`ErrNotFound` if workspace does not exist).
  - `SetPlanProject(wsIDOrSlug, projectSlug string) error` — atomically sets `doc.PlanProject` and `workspaces.plan_project_slug` via CAS loop.
  - `ClearPlanProject(wsIDOrSlug string) error` — clears `doc.PlanProject` / `plan_project_slug` to `""`.
  - `ListPlanBindings() (map[string]string, error)` — returns `workspace_slug -> plan_project_slug` for all non-empty bindings via indexed SQL query (zero tmux calls).
  - `ListWorkspaceSlugs() ([]string, error)` — returns workspace slugs in `HostDoc.WorkspaceOrder` order.
  - `GetOperatorRoot(wsIDOrSlug string) (string, error)` — returns `WorkspaceDoc.OperatorRoot`, falling back to `WorkspaceDoc.DefaultCwd`.
  - `ListPlanIssueTabs(wsIDOrSlug string) ([]PlanIssueTab, error)` — joins `plan_issue_links` with the workspace doc to return live tab/surface metadata (resolving primary terminal surface `sfc_<ulid>`, `res_<ulid>`, `terminal_id`, and spawn/manifest `cwd` for tab-level links as well as surface-level links).
  - `SetTabPlanIssue(wsIDOrSlug, tabOrSurfaceID, issueKey string) error` and `ClearTabPlanIssue(wsIDOrSlug, tabOrSurfaceID string) error` — validates `validate.ValidateIssueKey(issueKey)` and stamps/clears `Tab.PlanIssue` (and `Surface.PlanIssue` when targeting a `sfc_<ulid>`) atomically in `state.db`.
- **Service live-inspection helpers (`plan_links.go` / `reconcile.go`)**:
  - Helper on `*Service` to snapshot live Grid terminals in a workspace into `map[string]operator.PaneInfo` (keyed by `sfc_<ulid>`, reporting live `Cwd`, `AgentState` from `AgentStateSidecar`, and `Dead` from `TerminalLiveState != TerminalLive`) and capture plain-text tail lines from a `hexomuxd` terminal via `DialExisting` + `GetScrollback` / screen snapshot (reusing `hexomux` row decoding, bounded by timeout, graceful degradation on offline daemon).

### 2. Grid-Native `xk-grid riff` & `internal/riff` Enhancements (`app/backend/internal/riff/`, `app/backend/cmd/xk/riff.go`)

Extend `riff.SpawnGrid` and `cmd/xk/riff.go` so `xk-grid riff` runs natively on Grid workspaces + `hexomuxd` without tmux and emits canonical Grid links:

- **`riff.GridOptions` & `riff.GridResult` (`internal/riff/grid.go`)**:
  - Add fields to `GridOptions`:
    - `Where string` (`"worktree"` default vs `"checkout"` — checkout skips `wt create` and opens directly in `RepoRoot`, used by `Chart in Tab` and existing-worktree reuse)
    - `Task string` (optional prompt / chart packet delivered to an agent pane via `ResolveAgentWithApproval` + `StartPrompt` / positional skill rendering, matching `riff.Options.Task`)
    - `PlanIssue string` (validated via `validate.ValidateIssueKey`, stamped onto `Tab.PlanIssue` and primary `Surface.PlanIssue` atomically in the workspace commit)
    - `Owner string`, `Marker string`, `Note string` (optional metadata for operator/autopilot worker tabs)
    - `WorktreeFetch bool`, `WorktreeNoUpstream bool` (forwarded to `buildWtCreateArgs` for autopilot/plan spawns)
    - `Origin string` (optional canonical origin for formatting `GridResult.URL`)
  - Add `URL string` (`json:"url"`) to `GridResult`, populated as canonical `/workspace/{workspace_slug}/{tab_id}#{first_surface_id}` via `tabaddr.FormatCanonicalGridURL(opts.Origin, wsDoc.Slug, tabID, firstSfcID)` (or relative `/workspace/{ws}/{tab_id}#{sfc_id}` when origin is empty).
  - Rollback guarantee: if `MutateWorkspace` or any terminal creation fails mid-spawn, close all newly created `hexomuxd` terminals best-effort and remove any newly created worktree best-effort before returning the error.
- **CLI default & flags (`cmd/xk/riff.go`)**:
  - Route to `runRiffGrid` automatically when `buildid.Current().Channel == buildid.ChannelGrid`, OR when `--grid` / `--workspace` is passed, OR when `$TMUX` is unset and `HEXOMUX_SOCKET` is set.
  - On `ChannelGrid`, waive the `$TMUX` precondition completely; accept `--workspace` (or `-L` as an alias for workspace slug on `ChannelGrid` for ergonomic parity with existing scripts/skills), resolve default workspace from `HEXOMUX_SOCKET` -> `state.db` `mux_id` lookup or first non-protected workspace in `HostDoc.WorkspaceOrder`.
  - Pass `Origin: resolveCanonicalOrigin(ctx)` into `riff.GridOptions` so both text output and `--json` receipts emit canonical `<origin>/workspace/{ws}/{tab_id}#{sfc_id}` URLs (`url` field on receipt).
  - On `ChannelStable`, preserve existing tmux `xk riff` behavior unchanged.

### 3. Grid-Native Plan Machine Engine & CLI (`app/backend/internal/planmachine/`, `app/backend/cmd/xk/plan*.go`, `app/backend/cmd/xk/cron_operator_loop.go`)

Migrate Plan Machine binding, inspection, deterministic tick, worker dispatch, and charting onto Grid `state.db` + `hexomuxd` when running on `ChannelGrid` (or when targeting a Grid workspace):

- **Plan Machine package (`internal/planmachine/`)**:
  - Update `queueLink(workspace string)` in `notify.go` (or parameterize via `Env.GridMode` / `buildid.Current().Channel == buildid.ChannelGrid`) so Grid notifications link to `/workspace/<workspace>?plan=queue` instead of `/<workspace>?plan=queue`.
  - Keep `Tick`'s `Env` contract clean and testable: `LivePanes`, `PlanTabs`, `StampTab`, `TabURL`, `QueueSnapshot`, `Enqueue`, `StepAutopilot` all work identically with Grid surface IDs (`sfc_<ulid>`) and tab IDs (`tab_<ulid>`). Add a Grid-aware constructor/adapter helper if helpful so both `cmd/xk/plan_tick.go` and integration tests can wire a `planmachine.Env` against an in-temp-dir `gridstore.Service` + pinned `hexomuxd` with zero tmux calls.
- **CLI workspace & binding resolution (`cmd/xk/plan.go`, `plan_clear*.go`, `plan_policy.go`, `plan_propose.go`, `plan_retry.go`)**:
  - Introduce injectable store/service seams (`planGridStoreFn = gridstore.OpenDefaultStore`, `planGridMuxManagerFn = gridstore.NewDefaultMuxManager`) and a helper `planUseGrid()` returning `true` when `buildid.Current().Channel == buildid.ChannelGrid` (or `--workspace` flag is explicitly supplied).
  - Add `--workspace` flag alongside `-L/--server` on plan subcommands (`bind`, `unbind`, `show`, `frontier`, `tick`, `inbox`, `answer`, `reject`, `chart`, `clear`, `policy`, `propose`, `retry`) and treat `-L`/`--server` as workspace slug/ID when in Grid mode.
  - Default workspace resolution in Grid mode (when neither `--workspace` nor `-L` is given):
    1. If `HEXOMUX_SOCKET` is set, match its `mux_id` to the workspace in `state.db`.
    2. Else if exactly one bound workspace exists (for read/tick commands) or one non-protected workspace exists in `state.db`, select it; otherwise return a clear actionable error naming `--workspace <slug>`.
  - `xk-grid plan bind <project> [--workspace <ws>] [--takeover]`: verifies workspace exists in `state.db` (refusing protected system workspaces like `_operator`), enforces `owner_host` single-owner fencing in Linear, persists `plan_project_slug` in `state.db` via `store.SetPlanProject`, and emits receipt (`workspace`, `project_slug`, `project_name`, `store: "grid_sqlite"`, `owner_host`).
  - `xk-grid plan unbind [--workspace <ws>]`: clears `plan_project_slug` in `state.db` and clears `owner_host` in Linear when no other Grid workspace binds the project.
  - `xk-grid plan list` / `show` / `frontier` / `inbox` / `clear` / `policy` / `propose` / `retry`: resolve bound plan slug from `state.db` via `store.GetPlanProject` / `store.ListPlanBindings` with zero tmux subprocesses.
  - `xk-grid plan chart <KEY>`: calls daemon `POST /api/plans/{id}/issues/{key}/chart` (passing `workspace`/`server`) and formats the returned canonical Grid URL `<origin>/workspace/{ws}/{tab_id}#{sfc_id}` (from `tab.URL` or `tabaddr.FormatCanonicalGridURL`).
- **Deterministic tick & Grid worker spawn (`cmd/xk/plan_tick.go`, `cmd/xk/cron_operator_loop.go`)**:
  - In `defaultPlanMachineEnv` (when in Grid mode), wire `planmachine.Env` and `autopilot.Env` directly onto `gridstore.Service` + `hexomuxd`:
    - `ResolveRepo`: uses `hop.NewClient().List` with fallback to `store.GetOperatorRoot(ws)` (no `tmux.GetOperatorRoot`).
    - `Spawn`: implements `autopilot.Spawner` backed by `gridstore.Service` + `riff.SpawnGrid` / `SpawnOperatorTab` — creates/reuses worktree via `wt create`, resolves agent launcher + prompt (`req.Prompt`) via `riff.ResolveAgentWithApproval`, spawns terminal directly in `hexomuxd`, stamps `tags: [req.Session]`, `origin_group: req.Session`, `owner: "operator"`, `marker: "auto"`, `note: req.Note`, invokes `req.Opened` with rollback closing the Grid tab on persistence error, and returns `autopilot.SpawnResult{PaneID: sfcID, WindowID: tabID, Session: req.Session, WorktreePath: wtPath, Branch: branch}`.
    - `LivePanes`: snapshots live Grid terminals in the workspace from `gridstore.Service` (keyed by `sfc_<ulid>`), zero tmux calls.
    - `HostPaneCwds`: snapshots live Grid terminal CWDs across all workspaces in `state.db` so dead-attempt worktree reuse checks work without tmux.
    - `PlanTabs`: reads `store.ListPlanIssueTabs(ws)` and maps to `planmachine`'s tab list.
    - `StampTab`: calls `store.SetTabPlanIssue(ws, surfaceID, issueKey)`.
    - `TabURL`: formats `<origin>/workspace/{ws}/{tab_id}#{sfc_id}` via `tabaddr.FormatCanonicalGridURL` (falling back to relative `/workspace/{ws}/{tab_id}#{sfc_id}` when origin is empty), so `Tick`'s Linear dispatch comment (`Dispatched in HexoKit workspace ...`) and `Action.TabURL` carry the canonical Grid surface URL!
  - In `cmd/xk/cron_operator_loop.go`: wire `HostLoopDeps.PlanProject` (and `ListServers` when `ChannelGrid`) to Grid `state.db` so the daemon's `HostLoop` runs deterministic `PlanTick` for Grid-bound workspaces without touching tmux or `internal/operatorloop/`.

### 4. Grid-Native Plan HTTP API (`app/backend/api/plans*.go`)

Update the `/api/plans` HTTP surface (`plans.go`, `plans_view.go`, `plans_chart.go`, `plans_watch.go`, `plans_artifacts.go`) so `hexokit-grid` serves live Plan joins, bindings, watcher events, stuck-pane tails, and `Chart in Tab` purely from `s.getGridService()` (`state.db` + `hexomuxd`):

- **Dual-mode backend seams (`plans.go`)**:
  - When `s.useGridPlans()` is true (`buildid.Current().Channel == buildid.ChannelGrid`, or explicit test override on `planDeps`), route the default implementations of `planListServers`, `planBoundProject`, `planBindProject`, `planOperatorRoot`, `planIssueTabs`, and `planCapturePane` to `s.getGridService()` (`state.db` + `hexomuxd`) with zero tmux calls:
    - `planListServers` → non-protected workspace slugs from `gridstore.Store.ListWorkspaceSlugs()`.
    - `planBoundProject` → `store.GetPlanProject(ws)`.
    - `planBindProject` → `store.SetPlanProject(ws, slug)` (rejecting protected workspaces like `_operator` with 403).
    - `planOperatorRoot` → `store.GetOperatorRoot(ws)`.
    - `planBindings` → reads bindings directly from `state.db` (fast SQLite read; no per-workspace tmux subprocess fan-out).
- **Live Plan tabs & stuck-pane tail capture (`plans_view.go`)**:
  - Extend `planTabView` additively with Grid fields:
    ```go
    type planTabView struct {
        Server       string          `json:"server"`
        Session      string          `json:"session"`
        WindowID     string          `json:"window_id"`
        Workspace    string          `json:"workspace,omitempty"`
        TabID        string          `json:"tab_id,omitempty"`
        SurfaceID    string          `json:"surface_id,omitempty"`
        URL          string          `json:"url,omitempty"`
        Name         string          `json:"name"`
        AgentState   tmux.AgentState `json:"agent_state"`
        IdleDuration string          `json:"idle_duration,omitempty"`
        PaneTail     string          `json:"pane_tail,omitempty"`
    }
    ```
  - In Grid mode, `readPlanTabs` calls `store.ListPlanIssueTabs(ws)` and reconciles against `ReconcileWorkspace` (`AgentStateSidecar` → `AgentState` + `IdleDuration`, `Terminal.Cwd` for linked-worktree PR resolution via `gitinfo.IsLinkedWorktree`), setting `Workspace: wsSlug`, `TabID: tabID`, `SurfaceID: sfcID`, `URL: "/workspace/" + wsSlug + "/" + tabID + "#" + sfcID`, `Server: wsSlug`, `WindowID: tabID`.
  - In `populateStuckPaneTails`, capture plain-text trailing lines from `hexomuxd` via the Grid capture helper for Grid tabs (bounded by `stuckPaneCaptureTimeout = 2s`), degrading silently to empty `PaneTail` if `hexomuxd` is unreachable.
- **Grid `Chart in Tab` (`plans_chart.go`)**:
  - Accept optional `"workspace"` alongside `"server"` in `planChartBody` (treating either as the target Grid workspace slug/ID in Grid mode; skipping `chartSession` tmux session lookup in Grid mode).
  - Extend `planChartResponse` additively with `Workspace`, `TabID`, `SurfaceID`, `URL` (`omitempty`):
    ```go
    type planChartResponse struct {
        Server    string `json:"server"`
        Session   string `json:"session"`
        WindowID  string `json:"window_id"`
        Workspace string `json:"workspace,omitempty"`
        TabID     string `json:"tab_id,omitempty"`
        SurfaceID string `json:"surface_id,omitempty"`
        URL       string `json:"url,omitempty"`
        Created   bool   `json:"created"`
    }
    ```
  - If a Grid tab linked to `key` already exists in a bound workspace, return it immediately with `Created: false` and canonical `URL: "/workspace/{ws}/{tab_id}#{sfc_id}"` (no tmux `SelectWindowInSession`).
  - Otherwise, resolve `repoRoot` via `chartRepoRoot` (using `hop` + `store.GetOperatorRoot`), validate optional `agent_preset`, and spawn a Grid terminal tab in `Where: "checkout"` mode via `riff.SpawnGrid` (with `Task: planmachine.BuildChartPacket(g, issue)`, `PlanIssue: issue.Identifier`, `TabTitle: issue.Identifier`). Notify `s.NotifyPlansChanged(g.Project.SlugID)` and return `Created: true` with `Workspace`, `TabID`, `SurfaceID`, and canonical `URL`.
- **Watcher (`plans_watch.go`)**:
  - Works seamlessly over `s.planBindings` and `s.readWorkspaceTabs`, emitting `event: plans` whenever Grid SQLite bindings or `plan_issue_links` tabs change.

### 5. Frontend Plan UI Navigation to Grid `/workspace/...` (`app/frontend/src/`)

Wire `PlanPage`, Clear Queue, and `PlanOperatorPane` so Grid tabs open canonical `/workspace/$workspace/$tab` (with `#sfc_id` hash) routes instead of `/$server/$window`:

- **API client types (`app/frontend/src/api/client.ts`)**:
  - Add optional `workspace?: string`, `tab_id?: string`, `surface_id?: string`, `url?: string` to `PlanTab` and `PlanChartTab`.
- **Shared navigation helper (`app/frontend/src/lib/plan-address.ts`)**:
  - Add `resolvePlanTabNavigation(tab: { server: string; window_id: string; workspace?: string; tab_id?: string; surface_id?: string })` returning either:
    - `{ to: "/workspace/$workspace/$tab", params: { workspace, tab }, hash?: surface_id }` when `tab.tab_id` is non-empty OR `tab.window_id.startsWith("tab_")`, OR
    - `{ to: "/$server/$window", params: { server: tab.server, window: tab.window_id } }` for legacy tmux tabs.
  - Add a compact display helper `formatPlanTabLabel(tab)` so badges/buttons show readable tab names (e.g. `tab.name` or shortened tab ID) rather than raw ULIDs.
- **Plan surfaces (`app/frontend/src/components/plan/` & `app/frontend/src/components/plan-clear-queue/`)**:
  - Update `plan-page.tsx`, `issue-inspector.tsx`, `mobile-plan-view.tsx`, `dag-canvas.tsx`, `stuck-pane-tail.tsx`, `drawer.tsx`, `card-view.tsx`, and `use-sweep.ts` to route every `Focus tab` badge click and `Chart in Tab` navigation through `resolvePlanTabNavigation`.
  - Update `plan-operator-pane.tsx`:
    - When `GridContext` workspaces exist (or tmux `servers` is empty on Grid), populate the Bind Workspace picker from Grid workspaces (excluding protected system workspaces like `_operator`) so users can bind plans to Grid workspaces directly from `PlanPage`.
    - Route watched-task / tab clicks through Grid `/workspace/$workspace/$tab` when targeting a Grid tab.

### 6. Disjointness with Parallel Builds (`PG3` / `PG4`)

To keep PR merge conflict-free with parallel `PG3` (`SHL-126`) and `PG4` (`SHL-127`) builds targeting `grid`:
- Do NOT modify logo/icon assets or `icontint` (`PG3`).
- Do NOT modify `router.tsx` legacy route removal, `/` Host Overview, `QuakeTerminal`, `cmd/xk/serve.go` `SeedHome`/`RefreshSweep`, or `internal/operatorloop/` (`PG4`).
- Keep `internal/autopilot/` untouched by placing the Grid `autopilot.Spawner` adapter in `cmd/xk/plan_tick.go` (or `internal/planmachine/`).

### 7. Verification & Tests

- Go unit & integration tests with `-race` and pinned `hexomuxd` (zero user tmux server required):
  - `internal/gridstore`: SQLite schema upgrade from pre-`plan_project_slug` v1 `state.db`, atomic sync of `workspaces.plan_project_slug` and `plan_issue_links` across create/update/move/delete/legacy-import, `GetPlanProject`/`SetPlanProject`/`ClearPlanProject`/`ListPlanBindings`/`ListPlanIssueTabs`/`SetTabPlanIssue`/`ClearTabPlanIssue`/`GetOperatorRoot`.
  - `internal/riff`: `SpawnGrid` with `Where: "checkout"`, `Task`, `PlanIssue`, multi-pane layouts, rollback on commit failure, and canonical `/workspace/{ws}/{tab_id}#{sfc_id}` URL formatting against pinned `hexomuxd`.
  - `internal/planmachine`: Grid-backed `Tick` end-to-end integration test (dispatch -> `hexomuxd` terminal spawned -> `plan_issue_key` stamped in `state.db` -> canonical `/workspace/{ws}/{tab_id}#{sfc_id}` comment & `TabURL` -> orphan/reconcile/retry without tmux) + `/workspace/<ws>?plan=queue` notification link.
  - `cmd/xk`: CLI tests with `buildid.OverrideForTest(buildid.ChannelGrid)` covering `xk-grid plan bind/unbind/show/tick/chart` and `xk-grid riff` with `$TMUX` unset and no tmux server, asserting canonical `/workspace/{ws}/{tab_id}#{sfc_id}` output.
  - `api`: HTTP tests with `buildid.OverrideForTest(buildid.ChannelGrid)` covering `GET /api/plans`, `GET /api/plans/{id}` (live Grid tabs + `hexomuxd` stuck-pane tail capture), `POST /api/plans/{id}/bind`, `POST /api/plans/{id}/issues/{key}/chart` (existing-tab focus + new checkout tab spawn on `hexomuxd`), and `planWatcher` updates — zero tmux required.
- Frontend Vitest unit tests covering `resolvePlanTabNavigation`, `PlanPage`, `IssueInspector`, `PlanClearQueueDrawer`, and `PlanOperatorPane` navigating to `/workspace/$workspace/$tab` (with `#sfc_id` hash) for Grid tabs.

## Affected Memory

- `hexokit/grid-store`: (modify) Document `workspaces.plan_project_slug` column, `plan_issue_links` table, idempotent v1 upgrade/backfill, `Surface.PlanIssue`, atomic sync in workspace mutations, and `Store`/`Service` Plan Machine query & capture helpers.
- `hexokit/plan-machine`: (modify) Document Grid-native workspace binding (`state.db` `plan_project_slug`), tab/surface issue linking (`plan_issue_links`), `ChannelGrid` default mode without tmux, canonical `/workspace/{ws}/{tab_id}#{sfc_id}` dispatch/chart links, `/workspace/<ws>?plan=queue` push links, and `hexomuxd` stuck-pane tail capture.
- `hexokit/xk-riff`: (modify) Document `xk-grid riff` Grid-native default on `ChannelGrid`, `riff.GridOptions` extensions (`Where`, `Task`, `PlanIssue`, `Origin`), rollback semantics, and canonical `/workspace/{ws}/{tab_id}#{sfc_id}` receipt URLs.
- `hexokit/api-and-sockets`: (modify) Document additive Grid fields (`workspace`, `tab_id`, `surface_id`, `url`) on `/api/plans/{id}` tab views and `POST /api/plans/{id}/issues/{key}/chart`, plus `ChannelGrid` SQLite/hexomuxd backing.
- `hexokit/ui/routes-and-shell`: (modify) Document `PlanPage`, Clear Queue, and `PlanOperatorPane` navigation to `/workspace/$workspace/$tab` (`#sfc_id`) for Grid tabs and Grid workspace binding picker.

## Impact

- **Backend**:
  - `app/backend/internal/gridstore/` (`sqlite.go`, `schema.go`, `store.go`, `import_legacy.go`, `service.go`, new `plan_links.go`, tests)
  - `app/backend/internal/riff/` (`grid.go`, `grid_test.go`)
  - `app/backend/internal/planmachine/` (`notify.go`, `tick.go`, tests)
  - `app/backend/cmd/xk/` (`plan.go`, `plan_tick.go`, `plan_clear.go`, `plan_clear_daemon.go`, `plan_clear_sweep.go`, `plan_policy.go`, `plan_propose.go`, `plan_retry.go`, `riff.go`, `cron_operator_loop.go`, tests)
  - `app/backend/api/` (`plans.go`, `plans_view.go`, `plans_chart.go`, `plans_watch.go`, `plans_artifacts.go`, tests)
- **Frontend**:
  - `app/frontend/src/api/client.ts`
  - `app/frontend/src/lib/plan-address.ts` (+ tests)
  - `app/frontend/src/components/plan/` (`plan-page.tsx`, `issue-inspector.tsx`, `mobile-plan-view.tsx`, `dag-canvas.tsx`, `stuck-pane-tail.tsx`, `plan-operator-pane.tsx`, tests)
  - `app/frontend/src/components/plan-clear-queue/` (`drawer.tsx`, `card-view.tsx`, `use-sweep.ts`, tests)
- **External integrations**: Uses pinned `hexomuxd` (already wired by `just setup` / `scripts/ensure-pinned-hexomux.sh`) and `wt` CLI (Constitution §III). Zero new external dependencies.
- **Target branch**: `grid` (PR base branch set to `grid`).

## Open Questions

None — scope, file ownership, schema design, canonical URL grammar (`/workspace/{ws}/{tab_id}#{sfc_id}`), and `ChannelGrid` cutover strategy are fully specified by `SHL-128`, `SHL-125` (`PG2`), and existing codebase conventions.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Persist `plan_project_slug` as an indexed column on `workspaces` and tab/surface `plan_issue_key` links in a `plan_issue_links` table inside `state.db`, synchronized atomically with `doc_json` in the same `BEGIN IMMEDIATE` transaction | Directly mandated by SHL-128 Scope and Constitution §II (pure-Go `modernc.org/sqlite`, no ORM/migration framework, WAL + FULL); existing `WorkspaceDoc.PlanProject` and `Tab.PlanIssue` already exist in `schema.go` | S:95 R:85 A:95 D:90 |
| 2 | Certain | Gate default Grid-only behavior on `buildid.Current().Channel == buildid.ChannelGrid` (while still honoring explicit `--workspace`/`--grid`/`HEXOMUX_SOCKET` on `ChannelStable`) so `xk-grid` requires zero tmux servers while `xk` preserves legacy tmux behavior | Matches PG2 (`SHL-125`) side-by-side `hexokit-grid` (`xk-grid`) vs tmux `hexokit` (`xk`) architecture and existing `buildid.ChannelGrid` usage across `app/backend/` | S:90 R:85 A:90 D:90 |
| 3 | Certain | Emit canonical `/workspace/{ws}/{tab_id}#{sfc_id}` URLs via existing `tabaddr.FormatCanonicalGridURL` and add `workspace`/`tab_id`/`surface_id`/`url` additively to `PlanTab`, `PlanChartTab`, and `riff.GridResult` | Directly specified by SHL-128 Scope and aligned with `internal/tabaddr/ref.go` (`FormatCanonicalGridURL`) and `gridstore/resolve.go` | S:95 R:90 A:95 D:95 |
| 4 | Certain | Keep `internal/autopilot/`, `internal/operatorloop/`, `cmd/xk/serve.go`, `router.tsx`, and `QuakeTerminal` untouched by placing the Grid `autopilot.Spawner` adapter in `cmd/xk/plan_tick.go` and wiring `HostLoopDeps` in `cmd/xk/cron_operator_loop.go` | Preserves strict file-ownership disjointness with parallel `PG3` (`SHL-126`) and `PG4` (`SHL-127`) builds on branch `grid` while delivering full end-to-end Grid tick dispatch | S:85 R:85 A:85 D:80 |
| 5 | Confident | Capture `stuck_agent` pane tails on Grid via `gridstore.MuxManager.DialExisting` + `hexomux.Client.GetScrollback` (bounded by `stuckPaneCaptureTimeout = 2s`, degrading to empty string when offline) | Reuses existing `internal/hexomux` client capabilities (`GetScrollback`) and matches `plans_view.go`'s non-fatal timeout contract without calling tmux | S:75 R:85 A:80 D:75 |
| 6 | Confident | In `PlanOperatorPane`, source the Bind Workspace picker from Grid workspaces when Grid workspaces are present (or tmux servers list is empty on Grid) while leaving `QuakeTerminal` `<GridTerminal>` migration to `PG4` (`SHL-127`) | Fulfills SHL-128's `PlanPage` Operator pane requirement cleanly without colliding with `PG4`'s ownership of `QuakeTerminal` and `_operator` protected workspace bootstrap | S:80 R:80 A:80 D:75 |

6 assumptions (4 certain, 2 confident, 0 tentative, 0 unresolved).
