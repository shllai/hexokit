---
type: memory
description: "Plan Machine: Linear project as an issue DAG. Covers multi-account Linear storage, automatic org routing, per-account host caches and rate-limit isolation, frontier Explainability, Autopilot-first tick with owner_host fencing, upstream drift, dead-attempt retry, qualified workspace bindings, /api/plans join, artifact serving, policy/reject APIs, blocker cards, CLI verbs, and event: plans."
---
# Plan Machine

**Domain**: run-kit

## Overview

A plan is one Linear project. Its issues and `blocks` edges form a dependency graph. AI-owned kinds (`build`, `research`, `prototype`) are dispatched to Autopilot workers; human-owned kinds (`decision`, `gate`) wait for a person. A workspace (tmux server) binds to one plan with `@rk_srv_plan_project`; a tab links to one issue with `@rk_win_plan_issue` (option rows: [tmux-sessions](/hexokit/tmux-sessions.md#server-scoped-user-options)).

Plan state lives in Linear, bindings and tabs in tmux, PR state in GitHub. HexoKit keeps only an in-memory cache and watcher fingerprints, both rebuilt after a restart (constitution §II).

| Piece | Code |
|-------|------|
| Linear client, host cache, classification | `app/backend/internal/linear/` |
| Tick state machine, capacity, prompts, repo resolution, blocker cards, answers, pushes | `app/backend/internal/planmachine/` |
| CLI (`xk plan …`) and daemon tick wiring | `app/backend/cmd/xk/plan.go`, `plan_clear*.go`, `plan_propose.go`, `plan_retry.go`, `plan_policy.go`, `plan_tick.go` |
| HTTP routes, chart, watcher, tick after a write | `app/backend/api/plans.go`, `plans_view.go`, `plans_execution_host.go`, `plans_artifacts.go`, `plans_chart.go`, `plans_watch.go`, `plans_kick.go` |
| Pill, Clear Queue drawer | `app/frontend/src/components/plan-clear-queue/` ([dialogs-and-state](/hexokit/ui/dialogs-and-state.md#clear-queue-drawer)) |
| Plan DAG view, Inspector & policy switcher | `app/frontend/src/components/plan/`, `app/frontend/src/lib/plan-artifacts.ts` ([routes-and-shell](/hexokit/ui/routes-and-shell.md)) |

## Requirements

### Requirement: Linear access
Multi-account Linear credentials live in `$XDG_STATE_HOME/hexokit/linear-accounts.json` (`apphome.LinearAccountsPath()`, exported via `linear.DefaultAccountsPath()`), persisted atomically via `fsatomic.WriteFile` at mode `0600` (dir `0700`) under cross-process `filelock.Exclusive` (`linear-accounts.json.lock`), kept separate from Grid's state home. `linear.AccountStore` keys entries by normalized lowercase Linear organization `urlKey` (`org_slug`, validated `^[a-z0-9][a-z0-9-]{0,62}$`), recording `org_id`, `org_slug`, `org_name`, `viewer_id`/`viewer_name`/`viewer_email`, closed-set `auth_kind` (`linear.AccountAuthKind`: `oauth` | `api_key`, parsed by `ParseAccountAuthKind`), credentials (`api_key` or `*OAuthCredentials`), and `added_at`/`updated_at`. `Client.Viewer(ctx)` queries `viewer { id name email organization { id urlKey name } }` to auto-discover org metadata on connect. Legacy single-account helpers (`ResolveKey`, `ResolveCredential`, `CheckAuth`, `CheckAuthAll`) preserve precedence `LINEAR_API_KEY` env (`env`, `api_key`, `Authorization: <key>`) > `$XDG_STATE_HOME/hexokit/linear-oauth.json` (`oauth`, `bearer`, mode `0600`) > `$XDG_STATE_HOME/hexokit/linear-key` (`file`, `api_key`, mode `0600`), falling back to `linear-accounts.json` when legacy files/env are absent; in multi-account views (`AccountStore.ListAccounts` / `ResolveAccounts`, typed by closed-set `AccountSource`: `accounts` | `env` | `legacy_oauth` | `legacy_key`), an active `LINEAR_API_KEY` surfaces as a non-removable env override (`env_override: true`, `source: "env"`, `removable: false`) and legacy files remain readable when no `accounts` entry supersedes them. Secrets (API keys, OAuth access/refresh tokens, PKCE verifiers) MUST NOT appear in output, logs, HTTP payloads, or error text (`RedactSecrets` scrubs and truncates non-JSON error bodies to 300 bytes). The daemon resolves credentials per request and per account partition (rebuilding partitions automatically when on-disk auth kind, source, or API key digest changes), so credentials added, refreshed, or removed after startup need no restart. (SHL-168)

`xk plan auth login [--client-id <id>] [--port <n>] [--redirect-uri <url>] [--no-browser] [--timeout <dur>] [--json]` executes an RFC 7636 PKCE (`S256`) loopback OAuth 2.0 flow over a loopback-only callback listener (`127.0.0.1:0` default, or explicit `--port` / loopback-validated `--redirect-uri`), resolving `client_id` as `--client-id` > `LINEAR_OAUTH_CLIENT_ID` > `linear.oauth_client_id` (`internal/settings`), verifying CSRF `state`, exchanging the code via `ExchangeOAuthCode`, querying `Viewer` for org metadata, and atomically saving into `linear-accounts.json` under `org_slug` (preserving sibling connected orgs). `linear.AccountOAuthTokenSource` (and `OAuthTokenSource` for legacy `linear-oauth.json`) proactively refreshes tokens within 5 minutes of `expires_at` (retrying once on HTTP `401`) under an in-process mutex plus `filelock.Exclusive`, re-reading disk under lock so concurrent daemon/CLI refreshes never lose rotated refresh tokens or clobber sibling accounts. `xk plan auth set <key | -> [--account <org>] [--verify] [--json]` writes into `linear-accounts.json` when `--verify` (discovering `org_slug` via `Viewer`) or `--account <org>` is passed, and writes legacy `linear-key` offline when called bare. `xk plan auth status [--account <org>] [--verify] [--json]` and `xk doctor` report connected org accounts and legacy/env fallback metadata without printing secrets. `xk plan auth clear [--account <org>] [--json]` removes only `<org>` when `--account` is supplied, or clears all `linear-accounts.json` accounts plus legacy `linear-oauth.json` and `linear-key` when omitted. Daemon HTTP routes for status, key setup, OAuth PKCE start/callback/complete, and removal live under `/api/linear/auth/*` ([api-and-sockets](/hexokit/api-and-sockets.md#api-layer)). `xk plan list [--account <org>] [--json]` fans out across connected accounts and tags `org_slug`/`org_name`, and plan read/write subcommands accept `--account <org>`. (ylhc, SHL-168)

#### Scenario: no key
- **GIVEN** neither env, OAuth, key file, nor `linear-accounts.json` holds credentials
- **WHEN** a plan route needs Linear
- **THEN** it answers `503`
- **AND** `GET /api/plans` still answers `200` with `configured: false` and the bound plans without their Linear fields (with mixed bare and qualified workspace refs deduplicated and `workspaces` merged)

`linear.ProjectStatusType` (`backlog`, `planned`, `started`, `paused`, `completed`, `canceled`, parsed by `linear.ParseProjectStatusType`) models workspace project status categories. `GetProject` and `ListProjects` select optional `status { id name type }` and prefer `status.type` over legacy `state` when present. `Client.ListProjectStatuses` caches workspace `projectStatuses` in memory behind a mutex (5-minute TTL), and `Client.UpdateProjectStatus` resolves `statusId` by `ProjectStatusType` (preferring canonical names such as `In Progress` and `Completed` when multiple statuses share a type) before calling `projectUpdate`.

### Requirement: Partitioned host caches, automatic org routing, batched probes, and rate-limit resilience
`linear.MultiHostCache` (aliased `AccountRouter`) partitions one `*HostCache` and independent `*RateLimitGovernor` per connected account key (`org_slug`, plus `env`/legacy keys when active). All HTTP routes, SSE `planWatcher`, `HostLoop`, and daemon `runBoundWorkspacePlanTick` (via `daemonPlanRouterFn` / `daemonAwarePlanLinearClientForRef`) route through `MultiHostCache` so each org maintains isolated cache TTLs (`defaultProjectsTTL = 30s`, `defaultGraphTTL = 60s`, `defaultSchemaTTL = 45m`), singleflight deduplication, `lastProbedAt`, `lastGood` snapshots, and `RateLimitGovernor` budgets — HTTP `429` or low-budget stretch on one org never pauses or degrades any other org. `DropAccount(orgSlug)` scrubs that org's partition and routing index entries (`slugToOrg`, `teamToOrgs`, `teamsProbed`). Invalidating a plan (`InvalidateProject` / `InvalidateGraph`) or project list (`InvalidateProjects`, called on `handlePlanRefresh` and `handlePlanBind` using the resolved `accountKey` with `slugToOrg` fallback) detaches any in-progress fetch while retaining `lastGood` snapshots for stale-while-error fallback. (ylhc, SHL-168)

`linear.ParseProjectRef(raw)` returns `ProjectRef{OrgSlug, SlugID}` across Linear project URLs (`https://linear.app/<orgSlug>/project/...-<slug>`), qualified bindings (`<org_slug>:<slug_id>`), and bare `<slug_id>`/UUID refs; `ExtractProjectSlug` strips URLs and `<org_slug>:` prefixes for backward compatibility, and `FormatBindingRef(orgSlug, slugID)` formats `<org_slug>:<slug_id>` when `orgSlug` is known. `validate.ValidateOrgSlug` and `ValidatePlanID` / `ValidatePlanBindingRef` validate both bare and qualified bindings across tmux `@rk_srv_plan_project`, HTTP routes, and CLI verbs (`bind` persists `org_slug:project_slug` whenever the org is known while reading legacy bare slugs seamlessly). `MultiHostCache.ListProjectsAll(ctx)` fans out cached `ListProjects` concurrently across all connected accounts, stamps `OrgSlug`/`OrgName` onto each `ProjectSummary`, degrades gracefully per account on individual errors, and populates the thread-safe in-memory routing indexes (`slugToOrg` and `teamToOrgs`). `ResolveProjectAccount` and `ResolveIssueAccount` follow the routing ladder: (1) explicit `--account`/`?account=` (`ErrAccountNotFound` if disconnected), (2) URL `<orgSlug>` or qualified binding `<org_slug>:<slug_id>`, (3) in-memory `slugToOrg` or `teamToOrgs` (probing all unprobed active accounts via `ListTeams` before accepting a single-org `teamToOrgs` match so collisions never slip past partial graph indexing), (4) single cold-start parallel probe (`ListProjectsAll` + `GetProject`, or `ListTeams`/`GetIssue`), and (5) failing closed with typed `AmbiguousAccountError` (`ErrAmbiguousAccount`) naming colliding orgs whenever ≥2 connected accounts share a `teamKey`. `planWatcher.probePlans` and `batchProbeBoundPlans` partition bound plan refs by resolved account and run `HostCache.ProbeBatch` per org partition. (SHL-168)

`Client.GetProjectRevisions` (`linear.BatchRevisionFetcher`) probes multiple project UUIDs in one aliased GraphQL HTTP request (`p{i}_project`, `p{i}_issues`, `p{i}_comments`, all IDs passed strictly as GraphQL variables, chunked at `maxRevisionBatchSize = 15`; 0 IDs → 0 requests, 1 ID → `GetProjectRevision`). `HostCache.ProbeBatch` classifies each cached plan's closed-set `linear.PollTier` (`ClassifyPollTier` / `PollIntervalFor`: `active` = `60s`, `hitl_quiescent` = `4m`, `completed` = `20m`), tracks shared per-project `lastProbedAt` across `HostLoop` and `planWatcher`, batches all due cached projects into one `GetProjectRevisions` call, and refetches `GetProjectGraph` only when a project's remote revision advances past both `GraphRevision(cached)` and `probed[id]` (or on cold cache). Local wakes bypass the adaptive interval.

`Client.do` parses `X-RateLimit-Requests-Limit`, `X-RateLimit-Requests-Remaining`, `X-RateLimit-Requests-Reset` (Unix ms or s), and `Retry-After` into the shared `RateLimitGovernor`. `RateLimitState.ResetAt` records Linear's full `X-RateLimit-Requests-Reset` window separately for quota display and `IsLowBudget` tracking (when remaining quota drops below 20% of limit before `ResetAt`, `StretchFactor` doubles background polling intervals `2×`). On HTTP `429`, GraphQL `extensions.code == "RATELIMITED"` (or rate-limit messages), or `remaining == 0`, `RateLimitGovernor` sets a bounded cooldown `PausedUntil` capped at `maxRateLimitCooldown` (`2m`): `Retry-After` is preferred when present (capped at `2m`), otherwise consecutive backoff (`30s → 60s → 2m`, honoring a shorter future `X-RateLimit-Requests-Reset`), and `Client.do` returns `*linear.RateLimitError` (wrapping `linear.ErrRateLimited`) with that bounded timestamp. Any healthy response (`statusCode < 400 && (!hasRemaining || remaining > 0)`) clears `PausedUntil` and resets consecutive backoff immediately even when `now < PausedUntil`. Background reads (`GetGraph`, `FetchIfChanged`, `ProbeBatch`, `ListProjects`, `GetTeamSchema`) honor `IsPaused(now)` — including mid-batch or post-probe pauses via `refreshGraph(..., false)` — and serve `lastGood` snapshots stale-while-error (`PlanGraph.Stale = true`, `StaleReason`, `RateLimitedUntil`). Explicit manual refresh (`HostCache.RefreshGraph`, invoked by `POST /api/plans/{id}/refresh`) bypasses `IsPaused(now)` (`refreshGraph(..., true)`) to probe Linear directly, immediately unpausing and returning fresh non-stale data on `200` and refreshing the bounded cooldown while serving stale-while-error on `429`. Mutating routes (`answer`, `reject`, `state`, `policy`, `bind`) never serve stale data and answer HTTP `429 Too Many Requests` with `Retry-After`. `/api/plans` and `/api/plans/{id}` propagate `stale`, `stale_reason`, and `rate_limited_until`, and the sidebar (`plans-section.tsx`) and `/plan/$id` (`plan-page.tsx`, `mobile-plan-view.tsx`) render a non-fatal amber stale indicator while keeping plan names, counts, Needs You pills, and the DAG usable.

### Requirement: Frontier classification
`linear.ComputeFrontier` is pure and derives each issue's bucket fresh; buckets are never stored in Linear. Every `ClassifiedIssue` carries `Explanation { Why, NextToRun }` populated deterministically across all buckets (`AI_READY`, `AI_RUNNING`, `IN_REVIEW`, `HITL_ACTIONABLE`, `BLOCKED`, `BACKLOG`, `CONTAINER`, `DONE`, `CANCELED`) while keeping `Reason` intact. (vw1l)

- Done, Canceled and Duplicate are terminal. An issue with sub-issues is a container and is never dispatched. Backlog, In Progress (`AI_RUNNING`) and In Review follow the state name.
- A Ready issue (`Todo` counts as Ready) with an unmet blocker is `BLOCKED`. A blocker is met when Done, or when it is In Review and both are `build` issues in the same repo under `stacked-prs` or `cherry-pick-ladder`.
- A canceled or duplicate blocker fails closed: the dependent goes to the human frontier.
- Needs Input, unblocked human-owned kinds, and `build` issues under `authority: explore` are `HITL_ACTIONABLE`. Other unblocked issues are `AI_READY`.
- Both frontiers rank by the number of open issues each one transitively unlocks.

Project policy comes from the `## Policy` (or legacy `## Defaults`) section of the project content. Defaults are authority `build`, merge mode `cherry-pick-ladder`, review cap 3. `linear.ParseAuthority` (`explore`, `build`, `deliver`), `linear.ParseMergeMode` (`cherry-pick-ladder`, `stacked-prs`, `merge-auto`, `integration-branch`, `plain`), `linear.ValidateBaseBranch`, and `linear.PolicyPatch.Validate` enforce closed-set and safe-ref policy inputs (including optional `owner_host` and `base_branch`, accepting `""` to clear; `ValidateBaseBranch` rejects whitespace, control chars, `..`, leading `-`, backticks, forbidden git ref chars, `.lock`, `@{`, `//`, leading/trailing `/` or `.`, `@`, `HEAD`, and >256 bytes, and `ParseProjectPolicy` ignores invalid hand-edited `base_branch` values). `linear.UpdateProjectPolicy` partial-merges patched keys into `## Policy` (inserting the section after `## Goal`, or at the top when `## Goal` is absent, and removing `default_repo`, `owner_host`, or `base_branch` when patched to `""`) while preserving other sections and unpatched bullets. (fx4e, bzce)

### Requirement: Capacity holds
`planmachine.Capacity` MUST be the one rule for Tick and the API. An AI-ready issue is held when the plan's In Progress count reaches the worker cap (4 by default; `xk plan tick --max-workers` changes it for that run), or, for a `build`, when In Review builds reach the policy's review cap. The API reports held issues as `WAITING_CAPACITY` with the reason and `planmachine.CapacityExplanation(reason)` (`Why` naming the cap, `NextToRun` naming what frees a slot). (vw1l)

### Requirement: Deterministic tick
`xk plan tick` makes no LLM call. One pass reconciles Linear against evidence, promotes unblocked human issues from Ready to Needs Input, moves dependents of a canceled blocker to Needs Input, and dispatches AI-ready issues. `--dry-run` writes nothing.

**Single-owner fencing (`owner_host`)**: `planmachine.Env` carries `SelfHost` and `IsSelfHost` (wired by `defaultPlanMachineEnv` from `resolveLocalHostIdentity` and `hosts.MatchesOwnerHost`). Immediately after fetching the Linear `PlanGraph`, if `Policy.OwnerHost` is non-empty and does not match this host, `Tick` performs zero Linear mutations, Autopilot calls, PR probes, or notifications, populates read-only `Frontier` / `HITLQuiescent` / `PlanComplete`, returns `TickResult{OwnerHost, Skipped: true, SkipReason: "... --takeover ..."}` with `Changed: false` (exit `0`), prints the skip diagnostic in `renderPlanTick`, and logs at INFO in `runBoundWorkspacePlanTick`. Unowned plans (`owner_host == ""`) tick normally, and read/view/Clear Queue operations (`show`, `frontier`, `inbox`, `clear`, `answer`, `reject`, `policy`, `GET /api/plans*`, `POST .../answer|reject|state|policy`) remain unfenced from any host. (fx4e)

| Evidence | Transition |
|----------|------------|
| `build` PR merged | Done (writes a `## Result` if the worker left none) |
| Direct upstream `## Result` hash changed or removed (while open/unmerged) | Needs Input (`ActionDriftPause`, old-vs-new drift comment prefixed `Upstream ## Result drift detected by Plan Machine:`) |
| `build` PR open with `policy.BaseBranch != ""` and non-empty `pr.BaseRefName != policy.BaseBranch` | Needs Input (`ActionEscalate`, refuses auto-merge; comment names actual vs expected `base_branch`) |
| `build` PR open | In Review; under `authority: deliver`, a green non-draft PR is squash-merged and the issue is Done under `merge-auto` (when `base_branch == ""` or `pr.BaseRefName == base_branch`) and under `integration-branch` (strictly when `base_branch != ""` and `pr.BaseRefName == base_branch`; fail-closed on empty `pr.BaseRefName` when `base_branch != ""`). A green **draft** PR under those same authority/mode/fail-closed-base conditions is readied via `PRProbe.ReadyPR` (`gh pr ready`) and squash-merged when `iss.Result != nil` and worker completion is verified (`operator.BuiltInCompleted("ship", ...)` for live fab panes; `Done` or idle/stopped for plain panes; fail-closed on `LivePanes` error or pre-`ship` fab stage), never un-drafting in-flight `apply`/`review`/`hydrate` draft PRs |
| `build` PR closed unmerged | Needs Input |
| `research`/`prototype` has a `## Result` and the worker is finished or gone | Done |
| `research`/`prototype` worker finished (`apItem.Done` or `panesKnown && apItem.Pane != "" && !paneAlive(apItem, panes)`) without `## Result` | Needs Input (`ActionEscalate`) |
| AI `In Progress` issue has no `plan:<ws>:<KEY>` (`queueSnapshotKnown`), no live `@rk_win_plan_issue` tab (`tabsKnown`), and no open/merged PR (`prCheckKnown && prState == PRNone` for `build`) | Needs Input (`ActionEscalate`, skipped with a warning on any probe error) |
| Autopilot escalation with no live pane for the attempt | Needs Input |
| Ready AI issue whose unfinished Autopilot item has a live pane or is unspawned without escalation | In Progress (repairs a lost claim) |

Dispatch re-reads the issue, builds an orthogonal `autopilot.Entry` (`runner`: `fab`|`plain`, `deliverable`: `pr` for `build` else `result`, `stack_strategy` and `needs_code_from` from direct same-repo `build` blockers in `In Review` — falling back from `StackStrategyStacked` to `StackStrategyCherryPick` when `len(needs_code_from) > 1` on a diamond DAG — `base: policy.BaseBranch` for `build` dispatches except when `stack_strategy == StackStrategyStacked && len(needs_code_from) > 0` and omitted for `research`/`prototype`, and `auto_merge: policy.Authority == AuthorityDeliver && iss.Kind == KindBuild && (effMode == MergeModeMergeAuto || (effMode == MergeModeIntegrationBranch && policy.BaseBranch != ""))`), includes `- Base branch:` and PR `--base` / fab `base_branch` guidance in `BuildContextPacket` when `policy.BaseBranch != ""`, records direct upstream `## Result` SHA-256 hashes and clipped summaries (`MaxGistBytes` = 300 bytes via `internal/textclip`) on `entry.UpstreamResults` (omitting direct upstreams that have no `## Result` at dispatch so an `In Review` stacked build writing its initial result causes no false drift), and enqueues `plan:<ws>:<KEY>` (`operator.AttemptID(workspace, issueKey)`, whose worktree/branch name derives via `operator.WorktreeNameFor` as `plan-<lower(key)>`) with `depends_on: nil` into [Autopilot](/hexokit/operator-autopilot.md) **first** against `operator.HostStatePath()`. Only after `Enqueue` succeeds does Tick transition Linear to `In Progress`, stamp `@rk_win_plan_issue` on the opened tab, and post the tab URL comment. If `Enqueue` fails (`ErrQueueBusy`, etc.), Linear stays untouched (`Ready`). If `UpdateIssueState` fails transiently after `Enqueue`, Stage 2's `ActionRepairClaim` repairs Linear to `In Progress` on the next pass without duplicate spawns. The queue group is the repo's landing session, else the repo's directory name, so a fresh workspace gets the session created. (vw1l, bzce)

`GHPRProbe.FindIssuePR` reads `baseRefName` alongside `headRefName` into `PRInfo.BaseRefName`, enabling `Tick`'s fail-closed PR base guard before auto-ready (`GHPRProbe.ReadyPR` via `gh pr ready`), auto-merge, or `In Review` transitions. (bzce, dbl7)

During reconcile, drift detection runs on `In Progress` and `In Review` issues after `PRMerged` verification and before `PROpen` auto-merge or `research`/`prototype` completion, so an already-merged PR completes as `Done` while an open drifted PR pauses into `Needs Input` instead of auto-merging under `authority: deliver`. Only the drifted dependent pauses; unrelated parallel branches continue running and dispatching. Orphan `In Progress` escalation runs only when `queueSnapshotKnown`, `tabsKnown` (via optional `Env.PlanTabs` wired to `tmux.ListPlanIssueWindows`), and `prCheckKnown` (for `build`) all succeed. (vw1l)

**Automatic project status sync (`ActionProjectStatus`)**: After computing `finalFrontier` in Stage 6 (skipped when `owner_host` fencing skips the tick), `Tick` evaluates the Linear Project's own status via `desiredProjectStatus` and updates it through `LinearClient.UpdateProjectStatus`:
- `backlog` / `planned` → `completed` when `finalFrontier.PlanComplete`, else `started` when any AI issue is dispatched (including planned `--dry-run` dispatches) or any issue is in `In Progress`, `In Review`, or `Done`.
- `started` → `completed` when `finalFrontier.PlanComplete` (every non-container issue is terminal `Done`/`Canceled`/`Duplicate`, at least one `Done`, and zero open `Backlog`/`Ready`/`Needs Input`/`In Progress`/`In Review` issues remain).
- `completed` → `started` when new active work is dispatched, `In Progress`, or `In Review` (never reopening merely due to historical `Done` or idle `Backlog` issues).
- `canceled`, `paused`, and empty/unknown statuses are never overwritten automatically.
- On `--dry-run`, `Tick` skips `UpdateProjectStatus`, records `ActionProjectStatus` (`Applied: false`), and sets `Changed: true`. On transient errors, `Tick` appends a warning to `res.Warnings` without failing the tick or mutating `Project.State`. On success, `Tick` updates `g.Project.State` and `res.Frontier.Project.State`, records `ActionProjectStatus` (`Applied: true`), and sets `Changed: true`. (9wzt)

### Requirement: Retry of a dead attempt
Moving an escalated, drift-paused, or closed-PR AI issue back to Ready is a retry. At dispatch, once capacity allows it, Tick partitions a Ready AI issue with an existing `plan:<ws>:<KEY>` attempt ([Autopilot](/hexokit/operator-autopilot.md#requirement-dropping-a-dead-attempt)) by attempt state:

- **Live pane or unspawned non-escalated pending item** (`paneAlive`, or `!Done && Pane == "" && len(EscalatedKeys) == 0`): repairs the Linear claim to `In Progress` without duplicating the tab.
- **Dead unfinished attempt** (`!Done && !paneAlive && (len(EscalatedKeys) > 0 || Pane != "")`): drops `plan:<ws>:<KEY>` via `CheckDead`/`DropDead`, preserving recorded `Leftover` (worktree/branch) for escalated, drift-paused, or exited-pane attempts.
- **Dead finished attempt** (`Done && !paneAlive`, e.g. closed-unmerged PR or `In Review` drift after Autopilot recorded `done_at`): drops `plan:<ws>:<KEY>` via `CheckRetryable`/`DropRetryable` and dispatches with an empty `Leftover{}` (fresh worktree, fresh context packet, fresh `UpstreamResults`).

A dry run drops nothing.

- An unfinished retry MAY reuse only the worktree or branch its own workspace's engine recorded for the dropped one, and never a worktree in which a pane of any tmux server works or whose setup failed. Every other dispatch asks for a new worktree.
- Tick checks the drop before it claims the issue. A refusal only a human can clear (an interrupted spawn, unfinished dependents) moves the issue to Needs Input with the reason and the commands that clear it. A busy queue or unreadable panes leave it Ready with a warning in the daemon log.

`xk plan retry <issue-key> [--hint <text | ->] [--project <id-or-url>] [-L <ws>] [--json]` provides the CLI path: it verifies the issue is AI-owned and non-terminal (refusing `decision`/`gate` and terminal states without writing), posts an optional `Retry hint: <text>` comment, and transitions the issue to `Ready` via daemon-first `POST /api/plans/{id}/issues/{key}/state` (direct Linear fallback + wake markers when no daemon can take the write).

#### Scenario: interrupted spawn
- **GIVEN** a daemon killed while a worker's tab opened, and a human who chose Retry
- **WHEN** the next ticks run
- **THEN** the issue goes to Needs Input once, with one comment, and nothing is dispatched
- **AND** after `xk operator autopilot rm plan:<ws>:<KEY>` a retry dispatches it

### Requirement: Pushes to the human
Each pass sends at most one push: the plan completed, a blocker is new on the human frontier, or the plan reached HITL Quiescence (only human blockers are left and no agent runs). It names the top blocker and its unlock count and links to `/<workspace>?plan=queue`. Each event is announced once and forgotten when it ends, so a blocker that returns and a new quiescent spell are announced again. The record is in memory for the daemon's lifetime.

### Requirement: Tick triggers
The daemon runs the deterministic tick as a first-class phase inside `operatorloop.HostLoop` ([operator-loop](/hexokit/operator-loop.md)) on every `30s` deterministic cadence and on wake signals (`operator/host.wake` / `NotifyWake`), never blocked by in-flight LLM triage runs. An unbound workspace makes no Linear call. A plan write records a trigger in `$XDG_STATE_HOME/hexokit/operator/host.wake` (`operator.WriteHostWake`): `plan-tick:<slug>`, `plan-result:<KEY>` (`xk plan result`), `plan-answer:<KEY>`, `plan-reject:<KEY>`, `plan-state:<KEY>`, `plan-policy:<slug>`, `plan-bind`. A tick that changes Linear calls `Server.PlanChanged(slug)`, which drops both the cached graph (`InvalidateGraph`) and cached project list (`InvalidateProjects`) in `HostCache` and announces `event: plans`. (9wzt)

After a successful `answer`, `reject`, `state`, or `policy` write the daemon writes `operator/host.wake`, signals `HostLoop.NotifyWake()`, and starts a background tick in each bound workspace; the response does not wait for it. `wakePlanWorkspaces` reports `wake.Loop = s.planCronTicker()` and `muted[server] = !s.planCronTicker()`. At most one tick per workspace runs and one more is queued. A disabled `cron_ticker` suppresses the background kick. `lockPlanTick` (combined with `autopilot`'s `pass-<ws>.lock`) keeps kicked ticks and `HostLoop` passes for the same workspace from overlapping. `xk plan tick` run by hand is outside that lock and relies on the claim check. (vw1l)

### Requirement: HTTP join
`/api/plans` routes (catalogue: [api-and-sockets](/hexokit/api-and-sockets.md#api-layer)) join the cached graph, workspace bindings, plan tabs and the PR snapshot per request. The join MUST NOT run `gh`.

- Default `GET /api/plans` (absent or falsy `include_unbound`) lists only plans bound to a live workspace. A plan that cannot be read is a row with `error`.
- `GET /api/plans?include_unbound=1` (or `true`), when `configured: true`, lists bound plans first (sorted by `slug_id`, including bound plans in terminal states), followed by active unbound Linear projects from `HostCache.ListProjects` in `UpdatedAt` descending order. Terminal Linear project states (`completed`, `canceled`, `cancelled`) are excluded from unbound discovery, UUID/slug aliases matching bound rows are deduplicated, and unbound plan graphs hydrate concurrently through `HostCache.GetGraph` (`planWorkspaceReads = 8`) with `workspaces: []`. If `ListProjects` fails, the handler logs a warning and returns `200` with the bound plans; if an individual unbound project's graph fetch fails, the row carries `slug_id`, `workspaces: []`, `name`, `url`, and `error`.
- `GET /api/plans/{id}` returns the project, bound workspaces, issues (bucket, `explanation: {why, next_to_run}`, blockers, `## Result`, tabs with agent state plus optional `idle_duration` and `pane_tail`, PR, plus `omitempty` `parent_key`, `has_sub_issues`, and `mode`), the ranked `human_queue`, and `clear_queue`, one blocker card per entry in the same order. For live tabs belonging to `BlockerStuckAgent` cards, the handler captures up to `stuckPaneTailLines` (16) plain-text lines from the active pane concurrently via `tmux.CapturePanePlainCtx` (`planDeps.capturePane`) under `stuckPaneCaptureTimeout` (2s), trims trailing blank rows via `tailLines`, and omits `pane_tail` on capture failure or non-stuck tabs without failing the request. Capacity-held `AI_READY` issues carry `BUCKET = WAITING_CAPACITY` and `CapacityExplanation` in `explanation`. (vw1l, 9egr, u403)
- `GET /api/plans/{id}/artifacts/*` serves repo-relative `.html`, `.pdf`, and `.md`/`.markdown`/`.excalidraw` artifacts referenced by upstream `## Result` comments. It validates `{id}` (`planIDParam`, `400`), optional `?repo=<name>` (`400` on path separators, `..`, `.`, or control characters), and optional `?source=<KEY>` (`validate.ValidateIssueKey`, `400` on invalid Linear keys, traversal, or control characters), resolves the repository root via `planmachine.ResolveRepoRoot` (honoring `?repo=`, `policy.default_repo` via `hop`, and bound workspace `@rk_srv_operator_root`, returning `404` when unresolved so unbound plans with a `hop`-registered repo work), and resolves files in three tiers while preserving symlink containment (Constitution I) and `servePresentFile` viewer-shell / `X-Present-Format` / `?raw=1` semantics: (1) when `?source=` is present, live git worktrees of `root` verified via `gitinfo.ListWorktrees` (Autopilot attempt's recorded `Worktree` from host `state.yaml`, then `<parent>/<repo>.worktrees/plan-<lower(source)>` derived via `operator.WorktreeNameFor`, then any live worktree matching that branch/basename); (2) the base repository checkout `<root>/<rel>` on disk (`resolvePresentFile` → `servePresentOpenedFile`); (3) git object fallback via `git --literal-pathspecs ls-tree -z` + `git cat-file blob` (32 MiB cap, accepting only regular file blobs `100644`/`100755`, rejecting symlinks `120000` and submodules `160000`, checking `index.html` once on directory trees `040000`) across `origin/<default-branch>`, local/remote `plan-<lower(source)>` branches, and `HEAD`, with a per-root 30s-throttled miss-only `git fetch --quiet --no-tags origin <default-branch>` (5s timeout, never mutating the working tree). On the frontend, `extractPlanArtifacts` (`app/frontend/src/lib/plan-artifacts.ts`) appends `?source=<sourceKey>` alongside `?repo=`, query params, and `#fragment`, and deduplicates candidates across three rules: (1) `/api/plans/{slug}/artifacts/<path>` keys normalize canonical pathname, sorted non-volatile query params (stripping `source`, `v`, and `repo`), and `#fragment`, collapsing compatible repos (identical, or at least one side lacking an explicit `source.repo`/query `?repo=` while inheriting `defaultRepo` or empty) into a single entry that prefers the explicit-repo candidate (upgrading earlier slots in place with custom label preservation) while keeping distinct explicit non-empty repos separate; (2) `/present/...` keys strip volatile `?v=` cache-buster params while preserving the retained `previewUrl` and `displayPath`; (3) `/present/.../<basename>` and `/api/plans/{slug}/artifacts/.../<basename>` pairs collapse into one durable `/api/plans/{slug}/artifacts/...` entry regardless of arrival order (preserving slot order and custom labels) while keeping distinct basenames, distinct repo paths sharing a basename, and external/`/files/`/`/proxy/` URLs separate. (u403, 19ro, oqbq)
- An issue's PR is its tab's PR only for a `build` in a linked worktree; otherwise it is the cached PR whose title or head branch carries the issue key as a whole token, preferring merged, then open, then closed. Only the viewer's own PRs are cached.
- A workspace whose binding or tabs cannot be read is left out of a `GET` without saying so.
- `POST /api/plans/{id}/refresh` refetches from Linear, starts a PR status refresh, returns the detail and announces the plan.

Known gap: where an issue's repo root is itself a linked worktree, a `build` tab charted there shows that checkout's PR.

Workspace reads run concurrently, at most 8 at a time with a 5s deadline each, so a hung tmux server costs only its own read. Linear work is detached from the request's cancellation (30s for reads, 60s for writes) so a disconnect cannot cut a write sequence short.

Status codes: `400` invalid input, `403` a tab or binding in `rk-daemon`, `404` unknown plan or issue (or, for bind, a workspace that is not running), `409` not applicable, `429` Linear rate-limited (with `Retry-After` on writes and cold reads), `500` a tmux or local failure, `502` Linear failed, `503` no credentials. Request bodies are capped at 64 KiB.

### Requirement: Blocker cards
`planmachine.ClearQueue` MUST be the one source of cards for the API and the CLI. A card has a type (`decision`, `gate`, `stuck_agent`, `upstream_drift`, `canceled_edge`, `scope_exception`), the actions it allows (`answer`, `reject`, `retry`, `cancel`, `chart`), `explanation: {why, next_to_run}`, a question, options and the direct upstream results. `BlockerGate` cards carry `[BlockerAnswer, BlockerReject, BlockerChart]`; `BlockerDecision` cards carry `[BlockerAnswer, BlockerChart]`. The question is the description's `## Question`, else the description, else the title. An AI-owned `Needs Input` issue whose latest Plan Machine status comment starts with `Upstream ## Result drift detected by Plan Machine:` (checked after canceled-blocker, human-kind, and `authority: explore` rules) classifies as `upstream_drift` with actions `[retry, cancel, chart]`. (vw1l)

Options are read only for cards that take an answer, first match wins:

1. the list items under `## Options` in the description
2. the same section in a direct upstream `## Result`
3. a `Recommendation:` line in either
4. for a `gate`, the single option `Approve`

An item is `**Label** — detail`, with `(recommended)` as a mark. `BuildContextPacket` tells a `research` or `prototype` worker whose issue blocks a decision to end its result this way.

At most one option is `recommended`, and only when the marks and `Recommendation:` lines agree. A line names an option by its whole label. A line that names none counts as disagreement, except the marked label followed by a reason (because, since, due to). A description that recommends outranks upstream results for its own list. An option read from a line alone, and `Approve`, are never recommended. `TBD` and similar are never options; `None`, `Pending` or `Unknown` are, when the list gives them a detail.

#### Scenario: conflicting advice
- **GIVEN** two upstream results that recommend different options of the list
- **WHEN** the card is built
- **THEN** every option is offered and none is recommended

### Requirement: CLI sweep and proposal guardrails
`xk plan inbox` lists the cards, `answer <KEY>` records an approval/choice, `reject <KEY> <reason | ->` rejects a gate or drops a decision with a denial reason, `retry <KEY>` moves an AI issue back to Ready with an optional `--hint`, `chart <KEY>` opens a tab, `clear` steps through them in a terminal (supporting `[d] reject` on `BlockerReject` cards), `show` and `frontier` include `explanation` (`why` / `next:`) in both human and `--json` output, and `policy` inspects or updates `## Policy`. `clear` needs a TTY and names `inbox --json` and `answer` as the script path; it re-reads the queue before each card and carries on after a failed write. (vw1l)

`xk plan propose [<project-id-or-url>] --title <title> [--kind <kind>] [--repo <repo>] [--parent <KEY>] [--desc <text | ->] [--blocks <KEY>]... [--blocked-by <KEY>]...` creates new issues or multi-PR sub-issues strictly in `Backlog` (it exposes no `--state` flag so agents cannot self-authorize `Ready`). It validates `--title`, `--kind`, `--parent`, and edge keys (rejecting contradictions where a key appears in both `--blocks` and `--blocked-by`) and pre-resolves parent and edge targets via `GetIssue` before calling `CreateIssue`, then wires `CreateBlockRelation` edges atomically. `BuildContextPacket` points `build` workers to `xk plan propose`.

`answer`, `reject`, `retry`, and `policy` writes go to the daemon first. They write directly to Linear (with the same `planmachine.RecordAnswer` / `RecordReject` / `MoveIssue` / `UpdateProjectPolicy` logic plus wake markers on bound workspaces) only when the daemon cannot take the write (no listener, no plan routes, no key — `errNoPlanDaemon`), and never after a timeout or 4xx refusal, since a timed-out write may have happened. `xk plan policy` with no mutation flags reads and prints the current `ProjectPolicy`. `chart` needs the daemon. (vw1l)

### Requirement: Human writes
`POST …/answer` MUST apply only to `decision` and `gate` issues that are not terminal, read fresh from Linear. It writes, in order, the `## Result` comment, the decision bullet under `## Decisions So Far` (decisions only; `gist` defaults to the result's first content line, cut to 300 bytes), then Done. A failure leaves the issue open, and a retry finishes it without a second comment.

`POST /api/plans/{id}/issues/{key}/reject` (`planmachine.RecordReject`) MUST accept `{"reason": "..."}` (`400` on empty reason), verify the issue is an open `gate` or `decision` (`409` on AI-owned or already-terminal issues), share the `"content:" + slug` per-project lock with `answer` and `policy`, write the canonical `## Result` comment first (formatting single-line reasons as `- **Rejected:** <reason>`, idempotent via `sameMarkdown`), and move the issue to `Canceled` (never `Done`). Downstream dependents are caught fail-closed by `ComputeFrontier` / `Tick` (`ActionFailClosed` → `Needs Input`). (vw1l)

`POST /api/plans/{id}/policy` MUST accept a strict partial-merge `linear.PolicyPatch` JSON body (`authority`, `merge_mode`, `review_cap`, `default_repo`, `owner_host`, `base_branch`; capped at 64 KiB, unknown fields and empty patches rejected `400`). It shares a per-project content lock (`"content:" + slug`) with `POST …/answer`, `POST …/reject`, and `POST …/bind` so concurrent `## Policy` and `## Decisions So Far` mutations never clobber `Project.content`. On success it invalidates the host cache, wakes bound workspaces with `plan-policy:<slug>` and kicks background ticks, broadcasts `event: plans`, and returns `{project_slug, policy, woke, unreadable}`. (bzce)

`POST …/state` accepts Backlog, Ready (or `Todo`), Needs Input and Canceled. Done comes only from an answer or from evidence; In Progress and In Review are claims the tick owns. The route does not check the issue's current state or kind.

`answer`, `reject`, `state`, and `policy` return `woke: [{workspace, loop}]` and `unreadable`; `loop` is false when nothing will consume the marker. When the workspaces cannot be listed at all, both arrays are empty and only the log says the wake was skipped.

`POST /api/plans/{id}/execution-host` (`api/plans_execution_host.go`) switches a whole plan's execution host between the local host and any configured `hosts.yaml` peer by reusing Linear `## Policy` `owner_host` fencing and workspace `@rk_srv_plan_project` bindings (no live migration or new host provisioning). Under the shared `"content:" + slug` lock, it fetches a fresh graph from Linear and refuses `409 Conflict` when any workers are active (`board.frontier.Running` or live unfinished non-escalated Autopilot attempts locally or on the current remote owner via `local_active_attempts`). For remote targets it probes `/api/health` (`502` on unavailable), verifies Linear access and selects an already-bound or free unbound non-`rk-daemon` workspace without hijacking workspaces bound to other plans (`409` on unprepared), and delegates to `POST <peer>/api/plans/{ref}/bind` (`takeover: true`, with `owner_host` rollback on mid-bind tmux failure) before invalidating local cache, best-effort refreshing a replaced remote owner's cache, and broadcasting `event: plans`. `GET /api/plans/{id}` attaches `execution_host` (`current`, `owner_host?`, `local_host`, `is_local`, `active_workers`, `local_active_attempts?`, and `hosts`). (SHL-182)

`xk plan bind <project-id-or-url> [--takeover] [-L <ws>] [--json]` and `POST /api/plans/{id}/bind` (`{"server", "takeover"?}`) stamp this host's canonical normalized short name into Linear `## Policy` `owner_host` (daemon-first via `POST /api/plans/{slug}/policy` with direct Linear fallback on CLI; under the `"content:" + slug` lock on the API) before setting `@rk_srv_plan_project`. When the plan is owned by another host and `--takeover` / `takeover: true` is absent, bind refuses without mutating Linear or tmux (exit `1` on CLI, `409 Conflict` on API); with takeover, it transfers `owner_host` and reports `previous_owner`. When Linear auth is unconfigured, `xk plan bind` still sets `@rk_srv_plan_project` with a non-fatal stderr note. `xk plan unbind [-L <ws>] [--json]` clears `@rk_srv_plan_project` and removes `owner_host` only when no other live local workspace remains bound to the plan and the stamped owner matches self (never clobbering another host's ownership). `xk plan policy` exposes `--owner-host` and `--base-branch` and displays both fields, and `xk plan show` includes `owner_host` and `base_branch` on its `Policy:` line. `bind` refuses `rk-daemon` (`403`) and a server that is not running, since setting an option would start one. (fx4e, bzce)

#### Scenario: an AI issue cannot be answered
- **GIVEN** an open `build` issue
- **WHEN** a client posts an answer for it
- **THEN** the response is `409` and nothing is written

### Requirement: Chart tabs
`POST …/chart` MUST focus the issue's existing tab when a readable bound workspace has one (`created: false`). Otherwise it opens one: in the named or only bound workspace (`400` when several are bound and none is named), in the named or first user session, at the repo checkout without a worktree ([xk-riff](/hexokit/xk-riff.md)). The repo comes from the issue's `repo:` label or the policy's default through the hop registry, else the workspace's operator root. Calls are serialized per issue, so a double click yields one tab.

The route MUST refuse with `500`, naming the workspaces, when no tab is found and any workspace's binding, or any bound workspace's tab list, cannot be read; this holds even when `server` names a readable one.

The tab is linked in the same tmux command sequence that creates it, and the pane command stamps itself as a backstop for a client that dies mid-sequence. A failed link, or a tab whose window id cannot be found, is killed. The prompt (`BuildChartPacket`: project map, issue brief, direct upstream results, chart rule) stays within 12 KiB of quoted command line by shortening long bodies, never the rule. The rule opens with a pointer to `xk skill plan`, forbids any record before the human confirms, and forbids moving an AI-owned issue to Done. (991r)

Charting claims nothing: a Ready AI issue with a chart tab is still dispatched by the tick.

Known gap: when `new-window` times out, the surviving linked tab has no recorded agent preset, and a CLI that takes no opening prompt (kimi, gemini) never receives the packet. A retry focuses that bare tab.

#### Scenario: a hung workspace
- **GIVEN** two bound workspaces, one not answering, and no tab for the issue in the other
- **WHEN** a client charts the issue
- **THEN** the response names the unreadable workspace and no tab is opened

### Requirement: Plan skill topic
`xk skill plan` serves the static Plan Machine topic page (canonical `docs/site/skill/plan.md`, ≤ 250 lines, synced byte-identical to `app/backend/cmd/xk/skill/plan.md` by `scripts/sync-skill.sh`, indexed in `docs/site/skill.md` § Topics, registered in `skillTopics["plan"]`, and mirrored in `internal/mcp/policy.go`'s `skillTopicIDs` for `skill_topic(topic: "plan")`). It teaches every agent CLI plan drafting (`Project.content` Goal + Policy, single-owner `kind`s, `1 build leaf = 1 repo = 1 PR` via Parent → Sub-Issues, `blocks` edges), Chart in Tab (`## Result` / `## Options`, confirmation guardrails, never marking AI-owned issues `Done`), fog graduation (`xk plan propose`, `Backlog`-only), upstream drift + `xk plan retry`, the full `xk plan` CLI surface, and `/plan/$id` + `/<workspace>?plan=queue` URLs. `TestSkillTopicCommandsResolve` resolves every fenced `xk plan` command and flag against `newRootCmd()`, and `TestPlanTopicRules` pins the core workflow rules. (991r)

### Requirement: Dedicated `/plan/$id` DAG view & policy switcher
`/plan/$id` (`PlanPage`, lazy route under `Shell` + `Sidebar` — Constitution IV's fifth fixed route) mounts `<main style={{ gridArea: "content" }}>` inside `Shell` (keeping the DAG and inspector visible and expanding horizontally when the desktop sidebar collapses) and renders a live topological graph surface driven exclusively by `usePlansGen()` (`/ws/state` `event: plans` and reconnect) with zero client polling. (9egr, m4x7)

- **Plan Header**: relies on the persistent TopBar center heading for the project name and renders a `DAG | Operator` segmented tablist (`role="tablist"`, `aria-label="Plan view tabs"`, `data-testid="plan-view-tabs"`) alongside compact workspace link chips (`⊞ <ws>`, with `@rk_srv_plan_project` binding noted in the tooltip, or `Unbound`), an interactive **Execution host** `<select>` (`data-testid="plan-execution-host-select"`, mirrored on mobile) defaulting to the local host and listing configured remote hosts from `detail.execution_host.hosts` (posting to `POST /api/plans/{id}/execution-host`, disabling with an inline explanation when active workers must finish first, and reverting with an accessible alert on unavailable/unprepared errors), an interactive `merge_mode` `<select>` (`merge-auto`, `stacked-prs`, `cherry-pick-ladder`, plus active `integration-branch`/`plain`) posting `{"merge_mode": next}` to `POST /api/plans/{id}/policy` (reverting with an accessible alert on error), a display-only `authority` badge (`explore | build | deliver`), a compact `base: <branch>` badge (`data-testid="plan-base-branch-badge"`) when `policy.base_branch` is set, `Needs You (N)` pill opening Clear Queue (yellow when `N > 0`, quiet neutral at `0`), collapsible `☰ Map` drawer rendering `Project.content` plus `## Policy (Live)` (including `owner_host` and `base_branch` when set), `↻ Refresh` (`POST /api/plans/{id}/refresh`), and `Linear ↗`. Switching to `Operator` replaces the Frontier strip and `DAG + IssueInspector` split with full-height `<PlanOperatorPane />` (`app/frontend/src/components/plan/plan-operator-pane.tsx`). (m4x7, bzce, 261226-joq3, SHL-182)
- **Frontier Strip**: interactive filter chips for `All` (showing visible issue count) and the 9 lifecycle status buckets grouped into 3 semantic tiers (`FRONTIER_FILTER_GROUPS`: Active `HITL_ACTIONABLE`/`AI_RUNNING`/`IN_REVIEW`/`AI_READY`, Queued `WAITING_CAPACITY`/`BLOCKED`/`BACKLOG`, Terminal `DONE`/`CANCELED`; structural `CONTAINER` excluded from filter chips), separated by hairline dividers strictly between non-empty visible groups. Zero-count buckets fold behind a `+N empty` / `Hide empty` toggle (`aria-expanded`) while keeping any selected `filterBucket` visible even at count `0`. Whenever `counts.CANCELED > 0`, a compact `Show canceled (N)` toggle (`aria-pressed`, styled via `controlClass({ variant: "toggle", ... })`) sits in the strip alongside the right-aligned capacity pill (`Workers <running>/4 · Review Cap <in_review>/<review_cap>`, `HITL Quiescent`, `Plan Complete`), fitting on a single row at 1280px desktop width. Ephemeral view state `showCanceled` defaults to `false`: clicking `bucket-chip-CANCELED` or any hidden canceled reference in `IssueInspector` (`Blocked By`/`Blocks`/`Sub-Issues`/`parent`) automatically enables `showCanceled`; toggling `showCanceled` off resets `filterBucket === "CANCELED"` to `"ALL"` and falls back `selectedIssue` to the next visible issue. Filtering dims non-matching nodes and edges while keeping a `CONTAINER` frame visible if any child matches. (m4x7, thob)
- **DAG Layout & Canvas** (`dag-layout.ts`, `dag-canvas.tsx`): pure TypeScript `filterVisiblePlanIssues(issues, showCanceled)` and `computeDagLayout(issues, policy, options)` (`options?.showCanceled` defaults to `true` for direct callers; `PlanPage` passes `{ showCanceled }`) exclude non-blocking `CANCELED` issues when `showCanceled` is `false` while retaining any `CANCELED` issue blocking an open non-terminal issue (`blocked_by` or `canceled_blockers`, fail-closed `canceled_edge`) and pruning `CONTAINER` parents whose only children in the graph are hidden canceled issues. `computeDagLayout` assigns cycle-safe left-to-right topological waves over the visible issues (compacting waves without empty gaps or dangling edges), encloses `parent_key` sub-issues inside dashed purple `CONTAINER` frames with live `done/total sub-issues Done` progress bars, and draws SVG cubic Bézier edges styled by live blocker semantics (`Done` green solid, same-repo `In Review` `build` under `stacked-prs`/`cherry-pick-ladder` cyan dashed, `Canceled`/`Duplicate` red dashed fail-closed, `Pending` muted solid). `DagCanvas` maintains an atomic floating-point `{ scale, x, y }` transform (`MIN_SCALE = 0.45`, `MAX_SCALE = 1.5`) with initial auto-fit, primary-button drag pan (including through `pointer-events-none` `CONTAINER` frame bodies while restricting container click/keyboard selection to `container-header-${key}` title bars), a native `{ passive: false }` `wheel` listener that normalizes `deltaMode` (pixel/line/page), clamps delta (`±80px`), calls `preventDefault()`, and applies cursor-anchored delta-proportional exponential scaling (`Math.exp(-clamped * k)` for scroll and `ctrlKey`/`metaKey` pinch), viewport-center-anchored `−`/`+` zoom buttons alongside `Fit`, and an all-canceled empty-state hint when every issue is hidden. (9egr, thob, f4d8)
- **Issue Inspector** (`issue-inspector.tsx`, `use-plan-inspector-resize.ts`): persistent right-side panel on desktop DAG view (`lg:grid-cols-[minmax(0,1fr)_var(--plan-inspector-width)]`, default `342px`) with a desktop-only (`hidden lg:block`) pointer-capture `col-resize` `rk-divider` handle (`role="separator"`, `aria-orientation="vertical"`, `data-testid="issue-inspector-resize-handle"`) along its left border. Dragging left widens and dragging right narrows the panel within `[280px, min(680px, 60% of container width)]` (clamped live via `ResizeObserver` and `window` `resize`, lighting `rk-sash-lit`, registering `useOccludes("transient", isDragging)`, and suppressing text selection / pane pointer interference during drag). Committed widths persist per viewer in `localStorage["hexokit-plan-inspector-width"]` (try/catch guarded; zero-movement clicks and narrow-viewport clamps do not overwrite a wider stored preference); double-clicking the handle, pressing `Enter`, or running `Plan: Reset inspector width` resets to `342px`, and `ArrowLeft`/`ArrowRight` (±24px, ±48px with `Shift`), `Home` (280px), and `End` (max) adjust via keyboard. Below `lg` the split stacks single-column with the handle hidden, and mobile renders `MobilePlanView` unchanged. The panel displays metadata, live tab links, PR/CI status, `issue.explanation` (`Why` + `Next to run`, falling back to `reason`), `<StuckPaneTail>` (`stuck-pane-tail.tsx`) for `stuck_agent` live tabs with `pane_tail` (expanded by default with `aria-expanded` collapse/expand toggle and clickable `↗ Focus <server>/<window_id>`), `## Result`, clickable `Blocked By`/`Blocks`/`parent` jumps, `CONTAINER` sub-issue progress list, and a two-path action hierarchy: (u403, oqbq)
  - **Decide now**: inline composer open by default on `HITL_ACTIONABLE` non-terminal `decision` and `gate` issues (and behind a single non-duplicating trigger button on `BLOCKED`/`BACKLOG` answerable issues that hides while the composer is open), offering preset chips plus an explicit `Custom answer` chip for direct textarea entry, `✓ Finalize Decision → Done` (`/answer`) on decisions, `✓ Approve Gate → Done` (`/answer`) vs `✕ Reject → Canceled` (`/reject` with required non-empty denial reason and fail-closed note) on gates, and `↗ Preview Artifact` opening `<ArtifactPreviewModal>` (`artifact-preview-modal.tsx`, `useOccludes("modal", true)`, `z-50`, sandboxed `<iframe>`) when `extractIssueArtifacts` (`lib/plan-artifacts.ts`) finds upstream `## Result` or issue artifact links/paths.
  - **Discuss first** (`DISCUSS FIRST · DOES NOT CLOSE ISSUE`): houses `Discuss with Operator` (invoking `onDiscussWithOperator`, which switches `/plan/$id` to the embedded `Operator` tab, closes any mobile inspector sheet, pre-fills `buildDiscussPrompt(detail, selectedIssue)` into the Host Operator compose draft without auto-sending, and focuses `plan-operator-compose-input`; falls back to `requestQuakeTerminal({ action: "open", draft })` outside `/plan/$id`, always enabled even when unbound) and `◆ Chart in Tab` / `↗ Focus <window_id>` (disabled with inline guidance `Bind a workspace to chart in tab — Discuss with Operator works now.` when unbound with no live tab).
  - **Escalated retry & utility overflow**: `↺ Retry → Ready` on escalated AI issues, quiet `Linear ↗` / `Clear Queue` (`focusKey`) footer links, and a `⋯ More actions` popover (`useOccludes("transient", moreOpen)`) containing `▶ Move → Ready` / `⏸ Ready → Backlog`, `◆ Open Clear Queue`, `↗ Open in Linear`, and 2-step `✕ Cancel issue…` on non-gate leaves. (u403)
- **Embedded `Operator` Pane (`PlanOperatorPane`, `app/frontend/src/components/plan/plan-operator-pane.tsx`)**: mounts when the `Operator` tab is selected on desktop or mobile (unmounting cleanly when switching back to `DAG`/`Frontier`/`Graph` so at most one PTY relay stream attaches), attaches `DAEMON_SERVER` (`"rk-daemon"`), and resolves the singleton Host Operator via `resolveHostOperatorTarget(sessionsByServer)`. Header shows the live status glyph, `Host Operator (rk-daemon)`, plan scope badge, and internal `Terminal | Tasks | Activity | Cron` `QuakeSegments` switcher. When `detail.workspaces.length === 0` (unbound plan), an informational **Unbound plan mode** banner (`data-testid="plan-operator-unbound-banner"`) renders with an inline `Bind workspace` menu (`plan-operator-bind-workspace`, reusing `bindPlan` and `NewSheet`), while the `Terminal` segment (with `Start operator` on `rk-daemon` when stopped), `Tasks | Activity | Cron` (`All` scope), `Discuss with Operator`, and the docked `QuakeCompose` bar (`Plan: <name>` context chip, `data-testid="plan-operator-compose-input"`) all work immediately for Wave 0 brainstorming. On `Tasks | Activity | Cron`, `QuakeScopeFilter` toggles `Current workspace` (default when bound to a non-daemon workspace) vs `All` (forced when unbound). (261226-joq3)
- **Mobile 375px View** (`mobile-plan-view.tsx`): renders zero-overflow `Frontier | Graph | Operator` segmented tablist (`min-h-[36px]` coarse touch targets) defaulting to `Frontier` (ranked Clear Queue cards + visible bucket groups), editable `merge_mode` selector, compact `base: <branch>` badge (`data-testid="mobile-plan-base-branch-badge"`) when `policy.base_branch` is set, quiet neutral `Needs You (0)` pill (yellow when `N > 0`), mirrored `Show canceled (N)` toggle (`aria-pressed`, `controlClass`) when `counts.CANCELED > 0` filtering both `Frontier` and `Graph`, `<PlanOperatorPane compact />` on the `Operator` tab, and a focus-trapped full-screen Mobile Inspector sheet whose reference jumps auto-reveal hidden canceled issues and whose `Discuss with Operator` closes the sheet and switches to `Operator`. (9egr, m4x7, thob, bzce, 261226-joq3)
### Requirement: Change announcements
The plan watcher MUST read nothing while no state socket is connected. With clients it passes every 10s and on PR detector changes, and broadcasts `event: plans` for the plans whose graph (including `Stale`), bound workspaces, tabs, or PR overlay differ from its last mark. Linear revision probes delegate to one shared `HostCache.ProbeBatch` call per pass (reusing `HostLoop`'s shared `lastProbedAt`, adaptive `PollTier` intervals, 2× low-budget stretch, and 429 cooldown pause, with a forced initial probe when clients first connect).

- The first successful read of a graph, and of a workspace's tabs, after clients connect counts as a difference.
- A failed read is never a difference: the last binding, graph and tabs are kept.
- A pass waits at most 5s for probes. A slower probe runs on (up to 30s) and a later pass reads it, so slow Linear delays no tab event.

Known gaps:

- PR changes are announced only once the plan's graph has been read since a client connected.
- A liveness probe that fails fast for a transient reason drops a live workspace from the listing, which is announced as an unbind.
- When the last client leaves, a running probe is forgotten but not cancelled, and each reconnect can start another beside it.

## Design Decisions

### Cards are computed on the server
**Decision**: `planmachine.ClearQueue` builds the cards, and the API and CLI serve the same value.
**Why**: types and options come from Markdown and graph rules, and two parsers would drift.
**Rejected**: parsing in the frontend, which the CLI could not share.
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

### No recommendation over a wrong one
**Decision**: conflicting or free-text recommendations preselect nothing.
**Why**: a preselected option is one key from being recorded as the decision and marking the issue Done, and free text cannot be told from a hedge reliably.
**Rejected**: preselecting the first or most recent recommendation.
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

### Marker first, then a tick in the daemon
**Decision**: a human write leaves the durable wake marker and also starts a coalesced background tick.
**Why**: the marker survives a crash but waits for the cron ticker; the tick releases work at once, and `Tick` is idempotent, so both may run.
**Rejected**: a shorter cron interval, which speeds up every workspace's idle work.
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

### Tick infers retries from Ready while `xk plan retry` adds CLI hint support
**Decision**: Tick infers retries whenever a `Ready` AI issue has a dead `plan:<ws>:<KEY>` entry (escalated, non-escalated dead pane, or finished dead attempt), and `xk plan retry <KEY>` posts an optional hint comment and transitions the issue to `Ready`.
**Why**: Moves made directly in Linear Web/Mobile still trigger automatic retry in `Tick` without requiring a custom retry endpoint, while `xk plan retry` gives operators a validated terminal verb with hint recording and AI-only/non-terminal guards.
**Rejected**: Requiring a separate retry-only daemon route (leaves direct Linear state changes unretried).
*Introduced by*: 261226-n47q-plan-clear-queue-hitl-clearing

### Persist upstream result snapshots on `Attempt` in `state.yaml`
**Decision**: Store `UpstreamResults map[string]UpstreamResultSnapshot` (`{hash, summary}`) directly on `operator.Attempt` in host `state.yaml` (shared via type alias in `autopilot`), exposed via `QueueSnapshotItem`.
**Why**: Satisfies Constitution II (disposable daemon, zero new databases or state files) by keeping retry/drift metadata inside the single unified host store; storing a clipped summary alongside the SHA-256 hash lets drift pause comments show concrete old-vs-new content even after Linear overwrites the old comment text.
**Rejected**: Adding a separate sidecar drift-state file (violates single-file state and adds cleanup surface) or storing only the hash (cannot show old summary text after Linear edit).
*Introduced by*: 261226-boq6-plan-guardrails-drift-retry-policy; 261226-ki7c-unified-host-operator-state

### Share one per-project lock for `Project.content` mutations
**Decision**: `handlePlanAnswer` (`## Decisions So Far`) and `handlePlanPolicy` (`## Policy`) acquire the same per-project mutex key `"content:" + slug` in `s.plans.locks`.
**Why**: Both endpoints read-modify-write `Project.content` whole via Linear's `projectUpdate`; separate lock keys would allow a concurrent answer and policy update to overwrite each other.
**Rejected**: Separate `"answer:"` and `"policy:"` lock keys (data-loss race on `Project.content`).
*Introduced by*: 261226-boq6-plan-guardrails-drift-retry-policy

### Invalidate over the state socket, refetch over HTTP
**Decision**: `event: plans` carries a generation and plan slugs only; clients refetch with `GET`.
**Why**: the join is per request and built from three sources; the event stays small and needs no replay slot.
**Rejected**: pushing whole graphs over the socket.
*Introduced by*: 261225-txbf-plan-api-sse-chart-tab

### Human answers cannot complete AI-owned work
**Decision**: `answer` accepts only `decision` and `gate`, `state` cannot set Done, and the chart rule forbids it for AI kinds.
**Why**: an AI issue is Done on its own evidence, such as a merged PR; its dependents build on that evidence.
**Rejected**: answering any kind.
*Introduced by*: 261225-txbf-plan-api-sse-chart-tab

### Charting has its own prompt
**Decision**: `BuildChartPacket` asks the agent to work the issue out with the human and wait for confirmation.
**Why**: the dispatch packet (`BuildContextPacket`) tells an unattended worker to finish and record on its own, and has no rule for human-owned kinds.
**Rejected**: reusing the dispatch packet.
*Introduced by*: 261225-txbf-plan-api-sse-chart-tab

### Chart opens no tab while a workspace is unreadable
**Decision**: a missing tab counts only when every binding and every bound workspace's tab list was read.
**Why**: the unread workspace may already hold the tab, and a second tab splits the conversation about one issue. A stopped server drops out of the listing, so the refusal clears.
**Rejected**: opening in a readable workspace the caller names.
*Introduced by*: 261225-txbf-plan-api-sse-chart-tab

### Autopilot-first local persist before Linear `In Progress`
**Decision**: Persist `plan:<ws>:<KEY>` atomically into host `state.yaml` via `Enqueue` before calling Linear `UpdateIssueState(In Progress)`.
**Why**: Local persist under Autopilot's per-workspace pass lock and `state.yaml.lock` is atomic and idempotent; a crash between local persist and Linear write is self-healed on the next tick by `ActionRepairClaim` with zero duplicate spawns, eliminating stranded `In Progress` claims when `Enqueue` or rollback fails.
**Rejected**: Claiming Linear `In Progress` before `Enqueue` with a retry-loop rollback (strands issues in `In Progress` if the process crashes or Linear is unreachable during rollback).
*Introduced by*: 261226-vw1l-plan-autopilot-contract-reject-explainability; 261226-ki7c-unified-host-operator-state

### Gate orphan escalation on healthy probes and fall back on diamond DAGs
**Decision**: Escalate an `In Progress` AI issue as orphaned only when `queueSnapshotKnown`, `tabsKnown` (`Env.PlanTabs`), and `prCheckKnown` (for `build`) all succeed with negative findings, require `apItem.Pane != "" && !paneAlive(apItem, panes)` for uncompleted `research`/`prototype` workers without `## Result`, and fall back from `StackStrategyStacked` to `StackStrategyCherryPick` when a `stacked-prs` build has multiple `In Review` same-repo blockers.
**Why**: Prevents transient probe errors or unspawned pending attempts from false-escalating live work, and allows diamond DAG dependencies under `stacked-prs` to dispatch without failing `Enqueue`'s single-parent stacked limit.
**Rejected**: Escalating when any probe errored or `Pane == ""` (false-escalates healthy work), or rejecting diamond DAGs under `stacked-prs` at enqueue time.
*Introduced by*: 261226-vw1l-plan-autopilot-contract-reject-explainability

### Register `plan` inside the existing `skillTopics` and `skillTopicIDs` tables
**Decision**: Embed `docs/site/skill/plan.md` via `scripts/sync-skill.sh` into `app/backend/cmd/xk/skill/plan.md`, register it in `skillTopics`, mirror `"plan"` in `internal/mcp/policy.go`'s `skillTopicIDs`, and pin every fenced command via `TestSkillTopicCommandsResolve`.
**Why**: Reuses HexoKit's established static skill-topic pipeline (drift guard, 250-line budget guard, Cobra command/flag resolution test, and MCP `skill_topic` parity test) with zero bespoke plumbing.
**Rejected**: Shipping an unverified standalone markdown file or a custom `xk plan skill` subcommand (would bypass `shll standards skill`, `xk skill topics`, and MCP `skill_topic`).
*Introduced by*: 261226-991r-plan-charting-skill

### Pure TypeScript Topological Wave & Container Layout
**Decision**: Implement `computeDagLayout` directly in `app/frontend/src/components/plan/dag-layout.ts` using longest-path wave columns, cycle-safe DFS, and parent `CONTAINER` bounding-box packing around sub-issues.
**Why**: Zero added npm dependencies, deterministic coordinates for Vitest and Playwright assertions, and exact control over dashed purple `CONTAINER` frames and cubic Bézier edges.
**Rejected**: Adding `elkjs` or `reactflow` (heavy bundle weight, async worker complexity, and awkward custom container-progress overlays).
*Introduced by*: 261226-9egr-plan-dag-view-merge-mode

### Explicit `merge_mode` Select, Display-Only `authority` Badge
**Decision**: Make `merge_mode` an explicit `<select>` (`merge-auto` / `stacked-prs` / `cherry-pick-ladder`) backed by `POST /api/plans/{id}/policy` (with matching `Cmd+K` entries), while rendering `authority` as a non-mutating status badge.
**Why**: Keeps `merge_mode` directly switchable from the `/plan/$id` header while preventing an accidental click on a header badge from promoting a live project from `authority: build` to `authority: deliver` (which auto-merges green PRs).
**Rejected**: Porting a click-to-cycle `authority` preview button directly to live `POST /policy`.
*Introduced by*: 261226-9egr-plan-dag-view-merge-mode

### Semantic Tiered Frontier Strip with Zero-Count Folding
**Decision**: Exclude `CONTAINER` from `[data-testid="frontier-strip"]`, group the 9 status buckets into Active / Queued / Terminal tiers separated by hairline dividers rendered only between non-empty visible groups, and fold zero-count buckets behind a `+N empty` (`aria-expanded`) toggle while pinning the active `filterBucket`.
**Why**: Keeps the filter strip scannable and single-row at 1280px alongside `plan-capacity-pill` on realistic plans where most buckets are empty, while keeping all 9 lifecycle filters one click away and preserving `DagCanvas`'s automatic parent `CONTAINER` frame visibility.
**Rejected**: Rendering all 11 flat peer chips always visible (wraps `plan-capacity-pill` onto a second row and buries active counts under zero-count noise) or moving empty buckets into a separate dropdown menu (adds popover chrome and breaks inline semantic tier scanning).
*Introduced by*: 261226-m4x7-plan-sidebar-collapse-frontier-cleanup

### Embedded `/plan/$id` Operator Tab with Unbound Wave 0 Support
**Decision**: Embed `<PlanOperatorPane />` inside `/plan/$id` under desktop `DAG | Operator` and mobile `Frontier | Graph | Operator` tabs (mounting only while the `Operator` tab is selected and suppressing `QuakeTerminalTongue` on `/plan/$id`), backed by the singleton `rk-daemon` Host Operator and re-using `QuakeCompose` / `QuakeScopeFilter` from `quake-terminal.tsx`.
**Why**: Wave 0 planning happens before any workspace is bound; an embedded tab lets users brainstorm with the Host Operator and run `Discuss with Operator` inside `/plan/$id` on both desktop and 375 px mobile without a floating drawer or workspace prerequisite, while unmounting on tab-away keeps one relay stream active.
**Rejected**: Opening the floating `⌘J` drawer for `/plan/$id` discussions (breaks mobile tab parity and obscures the plan header/bind flow) or duplicating compose/scope markup inside `PlanOperatorPane`.
*Introduced by*: 261226-joq3-host-operator-ui-cutover

### Reuse `servePresentFile` for Plan Artifact Serving
**Decision**: Serve repo-relative plan artifacts from `GET /api/plans/{id}/artifacts/*` by resolving the repo root via `planmachine.ResolveRepoRoot` and delegating file serving directly to `servePresentFile` (`app/backend/api/present.go`).
**Why**: `servePresentFile` already implements Constitution I symlink-resolved containment, directory index handling without listings, relative-asset URL paths, and automatic read-only Markdown/Excalidraw viewer-shell wrapping — zero duplicated security or MIME logic.
**Rejected**: Adding a separate static file server or reading files directly with `filepath.Clean` prefix checks (duplicates containment logic and misses intra-tree symlink handling and Markdown viewer support).
*Introduced by*: 261226-u403-plan-inspector-clear-queue-ux

### Opt-in `?include_unbound=1` query parameter on `GET /api/plans`
**Decision**: Keep default `GET /api/plans` bound-only and return bound + active unbound Linear projects when `?include_unbound=1` (or `true`) is passed.
**Why**: Preserves 100% compatibility with existing bound-plan API consumers and tests while giving the Sidebar and Host Overview immediate unbound discovery with live `Needs You` counts in one request.
**Rejected**: Changing default `GET /api/plans` unconditionally (breaks bound-only assumptions in existing callers and tests) or adding a separate `/api/plans/unbound` endpoint (forces two client fetches and duplicate workspace-binding joins).
*Introduced by*: 261226-a36s-plans-sidebar-unbound-discovery

### Normalize `owner_host` to canonical short host names with multi-alias self matching
**Decision**: Stamp `owner_host` using the host's canonical normalized short name (`hosts.DeriveName` / `resolveLocalHostIdentity`) and evaluate ownership via `hosts.MatchesOwnerHost` against all self aliases, FQDNs, canonical URL, and local origins.
**Why**: Works identically on Tailscale and local-only machines, matches `hosts.yaml` peer names, stays concise inside Linear `## Policy` Markdown, and tolerates hand-edited FQDNs or URLs.
**Rejected**: Requiring a `*.ts.net` canonical URL in `owner_host` (breaks local-only hosts and is noisy in Linear Markdown).
*Introduced by*: 261226-fx4e-multi-host-operator-federation-fencing

### Default-Hidden Ephemeral Canceled Filter with Fail-Closed Retention
**Decision**: Hold `showCanceled` as ephemeral component state (`false` by default) in `PlanPageContent`, exclude non-blocking `CANCELED` issues and canceled-only `CONTAINER` frames via pure `filterVisiblePlanIssues` before wave assignment in `computeDagLayout`, keep fail-closed `CANCELED` blockers of open non-terminal issues visible, and auto-enable `showCanceled` on `Canceled` bucket or Inspector reference clicks.
**Why**: Eliminates superseded-issue DAG clutter and empty container frames while preserving Constitution IV's zero-settings-creep rule, Plan Machine's fail-closed `canceled_edge` visibility, and dead-end-free navigation across desktop, mobile, and `Cmd+K`.
**Rejected**: Dimming canceled nodes in CSS while keeping them in the layout (leaves wave gaps, dangling edges, and empty containers), or persisting `showCanceled` to localStorage/settings (unnecessary viewer state for a per-inspection toggle, contradicting `filterBucket`/`mapOpen`).
*Introduced by*: 261226-thob-plan-hide-canceled-toggle

### Verified Worktree Membership and `ls-tree` Mode Gating for Plan Artifacts
**Decision**: Validate every candidate `?source=<KEY>` worktree path against `gitinfo.ListWorktrees(ctx, root)` (symlink-evaluated) before reading, and inspect git fallback entries with `git --literal-pathspecs ls-tree -z <ref> -- <cleanRel>` before reading regular file blobs (`100644`/`100755`) via `git cat-file blob <oid>`, paired with a 30s per-root throttled miss-only `git fetch`.
**Why**: Guarantees Constitution I containment against forged or cross-repo `Attempt.Worktree` paths, rejects git symlinks (`120000`) and pathspec-magic injection, serves unmerged `In Review`/`research`/`prototype` worktree files and merged PR artifacts on stale base checkouts with zero network I/O on hits, and never mutates any working tree.
**Rejected**: Trusting `Attempt.Worktree` directly or checking lexical prefixes (allows cross-repo or symlink escapes), calling raw `git show <ref>:<rel>` (returns symlink target text and exposes `<rev>:<path>` parsing), or fetching on every request (adds network latency on every preview).
*Introduced by*: 261226-19ro-plan-artifact-worktree-git-resolution

### Instance-Scoped TTL Cache for `projectStatuses` with Zero Steady-State Queries
**Decision**: Cache workspace `projectStatuses` on `*linear.Client` behind a `sync.Mutex` (5-minute TTL) and guard `UpdateProjectStatus` behind `desiredProjectStatus` so steady-state ticks never invoke it.
**Why**: Keeps `*linear.Client` self-contained across tests and API-key rotations with zero global mutable state, while ensuring steady-state ticks make zero extra Linear queries and repeated transitions on a client reuse cached status IDs.
**Rejected**: Package-level global map keyed by API key (risks cross-test leakage and stale entries across endpoint/key changes) or querying `projectStatuses` unconditionally on every tick.
*Introduced by*: 261227-9wzt-auto-sync-project-status

### Reuse `FrontierSummary.PlanComplete` for Project Status Completion
**Decision**: Gate `-> completed` project status transitions on `finalFrontier.PlanComplete` (`openLeaves == 0 && len(Backlog) == 0 && len(Done) > 0`).
**Why**: Aligns project completion with `ActionPlanComplete` and excludes structural `CONTAINER` parents (which Plan Machine never transitions) while still catching every open leaf in `Backlog`, `Ready`, `Needs Input`, `In Progress`, or `In Review` and requiring at least one `Done` issue.
**Rejected**: Scanning raw `g.Issues` directly (blocks completion whenever a plan contains a parent container issue whose Linear state stays `Backlog` or `In Progress`).
*Introduced by*: 261227-9wzt-auto-sync-project-status

### Fail-Closed PR Base Guard & `Entry.Base` Reuse
**Decision**: Reuse `autopilot.Entry.Base` for `build` dispatches (omitting `Base` only when `stackStrategy == StackStrategyStacked && len(needsCodeFrom) > 0`), read `baseRefName` in `GHPRProbe`, escalate any open PR whose non-empty `BaseRefName != policy.BaseBranch` to `Needs Input`, and gate `authority: deliver` auto-merge on matching `BaseRefName` for `merge-auto` (when `base_branch` is set) and `integration-branch` (requiring `base_branch != ""`).
**Why**: Eliminates duplicated worktree/base-branch plumbing (Constitution III) while preventing a worker that ignores prompt instructions from having a PR auto-merged into the wrong branch or silently into the repo default branch under `integration-branch`.
**Rejected**: Relying on prompt guidance alone without probing `baseRefName`, or allowing `integration-branch` to auto-merge without an explicit `base_branch`.
*Introduced by*: 261227-bzce-plan-base-branch-policy-guard

### Cross-Form Artifact Deduplication Prefers Durable `/api/plans/{id}/artifacts/*` URLs
**Decision**: Collapse `/present/.../<basename>` and `/api/plans/{slug}/artifacts/.../<basename>` pairs inside `extractPlanArtifacts()` in favor of the durable `/api/plans/{slug}/artifacts/...` entry while keeping first-seen slot order and any explicit custom label, and track explicit `repo` provenance separately from `defaultRepo` so explicit-repo upstream entries collapse with repo-less downstream entries inheriting `defaultRepo`.
**Why**: Ephemeral `/present/` URLs expire when worktrees or presentation hashes rotate, whereas `GET /api/plans/{id}/artifacts/*` resolves across live worktrees, the base repo checkout, and git object blobs; deduplicating at extraction time fixes `IssueInspector`, Clear Queue `CardView`, and palette preview together.
**Rejected**: Deduplicating by raw `label` inside React components (hides genuinely distinct files sharing a label such as `docs/v1/index.html` vs `docs/v2/index.html` and duplicates logic across `IssueInspector` and `CardView`).
*Introduced by*: 261227-oqbq-plan-inspector-dedupe-resize

### CSS Custom Property `--plan-inspector-width` with Zero-Column Overlay Divider
**Decision**: Drive the `lg:` Issue Inspector grid track via `lg:grid-cols-[minmax(0,1fr)_var(--plan-inspector-width)]` and mount the `rk-divider` handle as a `hidden lg:block absolute top-0 bottom-0` overlay on the `relative` split container at `right: ${width}px` with `translate-x-1/2`.
**Why**: Preserves single-column `grid-cols-1` stacking below `lg` without JS media-query flash, avoids adding a third grid track, and keeps the full-height handle pinned while `<aside>` scrolls vertically.
**Rejected**: Inline `gridTemplateColumns` style (overrides `grid-cols-1` below `lg`) or placing the handle inside `<aside>` (scrolls away with long inspector content).
*Introduced by*: 261227-oqbq-plan-inspector-dedupe-resize

### Multi-Signal Completion Guard Before `planmachine` Auto-Ready
**Decision**: Add `ReadyPR(ctx, repoDir, prNumber)` to `planmachine.PRProbe` (`GHPRProbe` invoking `gh pr ready <n>`) and gate draft PR promotion in `Tick` on `canAutoMergePolicy` (including fail-closed `base_branch` verification) plus `iss.Result != nil` plus worker completion (`BuiltInCompleted("ship", ...)` for live fab panes; idle/done for plain panes; fail-closed on `LivePanes` failure or pre-`ship` fab stage).
**Why**: `/fab-fff` intentionally opens draft PRs at `apply` exit so CI runs early; requiring `## Result` alongside `ship` completion and fail-closed base matching ensures finished deliveries under `authority: deliver` are readied and merged without ever un-drafting in-flight `apply`/`review`/`hydrate` or wrong-base PRs.
**Rejected**: Un-drafting any green draft PR under `authority: deliver` (would merge unreviewed apply-exit PRs).
*Introduced by*: 261227-dbl7-fix-draft-pr-branchmap-doneat

### Atomic Floating-Point DAG Transform & Title-Bar-Only Container Selection
**Decision**: Store `DagCanvas`'s `{ scale, x, y }` transform in a single unrounded state updated through `zoomViewportAt` (wheel anchored at cursor, `+`/`−` anchored at viewport center) via a native `{ passive: false }` `wheel` listener with clamped exponential scaling, and split each `CONTAINER` into a `pointer-events-none` outer `container-frame-${key}` and a `pointer-events-auto` interactive `container-header-${key}` title bar.
**Why**: Eliminates stale-closure pan/scale desync and `toFixed(2)` quantization deadzones on small trackpad wheel ticks, prevents browser pinch-zoom contention, and lets users pan smoothly from empty container bodies while keeping container selection reachable by click and keyboard (`Enter`/`Space`) on the title bar.
**Rejected**: Separate rounded `scale`/`pan` states with fixed `±0.06` steps on React's passive `onWheel`, or drag-distance click filtering on an interactive outer container frame (still blocks `[data-dag-interactive]` pan initiation).
*Introduced by*: 261228-f4d8-plan-dag-zoom-container-drag

### Single shared `HostCache` + `RateLimitGovernor` owned by `api.Server`
**Decision**: `HostCache` owns a `*RateLimitGovernor` and per-project `lastProbedAt` + `lastGood` state; `xk serve` injects that governor into every `linear.Client` and shares `apiServer.PlanCache()` across HTTP routes, `planWatcher`, `HostLoop`'s batched probe, and `runBoundWorkspacePlanTick` (via `linear.NewCachedClient`).
**Why**: Eliminates independent double-polling (`HostLoop` vs `planWatcher`) and per-tick uncached clients while preserving hot credential updates without restarting `xk serve`.
**Rejected**: Caching a single long-lived `*linear.Client` singleton (breaks hot credential rotation) or keeping separate probe timers in `HostLoop` and `planWatcher` (continues double-polling).
*Introduced by*: 261229-ylhc-linear-rationing-oauth

### Bounded Rate-Limit Cooldown and Early Manual Recovery
**Decision**: Cap `RateLimitGovernor.PausedUntil` at `maxRateLimitCooldown` (`2m`) with `Retry-After` preference (capped at `2m`) and `30s → 60s → 2m` consecutive backoff, track Linear's full `X-RateLimit-Requests-Reset` window separately in `RateLimitState.ResetAt` for `IsLowBudget`, clear `PausedUntil` immediately on any healthy `< 400` response with positive or absent remaining quota, and bypass `IsPaused` only on explicit `HostCache.RefreshGraph` (`refreshGraph(..., true)`) while keeping background `FetchIfChanged`/`ProbeBatch` pause-aware (`refreshGraph(..., false)`).
**Why**: Linear's `X-RateLimit-Requests-Reset` is a ~60-minute leaky-bucket full-refill timestamp rather than a retry-after deadline (requests refill continuously at ~41 reqs/min). Bounding the pause prevents hour-long stale lockouts, early unpause heals the host on the first healthy probe, and bypassing `IsPaused` on manual refresh lets users recover via `POST /api/plans/{id}/refresh` without restarting `xk serve` while keeping background loops from hammering Linear mid-batch.
**Rejected**: Pausing until `X-RateLimit-Requests-Reset` (locks `HostCache` into stale mode for ~60 minutes after one 429) or bypassing `IsPaused` in background `FetchIfChanged`/`ProbeBatch` (allows remaining batch items to keep hitting Linear after a mid-batch 429 or zero-remaining probe).
*Introduced by*: 261229-2ge8-fix-linear-ratelimit-cooldown

### Partitioned `MultiHostCache` over Single-Tenant `HostCache`
**Decision**: Wrap existing `HostCache` inside a per-account coordinator (`MultiHostCache` / `AccountRouter`) rather than refactoring `HostCache`'s internal maps to composite keys.
**Why**: Preserves `HostCache`'s singleflight, TTL, `ProbeBatch`, and `RateLimitGovernor` invariants intact per org, guarantees strict cross-org rate-limit isolation by construction, and keeps single-account cache semantics unchanged.
**Rejected**: Composite `(org, key)` maps inside one `HostCache` with a shared governor (risked leaking rate-limit cooldowns across orgs and complicating single-account callers).
*Introduced by*: SHL-168

### Qualified `org_slug:project_slug` Bindings with Legacy Bare-Slug Compatibility
**Decision**: Persist `org_slug:project_slug` in tmux `@rk_srv_plan_project` when the org is known, while continuing to accept and resolve legacy bare `<slug>` strings everywhere.
**Why**: Eliminates cold-start probing for bound workspaces and avoids any breaking change to existing tmux options and layout snapshots.
**Rejected**: Adding a second `@rk_srv_plan_org` tmux option (doubles storage touchpoints, breaks snapshot parity, and requires migration code).
*Introduced by*: SHL-168

### Daemon-Owned In-Memory PKCE Pending-Flow Table
**Decision**: Hold pending OAuth 2.0 PKCE `{state → verifier, client_id, redirect_uri, popup, expires_at}` strictly in daemon memory with a 10-minute TTL (capped at 64 entries) and single-use consumption.
**Why**: Complies with Constitution §II (ephemeral in-flight process state dies cleanly on restart; short-lived PKCE verifiers never touch disk) and guarantees one-time CSRF state verification across both `/oauth/callback` and `/oauth/complete`.
**Rejected**: Persisting pending PKCE verifiers to disk (unnecessarily expands secret surface on disk for a 10-minute interactive flow).
*Introduced by*: SHL-168
