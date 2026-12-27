# Intake: Auto-sync Linear Project Status in planmachine.Tick

**Change**: 261227-9wzt-auto-sync-project-status
**Created**: 2026-12-27

## Origin

> Issue Brief: SHL-88 — Build: Auto-sync Linear Project status (Backlog -> In Progress -> Completed) in planmachine.Tick
> (Plan: Host-Level Unified Operator `7ecdbd410aff`, https://linear.app/shllai/issue/SHL-88/build-auto-sync-linear-project-status-backlog-in-progress-completed-in)
>
> Automatically transition the Linear Project's own status during `planmachine.Tick` so executing and finished plans do not stay stuck in `Backlog` forever:
> - `internal/linear`: Add `UpdateProjectStatus` (resolving workspace `projectStatuses` by type `started` / `completed` and passing `statusId` to `projectUpdate`, caching project statuses so ticks do not spam extra queries).
> - `internal/planmachine/tick.go`:
>   - `Backlog` / `Planned` -> `In Progress` (`started`): when `Tick` dispatches an AI issue or observes any issue in `In Progress`, `In Review`, or `Done` while the project is still `backlog` / `planned` (and reopen `completed` -> `started` if new active work is dispatched / in progress / in review).
>   - `In Progress` -> `Completed` (`completed`): when every issue in the project is terminal (`Done` / `Canceled` / `Duplicate`, at least one `Done`, and zero open `Backlog` / `Ready` / `Needs Input` / `In Progress` / `In Review` issues remain).
>   - Respect human overrides & dry-run: never automatically overwrite a `canceled` project; skip mutation and report the planned action on `--dry-run`; log a warning (never fail the tick) if the status update fails transiently.
>   - Record a typed `ActionKind` (e.g. `ActionProjectStatus`) in `TickResult.Actions` and invalidate the host cache when changed.
> - Tests: Unit tests in `internal/linear` and `internal/planmachine/tick_test.go` covering Backlog->In Progress on first dispatch, In Progress->Completed when all issues finish, Backlog issue preventing premature Completed, Completed->In Progress reopen, Canceled never overwritten, and `--dry-run`.

One-shot intake from Linear issue brief `SHL-88`.

## Why

Plan Machine's deterministic `planmachine.Tick` reconciles and transitions individual Linear issues (`Ready` -> `In Progress` -> `In Review` -> `Done` / `Needs Input`), but it never transitions the parent Linear Project's own status. As a result, plans created in `Backlog` or `Planned` stay visibly stuck in `Backlog` while agents actively execute them and even after every issue finishes.

Without automatic project status sync:
- Linear workspace views and HexoKit's `GET /api/plans?include_unbound=1` (which filters out terminal `completed`/`canceled` projects via `isTerminalProjectState`) keep showing finished plans as active backlog projects until a human updates them manually.
- Reopened plans that gain new active issues after completion remain mislabeled as `Completed`.

Driving the transition deterministically inside `planmachine.Tick` (zero LLM calls, gated on observed issue/dispatch evidence, respecting human overrides like `canceled`/`paused` and `--dry-run`) keeps Linear Project status accurate as a natural consequence of plan execution.

## What Changes

### 1. Linear Client: `ProjectStatusType`, `ListProjectStatuses`, and `UpdateProjectStatus` (`app/backend/internal/linear/`)

- **`types.go`**:
  - Define closed-set named type `ProjectStatusType` (`string`) with constants:
    - `ProjectStatusBacklog ProjectStatusType = "backlog"`
    - `ProjectStatusPlanned ProjectStatusType = "planned"`
    - `ProjectStatusStarted ProjectStatusType = "started"`
    - `ProjectStatusPaused ProjectStatusType = "paused"`
    - `ProjectStatusCompleted ProjectStatusType = "completed"`
    - `ProjectStatusCanceled ProjectStatusType = "canceled"`
  - Define `ProjectStatus` struct:
    ```go
    type ProjectStatus struct {
        ID   string            `json:"id"`
        Name string            `json:"name"`
        Type ProjectStatusType `json:"type"`
    }
    ```
- **`parse.go`**:
  - Add `ParseProjectStatusType(raw string) (ProjectStatusType, error)` normalizing trimmed lowercase values:
    - `"backlog"` -> `ProjectStatusBacklog`
    - `"planned"` -> `ProjectStatusPlanned`
    - `"started"`, `"in progress"`, `"in_progress"` -> `ProjectStatusStarted`
    - `"paused"` -> `ProjectStatusPaused`
    - `"completed"` -> `ProjectStatusCompleted`
    - `"canceled"`, `"cancelled"` -> `ProjectStatusCanceled`
    - anything else -> descriptive error.
- **`client.go`**:
  - Add optional `status { id name type }` selection to `ListProjects` and `GetProject` (`bySlug:` and `project(id:)`) GraphQL queries, decoded via an optional `*struct{ ID, Name, Type string }` field. When `status != nil && status.Type != ""`, populate `Project.State` / `ProjectSummary.State` with `status.Type`, falling back to legacy `state` so custom workspace status names resolve to canonical types while existing JSON test fixtures omitting `status` remain compatible.
  - Add `sync.Mutex`-guarded project-status cache fields on `Client` (`projectStatuses []ProjectStatus`, `projectStatusesFetchedAt time.Time`, `projectStatusesTTL time.Duration` defaulting to `5 * time.Minute`, `nowFn func() time.Time` defaulting to `time.Now`), plus optional `ClientOption` helpers (`WithProjectStatusesTTL`, `WithClock` / `WithClientClock`) for deterministic cache-expiry tests.
  - Add `ListProjectStatuses(ctx context.Context) ([]ProjectStatus, error)`:
    - Returns a cloned slice from the in-memory cache when `now.Sub(fetchedAt) < ttl`.
    - Otherwise queries:
      ```graphql
      query {
        projectStatuses(first: 50) {
          nodes { id name type }
        }
      }
      ```
    - Parses each node's `type` via `ParseProjectStatusType` (skipping unrecognized future types safely) and caches the result.
  - Add `UpdateProjectStatus(ctx context.Context, projectID string, statusType ProjectStatusType) error`:
    - Validates `strings.TrimSpace(projectID) != ""` and validates `statusType` via `ParseProjectStatusType(string(statusType))`.
    - Calls `c.ListProjectStatuses(ctx)` (using the cache so ticks do not spam extra queries).
    - Resolves the workspace `ProjectStatus` matching `statusType`, preferring the canonical default name (`"In Progress"` for `started`, `"Completed"` for `completed`, `"Backlog"` for `backlog`, `"Planned"` for `planned`, `"Paused"` for `paused`, `"Canceled"` for `canceled`) if multiple statuses share the same `type`, otherwise choosing the first status matching `statusType`.
    - Returns an error if no status with `Type == statusType` exists in the workspace.
    - Executes:
      ```graphql
      mutation($id: String!, $input: ProjectUpdateInput!) {
        projectUpdate(id: $id, input: $input) { success }
      }
      ```
      with `variables: {"id": projectID, "input": {"statusId": statusID}}`.
    - Returns an error on HTTP/GraphQL error or `success == false`.

### 2. Plan Machine Tick: Automatic Project Status Sync (`app/backend/internal/planmachine/`)

- **`types.go`**:
  - Add `ActionProjectStatus ActionKind = "project_status"` to the `ActionKind` constants.
- **`tick.go`**:
  - Extend `LinearClient` interface with:
    ```go
    UpdateProjectStatus(ctx context.Context, projectID string, statusType linear.ProjectStatusType) error
    ```
  - Track `dispatchedAny bool` alongside `newlyDispatched bool` in Stage 5 (`DISPATCH`) so both applied dispatches and `--dry-run` planned dispatches set `dispatchedAny = true` (keeping `newlyDispatched` strictly for non-dry-run wake checks).
  - In Stage 6 (`QUIESCE & NOTIFICATIONS`), immediately after computing `finalFrontier := linear.ComputeFrontier(g)`, run `syncProjectStatus(ctx, env, g, finalFrontier, dispatchedAny, &res, opts.DryRun)`:
    - Compute target via pure helper `desiredProjectStatus(g.Project.State, finalFrontier, dispatchedAny) (cur, target linear.ProjectStatusType, ok bool)`:
      - Parse `cur, err := linear.ParseProjectStatusType(g.Project.State)`. If `err != nil` (empty or unknown), return `ok = false` (no-op).
      - Exhaustive `switch cur` (`//exhaustive:enforce`, no `default`):
        - `linear.ProjectStatusCanceled`: no-op (never overwrite human `canceled` override).
        - `linear.ProjectStatusPaused`: no-op (respect human `paused` override).
        - `linear.ProjectStatusBacklog`, `linear.ProjectStatusPlanned`:
          - If `finalFrontier.PlanComplete` -> target `linear.ProjectStatusCompleted` (every non-container issue is terminal `Done`/`Canceled`/`Duplicate`, at least one `Done`, zero open `Backlog`/`Ready`/`Needs Input`/`In Progress`/`In Review` issues).
          - Else if `dispatchedAny || len(finalFrontier.Running) > 0 || len(finalFrontier.InReview) > 0 || len(finalFrontier.Done) > 0` -> target `linear.ProjectStatusStarted`.
          - Else -> no-op.
        - `linear.ProjectStatusStarted`:
          - If `finalFrontier.PlanComplete` -> target `linear.ProjectStatusCompleted`.
          - Else -> no-op.
        - `linear.ProjectStatusCompleted`:
          - If `dispatchedAny || len(finalFrontier.Running) > 0 || len(finalFrontier.InReview) > 0` -> target `linear.ProjectStatusStarted` (reopen on new active work; does not reopen on historical `Done` or idle `Backlog` issues).
          - Else -> no-op.
    - When `ok` is `false`, return immediately without calling `UpdateProjectStatus` (zero extra queries on steady-state ticks).
    - When `opts.DryRun` is `true`:
      - Do NOT call `env.Linear.UpdateProjectStatus`.
      - Append `Action{Kind: ActionProjectStatus, Detail: fmt.Sprintf("would update project status: %s -> %s", cur, target), Applied: false}`.
      - Set `res.Changed = true`.
    - When `opts.DryRun` is `false`:
      - Call `env.Linear.UpdateProjectStatus(ctx, g.Project.ID, target)`.
      - On error: append `fmt.Sprintf("project status %s -> %s: %v", cur, target, err)` to `res.Warnings` and return without failing `Tick`, without emitting an applied action, and without mutating `g.Project.State`.
      - On success: update `g.Project.State = string(target)` and `res.Frontier.Project.State = string(target)`, append `Action{Kind: ActionProjectStatus, Detail: fmt.Sprintf("updated project status: %s -> %s", cur, target), Applied: true}`, and set `res.Changed = true`.
  - Note: Single-owner fencing (`owner_host` mismatch) returns early in Stage 1 before Stage 6, so non-owner hosts still perform zero project-status mutations.

### 3. Host Cache Invalidation (`app/backend/api/plans.go`)

- Update `api.Server.PlanChanged(slug string)` (wired to `planTickChangedFn` in `cmd/xk/serve.go` and called whenever `runBoundWorkspacePlanTick` sees `res.Changed == true`) to call `s.planCache().InvalidateProjects()` in addition to `s.planCache().InvalidateGraph(slug)` and `s.NotifyPlansChanged(slug)`.
- This ensures both cached `PlanGraph` (`Project.State`) and cached `ListProjects` (`ProjectSummary.State`, consumed by `GET /api/plans?include_unbound=1`) reflect the new project status immediately.

### 4. Unit Tests

- `app/backend/internal/linear/parse_test.go`: `ParseProjectStatusType` cases (all canonical values, aliases `"In Progress"`/`"in_progress"`/`"cancelled"`, invalid/empty).
- `app/backend/internal/linear/client_test.go`:
  - `UpdateProjectStatus` resolves `started` / `completed` by `type` (preferring canonical name when multiple statuses share a type) and sends `projectUpdate` with `statusId`.
  - `projectStatuses` caching: two `UpdateProjectStatus` calls within TTL hit `projectStatuses` once; advancing clock past TTL triggers a fresh query.
  - Error paths: missing status type in workspace, invalid `statusType`, `projectUpdate` `success=false`.
  - `GetProject` / `ListProjects` reading `status.type` when present and falling back to `state` when omitted.
- `app/backend/internal/planmachine/tick_test.go`:
  - Update `fakeLinear` to implement `UpdateProjectStatus` (recording status transitions and supporting injectable error).
  - `Backlog` -> `In Progress` (`started`) on first AI issue dispatch.
  - `Planned` -> `In Progress` (`started`) when existing issue is observed in `In Progress`, `In Review`, or `Done` (even with no dispatch).
  - `In Progress` (`started`) -> `Completed` (`completed`) when all non-container issues are terminal (`Done` / `Canceled` / `Duplicate`, at least one `Done`, including with a parent container issue).
  - `Backlog` issue (and `Ready` / `Needs Input` / `In Progress` / `In Review` issue, or all-`Canceled` with zero `Done`) preventing premature `Completed`.
  - `Completed` -> `In Progress` (`started`) reopen when new active work is dispatched, `In Progress`, or `In Review` (and staying `Completed` when only `Done` or a new `Backlog` issue exists).
  - `Canceled` (and `Paused`) never overwritten on dispatch or completion.
  - `--dry-run`: no `UpdateProjectStatus` call, records `ActionProjectStatus` with `Applied: false`, sets `Changed: true`.
  - Transient `UpdateProjectStatus` error: adds warning to `res.Warnings`, tick succeeds (`err == nil`), `Project.State` unchanged.
- `app/backend/api/plans_events_test.go`: verify `Server.PlanChanged` invalidates both the cached graph and cached `ListProjects` in `HostCache`.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document `linear.UpdateProjectStatus` (workspace `projectStatuses` lookup + caching), automatic Linear Project status sync in `planmachine.Tick` (`ActionProjectStatus`, `Backlog`/`Planned` -> `started`, `started` -> `completed`, `completed` -> `started` reopen, `canceled`/`paused` override preservation, `--dry-run` and warning-only error handling), and `PlanChanged` invalidating both graph and project-list entries in `HostCache`.

## Impact

- `app/backend/internal/linear/types.go`, `parse.go`, `client.go`, `parse_test.go`, `client_test.go`
- `app/backend/internal/planmachine/types.go`, `tick.go`, `tick_test.go`
- `app/backend/api/plans.go`, `plans_events_test.go`
- No CLI flag changes, no HTTP route changes, no frontend changes, no new dependencies, no on-disk state changes (Constitution II preserved).
- `renderPlanTick` in `app/backend/cmd/xk/plan_tick.go` already formats `Action` rows with `%-14s` (`len("project_status") == 14`) and `-` for empty `IssueKey`, so CLI output renders `ActionProjectStatus` cleanly with zero format changes.

## Open Questions

None.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Represent Linear project status types with closed-set `linear.ProjectStatusType` constants and `ParseProjectStatusType` | Project `code-quality.md` mandates closed sets use a named type with constants and a `Parse` function, and setters take the typed value | S:90 R:95 A:95 D:95 |
| 2 | Certain | When multiple workspace `projectStatuses` share a `type`, prefer the canonical default name (`In Progress` for `started`, `Completed` for `completed`, etc.) before falling back to the first matching `type` | Linear workspaces can define multiple custom statuses per `type`; preferring canonical names avoids accidentally selecting a custom sub-status while still supporting renamed defaults | S:80 R:95 A:85 D:85 |
| 3 | Certain | Cache `projectStatuses` on `*linear.Client` behind `sync.Mutex` with a 5-minute TTL, and skip calling `UpdateProjectStatus` completely when no transition is needed | Matches `HostCache` `defaultSchemaTTL`, avoids global mutable state across tests and key rotations, and incurs zero `projectStatuses` queries on steady-state ticks | S:80 R:90 A:85 D:75 |
| 4 | Certain | Use `finalFrontier.PlanComplete` (`openLeaves == 0 && len(Backlog) == 0 && len(Done) > 0`, excluding structural `CONTAINER` parents) for completion, allowing `backlog`/`planned` to transition directly to `completed` when already complete | Matches Plan Machine's canonical completion definition (`frontier.go` / `notify.go`) so parent containers never block project completion, and avoids an unnecessary intermediate `started` tick when all leaves are already terminal | S:85 R:90 A:85 D:80 |
| 5 | Certain | Treat `paused` and unknown/empty `Project.State` as no-ops alongside `canceled` | Respects human `paused` overrides and preserves backwards compatibility with existing `tick_test.go` / `tick_retry_test.go` fixtures that omit `Project.State` | S:80 R:95 A:90 D:85 |
| 6 | Certain | Call `s.planCache().InvalidateProjects()` inside `api.Server.PlanChanged(slug)` alongside `InvalidateGraph(slug)` | `PlanChanged` is the daemon's single post-tick cache invalidation hook (`planTickChangedFn`); invalidating `ListProjects` keeps `GET /api/plans?include_unbound=1` immediately consistent after a project status change | S:85 R:95 A:90 D:90 |
| 7 | Certain | Select optional `status { id name type }` in `GetProject` and `ListProjects` and prefer `status.type` over legacy `state` when present | Handles workspaces with custom project status names reliably while staying 100% compatible with existing GraphQL test mocks that only return `state` | S:75 R:95 A:85 D:85 |

7 assumptions (7 certain, 0 confident, 0 tentative, 0 unresolved).
