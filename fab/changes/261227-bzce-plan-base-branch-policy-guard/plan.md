# Plan: End-to-End `base_branch` Policy Support & Fail-Closed PR Base Guard in Plan Machine

**Change**: 261227-bzce-plan-base-branch-policy-guard
**Intake**: `intake.md`

## Requirements

### Linear Policy: `base_branch` Model, Parsing, Validation & Mutation

#### R1: Linear `## Policy` `base_branch` Model, Validation, Parsing, and Partial-Merge
`linear.ProjectPolicy` SHALL carry `BaseBranch string` (`json:"base_branch,omitempty"`), and `linear.PolicyPatch` SHALL carry `BaseBranch *string` (`json:"base_branch,omitempty"`). `linear.ValidateBaseBranch(raw string) error` SHALL accept `""` (clearing the key) and valid git branch names, and MUST reject unsafe branch names including whitespace, control characters, `..`, leading `-`, backticks, forbidden git ref characters (`~`, `^`, `:`, `?`, `*`, `[`, `\`), leading/trailing `/` or `.`, `//`, `@{`, `.lock` components, bare `@`, `HEAD`, and lengths exceeding `validate.MaxGitRefLength` (256). `PolicyPatch.Validate()` SHALL include `BaseBranch` in its required-field check and validate non-nil values via `ValidateBaseBranch`. `ParseProjectPolicy` SHALL parse `- **base_branch:** \`<branch>\`` inside `## Policy` / `## Defaults` and ignore invalid hand-edited values. `UpdateProjectPolicy` SHALL partial-merge `base_branch` into `## Policy` and remove the bullet when patched to `""`, preserving other sections and unpatched bullets.

- **GIVEN** Linear `Project.content` containing `- **base_branch:** \`feat/unified-op\`` under `## Policy`
- **WHEN** `ParseProjectPolicy` runs
- **THEN** `ProjectPolicy.BaseBranch` equals `"feat/unified-op"`
- **AND** an invalid hand-edited value such as `- **base_branch:** \`../bad\`` parses as `""`

- **GIVEN** a `PolicyPatch` with `BaseBranch` set to `""` or an unsafe ref (`"-flag"`, `"a..b"`, `"bad branch"`, `"a\nb"`, ``"a`b"``)
- **WHEN** `PolicyPatch.Validate()` runs
- **THEN** `""` passes validation and `UpdateProjectPolicy` removes any existing `base_branch` bullet
- **AND** every unsafe ref returns a validation error

#### R2: CLI (`xk plan policy`, `xk plan show`) and HTTP API (`POST /api/plans/{id}/policy`, `GET /api/plans/{id}`)
`xk plan policy` SHALL expose `--base-branch <branch>` to set or clear (`""`) `base_branch`, validate it before writing, print `base_branch` in read and write human outputs and JSON envelopes, and `xk plan show` SHALL display `base_branch` when set. `POST /api/plans/{id}/policy` SHALL accept `base_branch` in its strict JSON body, return `400` on invalid branch names, clear `base_branch` on `""`, and return the updated `ProjectPolicy` (and `GET /api/plans/{id}` SHALL include `base_branch` on `project.policy`). `cmd/xk/skill/plan.md` SHALL document `base_branch` under `## Policy`.

- **GIVEN** a bound Linear plan
- **WHEN** `xk plan policy --base-branch release/v3.27` or `POST /api/plans/{id}/policy` with `{"base_branch":"release/v3.27"}` runs
- **THEN** `## Policy` in Linear is updated with `- **base_branch:** \`release/v3.27\`` and the response policy carries `base_branch: "release/v3.27"`
- **AND** passing `--base-branch ""` or `{"base_branch":""}` removes the `base_branch` bullet

- **GIVEN** an invalid `base_branch` value such as `"bad..ref"` or `"-x"`
- **WHEN** passed to `xk plan policy --base-branch` or `POST /api/plans/{id}/policy`
- **THEN** the CLI exits with usage error and the HTTP endpoint returns `400 Bad Request` without calling Linear

### Plan Machine: Dispatch, Context Packet & Fail-Closed PR Base Guard

#### R3: Dispatch `entry.Base`, `AutoMerge` Alignment, and Context Packet Guidance
In `planmachine.Tick` Stage 5, for `build` dispatches (`iss.Kind == linear.KindBuild`), `entry.Base` SHALL be set to `policy.BaseBranch` when `policy.BaseBranch != ""`, EXCEPT when `stackStrategy == autopilot.StackStrategyStacked && len(needsCodeFrom) > 0`, where `entry.Base` MUST be omitted (`""`) so Autopilot stacks on the upstream PR branch without conflicting with `NeedsCodeFrom`. Non-build dispatches (`research`, `prototype`) MUST leave `entry.Base` empty. `entry.AutoMerge` SHALL be `true` only when `policy.Authority == linear.AuthorityDeliver && iss.Kind == linear.KindBuild` and either `effMode == linear.MergeModeMergeAuto` or (`effMode == linear.MergeModeIntegrationBranch && policy.BaseBranch != ""`). `BuildContextPacket` SHALL include `- Base branch: \`<base_branch>\`` under `## Policy` when `policy.BaseBranch != ""`, and for `build` issues SHALL instruct workers to open PRs targeting `<base_branch>` (e.g. `gh pr create --base <base_branch>`) and note that fab changes inherit `base_branch` from spawn.

- **GIVEN** a plan with `base_branch: "feat/unified-op"` and an unblocked `build` issue
- **WHEN** `Tick` dispatches the issue under `merge-auto`, `integration-branch`, `cherry-pick-ladder`, or `stacked-prs` with zero `In Review` same-repo blockers
- **THEN** `entry.Base` equals `"feat/unified-op"` and `BuildContextPacket` contains `- Base branch: \`feat/unified-op\`` and `--base feat/unified-op` guidance

- **GIVEN** a plan with `base_branch: "feat/unified-op"`, `merge_mode: "stacked-prs"`, and a `build` issue blocked by 1 `In Review` same-repo `build` issue
- **WHEN** `Tick` dispatches the dependent issue
- **THEN** `entry.StackStrategy == autopilot.StackStrategyStacked`, `len(entry.NeedsCodeFrom) == 1`, and `entry.Base == ""`

- **GIVEN** a plan with `base_branch: "feat/unified-op"` and a `research` or `prototype` issue
- **WHEN** `Tick` dispatches the issue
- **THEN** `entry.Base == ""`

#### R4: `PRInfo.BaseRefName` and `GHPRProbe` `baseRefName` Extraction
`planmachine.PRInfo` (`types.go`) SHALL include `BaseRefName string` (`json:"base_ref_name,omitempty"`). `GHPRProbe.FindIssuePR` (`prprobe.go`) SHALL include `baseRefName` in the `--json` field list for both `gh pr view` and `gh pr list`, and `ghPRPayload.toPRInfo()` SHALL populate `PRInfo.BaseRefName`.

- **GIVEN** a `gh` JSON payload containing `"baseRefName": "feat/unified-op"`
- **WHEN** `ghPRPayload.toPRInfo()` converts it
- **THEN** `PRInfo.BaseRefName` equals `"feat/unified-op"`

#### R5: Fail-Closed PR Base Safety Guard and `integration-branch` Auto-Merge
During `Tick` Stage 2 reconciliation of an open PR (`PROpen`):
1. Whenever `policy.BaseBranch != ""` and `pr.BaseRefName != ""` and `pr.BaseRefName != policy.BaseBranch`, `Tick` MUST refuse auto-merge (even under `authority: deliver` with green non-draft checks), MUST NOT mark the issue `In Review`, and MUST escalate the issue to `Needs Input` (`ActionEscalate`) with a comment naming the actual and expected base branches (`PR #<N> ... targets \`<actual>\`, expected base_branch \`<expected>\``).
2. Under `authority: deliver` with `!pr.IsDraft && pr.ChecksGreen`:
   - `merge-auto` SHALL permit squash auto-merge when `policy.BaseBranch == ""` OR `pr.BaseRefName == policy.BaseBranch` (refusing auto-merge fail-closed when `policy.BaseBranch != ""` and `pr.BaseRefName == ""`).
   - `integration-branch` SHALL permit squash auto-merge ONLY when `policy.BaseBranch != ""` AND `pr.BaseRefName == policy.BaseBranch` (never auto-merging into the default branch when `policy.BaseBranch == ""`).

- **GIVEN** a plan with `authority: deliver`, `merge_mode: merge-auto`, `base_branch: "feat/unified-op"`, and an open green non-draft PR #42 with `BaseRefName: "main"`
- **WHEN** `Tick` runs
- **THEN** `MergePR` is NOT called, the issue moves to `Needs Input` with `ActionEscalate`, and the comment names `PR #42`, `main`, and `feat/unified-op`

- **GIVEN** a plan with `authority: deliver`, `merge_mode: integration-branch` (or `merge-auto`), `base_branch: "feat/unified-op"`, and an open green non-draft PR #43 with `BaseRefName: "feat/unified-op"`
- **WHEN** `Tick` runs
- **THEN** `MergePR` squash-merges PR #43 and marks the issue `Done`

- **GIVEN** a plan with `authority: deliver`, `merge_mode: integration-branch`, `base_branch: ""`, and an open green non-draft PR #44 targeting `"main"`
- **WHEN** `Tick` runs
- **THEN** `MergePR` is NOT called and the issue transitions to `In Review` (never auto-merged silently)

### Frontend: `/plan/$id` Policy Visibility

#### R6: `/plan/$id` `base_branch` Type, Header Badge, and `PlanMapDrawer`
`PlanProjectPolicy` and `PlanPolicyPatch` in `app/frontend/src/api/client.ts` SHALL include optional `base_branch?: string`. When `detail.project.policy?.base_branch` is non-empty, `/plan/$id` SHALL render a compact `base: <branch>` badge in the desktop header (`plan-page.tsx`, `data-testid="plan-base-branch-badge"`) and in the mobile header strip (`mobile-plan-view.tsx`, `data-testid="mobile-plan-base-branch-badge"`), and `PlanMapDrawer` (`plan-map-drawer.tsx`) SHALL list `base_branch: <branch>` under `## Policy (Live)`. When unset, the badge and list item MUST be omitted.

- **GIVEN** a `PlanDetail` whose `project.policy.base_branch` is `"feat/unified-op"`
- **WHEN** `/plan/$id` renders and the Map drawer is opened
- **THEN** the header displays `base: feat/unified-op` and `PlanMapDrawer` displays `base_branch: feat/unified-op` under `## Policy (Live)`
- **AND** when `base_branch` is unset, neither element is rendered

## Tasks

### Phase 1: Linear Policy Model, CLI & API

- [x] T001 Implement `BaseBranch` on `ProjectPolicy` / `PolicyPatch`, `ValidateBaseBranch`, `ParseProjectPolicy`, and `UpdateProjectPolicy` with unit tests in `app/backend/internal/linear/types.go`, `app/backend/internal/linear/parse.go`, and `app/backend/internal/linear/parse_test.go` <!-- R1 -->
- [x] T002 Wire `--base-branch` in `app/backend/cmd/xk/plan_policy.go`, display `base_branch` in `app/backend/cmd/xk/plan.go`, document it in `app/backend/cmd/xk/skill/plan.md`, and add CLI + HTTP policy tests in `app/backend/cmd/xk/plan_policy_test.go` and `app/backend/api/plans_test.go` <!-- R2 -->

### Phase 2: Plan Machine Dispatch, Context Packet & Fail-Closed PR Base Guard

- [x] T003 [P] Add `BaseRefName` to `PRInfo` (`app/backend/internal/planmachine/types.go`) and extract `baseRefName` in `GHPRProbe` (`app/backend/internal/planmachine/prprobe.go`) with unit tests in `app/backend/internal/planmachine/prprobe_test.go` <!-- R4 -->
- [x] T004 Wire `entry.Base`, `autoMerge` alignment, `BuildContextPacket` base-branch guidance, and fail-closed PR base guard / `integration-branch` auto-merge rules in `app/backend/internal/planmachine/tick.go` and `app/backend/internal/planmachine/prompt.go`, with unit tests in `app/backend/internal/planmachine/prompt_test.go` and `app/backend/internal/planmachine/tick_test.go` <!-- R3, R5 -->

### Phase 3: Frontend `/plan/$id` Visibility

- [x] T005 [P] Add `base_branch?: string` to `PlanProjectPolicy` / `PlanPolicyPatch` in `app/frontend/src/api/client.ts`, render the compact `base: <branch>` badge in `app/frontend/src/components/plan/plan-page.tsx` and `app/frontend/src/components/plan/mobile-plan-view.tsx`, list `base_branch` in `app/frontend/src/components/plan/plan-map-drawer.tsx`, and add unit tests in `app/frontend/src/components/plan/plan-page.test.tsx` <!-- R6 -->

## Execution Order

- T001 blocks T002 and T004
- T003 blocks T004 (can run in parallel with T001–T002)
- T005 is independent of Go backend implementation and can run in parallel

## Acceptance

### Functional Completeness

- [x] A-001 R1: `ProjectPolicy.BaseBranch`, `PolicyPatch.BaseBranch`, `ValidateBaseBranch`, `ParseProjectPolicy`, and `UpdateProjectPolicy` parse, validate, upsert, and clear `base_branch` cleanly
- [x] A-002 R2: `xk plan policy --base-branch`, `xk plan show`, `cmd/xk/skill/plan.md`, and `POST /api/plans/{id}/policy` / `GET /api/plans/{id}` support setting, displaying, and clearing `base_branch`
- [x] A-003 R3: `Tick` sets `entry.Base = policy.BaseBranch` for `build` dispatches (omitting when `stackStrategy == StackStrategyStacked && len(needsCodeFrom) > 0` and for non-build kinds), aligns `entry.AutoMerge`, and `BuildContextPacket` emits `base_branch` policy and PR base guidance
- [x] A-004 R4: `PRInfo.BaseRefName` is populated from `gh` JSON `baseRefName` in `GHPRProbe`
- [x] A-005 R5: `Tick` refuses auto-merge and escalates to `Needs Input` on mismatched `BaseRefName`, permits `deliver` auto-merge for matching `BaseRefName` under both `merge-auto` and `integration-branch`, and never auto-merges `integration-branch` without `base_branch`
- [x] A-006 R6: `/plan/$id` shows compact `base: <branch>` badge in header (desktop + mobile) and `base_branch` under `## Policy (Live)` in `PlanMapDrawer` when set, and omits both when unset

### Behavioral Correctness

- [x] A-007 R5: Existing `authority: deliver` + `merge-auto` behavior with unset `base_branch` continues to auto-merge green non-draft PRs unchanged, while `integration-branch` without `base_branch` never auto-merges
- [x] A-008 R3: Diamond DAG fallback (`stacked-prs` with >1 `In Review` same-repo blockers falling back to `cherry-pick`) still sets `entry.Base = policy.BaseBranch`

### Scenario Coverage

- [x] A-009 R1: Unit tests in `app/backend/internal/linear/parse_test.go` cover parsing, validation (safe + unsafe refs + empty clear), and `UpdateProjectPolicy` upsert/update/clear
- [x] A-010 R2: Unit tests in `app/backend/cmd/xk/plan_policy_test.go` and `app/backend/api/plans_test.go` cover `--base-branch` and `POST /api/plans/{id}/policy` set, clear, and invalid rejection
- [x] A-011 R3: Unit tests in `app/backend/internal/planmachine/prompt_test.go` and `tick_test.go` cover `entry.Base` dispatch, stacked-prs omission, non-build omission, and context packet guidance
- [x] A-012 R4: Unit tests in `app/backend/internal/planmachine/prprobe_test.go` cover `baseRefName` extraction into `PRInfo.BaseRefName`
- [x] A-013 R5: Unit tests in `app/backend/internal/planmachine/tick_test.go` cover wrong-base escalation & auto-merge refusal, matching-base auto-merge (`merge-auto` and `integration-branch`), `integration-branch` without `base_branch`, and empty `BaseRefName` fail-closed refusal
- [x] A-014 R6: Unit tests in `app/frontend/src/components/plan/plan-page.test.tsx` cover header badge presence/absence and `PlanMapDrawer` `base_branch` row

### Edge Cases & Error Handling

- [x] A-015 R1: Whitespace-only non-empty `base_branch` (e.g. `"   "`) is rejected by `ValidateBaseBranch` rather than silently treated as empty clear, and malformed Linear Markdown `base_branch` parses as `""`
- [x] A-016 R5: When `policy.BaseBranch != ""` and `pr.BaseRefName == ""` (probe omitted base ref), `Tick` refuses auto-merge fail-closed without false-escalating

### Code Quality

- [x] A-017 Pattern consistency: New code matches existing `internal/linear`, `internal/planmachine`, `cmd/xk`, `api`, and `components/plan/` conventions and passes `just test-backend`, `just test-frontend`, and lint/typecheck
- [x] A-018 No unnecessary duplication: Reuses existing `autopilot.Entry.Base`, `linear.UpdateProjectPolicy` partial-merge, and `decodePlanBodyStrict` without duplicating logic
- [x] A-019 Subprocess safety: All `gh` invocations remain `exec.CommandContext` with bounded timeout and explicit argv slices (Constitution I)
- [x] A-020 Type safety: Frontend uses typed `PlanProjectPolicy` / `PlanPolicyPatch` without unsafe `as` casts

### Security

- [x] A-021 R1: `ValidateBaseBranch` blocks flag injection (leading `-`), path/range traversal (`..`, `//`, `@{`, `.lock`), whitespace, control chars, and Markdown backtick injection before values reach `Project.content`, `autopilot`, `git`, or `gh`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Deferred Findings

- should-fix — `app/backend/internal/linear/parse.go:15,51-84` — `reuse-existing-utility`: `ValidateBaseBranch` defines a local `maxBaseBranchLength = 256` constant and reimplements the git-ref checks already in `validate.ValidateGitRef` (`app/backend/internal/validate/validate.go:789-833`, `validate.MaxGitRefLength`); delegating shared checks to `validate.ValidateGitRef(raw, "base_branch")` and keeping only branch-specific rejections (`@`, `HEAD`, `` ` ``, `~`, `^`) would avoid duplicating ref-validation logic.
- scope — `app/backend/internal/planmachine/tick.go:333-341` — In a `stacked-prs` plan with `base_branch` set, R3 omits `entry.Base` when `len(needsCodeFrom) > 0` so Autopilot opens the stacked child PR targeting its upstream PR branch (`needsCodeFrom[0]`), while Stage 2's wrong-base guard (per R5) unconditionally escalates any open PR whose `pr.BaseRefName != policy.BaseBranch` to `Needs Input`; exempting valid stacked child PRs targeting `apItem.NeedsCodeFrom[0]` would require amending R5.
- scope — `app/backend/internal/autopilot/prtrack.go:62-97` — When `planmachine.Tick` dispatches with `entry.Base != ""` and `entry.AutoMerge = true`, Autopilot's `trackPR` does not check `baseRefName == a.Base` before stamping `Attempt.PR.Then = prTrackThen`, and `internal/operator/check_probe.go` / `brief_rules.md` do not probe or verify `baseRefName` against `a.Base` before Operator LLM auto-merge; adding a matching fail-closed guard in Autopilot/Operator requires a new requirement outside R1–R6.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Reject whitespace-only non-empty `base_branch` strings (like `"   "`) rather than trimming to `""`, matching `owner_host` validation | Prevents accidental clearing from malformed whitespace input; explicit `""` clears | S:80 R:90 A:95 D:90 |
| 2 | Confident | Format wrong-base escalation comment as `Escalated by Plan Machine: PR #<N> (<url>) targets \`<actual>\`, expected base_branch \`<expected>\`. Retarget the PR base branch on GitHub and move this issue to Ready.` and action detail as `PR #<N> targets <actual>, expected base_branch <expected>` | Matches existing `Escalated by Plan Machine:` comment convention in `tick.go` and exact `PR #N targets <actual>, expected base_branch <expected>` wording from SHL-89 | S:85 R:95 A:90 D:85 |

2 assumptions (1 certain, 1 confident, 0 tentative).
