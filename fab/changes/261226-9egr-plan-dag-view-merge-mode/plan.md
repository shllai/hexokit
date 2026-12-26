# Plan: Plan DAG View, Merge Mode Control & Constitution IV Amendment

**Change**: 261226-9egr-plan-dag-view-merge-mode
**Intake**: `intake.md`

## Requirements

### Governance: Constitution IV Route Amendment

#### R1: Fixed Route Set Amendment
`fab/project/constitution.md` Principle IV (`Minimal Surface Area`) MUST include `Plan /plan/$id` in the fixed route set (`/`, `/$server`, `/$server/$window`, `/board/$name`, `/plan/$id`, plus the Not Found fallback) and Governance MUST bump its version to `3.4.0` with `Last Amended: 2026-12-26`.

- **GIVEN** `fab/project/constitution.md`
- **WHEN** Principle IV and Governance are read
- **THEN** `/plan/$id` is listed in the fixed route set alongside `/`, `/$server`, `/$server/$window`, and `/board/$name`
- **AND** Governance reports Version `3.4.0` and Last Amended `2026-12-26`

### Backend: Additive Plan Issue Hierarchy Fields

#### R2: Expose `parent_key`, `has_sub_issues`, and `mode` on `GET /api/plans/{id}`
`planIssueView` in `app/backend/api/plans_view.go` SHALL serialize `parent_key`, `has_sub_issues`, and `mode` (all with `omitempty`) populated from `linear.Issue` so `/plan/$id` can render `CONTAINER` parent→sub-issue frames and parent/sub-issue navigation links directly from live backend responses without breaking existing API consumers.

- **GIVEN** a Linear project graph containing a parent issue (`CONTAINER`, `HasSubIssues: true`) and child sub-issues (`ParentKey: "<parent>"`) plus an issue with a `mode:` label
- **WHEN** `GET /api/plans/{id}` is requested
- **THEN** the parent issue JSON carries `"bucket":"CONTAINER"` and `"has_sub_issues":true`
- **AND** each child issue JSON carries `"parent_key":"<parent>"`
- **AND** issues without those attributes omit the fields cleanly (`omitempty`)

### Frontend: Plan API Client, Live Refetch Hooks & Shared Context

#### R3: Complete Typed Plan Client & Zero-Polling `/ws/state` Hooks
`app/frontend/src/api/client.ts` and `app/frontend/src/hooks/use-plan.ts` MUST expose complete TypeScript interfaces for `GET /api/plans/{id}` (all 10 `PlanBucket` values, `project.content`, `project.policy`, `human_queue`, `fetched_at`, `parent_key`, `has_sub_issues`, `mode`, `blocks`, `blocked_by`, `unmet_blockers`, `canceled_blockers`, `result`, `tabs[].agent_state`, and `pr.{is_draft,checks,review}`), add `refreshPlan(slug)` (`POST /api/plans/{id}/refresh`) and `updatePlanPolicy(slug, patch)` (`POST /api/plans/{id}/policy`), widen `movePlanIssue` to `"Backlog" | "Ready" | "Needs Input" | "Canceled"`, and provide `usePlanList()` and `usePlanDetail(slug)` hooks that refetch exclusively on `usePlansGen()` (`/ws/state` `event: plans` and reconnect) with zero `setInterval` polling.

- **GIVEN** a mounted component using `usePlanList()` or `usePlanDetail(slug)`
- **WHEN** `/ws/state` emits `event: plans` (incrementing `usePlansGen()`)
- **THEN** the hook performs a fresh HTTP `GET` without deduplicating against stale responses and updates state
- **AND** when an older in-flight response resolves after a newer refetch, the stale response is ignored

#### R4: Shared `PlanProvider` Across Workspace Routes and `/plan/$id`
`app/frontend/src/contexts/plan-context.tsx` SHALL support both workspace routes (`/$server`, `/$server/$window`) and `/plan/$id` (`planId` from `useTopBarMode()`), sharing `usePlanList()` bound-plan summaries for sidebar/palette consumers, loading `getPlan(planId)` on `/plan/$id`, targeting `detail.workspaces[0] ?? row.workspaces[0] ?? null` for `chart`/`useSweep`, and supporting `openQueue(focusKey?: string)` so the existing `ClearQueueDrawer` (`?plan=queue`) opens focused on a requested blocker card when present in `clear_queue`.

- **GIVEN** the viewer is on `/plan/573761b6c268`
- **WHEN** the viewer clicks `Needs You (N)` or Inspector's `Clear Queue` button for issue `SHL-14`
- **THEN** `?plan=queue` opens `ClearQueueDrawer` over `/plan/573761b6c268` with full `SHL-12` keyboard parity (`1-9`, `⌘↵`, `S`, `C`, `Esc`)
- **AND** when `focusKey` matches a card in `clear_queue`, that card is presented first

### Frontend: Routing, Top Bar & Shell Integration

#### R5: `/plan/$id` Route and `"plan"` Top Bar Mode
`app/frontend/src/router.tsx`, `app/frontend/src/hooks/use-top-bar-mode.ts`, `app/frontend/src/components/top-bar.tsx`, and `app/frontend/src/app.tsx` MUST register lazy-loaded `PlanPage` at `/plan/$id` under `appLayoutRoute`, add `"plan"` to `TopBarMode`, derive `{ mode: "plan", planId }` from unique route param `id` (with not-found taking precedence), render `Plan: <project name>` in the universal center heading, wire the top-bar Refresh control to `POST /api/plans/{id}/refresh`, and mount `PlanPage` inside `Shell` with the persistent `Sidebar`.

- **GIVEN** a browser navigates directly to `/plan/573761b6c268`
- **WHEN** the route renders
- **THEN** `AppLayout` renders the persistent `TopBar` in `"plan"` mode showing `Plan: <project name>` (or `Plan: 573761b6c268` while loading)
- **AND** `PlanPage` renders inside `Shell` alongside the standard `Sidebar`

### Frontend: `/plan/$id` Desktop DAG Canvas, Policy Controls & Inspector

#### R6: Interactive `merge_mode` Switcher, Plan Header, Map Drawer & 10-Bucket Frontier Strip
`/plan/$id` MUST render a Plan Header bar and Frontier strip matching `docs/specs/plan-to-plan/design-mock.html`:
- Bound workspace chip(s) (`@rk_srv_plan_project · <ws>`, navigating to `/$ws`, or `Unbound` badge)
- Interactive `merge_mode` `<select aria-label="merge_mode policy selector">` with `merge-auto`, `stacked-prs`, and `cherry-pick-ladder` (plus current value if `integration-branch` or `plain`), posting `{"merge_mode": next}` to `POST /api/plans/{id}/policy`, showing in-flight/error feedback, and updating live state on success
- Display-only `authority` badge (`authority: explore | build | deliver`)
- `Needs You (N)` pill button (opens Clear Queue), collapsible `☰ Map` drawer rendering `project.content` (`## Goal`, live `## Policy`, `## Decisions So Far`, `## Fog`), `↻ Refresh` button (`POST /api/plans/{id}/refresh`), and `Linear ↗` link
- Interactive bucket filter chips for `All` + all 10 Plan Machine buckets (`HITL_ACTIONABLE`, `AI_READY`, `AI_RUNNING`, `IN_REVIEW`, `WAITING_CAPACITY`, `BLOCKED`, `CONTAINER`, `BACKLOG`, `DONE`, `CANCELED`) with live counts and capacity pill (`Workers <running>/4 · Review Cap <in_review>/<review_cap>`, plus `HITL Quiescent` / `Plan Complete` indicators)

- **GIVEN** a viewer on `/plan/573761b6c268` with `policy.merge_mode === "merge-auto"`
- **WHEN** the viewer changes the `merge_mode` `<select>` to `"stacked-prs"`
- **THEN** the UI sends `POST /api/plans/573761b6c268/policy` with `{"merge_mode":"stacked-prs"}`
- **AND** updates the displayed policy and refreshes the DAG/edges when the request succeeds (or reverts and shows an error alert if the POST fails)

#### R7: Left-to-Right Topological DAG Layout & Pan/Zoom Canvas
`app/frontend/src/components/plan/dag-layout.ts` and `dag-canvas.tsx` MUST compute a deterministic left-to-right topological wave layout from `detail.issues` (`blocked_by` edges, safe under cycles and disconnected nodes) and render an interactive SVG + HTML canvas:
- Parent `CONTAINER` issues (`bucket === "CONTAINER"` or `has_sub_issues`) render as dashed purple container frames enclosing their `parent_key` sub-issues with live `done/total sub-issues Done` progress bars
- Leaf nodes render identifier (`⊂<parent_key>` when nested), bucket badge, title, `kind` chip, `repo` chip, live tab badge (`@N <agent_state>`), PR/CI pill, `WAITING_CAPACITY` amber badge/treatment, and `⚡<unlock_count>` on `HITL_ACTIONABLE` nodes
- SVG cubic Bézier edges with directional markers reflect live blocker semantics: green solid (`Done`), cyan dashed (same-repo `build` in `In Review` satisfied under `stacked-prs` or `cherry-pick-ladder`), red dashed (`Canceled`/`Duplicate` fail-closed), muted solid (pending), and accent highlight when adjacent to the selected node
- Bucket filtering dims non-matching nodes and edges while keeping a `CONTAINER` frame visible if any child matches
- Pan (pointer drag on canvas background), zoom (`−` / `Fit` / `+` buttons, wheel zoom, zoom `%` readout, auto-`Fit` on initial load), and legend strip (`Done`, `Stacked (In Review)`, `Canceled (Fail-Closed)`, `CONTAINER`)

- **GIVEN** a plan graph with `CONTAINER` parent `SHL-9` wrapping `SHL-15 → SHL-16`, a `WAITING_CAPACITY` node `SHL-22`, and a same-repo `build` edge `SHL-8 → SHL-7` where `SHL-8` is `In Review`
- **WHEN** the DAG renders under `merge-auto` vs `stacked-prs`
- **THEN** `SHL-9` renders as a container frame enclosing `SHL-15` and `SHL-16` with live sub-issue progress, `SHL-22` carries the `WAITING_CAPACITY` badge, and `SHL-8 → SHL-7` switches from muted pending (`merge-auto`) to cyan dashed stacked (`stacked-prs`)

#### R8: Persistent Right-Side Issue Inspector with Backend Action Guards
`app/frontend/src/components/plan/issue-inspector.tsx` MUST render a persistent side inspector for the selected issue (defaulting to the first `human_queue`/`clear_queue` item, else first issue) preserving DAG context:
- Displays identifier, bucket badge, title, `kind`, `canonical_state`, `repo`, `unlock_count`, clickable `parent: <KEY>` jump, live tab chip(s) (navigating to `/$server/$window`), PR/CI link, bucket `reason` box (red for canceled blockers, amber for `WAITING_CAPACITY`), `## Result` handoff box, clickable `Blocked By` (highlighting unmet/canceled) and `Blocks` jumps, and `Description`
- Strictly enforces backend contracts on action buttons:
  - `Answer` (inline option pills + markdown textarea → `POST .../answer`) MUST appear **only** on non-terminal `decision` and `gate` issues (never AI-owned or terminal issues)
  - `Clear Queue` opens `?plan=queue` focused on this issue when present in `clear_queue`
  - `Retry` (`POST .../state` `{"state":"Ready"}`) appears on escalated AI issues (`stuck_agent` / `upstream_drift` in `clear_queue`)
  - `Chart in Tab` / `Focus @N` (`POST .../chart` or navigate to live tab) appears on non-terminal issues
  - `Move → Ready` (`Backlog`), `Ready → Backlog` (`Ready`), and `Cancel` (with inline 2-step confirmation → `Canceled`) appear only on non-container, non-terminal leaves
  - `CONTAINER` issues display clickable `Sub-Issues (done/total Done)` rows and omit leaf AI dispatch / Ready-Backlog-Cancel controls

- **GIVEN** a viewer selects an open `build` issue (`SHL-13`, `stuck_agent`) vs a non-terminal `decision` issue (`SHL-14`) vs a `CONTAINER` issue (`SHL-9`)
- **WHEN** the Inspector renders
- **THEN** `SHL-13` does NOT show an `Answer` button and DOES show `Retry` and `Chart in Tab`
- **AND** `SHL-14` DOES show `Answer` (inline composer) and `Clear Queue`
- **AND** `SHL-9` shows its `Sub-Issues` progress list and omits `Answer`, `Move → Ready`, `Ready → Backlog`, and `Cancel`

### Frontend: Mobile Viewport (375px) on `/plan/$id`

#### R9: Mobile Frontier-First Default & `Frontier | Graph` Segmented Toggle
At mobile viewports (`useIsMobile()`, 375px width), `/plan/$id` MUST render with zero horizontal overflow, coarse touch targets (`coarse:`), an editable `merge_mode` selector, a `Needs You (N)` pill, and a segmented `Frontier | Graph` tablist defaulting to `Frontier`:
- **Frontier tab:** Ranked Clear Queue panel at top with `Sweep All →` (opens full-screen Clear Queue sheet via `?plan=queue`) and per-card quick actions (`Answer`/`Retry`/`Chart`), followed by bucket-grouped issue lists (`AI_RUNNING`, `IN_REVIEW`, `AI_READY`, `WAITING_CAPACITY`, `CONTAINER`, `BLOCKED`, `BACKLOG`, `DONE`, `CANCELED`)
- **Graph tab:** Wave-grouped interactive node chips derived from `computeDagLayout` (with `▭` prefix on `CONTAINER`s and current `merge_mode` caption)
- Tapping any issue card or graph node opens a full-screen Mobile Inspector sheet showing details and actions (`Open in Clear Queue`, `Chart in Tab`, inline actions, `Close`)

- **GIVEN** a viewer opens `/plan/573761b6c268` at a `375×812` mobile viewport
- **WHEN** the page renders and the viewer toggles `Frontier` → `Graph` and taps a node
- **THEN** `Frontier` is active by default with zero horizontal scroll (`scrollWidth <= clientWidth`), switching to `Graph` renders the topological waves, and tapping a node opens the Mobile Inspector sheet

### Frontend: Navigation Hooks & Command Palette (`Cmd+K`)

#### R10: Bound Workspace Sidebar Link, Host Overview `Plans` Section & `Cmd+K` Parity
Navigation into `/plan/$id` and keyboard parity (Constitution V) MUST be wired across all three entry points:
- **Sidebar (`app/frontend/src/components/sidebar/`):** Every workspace bound to a plan in `GET /api/plans` renders a compact `Plan: <name>` row navigating to `/plan/$id` (with `aria-current="page"` when active) and an inline `Needs You` badge opening `?plan=queue`
- **Host Overview (`app/frontend/src/components/host-overview-page.tsx`):** When `GET /api/plans` returns 1+ bound plans, renders a `Plans` section (`SectionHeading label="Plans"`) displaying bound plan cards (project name, workspace badges, bucket count pills, quiescent/complete indicator) navigating to `/plan/$id`; omits the section when `plans` is empty
- **Command Palette (`app/frontend/src/lib/palette/plan.ts`, `use-global-palette-actions.ts`, `PlanPage`):** Registers global `Plan: Open <name>` entries for every bound plan from any route, `Plan: Refresh from Linear` on bound workspaces and `/plan/$id`, and `/plan/$id`-scoped actions (`Plan: Toggle project map`, `Plan: Fit DAG`, `Plan: Set merge mode → merge-auto`, `Plan: Set merge mode → stacked-prs`, `Plan: Set merge mode → cherry-pick-ladder`)

- **GIVEN** a bound workspace `plan-to-plan` linked to plan `573761b6c268`
- **WHEN** the viewer views `/` (Host Overview), opens the Sidebar, or opens `Cmd+K`
- **THEN** Host Overview shows the `Plans` section with a clickable `Plan to Plan` card, Sidebar shows the `Plan` link + `Needs You` badge under `plan-to-plan`, and `Cmd+K` lists `Plan: Open Plan to Plan` (plus map/fit/merge-mode actions while on `/plan/573761b6c268`)

### Verification: Unit Tests, Playwright E2E & Visual PR Evidence

#### R11: Comprehensive Automated Coverage & `just demo` Evidence
The change MUST ship with passing Go tests (`plans_test.go`), Vitest unit tests (layout, page, client, hooks, palette, sidebar, host overview), a Playwright E2E spec (`app/frontend/tests/e2e/plan-dag.spec.ts` with full Constitution § Test Intent Comments JSDoc blocks), and a `just demo plan-dag` spec (`app/frontend/tests/demo/plan-dag.demo.ts`) producing desktop and mobile recordings.

- **GIVEN** the completed implementation on the throwaway rig
- **WHEN** `just test-backend`, `just test-frontend`, `just pw test plan-dag`, and `just demo plan-dag` run
- **THEN** all backend, frontend, and Playwright E2E assertions pass on desktop (`1280×800`) and mobile (`375×812`) with zero console/page errors
- **AND** `just demo plan-dag` produces desktop and mobile recordings under `.demo/`

### Frontend: SHL-15 Explainability & Gate Rejection Integration

#### R12: Principle #7 Explainability (`issue.explanation`) in `/plan/$id` Inspector
`app/frontend/src/components/plan/issue-inspector.tsx` and `mobile-plan-view.tsx` MUST render `issue.explanation.why` and `issue.explanation.next_to_run` from `GET /api/plans/{id}` inside the Issue Inspector (desktop drawer and mobile sheet) whenever `issue.explanation` is present, falling back to `issue.reason` if `explanation` is absent.

- **GIVEN** an issue returned by `GET /api/plans/{id}` with `explanation: { why: "review_cap 2 reached", next_to_run: "merge or close an open PR to free review capacity" }`
- **WHEN** the viewer selects that issue on `/plan/$id` (desktop or mobile)
- **THEN** the Inspector displays both the `Why` text (`review_cap 2 reached`) and the `Next to run` text (`merge or close an open PR to free review capacity`)

#### R13: Distinct Gate Approve (`answer`) vs Reject (`reject`) in Inspector & Clear Queue
Non-terminal `gate` issues MUST expose distinct **Approve** (`POST /api/plans/{id}/issues/{key}/answer` → `Done`) and **Reject** (`POST /api/plans/{id}/issues/{key}/reject` with a required non-empty `reason` → `Canceled`, fail-closed on dependents) actions in both the `/plan/$id` Issue Inspector (`issue-inspector.tsx`) and the integrated Clear Queue drawer (`drawer.tsx` / `use-sweep.ts`).

- **GIVEN** a non-terminal `gate` issue (`SHL-18`) open on `/plan/$id`
- **WHEN** the viewer selects `SHL-18` in the Inspector (or opens it in the Clear Queue drawer) and clicks **Reject**, enters a denial reason, and confirms
- **THEN** the UI posts `{"reason":"<denial reason>"}` to `POST /api/plans/{id}/issues/SHL-18/reject`
- **AND** on success the gate transitions to `Canceled` (fail-closed for dependents), distinct from clicking **Approve** which posts to `POST /api/plans/{id}/issues/SHL-18/answer` → `Done`

### Non-Goals
- No click-to-cycle mutation of `authority` or `review_cap` in the `/plan/$id` header — SHL-9 scopes UI policy mutation to the explicit `merge_mode` `<select>` (`xk plan policy` remains the full CLI mutator, avoiding accidental one-click auto-merge escalation to `deliver`).
- No third-party DAG layout/graph library (`dagre`, `elkjs`, `reactflow`) — pure TypeScript layout keeps bundle size minimal and guarantees exact `CONTAINER` bounding frames.
- No Conductor orchestration or `xk skill plan` updates (tracked in separate issues).

### Design Decisions

#### Pure TypeScript Topological Wave & Container Layout
**Decision**: Implement `computeDagLayout` directly in `app/frontend/src/components/plan/dag-layout.ts` using longest-path wave columns, cycle-safe DFS, and parent `CONTAINER` bounding-box packing around sub-issues.
**Why**: Zero added npm dependencies, deterministic coordinates for Vitest and Playwright assertions, and exact parity with `design-mock.html`'s dashed purple `CONTAINER` frames and cubic Bézier edges.
**Rejected**: Adding `elkjs` or `reactflow` (heavy bundle weight, async worker complexity, and awkward custom container-progress overlays).
*Introduced by*: 261226-9egr-plan-dag-view-merge-mode

#### Unified `PlanProvider` Across Workspace and `/plan/$id` Routes
**Decision**: Extend `PlanProvider` (`app/frontend/src/contexts/plan-context.tsx`) to resolve the active plan from either `serverParam` (`/$server*`) or `planId` (`/plan/$id`) and share one `usePlanList()` subscription across Sidebar, Host Overview, TopBar, and `Cmd+K`.
**Why**: Reuses the shipped `SHL-12` `ClearQueueDrawer` (`?plan=queue`) identically on `/plan/$id` without duplicating sweep state, keyboard shortcuts, or `plans` event subscriptions.
**Rejected**: Mounting a separate Clear Queue state machine inside `PlanPage` (would split `?plan=queue` ownership and duplicate `useSweep`).
*Introduced by*: 261226-9egr-plan-dag-view-merge-mode

#### Explicit `merge_mode` Select, Display-Only `authority` Badge
**Decision**: Make `merge_mode` an explicit `<select>` (`merge-auto` / `stacked-prs` / `cherry-pick-ladder`) backed by `POST /api/plans/{id}/policy` (with matching `Cmd+K` entries), while rendering `authority` as a non-mutating status badge.
**Why**: Matches SHL-9's explicit `merge_mode` control scope while preventing an accidental click on a header badge from promoting a live project from `authority: build` to `authority: deliver` (which auto-merges green PRs).
**Rejected**: Porting the prototype's click-to-cycle `authority` preview button directly to live `POST /policy`.
*Introduced by*: 261226-9egr-plan-dag-view-merge-mode

## Tasks

### Phase 1: Setup & Contracts

- [x] T001 Amend `fab/project/constitution.md` Principle IV to include `/plan/$id` in the fixed route set and bump Governance version to `3.4.0` (`Last Amended: 2026-12-26`) <!-- R1 -->
- [x] T002 [P] Add `ParentKey`, `HasSubIssues`, and `Mode` (`omitempty`) to `planIssueView` in `app/backend/api/plans_view.go`, populate them in `planIssue`, update `docs/specs/api.md`, and add unit tests in `app/backend/api/plans_test.go` <!-- R2 -->
- [x] T003 [P] Expand plan TypeScript types (`PlanBucket`, `PlanMergeMode`, `PlanAuthority`, `PlanProjectPolicy`, `PlanPolicyPatch`, `PlanPolicyResponse`, full `PlanIssue`/`PlanDetail`/`PlanTab`/`PlanPR`), widen `movePlanIssue`, and add `refreshPlan` + `updatePlanPolicy` in `app/frontend/src/api/client.ts` with tests in `app/frontend/src/api/client.plans.test.ts` <!-- R3 -->

### Phase 2: Core Data Layer, Routing & DAG Engine

- [x] T004 Extend `app/frontend/src/hooks/use-plan.ts` with `usePlanList()` and `usePlanDetail(slug)` (driven by `usePlansGen()`, zero polling) and update `app/frontend/src/contexts/plan-context.tsx` + `app/frontend/src/components/plan-clear-queue/use-sweep.ts` to support `/plan/$id`, shared bound plans, and optional `focusKey` on `openQueue`; add/update tests in `app/frontend/src/hooks/use-plan.test.tsx` <!-- R3, R4 --> <!-- rework: fix use-sweep.ts close->reopen bug on /plan/$id (re-run refetch when isOpen transitions to true before focusKey), share unknownReason from use-plan.ts, and fix plan-pill.tsx fallback on unbound /plan/$id -->
- [x] T005 Register lazy `/plan/$id` route in `app/frontend/src/router.tsx`, add `"plan"` to `TopBarMode` in `app/frontend/src/components/top-bar.tsx`, update `app/frontend/src/hooks/use-top-bar-mode.ts` (`planId`), and wire `RootTopBar` in `app/frontend/src/app.tsx`; update `app/frontend/src/hooks/use-top-bar-mode.test.tsx` <!-- R5 -->
- [x] T006 [P] Build pure bucket metadata and deterministic topological DAG layout engine in `app/frontend/src/components/plan/plan-buckets.ts` and `app/frontend/src/components/plan/dag-layout.ts` (wave assignment, cycle safety, `CONTAINER` bounding frames, edge semantic states under `merge_mode`) with thorough unit tests in `app/frontend/src/components/plan/dag-layout.test.ts` <!-- R6, R7 -->

### Phase 3: `/plan/$id` Desktop & Mobile UI Components

- [x] T007 Implement interactive pan/zoom/Fit SVG+HTML DAG canvas (`app/frontend/src/components/plan/dag-canvas.tsx`) and collapsible `Project.content` Map drawer (`app/frontend/src/components/plan/plan-map-drawer.tsx`) <!-- R6, R7 -->
- [x] T008 [P] Implement persistent right-side Issue Inspector (`app/frontend/src/components/plan/issue-inspector.tsx`) with strict backend action guards (inline `Answer` strictly for non-terminal `decision`/`gate`, `Clear Queue`, `Retry`, `Chart in Tab`/`Focus`, `Ready ↔ Backlog`, 2-step `Cancel`, `CONTAINER` sub-issue list, `## Result`, blocker jumps) <!-- R8 -->
- [x] T009 [P] Implement 375px mobile view (`app/frontend/src/components/plan/mobile-plan-view.tsx`) with Frontier-first Clear Queue default, `Frontier | Graph` segmented tablist, editable `merge_mode` select, and full-screen Mobile Inspector sheet <!-- R9 -->
- [x] T010 Assemble `PlanPage` (`app/frontend/src/components/plan/plan-page.tsx`) inside `Shell` + `Sidebar` with Plan Header (`@rk_srv_plan_project` workspace chips, interactive `merge_mode` `<select>` → `POST /api/plans/{id}/policy`, `authority` badge, `Needs You (N)`, `☰ Map`, `↻ Refresh`, `Linear ↗`), 10-bucket Frontier filter strip + capacity pill, desktop DAG+Inspector, mobile view, TopBar slot registration, and `/plan/$id` `Cmd+K` registrations; add unit tests in `app/frontend/src/components/plan/plan-page.test.tsx` <!-- R5, R6, R7, R8, R9, R10 -->

### Phase 4: Navigation Hooks, E2E & Visual Evidence

- [x] T011 Wire navigation hooks and `Cmd+K` parity: add bound workspace `Plan` link + `Needs You` badge in `app/frontend/src/components/sidebar/index.tsx`, add conditional `Plans` section on `app/frontend/src/components/host-overview-page.tsx`, and expand `app/frontend/src/lib/palette/plan.ts` + `app/frontend/src/hooks/use-global-palette-actions.ts`; update unit tests (`palette/plan.test.ts`, `host-overview-page.test.tsx`, `sidebar/index.core.test.tsx`) <!-- R10 -->
- [x] T012 Write Playwright E2E spec `app/frontend/tests/e2e/plan-dag.spec.ts` (with full Constitution § Test Intent Comments JSDoc headers) covering desktop (`1280×800`) and mobile (`375×812`) navigation, 10 buckets, `CONTAINER`, `WAITING_CAPACITY`, `merge_mode` POST mutation, Inspector guards, Clear Queue drawer, `Cmd+K`, and mobile `Frontier | Graph` toggle <!-- R11 -->
- [x] T013 Write PR-evidence demo spec `app/frontend/tests/demo/plan-dag.demo.ts`, run `just test-backend`, `just test-frontend`, `just pw test plan-dag`, `just lint`, and `just demo plan-dag` to verify all checks and recordings pass <!-- R11 -->

- [x] T014 Render `issue.explanation` (`why` and `next_to_run`) from `GET /api/plans/{id}` inside `app/frontend/src/components/plan/issue-inspector.tsx` and `app/frontend/src/components/plan/mobile-plan-view.tsx`, and address Inspector/Mobile review polish (reuse shared `answerFor`/bullet formatter from `sweep.ts`, share `TYPE_LABELS` from `card-view.tsx`, add keyboard semantics on mobile Clear Queue cards and `useFocusTrap`+`useOccludes` on the Mobile Inspector dialog, and replace `as` casts in `plan-page.tsx`/`dag-canvas.tsx` with type guards) <!-- R8, R9, R12 -->
- [x] T015 Wire `POST /api/plans/{id}/issues/{key}/reject` (`rejectPlanIssue`) on non-terminal `gate` issues in `app/frontend/src/components/plan/issue-inspector.tsx` (distinct `Approve` → `/answer` vs `Reject` → `/reject` with inline denial-reason prompt, fail-closed note) and verify Clear Queue drawer parity; update `_plan-dag-mock.ts`, `plan-page.test.tsx`, `use-sweep` / `drawer` tests, `plan-dag.spec.ts`, and `plan-dag.demo.ts`, then run full verification (`just test-backend`, `just test-frontend`, `just lint`, `tsc`, `vite build`, `just test-e2e plan-dag`, `just test-e2e plan-clear-queue`, `just demo plan-dag`) <!-- R4, R11, R12, R13 -->

## Execution Order

- T001, T002, T003 can execute in parallel in Phase 1.
- T004 depends on T003; T005 is independent of T004 except sharing `useTopBarMode` (`planId`), so T005 should precede or land alongside T004.
- T006 depends only on T003 (`PlanIssue`/`PlanBucket` types) and can run in parallel with T004/T005.
- T007, T008, T009 depend on T003 + T006 and can run in parallel before T010 assembles them.
- T011 depends on T004 + T005.
- T012 and T013 run after T010 + T011 are wired end-to-end.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `fab/project/constitution.md` Principle IV lists `/plan/$id` in the fixed route set and Governance shows version `3.4.0` (`Last Amended: 2026-12-26`).
- [x] A-002 R2: `GET /api/plans/{id}` serializes `parent_key`, `has_sub_issues`, and `mode` (`omitempty`) from `linear.Issue`, covered by `app/backend/api/plans_test.go`.
- [x] A-003 R3: `app/frontend/src/api/client.ts` exposes full `PlanDetail`/`PlanIssue`/`PlanPolicyPatch` types plus `refreshPlan`, `updatePlanPolicy`, and widened `movePlanIssue`; `usePlanList` and `usePlanDetail` refetch on `usePlansGen()` with zero polling.
- [x] A-004 R4: `PlanProvider` works on `/plan/$id` as well as workspace routes, opening `ClearQueueDrawer` via `?plan=queue` with optional `focusKey` targeting.
- [x] A-005 R5: `/plan/$id` is registered as a lazy route under `appLayoutRoute` with `"plan"` `TopBarMode`, rendering `Plan: <project name>` in `TopBar` and `PlanPage` inside `Shell` + `Sidebar`.
- [x] A-006 R6: `/plan/$id` renders bound workspace chips, interactive `merge_mode` `<select>` (`merge-auto`, `stacked-prs`, `cherry-pick-ladder` → `POST /api/plans/{id}/policy`), display-only `authority` badge, `Needs You (N)` pill, collapsible `☰ Map` drawer, `↻ Refresh`, `Linear ↗`, all 10 bucket filter chips, and the capacity pill.
- [x] A-007 R7: `dag-layout.ts` and `dag-canvas.tsx` render left-to-right topological waves, dashed purple `CONTAINER` frames with sub-issue progress, `WAITING_CAPACITY` badges, live-styled Bézier edges (`Done`, `Stacked`, `Canceled`, `Pending`), and working pan/zoom/Fit controls.
- [x] A-008 R8: `issue-inspector.tsx` renders complete issue details and enforces backend action guards (`Answer` strictly on non-terminal `decision`/`gate`, `Retry` on escalated AI cards, `Chart in Tab`/`Focus`, `Ready ↔ Backlog`, 2-step `Cancel`, `CONTAINER` sub-issue list without leaf dispatch controls).
- [x] A-009 R9: At 375px mobile viewport, `/plan/$id` defaults to Frontier-first Clear Queue + bucket groups, offers a `Frontier | Graph` segmented toggle, keeps `merge_mode` editable without horizontal overflow, and opens a full-screen Mobile Inspector sheet on node tap.
- [x] A-010 R10: Bound workspaces show a sidebar `Plan` link + `Needs You` badge, Host Overview renders a conditional `Plans` section, and `Cmd+K` includes global `Plan: Open <name>` plus `/plan/$id` actions (`Toggle project map`, `Fit DAG`, `Set merge mode → …`, `Refresh from Linear`).
- [x] A-025 R12: Desktop `IssueInspector` (`issue-inspector.tsx`) and Mobile Inspector sheet (`mobile-plan-view.tsx`) render `issue.explanation.why` and `issue.explanation.next_to_run` whenever `issue.explanation` is present on `GET /api/plans/{id}`.
- [x] A-026 R13: Non-terminal `gate` issues in `/plan/$id` `IssueInspector` and `ClearQueueDrawer` expose distinct **Approve** (`POST .../answer`) and **Reject** (`POST .../reject` with required non-empty reason → `Canceled`, fail-closed on dependents) actions.

### Behavioral Correctness

- [x] A-011 R6: Changing `merge_mode` via the `/plan/$id` `<select>` sends `POST /api/plans/{id}/policy` with `{"merge_mode":"<value>"}` and updates same-repo `In Review` build edges between muted pending (`merge-auto`) and cyan dashed stacked (`stacked-prs`/`cherry-pick-ladder`).
- [x] A-012 R8: Selecting an AI-owned (`build`/`research`/`prototype`) or terminal (`DONE`/`CANCELED`) issue in the Inspector does not render an `Answer` control, preventing invalid `409` submissions.
- [x] A-013 R3: Receiving a `/ws/state` `event: plans` update triggers an HTTP refetch of `GET /api/plans/{id}` and updates the rendered DAG/Inspector/Host Overview without polling timers.
- [x] A-027 R4: Closing and reopening `ClearQueueDrawer` on `/plan/$id` (including via Inspector's `Clear Queue` with `focusKey`) without an intervening refetch repopulates `state.order` from the cached `detail.clear_queue` and presents the targeted card.
- [x] A-028 R13: Confirming Reject on a `gate` issue in `/plan/$id` Inspector sends `POST /api/plans/{id}/issues/{key}/reject` with `{"reason": "..."}` and rejects empty reasons before submission.

### Scenario Coverage

- [x] A-014 R11: Go backend tests (`just test-backend`) and linter (`just lint`) pass with the new `plans_test.go` hierarchy serialization test. — *Verified*: `just test-backend -run TestPlan ./api/...`, `internal/linear`, `internal/planmachine`, and `just lint` (0 issues) all pass; unrelated pre-existing darwin `/var`→`/private/var`, unix `sun_path`, and Linux-GUI test failures occur in untouched packages on macOS.
- [x] A-015 R11: Vitest suite (`just test-frontend`) passes including `dag-layout.test.ts`, `plan-page.test.tsx`, `client.plans.test.ts`, `use-plan.test.tsx`, `palette/plan.test.ts`, `host-overview-page.test.tsx`, and sidebar tests. — *Verified*: 359/359 files, 7652/7652 tests across both shards.
- [x] A-016 R11: Playwright E2E spec `app/frontend/tests/e2e/plan-dag.spec.ts` passes on desktop and mobile viewports (`just pw test plan-dag`) and conforms to Constitution § Test Intent Comments. — *Verified*: `just test-e2e plan-dag` (4/4 passed) and `just test-e2e plan-clear-queue` (14/14 passed).
- [x] A-017 R11: `just demo plan-dag` succeeds and produces desktop and mobile `.demo/plan-dag-*.webm` recordings. — *Verified*: `.demo/plan-dag-desktop.webm` (3.99 MB) and `.demo/plan-dag-mobile.webm` (698 KB) present.

### Edge Cases & Error Handling

- [x] A-018 R7: `computeDagLayout` handles empty graphs, disconnected components, cyclic `blocked_by` references, and missing `parent_key` references without throwing or infinite-looping.
- [x] A-019 R6: When `POST /api/plans/{id}/policy` fails (e.g., 400/502/503), the `merge_mode` selector reverts to the last confirmed value and displays an accessible error alert.
- [x] A-020 R5: When `GET /api/plans/{id}` returns 404/503/network error (or `configured: false` with no Linear key), `/plan/$id` renders a clear, recoverable error state with Retry/Refresh and navigation back to `/`.
- [x] A-021 R10: When `GET /api/plans` returns zero bound plans, Host Overview omits the `Plans` section cleanly and Sidebar adds no plan links.

### Code Quality

- [x] A-022 Pattern consistency: New Go and TypeScript code follows existing HexoKit conventions (type narrowing over `as` casts, `controlClass` tokens, `SectionHeading`, `useIsMobile`, `usePlansGen`, no `setInterval` polling).
- [x] A-023 No unnecessary duplication: Existing `ClearQueueDrawer`, `useSweep`, `PlanPill`, `Shell`, `Sidebar`, and `TopBar` primitives are reused rather than duplicated.
- [x] A-024 Frontend build & types: `pnpm --dir app/frontend exec tsc --noEmit` and production Vite build (`pnpm --dir app/frontend run build`) succeed with zero errors.

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/frontend/src/hooks/use-plan.ts:179` (`usePlan`) — `PlanProvider` migrated to `usePlanList` + `usePlanDetail` directly; `usePlan` now has zero production call sites and is referenced only by `app/frontend/src/hooks/use-plan.test.tsx`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Expose `parent_key`, `has_sub_issues`, and `mode` with `omitempty` on `planIssueView` | Required to render live `CONTAINER` parent→sub-issue frames from `GET /api/plans/{id}` without breaking existing callers | S:85 R:95 A:95 D:95 |
| 2 | Certain | Reuse `PlanProvider` + `ClearQueueHost` (`?plan=queue`) on `/plan/$id` with optional `focusKey` | Preserves full SHL-12 parity with zero duplicated Clear Queue state or keyboard handling | S:80 R:85 A:90 D:85 |
| 3 | Confident | Keep `authority` display-only in `/plan/$id` header while `merge_mode` is an interactive `<select>` (`POST /policy`) | Directly satisfies SHL-9 and prevents accidental one-click escalation to `deliver` auto-merge | S:80 R:90 A:75 D:60 |
| 4 | Confident | Implement pure TypeScript topological layout in `dag-layout.ts` with no new graph library | Zero added npm dependencies, deterministic unit tests, and exact `CONTAINER` frame control | S:65 R:80 A:85 D:70 |
| 5 | Confident | Omit Host Overview `Plans` section when `plans` is empty | Matches `Repos (hop)` conditional pattern and preserves Constitution IV minimalism | S:65 R:95 A:80 D:70 |
| 6 | Confident | Stub `/api/plans*` via Playwright `page.route` in `plan-dag.spec.ts` and `plan-dag.demo.ts` on the isolated throwaway rig | Throwaway rig has no live `LINEAR_API_KEY`; stubbing `/api/plans*` deterministically exercises all 10 buckets, `CONTAINER`, `WAITING_CAPACITY`, and `POST /policy` against the real SPA | S:65 R:85 A:80 D:75 |

6 assumptions (2 certain, 4 confident, 0 tentative).
