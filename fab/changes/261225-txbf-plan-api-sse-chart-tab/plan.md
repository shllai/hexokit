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
SHALL return the joined detail in intake § 3: project and policy, bound workspaces, issues with bucket, `unlock_count`, blockers, description and result, live tabs, and PR overlay, plus `human_queue` in `ComputeFrontier` rank order. Raw comments MUST be omitted. The request path MUST spawn no `gh`. A tmux failure on one workspace MUST degrade that workspace's tabs, not fail the request. A tab's own PR MUST be attributed only to `build` issues and only from a tab running in a linked worktree: a chart tab sits in the repo checkout and carries whatever PR that checkout's branch has.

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
`POST .../answer` SHALL follow intake § 6: only `decision` and `gate`; comment, then map (decisions only, from freshly read project content), then `Done`, then invalidate, wake and broadcast. The issue state MUST be read fresh from Linear, not from the cache. A failed step MUST stop the sequence, and a retry MUST complete it without a duplicate comment or bullet. The cache MUST be invalidated after a partial failure too. Workspaces whose binding cannot be read MUST be named in the response as `unreadable` instead of being dropped silently; they are not woken, because they may belong to no plan. The same applies to `/state`.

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
`POST .../chart` SHALL focus an existing live tab for the issue, or spawn one through the riff engine in the repo checkout with the chart packet, stamp it, and return `{server, session, window_id, created}`, following intake § 8. Focus and spawn MUST be serialized per issue. When no visible tab holds the issue and any workspace's binding or tabs cannot be read, the request MUST fail with an error naming that workspace and open nothing, because the tab may be there; this holds even if the workspace turns out to be unrelated. A visible tab is still focused. A failed stamp MUST kill the new window and return `500`. A disconnecting client MUST NOT leave an unstamped tab, and neither may a spawn that fails after creating its window, including when `new-window` itself times out after tmux created the window. The issue key MUST therefore be set in the same tmux command that creates the window, so a surviving tab is already linked and a retry focuses it. A success response MUST carry a non-empty `window_id`.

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
Events SHALL come from every successful mutation, from the daemon's own `Tick` when `Changed` (cache invalidated first), from PR changes, and from a watcher. The watcher MUST make no tmux or Linear calls while no state socket is connected, MUST compare a deterministic fingerprint of bindings, tabs and PR overlays every 10 s, MUST probe Linear at most every 30 s per project, MUST broadcast only on a difference, and MUST stop with the daemon context. State the watcher has not observed since the first client connected counts as a difference: the first successful read of a plan's Linear graph, or of a workspace's tabs, MUST be announced, because a client may already have fetched something older. An unreadable workspace MUST NOT hold back events for the plan's other workspaces, and a slow or unresponsive Linear MUST NOT hold back tab events for any plan. PR events MAY wait until the plan's graph has first been read since a client connected. A failed read MUST NOT count as a change, including reads that tmux helpers report as an empty result with no error.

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
- [x] T010 Build the join and `GET /api/plans`, `GET /api/plans/{id}` in `app/backend/api/plans_view.go`; register routes in `api/router.go` <!-- R8 R9 --> <!-- rework: PR attribution; unread workspace detection --> <!-- rework 3: read workspaces concurrently -->
- [x] T011 Implement `bind` and `refresh`, reusing the throttled PR refresh from `api/status_refresh.go` through one shared function <!-- R10 -->
- [x] T012 Implement `answer` with ordered, retry-safe steps, and the shared wake helper reporting `loop` from the cron store <!-- R11 --> <!-- rework: muted loop reports loop:true --> <!-- rework 4: report unreadable workspaces -->
- [x] T013 Implement `state` with its closed type and `Parse` function <!-- R12 -->
- [x] T014 Implement `chart` in `app/backend/api/plans_chart.go`: focus, spawn, stamp, rollback and per-issue lock <!-- R13 --> <!-- rework: empty window_id; orphan window on spawn error --> <!-- rework 2: unlinked tab after new-window timeout --> <!-- rework 4: refuse to spawn while a workspace is unreadable -->

### Phase 3: Integration & Edge Cases

- [x] T015 Add the gated watcher in `app/backend/api/plans_watch.go`; hook the PR detector's `SetOnChange` <!-- R15 --> <!-- rework: empty tmux reads count as change; late baseline --> <!-- rework 2: announce first observation; per-workspace reads --> <!-- rework 3: hung tmux server blocks the watcher and the plan routes --> <!-- rework 4: unresponsive Linear stops tab and PR events -->
- [x] T016 Wire production dependencies in `app/backend/cmd/xk/serve.go`, and make the daemon's `runBoundWorkspacePlanTick` invalidate and broadcast when `Changed` <!-- R15 -->
- [x] T017 Add HTTP integration tests in `app/backend/api/plans_test.go` over a fake Linear GraphQL server, covering every route's success and 400/403/404/409/502/503 paths, answer retries at each step, and chart concurrency and rollback <!-- R7 R8 R9 R10 R11 R12 R13 -->
- [x] T018 Add `/ws/state` integration tests in `app/backend/api/plans_events_test.go`: answer, tab change, PR change, daemon tick, and silence when idle or with no client <!-- R14 R15 -->

### Phase 4: Polish

- [x] T019 Document the routes and event in `docs/specs/api.md` <!-- R16 -->
- [x] T020 Run `gofmt` on touched files, `just lint` for the backend, and the affected backend packages including race checks, through `just` recipes <!-- R7 -->
- [x] T021 Announce the first observation of each plan and workspace after a first connection, in `app/backend/api/plans_watch.go`, and remove the first-connection signal from `api/sse.go` if nothing else needs it, with tests <!-- R15 --> <!-- rework 2: superseded by announcing the first observation -->
- [x] T022 Restrict tab PR attribution to `build` issues in linked worktrees, in `app/backend/api/plans_view.go`, with tests for a decision and a build charted from the checkout <!-- R9 -->
- [x] T023 Cover the `SetOnChange` path from PR detector to `plans` event with a test through the wired function, in `app/backend/api/` <!-- R15 -->

## Execution Order

- T001–T008 are independent of the API; T009 blocks T010–T014.
- T012 provides the wake helper used by T011 and T013.
- T015 needs T003, T004 and T008; T016 needs T009 and T015.

## Acceptance

### Functional Completeness

- [x] A-001 R1: An issue or comment edit with an unchanged project timestamp triggers a refetch; the query shape was confirmed against live Linear
- [x] A-002 R2: `Tick` and the detail endpoint use the same capacity helper and agree
- [x] A-003 R3: The chart packet has the four sections in order and stays under the named cap
- [x] A-004 R4: One repo-resolution function serves the CLI and the API
- [x] A-005 R5: `ListPlanIssueWindows` returns each stamped user window once
- [x] A-006 R6: PR lookup matches whole tokens only and spawns no subprocess
- [x] A-007 R7: Invalid input is rejected before any subprocess or Linear call
- [x] A-008 R8: `GET /api/plans` returns bound plans with the specified fields
- [x] A-009 R9: `GET /api/plans/{id}` returns the specified join without raw comments
- [x] A-010 R10: Bind and refresh behave as specified
- [x] A-011 R11: Answer writes in the specified order and wakes every bound workspace
- [x] A-012 R12: Only the four permitted states and the `Todo` alias are accepted
- [x] A-013 R13: Chart focuses an existing tab or spawns and stamps one
- [x] A-014 R14: `plans` reaches state-socket clients with an increasing `gen` and no plan data
- [x] A-015 R15: Mutations, daemon ticks, PR changes and the watcher all produce events
- [x] A-016 R16: `docs/specs/api.md` covers all seven routes and the event; `spec-plan-machine.md` is unchanged

### Behavioral Correctness

- [x] A-017 R2: Existing `Tick` tests pass unmodified
- [x] A-018 R3: `BuildContextPacket` output is unchanged

### Scenario Coverage

- [x] A-019 R11: Tests fail each answer step in turn, retry, and find one comment and one bullet
- [x] A-020 R13: A concurrent double request spawns exactly one window
- [x] A-021 R14: An integration test uses a real `/ws/state` client
- [x] A-022 R15: Tests cover a tab change, a PR change, and silence when nothing changed

### Edge Cases & Error Handling

- [x] A-023 R7: A key added after startup works without a restart
- [x] A-024 R8: One failing project does not fail the list
- [x] A-025 R9: One unreachable workspace does not fail the detail
- [x] A-026 R13: A stamp failure leaves no window behind
- [x] A-027 R15: No tmux or Linear calls occur while no client is connected, and a failed read produces no event
- [x] A-038 R9: A chart tab's checkout PR is never shown on the issue
- [x] A-039 R13: A spawn that fails after creating its window leaves no unlinked tab, and success always returns a window id
- [x] A-040 R15: A change made right after the first client connects produces an event, even while Linear is slow or the client was served a cached graph
- [x] A-041 R15: With one workspace unreadable, a tab change in another workspace bound to the same plan still produces an event, whether its read fails or its tmux server hangs
- [x] A-042 R13: With a hung or unreadable workspace and no visible tab, chart opens nothing and names the workspace; a visible tab is still focused
- [x] A-043 R11: Answer and state responses name workspaces whose binding could not be read
- [x] A-044 R15: With Linear unresponsive, a tab change in any bound plan still produces an event

### Security

- [x] A-028 R7: The Linear key is absent from every response and log line
- [x] A-029 R3: Linear text reaches the agent only as an argv element, never through a shell string — riff passes it as one `shellq`-quoted word, the same path as every other spawn

### Code Quality

- [x] A-030 Pattern consistency: New code follows the naming, seam and error-handling patterns of surrounding handlers
- [x] A-031 No unnecessary duplication: Existing helpers in `internal/tmux`, `internal/linear`, `internal/planmachine`, `internal/cron` and `api` are reused
- [x] A-032 Focused functions: No handler or helper is a god function without a clear reason
- [x] A-033 Subprocess safety: Every subprocess uses `exec.CommandContext` with a timeout and argument slices, and tmux goes through `internal/tmux`
- [x] A-034 Closed sets: New closed sets are named types with constants and a `Parse` function; new switches pass `exhaustive`
- [x] A-035 Durable writes: Every mutation is stored in Linear or tmux before the response reports success
- [x] A-036 Comments: Comments state constraints only, with no narration, change IDs or PR numbers
- [x] A-037 Tests: New behavior is covered by tests run through `just` recipes

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Deferred Findings

- accepted by the user — `app/backend/api/plans_watch.go` (`observeGraph`, `localFingerprint`) — PR changes are not announced while Linear has not answered since the first client connected; R15 was narrowed to match
- should-fix — `app/backend/internal/tmux/tmux.go` (`classifyProbe`, via `ListServersStrict`) — a liveness probe that fails fast for a transient reason drops a live workspace from the listing, which the watcher announces as an unbind
- should-fix — `app/backend/api/plans_view.go` (`planIssuePR`) — a `build` charted where the resolved repo root is itself a linked worktree still shows that checkout's PR
- scope — `app/backend/internal/riff/riff.go` (`spawnRiffReturningName`) — after a `new-window` timeout the surviving tab has no recorded agent preset, and a CLI that takes no opening prompt (kimi, gemini) never receives the chart packet; a retry focuses that bare tab
- should-fix — `app/backend/internal/tmux/cmdpipe.go:519` (`run`) — a deadline that fires just as a call succeeds can kill the pipe under the next call, which then runs twice (predates this change)
- should-fix — `app/backend/api/plans.go:569` (`wakeBoundWorkspaces`) — when the workspaces cannot be listed at all, answer and state return `woke: []` and `unreadable: []`, which reads as nothing bound and nothing unreadable; only the log says the wake was skipped
- should-fix — `app/backend/api/plans_watch.go:106` (`pass`, reset with no client) — a running probe is forgotten but not cancelled, so it can still send Linear requests for up to 30s after the last client leaves, and each reconnect starts another beside it (a pass in progress had the same tail before)

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | An unknown `plans` event is harmless to the current frontend | `handleGlobalEvent` and `StateSocket` ignore unknown types | S:80 R:90 A:95 D:90 |
| 2 | Confident | `bind` rejects a server that is not live | `set-option` must not birth a server; the CLI targets live workspaces too | S:55 R:85 A:80 D:75 |
| 3 | Confident | The watcher announces each bound plan once after the first client connects | A silent baseline can hide a change made after the client's fetch or behind a cached graph; the cost is one extra refetch | S:55 R:90 A:85 D:75 |
| 4 | Confident | `answer` reads the issue fresh from Linear | The cache can be 20 s old and external edits win (Constitution II) | S:65 R:80 A:90 D:80 |
| 5 | Confident | Handlers split into `plans.go`, `plans_view.go`, `plans_chart.go` and `plans_watch.go` | Matches the per-domain handler files in `api/` | S:50 R:95 A:80 D:60 |

5 assumptions (1 certain, 4 confident, 0 tentative).
