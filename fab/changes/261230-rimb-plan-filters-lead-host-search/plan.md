# Plan: Plans Filter System (Lead, Host, Org) and Tokenized Link Plan Search

**Change**: 261230-rimb-plan-filters-lead-host-search
**Intake**: `intake.md`

## Requirements

### Design Decisions

#### Combined A+C Plans Filter UI (Preset Bar + Popover + Extra-Filter Chips)
**Decision**: Mount an always-visible compact preset strip (`All` · `Mine` · `This host`) directly beneath the `PLANS` header, paired with a header `▽` (`FilterIcon`) button opening a multi-facet `PlanFilterPopover` (Lead, Host, Org, Needs You) and a removable active-filter chip strip for any extra facets beyond `$me`/`$self`.
**Why**: Keeps the two most frequent toggles (`Mine` and `This host`) one click away without opening a popover while avoiding the ~100 px vertical squeeze of an inline multi-axis drawer inside the resizable `PLANS` panel; removable chips and a `shown/total` count keep hidden plans transparent.
**Rejected**: Pure popover-only without quick presets (extra click for everyday `Mine`/`This host` switching); inline collapsible multi-row drawer (consumes too much sidebar height across three filter axes).
*Introduced by*: 261230-rimb-plan-filters-lead-host-search

#### Default `Mine`, Lead-Only Matching, Strict Filter Obedience
**Decision**: First-visit default filter is `{ leads: ["$me"], hosts: [], orgs: [], needsYouOnly: false }` persisted in `localStorage` (`hexokit-plan-filters-v1`). Developer matching checks strictly Linear `Project.lead` (never `members`; missing lead maps to `$unassigned`). All plans — including locally bound plans — strictly obey active filters, with a 1-click `Show all` button in the filtered empty state.
**Why**: Eliminates multi-developer noise in shared Linear orgs immediately on load, keeps ownership semantics unambiguous (`1 project = 1 lead`), and prevents confusing filter exceptions where hidden plans still appear.
**Rejected**: Defaulting to `All` (noisy in shared orgs); matching `Project.members` (blurs ownership and adds extra GraphQL selection); pinning locally bound plans above filters (violates WYSIWYG filtering).
*Introduced by*: 261230-rimb-plan-filters-lead-host-search

### Linear Client & Viewer Resolution

#### R1: Linear `Project.lead` selection and `orderBy: updatedAt` on project listing
`internal/linear` SHALL define `ProjectLead { ID, Name, DisplayName, Email }` and add `Lead *ProjectLead` (`json:"lead,omitempty"`) to both `ProjectSummary` and `Project`. `Client.ListProjects`, `Client.ListProjectsByLabel`, and `getProjectByRef` (`GetProject` / `GetProjectGraph`) SHALL select `lead { id name displayName email }` inside their existing GraphQL queries (zero extra API calls). `Client.ListProjects` and `Client.ListProjectsByLabel` SHALL pass `orderBy: updatedAt` to `projects(first: 50, orderBy: updatedAt, ...)` so large orgs (>50 projects) return the 50 most-recently-updated projects.

- **GIVEN** a Linear org with projects that have a `lead` and projects with `lead: null`
- **WHEN** `ListProjects`, `ListProjectsByLabel`, or `GetProject` is called
- **THEN** `projects(...)` requests `orderBy: updatedAt` and selects `lead { id name displayName email }`
- **AND** `ProjectSummary.Lead` / `Project.Lead` is populated when present and `nil` when unset

#### R2: Cached per-account Linear viewer identity for `is_me`
`internal/linear` SHALL resolve each connected account's viewer identity (`ViewerID`, `ViewerEmail`) for `is_me` matching without issuing redundant GraphQL calls: multi-account entries in `AccountStore` SHALL reuse their persisted `viewer_id` / `viewer_email` with zero network calls, and legacy single-account partitions (`LINEAR_API_KEY` env, `linear-key`, `linear-oauth.json`) or accounts missing `viewer_id` SHALL lazily query `Client.Viewer(ctx)` once and cache the result in memory on the partition (failing open with `is_me: false` if the viewer lookup fails or is rate-limited).

- **GIVEN** an OAuth account stored in `linear-accounts.json` with `viewer_id: "u1"` and a legacy `LINEAR_API_KEY` account without stored metadata
- **WHEN** viewer identity is resolved across repeated `/api/plans` requests
- **THEN** the OAuth account performs zero `Viewer` GraphQL calls and returns `"u1"`
- **AND** the legacy account calls `Viewer` at most once and caches the result in memory

### Backend HTTP API: Plan Metadata, Host Inventory & Tokenized Discovery Search

#### R3: Enriched `GET /api/plans`, `GET /api/plans/{id}`, and `GET /api/plans/discover` with `lead`, `owner_host`, `local_host`, `known_hosts`
`app/backend/api/plans_view.go` SHALL define `planLeadView { ID, Name, DisplayName, Email, IsMe }`. `GET /api/plans` SHALL include `local_host` (normalized local host name) and `known_hosts` (deduplicated sorted list of local host plus configured peer hosts from `hosts.yaml`) on `planList`, and SHALL populate `lead` (with `is_me` derived from the resolved account's viewer identity) and `owner_host` (from `g.Project.Policy.OwnerHost`) on each `planRow` (falling back to `proj.Lead` on unbound rows when graph hydration fails). `GET /api/plans/{id}` SHALL include `lead` on `planProjectView`, and `GET /api/plans/discover` SHALL include `lead` on each `planDiscoverRow`.

- **GIVEN** a Linear project led by the authenticated viewer with `owner_host: aws-01` and a second project led by another user with no `owner_host`
- **WHEN** `GET /api/plans?include_unbound=1` is requested on host `aws-01` with peer `aws-02` in `hosts.yaml`
- **THEN** `local_host` is `"aws-01"`, `known_hosts` includes `["aws-01", "aws-02"]`, the first row has `lead.is_me: true` and `owner_host: "aws-01"`, and the second row has `lead.is_me: false` and omitted `owner_host`

#### R4: Whitespace-tokenized search in `GET /api/plans/discover?q=`
`handlePlanDiscover` (`app/backend/api/plans_view.go`) SHALL split `q` on whitespace (`strings.Fields`) and require every token (case-insensitive) to match somewhere in the project's `name`, `slug_id`, `org_slug`, `org_name`, or `lead` (`name`, `display_name`, `email`).

- **GIVEN** an active Linear project titled `"Grid · Discussion backlog"` (`slug_id: "51817d4c0aaf"`, `org_slug: "shllai"`)
- **WHEN** `GET /api/plans/discover?q=grid+discussion` is requested
- **THEN** `"Grid · Discussion backlog"` is returned in `projects`

### CLI & Skill Topic: `xk plan list` Filter Flags

#### R5: `xk plan list --mine`, `--lead`, and `--host` flags + synced skill topic
`xk plan list` (`app/backend/cmd/xk/plan.go`) SHALL accept `--mine` (matches authenticated account viewer as `Project.lead`), `--lead <value>` (case-insensitive substring match on `Lead.Name`/`DisplayName`/`Email`, or `"unassigned"`/`"none"` for nil lead), and `--host <value>` (matches `owner_host` or local workspace bindings; `"self"` resolves to local host name; `"unassigned"`/`"none"` matches plans with no owner host and no local binding). `planListRow` SHALL carry `lead` (`*linear.ProjectLead`) and `owner_host` (`string,omitempty`), and human table output SHALL show a `LEAD` column when any returned project has a lead. `docs/site/skill/plan.md` and `app/backend/cmd/xk/skill/plan.md` (synced via `scripts/sync-skill.sh`) SHALL document the new `xk plan list` filter flags while keeping `TestSkillTopicCommandsResolve` passing.

- **GIVEN** 3 linked plans led by viewer (`aws-01`), teammate Priya (`aws-02`), and unassigned (`""`)
- **WHEN** `xk plan list --mine --json`, `xk plan list --lead priya --json`, and `xk plan list --host self --json` are executed
- **THEN** each command returns only the plans matching its filter criteria

### Frontend Filter Engine, A+C Sidebar UI, Upgraded `LinkPlanDialog`, and `Cmd+K` Parity

#### R6: Pure filter model, `localStorage` persistence, and `PlanProvider` state
`app/frontend/src/lib/plan-filters.ts` SHALL define `PLAN_FILTER_ME = "$me"`, `PLAN_FILTER_SELF_HOST = "$self"`, `PLAN_FILTER_UNASSIGNED = "$unassigned"`, `PlanFilterState`, `DEFAULT_PLAN_FILTER` (`{ leads: ["$me"], hosts: [], orgs: [], needsYouOnly: false }`), `loadPlanFilter`/`savePlanFilter` (persisting to `localStorage` key `hexokit-plan-filters-v1` with safe schema validation so explicit `All` stays `All` across reloads), `filterPlans(plans, filter, localHost)` (Lead-only matching, OR within axis, AND across axes, dynamic `$self` matching `owner_host == localHost || workspaces.length > 0`, all plans including bound plans obeying active filters), `derivePlanFilterFacets(plans, localHost, knownHosts)`, `hasActivePlanFilters`, `hasExtraPlanFilters`, and `matchesSearchTokens(query, fields)`. `PlanProvider` (`app/frontend/src/contexts/plan-context.tsx`) SHALL expose `planFilter`, `setPlanFilter`, `clearPlanFilters`, `filteredPlans`, `localHost`, `knownHosts`, `filterPopoverOpen`, `setFilterPopoverOpen`.

- **GIVEN** no `hexokit-plan-filters-v1` entry in `localStorage` and 3 plans (1 led by me on `aws-01`, 1 bound locally on `aws-01` led by Priya, 1 led by me on `aws-02`)
- **WHEN** `loadPlanFilter()` and `filterPlans(plans, filter, "aws-01")` run
- **THEN** the default filter is `leads: ["$me"]`, returning only the 2 plans led by me (hiding Priya's bound plan)
- **AND** adding `hosts: ["$self"]` narrows to only the 1 plan on `aws-01`; switching `localHost` to `"aws-02"` dynamically switches `$self` to the `aws-02` plan

#### R7: Sidebar A+C filter UI, `PlanFilterPopover`, flyout metadata, `LinkPlanDialog` upgrade, and `Cmd+K` parity
`PlansSection` (`app/frontend/src/components/sidebar/plans-section.tsx`) and `PlanFilterPopover` (`app/frontend/src/components/sidebar/plan-filter-popover.tsx`) SHALL render:
- Header `FilterIcon` button (`data-testid="sidebar-plans-filter-btn"`, `aria-label="Filter plans"`, `aria-expanded`) with an active indicator dot when `hasExtraPlanFilters` is true (stopping propagation so `CollapsiblePanel` does not toggle), `Needs You` badge summed over `filteredPlans`, and count pill (`shown/total` when filtered, `total` when unfiltered).
- Always-on preset bar (`data-testid="sidebar-plans-preset-bar"`) beneath the header (when `plansConfigured && plans.length > 0`) with `All`, `Mine`, and `<localHost || "This host">` (with host swatch when known).
- Removable active extra-filter chip strip (`data-testid="sidebar-plans-active-chips"`) beneath the preset bar only when extra facets beyond `$me`/`$self` are active, with per-chip `×` removal and a `Clear` button.
- Viewport-clamped `PlanFilterPopover` anchored to the `▽` button with multi-select checkboxes and counts for **Lead (Developer)**, **Host (`owner_host`)** (with host color swatches), **Org** (when multi-org), **Needs You**, and `Show all`.
- Filtered empty state (`data-testid="sidebar-plans-filtered-empty"`) when `plans.length > 0 && filteredPlans.length === 0`, showing hidden count + 1-click `Show all` (`data-testid="sidebar-plans-clear-filters"`) and `Filters…` buttons.
- Enriched `PlanCardContent` flyout facts showing `lead: <name>` and `host: <owner_host>` when present.
`LinkPlanDialog` (`app/frontend/src/components/plan/link-plan-dialog.tsx`) SHALL use `matchesSearchTokens` across name, slug, org, and lead, render quick `Mine` + org filter chips, and show `lead: <name>` on project rows.
`buildPlanGlobalActions` (`app/frontend/src/lib/palette/plan.ts`) and `useGlobalPaletteActions` (`app/frontend/src/hooks/use-global-palette-actions.ts`) SHALL register `Plan: Filter plans…`, `Plan: Filter to my plans`, `Plan: Filter to this host`, and `Plan: Clear plan filters` when `plansConfigured` is true (Constitution V).

- **GIVEN** the user opens `LinkPlanDialog` and types `"grid discussion"`
- **WHEN** the list renders
- **THEN** `"Grid · Discussion backlog"` is matched and selectable

- **GIVEN** 4 linked plans (2 led by Me, 2 led by Priya) and default `Mine` filter active
- **WHEN** the sidebar renders, then the user opens `▽` popover, checks `Priya`, and later clicks `×` on Priya's chip or `All`
- **THEN** initial count reads `2/4`; checking `Priya` shows a removable `Priya ×` chip in the extra-chip strip and count `4/4`; clicking `All` clears all filters and persists `All` to `localStorage`

## Tasks

### Phase 1: Linear Client, Cache & Backend HTTP API

- [x] T001 Extend `app/backend/internal/linear/types.go`, `app/backend/internal/linear/client.go`, `app/backend/internal/linear/cache.go`, and `app/backend/internal/linear/router.go` with `ProjectLead`, `Lead` selection in `ListProjects`/`ListProjectsByLabel`/`getProjectByRef`, `orderBy: updatedAt` on `ListProjects`/`ListProjectsByLabel`, and cached per-account viewer resolution (`ResolveViewer`), with unit tests in `client_test.go`, `cache_test.go`, and `router_test.go` <!-- R1, R2 --> <!-- rework: update router_test.go after #1588 removed EnvAPIKey/EnvAccountSlug; add shared ProjectLead.MatchesViewer and MultiHostCache.ResolveViewerForProject -->
- [x] T002 Update `app/backend/api/plans_view.go` and `app/backend/api/plans.go` to populate `planLeadView` (with `is_me`), `owner_host`, `local_host`, and `known_hosts` on `/api/plans`, `lead` on `/api/plans/{id}` and `/api/plans/discover`, and whitespace-tokenized `?q=` matching in `handlePlanDiscover`, updating fakes/tests in `app/backend/api/plans_fake_test.go`, `app/backend/api/plans_execution_host_test.go`, and `app/backend/api/plans_test.go` <!-- R3, R4 --> <!-- rework: fix 2-return store.ResolveAccounts() after #1588; reuse shared ResolveViewerForProject/MatchesViewer; move buildUnboundPlanRow proj.Lead fallback into err != nil -->

### Phase 2: CLI & Plan Skill

- [x] T003 Update `app/backend/cmd/xk/plan.go` to add `--mine`, `--lead`, and `--host` flags plus `lead`/`owner_host` fields and `LEAD` table column on `xk plan list`, update `docs/site/skill/plan.md` + run `scripts/sync-skill.sh`, and add unit tests in `app/backend/cmd/xk/plan_test.go` <!-- R5 --> <!-- rework: fix 2-return store.ResolveAccounts() and removed EnvAPIKey in plan_test.go after #1588; fix planDaemonPath query joining; split filterAndEnrichPlanListRows and short-circuit empty rows -->

### Phase 3: Frontend Filter Engine, Sidebar A+C UI, `LinkPlanDialog`, and Palette

- [x] T004 [P] Extend `app/frontend/src/api/client.ts` types (`PlanLead`, `PlanRow.lead`/`owner_host`, `PlanListResponse.local_host`/`known_hosts`, `PlanProject.lead`, `PlanDiscoverRow.lead`) and create `app/frontend/src/lib/plan-filters.ts` with unit tests in `app/frontend/src/lib/plan-filters.test.ts` and `app/frontend/src/api/client.plans.test.ts` <!-- R6 --> <!-- rework: remove redundant early check in isPlanOnSelfHost and normalize host keys case-insensitively in deriveHostFacets -->
- [x] T005 Wire filter state, `localStorage` persistence, `filteredPlans`, `localHost`/`knownHosts`, and popover open state into `app/frontend/src/contexts/plan-context.tsx`, and create `app/frontend/src/components/sidebar/plan-filter-popover.tsx` with unit tests in `app/frontend/src/components/sidebar/plan-filter-popover.test.tsx` <!-- R6, R7 -->
- [x] T006 Update `app/frontend/src/components/sidebar/plans-section.tsx` with header `FilterIcon` button + dot, `shown/total` count, A+C preset bar (`All` · `Mine` · `<host>`), removable extra-filter chip strip, filtered empty state (`Show all`), and flyout `lead`/`host` facts; update `app/frontend/src/components/plan/link-plan-dialog.tsx` with tokenized search (`matchesSearchTokens`), `Mine`/org quick chips, and lead subtitles; register `Plan: Filter …` actions in `app/frontend/src/lib/palette/plan.ts` + `app/frontend/src/hooks/use-global-palette-actions.ts`; update `plans-section.test.tsx`, `link-plan-dialog.test.tsx`, and `palette/plan.test.ts` <!-- R7 -->

### Phase 4: E2E, Existing Spec Compatibility & Demo Evidence

- [x] T007 Add Playwright e2e coverage in `app/frontend/tests/e2e/plans-filters.spec.ts` (with Constitution Test Intent Comments) verifying default `Mine` filter, strict obedience on bound plans, preset bar (`All`/`Mine`/`This host`), `▽` popover multi-select + extra-filter chip strip across desktop & mobile, and tokenized `"grid discussion"` → `"Grid · Discussion backlog"` search in `LinkPlanDialog`; verify and update existing `plans-link-filter.spec.ts` / `plan-label-link.demo.ts` fixtures if affected by default `Mine`; add `just demo` specs (`app/frontend/tests/demo/plan-filters.demo.ts` and `app/backend/tests/demo/plan-filters.demo`) and run `just lint`, `just test-backend`, `just test-frontend`, and `just test-e2e` <!-- R1, R2, R3, R4, R5, R6, R7 --> <!-- rework: remove stale env_override from e2e/demo mocks after #1588; align Test 1 Steps JSDoc with body; re-run lint, backend, frontend, and e2e after rebase -->

## Execution Order

- T001 blocks T002 and T003
- T004 is independent of T001–T003 and blocks T005 and T006
- T005 blocks T006
- T002, T003, T006 block T007

## Acceptance

### Functional Completeness

- [x] A-001 R1: `internal/linear` defines `ProjectLead`, selects `lead { id name displayName email }` in `ListProjects`/`ListProjectsByLabel`/`getProjectByRef`, and passes `orderBy: updatedAt` on `ListProjects` and `ListProjectsByLabel` — *verified in `types.go`, `client.go`, and `just test-backend ./internal/linear/...`*
- [x] A-002 R2: Viewer identity resolution reuses persisted `AccountStore` `viewer_id`/`viewer_email` with zero extra GraphQL calls and lazily caches `Client.Viewer(ctx)` once per legacy partition — *verified in `cache.go`, `router.go`, `cache_test.go`, and `router_test.go` via `just test-backend ./internal/linear/...`*
- [x] A-003 R3: `GET /api/plans` returns `local_host`, `known_hosts`, and per-row `lead` (with accurate `is_me`) and `owner_host`; `GET /api/plans/{id}` and `GET /api/plans/discover` include `lead` — *verified via `just test-backend -run 'TestPlan|TestSkillTopicCommandsResolve' ./api/...`*
- [x] A-004 R4: `GET /api/plans/discover?q=` performs whitespace-tokenized case-insensitive AND matching across name, slug, org, and lead so `"grid discussion"` matches `"Grid · Discussion backlog"` — *verified via `TestPlanDiscover_TokenizedSearchAndLead` in `just test-backend ./api/...`*
- [x] A-005 R5: `xk plan list` supports `--mine`, `--lead`, and `--host`, outputs `lead`/`owner_host` in JSON and `LEAD` column in table output, and `docs/site/skill/plan.md` + `app/backend/cmd/xk/skill/plan.md` are byte-identical and pass `TestSkillTopicCommandsResolve` — *verified via `cmp` and `just test-backend -run 'TestPlan|TestSkillTopicCommandsResolve' ./cmd/xk/...`*
- [x] A-006 R6: `plan-filters.ts` defaults to `Mine` (`leads: ["$me"]`), persists to `hexokit-plan-filters-v1` (preserving explicit `All`), matches strictly on `lead`, dynamically resolves `$self` against `localHost`, and applies filters to all plans including locally bound plans — *verified via `just check` and `just test-frontend src/lib/plan-filters.test.ts`*
- [x] A-007 R7: `PlansSection` renders the A+C filter UI (preset bar, header `▽` button + dot, `PlanFilterPopover`, removable extra-filter chip strip, `shown/total` count, filtered empty state with `Show all`, flyout `lead`/`host` facts), `LinkPlanDialog` supports tokenized search + `Mine`/org chips + lead subtitle, and `Cmd+K` registers the 4 `Plan: Filter …` actions — *verified via `just check`, `just test-frontend` (6 suites, 41/41), and `just test-e2e`*

### Behavioral Correctness

- [x] A-008 R6: Locally bound plans whose lead does not match active `Mine` (or whose host does not match active host filter) are hidden by the filter and counted in `shown/total` / filtered empty state — *verified in `plan-filters.test.ts`, `plans-section.test.tsx`, and `plans-filters.spec.ts`*
- [x] A-009 R6: Switching `localHost` while `hosts: ["$self"]` is active dynamically updates the matched plans without rewriting persisted state — *verified in `plan-filters.test.ts`*
- [x] A-010 R7: `Project.members` is NOT matched by the developer filter — matching is strictly `Project.lead` only (and `lead == null` matches `$unassigned`) — *verified in `plan-filters.ts` & `plan-filters.test.ts`*

### Scenario Coverage

- [x] A-011 R1, R2: Go unit tests in `app/backend/internal/linear/` verify `lead` parsing, `orderBy: updatedAt` GraphQL queries, and cached viewer resolution across multi-account and legacy partitions — *`just test-backend ./internal/linear/...` passed*
- [x] A-012 R3, R4: Go API tests in `app/backend/api/plans_test.go` verify `local_host`/`known_hosts`/`lead.is_me`/`owner_host` on `/api/plans` and tokenized `?q=grid+discussion` matching `"Grid · Discussion backlog"` on `/api/plans/discover` — *`just test-backend -run 'TestPlan|TestSkillTopicCommandsResolve' ./api/...` passed*
- [x] A-013 R5: Go CLI tests in `app/backend/cmd/xk/plan_test.go` verify `xk plan list --mine`, `--lead`, `--host`, and `TestSkillTopicCommandsResolve` — *`just test-backend -run 'TestPlan|TestSkillTopicCommandsResolve' ./cmd/xk/...` passed*
- [x] A-014 R6, R7: Frontend Vitest suites (`plan-filters.test.ts`, `plan-filter-popover.test.tsx`, `plans-section.test.tsx`, `link-plan-dialog.test.tsx`, `palette/plan.test.ts`) and Playwright e2e (`plans-filters.spec.ts`, `plans-link-filter.spec.ts`) pass cleanly across desktop and mobile — *Vitest 41/41 and Playwright e2e 6/6 passed*

### Edge Cases & Error Handling

- [x] A-015 R2, R3: If `Client.Viewer(ctx)` fails or is rate-limited on a legacy account, `/api/plans` and `/api/plans/discover` still succeed with `200` and degrade `is_me` to `false` without breaking plan listing — *verified via `TestPlanList_ViewerFailureDegradesIsMe` and `TestHostCache_ResolveViewer_SingleflightCachesAndHonorsPause`*
- [x] A-016 R6, R7: Corrupt or missing `localStorage` under `hexokit-plan-filters-v1` falls back safely to `DEFAULT_PLAN_FILTER` (`Mine`), clicking `▽` does not toggle `PLANS` panel collapse, and `PlanFilterPopover` stays inside viewport bounds on 375px mobile — *verified via Vitest and Playwright mobile (375x812) e2e*

### Code Quality

- [x] A-017 Pattern consistency: New Go and TypeScript code follows surrounding naming, error handling, `Control`/`FilterIcon`/`useAnchoredPopoverPos` conventions, and avoids god functions (>50 lines without clear reason) — *`just lint` (0 issues) and `just check` passed; `filterAndEnrichPlanListRows` split cleanly*
- [x] A-018 No unnecessary duplication: Tokenized search, viewer lookup, and host-swatch helpers are shared cleanly with zero unused symbols or duplicated logic — *consolidated onto `ProjectLead.MatchesViewer`, `MultiHostCache.ResolveViewerForProject`, `planDaemonPath`, `matchesSearchTokens`, and `resolveShellHostSwatch`*
- [x] A-019 Constitution V & IX compliance: All new UI filter actions are registered in `Cmd+K`; all HTTP endpoints respect GET/POST uniformity — *verified in `lib/palette/plan.ts`, `use-global-palette-actions.ts`, and `api/plans_view.go`*
- [x] A-020 Test Intent Comments & Fast Feedback: Playwright e2e spec carries required file-header and per-`test()` JSDoc intent comments (`Proves:` / `Steps:`), and all checks run through `just` recipes — *verified in `app/frontend/tests/e2e/plans-filters.spec.ts`*

### Security

- [x] A-021 R1, R3, R4: GraphQL queries remain strictly parameterized (no interpolation of user input), viewer metadata never leaks credentials/tokens, and query params (`q`, `account`) are sanitized/validated — *verified in `client.go`, `plans_view.go`, `plans.go`, and `cmd/xk/plan.go`*

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Store persisted plan filters in `localStorage` under `hexokit-plan-filters-v1` so explicit `All` (`{ leads: [], hosts: [], orgs: [], needsYouOnly: false }`) is distinguished from first-visit absence (which defaults to `Mine`) | Cleanly honors "default to Mine" without trapping users who click `All` on reload | S:90 R:95 A:95 D:95 |
| 2 | Confident | Match `is_me` primarily by Linear `viewer_id == lead.id`, with case-insensitive `email` fallback when `viewer_id` is empty | Handles both stored OAuth/API accounts and legacy tokens reliably | S:85 R:95 A:90 D:90 |
| 3 | Confident | `PlanSection` falls back to unfiltered `plans` only when an isolated unit test supplies a mock `PlanQueueContext` without `planFilter` / `filteredPlans`; inside real `PlanProvider`, `DEFAULT_PLAN_FILTER` (`Mine`) always applies | Keeps isolated legacy mocks readable while guaranteeing real app behavior defaults to `Mine` | S:80 R:95 A:90 D:85 |
| 4 | Confident | In `PlanFilterPopover`, resolve host color swatches from `ShellHostsContext` (matching host name/short label) with a clean neutral fallback swatch when a peer host isn't in the shell host strip | Consistent with the host-square palette in the top bar without duplicating color math | S:80 R:95 A:90 D:90 |

4 assumptions (1 certain, 3 confident, 0 tentative).
