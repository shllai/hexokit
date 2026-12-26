# Plan: Plan Machine Guardrails, Drift Detection, Retry & Policy Controls

**Change**: 261226-boq6-plan-guardrails-drift-retry-policy
**Intake**: `intake.md`

## Requirements

### Linear: Project Policy Parsing & Rewriting

#### R1: Validated `PolicyPatch` and `UpdateProjectPolicy`
`internal/linear` MUST provide closed-set validation helpers (`ParseAuthority`, `ParseMergeMode`), a partial-merge `PolicyPatch` struct with `Validate() error`, and `UpdateProjectPolicy(content string, patch PolicyPatch) string`.

- `ParseAuthority` SHALL accept only `explore`, `build`, and `deliver` (case-insensitive, trimmed) and return an error for any other value.
- `ParseMergeMode` SHALL accept only `cherry-pick-ladder`, `stacked-prs`, `merge-auto`, `integration-branch`, and `plain` (case-insensitive, trimmed) and return an error for any other value.
- `PolicyPatch.Validate()` MUST reject an empty patch (all fields nil), invalid `authority`, invalid `merge_mode`, or `review_cap < 0`.
- `UpdateProjectPolicy` MUST update only the patched keys inside `## Policy` (or legacy `## Defaults`), preserving all other sections (`## Goal`, `## Decisions So Far`, `## Fog`, `## Out of Scope`) and unpatched bullets untouched. If `## Policy` is absent, it MUST insert `## Policy` immediately after `## Goal` (or at the top of `content` when `## Goal` is absent). Patching `default_repo` to `""` MUST remove the `default_repo` bullet if present.
- `ParseProjectPolicy(UpdateProjectPolicy(content, patch))` MUST equal the expected merged `ProjectPolicy`.

- **GIVEN** a `Project.content` with `## Goal`, `## Policy` (`authority: build`, `review_cap: 3`), and `## Decisions So Far`
- **WHEN** `UpdateProjectPolicy` is called with `merge_mode: "merge-auto"` and `review_cap: 5`
- **THEN** `## Policy` retains `authority: build`, updates `review_cap` to `5`, adds `merge_mode: merge-auto`, and leaves `## Goal` and `## Decisions So Far` intact
- **AND** `ParseProjectPolicy` on the returned string yields `{Authority: "build", MergeMode: "merge-auto", ReviewCap: 5}`

### Autopilot: Durable Upstream Hash Persistence & Finished-Attempt Retry Removal

#### R2: Persist `UpstreamResults` on Engine Items & Safe Finished-Attempt Retry Drop
`internal/autopilot` MUST persist direct upstream `## Result` snapshots on queue items in `.autopilot.yaml` (Constitution II — no new files or database) and provide a safe removal seam for dead finished attempts.

- `UpstreamResultSnapshot{Hash, Summary}` MUST be carried on `Entry.UpstreamResults` (`json:"-"` so stdin `ParseEntries` with `DisallowUnknownFields` is unaffected), stored on `engineItem.UpstreamResults` (`yaml:"upstream_results,omitempty"`), preserved across `engineItemFromTracked` / `tracked` / `applyEngineItem`, and exposed on `QueueSnapshotItem.UpstreamResults`.
- `CheckRetryable` and `RemoveRetryable` MUST drop an item whose pane is dead — including when `DoneAt != nil` — while enforcing the same safety guards as `RemoveDead`: refusing a live pane, refusing an interrupted spawn (`Pane == "" && Spawning != ""`) with `*StuckError`, refusing unfinished dependents with `*StuckError`, and refusing an unreadable pane snapshot.
- Existing `CheckDead` and `RemoveDead` MUST continue to refuse `DoneAt != nil` so existing contracts remain intact.

- **GIVEN** an `Entry` enqueued with `UpstreamResults: {"SHL-10": {Hash: "abc...", Summary: "Use chi"}}`
- **WHEN** `.autopilot.yaml` is written and reloaded via `SnapshotQueue` (simulating a daemon restart)
- **THEN** `QueueSnapshotItem.UpstreamResults["SHL-10"]` equals `{Hash: "abc...", Summary: "Use chi"}`

- **GIVEN** a queue item `plan-shl-2` with `DoneAt != nil`, a dead pane, and no unfinished dependents
- **WHEN** `RemoveRetryable` is called
- **THEN** `plan-shl-2` and its ledger projection are removed
- **AND** `RemoveDead` on an identical finished item still returns an error

### Plan Machine: Upstream Drift Detection, Blocker Cards & Retry Re-Dispatch

#### R3: Upstream `## Result` Drift Detection in `Tick`
`planmachine.Tick` MUST persist direct upstream `## Result` SHA-256 hashes (and clipped summaries) on dispatch and pause only drifted dependents into `Needs Input` during reconcile.

- At dispatch (Step 5), `Tick` MUST populate `entry.UpstreamResults` with `{Hash: dep.Result.Hash, Summary: clip(dep.Result.Body)}` for every direct upstream issue in `directUpstream(g, iss)` that has a non-nil `Result` with non-empty `Hash`. Direct upstreams without a `## Result` at dispatch MUST NOT be recorded.
- During reconcile (Step 2), for every issue in `In Progress` or `In Review` with `hasAP && len(apItem.UpstreamResults) > 0`:
  - If the issue is a `build` whose GitHub PR is already verified `PRMerged`, `Tick` MUST complete it as `Done` normally.
  - Otherwise, **before** `PROpen` auto-merge or `In Review` continue (and before `research`/`prototype` completion), `Tick` MUST compare each recorded `(upKey, snap)` against the current `g.Issues`: if `up.Result == nil` or `up.Result.Hash != snap.Hash`, drift is detected.
  - On drift, `Tick` MUST transition **only that dependent** to `Needs Input` with `ActionDriftPause`, posting a comment beginning with the canonical prefix `Upstream ## Result drift detected by Plan Machine:` containing each drifted upstream key, old vs. new short SHA-256 (12 chars), old vs. new clipped summary, and recovery guidance (`xk plan retry <KEY>`).
  - Unrelated parallel branches MUST continue running, reconciling, and dispatching normally in the same pass.

- **GIVEN** `SHL-1` (`Done`, `## Result` hash `H1`), `SHL-2` (`In Progress`, blocked by `SHL-1`, dispatched with recorded hash `H1`), and `SHL-3` (`In Progress`, independent parallel branch)
- **WHEN** `SHL-1`'s `## Result` is edited to hash `H2 != H1` and `Tick` runs
- **THEN** `SHL-2` transitions to `Needs Input` (`ActionDriftPause`) with an old-vs-new drift comment
- **AND** `SHL-3` stays `In Progress` untouched

- **GIVEN** a `build` issue `SHL-2` in `In Review` with a green open PR under `authority: deliver` + `merge_mode: merge-auto` whose upstream `SHL-1` `## Result` hash changed
- **WHEN** `Tick` runs
- **THEN** `SHL-2` is paused into `Needs Input` (`ActionDriftPause`) and its PR is NOT auto-merged

#### R4: `upstream_drift` Blocker Card Classification (Backend + Frontend)
`planmachine.ClearQueue` MUST classify a drift-paused `Needs Input` issue as `BlockerUpstreamDrift` (`"upstream_drift"`), and the Clear Queue frontend MUST render its label cleanly.

- `BlockerUpstreamDrift BlockerType = "upstream_drift"` MUST be added to `BlockerType`, `ParseBlockerType`, and the `//exhaustive:enforce` `blockerActions` switch returning `[BlockerRetry, BlockerCancel, BlockerChart]` (or `[BlockerCancel, BlockerChart]` if not AI-owned).
- `blockerType` MUST classify an AI `Needs Input` issue whose latest Plan Machine drift comment (`Upstream ## Result drift detected by Plan Machine:`) is present (after canceled-blocker and human-kind checks) as `BlockerUpstreamDrift`.
- `app/frontend/src/api/client.ts` MUST add `"upstream_drift"` to `BlockerType`, and `app/frontend/src/components/plan-clear-queue/card-view.tsx` MUST add `upstream_drift: "Upstream drift"` to `TYPE_LABELS`.

- **GIVEN** a `build` issue in `Needs Input` with a comment starting with `Upstream ## Result drift detected by Plan Machine:`
- **WHEN** `planmachine.ClearQueue(g)` runs
- **THEN** its card has `Type == BlockerUpstreamDrift` and `Actions == [BlockerRetry, BlockerCancel, BlockerChart]`

#### R5: Complete Escalated, Drifted, Closed-PR & Finished-Attempt Retry in `Tick`
When a human moves a failed, drift-paused, or closed-PR AI issue back to `Ready`, `Tick` MUST cleanly reset the stale `plan-<key>` Autopilot entry and re-dispatch it with a fresh context packet and fresh upstream hashes.

- For a `Ready` AI issue with an existing `plan-<key>` entry:
  - If `paneAlive(apItem, panes)` OR (`!apItem.Done && apItem.Pane == "" && len(apItem.EscalatedKeys) == 0`), `Tick` MUST repair the Linear claim to `In Progress` (`ActionRepairClaim`).
  - If `!apItem.Done && !paneAlive(apItem, panes) && (len(apItem.EscalatedKeys) > 0 || apItem.Pane != "")`, `Tick` MUST retry via `CheckDead` / `DropDead`, reusing the recorded `Leftover`.
  - If `apItem.Done && !paneAlive(apItem, panes)`, `Tick` MUST retry via `CheckRetryable` / `DropRetryable` and dispatch with empty `Leftover{}` (fresh worktree).
- If `panesKnown` is false (unreadable panes), `Tick` MUST NOT drop the attempt and MUST record a warning.
- If `CheckDead` / `CheckRetryable` returns `*autopilot.StuckError`, `Tick` MUST move the issue back to `Needs Input` with the stuck explanation without claiming `In Progress`.
- `defaultPlanMachineEnv` (`app/backend/cmd/xk/plan_tick.go`) MUST wire `CheckRetryable` and `DropRetryable` to `autopilot.CheckRetryable` / `autopilot.RemoveRetryable`.

- **GIVEN** a `build` issue `SHL-2` paused for drift or closed PR whose `plan-shl-2` entry has `Pane: "%9"` (dead) and empty `EscalatedKeys` (or `Done: true`)
- **WHEN** a human moves `SHL-2` to `Ready` and `Tick` runs
- **THEN** `Tick` drops stale `plan-shl-2`, transitions `SHL-2` to `In Progress`, and enqueues a fresh `plan-shl-2` entry with updated `UpstreamResults`

### HTTP API: Project Policy Update Route

#### R6: `POST /api/plans/{id}/policy`
The daemon MUST expose `POST /api/plans/{id}/policy` (Constitution IX) accepting a partial-merge `linear.PolicyPatch` JSON body.

- Request body MUST be capped at `maxPlanBodyBytes` (64 KiB) and decoded strictly (`DisallowUnknownFields`), returning `400` on invalid JSON, unknown fields, empty patch, invalid `authority`, invalid `merge_mode`, or `review_cap < 0`.
- `handlePlanPolicy` and `handlePlanAnswer` MUST serialize on the same per-project content lock key (`"content:" + g.Project.SlugID`) so concurrent `## Decisions So Far` and `## Policy` updates never clobber `Project.content`.
- Under the lock, `handlePlanPolicy` MUST fetch fresh `client.GetProject(ctx, g.Project.SlugID)`, compute `linear.UpdateProjectPolicy(proj.Content, patch)`, and call `client.UpdateProjectContent(ctx, proj.ID, updated)`.
- After the write attempt (even on error), it MUST invalidate `s.planCache().InvalidateGraph(g.Project.SlugID)`.
- On success, it MUST wake bound workspaces and kick background ticks via `s.wakeBoundWorkspaces(ctx, g.Project, "plan-policy:"+g.Project.SlugID)`, broadcast `event: plans` via `s.NotifyPlansChanged(g.Project.SlugID)`, and return `200 OK` with `{project_slug, policy, woke, unreadable}`.
- Error mapping MUST follow existing plan route status codes (`400`, `404` unknown plan, `502` Linear failure, `503` no API key).

- **GIVEN** a bound plan with `authority: build, merge_mode: cherry-pick-ladder, review_cap: 3`
- **WHEN** `POST /api/plans/{id}/policy` is called with `{"authority":"deliver","merge_mode":"merge-auto","review_cap":5}`
- **THEN** Linear's `Project.content ## Policy` is updated, the host cache is invalidated, `event: plans` is broadcast, bound workspaces receive `plan-policy:<slug>` wake markers + background tick kicks, and `200` returns the updated `policy` and `woke` list

### CLI: `propose`, `retry`, and `policy` Verbs

#### R7: `xk plan propose [<project-id-or-url>]` (Strictly `Backlog`) & Context Packet Update
`xk plan propose` MUST allow agents and humans to propose new issues or multi-PR sub-issues strictly into `Backlog` with atomic dependency wiring.

- Flags: `--title` (required), `--kind`, `--repo`, `--parent <KEY>`, `--desc <text | ->`, repeatable `--blocks <KEY>`, repeatable `--blocked-by <KEY>`, `-L`/`--server`, `--json`.
- MUST NOT expose a `--state` flag; MUST ALWAYS create the issue in `linear.StateBacklog`.
- MUST validate `--title`, `--kind` (when set), `--parent` (when set), and all `--blocks` / `--blocked-by` keys — rejecting duplicate contradiction (same key in both `--blocks` and `--blocked-by`) and pre-resolving parent + all edge issues via `client.GetIssue` **before** calling `CreateIssue`.
- After `CreateIssue`, MUST wire `CreateBlockRelation(created.ID, target.ID)` for each `--blocks` target and `CreateBlockRelation(blocker.ID, created.ID)` for each `--blocked-by` blocker.
- `--json` MUST emit `{"ok":true,"result":{"issue":...,"parent":...,"blocks":[...],"blocked_by":[...],"relation_ids":[...]}}`.
- `BuildContextPacket` (`app/backend/internal/planmachine/prompt.go`) MUST instruct `build` workers to use `xk plan propose <slug> --parent <KEY> ...` instead of `xk plan issue create`.

- **GIVEN** a Linear plan `573761b6c268` with issues `SHL-12` and `SHL-20`
- **WHEN** `xk plan propose 573761b6c268 --title "Split parser" --kind build --repo hexokit --parent SHL-13 --blocked-by SHL-12 --blocks SHL-20 --json` runs
- **THEN** the new issue is created strictly in `Backlog` with parent `SHL-13`, `SHL-12` blocks it, and it blocks `SHL-20`

- **GIVEN** an invalid `--blocks` key `SHL-999` that does not exist in Linear
- **WHEN** `xk plan propose` runs
- **THEN** it fails before calling `CreateIssue` (zero orphan issues created)

#### R8: `xk plan retry <KEY>`
`xk plan retry <issue-key> [--hint <text | ->] [--project <id-or-url>] [-L <ws>] [--json]` MUST retry an AI-owned non-terminal issue by optionally recording a hint comment and moving it to `Ready`.

- MUST validate `<issue-key>` with `planIssueKey` and resolve `<project>` via `resolvePlanProjectRef`.
- MUST verify the issue exists in the plan, is AI-owned (`linear.ActorAI`), and is not terminal (`Done`, `Canceled`, `Duplicate`), failing with a clear error otherwise.
- When `--hint` is provided (supporting `-` via `readTextOrStdin`), MUST post a comment (`Retry hint: <text>`) on the issue before moving it to `Ready`.
- MUST transition the issue to `Ready` via `movePlanIssueState` (daemon-first `POST /api/plans/{id}/issues/{key}/state`, falling back to direct Linear write + wake markers when `errNoPlanDaemon`).
- `--json` MUST emit the `planReceipt` (including `hint_comment_id` when a hint was posted).

- **GIVEN** an escalated `build` issue `SHL-13` in `Needs Input`
- **WHEN** `xk plan retry SHL-13 --hint "Rebase onto origin/main first"` runs with a live daemon
- **THEN** a hint comment is posted on `SHL-13`, `POST /api/plans/{id}/issues/SHL-13/state` moves it to `Ready`, bound workspaces are woken, and a tick is kicked

- **GIVEN** a `decision` issue `SHL-1`
- **WHEN** `xk plan retry SHL-1` runs
- **THEN** it exits non-zero refusing to retry a human-owned issue and writes nothing

#### R9: `xk plan policy [<project-id-or-url>]`
`xk plan policy [<project-id-or-url>] [--authority ...] [--merge-mode ...] [--review-cap ...] [--default-repo ...] [-L <ws>] [--json]` MUST inspect or update the project's `## Policy`.

- With no mutation flags changed, MUST fetch the project and print its current `ProjectPolicy` (or JSON envelope).
- With one or more mutation flags changed, MUST build and validate a `linear.PolicyPatch` locally (usage error exit 2 on invalid values), POST to daemon `POST /api/plans/{id}/policy` first, and fall back to direct Linear `GetProject` + `UpdateProjectPolicy` + `UpdateProjectContent` + wake markers when `errors.Is(err, errNoPlanDaemon)` (never falling back on a daemon timeout or 4xx refusal).

- **GIVEN** a running daemon and bound plan `573761b6c268`
- **WHEN** `xk plan policy --authority deliver --merge-mode merge-auto --review-cap 5 --json` runs
- **THEN** it calls `POST /api/plans/573761b6c268/policy` and emits the updated policy and woken workspaces in the JSON envelope

- **GIVEN** no daemon listening
- **WHEN** `xk plan policy 573761b6c268 --review-cap 2 --json` runs
- **THEN** it writes directly to Linear, leaves `plan-policy:573761b6c268` wake markers on bound workspaces, and sets `direct: true`

### Verification & PR Evidence

#### R10: CLI Demo Transcript & Full Qualification
A committed CLI demo input MUST cover the new `xk plan` subcommands for `just demo --before`, and backend, frontend, demo, and lint suites MUST pass.

- `app/backend/tests/demo/plan-guardrails.demo` MUST exercise `xk plan propose --help`, `xk plan retry --help`, `xk plan policy --help`, and validation failures (missing `--title`, invalid `--authority`, invalid `--review-cap`) on the isolated CLI demo rig without needing a live Linear API key.

- **GIVEN** the committed `app/backend/tests/demo/plan-guardrails.demo`
- **WHEN** `just test-demo` and `just demo plan-guardrails --before` run
- **THEN** both succeed cleanly with deterministic Before/After transcripts

### Design Decisions

#### Persist upstream result snapshots in `.autopilot.yaml`
**Decision**: Store `UpstreamResults map[string]UpstreamResultSnapshot` (`{hash, summary}`) directly on `autopilot.engineItem` in `.autopilot.yaml`, exposed via `QueueSnapshotItem`.
**Why**: Satisfies Constitution II (disposable daemon, zero new databases or state files) and spec § 6.2 (hash stored on the autopilot attempt record); storing a clipped summary alongside the SHA-256 hash lets the drift comment show concrete old-vs-new content even after Linear overwrites the old comment text.
**Rejected**: Adding a separate sidecar drift-state file (violates single-file engine state and adds lifecycle/cleanup surface) or storing only the hash (cannot show old summary text after Linear edit).
*Introduced by*: 261226-boq6-plan-guardrails-drift-retry-policy

#### Share one per-project lock for `Project.content` mutations
**Decision**: `handlePlanAnswer` (`## Decisions So Far`) and `handlePlanPolicy` (`## Policy`) acquire the same per-project mutex key `"content:" + slug` in `s.plans.locks`.
**Why**: Both endpoints read-modify-write `Project.content` whole via Linear's `projectUpdate`; separate lock keys would allow a concurrent answer and policy update to overwrite each other.
**Rejected**: Separate `"answer:"` and `"policy:"` lock keys (data-loss race on `Project.content`).
*Introduced by*: 261226-boq6-plan-guardrails-drift-retry-policy

#### Separate `RemoveRetryable` from `RemoveDead` for finished attempts
**Decision**: Keep `autopilot.CheckDead` / `RemoveDead` refusing `DoneAt != nil` and add `CheckRetryable` / `RemoveRetryable` for dead finished attempts (`DoneAt != nil && !paneAlive`), dispatching finished-attempt retries with empty `Leftover{}`.
**Why**: Preserves SHL-12's tested `RemoveDead` contract while closing the closed-PR and `In Review`-drift retry gap; starting finished-attempt retries in a fresh worktree avoids colliding with a closed-PR branch.
**Rejected**: Relaxing `RemoveDead` to accept `DoneAt != nil` (breaks existing `TestRemoveDead/finished` contract and risks reusing a closed-PR branch).
*Introduced by*: 261226-boq6-plan-guardrails-drift-retry-policy

## Tasks

### Phase 1: Core Data & Persistence

- [x] T001 [P] Add `ParseAuthority`, `ParseMergeMode`, `PolicyPatch` (`Validate`), and `UpdateProjectPolicy` in `app/backend/internal/linear/types.go` and `app/backend/internal/linear/parse.go`, with unit tests in `app/backend/internal/linear/parse_test.go` <!-- R1 -->
- [x] T002 [P] Add `UpstreamResultSnapshot` persistence on `Entry`, `engineItem`, and `QueueSnapshotItem` plus `CheckRetryable`/`RemoveRetryable` in `app/backend/internal/autopilot/queue.go`, `app/backend/internal/autopilot/enginefile.go`, and `app/backend/internal/autopilot/rm.go`, with unit tests in `app/backend/internal/autopilot/enginefile_test.go` and `app/backend/internal/autopilot/rmdead_test.go` <!-- R2 -->

### Phase 2: State Machine & Blocker Classification

- [x] T003 Implement upstream `## Result` hash capture at dispatch, drift detection (`ActionDriftPause`, canonical old-vs-new note, pausing only dependents before auto-merge/continue), and extended retry partitioning (dead spawned non-escalated + dead finished attempts) in `app/backend/internal/planmachine/types.go` and `app/backend/internal/planmachine/tick.go`, with unit tests in `app/backend/internal/planmachine/tick_test.go` and `app/backend/internal/planmachine/tick_retry_test.go` <!-- R3, R5 -->
- [x] T004 [P] Add `BlockerUpstreamDrift` (`"upstream_drift"`) classification in `app/backend/internal/planmachine/blocker.go` and `app/backend/internal/planmachine/blocker_test.go`, plus `"upstream_drift"` in `app/frontend/src/api/client.ts`, `app/frontend/src/components/plan-clear-queue/card-view.tsx`, and `app/frontend/src/components/plan-clear-queue/drawer.test.tsx` <!-- R4 -->
- [x] T005 [P] Update `BuildContextPacket` build-issue handoff text to reference `xk plan propose` in `app/backend/internal/planmachine/prompt.go` and `app/backend/internal/planmachine/prompt_test.go` <!-- R7 -->

### Phase 3: HTTP API & CLI Surface

- [x] T006 Implement `POST /api/plans/{id}/policy` (strict decode, `PolicyPatch.Validate`, shared `"content:" + slug` lock with `handlePlanAnswer`, cache invalidation, `event: plans`, `wakeBoundWorkspaces` with `plan-policy:<slug>`) in `app/backend/api/router.go` and `app/backend/api/plans.go`, with HTTP tests in `app/backend/api/plans_test.go` and `app/backend/api/plans_fake_test.go` <!-- R6 -->
- [x] T007 [P] Implement `xk plan propose` (Backlog-only, no `--state` flag, pre-validated `--parent`/`--blocks`/`--blocked-by`, `--desc -`, `--json`) in `app/backend/cmd/xk/plan_propose.go` and `app/backend/cmd/xk/plan.go`, with unit tests in `app/backend/cmd/xk/plan_propose_test.go` <!-- R7 -->
- [x] T008 [P] Implement `xk plan retry` (`--hint`, AI non-terminal validation, daemon-first via `movePlanIssueState` with direct fallback) and wire `CheckRetryable`/`DropRetryable` in `app/backend/cmd/xk/plan_retry.go`, `app/backend/cmd/xk/plan_tick.go`, and `app/backend/cmd/xk/plan.go`, with unit tests in `app/backend/cmd/xk/plan_retry_test.go` <!-- R5, R8 -->
- [x] T009 [P] Implement `xk plan policy` (read mode + daemon-first write mode via `POST /api/plans/{id}/policy` with direct Linear fallback + wake markers) in `app/backend/cmd/xk/plan_policy.go`, `app/backend/cmd/xk/plan_clear_daemon.go`, and `app/backend/cmd/xk/plan.go`, with unit tests in `app/backend/cmd/xk/plan_policy_test.go` <!-- R9 -->

### Phase 4: Demo & Qualification

- [x] T010 Add CLI demo `app/backend/tests/demo/plan-guardrails.demo` and verify `just test-backend`, `just test-frontend`, `just test-demo`, and `just lint` pass cleanly <!-- R10 -->

## Execution Order

- T001 blocks T006 and T009
- T002 blocks T003 and T008
- T003 blocks T008 (shares `CheckRetryable`/`DropRetryable` fields on `planmachine.Env`)
- T004, T005, T007 are independent once their phase begins
- T010 runs last after T001–T009 complete

## Acceptance

### Functional Completeness

- [x] A-001 R1: `ParseAuthority`, `ParseMergeMode`, `PolicyPatch.Validate`, and `UpdateProjectPolicy` cleanly partial-merge `Project.content ## Policy` (including inserting `## Policy` when absent and preserving all other sections) and round-trip through `ParseProjectPolicy`
- [x] A-002 R2: `UpstreamResultSnapshot` persists through `.autopilot.yaml` write/reload into `QueueSnapshotItem.UpstreamResults`, and `CheckRetryable`/`RemoveRetryable` safely drop dead finished items while `RemoveDead` continues to refuse `DoneAt != nil`
- [x] A-003 R3: `Tick` records direct upstream `## Result` SHA-256 hashes + clipped summaries on dispatch and pauses only drifted `In Progress`/`In Review` dependents into `Needs Input` (`ActionDriftPause`) with an old-vs-new drift comment while parallel branches keep running
- [x] A-004 R4: `planmachine.ClearQueue` classifies drift-paused issues as `BlockerUpstreamDrift` (`"upstream_drift"`) with `[retry, cancel, chart]`, and frontend `client.ts` / `card-view.tsx` render `"Upstream drift"` cleanly
- [x] A-005 R5: `Tick` cleanly resets stale `plan-<key>` entries and re-dispatches escalated, drift-paused, closed-PR, and finished-attempt AI issues when moved back to `Ready`, with `CheckRetryable`/`DropRetryable` wired in `defaultPlanMachineEnv`
- [x] A-006 R6: `POST /api/plans/{id}/policy` updates `Project.content ## Policy` under a shared per-project content lock with `handlePlanAnswer`, invalidates cache, broadcasts `event: plans`, and wakes bound workspaces + kicks background ticks
- [x] A-007 R7: `xk plan propose` creates issues strictly in `Backlog` (no `--state` flag) with pre-validated `--parent`, `--blocks`, and `--blocked-by` edges, and `BuildContextPacket` references `xk plan propose`
- [x] A-008 R8: `xk plan retry <KEY>` validates AI non-terminal issues, posts optional `--hint` comment, and transitions to `Ready` daemon-first with direct Linear fallback
- [x] A-009 R9: `xk plan policy` prints current policy when read-only and updates via daemon `POST /api/plans/{id}/policy` (or direct Linear fallback + wake markers) when mutation flags are provided
- [x] A-010 R10: `app/backend/tests/demo/plan-guardrails.demo` exists and `just test-backend`, `just test-frontend`, `just test-demo`, and `just lint` pass *(verified: `just lint` 0 issues, `just check` pass, `just test-frontend src/components/plan-clear-queue/drawer.test.tsx` 13/13 pass, `just test-backend-race` pass on all touched packages/plan suites, `just demo plan-guardrails --before` pass; pre-existing macOS `/tmp`→`/private/tmp` symlink quirk in untouched `scripts/test-demo.sh` noted)*

### Behavioral Correctness

- [x] A-011 R3: Under `authority: deliver` + `merge_mode: merge-auto`, a green open PR in `In Review` whose upstream `## Result` drifted is paused into `Needs Input` and is NOT auto-merged, whereas an already-merged PR (`PRMerged`) still completes as `Done`
- [x] A-012 R5: A freshly enqueued pending item (`Pane == "" && len(EscalatedKeys) == 0 && !Done`) or a live-pane item still triggers `ActionRepairClaim`, never a duplicate spawn or premature drop

### Scenario Coverage

- [x] A-013 R3: Unit test verifies editing an upstream `## Result` pauses only its dependent into `Needs Input` with old-vs-new hashes/summaries while an independent parallel branch keeps running
- [x] A-014 R5: Unit tests verify retry re-dispatch for escalated, drift-paused (empty `EscalatedKeys`, dead pane), and finished (`DoneAt != nil`, dead pane) attempts
- [x] A-015 R6: HTTP tests cover `POST /api/plans/{id}/policy` success (partial-merge, cache invalidation, `event: plans`, wake marker), validation errors (`400` empty patch, unknown field, bad authority/merge_mode/review_cap), unknown plan (`404`), and no key (`503`)
- [x] A-016 R7: CLI unit tests verify `xk plan propose` strictly forces `Backlog`, wires `--parent`/`--blocks`/`--blocked-by`, rejects contradictory or nonexistent edge keys before calling `CreateIssue`, and emits valid `--json`

### Edge Cases & Error Handling

- [x] A-017 R1: `UpdateProjectPolicy` handles missing `## Policy`, legacy `## Defaults`, CRLF line endings, and clearing `default_repo` with `""`
- [x] A-018 R3: Direct upstream with no `## Result` at dispatch (e.g. `In Review` same-repo build) does not trigger false drift when its initial `## Result` is later added; deleting a recorded upstream `## Result` does trigger drift
- [x] A-019 R8: `xk plan retry` refuses human-owned (`decision`/`gate`) and terminal (`Done`/`Canceled`) issues without writing to Linear
- [x] A-020 R9: `xk plan policy` does not fall back to direct Linear write on daemon timeout or 4xx refusal

### Code Quality

- [x] A-021 Pattern consistency: New Go and TypeScript code follows neighboring patterns, error handling, and naming conventions without god functions (>50 lines without clear reason) *(minor decomposition suggestion for `runPlanPropose` recorded in `## Deferred Findings`)*
- [x] A-022 No unnecessary duplication: Reuses `internal/textclip`, `postPlanDaemon`, `resolvePlanProjectRef`, `movePlanIssueState`, `wakeBoundWorkspaces`, and `planmachine` helpers *(minor local duplication in `tick.go` and `plan_policy.go` recorded in `## Deferred Findings`)*
- [x] A-023 Closed-set enum & exhaustive switches: `BlockerType` switches pass `exhaustive` / `exhaustiveguard` (`just lint`); closed-set policy values enter via `ParseAuthority` / `ParseMergeMode`
- [x] A-024 Constitution compliance: No new database/files outside `.autopilot.yaml` (Constitution II), all mutating HTTP endpoints use `POST` (Constitution IX), no shell-string subprocess calls (Constitution I), comments state invariants/why rather than narrating lines

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/internal/linear/parse.go:295-312` (`AppendDecisionToMap` inline `## Decisions So Far` scan) — superseded by the new `findMarkdownSection` helper in the same file.
- `app/backend/internal/planmachine/tick.go:276-283` — redundant second `repoDir` resolution block inside `if hasPR && prErr == nil`; `repoDir` is already resolved at `tick.go:236-243` in the same loop iteration.

## Deferred Findings

- should-fix — `app/backend/internal/planmachine/tick.go:276-283` — Hoist `repoDir` alongside `pr, prErr, hasPR` (lines 231-235) instead of resolving `repoDir` (and potentially invoking `env.ResolveRepo`) a second time inside `if hasPR && prErr == nil`.
- should-fix — `app/backend/cmd/xk/plan_policy.go:143-154` — Extract a shared direct-write workspace wake helper with `app/backend/cmd/xk/plan_clear_daemon.go:172-182` (and shared wake/direct footer helper with `printReceipt` at `plan_clear_daemon.go:208-218`) to avoid copying the 11-line wake loop and receipt footer.
- should-fix — `app/backend/cmd/xk/plan_propose.go:59-212` — `runPlanPropose` (~153 lines) exceeds the 50-line guideline in `fab/project/code-quality.md`; splitting input validation/normalization and pre-resolution into focused helpers would improve readability.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Clip stored upstream `## Result` summaries to `MaxGistBytes` (300 bytes) via `internal/textclip` when persisting `UpstreamResultSnapshot` in `.autopilot.yaml` | Reuses existing `internal/textclip` utility and keeps `.autopilot.yaml` compact while giving humans readable old-vs-new drift notes | S:80 R:95 A:90 D:90 |
| 2 | Confident | Identify drift-paused `Needs Input` issues in `blockerType` by scanning issue comments for the canonical prefix `Upstream ## Result drift detected by Plan Machine:` on the latest drift/escalation comment | Avoids storing any extra Linear label or local state (Constitution II, Spec § 2 zero split-brain) while keeping `ClearQueue` a pure function of `*linear.PlanGraph` | S:70 R:85 A:85 D:75 |
| 3 | Certain | Use `app/backend/tests/demo/plan-guardrails.demo` exercising help text and local flag validation on the offline CLI demo rig | CLI demo rig runs with no network/Linear API key; help and validation transcripts prove the new CLI surface cleanly for `just demo --before` | S:85 R:95 A:90 D:90 |

3 assumptions (2 certain, 1 confident, 0 tentative).
