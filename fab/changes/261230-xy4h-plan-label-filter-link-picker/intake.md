# Intake: Filter Linear Plans by `plan` Project Label and Add Link Plan Picker

**Change**: 261230-xy4h-plan-label-filter-link-picker
**Created**: 2026-12-30

## Origin

> Screenshot showing 37 projects listed under sidebar `PLANS` (3 bound `shllai` HexoKit plans + 34 unrelated `noon-design` and `shllai` Linear projects).
> "See how many projects are being listed from Linear. We need some sort of filtering to show only hexokit linked projects. Some tag maybe. Any ideas?"
> Follow-up decisions:
> "Not Policy based (uses content). Project label + Link Plan ... .The hybrid approach seems like the right answer"
> "1. Label - lets use "plan" instead of hexokit. 2. Just link it. 3. yes. proceed."

Conversational design session via `/fab-discuss` → `/fab-proceed`.

**Decisions locked in conversation:**
- **Explicit Linear Project Label (`plan`)** — workspace-scoped Linear Project Label matched case-insensitively (`linear.PlanProjectLabel = "plan"`). Do NOT use `Project.content` `## Policy` detection (explicitly rejected by user).
- **Hybrid discovery + adoption flow** — sidebar `PLANS` and `GET /api/plans?include_unbound=1` show locally bound plans (always, regardless of label) plus non-terminal unbound Linear projects carrying the `plan` project label. A `Link Plan…` UI picker (`+` button in `PLANS` header, empty-state button, and `Cmd+K` `Plan: Link Linear project…`) lets the user browse all active Linear projects on demand (without hydrating graphs) and attach the `plan` label.
- **Link behavior** — clicking a project in `Link Plan…` just links it (attaches the `plan` project label in Linear, updates the sidebar via `event: plans`, stays on current route without navigating to `/plan/$id`).
- **Unlink action** — unbound plan flyout cards include an `Unlink plan` action that removes the `plan` project label in Linear so users can hide an unbound project without opening Linear.

## Why

1. **Sidebar noise across multi-org Linear setups**: `GET /api/plans?include_unbound=1` currently fetches up to 50 active Linear projects per connected organization (`ListProjects` / `ListProjectsAll`) and returns every non-terminal project. With multiple connected orgs (e.g. `shllai` and `noon-design`), dozens of ordinary company projects (`Jan Launch | ...`, `GCP -> AWS Migration`, `Discussion backlog`) flood the sidebar `PLANS` section, burying the 2–3 real HexoKit plans.
2. **Severe Linear API rate-limit waste**: `appendUnboundPlanRows` (`app/backend/api/plans_view.go`) currently calls `buildUnboundPlanRow` → `GetProjectGraph` concurrently for every single unbound Linear project returned by `ListProjects`. Hydrating 34 unrelated projects burns Linear GraphQL rate-limit quota and slows down plan discovery.
3. **Why a Linear Project Label + `Link Plan…` over alternatives**:
   - Compared to `## Policy` content detection (rejected): a Project Label is native, visible, and toggleable in Linear's own UI, allows server-side GraphQL filtering (`projects(filter: { labels: { some: { name: { eqIgnoreCase: "plan" } } } })`) so even orgs with >50 projects find all linked plans without fetching markdown bodies, and provides clean non-destructive opt-out (unlinking never deletes `Project.content`).
   - Compared to local `config.yaml` allowlists (rejected): Linear remains the durable source of truth across all hosts and teammates (Constitution II).
   - Compared to bound-only sidebar (rejected): users still see unbound HexoKit plans drafted in Linear or running on other hosts, while the `Link Plan…` picker provides zero-friction adoption of any untagged Linear project directly from HexoKit.

## What Changes

### 1. Linear Client & Cache (`app/backend/internal/linear/`)
- Define constant `PlanProjectLabel = "plan"` (and default label color, e.g. `#22c55e`, used when creating the workspace project label).
- Extend `ProjectSummary` (`types.go`) with `Labels []string` (`json:"labels,omitempty"`) and add helper `HasLabel(name string) bool` (case-insensitive match).
- Update `Client.ListProjects(ctx)` (`client.go`) to select `labels(first: 20) { nodes { name } }` on each project node and populate `ProjectSummary.Labels`.
- Add `Client.ListProjectsByLabel(ctx, label string) ([]ProjectSummary, error)` using server-side GraphQL filtering:
  ```graphql
  query($label: String!) {
    projects(first: 50, filter: { labels: { some: { name: { eqIgnoreCase: $label } } } }) {
      nodes { id name slugId state status { id name type } url updatedAt labels(first: 20) { nodes { name } } }
    }
  }
  ```
  Returns matching projects sorted by `UpdatedAt` descending (works even in orgs with >50 total projects).
- Add project label read/write methods on `Client`:
  - `ListProjectLabels(ctx) ([]ProjectLabel, error)` — queries `projectLabels(first: 100) { nodes { id name } }`.
  - `EnsureProjectLabel(ctx, name, color string) (ProjectLabel, bool, error)` — returns existing workspace project label (case-insensitive match) or creates one via `projectLabelCreate(input: { name, color })`.
  - `AddProjectLabel(ctx, projectIDOrSlug, labelName, color string) (Project, bool, error)` — resolves the project (including its current `labels(first: 50) { nodes { id name } }`); if `labelName` is already present (case-insensitive), returns `(proj, false, nil)`; otherwise calls `EnsureProjectLabel`, merges the new label ID onto the project's existing label IDs (NEVER clobbering existing labels), and updates via `projectUpdate(id: $id, input: { labelIds: $labelIds })`.
  - `RemoveProjectLabel(ctx, projectIDOrSlug, labelName string) (Project, bool, error)` — resolves the project and its current labels; if `labelName` is absent, returns `(proj, false, nil)`; otherwise strips matching label ID(s) while preserving all other labels and updates via `projectUpdate(id: $id, input: { labelIds: $labelIds })`.
- Extend `EnsurePlanSchema` (`xk plan init`) to also ensure the workspace-level `plan` project label exists (reporting `"project:plan"` in `CreatedLabels` / `ExistedLabels`).
- Extend `HostCache` (`cache.go`) and `MultiHostCache` (`router.go`):
  - Define optional interface `LabeledProjectFetcher` (`ListProjectsByLabel(ctx, label) ([]ProjectSummary, error)`) implemented by `*Client`, `partitionFetcher`, and `planFetcher`.
  - Add `HostCache.ListProjectsByLabel(ctx, label string)` with TTL caching (`defaultProjectsTTL = 30s`), singleflight deduplication, rate-limit pause / stale-while-error fallback, and invalidation on `InvalidateProjects()`. When the underlying `GraphFetcher` does not implement `LabeledProjectFetcher` (e.g., minimal test stubs), fall back to filtering `HostCache.ListProjects(ctx)` by `ProjectSummary.HasLabel(label)`.
  - Add `MultiHostCache.ListProjectsByLabelAll(ctx, label string) (ListProjectsAllResult, error)` fanning out concurrently across all connected accounts with graceful per-account degradation and `slugToOrg` index population.

### 2. Backend HTTP API (`app/backend/api/plans.go`, `plans_view.go`, `routes.go`)
All mutating routes use `POST` per Constitution IX.
- **`GET /api/plans?include_unbound=1`** (`handlePlanList` / `appendUnboundPlanRows`):
  - Locally bound plans (`@rk_srv_plan_project`) continue to be listed first, ALWAYS included even if untagged in Linear.
  - Unbound discovery calls `ListProjectsByLabelAll(ctx, linear.PlanProjectLabel)` (or `planCache().ListProjectsByLabel(ctx, linear.PlanProjectLabel)` in single-account mode) instead of unfiltered `ListProjects`.
  - Terminal project states (`completed`, `canceled`, `cancelled`) and bound aliases remain excluded.
  - Unrelated Linear projects are never passed to `buildUnboundPlanRow` / `GetProjectGraph`.
- **`GET /api/plans/discover`** (new lightweight route, optional `?account=<org>&q=<query>`):
  - Returns `{ configured: bool, projects: []planDiscoverRow }` (HTTP `200` with `configured: false, projects: []` when Linear is unconfigured).
  - Fetches cached unfiltered projects via `ListProjectsAll` (or single-account `ListProjects`) — **zero `GetProjectGraph` calls**.
  - Excludes terminal project states (`completed`, `canceled`, `cancelled`).
  - Filters by optional `account` (`org_slug`) and optional case-insensitive substring `q` matching `name`, `slug_id`, or `org_slug`.
  - Joins live tmux workspace bindings (`planBindings`) so each `planDiscoverRow` reports:
    `{ slug_id, name, state, url, org_slug?, org_name?, updated_at, linked: bool, bound_workspaces?: []string }`
    where `linked` is `p.HasLabel(linear.PlanProjectLabel)`.
- **`POST /api/plans/{id}/link`** (new route, optional `?account=<org>` or JSON `{"account": "<org>"}`):
  - Resolves project + account, acquires per-project lock `"project:" + slug` (or `"content:" + slug`), calls `AddProjectLabel(ctx, slug, linear.PlanProjectLabel, linear.PlanProjectLabelColor)`.
  - Invalidates the account's projects cache (`InvalidateProjects`), broadcasts `event: plans` via `Server.PlanChanged(slug)`, and returns HTTP `200`:
    `{ slug_id, name, org_slug?, org_name?, label: "plan", linked: true, changed: bool }`.
  - Returns `400` on invalid id/account, `404` on unknown project, `429` with `Retry-After` when Linear is rate-limited, `502` on Linear error, `503` when unconfigured.
- **`POST /api/plans/{id}/unlink`** (new route, optional `?account=<org>` or JSON `{"account": "<org>"}`):
  - Same resolution, locking, cache invalidation, and `event: plans` broadcast; calls `RemoveProjectLabel(ctx, slug, linear.PlanProjectLabel)` and returns HTTP `200`:
    `{ slug_id, name, org_slug?, org_name?, label: "plan", linked: false, changed: bool }`.
- **`POST /api/plans/{id}/bind`** (`handlePlanBind`):
  - After validating and stamping `owner_host` / binding `@rk_srv_plan_project`, best-effort calls `AddProjectLabel(..., linear.PlanProjectLabel, ...)` so newly bound plans are automatically tagged in Linear. If labeling fails (e.g. token lacks project-label permission), log a warning and still succeed the bind.

### 3. CLI (`app/backend/cmd/xk/plan.go`)
- **`xk plan list [--account <org>] [--all] [--json]`**:
  - Default (without `--all`): lists projects that are **either** locally bound to a live workspace **or** carry the `plan` project label (using `ListProjectsByLabel` / `ListProjectsByLabelAll` plus resolving any bound projects not in the labeled set so bound plans are never hidden).
  - `--all`: lists all accessible Linear projects across connected orgs (preserving the previous unfiltered listing).
  - `planListRow` includes `linked: bool` (`json:"linked"`); human table output notes `LINKED` when `--all` is passed (or shows linked status cleanly).
- **`xk plan link <project-id-or-url> [--account <org>] [--json]`**:
  - Attaches the `plan` project label to a Linear project. Daemon-first via `POST /api/plans/{id}/link` with direct Linear fallback when no daemon can take the write (matching `policy`/`answer`/`reject` conventions).
- **`xk plan unlink <project-id-or-url> [--account <org>] [--json]`**:
  - Removes the `plan` project label from a Linear project. Daemon-first via `POST /api/plans/{id}/unlink` with direct Linear fallback.
- **`xk plan bind`**:
  - Best-effort applies the `plan` project label (handled by daemon on `POST /api/plans/{id}/bind`, and also best-effort in CLI direct fallback with non-fatal stderr note on permission error).
- **`xk plan init`**:
  - Also provisions the workspace-level `plan` project label via `EnsurePlanSchema`.

### 4. Frontend UI & Command Palette (`app/frontend/src/`)
- **API client (`app/frontend/src/api/client.ts`)**:
  - Add `PlanDiscoverRow`, `PlanDiscoverResponse`, `PlanLinkResponse` types and `fetchDiscoverPlans(opts?: { account?: string; q?: string })`, `linkPlan(slug: string, opts?: { account?: string })`, `unlinkPlan(slug: string, opts?: { account?: string })`.
- **`LinkPlanDialog` (`app/frontend/src/components/plan/link-plan-dialog.tsx` or `components/sidebar/link-plan-dialog.tsx`)**:
  - Accessible modal dialog (using the shared `Dialog` component so it works identically from desktop sidebar `+`, empty state, mobile sidebar drawer, and `Cmd+K` with overlay-presence registration).
  - Fetches `GET /api/plans/discover` when opened (lightweight, zero graph hydration); displays loading, empty, and error states cleanly.
  - Autofocused search input filtering projects by name, slug, or org slug; supports keyboard navigation (`ArrowUp`/`ArrowDown`/`Enter`/`Escape`).
  - Lists active Linear projects with org badge (when multi-org), project state, and status:
    - Unlinked project: clicking (or pressing `Enter`) calls `POST /api/plans/{slug}/link` (passing `account: org_slug`), disables that row while in-flight, marks it `Linked ✓` on success, shows a toast (`Linked <name>`), and does **not** navigate away (stays on current view; user can link multiple projects or press `Escape` to close).
    - Already-linked project: displayed with a `Linked ✓` indicator (non-destructive, not accidentally unlinked on click).
- **Sidebar `PlansSection` (`app/frontend/src/components/sidebar/plans-section.tsx`)**:
  - Add a subtle `+` icon button (`data-testid="sidebar-plans-link-btn"`, `aria-label="Link Linear project"`, `title="Link Linear project…"`) in the `PLANS` panel `headerRight` when `plansConfigured` is true (stopping click propagation so it doesn't collapse the panel).
  - Update empty state (`plansConfigured && plans.length === 0`) to say `No linked plans` with a compact `Link plan…` button (`data-testid="sidebar-plans-empty-link-btn"`) that opens `LinkPlanDialog`.
  - Add `Unlink plan` (`data-testid="plan-flyout-unlink-action"`) to `PlanCardContent` for unbound plan rows (`!isBound`): calls `unlinkPlan(plan.slug_id, { account: plan.org_slug })`, shows toast (`Unlinked <name>`), and closes the flyout.
- **Command Palette (`app/frontend/src/lib/palette/plan.ts` + wiring in `PlanProvider` / `AppShell` / `CommandPalette`)**:
  - Register `Plan: Link Linear project…` whenever `plansConfigured` is true, opening the shared `LinkPlanDialog` (Constitution V parity).

### 5. Plan Skill Doc (`docs/site/skill/plan.md` & `app/backend/cmd/xk/skill/plan.md`)
- Update `docs/site/skill/plan.md` (and sync via `scripts/sync-skill.sh`) to document the `plan` project label (provisioned by `xk plan init`, auto-applied by `xk plan bind`), `xk plan list [--all]`, `xk plan link`, and `xk plan unlink`. Verify `TestSkillTopicCommandsResolve` passes.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document the `plan` Linear project label contract, server-side `ListProjectsByLabel` filtering in `GET /api/plans?include_unbound=1`, `GET /api/plans/discover`, `POST /api/plans/{id}/link` & `/unlink`, auto-labeling on `bind`/`init`, and `xk plan list [--all]` / `link` / `unlink` CLI verbs.
- `hexokit/api-and-sockets`: (modify) Add `GET /api/plans/discover`, `POST /api/plans/{id}/link`, and `POST /api/plans/{id}/unlink` routes to the Plan Machine API catalogue.
- `hexokit/ui/sidebar`: (modify) Document the `PLANS` header `+` button (`Link Linear project…`), `No linked plans` empty-state link button, `LinkPlanDialog` picker, and unbound plan flyout `Unlink plan` action.
- `hexokit/ui/keyboard-and-palette`: (modify) Document the `Plan: Link Linear project…` command palette entry.

## Impact

- **Backend**: `app/backend/internal/linear/` (`types.go`, `client.go`, `cache.go`, `cached_client.go`, `router.go` + tests), `app/backend/api/` (`routes.go`, `plans.go`, `plans_view.go` + `plans_test.go` / `plans_fake_test.go`), `app/backend/cmd/xk/plan.go` (+ `plan_test.go`).
- **Frontend**: `app/frontend/src/api/client.ts` (+ `client.plans.test.ts`), `app/frontend/src/contexts/plan-context.tsx`, `app/frontend/src/components/sidebar/plans-section.tsx` (+ `plans-section.test.tsx`), new `LinkPlanDialog` component (+ unit test), `app/frontend/src/lib/palette/plan.ts` (+ test) and palette/shell wiring, plus Playwright e2e / demo spec for PR evidence (Constitution § PR Evidence — web UI + CLI transcript).
- **Docs/Skills**: `docs/site/skill/plan.md`, `app/backend/cmd/xk/skill/plan.md` (synced via `scripts/sync-skill.sh`), plus memory files listed above.

## Open Questions

None — all key product decisions were confirmed during `/fab-discuss`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use workspace-level Linear Project Label named `plan` (case-insensitive) for HexoKit plan discovery; do not use `## Policy` content detection | Discussed — user explicitly chose project label `"plan"` and rejected `## Policy` content-based filtering | S:95 R:85 A:95 D:95 |
| 2 | Certain | Always include locally bound plans (`@rk_srv_plan_project`) in `GET /api/plans` and `xk plan list` regardless of whether they carry the `plan` label | Existing active bindings must never disappear from the UI/CLI; matches Constitution II/VII | S:90 R:90 A:95 D:95 |
| 3 | Certain | Clicking a project in `Link Plan…` attaches the `plan` label and stays on the current view without navigating to `/plan/$id` | Discussed — user answered "2. Just link it." | S:95 R:95 A:95 D:95 |
| 4 | Certain | Include an `Unlink plan` action on unbound plan flyout cards that removes the `plan` project label in Linear | Discussed — user answered "3. yes." | S:95 R:95 A:95 D:95 |
| 5 | Confident | Use server-side Linear GraphQL label filtering (`ListProjectsByLabel`) for `GET /api/plans?include_unbound=1` and `xk plan list`, with a `HostCache` fallback to filtering `ListProjects` for test stubs | Handles orgs with >50 projects and avoids hydrating graphs for unrelated projects while keeping test fakes simple | S:80 R:85 A:90 D:85 |
| 6 | Confident | Use a lightweight `GET /api/plans/discover` endpoint (returning cached `ProjectSummary` rows + `linked` + `bound_workspaces`, zero `GetProjectGraph` hydration) and `POST /api/plans/{id}/link` + `POST /api/plans/{id}/unlink` routes | Follows Constitution IX (GET/POST only) and preserves Linear rate-limit budget | S:80 R:85 A:90 D:85 |
| 7 | Confident | Render `Link Plan…` as a shared modal `Dialog` reachable from the `PLANS` header `+` button, empty state `Link plan…` button, mobile drawer, and `Cmd+K` (`Plan: Link Linear project…`) | Avoids sidebar/mobile viewport clipping and satisfies Constitution V (Cmd+K parity) with one shared surface | S:75 R:85 A:85 D:80 |
| 8 | Confident | `xk plan bind` / `POST /api/plans/{id}/bind` auto-applies the `plan` label best-effort (non-fatal warning on permission error) and `xk plan init` provisions the `plan` workspace project label | Reduces manual tagging friction while ensuring read-only or restricted tokens can still bind workspaces | S:75 R:90 A:85 D:85 |
| 9 | Confident | `xk plan list` defaults to bound + `plan`-labeled projects and adds `--all` for unfiltered Linear project listing | Consistent UX between sidebar and CLI while retaining full Linear project visibility via `--all` | S:75 R:90 A:85 D:85 |

9 assumptions (4 certain, 5 confident, 0 tentative, 0 unresolved).
