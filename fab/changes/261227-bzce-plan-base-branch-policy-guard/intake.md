# Intake: End-to-End `base_branch` Policy Support & Fail-Closed PR Base Guard in Plan Machine

**Change**: 261227-bzce-plan-base-branch-policy-guard
**Created**: 2026-12-27

## Origin

> Issue Brief: SHL-89 — Build: End-to-end base_branch policy support & fail-closed PR base guard in Plan Machine (Plan: Host-Level Unified Operator, `7ecdbd410aff`, https://linear.app/shllai/issue/SHL-89/build-end-to-end-base-branch-policy-support-and-fail-closed-pr-base)
>
> Wire first-class `base_branch` policy support end-to-end through Linear `## Policy`, `planmachine.Tick` (reusing `internal/autopilot`'s existing `Entry.Base` worktree + fab `base_branch` support), PR-base safety checks, CLI/API, and `/plan/$id` visibility:
> - Linear Policy (`internal/linear`, `cmd/xk/plan_policy.go`, `api/plans.go`)
> - Dispatch & Context Packet (`internal/planmachine/tick.go`, `prompt.go`)
> - Fail-Closed PR Base Safety Guard (`internal/planmachine/prprobe.go`, `types.go`, `tick.go`)
> - Frontend `/plan/$id` visibility (`plan-page.tsx`, `plan-map-drawer.tsx`, `api/client.ts`)
> - Unit tests across backend (`internal/linear`, `internal/planmachine`, `cmd/xk`, `api`) and frontend (`plan-page.test.tsx`).

One-shot intake from the SHL-89 issue brief, grounded in an inspection of `internal/linear`, `internal/planmachine`, `internal/autopilot`, `cmd/xk`, `api/plans.go`, and `app/frontend/src/components/plan/`.

## Why

1. **Problem**: Multi-PR plans targeting a long-lived integration or release branch (e.g. `feat/unified-operator` or `release/v3.27`) have no first-class `base_branch` field in Linear's `## Policy`. Although `internal/autopilot` already supports `Entry.Base` (creating worktrees off `origin/<base>`, verifying `origin/refs/heads/<base>`, instructing fab agents to run `fab status set-base-branch <change> <base>`, and instructing plain agents to open PRs against `<base>`), `planmachine.Tick` never populates `Entry.Base`, `BuildContextPacket` never tells workers which base branch to target, `GHPRProbe` does not read `baseRefName`, and `Tick` never checks a PR's target base branch before auto-merging under `authority: deliver`.
2. **Consequence**: Without end-to-end `base_branch` plumbing and a fail-closed PR base guard:
   - Workers branch off `main` and open PRs against `main` instead of the plan's integration branch.
   - Under `authority: deliver`, `Tick` could auto-merge a mis-targeted PR straight into `main` instead of the integration branch, or silently refuse to merge under `integration-branch` mode because `Tick` currently hard-codes `effMode == linear.MergeModeMergeAuto`.
   - Operators and humans have no CLI, HTTP API, or `/plan/$id` UI visibility into which base branch a plan targets.
3. **Why this approach**: Reusing `internal/autopilot`'s existing `Entry.Base` plumbing (while omitting `Base` only when `stackStrategy == StackStrategyStacked && len(needsCodeFrom) > 0`, where Autopilot stacks onto the upstream PR branch and rejects combining `Base` + `NeedsCodeFrom`) avoids duplicating git/worktree logic (Constitution III). Adding `baseRefName` to `GHPRProbe` and enforcing a fail-closed guard in `Tick` guarantees that even if a worker ignores the prompt and opens a PR against the wrong branch, Plan Machine never auto-merges it and immediately escalates to `Needs Input` for human remediation.

## What Changes

### 1. Linear Policy Model, Parser, Validation & Patch (`app/backend/internal/linear/`)

- **`types.go`**:
  - Add `BaseBranch string` (`json:"base_branch,omitempty"`) to `ProjectPolicy`.
  - Add `BaseBranch *string` (`json:"base_branch,omitempty"`) to `PolicyPatch` (nil leaves untouched; `""` clears).
- **`parse.go`**:
  - Add `ValidateBaseBranch(raw string) error` accepting `""` (clears) and validating non-empty git branch names safely before they ever reach `autopilot`, `git`, `gh`, or Markdown `## Policy`:
    - Rejects length > `validate.MaxGitRefLength` (256)
    - Rejects leading `-` (CLI flag injection — Constitution I)
    - Rejects whitespace (`unicode.IsSpace`), control characters (`unicode.IsControl`), backticks (`` ` `` — Markdown fence injection in `## Policy`), and forbidden git ref characters (`~`, `^`, `:`, `?`, `*`, `[`, `\`)
    - Rejects `..`, `@{`, `//`, `/.`, leading or trailing `/` or `.`, `.lock` path components, bare `@`, and `HEAD`
    - Note: a whitespace-only non-empty string such as `"   "` MUST be rejected (not trimmed to `""`), matching `owner_host` validation.
  - Update `PolicyPatch.Validate()`:
    - Include `p.BaseBranch == nil` in the "at least one policy field is required" guard and update the error message to include `base_branch`.
    - When `p.BaseBranch != nil`, call `ValidateBaseBranch(*p.BaseBranch)`.
  - Update `ParseProjectPolicy(content string)`:
    - Add `case "base_branch":` reading `val := extractFirstToken(m[2])`; set `pol.BaseBranch = val` only when `val != "" && ValidateBaseBranch(val) == nil` so hand-edited unsafe values in Linear fail closed to empty.
  - Update `policyPatchEntries(patch PolicyPatch)`:
    - When `patch.BaseBranch != nil`, trim and append `policyPatchEntry{key: "base_branch", value: v, present: v != ""}` so `UpdateProjectPolicy` upserts `- **base_branch:** \`<branch>\`` inside `## Policy` and removes the bullet cleanly when patched to `""`.

### 2. CLI & HTTP API (`app/backend/cmd/xk/`, `app/backend/api/plans.go`)

- **`cmd/xk/plan_policy.go`**:
  - Add `--base-branch <branch>` string flag (`Set base_branch target for build worktrees and PRs (empty string clears it)`).
  - Bind `if cmd.Flags().Changed("base-branch") { patch.BaseBranch = &baseBranch; mutating = true }`.
  - Update `renderPlanPolicyRead` to print `  base_branch:  <value or ->`.
  - Update `renderPlanPolicyWrite` to append ` · base_branch=<val>` when `rec.Policy.BaseBranch != ""`.
- **`cmd/xk/plan.go`**:
  - Update `renderPlanShow` to append ` · base_branch=<val>` when `p.Policy.BaseBranch != ""` (consistent with `default_repo` and `owner_host`).
- **`cmd/xk/skill/plan.md`**:
  - Document `- **base_branch:** \`<branch>\`` under the `## Policy` template example and note `integration-branch` + `base_branch` behavior.
- **`api/plans.go`**:
  - `POST /api/plans/{id}/policy` (`handlePlanPolicy`) already decodes strictly into `linear.PolicyPatch` (`decodePlanBodyStrict`) and returns `linear.ProjectPolicy`, and `GET /api/plans/{id}` already returns `Project.Policy`. Adding `base_branch` to `PolicyPatch` and `ProjectPolicy` exposes `base_branch` over HTTP with strict validation (`400` on invalid branch names, `""` clears).

### 3. Dispatch & Context Packet (`app/backend/internal/planmachine/tick.go`, `prompt.go`)

- **`tick.go` (Stage 5 — Dispatch)**:
  - For `iss.Kind == linear.KindBuild`, populate `entry.Base = policy.BaseBranch` when `policy.BaseBranch != ""` **except** when `stackStrategy == autopilot.StackStrategyStacked && len(needsCodeFrom) > 0` (where Autopilot bases the worktree on the upstream PR branch and rejects combining `Base` + `NeedsCodeFrom` with `base ... conflicts with needs_code_from`).
  - Note: under `stacked-prs` with `len(needsCodeFrom) == 0` (root build in a stacked plan) OR diamond DAG fallback (`len(needsCodeFrom) > 1` -> `stackStrategy = autopilot.StackStrategyCherryPick`), `entry.Base` IS set to `policy.BaseBranch` because Autopilot bases the worktree on `origin/<base>` and cherry-picks `needsCodeFrom`.
  - For non-build kinds (`research`, `prototype`), leave `entry.Base = ""`.
  - Align `autoMerge` on `autopilot.Entry` so Autopilot's inline PR tracking (`prTrackThen` vs `prWatchThen`) matches `Tick`'s auto-merge contract:
    ```go
    autoMerge := policy.Authority == linear.AuthorityDeliver && iss.Kind == linear.KindBuild &&
        (effMode == linear.MergeModeMergeAuto || (effMode == linear.MergeModeIntegrationBranch && policy.BaseBranch != ""))
    ```
  - Include `base=%s` in the dry-run dispatch action detail when `entry.Base != ""` for operator visibility.
- **`prompt.go` (`BuildContextPacket`)**:
  - Under `## Policy`, append `- Base branch: \`<base_branch>\`` when `pol.BaseBranch != ""`.
  - Under `## Completion & Handoff Rule` for `linear.KindBuild`, when `pol.BaseBranch != ""`, add an explicit bullet instructing the worker to open its PR targeting `<base_branch>` (e.g. `gh pr create --base <base_branch>`) and noting that fab changes inherit `base_branch` from spawn (`fab status set-base-branch <change> <base_branch>`).

### 4. Fail-Closed PR Base Safety Guard (`app/backend/internal/planmachine/types.go`, `prprobe.go`, `tick.go`)

- **`types.go`**:
  - Add `BaseRefName string` (`json:"base_ref_name,omitempty"`) to `PRInfo`.
- **`prprobe.go`**:
  - Add `BaseRefName string` (`json:"baseRefName"`) to `ghPRPayload`.
  - Include `baseRefName` in `const fields = "number,url,title,state,headRefName,baseRefName,isDraft,statusCheckRollup"` in `GHPRProbe.FindIssuePR` (used by both `gh pr view` and `gh pr list`).
  - Copy `BaseRefName: p.BaseRefName` in `ghPRPayload.toPRInfo()`.
- **`tick.go` (Stage 2 — Reconcile `case PROpen:`)**:
  - **Fail-closed wrong-base guard (runs BEFORE auto-merge and BEFORE `In Review`, under ALL authorities and merge modes)**:
    ```go
    if policy.BaseBranch != "" && pr.BaseRefName != "" && pr.BaseRefName != policy.BaseBranch {
        note := fmt.Sprintf(
            "Escalated by Plan Machine: PR #%d (%s) targets `%s`, expected base_branch `%s`. Retarget the PR base branch on GitHub and move this issue to Ready.",
            pr.Number, pr.URL, pr.BaseRefName, policy.BaseBranch,
        )
        detail := fmt.Sprintf("PR #%d targets %s, expected base_branch %s", pr.Number, pr.BaseRefName, policy.BaseBranch)
        transitionIssue(i, linear.StateNeedsInput, note, ActionEscalate, detail, pr.URL, "")
        continue
    }
    ```
  - **Fail-closed auto-merge eligibility**:
    ```go
    autoMergeAllowed := func() bool {
        if policy.Authority != linear.AuthorityDeliver || pr.IsDraft || !pr.ChecksGreen {
            return false
        }
        switch effMode {
        case linear.MergeModeMergeAuto:
            return policy.BaseBranch == "" || pr.BaseRefName == policy.BaseBranch
        case linear.MergeModeIntegrationBranch:
            return policy.BaseBranch != "" && pr.BaseRefName == policy.BaseBranch
        default:
            return false
        }
    }
    ```
    - When `policy.BaseBranch != ""` and `pr.BaseRefName == policy.BaseBranch`: permits squash auto-merge under `authority: deliver` for both `merge-auto` and `integration-branch`, recording `fmt.Sprintf("PR #%d merged (deliver + %s)", pr.Number, effMode)` on `ActionMarkDone`.
    - When `policy.BaseBranch != ""` and `pr.BaseRefName == ""` (missing base ref from probe): refuses auto-merge (fail-closed) without crashing, and transitions to `In Review` as normal.
    - When `policy.BaseBranch == ""` and `effMode == linear.MergeModeIntegrationBranch`: never auto-merges into the repo's default branch silently.

### 5. Frontend `/plan/$id` Visibility (`app/frontend/src/`)

- **`api/client.ts`**:
  - Add `base_branch?: string;` to `PlanProjectPolicy` and `PlanPolicyPatch`.
- **`components/plan/plan-page.tsx`**:
  - When `detail.project.policy?.base_branch` is non-empty, render a compact badge in `[data-testid="plan-header"]` next to `plan-authority-badge`:
    - `data-testid="plan-base-branch-badge"`
    - Text: `base: {baseBranch}`
    - Title: `Target base branch for build worktrees and PRs (## Policy base_branch)`
    - Styled consistently with the header pill badges (`rounded border border-border bg-bg-inset px-2 py-0.5 text-[10.5px] font-semibold text-text-primary`).
- **`components/plan/mobile-plan-view.tsx`**:
  - When `detail.project.policy?.base_branch` is non-empty, render a compact `base: {baseBranch}` badge (`data-testid="mobile-plan-base-branch-badge"`) inside the wrapping mobile control strip so mobile `/plan/$id` matches desktop visibility.
- **`components/plan/plan-map-drawer.tsx`**:
  - Under `## Policy (Live)`, render an `<li><code>base_branch: {policy.base_branch}</code></li>` item when `policy.base_branch` is non-empty (matching `default_repo`).

### 6. Unit Tests

- `app/backend/internal/linear/parse_test.go`: parse `base_branch`, `ValidateBaseBranch` / `PolicyPatch.Validate` (valid refs like `feat/unified-op`, `release/v3.27`, empty string clears; reject whitespace, `..`, leading `-`, control chars, backticks, `.lock`, `@{`, `//`), `UpdateProjectPolicy` upsert/update/clear.
- `app/backend/internal/planmachine/prprobe_test.go`: `ghPRPayload.toPRInfo()` populates `BaseRefName`.
- `app/backend/internal/planmachine/prompt_test.go`: `BuildContextPacket` renders `Base branch:` under `## Policy` and PR base guidance for `build` when `BaseBranch != ""`, omits for non-build or empty `BaseBranch`.
- `app/backend/internal/planmachine/tick_test.go`:
  - Dispatch sets `entry.Base = policy.BaseBranch` for `build` issues (and leaves empty for `research`/`prototype`).
  - `stacked-prs` with `needs_code_from` omits `entry.Base`; `stacked-prs` without `needs_code_from` and diamond fallback to `cherry-pick` still set `entry.Base`.
  - Wrong-base open PR (`BaseRefName != policy.BaseBranch`) blocks auto-merge under `deliver` (both `merge-auto` and `integration-branch`) and escalates to `Needs Input` with comment naming actual vs expected base branch.
  - Matching-base open PR (`BaseRefName == policy.BaseBranch`) auto-merges under `deliver` + `merge-auto` AND `deliver` + `integration-branch`.
  - `integration-branch` without `base_branch` does NOT auto-merge (and stamps `AutoMerge = false` on `autopilot.Entry`).
  - `policy.BaseBranch != ""` with empty `BaseRefName` refuses auto-merge (fail-closed).
- `app/backend/cmd/xk/plan_policy_test.go`: `--base-branch` sets, renders in read/write output, clears on `""`, rejects invalid branch names.
- `app/backend/api/plans_test.go`: `POST /api/plans/{id}/policy` sets, clears, rejects invalid `base_branch` (`400`), and `GET /api/plans/{id}` includes `base_branch`.
- `app/frontend/src/components/plan/plan-page.test.tsx`: renders `base: <branch>` badge when `policy.base_branch` is set, omits when unset, and lists `base_branch: <branch>` under `## Policy (Live)` in `PlanMapDrawer`.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document `base_branch` in `ProjectPolicy`/`PolicyPatch`/`UpdateProjectPolicy`, `xk plan policy --base-branch`, `POST /api/plans/{id}/policy`, `entry.Base` dispatch & stacked-prs exclusion, `BuildContextPacket` base guidance, `PRInfo.BaseRefName` & fail-closed PR base guard / `integration-branch` auto-merge rules.
- `hexokit/api-and-sockets`: (modify) Note `base_branch` field on `POST /api/plans/{id}/policy` and `GET /api/plans/{id}` project policy payload.
- `hexokit/ui/routes-and-shell`: (modify) Note the compact `base: <branch>` badge on `/plan/$id` header and `base_branch` row in `PlanMapDrawer`'s `## Policy (Live)`.

## Impact

- **Backend Go packages**: `internal/linear` (`types.go`, `parse.go`, `parse_test.go`), `internal/planmachine` (`types.go`, `prprobe.go`, `prprobe_test.go`, `prompt.go`, `prompt_test.go`, `tick.go`, `tick_test.go`), `cmd/xk` (`plan_policy.go`, `plan_policy_test.go`, `plan.go`, `skill/plan.md`), `api` (`plans.go`, `plans_test.go`).
- **Frontend React/TS**: `app/frontend/src/api/client.ts`, `app/frontend/src/components/plan/plan-page.tsx`, `mobile-plan-view.tsx`, `plan-map-drawer.tsx`, `plan-page.test.tsx`.
- **External integrations**: `gh pr view`/`gh pr list` JSON field list gains `baseRefName`; Linear `Project.content` `## Policy` gains optional `- **base_branch:** \`<branch>\`` bullet (backwards-compatible — omitted when unset).
- **Security**: Branch names are strictly validated before entering Markdown, `autopilot.Entry.Base`, `git`, or `gh` argv (Constitution I).

## Open Questions

None — all requirements are explicitly specified in the SHL-89 brief and align with existing `internal/autopilot`, `internal/linear`, and `internal/planmachine` contracts.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Validate `base_branch` with a dedicated `ValidateBaseBranch` helper rejecting whitespace, control chars, `..`, leading `-`, backticks, forbidden git ref chars, `.lock`, `@{`, `//`, leading/trailing `/` or `.`, `@`, `HEAD`, and >256 bytes, while accepting `""` to clear | Explicit brief requirement + Constitution I + aligns with `internal/validate.ValidateGitRef` and `internal/autopilot.validBranchName` plus Markdown backtick safety | S:85 R:90 A:95 D:90 |
| 2 | Certain | Ignore invalid hand-edited `base_branch` values in `ParseProjectPolicy` (leaving `BaseBranch == ""`) | Matches existing `ParseProjectPolicy` pattern for `authority`, `merge_mode`, and `review_cap` so malformed Linear edits cannot inject unsafe refs | S:75 R:90 A:90 D:85 |
| 3 | Certain | Place `BaseRefName` on `PRInfo` in `internal/planmachine/types.go` and `ghPRPayload` / `GHPRProbe` in `internal/planmachine/prprobe.go` | Codebase splits PR types and `gh` probe across `types.go` and `prprobe.go` (brief referred to `pr.go`) | S:95 R:95 A:100 D:100 |
| 4 | Certain | Enforce fail-closed auto-merge in both `Tick` and `autopilot.Entry.AutoMerge`: require `pr.BaseRefName == policy.BaseBranch` when `policy.BaseBranch != ""` (empty `BaseRefName` refuses auto-merge), and disable auto-merge for `integration-branch` when `policy.BaseBranch == ""` | Explicit brief requirement that `integration-branch` without `base_branch` never auto-merges into default branch and mismatched/unverified PRs never auto-merge | S:85 R:85 A:85 D:80 |
| 5 | Certain | Populate `entry.Base` only for `build` dispatches (omitting for `research`/`prototype` and when `stackStrategy == StackStrategyStacked && len(needsCodeFrom) > 0`) | Explicit brief requirement; `research`/`prototype` produce `## Result` comments without code PRs, and Autopilot rejects combining `Base` + `NeedsCodeFrom` under `stacked` | S:90 R:90 A:90 D:95 |
| 6 | Certain | Display `base_branch` in `xk plan show` (`renderPlanShow`) and document it in `cmd/xk/skill/plan.md` alongside `default_repo` and `owner_host` | Mirrors existing `owner_host` CLI/skill conventions across `cmd/xk/plan.go` and `cmd/xk/skill/plan.md` | S:70 R:90 A:85 D:85 |
| 7 | Confident | Escalate wrong-base PRs via `ActionEscalate` into `Needs Input` without introducing a new `BlockerType` enum value | Brief specifies escalating to `Needs Input` with a descriptive comment; `ClearQueue` already surfaces AI `Needs Input` cards with `[retry, cancel, chart]` actions | S:75 R:85 A:80 D:75 |
| 8 | Confident | Also render the compact `base: <branch>` badge in `mobile-plan-view.tsx`'s wrapping header strip when set | Preserves desktop/mobile `/plan/$id` visibility parity inside the existing flex-wrap strip without adding extra rows | S:65 R:90 A:80 D:75 |

8 assumptions (6 certain, 2 confident, 0 tentative, 0 unresolved).
