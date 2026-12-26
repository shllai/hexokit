# Plan: Top-level PLANS Sidebar Section, Unbound Plan Discovery & WORK Header Badge

**Change**: 261226-a36s-plans-sidebar-unbound-discovery
**Intake**: `intake.md`

## Requirements

### Backend: Unbound Plan Discovery (`GET /api/plans`)

#### R1: Backward-compatible `?include_unbound=1` discovery
`GET /api/plans` MUST preserve its existing bound-only response when `include_unbound` is absent or falsy. When `include_unbound=1` (or `include_unbound=true`) and Linear is configured (`configured: true`), `GET /api/plans` SHALL return both bound plans (sorted first by `slug_id`) and non-terminal unbound Linear projects (in `ListProjects` recency order) with live `counts`, `hitl_quiescent`, `plan_complete`, `fetched_at`, and non-nil `workspaces: []` on unbound rows.

- **GIVEN** a Linear workspace with one bound project (`7ecdbd410aff` bound to `hexokit`), one active unbound project (`9a4f12e01234`), and one completed unbound project (`deadbeef0001`)
- **WHEN** a client requests `GET /api/plans`
- **THEN** the response returns `configured: true` with only `7ecdbd410aff`
- **WHEN** a client requests `GET /api/plans?include_unbound=1`
- **THEN** the response returns `7ecdbd410aff` (`workspaces: ["hexokit"]`) followed by `9a4f12e01234` (`workspaces: []`) with live `counts`, and excludes `deadbeef0001`
- **AND** a bound project whose Linear state is `completed` is still included in both responses

#### R2: In-memory caching, bounded concurrency, and graceful degradation
`PlanLinear` MUST include `ListProjects(ctx context.Context) ([]linear.ProjectSummary, error)`. `linear.HostCache` SHALL cache the `ListProjects` list in memory (30s TTL with singleflight deduplication and `InvalidateProjects()`, invalidated on `handlePlanRefresh` and `handlePlanBind`, Constitution II). Unbound plan graph summaries SHALL be fetched concurrently through `HostCache.GetGraph` with concurrency bounded to `planWorkspaceReads` (8). If `ListProjects` fails, `GET /api/plans?include_unbound=1` SHALL log a warning and still return HTTP 200 with all bound plans; if an individual unbound project's graph fetch fails, its row SHALL still be returned with `name`, `url`, `workspaces: []`, and `error`.

- **GIVEN** `ListProjects` returns an error while workspace `hexokit` is bound to `7ecdbd410aff`
- **WHEN** a client requests `GET /api/plans?include_unbound=1`
- **THEN** the response is HTTP 200 containing the bound `7ecdbd410aff` row without failing the request
- **GIVEN** one unbound project fails `GetProjectGraph` while another succeeds
- **WHEN** a client requests `GET /api/plans?include_unbound=1`
- **THEN** the succeeding unbound project carries full `counts` and the failing project carries `slug_id`, `name`, `url`, `workspaces: []`, and `error`

### Frontend: API Client, Plan Context & Command Palette

#### R3: Frontend plan list discovery, bind API, and palette parity
`app/frontend/src/api/client.ts` SHALL extend `listPlans(opts?: { includeUnbound?: boolean })` to request `/api/plans?include_unbound=1` when `opts?.includeUnbound` is true and add `bindPlan(slug, server)` posting `{"server": server}` to `POST /api/plans/{slug}/bind`. `PlanProvider` SHALL fetch with `{ includeUnbound: true }`, expose `plans` (all bound + unbound plans) alongside `boundPlans` (`plans.filter(p => p.workspaces.length > 0)`), and resolve `/plan/$id`'s `row` across `plans`. Global command palette actions SHALL expose `Plan: Open <name>` for all discovered plans (bound and unbound) and `Panel: Toggle Plans` (`id: "panel-toggle-plans"`) per Constitution V.

- **GIVEN** one bound plan and one unbound plan returned by `GET /api/plans?include_unbound=1`
- **WHEN** `PlanProvider` mounts and the user opens `Cmd+K`
- **THEN** `Plan: Open <name>` entries exist for both plans and `Panel: Toggle Plans` toggles the `PLANS` sidebar section visibility

### Frontend: Top-Level `PLANS` Sidebar Section & Section Rail

#### R4: Section Rail `Plans` toggle
`SidebarSection` (`app/frontend/src/hooks/use-sidebar-sections.ts`) MUST include `"plans"` first (`"plans" | "boards" | "pane" | "host"`), persisted under `"hexokit-sidebar-section-plans"` with `defaultValue: true` and label `"Plans"`. `SectionRail` (`app/frontend/src/components/sidebar/section-rail.tsx`) MUST render a toggle segment with `PlansSectionIcon` (`app/frontend/src/components/sidebar/icons.tsx`, 24-unit stroke SVG matching the file's icon idiom) whose `aria-label` is `"Toggle Plans section"` and `aria-pressed` reflects visibility.

- **GIVEN** default sidebar preferences
- **WHEN** `SectionRail` renders
- **THEN** four segmented toggles render in order `Plans · Boards · Pane · Host` with `Plans` and `Boards` pressed (`true`) and `Pane` and `Host` unpressed (`false`)
- **WHEN** the user clicks `"Toggle Plans section"`
- **THEN** `PlansSection` unmounts cleanly and `localStorage["hexokit-sidebar-section-plans"]` is `"false"`

#### R5: Top-level collapsible `PLANS` section with strict `Needs You > 0` pills & inline `Bind / Create workspace`
`Sidebar` MUST render a top-level collapsible `PlansSection` (`app/frontend/src/components/sidebar/plans-section.tsx`, built on `<CollapsiblePanel>` with `storageKey="hexokit-panel-plans"`, `defaultOpen`, `resizable`, `autoHeightWhenUnset`) **above `BoardsSection`** (and below `FleetStrip`), gated by `useSidebarSectionVisible("plans")`.
- Each plan row (`data-testid="sidebar-plan-item-${slug}"`) MUST link to `/plan/${slug}` with `aria-current="page"` when active, showing `◈` for bound plans and muted `◇` for unbound plans.
- Yellow `Needs You` pills (both per-row `data-testid="sidebar-plan-needs-${slug}"` and header aggregate `data-testid="sidebar-plans-total-needs"`) MUST render **strictly when count > 0** — zero green or yellow `(0)` pills SHALL ever render. Clicking a row's pill navigates to `/plan/${slug}?plan=queue`.
- Bound rows SHALL show `→ <workspaces>` and `<done>/<total> done` (or `Plan Complete` / error).
- Unbound rows SHALL show a dashed `Unbound` badge (`data-testid="sidebar-plan-unbound-${slug}"`) and an inline `Bind / Create ▾` button (`data-testid="sidebar-plan-bind-${slug}"`, touch-safe `coarse:min-h-[36px]`) opening an inline disclosure (`data-testid="sidebar-plan-bind-popover-${slug}"`, dismissed on `Escape` or outside click) listing live non-daemon workspaces (`Bind existing: <ws>` → `bindPlan(slug, ws)`) plus `+ Create workspace` (`data-testid="sidebar-plan-create-ws-${slug}"` → `openNewSheet({ level: "workspace", bindPlanSlug: slug })`, which auto-binds the newly created workspace after `createWorkspace` succeeds).

- **GIVEN** a bound plan with `needs_you: 2`, a bound plan with `needs_you: 0`, and an unbound plan with `needs_you: 1`
- **WHEN** `Sidebar` renders
- **THEN** `PLANS` appears above `BOARDS` with header aggregate yellow pill `3`, the `needs_you: 2` and `needs_you: 1` rows display yellow pills, the `needs_you: 0` row renders NO `Needs You` pill, and the unbound row shows dashed `Unbound` + `Bind / Create ▾`
- **WHEN** the user opens `Bind / Create ▾` on the unbound plan and clicks `Bind existing: hexokit`
- **THEN** `POST /api/plans/{slug}/bind` is called with `{"server": "hexokit"}` and the popover closes with a confirmation toast
- **WHEN** the user clicks `+ Create workspace` and submits a new workspace in `NewSheet`
- **THEN** after workspace creation succeeds, `POST /api/plans/{slug}/bind` is automatically invoked for the new workspace name

### Frontend: `WORK` Header Badge & Host Overview

#### R6: Clean up `WORK` plan chrome and add subtle clickable `◈` header badge
`ServerGroupInner` (`app/frontend/src/components/sidebar/index.tsx`) MUST NOT render the legacy boxed `◈ Plan:` row (`sidebar-plan-row-${server}`) inside workspaces. Instead, when `boundPlanSlug !== null`, `ServerGroupInner`'s workspace header row SHALL render a subtle clickable `◈` link/button (`data-testid="workspace-plan-badge-${server}"`) as a **sibling** interactive element next to the workspace overview `<button>` (never nested `<button>` inside `<button>`), preserving `coarse:pr-[56px]` status-rail clearance. Clicking it navigates to `/plan/${boundPlanSlug}`. `FleetStrip` and pinned per-workspace `operator` rows MUST remain untouched.

- **GIVEN** workspace `hexokit` is bound to plan `7ecdbd410aff` and `sandbox` is unbound
- **WHEN** `WORK` renders in the sidebar
- **THEN** no `sidebar-plan-row-hexokit` card exists inside `hexokit`, `workspace-plan-badge-hexokit` renders on `hexokit`'s header row and navigates to `/plan/7ecdbd410aff` on click, `workspace-plan-badge-sandbox` does not render, and `FleetStrip` + pinned `operator` rows remain present

#### R7: Host Overview `PLANS` zone displays bound & unbound plans
`HostOverviewPage` (`app/frontend/src/components/host-overview-page.tsx`) MUST consume all discovered plans (bound and unbound) and render `host-plans-section` whenever `plans.length > 0`. Bound tiles show `◈` and workspace chips; unbound tiles show `◇` and a dashed `Unbound` badge (`data-testid="host-plan-unbound-${slug}"`). Yellow `Needs You: N` pills on Host Overview tiles MUST render strictly when `needs_you > 0` (omitted when `0`).

- **GIVEN** one bound plan (`needs_you: 0`) and one unbound plan (`needs_you: 1`)
- **WHEN** `/` (Host Overview) renders
- **THEN** both tiles appear under `Plans`, the unbound tile displays a dashed `Unbound` badge and yellow `Needs You: 1`, and the bound tile omits `Needs You: 0`

### Non-Goals

- Removing `FleetStrip` or pinned per-workspace `operator` rows — explicitly deferred to `SHL-25` after `SHL-24` lands.
- Modifying Electron desktop shell files (`app/desktop/src/`) — `useLocalStorageBoolean` natively persists unmapped keys in `localStorage` and this PR is scoped to backend API + frontend SPA.
- Implementing `/plan/$id`'s embedded `Operator` tab or singleton `⌘J` Quake Drawer — tracked by separate issues under Plan `7ecdbd410aff`.

### Design Decisions

#### Opt-in `?include_unbound=1` query parameter on `GET /api/plans`
**Decision**: Keep default `GET /api/plans` bound-only and return bound + active unbound Linear projects when `?include_unbound=1` (or `true`) is passed.
**Why**: Preserves 100% compatibility with existing bound-plan API consumers and tests while giving the Sidebar and Host Overview immediate unbound discovery with live `Needs You` counts in one request.
**Rejected**: Changing default `GET /api/plans` unconditionally (breaks bound-only assumptions in existing callers and tests) or adding a separate `/api/plans/unbound` endpoint (forces two client fetches and duplicate workspace-binding joins).
*Introduced by*: 261226-a36s-plans-sidebar-unbound-discovery

#### Inline disclosure for `Bind / Create workspace` inside `PlansSection`
**Decision**: Render the workspace bind/create menu as an inline collapsible panel inside the unbound plan row (matching SHL-20 Option A's `#bind-pop`) and wire `+ Create workspace` through `NewSheetRequest.bindPlanSlug`.
**Why**: Avoids narrow-sidebar portal clipping, maintains identical desktop and 375px touch ergonomics without viewport-placement math, and reuses the existing `NewSheet` + `useCreateWorkspace` lifecycle cleanly.
**Rejected**: A separate bind modal dialog (unnecessary chrome for a 1-click workspace pick) or a portalled popover wider than the 160px minimum sidebar.
*Introduced by*: 261226-a36s-plans-sidebar-unbound-discovery

### Deprecated Requirements

#### Boxed `◈ Plan:` cards inside `WORK` workspace groups
**Reason**: Bulky cards inside each bound workspace wasted sidebar height, duplicated plan chrome, showed noisy green `Needs You (0)` pills, and hid plans when workspaces were collapsed or unbound.
**Migration**: Replaced by the top-level collapsible `PLANS` section above `BOARDS` (`sidebar-plan-item-${slug}`) and a subtle clickable `◈` badge (`workspace-plan-badge-${server}`) on bound workspace headers.

## Tasks

### Phase 1: Backend Unbound Plan Discovery

- [x] T001 Extend `linear.HostCache` (`app/backend/internal/linear/cache.go`, `cache_test.go`) to cache `ListProjects` in memory (30s TTL + singleflight deduplication + `InvalidateProjects()`), adding `ListProjects` to `linear.GraphFetcher` or a `ProjectLister` interface and updating `PlanLinear` (`app/backend/api/plans.go`) <!-- R2 -->
- [x] T002 Implement `?include_unbound=1` support in `handlePlanList` (`app/backend/api/plans_view.go`, invalidating project list cache in `handlePlanRefresh`/`handlePlanBind` in `app/backend/api/plans.go`): merge bound rows first + non-terminal (`completed`/`canceled` excluded) unbound Linear projects hydrated concurrently (`planWorkspaceReads = 8`) with non-nil `workspaces: []`, UUID/slug deduplication, and graceful degradation; add comprehensive Go unit tests in `app/backend/api/plans_test.go` <!-- R1 -->

### Phase 2: Frontend API, Context, Section Rail & Auto-Bind Hook

- [x] T003 [P] Extend `app/frontend/src/api/client.ts` (`listPlans({ includeUnbound })`, `bindPlan(slug, server)`, `PlanBindResponse`), `app/frontend/src/hooks/use-plan.ts` (`usePlanList` options), `app/frontend/src/contexts/plan-context.tsx` (`plans` + `boundPlans`, `includeUnbound: true`, `/plan/$id` row resolution across `plans`), and unit tests in `app/frontend/src/api/client.plans.test.ts` and `app/frontend/src/hooks/use-plan.test.tsx` <!-- R3 -->
- [x] T004 [P] Add `"plans"` first in `SIDEBAR_SECTIONS` (`app/frontend/src/hooks/use-sidebar-sections.ts`), add `PlansSectionIcon` (`app/frontend/src/components/sidebar/icons.tsx`), wire it into `SectionRail` (`app/frontend/src/components/sidebar/section-rail.tsx`), register `Panel: Toggle Plans` and feed all `plans` to `buildPlanGlobalActions` (`app/frontend/src/hooks/use-global-palette-actions.ts`), and update unit tests (`use-sidebar-sections.test.ts`, `section-rail.test.tsx`, `use-global-palette-actions.test.tsx`) <!-- R4 -->
- [x] T005 [P] Extend `NewSheetRequest` (`app/frontend/src/lib/new-sheet.ts`), `NewSheetHost` (`app/frontend/src/components/new-sheet-host.tsx`), and `useCreateWorkspace` (`app/frontend/src/hooks/use-create-workspace.ts`) with optional `bindPlanSlug` / post-create auto-bind calling `bindPlan(bindPlanSlug, name)` with toast feedback <!-- R5 -->

### Phase 3: UI Components (`PlansSection`, `WORK` Header Badge, Host Overview)

- [x] T006 Create `app/frontend/src/components/sidebar/plans-section.tsx` (`PlansSection` built on `<CollapsiblePanel>` with `storageKey="hexokit-panel-plans"`, strict `Needs You > 0` yellow pills, bound `◈` / unbound `◇` rows, dashed `Unbound` badge, inline `Bind / Create ▾` disclosure with live non-daemon workspaces + `+ Create workspace`, Escape/outside-click dismissal, empty/unconfigured states) and unit tests in `app/frontend/src/components/sidebar/plans-section.test.tsx` <!-- R5 -->
- [x] T007 Mount `{plansSectionVisible && <PlansSection ... />}` above `BoardsSection` in `app/frontend/src/components/sidebar/index.tsx` (leaving `FleetStrip` and pinned `operatorEntry` untouched), remove the legacy boxed `sidebar-plan-row-${server}` card from `ServerGroupInner`, and add the sibling clickable `◈` badge (`workspace-plan-badge-${server}`) on bound workspace headers; update `app/frontend/src/components/sidebar/index.core.test.tsx` and `index.test.tsx` <!-- R6 -->
- [x] T008 Update `app/frontend/src/components/host-overview-page.tsx` and `app/frontend/src/components/host-overview-page.test.tsx` to display both bound and unbound plans, dashed `Unbound` badges on unbound tiles, accurate bound/unbound summary count, and strict `Needs You > 0` yellow pills (omitting `Needs You: 0`) <!-- R7 -->

### Phase 4: E2E Tests, Verification & PR Evidence

- [x] T009 Update `app/frontend/tests/e2e/_plan-dag-mock.ts`, `app/frontend/tests/e2e/plan-dag.spec.ts`, and `app/frontend/tests/demo/plan-dag.demo.ts` (and/or add `app/frontend/tests/demo/plans-sidebar.demo.ts`) to cover top-level `PLANS` sidebar (bound + unbound, strict `Needs You > 0`, inline `Bind / Create`, Section Rail toggle), `WORK` header `◈` badge with boxed card gone, Host Overview unbound tile, and 375px mobile parity, with mandatory Test Intent JSDoc comments <!-- R5 -->
- [x] T010 Run targeted verification (`just test-backend`, `just test-frontend`, `just lint`, `just test-e2e "plan-dag"`, and `just demo` desktop & mobile recordings) and fix any regressions <!-- R1 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `GET /api/plans` without `include_unbound` returns only bound plans, preserving existing contract
- [x] A-002 R1: `GET /api/plans?include_unbound=1` returns both bound and non-terminal unbound Linear projects with live `counts` and `workspaces: []` on unbound rows
- [x] A-003 R2: `ListProjects` is cached in memory in `linear.HostCache` with singleflight deduplication and invalidated on refresh/bind; unbound graph hydration runs with bounded concurrency (`planWorkspaceReads`)
- [x] A-004 R3: Frontend `listPlans({ includeUnbound: true })`, `bindPlan(slug, server)`, `PlanProvider.plans`, `Plan: Open <name>` (including unbound), and `Panel: Toggle Plans` are wired and working
- [x] A-005 R4: `SectionRail` renders `Plans · Boards · Pane · Host` toggles (`Plans` default `true`, persisted under `hexokit-sidebar-section-plans`) with `PlansSectionIcon`
- [x] A-006 R5: Top-level collapsible `PLANS` section renders above `BOARDS` (below `FleetStrip`), lists bound (`◈`) and unbound (`◇`) plans, links to `/plan/$id`, shows dashed `Unbound` badge + inline `Bind / Create ▾` disclosure (bind existing non-daemon workspace or `+ Create workspace` with auto-bind)
- [x] A-007 R6: Bound `WORK` workspace headers render a subtle clickable sibling `◈` badge (`workspace-plan-badge-${server}`) linking to `/plan/$id`; `FleetStrip` and pinned per-workspace `operator` rows remain intact
- [x] A-008 R7: Host Overview `PLANS` zone displays both bound and unbound plan tiles with dashed `Unbound` badge on unbound plans

### Behavioral Correctness

- [x] A-009 R5: Yellow `Needs You` pills in `PLANS` sidebar (per-row and aggregate header) and Host Overview render strictly when `needs_you > 0`; zero green or yellow `(0)` pills render anywhere on these surfaces
- [x] A-010 R6: Workspace header `◈` badge is a sibling interactive element (never `<button>` inside `<button>`) and does not trigger workspace overview navigation or clip against the coarse 56px status rail

### Removal Verification

- [x] A-011 R6: Legacy boxed `◈ Plan:` rows (`sidebar-plan-row-*`) and their green `Needs You (0)` badges are completely removed from `ServerGroupInner` in `app/frontend/src/components/sidebar/index.tsx`

### Scenario Coverage

- [x] A-012 R1: Backend Go unit tests cover default bound-only `GET /api/plans`, `?include_unbound=1` bound + unbound merge, terminal unbound filtering vs bound completed retention, deduplication, and `HostCache` project-list caching
- [x] A-013 R5: Frontend Vitest unit tests cover `PlansSection`, `SectionRail`, `useSidebarSectionVisible`, `useGlobalPaletteActions`, `Sidebar` (`WORK` header `◈` badge & removed boxed card), and `HostOverviewPage`
- [x] A-014 R5: Playwright E2E tests (`plan-dag.spec.ts`) and `just demo` recordings (desktop 1280×800 and mobile 375×812) pass against the isolated throwaway rig with mandatory Test Intent JSDoc comments

### Edge Cases & Error Handling

- [x] A-015 R2: `ListProjects` failure on `GET /api/plans?include_unbound=1` logs a warning and degrades gracefully to returning bound plans with HTTP 200; single unbound graph error returns the row with `name`/`url`/`error` without failing sibling plans
- [x] A-016 R5: Unconfigured Linear key (`configured: false`) and empty plans list render clean muted hints; inline bind popover handles bind errors via toast, disables during in-flight bind, excludes `rk-daemon`, and dismisses on `Escape` or outside click

### Code Quality

- [x] A-017 Pattern consistency: New Go and TypeScript code follows surrounding conventions (stroke-SVG idiom in `sidebar/icons.tsx`, `<CollapsiblePanel>` + `controlClass` tokens, type narrowing over `as` casts, no client polling, no `app/desktop/src/` modifications)
- [x] A-018 No unnecessary duplication: Reuses existing `linear.Client.ListProjects`, `POST /api/plans/{id}/bind`, `CollapsiblePanel`, `NewSheetHost`, and `useCreateWorkspace` rather than duplicating infrastructure

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant (beyond the planned removal of the boxed `◈ Plan:` row verified under A-011).

## Deferred Findings

- scope — `app/frontend/src/hooks/use-global-palette-actions.ts:999-1070` — Constitution V encourages command-palette parity for user-facing actions; binding an unbound plan is currently reachable via the inline `Bind / Create ▾` disclosure in `PlansSection` without a `Plan: Bind <name>…` palette entry (adding one would require a new requirement).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Extend `GET /api/plans` with opt-in `?include_unbound=1`, leaving default bound-only | Explicitly named in SHL-29 brief; preserves backward compatibility for existing bound-only consumers and tests | S:90 R:95 A:95 D:95 |
| 2 | Confident | Filter out `completed`/`canceled` Linear project states for unbound discovery only while keeping all bound plans | Avoids flooding sidebar and burning Linear API quota on archived projects while preserving `Plan Complete` on bound workspaces | S:75 R:80 A:75 D:75 |
| 3 | Confident | Cache `ListProjects` in `linear.HostCache` (30s TTL + singleflight, invalidated on refresh/bind) and bound unbound graph hydration to `planWorkspaceReads = 8` | Follows Constitution II (in-memory only) and existing `HostCache` + `eachWorkspace` concurrency caps | S:70 R:80 A:85 D:75 |
| 4 | Confident | Implement `Bind / Create workspace` as an inline disclosure inside `PlansSection` and auto-bind created workspaces via `NewSheetRequest.bindPlanSlug` | Mirrors SHL-20 Option A `#bind-pop`, avoids narrow-sidebar portal clipping, gives desktop + 375px parity, and reuses `NewSheet` | S:80 R:80 A:80 D:70 |
| 5 | Certain | Render `WORK` header `◈` badge as a sibling interactive element next to the workspace overview `<button>` | Valid accessible HTML (no nested buttons) and preserves `coarse:pr-[56px]` status-rail clearance | S:90 R:95 A:95 D:95 |
| 6 | Certain | Place `"plans"` first in `SIDEBAR_SECTIONS` (`plans`, `boards`, `pane`, `host`, default `true`) with `Panel: Toggle Plans` palette entry | Directly required by SHL-29 and Constitution V | S:95 R:90 A:95 D:95 |
| 7 | Confident | Persist `hexokit-sidebar-section-plans` and `hexokit-panel-plans` in `localStorage` without modifying `app/desktop/src/prefs.ts` | Keeps scope strictly backend + frontend SPA and avoids macOS-unrecordable Linux Xvfb desktop shell demo requirement | S:70 R:85 A:80 D:75 |
| 8 | Certain | Leave `FleetStrip` and pinned per-workspace `operator` rows untouched | Explicitly mandated by SHL-29 (owned by `SHL-25` after `SHL-24`) | S:100 R:100 A:100 D:100 |

8 assumptions (4 certain, 4 confident, 0 tentative).
