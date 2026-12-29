# Plan: Prune Dead Tmux UI/Xterm Plumbing & Full Pure-HexoMux Qualification

**Change**: 261229-ec1i-prune-tmux-ui-qualify-grid
**Intake**: `intake.md`

## Requirements

### Frontend: Dead Code Pruning

#### R1: Remove Unreachable Legacy Tmux UI Modules
The frontend source tree under `app/frontend/src/` SHALL remove all legacy tmux UI components, contexts, hooks, stores, libs, and `lib/palette/*` modules (along with their colocated `*.test.ts`/`*.test.tsx` unit tests) that are unreachable from `src/main.tsx`, `src/sw.ts`, and `src/viewer/main.ts`, while preserving exports still consumed by live Grid surfaces (`TtyOverflowMenu` and `TtyUsagePopover` consumed by `GridTerminalSurface`, `gui-surface.tsx` consumed by `GridGuiSurface`, `code-surface.tsx` consumed by `GridVscodeSurface`).

- **GIVEN** the pure Grid route table in `app/frontend/src/router.tsx` (`/`, `/workspace*`, `/grid*` redirects, `/plan/$id`, dev harnesses, and `NotFoundPage`)
- **WHEN** transitive import reachability is computed from `src/main.tsx`, `src/sw.ts`, and `src/viewer/main.ts`
- **THEN** zero orphaned legacy tmux UI source files remain under `app/frontend/src/`
- **AND** `just test-frontend`, `just build`, and `app/frontend` TypeScript compilation pass with zero broken imports.

### Frontend: Terminal Pruning

#### R2: Prune Dead Xterm.js Code Paths & Unused Addons While Preserving Host Operator Terminal
The frontend SHALL remove unused xterm.js packages (`@xterm/addon-search`, `@xterm/addon-progress`) from `app/frontend/package.json` and `app/frontend/pnpm-lock.yaml`, remove dead xterm.js helper modules and branches (`lib/terminal-visibility.ts`, dead xterm `SearchAddon` helpers in `lib/terminal-find.ts`, dead route-switch slide code in `lib/window-transition.ts`), and prune unused legacy route/board/layout props from `TerminalClient` (`hideTmuxStatus`, `onSessionNotFound`, `onFocusReady`, `searchAddonRef`, `onGridChange`, `onProgressChange`, `switchReceiptSource`, `clearOnRide`, `scrollLocked`, `scrollback`, `isolate`, `hidden`, `registerFocus`), while keeping `TerminalClient` + `@xterm/xterm` core addons + `RelayMux` functioning for `QuakeTerminal` and `PlanOperatorPane`.

- **GIVEN** the Host Operator window on `rk-daemon`/`rk-grid-daemon` mounted inside `QuakeTerminal` or `PlanOperatorPane`
- **WHEN** the user opens the quake drawer or Plan Operator tab
- **THEN** `TerminalClient` connects over `RelayMux`, renders terminal output with transparent/opaque theme support, handles link hover/click, focus, resize, and reconnect without errors
- **AND** `@xterm/addon-search` and `@xterm/addon-progress` are absent from `app/frontend/package.json` and `app/frontend/pnpm-lock.yaml`.

### Frontend: Plan Sidebar

#### R3: Grid-Native Plans Sidebar Bind Popover
`PlansSection` (`app/frontend/src/components/sidebar/plans-section.tsx`) SHALL populate its `Bind existing` workspace picker from non-protected live Grid workspaces (`useOptionalGridWorkspace()` falling back to `fetchGridHost()`), matching `PlanOperatorPane`, rather than reading legacy tmux `SessionContext.servers`.

- **GIVEN** an unbound Linear plan shown in `GridSidebar`'s `PlansSection` and at least one non-protected Grid workspace on the host (with zero non-infra tmux servers running)
- **WHEN** the user opens the plan's Bind popover in the sidebar
- **THEN** the popover lists the live Grid workspaces and clicking one binds the plan to that Grid workspace via `bindPlan`.

### Backend: CLI Diagnostics

#### R4: Channel-Aware `xk-grid doctor` (`hexomuxd` Primary, `tmux` Optional/Internal)
`runDoctorChecks()` in `app/backend/cmd/xk/doctor.go` SHALL probe `hexomuxd` (binary presence on `PATH`, bounded `hexomuxd --version` check via `exec.CommandContext`, read-only active `hexomux.sock` count under `apphome.MuxDir()`, and Grid SQLite store state) and adapt verdicts by `buildid.Current().Channel`:
- On `ChannelGrid` (`xk-grid doctor`), `hexomuxd` MUST run first as the primary check: missing `hexomuxd` MUST fail doctor (`OK: false`, exit 1) with an install hint referencing `shllai/hexomux`. `tmux` MUST be treated as optional/internal: when absent, `tmux` reports `OK: true` with an optional/internal note and does not fail doctor, and tmux-only secondary checks (`tmux guard`, `tmux config`, `legacy tmux options`, `ephemeral servers`, `locale` daemon probe) degrade cleanly with `OK: true`.
- On `ChannelStable` (`xk doctor`), `tmux` MUST remain the primary verdict-flipping check and `hexomuxd` MUST report as informational/optional (`OK: true` even when absent).

- **GIVEN** a `ChannelGrid` binary (`xk-grid doctor`) on a host with `hexomuxd` on `PATH` and without `tmux` on `PATH`
- **WHEN** `xk-grid doctor` and `xk-grid doctor --json` run
- **THEN** `hexomuxd` appears first with `OK: true` and its version + active daemon count, `tmux` reports `OK: true` noting optional/internal usage, and the overall verdict is `ok: true` (exit 0).
- **GIVEN** a `ChannelGrid` binary on a host without `hexomuxd` on `PATH`
- **WHEN** `xk-grid doctor` runs
- **THEN** `hexomuxd` reports `[FAIL]` with a remediation hint referencing `shllai/hexomux` and the command exits 1.
- **GIVEN** a `ChannelStable` binary (`xk doctor`) without `hexomuxd` on `PATH`
- **WHEN** `xk doctor` runs with `tmux` present
- **THEN** `hexomuxd` reports `OK: true` (informational) and does not fail the verdict.

### Backend & Frontend: Host Health

#### R5: Additive `/api/health` Runtime Capabilities & `HostOverviewPage` / `SystemCard` Health Hierarchy
`GET /api/health` (`app/backend/api/health.go`) SHALL include additive, request-derived `hexomux` (`available`, `version`, `running`) and `tmux` (`available`, `version`, `optional`) capability objects computed with bounded `exec.CommandContext` timeouts and read-only socket enumeration (no new HTTP route, no daemon spawning). `SystemCard` (`app/frontend/src/components/system-card.tsx`) inside `HostOverviewPage`'s `Host Health` zone SHALL display `hexomuxd` prominently as the primary runtime row above internal sibling-service rows (`jobs`, `code-server`), and display `tmux` explicitly labelled as optional/internal.

- **GIVEN** a running HexoKit Grid daemon serving `/` (`HostOverviewPage`)
- **WHEN** the user views the `Host Health` zone on `/`
- **THEN** `SystemCard` displays `hexomuxd` as the primary runtime row (with version/active-daemon status and Grid store health) above `jobs` and `code-server`, and displays `tmux` labelled as optional/internal
- **AND** `GET /api/health` returns `200` with `hexomux` and `tmux` fields alongside all existing fields (`status`, `hostname`, `tunnel`, `os`, `channel`, etc.).

### Backend: Compatibility Invariant

#### R6: Preserve Required Backend Sibling-Supervision Helpers
Backend tmux packages and daemon supervision helpers required by `rk-grid-daemon`, `rk-jobs`, `rk-code-server`, `rk-gui`, `rk-openai-mcp`, `rk-gh-hooks`, `_rk-operator`, `/ws/terminals`, and `POST /api/grid/import-tmux` SHALL remain intact and passing all backend tests.

- **GIVEN** the pruned `grid` branch after SHL-129 changes
- **WHEN** `just test-backend` and `go test -race` run
- **THEN** daemon sibling supervision, Host Operator startup, `/ws/terminals`, and `import-tmux` tests all pass without regression.

### Testing & Qualification

#### R7: End-to-End Pure-HexoMux Verification & `just demo` PR Evidence
The repository SHALL include end-to-end Playwright web E2E (`app/frontend/tests/e2e/grid-pure-hexomux.spec.ts`), Electron shell E2E (`app/desktop/tests/e2e/grid-pure-hexomux.spec.ts`), and `just demo` evidence specs (`app/backend/tests/demo/grid-doctor-health.demo`, `app/frontend/tests/demo/grid-pure-hexomux.demo.ts`, `app/desktop/tests/demo/grid-pure-hexomux.demo.ts`) covering fresh start → Host Health (`hexomuxd` primary) → create Grid workspace → mixed surfaces (live `GridTerminal` over `hexomuxd` + webview + secondary surface) → Plan DAG → `Chart in Tab` → pure HexoMux Grid tab focus, and full CI qualification (`just lint`, `just test-release`, `just test-backend`, `just test-frontend`, `just test-demo`, Playwright E2E, `just build`, and desktop checks) SHALL pass.

- **GIVEN** the isolated throwaway test rig (`just test-e2e`, Electron E2E, and `just demo`)
- **WHEN** the pure-HexoMux web E2E, Electron shell E2E, CLI demo, web desktop+mobile demo, and Electron shell demo execute
- **THEN** every test passes and produces valid recordings/transcripts for desktop, mobile, Electron shell, and CLI.

### Non-Goals

- Migrating the singleton Host Operator (`rk-daemon/_rk-operator`) off tmux onto `hexomuxd` — out of scope for PG6; `TerminalClient` stays trimmed solely for Host Operator.
- Removing backend `internal/tmux/` or `POST /api/grid/import-tmux` — explicitly preserved for sibling supervision and optional read-only tmux import.

### Design Decisions

#### Retain Trimmed `TerminalClient` for Host Operator Only
**Decision**: Keep `TerminalClient`, `RelayMux`, and core `@xterm/xterm` addons solely for `QuakeTerminal` and `PlanOperatorPane`, while removing `@xterm/addon-search`, `@xterm/addon-progress`, `terminal-visibility.ts`, and all dead route/board/layout xterm props.
**Why**: Both `QuakeTerminal` and `PlanOperatorPane` connect to the singleton Host Operator tmux window on `rk-daemon`/`rk-grid-daemon`, which SHL-129 explicitly preserves. Pruning dead addons and unused branches shrinks the xterm footprint without breaking Host Operator.
**Rejected**: Deleting `terminal-client.tsx` and `@xterm/xterm` entirely — would break `QuakeTerminal` and `PlanOperatorPane` since Host Operator still runs on the daemon tmux sibling socket.
*Introduced by*: 261229-ec1i-prune-tmux-ui-qualify-grid

#### Channel-Aware Doctor & Additive `/api/health` Runtime Capabilities
**Decision**: Gate `hexomuxd`-primary / `tmux`-optional doctor verdicts on `buildid.Current().Channel == buildid.ChannelGrid`, and expose `hexomux` + `tmux` capability summaries additively on `GET /api/health`.
**Why**: Follows the established `buildid.Current().Channel` seam across `cmd/xk/` and Constitution II/IV (derived at request time, no new HTTP routes) while keeping `ChannelStable` behavior and tests completely intact.
**Rejected**: Unconditionally making `tmux` optional on both channels (would weaken `xk doctor` on stable tmux installs) or adding a new `/api/health/runtime` route (violates Constitution IV minimal surface area).
*Introduced by*: 261229-ec1i-prune-tmux-ui-qualify-grid

## Tasks

### Phase 1: Frontend Dead Code & Xterm Pruning

- [x] T001 Remove unreachable legacy tmux UI components, contexts, hooks, stores, libs, and zero-caller `lib/palette/*` modules (plus colocated `*.test.ts`/`*.test.tsx` files) under `app/frontend/src/`, preserve `TtyOverflowMenu` and `TtyUsagePopover` consumed by `app/frontend/src/components/grid/surfaces/grid-terminal-surface.tsx` (pruning unused `MinimalTerminal` exports in `app/frontend/src/components/minimal-terminal.tsx`), and run a transitive reachability sweep from `src/main.tsx`, `src/sw.ts`, and `src/viewer/main.ts` to confirm zero orphaned legacy tmux UI modules remain <!-- R1 -->
- [x] T002 Remove `@xterm/addon-search` and `@xterm/addon-progress` from `app/frontend/package.json` and `app/frontend/pnpm-lock.yaml`, trim dead xterm `SearchAddon` helpers from `app/frontend/src/lib/terminal-find.ts`, remove `app/frontend/src/lib/terminal-visibility.ts` and dead route-switch slide code in `app/frontend/src/lib/window-transition.ts` (plus unused CSS rules if zero callers remain), and prune dead legacy route/board/layout props and branches from `app/frontend/src/components/terminal-client.tsx` while updating `terminal-client.test.tsx`, `terminal-find.test.ts`, `quake-terminal.test.tsx`, and `plan-page.test.tsx` <!-- R2 -->
- [x] T003 [P] Update `app/frontend/src/components/sidebar/plans-section.tsx` and `app/frontend/src/components/sidebar/plans-section.test.tsx` so the `Bind existing` popover sources non-protected live Grid workspaces from `useOptionalGridWorkspace()` / `fetchGridHost()` instead of legacy tmux `SessionContext.servers` <!-- R3 -->

### Phase 2: Backend & Host Health (`hexomuxd` Primary, `tmux` Optional/Internal)

- [x] T004 [P] Update `app/backend/cmd/xk/doctor.go` and `app/backend/cmd/xk/doctor_test.go` to add a seam-tested `hexomuxd` check (binary presence, bounded `hexomuxd --version`, active socket count under `apphome.MuxDir()`, Grid SQLite store state) running first and verdict-flipping on `ChannelGrid` (informational on `ChannelStable`), and treat `tmux` (and tmux-only secondary checks when `tmux` is absent) as optional/internal `OK: true` on `ChannelGrid` while preserving `ChannelStable` verdicts <!-- R4 -->
- [x] T005 [P] Update `app/backend/api/health.go` and `app/backend/api/health_test.go` to include additive request-derived `hexomux` (`available`, `version`, `running`) and `tmux` (`available`, `version`, `optional`) capability objects using bounded `exec.CommandContext` timeouts and read-only socket enumeration while preserving all backend sibling-supervision helpers <!-- R5, R6 -->
- [x] T006 Update `app/frontend/src/api/client.ts`, `app/frontend/src/components/system-card.tsx`, `app/frontend/src/components/host-overview-page.tsx`, `app/frontend/src/components/system-card.test.tsx`, `app/frontend/src/components/host-overview-page.test.tsx`, `app/frontend/tests/e2e/host-system-card.spec.ts`, and `app/frontend/tests/e2e/host-health-home.spec.ts` to render `hexomuxd` as the primary runtime row and `tmux (optional)` as an optional/internal row in the `Host Health` zone <!-- R5 -->

### Phase 3: End-to-End Pure-HexoMux Verification & `just demo` Specs

- [x] T007 Add web Playwright E2E spec `app/frontend/tests/e2e/grid-pure-hexomux.spec.ts` (with Constitution `Proves:`/`Steps:` JSDoc comments) exercising fresh start on `/` (Host Health shows `hexomuxd` primary and `tmux` optional) → create Grid workspace → mixed surfaces (live `GridTerminal` over `hexomuxd` + `GridWebviewSurface` loopback stub + secondary surface) → Plan DAG (`/plan/$id` with mock Linear) → `Chart in Tab` → pure HexoMux Grid workspace tab focus <!-- R7 -->
- [x] T008 Add Electron shell E2E spec `app/desktop/tests/e2e/grid-pure-hexomux.spec.ts` (with `Proves:`/`Steps:` JSDoc comments) exercising Host Health → create Grid workspace → live `GridTerminal` + native `WebContentsView` (`runkitShell.web`) mixed surface → Plan DAG → `Chart in Tab` → pure HexoMux Grid tab in the compiled Electron shell <!-- R7 -->
- [x] T009 [P] Add `just demo` specs: `app/backend/tests/demo/grid-doctor-health.demo` (CLI transcript), `app/frontend/tests/demo/grid-pure-hexomux.demo.ts` (desktop + mobile web recordings), and `app/desktop/tests/demo/grid-pure-hexomux.demo.ts` (Electron shell Xvfb recording) <!-- R7 -->

### Phase 4: Full CI Qualification

- [x] T010 Run full local qualification and resolve any failures: `just lint`, `just test-release`, `just test-backend` (including `-race` on touched Go packages), `just test-frontend`, `just test-demo`, `just build`, web Playwright E2E (`just test-e2e`), desktop typecheck/tests/Electron E2E, and smoke-run `just demo grid-doctor-health` and `just demo grid-pure-hexomux` <!-- R1, R2, R3, R4, R5, R6, R7 -->

## Execution Order

- T001 and T002 should run sequentially on `app/frontend/` (T002 touches `package.json`, `terminal-client.tsx`, and shared test files after T001 clears dead modules).
- T003, T004, and T005 are independent and parallelizable.
- T005 blocks T006 (frontend `/api/health` typing and `SystemCard` consumption depend on the backend `/api/health` shape).
- T006 blocks T007, T008, and T009 (E2E and demo specs assert the new `Host Health` `hexomuxd`-primary display).
- T001–T009 block T010 (full qualification runs once all implementation and test/demo files are in place).

## Acceptance

### Functional Completeness

- [ ] A-001 R1: Zero unreachable legacy tmux UI modules remain under `app/frontend/src/`, while `TtyOverflowMenu`, `TtyUsagePopover`, `GuiSurface`, and `CodeSurface` remain intact for live Grid surfaces.
- [ ] A-002 R2: `@xterm/addon-search` and `@xterm/addon-progress` are removed from `app/frontend/package.json` and `app/frontend/pnpm-lock.yaml`, `terminal-visibility.ts` and dead `terminal-client.tsx` / `terminal-find.ts` / `window-transition.ts` paths are pruned, and `QuakeTerminal` and `PlanOperatorPane` continue rendering Host Operator cleanly.
- [ ] A-003 R3: `PlansSection`'s `Bind existing` popover lists non-protected live Grid workspaces from `GridWorkspaceContext` / `fetchGridHost()` and binds plans without relying on tmux `SessionContext.servers`.
- [ ] A-004 R4: `xk-grid doctor` (`ChannelGrid`) runs `hexomuxd` first as a verdict-flipping primary check and treats `tmux` (and tmux-only secondary checks when `tmux` is absent) as optional/internal `OK: true`; `xk doctor` (`ChannelStable`) preserves `tmux` as primary and reports `hexomuxd` as informational `OK: true`.
- [ ] A-005 R5: `GET /api/health` returns additive `hexomux` and `tmux` capability objects derived at request time with bounded timeouts, and `SystemCard` in `HostOverviewPage`'s `Host Health` zone renders `hexomuxd` as the primary runtime row and `tmux` labelled as optional/internal.
- [ ] A-006 R6: All backend tmux sibling-supervision helpers (`rk-grid-daemon`, `rk-jobs`, `rk-code-server`, `rk-gui`, `rk-openai-mcp`, `rk-gh-hooks`, `_rk-operator`), `/ws/terminals`, and `POST /api/grid/import-tmux` remain intact and passing.
- [ ] A-007 R7: Web Playwright E2E (`app/frontend/tests/e2e/grid-pure-hexomux.spec.ts`), Electron shell E2E (`app/desktop/tests/e2e/grid-pure-hexomux.spec.ts`), and `just demo` specs (`grid-doctor-health.demo`, `grid-pure-hexomux.demo.ts` web + shell) exist, carry Constitution `Proves:`/`Steps:` comments, and pass end-to-end.

### Behavioral Correctness

- [ ] A-008 R4: Unit tests in `app/backend/cmd/xk/doctor_test.go` verify `ChannelGrid` passes with `hexomuxd` present and `tmux` absent, fails with `hexomuxd` absent, and `ChannelStable` passes with `tmux` present and `hexomuxd` absent.
- [ ] A-009 R5: Unit tests in `app/backend/api/health_test.go` and `app/frontend/src/components/system-card.test.tsx` plus E2E `host-system-card.spec.ts` / `host-health-home.spec.ts` verify `hexomuxd`-primary and `tmux`-optional health rendering on desktop and mobile.
- [ ] A-010 R3: Unit tests in `app/frontend/src/components/sidebar/plans-section.test.tsx` verify Grid workspace listing and binding with empty tmux `SessionContext.servers`.

### Removal Verification

- [ ] A-011 R1: Deleted legacy tmux UI components/hooks/libs/palette modules and their colocated tests have zero dangling imports or references in `app/frontend/`, `app/desktop/`, or `app/backend/`.
- [ ] A-012 R2: `@xterm/addon-search`, `@xterm/addon-progress`, and `lib/terminal-visibility.ts` have zero remaining references across `app/frontend/`.

### Scenario Coverage

- [ ] A-013 R7: Full CI suite passes: `just lint`, `just test-release`, `just test-backend` (with `-race` on touched packages), `just test-frontend`, `just test-demo`, `just build`, Playwright E2E (`just test-e2e`), and desktop checks (Electron E2E + typecheck).
- [ ] A-014 R7: `just demo` produces clean recordings/transcripts for CLI (`grid-doctor-health`), web desktop+mobile (`grid-pure-hexomux`), and Electron shell (`grid-pure-hexomux`).

### Edge Cases & Error Handling

- [ ] A-015 R4: On `ChannelGrid`, when `hexomuxd` is missing or errors on `--version`, `xk-grid doctor` exits 1 with an actionable `shllai/hexomux` hint; when `hexomuxd` is present and `apphome.MuxDir()` does not yet exist, active daemon count reports `0` cleanly without error.
- [ ] A-016 R5: When `hexomuxd` is unavailable or `fetchGridHost()` reports a non-`ok` store state, `SystemCard` surfaces the degraded `hexomuxd` status clearly without crashing `HostOverviewPage`.

### Code Quality

- [ ] A-017 Pattern consistency: New Go subprocess calls (`hexomuxd --version`, `tmux -V`) use `exec.CommandContext` with explicit argument slices and bounded timeouts (Constitution I & Process Execution); new doctor checks follow the injectable seam pattern in `doctor.go` and never shell out in tests.
- [ ] A-018 Type narrowing & anti-patterns: Frontend edits use type narrowing over `as` casts, introduce no client polling (`setInterval`), add no new HTTP routes (Constitution IV), and include no comment narration or PR/change-ID citations in code comments.
- [ ] A-019 Test integrity: Every new or modified Playwright `test()` in `app/frontend/tests/e2e/` and `app/desktop/tests/e2e/` carries a `Proves:` / `Steps:` JSDoc block and file-header setup comment per Constitution § Test Intent Comments.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Retain trimmed `TerminalClient` + `@xterm/xterm` core addons for `QuakeTerminal` and `PlanOperatorPane`, removing `@xterm/addon-search`, `@xterm/addon-progress`, `terminal-visibility.ts`, and dead route/board xterm props | Only live callers on `grid` target the singleton Host Operator on `rk-daemon`/`rk-grid-daemon`, explicitly preserved by SHL-129 | S:90 R:85 A:95 D:90 |
| 2 | Certain | Delete all unreachable legacy tmux UI modules and colocated tests while preserving `TtyOverflowMenu` and `TtyUsagePopover` used by `GridTerminalSurface` | Transitive reachability from `main.tsx`, `sw.ts`, and `viewer/main.ts` proves zero live callers; preserving the two reused exports avoids regressions | S:90 R:90 A:95 D:90 |
| 3 | Certain | Preserve backend tmux sibling-supervision helpers (`rk-grid-daemon`, `code-server`, `gui`, `rk-jobs`, `rk-openai-mcp`, `rk-gh-hooks`, `_rk-operator`, `/ws/terminals`, `import-tmux`) | Explicitly mandated by SHL-129 scope | S:95 R:90 A:95 D:95 |
| 4 | Confident | Gate `hexomuxd`-primary / `tmux`-optional doctor behavior on `buildid.Current().Channel == buildid.ChannelGrid` | Matches existing `buildid.ChannelGrid` usage across `cmd/xk/` and preserves `ChannelStable` verdicts and unit tests | S:80 R:85 A:80 D:70 |
| 5 | Confident | Expose `hexomux` and `tmux` capability summaries additively on `GET /api/health` and display them in `SystemCard` on `HostOverviewPage` | Satisfies Constitution II (derived at request time) and IV (no new route) while keeping existing `/api/health` callers backward-compatible | S:80 R:85 A:80 D:70 |
| 6 | Certain | Source `PlansSection` Bind popover workspaces from `GridWorkspaceContext` / `fetchGridHost()` instead of tmux `SessionContext.servers` | Resolves the deferred SHL-131 caveat and makes sidebar Plan binding pure Grid-native | S:70 R:85 A:85 D:75 |
| 7 | Certain | Add dedicated pure-HexoMux web E2E, Electron shell E2E, and CLI/web/shell `just demo` specs | Directly satisfies SHL-129 acceptance and Constitution § PR Evidence | S:90 R:85 A:90 D:85 |

7 assumptions (5 certain, 2 confident, 0 tentative).
