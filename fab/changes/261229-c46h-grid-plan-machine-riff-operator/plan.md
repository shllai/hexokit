# Plan: Migrate Plan Machine, xk riff & Operator onto Native Grid Workspaces

**Change**: 261229-c46h-grid-plan-machine-riff-operator
**Intake**: `intake.md`

## Requirements

### Grid Store: Plan Machine Bindings & Issue Links

#### R1: Indexed SQLite Persistence for Workspace Plan Bindings & Tab/Surface Issue Links
`app/backend/internal/gridstore` SHALL persist workspace Plan Machine bindings (`plan_project_slug`) and tab/surface issue links (`plan_issue_key`) as indexed relational state inside `$XDG_STATE_HOME/hexokit/grid/state.db` (pure-Go `modernc.org/sqlite`, WAL + `synchronous=FULL`, zero ORM/migration framework) synchronized atomically with `WorkspaceDoc` JSON inside the same `BEGIN IMMEDIATE` transaction.

- **GIVEN** a new or pre-existing v1 `state.db` lacking `workspaces.plan_project_slug` or `plan_issue_links`
- **WHEN** `Store` opens the database (`bootstrapSchema`)
- **THEN** `workspaces` has `plan_project_slug TEXT NOT NULL DEFAULT ''` with partial index `idx_workspaces_plan_project`, `plan_issue_links (workspace_id, tab_id, surface_id, plan_issue_key)` exists with `ON DELETE CASCADE` and index `idx_plan_issue_links_ws_key`, and any pre-existing `doc_json` `plan_project` / `plan_issue` values are backfilled idempotently
- **AND WHEN** a workspace is created, mutated, moved across workspaces, or legacy-imported
- **THEN** `workspaces.plan_project_slug` and `plan_issue_links` update atomically with `doc_json` in the same SQLite transaction (including `Surface.PlanIssue` alongside `Tab.PlanIssue`).

#### R2: Store & Service Query, Mutation, and Live-Inspection Helpers for Plan Machine
`internal/gridstore` SHALL expose fresh-read Store methods (`GetPlanProject`, `SetPlanProject`, `ClearPlanProject`, `ListPlanBindings`, `ListWorkspaceSlugs`, `GetOperatorRoot`, `ListPlanIssueTabs`, `SetTabPlanIssue`, `ClearTabPlanIssue`) and Service live-inspection helpers (workspace live terminal snapshot into `map[string]operator.PaneInfo` keyed by `sfc_<ulid>`, host-wide live terminal CWD snapshot, and bounded `hexomuxd` plain-text scrollback tail capture) requiring zero tmux calls.

- **GIVEN** a Grid workspace in `state.db` with a live `hexomuxd` terminal tab linked to `SHL-128`
- **WHEN** `SetPlanProject`, `ListPlanBindings`, `SetTabPlanIssue`, `ListPlanIssueTabs`, `SnapshotWorkspacePanes`, or `CaptureTerminalTail` is called
- **THEN** each method reads/writes `state.db` and `hexomuxd` directly with zero tmux subprocesses, validates `issueKey` via `validate.ValidateIssueKey`, and degrades gracefully (empty tail, no error) if `hexomuxd` is offline during non-fatal tail capture.

### Riff Engine & CLI: Native Grid Spawn

#### R3: `riff.SpawnGrid` Checkout Mode, Task Delivery, PlanIssue Stamping & Canonical URL Receipts
`app/backend/internal/riff/grid.go` SHALL extend `GridOptions` with `Where` (`"worktree"` default vs `"checkout"`), `Task`, `PlanIssue`, `Owner`, `Marker`, `Note`, `WorktreeFetch`, `WorktreeNoUpstream`, and `Origin`, and extend `GridResult` with canonical `URL` (`/workspace/{ws}/{tab_id}#{sfc_id}` via `tabaddr.FormatCanonicalGridURL`), stamping `PlanIssue` onto the created `Tab` and primary `Surface` atomically and rolling back newly created `hexomuxd` terminals (and newly created worktrees) on failure.

- **GIVEN** a Grid workspace in `state.db` and pinned `hexomuxd` with zero tmux server running
- **WHEN** `riff.SpawnGrid` is called in `"worktree"` or `"checkout"` mode with optional `Task` and `PlanIssue`
- **THEN** `hexomuxd` is lazily started, terminals are created directly in `hexomuxd`, one Grid tab is committed atomically with `Tab.PlanIssue` and primary `Surface.PlanIssue`, and `GridResult.URL` is the canonical `/workspace/{ws}/{tab_id}#{sfc_id}` link
- **AND WHEN** workspace commit fails after terminal creation
- **THEN** all newly spawned `hexomuxd` terminals are closed best-effort and no orphan tab is committed.

#### R4: `xk-grid riff` Grid-Native Default Without `$TMUX`
`app/backend/cmd/xk/riff.go` SHALL route `xk-grid riff` (`buildid.Current().Channel == buildid.ChannelGrid`) — as well as explicit `--grid`, `--workspace`, or `$TMUX`-absent + `HEXOMUX_SOCKET`-present invocations — through `runRiffGrid` without requiring `$TMUX` or a user tmux server, accepting `--workspace` (or `-L` as workspace alias in Grid mode), resolving default workspace from `HEXOMUX_SOCKET` or the first non-protected workspace in `state.db`, and emitting canonical `/workspace/{ws}/{tab_id}#{sfc_id}` URLs in text and `--json` output while keeping `ChannelStable` tmux behavior unchanged.

- **GIVEN** `buildid.ChannelGrid` and `$TMUX` unset with zero tmux server running
- **WHEN** `xk-grid riff --cmd "echo hi" --repo <repo> --json` runs against a Grid workspace in `state.db`
- **THEN** it succeeds with exit code `0`, creates a Grid tab on `hexomuxd`, and returns a JSON receipt whose `url` matches `/workspace/{ws}/{tab_id}#{sfc_id}`.

### Plan Machine Engine, CLI & Operator Loop: Native Grid Orchestration

#### R5: Grid-Native Plan Machine CLI (`bind`, `unbind`, `show`, `tick`, `chart`, etc.) & Daemon `HostLoop` Wiring
On `buildid.ChannelGrid` (or when `--workspace` is specified), `app/backend/cmd/xk/plan*.go`, `app/backend/cmd/xk/cron_operator_loop.go`, and `app/backend/internal/planmachine/notify.go` SHALL resolve workspace bindings, repo roots, live worker panes, plan tabs, issue stamping, worker spawning, and notification links directly against Grid `state.db` + `hexomuxd` with zero user tmux server required.

- **GIVEN** `buildid.ChannelGrid` with a Grid workspace in `state.db` and zero tmux server running
- **WHEN** `xk-grid plan bind <slug>`, `show`, `tick`, `chart <KEY>`, and `unbind` execute
- **THEN** `bind`/`unbind` persist/clear `plan_project_slug` in `state.db` (refusing protected workspaces like `_operator` and honoring Linear `owner_host` fencing), `tick` dispatches AI leaves via a Grid `autopilot.Spawner` directly onto `hexomuxd`, stamps `plan_issue_key` in `state.db`, emits canonical `/workspace/{ws}/{tab_id}#{sfc_id}` URLs in `Action.TabURL` and Linear dispatch comments, and links notifications to `/workspace/<ws>?plan=queue`
- **AND** `buildHostOperatorLoop` in `cmd/xk/cron_operator_loop.go` wires `HostLoopDeps.PlanProject` and `ListServers` to Grid `state.db` when on `ChannelGrid` without modifying `internal/operatorloop/`.

### HTTP Plan API: Native Grid Backing

#### R6: Grid-Backed `/api/plans*` Endpoints, `Chart in Tab`, Watcher & Stuck-Pane Tails
On `buildid.ChannelGrid` (or when configured for Grid in tests), `app/backend/api/plans*.go` SHALL serve `GET /api/plans`, `GET /api/plans/{id}`, `POST /api/plans/{id}/bind`, `POST /api/plans/{id}/issues/{key}/chart`, and `planWatcher` directly from `s.getGridService()` (`state.db` + `hexomuxd`) with zero tmux calls, returning additive Grid fields (`workspace`, `tab_id`, `surface_id`, `url`) on `planTabView` and `planChartResponse`.

- **GIVEN** an API `Server` running on `buildid.ChannelGrid` with `s.SetGridService(svc)` and zero tmux server
- **WHEN** a client calls `POST /api/plans/{id}/bind`, `GET /api/plans`, `GET /api/plans/{id}`, and `POST /api/plans/{id}/issues/{key}/chart`
- **THEN** `bind` persists `plan_project_slug` in `state.db` (403 on protected workspaces), `GET /api/plans/{id}` joins live Grid tabs (`workspace`, `tab_id`, `surface_id`, `url`, `agent_state`, linked-worktree PR, and `hexomuxd` `pane_tail` for `stuck_agent` cards), and `chart` focuses an existing linked Grid tab (`created: false`) or spawns a new `Where: "checkout"` Grid tab via `riff.SpawnGrid` (`created: true`) returning canonical `/workspace/{ws}/{tab_id}#{sfc_id}`.

### Frontend Plan UI: Grid `/workspace/...` Navigation

#### R7: `PlanPage`, Clear Queue & `PlanOperatorPane` Navigation to Grid `/workspace/$workspace/$tab`
`app/frontend/src/api/client.ts`, `app/frontend/src/lib/plan-address.ts`, `app/frontend/src/components/plan/*`, and `app/frontend/src/components/plan-clear-queue/*` SHALL route Grid plan tabs (carrying `tab_id` or `window_id` starting with `tab_`) to `/workspace/$workspace/$tab` (with `#sfc_id` hash when `surface_id` is present) across `Chart in Tab`, live tab badges, stuck-pane tail links, mobile views, Clear Queue drawer/sweep, and `PlanOperatorPane`, and SHALL populate `PlanOperatorPane`'s Bind Workspace picker from Grid workspaces when available.

- **GIVEN** a `PlanDetail` issue whose `tabs` or `chartPlanIssue` response contains `{ workspace: "hexokit", tab_id: "tab_01...", surface_id: "sfc_01...", url: "/workspace/hexokit/tab_01...#sfc_01..." }`
- **WHEN** a user clicks a live tab badge, `Focus`, or `Chart in Tab` on `PlanPage`, `IssueInspector`, `MobilePlanView`, `PlanClearQueueDrawer`, or `PlanOperatorPane`
- **THEN** TanStack Router navigates to `{ to: "/workspace/$workspace/$tab", params: { workspace: "hexokit", tab: "tab_01..." }, hash: "sfc_01..." }` instead of `/$server/$window`
- **AND** legacy tmux tabs (`window_id: "@8"`, no `tab_id`) continue navigating to `/$server/$window`.

### Non-Goals

- Modifying logo/icon assets or `icontint` — owned by parallel `PG3` (`SHL-126`).
- Modifying `router.tsx` legacy route removal, `/` Host Overview, `QuakeTerminal` `<GridTerminal>` cutover, `cmd/xk/serve.go` `SeedHome`/`RefreshSweep`, `internal/operatorloop/`, or `internal/autopilot/` — owned by parallel `PG4` (`SHL-127`) or kept untouched for file-ownership disjointness.
- Deleting legacy `ChannelStable` tmux Plan Machine / `xk riff` code paths — deferred to `PG6` (`SHL-129`).

### Design Decisions

#### Relational Index Columns Synced Atomically with `doc_json`
**Decision**: Store `plan_project_slug` as an indexed column on `workspaces` and tab/surface `plan_issue_key` links in a dedicated `plan_issue_links` table, both updated inside the same `BEGIN IMMEDIATE` transaction as `doc_json`.
**Why**: Satisfies fast SQLite binding/link lookups without full JSON scans while guaranteeing zero drift between `WorkspaceDoc` and relational indexes, using plain DDL and idempotent `PRAGMA table_info` + `ALTER TABLE` backfill (Constitution §II: no ORM or migration framework).
**Rejected**: Storing bindings/links only in `doc_json` (forces full workspace deserialization on every `ListPlanBindings`/`planWatcher` tick) or storing them only in separate tables outside `WorkspaceDoc` (splits single-document workspace snapshots and CAS invariants).
*Introduced by*: 261229-c46h-grid-plan-machine-riff-operator

#### Grid `autopilot.Spawner` Adapter in `cmd/xk/plan_tick.go`
**Decision**: Implement the Grid `autopilot.Spawner` adapter directly in `cmd/xk/plan_tick.go` using `gridstore.Service` + `riff.SpawnGrid` / `SpawnOperatorTab` rather than editing `internal/autopilot/grid_spawn.go`.
**Why**: Preserves strict file-ownership disjointness with parallel `PG3`/`PG4` builds while supporting full `req.Prompt` agent delivery, `wt create` flags (`--base`, `--fetch`, `--no-upstream`), `req.Prepare`, and `req.Opened` rollback.
**Rejected**: Modifying `internal/autopilot/` directly (outside SHL-128's declared file ownership).
*Introduced by*: 261229-c46h-grid-plan-machine-riff-operator

## Tasks

### Phase 1: Grid SQLite Schema & Store Helpers

- [x] T001 Extend `app/backend/internal/gridstore/sqlite.go`, `schema.go`, `store.go`, and `import_legacy.go` with `workspaces.plan_project_slug` column + index, `plan_issue_links` table + index, idempotent v1 schema upgrade/backfill in `bootstrapSchema`, `Surface.PlanIssue`, and atomic synchronization in `CreateWorkspace`/`updateWorkspaceRowTx`/`MutateTwoWorkspaces`/`importLegacyIntoDB` <!-- R1 -->
- [x] T002 Add `app/backend/internal/gridstore/plan_links.go` implementing `PlanIssueTab`, `GetPlanProject`, `SetPlanProject`, `ClearPlanProject`, `ListPlanBindings`, `ListWorkspaceSlugs`, `GetOperatorRoot`, `ListPlanIssueTabs`, `SetTabPlanIssue`, `ClearTabPlanIssue`, and `*Service` helpers (`SnapshotWorkspacePanes`, `SnapshotHostPaneCwds`, `CaptureTerminalTail`) with unit & `-race` tests in `app/backend/internal/gridstore/plan_links_test.go` <!-- R1, R2 -->

### Phase 2: Grid-Native `internal/riff` & `xk-grid riff`

- [x] T003 Extend `app/backend/internal/riff/grid.go` (`GridOptions` with `Where`, `Task`, `PlanIssue`, `Owner`, `Marker`, `Note`, `WorktreeFetch`, `WorktreeNoUpstream`, `Origin`; `GridResult.URL` via `tabaddr.FormatCanonicalGridURL`; `PlanIssue` validation & atomic stamping on tab + primary surface; worktree + terminal rollback) and expand tests in `app/backend/internal/riff/grid_test.go` using pinned `hexomuxd` <!-- R3 -->
- [x] T004 Update `app/backend/cmd/xk/riff.go` to default `ChannelGrid` (`xk-grid riff`) onto `runRiffGrid` with zero `$TMUX` requirement, resolve default workspace (`HEXOMUX_SOCKET` → first non-protected workspace), accept `-L` as workspace alias in Grid mode, and emit canonical `/workspace/{ws}/{tab_id}#{sfc_id}` URLs; add unit/integration tests in `app/backend/cmd/xk/riff_grid_test.go` <!-- R4 -->

### Phase 3: Grid-Native Plan Machine Engine, CLI & Daemon Loop

- [x] T005 Update `app/backend/internal/planmachine/notify.go` (and `notify_test.go`) to emit `/workspace/<ws>?plan=queue` links when running in Grid mode (`buildid.ChannelGrid` or `Env.GridMode`), keeping legacy `/<ws>?plan=queue` on `ChannelStable` <!-- R5 -->
- [x] T006 Update `app/backend/cmd/xk/plan.go`, `plan_clear.go`, `plan_clear_daemon.go`, `plan_clear_sweep.go`, `plan_policy.go`, `plan_propose.go`, and `plan_retry.go` to add `--workspace`, detect Grid mode (`ChannelGrid` or `--workspace`), read/write workspace bindings via `gridstore.Store` (`SetPlanProject`/`ClearPlanProject`/`GetPlanProject`/`ListPlanBindings`) with zero tmux calls, refuse protected workspaces, and format canonical `/workspace/{ws}/{tab_id}#{sfc_id}` chart URLs <!-- R5 -->
- [x] T007 Update `app/backend/cmd/xk/plan_tick.go` and `app/backend/cmd/xk/cron_operator_loop.go` to wire Grid-mode `defaultPlanMachineEnv` (`gridstore.Service` + `hexomuxd` `autopilot.Spawner`, `SnapshotWorkspacePanes`, `SnapshotHostPaneCwds`, `ListPlanIssueTabs`, `SetTabPlanIssue`, `GetOperatorRoot`, canonical `TabURL`) and `HostLoopDeps` (`PlanProject` / `ListServers` from `state.db` on `ChannelGrid`), plus unit & pinned-`hexomuxd` integration tests in `app/backend/cmd/xk/plan_grid_test.go` <!-- R5 --> <!-- rework: rollback newly created worktree on any post-wt-create failure and pass WorktreeNoUpstream in gridPlanSpawner.Spawn -->

### Phase 4: Grid-Native Plan HTTP API

- [x] T008 Update `app/backend/api/plans.go`, `plans_view.go`, `plans_chart.go`, `plans_watch.go`, and `plans_artifacts.go` so `ChannelGrid` (and Grid test override) uses `s.getGridService()` (`state.db` + `hexomuxd`) for bindings, workspace listing, operator root, live `planTabView` (`workspace`, `tab_id`, `surface_id`, `url`, `agent_state`, linked-worktree PR, `hexomuxd` `pane_tail`), `POST /api/plans/{id}/issues/{key}/chart` (`riff.SpawnGrid` in `"checkout"` mode + existing-tab focus), and `planWatcher`, with zero tmux calls <!-- R6 --> <!-- rework: resolve linked-worktree PRs for live Grid tabs in planIssuePR using tab.gridCwd, and remove unused planDeps.useGrid -->
- [x] T009 Add comprehensive `-race` HTTP & pinned-`hexomuxd` integration tests in `app/backend/api/plans_grid_test.go` covering Grid plan bind (incl. protected-workspace refusal), `GET /api/plans`, `GET /api/plans/{id}` (live Grid tabs + stuck-pane tail), `POST /api/plans/{id}/issues/{key}/chart` (spawn + focus dedupe), and watcher notifications without any tmux server <!-- R6 --> <!-- rework: add test proving live Grid linked-worktree tab resolves PR via .status.yaml / gridCwd -->

### Phase 5: Frontend Plan UI Navigation to `/workspace/...`

- [x] T010 [P] Update `app/frontend/src/api/client.ts` (additive Grid fields on `PlanTab` & `PlanChartTab`) and `app/frontend/src/lib/plan-address.ts` (add `resolvePlanTabNavigation` & `formatPlanTabLabel` + unit tests in `plan-address.test.ts`) <!-- R7 -->
- [x] T011 Update `app/frontend/src/components/plan/` (`plan-page.tsx`, `issue-inspector.tsx`, `mobile-plan-view.tsx`, `dag-canvas.tsx`, `stuck-pane-tail.tsx`, `plan-operator-pane.tsx`) and `app/frontend/src/components/plan-clear-queue/` (`drawer.tsx`, `card-view.tsx`, `use-sweep.ts`) to navigate Grid tabs to `/workspace/$workspace/$tab` (`#sfc_id`) via `resolvePlanTabNavigation` and populate `PlanOperatorPane`'s bind picker from Grid workspaces when available, updating/adding Vitest unit tests <!-- R7 -->

### Phase 6: Cross-Layer Verification

- [x] T012 Run targeted Go `-race` tests across `internal/gridstore`, `internal/riff`, `internal/planmachine`, `cmd/xk`, and `api` (via `just test-backend` / scoped `go test -race`), frontend typecheck + Vitest tests (`just test-frontend`), and `just lint`, fixing any failures <!-- R1, R2, R3, R4, R5, R6, R7 --> <!-- rework: re-verify all affected Go -race tests and lint after rework -->

## Execution Order

- T001 blocks T002; T002 blocks T003, T006, T007, T008.
- T003 blocks T004, T007, T008.
- T005, T006, T007, T008, T009 execute after T002/T003; T010 can run in parallel with backend tasks and blocks T011.
- T012 runs last after all implementation tasks complete.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `state.db` persists `workspaces.plan_project_slug` and `plan_issue_links` atomically in sync with `doc_json` across create, update, cross-workspace move, delete cascade, legacy import, and idempotent v1 DB upgrade.
- [x] A-002 R2: `gridstore.Store` and `gridstore.Service` expose `GetPlanProject`, `SetPlanProject`, `ClearPlanProject`, `ListPlanBindings`, `ListWorkspaceSlugs`, `GetOperatorRoot`, `ListPlanIssueTabs`, `SetTabPlanIssue`, `ClearTabPlanIssue`, `SnapshotWorkspacePanes`, `SnapshotHostPaneCwds`, and `CaptureTerminalTail` with zero tmux dependency.
- [x] A-003 R3: `riff.SpawnGrid` supports `Where: "checkout"`, `Task`, `PlanIssue` validation/stamping, `Owner`/`Marker`/`Note`, `WorktreeFetch`/`WorktreeNoUpstream`, rollback of terminals/worktree on failure, and canonical `/workspace/{ws}/{tab_id}#{sfc_id}` URL in `GridResult.URL`.
- [x] A-004 R4: `xk-grid riff` defaults to Grid mode on `ChannelGrid` without `$TMUX` or a tmux server, resolves default workspace cleanly, and prints canonical `/workspace/{ws}/{tab_id}#{sfc_id}` links in text and `--json` receipts.
- [x] A-005 R5: `xk-grid plan bind/unbind/show/tick/chart` and daemon `HostLoop` operate natively on Grid `state.db` + `hexomuxd` without tmux, stamping `plan_issue_key`, dispatching worker terminals directly in `hexomuxd`, and emitting canonical `/workspace/{ws}/{tab_id}#{sfc_id}` and `/workspace/<ws>?plan=queue` links.
- [x] A-006 R6: `/api/plans`, `/api/plans/{id}`, `/api/plans/{id}/bind`, `/api/plans/{id}/issues/{key}/chart`, and `planWatcher` run natively on `gridstore.Service` + `hexomuxd` on `ChannelGrid` with additive `workspace`/`tab_id`/`surface_id`/`url` fields and `hexomuxd` stuck-pane tail capture.
- [x] A-007 R7: `PlanPage`, `IssueInspector`, `MobilePlanView`, `PlanClearQueueDrawer`, `useSweep`, `StuckPaneTail`, and `PlanOperatorPane` navigate Grid tabs to `/workspace/$workspace/$tab` (`#sfc_id`) and allow binding plans to Grid workspaces in `PlanOperatorPane`.

### Behavioral Correctness

- [x] A-008 R4: On `ChannelStable`, existing tmux `xk riff` and `xk plan` paths retain identical behavior when `--workspace`/`--grid` is not passed.
- [x] A-009 R6: Calling `POST /api/plans/{id}/issues/{key}/chart` twice for the same issue returns the existing Grid tab with `created: false` and does not spawn a duplicate `hexomuxd` terminal.
- [x] A-010 R7: Legacy tmux `PlanTab` objects (`window_id: "@8"`, no `tab_id`) continue routing to `/$server/$window` without regression.

### Scenario Coverage

- [x] A-011 R1: Unit test verifies opening a pre-existing v1 `state.db` (without `plan_project_slug` / `plan_issue_links`) upgrades in place and backfills existing `doc_json` bindings and tab issue links.
- [x] A-012 R3: Integration test with `-race` and pinned `hexomuxd` verifies `riff.SpawnGrid` in checkout and worktree modes stamps `plan_issue_key` in `state.db`, returns `/workspace/{ws}/{tab_id}#{sfc_id}`, and cleans up terminals on commit failure.
- [x] A-013 R5: Integration test with `-race` and pinned `hexomuxd` (no tmux server) covers `xk-grid plan bind` -> `tick` dispatch spawning a worker terminal in `hexomuxd` and stamping `plan_issue_key` + canonical URL comment -> `unbind`.
- [x] A-014 R6: HTTP integration test with `-race` and pinned `hexomuxd` (no tmux server) covers Grid `/api/plans/{id}/bind`, `/api/plans/{id}` (with stuck-pane tail), and `/api/plans/{id}/issues/{key}/chart` (create + focus dedupe).
- [x] A-015 R7: Frontend Vitest tests cover Grid tab navigation (`/workspace/$workspace/$tab` + `#sfc_id` hash) and Grid workspace bind picker on `PlanPage`/`IssueInspector`/`PlanClearQueueDrawer`/`PlanOperatorPane`.

### Edge Cases & Error Handling

- [x] A-016 R2: Offline `hexomuxd` during `CaptureTerminalTail` or `GET /api/plans/{id}` omits `pane_tail` and degrades gracefully without failing the HTTP request.
- [x] A-017 R5: Attempting to bind a plan to a protected workspace (e.g. `_operator`) or specifying an invalid `issueKey` fails cleanly with validation/403 error and leaves `state.db` unchanged.
- [x] A-018 R6: `plan_issue_links` rows cascade-delete when a workspace is deleted and are cleaned up atomically when a tab or surface is closed.

### Code Quality

- [x] A-019 Pattern consistency: New Go and TypeScript code follows surrounding conventions (named closed sets where applicable, parameterized SQL `?`, context-bounded `exec.CommandContext`, TypeScript type narrowing without unsafe `as` casts).
- [x] A-020 No unnecessary duplication: Reuses existing `tabaddr.FormatCanonicalGridURL`, `gridstore.Service`, `hexomux.Client`, `validate.ValidateIssueKey`, and a single shared frontend `resolvePlanTabNavigation` helper.
- [x] A-021 Disjoint file ownership: Diff touches zero files outside SHL-128's backend/Plan-UI scope (no logo/icon assets, no `router.tsx` route deletion, no `QuakeTerminal`, no `cmd/xk/serve.go`, no `internal/operatorloop/`, no `internal/autopilot/`).
- [x] A-022 Lint and test verification: Go `-race` tests (with pinned `hexomuxd`), frontend Vitest tests, TypeScript check, and `just lint` pass cleanly.

### Security

- [x] A-023 R1: All SQLite queries use parameterized `?` placeholders, all workspace/tab/surface/issue IDs are validated (`ValidateWorkspaceSlug`, `ValidateID`, `validate.ValidateIssueKey`) before DB/subprocess use, and all subprocess calls (`wt`, `git`, `hexomuxd`) use `exec.CommandContext` with explicit argument slices and timeouts (Constitution §I).

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/cmd/xk/plan_policy.go:125` (`writePlanPolicy`) — legacy thin wrapper retained only for a single test call in `plan_policy_test.go:115` after `writePlanPolicyWithWorkspace` was introduced.

## Deferred Findings

- should-fix — `app/backend/internal/tabaddr/ref.go` / `app/backend/api/plans_view.go:594`, `api/plans_chart.go:158`, `cmd/xk/plan_clear_daemon.go:226`, `cmd/xk/plan_tick.go:411`, `internal/riff/grid.go:359` — five call sites duplicate the relative `"/workspace/" + ws + "/" + tabID + "#" + sfcID` fallback around `tabaddr.FormatCanonicalGridURL`; a shared helper in `internal/tabaddr` would consolidate it.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use `PRAGMA table_info(workspaces)` + `ALTER TABLE workspaces ADD COLUMN plan_project_slug TEXT NOT NULL DEFAULT ''` inside `bootstrapSchema` with in-process backfill from `doc_json` | Constitution §II prohibits ORM/migration frameworks; idempotent plain-SQL DDL upgrade preserves existing `state.db` files seamlessly | S:95 R:90 A:95 D:95 |
| 2 | Certain | Store `surface_id = ''` for tab-level issue links and `surface_id = sfc_<ulid>` for surface-level issue links in `plan_issue_links` with composite primary key `(workspace_id, tab_id, surface_id)` | Cleanly represents both tab-level (`Tab.PlanIssue`) and surface-level (`Surface.PlanIssue`) links in one indexed table without nullable PK caveats in SQLite | S:90 R:85 A:95 D:90 |
| 3 | Confident | Map `gridstore.AgentStateSidecar.State` to `tmux.AgentState` (`active`/`waiting`/`idle`) and compute `IdleDuration` from `StateAt` in `api/plans_view.go` when building Grid `planTabView` | Matches existing `planTabView` JSON contract and `AgentStateSidecar` schema without changing frontend badge state vocabulary | S:80 R:85 A:85 D:85 |
| 4 | Confident | In `cmd/xk/plan_tick.go`, build Grid worker command argv using `riff.ResolveAgentWithApproval` + `Task` prompt (falling back to injectable test seam for offline/pinned-`hexomuxd` integration tests without `gig`) | Keeps `internal/autopilot/` untouched for parallel-build disjointness while supporting both real `gig`-launched workers and deterministic `-race` integration tests | S:85 R:85 A:85 D:80 |

4 assumptions (2 certain, 2 confident, 0 tentative).
