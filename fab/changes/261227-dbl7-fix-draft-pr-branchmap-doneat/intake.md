# Intake: Fix Stale BranchMap Race, Premature DoneAt, and Draft PR Auto-Ready

**Change**: 261227-dbl7-fix-draft-pr-branchmap-doneat
**Created**: 2026-12-27

## Origin

> /fab-proceed Fix the two-part operator/plan-machine bug that leaves green `fab` PRs stranded in `Draft` under `authority: deliver` + `merge_mode: merge-auto`.
>
> Observed in production on `SHL-98` (PR #1553): PR #1553 had `base=grid`, `mergeState=CLEAN`, all 19/19 CI checks green, `ship: done`, `## Result` posted on Linear, and `auto_merge: true` + `merge_mode: merge-auto` — yet it stayed stuck in `Draft` forever until manually un-drafted.

One-shot `/fab-proceed` invocation with exact root causes, file paths, defense-in-depth requirements, test scenarios, and target memory files specified directly by the user.

## Why

In production on `SHL-98` (PR #1553), a Plan Machine `build` issue running under `authority: deliver` + `merge_mode: merge-auto` with `base_branch: grid` completed its full `/fab-fff` pipeline (`ship: done`), posted `## Result` on Linear, and had 19/19 green CI checks and `mergeState=CLEAN` — yet stayed stranded in `Draft` indefinitely until manually un-drafted.

Two independent defects compounded to cause the stall:

1. **Stale `BranchMap` write-once race (`internal/operator/check_pane.go`)**: When `/fab-new` runs inside a Plan Machine worktree (`plan-shl-98`), `.fab-status.yaml` and `row.Change` (`261227-ccfm-...`) exist before `/git-branch` switches the worktree from `plan-shl-98` to `261227-ccfm-...`. If an `operator.Check` tick lands inside that window, `st.BranchMap[row.Change]` is permanently frozen to `Branch: "plan-shl-98"` because both `resolveBranchesForServer` (`if _, have := st.BranchMap[row.Change]; have { return }`) and `diffAttemptPane` / `joinWatchPane` (`if _, have := st.BranchMap[row.Change]; !have`) are write-once. Once frozen, `BranchMap`, `Attempt.Branch`, and `autopilot.SnapshotQueue`'s `itemBranch` remain stuck on `plan-shl-98`, preventing PR discovery for PR #1553 on branch `261227-ccfm-...`.
2. **Premature `DoneAt` on `ship: done` + `planmachine` never un-drafting completed `deliver + merge-auto` PRs (`internal/operator/check_pane.go`, `internal/operator/check_probe.go`, `internal/autopilot/`, `internal/planmachine/tick.go`, `internal/planmachine/prprobe.go`)**:
   - In `operator/check_pane.go`, `builtInCompleted(a.StopStage, row.Stage, row.DisplayState)` stamps `a.DoneAt = &nowStr` as soon as `ship: done` fires — even for `deliverable: pr` with `auto_merge: true` while the PR is still open/draft/unmerged (or not yet attached). Once `a.DoneAt` is stamped and `reported: [done]` fires (with `a.PR == nil`), `livePaneAttempt` returns `false`, `operator.Check` stops watching the attempt, and the Host Operator never wakes to run `gh pr ready`.
   - Meanwhile in `planmachine/tick.go`, `canAutoMergePR` unconditionally rejects `pr.IsDraft == true`, so `xk plan tick` refuses to auto-ready and merge a completed green PR that `/git-pr` opened with `--draft`.

Without fixing both sides (defense in depth), any `fab` worker under `authority: deliver` + `merge-auto` / `integration-branch` whose check tick lands between `fab change new` and `git checkout -b` or whose PR remains `Draft` after `ship: done` will silently wedge the plan DAG indefinitely.

## What Changes

### 1. Live `BranchMap`, `Attempt.Branch`, Watch `scope.branch`, and `.status.yaml` `prs:` Preservation (`internal/operator/`, `internal/autopilot/`)

- **`app/backend/internal/operator/schema.go`**:
  - Add optional `PRURL string \`yaml:"pr_url,omitempty" json:"pr_url,omitempty"\`` to `BranchMapEntry`.
- **`app/backend/internal/operator/check_pane.go` & `export.go`**:
  - Carry `PRURL string` from `fabstatus.Memo.Derive(p.Cwd)` (`fab.PRURL`) onto `paneRow` and `PaneInfo`.
  - In `resolveBranchesForServer`: remove the write-once `if _, have := st.BranchMap[row.Change]; have { return }` short-circuit so every live pane attempt / live pane watch with non-empty `row.Change`, `row.Cwd`, and `repo` queries `gitBranchFn(ctx, row.Cwd)` (still deduplicated per `row.Cwd` and still lock-free in Phase 1).
  - In `diffAttemptPane`: whenever `row.Change != "" && a.Repo != ""` and `obs.branches[row.Cwd]` yields a non-empty branch, update `st.BranchMap[row.Change]` whenever missing or when `Branch`, `Repo`, `Workspace`, or `PRURL` changed — preserving any previously recorded `PRURL` if `row.PRURL == ""`, and updating `PRURL` when `row.PRURL != ""`. Also update `a.Branch` (and `a.UpdatedAt`) whenever `obs.branches[row.Cwd]` observes a different non-empty branch for that worktree.
  - In `joinWatchPane`: apply the same live update to `st.BranchMap[row.Change]` (preserving/updating `PRURL`) and `w.Scope["branch"]` whenever `obs.branches[row.Cwd]` observes a different non-empty branch for that worktree.
- **`app/backend/internal/autopilot/prtrack.go` & `repo.go`**:
  - When `trackPR` looks up a PR by `itemBranch(st, a)` and `noPRFound(err)` occurs, if `st.BranchMap[a.Change].PRURL` is recorded, fall back to `e.viewPR(ctx, repo, prURL, "number,url,state,headRefName")` so a `.status.yaml`-recorded PR URL still enables PR tracking even if branch lookup misses.

### 2. Defer `DoneAt` Until PR Terminal for `deliverable: pr` + `auto_merge: true` (`internal/operator/`, `internal/autopilot/`)

- **`app/backend/internal/operator/schema.go`**:
  - Add `(a Attempt) DeferDoneUntilPRTerminal() bool`: returns `true` iff `a.EffectiveDeliverable() == DeliverablePR && a.EffectiveAutoMerge() && (a.StopStage == "" || a.StopStage == terminusStage) && (a.PR == nil || a.PR.Terminal == "")`.
  - Non-auto-merge attempts (`auto_merge: false`, `cherry-pick-ladder`, `stacked-prs`), `deliverable: result` attempts, and early stop-stage attempts (`stop_stage` in `intake`/`apply`/`review`/`hydrate`) return `false`, preserving their existing stop-stage `DoneAt` semantics verbatim.
- **`app/backend/internal/operator/check_pane.go`**:
  - In `diffAttemptPane`, do not stamp `a.DoneAt` on `builtInCompleted` when `a.DeferDoneUntilPRTerminal()` is `true`. Continue advancing `a.Stage` (emitting `stage_advance`) and updating `BranchMap` / `a.Branch`.
  - In `livePaneAttempt`: once `a.PR != nil && a.Stage == terminusStage`, stop running pane death/exit/idle checks so closing the pane after `ship: done` with an attached inline PR does not emit spurious `pane_death` / `agent_exited` / `agent_aged` while inline PR probing owns tracking.
- **`app/backend/internal/operator/check_probe.go`**:
  - In `runDueProbes` and `applyAttemptPRProbe`: allow inline `Attempt.PR` probing whenever `!a.Paused && a.PR != nil && a.PR.Terminal == "" && a.PR.Number > 0 && a.PR.RepoNWO != ""` (removing the `!a.IsDone()` blocker so deferred-done `auto_merge: true` attempts with an open inline PR are actively probed).
  - When `applyAttemptPRProbe` sees `doneWhen` fire and sets `a.PR.Terminal` (`"merged"` or `"closed"`), also stamp `a.DoneAt = &out.at` if `!a.IsDone()`, so `attemptConditions` emits `condPRDone` (`DeltaDone`).
- **`app/backend/internal/autopilot/rules.go`, `execute.go`, `prtrack.go`, `status.go`, `enginefile.go`**:
  - In `rules.go` (`Q1` guard): trigger `ActionRecordDone` when `(!c.a.IsDone() && !c.a.DeferDoneUntilPRTerminal()) || needsPRTrack(c.a)` so `Q1` attaches inline `Attempt.PR` when `ship: done` fires without thrashing on subsequent passes while `DoneAt` is deferred.
  - In `execute.go` (`recordDone`): only stamp `t.DoneAt` before `trackPR` when `!a.DeferDoneUntilPRTerminal()`.
  - In `prtrack.go` (`writeInlinePR`): if `pr != nil && pr.Terminal != ""` and `!st.Attempts[idx].IsDone()`, stamp `DoneAt = &now`.
  - In `status.go` (`attemptDone`): treat `a.PR != nil` as agent-work-done (`QueueDone`) so a deferred-done attempt whose pane closes while waiting for PR merge is never classified `QueueDead` or respawned.
  - In `enginefile.go` (`QueueSnapshotItem`): expose `Stage string` from `a.Stage` so `planmachine.Tick` can also verify the last recorded fab stage when a worker pane is no longer alive.

### 3. Auto-Ready Completed Green Draft PRs in `planmachine.Tick` (`internal/planmachine/`)

- **`app/backend/internal/planmachine/prprobe.go`**:
  - Add `ReadyPR(ctx context.Context, repoDir string, prNumber int) error` to `PRProbe`.
  - Implement `(GHPRProbe).ReadyPR` via `runGH(ctx, repoDir, "pr", "ready", strconv.Itoa(prNumber))` (explicit argv slice, bounded `exec.CommandContext` timeout per Constitution I).
- **`app/backend/internal/planmachine/tick.go`**:
  - Factor `canAutoMergePolicy(policy, effMode, pr)` (verifying `Authority == deliver`, `pr.ChecksGreen`, `effMode` in `{merge-auto, integration-branch}`, and fail-closed `policy.BaseBranch` matching `pr.BaseRefName`).
  - Keep `canAutoMergePR(policy, effMode, pr)` as `!pr.IsDraft && canAutoMergePolicy(...)`.
  - Add `canAutoReadyDraftPR(policy, effMode, pr, iss, apItem, hasAP, panes, panesKnown, hasLivePanes)` that returns `true` ONLY when ALL of the following hold:
    1. `pr.IsDraft == true`
    2. `canAutoMergePolicy(policy, effMode, pr)` is `true` (enforcing `authority: deliver`, `pr.ChecksGreen`, eligible `merge-auto` or `integration-branch` with non-empty `base_branch`, and fail-closed `pr.BaseRefName == policy.BaseBranch`)
    3. `iss.Result != nil` (the worker posted its `## Result` handoff comment on Linear)
    4. Worker completion verified:
       - If `hasAP && apItem.Pane != ""`:
         - If `hasLivePanes && !panesKnown`: return `false` (fail closed when pane snapshot errored).
         - If the pane is live (`p, alive := panes[apItem.Pane]`):
           - When `p.Stage != ""` (fab pane): require `operator.BuiltInCompleted("ship", p.Stage, p.DisplayState)` (`ship: done`/`skipped` or `review-pr`), guaranteeing an in-flight `apply`/`review`/`hydrate`/`ship:active` draft PR is NEVER un-drafted.
           - When `p.Stage == ""` (plain/non-fab pane): require `apItem.Done || workerIdleOrGone(apItem, panes)` (never while `working`/`active`).
         - If the pane is gone and `apItem.Runner == autopilot.RunnerFab` and `apItem.Stage != ""`: require `apItem.Stage == "ship" || apItem.Stage == "review-pr"` (never un-draft a crashed pre-`ship` fab attempt).
  - In `PROpen` reconciliation (STRICTLY AFTER the wrong-base escalation guard):
    - When `canAutoReadyDraftPR(...)` holds:
      - Under `--dry-run`: record `ActionAutoMerge` (`Applied: false`, detail `"would ready and auto-merge green draft PR #<N>"`) without calling `ReadyPR` or `MergePR`.
      - Under normal run: call `env.PR.ReadyPR(ctx, repoDir, pr.Number)` FIRST. On error, record a warning and skip `MergePR` (continue to `In Review` if needed). On success, set `pr.IsDraft = false` and proceed immediately into `MergePR` → `ActionAutoMerge` + `ActionMarkDone`.

### 4. Tests & Memory Hydration

- Unit tests in `app/backend/internal/operator/check_pane_test.go`, `app/backend/internal/operator/check_probe_test.go`, `app/backend/internal/autopilot/prtrack_test.go`, and `app/backend/internal/planmachine/tick_test.go` covering:
  - (a) `BranchMap` + `Attempt.Branch` + Watch `scope.branch` updating after `fab-new` (`plan-shl-98`) → `git checkout -b <change>` transition, plus preserving `.status.yaml` `prs:` `PRURL` across branch updates.
  - (b) `DoneAt` staying unset for `deliverable: pr` + `auto_merge: true` unmerged/draft PRs after `ship: done`, inline PR probing still running while `DoneAt` is deferred, and `DoneAt` + `condPRDone` firing upon merge/close — while non-auto-merge, `deliverable: result`, and early `stop_stage` attempts preserve existing behavior.
  - (c) `planmachine.Tick` un-drafting (`ReadyPR`) + auto-merging (`MergePR`) a completed green draft PR (`## Result` + `ship: done` or finished worker + matching `base_branch`, under both `merge-auto` and `integration-branch`), while NOT un-drafting an in-progress `apply`/`review`/`hydrate` draft PR, a missing-`## Result` draft PR, a wrong-base or empty-base draft PR, a red/pending-checks draft PR, or an `authority: build` draft PR.
- Hydrate `docs/memory/hexokit/operator-state.md` and `docs/memory/hexokit/plan-machine.md`.

## Affected Memory

- `hexokit/operator-state`: (modify) Document live `BranchMap` / `Attempt.Branch` / watch `scope.branch` refresh on branch switches with `PRURL` preservation from `.status.yaml`, deferred `DoneAt` until PR terminal for `deliverable: pr` + `auto_merge: true`, and inline `Attempt.PR` probing while `DoneAt` is deferred.
- `hexokit/plan-machine`: (modify) Document `PRProbe.ReadyPR` and `Tick` auto-readying completed green draft PRs under `authority: deliver` + (`merge-auto` / `integration-branch` with matching `base_branch`) when `## Result` is present and the worker has finished `ship`, while never un-drafting in-flight `apply`/`review`/`hydrate` or wrong-base draft PRs.

## Impact

- `app/backend/internal/operator/schema.go`
- `app/backend/internal/operator/check_pane.go`
- `app/backend/internal/operator/check_probe.go`
- `app/backend/internal/operator/export.go`
- `app/backend/internal/autopilot/rules.go`
- `app/backend/internal/autopilot/execute.go`
- `app/backend/internal/autopilot/prtrack.go`
- `app/backend/internal/autopilot/status.go`
- `app/backend/internal/autopilot/enginefile.go`
- `app/backend/internal/planmachine/prprobe.go`
- `app/backend/internal/planmachine/tick.go`
- Unit tests in `internal/operator/*_test.go`, `internal/autopilot/*_test.go`, `internal/planmachine/*_test.go` (plus verification of `internal/operatorloop/*_test.go`)
- `docs/memory/hexokit/operator-state.md` and `docs/memory/hexokit/plan-machine.md`

## Open Questions

None — all root causes, guards, and invariants were directly verified against production code and existing test suites.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Add `ReadyPR(ctx, repoDir, prNumber)` directly to `planmachine.PRProbe` and implement via `runGH(ctx, repoDir, "pr", "ready", ...)` | Only 3 implementations exist (`GHPRProbe`, `fakePRProbe`, `errPRProbe`); explicit argv `exec.CommandContext` with timeout satisfies Constitution I | S:90 R:95 A:95 D:95 |
| 2 | Certain | Store `.status.yaml` `prs:` PR URL on `BranchMapEntry.PRURL` (`pr_url,omitempty`) and carry `fab.PRURL` on `paneRow` / `PaneInfo` | `fabstatus.Derive` already parses `PRURL`; `omitempty` preserves backwards-compatible YAML serialization while letting `autopilot.trackPR` fall back to `PRURL` if branch lookup misses | S:85 R:95 A:90 D:90 |
| 3 | Certain | Scope deferred `DoneAt` strictly to `DeliverablePR && EffectiveAutoMerge() && (StopStage == "" || StopStage == "ship") && (PR == nil || PR.Terminal == "")` | Preserves non-auto-merge, `deliverable: result`, and early `stop_stage` (`intake`/`hydrate`) semantics while ensuring `auto_merge: true` PR attempts stay active until PR merge/close | S:90 R:90 A:95 D:90 |
| 4 | Confident | Allow `operator.Check` inline PR probing on any unpaused attempt with an open `Attempt.PR` (not only when `IsDone()`) and stamp `DoneAt` when `Attempt.PR.Terminal` is set | Required so deferred-done `auto_merge: true` attempts still get polled every 5m, wake Host Operator on PR state deltas, and emit `condPRDone` once merged/closed | S:85 R:90 A:90 D:85 |
| 5 | Confident | Treat `a.PR != nil` as agent-work-done in `autopilot.attemptDone` and skip pane-death checks in `livePaneAttempt` once `a.PR != nil && a.Stage == "ship"` | Prevents spurious respawn (`QueueDead`) or `pane_death`/`agent_exited` alerts if the user closes a worker tab after `ship: done` while waiting for CI/merge on the attached PR | S:80 R:90 A:90 D:85 |
| 6 | Confident | Gate `planmachine` auto-ready on `iss.Result != nil` AND `canAutoMergePolicy` (fail-closed `base_branch`) AND worker completion (`BuiltInCompleted("ship", ...)` for live fab panes; idle/done for plain panes; fail-closed if `LivePanes` errored) | Guarantees an in-flight `apply`/`review`/`hydrate` draft PR, a wrong-base/unknown-base PR, or a working plain pane is never un-drafted prematurely | S:90 R:90 A:90 D:85 |

6 assumptions (3 certain, 3 confident, 0 tentative, 0 unresolved).
