# Plan: Sync origin/main into grid (Linear Rationing, OAuth PKCE, DAG Zoom & Plans Polish)

**Change**: 261229-3qer-sync-origin-main-into-grid
**Intake**: `intake.md`

## Requirements

### Git Merge & Release Infrastructure

#### R1: Clean Git Merge & Release Script Reconciliation
The change SHALL merge `origin/main` (`153e8c1e5`, all 10 commits since merge-base `c4e7938c0`, including `#1573` Linear `RateLimitGovernor` 1-hour stale-cache lockout fix) into the `grid`-based branch via a true `git merge origin/main` commit, preserving full commit lineage, `main`'s stable `scripts/release.sh` canary-tag filtering and `main` branch guard (`#1569`/`#1572`), `.github/workflows/release.yml` Parallels runner routing (`#1574`), and `grid`'s `.github/workflows/release-grid.yml`, `scripts/release-grid.sh`, `scripts/latest-release-tag.sh`, and `just release-grid` (`#1562`/`#1571`/`#1575`).

- **GIVEN** the branch is based on `origin/grid` with merge-base `c4e7938c0` against `origin/main`
- **WHEN** `git merge origin/main` is completed and resolved
- **THEN** `git merge-base --is-ancestor origin/main HEAD` and `git merge-base --is-ancestor origin/grid HEAD` both exit 0
- **AND** `scripts/test-release.sh` passes and `.github/workflows/release-grid.yml` + `scripts/release-grid.sh` remain intact.

### Backend: Grid-Native Plan Machine, Operator & Linear Rationing / OAuth PKCE

#### R2: Grid-Native Plan Machine & Operator Wired Through Linear Rationing, HostCache, OAuth PKCE & Durability Safeguards
The backend SHALL preserve all `SHL-128` Grid-native workspace bindings, `ChannelGrid` workspace discovery (`listGridWorkspacesForOperatorLoop`, `getGridWorkspacePlanProject`), `daemon.ActiveServerSocket()`, `SHL-109` `board_order` removal, and `SHL-122` channel-aware `port` `defFn`, while integrating:
1. `#1568` Linear API call rationing, shared daemon `*linear.HostCache` (`daemonPlanCacheFn`), `linear.NewCachedClient`, `linear.WithRateLimitGovernor`, batched aliased revision probes (`batchProbeBoundPlans` / `GetProjectRevisions`), adaptive cadence, HTTP `429` + `Retry-After`, stale-while-error `Stale`/`StaleReason` response fields, OAuth 2.0 PKCE (`xk plan auth login`, `linear.oauth_client_id`, `planClientWithOptions`), and `integration-branch` merge mode.
2. `#1551` post-reboot plan binding durability (`snapshot.Store.HasRestorableSnapshot`, `GCStaleWorkspacesWithOptions` 30m grace + open-PR preservation + post-startup purge deferral, and post-reconcile `buildHostOperatorLoop` startup order in `serve.go`).
3. `#1554` `BranchMap` refresh on branch switch, deferred `DoneAt`, and auto-ready green draft PRs.

- **GIVEN** `hexokit-grid` (`buildid.ChannelGrid`) running `xk serve` or `xk plan` CLI verbs
- **WHEN** `HostLoop` runs a pass over Grid-bound workspaces or a user invokes `xk plan auth login` / `xk plan tick` / `xk plan bind`
- **THEN** `HostLoop` discovers Grid workspaces via `gridstore` AND runs `batchProbeBoundPlans` through the shared `*linear.HostCache` and `RateLimitGovernor`, while `xk plan` verbs resolve credentials via env → OAuth `TokenProvider` → key file and preserve Grid binding storage
- **AND** `internal/settings` exposes `linear.oauth_client_id` and `integration-branch` without reintroducing `board_order`.

### Frontend: Pure Grid-Native Routes, Compact Plans Sidebar, DAG Zoom & Inspector Polish

#### R3: Pure Grid-Native UI With Merged Plans Sidebar, Stale Banner, DAG Zoom & Inspector Resize
The frontend SHALL preserve `SHL-127`'s pure Grid-native route surface (keeping `app/frontend/src/components/sidebar/index.tsx` and `index.core.test.tsx` deleted, zero `/$server` links anywhere in `app/frontend/src/`, and `<GridSidebar>`/`<GridStatusBar>` on `PlanPage`) and `SHL-126`'s distinct Grid brand assets, while integrating:
1. `#1549` 1-row compact `PlansSection` + row-hover flyout card, with `GridSidebarPlans` (`app/frontend/src/components/grid/grid-sidebar-plans.tsx`) wiring `onOpenWorkspace` to navigate to `/workspace/$workspace`.
2. `#1568` stale/rate-limited sidebar indicator (`sidebar-plan-stale-*`, `plan-flyout-stale`) and `PlanPage`/`MobilePlanView` stale-while-error banner.
3. `#1557` Plan DAG cursor-anchored zoom & container-body drag pan (`dag-canvas.tsx`).
4. `#1548` issue inspector artifact deduplication (`lib/plan-artifacts.ts`) & resizable inspector panel (`use-plan-inspector-resize.ts`).

- **GIVEN** a user viewing `/`, `/workspace/$slug`, or `/plan/$id` in `hexokit-grid`
- **WHEN** the user hovers a plan row in `GridSidebar` and clicks `Open workspace (<ws>)`, zooms/pans the Plan DAG, resizes the issue inspector, or views a rate-limited cached plan
- **THEN** workspace navigation targets `/workspace/$workspace` (never `/$server`), DAG zoom anchors on the cursor, inspector resize and artifact deduplication work, and stale/rate-limited indicators render accurately.

### Memory Reconciliation

#### R4: Present-Truth Memory Consistency Across Grid & Merged Main Features
All conflicted and auto-merged memory files under `docs/memory/hexokit/` (`configuration.md`, `plan-machine.md`, `ui/routes-and-shell.md`, `ui/sidebar.md`, `operator-state.md`, `operator-autopilot.md`, `operator-loop.md`, `layout-snapshots.md`, `tmux-sessions.md`, `ui/keyboard-and-palette.md`) SHALL contain zero conflict markers and accurately document both Grid-native architecture and all merged `origin/main` behavior.

- **GIVEN** the merged repository state
- **WHEN** `fab docs-index --check` runs and memory files are inspected
- **THEN** zero conflict markers remain and index verification passes cleanly.

### Verification

#### R5: Full Qualification Using Mock Linear Server Only
All automated verification checks (`just lint`, `just test-backend`, `just test-frontend`, `scripts/test-release.sh`, `just build`, and relevant Playwright Plan/Grid E2E specs including `plan-dag.spec.ts` and Grid sidebar/workspace E2E specs) SHALL pass with zero live Linear API calls.

- **GIVEN** the resolved merge working tree on the isolated worktree rig
- **WHEN** lint, backend tests, frontend tests, release tests, build, and Playwright Plan/Grid E2E specs execute
- **THEN** every check exits 0 using only mock/fake Linear servers.

### Design Decisions

#### Preserve True Merge Commit Lineage Over Cherry-Pick
**Decision**: Use `git merge origin/main` directly onto the `grid`-based branch rather than cherry-picking individual commits.
**Why**: Preserves exact commit ancestry from `origin/main` so future syncs advance the merge-base cleanly without replaying conflicts.
**Rejected**: Cherry-picking `#1548`–`#1574` one by one — duplicates commits, breaks merge-base tracking, and increases future sync conflicts.
*Introduced by*: 261229-3qer-sync-origin-main-into-grid

#### Wire PlansSection `onOpenWorkspace` to `/workspace/$workspace` in `GridSidebarPlans`
**Decision**: Pass a `handleOpenWorkspace` callback from `app/frontend/src/components/grid/grid-sidebar-plans.tsx` that navigates to `{ to: "/workspace/$workspace", params: { workspace } }`.
**Why**: `#1549` added `onOpenWorkspace` to `PlansSection` for the hover flyout's `Open workspace (<ws>)` action via the deleted legacy `sidebar/index.tsx`; on `grid`, `/$server` does not exist and `/workspace/$workspace` is the canonical workspace route.
**Rejected**: Omitting `onOpenWorkspace` (hides the flyout's Open workspace action) or navigating to `/$server` (violates SHL-127 pure Grid route invariant).
*Introduced by*: 261229-3qer-sync-origin-main-into-grid

## Tasks

### Phase 1: Merge & Backend Resolution

- [x] T001 Run `git merge --no-commit origin/main`, verify release/CI files (`scripts/release.sh`, `scripts/test-release.sh`, `.github/workflows/release.yml`, `.github/workflows/release-grid.yml`, `scripts/release-grid.sh`), resolve all backend merge conflicts (`app/backend/cmd/xk/plan.go`, `app/backend/cmd/xk/plan_tick.go`, `app/backend/cmd/xk/cron_operator_loop.go`, `app/backend/cmd/xk/serve.go`, `app/backend/internal/operatorloop/host_loop_test.go`, `app/backend/internal/settings/settings.go`, `settings_test.go`, `registry_test.go`, `app/backend/api/settings_test.go`), and semantically verify auto-merged backend packages (`app/backend/api/plans*.go`, `app/backend/internal/planmachine/`, `app/backend/internal/operator/`, `app/backend/internal/autopilot/`, `app/backend/internal/linear/`) <!-- R1 --> <!-- R2 -->

### Phase 2: Frontend Resolution & Grid Wiring

- [x] T002 Resolve all frontend merge conflicts — keep `app/frontend/src/components/sidebar/index.tsx` and `app/frontend/src/components/sidebar/index.core.test.tsx` deleted (`git rm`), wire `onOpenWorkspace` in `app/frontend/src/components/grid/grid-sidebar-plans.tsx` to `/workspace/$workspace`, reconcile `app/frontend/src/components/plan/plan-page.tsx`, `app/frontend/src/components/plan/plan-page.test.tsx`, `app/frontend/src/components/plan-clear-queue/drawer.test.tsx`, `app/frontend/tests/demo/plans-sidebar.demo.ts`, and `app/frontend/tests/e2e/plan-dag.spec.ts` (updating JSDoc intent comments per Constitution § Test Intent Comments), and verify zero `/$server` links and preserved `SHL-126` Grid brand assets <!-- R3 -->

### Phase 3: Memory Reconciliation & Merge Commit

- [x] T003 Reconcile conflicted memory files (`docs/memory/hexokit/configuration.md`, `docs/memory/hexokit/plan-machine.md`, `docs/memory/hexokit/ui/routes-and-shell.md`, `docs/memory/hexokit/ui/sidebar.md`), verify auto-merged memory files and `fab docs-index --check`, verify zero conflict markers across the repo, and complete the git merge commit <!-- R4 -->

### Phase 4: Verification

- [x] T004 Run `just lint`, `just test-backend`, `just test-frontend`, `scripts/test-release.sh`, and `just build`, fixing any compilation, lint, type, or unit-test failures uncovered by the merge <!-- R1 --> <!-- R2 --> <!-- R3 --> <!-- R5 -->
- [x] T005 Run Playwright Plan and Grid E2E tests (`just test-e2e` on `plan-dag.spec.ts` and Grid sidebar/workspace E2E specs, strictly against the mock Linear server with zero live Linear calls) and fix any E2E regressions <!-- R3 --> <!-- R5 -->

## Acceptance

### Functional Completeness

- [x] A-001 R1: `origin/main` (`153e8c1e5`, including `#1573` Linear `RateLimitGovernor` stale-cache lockout fix) is a true git ancestor of `HEAD`, `origin/grid` is an ancestor of `HEAD`, `scripts/test-release.sh` passes, and `release-grid.yml` / `scripts/release-grid.sh` / `just release-grid` remain intact — verified via `git merge-base --is-ancestor`, `git rev-list --parents -n 1 dfcf7fd59`, `just test-release` (3.2s, exit 0), and file inspection
- [x] A-002 R2: `cmd/xk/plan.go`, `cmd/xk/plan_tick.go`, `cmd/xk/cron_operator_loop.go`, and `cmd/xk/serve.go` preserve `SHL-128` Grid-native workspace bindings and `ChannelGrid` operator discovery while routing Linear calls through `#1568`'s `HostCache`, `linear.NewCachedClient`, `RateLimitGovernor`, `batchProbeBoundPlans`, and OAuth 2.0 PKCE `TokenProvider`, plus `#1551`'s `snapStore` durability wiring — verified via combined diff inspection and `TestDaemonPlanTickSharesHostCacheAndBatchedProbes`
- [x] A-003 R2: `internal/settings` exposes `linear.oauth_client_id` and `integration-branch` merge mode while keeping `board_order` retired and `port` `defFn` intact — verified in `internal/settings/settings.go`, `settings_test.go`, `registry_test.go`, and `api/settings_test.go`
- [x] A-004 R3: `PlansSection` renders 1-row compact plans + row-hover flyout card + stale/rate-limited indicators inside `GridSidebar`, with `GridSidebarPlans` wiring `onOpenWorkspace` to `/workspace/$workspace`, while `PlanPage` retains `<GridSidebar>`/`<GridStatusBar>` and integrates DAG cursor-anchored zoom/pan, inspector artifact dedupe/resize, and stale-while-error banner — verified via code inspection, `grid-sidebar.test.tsx`, `plan-page.test.tsx`, and `plan-dag.spec.ts`
- [x] A-005 R4: Conflicted memory files (`configuration.md`, `plan-machine.md`, `ui/routes-and-shell.md`, `ui/sidebar.md`) are cleanly reconciled with zero conflict markers and `fab docs-index --check` passes — verified via `rg` conflict-marker scan (0 matches) and `fab docs-index --check` (exit 0)

### Behavioral Correctness

- [x] A-006 R2: Backend unit tests (including `cmd/xk`, `api`, `internal/linear`, `internal/operator`, `internal/operatorloop`, `internal/planmachine`, `internal/autopilot`, `internal/snapshot`, `internal/settings`) pass under `just test-backend` — verified via `just test-backend` and `-race -count=1` across all touched packages
- [x] A-007 R3: Frontend unit tests (including `plans-section.test.tsx`, `grid-sidebar.test.tsx`, `plan-page.test.tsx`, `dag-canvas.test.tsx`, `plan-artifacts.test.ts`, `drawer.test.tsx`) pass under `just test-frontend` — verified via `just test-frontend` (7 files, 81 tests passed)

### Removal Verification

- [x] A-008 R3: `app/frontend/src/components/sidebar/index.tsx` and `app/frontend/src/components/sidebar/index.core.test.tsx` remain absent, zero legacy `/$server` workspace links exist in `app/frontend/src/`, and `SHL-126` Grid brand assets are unmodified — verified via filesystem check, `rg` scan, and `git diff`

### Scenario Coverage

- [x] A-009 R5: Playwright Plan & Grid E2E specs (`plan-dag.spec.ts` covering compact 1-row `PLANS` sidebar, flyout card, bind popover, DAG zoom/pan, inspector dedupe/resize, stale banner, plus Grid sidebar/workspace E2E specs) pass against mock Linear server only (zero live Linear calls) — verified via `just test-e2e tests/e2e/plan-dag.spec.ts` (19/19 passed), `just test-e2e tests/e2e/grid-sidebar.spec.ts tests/e2e/grid-host-overview.spec.ts tests/e2e/plan-clear-queue.spec.ts` (25/25 passed), and `just build`

### Edge Cases & Error Handling

- [x] A-010 R2: Linear rate-limit backoff (`429` + `Retry-After` + stale-while-error banner/indicator) and post-reboot workspace GC preservation (`GCStaleWorkspacesWithOptions`) are covered by passing tests without breaking `ChannelGrid` workspace discovery — verified via `-race` tests in `internal/linear`, `api`, `internal/operator`, `internal/operatorloop`, `internal/snapshot`, plus `plan-page.test.tsx` and `plan-dag.spec.ts`

### Code Quality

- [x] A-011 Pattern consistency: Resolved merge code passes `just lint` (including Go `exhaustive` and TypeScript/ESLint rules), has zero leftover conflict markers, and maintains Constitution § Test Intent Comments on modified Playwright `test()` blocks — verified via `just lint` (`0 issues.`), `rg` conflict-marker check, and JSDoc audit on `plan-dag.spec.ts`
- [x] A-012 No unnecessary duplication: Shared `HostCache`, `planClientWithOptions`, and `GridSidebarPlans` helpers are reused without duplicating Linear client or route logic — verified via `daemonAwarePlanLinearClient()` in `cmd/xk/plan_tick.go`, `planClient()` → `planClientWithOptions()` in `cmd/xk/plan.go`, and `GridSidebarPlans` in `grid-sidebar-plans.tsx`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant.

## Deferred Findings

- scope — `app/frontend/src/components/sidebar/plans-section.tsx:509` — `PlansSection`'s `Bind ▾` popover currently populates `liveWorkspaces` from `SessionContext.servers` (tmux servers) per Assumption #3; on a pure-HexoMux Grid host with zero tmux servers, passing `hostData.workspaces` from `GridSidebar` → `GridSidebarPlans` → `PlansSection` (matching `PlanPage`'s Operator bind picker) would let users bind directly to Grid workspaces from the sidebar popover.
- should-fix — `app/frontend/tests/e2e/plan-dag.spec.ts:499` — Step 4 of the JSDoc intent comment states `Open workspace (sandbox) (navigating to /workspace/sandbox)`, while the test body at line 600 asserts `plan-flyout-open-ws-sandbox` visibility without clicking it (`grid-sidebar.test.tsx` tests the click navigation); align the step wording or add the click assertion so the intent comment matches the test body 1:1.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use true `git merge origin/main` rather than cherry-picks | Preserves commit ancestry and prevents future merge-base drift on `grid` | S:95 R:90 A:95 D:95 |
| 2 | Certain | Wire `GridSidebarPlans` `onOpenWorkspace` to `/workspace/$workspace` | Reconnects `#1549`'s flyout `Open workspace (<ws>)` action to the pure Grid-native workspace route after `SHL-127` removed legacy `sidebar/index.tsx` and `/$server` | S:85 R:90 A:90 D:90 |
| 3 | Confident | Keep `PlansSection`'s existing workspace-list binding contract intact while ensuring Grid-native E2E tests pass | `plans-section.tsx` had no Grid-specific diff on `HEAD` since merge-base; preserving its bind-popover contract avoids unintended regressions while adding `#1549` + `#1568` behavior | S:80 R:90 A:85 D:80 |

3 assumptions (2 certain, 1 confident, 0 tentative).
