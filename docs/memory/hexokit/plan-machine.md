---
type: memory
description: "Plan Machine: a Linear project run as an issue dependency graph. Covers the in-memory Linear cache and change probe, frontier and capacity rules, `xk plan tick`, workspace bindings, the `/api/plans` join, answer and state writes, chart tabs, and the watcher behind the `plans` event."
---
# Plan Machine

**Domain**: run-kit

## Overview

A plan is one Linear project. Its issues and `blocks` edges form a dependency graph. AI-owned kinds (`build`, `research`, `prototype`) are dispatched to Autopilot workers; human-owned kinds (`decision`, `gate`) wait for a person. A workspace (tmux server) binds to one plan with `@rk_srv_plan_project`; a tab links to one issue with `@rk_win_plan_issue` (option rows: [tmux-sessions](/hexokit/tmux-sessions.md#server-scoped-user-options)).

Plan state lives in Linear, bindings and tabs in tmux, PR state in GitHub. HexoKit keeps only an in-memory cache and watcher fingerprints, both rebuilt after a restart (constitution §II).

| Piece | Code |
|-------|------|
| Linear client, host cache, classification | `app/backend/internal/linear/` |
| Tick state machine, capacity, prompts, repo resolution | `app/backend/internal/planmachine/` |
| CLI (`xk plan …`) and daemon tick wiring | `app/backend/cmd/xk/plan.go`, `plan_tick.go` |
| HTTP routes, chart, watcher | `app/backend/api/plans.go`, `plans_view.go`, `plans_chart.go`, `plans_watch.go` |

## Requirements

### Requirement: Linear access
The API key MUST come from `LINEAR_API_KEY`, falling back to `$XDG_STATE_HOME/hexokit/linear-key` (mode 0600, written by `xk plan auth set`). The key MUST NOT appear in output, logs or error text; non-JSON error bodies are redacted and then cut to 300 bytes. The daemon builds its client from the stored key on every use, so a key set after startup needs no restart.

#### Scenario: no key
- **GIVEN** neither source holds a key
- **WHEN** a plan route needs Linear
- **THEN** it answers `503`
- **AND** `GET /api/plans` still answers `200` with `configured: false` and the bound plans without their Linear fields

### Requirement: One host cache
All viewers and workspaces share one `linear.HostCache`: project graphs for 20s, team schemas for 5 minutes, concurrent fetches of a plan joined. Invalidating a plan also detaches the fetch in progress, which then answers only the callers already waiting on it.

`FetchIfChanged` probes with one query for the latest `updatedAt` among the project, its issues and their comments, and refetches the graph only when that is newer than the cached graph. A probed revision that a refetch has already answered does not cause another refetch.

### Requirement: Frontier classification
`linear.ComputeFrontier` is pure and derives each issue's bucket fresh; buckets are never stored in Linear.

- Done, Canceled and Duplicate are terminal. An issue with sub-issues is a container and is never dispatched. Backlog, In Progress (`AI_RUNNING`) and In Review follow the state name.
- A Ready issue (`Todo` counts as Ready) with an unmet blocker is `BLOCKED`. A blocker is met when Done, or when it is In Review and both are `build` issues in the same repo under `stacked-prs` or `cherry-pick-ladder`.
- A canceled or duplicate blocker fails closed: the dependent goes to the human frontier.
- Needs Input, unblocked human-owned kinds, and `build` issues under `authority: explore` are `HITL_ACTIONABLE`. Other unblocked issues are `AI_READY`.
- Both frontiers rank by the number of open issues each one transitively unlocks.

Project policy comes from the `## Policy` section of the project content. Defaults are authority `build`, merge mode `cherry-pick-ladder`, review cap 3.

### Requirement: Capacity holds
`planmachine.Capacity` MUST be the one rule for Tick and the API. An AI-ready issue is held when the plan's In Progress count reaches the worker cap (4 by default; `xk plan tick --max-workers` changes it for that run), or, for a `build`, when In Review builds reach the policy's review cap. The API reports held issues as `WAITING_CAPACITY` with the reason.

### Requirement: Deterministic tick
`xk plan tick` makes no LLM call. One pass reconciles Linear against evidence, promotes unblocked human issues from Ready to Needs Input, moves dependents of a canceled blocker to Needs Input, and dispatches AI-ready issues. `--dry-run` writes nothing.

| Evidence | Transition |
|----------|------------|
| `build` PR merged | Done (writes a `## Result` if the worker left none) |
| `build` PR open | In Review; under `authority: deliver` with `merge-auto`, a green non-draft PR is squash-merged and the issue is Done |
| `build` PR closed unmerged | Needs Input |
| `research`/`prototype` has a `## Result` and the worker is finished or gone | Done |
| Autopilot escalation with no live pane for the attempt | Needs Input |
| Ready AI issue whose unfinished Autopilot item has a live pane or no escalation | In Progress (repairs a lost claim) |

Dispatch re-reads the issue, moves it to In Progress, then enqueues `plan-<key>` with `depends_on: []` into [Autopilot](/hexokit/operator-autopilot.md); a failed enqueue rolls the state back to Ready. The queue group is the repo's landing session, else the repo's directory name, so a fresh workspace gets the session created. The tick stamps `@rk_win_plan_issue` on live worker tabs. Notifications are deduplicated in memory for the daemon's lifetime.

An issue whose `plan-<key>` item is still in the queue is never dispatched again. Moving an escalated issue back to Ready therefore does not re-run it while that item exists, although the API shows it as AI-ready.

### Requirement: Tick triggers
The daemon runs the tick as `operatorloop.PlanTickHook`, inside the [operator-loop cron entry](/hexokit/cron.md) of a bound workspace. An unbound workspace makes no Linear call, and a fire skipped because an operator run is live runs no tick. A plan write wakes the loop with a cron wake marker: `plan-tick:<slug>`, `plan-result:<KEY>` (`xk plan result`), `plan-answer:<KEY>`, `plan-state:<KEY>`, `plan-bind`. Binding creates no cron entry, so a workspace without an unmuted operator-loop entry records the marker and nothing consumes it. A tick that changes Linear also drops the cached graph and announces the plan.

### Requirement: HTTP join
`/api/plans` routes (catalogue: [api-and-sockets](/hexokit/api-and-sockets.md#api-layer)) join the cached graph, workspace bindings, plan tabs and the PR snapshot per request. The join MUST NOT run `gh`.

- `GET /api/plans` lists only plans bound to a live workspace. A plan that cannot be read is a row with `error`.
- `GET /api/plans/{id}` returns the project, bound workspaces, issues (bucket, blockers, `## Result`, tabs with agent state, PR) and the ranked `human_queue`.
- An issue's PR is its tab's PR only for a `build` in a linked worktree; otherwise it is the cached PR whose title or head branch carries the issue key as a whole token, preferring merged, then open, then closed. Only the viewer's own PRs are cached.
- A workspace whose binding or tabs cannot be read is left out of a `GET` without saying so.
- `POST /api/plans/{id}/refresh` refetches from Linear, starts a PR status refresh, returns the detail and announces the plan.

Known gap: where an issue's repo root is itself a linked worktree, a `build` tab charted there shows that checkout's PR.

Workspace reads run concurrently, at most 8 at a time with a 5s deadline each, so a hung tmux server costs only its own read. Linear work is detached from the request's cancellation (30s for reads, 60s for writes) so a disconnect cannot cut a write sequence short.

Status codes: `400` invalid input, `403` a tab or binding in `rk-daemon`, `404` unknown plan or issue (or, for bind, a workspace that is not running), `409` not applicable, `500` a tmux or local failure, `502` Linear failed, `503` no key. Request bodies are capped at 64 KiB.

### Requirement: Human writes
`POST …/answer` MUST apply only to `decision` and `gate` issues that are not terminal, read fresh from Linear. It writes, in order, the `## Result` comment, the decision bullet under `## Decisions So Far` (decisions only; `gist` defaults to the result's first content line, cut to 300 bytes), then Done. A failure leaves the issue open, and a retry finishes it without a second comment. Answers are serialized per plan.

`POST …/state` accepts Backlog, Ready (or `Todo`), Needs Input and Canceled. Done comes only from an answer or from evidence; In Progress and In Review are claims the tick owns. The route does not check the issue's current state or kind.

`answer` and `state` return `woke: [{workspace, loop}]` and `unreadable`; `loop` is false when nothing will consume the marker. When the workspaces cannot be listed at all, both arrays are empty and only the log says the wake was skipped.

`bind` refuses `rk-daemon` (`403`) and a server that is not running, since setting an option would start one.

#### Scenario: an AI issue cannot be answered
- **GIVEN** an open `build` issue
- **WHEN** a client posts an answer for it
- **THEN** the response is `409` and nothing is written

### Requirement: Chart tabs
`POST …/chart` MUST focus the issue's existing tab when a readable bound workspace has one (`created: false`). Otherwise it opens one: in the named or only bound workspace (`400` when several are bound and none is named), in the named or first user session, at the repo checkout without a worktree ([xk-riff](/hexokit/xk-riff.md)). The repo comes from the issue's `repo:` label or the policy's default through the hop registry, else the workspace's operator root. Calls are serialized per issue, so a double click yields one tab.

The route MUST refuse with `500`, naming the workspaces, when no tab is found and any workspace's binding, or any bound workspace's tab list, cannot be read; this holds even when `server` names a readable one.

The tab is linked in the same tmux command sequence that creates it, and the pane command stamps itself as a backstop for a client that dies mid-sequence. A failed link, or a tab whose window id cannot be found, is killed. The prompt (`BuildChartPacket`: project map, issue brief, direct upstream results, chart rule) stays within 12 KiB of quoted command line by shortening long bodies, never the rule. The rule forbids any record before the human confirms, and forbids moving an AI-owned issue to Done.

Charting claims nothing: a Ready AI issue with a chart tab is still dispatched by the tick.

Known gap: when `new-window` times out, the surviving linked tab has no recorded agent preset, and a CLI that takes no opening prompt (kimi, gemini) never receives the packet. A retry focuses that bare tab.

#### Scenario: a hung workspace
- **GIVEN** two bound workspaces, one not answering, and no tab for the issue in the other
- **WHEN** a client charts the issue
- **THEN** the response names the unreadable workspace and no tab is opened

### Requirement: Change announcements
The plan watcher MUST read nothing while no state socket is connected. With clients it passes every 10s and on PR detector changes, and broadcasts `event: plans` for the plans whose graph, bound workspaces, tabs or PR overlay differ from its last mark. Each plan is probed in Linear at most every 30s.

- The first successful read of a graph, and of a workspace's tabs, after clients connect counts as a difference.
- A failed read is never a difference: the last binding, graph and tabs are kept.
- A pass waits at most 5s for probes. A slower probe runs on (up to 30s) and a later pass reads it, so slow Linear delays no tab event.

Known gaps:

- PR changes are announced only once the plan's graph has been read since a client connected.
- A liveness probe that fails fast for a transient reason drops a live workspace from the listing, which is announced as an unbind.
- When the last client leaves, a running probe is forgotten but not cancelled, and each reconnect can start another beside it.

## Design Decisions

### Invalidate over the state socket, refetch over HTTP
**Decision**: `event: plans` carries a generation and plan slugs only; clients refetch with `GET`.
**Why**: the join is per request and built from three sources; the event stays small and needs no replay slot.
**Rejected**: pushing whole graphs over the socket.
*Introduced by*: 261225-txbf-plan-api-sse-chart-tab

### Human answers cannot complete AI-owned work
**Decision**: `answer` accepts only `decision` and `gate`, `state` cannot set Done, and the chart rule forbids it for AI kinds.
**Why**: an AI issue is Done on its own evidence, such as a merged PR; its dependents build on that evidence.
**Rejected**: answering any kind.
*Introduced by*: 261225-txbf-plan-api-sse-chart-tab

### Charting has its own prompt
**Decision**: `BuildChartPacket` asks the agent to work the issue out with the human and wait for confirmation.
**Why**: the dispatch packet (`BuildContextPacket`) tells an unattended worker to finish and record on its own, and has no rule for human-owned kinds.
**Rejected**: reusing the dispatch packet.
*Introduced by*: 261225-txbf-plan-api-sse-chart-tab

### Chart opens no tab while a workspace is unreadable
**Decision**: a missing tab counts only when every binding and every bound workspace's tab list was read.
**Why**: the unread workspace may already hold the tab, and a second tab splits the conversation about one issue. A stopped server drops out of the listing, so the refusal clears.
**Rejected**: opening in a readable workspace the caller names.
*Introduced by*: 261225-txbf-plan-api-sse-chart-tab
