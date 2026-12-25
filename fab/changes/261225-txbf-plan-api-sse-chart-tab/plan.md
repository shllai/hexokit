# Plan: Plan API, `plans` invalidations and Chart-in-Tab endpoint

**Change**: 261225-txbf-plan-api-sse-chart-tab
**Intake**: `intake.md`

> The intake holds the full request/response shapes and rationale. Where this plan names an intake section, that section's exact JSON fields, status codes and ordering are binding.

## Requirements

### Linear: change probe and shared cache

#### R1: Revision probe sees issue and comment edits
`HostCache.FetchIfChanged` MUST detect a change to any issue or comment in the project, not only to the project entity. One GraphQL query SHALL return the project's `updatedAt` plus the newest issue and newest comment `updatedAt` in that project, and the revision is the latest of them. The cached side MUST be computed as the same maximum over the cached graph. Issues MUST still be queried top-level, never nested under the project.

- **GIVEN** a cached graph and an issue edited later while `project.updatedAt` is unchanged
- **WHEN** `FetchIfChanged` runs
- **THEN** it refetches the graph and reports `changed = true`
- **AND** with nothing edited it issues only the probe and reports `changed = false`

### Plan rules: `internal/planmachine`

#### R2: One capacity rule
The worker-cap and `review_cap` decision MUST live in one pure helper used by both `Tick` and the HTTP join, which reports held issues as `WAITING_CAPACITY`. `Tick`'s observable behavior MUST NOT change.

- **GIVEN** a plan at its `review_cap` with one more unblocked `build` issue
- **WHEN** `Tick` runs and `GET /api/plans/{id}` is served for the same graph
- **THEN** both report that issue as waiting on capacity

#### R3: Chart packet
`planmachine.BuildChartPacket(g, iss)` SHALL return, in order: the Project Map (full `Project.content`), the issue brief, direct upstream `## Result`s, and the human-confirmation rule of intake § 8. It MUST share section builders with `BuildContextPacket`, whose output MUST stay byte-identical. The packet MUST stay under a named size cap set below the measured tmux command limit; shortened sections MUST say where to read the rest (`xk plan show`, `xk plan issue show <KEY>`), and the confirmation rule MUST never be cut. Cuts MUST NOT split a UTF-8 rune.

- **GIVEN** a `decision` issue with two upstream results
- **WHEN** the chart packet is built
- **THEN** it contains the map, brief and both results, and tells the agent to record nothing until the human confirms
- **AND** with an oversized map it stays under the cap and still ends with the complete rule

#### R4: One repo-resolution rule
The `resolvePlanRepoRoot` logic (hop, then `@rk_srv_operator_root`) MUST move to a shared internal package, used by both `cmd/xk` and the API.

- **GIVEN** a `repo:` label known to hop
- **WHEN** the CLI tick or the chart endpoint resolves it
- **THEN** both get the same path from the same function

### tmux and PR overlays

#### R5: Plan tab listing
`tmux.ListPlanIssueWindows(ctx, server)` SHALL return the windows carrying `@rk_win_plan_issue` from one `list-windows -a` call, deduplicated by window id, excluding hidden link sessions, the control anchor and operator infrastructure sessions, and returning an empty list for a gone server. It MUST NOT change the positional `ListWindows` format.

- **GIVEN** an isolated tmux server with one stamped window also linked into a hidden session
- **WHEN** the function runs
- **THEN** it returns that window once, under its user session

#### R6: PR lookup without `gh`
`prstatus.Collector` SHALL gain a read-only lookup that matches an issue key as a whole token, case-insensitively, in cached PR titles and head branches, preferring merged > open > closed, then most recently updated. It MUST spawn no subprocess and be safe on a nil collector.

- **GIVEN** cached PRs titled `feat: x (SHL-1)` and `feat: y (SHL-10)`
- **WHEN** `SHL-1` is looked up
- **THEN** only the first matches
- **AND** a head branch `plan-shl-1` matches `SHL-1`

### HTTP: reads

#### R7: Validation, dependencies and errors
All routes MUST validate plan id, issue key, server and session before any subprocess or Linear call, following intake § 1. Errors MUST use `writeError` with the intake's status mapping (400, 404, 409, 502, 503). The Linear key MUST NOT appear in responses or logs. The Linear dependency MUST be injectable on `Server` and resolve the key lazily, so a key set or changed after startup takes effect without a restart. Request bodies MUST be size-bounded.

- **GIVEN** no Linear key
- **WHEN** `GET /api/plans/{id}` is called
- **THEN** it returns `503` without contacting Linear
- **AND** after a key is stored, the next call succeeds without a daemon restart

#### R8: `GET /api/plans`
SHALL return the projects bound to at least one live workspace, with the fields in intake § 2. A missing key yields `200` with `configured: false`; one project's failure sets `error` on its row only.

- **GIVEN** two bound projects, one of which Linear fails to return
- **WHEN** the list is requested
- **THEN** the response is `200` with one full row and one row carrying `error`

#### R9: `GET /api/plans/{id}`
SHALL return the joined detail in intake § 3: project and policy, bound workspaces, issues with bucket, `unlock_count`, blockers, description and result, live tabs, and PR overlay, plus `human_queue` in `ComputeFrontier` rank order. Raw comments MUST be omitted. The request path MUST spawn no `gh`. A tmux failure on one workspace MUST degrade that workspace's tabs, not fail the request.

- **GIVEN** a bound plan with a decision ready, a running build with a live tab and an open PR
- **WHEN** the detail is requested
- **THEN** the decision leads `human_queue` and the build carries its bucket, tab and PR status

### HTTP: mutations

#### R10: Bind and refresh
`POST .../bind` SHALL verify the project in Linear, store the canonical `slugId`, report the previous binding, refuse the daemon workspace with `403`, wake the loop and broadcast. It MUST reject a server that is not live rather than create one. `POST .../refresh` SHALL bypass the cache, start the existing throttled PR refresh, broadcast, and return the detail body.

- **GIVEN** a workspace bound to plan A
- **WHEN** it is bound to plan B
- **THEN** the option holds B's `slugId`, the response reports A, and a `plans` event is sent

#### R11: Answer
`POST .../answer` SHALL follow intake § 6: only `decision` and `gate`; comment, then map (decisions only, from freshly read project content), then `Done`, then invalidate, wake and broadcast. The issue state MUST be read fresh from Linear, not from the cache. A failed step MUST stop the sequence, and a retry MUST complete it without a duplicate comment or bullet. The cache MUST be invalidated after a partial failure too.

- **GIVEN** a decision whose map update fails after the comment was posted
- **WHEN** the same answer is sent again
- **THEN** exactly one `## Result` comment and one map bullet exist and the issue is `Done`
- **AND** a `build` issue returns `409` with nothing written

#### R12: State
`POST .../state` SHALL accept only `Backlog`, `Ready` (alias `Todo`), `Needs Input` and `Canceled`, parsed into a named closed type through a `Parse` function, and reject other states with `400`, pointing `Done` at `/answer`.

- **GIVEN** an issue in `Needs Input`
- **WHEN** `{"state":"Done"}` is posted
- **THEN** the response is `400` naming `/answer` and Linear is not written

#### R13: Chart
`POST .../chart` SHALL focus an existing live tab for the issue, or spawn one through the riff engine in the repo checkout with the chart packet, stamp it, and return `{server, session, window_id, created}`, following intake § 8. Focus and spawn MUST be serialized per issue. A failed stamp MUST kill the new window and return `500`. A disconnecting client MUST NOT leave an unstamped tab.

- **GIVEN** no tab for the issue
- **WHEN** two chart requests arrive together
- **THEN** one window is spawned, and the responses are `created: true` and `created: false` for the same window
- **AND** a project bound to several workspaces with no `server` named returns `400`

### Events

#### R14: `plans` invalidation event
The hub SHALL broadcast `{"gen": N, "projects": [slug]}` as a host-global `plans` event on `/ws/state`, with `gen` increasing, no plan data and no replay slot. `Server.NotifyPlansChanged` MUST be safe before the hub exists.

- **GIVEN** a connected state-socket client
- **WHEN** an answer succeeds
- **THEN** the client receives one `plans` event naming the project

#### R15: Producers and watcher
Events SHALL come from every successful mutation, from the daemon's own `Tick` when `Changed` (cache invalidated first), from PR changes, and from a watcher. The watcher MUST make no tmux or Linear calls while no state socket is connected, MUST compare a deterministic fingerprint of bindings, tabs and PR overlays every 10 s, MUST probe Linear at most every 30 s per project, MUST broadcast only on a difference, and MUST stop with the daemon context. Its first pass MUST set the baseline without broadcasting. A failed read MUST NOT count as a change.

- **GIVEN** a connected client and a bound plan
- **WHEN** a plan tab opens, or a PR's checks flip
- **THEN** one `plans` event follows
- **AND** repeated passes with no change send nothing

### Documentation

#### R16: Specs
`docs/specs/api.md` SHALL document the seven routes and the event. `spec-plan-machine.md` MUST NOT be edited; the `project.updatedAt` correction is proposed in the PR body.

- **GIVEN** a reader building the drawer
- **WHEN** they open `docs/specs/api.md`
- **THEN** every route's body, response, statuses and the event payload are described

### Non-Goals

- Frontend, `xk plan inbox|clear|answer|chart` CLI verbs, `/plan/$id`, unbind endpoint, drift detection, PR approve or merge.
- Creating an operator-loop cron entry on bind; only reported as `loop: false`.

### Design Decisions

#### Invalidate over the state socket, refetch over HTTP
**Decision**: A payload-free `plans` event on `/ws/state`; clients refetch.
**Why**: Same shape as `event: hosts`; the old SSE endpoint is retired.
**Rejected**: Pushing whole graphs, which sends kilobytes to every viewer on each change.
*Introduced by*: 261225-txbf-plan-api-sse-chart-tab

#### Human answers cannot complete AI-owned work
**Decision**: `/answer` accepts only `decision` and `gate`.
**Why**: Completion evidence is specific to each kind; a `build` needs a merged PR.
**Rejected**: Accepting any kind, which lets a click release downstream work with no evidence.
*Introduced by*: 261225-txbf-plan-api-sse-chart-tab

#### Charting has its own prompt
**Decision**: A separate `BuildChartPacket` with a human-confirmation rule.
**Why**: `BuildContextPacket` gives decisions the research rule, so the agent would record its own answer.
**Rejected**: Reusing `BuildContextPacket` unchanged.
*Introduced by*: 261225-txbf-plan-api-sse-chart-tab

## Tasks

### Phase 1: Setup

- [x] T001 [P] Add plan-id and issue-key validators with tests in `app/backend/internal/validate/validate.go` and `validate_test.go` <!-- R7 -->
- [x] T002 [P] Extend the revision probe in `app/backend/internal/linear/client.go` and `cache.go`; compute the cached revision over project, issues and comments; add tests in `client_test.go` and `cache_test.go`; confirm the query live, read-only, against project `573761b6c268` <!-- R1 -->
- [x] T003 [P] Add `ListPlanIssueWindows` in `app/backend/internal/tmux/` with a real-tmux test on an isolated socket <!-- R5 -->
- [x] T004 [P] Add the issue-key PR lookup to `app/backend/internal/prstatus/prstatus.go` with token-boundary and precedence tests <!-- R6 -->

### Phase 2: Core Implementation

- [x] T005 Extract the capacity helper from `app/backend/internal/planmachine/tick.go`, use it in `Tick`, and add parity tests; leave existing `tick_test.go` cases unmodified <!-- R2 -->
- [x] T006 Add `BuildChartPacket` in `app/backend/internal/planmachine/prompt.go`, sharing section builders; measure the pinned tmux command limit, set the cap constant, and test content, cap and unchanged `BuildContextPacket` output <!-- R3 -->
- [x] T007 Move `resolvePlanRepoRoot` from `app/backend/cmd/xk/plan_tick.go` to a shared internal package with tests, and update the CLI caller <!-- R4 -->
- [x] T008 Add the `plans` event in `app/backend/api/sse.go` and `Server.NotifyPlansChanged` in `api/router.go`, with hub tests <!-- R14 -->
- [x] T009 Add the plan backend seam (Linear interface, lazily keyed client, shared `HostCache`, injectable tmux/hop functions) on `Server` in new `app/backend/api/plans.go`, with common validation and error mapping <!-- R7 -->
- [x] T010 Build the join and `GET /api/plans`, `GET /api/plans/{id}` in `app/backend/api/plans_view.go`; register routes in `api/router.go` <!-- R8 R9 -->
- [x] T011 Implement `bind` and `refresh`, reusing the throttled PR refresh from `api/status_refresh.go` through one shared function <!-- R10 -->
- [x] T012 Implement `answer` with ordered, retry-safe steps, and the shared wake helper reporting `loop` from the cron store <!-- R11 -->
- [x] T013 Implement `state` with its closed type and `Parse` function <!-- R12 -->
- [x] T014 Implement `chart` in `app/backend/api/plans_chart.go`: focus, spawn, stamp, rollback and per-issue lock <!-- R13 -->

### Phase 3: Integration & Edge Cases

- [x] T015 Add the gated watcher in `app/backend/api/plans_watch.go`; hook the PR detector's `SetOnChange` <!-- R15 -->
- [x] T016 Wire production dependencies in `app/backend/cmd/xk/serve.go`, and make the daemon's `runBoundWorkspacePlanTick` invalidate and broadcast when `Changed` <!-- R15 -->
- [x] T017 Add HTTP integration tests in `app/backend/api/plans_test.go` over a fake Linear GraphQL server, covering every route's success and 400/403/404/409/502/503 paths, answer retries at each step, and chart concurrency and rollback <!-- R7 R8 R9 R10 R11 R12 R13 -->
- [x] T018 Add `/ws/state` integration tests in `app/backend/api/plans_events_test.go`: answer, tab change, PR change, daemon tick, and silence when idle or with no client <!-- R14 R15 -->

### Phase 4: Polish

- [x] T019 Document the routes and event in `docs/specs/api.md` <!-- R16 -->
- [x] T020 Run `gofmt` on touched files, `just lint` for the backend, and the affected backend packages including race checks, through `just` recipes <!-- R7 -->

## Execution Order

- T001–T008 are independent of the API; T009 blocks T010–T014.
- T012 provides the wake helper used by T011 and T013.
- T015 needs T003, T004 and T008; T016 needs T009 and T015.

## Acceptance

### Functional Completeness

- [ ] A-001 R1: An issue or comment edit with an unchanged project timestamp triggers a refetch; the query shape was confirmed against live Linear
- [ ] A-002 R2: `Tick` and the detail endpoint use the same capacity helper and agree
- [ ] A-003 R3: The chart packet has the four sections in order and stays under the named cap
- [ ] A-004 R4: One repo-resolution function serves the CLI and the API
- [ ] A-005 R5: `ListPlanIssueWindows` returns each stamped user window once
- [ ] A-006 R6: PR lookup matches whole tokens only and spawns no subprocess
- [ ] A-007 R7: Invalid input is rejected before any subprocess or Linear call
- [ ] A-008 R8: `GET /api/plans` returns bound plans with the specified fields
- [ ] A-009 R9: `GET /api/plans/{id}` returns the specified join without raw comments
- [ ] A-010 R10: Bind and refresh behave as specified
- [ ] A-011 R11: Answer writes in the specified order and wakes every bound workspace
- [ ] A-012 R12: Only the four permitted states and the `Todo` alias are accepted
- [ ] A-013 R13: Chart focuses an existing tab or spawns and stamps one
- [ ] A-014 R14: `plans` reaches state-socket clients with an increasing `gen` and no plan data
- [ ] A-015 R15: Mutations, daemon ticks, PR changes and the watcher all produce events
- [ ] A-016 R16: `docs/specs/api.md` covers all seven routes and the event; `spec-plan-machine.md` is unchanged

### Behavioral Correctness

- [ ] A-017 R2: Existing `Tick` tests pass unmodified
- [ ] A-018 R3: `BuildContextPacket` output is unchanged

### Scenario Coverage

- [ ] A-019 R11: Tests fail each answer step in turn, retry, and find one comment and one bullet
- [ ] A-020 R13: A concurrent double request spawns exactly one window
- [ ] A-021 R14: An integration test uses a real `/ws/state` client
- [ ] A-022 R15: Tests cover a tab change, a PR change, and silence when nothing changed

### Edge Cases & Error Handling

- [ ] A-023 R7: A key added after startup works without a restart
- [ ] A-024 R8: One failing project does not fail the list
- [ ] A-025 R9: One unreachable workspace does not fail the detail
- [ ] A-026 R13: A stamp failure leaves no window behind
- [ ] A-027 R15: No tmux or Linear calls occur while no client is connected, and a failed read produces no event

### Security

- [ ] A-028 R7: The Linear key is absent from every response and log line
- [ ] A-029 R3: Linear text reaches the agent only as an argv element, never through a shell string

### Code Quality

- [ ] A-030 Pattern consistency: New code follows the naming, seam and error-handling patterns of surrounding handlers
- [ ] A-031 No unnecessary duplication: Existing helpers in `internal/tmux`, `internal/linear`, `internal/planmachine`, `internal/cron` and `api` are reused
- [ ] A-032 Focused functions: No handler or helper is a god function without a clear reason
- [ ] A-033 Subprocess safety: Every subprocess uses `exec.CommandContext` with a timeout and argument slices, and tmux goes through `internal/tmux`
- [ ] A-034 Closed sets: New closed sets are named types with constants and a `Parse` function; new switches pass `exhaustive`
- [ ] A-035 Durable writes: Every mutation is stored in Linear or tmux before the response reports success
- [ ] A-036 Comments: Comments state constraints only, with no narration, change IDs or PR numbers
- [ ] A-037 Tests: New behavior is covered by tests run through `just` recipes

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | An unknown `plans` event is harmless to the current frontend | `handleGlobalEvent` and `StateSocket` ignore unknown types | S:80 R:90 A:95 D:90 |
| 2 | Confident | `bind` rejects a server that is not live | `set-option` must not birth a server; the CLI targets live workspaces too | S:55 R:85 A:80 D:75 |
| 3 | Confident | The watcher's first pass only sets a baseline | Clients fetch on connect, so an initial event adds a redundant refetch | S:50 R:90 A:80 D:70 |
| 4 | Confident | `answer` reads the issue fresh from Linear | The cache can be 20 s old and external edits win (Constitution II) | S:65 R:80 A:90 D:80 |
| 5 | Confident | Handlers split into `plans.go`, `plans_view.go`, `plans_chart.go` and `plans_watch.go` | Matches the per-domain handler files in `api/` | S:50 R:95 A:80 D:60 |

5 assumptions (1 certain, 4 confident, 0 tentative).
