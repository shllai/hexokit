# Intake: Sync origin/main into grid (Linear Rationing, OAuth PKCE, DAG Zoom & Plans Polish)

**Change**: 261229-3qer-sync-origin-main-into-grid
**Created**: 2026-12-29

## Origin

> Issue Brief: SHL-131 — PG8 · Sync origin/main into grid (Linear rationing, OAuth PKCE, DAG zoom & Plans polish)
> Plan: Pure HexoMux hexokit-grid (`6b716d6d3be3`), Policy: `deliver`, Merge mode: `merge-auto`, Base branch: `grid`.
>
> Merge `origin/main` cleanly into branch `grid` so `hexokit-grid` inherits every functional improvement landed on `main` since `c4e7938c0` (`#1547`), without regressing any Grid-native work (`SHL-122`, `SHL-126`, `SHL-127`, `SHL-128`).

Initiated via `/fab-new` from the SHL-131 Plan Machine issue brief (one-shot invocation with explicit commit inventory, conflict resolution rules, acceptance criteria, and handoff rules).

## Why

Branch `grid` forked from `origin/main` at merge-base `c4e7938c0` (`#1547`, SHL-25 Host Operator UI Cutover). Since that point, `grid` has shipped pure HexoMux Grid work (`SHL-97` through `SHL-128`, including embedded SQLite `gridstore`, HMXP Go relay, `<GridTerminal>`, mixed-surface stacks/splits, canonical `/workspace/{ws}/{tab_id}` routes, legacy board & tmux UI removal, Grid canary build identity & branding, and Grid-native Plan Machine / `xk riff` / Operator execution), while `origin/main` has landed critical Plan Machine, Operator, Linear API resilience, and release-script improvements (`#1548`, `#1549`, `#1551`, `#1554`, `#1557`, `#1568`, `#1569`, `#1572`, `#1574`).

Without syncing `origin/main` into `grid`:
1. `hexokit-grid` lacks `#1568`'s Linear API call rationing, shared `HostCache`, batched revision probes, adaptive cadence, `X-RateLimit-*` governor/backoff, stale-while-error UI banner, OAuth 2.0 PKCE (`xk plan auth login`), and `integration-branch` merge-mode enqueue fix — risking Linear rate-limit exhaustion during unattended Plan Machine operation on Grid.
2. `hexokit-grid` lacks post-reboot plan binding durability and stale-workspace GC safeguards (`#1551`), stale `BranchMap` / premature `DoneAt` / draft PR auto-ready fixes (`#1554`), Plan DAG cursor-anchored zoom & container drag pan (`#1557`), compact 1-row sidebar `PLANS` + flyout card (`#1549`), and issue inspector artifact deduplication & panel resize (`#1548`).
3. Deferring the merge widens divergence across `cmd/xk/plan*.go`, `cmd/xk/cron_operator_loop.go`, `internal/settings/`, `components/plan/`, and `docs/memory/`, increasing merge risk for later Pure HexoMux milestones.

A true git merge (`git merge origin/main`) into a branch based on `grid` (targeted via PR with `--base grid`) preserves full commit lineage from both branches and ensures future `origin/main` syncs advance the merge-base cleanly rather than replaying cherry-picked diffs.

## What Changes

Perform a real git merge of `origin/main` (`153e8c1e5`, covering all 10 commits since merge-base `c4e7938c0`) into the feature branch branched from `grid`, resolving all 17 textual/modify-delete merge conflicts plus semantic interactions across backend, frontend, tests, and memory so every `origin/main` capability works natively on Grid without regressing `SHL-122`, `SHL-126`, `SHL-127`, or `SHL-128`.

### Commits Brought Into `grid`

1. **`#1573` (`153e8c1e5`)** — Fix Linear `RateLimitGovernor` 1-hour stale-cache lockout (capped cooldown, recovery probe, and stale-cache clearing once rate limit lifts).
2. **`#1568` (`8136b6ee0`)** — Linear API call rationing, shared `HostCache` for `PlanTick`, batched aliased revision probes (`GetProjectRevisions`), adaptive cadence, `X-RateLimit-*` `RateLimitGovernor` backoff + HTTP `429`/`Retry-After` + stale-while-error UI banner/indicator, OAuth 2.0 PKCE (`xk plan auth login`, `linear.oauth_client_id` setting), and `integration-branch` merge-mode enqueue fix.
2. **`#1557` (`67fa8a7f8`)** — Plan DAG cursor-anchored zoom & container-body drag pan (`dag-canvas.tsx`, `dag-canvas.test.tsx`).
3. **`#1554` (`6256bca6d`)** — Refresh `BranchMap` on branch switch, defer `DoneAt`, auto-ready green draft PRs (`internal/autopilot/*`, `internal/operator/check_pane.go`, `check_probe.go`).
4. **`#1551` (`8883e03d5`)** — Post-reboot plan binding durability (`snapshot` restore/store + `GCStaleWorkspacesWithOptions` 30m grace, open-PR preservation, restorable-snapshot preservation, startup purge deferral, `serve.go` startup ordering).
5. **`#1549` (`9f0bbeb9a`)** — Compact sidebar `PLANS` section (1 row per plan + row-hover flyout card with `Open workspace (<ws>)`, `Bind workspace…`, `+ Create workspace`).
6. **`#1548` (`142b2717e`)** — Plan issue inspector artifact deduplication (`lib/plan-artifacts.ts`) & resizable inspector panel (`use-plan-inspector-resize.ts`).
7. **`#1569` (`7e5dea529`) / `#1572` (`846309110`) / `#1574` (`1f8297b4f`)** — Release script canary-tag filtering, `main` branch guard, and Parallels macOS runner routing (already equivalent on `grid` via `#1571` / `#1575`; auto-merges cleanly while preserving `grid`'s `.github/workflows/release-grid.yml`, `scripts/release-grid.sh`, `scripts/latest-release-tag.sh`, and `just release-grid`).

### Backend Conflict & Semantic Resolution

1. **`app/backend/cmd/xk/plan.go`** *(merge conflict)*
   - Preserve all `SHL-128` Grid-native workspace target & binding helpers (`planUseGrid`, `resolvePlanWorkspaceTarget`, `planReadBinding`, `planWriteBinding`, `planRemoveBinding`, `resolvePlanTarget`, `--workspace` flags across `bind`, `unbind`, `list`, `show`, `frontier`, `result`, `issue`, `map`).
   - Integrate `#1568`'s OAuth 2.0 PKCE CLI (`xk plan auth login`, `openBrowserURL`, `planAuthPaths`, `resolveLinearOAuthClientID`, `planClientWithOptions`, updated `runPlanAuthStatus` / `newPlanAuthCmd`).
   - Route `planClient()` through `planClientWithOptions(...)` so every Grid-native `xk plan` verb inherits env → OAuth `TokenProvider` → key-file credential resolution and `RateLimitGovernor` support.

2. **`app/backend/cmd/xk/plan_tick.go`** *(merge conflict)*
   - Preserve all `SHL-128` Grid-native execution wiring (`planGridStoreFn`, Grid workspace pane discovery/spawn/attach, Grid binding lookup).
   - Integrate `#1568`'s `daemonPlanCacheFn`, `defaultPlanMachineEnv` wiring (`linear.WithRateLimitGovernor(hc.Governor())` + `linear.NewCachedClient(hc, client)`), `servePlanLinear`, and `batchProbeBoundPlans`.
   - Ensure `batchProbeBoundPlans` and `runBoundWorkspacePlanTick` share the daemon's `*linear.HostCache` when running on `ChannelGrid` as well as `ChannelStable`.

3. **`app/backend/cmd/xk/cron_operator_loop.go` & `app/backend/cmd/xk/serve.go`** *(conflict in `cron_operator_loop.go`; semantic check in `serve.go`)*
   - Update `buildHostOperatorLoop(resolveSelf func() (string, error), snapStore *snapshot.Store)` to combine BOTH:
     - From `origin/main` (`#1568` + `#1551`): `PlanBatchProbe: batchProbeBoundPlans` and `if snapStore != nil { deps.HasRestorableSnapshot = snapStore.HasRestorableSnapshot }`.
     - From `grid` (`SHL-128`): `if buildid.Current().Channel == buildid.ChannelGrid { deps.ListServers = listGridWorkspacesForOperatorLoop; deps.PlanProject = getGridWorkspacePlanProject }`.
   - In `serve.go`, preserve `daemonPlanCacheFn = apiServer.PlanCache` and post-reconcile `buildHostOperatorLoop(selfpath.Stable, snapStore)` startup order from `origin/main` alongside `apiServer.CloseGridService()` shutdown cleanup and retired `_rk-pin-*` comment cleanup from `grid`.

4. **`app/backend/internal/operatorloop/host_loop.go` & `host_loop_test.go`** *(conflict in `host_loop_test.go`)*
   - Preserve `daemon.ActiveServerSocket()` channel-awareness (`rk-grid-daemon` on `ChannelGrid`) and `TestHostLoop_GridChannelHostServerAndWorkspaceDiscovery` from `grid`, alongside `#1568`/`#1551`'s batched probe, adaptive cadence, and GC options tests from `origin/main`.

5. **`app/backend/internal/settings/settings.go`, `settings_test.go`, `registry_test.go`, & `app/backend/api/settings_test.go`** *(conflicts in the 3 test files)*
   - Keep `#1568`'s `LinearOAuthClientID` (`linear.oauth_client_id`) registry entry + validator and `"integration-branch"` in `OperatorMergeModes`.
   - Keep `grid`'s `board_order` retirement (`SHL-109`), `defFn` dynamic port default (`SHL-122`), and `!buildid.Current().UseLegacyHomeFallback` guard.
   - Reconcile registry key counts/lists and assertions in `settings_test.go`, `registry_test.go`, and `api/settings_test.go`.

6. **`app/backend/api/plans.go`, `plans_view.go`, `plans_watch.go`, `internal/planmachine/tick.go`, `internal/operator/*`, `internal/autopilot/*`** *(auto-merged; verify semantically)*
   - Verify Grid-bound plan views (`plans_view.go`, `plans.go`) propagate `Stale` / `StaleReason` and HTTP `429` + `Retry-After` headers properly alongside `SHL-128`'s Grid binding read/write paths.
   - Verify `internal/operator/gc.go` (`GCStaleWorkspacesWithOptions`) and `internal/planmachine/tick.go` compile cleanly and pass race-enabled unit tests on both `ChannelStable` and `ChannelGrid`.

### Frontend Conflict & Semantic Resolution

1. **Legacy Sidebar Deletion Preserved (`SHL-127`)** *(modify/delete conflicts)*
   - Keep `app/frontend/src/components/sidebar/index.tsx` and `app/frontend/src/components/sidebar/index.core.test.tsx` **deleted** (`git rm`). Do NOT restore legacy tmux sidebar code.

2. **Grid Sidebar Plans Integration (`#1549` + `#1568` + `SHL-127`)**
   - Accept `#1549`/`#1568`'s updated `app/frontend/src/components/sidebar/plans-section.tsx` (1-row compact plan rows, row-hover flyout card, `sidebar-plan-stale-*` and `plan-flyout-stale` rate-limited indicators, `onOpenWorkspace` callback).
   - Wire `onOpenWorkspace` in `app/frontend/src/components/grid/grid-sidebar-plans.tsx` to navigate to the Grid-native route `/workspace/$workspace`:
     ```ts
     const handleOpenWorkspace = useCallback(
       (workspace: string) => {
         void navigate({ to: "/workspace/$workspace", params: { workspace } });
         onNavigate?.();
       },
       [navigate, onNavigate],
     );
     ```
   - Verify zero `/$server` or `/$server/$window` route links exist anywhere in `app/frontend/src/`.
   - Preserve `SHL-126`'s distinct Grid logo / `GridBrandBadge` / channel-aware brand assets untouched.

3. **Plan Page, DAG Canvas, Inspector & Clear Queue (`#1548`, `#1557`, `#1568`, `SHL-127`)** *(conflicts in `plan-page.test.tsx`, `plan-clear-queue/drawer.test.tsx`)*
   - Preserve `PlanPage`'s Grid-native `<GridSidebar>` and `<GridStatusBar>` shell (`SHL-127`) while integrating `#1548`'s `usePlanInspectorResize` + deduplicated artifacts (`plan-artifacts.ts`), `#1557`'s cursor-anchored zoom & container drag pan (`dag-canvas.tsx`), and `#1568`'s stale-while-error banner (`plan-page.tsx`, `mobile-plan-view.tsx`).
   - Reconcile `plan-page.test.tsx` and `plan-clear-queue/drawer.test.tsx` so both Grid-shell assertions and `#1548`/`#1568` tests pass.

4. **Playwright E2E & Demo Specs (`app/frontend/tests/e2e/plan-dag.spec.ts`, `app/frontend/tests/demo/plans-sidebar.demo.ts`)** *(merge conflicts)*
   - Preserve `grid`'s pure Grid-native navigation (`/workspace/${PLAN_SERVER}`, `page.getByTestId("grid-sidebar")`, `PLANS` above `Workspaces`, no `BOARDS` or `/$server` routes).
   - Integrate all new E2E coverage from `origin/main` (`#1548` inspector dedupe/resize, `#1549` 1-row sidebar & hover flyout card, `#1557` DAG cursor-anchored zoom & container drag pan, `#1568` stale-while-error banner & sidebar stale indicator) against the mock Linear server (`_plan-dag-mock.ts`, zero live Linear calls).
   - Update JSDoc intent comments (`Proves:` + `Steps:`) on every modified/added `test()` per Constitution § Test Intent Comments.

### Release & CI Reconciliation

- Confirm `scripts/release.sh`, `scripts/test-release.sh`, `.github/workflows/release.yml`, and `.github/SELF_HOSTED_MACOS.md` merge cleanly with zero regressions.
- Confirm `grid`-specific `.github/workflows/release-grid.yml`, `scripts/release-grid.sh`, `scripts/latest-release-tag.sh`, and `just release-grid` remain intact and `scripts/test-release.sh` passes.

### Memory Reconciliation

- Reconcile merge conflicts in:
  - `docs/memory/hexokit/configuration.md` (keep `linear.oauth_client_id`, `integration-branch`, and Grid canary home/port/board-retirement facts)
  - `docs/memory/hexokit/plan-machine.md` (combine Grid-native Plan Machine bindings with `#1568` rationing/OAuth PKCE/HostCache/stale-while-error, `#1551` post-reboot durability, `#1554` BranchMap/DoneAt/draft-PR, `#1548`/`#1557` DAG zoom & inspector dedupe/resize)
  - `docs/memory/hexokit/ui/routes-and-shell.md` (preserve pure Grid-native routes `/`, `/workspace`, `/plan/$id` while integrating Plan page updates)
  - `docs/memory/hexokit/ui/sidebar.md` (preserve `GridSidebar` + integrate `#1549` compact 1-row `PlansSection` + hover flyout card + `#1568` stale indicator)
- Verify auto-merged memory files (`layout-snapshots.md`, `operator-autopilot.md`, `operator-loop.md`, `operator-state.md`, `tmux-sessions.md`, `ui/keyboard-and-palette.md`) stay accurate and pass `fab docs-index --check`.

## Affected Memory

- `hexokit/configuration`: (modify) Reconcile `linear.oauth_client_id` and `integration-branch` merge mode alongside Grid canary config/port/board-retirement behavior.
- `hexokit/plan-machine`: (modify) Reconcile `#1568` Linear API rationing, shared `HostCache`, batched revision probes, OAuth 2.0 PKCE, and stale-while-error behavior with `SHL-128` Grid-native Plan Machine bindings and execution.
- `hexokit/operator-state`: (modify) Incorporate `#1551` 30m stale-workspace grace, open-PR & restorable-snapshot preservation, and `#1554` `BranchMap`/probe updates.
- `hexokit/operator-autopilot`: (modify) Incorporate `#1554` deferred `DoneAt` / auto-ready green draft PRs and `#1568` `integration-branch` enqueue fix.
- `hexokit/operator-loop`: (modify) Incorporate `#1568` batched bound-plan probes and `#1551` startup-ordered `HostLoop` alongside `ChannelGrid` workspace discovery.
- `hexokit/layout-snapshots`: (modify) Incorporate `#1551` post-reboot plan binding durability and `HasRestorableSnapshot`.
- `hexokit/tmux-sessions`: (modify) Incorporate `#1551` snapshot/layout preservation updates from `origin/main`.
- `hexokit/ui/routes-and-shell`: (modify) Preserve pure Grid-native route surface (`/`, `/workspace`, `/plan/$id`) while documenting merged `/plan/$id` stale-while-error banner, DAG zoom/pan, and inspector resize.
- `hexokit/ui/sidebar`: (modify) Preserve `GridSidebar` while documenting `#1549` 1-row compact `PlansSection` + row-hover flyout card (opening `/workspace/$workspace`) and `#1568` stale indicator.
- `hexokit/ui/keyboard-and-palette`: (modify) Incorporate `#1548`/`#1557` Plan palette/zoom updates from `origin/main`.

## Impact

- **Backend (`app/backend/`)**: `cmd/xk/` (`plan.go`, `plan_tick.go`, `cron_operator_loop.go`, `serve.go`, `doctor.go`), `api/` (`plans*.go`, `settings_test.go`), `internal/linear/` (new `oauth.go`, `ratelimit.go`, `cadence.go`, `cached_client.go`, updated `auth.go`, `cache.go`, `client.go`), `internal/operator/` (`gc.go`, `check_pane.go`, `check_probe.go`, `schema.go`), `internal/operatorloop/`, `internal/planmachine/`, `internal/autopilot/`, `internal/snapshot/`, `internal/settings/`, `internal/apphome/`.
- **Frontend (`app/frontend/`)**: `src/api/client.ts`, `src/components/grid/grid-sidebar-plans.tsx`, `src/components/sidebar/plans-section*.tsx`, `src/components/plan/` (`plan-page.tsx`, `dag-canvas.tsx`, `mobile-plan-view.tsx`, `use-plan-inspector-resize.ts`, tests), `src/components/plan-clear-queue/drawer.test.tsx`, `src/lib/plan-artifacts*.ts`, `src/lib/palette/plan*.ts`, `tests/e2e/plan-dag.spec.ts`, `tests/e2e/_plan-dag-mock.ts`, `tests/demo/`.
- **Release & CI**: `scripts/release.sh`, `scripts/test-release.sh`, `.github/workflows/release.yml`, `.github/SELF_HOSTED_MACOS.md` (with `release-grid.yml` / `release-grid.sh` preserved untouched).
- **Verification**: `just lint`, `just test-backend`, `just test-frontend`, `scripts/test-release.sh`, and relevant Playwright Plan/Grid E2E specs (`plan-dag.spec.ts` and Grid sidebar/workspace E2E specs) against mock Linear server only (zero live Linear API calls); `just demo` PR evidence if UI behavior changes on `grid` (compact `PLANS` sidebar, DAG zoom/pan, inspector dedupe/resize, stale banner).

## Open Questions

None — the SHL-131 brief, git merge-tree inspection, and upstream SHL-126/127/128 contracts fully determine the merge scope, conflict resolution rules, and verification requirements.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Perform a true `git merge origin/main` (preserving merge commit lineage) into a branch off `grid`, targeting PR base `grid` | Explicitly specified by SHL-131 brief ("Merge `origin/main` cleanly into branch `grid`", "Clean merge PR targeting `base_branch: grid`") | S:95 R:90 A:95 D:95 |
| 2 | Certain | Keep `app/frontend/src/components/sidebar/index.tsx` and `index.core.test.tsx` deleted during merge resolution | Explicitly required by SHL-127 upstream result ("zero legacy tmux workspace UI routes", legacy tmux sidebar removed) and SHL-131 conflict rules | S:95 R:95 A:95 D:95 |
| 3 | Certain | Wire `onOpenWorkspace` in `GridSidebarPlans` (`app/frontend/src/components/grid/grid-sidebar-plans.tsx`) to navigate to `/workspace/$workspace` | `#1549` added `onOpenWorkspace` to `<PlansSection>`'s hover flyout card; on `grid`, `/$server` is retired so the Grid-native route `/workspace/$workspace` is the only valid workspace target | S:80 R:90 A:90 D:85 |
| 4 | Certain | Combine `#1568`'s `HostCache`/`RateLimitGovernor`/`TokenProvider`/`PlanBatchProbe` and `#1551`'s `snapStore` wiring with `SHL-128`'s `ChannelGrid` workspace discovery and binding helpers in `plan.go`, `plan_tick.go`, `cron_operator_loop.go`, and `serve.go` | Explicitly mandated by SHL-131 conflict resolution rules | S:95 R:85 A:90 D:90 |
| 5 | Certain | Preserve `grid`'s `board_order` removal and channel-aware `port` `defFn` alongside `origin/main`'s `linear.oauth_client_id` and `integration-branch` merge mode in `internal/settings` | Follows from `SHL-109` (boards retired on Grid), `SHL-122` (Grid canary port default), and `#1568` (OAuth PKCE + integration-branch fix) | S:90 R:90 A:95 D:95 |
| 6 | Certain | All verification tests run strictly against the mock Linear server (`_plan-dag-mock.ts` / fake Go test clients) with zero live Linear calls | Explicitly required by SHL-131 acceptance criteria | S:95 R:95 A:95 D:95 |

6 assumptions (6 certain, 0 confident, 0 tentative, 0 unresolved).
