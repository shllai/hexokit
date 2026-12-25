# Plan Execution: Alternative Spec

> **Status: proposal, nothing decided or implemented.** An alternative to [`spec.md`](spec.md),
> written from scratch rather than as an edit of it. The reasoning behind the differences is in
> [`review-claude.html`](review-claude.html). `spec.md` stays canonical unless this is adopted.

## 1. The idea

A plan is a graph of steps. Some are done by agents, some by a human. **A human is treated as a
slow worker in the same queue as the agents.** A small deterministic loop starts whatever is
ready. AI does the work inside steps and never does the scheduling.

### Goals

- Agents keep working while the human decides other things.
- The human has one place to look, and it only shows things that need them.
- Any process can die at any point and the next run picks up correctly.

### Non-goals for v1

- Several hosts executing the same plan.
- Per-step merge modes.
- Trackers other than Linear.
- A graph page.

## 2. Steps

There is one kind of step, with five fields:

| Field | Meaning | Where it lives in Linear |
|---|---|---|
| `needs` | Steps that must finish first | `blocks` relations |
| `owner` | `agent` or `human` | Derived from the existing `kind` label |
| `brief` | What to do, and in which repo | Issue description and `repo` label |
| `done when` | The evidence that finishes it | Derived from `kind` (below) |
| `result` | A few lines for later steps to read | One comment starting `## Result` |

The existing `kind` labels stay, because they help people read the plan. The scheduler only uses
them to look up two things:

| `kind` | Owner | Done when |
|---|---|---|
| `build` | agent | Its PR is merged |
| `research` | agent | A result is recorded |
| `decision`, `prototype` | human | An answer is recorded as the result |
| `gate` | human | The human marks it done |

### States

| Linear state | Meaning here |
|---|---|
| `Backlog` | Draft. Never started. |
| `Ready` | Accepted by the human. Starts, or enters the inbox, once its needs are met. |
| `In Progress` | An agent is working on it. |
| `Needs Input` | An agent got stuck and needs the human. |
| `In Review` | Its PR is open. For display only. |
| `Done` | Finished. |
| `Canceled` | Dropped. Anything that needs it goes to the inbox and does not start. |

"Ready and unblocked" is always computed, never stored.

## 3. Who owns each fact

| Fact | Owner |
|---|---|
| Steps, dependencies, briefs, answers, results | Linear |
| Whether code is merged | GitHub |
| Which agents are running, on which branch | The autopilot engine file |
| Which workspace runs the plan | tmux (`@rk_srv_plan_project`) |

Linear's own GitHub automation may move issues to `In Review` or `Done`. The loop never relies on
it: for a `build` step it checks the PR itself.

## 4. The loop

`xk plan sync` runs one pass and exits. It contains no model calls.

1. Read the plan from Linear, the engine's status, and PR state from GitHub.
2. For each `build` step whose PR has merged, mark it `Done` in Linear and record its result.
3. For each step the engine has escalated, or whose PR closed without merging, move it to
   `Needs Input` with a one-line reason.
4. If unreviewed work is below the cap (§ 7), queue agent steps that are `Ready` with all needs
   done. Steps that unblock the most work go first.
5. Move each newly started step to `In Progress`, with a link to its tab.
6. Notify the human about new inbox items, once each.

**Rerunning is safe.** The engine refuses duplicate ids, so the engine file is the claim on a step.
A crash between queueing and updating Linear is repaired by the next pass.

**A failed step** gets the engine's one respawn, then goes to the inbox.

### Using the existing autopilot

Sync queues steps through `xk operator autopilot queue`. The engine keeps doing what it does today:
worktrees, spawning, one respawn and PR tracking. Three details matter:

- **Sync decides readiness.** The engine treats a dependency as done once its PR is green, which can
  be before it merges. Sync therefore only queues a step after its needs are finished.
- **Every entry passes `"depends_on": []`.** Otherwise the engine chains entries from the same call
  and runs independent steps one after another.
- **`plan-done` cannot signal the end of a plan.** It fires when everything queued so far is
  finished, which will happen mid-plan whenever the next step is a human one. Sync reports
  completion itself, when no step is left open.

### What wakes it

- An agent stopping or a PR changing, through the operator loop's existing triggers.
- `xk plan answer` and the other `xk plan` write commands, through `xk operator wake`.
- Edits made directly in Linear, through a cheap "has this project changed?" check on the operator
  loop's clock. This check is new.

## 5. The inbox

Everything that needs the human is in one list, `xk plan inbox`:

- human steps whose needs are done
- agents that got stuck
- PRs waiting for review
- draft steps waiting to be accepted
- steps whose inputs changed after they started (§ 8)

Each item shows the question, a recommended answer, and what it is blocking. The list is sorted by
how much each item blocks. The inbox is computed from the sources in § 3 and stores nothing.

`xk plan answer <step> "<text>"` records the result, marks the step done and wakes the loop.
Answering in Linear, including from a phone, has the same effect at the next check.

Decisions that need a conversation get `xk plan chart <step>`, which opens an agent tab loaded with
the step's context. The agent drafts the answer and the human confirms it.

## 6. Passing results forward

This part deserves the most care. Long plans tend to fail when a later step doesn't know what an
earlier one decided.

When a step starts, its prompt contains, in order:

1. the plan's goal
2. the step's own brief
3. the result of every step it directly needs
4. a link to the plan, for anything further back

A good result is under about 10 lines: what was decided or built, anything surprising, and what
later steps must respect. An agent's prompt asks it to write one before finishing. If a `build` step
merges without one, sync records the PR title and link instead and flags the missing result.

Only direct needs are included, which keeps prompts small. If a step depends on something further
back, the plan is missing an edge.

## 7. The cap on unreviewed work

The human's review time is the bottleneck, so the loop stops starting `build` steps once **3** plan
PRs are waiting for review. The number is set per plan.

- `research` steps are not capped, because they produce no PR.
- Running agents are never stopped by the cap.
- When the cap is what's holding the plan, the inbox says so at the top.

**Tradeoff:** agents sit idle while the human is away. That is accepted in v1, because one rejected
PR can invalidate everything built on top of it. The first way to loosen this is auto-merging green
PRs in low-risk repos, chosen per plan.

## 8. Changing the plan while it runs

- **Agents propose, the human accepts.** `xk plan propose` creates a step in `Backlog`. It starts
  only after the human moves it to `Ready`.
- **Changed answers are flagged.** If a result changes after a dependent step has started, that step
  appears in the inbox with the old and new text. The human chooses to continue, restart or cancel.
- **Running steps are never silently rewritten.**

## 9. Commands

| Command | Purpose |
|---|---|
| `xk plan show <plan>` | Goal, steps and what is ready |
| `xk plan inbox [<plan>]` | What needs the human |
| `xk plan answer <step> <text>` | Record an answer and continue |
| `xk plan chart <step>` | Open an agent tab to work through a decision |
| `xk plan propose <plan>` | Add a draft step |
| `xk plan bind <plan>` / `unbind` | Choose the workspace that runs the plan |
| `xk plan sync [--dry-run]` | Run one pass, or show what it would do |

Auth is `LINEAR_API_KEY`, with the state-home fallback file from `spec.md` § 4.1. Issues are queried
from the top level (`issues(filter: {project: …})`), because nesting them under `projects` exceeded
Linear's complexity limit when tested.

## 10. Build order

| Phase | What ships | Done when |
|---|---|---|
| 1 | `show`, `bind`, `sync`, results passed forward | A hand-written plan of agent steps runs end to end |
| 2 | `inbox`, `answer`, `chart`, notifications; then a simple inbox page | A plan with human steps runs without checking Linear by hand |
| 3 | Review cap, `propose`, changed-answer flags | A plan survives being changed while it runs |
| 4 | Charting skill | A new plan can be drafted from a conversation |
| 5 | Graph page, **only if** the inbox leaves people lost | |

Phase 4 waits so the skill can be written from plans that worked. An inbox page needs a
Constitution IV check: it should live inside an existing route if it can.

### Effect on the current issues

| Issue | Change |
|---|---|
| `SHL-6` | Becomes phase 1's client and commands |
| `SHL-10` | Becomes `xk plan sync`, with no engine rewrite |
| `SHL-7` | Moves to phase 4 |
| `SHL-8`, `SHL-9` | Deferred to phase 5. The inbox needs a new, smaller issue |
| `SHL-11` | Conductor binds a plan and listens for sync's completion event, not `plan-done` |

## 11. Open questions

1. **When the human is away for a day, should agents stop at the cap?** This spec assumes yes.
2. **Is 3 the right cap?** It is a guess, to be corrected by running real plans.
3. **Does waiting for merge slow same-repo work too much?** If so, stacking on open PRs could return
   as a per-plan option.
4. **Where should sync run?** The likely place is the operator run, just before its autopilot pass.
   That run only starts when the operator check sees a change, so the new Linear check has to feed it.
