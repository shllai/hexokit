# Intake: Plan DAG View, Merge Mode Control & Constitution IV Amendment

**Change**: 261226-9egr-plan-dag-view-merge-mode
**Created**: 2026-12-26

## Origin

> Issue Brief: **SHL-9 — Phase 4: `/plan/$id` frontend DAG view, `merge_mode` control & Constitution IV route amendment** (Plan: `Plan to Plan`, Linear Project `573761b6c268`).
>
> One-shot `/fab-new` invocation seeded with the SHL-9 issue brief, the human-approved `/plan/$id` design mock (`docs/specs/plan-to-plan/design-mock.html`, approved in `SHL-14` with *"Approve & build SHL-9 as mocked"*), the canonical Plan Machine spec (`docs/specs/plan-to-plan/spec-plan-machine.md`), and shipped upstream results from `SHL-8` (backend `/api/plans` + `/ws/state` `event: plans`), `SHL-12` (Clear Queue drawer + pill), `SHL-13` (`POST /api/plans/{id}/policy`, drift detection, retry), and `SHL-5` (refreshed prototype).

## Why

1. **No visual graph surface for multi-wave plans:** Phases 1–3 shipped the Plan Machine state machine (`xk plan tick`), the `/api/plans` HTTP join + `/ws/state` `event: plans` invalidation, the `SHL-12` workspace Clear Queue drawer, and `POST /api/plans/{id}/policy`. However, humans can currently only sweep human blockers one card at a time in the workspace drawer or read text output in `xk plan show` — there is no live topological DAG view in HexoKit to inspect dependencies, `CONTAINER` parent→sub-issue groups, `WAITING_CAPACITY` holds, PR/CI status, or `## Result` handoffs across the whole plan.
2. **No in-UI policy switching for `merge_mode`:** Changing a project's `merge_mode` (`merge-auto` / `stacked-prs` / `cherry-pick-ladder`) currently requires running `xk plan policy` in a terminal or hand-editing `Project.content` in Linear, even though `POST /api/plans/{id}/policy` is already shipped.
3. **Constitution IV route boundary:** Constitution Principle IV (`Minimal Surface Area`) fixes the allowed route set to `/`, `/$server`, `/$server/$window`, and `/board/$name`. A dedicated topological graph canvas + right-side inspector cannot fit inside a terminal tab or board pane without degrading both surfaces, so Phase 4 explicitly calls for amending Principle IV to admit `/plan/$id` as the fifth fixed route and wiring clean navigation hooks from bound workspaces, Host Overview, `Cmd+K`, and mobile.

## What Changes

### 1. Constitution IV Route Amendment (`fab/project/constitution.md`)

- Amend **Principle IV. Minimal Surface Area** to add `Plan /plan/$id` to the fixed route set:
  `Host Overview /`, `tmux Server /$server`, `Terminal /$server/$window`, `Board /board/$name`, `Plan /plan/$id`, plus the Not Found fallback.
- Bump Constitution Governance version from `3.3.0` to `3.4.0` and update `Last Amended` to `2026-12-26`.

### 2. Backend Additive Field Exposure for `CONTAINER` Hierarchies (`app/backend/api/plans_view.go`)

`linear.Issue` already parses `ParentKey`, `HasSubIssues`, and `Mode`, and `linear.ComputeFrontier` already assigns `CONTAINER` to parent issues, but `planIssueView` does not yet serialize those fields over `GET /api/plans/{id}`.

- Add three backward-compatible `omitempty` fields to `planIssueView` in `app/backend/api/plans_view.go` and populate them in `planIssue(...)`:
  ```go
  ParentKey    string `json:"parent_key,omitempty"`
  HasSubIssues bool   `json:"has_sub_issues,omitempty"`
  Mode         string `json:"mode,omitempty"`
  ```
- Update `docs/specs/api.md` / memory during hydrate and add a Go unit test in `app/backend/api/plans_test.go` verifying `GET /api/plans/{id}` includes `parent_key` and `has_sub_issues` for parent/sub-issue hierarchies.

### 3. Frontend Plan API Client, Hooks & Shared Context

- **`app/frontend/src/api/client.ts`**:
  - Expand `PlanDetail`, `PlanIssue`, `PlanTab`, and add typed definitions matching `GET /api/plans/{id}` and `POST /api/plans/{id}/policy`:
    - `PlanBucket`: `"HITL_ACTIONABLE" | "AI_READY" | "AI_RUNNING" | "IN_REVIEW" | "WAITING_CAPACITY" | "BLOCKED" | "CONTAINER" | "BACKLOG" | "DONE" | "CANCELED"`
    - `PlanMergeMode`: `"merge-auto" | "stacked-prs" | "cherry-pick-ladder" | "integration-branch" | "plain"`
    - `PlanAuthority`: `"explore" | "build" | "deliver"`
    - `PlanProjectPolicy`: `{ authority: PlanAuthority | string; merge_mode: PlanMergeMode | string; review_cap: number; default_repo?: string }`
    - `PlanResultRecord`: `{ comment_id: string; body: string; hash: string; updated_at: string }`
    - `PlanPR`: `{ number: number; url: string; state: string; is_draft?: boolean; checks?: string; review?: string }`
    - `PlanTab`: add `agent_state?: string`
    - `PlanIssue`: add `description`, `actor`, `repo`, `bucket`, `unlock_count`, `reason`, `blocks`, `blocked_by`, `unmet_blockers`, `canceled_blockers`, `result`, `parent_key`, `has_sub_issues`, `mode`
    - `PlanDetail`: add `project.content`, `project.policy`, `human_queue`, `fetched_at`
    - `PlanPolicyPatch`: `{ authority?: PlanAuthority; merge_mode?: PlanMergeMode; review_cap?: number; default_repo?: string }`
    - `PlanPolicyResponse`: `{ project_slug: string; policy: PlanProjectPolicy } & PlanWakes`
  - Add API functions:
    - `refreshPlan(slug: string): Promise<PlanDetail>` → `POST /api/plans/{id}/refresh`
    - `updatePlanPolicy(slug: string, patch: PlanPolicyPatch): Promise<PlanPolicyResponse>` → `POST /api/plans/{id}/policy`
  - Widen `movePlanIssue` `state` parameter to `"Backlog" | "Ready" | "Needs Input" | "Canceled"`.
- **`app/frontend/src/hooks/use-plan.ts`**:
  - Export `usePlanList()` (fetches `GET /api/plans`, refetches on `usePlansGen()` from `/ws/state` `event: plans` and reconnect — zero client polling) for Sidebar, Host Overview, and global `Cmd+K` entries.
  - Export `usePlanDetail(slug: string | null)` (fetches `GET /api/plans/{id}`, refetches on `usePlansGen()`, exposes `detail`, `loading`, `error`, `refresh`, `setDetail`).
  - Keep existing `usePlan(server, open)` working cleanly (or compose over the shared fetch primitives).
- **`app/frontend/src/contexts/plan-context.tsx`**:
  - Extend `PlanProvider` to also activate on `/plan/$id` (reading `planId` from `useTopBarMode()` in addition to `serverParam` on workspace routes).
  - On `/plan/$id`, load `getPlan(planId)` whenever on the route or queue is open, expose `planId`, `boundPlans` (from `usePlanList()`), and pass `detail?.workspaces[0] ?? row?.workspaces[0] ?? null` as the default target server for `useSweep`.
  - Allow `openQueue(focusKey?: string)` so clicking `◆ Clear Queue` from the Inspector opens `?plan=queue` focused on that blocker card when present in `clear_queue`.

### 4. Routing, Top Bar & Shell Integration

- **`app/frontend/src/router.tsx`**:
  - Lazy-load `PlanPage` (`@/components/plan/plan-page`) and register `planRoute` under `appLayoutRoute` with `path: "/plan/$id"`.
  - Param name `id` is unique across the route tree (`window`, `server`, `name`, `id`).
- **`app/frontend/src/hooks/use-top-bar-mode.ts`**:
  - Extract `planId` (`params.id`) in the deepest-first match walk and return `{ mode, serverParam, boardName, planId }`, resolving `mode = "plan"` when `planId !== undefined` and `!notFound`.
- **`app/frontend/src/components/top-bar.tsx` & `app/frontend/src/app.tsx`**:
  - Add `"plan"` to `TopBarMode` (`"terminal" | "board" | "server" | "host" | "plan"`).
  - Render universal `PageType: name` center heading `Plan: <project name>` (falling back to `planId` while loading), sidebar toggle, Refresh button (`POST /api/plans/{id}/refresh`), `PlanPill` (`Needs You (N)`), and standard overflow menu items on `"plan"` mode.
  - Mount `PlanPage` inside `Shell` with the persistent HexoKit `Sidebar` (matching `BoardPage` shell structure).

### 5. Dedicated `/plan/$id` Desktop Page (`app/frontend/src/components/plan/`)

Implements the human-approved `docs/specs/plan-to-plan/design-mock.html` layout and interactions against live `GET /api/plans/{id}` data:

- **Plan Header Strip (Row 2 inside stage):**
  - Project title + bound workspace chip(s) (`@rk_srv_plan_project · <ws>`, clickable to navigate to `/$ws`, or `Unbound` badge when `workspaces.length === 0`).
  - **Interactive `merge_mode` selector:** `<select aria-label="merge_mode policy selector">` offering `merge-auto`, `stacked-prs`, and `cherry-pick-ladder` (plus current non-standard value like `integration-branch`/`plain` if set in Linear). On change, calls `POST /api/plans/{id}/policy` with `{"merge_mode": value}`, shows disabled/saving feedback, surfaces API errors via toast/banner, and updates immediately on success (plus subsequent `/ws/state` `event: plans` refetch).
  - `authority` status badge (`authority: explore | build | deliver`, styled per preset).
  - Right cluster: `Needs You (N)` pill button (opens integrated `SHL-12` Clear Queue drawer via `?plan=queue`), `☰ Map` toggle button (opens collapsible `Project.content` drawer rendered with markdown formatting showing Goal, live Policy, Decisions So Far, and Fog), `↻ Refresh` (`POST /api/plans/{id}/refresh`), and `Linear ↗` link (`project.url`).
- **Frontier Filter Strip & Capacity Indicator:**
  - Interactive filter chips for `All` and all 10 Plan Machine buckets (`HITL_ACTIONABLE`, `AI_READY`, `AI_RUNNING`, `IN_REVIEW`, `WAITING_CAPACITY`, `BLOCKED`, `CONTAINER`, `BACKLOG`, `DONE`, `CANCELED`) with live counts; selecting a bucket dims non-matching nodes and edges while keeping a `CONTAINER` frame visible if any child matches.
  - Capacity pill: `Workers <running>/4 · Review Cap <in_review>/<policy.review_cap>` (+ `HITL Quiescent` badge when `hitl_quiescent`, `Plan Complete` when `plan_complete`; amber highlight when `in_review >= review_cap` and `review_cap > 0`).
- **Topological DAG Layout (`dag-layout.ts`) & Interactive Canvas (`dag-canvas.tsx`):**
  - Pure deterministic left-to-right topological layout (`computeDagLayout(issues)`):
    - Assigns wave columns by longest dependency path over `blocked_by` edges (gracefully breaking cycles and placing isolated nodes in Wave 0).
    - Groups sub-issues (`parent_key`) inside dashed purple `CONTAINER` bounding frames displaying parent identifier, `CONTAINER` badge, title, and `done/total sub-issues Done` progress bar.
    - Computes SVG cubic Bézier edges with directional markers styled by live blocker semantics:
      - `Done` → green solid
      - Stacked / same-repo `build` in `In Review` under `stacked-prs` or `cherry-pick-ladder` → cyan dashed
      - `Canceled` / `Duplicate` → red dashed (fail-closed)
      - Pending → muted border solid
      - Connected to selected node → highlighted accent stroke
  - Canvas viewport controls: pointer drag to pan, mouse-wheel zoom, `−` / `Fit` / `+` buttons + zoom percentage readout, automatic `Fit` on initial graph load, and compact legend (`Done`, `Stacked (In Review)`, `Canceled (Fail-Closed)`, `CONTAINER`).
  - Leaf node cards (`196px` wide, keyboard-focusable `<button>` or interactive element): identifier (+ `⊂<parent_key>` tag when nested), bucket badge, title, `kind` chip, `repo` chip, live tab badge (`@N <agent_state>`), PR/CI badge (`#N <state>/<checks>`), amber `WAITING_CAPACITY` treatment, and `⚡<unlock_count>` badge on `HITL_ACTIONABLE` nodes.
- **Persistent Right-Side Issue Inspector (`issue-inspector.tsx`):**
  - Displays selected issue (defaults to first `human_queue` / `clear_queue` item, else first issue; clicking any node or container frame selects it).
  - Header & metadata: identifier, bucket badge, title, `kind`, `canonical_state`, `repo`, `unlock_count`, clickable `parent: <KEY>` jump button, live tab chip(s) (clicking navigates to `/$server/$window`), PR/CI link badge.
  - Bucket reason & **Explainability (`issue.explanation`)** box (Principle #7): renders `explanation.why` and `explanation.next_to_run` from `GET /api/plans/{id}` (falling back to `reason` when `explanation` is absent; red for canceled blockers, amber for `WAITING_CAPACITY`).
  - **Actions (strictly enforcing backend contracts):**
    - `✓ Answer` (on `decision`) / `✓ Approve` (on `gate`): shown **only** for non-terminal `decision` and `gate` issues (never AI-owned or terminal issues, enforcing the `409` rule). Toggles an inline answer/approval form with option buttons (from the matching `clear_queue` card when present) + markdown textarea → `POST /api/plans/{id}/issues/{key}/answer`.
    - `✕ Reject`: shown on non-terminal `gate` issues (and any card advertising `"reject"`): opens an inline denial-reason prompt and calls `POST /api/plans/{id}/issues/{key}/reject` (`{"reason": "..."}`), recording `## Result` and transitioning the gate to `Canceled` (fail-closed on dependents). Clear Queue drawer shares the same distinct `Approve` (`answer`) vs `Reject` (`reject`) actions for gates.
    - `◆ Clear Queue`: shown when the issue is in `clear_queue`; opens the integrated `SHL-12` Clear Queue drawer focused on this issue.
    - `↺ Retry`: shown for escalated AI issues in `clear_queue` (`stuck_agent` / `upstream_drift`); calls `POST /api/plans/{id}/issues/{key}/state` with `{"state":"Ready"}`.
    - `◆ Chart in Tab` / `↗ Focus @N`: shown on non-terminal issues; navigates to existing live tab or calls `POST /api/plans/{id}/issues/{key}/chart` (using `workspaces[0]`) and navigates to the returned `/$server/$window`.
    - `▶ Move → Ready` (when `canonical_state === "Backlog"`), `⏸ Ready → Backlog` (when `canonical_state === "Ready"` and non-terminal), and `✕ Cancel` (with inline 2-step confirmation) on non-container, non-terminal leaves via `POST /api/plans/{id}/issues/{key}/state`.
    - `Linear ↗` external link.
  - For `CONTAINER` issues: renders `Sub-Issues (done/total Done)` list with clickable jump buttons; never renders AI dispatch or Ready/Backlog/Cancel leaf controls.
  - `## Result` handoff box (`result.body` or `"No ## Result recorded yet"`).
  - `Blocked By` (color-coded unmet/canceled) and `Blocks` clickable jump buttons.
  - `Description` box.
- **Integrated `SHL-12` Clear Queue Drawer:**
  - Opening `Needs You (N)` or Inspector's `◆ Clear Queue` opens the existing `ClearQueueDrawer` (`?plan=queue`) over `/plan/$id` with full keyboard parity (`1-9`, `⌘↵`, `S`, `C`, `Esc`), 2-step cancel confirmation, upstream results, `upstream_drift` label, and `Released:` banner.

### 6. Mobile Viewport (375px) on `/plan/$id`

Follows `docs/specs/plan-to-plan/design-mock.html` mobile frame and HexoKit mobile rules (no horizontal scroll at 375px, `coarse:` touch targets):

- Compact top control strip with segmented `Frontier | Graph` toggle (`role="tablist"`, defaulting to `Frontier`), editable `merge_mode` selector, and `Needs You (N)` pill.
- **Frontier tab (default):**
  - Highlighted Clear Queue summary card at top with `Sweep All →` button (opens full-screen Clear Queue sheet via `?plan=queue`) and ranked blocker cards with 1-tap `Answer` / `Retry` / `Chart` actions.
  - Grouped issue lists below by bucket (`AI_RUNNING`, `IN_REVIEW`, `AI_READY`, `WAITING_CAPACITY`, `CONTAINER`, `BLOCKED`, `BACKLOG`, `DONE`, `CANCELED`); tapping any issue opens the full-screen Mobile Inspector sheet.
- **Graph tab:**
  - Wave-grouped interactive node view derived from the same topological wave layout (with `▭` container marker, bucket coloring, and `merge_mode` caption); tapping any node opens the Mobile Inspector sheet (`Open in Clear Queue`, `Chart in Tab`, inline actions, `Close`).

### 7. Navigation Hooks & `Cmd+K` Command Palette

- **Bound Workspace Sidebar `Plan` Link (`app/frontend/src/components/sidebar/`):**
  - For each workspace present in `usePlanList()` (`plan.workspaces.includes(server)`), render a compact `◈ Plan: <name>` link row in the workspace block navigating to `/plan/$id` (marked active with `aria-current="page"` when viewing `/plan/$id`), paired with a compact `Needs You` count chip (clicking the chip navigates or opens `?plan=queue` directly).
- **Host Overview Plans Section (`app/frontend/src/components/host-overview-page.tsx`):**
  - Add a `Plans` section (using `SectionHeading label="Plans"`) driven by `usePlanList()` (refetching on `/ws/state` `event: plans`).
  - Renders bound plan tiles showing project name, bound workspace chip(s), `HITL Quiescent` / `Plan Complete` status, and bucket count badges (`Needs You`, `Running`, `In Review`, `Waiting Cap`, `Blocked`, `Done`). Clicking a tile navigates to `/plan/$id`.
  - When `plans.length === 0`, omit the section cleanly so installations without bound plans remain uncluttered.
- **`Cmd+K` Command Palette (`app/frontend/src/lib/palette/plan.ts`, `app/frontend/src/hooks/use-global-palette-actions.ts`, `PlanPage`):**
  - Global entries (available from any route): `Plan: Open <name>` for every bound plan → navigates to `/plan/$id`.
  - Bound-workspace & `/plan/$id` entries: `Plan: Clear queue`, `Plan: Refresh from Linear`.
  - `/plan/$id`-specific entries (Constitution V Keyboard-First parity): `Plan: Toggle project map`, `Plan: Fit DAG`, `Plan: Set merge mode → merge-auto`, `Plan: Set merge mode → stacked-prs`, `Plan: Set merge mode → cherry-pick-ladder`.

### 8. Verification & PR Evidence

- **Backend unit tests:** `app/backend/api/plans_test.go` covering `parent_key` / `has_sub_issues` / `mode` serialization on `GET /api/plans/{id}`.
- **Frontend unit tests (Vitest):**
  - `dag-layout.test.ts` (topological wave assignment, container framing, edge satisfaction under all `merge_mode`s, cycle safety)
  - `plan-page.test.tsx` (10 buckets, `CONTAINER` progress, `WAITING_CAPACITY`, `merge_mode` selector → `POST /api/plans/{id}/policy`, Inspector action guards, Clear Queue drawer integration, `/ws/state` `event: plans` refetch, mobile `Frontier | Graph` toggle)
  - Updates to `client.plans.test.ts`, `use-plan.test.tsx`, `palette/plan.test.ts`, `host-overview-page.test.tsx`, and sidebar tests.
- **Playwright E2E (`app/frontend/tests/e2e/plan-dag.spec.ts`):** Desktop (`1280×800`) and mobile (`375×812`) coverage with full JSDoc intent comments (`Proves:` + `Steps:`) per Constitution § Test Intent Comments.
- **PR Evidence (`app/frontend/tests/demo/plan-dag.demo.ts`):** Recorded via `just demo plan-dag` for both desktop and mobile viewports per Constitution § PR Evidence.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document `parent_key`/`has_sub_issues`/`mode` fields on `GET /api/plans/{id}`, `/plan/$id` DAG frontend surface, and `merge_mode` UI switcher.
- `hexokit/ui/routes-and-shell`: (modify) Document `/plan/$id` as the fifth fixed route (Constitution IV amendment), `PlanPage` shell integration, and Host Overview `Plans` section.
- `hexokit/ui/top-bar`: (modify) Document `"plan"` `TopBarMode` (`Plan: <name>` center heading, refresh, and `PlanPill` wiring).
- `hexokit/ui/sidebar`: (modify) Document the bound workspace `Plan` link row and `Needs You` badge.
- `hexokit/ui/dialogs-and-state`: (modify) Document `PlanProvider` support for `/plan/$id`, `usePlanList`/`usePlanDetail`, and `focusKey` targeting in `ClearQueueDrawer`.
- `hexokit/ui/keyboard-and-palette`: (modify) Document global `Plan: Open <name>` and `/plan/$id` palette actions (`Toggle project map`, `Fit DAG`, `Set merge mode → …`, `Refresh from Linear`).

## Impact

- **Constitution:** `fab/project/constitution.md` (Principle IV route amendment + Governance version bump).
- **Backend:** `app/backend/api/plans_view.go`, `app/backend/api/plans_test.go` (3 additive `omitempty` JSON fields on `planIssueView`).
- **Frontend routing & chrome:** `app/frontend/src/router.tsx`, `app/frontend/src/hooks/use-top-bar-mode.ts`, `app/frontend/src/components/top-bar.tsx`, `app/frontend/src/app.tsx`.
- **Frontend data & context:** `app/frontend/src/api/client.ts`, `app/frontend/src/hooks/use-plan.ts`, `app/frontend/src/contexts/plan-context.tsx`, `app/frontend/src/components/plan-clear-queue/` (`use-sweep.ts`, `drawer.tsx`).
- **New frontend feature module:** `app/frontend/src/components/plan/` (`plan-page.tsx`, `dag-layout.ts`, `dag-canvas.tsx`, `issue-inspector.tsx`, `mobile-plan-view.tsx`, `plan-buckets.ts`, `plan-map-drawer.tsx`, and colocated `.test.ts(x)` files).
- **Frontend navigation hooks:** `app/frontend/src/components/sidebar/`, `app/frontend/src/components/host-overview-page.tsx`, `app/frontend/src/lib/palette/plan.ts`, `app/frontend/src/hooks/use-global-palette-actions.ts`.
- **Tests & demo:** `app/frontend/tests/e2e/plan-dag.spec.ts`, `app/frontend/tests/demo/plan-dag.demo.ts`, `docs/specs/api.md` (additive field docs).

## Open Questions

None — all design, API, and UX choices are locked by the SHL-9 issue brief, the human-approved SHL-5/SHL-14 design mock (`docs/specs/plan-to-plan/design-mock.html`), and the shipped Plan Machine backend.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Amend Constitution IV to add `/plan/$id` to the fixed route set and bump Governance version to `3.4.0` | Explicitly required by SHL-9 issue brief and `spec-plan-machine.md` Phase 4 | S:95 R:75 A:95 D:95 |
| 2 | Certain | Implement both desktop DAG + Inspector and 375px mobile `Frontier / Graph` toggle per `docs/specs/plan-to-plan/design-mock.html` | Explicitly approved in SHL-14 (*"Approve & build SHL-9 as mocked"*) and required by SHL-9 brief | S:95 R:85 A:90 D:95 |
| 3 | Certain | Expose `parent_key`, `has_sub_issues`, and `mode` (`omitempty`) on `planIssueView` in `app/backend/api/plans_view.go` | `linear.Issue` already parses these fields; additive JSON serialization is required to render live `CONTAINER` parent→sub-issue frames from `GET /api/plans/{id}` without breaking existing clients | S:85 R:95 A:95 D:95 |
| 4 | Certain | Drive all live plan updates from `/ws/state` `event: plans` (`usePlansGen()`) with HTTP refetch and zero client polling | Required by SHL-9 brief, `docs/memory/hexokit/plan-machine.md`, and `code-quality.md` anti-patterns | S:95 R:90 A:95 D:95 |
| 5 | Certain | Reuse `PlanProvider` + `ClearQueueHost` (`?plan=queue`) on `/plan/$id` instead of building a second Clear Queue drawer | Preserves full SHL-12 parity (shortcuts, 2-step cancel, `Released:` bar, `upstream_drift` label) with zero duplicated state logic | S:80 R:85 A:90 D:85 |
| 6 | Confident | Make `merge_mode` an interactive `<select>` (`POST /api/plans/{id}/policy`) while keeping `authority` and `review_cap` display-only badges in the header | SHL-9 specifically calls for an interactive `merge_mode` switcher; leaving `authority` non-cycling prevents accidental one-click escalation from `build` to `deliver` (auto-merge) on a live plan (`xk plan policy` still mutates all fields) | S:80 R:90 A:75 D:60 |
| 7 | Confident | Implement deterministic topological layered DAG layout in pure TypeScript (`dag-layout.ts`) with no new third-party graph library | Avoids dependency bloat, gives exact control over `CONTAINER` bounding frames and `design-mock.html` card geometry, and is trivially unit-tested in Vitest | S:65 R:80 A:85 D:70 |
| 8 | Confident | Hide the Host Overview `Plans` section when `GET /api/plans` returns zero bound plans | Matches the conditional `Repos (hop)` pattern on `/` and preserves Constitution IV minimalism for installations without bound plans | S:65 R:95 A:80 D:70 |
| 9 | Confident | Use Playwright `page.route` API fixtures for `/api/plans*` in `plan-dag.spec.ts` and `plan-dag.demo.ts` while running against the real throwaway rig SPA and `/ws/state` | The isolated throwaway rig has no live `LINEAR_API_KEY`; stubbing `/api/plans*` matches existing frontend E2E patterns and deterministically exercises all 10 buckets, `CONTAINER`, `WAITING_CAPACITY`, and `POST /policy` | S:65 R:85 A:80 D:75 |

9 assumptions (5 certain, 4 confident, 0 tentative, 0 unresolved).
