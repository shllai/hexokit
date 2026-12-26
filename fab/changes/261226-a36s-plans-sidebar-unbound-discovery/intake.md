# Intake: Top-level PLANS Sidebar Section, Unbound Plan Discovery & WORK Header Badge

**Change**: 261226-a36s-plans-sidebar-unbound-discovery
**Created**: 2026-12-26

## Origin

Initiated from Linear issue **SHL-29** (*Build: Top-level PLANS sidebar section, unbound plan discovery & WORK header badge*) under Plan `7ecdbd410aff` (*Host-Level Unified Operator*), implementing the `PLANS` sidebar, unbound-plan discovery, Host Overview, and `WORK` plan-chrome cleanup half of the **SHL-21**-approved **SHL-20** Option A design study (`docs/wiki/host-operator-studies.html`, commit `e11ff3889`).

> Implement the PLANS sidebar & unbound-plan half of the approved SHL-20/SHL-21 Option A design study (`docs/wiki/host-operator-studies.html`, commit `e11ff3889`) across backend API + frontend SPA:
>
> * Extend `GET /api/plans` (or add `?include_unbound=1`, keeping existing bound-plan consumers compatible) so the sidebar `PLANS` section and Host Overview list **both bound and unbound** Linear projects immediately with live `Needs You` counts.
> * Add a top-level collapsible `PLANS` section above `BOARDS` (wired into the Section Rail toggle), showing a yellow `Needs You` pill **strictly when count > 0** (no green `Needs You (0)` pills) and a dashed `Unbound` badge + inline `Bind / Create workspace` affordance for unbound plans.
> * Clean up `WORK` plan chrome: remove the bulky boxed `◈ Plan:` cards from inside workspaces and add a subtle clickable `◈` link badge on bound workspace headers instead.
> * Do NOT remove `FleetStrip` or pinned per-workspace `operator` rows in this PR (owned by `SHL-25` after `SHL-24` lands).
> * Unit + Playwright e2e tests + `just demo` desktop & mobile recordings.

Interaction mode: one-shot from structured Linear issue brief + upstream gate result (`SHL-21` Option A approval).

## Why

1. **Unbound Linear plans are invisible in the UI**: Today `GET /api/plans` enumerates only projects already bound to a running tmux workspace via `@rk_srv_plan_project`. Users starting Wave 0 planning (decisions/research/gates that require no workspace yet) cannot discover or open an unbound Linear project from the sidebar or Host Overview, nor bind or create a workspace for it from the UI.
2. **Noisy, bulky plan chrome inside `WORK`**: Every bound workspace currently renders a multi-pixel boxed `◈ Plan: <name>` card inside its expanded group tree, complete with a noisy green `Needs You (0)` pill even when zero human items are waiting. This wastes vertical sidebar budget and hides plans whenever a workspace is collapsed or filtered out.
3. **Why Option A (`PLANS` section + `?include_unbound=1` + subtle `◈` badge)**: Promoting `PLANS` to a top-level collapsible section above `BOARDS` (and wired into the Section Rail + command palette) makes every active Linear plan — bound or unbound — immediately navigable with live `Needs You` counts (strictly yellow when `> 0`, absent at `0`) and one-click `Bind / Create workspace`. Moving the per-workspace indicator to a compact clickable `◈` link badge on the `WORK` header preserves workspace-to-plan traceability without duplicating cards or sacrificing tab rows. Keeping `?include_unbound=1` opt-in on `GET /api/plans` preserves 100% compatibility for existing bound-only consumers.

## What Changes

### 1. Backend: Unbound Plan Discovery on `GET /api/plans`

**Files**: `app/backend/internal/linear/cache.go`, `app/backend/api/plans.go`, `app/backend/api/plans_view.go`, `app/backend/api/plans_test.go`

- **Extend `PlanLinear` & `linear.HostCache`**:
  - Add `ListProjects(ctx context.Context) ([]linear.ProjectSummary, error)` to `PlanLinear` in `app/backend/api/plans.go` (`*linear.Client` already implements `ListProjects` in `app/backend/internal/linear/client.go`, returning up to 50 accessible projects sorted by `UpdatedAt` descending).
  - Add an in-memory project-list cache to `linear.HostCache` (or a small cache helper on `planDeps` / `HostCache`, e.g., `defaultProjectsTTL = 30 * time.Second` with singleflight deduplication and `InvalidateProjects()`, invoked from `handlePlanRefresh` and `handlePlanBind`), adhering strictly to Constitution II (in-memory cache only, zero local database).
- **Query parameter `GET /api/plans?include_unbound=1`**:
  - Default `GET /api/plans` (absent or falsy `include_unbound`) keeps its exact existing bound-only behavior so existing callers and tests remain untouched.
  - When `include_unbound=1` (or `include_unbound=true`) AND `out.Configured == true`:
    1. Build the bound plan rows first (exact existing workspace-binding join, preserving `workspaces` sorted alphabetically and deduplicating UUID/slug aliases).
    2. Call `ListProjects(ctx)` to discover accessible Linear projects.
    3. Skip any project already represented in the bound rows (matching either `SlugID` or `ID`).
    4. Skip terminal Linear project states (`completed`, `canceled`, `cancelled`, case-insensitive) for **unbound** projects so finished/archived projects do not flood the sidebar or burn Linear API quota. (Bound projects bypass this filter so a workspace bound to a completed plan still shows `Plan Complete`.)
    5. Fetch graph summaries (`counts`, `hitl_quiescent`, `plan_complete`, `fetched_at`) for the remaining unbound projects **concurrently** with bounded concurrency (`planWorkspaceReads = 8`) through `s.planCache().GetGraph` so requests share the 20s `HostCache` and singleflight deduplication.
    6. Populate each unbound `planRow` with `Workspaces: []string{}` (non-nil empty JSON array `[]`), `SlugID`, and `planRowSummary` (`Name`, `URL`, `Counts`, `HITLQuiescent`, `PlanComplete`, `FetchedAt`). If a project's graph fetch fails, still emit the row with `Name`/`URL` from `ProjectSummary` (or `SlugID`) and `Error` set.
    7. If `ListProjects` itself fails, log a warning and gracefully return the bound plans with HTTP 200 (never breaking bound-plan reads).
    8. Ordering: bound plans first (sorted by `SlugID`), followed by unbound plans in `ListProjects` recency order (`UpdatedAt` desc).
- **JSON contract** (additive, backward-compatible):
  ```json
  {
    "configured": true,
    "plans": [
      {
        "slug_id": "7ecdbd410aff",
        "workspaces": ["hexokit"],
        "name": "Host-Level Unified Operator",
        "url": "https://linear.app/shllai/project/...",
        "counts": { "needs_you": 2, "ai_ready": 1, "running": 2, "in_review": 1, "waiting_capacity": 0, "blocked": 2, "backlog": 0, "done": 6 },
        "hitl_quiescent": false,
        "plan_complete": false,
        "fetched_at": "2026-12-26T12:00:00Z"
      },
      {
        "slug_id": "9a4f12e01234",
        "workspaces": [],
        "name": "Multi-Host Sync",
        "url": "https://linear.app/shllai/project/...",
        "counts": { "needs_you": 1, "ai_ready": 0, "running": 0, "in_review": 0, "waiting_capacity": 0, "blocked": 3, "backlog": 2, "done": 0 },
        "hitl_quiescent": true,
        "plan_complete": false,
        "fetched_at": "2026-12-26T12:00:00Z"
      }
    ]
  }
  ```

### 2. Frontend API Client, Hooks & Plan Context

**Files**: `app/frontend/src/api/client.ts`, `app/frontend/src/hooks/use-plan.ts`, `app/frontend/src/contexts/plan-context.tsx`, `app/frontend/src/lib/palette/plan.ts`, `app/frontend/src/hooks/use-global-palette-actions.ts`

- **`client.ts`**:
  - Extend `listPlans(opts?: { includeUnbound?: boolean }): Promise<PlanList>` — calls `"/api/plans?include_unbound=1"` when `opts?.includeUnbound` is true, else `"/api/plans"`.
  - Add `PlanBindResponse` (`{ workspace: string; slug_id: string; name: string; previous: string }`) and `bindPlan(slug: string, server: string): Promise<PlanBindResponse>` posting `{"server": server}` to `POST /api/plans/${encodeURIComponent(slug)}/bind` (Uniform HTTP Verb: `POST`, matching existing `handlePlanBind`).
- **`use-plan.ts`**:
  - Extend `usePlanList(enabled = true, opts?: { includeUnbound?: boolean })` to pass `opts` to `listPlans`.
- **`plan-context.tsx`**:
  - Call `usePlanList(true, { includeUnbound: true })`.
  - Expose `plans: PlanRow[]` (all discovered plans, bound + unbound) alongside `boundPlans: PlanRow[]` (filtered to `p.workspaces.length > 0`) on `PlanQueueState`.
  - Resolve `row` for `planId !== null` across `plans` (so unbound `/plan/$id` routes also receive their `PlanRow`), and for `server !== null` across `boundPlans`.
- **Command Palette (`use-global-palette-actions.ts`, `lib/palette/plan.ts`)**:
  - Feed `plans` (bound + unbound) to `buildPlanGlobalActions` so `Plan: Open <name>` discovers unbound plans too (Constitution V).
  - Add `{ id: "panel-toggle-plans", label: "Panel: Toggle Plans", onSelect: () => setPlansVisible(!plansVisible) }` alongside `panel-toggle-boards` / `panel-toggle-pane` / `panel-toggle-host`.

### 3. Section Rail & `useSidebarSectionVisible`

**Files**: `app/frontend/src/hooks/use-sidebar-sections.ts`, `app/frontend/src/components/sidebar/icons.tsx`, `app/frontend/src/components/sidebar/section-rail.tsx`

- Extend `SidebarSection` to `"plans" | "boards" | "pane" | "host"` with `SIDEBAR_SECTIONS` ordered:
  ```ts
  { section: "plans", key: "hexokit-sidebar-section-plans", defaultValue: true, label: "Plans" },
  { section: "boards", key: "hexokit-sidebar-section-boards", defaultValue: true, label: "Boards" },
  { section: "pane", key: "hexokit-sidebar-section-pane", defaultValue: false, label: "Pane" },
  { section: "host", key: "hexokit-sidebar-section-host", defaultValue: false, label: "Host" },
  ```
- Add `PlansSectionIcon` to `app/frontend/src/components/sidebar/icons.tsx` in the file's fixed stroke-SVG idiom (`stroke="currentColor"`, `strokeWidth={2}`, 24-unit viewBox, `size = 13` default, diamond/plan silhouette matching `◈`) and wire it into `SECTION_ICONS` in `section-rail.tsx`.
- Toggling `Plans` in `SectionRail` or via `Panel: Toggle Plans` unmounts/remounts `PlansSection` cleanly without affecting its persisted collapse/height keys (`hexokit-panel-plans`), matching `Boards`/`Pane`/`Host`.
- Do NOT touch `app/desktop/src/prefs.ts` in this PR (`useLocalStorageBoolean` natively persists unmapped keys in `localStorage` and broadcasts cross-subscriber updates).

### 4. Top-Level Collapsible `PLANS` Sidebar Section & Inline `Bind / Create workspace`

**Files**: `app/frontend/src/components/sidebar/plans-section.tsx` (new), `app/frontend/src/components/sidebar/index.tsx`, `app/frontend/src/lib/new-sheet.ts`, `app/frontend/src/components/new-sheet-host.tsx`, `app/frontend/src/hooks/use-create-workspace.ts`

- Mount `{plansSectionVisible && <PlansSection ... />}` in `Sidebar` (`sidebar/index.tsx`) **above `BoardsSection`** (and below `FleetStrip`, which stays untouched in this PR).
- Built on `<CollapsiblePanel>`:
  - `title="Plans"`, `storageKey="hexokit-panel-plans"`, `defaultOpen`, `resizable`, `minHeight={48}`, `autoHeightWhenUnset`, `onCornerPointerDown={onSidebarResizeStart}`.
  - `headerRight`:
    - Aggregate yellow `Needs You` count pill (`data-testid="sidebar-plans-total-needs"`) **strictly when total `needs_you > 0`** (omitted when 0).
    - Total plan count (`plans.length` when `> 0`).
- **Empty / unconfigured states**:
  - When `!plansConfigured`: muted hint `Configure Linear API key to view plans`.
  - When `plansConfigured && plans.length === 0`: muted hint `No active plans`.
- **Plan rows** (matching SHL-20 Option A dark/light styling and desktop/375px touch targets):
  - **Main row** (`data-testid="sidebar-plan-item-${plan.slug_id}"`):
    - Link (`<a href="/plan/${slug}">`, `aria-current={isActive ? "page" : undefined}`) navigating to `/plan/$id` (works for both bound and unbound plans).
    - Leading glyph: `◈` (`text-accent-green` or bound workspace color) when bound; muted hollow `◇` (`text-text-secondary`) when unbound.
    - Truncated title (`plan.name || plan.slug_id`).
    - Trailing yellow `Needs You` pill (`data-testid="sidebar-plan-needs-${plan.slug_id}"`, `border-signal-yellow/60 bg-signal-yellow/10 text-signal-yellow`) **STRICTLY when `needsYou > 0`** — clicking opens Clear Queue (`/plan/$id?plan=queue`); **NO pill renders when `needsYou === 0` or unknown** (retiring all green `Needs You (0)` pills).
  - **Bound sub-row**:
    - Left: `→ ${plan.workspaces.join(", ")}`
    - Right: `<done>/<total> done` (where `total` is the sum of `needs_you + ai_ready + running + in_review + waiting_capacity + blocked + backlog + done`, or `Plan Complete` when `plan.plan_complete`, or compact error text if `plan.error`).
  - **Unbound sub-row** (`plan.workspaces.length === 0`):
    - Left: dashed `Unbound` badge (`data-testid="sidebar-plan-unbound-${plan.slug_id}"`, `border border-dashed border-border text-text-secondary`).
    - Right: inline `Bind / Create ▾` button (`data-testid="sidebar-plan-bind-${plan.slug_id}"`, `aria-expanded={open}`, `coarse:min-h-[36px]`).
    - Clicking opens an inline disclosure panel (`data-testid="sidebar-plan-bind-popover-${plan.slug_id}"`, dismissed on `Escape` or outside click):
      - Heading: `Bind "${plan.name || plan.slug_id}"`
      - One button per live non-daemon workspace (`servers.filter(s => s.name !== DAEMON_SERVER)`): `Bind existing: <ws>` → calls `bindPlan(plan.slug_id, ws)`, disables while pending, toasts result (`Bound <plan> to <ws>` or error), closes popover (`event: plans` refreshes the list automatically).
      - Bottom button: `+ Create workspace` (`data-testid="sidebar-plan-create-ws-${plan.slug_id}"`) → closes popover and opens `NewSheet` via `openNewSheet({ level: "workspace", bindPlanSlug: plan.slug_id })`.
- **Auto-bind after workspace creation**:
  - Extend `NewSheetRequest` (`lib/new-sheet.ts`) with optional `bindPlanSlug?: string`.
  - In `NewSheetHost` + `useCreateWorkspace`: accept an optional `onCreated?: (workspaceName: string) => void` callback (or `bindPlanSlug` option) on `useCreateWorkspace` so when a workspace is created from an unbound plan's `+ Create workspace` action, after `createWorkspace(name, cwd)` succeeds, it invokes `bindPlan(bindPlanSlug, name)` (toasting confirmation or bind error without blocking navigation).

### 5. `WORK` Plan Chrome Cleanup & Subtle Workspace Header `◈` Badge

**Files**: `app/frontend/src/components/sidebar/index.tsx`

- **Remove** the bulky boxed `◈ Plan: ...` row (`data-testid="sidebar-plan-row-${server}"` and `data-testid="sidebar-plan-needs-${server}"`) from inside `ServerGroupInner`.
- **Add** a subtle clickable `◈` badge (`data-testid="workspace-plan-badge-${server}"`) on the bound workspace header row inside `ServerGroupInner`:
  - Rendered **only** when `boundPlanSlug !== null`.
  - Mounted as a **sibling** interactive `<button>`/`<a>` beside the workspace overview `<button>` inside the flex header row (never nested `<button>` inside `<button>`), positioned before the trailing window count / coarse `status-rail` so `coarse:pr-[56px]` clearance is preserved.
  - Clicking navigates to `/plan/${boundPlanSlug}` (`onOpenPlan(boundPlanSlug)`).
  - Visual treatment: subtle compact pill (`◈`, tinted with workspace family color or `accent-green`, active border/fill when `isPlanActive`), `aria-label="Open bound plan ${boundPlanName || boundPlanSlug}"`, `Tip` reading `Bound to ${boundPlanName || boundPlanSlug}`.
- **Explicit non-removals (MUST stay intact in this PR)**:
  - Keep `<FleetStrip />` in `sidebar/index.tsx` untouched (owned by `SHL-25`).
  - Keep pinned per-workspace `operatorEntry` `WindowRow` in `ServerGroupInner` untouched (owned by `SHL-25`).

### 6. Host Overview `PLANS` Zone Update

**Files**: `app/frontend/src/components/host-overview-page.tsx`, `app/frontend/src/components/host-overview-page.test.tsx`

- Read all plans (`planQueue ? planQueue.plans : standalonePlans.plans`, where `standalonePlans = usePlanList(planQueue === null, { includeUnbound: true })`).
- Render `host-plans-section` whenever `plans.length > 0` (covering both bound and unbound plans).
- Subtitle reflects bound/unbound counts (e.g., `2 plans (1 bound, 1 unbound)` or `1 bound plan` when all are bound).
- On each tile (`data-testid="host-plan-tile-${plan.slug_id}"`):
  - Bound plans show `◈ <name>` and green workspace chip(s); unbound plans show `◇ <name>` and a dashed `Unbound` badge (`data-testid="host-plan-unbound-${plan.slug_id}"`).
  - Show the yellow `Needs You: N` pill **strictly when `plan.counts.needs_you > 0`** (omit at `0`, eliminating noisy zero badges).

### 7. Tests & PR Evidence (`just demo`)

- **Backend unit tests** (`app/backend/api/plans_test.go`, `app/backend/internal/linear/cache_test.go`):
  - `GET /api/plans` default stays bound-only.
  - `GET /api/plans?include_unbound=1` returns both bound and unbound projects with live `counts`, empty `workspaces: []` on unbound rows, excludes terminal (`completed`/`canceled`) unbound projects while keeping bound completed projects, deduplicates UUID/slug bound aliases, degrades gracefully on `ListProjects` or single-graph errors, and caches `ListProjects` in `HostCache`.
- **Frontend unit tests**:
  - `app/frontend/src/api/client.plans.test.ts` (`listPlans({ includeUnbound: true })`, `bindPlan`).
  - `app/frontend/src/components/sidebar/plans-section.test.tsx` (new: bound + unbound rows, yellow `Needs You` strictly > 0, no green `(0)` pills, dashed `Unbound` badge, inline `Bind / Create` popover binding existing workspace & triggering `openNewSheet({ level: "workspace", bindPlanSlug })`, Escape dismiss, unconfigured/empty states).
  - `app/frontend/src/components/sidebar/section-rail.test.tsx`, `app/frontend/src/hooks/use-sidebar-sections.test.ts`, `app/frontend/src/hooks/use-global-palette-actions.test.tsx` (updated for `plans` toggle & `Panel: Toggle Plans`).
  - `app/frontend/src/components/sidebar/index.core.test.tsx` & `index.test.tsx` (boxed `sidebar-plan-row-*` removed, subtle `workspace-plan-badge-*` clickable link rendered on bound workspace header, `PlansSection` mounted above `BoardsSection`, `FleetStrip` and pinned operator rows preserved).
  - `app/frontend/src/components/host-overview-page.test.tsx` (bound + unbound plan tiles, dashed `Unbound` badge, `Needs You` strictly > 0).
- **Playwright E2E tests**:
  - Update `app/frontend/tests/e2e/plan-dag.spec.ts` (and `_plan-dag-mock.ts`) + add dedicated tests proving top-level `PLANS` sidebar (bound + unbound, yellow `Needs You` strictly > 0, inline `Bind / Create`, Section Rail toggle), `WORK` header `◈` badge with boxed card removed, Host Overview unbound tile, and 375px mobile parity (with mandatory Test Intent JSDoc comments per Constitution).
- **PR Evidence (`just demo`)**:
  - Add/update a demo spec under `app/frontend/tests/demo/` (e.g., `plans-sidebar.demo.ts`) and run `just demo plans-sidebar` (desktop 1280×800 + mobile 375×812 recordings) against the throwaway rig per Constitution § PR Evidence.

## Affected Memory

- `hexokit/plan-machine`: (modify) Document `GET /api/plans?include_unbound=1` unbound project discovery, `HostCache` project-list caching, terminal-state filtering, and bounded concurrent graph hydration.
- `hexokit/api-and-sockets`: (modify) Document `?include_unbound=1` query parameter on `GET /api/plans`.
- `hexokit/ui/sidebar`: (modify) Document the top-level collapsible `PLANS` section above `BOARDS`, `SectionRail`'s `Plans` toggle (`hexokit-sidebar-section-plans`), `PlansSectionIcon`, strict `Needs You > 0` pill rule, inline `Bind / Create workspace` popover, removal of boxed `◈ Plan:` rows inside `WORK`, and the clickable `◈` badge on bound workspace headers.
- `hexokit/ui/routes-and-shell`: (modify) Document Host Overview `PLANS` zone showing both bound and unbound plans with dashed `Unbound` badge and strict `Needs You > 0` pill.
- `hexokit/ui/keyboard-and-palette`: (modify) Document `Panel: Toggle Plans` (`panel-toggle-plans`) and `Plan: Open <name>` covering unbound plans.

## Impact

- **Backend**: `app/backend/internal/linear/cache.go`, `app/backend/api/plans.go`, `app/backend/api/plans_view.go`, plus Go tests (`cache_test.go`, `plans_test.go`).
- **Frontend**: `app/frontend/src/api/client.ts`, `hooks/use-plan.ts`, `hooks/use-sidebar-sections.ts`, `hooks/use-create-workspace.ts`, `hooks/use-global-palette-actions.ts`, `contexts/plan-context.tsx`, `lib/new-sheet.ts`, `components/new-sheet-host.tsx`, `components/sidebar/{plans-section.tsx,index.tsx,section-rail.tsx,icons.tsx}`, `components/host-overview-page.tsx`, plus Vitest unit tests, Playwright e2e specs (`plan-dag.spec.ts`, `_plan-dag-mock.ts`), and `just demo` recording spec.
- **No changes to**: `app/desktop/src/`, `FleetStrip`, pinned per-workspace `operator` rows, `POST /api/plans/{id}/bind` backend route (already exists), or `/plan/$id` Operator tab / Quake Drawer (separate issues under `7ecdbd410aff`).

## Open Questions

None — all product decisions were locked by SHL-21 (Option A in `docs/wiki/host-operator-studies.html`, commit `e11ff3889`) and the SHL-29 issue brief.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Extend `GET /api/plans` with opt-in `?include_unbound=1` query param, leaving default `GET /api/plans` bound-only | Explicitly suggested by SHL-29 brief; keeps existing bound-plan API consumers and tests 100% backward-compatible | S:90 R:95 A:95 D:95 |
| 2 | Confident | Exclude terminal (`completed`, `canceled`) Linear project states from unbound discovery while always retaining bound plans regardless of state | Prevents archived/completed Linear projects from flooding the sidebar and wasting Linear GraphQL quota while preserving `Plan Complete` for bound workspaces | S:75 R:80 A:75 D:75 |
| 3 | Confident | Cache `ListProjects` in `linear.HostCache` (30s TTL + singleflight, invalidated on refresh/bind) and hydrate unbound plan counts concurrently (bounded to `planWorkspaceReads = 8`) | Follows Constitution II (in-memory only) and existing `HostCache` + `eachWorkspace` concurrency bounds so sidebar loads stay fast without hammering Linear | S:70 R:80 A:85 D:75 |
| 4 | Confident | Render the `Bind / Create workspace` picker as an inline disclosure inside `PlansSection` (matching SHL-20 `#bind-pop`) and wire `+ Create workspace` through `NewSheetRequest.bindPlanSlug` to auto-bind after creation | Avoids narrow-sidebar portal clipping, gives identical desktop and 375px touch ergonomics, and reuses the existing `NewSheet` + `useCreateWorkspace` flow without reinventing workspace creation | S:80 R:80 A:80 D:70 |
| 5 | Certain | Mount the `WORK` header `◈` badge as a sibling interactive element next to the workspace overview `<button>` (not nested inside it) | Valid accessible HTML forbids nested buttons; preserves `coarse:pr-[56px]` status-rail clearance and click-to-overview on the workspace name | S:90 R:95 A:95 D:95 |
| 6 | Certain | Add `"plans"` first in `SIDEBAR_SECTIONS` (`plans`, `boards`, `pane`, `host`, default `true`) with `Panel: Toggle Plans` palette action and `PlansSectionIcon` | Directly specified by SHL-29 ("above BOARDS, wired into Section Rail toggle") and Constitution V (command palette parity) | S:95 R:90 A:95 D:95 |
| 7 | Confident | Persist `hexokit-sidebar-section-plans` and `hexokit-panel-plans` via `localStorage` only without modifying `app/desktop/src/prefs.ts` | `useLocalStorageBoolean` natively supports unmapped keys; avoids modifying Electron desktop shell code (`app/desktop/src/`) whose Linux/Xvfb shell demo cannot record on macOS and is outside SHL-29's backend + SPA scope | S:70 R:85 A:80 D:75 |
| 8 | Certain | Keep `FleetStrip` and pinned per-workspace `operator` rows untouched in this PR | Explicitly mandated by SHL-29 brief ("Do NOT remove FleetStrip or pinned per-workspace operator rows in this PR — owned by SHL-25 after SHL-24 lands") | S:100 R:100 A:100 D:100 |

8 assumptions (4 certain, 4 confident, 0 tentative, 0 unresolved).
