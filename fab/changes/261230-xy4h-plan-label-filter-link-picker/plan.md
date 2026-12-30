# Plan: Filter Linear Plans by `plan` Project Label and Add Link Plan Picker

**Change**: 261230-xy4h-plan-label-filter-link-picker
**Intake**: `intake.md`

## Requirements

### Design Decisions

#### Explicit `plan` Linear Project Label over Content-Based Policy Detection
**Decision**: Filter unbound Plan Machine discovery in Linear using a workspace-scoped Linear Project Label named `plan` (`linear.PlanProjectLabel = "plan"`, matched case-insensitively) via server-side GraphQL filtering (`ListProjectsByLabel`), paired with an on-demand `Link Plan…` UI picker and `Unlink plan` action.
**Why**: A native Linear Project Label is visible and toggleable directly in Linear's UI, enables server-side GraphQL filtering (finding all linked plans even in orgs with >50 total projects while skipping `GetProjectGraph` hydration for unrelated projects), supports non-destructive opt-out without editing `Project.content`, and keeps Linear as the durable cross-host source of truth (Constitution II).
**Rejected**: Detecting `## Policy` inside `Project.content` (requires fetching markdown bodies for all projects, invisible in Linear's project list UI, awkward opt-out; explicitly rejected by user); local `config.yaml` allowlists (violates Constitution II/VII cross-host durability); bound-only sidebar (hides unbound plans drafted in Linear or running on sibling hosts).
*Introduced by*: 261230-xy4h-plan-label-filter-link-picker

#### Shared Modal `LinkPlanDialog` Mounted by `PlanProvider`
**Decision**: Implement `Link Plan…` as a shared modal `Dialog` mounted once under `PlanProvider` and triggered from the sidebar `PLANS` header `+` button, the empty-state `Link plan…` button, mobile drawer, and the `Cmd+K` command palette (`Plan: Link Linear project…`).
**Why**: One shared dialog guarantees Constitution V keyboard/palette parity, avoids clipping inside narrow desktop sidebars or mobile drawers, integrates with existing overlay-presence registration, and keeps the user on their current route after linking (no unwanted navigation).
**Rejected**: An anchored sidebar-only popover (clips on narrow/mobile viewports and would still need a separate fallback surface for `Cmd+K`).
*Introduced by*: 261230-xy4h-plan-label-filter-link-picker

### Linear Client & Cache: Project Label Support and Server-Side Filtering

#### R1: Linear Project Label read/write and `ListProjectsByLabel`
`internal/linear` SHALL define `PlanProjectLabel = "plan"` and `PlanProjectLabelColor = "#22c55e"`. `ProjectSummary` SHALL include `Labels []string` (`json:"labels,omitempty"`) and `HasLabel(name string) bool` (case-insensitive trimmed match). `Client.ListProjects` SHALL select `labels(first: 20) { nodes { name } }` on each project node and populate `ProjectSummary.Labels`. `Client.ListProjectsByLabel(ctx, label)` SHALL query Linear with a server-side GraphQL filter `projects(first: 50, filter: { labels: { some: { name: { eqIgnoreCase: $label } } } })`, populate `Labels`, and sort results by `UpdatedAt` descending. `Client` SHALL provide `ListProjectLabels`, `EnsureProjectLabel`, `AddProjectLabel`, and `RemoveProjectLabel`. `AddProjectLabel` and `RemoveProjectLabel` MUST read the project's existing label IDs first and pass the merged/filtered slice to `projectUpdate(input: { labelIds })` so unrelated project labels are never clobbered. `EnsurePlanSchema` (`xk plan init`) SHALL also ensure the workspace-level `plan` project label exists, reporting `"project:plan"` in `CreatedLabels` or `ExistedLabels`.

- **GIVEN** a Linear org with 60 projects where 2 carry the `plan` project label (one matching `"Plan"` case-insensitively)
- **WHEN** `Client.ListProjectsByLabel(ctx, "plan")` is called
- **THEN** Linear receives a GraphQL query filtering by `eqIgnoreCase: "plan"` and returns both projects sorted by `UpdatedAt` descending with `Labels` populated

- **GIVEN** a Linear project carrying labels `["roadmap", "q1"]`
- **WHEN** `AddProjectLabel(ctx, slug, "plan", "#22c55e")` is called and then `RemoveProjectLabel(ctx, slug, "plan")` is called
- **THEN** `AddProjectLabel` ensures the `plan` workspace label exists and updates `labelIds` to include `roadmap`, `q1`, and `plan` (returning `changed: true`, and `changed: false` with no mutation on a repeat call)
- **AND** `RemoveProjectLabel` updates `labelIds` to keep `roadmap` and `q1` while removing only `plan`

#### R2: Partitioned `HostCache` and `MultiHostCache` labeled project caching
`internal/linear` SHALL define `LabeledProjectFetcher` (`ListProjectsByLabel(ctx, label) ([]ProjectSummary, error)`), implemented by `*Client`, `partitionFetcher`, and `api.planFetcher`. `HostCache.ListProjectsByLabel(ctx, label)` SHALL cache results per normalized lowercase label for `defaultProjectsTTL` (`30s`) with singleflight deduplication, `RateLimitGovernor` pause / stale-while-error fallback, and full invalidation on `HostCache.InvalidateProjects()`. When the underlying `GraphFetcher` does not implement `LabeledProjectFetcher`, `HostCache.ListProjectsByLabel` SHALL fall back to filtering `HostCache.ListProjects(ctx)` by `HasLabel(label)`. `MultiHostCache.ListProjectsByLabelAll(ctx, label)` SHALL fan out concurrently across all connected accounts, stamp `OrgSlug`/`OrgName`, populate `slugToOrg`, sort merged projects by `UpdatedAt` descending, and degrade gracefully per account on individual failures.

- **GIVEN** two connected Linear orgs where org A returns 2 `plan`-labeled projects and org B returns a transient error
- **WHEN** `MultiHostCache.ListProjectsByLabelAll(ctx, "plan")` is called
- **THEN** it returns org A's 2 labeled projects stamped with `OrgSlug`/`OrgName`, records org B's error in `Errors`, and serves subsequent calls within 30s from cache without extra Linear requests
- **AND** calling `InvalidateProjects()` clears both the unfiltered and labeled caches for that org

### Backend HTTP API: Label-Filtered Listing, Discovery, Link/Unlink, and Auto-Labeling on Bind

#### R3: `GET /api/plans?include_unbound=1` filters unbound discovery by `plan` label
`handlePlanList` (`app/backend/api/plans_view.go`) SHALL continue returning all locally bound plans (`@rk_srv_plan_project`) first regardless of whether they carry the `plan` project label. When `include_unbound=1` (or `true`) and Linear is configured, `appendUnboundPlanRows` SHALL fetch unbound candidates via `ListProjectsByLabelAll(ctx, linear.PlanProjectLabel)` (or `planCache().ListProjectsByLabel(ctx, linear.PlanProjectLabel)` in single-account mode), exclude bound aliases and terminal project states (`completed`, `canceled`, `cancelled`), and call `buildUnboundPlanRow` (`GetProjectGraph`) ONLY for those qualifying `plan`-labeled candidates. Unlabeled Linear projects MUST NOT trigger `GetProjectGraph`.

- **GIVEN** 1 locally bound project (without the `plan` label), 1 unbound active project with the `plan` label, 1 unbound completed project with the `plan` label, and 10 unbound active projects without the `plan` label
- **WHEN** `GET /api/plans?include_unbound=1` is requested
- **THEN** the response includes the bound project first followed by the 1 active unbound `plan`-labeled project
- **AND** `GetProjectGraph` is never invoked for the 10 unlabeled projects or the completed project

#### R4: Lightweight `GET /api/plans/discover` endpoint
The backend SHALL expose `GET /api/plans/discover` (registered before `/api/plans/{id}` in `app/backend/api/router.go`) accepting optional `?account=<org>` and `?q=<query>`. When Linear is unconfigured it SHALL return HTTP `200` with `{"configured": false, "projects": []}`. When configured, it SHALL read unfiltered cached projects via `ListProjectsAll` (or `ListProjects`), exclude terminal project states (`completed`, `canceled`, `cancelled`), filter by optional `account` and case-insensitive substring `q` (matching `name`, `slug_id`, or `org_slug`), join live workspace bindings (`bound_workspaces`), and return `{"configured": true, "projects": [...]}` where each row includes `slug_id`, `name`, `state`, `url`, `org_slug`, `org_name`, `updated_at`, `linked` (`HasLabel("plan")`), and `bound_workspaces`. It MUST make zero `GetProjectGraph` calls.

- **GIVEN** Linear is configured with 5 active projects (2 carrying `plan`, 1 bound to workspace `alpha`) and 1 completed project
- **WHEN** `GET /api/plans/discover?q=grid` is requested
- **THEN** it returns HTTP `200` with only non-terminal projects matching `"grid"` (annotated with `linked` and `bound_workspaces`) and makes zero `GetProjectGraph` requests

#### R5: `POST /api/plans/{id}/link`, `POST /api/plans/{id}/unlink`, and best-effort auto-label on `bind`
The backend SHALL expose `POST /api/plans/{id}/link` and `POST /api/plans/{id}/unlink` (Constitution IX: `POST` only), each accepting optional `?account=<org>` or a JSON body `{"account": "<org>"}` (capped at `maxPlanBodyBytes`, unknown fields rejected with `400`). Each route SHALL resolve the project and account, acquire the per-project lock (`"content:" + slug`), call `AddProjectLabel` (for `link`) or `RemoveProjectLabel` (for `unlink`) with `linear.PlanProjectLabel`, invalidate the resolved account's projects cache (`InvalidateProjects`), broadcast `event: plans` via `Server.PlanChanged(slug)`, and return HTTP `200` with `{"slug_id", "name", "org_slug", "org_name", "label": "plan", "linked": true|false, "changed": bool}`. Rate-limited responses MUST return HTTP `429` with `Retry-After` (never stale data); unknown projects return `404`; unconfigured Linear returns `503`. Additionally, `POST /api/plans/{id}/bind` (`handlePlanBind`) SHALL best-effort apply the `plan` project label via `AddProjectLabel` (logging a warning without failing the bind if label mutation fails).

- **GIVEN** an unlinked Linear project `abc123def456`
- **WHEN** `POST /api/plans/abc123def456/link` is called
- **THEN** the `plan` project label is added in Linear, the projects cache is invalidated, `event: plans` is broadcast, and HTTP `200` returns `{"slug_id": "abc123def456", ..., "label": "plan", "linked": true, "changed": true}`

- **GIVEN** `POST /api/plans/abc123def456/bind` succeeds in stamping `owner_host` and `@rk_srv_plan_project`, but the Linear token cannot create workspace project labels
- **WHEN** `handlePlanBind` runs best-effort auto-labeling
- **THEN** the bind still succeeds with HTTP `200` and logs a warning

### CLI & Skill Topic: `xk plan list [--all]`, `link`, `unlink`, `bind`, `init`

#### R6: `xk plan` CLI label filtering and link/unlink commands
`xk plan list [--account <org>] [--all] [--json]` SHALL default to listing projects that are locally bound to a live workspace OR carry the `plan` project label (using `ListProjectsByLabel` / `ListProjectsByLabelAll` and resolving any bound projects absent from the labeled set so bound plans are never hidden). Passing `--all` SHALL list all accessible Linear projects unfiltered. `planListRow` SHALL include `linked: bool` (`json:"linked"`), and human table output under `--all` SHALL include a `LINKED` column (`yes`/`-`). `xk plan link <project-id-or-url> [--account <org>] [--json]` and `xk plan unlink <project-id-or-url> [--account <org>] [--json]` SHALL follow the daemon-first pattern (`POST /api/plans/{id}/link` and `/unlink`) with direct Linear fallback when no daemon can accept the write (`errNoPlanDaemon`). `xk plan bind` direct Linear fallback SHALL also best-effort apply the `plan` label with a non-fatal stderr note on error. `docs/site/skill/plan.md` (and synced `app/backend/cmd/xk/skill/plan.md`) SHALL document the `plan` project label, `xk plan list [--all]`, `xk plan link`, and `xk plan unlink`, keeping `TestSkillTopicCommandsResolve` green.

- **GIVEN** a Linear org with 1 `plan`-labeled project, 1 bound unlabeled project, and 5 unrelated projects
- **WHEN** `xk plan list --json` is run vs `xk plan list --all --json`
- **THEN** `xk plan list --json` returns only the 2 HexoKit projects (bound + labeled), while `xk plan list --all --json` returns all 7 projects with `linked` set accurately

### Frontend UI & Command Palette: `LinkPlanDialog`, Sidebar Entry Points, and Flyout Unlink

#### R7: `LinkPlanDialog` picker, `PlansSection` `+` / empty state / flyout `Unlink plan`, and `Cmd+K` parity
`app/frontend/src/api/client.ts` SHALL expose `fetchDiscoverPlans`, `linkPlan`, and `unlinkPlan` with typed responses (`PlanDiscoverRow`, `PlanDiscoverResponse`, `PlanLinkResponse`). `PlanProvider` (`app/frontend/src/contexts/plan-context.tsx`) SHALL expose `openLinkPlanDialog` and mount a shared `<LinkPlanDialog />` (`app/frontend/src/components/plan/link-plan-dialog.tsx`) built on the shared `Dialog` component. Opening `LinkPlanDialog` SHALL fetch `GET /api/plans/discover`, display an autofocused search input (filtering by name, slug, or org slug with keyboard `ArrowUp`/`ArrowDown`/`Enter`/`Escape`), show org badges when multi-org, render already-linked rows with a `Linked` indicator, and on clicking/selecting an unlinked row call `POST /api/plans/{slug}/link` (passing `account: org_slug` when present), update that row's linked state in place, show a toast (`Linked <name>`), and stay on the current route without navigating. `PlansSection` (`app/frontend/src/components/sidebar/plans-section.tsx`) SHALL render a `+` button (`data-testid="sidebar-plans-link-btn"`, `aria-label="Link Linear project"`) in `headerRight` when `plansConfigured` is true (stopping propagation so the collapsible panel does not toggle), show `No linked plans` with a `Link plan…` button (`data-testid="sidebar-plans-empty-link-btn"`) in the empty state, and add an `Unlink plan` action (`data-testid="plan-flyout-unlink-action"`) on unbound (`!isBound`) plan flyout cards that calls `unlinkPlan`, shows a toast (`Unlinked <name>`), and closes the flyout. `buildPlanGlobalActions` (`app/frontend/src/lib/palette/plan.ts`) and `useGlobalPaletteActions` (`app/frontend/src/hooks/use-global-palette-actions.ts`) SHALL register `Plan: Link Linear project…` whenever `plansConfigured` is true (Constitution V).

- **GIVEN** Linear is configured and the user clicks `+` in the `PLANS` header (or selects `Plan: Link Linear project…` in `Cmd+K`, or clicks `Link plan…` in the empty state)
- **WHEN** the user filters for `"Alpha"` and selects the unlinked project
- **THEN** `POST /api/plans/{slug}/link` is called, the row updates to `Linked` with a toast, the user stays on the current route, and `event: plans` updates the sidebar `PLANS` list

- **GIVEN** an unbound plan row is shown in the sidebar `PLANS` section
- **WHEN** the user opens its flyout card and clicks `Unlink plan`
- **THEN** `POST /api/plans/{slug}/unlink` is called, a toast confirms unlinking, and the flyout closes

## Tasks

### Phase 1: Linear Client & Cache

- [x] T001 Extend `app/backend/internal/linear/types.go` and `app/backend/internal/linear/client.go` with `PlanProjectLabel`, `PlanProjectLabelColor`, `ProjectLabel`, `ProjectSummary.Labels`/`HasLabel`, `ListProjects` label selection, `ListProjectsByLabel`, `ListProjectLabels`, `EnsureProjectLabel`, `AddProjectLabel`, `RemoveProjectLabel`, and `EnsurePlanSchema` workspace `plan` label provisioning, with unit tests in `app/backend/internal/linear/client_test.go` <!-- R1 --> <!-- rework: deduplicate getProjectWithLabels and GetProject two-step slug-then-UUID lookup into a shared private helper -->
- [x] T002 Extend `app/backend/internal/linear/cache.go`, `app/backend/internal/linear/cached_client.go`, and `app/backend/internal/linear/router.go` with `LabeledProjectFetcher`, `HostCache.ListProjectsByLabel` (caching, singleflight, rate-limit stale fallback, `InvalidateProjects` clearing, `ListProjects` fallback), and `MultiHostCache.ListProjectsByLabelAll`, with unit tests in `app/backend/internal/linear/cache_test.go` and `app/backend/internal/linear/router_test.go` <!-- R2 --> <!-- rework: remove zero-call-sites CachedClient.ListProjects*/RouterClient.{ListProjectLabels,EnsureProjectLabel}; extract shared project-list cache helper in cache.go -->

### Phase 2: Backend HTTP API & CLI

- [x] T003 Update `app/backend/api/plans.go`, `app/backend/api/plans_view.go`, and `app/backend/api/router.go` to filter `appendUnboundPlanRows` through `ListProjectsByLabel`/`ListProjectsByLabelAll`, add `GET /api/plans/discover`, add `POST /api/plans/{id}/link` and `POST /api/plans/{id}/unlink`, and best-effort auto-label on `POST /api/plans/{id}/bind`, with comprehensive handler tests in `app/backend/api/plans_fake_test.go` and `app/backend/api/plans_test.go` <!-- R3, R4, R5 --> <!-- rework: update plans_execution_host_test.go sharedMultiPlanLinear/scopedLinearClient for PlanLinear after rebase; deduplicate decodePlanBodyStrictOptional; extract helper in handlePlanDiscover -->
- [x] T004 Update `app/backend/cmd/xk/plan.go` to filter `xk plan list` by bound + `plan` label with `--all` override and `linked` field, add `xk plan link` and `xk plan unlink` (daemon-first with direct Linear fallback), best-effort auto-label on CLI `bind` fallback, update `docs/site/skill/plan.md` + run `scripts/sync-skill.sh`, and add unit tests in `app/backend/cmd/xk/plan_test.go` <!-- R6 --> <!-- rework: extract bound-plan merging and table rendering helpers out of newPlanListCmd -->

### Phase 3: Frontend API Client, Dialog, Sidebar & Palette

- [x] T005 [P] Add `PlanDiscoverRow`, `PlanDiscoverResponse`, `PlanLinkResponse`, `fetchDiscoverPlans`, `linkPlan`, and `unlinkPlan` to `app/frontend/src/api/client.ts` with tests in `app/frontend/src/api/client.plans.test.ts` <!-- R7 -->
- [x] T006 Create `app/frontend/src/components/plan/link-plan-dialog.tsx` (modal search/keyboard picker calling `fetchDiscoverPlans` and `linkPlan`, staying on current route with toast and in-place linked state) with unit tests in `app/frontend/src/components/plan/link-plan-dialog.test.tsx` <!-- R7 --> <!-- rework: extract LinkPlanRow sub-component, remove unused inputRef, guard async load on unmount -->
- [x] T007 Wire `openLinkPlanDialog` and `<LinkPlanDialog />` into `app/frontend/src/contexts/plan-context.tsx`, update `app/frontend/src/components/sidebar/plans-section.tsx` (`+` header button, `No linked plans` + `Link plan…` empty state, unbound flyout `Unlink plan` action), and register `Plan: Link Linear project…` in `app/frontend/src/lib/palette/plan.ts` + `app/frontend/src/hooks/use-global-palette-actions.ts`, updating `plans-section.test.tsx` and `palette/plan.test.ts` <!-- R7 -->

### Phase 4: E2E & Demo Evidence

- [x] T008 Add Playwright e2e coverage in `app/frontend/tests/e2e/plans-link-filter.spec.ts` (with Constitution Test Intent Comments) verifying label-filtered sidebar `PLANS`, `Link Plan…` dialog via `+` and `Cmd+K` (desktop + mobile), and unbound flyout `Unlink plan`, plus demo specs (`app/frontend/tests/demo/plan-label-link.demo.ts` and `app/backend/tests/demo/plan-label-link.demo`) and run targeted backend/frontend/e2e verification via `just` recipes <!-- R3, R4, R5, R6, R7 -->

## Execution Order

- T001 blocks T002
- T002 blocks T003 and T004
- T005 is independent of T003–T004 and blocks T006 and T007
- T006 blocks T007
- T003, T004, T007 block T008

## Acceptance

### Functional Completeness

- [x] A-001 R1: `internal/linear` defines `PlanProjectLabel = "plan"`, populates `ProjectSummary.Labels` in `ListProjects`, implements server-side `ListProjectsByLabel`, implements `ListProjectLabels`/`EnsureProjectLabel`/`AddProjectLabel`/`RemoveProjectLabel` preserving existing labels, and provisions `plan` in `EnsurePlanSchema` — verified in `internal/linear/{types,client,client_test}.go`
- [x] A-002 R2: `HostCache.ListProjectsByLabel` and `MultiHostCache.ListProjectsByLabelAll` cache labeled project lists with singleflight, rate-limit stale fallback, `InvalidateProjects` invalidation, and `ListProjects` fallback for non-`LabeledProjectFetcher` stubs — verified in `internal/linear/{cache,router,cache_test,router_test}.go`
- [x] A-003 R3: `GET /api/plans?include_unbound=1` returns all locally bound plans first (even if unlabeled) followed only by active `plan`-labeled unbound projects, with zero `GetProjectGraph` calls on unlabeled projects — verified via `TestPlanListIncludeUnbound` in `just test-backend`
- [x] A-004 R4: `GET /api/plans/discover` returns active Linear projects with `linked` and `bound_workspaces`, supports `?account=` and `?q=`, returns `200` with `configured: false` when unconfigured, and makes zero `GetProjectGraph` calls — verified via `TestPlanDiscover` in `just test-backend`
- [x] A-005 R5: `POST /api/plans/{id}/link` and `POST /api/plans/{id}/unlink` add/remove the `plan` label, invalidate the projects cache, broadcast `event: plans`, return structured JSON, and `POST /api/plans/{id}/bind` best-effort auto-applies `plan` — verified via `TestPlanLinkAndUnlink` and `TestPlanBind_BestEffortAutoLabel` in `just test-backend`
- [x] A-006 R6: `xk plan list` filters to bound + `plan`-labeled projects by default, `--all` shows all accessible projects with `linked` indicator, `xk plan link`/`unlink` work daemon-first with direct Linear fallback, and `docs/site/skill/plan.md` + `app/backend/cmd/xk/skill/plan.md` are synced and pass `TestSkillTopicCommandsResolve` — verified in `cmd/xk/{plan,plan_test}.go` and synced skill docs
- [x] A-007 R7: `LinkPlanDialog` opens from sidebar `PLANS` header `+`, empty-state `Link plan…`, and `Cmd+K` `Plan: Link Linear project…`, filters projects, links in place without navigating, and unbound plan flyouts expose `Unlink plan` — verified via `just test-frontend` and `just test-e2e plans-link-filter`

### Behavioral Correctness

- [x] A-008 R1: `AddProjectLabel` and `RemoveProjectLabel` preserve all unrelated existing project labels on `projectUpdate` and no-op (`changed: false`) when already in the target state — verified by `TestClient_ProjectLabels_AddRemovePreserveExisting`
- [x] A-009 R3: Bound plans lacking the `plan` label remain visible in `GET /api/plans?include_unbound=1` and `xk plan list`, and terminal (`completed`/`canceled`) `plan`-labeled projects stay excluded from unbound discovery — verified via `TestPlanListIncludeUnbound` and `TestPlanList_LabelFilteringAndAllFlag`
- [x] A-010 R5: `POST /api/plans/{id}/bind` succeeds even when best-effort `AddProjectLabel` returns an error (non-fatal warning logged) — verified via `TestPlanBind_BestEffortAutoLabel`

### Scenario Coverage

- [x] A-011 R1, R2: Go unit tests in `app/backend/internal/linear/` cover `ListProjectsByLabel`, label preservation on add/remove, `EnsurePlanSchema` `plan` label creation, `HostCache` caching/invalidation/fallback, and `MultiHostCache` multi-org fan-out + degradation — verified via `just test-backend`
- [x] A-012 R3, R4, R5: Go API tests in `app/backend/api/plans_test.go` verify zero `GetProjectGraph` calls on unlabeled projects, `/api/plans/discover` filtering and unconfigured `200`, `/link` and `/unlink` mutations + `429`/`404`/`503` handling, and best-effort bind auto-labeling — verified via `just test-backend -count=1 -run 'TestPlan|TestLinear' ./api/...`
- [x] A-013 R6: Go CLI tests in `app/backend/cmd/xk/plan_test.go` verify `xk plan list` vs `--all`, `xk plan link`/`unlink`, and `TestSkillTopicCommandsResolve` — verified via `just test-backend`
- [x] A-014 R7: Frontend unit tests (`client.plans.test.ts`, `link-plan-dialog.test.tsx`, `plans-section.test.tsx`, `palette/plan.test.ts`) and Playwright e2e (`plans-link-filter.spec.ts`) verify discovery, linking without navigation, unlinking from flyout, and `Cmd+K` entry — verified via `just test-frontend` and `just test-e2e plans-link-filter`

### Edge Cases & Error Handling

- [x] A-015 R5: `POST /api/plans/{id}/link` and `/unlink` return HTTP `429` with `Retry-After` when Linear is rate-limited, `400` on invalid `{id}` or unknown JSON fields, `404` on unknown project, and `503` when Linear auth is absent — verified via `TestPlanLinkAndUnlink`
- [x] A-016 R7: Clicking `+` in `PlansSection` header does not toggle collapse of the `PLANS` `CollapsiblePanel`, and `LinkPlanDialog` handles loading, empty, and API error states cleanly on both desktop and mobile viewports — verified via unit tests and `just test-e2e plans-link-filter`

### Code Quality

- [x] A-017 Pattern consistency: New Go and TypeScript code follows surrounding naming, error handling, locking (`"content:" + slug`), and shared UI component (`Dialog`, `CardActionRow`, `Control`) conventions — verified across touched files
- [x] A-018 No unnecessary duplication: Existing Linear account router, `HostCache` invalidation, `planBindings`, and `Dialog` primitives are reused without duplicating helper logic — verified after rework (consolidated `lookupProject`, `getOrFetchProjectList`, `decodePlanBodyStrict`, `listCachedProjects`, removed unused wrapper methods)
- [x] A-019 Constitution IX & V compliance: Mutating HTTP routes use `POST` exclusively; every new UI action (`Link Linear project…`) is registered in `Cmd+K` — verified in `api/router.go`, `lib/palette/plan.ts`, and `use-global-palette-actions.ts`
- [x] A-020 Test Intent Comments & Fast Feedback: Playwright e2e spec carries required file-header and per-`test()` JSDoc intent comments (`Proves:` / `Steps:`), and all verification runs through `just` recipes — verified in `plans-link-filter.spec.ts` and `plan-label-link.demo.ts`

### Security

- [x] A-021 R1, R4, R5: All GraphQL variables (`$label`, `$id`, `$input`) are parameterized (never interpolated into query strings), request bodies are capped at `maxPlanBodyBytes`, `{id}`/`account` inputs pass `validate` guards, and no Linear secrets leak into responses or logs — verified in `internal/linear/client.go` and `api/plans*.go`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/backend/internal/linear/router.go:47,1005-1007` (`RouterClient.EnsureTeamSchema` / `RoutedAccountClient.EnsureTeamSchema`) — `xk plan init` (`app/backend/cmd/xk/plan.go:767`) switched to `EnsurePlanSchema`, leaving `EnsureTeamSchema` with zero callers through `RouterClient`

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Default workspace `plan` project label color is `#22c55e` (HexoKit green) when created by `EnsureProjectLabel` | Purely visual default on creation; existing labels in Linear keep whatever color the user chose | S:85 R:95 A:95 D:90 |
| 2 | Certain | `GET /api/plans/discover` filters cached `ListProjects` in memory for `?q=` rather than issuing uncached search GraphQL calls per keystroke | Preserves Linear rate-limit rationing while keeping picker typing instant | S:85 R:90 A:95 D:90 |
| 3 | Confident | `POST /api/plans/{id}/link` and `/unlink` share the existing `"content:" + slug` per-project lock in `api/plans.go` | Serializes concurrent project mutations (bind/policy/link/unlink) on the same project with zero new lock namespaces | S:80 R:90 A:90 D:90 |
| 4 | Confident | Already-linked projects in `LinkPlanDialog` render a non-interactive `Linked ✓` indicator (unlinking happens from the sidebar flyout card or `xk plan unlink`) | Prevents accidental unlinking while browsing the link picker; matches "2. Just link it" and "3. Unlink on flyout" | S:80 R:90 A:85 D:85 |
| 5 | Confident | `xk plan list` (without `--all`) includes bound plans even if they are not in `ListProjectsByLabel` by merging `collectWorkspaceBindings` | Ensures CLI `xk plan list` matches `GET /api/plans?include_unbound=1` invariant that bound plans never vanish | S:85 R:90 A:90 D:85 |

5 assumptions (2 certain, 3 confident, 0 tentative).
