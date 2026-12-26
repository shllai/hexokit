---
type: memory
description: "Plan Machine: a Linear project run as an issue dependency graph. Covers the in-memory Linear cache and change probe, frontier and capacity rules, `xk plan tick`, retry of a dead attempt, workspace bindings, the `/api/plans` join, blocker cards and the `## Options` convention, answers and the tick they start, the `inbox`/`clear`/`answer`/`chart` verbs, pushes, chart tabs, and the watcher behind `event: plans`."
---
# Plan Machine

**Domain**: run-kit

## Overview

A plan is one Linear project. Its issues and `blocks` edges form a dependency graph. AI-owned kinds (`build`, `research`, `prototype`) are dispatched to Autopilot workers; human-owned kinds (`decision`, `gate`) wait for a person. A workspace (tmux server) binds to one plan with `@rk_srv_plan_project`; a tab links to one issue with `@rk_win_plan_issue` (option rows: [tmux-sessions](/hexokit/tmux-sessions.md#server-scoped-user-options)).

Plan state lives in Linear, bindings and tabs in tmux, PR state in GitHub. HexoKit keeps only an in-memory cache and watcher fingerprints, both rebuilt after a restart (constitution §II).

| Piece | Code |
|-------|------|
| Linear client, host cache, classification | `app/backend/internal/linear/` |
| Tick state machine, capacity, prompts, repo resolution, blocker cards, answers, pushes | `app/backend/internal/planmachine/` |
| CLI (`xk plan …`) and daemon tick wiring | `app/backend/cmd/xk/plan.go`, `plan_clear*.go`, `plan_tick.go` |
| HTTP routes, chart, watcher, tick after a write | `app/backend/api/plans.go`, `plans_view.go`, `plans_chart.go`, `plans_watch.go`, `plans_kick.go` |
| Pill, Clear Queue drawer | `app/frontend/src/components/plan-clear-queue/` ([dialogs-and-state](/hexokit/ui/dialogs-and-state.md#clear-queue-drawer)) |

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

Dispatch re-reads the issue, moves it to In Progress, then enqueues `plan-<key>` with `depends_on: []` into [Autopilot](/hexokit/operator-autopilot.md); a failed enqueue rolls the state back to Ready, unless someone else changed it meanwhile. The queue group is the repo's landing session, else the repo's directory name, so a fresh workspace gets the session created. The tick stamps `@rk_win_plan_issue` on live worker tabs.

Known gap: when an enqueue fails and Linear cannot take the rollback either, the issue stays In Progress with no queue item. Only the daemon log says so.

### Requirement: Retry of a dead attempt
Moving an escalated AI issue back to Ready is a retry. At dispatch, once capacity allows it, Tick drops the old `plan-<key>` item ([Autopilot](/hexokit/operator-autopilot.md#requirement-dropping-a-dead-attempt)) and queues the issue again under the same id. With a live pane it repairs the claim instead, and a dry run drops nothing.

- The new attempt MAY reuse only the worktree or branch its own workspace's engine recorded for the dropped one, and never a worktree in which a pane of any tmux server works or whose setup failed. Every other dispatch asks for a new worktree.
- Tick checks the drop before it claims the issue. A refusal only a human can clear (an interrupted spawn, unfinished dependents) moves the issue to Needs Input with the reason and the commands that clear it. A busy queue or unreadable panes leave it Ready with a warning in the daemon log.

#### Scenario: interrupted spawn
- **GIVEN** a daemon killed while a worker's tab opened, and a human who chose Retry
- **WHEN** the next ticks run
- **THEN** the issue goes to Needs Input once, with one comment, and nothing is dispatched
- **AND** after `xk operator autopilot rm plan-<key>` a retry dispatches it

### Requirement: Pushes to the human
Each pass sends at most one push: the plan completed, a blocker is new on the human frontier, or the plan reached HITL Quiescence (only human blockers are left and no agent runs). It names the top blocker and its unlock count and links to `/<workspace>?plan=queue`. Each event is announced once and forgotten when it ends, so a blocker that returns and a new quiescent spell are announced again. The record is in memory for the daemon's lifetime.

### Requirement: Tick triggers
The daemon runs the tick as `operatorloop.PlanTickHook`, inside the [operator-loop cron entry](/hexokit/cron.md) of a bound workspace. An unbound workspace makes no Linear call, and a fire skipped because an operator run is live runs no tick. A plan write wakes the loop with a cron wake marker: `plan-tick:<slug>`, `plan-result:<KEY>` (`xk plan result`), `plan-answer:<KEY>`, `plan-state:<KEY>`, `plan-bind`. Binding creates no cron entry, so a workspace without an unmuted operator-loop entry records the marker and nothing consumes it. A tick that changes Linear also drops the cached graph and announces the plan.

After a successful `answer` or `state` the daemon also starts a background tick in each bound workspace, after the marker is on disk; the response does not wait for it. At most one tick per workspace runs and one more is queued. A muted loop or a disabled cron ticker suppresses it, and a missing loop entry does not. A per-workspace lock keeps these ticks and the cron ones from overlapping. `xk plan tick` run by hand is outside that lock and relies on the claim check.

### Requirement: HTTP join
`/api/plans` routes (catalogue: [api-and-sockets](/hexokit/api-and-sockets.md#api-layer)) join the cached graph, workspace bindings, plan tabs and the PR snapshot per request. The join MUST NOT run `gh`.

- `GET /api/plans` lists only plans bound to a live workspace. A plan that cannot be read is a row with `error`.
- `GET /api/plans/{id}` returns the project, bound workspaces, issues (bucket, blockers, `## Result`, tabs with agent state, PR), the ranked `human_queue`, and `clear_queue`, one blocker card per entry in the same order.
- An issue's PR is its tab's PR only for a `build` in a linked worktree; otherwise it is the cached PR whose title or head branch carries the issue key as a whole token, preferring merged, then open, then closed. Only the viewer's own PRs are cached.
- A workspace whose binding or tabs cannot be read is left out of a `GET` without saying so.
- `POST /api/plans/{id}/refresh` refetches from Linear, starts a PR status refresh, returns the detail and announces the plan.

Known gap: where an issue's repo root is itself a linked worktree, a `build` tab charted there shows that checkout's PR.

Workspace reads run concurrently, at most 8 at a time with a 5s deadline each, so a hung tmux server costs only its own read. Linear work is detached from the request's cancellation (30s for reads, 60s for writes) so a disconnect cannot cut a write sequence short.

Status codes: `400` invalid input, `403` a tab or binding in `rk-daemon`, `404` unknown plan or issue (or, for bind, a workspace that is not running), `409` not applicable, `500` a tmux or local failure, `502` Linear failed, `503` no key. Request bodies are capped at 64 KiB.

### Requirement: Blocker cards
`planmachine.ClearQueue` MUST be the one source of cards for the API and the CLI. A card has a type (`decision`, `gate`, `stuck_agent`, `canceled_edge`, `scope_exception`), the actions it allows (`answer`, `retry`, `cancel`, `chart`), a question, options and the direct upstream results. The question is the description's `## Question`, else the description, else the title.

Options are read only for cards that take an answer, first match wins:

1. the list items under `## Options` in the description
2. the same section in a direct upstream `## Result`
3. a `Recommendation:` line in either
4. for a `gate`, the single option `Approve`

An item is `**Label** — detail`, with `(recommended)` as a mark. `BuildContextPacket` tells a `research` or `prototype` worker whose issue blocks a decision to end its result this way.

At most one option is `recommended`, and only when the marks and `Recommendation:` lines agree. A line names an option by its whole label. A line that names none counts as disagreement, except the marked label followed by a reason (because, since, due to). A description that recommends outranks upstream results for its own list. An option read from a line alone, and `Approve`, are never recommended. `TBD` and similar are never options; `None`, `Pending` or `Unknown` are, when the list gives them a detail.

#### Scenario: conflicting advice
- **GIVEN** two upstream results that recommend different options of the list
- **WHEN** the card is built
- **THEN** every option is offered and none is recommended

### Requirement: CLI sweep
`xk plan inbox` lists the cards, `answer <KEY>` records one, `chart <KEY>` opens a tab, and `clear` steps through them in a terminal. `clear` needs a TTY and names `inbox --json` and `answer` as the script path; it re-reads the queue before each card and carries on after a failed write.

`answer` goes to the daemon. It writes to Linear itself, with the same `planmachine.RecordAnswer`, only when the daemon cannot take the write (no listener, no plan routes, no key), and never after a timeout, since that write may have happened. `chart` needs the daemon.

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

### Cards are computed on the server
**Decision**: `planmachine.ClearQueue` builds the cards, and the API and CLI serve the same value.
**Why**: types and options come from Markdown and graph rules, and two parsers would drift.
**Rejected**: parsing in the frontend, which the CLI could not share.
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

### No recommendation over a wrong one
**Decision**: conflicting or free-text recommendations preselect nothing.
**Why**: a preselected option is one key from being recorded as the decision and marking the issue Done, and free text cannot be told from a hedge reliably.
**Rejected**: preselecting the first or most recent recommendation.
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

### Marker first, then a tick in the daemon
**Decision**: a human write leaves the durable wake marker and also starts a coalesced background tick.
**Why**: the marker survives a crash but waits for the cron ticker; the tick releases work at once, and `Tick` is idempotent, so both may run.
**Rejected**: a shorter cron interval, which speeds up every workspace's idle work.
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

### Ready plus a dead escalated item means retry
**Decision**: Tick infers a retry from the state; there is no retry route.
**Why**: Tick moves escalated issues to Needs Input itself, so only a human puts one back in Ready, in HexoKit or in Linear.
**Rejected**: a retry endpoint, which leaves a move made in Linear stuck.
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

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
