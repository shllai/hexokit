# Intake: Plan Machine Phase 3b — Orthogonal Autopilot Contract, Gate Rejection, Crash-Safe Dispatch & Explainability

**Change**: 261226-vw1l-plan-autopilot-contract-reject-explainability
**Created**: 2026-12-26

## Origin

> Linear Issue **SHL-15** (Plan to Plan `573761b6c268`, Policy: `authority: build`, `merge_mode: merge-auto`, Repo: `hexokit`) — *Phase 3b: Orthogonal Autopilot execution contract, gate rejection, crash-safe dispatch & Explainability*.
>
> Spec authority: `docs/specs/plan-to-plan/spec-plan-machine.md` §§ 1, 4.3, 5.1, 7.3.
>
> Direct one-shot `/fab-new` invocation with the full SHL-15 issue brief and completion/handoff criteria.

## Why

Four architectural gaps remain at the boundary between **Plan Machine** (`internal/planmachine`), **Autopilot** (`internal/autopilot`), **Operator** (`internal/operator`), and the human clearing surfaces:

1. **Overloaded Autopilot execution fields cause wrong prompts, false PR escalations, and unauthorized auto-merges.** Today `autopilot.Entry` collapses agent workflow (`fab` vs `plain`), deliverable (`pr` vs `result`), code inheritance (`stacked` vs `cherry-pick` vs `none`), and merge authority (`auto_merge`) onto two fields (`plain` and `--mode`). Consequently:
   - `research` and `prototype` tasks dispatched with `plain: true` get `"Commit on this branch, push, and open a draft PR against <base>."` appended to their prompt (`autopilot/spawn.go`), and `plainAgentDone` / `trackPR` probe `gh pr view` on branches that should never have a PR (`autopilot/gate.go`, `autopilot/prtrack.go`).
   - Plan Machine passes `depends_on: []` so Autopilot cannot apply unmerged same-repo predecessor code under `stacked-prs` or `cherry-pick-ladder` unless explicit `needs_code_from` + `stack_strategy` are passed.
   - `prtrack.go` and `internal/operator/brief_rules.md` derive PR auto-merge authority from `merge_mode == "merge-auto"` instead of an explicit `auto_merge` boolean — allowing an Operator run to auto-merge a PR under `authority: build` whenever a plan uses `merge_mode: merge-auto`.
2. **Gate rejection has no first-class denial path.** `POST /api/plans/{id}/issues/{key}/state` can move an issue to `Canceled`, and Clear Queue offers a bare "Cancel issue…", but neither records a canonical `## Result` denial reason before transitioning to `Canceled`, and there is no `xk plan reject` verb or `POST /api/plans/{id}/issues/{key}/reject` endpoint or Clear Queue UI Reject button on `gate` cards.
3. **Linear-first dispatch has a crash/rollback hole and no orphan guard.** `planmachine/tick.go` currently transitions Linear to `In Progress` *before* calling `autopilot.Enqueue`. If the daemon crashes between the Linear write and local persist, or if `Enqueue` fails and `releaseClaim` fails (already documented as a known gap in `docs/memory/hexokit/plan-machine.md`), the issue is stranded in `In Progress` with no `plan-<key>` entry, no live tab, and no open PR — hanging indefinitely.
4. **Classification lacks Principle #7 Explainability.** `linear.ClassifiedIssue` carries only a sparse `Reason` string (empty on `Running`, `InReview`, `Backlog`, `Done`, `Canceled`) and never states *what would allow the issue to run next*, leaving `xk plan show`, `xk plan frontier`, `GET /api/plans/{id}`, and Clear Queue cards unable to answer both "why is this in its current state?" and "what happens next?".

## What Changes

### 1. Orthogonal `autopilot.Entry` Execution Contract (`spec-plan-machine.md` § 7.3)

#### 1.1 Decoupled Typed Fields & Backwards-Compatible Mapping

In `app/backend/internal/autopilot/` (`queue.go`, `enginefile.go`, `step.go`):

Add closed-set named Go types with constants and `Parse*` helpers (per `fab/project/code-quality.md`):

```go
type RunnerKind string
const (
    RunnerFab   RunnerKind = "fab"
    RunnerPlain RunnerKind = "plain"
)

type DeliverableKind string
const (
    DeliverablePR     DeliverableKind = "pr"
    DeliverableResult DeliverableKind = "result"
)

type StackStrategy string
const (
    StackStrategyNone       StackStrategy = "none"
    StackStrategyStacked    StackStrategy = "stacked"
    StackStrategyCherryPick StackStrategy = "cherry-pick"
)
```

Extend `autopilot.Entry` (JSON stdin & Go API) and `engineItem` (YAML `.autopilot.yaml` persistence, scope projection, `QueueSnapshotItem`, `StatusItem`, `operator.QueueEntry`):

- `Runner RunnerKind` (`json:"runner,omitempty"`, `yaml:"runner,omitempty"`)
- `Deliverable DeliverableKind` (`json:"deliverable,omitempty"`, `yaml:"deliverable,omitempty"`)
- `NeedsCodeFrom []string` (`json:"needs_code_from,omitempty"`, `yaml:"needs_code_from,omitempty"`)
- `StackStrategy StackStrategy` (`json:"stack_strategy,omitempty"`, `yaml:"stack_strategy,omitempty"`)
- `AutoMerge *bool` (`json:"auto_merge,omitempty"`, `yaml:"auto_merge,omitempty"`)

**Validation & Backwards-Compatible Resolution** (`buildQueue` / `validateEntry` in `queue.go`):

- Parse non-empty `runner`, `deliverable`, and `stack_strategy` via their `Parse*` functions; invalid values return `*InvalidError` (exit 2).
- **Legacy `plain` mapping:**
  - `plain: true` + `runner: ""` → `runner = RunnerPlain`.
  - `plain: true` + `runner: "fab"` → `*InvalidError` (contradictory).
  - `runner == RunnerPlain` with `change != ""` or non-empty `stop_stage` → `*InvalidError`.
  - When `runner == ""` and `!plain`: preserve legacy auto-detection (`fab/` present → `fab`, absent → `plain`).
- **Deliverable default & validation:**
  - Empty `deliverable` defaults to `DeliverablePR` (so legacy `plain: true` maps to `runner: "plain", deliverable: "pr"`).
  - `deliverable == DeliverableResult` with `change != ""` or non-empty `stop_stage` → `*InvalidError`.
- **Legacy `--mode` mapping:**
  - `--mode merge-auto` → default `stack_strategy: StackStrategyNone`, default `auto_merge: true`.
  - `--mode stacked-prs` → default `stack_strategy: StackStrategyStacked`, default `auto_merge: false`.
  - `--mode cherry-pick-ladder` → default `stack_strategy: StackStrategyCherryPick`, default `auto_merge: false`.
  - Explicit `entry.StackStrategy` overrides the mode-derived default; explicit `entry.AutoMerge != nil` overrides the mode-derived default.
  - When reading a legacy `.autopilot.yaml` entry where `AutoMerge == nil`, `effectiveAutoMerge` falls back to `merge_mode == operator.MergeModeMergeAuto`.
- **`needs_code_from` + `stack_strategy` validation:**
  - Every ref in `needs_code_from` must pass `safeBranch(ref) != ""`.
  - `StackStrategyNone` with `len(needs_code_from) > 0` → `*InvalidError`.
  - `StackStrategyStacked` with `len(needs_code_from) > 1` → `*InvalidError` (and conflict with explicit `entry.Base != ""` when `len == 1` → `*InvalidError`).
  - `StackStrategyCherryPick` permits `0..N` refs (when `needs_code_from` is non-empty, applies those 1..N refs onto `base`; when empty, preserves existing `depends_on` cherry-pick behavior for standalone queues).

#### 1.2 `deliverable == "result"` Behavior (`research` / `prototype`)

- **`spawn.go` (`buildPrompt`):** When `deliverable == DeliverableResult` (with non-empty `task`), return `task` verbatim — NEVER wrap in `/fab-new` and NEVER append `"\n\nCommit on this branch, push, and open a draft PR against <prBase>."`.
- **`observe.go` / `gate.go`:** When `deliverable == DeliverableResult`:
  - NEVER call `plainAgentDone` (`gh pr view` / `gh pr checks`).
  - Observe completion from the pane snapshot instead: complete when `f.panesKnown` and the pane is gone (exited) OR its `AgentState` is `"idle"`, `"stopped"`, or `"exited"`. (An unknown/empty or active/working/waiting state keeps it running.)
- **`rules.go` (`needsPRTrack`) / `execute.go` (`recordDone`):** When `deliverable == DeliverableResult`, `needsPRTrack` returns `false` so `trackPR` (`gh pr view`) is NEVER invoked and no `github-pr` ledger item is projected.
- **`planmachine/tick.go`:** For `research`/`prototype` issues, continue marking `Done` when `iss.Result != nil && workerFinished`; if the worker finished (`apItem.Done` or pane gone with `panesKnown`) WITHOUT a `## Result` comment, escalate to `Needs Input` with a clear diagnosis rather than leaving it stuck in `In Progress`.

#### 1.3 `needs_code_from` Ancestry Check & Git Application at Spawn

In `app/backend/internal/autopilot/spawn.go`:

When `needs_code_from` is non-empty on an item:
1. Validate every ref via `safeBranch`.
2. Refresh `origin` refs (`git fetch origin` in `repo`) and filter each ref with `git merge-base --is-ancestor origin/<ref> origin/<base>`:
   - If exit 0 (already an ancestor of `origin/<base>`, i.e., already merged) → skip that ref silently.
   - If `origin/<ref>` does not exist or `merge-base` fails with non-1 exit → escalate cleanly without spawning.
3. Apply surviving refs according to `stack_strategy`:
   - **`StackStrategyStacked`** (enforced `len(needs_code_from) <= 1`):
     - If the single ref survived (not yet merged into `origin/<base>`): set `BaseRef = "origin/" + ref`, `stackedBranch = ref`, and target the PR at `ref` (including `fab status set-base-branch` for `runner: "fab"`).
     - If the single ref was skipped because it is already an ancestor of `origin/<base>`: fall back cleanly to `BaseRef = "origin/" + base` and `stackedBranch = ""`.
   - **`StackStrategyCherryPick`**:
     - `BaseRef = "origin/" + base`.
     - Inside `prepareWorktree` (in the new worktree `wt`): for each surviving ref (pruning any ref already an ancestor of `origin/<base>` or `HEAD`), run `git cherry-pick --no-commit origin/<base>..origin/<ref>` and commit (`operator: cherry-pick <ref> dependency`). On conflict, run `git cherry-pick --abort`, return `&conflictError`, roll back the worktree, and escalate with no tab opened.
4. In `planmachine/tick.go`, when dispatching a `build` issue under `stacked-prs` or `cherry-pick-ladder`, populate `needs_code_from` with the branch refs of direct same-repo `build` blockers currently in `In Review` (resolved from `queueByID[AutopilotItemID(dep)].Branch`, falling back to `PR.FindIssuePR`'s `HeadRef`).

#### 1.4 Operator Merge Rule (`auto_merge` Authority)

- **`internal/autopilot/prtrack.go` (`newPRTrackItem`):** Gate `prTrackThen` (`merge-auto: ready and merge this PR when its required checks are green`) on `effectiveAutoMerge(src)` instead of `modeOf(src) == operator.MergeModeMergeAuto`. When `effectiveAutoMerge(src)` is `false`, project `prWatchThen` (`watch: route conflicts and red checks to the authoring agent; merge only on the user's word`), even if `merge_mode` is `merge-auto`.
- **`internal/operator/brief.go` (`QueueEntry`, `briefQueueEntry`):** Carry `AutoMerge *bool` (and `Deliverable`, `Runner`, `StackStrategy`) on `operator.QueueEntry` populated by `autopilot.QueueEntries`. Render `; auto_merge true` / `; auto_merge false` on the brief's `queue:` line (and in `autopilot status --json`) so Operator runs see merge authority directly.
- **`internal/operator/brief_rules.md`:** Update **Confirmation tiers** and **Merging** rules so unattended auto-merge of green PRs requires `auto_merge: true` on the source queue item (or a `by: user`/`by: chat` note) — explicitly forbidding auto-merge when `auto_merge: false` (e.g., Plan Machine `authority: build` even with `merge_mode: merge-auto`). Update `internal/operator/brief_test.go` and `internal/operator/testdata/brief_golden.md` to match.
- **`internal/planmachine/tick.go`:** When building the `autopilot.Entry` for dispatch, set `autoMerge := policy.Authority == linear.AuthorityDeliver && iss.Kind == linear.KindBuild` and pass `AutoMerge: &autoMerge` explicitly (so `authority: build` always stamps `auto_merge: false`).

---

### 2. Distinct `decision` vs. `gate` Approval & Rejection (`spec-plan-machine.md` § 5.1)

#### 2.1 Backend Core (`internal/planmachine/answer.go`, `blocker.go`)

- Add `RecordReject(ctx, client AnswerClient, projectRef, key, reason string) (*linear.ResultRecord, error)`:
  - Validates non-empty `reason` (reusing `firstContentLine(reason) == ""` → `ErrEmptyAnswer` or dedicated `ErrEmptyReason`).
  - Fetches the issue fresh from Linear (`client.GetIssue`) and validates `checkAnswerable(issue)` (accepts open `gate` and `decision` issues; returns `*NotAnswerableError` → HTTP `409` on AI-owned or already-terminal issues).
  - **Crash-safe write order:**
    1. Post canonical `## Result` comment recording the denial/drop reason first (`postResult` — idempotent via `sameMarkdown`, formatting single-line reasons as `- **Rejected:** <reason>` inside `linear.FormatResultComment`).
    2. Move issue to `linear.StateCanceled` (NEVER `Done`) via `MoveIssue(ctx, client, issue, linear.StateCanceled)`.
  - Downstream dependents are automatically caught by `ComputeFrontier` / `Tick` fail-closed (`ActionFailClosed` → `Needs Input`).
- Add `BlockerReject BlockerAction = "reject"` to `internal/planmachine/blocker.go` and `ParseBlockerAction`:
  - `BlockerGate` cards return `[]BlockerAction{BlockerAnswer, BlockerReject, BlockerChart}` (distinct approve vs. reject actions instead of bare silent cancel).
  - `BlockerDecision` cards keep `[]BlockerAction{BlockerAnswer, BlockerChart}` (decisions can still be dropped via `xk plan reject` CLI / API).

#### 2.2 HTTP Route (`api/plans.go`, `api/router.go`)

- Register `POST /api/plans/{id}/issues/{key}/reject` → `s.handlePlanReject`:
  - Body: `{"reason": "<non-empty text>"}` (`400` if empty or invalid JSON).
  - Serializes under `s.plans.locks.lock("answer:" + g.Project.SlugID)`, calls `planmachine.RecordReject`, invalidates plan cache, wakes bound workspaces with `plan-reject:<KEY>` + kicks background plan tick, and broadcasts `event: plans`.
  - Response (`200 OK`): `{issue, state: "Canceled", result, woke, unreadable}`.
  - Errors: `400` empty reason/bad key, `404` unknown plan/issue, `409` AI-owned or terminal issue, `502` Linear error, `503` no API key.

#### 2.3 CLI Verb (`cmd/xk/plan_clear.go`, `plan_clear_daemon.go`, `plan_clear_sweep.go`, `plan.go`)

- Add `xk plan reject <issue-key> <reason | ->`:
  - Flags: `-L/--server`, `--project`, `--json`.
  - Posts to daemon `POST /api/plans/{id}/issues/{key}/reject` first, falling back to direct `planmachine.RecordReject` + wake markers when no daemon can take the write (matching `answerPlanIssue`).
- Update `xk plan clear` interactive sweep (`plan_clear_sweep.go`):
  - When `c.Allows(planmachine.BlockerReject)`, offer `[d] reject` in `sweepPrompt`, prompt for a non-empty denial reason, and invoke `rejectPlanIssue` (recording `sweepRejected` outcome).

#### 2.4 Clear Queue Frontend UI (`app/frontend/src/api/client.ts`, `app/frontend/src/components/plan-clear-queue/`)

- Add `"reject"` to `BlockerAction` union and `rejectPlanIssue(slug, key, reason)` in `src/api/client.ts`.
- In `drawer.tsx` / `use-sweep.ts`:
  - When a card allows `"reject"` (i.e. `gate` cards), render a **Reject** button alongside **Approve** / **Save & Next** (`gate` cards can label the approve CTA clearly).
  - Clicking **Reject** opens an inline denial-reason prompt (text input + **Keep** / **Confirm Reject** buttons, guarded by `armed` and requiring non-empty reason) that calls `rejectPlanIssue(slug, key, reason)` and advances the sweep cleanly.

---

### 3. Crash-Safe Autopilot-First Dispatch & Orphan Guard (`spec-plan-machine.md` § 4.3)

In `app/backend/internal/planmachine/tick.go` and `cmd/xk/plan_tick.go`:

#### 3.1 Autopilot-First Dispatch Order

Replace the current Linear-first claim sequence in Stage 5 (Dispatch) with the crash-safe Autopilot-first order:

1. Re-read Linear issue (`env.Linear.GetIssue`) to verify it is still `Ready`.
2. For a retry (`retries[iss.Identifier]`): run `env.CheckDead` (escalate on `*autopilot.StuckError`, warn & skip on transient error), then `env.DropDead` to obtain `entry.Leftover`.
3. Assemble the orthogonal `autopilot.Entry` (`id: "plan-<key>"`, `depends_on: []`, `runner`, `deliverable`, `needs_code_from`, `stack_strategy`, `auto_merge`, `leftover`).
4. **Persist locally FIRST:** Call `env.Enqueue(ctx, []autopilot.Entry{entry}, effMode)` — atomic under Autopilot's single-writer pass lock. If `Enqueue` returns an error (including `autopilot.ErrQueueBusy`), abort cleanly with a warning and **do NOT touch Linear** (zero orphaned Linear `In Progress` claims!).
5. **Mirror to Linear SECOND:** Transition Linear issue to `In Progress`, stamp `@rk_win_plan_issue=<KEY>` on the newly opened tab, and post the canonical tab URL comment.
   - If the process crashes or `UpdateIssueState` fails transiently after `Enqueue` succeeded: do NOT roll back the worker; Stage 2's `ActionRepairClaim` detects `Ready` + existing `plan-<key>` on the very next tick and repairs Linear to `In Progress` with zero duplicate spawns.
   - Retire the now-unnecessary `releaseClaim` rollback path (no Linear claim is ever written before `Enqueue` succeeds).

#### 3.2 Orphan `In Progress` Safeguard

In Stage 2 (Reconcile) of `planmachine/tick.go`:

- Track `queueSnapshotKnown` (true iff `env.QueueSnapshot` succeeded), `panesKnown` (true iff `env.LivePanes` succeeded), and add optional `PlanTabs func(ctx context.Context) ([]tmux.PlanIssueWindow, error)` on `planmachine.Env` (wired in `cmd/xk/plan_tick.go` to `tmux.ListPlanIssueWindows(ctx, server)`), tracking `tabsKnown`.
- For any AI-owned issue (`iss.Actor == linear.ActorAI`) whose `CanonicalState == linear.StateInProgress`:
  - After PR verification (for `build` issues: only when `prCheckKnown && pr.State == PRNone`, or when `env.PR == nil` is not blocking):
  - If `queueSnapshotKnown && !hasAP` (no `plan-<key>` entry in `<ws>.autopilot.yaml`) AND `tabsKnown && !hasIssueTab(iss.Identifier)` (no live `@rk_win_plan_issue=<KEY>` tab) AND no open/merged PR:
  - Escalate cleanly to `Needs Input` (`ActionEscalate`) with a concise diagnosis comment (`Escalated by Plan Machine: issue is In Progress with no autopilot item plan-<key>, no live workspace tab, and no open PR. Move to Ready to dispatch or Canceled to drop.`).
- When any of the three probes failed (`!queueSnapshotKnown`, `!tabsKnown`, or PR probe error), skip the orphan guard for that pass and log a warning so transient read failures never false-escalate active work.

---

### 4. Principle #7 — Explainability (`spec-plan-machine.md` §§ 1, 4.3)

#### 4.1 Structured `Explanation` on `linear.ClassifiedIssue`

In `app/backend/internal/linear/frontier.go`:

```go
// Explanation captures Principle #7 (Explainability): why an issue is in its
// current bucket and what concrete condition or action allows it to run next.
type Explanation struct {
    Why       string `json:"why"`
    NextToRun string `json:"next_to_run"`
}
```

Add `Explanation Explanation `json:"explanation"`` to `ClassifiedIssue`. Populate both `Why` and `NextToRun` deterministically for every bucket in `ComputeFrontier`:

| Bucket | `Why` | `NextToRun` |
|---|---|---|
| `AI_READY` | `unblocked <kind> ready for dispatch` | `next plan tick dispatches an AI worker` |
| `AI_RUNNING` | `In Progress — AI worker active` | `build`: `worker opens PR and passes CI / merges`; `research`/`prototype`: `worker records ## Result and finishes` |
| `IN_REVIEW` | `PR open and under review` | `authority=deliver`: `required CI checks pass for auto-merge`; else: `human reviews and merges PR` |
| `WAITING_CAPACITY` *(applied in `planmachine` / `api/plans_view.go`)* | `held by <worker cap / review_cap>` | worker cap: `an active AI worker finishes to free a slot`; review cap: `an open PR is merged/closed below review_cap` |
| `HITL_ACTIONABLE` (canceled blocker) | `fail-closed: blocker <keys> canceled` | `remove canceled dependency edge or cancel this issue` |
| `HITL_ACTIONABLE` (unblocked `decision`) | `unblocked decision awaiting human choice` | `human answers via Clear Queue or xk plan answer` |
| `HITL_ACTIONABLE` (unblocked `gate`) | `unblocked gate awaiting human authorization` | `human approves (xk plan answer) or rejects (xk plan reject)` |
| `HITL_ACTIONABLE` (`Needs Input`) | `needs human input` | `decision`/`gate`: answer or reject; AI: `human resolves blocker and moves to Ready (retry) or Canceled` |
| `HITL_ACTIONABLE` (`authority=explore`) | `authority=explore forbids build dispatch` | `raise project authority to build/deliver or cancel` |
| `BLOCKED` | `blocked by <unmet keys>` | `unmet blockers complete (<keys>)` *(or `reach In Review` for same-repo stacked/cherry-pick builds)* |
| `BACKLOG` | `in Backlog (not scheduled)` | `human promotes issue to Ready` |
| `CONTAINER` | `parent container (tracked via sub-issues)` | `all sub-issues complete` |
| `DONE` | `completed` | `none (terminal)` |
| `CANCELED` | `canceled (fail-closed for dependents)` | `none (terminal)` |

Preserve existing `Reason` string for backwards compatibility.

#### 4.2 Surface Across CLI, HTTP API, and Clear Queue UI

- **`xk plan show` & `xk plan frontier` (`cmd/xk/plan.go`):**
  - `--json` automatically carries `explanation: {why, next_to_run}` on every `ClassifiedIssue`.
  - Human output renders `why` and `next` concisely on open/actionable/blocked/waiting items (e.g., `— <why> (next: <next_to_run>)`).
- **`GET /api/plans/{id}` (`api/plans_view.go`, `internal/planmachine/blocker.go`):**
  - Add `Explanation linear.Explanation `json:"explanation"`` to `planIssueView` and `planmachine.BlockerCard`.
  - Update `classifyPlan` in `api/plans_view.go` so `WAITING_CAPACITY` holds populate both `Reason` and `Explanation` (via a shared helper in `internal/planmachine/capacity.go`).
- **Clear Queue UI (`app/frontend/src/api/client.ts`, `app/frontend/src/components/plan-clear-queue/card-view.tsx`):**
  - Add `Explanation` (`{ why: string; next_to_run: string }`) to `PlanIssue` and `BlockerCard` TypeScript types.
  - Display `Why` and `Next` concisely on Clear Queue cards so the human sees why each card is waiting and what clearing it unlocks/triggers next. (Note: `/plan/$id` is deferred to Phase 4 per `spec-plan-machine.md` § 9, so wiring `GET /api/plans/{id}` now ensures the future `/plan/$id` inspector consumes the exact same schema.)

## Affected Memory

- `hexokit/operator-autopilot`: (modify) Document the orthogonal `autopilot.Entry` / `.autopilot.yaml` fields (`runner`, `deliverable`, `needs_code_from`, `stack_strategy`, `auto_merge`), backwards-compatible mapping for legacy `plain` and `--mode`, `deliverable: "result"` prompt/completion/no-PR-tracking rules, `needs_code_from` `merge-base --is-ancestor` skip and stacked/cherry-pick application, and `auto_merge`-gated PR projection `then`.
- `hexokit/operator-brief`: (modify) Document that unattended PR auto-merge authority in `brief_rules.md` and `QueueEntry` (`queue:` line) keys on `auto_merge: true` (never merging under `auto_merge: false`, such as Plan Machine `authority: build`).
- `hexokit/plan-machine`: (modify) Document Autopilot-first crash-safe dispatch (retiring Linear-first rollback known gap), the orphan `In Progress` safeguard, `RecordReject` (`xk plan reject` / `POST …/reject` / `BlockerReject`), and Principle #7 `Explanation` on `ClassifiedIssue`, `BlockerCard`, `xk plan show`/`frontier`, and `GET /api/plans/{id}`.
- `hexokit/api-and-sockets`: (modify) Add `POST /api/plans/{id}/issues/{key}/reject` and note `explanation` on `GET /api/plans/{id}` issues and clear_queue cards.
- `hexokit/ui/dialogs-and-state`: (modify) Document the Clear Queue drawer's Reject button + denial-reason flow on `gate` cards and the card's `Explanation` (`why` / `next_to_run`) display.

## Impact

- **Go Backend**:
  - `app/backend/internal/autopilot/` — `queue.go`, `enginefile.go`, `spawn.go`, `gate.go`, `observe.go`, `rules.go`, `execute.go`, `prtrack.go`, `step.go`, `repo.go` + unit/integration tests
  - `app/backend/internal/operator/` — `brief.go`, `brief_rules.md`, `brief_test.go`, `testdata/brief_golden.md`
  - `app/backend/internal/linear/` — `frontier.go`, `frontier_test.go`
  - `app/backend/internal/planmachine/` — `tick.go`, `answer.go`, `blocker.go`, `capacity.go`, `types.go` + unit/integration tests
  - `app/backend/api/` — `router.go`, `plans.go`, `plans_view.go`, `plans_test.go`
  - `app/backend/cmd/xk/` — `plan.go`, `plan_tick.go`, `plan_clear.go`, `plan_clear_daemon.go`, `plan_clear_sweep.go`, `operator_autopilot.go` + CLI tests
- **Frontend**:
  - `app/frontend/src/api/client.ts`, `client.plans.test.ts`
  - `app/frontend/src/components/plan-clear-queue/` — `card-view.tsx`, `drawer.tsx`, `use-sweep.ts`, `sweep.ts`, `drawer.test.tsx`, `sweep.test.ts`
- **PR Evidence**:
  - CLI demo at `app/backend/tests/demo/` covering `xk plan show`, `xk plan frontier`, `xk plan reject` output/exit changes
  - Web UI demo at `app/frontend/tests/demo/` covering Clear Queue gate Reject button + Explanation rendering (desktop + mobile)

## Open Questions

None — all requirements are explicitly grounded in `docs/specs/plan-to-plan/spec-plan-machine.md` (§§ 1, 4.3, 5.1, 7.3) and the SHL-15 brief.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Surface `Explanation` on `GET /api/plans/{id}` (`issues[]` and `clear_queue[]`) and the Workspace Clear Queue drawer without creating a new `/plan/$id` route | `spec-plan-machine.md` § 9 explicitly defers the `/plan/$id` DAG route to Phase 4, and Constitution IV forbids adding routes prematurely; wiring `GET /api/plans/{id}` prepares the exact contract for Phase 4 | S:80 R:90 A:95 D:90 |
| 2 | Certain | `RecordReject` and `POST .../reject` accept both open `gate` and `decision` issues (returning `409` for AI-owned/terminal), while Clear Queue UI exposes Reject specifically on `gate` cards via `BlockerReject` | Matches `spec-plan-machine.md` §§ 5.1 & 7.2 (`xk plan reject` denies a gate or drops a decision) and SHL-15's explicit "Clear Queue UI Reject button on `gate` cards" requirement | S:85 R:85 A:85 D:80 |
| 3 | Certain | Store `auto_merge` as `*bool` on `autopilot.Entry` and `engineItem`, resolving nil from `--mode` (`merge-auto` -> true, others -> false) for legacy callers while Plan Machine sets it explicitly from `authority == deliver` | Preserves 100% backwards compatibility with existing `.autopilot.yaml` files and standalone `xk operator autopilot queue --mode` callers while enforcing `auto_merge: false` under `authority: build` | S:85 R:85 A:90 D:85 |
| 4 | Certain | Define closed-set named Go types (`RunnerKind`, `DeliverableKind`, `StackStrategy`) with constants and `Parse*` functions in `internal/autopilot` | Required by `fab/project/code-quality.md` Go backend convention and `exhaustive` lint rules | S:90 R:90 A:95 D:95 |
| 5 | Confident | For `deliverable: "result"`, Autopilot observes completion when the pane exits or reports `idle`/`stopped`/`exited` (never calling `gh pr view`/`trackPR`), and Plan Machine escalates to `Needs Input` if a `research`/`prototype` worker finishes without a `## Result` comment | Prevents `research`/`prototype` items from either triggering false PR escalations or hanging silently in `In Progress` if an agent exits without recording `## Result` | S:75 R:80 A:80 D:75 |
| 6 | Certain | Run `git fetch origin` in `repo` before checking `git merge-base --is-ancestor origin/<ref> origin/<base>` when `needs_code_from` is non-empty | Main checkout's remote-tracking refs can lag behind recently merged PRs; fetching ensures already-merged refs are skipped accurately before `wt create` chooses its base | S:80 R:80 A:85 D:80 |
| 7 | Certain | Gate the orphan `In Progress` safeguard on all three probes succeeding (`queueSnapshotKnown`, `tabsKnown`, and no PR probe error) | Prevents transient tmux, filesystem, or `gh` hiccups from false-escalating live running work to `Needs Input` | S:80 R:85 A:90 D:85 |
| 8 | Certain | Collect Before/After CLI demo transcript and Playwright web demo (desktop + mobile) for PR evidence | Required by Constitution § PR Evidence for changes to `xk plan` CLI output/verbs and Clear Queue web UI | S:85 R:90 A:95 D:90 |

8 assumptions (7 certain, 1 confident, 0 tentative, 0 unresolved).
