# Intake: Plan Machine Guardrails, Drift Detection, Retry & Policy Controls

**Change**: 261226-boq6-plan-guardrails-drift-retry-policy
**Created**: 2026-12-26

## Origin

Initiated from Linear issue **SHL-13** (*Phase 3: Guardrails, adaptation & policy controls — propose, drift detection, retry & merge_mode API*) in the **Plan to Plan** project (`573761b6c268`). One-shot invocation via `/fab-new` with the full SHL-13 issue brief and direct upstream handoff from SHL-12 (#1522).

> Issue Brief: SHL-13 — Phase 3: Guardrails, adaptation & policy controls (propose, drift detection, retry & merge_mode API)
>
> Basic `review_cap` and `authority: explore/deliver` checks already shipped in `SHL-8`/`SHL-10`. Build the remaining safety, adaptation, and policy controls:
> 1. `xk plan propose <project-id>`: Allow agents to propose new issues or multi-PR sub-issues (`--parent <KEY>`, `--blocks`, `--blocked-by`) strictly into `Backlog` (never self-authorized to `Ready`).
> 2. Upstream `## Result` drift detection: Persist direct upstream `## Result` SHA-256 hashes when dispatching an AI issue; if an upstream `## Result` hash changes while a dependent is `In Progress` or `In Review`, pause only that dependent into `Needs Input` with an old-vs-new drift note while parallel branches keep running.
> 3. Escalated-issue retry path: Fix the known gap documented in `docs/memory/hexokit/plan-machine.md` where moving an escalated issue back to `Ready` is never re-dispatched while its old `plan-<key>` Autopilot queue entry still exists (add `xk plan retry <KEY>` and/or clean reset of stale escalated `plan-<key>` entries when a human explicitly re-readies an issue).
> 4. Project policy update API & CLI (needed by `/plan/$id` in `SHL-9`): `POST /api/plans/{id}/policy` + `xk plan policy [<project>] [--merge-mode ...] [--authority ...] [--review-cap ...]` updating `Project.content ## Policy` cleanly, invalidating cache, announcing `event: plans`, and waking bound workspaces.

## Why

1. **Agents currently lack a safe proposal verb:** `xk plan issue create` accepts an arbitrary `--state` flag (allowing an agent to self-authorize work into `Ready`) and cannot wire `--blocks` / `--blocked-by` edges atomically in one call. Even `BuildContextPacket` currently points build agents at `xk plan issue create`. Without a `Backlog`-only `xk plan propose` verb, mid-flight scope expansion or multi-PR splitting risks untracked self-dispatch.
2. **Edited upstream `## Result` comments silently corrupt running dependents:** `linear.ExtractResult` already computes a deterministic SHA-256 hash on every `## Result` comment, but `planmachine.Tick` does not persist those hashes on dispatch or compare them during reconcile. If a human revises an upstream decision or research conclusion while a downstream issue is `In Progress` or `In Review`, the dependent keeps running (or even auto-merges under `authority: deliver`) against stale assumptions.
3. **Retry coverage has remaining gaps and no CLI verb:** Upstream SHL-12 (#1522) shipped automatic dead-attempt retry in `Tick` for unfinished escalated items (`!ap.Done && len(ap.EscalatedKeys) > 0 && !paneAlive`), but two real gaps remain:
   - There is no `xk plan retry <KEY>` CLI command (with optional `--hint`) for humans/operators to retry an escalated, drifted, or stuck AI issue directly from the terminal.
   - Dead attempts that lack Autopilot `EscalatedKeys` (e.g., an issue paused into `Needs Input` for upstream drift or a closed-unmerged PR whose pane exited) currently fall into `ActionRepairClaim` instead of `isRetry`, flipping back to `In Progress` without re-dispatching. Similarly, an attempt whose Autopilot record already has `DoneAt != nil` (e.g., worker opened a PR and Autopilot marked it done, then the PR closed unmerged or upstream drifted while `In Review`) is skipped forever if re-readied because `isRetry` requires `!ap.Done` and `RemoveDead` refuses `DoneAt != nil`.
4. **No programmatic policy update path for CLI or `/plan/$id` (`SHL-9`):** `linear.ParseProjectPolicy` is read-only. Changing `authority`, `merge_mode`, `review_cap`, or `default_repo` currently requires manually editing `Project.content` in Linear web/mobile, with no HTTP route, no cache invalidation, no `event: plans` broadcast, and no workspace wake.

## What Changes

### 1. `xk plan propose [<project-id-or-url>]` (Strictly `Backlog`, Atomic Edge Wiring)

Add a dedicated `propose` subcommand under `xk plan` in `app/backend/cmd/xk/plan.go` (or a new `app/backend/cmd/xk/plan_propose.go` to avoid growing `plan.go`).

- **Signature & Flags:**
  ```
  xk plan propose [<project-id-or-url>] --title <title> [--kind <kind>] [--repo <repo>] [--parent <KEY>] [--desc <text | ->] [--blocks <KEY>]... [--blocked-by <KEY>]... [-L <ws>] [--json]
  ```
  - Resolves `<project-id-or-url>` via `resolvePlanProjectRef` (explicit slug/URL or workspace's `@rk_srv_plan_project`).
  - **No `--state` flag.** Always resolves and passes `linear.StateBacklog` (`Backlog`) to `CreateIssueInput.StateID`. Agents can never self-authorize proposed issues into `Ready`.
  - `--title` required (usage error if empty).
  - `--kind` optional (`build|research|prototype|decision|gate`), validated against known kinds and resolved via `schema.FindGroupedLabelID("kind", kind)`.
  - `--repo` optional, resolved via `schema.FindGroupedLabelID("repo", repo)`.
  - `--desc` supports `-` via `readTextOrStdin` for multi-line Markdown descriptions.
  - `--parent <KEY>` optional, validated with `planIssueKey` and resolved via `client.GetIssue` before creating the issue.
  - `--blocks <KEY>` and `--blocked-by <KEY>` repeatable (`StringSliceVar` / `StringArrayVar`, comma or multi-flag), deduplicated (case-insensitive) and validated + pre-resolved via `client.GetIssue` **before** calling `CreateIssue` so an invalid key fails cleanly without creating an orphan issue.
  - Reject self-contradictory edges (same key in both `--blocks` and `--blocked-by` → usage error).
- **Execution & Output:**
  - Creates the issue in `Backlog` via `client.CreateIssue`.
  - Wires each `--blocks` target via `client.CreateBlockRelation(ctx, created.ID, target.ID)` (`created` blocks `target`) and each `--blocked-by` blocker via `client.CreateBlockRelation(ctx, blocker.ID, created.ID)` (`blocker` blocks `created`).
  - Structured `--json` receipt:
    ```json
    {
      "issue": { "...linear.Issue..." },
      "parent": "SHL-13",
      "blocks": ["SHL-20"],
      "blocked_by": ["SHL-12"],
      "relation_ids": ["rel-1", "rel-2"]
    }
    ```
  - Human output prints the created key, `[Backlog]`, title, URL, and wired edge summary.
- **Context Packet Alignment:** Update `BuildContextPacket` in `app/backend/internal/planmachine/prompt.go` so build issues instruct workers to propose multi-PR/cross-repo sub-issues via `xk plan propose <slug> --parent <KEY> ...` instead of `xk plan issue create`.

### 2. Upstream `## Result` Drift Detection

Persist direct upstream `## Result` SHA-256 hashes (plus a clipped summary for old-vs-new reporting) on the Autopilot attempt record at dispatch, and detect changes during `planmachine.Tick` reconcile.

- **Autopilot Durable Persistence (`app/backend/internal/autopilot/`):**
  - Define `UpstreamResultSnapshot`:
    ```go
    type UpstreamResultSnapshot struct {
        Hash    string `yaml:"hash" json:"hash"`
        Summary string `yaml:"summary,omitempty" json:"summary,omitempty"`
    }
    ```
  - Add `UpstreamResults map[string]UpstreamResultSnapshot` to:
    - `autopilot.Entry` (`json:"-"` — programmatic-only like `Entry.Leftover`, never accepted from stdin JSON so `ParseEntries` with `DisallowUnknownFields` stays unchanged).
    - `engineItem` (`yaml:"upstream_results,omitempty" json:"upstream_results,omitempty"`), preserved through `engineItemFromTracked` / `tracked` / `applyEngineItem` (via `scopeUpstreamResults = "upstream_results"` or preserved on `applyEngineItem` alongside `Worktree`/`BaseSHA`).
    - `autopilot.QueueSnapshotItem` (`UpstreamResults map[string]UpstreamResultSnapshot`), copied out in `SnapshotQueue`.
  - No new files or database (Constitution II): lives in the per-server `.autopilot.yaml` engine file and survives daemon restarts.
- **Recording Hashes at Dispatch (`app/backend/internal/planmachine/tick.go`):**
  - When `Tick` builds `autopilot.Entry` in Step 5 (DISPATCH), collect `directUpstream(g, iss)`.
  - For each direct upstream issue `dep` where `dep.Result != nil && dep.Result.Hash != ""`, store:
    ```go
    UpstreamResultSnapshot{
        Hash:    dep.Result.Hash,
        Summary: clipDriftSummary(dep.Result.Body), // clipped to e.g. 300 bytes via internal/textclip
    }
    ```
    in `entry.UpstreamResults[dep.Identifier]`.
  - Direct upstreams with no `## Result` at dispatch (e.g., an `In Review` same-repo `build` under `stacked-prs`) are not recorded, preventing false drift when that upstream later merges and writes its initial `## Result`.
- **Detecting Drift in Reconcile (`app/backend/internal/planmachine/tick.go`):**
  - Add `ActionDriftPause ActionKind = "drift_pause"` in `app/backend/internal/planmachine/types.go`.
  - During Step 2 (RECONCILE), for every issue in `In Progress` or `In Review` that has `hasAP && len(apItem.UpstreamResults) > 0`:
    - For `build` issues, if the GitHub PR is already verified **`PRMerged`**, complete as `Done` normally (already-merged code is immutable history).
    - **Before** `PROpen` auto-merge / `In Review` continue (and before `research`/`prototype` completion), compare every `(upKey, recorded)` in `apItem.UpstreamResults` against the current `g.Issues` snapshot:
      - Look up `upKey` in `g.Issues` (`byKey[upKey]`).
      - Drift occurred if `up.Result == nil` (result removed) or `up.Result.Hash != recorded.Hash` (result edited).
    - When one or more direct upstreams drifted:
      - Transition **only this dependent** to `Needs Input` (`ActionDriftPause`). Unrelated parallel branches and non-dependents are completely untouched and continue running/dispatching.
      - Post a structured Linear comment starting with a canonical prefix (`Upstream ## Result drift detected by Plan Machine:`) listing each drifted upstream key with old vs. new short SHA-256 (12 chars) and old vs. new clipped `## Result` text, plus recovery guidance (`xk plan retry <KEY>` to restart with the updated result, or cancel).
      - Do **not** auto-merge or mark `Done` in this pass.
- **Clear Queue Blocker Classification (`app/backend/internal/planmachine/blocker.go` + `app/frontend/`):**
  - Add `BlockerUpstreamDrift BlockerType = "upstream_drift"` to `BlockerType` and `ParseBlockerType` (respecting `//exhaustive:enforce` on `blockerActions`).
  - In `blockerType`, when `iss.CanonicalState == linear.StateNeedsInput` and the issue's latest drift comment (matching the canonical prefix) is present (after any canceled-blocker / human-kind checks), classify as `BlockerUpstreamDrift` with actions `[BlockerRetry, BlockerCancel, BlockerChart]`.
  - Add `"upstream_drift"` to `BlockerType` in `app/frontend/src/api/client.ts` and `upstream_drift: "Upstream drift"` to `TYPE_LABELS` in `app/frontend/src/components/plan-clear-queue/card-view.tsx` so the Clear Queue drawer labels drift cards accurately.

### 3. Complete Escalated / Drifted / Closed-PR Retry Path + `xk plan retry <KEY>`

Build on SHL-12's `isRetry` + `CheckDead`/`DropDead` foundation to close every remaining retry gap and provide a first-class CLI verb.

- **Complete Stale `plan-<key>` Reset in `Tick` (`app/backend/internal/planmachine/tick.go` + `app/backend/internal/autopilot/rm.go`):**
  - Refine crash-recovery vs. retry partitioning for a `Ready` AI issue with an existing `plan-<key>` Autopilot entry:
    - **Live pane (`paneAlive(apItem, panes)`)** or **unspawned non-escalated pending enqueue (`!apItem.Done && apItem.Pane == "" && len(apItem.EscalatedKeys) == 0`)**: repair Linear claim to `In Progress` (`ActionRepairClaim`) without duplicating the tab.
    - **Dead unfinished attempt (`!apItem.Done && !paneAlive(apItem, panes) && (len(apItem.EscalatedKeys) > 0 || apItem.Pane != "")`)**: retry via `CheckDead` / `DropDead` (`autopilot.RemoveDead`), preserving SHL-12's recorded `Leftover` reuse for escalated, drift-paused, or exited-pane attempts.
    - **Dead finished attempt (`apItem.Done && !paneAlive(apItem, panes)`)**: e.g., worker finished and opened a PR (Autopilot set `DoneAt`), then the PR closed unmerged or upstream drifted while `In Review`, and a human explicitly re-readied the issue. Add `autopilot.CheckRetryable` / `autopilot.RemoveRetryable` (or `DropDead` handling finished dead items via a dedicated seam while keeping `autopilot.RemoveDead` refusing `DoneAt != nil` to preserve its existing unit-test contract) that still enforces live-pane, interrupted-spawn (`StuckError`), and unfinished-dependents (`StuckError`) guards, removes the stale completed `plan-<key>` entry + projection, and returns empty `Leftover{}` so the retry starts cleanly in a fresh worktree with fresh `BuildContextPacket` and fresh `UpstreamResults` hashes.
- **CLI Verb `xk plan retry <KEY>` (`app/backend/cmd/xk/plan_clear.go` / `plan_retry.go`):**
  ```
  xk plan retry <issue-key> [--hint <text | ->] [--project <id-or-url>] [-L <ws>] [--json]
  ```
  - Validates `<issue-key>` via `planIssueKey`.
  - Resolves `<project>` via `resolvePlanProjectRef`.
  - Checks the issue is an AI-owned leaf (`build`, `research`, `prototype`) and not terminal (`Done` / `Canceled` / `Duplicate`) — returns a clear error for `decision`/`gate` or terminal issues (never silently moves a human decision to `Ready`).
  - If `--hint` is provided (supports `-` for stdin): posts a comment on the issue (`Retry hint: <text>`) before transitioning to `Ready` so the respawned worker and Linear history capture the guidance.
  - Moves the issue to `Ready` via `movePlanIssueState(ctx, slug, key, linear.StateReady)` — daemon-first (`POST /api/plans/{id}/issues/{key}/state`), which invalidates cache, broadcasts `event: plans`, writes wake markers, and kicks a background `Tick` in each bound workspace; falls back to direct Linear write + wake markers when no daemon can take the write.
  - Supports `--json` returning the `planReceipt` (with optional `hint_comment_id` when `--hint` was posted).

### 4. Project Policy Update API & CLI (`POST /api/plans/{id}/policy` + `xk plan policy`)

Enable atomic, partial-merge updates to `Project.content ## Policy` from both HTTP clients (`/plan/$id` in SHL-9) and the CLI.

- **Typed Policy Validation & Markdown Rewriter (`app/backend/internal/linear/`):**
  - Introduce named closed-set types / parsers per `code-quality.md`:
    - `ParseAuthority(raw string) (string, error)` (or typed `Authority` with `ParseAuthority`): accepts `explore`, `build`, `deliver`.
    - `ParseMergeMode(raw string) (string, error)` (or typed `MergeMode` with `ParseMergeMode`): accepts `cherry-pick-ladder`, `stacked-prs`, `merge-auto`, `integration-branch`, `plain` (or project policy set; matching `ParseProjectPolicy`).
    - `PolicyPatch` struct with pointer fields:
      ```go
      type PolicyPatch struct {
          Authority   *string `json:"authority,omitempty"`
          MergeMode   *string `json:"merge_mode,omitempty"`
          ReviewCap   *int    `json:"review_cap,omitempty"`
          DefaultRepo *string `json:"default_repo,omitempty"`
      }
      ```
      with `Validate() error` rejecting an empty patch (all fields nil), invalid `authority`, invalid `merge_mode`, or `review_cap < 0`.
  - Add `UpdateProjectPolicy(content string, patch PolicyPatch) string` in `app/backend/internal/linear/parse.go`:
    - Locates `## Policy` (or legacy `## Defaults`, case-insensitive) section bounded by the next `## ` heading or EOF.
    - For each non-nil field in `patch`, updates the matching bullet in place as `- **<key>:** \`<value>\`` (removing the bullet if `default_repo` is patched to `""`), or appends a new bullet before trailing blank lines of the section if the key was absent.
    - If no `## Policy` / `## Defaults` section exists, inserts a new `## Policy` section immediately after `## Goal` (if present) or at the top of `content`.
    - Preserves all other sections (`## Goal`, `## Decisions So Far`, `## Fog`, `## Out of Scope`) and any unpatched bullets untouched.
    - Guarantees round-trip: `ParseProjectPolicy(UpdateProjectPolicy(content, patch))` reflects the exact merged policy.
- **HTTP Endpoint `POST /api/plans/{id}/policy` (`app/backend/api/router.go`, `app/backend/api/plans.go`):**
  - Registered in `api/router.go` alongside the other `/api/plans/{id}/*` routes (Constitution IX: `POST` with partial-merge body, `64 KiB` cap).
  - Decodes `linear.PolicyPatch` strictly (`DisallowUnknownFields`) and validates via `patch.Validate()` → `400` on invalid/empty body or unknown field.
  - Serializes per project using the **same** per-project content lock key as `handlePlanAnswer` (e.g., `"content:" + g.Project.SlugID`) so concurrent `answer` (`## Decisions So Far`) and `policy` (`## Policy`) writes never overwrite each other's edits to `Project.content`.
  - Reads fresh `client.GetProject(ctx, g.Project.SlugID)` under the lock, applies `linear.UpdateProjectPolicy(proj.Content, patch)`, writes via `client.UpdateProjectContent(ctx, proj.ID, updated)`.
  - Invalidates `s.planCache().InvalidateGraph(g.Project.SlugID)` (even on error, matching `handlePlanAnswer`).
  - Wakes bound workspaces + kicks background ticks via `s.wakeBoundWorkspaces(ctx, g.Project, "plan-policy:"+g.Project.SlugID)`.
  - Broadcasts `event: plans` via `s.NotifyPlansChanged(g.Project.SlugID)`.
  - Returns `200 OK`:
    ```json
    {
      "project_slug": "573761b6c268",
      "policy": {
        "authority": "deliver",
        "merge_mode": "merge-auto",
        "review_cap": 3,
        "default_repo": "hexokit"
      },
      "woke": [{"workspace": "work", "loop": true}],
      "unreadable": []
    }
    ```
- **CLI Verb `xk plan policy [<project-id-or-url>]` (`app/backend/cmd/xk/plan_policy.go`):**
  ```
  xk plan policy [<project-id-or-url>] [--authority <explore|build|deliver>] [--merge-mode <mode>] [--review-cap <n>] [--default-repo <name>] [-L <ws>] [--json]
  ```
  - **Read mode** (no mutation flags changed): fetches the project and prints its current `ProjectPolicy` (or JSON envelope).
  - **Write mode** (one or more mutation flags changed via `cmd.Flags().Changed(...)`):
    - Validates `PolicyPatch` locally (usage error exit 2 on invalid values).
    - Calls daemon `POST /api/plans/{id}/policy` first (reusing `postPlanDaemon`).
    - Falls back to direct Linear `GetProject` + `UpdateProjectPolicy` + `UpdateProjectContent` + wake markers when `errors.Is(err, errNoPlanDaemon)` (same pattern as `answerPlanIssue`).
    - Prints updated policy and woken workspaces, or `--json` envelope.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document `xk plan propose`, upstream `## Result` SHA-256 hash persistence and drift pause (`ActionDriftPause`, `BlockerUpstreamDrift`), extended retry coverage (closed-PR / drift / finished attempts) + `xk plan retry`, and `POST /api/plans/{id}/policy` + `xk plan policy` (with `plan-policy:<slug>` wake marker and shared project-content lock).
- `hexokit/api-and-sockets`: (modify) Add `POST /api/plans/{id}/policy` row to the `/api/plans` API table.
- `hexokit/operator-autopilot`: (modify) Document `UpstreamResults` persistence on engine items and finished-attempt retry removal seam.

## Impact

- **Backend packages:**
  - `app/backend/internal/linear/` (`parse.go`, `parse_test.go`, `types.go`): `PolicyPatch`, `ParseAuthority`, `ParseMergeMode`, `UpdateProjectPolicy`.
  - `app/backend/internal/autopilot/` (`enginefile.go`, `queue.go`, `rm.go`, tests): `UpstreamResultSnapshot`, `Entry.UpstreamResults`, `engineItem.UpstreamResults`, `QueueSnapshotItem.UpstreamResults`, retry-drop helper for dead finished attempts.
  - `app/backend/internal/planmachine/` (`types.go`, `tick.go`, `prompt.go`, `blocker.go`, `tick_test.go`, `tick_retry_test.go`, `blocker_test.go`, `prompt_test.go`): hash capture on dispatch, drift detection + old-vs-new note + `ActionDriftPause`, extended `isRetry`, `BlockerUpstreamDrift`, updated `BuildContextPacket` propose hint.
  - `app/backend/api/` (`router.go`, `plans.go`, `plans_test.go`, `plans_fake_test.go`): `POST /api/plans/{id}/policy`, shared per-project content lock with `handlePlanAnswer`, cache invalidation, `event: plans` broadcast, workspace wake + background tick kick.
  - `app/backend/cmd/xk/` (`plan.go`, `plan_propose.go`, `plan_policy.go`, `plan_clear.go` / `plan_retry.go`, `plan_clear_daemon.go`, `plan_tick.go`, tests): `xk plan propose`, `xk plan retry`, `xk plan policy`, and `DropFinished`/retry wiring in `defaultPlanMachineEnv`.
- **Frontend (minimal type + label addition):**
  - `app/frontend/src/api/client.ts` & `app/frontend/src/components/plan-clear-queue/card-view.tsx` (+ `drawer.test.tsx`): `"upstream_drift"` in `BlockerType` and `TYPE_LABELS`.
- **PR Evidence (Constitution § PR Evidence):**
  - CLI surface additions (`xk plan propose`, `xk plan retry`, `xk plan policy`) require a CLI demo transcript via `just demo` (`app/backend/tests/demo/<name>.demo`).
  - Frontend `TYPE_LABELS` addition in `card-view.tsx` touches user-visible Clear Queue rendering — verify via unit tests and Playwright/demo as applicable.
- **No new database, no new web routes** (Constitution II & IV compliant). All mutating HTTP routes use `POST` (Constitution IX compliant).

## Open Questions

None — the SHL-13 issue brief, `docs/specs/plan-to-plan/spec-plan-machine.md` §§ 3.1–3.2, 4, 5.1, 6.2, and `docs/memory/hexokit/plan-machine.md` fully specify the contracts.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | `xk plan propose` omits `--state` and always creates issues strictly in `Backlog`, pre-validating `--parent`, `--blocks`, and `--blocked-by` before issue creation | Explicit SHL-13 requirement and spec § 6.2 ("strictly into `Backlog`, never self-authorized to `Ready`"); pre-validation prevents orphan issues on typos | S:95 R:90 A:95 D:95 |
| 2 | Certain | Persist direct upstream `## Result` SHA-256 hashes and a clipped summary (`UpstreamResultSnapshot`) on the Autopilot `engineItem` in `.autopilot.yaml` | Matches spec § 6.2 ("`tick` stores a hash of each direct upstream `## Result` on the autopilot attempt record") and Constitution II (no new DB/files); clipped summary enables real old-vs-new drift notes | S:85 R:85 A:90 D:85 |
| 3 | Confident | Record hashes at dispatch only for direct upstreams that already have a non-nil `## Result` (ignoring initially empty `In Review` same-repo upstreams) | Prevents false drift pauses when an `In Review` same-repo build under `stacked-prs` merges and writes its initial `## Result`; catches edits and deletions of every result the dependent actually consumed | S:70 R:80 A:80 D:75 |
| 4 | Certain | Run drift detection on `In Progress` and `In Review` issues after `PRMerged` verification and before `PROpen` auto-merge or `In Review` continue | Already-merged PRs are immutable (`Done`), while open PRs with drifted upstreams must pause into `Needs Input` and never auto-merge under `authority: deliver` | S:85 R:85 A:90 D:85 |
| 5 | Confident | Extend `Tick` retry to dead spawned attempts without `EscalatedKeys` and dead finished attempts (`DoneAt != nil`, starting fresh with empty `Leftover`), while keeping `autopilot.RemoveDead` refusing `DoneAt != nil` and adding `xk plan retry <KEY> [--hint]` | Preserves SHL-12's `RemoveDead` contract and `Leftover` reuse for unfinished escalated attempts, closes the closed-PR and drift-pause retry gaps, and avoids reusing a branch from a finished/closed-PR attempt | S:75 R:75 A:85 D:75 |
| 6 | Certain | `POST /api/plans/{id}/policy` uses partial-merge JSON semantics, shares the per-project `Project.content` lock with `handlePlanAnswer`, invalidates cache, announces `event: plans`, and wakes/kicks bound workspaces | Follows Constitution IX (POST partial-merge), prevents concurrent `answer` and `policy` writes from clobbering `Project.content`, and releases newly unblocked work immediately | S:90 R:85 A:90 D:90 |
| 7 | Confident | Add `BlockerUpstreamDrift` (`"upstream_drift"`) to `planmachine.BlockerType` and frontend Clear Queue `TYPE_LABELS` with actions `[retry, cancel, chart]` | Aligns Clear Queue cards with spec § 5.1 (`Upstream Drift` blocker type) so drift-paused issues render accurately instead of as generic `stuck_agent` | S:65 R:85 A:85 D:75 |
| 8 | Certain | Update `BuildContextPacket` build-issue handoff text to reference `xk plan propose` instead of `xk plan issue create` | Keeps build-agent instructions consistent with the new `Backlog`-only guardrail | S:70 R:95 A:90 D:90 |

8 assumptions (5 certain, 3 confident, 0 tentative, 0 unresolved).
