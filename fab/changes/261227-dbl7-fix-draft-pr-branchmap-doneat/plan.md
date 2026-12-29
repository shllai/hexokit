# Plan: Fix Stale BranchMap Race, Premature DoneAt, and Draft PR Auto-Ready

**Change**: 261227-dbl7-fix-draft-pr-branchmap-doneat
**Intake**: `intake.md`

## Requirements

### Operator State & Autopilot: Live BranchMap Refresh and PR URL Preservation

#### R1: Live `BranchMap`, `Attempt.Branch`, and Watch `scope.branch` Refresh
`operator.Check` SHALL query `git branch --show-current` for every live pane attempt and live pane watch carrying a non-empty `Change`, `Cwd`, and `Repo` (deduplicated per `Cwd`, lock-free in Phase 1) even when `st.BranchMap[row.Change]` already exists. When a non-empty branch is observed, `diffAttemptPane` and `joinWatchPane` MUST update `st.BranchMap[row.Change]` whenever the entry is missing or any field (`Branch`, `Repo`, `Workspace`, `PRURL`) differs, MUST update `Attempt.Branch` (or `Watch.Scope["branch"]`) when the observed branch differs, and MUST record/preserve any PR URL derived from `.status.yaml` `prs:` (`fabstatus.State.PRURL`) on `BranchMapEntry.PRURL`.

- **GIVEN** a live pane attempt for `SHL-98` starts in worktree `plan-shl-98` where `/fab-new` created change `261227-ccfm-fix` before `/git-branch` switched branches, so an initial `Check` tick recorded `BranchMap["261227-ccfm-fix"].Branch == "plan-shl-98"` and `Attempt.Branch == "plan-shl-98"`
- **WHEN** the worktree switches to branch `261227-ccfm-fix` (and `.status.yaml` records `prs: [https://github.com/shllai/hexokit/pull/1553]`) and a subsequent `Check` tick runs
- **THEN** `st.BranchMap["261227-ccfm-fix"].Branch` and `Attempt.Branch` both update to `"261227-ccfm-fix"`
- **AND** `st.BranchMap["261227-ccfm-fix"].PRURL` records `"https://github.com/shllai/hexokit/pull/1553"` and is preserved across later ticks even if `row.PRURL` is temporarily empty

#### R2: PR Discovery Fallback to Recorded `.status.yaml` PR URL
When `autopilot.trackPR` queries GitHub by `itemBranch(st, a)` and receives no PR found, it SHOULD fall back to `st.BranchMap[a.Change].PRURL` (when non-empty) so a PR recorded in `.status.yaml` can still be discovered and tracked inline on `Attempt.PR`.

- **GIVEN** a finished attempt whose `BranchMap[a.Change].PRURL` is `"https://github.com/shllai/hexokit/pull/1553"` and whose branch lookup returns no PR found
- **WHEN** `autopilot.Step` runs `trackPR`
- **THEN** `trackPR` looks up the PR by its recorded URL and populates inline `Attempt.PR`

### Operator State & Autopilot: Deferred `DoneAt` for Auto-Merge PR Attempts

#### R3: Defer `DoneAt` Until PR Terminal for `deliverable: pr` + `auto_merge: true`
For an `Attempt` where `EffectiveDeliverable() == DeliverablePR`, `EffectiveAutoMerge() == true`, `StopStage` is empty or `"ship"`, and `Attempt.PR` is nil or non-terminal (`PR.Terminal == ""`), `operator.Check` and `autopilot.recordDone` MUST NOT stamp `Attempt.DoneAt` merely because fab `ship: done` fired. Non-auto-merge attempts (`auto_merge: false`, `cherry-pick-ladder`, `stacked-prs`), `deliverable: result` attempts, and early `stop_stage` attempts (`intake`/`apply`/`review`/`hydrate`) MUST keep existing built-in completion behavior unchanged.

- **GIVEN** a live pane attempt with `deliverable: pr`, `auto_merge: true`, `merge_mode: merge-auto`, and no early `stop_stage`
- **WHEN** the pane reaches `stage: ship`, `display_state: done` while no terminal PR is recorded
- **THEN** `operator.Check` advances `Attempt.Stage` to `"ship"` (emitting `stage_advance`) without setting `Attempt.DoneAt` or emitting `done`
- **AND** `autopilot.Step` attaches inline `Attempt.PR` (`ActPRTracked`) while keeping `Attempt.DoneAt == nil` when the PR is `OPEN` (draft or ready), and stamps `Attempt.DoneAt` immediately if the PR is already `MERGED` or `CLOSED`

#### R4: Inline PR Probing and Completion Lifecycle While `DoneAt` Is Deferred
`operator.Check` MUST probe inline open `Attempt.PR` records on unpaused attempts even while `Attempt.DoneAt` is deferred (`!a.IsDone()`), and MUST stamp `Attempt.DoneAt` when the PR transitions to a terminal state (`MERGED` or `CLOSED`) so `condPRDone` (`DeltaDone`) fires. Once `Attempt.PR != nil`, `autopilot.attemptDone` MUST classify the attempt as `QueueDone` (preventing spurious respawn if the pane closes) and `livePaneAttempt` MUST stop emitting pane-death/exit/idle alerts once `a.PR != nil && a.Stage == "ship"`.

- **GIVEN** an unpaused `auto_merge: true` attempt with `DoneAt == nil`, `Stage: "ship"`, and an open inline `Attempt.PR` (`Number: 1553`, `RepoNWO: "shllai/hexokit"`)
- **WHEN** `operator.Check` runs a due PR probe returning `OPEN` + `isDraft: true`
- **THEN** `operator.Check` emits a `changed` PR delta without requiring `DoneAt != nil`, and does not emit `pane_death` if the worker pane closed
- **AND** when a subsequent probe returns `state: "MERGED"`, `operator.Check` sets `Attempt.PR.Terminal = "merged"`, stamps `Attempt.DoneAt`, and emits `changed` + `done` (`condPRDone`)

### Plan Machine: Auto-Ready Completed Green Draft PRs

#### R5: Auto-Ready Completed Green Draft PRs Under `authority: deliver` with Fail-Closed Guards
`planmachine.PRProbe` SHALL expose `ReadyPR(ctx context.Context, repoDir string, prNumber int) error`, implemented on `GHPRProbe` via `exec.CommandContext` with explicit argv `["gh", "pr", "ready", "<number>"]` and bounded timeout. During `Tick` `PROpen` reconciliation (strictly after the wrong-base escalation guard), if `pr.IsDraft` is `true`, `Tick` SHALL un-draft via `ReadyPR` and then `MergePR` ONLY when ALL of the following hold:
1. `policy.Authority == linear.AuthorityDeliver`, `pr.ChecksGreen == true`, and mode/base eligibility holds (`merge-auto` with `policy.BaseBranch == ""` or `pr.BaseRefName == policy.BaseBranch`; or `integration-branch` with `policy.BaseBranch != ""` and `pr.BaseRefName == policy.BaseBranch`, fail-closed on empty `pr.BaseRefName` when `policy.BaseBranch != ""`).
2. `iss.Result != nil` (`## Result` comment posted on Linear).
3. Worker completion is verified: when a live pane exists for the attempt and reports a fab `Stage != ""`, `operator.BuiltInCompleted("ship", p.Stage, p.DisplayState)` MUST be `true` (never un-drafting an in-flight `apply`, `review`, `hydrate`, or `ship:active` draft PR); when a live pane has `Stage == ""`, the worker MUST be `apItem.Done` or idle/stopped/exited; when `LivePanes` was configured but errored (`!panesKnown`) for a live unfinished attempt, fail closed; when the pane is gone on a fab attempt whose recorded `apItem.Stage != ""`, `apItem.Stage` MUST be `"ship"` or `"review-pr"`.

Under `--dry-run`, `Tick` MUST NOT call `ReadyPR` or `MergePR` and SHALL record a dry-run `ActionAutoMerge` noting the draft would be readied and merged. If `ReadyPR` fails, `Tick` MUST record a warning and MUST NOT call `MergePR`.

- **GIVEN** an `In Progress`/`In Review` build issue under `authority: deliver` + `merge-auto` (or `integration-branch`) with `base_branch: grid`, `iss.Result != nil`, a green `Draft` PR targeting `grid`, and a worker pane at `ship: done` (or finished/gone after `ship`)
- **WHEN** `planmachine.Tick` runs
- **THEN** `Tick` calls `ReadyPR` followed by `MergePR`, records `ActionAutoMerge` + `ActionMarkDone`, and transitions the issue to `Done`
- **AND** when the PR is an in-flight `apply`/`review`/`hydrate` draft PR, lacks `## Result`, has red checks, targets the wrong base branch (or empty base when `policy.BaseBranch != ""`), or runs under `authority: build`, `Tick` MUST NOT call `ReadyPR` or `MergePR`

### Design Decisions

#### Live BranchMap refresh with PR URL preservation
**Decision**: Remove the write-once `if _, have := st.BranchMap[row.Change]` guard in `resolveBranchesForServer`, `diffAttemptPane`, and `joinWatchPane`, update `Attempt.Branch` and `Watch.Scope["branch"]` on observed branch switches, and store `fabstatus.State.PRURL` on `BranchMapEntry.PRURL`.
**Why**: `/fab-new` writes `.fab-status.yaml` before `/git-branch` switches out of `plan-<key>`, so a write-once `BranchMap` freezes the stale branch permanently and breaks PR discovery. Deduplicating `git branch --show-current` per `Cwd` in lock-free Phase 1 keeps overhead negligible while ensuring branch changes converge on the next check tick.
**Rejected**: Ignoring `plan-*` branch names in `BranchMap` (breaks plain/non-fab workers whose legitimate branch IS `plan-<key>`).
*Introduced by*: 261227-dbl7-fix-draft-pr-branchmap-doneat

#### Defer `Attempt.DoneAt` until PR terminal for `deliverable: pr` + `auto_merge: true`
**Decision**: Add `Attempt.DeferDoneUntilPRTerminal()` and hold `Attempt.DoneAt` unset on `ship: done` while `PR == nil || PR.Terminal == ""`, while probing open inline `Attempt.PR` records without requiring `IsDone()` and stamping `DoneAt` when `PR.Terminal` becomes `"merged"` or `"closed"`.
**Why**: Stamping `DoneAt` on `ship: done` caused `operator.Check` to mark the attempt `reported: [done]` and stop watching before an unmerged/draft auto-merge PR was tracked, readied, and merged, while keeping non-auto-merge, `deliverable: result`, and early `stop_stage` attempts completely unchanged.
**Rejected**: Setting a new `PRDoneAt` field alongside `DoneAt` (splits completion truth across two timestamps and forces every consumer to check both).
*Introduced by*: 261227-dbl7-fix-draft-pr-branchmap-doneat

#### Multi-signal completion guard before `planmachine` auto-ready
**Decision**: Gate `planmachine.Tick` auto-ready (`PRProbe.ReadyPR`) on `canAutoMergePolicy` (including fail-closed `base_branch` check) AND `iss.Result != nil` AND worker completion (`BuiltInCompleted("ship", ...)` for live fab panes; idle/done for plain panes; fail-closed on pane snapshot error).
**Why**: `/fab-fff` intentionally opens draft PRs at `apply` exit so intermediate CI runs early; un-drafting on `ChecksGreen` alone would prematurely merge half-reviewed code. Requiring `## Result` plus `ship` completion guarantees only finished deliveries are readied and merged.
**Rejected**: Un-drafting any green draft PR under `authority: deliver` (would merge unreviewed apply-exit draft PRs).
*Introduced by*: 261227-dbl7-fix-draft-pr-branchmap-doneat

## Tasks

### Phase 1: Operator Live BranchMap, PRURL Preservation, and Deferred DoneAt

- [x] T001 Add `BranchMapEntry.PRURL`, `Attempt.DeferDoneUntilPRTerminal()`, and `PaneInfo.PRURL` in `app/backend/internal/operator/schema.go` and `app/backend/internal/operator/export.go`; update `app/backend/internal/operator/check_pane.go` (`resolveBranchesForServer`, `diffAttemptPane`, `joinWatchPane`, `livePaneAttempt`) and `app/backend/internal/operator/check_probe.go` (`runDueProbes`, `applyAttemptPRProbe`) for live branch/PRURL updates, deferred `DoneAt`, and inline PR probing while `DoneAt` is deferred <!-- R1, R3, R4 -->

### Phase 2: Autopilot Tracking & Queue Alignment

- [x] T002 Update `app/backend/internal/autopilot/rules.go`, `app/backend/internal/autopilot/execute.go`, `app/backend/internal/autopilot/prtrack.go`, `app/backend/internal/autopilot/status.go`, `app/backend/internal/autopilot/repo.go`, and `app/backend/internal/autopilot/enginefile.go` so `Q1`/`recordDone`/`writeInlinePR` defer `DoneAt` until PR terminal for `auto_merge: true` PR attempts, fall back to `BranchMap[change].PRURL` when branch PR lookup misses, treat `a.PR != nil` as `QueueDone`, and expose `Attempt.Stage` on `QueueSnapshotItem` <!-- R2, R3, R4 -->

### Phase 3: Plan Machine Draft PR Auto-Ready

- [x] T003 [P] Add `ReadyPR(ctx, repoDir, prNumber)` to `PRProbe` and `GHPRProbe` in `app/backend/internal/planmachine/prprobe.go`, and implement `canAutoMergePolicy` + `canAutoReadyDraftPR` + `ReadyPR`-before-`MergePR` reconciliation in `app/backend/internal/planmachine/tick.go` with fail-closed `base_branch` and worker-completion guards <!-- R5 -->

### Phase 4: Comprehensive Unit Tests & Verification

- [x] T004 Add unit tests in `app/backend/internal/operator/check_pane_test.go`, `app/backend/internal/operator/check_probe_test.go`, and `app/backend/internal/autopilot/prtrack_test.go` covering: (a) `BranchMap` + `Attempt.Branch` + Watch `scope.branch` updates across `fab-new` → `git checkout -b` with `.status.yaml` `PRURL` preservation and fallback lookup, and (b) deferred `DoneAt`, inline PR probing while `DoneAt` is unset, `DoneAt` + `condPRDone` on merge/close, and unchanged non-auto-merge/early-stop-stage semantics <!-- R1, R2, R3, R4 -->
- [x] T005 [P] Update `fakePRProbe`/`errPRProbe` and add unit tests in `app/backend/internal/planmachine/tick_test.go` covering `Tick` auto-readying + auto-merging a completed green draft PR (`## Result` + `ship: done`/finished worker + matching `base_branch` under `merge-auto` and `integration-branch`, plus `--dry-run` and `ReadyPR` error handling) while refusing to un-draft an in-progress `apply`/`review`/`hydrate` draft PR, missing-`## Result` draft PR, wrong-base/empty-base draft PR, red-checks draft PR, or `authority: build` draft PR; run backend tests and lint via `just` <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `operator.Check` updates `st.BranchMap[row.Change]`, `Attempt.Branch`, and `Watch.Scope["branch"]` whenever `obs.branches[row.Cwd]` observes a different non-empty branch after an initial `BranchMap` write, and preserves `.status.yaml` `PRURL` on `BranchMapEntry`
- [x] A-002 R2: `autopilot.trackPR` falls back to `BranchMap[a.Change].PRURL` when branch-based `gh pr view` reports no PR found
- [x] A-003 R3: `Attempt.DoneAt` remains unset after `ship: done` for `deliverable: pr` + `auto_merge: true` attempts while the PR is absent/open/draft, and is stamped when the PR is terminal (`MERGED`/`CLOSED`)
- [x] A-004 R4: `operator.Check` probes open inline `Attempt.PR` records while `DoneAt` is deferred, avoids spurious `pane_death`/respawn when the pane closes after `ship` with an attached PR, and stamps `DoneAt` + emits `condPRDone` on merge/close
- [x] A-005 R5: `planmachine.Tick` calls `PRProbe.ReadyPR` then `MergePR` for completed green draft PRs under `authority: deliver` + (`merge-auto` or `integration-branch` with matching `base_branch`) when `iss.Result != nil` and the worker finished `ship`

### Behavioral Correctness

- [x] A-006 R3: Non-auto-merge (`auto_merge: false`, `cherry-pick-ladder`, `stacked-prs`), `deliverable: result`, and early `stop_stage` (`intake`/`hydrate`) attempts preserve existing `DoneAt` completion semantics without regression
- [x] A-007 R5: In-flight `apply`/`review`/`hydrate` draft PRs, missing-`## Result` draft PRs, red-check draft PRs, `authority: build` draft PRs, and wrong-base or empty-base draft PRs (when `policy.BaseBranch != ""`) are NEVER un-drafted or merged

### Scenario Coverage

- [x] A-008 R1: Unit test exercises `fab-new` (`plan-shl-98`) → `git checkout -b <change>` transition with `.status.yaml` `PRURL` preservation for both attempts and watches
- [x] A-009 R3: Unit tests exercise `ship: done` leaving `DoneAt` unset for `auto_merge: true` unmerged/draft PRs, inline PR probing while deferred, and `DoneAt` + `condPRDone` upon merge
- [x] A-010 R5: Unit tests exercise `planmachine.Tick` auto-ready + auto-merge on completed green draft PRs and refusal on in-flight `apply`, wrong-base, empty-base, and missing-`## Result` draft PRs

### Edge Cases & Error Handling

- [x] A-011 R5: `planmachine.Tick` handles `--dry-run` (no `ReadyPR`/`MergePR` calls), `ReadyPR` failure (warning logged, `MergePR` skipped), and `LivePanes` error (fail-closed, no auto-ready) cleanly

### Code Quality

- [x] A-012 Pattern consistency: All `gh` subprocess invocations use `exec.CommandContext` with explicit argument slices and bounded timeouts (Constitution I), no shell strings, no magic strings without named constants, and existing backend tests (`just test-backend`) and lint pass cleanly

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)

## Deletion Candidates

- None — this change fixes live branch refresh, deferred `DoneAt`, and draft PR auto-ready without making existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Add `ReadyPR` directly to `planmachine.PRProbe` via `runGH(ctx, repoDir, "pr", "ready", ...)` | Matches existing `FindIssuePR`/`MergePR` seam with only 3 implementations across the repo and satisfies Constitution I | S:90 R:95 A:95 D:95 |
| 2 | Certain | Store `.status.yaml` `prs:` PR URL on `BranchMapEntry.PRURL` (`pr_url,omitempty`) | `fabstatus.Derive` already extracts `PRURL`; `omitempty` preserves YAML compatibility and enables `trackPR` fallback | S:85 R:95 A:90 D:90 |
| 3 | Confident | Scope `DeferDoneUntilPRTerminal()` strictly to `DeliverablePR && EffectiveAutoMerge() && (StopStage == "" || StopStage == "ship") && (PR == nil || PR.Terminal == "")` | Leaves non-auto-merge, `deliverable: result`, and early `stop_stage` behavior untouched while keeping auto-merge PR attempts live until merged/closed | S:90 R:90 A:95 D:90 |
| 4 | Confident | Guard `canAutoReadyDraftPR` with `canAutoMergePolicy` + `iss.Result != nil` + worker completion (`BuiltInCompleted("ship", ...)` for live fab panes, idle/done for plain panes, fail-closed on `LivePanes` error) | Prevents un-drafting intermediate `apply`/`review`/`hydrate` draft PRs or wrong-base PRs while rescuing completed green drafts | S:90 R:90 A:90 D:85 |

4 assumptions (2 certain, 2 confident, 0 tentative).
