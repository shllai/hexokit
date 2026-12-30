# Intake: Plans Filter System (Lead, Host, Org) and Tokenized Link Plan Search

**Change**: 261230-rimb-plan-filters-lead-host-search
**Created**: 2026-12-30

## Origin

> "Merged. Qn: Why can I not see the Grid Discussion backlog project (rebase/reset to latest). Also - we need a filter by developer(s) / owner - because today we end up seeing plans from all developers. Also think about filtering plans by hostname. We prbably need a proper filters system. Can you show me a mock design for this?"
> Interactive design study presented via `xk present` (`/tmp/plan-filters-design-studies.html`), followed by locked decisions:
> "1. A+C 2. default to Mine 3. Lead only 4. obey active filters"
> "proceed"

Conversational design session via `/fab-discuss` (with live HTML mock review) → `/fab-proceed`.

**Decisions locked in conversation:**
1. **UI Layout — A+C combined**: Always-visible slim preset bar under the `PLANS` header (`All` · `Mine` · `This host`) paired with a `▽` (`FilterIcon`) header button opening a structured multi-facet Filter Popover (Lead, Host, Org, Needs You) AND a removable active-filter chip strip for any extra facets beyond the preset bar (`shown/total` count in the header when filtered).
2. **First-visit default — `Mine`**: When no persisted filter exists in `localStorage`, default to `{ leads: ["$me"], hosts: [], orgs: [], needsYouOnly: false }` so users see their own plans first instead of all teammates' plans across shared orgs.
3. **Developer match semantics — Lead only**: Match strictly on Linear `Project.lead` (`id`, `name`, `displayName`, `email`), NOT `Project.members`. Projects with no lead map to `Unassigned`.
4. **Bound plans — Strictly obey active filters**: Locally bound plans obey the active filters just like unbound plans; when plans are hidden, the header count shows `shown/total` and the filtered empty state offers a 1-click `Show all` reset.
5. **`Link Plan…` discovery fixes**: Switch both backend `GET /api/plans/discover?q=` and frontend `LinkPlanDialog` search from single-substring matching to whitespace-tokenized AND matching (fixing `"grid discussion"` failing to match `"Grid · Discussion backlog"` due to the middle dot `·`), add `orderBy: updatedAt` to Linear `ListProjects` / `ListProjectsByLabel` so orgs with >50 projects don't cut off recently updated projects, and add quick `Mine` + org filter chips and lead subtitle inside `LinkPlanDialog`.

## Why

1. **Multi-developer noise in shared Linear orgs**: After PR #1586 introduced `plan` project-label filtering, any developer in a shared org (such as `noon-design`) who labels their project `plan` appears in every teammate's `PLANS` sidebar. Users need to filter by developer/lead (defaulting to their own plans via `Mine`) while still being able to inspect teammates' plans on demand.
2. **Multi-host plan fleets**: Users run HexoKit across multiple hosts (`aws-01`, `aws-02`, `mac-mini`) with whole-plan `owner_host` ownership (PR #1585). Filtering by hostname — including a dynamic `This host` (`$self`) filter that follows whichever host is currently active — keeps each host's sidebar focused on the plans executing there.
3. **Broken multi-word discovery search & project ordering**: `Grid · Discussion backlog` was returned by `GET /api/plans/discover`, yet typing `"grid discussion"` returned 0 results because `LinkPlanDialog` (and backend `?q=`) checked a single literal substring instead of whitespace tokens. Additionally, `Client.ListProjects` queried `projects(first: 50)` without `orderBy: updatedAt`, risking truncation of newer projects in orgs exceeding 50 projects.

## What Changes

### 1. Linear Client & Viewer Resolution (`app/backend/internal/linear/`)
- Add `ProjectLead` struct (`types.go`):
  ```go
  type ProjectLead struct {
      ID          string `json:"id"`
      Name        string `json:"name"`
      DisplayName string `json:"display_name,omitempty"`
      Email       string `json:"email,omitempty"`
  }
  ```
- Add `Lead *ProjectLead` (`json:"lead,omitempty"`) to both `ProjectSummary` and `Project` (`types.go`).
- Update `rawProjectSummary` and `rawProject` (`client.go`) to select `lead { id name displayName email }` inside `ListProjects`, `ListProjectsByLabel`, and `getProjectByRef` (`GetProject` / `GetProjectGraph`) — **zero extra Linear API calls**.
- Update `Client.ListProjects` and `Client.ListProjectsByLabel` (`client.go`) to include `orderBy: updatedAt` in the GraphQL `projects(...)` arguments (`projects(first: 50, orderBy: updatedAt)` and `projects(first: 50, orderBy: updatedAt, filter: ...)`), ensuring the 50 most-recently-updated projects are always returned in large orgs.
- Provide viewer identity resolution for every connected account so `is_me` works across multi-account OAuth/API-key entries (`AccountStore` `viewer_id`/`viewer_email`) AND legacy `LINEAR_API_KEY` env / `linear-key` / `linear-oauth.json` modes (lazy one-time cached `Client.Viewer(ctx)` per partition on `HostCache` / `MultiHostCache` only when stored `viewer_id` is absent).

### 2. Backend HTTP API (`app/backend/api/plans_view.go`, `plans.go`)
- Define `planLeadView`:
  ```go
  type planLeadView struct {
      ID          string `json:"id"`
      Name        string `json:"name"`
      DisplayName string `json:"display_name,omitempty"`
      Email       string `json:"email,omitempty"`
      IsMe        bool   `json:"is_me,omitempty"`
  }
  ```
  `IsMe` is true when `lead.ID != "" && viewer.ID != "" && lead.ID == viewer.ID` (falling back to case-insensitive email match when `viewer.ID` is empty and both emails are non-empty).
- Extend `planList` (`GET /api/plans`) with:
  - `LocalHost string` (`json:"local_host,omitempty"`) — normalized short local host name (`resolveLocalHostName`).
  - `KnownHosts []string` (`json:"known_hosts,omitempty"`) — deduplicated sorted list of local host + peer hosts from `hosts.yaml` (so the Host filter popover knows available hosts).
- Extend `planRow` (`GET /api/plans`) with:
  - `Lead *planLeadView` (`json:"lead,omitempty"`) — populated from `g.Project.Lead` (or `proj.Lead` fallback on unbound rows if graph fetch errored).
  - `OwnerHost string` (`json:"owner_host,omitempty"`) — populated from `g.Project.Policy.OwnerHost`.
- Extend `planProjectView` (`GET /api/plans/{id}`) and `planDiscoverRow` (`GET /api/plans/discover`) with `Lead *planLeadView` (`json:"lead,omitempty"`).
- Update `handlePlanDiscover` (`GET /api/plans/discover?q=...`) to use **whitespace-tokenized AND matching** across `name`, `slug_id`, `org_slug`, `org_name`, and `lead` (`name`/`display_name`/`email`), so `?q=grid+discussion` matches `"Grid · Discussion backlog"`.

### 3. CLI & Skill Topic (`app/backend/cmd/xk/plan.go`, `docs/site/skill/plan.md`)
- Extend `xk plan list` with:
  - `--mine` — filter to projects whose `Lead` matches the account's authenticated Linear viewer.
  - `--lead <value>` — case-insensitive substring filter against `Lead.Name` / `DisplayName` / `Email` (accepting `"unassigned"` or `"none"` to match projects with no lead).
  - `--host <value>` — filter by `owner_host` / local workspace binding (`"self"` resolves to local host name; `"unassigned"` / `"none"` matches plans without an owner host or local binding). Uses daemon `GET /api/plans?include_unbound=1` when reachable, or resolves `Project.Policy.OwnerHost` directly for the filtered project set when offline.
- Include `lead` (`*linear.ProjectLead`) and `owner_host` (when resolved) in `planListRow` JSON and render a `LEAD` column in human table output when any listed project carries a lead.
- Update `docs/site/skill/plan.md` and sync `app/backend/cmd/xk/skill/plan.md` via `scripts/sync-skill.sh`; verify `TestSkillTopicCommandsResolve` passes.

### 4. Frontend Plans Filter System & `LinkPlanDialog` (`app/frontend/src/`)
- **API client types (`app/frontend/src/api/client.ts`)**:
  - Add `PlanLead` (`{ id, name, display_name?, email?, is_me? }`), `lead?: PlanLead` and `owner_host?: string` on `PlanRow`, `local_host?: string` and `known_hosts?: string[]` on `PlanListResponse`, `lead?: PlanLead` on `PlanProject` and `PlanDiscoverRow`.
- **Pure filter module (`app/frontend/src/lib/plan-filters.ts` + `plan-filters.test.ts`)**:
  - Special tokens: `PLAN_FILTER_ME = "$me"`, `PLAN_FILTER_SELF_HOST = "$self"`, `PLAN_FILTER_UNASSIGNED = "$unassigned"`.
  - `PlanFilterState`: `{ leads: string[]; hosts: string[]; orgs: string[]; needsYouOnly: boolean }`.
  - Default first-visit state: `DEFAULT_PLAN_FILTER = { leads: ["$me"], hosts: [], orgs: [], needsYouOnly: false }`.
  - Persistence in `localStorage` under `hexokit-plan-filters-v1` (safe parse/validate; explicit `All` persists empty arrays so reloading preserves `All`).
  - `filterPlans(plans, filter, localHost)`: Lead-only matching (OR within each axis, AND across axes); effective host is `plan.owner_host || (plan.workspaces.length > 0 ? localHost : "")`; `$self` matches `effHost === localHost || plan.workspaces.length > 0`; **all plans (including locally bound plans) strictly obey active filters**.
  - `derivePlanFilterFacets(plans, localHost, knownHosts)`: derives Lead options (`Me`, distinct leads sorted alphabetically, `Unassigned`), Host options (`<localHost> (this host)`, distinct hosts from plans + `knownHosts`, `Unassigned`), and Org options (when >1 org) with counts.
  - `matchesSearchTokens(query, fields)`: whitespace-tokenized case-insensitive AND matcher shared with `LinkPlanDialog`.
- **Shared state (`app/frontend/src/contexts/plan-context.tsx`)**:
  - Hold `planFilter`, `setPlanFilter`, `resetPlanFilter`, `filteredPlans`, `localHost`, `knownHosts`, `filterPopoverOpen`, `setFilterPopoverOpen` in `PlanProvider`.
- **Sidebar `PlansSection` (`app/frontend/src/components/sidebar/plans-section.tsx`) & `PlanFilterPopover` (`app/frontend/src/components/sidebar/plan-filter-popover.tsx`)**:
  - **Header**: Add `FilterIcon` button (`data-testid="sidebar-plans-filter-btn"`, `aria-label="Filter plans"`, `aria-expanded`) with an active dot indicator when any extra facet (beyond `$me`/`$self`) is active; keep `+` Link button; show `Needs You` count over `filteredPlans`; show `shown/total` count (`data-testid="sidebar-plans-count"`) when any filter is active, or `total` when unfiltered.
  - **A+C Preset Bar (`data-testid="sidebar-plans-preset-bar"`)**: Always-visible slim 1-row bar directly beneath the `PLANS` header (when `plansConfigured && plans.length > 0`) with `[All]` · `[Mine]` · `[■ <localHost || "This host">]`.
  - **Active Extra-Filter Chip Strip (`data-testid="sidebar-plans-active-chips"`)**: Rendered beneath the preset bar only when extra facets beyond `$me`/`$self` are active (other leads, other hosts, `Unassigned`, orgs, `Needs You`), with 1-click `×` removal per chip and a `Clear` link.
  - **Filter Popover (`PlanFilterPopover`)**: Anchored via `useAnchoredPopoverPos` (viewport-clamped for desktop & mobile, closes on `Escape` and outside click), with multi-select checkbox rows for **Lead (Developer)**, **Host (`owner_host`)** (using host color swatches from `ShellHostsContext` when available), **Org** (when multi-org), **Needs You**, and a `Show all` reset action.
  - **Filtered empty state**: When `plans.length > 0 && filteredPlans.length === 0`, render `No plans match current filters ({N} hidden)` with 1-click `Show all` (`data-testid="sidebar-plans-clear-filters"`) and `Filters…` buttons.
  - **Flyout metadata**: Include `lead: <name>` and `host: <owner_host>` in `PlanCardContent` facts when present.
- **Upgraded `LinkPlanDialog` (`app/frontend/src/components/plan/link-plan-dialog.tsx`)**:
  - Use `matchesSearchTokens` across `name`, `slug_id`, `org_slug`, `org_name`, and `lead` (`name`/`display_name`/`email`).
  - Add compact quick-filter chips beside/under the search input: `Mine` (Lead = me) + org chips (when multi-org), and display `lead: <name>` in each row's subtitle when present.
- **Command Palette (`app/frontend/src/lib/palette/plan.ts` + `use-global-palette-actions.ts`, Constitution V parity)**:
  - Register `Plan: Filter plans…`, `Plan: Filter to my plans`, `Plan: Filter to this host`, and `Plan: Clear plan filters` when `plansConfigured` is true.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document `Project.Lead`, `orderBy: updatedAt` on `ListProjects`/`ListProjectsByLabel`, cached viewer identity resolution for `is_me`, `lead`/`owner_host`/`local_host`/`known_hosts` on `/api/plans` and `/api/plans/discover`, whitespace-tokenized `?q=` matching, and `xk plan list --mine|--lead|--host`.
- `hexokit/api-and-sockets`: (modify) Update `/api/plans`, `/api/plans/{id}`, and `/api/plans/discover` response shapes (`lead`, `owner_host`, `local_host`, `known_hosts`, tokenized `q`).
- `hexokit/ui/sidebar`: (modify) Document the `PLANS` A+C filter system (preset bar, `▽` Filter Popover, extra-filter chip strip, default `Mine` Lead-only semantics, strict filter obedience, `shown/total` count, filtered empty state, flyout `lead`/`host` facts) and `LinkPlanDialog` tokenized search + quick filters.
- `hexokit/ui/keyboard-and-palette`: (modify) Document the `Plan: Filter plans…`, `Plan: Filter to my plans`, `Plan: Filter to this host`, and `Plan: Clear plan filters` command palette entries.

## Impact

- **Backend**: `app/backend/internal/linear/` (`types.go`, `client.go`, `cache.go`, `router.go` + unit tests), `app/backend/api/` (`plans.go`, `plans_view.go`, `plans_execution_host.go` + `plans_fake_test.go`, `plans_test.go`, `plans_execution_host_test.go`), `app/backend/cmd/xk/plan.go` (+ `plan_test.go`).
- **Frontend**: `app/frontend/src/api/client.ts` (+ `client.plans.test.ts`), new `app/frontend/src/lib/plan-filters.ts` (+ `plan-filters.test.ts`), `app/frontend/src/contexts/plan-context.tsx`, new `app/frontend/src/components/sidebar/plan-filter-popover.tsx` (+ test), `app/frontend/src/components/sidebar/plans-section.tsx` (+ `plans-section.test.tsx`), `app/frontend/src/components/plan/link-plan-dialog.tsx` (+ `link-plan-dialog.test.tsx`), `app/frontend/src/lib/palette/plan.ts` (+ test) and `app/frontend/src/hooks/use-global-palette-actions.ts`, plus Playwright e2e & `just demo` specs for PR evidence.
- **Docs/Skills**: `docs/site/skill/plan.md`, `app/backend/cmd/xk/skill/plan.md` (synced via `scripts/sync-skill.sh`), plus memory files listed above.

## Open Questions

None — all four design choices (A+C layout, default `Mine`, Lead-only, strict filter obedience) were explicitly confirmed by the user.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use combined A+C filter UI: always-on preset bar (`All` · `Mine` · `This host`) + header `▽` Filter Popover + removable extra-filter chip strip | Discussed — user chose "1. A+C" after reviewing the interactive HTML design mock | S:95 R:90 A:95 D:95 |
| 2 | Certain | Default first-visit plan filter to `Mine` (`leads: ["$me"]`), persisted in `localStorage` (`hexokit-plan-filters-v1`) so explicit `All` or custom selections stick across reloads | Discussed — user chose "2. default to Mine" | S:95 R:95 A:95 D:95 |
| 3 | Certain | Match developers strictly by Linear `Project.lead` (Lead only, no `members` matching); plans without a lead map to `Unassigned` | Discussed — user chose "3. Lead only" | S:95 R:90 A:95 D:95 |
| 4 | Certain | All plans — including locally bound plans on this host — strictly obey active filters, with `shown/total` count and a 1-click `Show all` filtered empty state | Discussed — user chose "4. obey active filters" | S:95 R:95 A:95 D:95 |
| 5 | Certain | Fix `Grid · Discussion backlog` discovery by switching both backend `?q=` and frontend `LinkPlanDialog` search to whitespace-tokenized AND matching, and add `orderBy: updatedAt` to Linear `ListProjects` / `ListProjectsByLabel` | Diagnosed directly from live Linear response (`"Grid · Discussion backlog"` middle dot broke single-substring `.includes(q)`) | S:95 R:95 A:95 D:95 |
| 6 | Confident | Stamp `is_me` server-side on `planLeadView` using `AccountStore`'s persisted `viewer_id`/`viewer_email`, with a lazy cached `Client.Viewer(ctx)` fallback on `HostCache` for legacy env/file keys | Works uniformly across OAuth, API key, and `LINEAR_API_KEY` env auth with zero extra calls for stored accounts | S:80 R:90 A:90 D:90 |
| 7 | Confident | Expose `local_host` and `known_hosts` on `GET /api/plans` and resolve `$self` dynamically against `local_host` (matching `owner_host == local_host` OR `workspaces.length > 0`) | Dynamic `$self` follows host switches cleanly and matches PR #1585's execution-host identity | S:85 R:90 A:90 D:85 |
| 8 | Confident | Add `--mine`, `--lead`, and `--host` flags to `xk plan list` for CLI parity alongside `Cmd+K` filter actions for Constitution V parity | Keeps CLI, sidebar, and command palette consistent on the exact same Lead/Host filter model | S:80 R:90 A:85 D:85 |

8 assumptions (5 certain, 3 confident, 0 tentative, 0 unresolved).
