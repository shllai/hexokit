# Plan execution: Delegate projects, not tasks

> **Status: alternative proposal, not adopted.** [Interactive walkthrough](project-delegation.html) · [Canonical spec](spec-gemini.md) · [Plan index](index.md)

Give HexoKit an outcome, a way to verify it, and limits on what it can do without you. Come back for a 15-minute check-in, review results, make a few decisions, and leave again. The system should keep working wherever it has enough information and authority to proceed.

**AI proposes the work. Code enforces the rules. People own the outcome and the limits.**

## 1. Start with the check-in

Suppose the goal is a desktop companion for HexoKit. You want to monitor agents and reply to them without opening a browser. You haven't decided how navigation should work. You authorize **Build** mode and leave.

Six hours later, the first screen is an inbox: **4 completed · 3 running · 2 need you**.

| Needs you | What the agents prepared | What your answer changes |
|---|---|---|
| How should people switch workspaces? | Two working prototypes. A sidebar makes activity visible; a command palette makes switching fast. Recommend both, at the cost of maintaining two controls. | Both unlocks the sidebar, palette, and switching tests. Sidebar only unlocks two tasks. Deferring leaves navigation open. |
| Allow a native notifications library? | Native alerts work with the window closed. Adding a dependency is outside the current grant. | Approval unlocks one integration task. Declining keeps the existing in-app alerts. |

The app shell, terminal benchmarks, and workspace discovery keep running either way. An answer changes what *can* run. It doesn't reserve a worker or imply that anything has finished.

The inbox should also handle work only a person can do, such as testing the app on a physical device. Give them the build, the steps to try, and somewhere to record the result. Don't hold an agent slot while waiting.

Rank requests by urgency, risk, age, and work unlocked. Show the recommendation, evidence, consequences of waiting, and affected work together. Keep completed results available for inspection. Link to the graph, PR, or terminal for details; don't require opening any of them to understand the request.

## 2. Plan to the next useful check-in

Use four concepts. They don't need four new storage types.

| Concept | Contract | Example |
|---|---|---|
| Goal | The human-approved outcome, acceptance test, scope, and delegation limits. | Notice an agent waiting, switch workspaces, and reply with the browser closed. |
| Work | A human or AI deliverable with inputs, owner, completion check, and result. | Benchmark terminal rendering against a recorded session. |
| Question | A judgment, permission, or action that needs a person. Identify who can resolve it and what depends on the answer. | Choose a navigation model after trying both prototypes. |
| Dependency | A condition that must hold before a particular item can start. | Integrating the sidebar requires a decision that includes it. |

Keep the plan at three levels of detail:

- **Now:** executable work. Build a Tauri shell that opens a workspace and verify it on a clean machine.
- **Next:** unresolved work. Compare navigation approaches. Prepare the decision now; wait for the answer before committing to an implementation.
- **Later:** broad intent. Make distribution and updates easy. Investigate signing costs early if they might change the approach, but don't write an installer backlog yet.

Promote work to **Now** when someone can describe the deliverable and how to check it. If an unknown prevents that, plan the smallest investigation that would resolve it. A question blocks only work that actually needs its answer.

## 3. Set authority once per project

The human approves a project scope and a preset. The executor can authorize individual actions inside that agreement without a separate click for every task.

| Preset | Allowed without another check-in |
|---|---|
| Explore | Research and disposable prototypes in isolation. |
| Build | Explore, plus in-scope implementation and opening PRs. Stop before merge. |
| Deliver | Build, plus merging the current revision after required checks and reviews pass. |

New dependencies, public API changes, and spending require explicit permission by default. **Production deployment always requires approval.** An exception covers the named action only. Approval for one library does not authorize future dependencies.

The planner can propose a scope change but cannot approve it. Enforce limits through tool access and credentials, not just worker instructions. Recheck the grant immediately before a consequential action. If the target revision, scope, or requested action changes, don't reuse an approval that no longer applies.

## 4. Run a deterministic execution loop

Invoke the planner at project start, when the goal changes, when evidence invalidates an assumption, or when the next useful work isn't defined. It reads the brief and results, proposes work and dependencies, and prepares questions. Routine scheduling needs no model call.

On each execution pass:

1. **Reconcile.** Read the latest Linear plan, running attempts, and GitHub/CI evidence. Recover existing work before starting anything new.
2. **Verify.** Check returned results against each item's completion rule. Record the evidence and a short handoff for downstream workers.
3. **Compute readiness.** Start an item only if it is authorized, its prerequisites are satisfied, its tools are permitted, capacity is available, and it doesn't conflict with active work.
4. **Dispatch.** Reserve a slot and persist the attempt ID before launch. Give the worker the brief, relevant upstream results, limits, and completion check. Run independent work in parallel.
5. **Surface exceptions.** Route decisions, human actions, failed checks requiring intervention, and permission requests to the inbox. Notify once per new request; avoid repeated alerts for unchanged state.
6. **Reevaluate** when an answer, result, edit, or free slot changes what can run. If nothing useful is safe to start, wait.

The normal work lifecycle is `Proposed → Authorized → Running → Verifying → Complete`. Readiness and attention are computed views, not additional project states. A project can be running and need you at the same time.

**Recovery:** after a crash, match the recorded attempt to its worker, branch, PR, and checks. Reattach to live work or collect an existing result. Retry a known-safe transient failure once. If a side effect may already have happened, reconcile it before retrying; if still uncertain, ask. Cancellation stops further dispatch for that item and never satisfies its dependents.

## 5. Define done by evidence

| Deliverable | Evidence required |
|---|---|
| Research | Findings, sources, and remaining uncertainty. |
| Prototype | An accessible artifact and instructions for trying it. Design approval is a separate question. |
| Human decision or action | The authorized person's recorded answer or result, linked to the affected work. Silence is not approval. |
| Implementation | A PR and passing required checks for its current revision. |
| Integration | The actual merge and passing integration checks. A green, open PR isn't enough. |
| Deployment | Confirmation that the approved revision reached the target and passed health checks. |

Use automated checks where possible and human review where judgment is the test. A worker saying “done” isn't evidence. A downstream item that needs merged code must depend on integration, not just implementation.

**Finish the project against the original goal.** For the desktop companion, demonstrate that someone can notice a waiting agent, switch workspaces, and reply with the browser closed. An empty queue or a set of merged PRs doesn't prove that flow works.

## 6. Replan only the affected work

Suppose the benchmark shows the chosen renderer can't keep up with a busy session.

1. Record the benchmark and the assumption it invalidates. Pause the four tasks that rely on it. Workspace discovery and the app shell continue.
2. Investigate tuning the current renderer versus using a native surface. Compare measured performance and ongoing platform maintenance.
3. Show the human a proposed revision: which four tasks would be replaced, what replaces them, and why the architecture would change.
4. On approval, preserve the old work and rationale, update dependencies, and recompute readiness. If the proposal is rejected, keep the failed assumption visible and investigate another route.

Routine changes within the approved scope can proceed automatically. Bring the human back when a revision changes the goal, crosses a permission boundary, or commits the project to a consequential tradeoff.

## 7. Fit it into HexoKit

| Component | Responsibility |
|---|---|
| Linear | Project brief, approved limits, issues, native dependency links, decisions, and result summaries. No second local plan database. |
| Planner skill | Turn the brief and new evidence into proposals, investigations, and prepared decisions. |
| Shared plan logic | Derive dependencies, permissions, readiness, and attention consistently for the CLI, planner, inbox, and Autopilot. |
| Autopilot and operator state | One designated executor per project, many viewers. Persist attempts, branches, worker references, verification, and recovery records. |
| Fab or a plain agent | Execute one scoped change or investigation in an isolated worktree and tmux pane. Return evidence and a handoff. |
| GitHub and CI | Establish PR, revision, review, merge, and check status. Linear status alone cannot prove integration. |
| HexoKit UI | Show the decision inbox, route urgent requests through existing notifications, and link back to tabs and evidence. |

## 8. Build one reliable loop first

| Release | Build | Exit test |
|---|---|---|
| V0 · Resume | Planning skill and native Linear records. | After three days, a fresh session recovers the goal, open decisions, and next action without the original chat. |
| V1 · Execute | One executor, readiness rules, permission presets, verification, and restart recovery. | While the human is away, reach a verified PR. Restart mid-run without duplicate work or unauthorized actions. |
| V2 · Check in | Mobile-friendly inbox with evidence and narrow approvals. | In five minutes on a phone, resolve the two sample questions and unblock only the intended work. |
| V3 · Adapt | Trigger the planner on material changes and show proposed revisions. | Reproduce the renderer failure. Only dependent tasks pause; the decision history survives the revision. |
| V4 · Scale | Add portfolio views, richer graphs, capacity planning, stacked changes, multiple hosts, and Conductor only as needed. | Demonstrate a concrete bottleneck in the single-project loop before adding each capability. |

Optimize **human minutes per verified outcome**. Also track useful work completed unattended, time blocked on human input, unnecessary interruptions, and rework from bad assumptions. Count duplicate and unauthorized actions separately; both should be zero. Agent utilization is not a success metric.
