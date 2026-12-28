# Intake: Retire Legacy Boards on Grid (SHL-109)

**Change**: 261228-6u8t-retire-legacy-boards
**Created**: 2026-12-28

## Origin

> Plan: The Grid Project (`a8be2eda5241`) — Issue **SHL-109 — GR4d · Retire legacy Boards (`/board` route, UI, API, CLI, MCP, and docs) on `grid`**
>
> Retire the legacy **Boards** feature on branch `grid`, since Grid Tabs (`/workspace/{ws}/{tab_id}` / `/grid/$workspace/$tab`) natively provide arbitrary multi-terminal splits and stacks alongside webview, VS Code, and GUI surfaces.
>
> Scope specified in SHL-109:
> 1. Frontend (`app/frontend/`): Remove `/board/$name` route, Board UI components, hooks, API methods, palette actions, keybindings, and update/remove Board unit, Playwright E2E, demo, and benchmark specs.
> 2. Backend (`app/backend/`): Remove `/api/boards*` routes/handlers, Board-only session/pin helpers (`_rk-pin-*` board plumbing — keeping `_rk-iso-*` and non-board helpers intact), `xk board` CLI subcommands, and `board` MCP policy/schema entries; update CLI/MCP/help-dump tests cleanly.
> 3. Constitution, Skills & Memory Docs: Update `fab/project/constitution.md` Principle IV to remove `Board /board/$name` from the fixed route set; retire `docs/memory/hexokit/ui/boards.md` with a removal ledger row in `docs/memory/_shared/removed-domains.md`; update affected memory files, `docs/site/skill*.md`, `docs/site/boards.md`, `README.md`, and run `scripts/sync-skill.sh` + `fab docs-index`.
>
> Target base branch: `grid`. Produce 1 scoped PR referencing `SHL-109` (`Closes SHL-109`).

Initiated as a one-shot `/fab-new` invocation from the SHL-109 Plan Machine issue brief on branch `plan-shl-109` (based on `grid`).

## Why

Legacy Boards (`/board/$name`) existed as a tmux link-session workaround (`_rk-pin-*` sessions + `@rk_ses_pin_*` options + a separate mini-layout route) to view multiple terminal panes side-by-side across sessions/servers.

On branch `grid`, Grid Tabs natively support arbitrary multi-terminal splits and tab stacks alongside webview, VS Code, and GUI surfaces. Keeping legacy Boards around creates:

1. **Duplicate mental models and chrome clutter** — a dedicated `BOARDS` sidebar section, Host Overview `BOARDS` zone, per-row thumbtack pin icons and popovers, a `"boards"` sidebar section rail toggle, a separate `/board/$name` route mode in `TopBar`, and `board`-scoped keybindings (`⌘[`/`⌘]` shadow conflicts with global back/forward).
2. **Dead API, CLI, MCP, SSE, and settings surface** — 5 HTTP routes (`/api/boards*`), `xk board` CLI commands, the `board` MCP tool row, `board_order` in `config.yaml` / settings registry, and `event: board-changed` / `event: board-order` state-socket events that all maintain legacy `_rk-pin-*` tmux state.
3. **Test and documentation drag** — 11+ Board-specific Playwright E2E specs, 3 demo specs, a legacy `board` terminal-benchmark workload, and stale Board guidance across `constitution.md`, `docs/site/`, `README.md`, embedded skills, and `docs/memory/`.

Retiring Boards cleanly across the full stack removes dead code, shrinks the fixed route set (Constitution IV), eliminates the `global ↔ board` keybinding shadow complexity, and leaves `grid` with a single, coherent multi-pane surface model.

## What Changes

### 1. Frontend (`app/frontend/`)

#### Routes, Top Bar, and Shell
- **`src/router.tsx`**: Remove lazy `BoardPage` import, `boardRoute` (`/board/$name`), and route-tree registration. Navigating to `/board/<anything>` falls through to `NotFoundPage`.
- **`src/hooks/use-top-bar-mode.ts`**: Remove `boardParam` / `boardName` extraction and `"board"` mode derivation.
- **`src/contexts/top-bar-slot-context.tsx`**: Remove board-only slot fields (`boards`, `focusedPane`, `onRequestKill`, `autofit`, `onToggleAutofit`, etc.) and update comments.
- **`src/components/top-bar.tsx`** + **`src/components/top-bar.test.tsx`**: Remove `"board"` from `TopBarMode` (`"terminal" | "server" | "host" | "plan"`), remove `BoardModeInfo`, `BoardSwitcher`, `BoardAutofitToggle`, `BOARD_PREFIX`, board-only props (`boardName`, `boards`, `waitingPaneCount`, `focusedPane`, `onRequestKill`, `autofit`, `onToggleAutofit`), and `"board"` from all action `modes` arrays.
- **`src/contexts/session-context.tsx`**: Remove `subscribeBoardChange`, `subscribeBoardOrder`, `boardChangeSubscribersRef`, `boardOrderSubscribersRef`, `fireBoardOrder`, and the `"board-changed"` / `"board-order"` WebSocket event handlers.
- **`src/app.tsx`** + **`src/app.test.tsx`**: Remove `useBoards`, `useWindowPins`, `usePinActions`, `buildPinActions`, `readLastPinnedBoard`, board palette actions (`Pin: ...`, `Unpin: ...`, `Board: ...`), and board-specific layout wiring/props.

#### Board Components, Sidebar, Host Overview, and Shared Drag Constant
- **Delete Board component directory & pin UI**:
  - `src/components/board/` (`board-page.tsx`, `board-header.tsx`, `board-header.test.tsx`, `board-pane.tsx`, `board-pane.test.tsx`, `board-name.ts`)
  - `src/components/sidebar/boards-section.tsx` + `boards-section.test.tsx`
  - `src/components/sidebar/pin-popover.tsx` + `pin-popover.test.tsx`
  - `src/components/pin-icon.tsx` + `pin-icon.test.tsx`
- **Relocate `WINDOW_DRAG_MIME`**: Move `export const WINDOW_DRAG_MIME = "application/x-window-drag"` out of `boards-section.tsx` into a non-board shared module (e.g. `src/lib/drag-image.ts` or `src/lib/window-drag.ts`) and update imports in `src/components/surface-layout.tsx`, `src/components/compose-strip.tsx`, and `src/components/sidebar/index.tsx` so drag-to-split and drag-to-compose continue working unchanged.
- **`src/components/sidebar/index.tsx`** + **`index.test.tsx`**, **`window-row.tsx`**, **`row-flyout-card.tsx`**: Remove `BoardsSection` rendering, `useWindowPins`, `useActiveBoardName`, `onNavigateToBoard`, per-row `PinIcon` button, `PinPopover` mount, active-board accent border, and flyout `Pin to board` action. Clean up `rightPad` calculation in `window-row.tsx` now that `showPinIcon` is removed.
- **`src/hooks/use-sidebar-sections.ts`** + **`use-sidebar-sections.test.ts`**, **`src/components/sidebar/section-rail.tsx`**, **`src/hooks/use-global-palette-actions.ts`**: Remove `"boards"` from `SidebarSection` (`"plans" | "pane" | "host"`), `SIDEBAR_SECTIONS`, the sidebar section rail button, and the sidebar-section palette toggle.
- **`src/components/host-overview-page.tsx`** + **`host-overview-page.test.tsx`**: Remove `useBoards`, `useBoardListReorder`, and the `<section aria-label="Boards">` zone.
- **`src/lib/help-topics.ts`** + **`help-topics.test.ts`**, **`src/components/top-bar-overflow-menu.test.tsx`**: Remove `{ id: "boards", label: "Boards", ... }` from `HELP_TOPICS`.

#### Hooks, API, Lib, Palette, and Keybindings
- **Delete Board API, hooks, and libs**:
  - `src/api/boards.ts` + `boards.test.ts`
  - `src/hooks/use-boards.ts` + `use-boards.test.tsx`
  - `src/hooks/use-board-autofit.ts` + `use-board-autofit.test.ts`
  - `src/hooks/use-board-list-reorder.ts` + `use-board-list-reorder.test.ts`
  - `src/hooks/use-board-pane-reorder.ts` + `use-board-pane-reorder.test.ts`
  - `src/hooks/use-active-board.ts`
  - `src/hooks/use-pin-actions.ts` + `use-pin-actions.test.tsx`
  - `src/hooks/use-window-pins.ts`
  - `src/lib/board-reorder.ts` + `board-reorder.test.ts`
  - `src/lib/last-pinned-board.ts` + `last-pinned-board.test.ts`
  - `src/lib/palette/pin.ts` + `pin.test.ts`
  - `src/components/command-palette.boards.test.tsx`
- **`src/lib/palette/selection.ts`** + **`selection.test.ts`**, **`open.ts`**, **`cron.ts`**, **`shell.ts`**, **`server-kill.ts`**, **`src/lib/selection.ts`**, **`src/lib/open-in-app.ts`**, **`src/lib/last-window-per-server.ts`**: Remove any board-pin multi-select actions, `/board/` route checks, or board-specific palette gating.
- **`src/lib/keybindings.ts`** + **`keybindings.test.ts`**, **`src/hooks/use-keybinding-dispatch.ts`**:
  - Remove `"board"` from `BindingScope` (`"global" | "terminal" | "sidebar"`).
  - Remove `board-cycle-next` and `board-cycle-prev` built-in bindings (and add them to retired-override stripping in `parseOverrides` alongside `board-switch-conductors`/`board-switch-operators` so stale user overrides in `localStorage` drop silently).
  - Remove `global ↔ board` shadow comments/test cases (global `⌘[`/`⌘]` back/forward no longer have a board shadow partner).

#### Explicit Non-Board Preservations (Do NOT Delete)
- **`src/components/pinned-window-fit.tsx`** + **`pinned-window-fit.test.tsx`**, **`tests/e2e/pinned-window-fit.spec.ts`**, **`tests/e2e/_pinned-window-fit.ts`**, **`tests/e2e/_pinned-window-fit.sh`**, **`tests/demo/pinned-window-fit.demo.ts`**: These implement tmux `window-size manual` size-pinning (`Pinned 200×50 · Fit to Viewers`, `POST /api/windows/{id}/fit`) and have zero dependency on Boards — keep completely intact.
- **`tests/e2e/operator-pinned-row.spec.ts`**: Tests `@rk_win_role=operator` sidebar pinning — keep intact.
- **`src/lib/palette/quake-terminal.ts` (`buildQuakeTerminalPinAction`)**: Pins the quake drawer open against outside-click collapse — keep intact.

#### Frontend Tests, E2E, Demo, and Benchmarks
- **Delete Board E2E specs & helpers**:
  - `tests/e2e/_boards.ts`
  - `tests/e2e/board-autofit.spec.ts`
  - `tests/e2e/board-close-and-unpin.spec.ts`
  - `tests/e2e/board-list-reorder.spec.ts`
  - `tests/e2e/board-reorder.spec.ts`
  - `tests/e2e/boards-desktop-suspend.spec.ts`
  - `tests/e2e/boards-mobile.spec.ts`
  - `tests/e2e/boards-multi-server.spec.ts`
  - `tests/e2e/boards-pin-flow.spec.ts`
  - `tests/e2e/boards-same-session-multi-pane.spec.ts`
  - `tests/e2e/builtin-boards.spec.ts`
- **Delete Board demo specs**:
  - `tests/demo/groups-cur-scope-on-boards.demo.ts`
  - `tests/demo/role-boards.demo.ts`
- **Update remaining E2E / demo specs that mocked or referenced boards**: Clean up `/api/boards` route stubs or `BOARDS` assertions in `tests/e2e/_state-socket-mock.ts`, `sidebar-panels.spec.ts`, `minimal-ui.spec.ts`, `row-flyout.spec.ts`, `window-heading.spec.ts`, `top-bar-persistence.spec.ts`, `canonical-tab-links.spec.ts`, `restart-route-preserve.spec.ts`, `fresh-home-landing.spec.ts`, `sessions-scope-toggle.spec.ts`, `sidebar-multiselect-drag.spec.ts`, `connection-budget.spec.ts`, `compose-strip.spec.ts`, `settings-dialog.spec.ts`, and affected demo specs.
- **Terminal benchmark harness (`app/frontend/tests/bench/terminal-bench.spec.ts`, `scripts/bench-terminal.sh`, `scripts/bench-terminal-report.mjs`, `scripts/bench-terminal-report.test.mjs`)**: Remove `../e2e/_boards` import and the legacy `/board/`-backed `board` scaling workload (and decouple `echo` from `/board/<name>` so `bench-terminal` has zero `/api/boards` or `/board/` dependencies).

### 2. Backend (`app/backend/`)

#### HTTP API, SSE Hub, and Terminal Relay
- **Delete `api/boards.go`** and **`api/boards_test.go`**.
- **`api/router.go`** + **`api/router_test.go`**:
  - Remove routes: `GET /api/boards`, `GET /api/boards/{name}`, `POST /api/boards/{name}/pin`, `POST /api/boards/{name}/unpin`, `POST /api/boards/{name}/reorder`.
  - Remove `ListBoards`, `GetBoard`, `ListBoardEntries`, `PinBoard`, `UnpinBoard`, `ReorderBoard` from `TmuxOps` interface, `prodTmuxOps`, and test mocks; remove `lookupNeighbourKeys` and `neighbourNotFoundError`.
- **`api/sse.go`** + **`api/sse_test.go`**:
  - Remove `boardEventName` (`"board-changed"`), `boardChangedPayload`, `broadcastBoardChanged`, `cachedBoardOrderJSON`, `broadcastBoardOrder`, and the `board-order` connect-replay send.
- **`api/terminals_ws.go`** + **`api/terminals_ws_test.go`** + **`api/terminals_relay_test.go`**:
  - Remove the `_rk-pin-*` attach branch (`if pinSession, ok := tmux.PinSessionName(op.WindowID); ...`) so session resolution picks `iso → home`. Keep `_rk-iso-*` isolated relay session support completely intact.
- **`api/settings.go`** + **`api/settings_test.go`**:
  - Remove `board_order` special handling (`hasBoardOrder`, `validateBoardOrderPatch`, `broadcastBoardOrder` call, and `board_order` test cases).

#### Settings Registry
- **`internal/settings/settings.go`**, **`settings_test.go`**, **`registry_test.go`**:
  - Remove `BoardOrder []string`, the `board_order` registry entry, `GetBoardOrder`, `SetBoardOrder`, and unused `listSection` / `listValue` helpers if `board_order` was the sole `list`-kind key. Existing `config.yaml` files with a legacy `board_order:` section remain tolerated on read by the line-based YAML parser.

#### Tmux Substrate (`internal/tmux/`)
- **Relocate shared non-board helpers** from `internal/tmux/board.go` into `internal/tmux/tmux.go` (or a small helper file):
  - `ValidWindowID` (used by `tmux.go`, `iso.go`, `layout.go`, `operator_host.go`, `pane_target.go`, `webtab_lock.go`, `api/pr_nudge.go`)
  - `isAbsentOption`, `showSessionOption`, `setSessionOption`, `unsetSessionOption` (used by `tmux.go` for session color/flair/agent-preset)
- **Relocate `withBoardTmux(t)`** from `internal/tmux/board_test.go` into `internal/tmux/tmux_test.go` (renamed e.g. `withTestTmux(t)` and updated in `iso_test.go`, `hung_server_test.go`, `plan_issue_test.go`, `window_agent_preset_test.go`).
- **Delete `internal/tmux/board.go`** and **`internal/tmux/board_test.go`** (retiring `BoardOption`, `HomeOption`, `BoardOrderOption`, `BoardEntry`, `BoardSummary`, `ValidBoardName`, `ValidOrderKey`, `ReservedBoardName`, `BoardConductors`, `BoardOperators`, `ParseReservedBoardName`, `ReservedBoardError`, `ListBoardEntries`, `ListBoards`, `GetBoard`, `Pin`, `Unpin`, `Reorder`, `ComputeOrderKey`, etc.).
- **`internal/tmux/tmux.go`** + **`tmux_test.go`**:
  - Remove board-only helpers: `PinSessionName`, `WindowIDFromPinSession`, `ListPinSessionNames`.
  - Keep `IsoSessionPrefix = "_rk-iso-"`, `IsoSessionName`, `WindowIDFromIsoSession`, `EnsureIsoSession`, and `IsHiddenLinkSession` intact. Keep `_rk-pin-` filtered in `IsHiddenLinkSession` (as a legacy hidden prefix alongside `IsoSessionPrefix`) so pre-upgrade leftover `_rk-pin-*` tmux sessions never leak into user session lists.
- **`internal/tmux/session_facts.go`** + **`session_facts_test.go`** + **`cmd/xk/mux_sessions.go`** + **`mux_sessions_test.go`**:
  - Remove `SessionRolePin` (pre-upgrade `_rk-pin-*` sessions automatically fall into `SessionRoleReserved` via `strings.HasPrefix(name, ReservedSessionPrefix)`), and update `mux sessions` help text accordingly.
- **`internal/tmux/legacy_options.go`** + **`legacy_options_test.go`**:
  - Convert `@rk_board`, `@rk_home`, `@rk_board_order` to unset-only (`New: ""`, matching `@rk_ctl_keepalive`) and add unset-only rows for `@rk_ses_pin_board`, `@rk_ses_pin_home`, `@rk_ses_pin_order` so `MigrateLegacyOptions` cleans up retired board options on existing servers.

#### CLI (`cmd/xk/`) and MCP (`internal/mcp/`)
- **Delete `cmd/xk/board.go`**, **`cmd/xk/board_test.go`**, and **`app/backend/tests/demo/role-boards.demo`**.
- **`cmd/xk/root.go`**: Remove `root.AddCommand(newBoardCmd())`.
- **`cmd/xk/target_resolve.go`** + **`target_resolve_test.go`**, **`cmd/xk/host_dispatch_test.go`**: Remove `"board pin"`, `"board unpin"`, `"board reorder"` routing cases, remote `"board"` receipt rendering, and board dispatch test cases.
- **`internal/mcp/policy.go`**, **`invert.go`**, **`policy_test.go`**, **`invert_test.go`**, **`exec_test.go`**, **`cmd/xk/mcp_test.go`**, **`cmd/xk/mcp_e2e_test.go`**:
  - Remove `boardDescription`, the `Tool: "board"` policy row, the `invert.go` `row.Tool == "board"` carve-out, and `TestMCPBoardSchema` / `TestTableBoardRow` / `TestBuildArgvBoardActionEnum`.
  - Update tool allowlist assertions across `policy_test.go`, `mcp_test.go`, `mcp_e2e_test.go`, and update `help_dump_test.go` / CLI surface tests cleanly.

### 3. Constitution, Skills, Site Docs, and Memory Docs

- **`fab/project/constitution.md`**: Update Principle IV (Minimal Surface Area) to remove `Board /board/$name` from the fixed route set (leaving `/`, Grid workspace routes `/workspace/{ws}[/{tab_id}]` — currently mounted at `/grid[/$workspace[/$tab]]` alongside transitional legacy `/$server[/$window]` until GR5 — `/plan/$id`, plus the Not Found fallback).
- **Site & Skill docs**:
  - Delete `docs/site/boards.md` and remove the Boards section / `xk board` table row from `README.md`.
  - Update `docs/site/skill.md`, `docs/site/skill/address.md`, `docs/site/skill/display.md`, `docs/site/skill/mux.md` to remove `xk board`, `board` MCP tool references, `board-pinnable identity`, and `pin` (`_rk-pin-*`) role docs.
  - Run `scripts/sync-skill.sh` so embedded `app/backend/cmd/xk/skill/*.md` stays byte-identical to `docs/site/` (satisfying `TestSkillEmbedMatchesCanonical`).
- **Memory docs (`docs/memory/`)**:
  - Delete `docs/memory/hexokit/ui/boards.md` and record its tombstone row in `docs/memory/_shared/removed-domains.md`.
  - Update `docs/memory/hexokit/ui/routes-and-shell.md`, `ui/sidebar.md`, `ui/top-bar.md`, `ui/keyboard-and-palette.md`, `api-and-sockets.md`, `configuration.md`, `mcp.md`, `tmux-sessions.md`, `conductor.md`, `architecture.md`, and `architecture/cli.md` to remove legacy Boards documentation and broken `ui/boards` links.
  - Run `fab docs-index` and verify `fab docs-index --check` passes with zero broken links.

### 4. Verification & PR Evidence

- Run `just lint`, `just test-backend-race`, `just test-demo`, `just test-frontend`, and Playwright E2E checks (each shard `<=5 min`, 6 min wall timeout).
- Produce PR evidence targeting `grid` referencing `SHL-109` (`Closes SHL-109`): include screenshot / `just demo` evidence showing the clean sidebar and Host Overview without `BOARDS`, plus CLI before/after transcript if applicable.

## Affected Memory

- `hexokit/ui/boards`: (remove) Retire legacy Boards memory file and add a tombstone row to `docs/memory/_shared/removed-domains.md`
- `_shared/removed-domains`: (modify) Add removal ledger row for retired `hexokit/ui/boards.md`
- `hexokit/ui/routes-and-shell`: (modify) Remove `/board/$name` route, `BoardPage`, Host Overview `BOARDS` zone, and board-route shell rules
- `hexokit/ui/sidebar`: (modify) Remove `BoardsSection`, per-row `PinIcon`/`PinPopover`, active-board accent border, `"boards"` section rail entry, and flyout pin action
- `hexokit/ui/top-bar`: (modify) Remove `"board"` `TopBarMode`, `BoardModeInfo`, `BoardSwitcher`, and `BoardAutofitToggle`
- `hexokit/ui/keyboard-and-palette`: (modify) Remove `"board"` binding scope, `board-cycle-next`/`board-cycle-prev`, `global ↔ board` shadow notes, and `Pin:`/`Unpin:`/`Board:` palette actions
- `hexokit/api-and-sockets`: (modify) Remove `/api/boards*` routes, `board_order` from `/api/settings`, and `event: board-changed` / `event: board-order` from `/ws/state`
- `hexokit/configuration`: (modify) Remove `board_order` registry key and `listSection`/`listValue` notes
- `hexokit/mcp`: (modify) Remove `board` MCP tool from the compiled-in allowlist, schema, and `invert.go` carve-out
- `hexokit/tmux-sessions`: (modify) Remove board pin-session plumbing (`Pin`/`Unpin`/`Reorder`, `@rk_ses_pin_*` active use, `SessionRolePin`), noting `_rk-pin-*` remains filtered/reserved and board options are retired unset-only in `MigrateLegacyOptions`
- `hexokit/conductor`: (modify) Remove `tmux.BoardConductors` / `ParseReservedBoardName` and `/board/conductors` / `/board/operators` references
- `hexokit/architecture`: (modify) Remove `ui/boards` route from the map file
- `hexokit/architecture/cli`: (modify) Remove `xk board` subcommands and remote `board` dispatch

## Impact

- **Frontend (`app/frontend/`)**: Router, TopBar, SessionContext, AppShell, Sidebar, WindowRow, RowFlyoutCard, HostOverviewPage, CommandPalette, Keybindings, HelpTopics, SidebarSections, unit tests, Playwright E2E suite, demo specs, and terminal benchmark harness.
- **Backend (`app/backend/`)**: HTTP router & handlers (`api/`), SSE hub (`api/sse.go`), terminal WebSocket relay (`api/terminals_ws.go`), settings registry (`internal/settings/`), tmux substrate (`internal/tmux/`), CLI (`cmd/xk/`), MCP policy & inverter (`internal/mcp/`), embedded skills (`cmd/xk/skill/`), and Go/CLI demo tests.
- **Governance & Docs**: `fab/project/constitution.md` Principle IV, `README.md`, `docs/site/`, `docs/memory/`, and `scripts/bench-terminal*`.
- **Unchanged / Preserved**: Grid routes (`/grid[/$workspace[/$tab]]`), legacy tmux workspace/tab views (`/$server[/$window]`), Plan route (`/plan/$id`), `_rk-iso-*` isolated relay sessions, window size-pinning (`pinned-window-fit.*`), operator row pinning (`@rk_win_role=operator`), quake drawer pin (`buildQuakeTerminalPinAction`), and `WINDOW_DRAG_MIME` drag-to-split / drag-to-compose.

## Open Questions

None — all scope boundaries and preservation invariants are resolved from the SHL-109 brief and codebase inspection.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Preserve `pinned-window-fit.*`, `operator-pinned-row.spec.ts`, and `buildQuakeTerminalPinAction` untouched | Codebase inspection confirms `pinned-window-fit` governs tmux `window-size manual` sizing (`POST /api/windows/{id}/fit`) with zero Board references; operator pinned row and quake drawer pin are likewise unrelated to Boards | S:95 R:95 A:100 D:95 |
| 2 | Certain | Delete all `_rk-pin-*` board plumbing and `SessionRolePin` while keeping `_rk-iso-*` intact, keeping `_rk-pin-` filtered in `IsHiddenLinkSession`, and making board tmux options unset-only in `legacy_options.go` | Follows SHL-109 scope ("keep `_rk-iso-*` or any non-board helpers intact") and `fab/project/context.md` option-retirement rules (`New: ""` like `@rk_ctl_keepalive`), while preventing pre-upgrade `_rk-pin-*` sessions from leaking into user lists | S:85 R:85 A:90 D:85 |
| 3 | Certain | Remove `board_order` from `internal/settings`, `api/settings.go`, and `event: board-order`/`event: board-changed` from `api/sse.go` and `session-context.tsx` | `board_order` and both state-socket events exist solely for Boards; `settings.Load()`'s line-based YAML parser tolerates unknown legacy keys in existing `config.yaml` files | S:85 R:85 A:95 D:90 |
| 4 | Certain | Relocate shared non-board utilities (`WINDOW_DRAG_MIME`, `ValidWindowID`, `showSessionOption`/`setSessionOption`/`unsetSessionOption`/`isAbsentOption`, and `withBoardTmux` test helper) before deleting board files | Direct grep shows non-board callers (`surface-layout.tsx`, `compose-strip.tsx`, `tmux.go`, `iso.go`, `pr_nudge.go`, non-board tmux tests) depend on these helpers | S:90 R:95 A:100 D:95 |
| 5 | Certain | Remove the legacy `/board/`-backed `board` workload from `terminal-bench.spec.ts` / `scripts/bench-terminal*` and decouple the `echo` workload from `/board/` | `terminal-bench.spec.ts` imports deleted `../e2e/_boards` and navigates to `/board/<name>`; cleaning it prevents dead-route failures in `just bench-terminal` and its report unit tests | S:75 R:85 A:85 D:80 |
| 6 | Certain | Update `fab/project/constitution.md` Principle IV to remove `Board /board/$name` from the fixed route set per SHL-109 | Directly mandated by SHL-109 scope; removes the retired route while reflecting Grid workspace routes (`/workspace/{ws}[/{tab_id}]` / `/grid/...`), `/plan/$id`, transitional `/$server[/$window]`, and Not Found fallback | S:85 R:90 A:85 D:75 |
| 7 | Certain | Set change `base_branch` to `grid` and produce 1 scoped PR targeting `grid` referencing `SHL-109` (`Closes SHL-109`) with clean-sidebar PR evidence | Explicitly specified in SHL-109 Completion & Handoff Rule and Constitution § PR Evidence | S:100 R:95 A:100 D:100 |

7 assumptions (7 certain, 0 confident, 0 tentative, 0 unresolved).
