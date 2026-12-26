# Plan: Plan Machine Phase 3b — Orthogonal Autopilot Contract, Gate Rejection, Crash-Safe Dispatch & Explainability

**Change**: 261226-vw1l-plan-autopilot-contract-reject-explainability
**Intake**: `intake.md`

## Requirements

### Autopilot: Orthogonal Execution Contract

#### R1: Decoupled Closed-Set Entry & Engine-File Fields
`internal/autopilot` MUST define named Go closed-set types with constants and `Parse*` functions for `RunnerKind` (`"fab"` | `"plain"`), `DeliverableKind` (`"pr"` | `"result"`), and `StackStrategy` (`"none"` | `"stacked"` | `"cherry-pick"`), and MUST add `Runner`, `Deliverable`, `NeedsCodeFrom []string`, `StackStrategy`, and `AutoMerge *bool` to `autopilot.Entry`, `engineItem`, `StatusItem`, `QueueSnapshotItem`, and `operator.QueueEntry`. Legacy `plain: true` and `--mode` callers SHALL map cleanly without breaking existing queues or `.autopilot.yaml` files:
- `plain: true` with empty `runner` maps to `runner: "plain"` and `deliverable: "pr"`; `plain: true` combined with `runner: "fab"` SHALL be rejected as `*InvalidError`.
- `runner: "plain"` or `deliverable: "result"` combined with `change` or non-empty `stop_stage` SHALL be rejected as `*InvalidError`.
- `--mode merge-auto` defaults `stack_strategy: "none"`, `auto_merge: true`; `--mode stacked-prs` defaults `stack_strategy: "stacked"`, `auto_merge: false`; `--mode cherry-pick-ladder` defaults `stack_strategy: "cherry-pick"`, `auto_merge: false`. Explicit `entry.StackStrategy` and `entry.AutoMerge != nil` SHALL override mode defaults.
- Every ref in `needs_code_from` MUST pass `safeBranch`. `stack_strategy: "none"` MUST reject non-empty `needs_code_from`; `stack_strategy: "stacked"` MUST reject `len(needs_code_from) > 1` (and reject `len == 1` when `entry.Base != ""`).

- **GIVEN** a JSON queue entry with `{"id":"r1","repo":"/abs/repo","task":"investigate","runner":"plain","deliverable":"result","stack_strategy":"none","auto_merge":false}`
- **WHEN** `autopilot.Enqueue` validates and persists the entry under `--mode merge-auto`
- **THEN** `.autopilot.yaml` stores `runner: plain`, `deliverable: result`, `stack_strategy: none`, `auto_merge: false`
- **AND** explicit `auto_merge: false` is NOT overwritten by `--mode merge-auto`

- **GIVEN** a JSON queue entry with `stack_strategy: "stacked"` and two `needs_code_from` refs `["feat-a", "feat-b"]`
- **WHEN** `autopilot.Enqueue` validates the entry
- **THEN** it returns `*InvalidError` before writing `.autopilot.yaml`

#### R2: `deliverable: "result"` Execution (No PR Prompt or PR Tracking)
When an autopilot item has `deliverable == DeliverableResult`:
- `buildPrompt` (`internal/autopilot/spawn.go`) MUST return `task` verbatim without wrapping in `/fab-new` and MUST NOT append `"Commit on this branch, push, and open a draft PR against ..."`.
- `observeCompletion` (`internal/autopilot/observe.go`) MUST NOT call `plainAgentDone` (`gh pr view` / `gh pr checks`); instead it MUST mark the item completed when `panesKnown` is true and either the pane is gone or its `AgentState` is `"idle"`, `"stopped"`, or `"exited"`.
- `needsPRTrack` (`internal/autopilot/rules.go`) MUST return `false` so `recordDone` NEVER calls `trackPR` (`gh pr view`) or projects a `github-pr` ledger item.

- **GIVEN** a queued item in a fab-enabled repo with `runner: "plain"`, `deliverable: "result"`, and `task: "Research option A vs B"`
- **WHEN** Autopilot spawns the worker and later observes its pane idle or exited
- **THEN** the spawned prompt equals `"Research option A vs B"` with no draft-PR suffix
- **AND** `step` marks `done_at` without invoking `gh pr view` or escalating `"no pull requests found"`

#### R3: `needs_code_from` Ancestry Skip, Stacking & Cherry-Pick
When an autopilot item has non-empty `needs_code_from`:
- At spawn (`internal/autopilot/spawn.go`), Autopilot MUST fetch `origin` (`git fetch origin` in `repo`) and check each ref with `git merge-base --is-ancestor origin/<ref> origin/<base>`. Any ref that is already an ancestor of `origin/<base>` MUST be skipped.
- Under `StackStrategyStacked` (`len <= 1`): if the single ref survived, Autopilot MUST branch from `origin/<ref>` (`BaseRef = "origin/" + ref`) and target PR instructions / `fab status set-base-branch` at `<ref>`; if skipped because already merged, it MUST fall back to `origin/<base>`.
- Under `StackStrategyCherryPick`: Autopilot MUST cut the worktree from `origin/<base>` and in `prepareWorktree` cherry-pick each surviving ref's commits (`git cherry-pick --no-commit origin/<base>..origin/<ref>`, skipping any ref already an ancestor of `origin/<base>` or `HEAD`) and commit with `"operator: cherry-pick <ref> dependency"`, running `git cherry-pick --abort` and rolling back on conflict.

- **GIVEN** a real temp git repo where `origin/feat-a` has commits not yet in `origin/main` and `origin/feat-merged` is already an ancestor of `origin/main`
- **WHEN** Autopilot spawns a `stacked` item with `needs_code_from: ["feat-merged"]`
- **THEN** `feat-merged` is skipped and the worktree cuts from `origin/main`
- **WHEN** Autopilot spawns a `stacked` item with `needs_code_from: ["feat-a"]`
- **THEN** the worktree cuts from `origin/feat-a` and its PR target base is `feat-a`
- **WHEN** Autopilot spawns a `cherry-pick` item with `needs_code_from: ["feat-a", "feat-b"]`
- **THEN** both branches' commits are cherry-picked onto `origin/main` in order

#### R4: `auto_merge`-Gated PR Projection and Operator Merge Rules
`internal/autopilot/prtrack.go` (`newPRTrackItem`) MUST project `prTrackThen` (`merge-auto: ready and merge this PR when its required checks are green`) ONLY when `effectiveAutoMerge(src)` is `true`, and MUST project `prWatchThen` (`watch: route conflicts and red checks to the authoring agent; merge only on the user's word`) when `false` — regardless of `merge_mode`. `internal/operator/brief.go` (`QueueEntry`, `briefQueueEntry`) MUST render `auto_merge` on the `queue:` line, and `internal/operator/brief_rules.md` MUST permit unattended PR auto-merge ONLY when `auto_merge` is `true` (or a `by: user`/`by: chat` note authorizes it), forbidding auto-merge when `auto_merge` is `false` (such as under `authority: build`).

- **GIVEN** a done queue item queued with `--mode merge-auto` and explicit `auto_merge: false` (e.g. Plan Machine under `authority: build`) whose PR #42 is OPEN
- **WHEN** `autopilot.Step` runs Q1 PR projection
- **THEN** the projected `pr-42` ledger item carries `then: watch: route conflicts and red checks to the authoring agent; merge only on the user's word`
- **AND** `operator.RenderBrief` shows `auto_merge false` on the queue line and `brief_rules.md` forbids merging without user word

### Plan Machine: Gate & Decision Rejection

#### R5: Canonical Gate/Decision Rejection (Core, HTTP API, CLI, Clear Queue UI)
- `planmachine.RecordReject` (`internal/planmachine/answer.go`) MUST validate a non-empty denial/drop reason, fetch the issue fresh from Linear, verify it is an open `gate` or `decision` (returning `*NotAnswerableError` on AI-owned or terminal issues), write the canonical `## Result` comment first (idempotent via `sameMarkdown`), and then transition the issue to `Canceled` (NEVER `Done`).
- `POST /api/plans/{id}/issues/{key}/reject` (`api/plans.go`, `api/router.go`) MUST accept `{"reason": "..."}` (`400` if empty), run `RecordReject` under the per-plan lock, invalidate the cache, wake bound workspaces (`plan-reject:<KEY>`) + kick background ticks, emit `event: plans`, and return `200` with `{issue, state: "Canceled", result, woke, unreadable}` (`409` on `*NotAnswerableError`).
- `xk plan reject <issue-key> <reason | ->` (`cmd/xk/plan_clear.go`, `plan_clear_daemon.go`, `plan.go`) MUST submit to the daemon route first and fall back to direct `planmachine.RecordReject` when no daemon can take the write.
- `BlockerAction` (`internal/planmachine/blocker.go`) MUST add `BlockerReject = "reject"` to `ParseBlockerAction` and include `BlockerReject` in `BlockerGate` card actions. `xk plan clear` (`cmd/xk/plan_clear_sweep.go`) MUST support `[d] reject` on cards allowing `BlockerReject`, and the Workspace Clear Queue UI (`app/frontend/src/components/plan-clear-queue/`) MUST render a **Reject** button with an inline denial-reason prompt on `gate` cards calling `POST /api/plans/{id}/issues/{key}/reject`.

- **GIVEN** an open `gate` issue `SHL-20` blocking a `Ready` `build` issue `SHL-21`
- **WHEN** a human runs `xk plan reject SHL-20 "Scope exceeds Q1 budget"` (or clicks Reject in the Clear Queue UI)
- **THEN** Linear receives a `## Result` comment recording the denial reason BEFORE the state transitions to `Canceled`
- **AND** on the next `planmachine.Tick`, `SHL-21` is moved fail-closed to `Needs Input` (`ActionFailClosed`)
- **AND** attempting to reject a `build` issue or an already-`Done` gate returns `409` with no Linear writes

### Plan Machine: Crash-Safe Dispatch & Orphan Safeguard

#### R6: Crash-Safe Autopilot-First Dispatch
In `internal/planmachine/tick.go`, Stage 5 (Dispatch) MUST assemble the orthogonal `autopilot.Entry` (`id: "plan-<key>"`, `depends_on: []`, `runner`, `deliverable`, `needs_code_from`, `stack_strategy`, `auto_merge: policy.Authority == AuthorityDeliver && iss.Kind == KindBuild`, plus `Leftover` on retry) and call `env.Enqueue` FIRST (persisting `plan-<key>` atomically in `<ws>.autopilot.yaml` under Autopilot's single-writer pass lock). ONLY after `env.Enqueue` succeeds SHALL `Tick` transition the Linear issue to `In Progress`, stamp `@rk_win_plan_issue`, and post the tab URL comment.
- If `env.Enqueue` fails (including `autopilot.ErrQueueBusy`), Linear MUST NOT be modified.
- If the process crashes or `UpdateIssueState` fails after `env.Enqueue` succeeds, the next `Tick`'s Stage 2 `ActionRepairClaim` MUST mirror Linear to `In Progress` without re-enqueueing or spawning a duplicate worker.
- For `build` issues dispatched under `stacked-prs` or `cherry-pick-ladder`, `Tick` SHALL populate `needs_code_from` from direct same-repo `build` blockers currently in `In Review` (using `queueByID[AutopilotItemID(dep)].Branch`, falling back to `PR.FindIssuePR`'s `HeadRef`).

- **GIVEN** a `Ready` `build` issue `SHL-30` under `authority: build` and `merge_mode: merge-auto`
- **WHEN** `env.Enqueue` returns `autopilot.ErrQueueBusy`
- **THEN** `SHL-30` remains `Ready` in Linear and `UpdateIssueState` is never called
- **WHEN** `env.Enqueue` persists `plan-shl-30` with `auto_merge: false` and `UpdateIssueState` fails transiently
- **THEN** the next `Tick` observes `SHL-30` (`Ready`) + `plan-shl-30` in `QueueSnapshot` and runs `ActionRepairClaim` to set Linear `In Progress` without calling `Enqueue` a second time

#### R7: Orphan `In Progress` Safeguard & Missing-Result Escalation
In `internal/planmachine/tick.go`, Stage 2 (Reconcile) MUST guard against orphaned AI work:
- Add optional `PlanTabs func(ctx context.Context) ([]tmux.PlanIssueWindow, error)` to `planmachine.Env` (wired in `cmd/xk/plan_tick.go` to `tmux.ListPlanIssueWindows`).
- When an AI-owned issue (`build`/`research`/`prototype`) is `In Progress` in Linear, has NO `plan-<key>` entry in `QueueSnapshot` (`queueSnapshotKnown`), has NO live `@rk_win_plan_issue=<KEY>` tab (`tabsKnown`), and (for `build`) has NO open/merged PR (`prProbeKnown && pr.State == PRNone`), `Tick` MUST escalate it to `Needs Input` (`ActionEscalate`) with a diagnosis comment explaining the orphan state.
- When any of those three probes failed with an error, `Tick` MUST log a warning and MUST NOT false-escalate.
- When a `research` or `prototype` worker finishes (`apItem.Done` or pane gone with `panesKnown`) WITHOUT recording a `## Result` comment, `Tick` MUST escalate it to `Needs Input` instead of leaving it stranded in `In Progress`.

- **GIVEN** an AI `build` issue `SHL-40` in `In Progress` with `QueueSnapshot` returning empty, `PlanTabs` returning empty, and `PR.FindIssuePR` returning `PRNone`
- **WHEN** `planmachine.Tick` runs
- **THEN** `SHL-40` is escalated to `Needs Input` with a comment noting no `plan-shl-40` autopilot item, no live workspace tab, and no open PR
- **GIVEN** the same issue when `PlanTabs` returns an error
- **THEN** `Tick` emits a warning and leaves `SHL-40` in `In Progress`

### Plan Machine: Principle #7 — Explainability

#### R8: Structured `Explanation` Across Frontier, CLI, API & Clear Queue UI
- `internal/linear/frontier.go` MUST define `type Explanation struct { Why string `json:"why"`; NextToRun string `json:"next_to_run"` }` and attach `Explanation Explanation `json:"explanation"`` to `ClassifiedIssue`. `ComputeFrontier` MUST populate non-empty `Why` and `NextToRun` for every bucket (`AI_READY`, `AI_RUNNING`, `IN_REVIEW`, `HITL_ACTIONABLE`, `BLOCKED`, `BACKLOG`, `CONTAINER`, `DONE`, `CANCELED`) while keeping `Reason` intact for backwards compatibility.
- `internal/planmachine/capacity.go` and `api/plans_view.go` MUST update `Explanation` when `WAITING_CAPACITY` holds an `AI_READY` issue (naming worker cap or review cap in `Why` and what frees capacity in `NextToRun`).
- `GET /api/plans/{id}` (`planIssueView` and `planmachine.BlockerCard`) MUST include `explanation: {why, next_to_run}`.
- `xk plan show` and `xk plan frontier` (`cmd/xk/plan.go`) MUST include `Explanation` in `--json` output and render `why` / `next` concisely in human output.
- The Workspace Clear Queue UI (`app/frontend/src/api/client.ts`, `card-view.tsx`) MUST display `explanation.why` and `explanation.next_to_run` on blocker cards.

- **GIVEN** a plan graph containing issues in `AI_READY`, `AI_RUNNING`, `IN_REVIEW`, `WAITING_CAPACITY`, `HITL_ACTIONABLE`, `BLOCKED`, `BACKLOG`, `CONTAINER`, `DONE`, and `CANCELED`
- **WHEN** `linear.ComputeFrontier`, `GET /api/plans/{id}`, `xk plan show`, and `xk plan frontier` evaluate the plan
- **THEN** every classified issue carries non-empty `explanation.why` and `explanation.next_to_run`
- **AND** Clear Queue cards render the explanation visibly

### Verification & PR Evidence

#### R9: Demo Inputs for CLI and Web UI PR Evidence
Add/update committed demo inputs under `app/backend/tests/demo/` and `app/frontend/tests/demo/` so `just demo` can produce Before/After CLI transcripts (for `xk plan show`, `xk plan frontier`, `xk plan reject`) and desktop+mobile Playwright web recordings (for Clear Queue gate Reject button + Explanation rendering) per Constitution § PR Evidence.

- **GIVEN** the updated CLI and frontend build
- **WHEN** `just demo` runs the new CLI and web demo specs
- **THEN** both complete cleanly on the isolated rig without touching live `xk serve` or real Linear

### Design Decisions

#### Explicit `auto_merge *bool` over `merge_mode` inference
**Decision**: Store `auto_merge` as `*bool` on `autopilot.Entry` and `engineItem`, resolving `nil` from `--mode` (`merge-auto` → `true`, others → `false`) for legacy callers while Plan Machine sets `auto_merge` explicitly from `authority == deliver`.
**Why**: Preserves full backwards compatibility with standalone `xk operator autopilot queue --mode` and pre-existing `.autopilot.yaml` files while preventing unauthorized auto-merges under `authority: build` + `merge_mode: merge-auto`.
**Rejected**: Changing `merge_mode` semantics globally (breaks standalone `--mode merge-auto` users) or using a non-pointer `bool` (cannot distinguish omitted vs. explicit `false` during `--mode merge-auto` resolution).
*Introduced by*: 261226-vw1l-plan-autopilot-contract-reject-explainability

#### Autopilot-first local persist before Linear `In Progress`
**Decision**: Persist `plan-<key>` atomically into `<ws>.autopilot.yaml` via `Enqueue` before calling Linear `UpdateIssueState(In Progress)`, retiring `releaseClaim`.
**Why**: Local persist under Autopilot's single-writer pass lock is atomic and idempotent; a crash between local persist and Linear write is self-healed on the next tick by `ActionRepairClaim` with zero duplicate spawns, eliminating the stranded-claim window when `Enqueue` or rollback fails.
**Rejected**: Keeping Linear-first claim with retry-loop rollback (still leaves stranded `In Progress` issues when the process dies or Linear is briefly unreachable during rollback).
*Introduced by*: 261226-vw1l-plan-autopilot-contract-reject-explainability

## Tasks

### Phase 1: Autopilot Orthogonal Contract & Operator Merge Rules

- [x] T001 Define closed-set types (`RunnerKind`, `DeliverableKind`, `StackStrategy` with `Parse*`), add decoupled fields (`Runner`, `Deliverable`, `NeedsCodeFrom`, `StackStrategy`, `AutoMerge *bool`) to `Entry`, `engineItem`, `QueueSnapshotItem`, `StatusItem`, and `operator.QueueEntry`, and implement backwards-compatible validation/mapping for legacy `plain` and `--mode` in `app/backend/internal/autopilot/queue.go`, `enginefile.go`, `step.go`, and `app/backend/internal/operator/brief.go` <!-- R1 -->
- [x] T002 Implement `deliverable == "result"` handling (verbatim prompt without draft-PR suffix, pane exit/idle completion without `plainAgentDone`, skip `trackPR` via `needsPRTrack`) in `app/backend/internal/autopilot/spawn.go`, `observe.go`, `gate.go`, `rules.go`, and `execute.go` with unit tests <!-- R2 --> <!-- rework: exclude DeliverableResult predecessor from mergeAutoBarrier and depPRExists in gate.go/status.go -->
- [x] T003 Implement `needs_code_from` (`git fetch origin` + `git merge-base --is-ancestor origin/<ref> origin/<base>` skip, `stacked` single-ref base/PR target with merged fallback, `cherry-pick` 1..N refs onto `base` in `prepareWorktree` with conflict abort) in `app/backend/internal/autopilot/spawn.go` and `repo.go` with real-git integration tests in `app/backend/internal/autopilot/spawn_test.go` and `queue_test.go` <!-- R3 -->
- [x] T004 Gate PR projection `then` on `effectiveAutoMerge` in `app/backend/internal/autopilot/prtrack.go`, render `auto_merge` in `app/backend/internal/operator/brief.go`, update `app/backend/internal/operator/brief_rules.md`, and update tests/golden files (`prtrack_test.go`, `brief_test.go`, `testdata/brief_golden.md`) <!-- R4 -->

### Phase 2: Explainability & Gate Rejection (Backend Core, API, CLI)

- [x] T005 [P] Add `Explanation { Why, NextToRun }` to `linear.ClassifiedIssue` across all buckets in `app/backend/internal/linear/frontier.go` (+ `frontier_test.go`), add capacity-hold explanation helper in `app/backend/internal/planmachine/capacity.go`, wire into `planmachine.BlockerCard` (`blocker.go`), `GET /api/plans/{id}` (`app/backend/api/plans_view.go`), and render in `xk plan show` / `xk plan frontier` (`app/backend/cmd/xk/plan.go`, `plan_test.go`) <!-- R8 -->
- [x] T006 Implement `planmachine.RecordReject` and `BlockerReject` in `app/backend/internal/planmachine/answer.go` and `blocker.go` (+ `answer_test.go`, `blocker_test.go`), add `POST /api/plans/{id}/issues/{key}/reject` in `app/backend/api/router.go` and `plans.go` (+ `plans_test.go`), and add `xk plan reject` + `[d] reject` sweep action in `app/backend/cmd/xk/plan.go`, `plan_clear.go`, `plan_clear_daemon.go`, `plan_clear_sweep.go` (+ `plan_clear_test.go`, `plan_clear_sweep_test.go`) <!-- R5 --> <!-- rework: handlePlanReject must lock "content:" + g.Project.SlugID (shared with handlePlanAnswer and handlePlanPolicy) -->

### Phase 3: Crash-Safe Dispatch, Orphan Guard & Frontend Clear Queue

- [x] T007 Refactor `planmachine.Tick` (`app/backend/internal/planmachine/tick.go`, `cmd/xk/plan_tick.go`) to dispatch with orthogonal `autopilot.Entry` fields (`runner`, `deliverable`, `needs_code_from`, `stack_strategy`, `auto_merge: authority == deliver && kind == build`) in crash-safe Autopilot-first order (retiring `releaseClaim`), add `PlanTabs` orphan `In Progress` safeguard, escalate `research`/`prototype` workers finishing without `## Result`, and add comprehensive tests in `tick_test.go` and `tick_retry_test.go` <!-- R6, R7 --> <!-- rework: fix resultWorkerDone false-escalating Pane == "" via workerIdleOrGone, add unspawned research test, and fall back stacked-prs diamond DAG (>1 needs_code_from) to cherry-pick -->
- [x] T008 [P] Update frontend Clear Queue API client and components (`app/frontend/src/api/client.ts`, `client.plans.test.ts`, `app/frontend/src/components/plan-clear-queue/card-view.tsx`, `drawer.tsx`, `use-sweep.ts`, `sweep.ts`, `drawer.test.tsx`, `sweep.test.ts`) to expose `rejectPlanIssue` + Reject button with denial-reason prompt on `gate` cards and render `Explanation` (`why` / `next_to_run`) on cards <!-- R5, R8 -->

### Phase 4: Demo Specs & Full Verification

- [x] T009 Add CLI demo (`app/backend/tests/demo/plan-reject-explain.demo` + fixture support if needed) and Playwright web UI demo (`app/frontend/tests/demo/plan-clear-queue-reject.demo.ts`, with Test Intent Comments per Constitution), and verify backend tests (`just test-backend`), lint (`just lint`), and frontend tests (`just test-frontend`) pass cleanly <!-- R9 -->

## Execution Order

- T001 blocks T002, T003, T004, T007
- T005 and T006 can run in parallel after or alongside T001–T004
- T007 depends on T001, T002, T003, T004, T006
- T008 depends on T005, T006 (for exact wire shape of `Explanation` and `/reject`)
- T009 runs last after all backend and frontend tasks are complete

## Acceptance

### Functional Completeness

- [x] A-001 R1: `RunnerKind`, `DeliverableKind`, `StackStrategy` closed-set types with `Parse*` and `NeedsCodeFrom`, `AutoMerge *bool` exist on `autopilot.Entry`, `engineItem`, `StatusItem`, `QueueSnapshotItem`, and `operator.QueueEntry`, with backwards-compatible mapping for legacy `plain` and `--mode`
- [x] A-002 R2: `deliverable: "result"` spawns with verbatim task prompt (no `/fab-new`, no draft-PR suffix), completes on pane exit/idle without calling `plainAgentDone`, and skips `trackPR`
- [x] A-003 R3: `needs_code_from` fetches `origin`, skips already-merged refs via `git merge-base --is-ancestor`, stacks from single ref (`len <= 1`, falling back to `base` if merged), and cherry-picks 1..N refs onto `base` with abort/rollback on conflict
- [x] A-004 R4: `prtrack.go` gates `prTrackThen` strictly on `effectiveAutoMerge`, `brief.go` renders `auto_merge` on the `queue:` line, and `brief_rules.md` forbids unattended auto-merge when `auto_merge` is `false` (including under `authority: build`)
- [x] A-005 R5: `planmachine.RecordReject`, `POST /api/plans/{id}/issues/{key}/reject`, `xk plan reject <KEY> "<reason>"`, `BlockerReject`, `xk plan clear` `[d] reject`, and Clear Queue UI Reject button on `gate` cards write `## Result` before marking `Canceled` (never `Done`) and trigger fail-closed on dependents
- [x] A-006 R6: `planmachine.Tick` persists `plan-<key>` via `Enqueue` before calling Linear `UpdateIssueState(In Progress)`, passes orthogonal `Entry` fields (`auto_merge: false` under `authority: build`), leaves Linear untouched on `Enqueue` failure, and repairs crash-interrupted claims via `ActionRepairClaim` without duplicate spawns
- [x] A-007 R7: `planmachine.Tick` escalates orphaned AI `In Progress` issues (no `plan-<key>`, no live `@rk_win_plan_issue` tab, no open PR) to `Needs Input` when all probes succeed, never false-escalates on probe errors, and escalates `research`/`prototype` workers finishing without `## Result`
- [x] A-008 R8: `linear.ClassifiedIssue` carries `Explanation { Why, NextToRun }` populated for every bucket (including `WAITING_CAPACITY`), exposed on `GET /api/plans/{id}` (`issues[]` and `clear_queue[]`), rendered in `xk plan show` and `xk plan frontier`, and displayed in Clear Queue cards
- [x] A-009 R9: Committed CLI demo and web UI demo specs exist and pass on the isolated rig

### Behavioral Correctness

- [x] A-010 R1: Standalone `xk operator autopilot queue` with legacy `plain: true` and `--mode merge-auto|stacked-prs|cherry-pick-ladder` retains existing behavior and existing tests pass
- [x] A-011 R4: A Plan Machine `build` issue under `authority: build` + `merge_mode: merge-auto` enqueues `auto_merge: false` and projects a `watch:` PR ledger item (never `merge-auto:`)
- [x] A-012 R5: Rejecting a `gate` transitions it to `Canceled` (never `Done`) with a `## Result` comment, and the subsequent `Tick` moves its dependent to `Needs Input` (`ActionFailClosed`)

### Scenario Coverage

- [x] A-013 R2: Unit/integration test proves `deliverable: "result"` emits no draft-PR prompt suffix and makes zero `gh pr view` calls across spawn, observe, and recordDone
- [x] A-014 R3: Real-git integration tests cover `needs_code_from` stacked branch, `is-ancestor` skip when already merged, multi-ref cherry-pick, and cherry-pick conflict rollback
- [x] A-015 R6: Unit tests cover Autopilot-first crash recovery (`Enqueue` succeeds, Linear fails → next tick repairs claim with 0 extra enqueues) and `ErrQueueBusy` leaving Linear untouched
- [x] A-016 R7: Unit tests cover orphan `In Progress` escalation when all 3 probes are negative and non-escalation when any probe errors

### Edge Cases & Error Handling

- [x] A-017 R1: Invalid `runner`, `deliverable`, `stack_strategy`, contradictory `plain: true` + `runner: "fab"`, unsafe `needs_code_from` branch ref, `stacked` with >1 ref, or `none` with >=1 ref are rejected with `*InvalidError` before any file write
- [x] A-018 R5: `POST .../reject` returns `400` on empty reason and `409` on AI-owned or already-terminal issues without writing comments or changing Linear state

### Code Quality

- [x] A-019 Pattern consistency: New Go closed sets use named types with `Parse*` and pass `exhaustive` (`just lint`); no raw conversions outside defining packages; no `exec.Command` without context/timeout or shell strings
- [x] A-020 No unnecessary duplication: Reuses existing `safeBranch`, `isAncestor`, `postResult`, `MoveIssue`, `keyedLocks`, `wakeBoundWorkspaces`, and `Control`/`INPUT_COARSE`/`INPUT_FOCUS` frontend primitives
- [x] A-021 Frontend type safety & test intent: Type narrowing over `as` casts; Playwright demo spec carries JSDoc **Proves:** and **Steps:** intent comments per Constitution

### Security

- [x] A-022 R3: Every `needs_code_from` ref passes `safeBranch` (rejecting leading `-`, `..`, control chars, spaces) before reaching `git` argv slices

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality and already removed the retired `releaseClaim` rollback helper without making other existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Format single-line `RecordReject` reasons as `- **Rejected:** <reason>` inside `linear.FormatResultComment` (preserving multiline Markdown verbatim, mirroring `textAnswer`) | Keeps `## Result` formatting uniform between `answer` and `reject` and idempotent via `sameMarkdown` on retry | S:85 R:90 A:90 D:85 |
| 2 | Certain | Keep `BlockerGate` actions as `[BlockerAnswer, BlockerReject, BlockerChart]` (replacing bare silent `BlockerCancel`) while keeping `BlockerCancel` for `BlockerStuckAgent`, `BlockerCanceledEdge`, and `BlockerScopeException` | Every gate denial must carry a `## Result` denial reason per `spec-plan-machine.md` § 5.1; silent cancel without a reason is inappropriate for a gate | S:85 R:85 A:90 D:85 |
| 3 | Confident | Populate `needs_code_from` in `planmachine/tick.go` only for direct same-repo `build` blockers currently in `In Review` (using Autopilot snapshot branch, falling back to `PR.FindIssuePR`'s `HeadRef`) | `Done` blockers are already merged into `base`; only `In Review` same-repo blockers carry unmerged commits under `stacked-prs` or `cherry-pick-ladder` | S:80 R:85 A:85 D:80 |
| 4 | Certain | Render `auto_merge` explicitly on `briefQueueEntry` (`auto_merge true` / `auto_merge false`) and update `internal/operator/testdata/brief_golden.md` | Gives Operator runs an unambiguous, deterministic signal for PR merge authority in the rendered brief | S:85 R:90 A:90 D:90 |

4 assumptions (3 certain, 1 confident, 0 tentative).
