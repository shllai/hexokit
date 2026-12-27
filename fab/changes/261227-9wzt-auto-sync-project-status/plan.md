# Plan: Auto-sync Linear Project Status in planmachine.Tick

**Change**: 261227-9wzt-auto-sync-project-status
**Intake**: `intake.md`

## Requirements

### Linear Client: Project Status Types & Mutation

#### R1: Closed-set `ProjectStatusType` and `ParseProjectStatusType`
`internal/linear` SHALL define a closed-set named type `ProjectStatusType` (`backlog`, `planned`, `started`, `paused`, `completed`, `canceled`), a `ProjectStatus` struct (`ID`, `Name`, `Type`), and `ParseProjectStatusType(raw string) (ProjectStatusType, error)` that normalizes trimmed lowercase values and common aliases (`"in progress"` / `"in_progress"` -> `started`, `"cancelled"` -> `canceled`) while rejecting unknown or empty strings.

- **GIVEN** raw Linear project status strings including `"Backlog"`, `"In Progress"`, `"in_progress"`, `"started"`, `"completed"`, `"cancelled"`, and `"unknown"`
- **WHEN** `ParseProjectStatusType` is called
- **THEN** valid values return their canonical `ProjectStatusType` constant with `err == nil`
- **AND** empty or unknown strings return a non-nil error

#### R2: Workspace `projectStatuses` resolution, caching, and `UpdateProjectStatus`
`linear.Client` MUST provide `ListProjectStatuses(ctx)` and `UpdateProjectStatus(ctx, projectID, statusType)` resolving workspace `projectStatuses` by `ProjectStatusType` (preferring canonical status names such as `"In Progress"` for `started` and `"Completed"` for `completed` when multiple statuses share a type, otherwise selecting the first match) and calling Linear's `projectUpdate(id, input: { statusId })`. `Client` MUST cache `projectStatuses` in memory behind a mutex with a TTL (default 5 minutes) so repeated calls do not spam extra `projectStatuses` queries. `GetProject` and `ListProjects` SHOULD select optional `status { id name type }` and prefer `status.type` over legacy `state` when present.

- **GIVEN** a workspace with `projectStatuses` containing `backlog`, `planned`, `started` (`"In Progress"` and a custom `"Testing"` status), `completed` (`"Completed"`), and `canceled`
- **WHEN** `UpdateProjectStatus(ctx, "proj-1", ProjectStatusStarted)` and then `UpdateProjectStatus(ctx, "proj-1", ProjectStatusCompleted)` are called within the cache TTL
- **THEN** `projectStatuses` is queried only once
- **AND** `projectUpdate` receives the `statusId` of `"In Progress"` for `started` and `"Completed"` for `completed`
- **AND** once the clock advances past the cache TTL, the next call refreshes `projectStatuses`

- **GIVEN** a workspace missing a `completed` project status, or `projectUpdate` returning `success: false`
- **WHEN** `UpdateProjectStatus` is called
- **THEN** it returns a descriptive non-nil error

### Plan Machine: Automatic Project Status Sync & Cache Invalidation

#### R3: Deterministic project status transitions in `planmachine.Tick`
`planmachine` SHALL define `ActionProjectStatus ActionKind = "project_status"`, add `UpdateProjectStatus(ctx, projectID, statusType)` to `LinearClient`, and evaluate project status transitions deterministically in Stage 6 of `Tick` (after computing `finalFrontier`, skipped on `owner_host` fencing):
- `backlog` / `planned` -> `completed` if `finalFrontier.PlanComplete`, else `started` if any AI issue was dispatched (including planned `--dry-run` dispatches) or any issue is in `In Progress`, `In Review`, or `Done`.
- `started` -> `completed` when `finalFrontier.PlanComplete` (every non-container issue is terminal `Done`/`Canceled`/`Duplicate`, at least one `Done`, and zero open `Backlog`/`Ready`/`Needs Input`/`In Progress`/`In Review` issues remain).
- `completed` -> `started` when new active work is dispatched, `In Progress`, or `In Review` (never reopening merely due to historical `Done` or idle `Backlog` issues).
- `canceled`, `paused`, and empty/unknown project statuses MUST NOT be overwritten automatically.
- On `--dry-run`, `Tick` MUST skip calling `UpdateProjectStatus`, record `ActionProjectStatus` with `Applied: false`, and set `Changed: true`.
- On a transient `UpdateProjectStatus` error, `Tick` MUST record a warning in `res.Warnings` and MUST NOT fail the tick or mutate `Project.State`.
- On success, `Tick` MUST update `g.Project.State` and `res.Frontier.Project.State`, append `ActionProjectStatus` (`Applied: true`), and set `Changed: true`.

- **GIVEN** a `backlog` project with a `Ready` AI issue
- **WHEN** `Tick` runs and dispatches the issue
- **THEN** `UpdateProjectStatus` is called with `ProjectStatusStarted`, `ActionProjectStatus` (`Applied: true`) is recorded, `res.Changed` is `true`, and `res.Frontier.Project.State` is `"started"`

- **GIVEN** a `started` project where every leaf issue is terminal (`Done`/`Canceled`/`Duplicate`, >= 1 `Done`, zero open `Backlog`/`Ready`/`Needs Input`/`In Progress`/`In Review`)
- **WHEN** `Tick` runs
- **THEN** `UpdateProjectStatus` is called with `ProjectStatusCompleted` and `ActionProjectStatus` (`Applied: true`) is recorded

- **GIVEN** a `started` project with 1 `Done` issue and 1 `Backlog` issue
- **WHEN** `Tick` runs
- **THEN** `UpdateProjectStatus` is not called and the project remains `started`

- **GIVEN** a `completed` project where a new `Ready` AI issue is dispatched (or an issue is `In Progress` / `In Review`)
- **WHEN** `Tick` runs
- **THEN** `UpdateProjectStatus` is called with `ProjectStatusStarted`

- **GIVEN** a `canceled` project with active or completed issues
- **WHEN** `Tick` runs
- **THEN** `UpdateProjectStatus` is never called

- **GIVEN** a `backlog` project with a `Ready` AI issue and `TickOptions{DryRun: true}`
- **WHEN** `Tick` runs
- **THEN** `UpdateProjectStatus` is not called, `ActionProjectStatus` with `Applied: false` is recorded, and `res.Changed` is `true`

- **GIVEN** `UpdateProjectStatus` returns a transient error
- **WHEN** `Tick` runs
- **THEN** `Tick` returns `err == nil`, appends a warning to `res.Warnings`, and leaves `g.Project.State` unchanged

#### R4: Host cache invalidation on project status change
`api.Server.PlanChanged(slug)` (called by `runBoundWorkspacePlanTick` via `planTickChangedFn` whenever `res.Changed` is true) MUST invalidate both the cached project graph (`InvalidateGraph(slug)`) and the cached project list (`InvalidateProjects()`) in `linear.HostCache` before broadcasting `event: plans`.

- **GIVEN** `HostCache` holds both a cached `PlanGraph` for `slug` and a cached `ListProjects` list
- **WHEN** `Server.PlanChanged(slug)` is called after a tick updates Linear
- **THEN** subsequent `GetGraph(slug)` and `ListProjects` calls both refetch from Linear

### Design Decisions

#### Instance-scoped TTL cache for `projectStatuses` with zero steady-state queries
**Decision**: Cache `projectStatuses` on `*linear.Client` behind a `sync.Mutex` (5m TTL) and guard `UpdateProjectStatus` behind `desiredProjectStatus` so steady-state ticks never invoke it.
**Why**: Keeps `*linear.Client` self-contained and safe across tests and API-key rotations with zero global mutable state, while ensuring steady-state ticks incur zero extra Linear queries and repeated transitions on a client reuse the cached status IDs.
**Rejected**: Package-level global map keyed by API key (risks cross-test leakage and stale entries across endpoint/key changes) or querying `projectStatuses` unconditionally on every tick.
*Introduced by*: 261227-9wzt-auto-sync-project-status

#### Reuse `FrontierSummary.PlanComplete` for project completion
**Decision**: Gate `-> completed` transitions on `finalFrontier.PlanComplete` (`openLeaves == 0 && len(Backlog) == 0 && len(Done) > 0`).
**Why**: Aligns project status completion with `ActionPlanComplete` and excludes structural `CONTAINER` parents (which Plan Machine never transitions) while still catching every open leaf in `Backlog`, `Ready`, `Needs Input`, `In Progress`, or `In Review` and requiring at least one `Done` issue.
**Rejected**: Scanning raw `g.Issues` directly (would block completion whenever a plan contains a parent container issue whose Linear state stays `Backlog` or `In Progress`).
*Introduced by*: 261227-9wzt-auto-sync-project-status

## Tasks

### Phase 1: Setup

- [x] T001 Add `ProjectStatusType` closed-set constants and `ProjectStatus` struct in `app/backend/internal/linear/types.go`, `ParseProjectStatusType` in `app/backend/internal/linear/parse.go`, and unit tests in `app/backend/internal/linear/parse_test.go` <!-- R1 -->

### Phase 2: Core Implementation

- [x] T002 Add optional `status { id name type }` selection in `GetProject`/`ListProjects`, cached `ListProjectStatuses`, and `UpdateProjectStatus` in `app/backend/internal/linear/client.go`, plus unit tests in `app/backend/internal/linear/client_test.go` <!-- R2 -->
- [x] T003 Add `ActionProjectStatus` in `app/backend/internal/planmachine/types.go`, extend `LinearClient` with `UpdateProjectStatus`, and implement `desiredProjectStatus` and `syncProjectStatus` (with `dispatchedAny` tracking and `//exhaustive:enforce` switch) in `app/backend/internal/planmachine/tick.go` <!-- R3 -->

### Phase 3: Integration & Edge Cases

- [x] T004 Update `fakeLinear` and add unit tests in `app/backend/internal/planmachine/tick_test.go` covering Backlog->In Progress on dispatch, Planned->In Progress on observed active/done issue, In Progress->Completed on terminal completion, Backlog/open/zero-Done preventing premature Completed, Completed->In Progress reopen, Canceled/Paused never overwritten, `--dry-run`, and transient error warning <!-- R3 -->
- [x] T005 [P] Call `s.planCache().InvalidateProjects()` in `api.Server.PlanChanged` (`app/backend/api/plans.go`) and add cache invalidation test in `app/backend/api/plans_events_test.go` <!-- R4 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `linear.ProjectStatusType` defines all 6 status types (`backlog`, `planned`, `started`, `paused`, `completed`, `canceled`), `linear.ProjectStatus` carries `ID`/`Name`/`Type`, and `ParseProjectStatusType` parses canonical names and aliases while rejecting invalid/empty input
- [x] A-002 R2: `linear.Client.UpdateProjectStatus` resolves workspace `projectStatuses` by `ProjectStatusType` (preferring canonical names), passes `statusId` to `projectUpdate`, caches `projectStatuses` with a TTL, and `GetProject`/`ListProjects` prefer `status.type` over legacy `state` when present
- [x] A-003 R3: `planmachine.ActionProjectStatus` (`"project_status"`) is recorded in `TickResult.Actions` when `Tick` transitions `Backlog`/`Planned` -> `started`, `started` -> `completed`, or `completed` -> `started`
- [x] A-004 R4: `api.Server.PlanChanged` invalidates both `HostCache` graph and `ListProjects` caches before broadcasting `event: plans`

### Behavioral Correctness

- [x] A-005 R3: `Backlog` / `Planned` transitions to `started` on first AI dispatch or when any issue is observed in `In Progress`, `In Review`, or `Done` (and directly to `completed` if `PlanComplete` is already true)
- [x] A-006 R3: `started` transitions to `completed` only when every non-container issue is terminal (`Done`/`Canceled`/`Duplicate`), at least one issue is `Done`, and zero open `Backlog`/`Ready`/`Needs Input`/`In Progress`/`In Review` issues remain
- [x] A-007 R3: `completed` reopens to `started` only when new active work is dispatched, `In Progress`, or `In Review` (not on historical `Done` or idle `Backlog` issues)

### Scenario Coverage

- [x] A-008 R2: `internal/linear` unit tests verify `projectStatuses` resolution, canonical-name tiebreaking, `projectUpdate` `statusId` payload, cache reuse within TTL, cache refresh after TTL, and error paths
- [x] A-009 R3: `internal/planmachine/tick_test.go` exercises Backlog->In Progress on first dispatch, In Progress->Completed when all issues finish, Backlog issue preventing premature Completed, Completed->In Progress reopen, Canceled never overwritten, `--dry-run`, and transient error warning
- [x] A-010 R4: `api/plans_events_test.go` verifies `PlanChanged` invalidates both graph and `ListProjects` entries in `HostCache`

### Edge Cases & Error Handling

- [x] A-011 R3: `canceled`, `paused`, and empty/unknown `Project.State` values are never overwritten by `Tick`
- [x] A-012 R3: `--dry-run` skips calling `UpdateProjectStatus`, records `ActionProjectStatus` with `Applied: false`, and sets `Changed: true`
- [x] A-013 R3: Transient `UpdateProjectStatus` errors append a warning to `res.Warnings` without failing `Tick` or mutating `Project.State`

### Code Quality

- [x] A-014 Pattern consistency: New code follows existing `internal/linear`, `internal/planmachine`, and `api` naming, error-wrapping, and test conventions, and passes `just lint` (including `exhaustive` / `exhaustiveguard` on the `ProjectStatusType` switch)
- [x] A-015 No unnecessary duplication: Reuses `linear.ComputeFrontier` (`PlanComplete`), `Client.do`, and `api.Server.PlanChanged` without introducing parallel state or helpers
- [x] A-016 Closed-set discipline: `ProjectStatusType` is a named type with constants and `ParseProjectStatusType`; `UpdateProjectStatus` accepts `ProjectStatusType` (no raw string conversions outside `internal/linear`)
- [x] A-017 Backend tests green: `just test-backend` passes cleanly with zero regressions <!-- verified: -count=1 -race ./internal/linear/... ./internal/planmachine/..., ./api/... -run TestPlan, ./cmd/xk/... -run TestPlan, ./internal/operatorloop/... all pass; just lint 0 issues -->

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/api/plans_view.go:216` (`isTerminalProjectState`) — hand-rolled `"completed"/"canceled"/"cancelled"` string switch can now optionally delegate to `linear.ParseProjectStatusType` instead of duplicating terminal status string normalization.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use `//exhaustive:enforce` on the `ProjectStatusType` switch in `desiredProjectStatus` (no `default`) | Matches `fab/project/code-review.md` rule for closed sets whose new values must force an explicit decision at the transition table | S:85 R:95 A:95 D:95 |
| 2 | Certain | Provide `WithProjectStatusesTTL` and `WithClientClock` options on `linear.Client` for deterministic cache TTL tests | Mirrors `HostCache`'s `WithSchemaTTL` and `WithClock` option style in `internal/linear/cache.go` | S:85 R:95 A:90 D:90 |

2 assumptions (2 certain, 0 confident, 0 tentative).
