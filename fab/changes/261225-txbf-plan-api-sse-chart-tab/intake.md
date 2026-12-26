# Intake: Plan API, `plans` invalidations and Chart-in-Tab endpoint

**Change**: 261225-txbf-plan-api-sse-chart-tab
**Created**: 2026-12-25

## Origin

One-shot `/fab-new` invocation carrying the Plan Machine context packet for Linear issue **SHL-8** (https://linear.app/shllai/issue/SHL-8/phase-2a-backend-plan-api-sse-invalidations-and-chart-in-tab-endpoint), dispatched on branch `plan-shl-8`. No prior conversation. Decisions below come from the brief, `docs/specs/plan-to-plan/spec-plan-machine.md`, and a read of the merged SHL-6 (#1516) and SHL-10 (#1517) code.

> **SHL-8 — Phase 2a: Backend Plan API, SSE invalidations & Chart-in-Tab endpoint** (kind `build`, repo `hexokit`)
>
> Spec: `docs/specs/plan-to-plan/spec-plan-machine.md` §§ 5.2, 7. Slimmed for Phase 2 to power the Workspace Clear Queue drawer (full `/plan/$id` DAG canvas deferred to Phase 4):
>
> * `GET /api/plans` and `GET /api/plans/{id}` — live runtime join of Linear issues/edges/`## Result`s, computed state-machine buckets + `unlock_count`, bound workspace (`@rk_srv_plan_project`), live tabs (`@rk_win_plan_issue`), and GitHub `prstatus`.
> * `POST /api/plans/{id}/bind`, `POST /api/plans/{id}/refresh`, `POST /api/plans/{id}/issues/{key}/answer` (writes `## Result`, updates Project Map, marks `Done`, wakes `tick`), `POST /api/plans/{id}/issues/{key}/state`.
> * `POST /api/plans/{id}/issues/{key}/chart` — focuses existing `@rk_win_plan_issue=<key>` tab or spawns a new workspace tab preloaded with Project Map + issue + upstream `## Result`s.
> * SSE `event: plans` lightweight invalidations when cache, tabs, or PR overlays change.
>
> **Done when:** PR merged with HTTP + SSE integration tests.

Plan policy: authority `build`, merge mode `cherry-pick-ladder`.

**Upstream invariants that bind this change**

- SHL-6: always query issues top-level via `issues(filter: {project})` (`GetProjectGraph`); reuse `linear.ComputeFrontier` and `linear.HostCache`, never duplicate graph rules; `Todo` normalizes to `Ready`.
- SHL-10: every dispatched AI leaf has the Autopilot ID `plan-<key>` with `depends_on: []`; `Tick` is idempotent and verifies GitHub PRs directly.

**Completion and handoff rules**

- Exactly **1 scoped PR**, with `(SHL-8)` in the title and `Closes SHL-8` in the body. No AI attribution in commits, PR or code (user's global rule).
- If the work needs more PRs or another repo, do NOT open untracked PRs: propose Backlog sub-issues via `xk plan issue create 573761b6c268 --parent SHL-8 ...` and escalate.
- Before finishing, record a concise (<10 lines) handoff via `xk plan result SHL-8 "<outcome, invariants, caveats>"`.

## Why

1. **Problem.** After SHL-6 and SHL-10 a plan is reachable only through the `xk plan` CLI. The web UI has no way to read a plan, see what waits on the human, record an answer, or open a tab to discuss a decision. SHL-12 is blocked on this change, and SHL-8 currently unlocks 4 downstream issues.
2. **Consequence of not doing it.** The Clear Queue drawer cannot be built. The human keeps hunting across Linear, GitHub and tmux tabs, which is the cost Phase 2 exists to remove.
3. **Why this approach.** The daemon joins three live owners at request time (Linear for the plan, tmux for bindings and tabs, GitHub through the existing `prstatus` snapshots) and stores nothing of its own, per spec § 2 and Constitution II. Clients get a tiny "something changed" event and refetch, which matches the existing `event: hosts` pattern and avoids pushing whole graphs to every viewer.

## What Changes

### 1. Routes and package layout

New `app/backend/api/plans.go` (handlers) registered in `api/router.go`. All mutations are `POST` (Constitution IX).

| Route | Purpose |
|---|---|
| `GET /api/plans` | Bound plans with counts |
| `GET /api/plans/{id}` | Full joined detail |
| `POST /api/plans/{id}/bind` | Bind a workspace |
| `POST /api/plans/{id}/refresh` | Bypass the cache |
| `POST /api/plans/{id}/issues/{key}/answer` | Clear a human blocker |
| `POST /api/plans/{id}/issues/{key}/state` | Move an issue between permitted states |
| `POST /api/plans/{id}/issues/{key}/chart` | Focus or spawn the issue's tab |

Validation happens before any subprocess or Linear call, through new `internal/validate` functions:

- Plan id: `^[A-Za-z0-9-]{1,64}$` (covers the 12-character slugId and a UUID), then `linear.ExtractProjectSlug`.
- Issue key: `^[A-Z][A-Z0-9]*-[0-9]+$`.
- `server`: existing `validate.ValidateServerName`. `session`: existing `validate.ValidateName`.

Common errors, using the house `writeError` shape:

- `400` invalid input; `404` unknown project, or an issue that is not in that project's graph.
- `409` the action does not apply to the issue's current kind or state.
- `503` no Linear key configured; `502` Linear itself failed.
- The Linear API key never appears in a response, log line or error.

Handlers stay thin. The Linear dependency is an interface on `Server` (following `RiffEngine` / `WtOps`), wired from `xk serve`, so tests inject a fake or an `httptest` GraphQL server through `linear.WithEndpoint`. The key is resolved lazily per use, so `xk plan auth set` takes effect without a daemon restart. One `linear.HostCache` is shared by all workspaces and viewers.

### 2. `GET /api/plans`

Lists the projects bound to at least one live workspace (`ListServers` + `tmux.GetPlanProject`). It does not enumerate unbound Linear projects.

```json
{
  "configured": true,
  "plans": [{
    "slug_id": "573761b6c268",
    "name": "Plan to Plan",
    "url": "https://linear.app/...",
    "workspaces": ["hexokit"],
    "counts": {"needs_you": 1, "ai_ready": 0, "running": 1, "in_review": 0, "waiting_capacity": 0, "blocked": 1, "backlog": 5, "done": 5},
    "hitl_quiescent": false,
    "plan_complete": false,
    "fetched_at": "2026-12-25T17:43:07Z"
  }]
}
```

- No key configured: still `200`, with `configured: false` and the bound slugs listed without Linear fields.
- One project failing to load: its row carries `error`, and the other rows are unaffected.

### 3. `GET /api/plans/{id}`

```json
{
  "project": {"slug_id": "...", "name": "...", "url": "...", "content": "...", "policy": {"authority": "build", "merge_mode": "cherry-pick-ladder", "review_cap": 3, "default_repo": "hexokit"}},
  "workspaces": ["hexokit"],
  "issues": [{
    "identifier": "SHL-8", "title": "...", "url": "...", "kind": "build", "actor": "ai", "repo": "hexokit",
    "canonical_state": "In Progress",
    "bucket": "AI_RUNNING", "unlock_count": 4, "reason": "",
    "blocks": ["SHL-12"], "blocked_by": ["SHL-6", "SHL-10"], "unmet_blockers": [], "canceled_blockers": [],
    "result": null,
    "tabs": [{"server": "hexokit", "session": "hexokit", "window_id": "@12", "name": "plan-shl-8", "agent_state": "active"}],
    "pr": {"number": 1518, "url": "...", "state": "open", "is_draft": true, "checks": "pending", "review": "none"}
  }],
  "human_queue": ["SHL-14"],
  "hitl_quiescent": false,
  "plan_complete": false,
  "fetched_at": "..."
}
```

- Buckets, reasons, ranking and `unlock_count` come from `linear.ComputeFrontier`. `human_queue` is the `HumanFrontier` order, so the client never re-sorts.
- Issue `description` and `result.body` are included because the Clear Queue card shows them. Raw `comments` are omitted to keep the payload small.
- `WAITING_CAPACITY`: `ComputeFrontier` declares the bucket but never emits it; only `Tick` computes capacity today. Extract that worker-cap / `review_cap` decision into one pure helper in `internal/planmachine`, used by both `Tick` and this handler. `Tick`'s behavior and its existing tests must not change.
- **Tabs**: new `tmux.ListPlanIssueWindows(ctx, server)` runs one `list-windows -a -F` per bound workspace and returns the windows carrying `@rk_win_plan_issue`, deduplicated by window id and excluding hidden link sessions. It does not extend the positional `ListWindows` format. Agent state and PR refs come from joining on window id with `SessionFetcher.FetchSessions`.
- **PRs**: resolved with zero `gh` calls on the request path. Order: (1) PRs already derived for the issue's live tab; (2) a new read-only `prstatus.Collector` lookup matching the issue key as a whole token, case-insensitively, in the cached PR title or head branch, preferring merged > open > closed as `planmachine.GHPRProbe` does. `SHL-1` must not match `SHL-10`. Checks and review join by PR URL from `Collector.Snapshot()`. Known gap: the collector covers only the viewer's own PRs, so a teammate's PR shows only while its tab is live.

### 4. `POST /api/plans/{id}/bind`

Body `{"server": "<workspace>"}`. Verifies the project in Linear, normalizes to its canonical `slugId`, sets `@rk_srv_plan_project` with `tmux.SetPlanProject`, wakes the workspace loop and broadcasts `plans`. Rebinding overwrites, as `xk plan bind` does, and the response reports the old value: `{"workspace", "slug_id", "name", "previous"}`. The `rk-daemon` system workspace is refused with `403`, matching existing creation refusals.

### 5. `POST /api/plans/{id}/refresh`

Calls `HostCache.RefreshGraph`, starts the existing throttled PR refresh (`refreshStatusMinInterval`), broadcasts `plans`, and returns the same body as `GET /api/plans/{id}`.

### 6. `POST /api/plans/{id}/issues/{key}/answer`

Body `{"result": "<markdown>", "gist": "<optional one-liner>"}`. `result` must be non-empty and the body is size-capped with `http.MaxBytesReader`.

- Applies only to `decision` and `gate` issues. AI-owned kinds return `409`: a `build` is Done only on a merged PR (spec § 3.3), so a human must not be able to fake that evidence here. Issues already `Done` or canceled also return `409`.
- Steps, in this order, so that a failure leaves the card in the queue and a retry finishes the job:
  1. Post the comment built by `linear.FormatResultComment`. Skip it when the current `## Result` body is already identical, so a retry does not duplicate it.
  2. For `decision` only (spec § 5.1), re-read the project fresh and write `linear.AppendDecisionToMap`. It replaces an existing bullet for the same key, so it is idempotent. `gist` defaults to the first content line of the result.
  3. Move the issue to `Done`.
  4. Invalidate the cache, wake every workspace bound to the project, broadcast `plans`.
- The wake writes the same cron marker as `wakeWorkspacePlanLoop`, with reason `plan-answer:<KEY>`. It does not run `Tick` inside the request.
- Response: `{"issue", "state": "Done", "result": {...}, "woke": [{"workspace": "hexokit", "loop": true}]}`. `loop: false` means the workspace has no operator-loop cron entry, so the marker will not fire.

### 7. `POST /api/plans/{id}/issues/{key}/state`

Body `{"state": "Backlog" | "Ready" | "Needs Input" | "Canceled"}`, parsed into a closed named type with a `Parse` function (`code-quality.md`). `Todo` is accepted as an alias of `Ready`. `Done` returns `400` pointing at `/answer`; `In Progress` and `In Review` return `400` because `Tick` owns those claims. The state id resolves through the cached team schema and `FindStateID`. On success: invalidate, wake, broadcast.

### 8. `POST /api/plans/{id}/issues/{key}/chart`

Body `{"server"?: "...", "session"?: "...", "agent_preset"?: "..."}`.

1. **Focus**: if any bound workspace has a live window with `@rk_win_plan_issue=<KEY>`, select it with the same `ResolveWindowSession` + `SelectWindowInSession` pair as `handleWindowSelect`, and return `created: false`.
2. **Spawn** otherwise:
   - `server` defaults to the only bound workspace. Several bound with none named is `400`; naming one not bound to this project is `409`.
   - `session` comes from the client (the drawer knows it), else the workspace's first user session.
   - The repo resolves by the same rule as `resolvePlanRepoRoot` (hop, then `@rk_srv_operator_root`). Move that function out of `cmd/xk` into a shared internal package so the CLI and API use one copy.
   - Spawn through `RiffEngine` with `Where: "checkout"`: charting explores a decision and writes no code, so it gets no worktree and no fab intake.
   - Stamp `@rk_win_plan_issue` on the returned window at once. If stamping fails, kill the window and return `500`, so no unlinked tab survives.
3. A per-issue in-process lock covers steps 1 and 2, so a double click yields one tab.

Response: `{"server", "session", "window_id", "created": true|false}`. The client performs the navigation.

**Prompt**: add `planmachine.BuildChartPacket(g, iss)`, sharing section builders with `BuildContextPacket`. Reusing `BuildContextPacket` as is would be wrong: its default branch gives `decision` and `gate` issues the research completion rule and tells the agent to record a result by itself. The chart packet contains, in order:

1. the Project Map (full `Project.content`);
2. the issue brief;
3. direct upstream `## Result`s;
4. this rule: explore options with the human, recommend one, and draft the `## Result`. Record nothing until the human explicitly confirms. After confirmation run `xk plan result <KEY>`, `xk plan map update --decision <KEY> --gist "..."` (decisions only) and `xk plan issue state <KEY> Done`.

Upstream tmux rejects oversized commands (about 16 KB; not verified on the pinned fork). Measure it during apply. Cap the packet below the limit and shorten the Project Map and result bodies with a pointer to `xk plan show` / `xk plan issue show <KEY>`.
<!-- assumed: cap and shorten the packet instead of spilling it to a file — the agent can re-read everything through `xk plan`, so no new on-disk artifact is needed -->

### 9. `plans` invalidation event

The brief says "SSE", but `GET /api/sessions/stream` is retired: hub events travel over the `/ws/state` WebSocket. Implement this as a host-global hub event there, exactly like `event: hosts`:

```json
{"op": "event", "kind": "global", "type": "plans", "data": {"gen": 7, "projects": ["573761b6c268"]}}
```

`gen` is monotonic for the daemon's lifetime. The event carries no plan data and has no replay slot; clients fetch on connect and refetch on the event. Add `Server.NotifyPlansChanged(slugs ...string)`, safe to call before the hub exists.

Producers:

- every successful mutation above, and `refresh`;
- the daemon's own `Tick`, when `TickResult.Changed` is true. `runBoundWorkspacePlanTick` uses its own Linear client, so without this the cache would serve pre-tick data for up to its 20 s TTL. Invalidate the cache, then broadcast;
- the PR change detector's `SetOnChange`, when the joined PR overlay of a bound plan changed;
- a watcher goroutine that runs only while a state socket is connected and a workspace is bound. It compares a fingerprint of bindings, plan tabs and PR overlays every 10 s, probes Linear at most every 30 s per project, and broadcasts only on a difference.

### 10. Fix the Linear change probe

`HostCache.FetchIfChanged` relies on `Client.GetProjectUpdatedAt`, which reads only `project.updatedAt`. Live data for this very plan shows that this misses issue edits:

- `project.updated_at` = `2026-12-25T16:39:35Z`
- SHL-8 `updated_at` = `2026-12-25T17:43:07Z`; SHL-10 = `17:28:11Z`

A human answering in Linear's own app would therefore not invalidate the cache through this probe. Fix it at the source: one query returning the project's `updatedAt` plus the newest issue and newest comment `updatedAt` in that project, using the latest as the revision. Compare it against the same maximum computed from the cached graph. Confirm the query shape and its complexity against live Linear, read-only, during apply.

### 11. Tests

- **HTTP**: each route's success path plus the 400 / 404 / 409 / 502 / 503 cases, over `httptest` with a fake Linear GraphQL endpoint and the shared tmux mock.
- **Answer**: a failure at each step followed by a retry; no duplicate comment; `gate` leaves the map alone.
- **Chart**: focus, spawn, double click, stamp failure, ambiguous workspace.
- **State socket**: a real `/ws/state` client receives `plans` after an answer, a tab change and a PR change, and receives nothing when nothing changed.
- **Unit**: probe revision, PR token matching (`SHL-1` vs `SHL-10`), capacity helper parity with `Tick`, chart packet content and size cap, `ListPlanIssueWindows` on an isolated tmux socket.

Run through `just` recipes only, within the time budgets in Constitution § Fast Feedback.

### Out of scope

- The Clear Queue drawer and any other frontend work.
- `xk plan inbox | clear | answer | chart` CLI verbs.
- The `/plan/$id` route (Phase 4).
- An unbind endpoint, upstream-drift detection, PR approve/merge actions.

## Affected Memory

- `hexokit/plan-machine`: (new) Linear-backed plan state, host cache and change probe, frontier and capacity rules, tick wakes, HTTP join, answer ordering, chart tabs. SHL-6 and SHL-10 shipped without memory, so cover the parts this change depends on.
- `hexokit/api-and-sockets`: (modify) seven `/api/plans` routes and the host-global `plans` event in the catalogue.
- `hexokit/tmux-sessions`: (modify) option registry rows for `@rk_srv_plan_project` and `@rk_win_plan_issue`, which are missing today.

## Impact

- **Backend, new**: `api/plans.go` and tests, chart packet and capacity helper in `internal/planmachine`, `tmux.ListPlanIssueWindows`, `internal/validate` additions.
- **Backend, modified**: `api/router.go`, `api/sse.go`, `internal/linear/{client,cache}.go`, `internal/planmachine/{tick,prompt}.go`, `internal/prstatus/prstatus.go`, `cmd/xk/{serve,plan_tick}.go`.
- **Docs**: `docs/specs/api.md` gains a Plans section. In `spec-plan-machine.md`, §§ 4.4 and 5.3 describe the `project.updatedAt` check that the live data contradicts; specs are human-curated, so propose that correction in the PR rather than rewriting it silently.
- **Dependencies**: none new. No database, no plan state on disk.
- **External load**: Linear traffic is bounded by the shared cache and the gated watcher; no added `gh` calls.
- **Security**: Linear text reaches an agent prompt. It is passed as one argv element, never through a shell, and it is only as trusted as the people who can edit the Linear project.
- **PR evidence**: no visible UI change and no CLI output change expected, so use the `No evidence: <reason>` label and describe the HTTP and socket tests.

## Open Questions

- A bound workspace with no operator-loop cron entry never ticks, because `SeedOperatorLoop` runs only once an operator state file exists. This change reports it as `loop: false`. Should `bind` create the entry instead? Candidate for SHL-12 or SHL-13.
- Moving an escalated AI issue back to `Ready` through `/state` may not re-dispatch it: `Tick` skips any issue whose `plan-<key>` item is still in the Autopilot queue. This belongs to the "Stuck Agent: retry" action, not this change; mention it in the `## Result` handoff.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Seven routes exactly as listed in the brief, mutations as `POST` | Brief names them; Constitution IX fixes the verb | S:95 R:75 A:95 D:95 |
| 2 | Certain | Buckets, ranking and `unlock_count` come from `linear.ComputeFrontier`; graph reads go through one `linear.HostCache` | Stated SHL-6 invariant | S:95 R:80 A:95 D:95 |
| 3 | Certain | `plans` is a host-global event on `/ws/state` with a `gen` counter, modelled on `event: hosts` | The SSE endpoint is retired; exact precedent in `api/sse.go` | S:75 R:85 A:95 D:85 |
| 4 | Confident | `GET /api/plans` lists only bound projects | The Clear Queue drawer needs only these; unbound projects can be added later | S:60 R:85 A:75 D:65 |
| 5 | Confident | `answer` accepts only `decision` and `gate`; AI kinds return 409 | Spec § 3.3 makes completion evidence-based and kind-specific | S:70 R:80 A:85 D:75 |
| 6 | Confident | Answer order is comment, map, Done, wake, with idempotent retries; the map is updated for decisions only | Spec § 5.1 separates decision and gate; Constitution II needs durable writes before success | S:75 R:75 A:85 D:75 |
| 7 | Confident | Waking uses the existing cron marker, not an in-request `Tick` | Same mechanism SHL-10 ships; the 30 s cron tick bounds the delay | S:75 R:80 A:85 D:70 |
| 8 | Confident | `/state` accepts only Backlog, Ready, Needs Input and Canceled | `Done` needs evidence; In Progress and In Review are `Tick`'s claims | S:55 R:85 A:75 D:60 |
| 9 | Confident | Chart tabs open in the repo checkout through the riff engine, without a worktree | Charting writes no code; the drawer supplies the session | S:60 R:80 A:75 D:65 |
| 10 | Certain | A separate `BuildChartPacket` with a human-confirmation rule | `BuildContextPacket` would give decisions the research rule and let the agent record its own answer | S:70 R:85 A:90 D:80 |
| 11 | Confident | PRs match from live tabs, then from the cached title or branch token, with no `gh` on the request path | Brief names `prstatus`; the state hub already avoids network calls on reads | S:65 R:80 A:80 D:65 |
| 12 | Confident | Extend the Linear probe to issue and comment timestamps | Live data shows `project.updatedAt` lagging issue edits; the comment part still needs a live check | S:70 R:80 A:80 D:75 |
| 13 | Confident | Extract the capacity decision from `Tick` into a shared pure helper | Needed for `WAITING_CAPACITY`; copying it would break the no-duplicate-rules invariant | S:55 R:75 A:80 D:65 |
| 14 | Confident | Watcher compares local state every 10 s and probes Linear every 30 s, only while a client is connected | Spec § 4.4 suggests 30–60 s for Linear; the local cadence is a tunable constant | S:50 R:90 A:70 D:55 |
| 15 | Tentative | Cap and shorten the chart packet below tmux's command limit instead of writing it to a file | The limit is not verified on the pinned fork; the agent can re-read through `xk plan` | S:25 R:75 A:45 D:40 |

15 assumptions (4 certain, 10 confident, 1 tentative, 0 unresolved).
