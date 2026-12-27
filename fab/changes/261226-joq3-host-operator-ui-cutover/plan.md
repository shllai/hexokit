# Plan: Host Operator UI Cutover

**Change**: 261226-joq3-host-operator-ui-cutover
**Intake**: `intake.md`

## Requirements

### UI Sidebar & Boards: Retirement of FleetStrip, Role Boards, and Pinned WORK Operator Rows

#### R1: Remove `FleetStrip` and Built-in Role Boards (`/board/conductors`, `/board/operators`)
The frontend MUST remove `FleetStrip` from `Sidebar`, retire built-in role boards (`Conductors` and `Operators`) across `BoardPage`, `HostOverviewPage`, `CommandPalette`, `TopBar`, and `keybindings.ts`, and render `NotFoundPage` if a viewer navigates directly to `/board/conductors` or `/board/operators` (case-insensitive).

- **GIVEN** any route mounting `<Sidebar>` on desktop or mobile (375 px)
- **WHEN** the sidebar renders
- **THEN** no `FleetStrip` (`data-testid="fleet-strip"`) renders, and the vertical section order is `PLANS` → `BOARDS` → `WORK`
- **AND GIVEN** the Host Overview (`/`) `BOARDS` zone, board switcher, or Command Palette (`⌘K`)
- **WHEN** boards are listed
- **THEN** only user-pinned boards appear (no `Conductors` or `Operators` entries, and no `board-switch-conductors` / `board-switch-operators` shortcuts)
- **AND GIVEN** a viewer navigates to `/board/conductors` or `/board/operators`
- **WHEN** `BoardPage` resolves the route param
- **THEN** `NotFoundPage` renders instead of a role board or an empty pinned board

#### R2: Remove Pinned Per-Workspace Operator & Placeholder Rows from `WORK`
`ServerGroupInner` in `app/frontend/src/components/sidebar/index.tsx` MUST NOT render pinned per-workspace `operator` window rows, `operator-note-pulse`, or `operator-placeholder-row` rows inside `WORK` workspace groups. Hidden `_rk-operator` and legacy `_rk-conductor` sessions MUST remain filtered from `visibleSessions` while staying present in `sessionsByServer` for `findOperatorWindow` and direct window routing.

- **GIVEN** a `WORK` workspace group with or without a legacy per-workspace operator window
- **WHEN** the group is expanded in the sidebar
- **THEN** neither a pinned operator `WindowRow`, nor `data-testid="operator-note-pulse"`, nor `data-testid="operator-placeholder-row"` renders inside `WORK`
- **AND** worker rows retain their `monitored` watched-underbar and flyout `opr` register

### Backend API: Host-Wide Activity & Cron Read Aggregation

#### R3: Host-Wide `GET /api/operator/activity?server=all` and `GET /api/cron?server=all`
`GET /api/operator/activity` and `GET /api/cron` SHALL accept `server=all` (in addition to single workspace slugs) to return host-wide merged views without client N-way fan-out:
- `GET /api/operator/activity?server=all` MUST merge all `operator/loop.log` entries across all workspaces and `_rk-host` in newest-first order (capped at `maxActivityRows`), populate each row's `server` field (`json:"server,omitempty"`), join check/run records from that row's runs dir, and include live in-flight or queued runs across `rk-daemon/_rk-operator`.
- `GET /api/cron?server=all` MUST merge entries and deliveries across every server cron file under `cronDir`, populate each entry and delivery's `server` field (`json:"server,omitempty"`), and sort deliveries newest-first (capped at `maxCronDeliveries`).

- **GIVEN** loop log entries across `ws-a`, `ws-b`, and `_rk-host`
- **WHEN** a client requests `GET /api/operator/activity?server=all`
- **THEN** the response is HTTP 200 with newest-first rows from all scopes, each row carrying its owning `server` name, and expanding a row fetches `/api/operator/runs/{row.server}/{id}/brief|log`
- **AND GIVEN** cron entries and deliveries across `ws-a` and `ws-b`
- **WHEN** a client requests `GET /api/cron?server=all`
- **THEN** the response is HTTP 200 containing merged entries and newest-first deliveries, each carrying its owning `server`

### Quake Drawer & Host Operator Target: Singleton `rk-daemon` Targeting, Route Chips & Scope Filter

#### R4: Singleton Host Operator Resolution & Always-On `rk-daemon` SSE Attachment
`QuakeTerminal`, `QuakeLauncher`, `QuakeTerminalTongue`, `LayoutCommandPalette`, and `PlanOperatorPane` MUST resolve the singleton Host Operator exclusively from `DAEMON_SERVER` (`"rk-daemon"`), attaching `DAEMON_SERVER` via `attachServer(DAEMON_SERVER)` on app-shell mount so Host Operator presence and live state are available on every route.

- **GIVEN** a viewer cold-loads `/$server/$window`, `/plan/$id`, or `/`
- **WHEN** the Host Operator is running in `rk-daemon/_rk-operator`
- **THEN** `QuakeLauncher` shows its live state dot, `⌘J` opens the `rk-daemon` Host Operator terminal stream, compose drafts persist across route switches under `(DAEMON_SERVER, windowId)`, and file paste/drop uploads to `DAEMON_SERVER`'s `_rk-operator` session
- **AND GIVEN** no Host Operator is running on `rk-daemon`
- **WHEN** the user clicks `Start operator` in the Quake Drawer or embedded `/plan/$id` Operator tab
- **THEN** `POST /api/operator/start` runs (passing route server & viewed window when on a terminal route for `--dir` derivation), pending stays active until `findOperatorWindow(sessionsByServer.get("rk-daemon"))` observes the new window (or 409 `operator_exists`), and no workspace operator `<select>` picker or `⤢ Open Operators board` button renders in the drawer header

#### R5: Auto-Attached Dismissible Route Context Chip (`server/@N`, `Plan: <name>`, or host-wide on `/`)
The `⌘J` Quake Drawer and embedded `/plan/$id` Operator compose bar MUST derive and auto-attach an ephemeral, dismissible route context chip from the active route:
- On `/$server/$window` (and `?from=` on mobile operator route): `{ kind: "window", server, windowId, name }` rendered as `from: {server}/{windowId} "{name}"`; sends ride `POST /api/windows/{windowId}/operator-request?server={server}` (`template: "user-message"`).
- On `/plan/$id`: `{ kind: "plan", slugId, name, workspace }` rendered as `Plan: {name}`; sends ride `sendToWindow(DAEMON_SERVER, operatorWindowId, formatPlanContextMessage(ctx, text), "submit", "agent", { append: true })`.
- On `/`, `/$server`, or `/board/$name`: `null` context; no chip renders, a quiet `host-wide` status cue renders (`data-testid="quake-terminal-host-wide"`), and sends ride direct `sendToWindow`.
- Dismissing a chip with `✕` switches sends to direct `sendToWindow` and surfaces `+ Re-attach context` (`data-testid="quake-terminal-context-restore"`); re-opening the drawer or navigating to a different route context re-attaches automatically.

- **GIVEN** the `⌘J` Quake Drawer opens on `/p2p/@63`
- **WHEN** the user types a message and presses Enter
- **THEN** the chip `from: p2p/@63 "…"` is visible and `POST /api/windows/@63/operator-request?server=p2p` fires with `template: "user-message"`
- **AND WHEN** the user clicks `✕` to dismiss the chip and sends again
- **THEN** `+ Re-attach context` appears and the send goes directly via `sendToWindow("rk-daemon", operatorWindowId, text, "submit", "agent", { append: true })`
- **AND GIVEN** the `⌘J` Quake Drawer opens on `/plan/$id`
- **THEN** the chip `Plan: {planName}` attaches automatically and sends carry the structured plan header to `rk-daemon`'s Host Operator
- **AND GIVEN** the `⌘J` Quake Drawer opens on `/`
- **THEN** no context chip renders, `host-wide` is shown, and sends go direct

#### R6: `Current workspace | All` Scope Filter Across `Tasks | Activity | Cron`
On the `Tasks`, `Activity`, and `Cron` segments of `QuakeTerminal` (and `PlanOperatorPane`), the UI MUST render a `Current workspace | All` scope toggle (`data-testid="quake-scope-filter"`):
- Defaults to `Current workspace` when a regular workspace context resolves (`routeServer` on `/$server*`, or `detail.workspaces[0]` on bound `/plan/$id`, excluding `rk-daemon`); defaults to `All` (with `Current workspace` disabled/hidden) on `/`, unbound `/plan/$id`, `/board/$name`, or `rk-daemon`.
- **Tasks (`All`)** aggregates `operatorTracked` across all workspaces in `sessionsByServer` + `DAEMON_SERVER`, deduplicating host-wide watches by `id`, displaying a workspace badge per row, surfacing a combined `NeedsYouBand`, and navigating worker row clicks to `/$rowServer/$windowId`.
- **Activity (`All`)** reads `GET /api/operator/activity?server=all` (refreshing on `sessionsByServer` SSE updates, never polling), displays a workspace pill on each fire row, fetches run briefs/logs from each row's `server`, and posts `Check now` to `POST /api/operator/wake { server: "" }`.
- **Cron (`All`)** reads `GET /api/cron?server=all` (refreshing on `sessionsByServer` SSE updates, never polling), displays a workspace pill per entry/delivery, and routes row mutations (`mute`, `pin`, `edit`, `delete`) to each entry's owning `server`.

- **GIVEN** the `⌘J` Quake Drawer opens on `/p2p/@63` and switches to `Tasks`, `Activity`, or `Cron`
- **WHEN** `Current workspace` is active
- **THEN** only `p2p` items/activity/crons render
- **AND WHEN** the user clicks `All`
- **THEN** items/activity/crons across all workspaces render with per-row workspace badges, and clicking a worker row on `hexokit` navigates to `/hexokit/$windowId` and collapses the drawer

### Plan Machine: Embedded `/plan/$id` Operator Tab (Desktop & Mobile 375 px)

#### R7: Embedded `DAG | Operator` (Desktop) and `Frontier | Graph | Operator` (Mobile 375 px) Tab on `/plan/$id`
`PlanPage` (desktop) MUST render a `DAG | Operator` segmented tablist (`data-testid="plan-view-tabs"`) in the plan header, and `MobilePlanView` (mobile 375 px) MUST render a `Frontier | Graph | Operator` segmented tablist (`min-h-[36px]` coarse targets, zero horizontal overflow). Selecting `Operator` MUST mount `<PlanOperatorPane />` backed by the singleton Host Operator on `rk-daemon`, pre-scoped to the plan, with internal `Terminal | Tasks | Activity | Cron` segments, docked compose carrying the dismissible `Plan: {project.name}` chip, and **full usability when the plan is unbound** (`detail.workspaces.length === 0`, displaying an unbound Wave 0 banner with an inline `Bind workspace` action).

- **GIVEN** an unbound plan on `/plan/$id` (desktop or 375 px mobile)
- **WHEN** the user switches to the `Operator` tab
- **THEN** the `PlanOperatorPane` renders the unbound banner (`data-testid="plan-operator-unbound-banner"`), the live `rk-daemon` Host Operator terminal (or `Start operator` button if stopped), the `Plan: {name}` context chip, and compose input ready for Wave 0 brainstorming without requiring a bound workspace
- **AND GIVEN** the user clicks **Discuss with Operator** in `IssueInspector` (desktop or mobile bottom sheet) or runs `Plan: Discuss with Operator` in `⌘K` while on `/plan/$id`
- **THEN** the view switches to the `Operator` tab (closing any mobile inspector sheet), pre-fills the Host Operator compose input with `buildDiscussPrompt(detail, selectedIssue)` without auto-sending, and focuses the compose textarea

#### R8: Keyboard & Command Palette Parity (Constitution V)
`buildPlanPageActions` (`app/frontend/src/lib/palette/plan.ts`) MUST register `Plan: Switch to DAG view` and `Plan: Switch to Operator tab` on `/plan/$id`. Global palette actions (`Operator: Spawn task…`, `Operator: Find discussion…`, `Operator: Start operator`, `Operator: Check now`, and the `Ask operator:` fallback row) MUST gate on the singleton Host Operator on `rk-daemon` (`DAEMON_SERVER`) rather than per-workspace operator windows.

- **GIVEN** `/plan/$id` is open
- **WHEN** the user opens `⌘K`
- **THEN** `Plan: Switch to DAG view` and `Plan: Switch to Operator tab` are listed and switch tabs on selection
- **AND GIVEN** a regular workspace route where only `rk-daemon`'s Host Operator is running
- **WHEN** the user opens `⌘K`
- **THEN** `Operator: Spawn task…`, `Operator: Find discussion…`, and the `Ask operator:` fallback row are available (and `Operator: Start operator` is omitted while running, listed when stopped)

### Verification & PR Evidence

#### R9: Unit Tests, Playwright E2E Tests, and `just demo` Desktop & Mobile Recordings
All new and changed backend and frontend behavior MUST have automated unit test coverage, Playwright E2E tests (with Constitution § Test Intent Comments) covering both desktop (1280×800) and mobile (375×812), and a committed `app/frontend/tests/demo/host-operator-ui.demo.ts` spec verified via `just demo host-operator-ui --before`.

- **GIVEN** the completed cutover
- **WHEN** `just test-backend`, `just test-frontend`, affected `just test-e2e` specs, and `just demo host-operator-ui --before` run
- **THEN** all tests pass and desktop + mobile Before/After videos are produced in `.demo/`

### Non-Goals

- Top-level `PLANS` sidebar section, unbound plan discovery, and workspace `◈` badges — already shipped in `SHL-29` (`261226-a36s`).
- Simplified two-path Issue Inspector & Clear Queue, Gate Preview Artifact modal, and `stuck_agent` pane tail — already shipped in `261226-u403`.
- Backend singleton Host Operator launcher, `xk conductor` alias, `state.yaml`, and `HostLoop` — already shipped in `SHL-24` (`261226-kgra`) and `261226-curb`.
- Removing read-only backend `_rk-conductor` hidden-session filtering or `tmux.ParseReservedBoardName` — retained for safe pre-upgrade compatibility.

### Deprecated Requirements

#### `FleetStrip` and Built-in Conductors / Operators Role Boards
**Reason**: Conductor is unified into the singleton Host Operator on `rk-daemon` (`SHL-16`, `SHL-24`), and `SHL-19` / `SHL-21` Option A retired `/board/conductors`, `/board/operators`, `FleetStrip`, and `⌘O`/`⇧⌘O` role-board toggles.
**Migration**: Users access the singleton Host Operator via `⌘J` Quake Drawer from any route or via the embedded `Operator` tab inside `/plan/$id`.

#### Pinned Per-Workspace `operator` & `operator-placeholder` Sidebar Rows in `WORK`
**Reason**: Workspaces no longer own individual operators; pinned per-workspace rows consumed ~130 px and duplicated the top-bar Operator launcher / `⌘J` drawer.
**Migration**: Top-bar `Operator` launcher (`QuakeLauncher`), mobile tongue (`QuakeTerminalTongue`), `⌘J` Quake Drawer, and `/plan/$id` `Operator` tab.

### Design Decisions

#### Server-side `?server=all` aggregation for Activity and Cron vs client-side Tasks aggregation
**Decision**: Extend `GET /api/operator/activity` and `GET /api/cron` to accept `server=all` and return merged rows tagged with `server`, while `Tasks` (`All` mode) aggregates `operatorTracked` client-side from the already-live `sessionsByServer` SSE map (deduplicating host-wide items by `id`).
**Why**: `sessionsByServer` already holds every workspace's `operatorTracked` slice in memory via SSE, so Tasks needs zero extra HTTP calls; Activity and Cron require HTTP reads, so `?server=all` avoids N-way client fan-out on every SSE tick while staying strictly additive and read-only.
**Rejected**: Fanning out `N` parallel `GET /api/operator/activity?server=<ws>` and `GET /api/cron?server=<ws>` fetches from the browser on every SSE tick (wasteful, racy partial failures, loses cross-workspace chronological cap).
*Introduced by*: 261226-joq3-host-operator-ui-cutover

#### Retired `/board/conductors` and `/board/operators` routes render `NotFoundPage`
**Decision**: Reject `"conductors"` and `"operators"` (case-insensitive) at `BoardPage` entry by rendering `NotFoundPage`, while leaving backend `tmux.ParseReservedBoardName` and `_rk-conductor` hidden-session filtering untouched.
**Why**: Prevents old bookmarks from landing on an empty pinned-board view whose name the backend rejects on pin, preserves Constitution IV's minimal fixed route set, and preserves `SHL-24`'s pre-upgrade `_rk-conductor` read-only safety.
**Rejected**: Letting `/board/conductors` render an empty pinned board (broken pin UX) or silently auto-redirecting with side effects.
*Introduced by*: 261226-joq3-host-operator-ui-cutover

#### Plan context chip sends via structured header on direct lane to `rk-daemon`
**Decision**: When the `Plan: <name>` context chip is attached (on `/plan/$id` in either `PlanOperatorPane` or `⌘J` Quake Drawer), `sendOperatorMessage` prepends `[plan: <slugId> "<name>" (workspace: <ws> | unbound)]` and delivers via `sendToWindow(DAEMON_SERVER, operatorWindowId, ..., "submit", "agent", { append: true })`; window context chips (`server/@N`) keep using `POST /api/windows/{windowId}/operator-request?server={server}` (`user-message`).
**Why**: `user-message` is window-scoped and requires a subject window (impossible on unbound Wave 0 plans), whereas `PlanPage` already holds authoritative `PlanDetail` metadata and matches `buildDiscussPrompt`'s framing convention without adding a new backend template.
**Rejected**: Adding a new server-side `plan-message` operator-request template (unnecessary backend surface for a static slug/name/workspace header already in `PlanDetail`).
*Introduced by*: 261226-joq3-host-operator-ui-cutover

## Tasks

### Phase 1: Backend Host-Wide Aggregation

- [x] T001 Extend `GET /api/operator/activity` in `app/backend/api/operator_activity.go` to accept `server=all` (merging all scopes from `operator/loop.log`, tagging each `activityRow` with `server`, joining check/run records per row server, and surfacing active daemon run windows) and add Go unit tests in `app/backend/api/operator_activity_test.go` <!-- R3 --> <!-- rework: include cron server slugs in candidateScopes in handleOperatorActivityAll so queued runs for workspaces without loop.log lines are surfaced -->
- [x] T002 [P] Extend `GET /api/cron` in `app/backend/api/cron.go` to accept `server=all` (enumerating server cron files under `cronDir`, merging entries and newest-first deliveries tagged with `server`) and add Go unit tests in `app/backend/api/cron_test.go` <!-- R3 --> <!-- rework: deduplicate per-server cron loading/facts/derivation into one shared helper used by handleCronList and handleCronListAll, and share one 5s deadline context across handleCronListAll -->

### Phase 2: Core Frontend Cutover

- [x] T003 Retire `FleetStrip`, built-in role boards, and role-board shortcuts: delete `app/frontend/src/lib/builtin-boards.ts`, `app/frontend/src/lib/role-board-toggle.ts`, `app/frontend/src/lib/operator-board-focus.ts` (and their tests); remove `FleetStrip` from `app/frontend/src/components/sidebar/boards-section.tsx` and `app/frontend/src/components/sidebar/index.tsx`; remove `useRoleBoardEntries`/`useBuiltinBoardSummaries` from `app/frontend/src/hooks/use-boards.ts` and `use-board-autofit.ts`; render `NotFoundPage` for retired `"conductors"`/`"operators"` in `app/frontend/src/components/board/board-page.tsx`; clean up `host-overview-page.tsx`, `command-palette.tsx`, `top-bar.tsx`, `pin-popover.tsx`, `keybindings.ts`, `sidebar/icons.tsx`, and `app.tsx` <!-- R1 -->
- [x] T004 Remove pinned per-workspace `operator` row, `operator-note-pulse`, and `operator-placeholder-row` (plus `onOperatorPlaceholder` / `onOperatorCompose` prop threading) from `app/frontend/src/components/sidebar/index.tsx`, `app/frontend/src/components/sidebar/window-row.tsx`, and `app/frontend/src/app.tsx` while keeping `session.hidden` filtering and worker `monitored` underbars intact <!-- R2 -->
- [x] T005 Rewire `app/frontend/src/lib/quake-terminal.ts` and `app/frontend/src/api/client.ts` for singleton Host Operator resolution on `DAEMON_SERVER` (`rk-daemon`), discriminated `OperatorChatContext` (`window` | `plan` | `null`) with dismiss & re-attach helpers (`restoreOperatorChatChip`), `formatPlanContextMessage`, removal of `openOperatorsBoard` / `quakeDrawerTarget`, and `server?: string` fields on `OperatorActivityRow` / `CronEntry` / `CronDelivery` <!-- R4, R5, R3 --> <!-- rework: remove unused resolveQuakeTerminalTarget wrapper -->
- [x] T006 Update `app/frontend/src/components/operator-context-chip.tsx`, `app/frontend/src/components/quake-launcher.tsx`, `app/frontend/src/components/quake-terminal.tsx`, `app/frontend/src/hooks/use-global-palette-actions.ts`, `app/frontend/src/lib/palette/quake-terminal.ts`, and `app/frontend/src/app.tsx` to always attach `DAEMON_SERVER`, render the singleton Host Operator header (no workspace picker, no `⤢`), render dismissible `server/@N` / `Plan: <name>` / `host-wide` + `+ Re-attach context`, add the `Current workspace | All` scope toggle across `Tasks | Activity | Cron`, and gate operator palette actions on `DAEMON_SERVER` <!-- R4, R5, R6, R8 --> <!-- rework: fix compose-strip.tsx mobile ?from= send to pass chatSubject.server and check (chatSubject.server !== focused.server || chatSubject.windowId !== focused.windowId), and export QuakeCompose + QuakeScopeFilter for reuse by plan-operator-pane.tsx -->
- [x] T007 Upgrade `app/frontend/src/components/watched-tasks.tsx`, `app/frontend/src/components/watched-table.tsx`, `app/frontend/src/hooks/use-operator-activity.ts`, `app/frontend/src/components/operator-activity.tsx`, `app/frontend/src/hooks/use-cron.ts`, `app/frontend/src/components/cron-console.tsx`, `app/frontend/src/components/cron-list.tsx`, and `app/frontend/src/components/cron-log.tsx` to support `scope="all"` (`server="all"` for Activity/Cron with `sessionsByServer` SSE refresh, aggregated deduplicated `sessionsByServer` for Tasks with per-row workspace pills and cross-workspace navigation/mutations) <!-- R6 -->
- [x] T008 Build shared `app/frontend/src/components/plan/plan-operator-pane.tsx` backed by singleton `DAEMON_SERVER` Host Operator (header with plan scope badge + `Terminal | Tasks | Activity | Cron`, unbound Wave 0 banner + inline bind workspace action, `<TerminalClient>` or `Start operator`, `Plan: <name>` context chip, shared compose seam) <!-- R7 --> <!-- rework: reuse exported QuakeCompose, QuakeScopeFilter, and Control variant="wide" instead of duplicating compose/scope-filter/start-button markup -->

### Phase 3: `/plan/$id` Integration & Unit Tests

- [x] T009 Integrate `DAG | Operator` tablist in `app/frontend/src/components/plan/plan-page.tsx`, `Frontier | Graph | Operator` tablist in `app/frontend/src/components/plan/mobile-plan-view.tsx`, wire `onDiscussWithOperator` (desktop inspector, mobile sheet, and `Cmd+K`) to switch to `Operator` tab with pre-filled draft, stamp plan context into `lib/quake-terminal.ts`, and add `Plan: Switch to DAG view` / `Plan: Switch to Operator tab` to `app/frontend/src/lib/palette/plan.ts` <!-- R7, R8, R5 -->
- [x] T010 Update and add Vitest unit tests covering all retired surfaces, singleton Host Operator quake drawer/launcher/chips/scope filter, `Tasks`/`Activity`/`Cron` `All` mode, and `/plan/$id` desktop & mobile `Operator` tab (bound + unbound + Discuss handoff) across `app/frontend/src/**/*.test.{ts,tsx}` and verify `just test-frontend` + `just lint` + `just test-backend` pass <!-- R9 -->

### Phase 4: Playwright E2E Tests & PR Demo Evidence

- [x] T011 Update retired built-in board / `FleetStrip` Playwright E2E specs (`app/frontend/tests/e2e/builtin-boards.spec.ts`, `shortcut-registry.spec.ts`, `tab-launcher.spec.ts`, `sessions-scope-toggle.spec.ts`, `quake-terminal.spec.ts`, `minimal-ui.spec.ts`) and add E2E coverage (with Constitution § Test Intent Comments) for singleton `rk-daemon` Host Operator `⌘J` drawer (route chips, dismiss/re-attach, `Current workspace | All` filter) and `/plan/$id` desktop `DAG | Operator` + mobile 375 px `Frontier | Graph | Operator` (bound & unbound) <!-- R9 --> <!-- rework: restore listWindows/setWindowOption imports in app/frontend/tests/e2e/pinned-window-fit.spec.ts (broken tsc/build) and assert searchParams.get("server") === SERVER in quake-terminal.spec.ts mobile ?from= test -->
- [x] T012 Create `app/frontend/tests/demo/host-operator-ui.demo.ts` and verify desktop & mobile recordings with `just demo host-operator-ui` (and run targeted `just test-e2e` specs + `just build`) <!-- R9 -->

## Execution Order

- T001 and T002 are independent backend tasks and can run in parallel.
- T003 and T004 clean up retired sidebar/board/shortcut surfaces before T005–T006 rewire `lib/quake-terminal.ts` and `quake-terminal.tsx`.
- T005 blocks T006, T007, and T008.
- T007 and T008 block T009.
- T009 blocks T010, T011, and T012.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `FleetStrip`, built-in Conductors/Operators role boards, and their shortcuts/tiles/palette actions are removed from the UI, and navigating to `/board/conductors` or `/board/operators` renders `NotFoundPage`
- [x] A-002 R2: Pinned per-workspace `operator` rows, `operator-note-pulse`, and `operator-placeholder-row` are removed from `WORK` workspace groups while hidden `_rk-operator` / `_rk-conductor` sessions remain omitted from `visibleSessions` and worker `monitored` underbars stay intact
- [x] A-003 R3: `GET /api/operator/activity?server=all` returns newest-first merged host activity rows with per-row `server` attribution and run-file lookup, and `GET /api/cron?server=all` returns merged host cron entries and deliveries with per-row `server` attribution
- [x] A-004 R4: `QuakeTerminal`, `QuakeLauncher`, `QuakeTerminalTongue`, and `PlanOperatorPane` always resolve the singleton Host Operator on `rk-daemon` (`DAEMON_SERVER`), attach `rk-daemon` SSE on shell mount, and start/observe the Host Operator on `rk-daemon` with no workspace operator picker or `⤢` board button
- [ ] A-005 R5: Route context chips auto-attach (`from: server/@N "name"` on terminal routes, `Plan: <name>` on `/plan/$id`, `host-wide` cue on `/`), support `✕` dismissal and `+ Re-attach context`, and route sends through `user-message` (window chip), structured plan envelope (plan chip), or direct `sendToWindow` (dismissed / host-wide) — *Failed: `app/frontend/src/components/compose-strip.tsx:731-733` sends `sendOperatorRequest(focused.server, ...)` (`rk-daemon`) instead of `chatSubject.server` on the mobile `?from=server/@N` Host Operator route and omits `chatSubject.server !== focused.server` in the self-window check*
- [x] A-006 R6: `Current workspace | All` scope filter works across `Tasks`, `Activity`, and `Cron` segments in the Quake Drawer (defaulting to `Current workspace` on regular workspace routes and `All` on `/` or unbound plans), displaying workspace pills in `All` mode and routing clicks/mutations to each row's owning workspace
- [x] A-007 R7: `/plan/$id` renders `DAG | Operator` on desktop and `Frontier | Graph | Operator` on mobile 375 px with zero horizontal overflow, embeds the singleton `rk-daemon` Host Operator pre-scoped to the plan, works while the plan is unbound (showing the unbound Wave 0 banner + bind CTA), and wires `Discuss with Operator` to switch to the `Operator` tab with the draft pre-filled
- [x] A-008 R8: `Cmd+K` registers `Plan: Switch to DAG view` and `Plan: Switch to Operator tab` on `/plan/$id`, and global Operator palette actions (`Spawn task…`, `Find discussion…`, `Start operator`, `Check now`, `Ask operator`) gate on `rk-daemon`

### Behavioral Correctness

- [x] A-009 R4: Switching between workspaces preserves the singleton Host Operator compose draft and live state dot without showing "no operator on this workspace" when `rk-daemon`'s Host Operator is running
- [x] A-010 R5: Dismissing a route chip sends subsequent messages directly without the context envelope, and re-opening the drawer or changing routes re-attaches the chip automatically
- [x] A-011 R7: On an unbound plan, `Chart in Tab` stays disabled with its bind hint while the embedded `Operator` tab and `Discuss with Operator` remain fully functional

### Removal Verification

- [x] A-012 R1: `app/frontend/src/lib/builtin-boards.ts`, `role-board-toggle.ts`, `operator-board-focus.ts`, `FleetStrip`, `useRoleBoardEntries`, `useBuiltinBoardSummaries`, `board-switch-conductors`, `board-switch-operators`, and `openOperatorsBoard` have zero remaining production references
- [x] A-013 R2: `operator-placeholder-row`, `operator-note-pulse`, and `onOperatorPlaceholder` have zero remaining production references

### Scenario Coverage

- [ ] A-014 R9: Go unit tests pass (`just test-backend`), Vitest suite passes (`just test-frontend`), and frontend typecheck/build + lint pass (`just lint`, `just build`) — *Failed: `just build` (`tsc --noEmit`) fails on `app/frontend/tests/e2e/pinned-window-fit.spec.ts:153,155` (`Cannot find name 'listWindows'` / `Cannot find name 'setWindowOption'`) after dropping them from line 18's import*
- [x] A-015 R9: Updated and new Playwright E2E specs pass on desktop and mobile 375 px with Constitution § Test Intent Comments on every `test()`
- [x] A-016 R9: `app/frontend/tests/demo/host-operator-ui.demo.ts` runs cleanly via `just demo host-operator-ui` producing desktop and mobile recordings

### Edge Cases & Error Handling

- [x] A-017 R4: When `rk-daemon` has no Host Operator running, clicking `Start operator` on `/` or unbound `/plan/$id` launches `POST /api/operator/start` without requiring a regular workspace, disables while pending, surfaces errors inline, and clears pending upon observing the operator window on `rk-daemon`
- [x] A-018 R6: Stored keybinding overrides referencing retired `board-switch-conductors` / `board-switch-operators` are safely ignored without crashing `parseOverrides`; empty `All` activity/cron/tasks responses degrade to clean empty hints without client polling

### Code Quality

- [x] A-019 Pattern consistency: New Go and TypeScript code follows neighboring conventions, discriminated unions over `as` casts, and named constants (no magic strings)
- [ ] A-020 No unnecessary duplication: Reuses existing `TerminalClient`, `WatchedTasks`, `OperatorActivity`, `CronConsole`, `OperatorContextChip`, `QuakeCompose`, and `bindPlan` / `NewSheet` seams — *Failed: `plan-operator-pane.tsx` duplicates `QuakeCompose` and the `Current workspace | All` scope filter bar from `quake-terminal.tsx`, and `app/backend/api/cron.go:handleCronListAll` duplicates `handleCronList`'s per-server load/facts/derive pipeline*
- [x] A-021 No client polling: `useOperatorActivity("all")` and `useCronData("all")` refresh exclusively on SSE `sessionsByServer` updates and explicit `refetch`, never `setInterval`
- [x] A-022 Comment discipline: Comments explain invariants and cross-file contracts only (no history narration, change IDs, or PR numbers)
- [x] A-023 Security & timeouts: Go handlers validate inputs (`validate.ValidateServerName` / `"all"`), bound file/tmux reads with timeouts, and never construct shell strings

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)

## Deletion Candidates

- `app/frontend/src/lib/quake-terminal.ts:159-168 (resolveQuakeServer)` — no longer called anywhere in production after singleton `rk-daemon` cutover (referenced only by its own unit test in `lib/quake-terminal.test.ts:158`).
- `app/frontend/src/lib/quake-terminal.ts:981-985 (resolveQuakeTerminalTarget)` — zero call sites across production and tests after callers switched to `resolveHostOperatorTarget`.
- `app/frontend/src/components/sidebar/icons.tsx:446-464 (ComposeIcon)` — zero remaining references after retiring the pinned operator row's compose button in `window-row.tsx`.
- `app/frontend/src/components/board/board-pane.tsx:50,92,233 (isolate prop)` — zero callers pass `isolate` to `BoardPane` after retiring role boards from `board-page.tsx`.
- `app/frontend/src/lib/quake-terminal.ts:652,699 (setOperatorChatSubject, useOperatorChatChip)` — legacy window-only compatibility wrappers replaceable by `setOperatorChatContext` / `useOperatorChatContext`.

## Deferred Findings

- should-fix — `app/backend/api/cron.go:349-358` — `handleCronListAll` allocates fresh 5s `cronFactsTimeout` and 5s `cronIdleRecheckTimeout` contexts per server slug sequentially (up to 10×N seconds across N workspaces); share one 5s deadline context across the loop to stay within the 5s route timeout rule in `fab/project/code-review.md`.
- should-fix — `app/frontend/src/lib/quake-terminal.ts:981-985` — `resolveQuakeTerminalTarget` was narrowed to a 1-line wrapper around `resolveHostOperatorTarget` and has zero remaining call sites in production or tests; remove the unused wrapper.
- should-fix — `app/frontend/tests/e2e/quake-terminal.spec.ts:2170` — the mobile `?from=` compose-strip test asserts only `new URL(c.url).pathname` on `operator-request` calls and omits `searchParams.get("server")`, which masked the `?server=rk-daemon` bug in `compose-strip.tsx`; assert `searchParams.get("server") === SERVER`.
- should-fix — `app/backend/api/operator_activity.go:258-267` — `handleOperatorActivityAll` builds `candidateScopes` from `hostLinesBySrv` + `_rk-host` only, missing queued runs for workspaces that have not yet written to `operator/loop.log` (or on legacy cron fallback); include cron server slugs in `candidateScopes` when available.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use `server=all` on `GET /api/operator/activity` and `GET /api/cron` for host-wide `All` mode while aggregating `Tasks` from `sessionsByServer` client-side | Eliminates N-way client fan-out on SSE ticks for HTTP-backed Activity/Cron while reusing the live SSE map already held for Tasks | S:75 R:85 A:90 D:85 |
| 2 | Certain | Keep `PlanOperatorPane` mounted only while the `Operator` tab is selected on `/plan/$id` so `TerminalClient` holds at most one relay stream and unmounts cleanly on switching back to `DAG` | Mirrors `QuakeTerminal`'s one-relay-stream-max discipline and avoids idle background PTY attaches while viewing the DAG | S:80 R:90 A:95 D:90 |
| 3 | Confident | Retire `board-switch-conductors` / `board-switch-operators` cleanly from `keybindings.ts` and render `NotFoundPage` on `/board/conductors` and `/board/operators` while preserving backend `ParseReservedBoardName` | Prevents pinning to retired role-board names while ensuring bookmarked role-board URLs fail cleanly under Constitution IV's fixed route set | S:70 R:85 A:85 D:75 |

3 assumptions (2 certain, 1 confident, 0 tentative).
