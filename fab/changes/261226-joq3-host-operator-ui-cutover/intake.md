# Intake: Host Operator UI Cutover

**Change**: 261226-joq3-host-operator-ui-cutover
**Created**: 2026-12-27

## Origin

> **Plan: Host-Level Unified Operator (`7ecdbd410aff`)** — Collapse HexoKit's per-workspace Operator and machine-wide Conductor into one Host-Level, Multi-Host-Aware Operator on `rk-daemon`.
>
> **Linear Issue: `SHL-25`** — *Build: Host Operator UI — retire FleetStrip/boards, `/plan/$id` Operator tab & `⌘J` Quake Drawer*
>
> Implement the Host Operator UI half of the approved SHL-20/SHL-21 Option A design study (`docs/wiki/host-operator-studies.html`, commit `e11ff3889`), building on `SHL-24`'s singleton Host Operator on `rk-daemon` (top-level `PLANS` sidebar section & unbound plan discovery shipped separately in `SHL-29` / `261226-a36s`, and the simplified Issue Inspector & Clear Queue shipped in `261226-u403`):
>
> - Retire `FleetStrip` (`/board/conductors` & `/board/operators` built-in role boards) and remove pinned per-workspace `operator` rows from `WORK`.
> - Embed the `DAG | Operator` tab inside `/plan/$id` (desktop) and `Frontier | Graph | Operator` (mobile 375 px) per `SHL-19`, backed by the singleton Host Operator on `rk-daemon`, pre-scoped to the plan and **fully usable even while the plan is unbound** for Wave 0 brainstorming.
> - Convert `⌘J` Quake Drawer to always target the singleton Host Operator on `rk-daemon`, auto-attaching a dismissible route context chip (`server/@N`, `Plan: ...`, or host-wide on `/`) and a `Current workspace | All` filter across `Tasks | Activity | Cron`.
> - Unit + Playwright e2e tests + `just demo` desktop & mobile recordings.

One-shot intake initiated from Linear issue `SHL-25` with direct upstream approvals (`SHL-21` Option A, `SHL-19`, `SHL-24` PR #1543).

## Why

1. **Per-workspace UI surfaces contradict the singleton Host Operator backend (`SHL-24`).** With `SHL-24`, the backend runs exactly one conversational Host Operator on `rk-daemon/_rk-operator` and retired Conductor (`xk conductor` is a hidden alias to `xk operator`). However, the frontend still renders the 2-column `FleetStrip` (`Conductors` / `Operators`), built-in role boards (`/board/conductors` & `/board/operators`), pinned per-workspace `operator` / `operator-placeholder` rows at the top of every `WORK` workspace group, and a per-workspace `⌘J` Quake Drawer that shows *"no operator on this workspace"* dead ends on every regular workspace because the singleton operator now lives on `rk-daemon`.
2. **Sidebar vertical budget & mental-model split.** `FleetStrip` plus per-workspace pinned operator rows and note pulses consume ~130 px before the user's first worker tab and imply that each workspace owns an independent operator and that Conductors still exist as a separate fleet tier.
3. **Unbound Wave 0 planning needs a first-class Operator home inside `/plan/$id`.** Per `SHL-19` and `SHL-21` Option A (`docs/wiki/host-operator-studies.html`), `/plan/$id` needs an embedded `Operator` tab (`DAG | Operator` on desktop; `Frontier | Graph | Operator` on mobile 375 px) backed by the singleton Host Operator on `rk-daemon` so users can brainstorm Wave 0 decisions and discuss issues even before any workspace is bound, without juggling a floating overlay or being blocked on workspace creation.
4. **Why Option A over alternatives.** Option B (drawer-only Operator on `/plan/$id`) was rejected at gate `SHL-21` because it breaks `SHL-19`, loses full-height plan-scoped Operator views, and breaks mobile `Frontier | Graph | Operator` tab parity.

## What Changes

### 1. Retire `FleetStrip`, Built-in Role Boards (`/board/conductors` & `/board/operators`), and Pinned `WORK` Operator Rows

- **Sidebar `FleetStrip` removal** (`app/frontend/src/components/sidebar/boards-section.tsx`, `app/frontend/src/components/sidebar/index.tsx`):
  - Delete `FleetStrip` export and its mount above `PlansSection` / `BoardsSection` in `Sidebar`.
  - Sidebar top-to-bottom section order becomes `PLANS` → `BOARDS` → `WORK` (reclaiming ~130 px and aligning `PlansSection` cleanly at the top of desktop sidebar and below `SidebarBrand` on mobile).
  - Remove `ConductorIcon` if unused after `FleetStrip` removal (keep `HeadsetIcon` for Operator surfaces).
- **Retire built-in role boards (`/board/conductors`, `/board/operators`)**:
  - Remove `BUILTIN_BOARDS`, `builtinBoard`, `defaultBoardAutofit`, `boardLabel`, `deriveRoleBoardStats`, `deriveRoleBoardEntries` (`app/frontend/src/lib/builtin-boards.ts`), `useRoleBoardEntries` & `useBuiltinBoardSummaries` (`app/frontend/src/hooks/use-boards.ts`), `app/frontend/src/lib/role-board-toggle.ts`, and `app/frontend/src/lib/operator-board-focus.ts`.
  - In `app/frontend/src/components/board/board-page.tsx`: remove role-board rendering, `useRoleBoardEntries`, `useOperatorBoardFocus`, and `BUILTIN_BOARDS` from board switchers/palette. If a user navigates directly to `/board/conductors` or `/board/operators` (case-insensitive), render `NotFoundPage` (retired built-in role board routes; do not fall through to an empty pinned board whose name backend `ParseReservedBoardName` rejects).
  - In `app/frontend/src/components/host-overview-page.tsx`: remove built-in Conductors / Operators tiles from the Host `BOARDS` zone (list user-pinned boards only).
  - In `app/frontend/src/components/command-palette.tsx`, `app/frontend/src/components/top-bar.tsx`, `app/frontend/src/app.tsx`: remove built-in board promotion and `Board: Switch to Conductors` / `Board: Switch to Operators` entries; keep `PinPopover` rejecting `"conductors"` / `"operators"` (matching backend `tmux.ParseReservedBoardName` read-only guard, or retire the backend guard cleanly — see Assumptions).
  - In `app/frontend/src/lib/keybindings.ts` and `app/frontend/src/app.tsx` / `board-page.tsx`: remove `board-switch-conductors` (`⌘O` / `⇧Ctrl+O`) and `board-switch-operators` (`⇧⌘O`) keybinding actions and dispatch handlers, keeping stored-override parsing tolerant of retired action IDs.
  - In `app/frontend/src/components/quake-terminal.tsx` and `app/frontend/src/lib/palette/quake-terminal.ts`: remove the `⤢` (`Open Operators board`) header button, `openOperatorsBoard`, and the `Operator: Open Operators board` palette action.
- **Remove pinned per-workspace `operator` and `operator-placeholder` rows from `WORK`** (`app/frontend/src/components/sidebar/index.tsx`, `app/frontend/src/components/sidebar/window-row.tsx`, `app/frontend/src/app.tsx`):
  - Delete the pinned `operatorEntry` `WindowRow`, `operator-note-pulse`, and `operator-placeholder-row` (`kind: "operator-placeholder"`) from `ServerGroupInner` in `WORK` (and its roving-tabindex / `onOperatorPlaceholder` / `onOperatorCompose` prop threading).
  - Keep `visibleSessions` filtering `session.hidden` so `_rk-operator` (on `rk-daemon` and any legacy workspace) and pre-upgrade `_rk-conductor` remain hidden from `WORK` session trees while staying addressable in `sessionsByServer` for `findOperatorWindow` and direct routes.
  - Preserve `OperatorComposeDialog` (`Operator: Spawn task…` and `Operator: Find discussion…` palette actions in `app.tsx`) gated on the singleton Host Operator on `rk-daemon` (instead of per-workspace `hasOperatorWindow`).
  - Keep `WindowRow`'s `monitored` watched-underbar and flyout `opr` register intact (the Host Operator still monitors worker windows via host `state.yaml`).

### 2. Singleton Host Operator Resolution & `⌘J` Quake Drawer (`rk-daemon`)

- **Always attach `rk-daemon` SSE** (`app/frontend/src/components/quake-terminal.tsx`, `app/frontend/src/components/quake-launcher.tsx`, `app/frontend/src/components/plan/plan-page.tsx`, or `SessionContext`):
  - Ensure `attachServer(DAEMON_SERVER)` is invoked whenever the app shell mounts (not only on `/`) so `sessionsByServer.get(DAEMON_SERVER)` and `findOperatorWindow(sessionsByServer.get(DAEMON_SERVER))` are live on every route (`/`, `/$server`, `/$server/$window`, `/board/$name`, `/plan/$id`).
- **Always target `DAEMON_SERVER` (`rk-daemon`) for the Operator terminal, launcher, and tongue** (`app/frontend/src/lib/quake-terminal.ts`, `app/frontend/src/components/quake-launcher.tsx`, `app/frontend/src/components/quake-terminal.tsx`, `app/frontend/src/app.tsx`):
  - `resolveHostOperatorTarget(sessionsByServer)` resolves `findOperatorWindow(sessionsByServer.get(DAEMON_SERVER) ?? [])` with operator server fixed to `DAEMON_SERVER`.
  - `QuakeLauncher` (top-bar `Operator` button), `QuakeTerminalTongue` (mobile), `QuakeTerminal`, `LayoutCommandPalette` (`Ask operator` fallback & `Operator: Start operator` / `Operator: Check now`), and mobile operator-route navigation all resolve the singleton Host Operator on `rk-daemon`.
  - Compose draft key (`operatorComposeKey`) keys to `(DAEMON_SERVER, target.window.windowId)` so the user's draft follows them across routes instead of disappearing when switching workspaces.
  - File paste/drop uploads to the Host Operator's session on `DAEMON_SERVER` (`_rk-operator`).
  - When no Host Operator is running on `rk-daemon`, the Terminal body shows the `Start operator` button (`data-testid="quake-terminal-start-operator"`) with host-level hint `no host operator running — run xk operator`. Clicking it calls `startOperator(routeServer ?? DAEMON_SERVER, viewedWindow)` (preserving `--dir` derivation from the viewed tab when on a terminal route) and clears pending as soon as `findOperatorWindow(sessionsByServer.get(DAEMON_SERVER))` observes the new window on `rk-daemon` (or 409 `operator_exists`).
  - Retire the drawer header's workspace `<select>` (`Operator workspace`) picker — the drawer header displays `Host Operator` + `rk-daemon` (or host nameplate label), live `agentState`, tick age, Pin (`⌖`), and Collapse (`▼`).
- **Auto-attached, dismissible Route Context Chip (`server/@N`, `Plan: <name>`, or host-wide on `/`)** (`app/frontend/src/lib/quake-terminal.ts`, `app/frontend/src/components/operator-context-chip.tsx`, `app/frontend/src/components/quake-terminal.tsx`):
  - Introduce a discriminated `OperatorChatContext` union in `lib/quake-terminal.ts`:
    - `{ kind: "window"; server: string; windowId: string; name: string | null }` — stamped on `/$server/$window` (and `?from=` on the mobile operator route). Renders chip `from: {server}/{windowId} "{name}"`. When attached, sends ride `sendOperatorRequest(context.server, context.windowId, "user-message", text)` (which `SHL-24` already delivers cross-server to `rk-daemon`'s Host Operator with workspace context).
    - `{ kind: "plan"; slugId: string; name: string; workspace: string | null }` — stamped on `/plan/$id` (from `PlanQueueContext.detail` or `PlanPage`). Renders chip `Plan: {name}`. When attached, sends ride `sendToWindow(DAEMON_SERVER, target.window.windowId, formatPlanContextMessage(context, text), "submit", "agent", { append: true })` prepending a concise structured plan envelope (`[plan: {slugId} "{name}" ({workspace ? "workspace: " + workspace : "unbound"})]\n\n{text}`).
    - `null` — stamped on `/` (Host Overview), `/$server` (no single window), and `/board/$name`. No chip renders; the compose header displays a subtle `host-wide` indicator (`data-testid="quake-terminal-host-wide"`), and sends go direct via `sendToWindow(DAEMON_SERVER, target.window.windowId, text, "submit", "agent", { append: true })`.
  - Dismissing a route chip with `✕` detaches context for subsequent sends and reveals a compact `+ Re-attach context` button (`data-testid="quake-terminal-context-restore"`) in the compose header; re-opening the drawer or changing route context also re-attaches automatically.
- **`Current workspace | All` Scope Filter across `Tasks | Activity | Cron`**:
  - On non-terminal segments (`Tasks`, `Activity`, `Cron`), render a 2-option segmented filter control (`data-testid="quake-scope-filter"`): `Current workspace` (showing the active workspace name when available, e.g. from `/$server*` or bound `/plan/$id`'s primary workspace) and `All` (host-wide across all workspaces + `_rk-host`).
  - Default scope: `Current workspace` when a regular workspace context resolves (not `rk-daemon`); automatically `All` (with `Current workspace` disabled/omitted) when on `/`, an unbound `/plan/$id`, `/board/$name`, or `rk-daemon`. Component-local ephemeral state (Constitution IV).
  - **Tasks (`WatchedTasks`)**:
    - `Current workspace`: existing single-workspace projection over `sessionsByServer.get(scopeWorkspace)`.
    - `All`: aggregates `collectTrackedRows` across all live workspaces in `sessionsByServer` (plus `DAEMON_SERVER` for host-wide watches), deduplicating host-wide items by `id`, tagging each row with its owning `server` (displayed as a workspace pill/column), surfacing a combined `NeedsYouBand`, and navigating worker row clicks to `/$rowServer/$windowId`.
  - **Activity (`OperatorActivity`) + Backend `GET /api/operator/activity?server=all`**:
    - `Current workspace`: `GET /api/operator/activity?server=<ws>` (unchanged).
    - `All`: extend `app/backend/api/operator_activity.go` so `?server=all` returns the merged newest-first feed across all scopes in `operator/loop.log` (all workspaces + `_rk-host`), attaching each row's `server` field (`json:"server,omitempty"`), in-flight run windows on `rk-daemon/_rk-operator`, and resolving run brief/log fetches via the row's own `server` (`/api/operator/runs/{row.server}/{id}/brief|log`). `Check now` in `All` mode posts `POST /api/operator/wake { server: "" }` (which `SHL-24` already maps to `operator.HostScope`).
  - **Cron (`CronConsole`, `CronList`, `CronLog`) + Backend `GET /api/cron?server=all`**:
    - `Current workspace`: `GET /api/cron?server=<ws>` (unchanged).
    - `All`: extend `app/backend/api/cron.go` so `?server=all` aggregates entries and recent deliveries across all server cron files under `cronDir`, attaching each entry/delivery's `server` field (`json:"server,omitempty"`). `CronList` / `CronLog` display a workspace pill in `All` mode and route per-entry mutations (`mute`, `pin`, `edit`, `delete`) to `entry.server`.

### 3. Embedded `/plan/$id` Operator Tab (Desktop `DAG | Operator` & Mobile `Frontier | Graph | Operator`)

- **Shared `PlanOperatorPane` component** (`app/frontend/src/components/plan/plan-operator-pane.tsx`):
  - Renders the embedded singleton Host Operator experience backed by `DAEMON_SERVER` (`rk-daemon/_rk-operator`) inside `/plan/$id`:
    - Header bar showing live status dot, `Host Operator (rk-daemon)`, plan scope badge (`scoped: {planName} · {workspace}` or `scoped: {planName} · unbound (rk-daemon)`), and internal segment switcher (`Terminal | Tasks | Activity | Cron`).
    - When `detail.workspaces.length === 0` (unbound plan), renders an informational **Unbound plan mode** banner (`data-testid="plan-operator-unbound-banner"`): *"Unbound plan mode: Host Operator runs on `rk-daemon` — brainstorm Wave 0 decisions now and bind a workspace whenever Wave 1 is ready."* with an inline `Bind workspace` action reusing the existing bind/create flow (`bindPlan` / `NewSheet`).
    - Terminal segment embeds `<TerminalClient>` pointed at `(DAEMON_SERVER, hostOperator.windowId)` over `/ws/terminals` (with the same `Start operator` empty state if no Host Operator is running yet — clicking starts it on `rk-daemon` even with zero bound workspaces).
    - `Tasks | Activity | Cron` segments reuse `WatchedTasks`, `OperatorActivity`, and `CronConsole` scoped to `detail.workspaces[0]` when bound (with `Current workspace | All` toggle) or `All` when unbound.
    - Docked compose bar at the bottom sharing the singleton Host Operator compose seam (`useOperatorCompose`), displaying the dismissible `Plan: {project.name}` context chip (`OperatorContextChip`) and sending with the plan context envelope when attached (or direct when dismissed).
    - Note: when `PlanPage` is on the `Operator` tab and the user opens the `⌘J` drawer simultaneously (or switches back to `DAG`), only one `TerminalClient` mount should run per tab; closing/hiding the `Operator` tab unmounts its `TerminalClient` cleanly.
- **Desktop `/plan/$id` (`app/frontend/src/components/plan/plan-page.tsx`)**:
  - Add a `DAG | Operator` segmented tablist (`role="tablist"`, `aria-label="Plan view tabs"`, `data-testid="plan-view-tabs"`) in the `/plan/$id` header strip (`DAG` default, `Operator` with `HeadsetIcon` + live status dot when Host Operator is running).
  - Switching to `Operator` replaces the split `DAG + IssueInspector` pane (and hides the Frontier filter strip) with full-height `<PlanOperatorPane />`.
  - Clicking **Discuss with Operator** in `IssueInspector` or via `Cmd+K` (`Plan: Discuss with Operator`) inside `/plan/$id` switches the active tab to `Operator`, pre-fills the compose input with `buildDiscussPrompt(detail, selectedIssue)` without auto-sending, and focuses the compose textarea (wiring the existing `onDiscussWithOperator` prop on `IssueInspector` and `MobilePlanView` that `261226-u403` prepared!).
  - Register `Plan: Switch to DAG view` and `Plan: Switch to Operator tab` in `buildPlanPageActions` (`app/frontend/src/lib/palette/plan.ts`) for Constitution V keyboard parity.
  - Also align the `/plan/$id` header's `Needs You (N)` pill with Option A's invariant (yellow highlight when `N > 0`; neutral/subtle or omitted when `0` as consistent with existing plan-page tests, while keeping Clear Queue reachable).
- **Mobile 375 px `/plan/$id` (`app/frontend/src/components/plan/mobile-plan-view.tsx`)**:
  - Upgrade the mobile segmented tablist from `Frontier | Graph` to `Frontier | Graph | Operator` (`min-h-[36px]` coarse touch targets, no horizontal overflow at 375 px).
  - Selecting `Operator` renders `<PlanOperatorPane compact />` usable even when unbound, with touch-friendly compose input and Send button.
  - Tapping **Discuss with Operator** inside the mobile inspector bottom sheet closes the sheet, switches to the `Operator` tab, and pre-fills the compose draft.

### 4. Tests & PR Evidence (`just demo`)

- **Backend Go tests**:
  - Unit tests in `app/backend/api/operator_activity_test.go` for `GET /api/operator/activity?server=all` (multi-workspace + `_rk-host` chronological merge, per-row `server` attribution, in-flight daemon run window).
  - Unit tests in `app/backend/api/cron_test.go` for `GET /api/cron?server=all` (multi-server entry & delivery merge, per-entry `server` attribution).
- **Frontend Vitest unit tests**:
  - Update/replace retired `FleetStrip`, built-in boards, `role-board-toggle`, `operator-board-focus`, and pinned-operator-row tests (`boards-section.test.tsx`, `sidebar/index.test.tsx`, `sidebar/index.core.test.tsx`, `host-overview-page.test.tsx`, `command-palette.boards.test.tsx`, `keybindings.test.ts`, `app.test.tsx`).
  - Add/update tests in `quake-terminal.test.tsx`, `quake-launcher.test.tsx`, `lib/quake-terminal.test.ts`, `watched-tasks.test.tsx`, `operator-activity.test.tsx`, `cron-list.test.tsx`, `cron-log.test.tsx` for singleton `rk-daemon` targeting, `server/@N` / `Plan: ...` / host-wide context chips + dismiss/re-attach, and `Current workspace | All` filtering.
  - Add tests in `plan-page.test.tsx` for desktop `DAG | Operator` tab, mobile `Frontier | Graph | Operator` tab, unbound Wave 0 usage + unbound banner, and `Discuss with Operator` switching into the `Operator` tab with pre-filled draft.
- **Playwright E2E tests** (with Constitution § Test Intent Comments):
  - Retire or update obsolete built-in-board / `FleetStrip` e2e assertions (`builtin-boards.spec.ts`, `shortcut-registry.spec.ts`, `tab-launcher.spec.ts`, `sessions-scope-toggle.spec.ts`, `quake-terminal.spec.ts`, `minimal-ui.spec.ts`) and verify `/board/conductors` & `/board/operators` return Not Found and `FleetStrip` / pinned `operator` rows are absent.
  - Add/extend e2e coverage proving:
    1. Singleton Host Operator on `rk-daemon` opens in `⌘J` Quake Drawer from any route, attaches/dismisses/re-attaches route context chips (`server/@N`, `Plan: ...`, host-wide on `/`), and toggles `Current workspace | All` across `Tasks | Activity | Cron`.
    2. `/plan/$id` desktop `DAG | Operator` tab and mobile 375 px `Frontier | Graph | Operator` tab work on both bound and unbound plans, and `Discuss with Operator` switches to the `Operator` tab with draft pre-filled.
- **PR Evidence (`just demo`)**:
  - Add a dedicated web demo spec `app/frontend/tests/demo/host-operator-ui.demo.ts` and record desktop (1280×800) and mobile (375×812) videos with `just demo host-operator-ui --before` for Before/After PR evidence (Constitution § PR Evidence).

## Affected Memory

- `hexokit/ui/boards`: (modify) Retire built-in Conductors & Operators role boards, `FleetStrip`, `role-board-toggle`, `operator-board-focus`, and `board-switch-conductors`/`board-switch-operators` shortcuts; document pinned-only boards and retired route Not Found behavior.
- `hexokit/ui/sidebar`: (modify) Remove `FleetStrip`, pinned per-workspace `operator` row, `operator-note-pulse`, and `operator-placeholder-row`; update vertical section order (`PLANS` → `BOARDS` → `WORK`).
- `hexokit/ui/quake-terminal`: (modify) Document singleton Host Operator targeting on `rk-daemon`, `OperatorChatContext` route context chips (`server/@N`, `Plan: ...`, host-wide on `/`) with dismiss & re-attach, retirement of workspace operator picker and `Open Operators board` control, and `Current workspace | All` scope filter across `Tasks | Activity | Cron`.
- `hexokit/plan-machine`: (modify) Document the embedded `DAG | Operator` (desktop) and `Frontier | Graph | Operator` (mobile 375 px) tab inside `/plan/$id`, unbound Wave 0 Operator availability, and `Discuss with Operator` tab-switch handoff.
- `hexokit/ui/routes-and-shell`: (modify) Remove role boards from `/board/$name` summary and Host Overview `BOARDS` zone; update `/plan/$id` summary with embedded `Operator` tab.
- `hexokit/ui/keyboard-and-palette`: (modify) Remove `board-switch-conductors`, `board-switch-operators`, and `Operator: Open Operators board`; add `Plan: Switch to DAG view` and `Plan: Switch to Operator tab`; update `Operator: Spawn task…` / `Find discussion…` / `Start operator` / `Check now` gating to singleton `rk-daemon`.
- `hexokit/api-and-sockets`: (modify) Document `server=all` host-wide aggregation on `GET /api/operator/activity` and `GET /api/cron`.
- `hexokit/conductor`: (modify) Note that UI built-in `/board/conductors` and `FleetStrip` are retired while read-only `_rk-conductor` hidden-session filtering remains.

## Impact

- **Frontend (`app/frontend/src/`)**:
  - `components/sidebar/{boards-section.tsx, index.tsx, icons.tsx, pin-popover.tsx, window-row.tsx}`
  - `components/board/board-page.tsx`, `components/host-overview-page.tsx`, `components/command-palette.tsx`, `components/top-bar.tsx`, `app.tsx`
  - `lib/{builtin-boards.ts, role-board-toggle.ts, operator-board-focus.ts, keybindings.ts, quake-terminal.ts, palette/quake-terminal.ts, palette/plan.ts}`
  - `hooks/{use-boards.ts, use-board-autofit.ts, use-operator-activity.ts, use-cron.ts}`
  - `components/{quake-terminal.tsx, quake-launcher.tsx, operator-context-chip.tsx, watched-tasks.tsx, watched-table.tsx, operator-activity.tsx, cron-console.tsx, cron-list.tsx, cron-log.tsx}`
  - `components/plan/{plan-page.tsx, mobile-plan-view.tsx, plan-operator-pane.tsx, issue-inspector.tsx}`
  - `api/client.ts`
- **Backend (`app/backend/api/`)**:
  - `operator_activity.go` + `operator_activity_test.go` (`?server=all` merged host activity)
  - `cron.go` + `cron_test.go` (`?server=all` merged host cron entries & deliveries)
- **Tests & Demos**:
  - Unit tests across Go (`just test-backend`) and Vitest (`just test-frontend`)
  - Playwright E2E (`just test-e2e`) and `app/frontend/tests/demo/host-operator-ui.demo.ts` (`just demo`)

## Open Questions

- None — upstream decisions `SHL-16`, `SHL-18`, `SHL-19`, `SHL-21` (Option A), `SHL-24`, and `SHL-29` fully specify the scope and UX contracts.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Singleton Host Operator always resolves on `DAEMON_SERVER` (`rk-daemon/_rk-operator`) across `QuakeTerminal`, `QuakeLauncher`, `QuakeTerminalTongue`, and `/plan/$id` `Operator` tab | Explicitly established by `SHL-24` (PR #1543) and required by `SHL-25` issue brief; `POST /api/operator/start` already creates and returns `server: "rk-daemon"` | S:95 R:85 A:95 D:95 |
| 2 | Certain | Retire `FleetStrip`, built-in `/board/conductors` & `/board/operators` UI support, and pinned per-workspace `operator` / `operator-placeholder` rows from `WORK` | Explicitly required by `SHL-25`, `SHL-19`, and `SHL-21` Option A (`docs/wiki/host-operator-studies.html`) | S:95 R:80 A:95 D:95 |
| 3 | Certain | Embed `DAG / Operator` tab in desktop `/plan/$id` and `Frontier / Graph / Operator` in mobile 375 px `/plan/$id`, usable even when unbound | Explicitly required by `SHL-25`, `SHL-19`, and `SHL-21` Option A; `IssueInspector` and `MobilePlanView` already expose `onDiscussWithOperator` prepared by `261226-u403` | S:95 R:85 A:95 D:95 |
| 4 | Confident | Navigating directly to retired `/board/conductors` or `/board/operators` renders `NotFoundPage` while backend read-only `_rk-conductor` hidden-session filtering and `ParseReservedBoardName` stay intact | Avoids falling through to an empty pinned board whose name backend rejects for pins, keeps Constitution IV fixed route set clean, and preserves `SHL-24`'s read-only pre-upgrade `_rk-conductor` safety | S:65 R:85 A:85 D:70 |
| 5 | Certain | Add `?server=all` host-wide merge support to `GET /api/operator/activity` and `GET /api/cron` (attaching per-row `server`) to power the Quake Drawer's `All` scope filter cleanly, while `Tasks` aggregates `operatorTracked` from `sessionsByServer` client-side | Avoids N-way client fan-out requests per SSE tick for Activity and Cron while reusing the live SSE `sessionsByServer` map already held for Tasks; strictly additive read parameters on existing GET endpoints | S:70 R:80 A:90 D:80 |
| 6 | Certain | Plan context chip (`Plan: <name>`) prepends a structured `[plan: <slug> "<name>" (workspace: <ws> or unbound)]` envelope on the direct `sendToWindow` lane to `rk-daemon`'s Host Operator, while tab context chip (`server/@N`) keeps using `POST /api/windows/{id}/operator-request` (`user-message`) | `user-message` is window-scoped and requires a subject window (impossible on unbound plans), whereas `PlanPage` already holds verified `PlanDetail` metadata and uses the same client-side prompt framing pattern as `buildDiscussPrompt` | S:70 R:85 A:85 D:75 |
| 7 | Certain | Always attach `DAEMON_SERVER` (`rk-daemon`) via `attachServer(DAEMON_SERVER)` from the root shell / quake-terminal mount so Host Operator presence and state dot are live on every route | Currently only `HostOverviewPage` explicitly calls `attachServer(DAEMON_SERVER)`; cold-loading `/plan/$id` or `/$server/$window` would otherwise miss `rk-daemon` sessions until the user expanded `rk-daemon` in the sidebar | S:75 R:90 A:95 D:90 |
| 8 | Certain | Keep `Operator: Spawn task…` and `Operator: Find discussion…` command-palette entries gated on the singleton Host Operator on `rk-daemon` (target workspace remains the active route's workspace) | Preserves keyboard-first palette parity (Constitution V) after retiring the per-workspace pinned operator row's compose button; backend `POST /api/operator-request?server=<ws>` already routes to `rk-daemon`'s Host Operator per `SHL-24` | S:65 R:85 A:90 D:80 |
| 9 | Certain | Retire `board-switch-conductors` (`⌘O`) and `board-switch-operators` (`⇧⌘O`) from `keybindings.ts` while ensuring `parseOverrides` safely ignores any previously saved overrides for those retired IDs | Retired role boards have no navigation target; dropping the default chords frees `⌘O`/`⇧⌘O` cleanly without breaking users with stored keybinding overrides | S:70 R:85 A:90 D:85 |

9 assumptions (8 certain, 1 confident, 0 tentative, 0 unresolved).
