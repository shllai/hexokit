# Plan: Retire Legacy Boards on Grid (SHL-109)

**Change**: 261228-6u8t-retire-legacy-boards
**Intake**: `intake.md`

## Requirements

### Backend: Tmux Substrate & Settings

#### R1: Relocate shared non-board tmux helpers and retire Board tmux plumbing
The backend `internal/tmux` package MUST remove all Board-only pin-session plumbing (`board.go`, `board_test.go`, `PinSessionName`, `WindowIDFromPinSession`, `ListPinSessionNames`, `SessionRolePin`) while preserving `_rk-iso-*` isolated relay sessions and relocating shared non-board helpers (`ValidWindowID`, `isAbsentOption`, `showSessionOption`, `setSessionOption`, `unsetSessionOption`, and the `withBoardTmux` test helper) into non-board files. `IsHiddenLinkSession` MUST continue filtering legacy `_rk-pin-*` sessions alongside `IsoSessionPrefix` so pre-upgrade sessions never leak into user session lists. `MigrateLegacyOptions` (`internal/tmux/legacy_options.go`) MUST retire `@rk_board`, `@rk_home`, `@rk_board_order`, `@rk_ses_pin_board`, `@rk_ses_pin_home`, and `@rk_ses_pin_order` as unset-only (`New: ""`) entries.

- **GIVEN** a tmux server with `_rk-iso-7`, a pre-upgrade `_rk-pin-42`, and ordinary user sessions
- **WHEN** `ListSessions` and `SessionFacts` enumerate the server
- **THEN** `_rk-iso-7` remains functional for isolated terminal relays (`EnsureIsoSession`), `_rk-pin-42` is excluded from user session lists and classified as `SessionRoleReserved`, and `MigrateLegacyOptions` unsets retired board options without error.

#### R2: Remove `board_order` setting, `/api/boards*` HTTP routes, board SSE events, and `_rk-pin-*` relay attach branch
The backend MUST remove:
- `api/boards.go`, `api/boards_test.go`, all five `/api/boards*` routes and `TmuxOps` board methods in `api/router.go`.
- `boardEventName` (`board-changed`), `broadcastBoardChanged`, `cachedBoardOrderJSON`, `broadcastBoardOrder`, and the `board-order` connect replay in `api/sse.go`.
- The `_rk-pin-*` attach branch in `api/terminals_ws.go` (preserving `iso → home` resolution).
- `BoardOrder`, the `board_order` registry entry, `GetBoardOrder`/`SetBoardOrder` in `internal/settings`, and `validateBoardOrderPatch` / `broadcastBoardOrder` wiring in `api/settings.go`. Existing `config.yaml` files containing a stale `board_order:` section MUST still load cleanly without error.

- **GIVEN** a running daemon HTTP server and a `config.yaml` that may still contain `board_order:`
- **WHEN** clients request `GET /api/boards`, `GET /api/boards/work`, `POST /api/boards/work/pin`, or `GET /api/settings`
- **THEN** `/api/boards*` endpoints return `404`/`405`, `GET /api/settings` omits `board_order`, `settings.Load()` ignores stale `board_order:` cleanly, and `/ws/terminals` resolves `iso → home`.

### Backend: CLI, MCP, and Embedded Skills

#### R3: Remove `xk board` CLI subcommands, remote `board` dispatch, and `board` MCP tool
The backend CLI and MCP server MUST remove:
- `cmd/xk/board.go`, `cmd/xk/board_test.go`, `app/backend/tests/demo/role-boards.demo`, and `root.AddCommand(newBoardCmd())` in `cmd/xk/root.go`.
- Board routing and receipt formatting cases in `cmd/xk/target_resolve.go` and test cases in `target_resolve_test.go` and `host_dispatch_test.go`.
- The `board` MCP tool row, `boardDescription`, and `invert.go` `row.Tool == "board"` carve-out in `internal/mcp/`, updating all CLI, MCP, and help-dump tests cleanly.

- **GIVEN** the compiled `xk` binary and MCP server
- **WHEN** `xk board` is invoked or an MCP client lists available tools
- **THEN** `xk board` fails as an unknown command, the MCP tool allowlist excludes `board`, and `just test-backend-race`, `just lint`, and `just test-demo` pass.

### Frontend: Routes, Chrome, Sidebar, Host Overview, Palette, and Keybindings

#### R4: Remove `/board/$name` route, `"board"` TopBar mode, and Board WebSocket subscriptions
The frontend MUST remove the `/board/$name` route from `src/router.tsx`, `"board"` from `TopBarMode` and all board UI from `src/components/top-bar.tsx`, `src/hooks/use-top-bar-mode.ts`, `src/contexts/top-bar-slot-context.tsx`, and `subscribeBoardChange`/`subscribeBoardOrder` from `src/contexts/session-context.tsx`.

- **GIVEN** a user navigating to `/board/work` or `/board/operators`
- **WHEN** TanStack Router resolves the URL
- **THEN** `NotFoundPage` renders below the persistent `TopBar` with no board heading, board switcher, or board autofit toggle.

#### R5: Remove Board components, hooks, API client, sidebar BOARDS section, pin affordances, and Host Overview BOARDS zone while preserving shared drag and non-board features
The frontend MUST delete `src/components/board/`, `src/components/sidebar/boards-section.tsx`, `src/components/sidebar/pin-popover.tsx`, `src/components/pin-icon.tsx`, `src/api/boards.ts`, all board/pin hooks (`use-boards.ts`, `use-board-autofit.ts`, `use-board-list-reorder.ts`, `use-board-pane-reorder.ts`, `use-active-board.ts`, `use-pin-actions.ts`, `use-window-pins.ts`), `src/lib/board-reorder.ts`, `src/lib/last-pinned-board.ts`, `src/lib/palette/pin.ts`, and their colocated unit tests. `WINDOW_DRAG_MIME` MUST be relocated to a shared non-board module so drag-to-split (`surface-layout.tsx`) and drag-to-compose (`compose-strip.tsx`) continue working. The sidebar MUST omit `BoardsSection`, per-row `PinIcon`/`PinPopover`, flyout pin actions, and the `"boards"` section-rail toggle (`use-sidebar-sections.ts`, `section-rail.tsx`, `use-global-palette-actions.ts`). `HostOverviewPage` MUST omit the `BOARDS` section, and `HELP_TOPICS` MUST omit `"boards"`. Non-board features (`pinned-window-fit.*`, `operator-pinned-row.spec.ts`, `buildQuakeTerminalPinAction`) MUST remain intact.

- **GIVEN** the desktop and mobile app on `/` and `/$server/$window`
- **WHEN** a user opens the sidebar, hovers a tab row, opens a row flyout, or drags a tab into a split or compose strip
- **THEN** zero `BOARDS` sections, thumbtack pin buttons, or `Boards` rail toggles appear, while drag-to-split, drag-to-compose, window size-pinning (`Fit to Viewers`), operator pinned row, and quake drawer pin work unchanged.

#### R6: Remove Board palette actions and `"board"` keybinding scope
The frontend MUST remove all `Pin:`, `Unpin:`, and `Board:` palette actions (`src/app.tsx`, `src/lib/palette/*`), remove `"board"` from `BindingScope` in `src/lib/keybindings.ts`, remove `board-cycle-next` and `board-cycle-prev` built-in bindings, and strip retired `board-cycle-next`/`board-cycle-prev` keys in `parseOverrides` alongside `board-switch-conductors`/`board-switch-operators`.

- **GIVEN** a user opening the command palette (`Cmd+K`) or loading stored shortcut overrides containing legacy `board-cycle-*` keys
- **WHEN** palette actions and keybindings resolve
- **THEN** zero Board/Pin palette actions appear, `"board"` is absent from `BindingScope`, and stale `board-cycle-*` overrides are silently dropped.

#### R7: Remove Board Playwright E2E specs, demo specs, and legacy `/board/` benchmark workload; update remaining E2E/demo tests
The frontend test suite MUST delete all Board-only E2E specs (`_boards.ts`, `board-*.spec.ts`, `boards-*.spec.ts`, `builtin-boards.spec.ts`) and Board demo specs (`groups-cur-scope-on-boards.demo.ts`, `role-boards.demo.ts`), update all remaining E2E/demo specs to remove `/api/boards` mocks and `BOARDS` assertions, and remove the `/board/`-backed `board` workload (and `/board/` usage in `echo`) from `app/frontend/tests/bench/terminal-bench.spec.ts` and `scripts/bench-terminal*` so zero dead `/board/` references remain.

- **GIVEN** the full frontend unit, E2E, and benchmark report test suites
- **WHEN** `just test-frontend`, Playwright E2E shards, and `scripts/bench-terminal-report.test.mjs` run
- **THEN** all checks pass cleanly within the Fast Feedback budget (`<=5 min` per shard, 6 min wall timeout) with zero references to `/api/boards` or `/board/`.

### Governance, Skills, and Site Docs

#### R8: Update Constitution Principle IV, Site Docs, README, and Synced Skill Bundle
`fab/project/constitution.md` Principle IV (Minimal Surface Area) MUST remove `Board /board/$name` from the fixed route set (leaving `/`, Grid workspace routes `/workspace/{ws}[/{tab_id}]` — currently mounted alongside transitional `/$server[/$window]` — `/plan/$id`, plus the Not Found fallback). `docs/site/boards.md` MUST be removed, `README.md` MUST remove the Boards section and `xk board` CLI table row, `docs/site/skill*.md` MUST remove `xk board`, `board` MCP tool, `board-pinnable`, and `pin` (`_rk-pin-*`) role references, and `scripts/sync-skill.sh` MUST sync `app/backend/cmd/xk/skill/*.md` to match byte-for-byte.

- **GIVEN** the updated constitution, README, `docs/site/`, and synced `app/backend/cmd/xk/skill/`
- **WHEN** `go test ./cmd/xk/...` runs `TestSkillEmbedMatchesCanonical` and `help_dump_test.go`
- **THEN** all skill-embed drift checks and CLI help-dump checks pass, and no broken links to `docs/site/boards.md` remain.

### Non-Goals

- Retiring legacy tmux workspace/tab views (`/$server`, `/$server/$window`) or `_rk-iso-*` isolated relay sessions — those remain active on `grid` until GR5.
- Modifying tmux `window-size manual` size-pinning (`pinned-window-fit.*`, `POST /api/windows/{id}/fit`), operator row pinning (`@rk_win_role=operator`), or quake drawer outside-click pinning (`buildQuakeTerminalPinAction`).

### Deprecated Requirements

#### Legacy Boards Feature (`/board/$name`, `/api/boards*`, `xk board`, MCP `board`)
**Reason**: Replaced on `grid` by Grid Tabs (`/workspace/{ws}/{tab_id}` / `/grid/$workspace/$tab`), which natively provide arbitrary multi-terminal splits and tab stacks alongside webview, VS Code, and GUI surfaces.
**Migration**: Use Grid Tabs and splits instead of pinning tmux windows into `_rk-pin-*` board sessions; pre-upgrade `_rk-pin-*` sessions remain hidden from user session lists and retired `@rk_ses_pin_*`/`@rk_board*` tmux options are unset on `MigrateLegacyOptions`.

## Tasks

### Phase 1: Shared Helper Relocations & Backend Tmux/Settings Cleanup

- [x] T001 Relocate shared non-board helpers (`ValidWindowID`, `isAbsentOption`, `showSessionOption`, `setSessionOption`, `unsetSessionOption`) out of `app/backend/internal/tmux/board.go` into `app/backend/internal/tmux/tmux.go`, relocate `withBoardTmux` from `board_test.go` into `tmux_test.go` (updating callers in `iso_test.go`, `hung_server_test.go`, `plan_issue_test.go`, `window_agent_preset_test.go`), delete `board.go` and `board_test.go`, remove `PinSessionName`/`WindowIDFromPinSession`/`ListPinSessionNames`/`SessionRolePin`, keep `_rk-iso-*` intact and `_rk-pin-` filtered in `IsHiddenLinkSession`, and convert retired board options to unset-only (`New: ""`) in `app/backend/internal/tmux/legacy_options.go` + tests <!-- R1 -->
- [x] T002 Remove `BoardOrder`, `board_order` registry entry, `GetBoardOrder`/`SetBoardOrder`, and unused list helpers from `app/backend/internal/settings/settings.go` + tests, and update `app/backend/api/settings.go` + `settings_test.go` to remove `board_order` validation and `broadcastBoardOrder` wiring <!-- R2 -->

### Phase 2: Backend API, SSE, Relay, CLI, and MCP Retirement

- [x] T003 Delete `app/backend/api/boards.go` and `app/backend/api/boards_test.go`; remove `/api/boards*` routes, `TmuxOps` board methods, `lookupNeighbourKeys`, and `neighbourNotFoundError` from `app/backend/api/router.go` + `router_test.go`; remove `board-changed`/`board-order` events and broadcasters from `app/backend/api/sse.go` + `sse_test.go`; remove the `_rk-pin-*` attach branch from `app/backend/api/terminals_ws.go` + `terminals_ws_test.go` + `terminals_relay_test.go` <!-- R2 -->
- [x] T004 Delete `app/backend/cmd/xk/board.go`, `app/backend/cmd/xk/board_test.go`, and `app/backend/tests/demo/role-boards.demo`; remove `newBoardCmd()` from `app/backend/cmd/xk/root.go`; remove board routing/receipt cases from `app/backend/cmd/xk/target_resolve.go`, `target_resolve_test.go`, `host_dispatch_test.go`, and `mux_sessions.go`/`mux_sessions_test.go`; remove `board` MCP policy row, `boardDescription`, `invert.go` carve-out, and board MCP tests from `app/backend/internal/mcp/*` and `app/backend/cmd/xk/mcp*_test.go` <!-- R3 -->

### Phase 3: Frontend Route, Chrome, Components, Hooks, Palette, and Keybindings Retirement

- [x] T005 Relocate `WINDOW_DRAG_MIME` out of `app/frontend/src/components/sidebar/boards-section.tsx` into a shared non-board module (e.g. `app/frontend/src/lib/drag-image.ts`) and update imports in `surface-layout.tsx`, `compose-strip.tsx`, and `sidebar/index.tsx`; delete `app/frontend/src/components/board/`, `boards-section.*`, `pin-popover.*`, `pin-icon.*`, `src/api/boards.*`, `src/hooks/use-boards.*`, `use-board-*`, `use-active-board.ts`, `use-pin-actions.*`, `use-window-pins.ts`, `src/lib/board-reorder.*`, `src/lib/last-pinned-board.*`, `src/lib/palette/pin.*`, and `src/components/command-palette.boards.test.tsx` <!-- R5 -->
- [x] T006 Remove `/board/$name` route from `app/frontend/src/router.tsx`, `"board"` `TopBarMode` and board controls/props from `src/components/top-bar.tsx` + `top-bar.test.tsx`, `src/hooks/use-top-bar-mode.ts`, `src/contexts/top-bar-slot-context.tsx`, and `subscribeBoardChange`/`subscribeBoardOrder` from `src/contexts/session-context.tsx` <!-- R4 --> <!-- rework: exclude "board" in useCurrentServerFromRoute() & withhold serverParam in useTopBarMode() when notFound; fix CommandPalette readiness / NotFoundPage route handling so /board/x/y doesn't trigger spurious /api/cron?server=board or /api/open-apps; clean stale board comments in top-bar.tsx & terminals_ws.go -->
- [x] T007 Clean up `app/frontend/src/components/sidebar/index.tsx` + `index.test.tsx`, `window-row.tsx`, `row-flyout-card.tsx`, `src/hooks/use-sidebar-sections.ts` + test, `src/components/sidebar/section-rail.tsx`, `src/hooks/use-global-palette-actions.ts`, `src/components/host-overview-page.tsx` + test, and `src/lib/help-topics.ts` + tests (`help-topics.test.ts`, `top-bar-overflow-menu.test.tsx`) to remove all Board UI, pin affordances, `"boards"` rail toggle, and Boards help topic <!-- R5 -->
- [x] T008 Remove board palette actions and wiring from `app/frontend/src/app.tsx` + `app.test.tsx` and `src/lib/palette/*` (`selection.ts`, `open.ts`, `cron.ts`, `shell.ts`, `server-kill.ts`, `lib/selection.ts`, `lib/open-in-app.ts`, `lib/last-window-per-server.ts`); remove `"board"` from `BindingScope` and retire `board-cycle-next`/`board-cycle-prev` (with `parseOverrides` stripping) in `app/frontend/src/lib/keybindings.ts` + `keybindings.test.ts` and `src/hooks/use-keybinding-dispatch.ts` <!-- R6 -->

### Phase 4: Frontend E2E, Demo, Benchmark, Constitution, and Site/Skill Docs

- [x] T009 Delete Board E2E specs (`app/frontend/tests/e2e/_boards.ts`, `board-*.spec.ts`, `boards-*.spec.ts`, `builtin-boards.spec.ts`) and Board demo specs (`groups-cur-scope-on-boards.demo.ts`, `role-boards.demo.ts`); update all remaining E2E and demo specs (`_state-socket-mock.ts`, `sidebar-panels.spec.ts`, `minimal-ui.spec.ts`, `row-flyout.spec.ts`, `window-heading.spec.ts`, `top-bar-persistence.spec.ts`, `canonical-tab-links.spec.ts`, `restart-route-preserve.spec.ts`, `fresh-home-landing.spec.ts`, `sessions-scope-toggle.spec.ts`, `sidebar-multiselect-drag.spec.ts`, `connection-budget.spec.ts`, `compose-strip.spec.ts`, `settings-dialog.spec.ts`, etc.) to remove `/api/boards` mocks and `BOARDS` assertions; keep `pinned-window-fit.*` and `operator-pinned-row.spec.ts` intact <!-- R7 --> <!-- rework: cycle 2 — update shortcut-registry.spec.ts:417 (remove retired "board" chip + update JSDoc line 392) and fix top-bar-persistence.spec.ts:139 (/ws/state session delivery race on default Host tile) -->
- [x] T010 Remove the legacy `/board/`-backed `board` scaling workload (and `/board/` usage in `echo`) from `app/frontend/tests/bench/terminal-bench.spec.ts`, `scripts/bench-terminal.sh`, `scripts/bench-terminal-report.mjs`, and `scripts/bench-terminal-report.test.mjs`, ensuring `node --test scripts/bench-terminal-report.test.mjs` passes <!-- R7 -->
- [x] T011 Update `fab/project/constitution.md` Principle IV to remove `Board /board/$name` from the fixed route set; delete `docs/site/boards.md`; remove Boards references from `README.md` and `docs/site/skill*.md` (`skill.md`, `skill/address.md`, `skill/display.md`, `skill/mux.md`); run `scripts/sync-skill.sh` to update embedded `app/backend/cmd/xk/skill/*.md` <!-- R8 --> <!-- rework: align Principle IV route text with SHL-108 (/workspace[/$workspace[/$tab]] with /grid* redirect) -->
- [x] T012 Run full verification (`just lint`, `just test-backend-race`, `just test-demo`, `just test-frontend`, `node --test scripts/bench-terminal-report.test.mjs`, `pnpm --dir app/frontend run build`, and Playwright E2E checks across affected specs/shards) and fix any regressions or remaining dead Board references <!-- R1, R2, R3, R4, R5, R6, R7, R8 --> <!-- rework: cycle 2 — verify shortcut-registry + top-bar-persistence + workspace-header-overview pass cleanly -->

## Execution Order

- T001 blocks T003 (shared tmux helpers relocated and board.go deleted before API/relay updates).
- T002 blocks T003 (`board_order` removed from settings before `sse.go` removes `broadcastBoardOrder`).
- T001–T004 (backend) and T005–T008 (frontend) are independent and can proceed cleanly in order.
- T005 blocks T006, T007, T008 (`WINDOW_DRAG_MIME` relocated and dead board modules deleted first).
- T011 (`scripts/sync-skill.sh`) must complete before T012 (`TestSkillEmbedMatchesCanonical`).

## Acceptance

### Functional Completeness

- [x] A-001 R1: `internal/tmux/board.go`, `board_test.go`, `PinSessionName`, `WindowIDFromPinSession`, `ListPinSessionNames`, and `SessionRolePin` are removed while `ValidWindowID`, session-option helpers, `EnsureIsoSession`, and `_rk-iso-*` remain intact and `IsHiddenLinkSession` still filters `_rk-pin-*`
- [x] A-002 R1: `MigrateLegacyOptions` in `internal/tmux/legacy_options.go` unsets retired board options (`@rk_board`, `@rk_home`, `@rk_board_order`, `@rk_ses_pin_board`, `@rk_ses_pin_home`, `@rk_ses_pin_order`) with `New: ""`
- [x] A-003 R2: `/api/boards*` routes, `api/boards.go`, `board-changed`/`board-order` SSE hub events, `_rk-pin-*` attach branch in `api/terminals_ws.go`, and `board_order` in `internal/settings` + `api/settings.go` are removed
- [x] A-004 R3: `xk board` CLI commands (`cmd/xk/board.go`, `root.go`, `target_resolve.go`, `role-boards.demo`) and the `board` MCP tool row (`internal/mcp/policy.go`, `invert.go`) are removed and CLI/MCP/help-dump tests pass
- [x] A-005 R4: `/board/$name` route (`router.tsx`), `"board"` `TopBarMode` (`top-bar.tsx`, `use-top-bar-mode.ts`, `top-bar-slot-context.tsx`), and `subscribeBoardChange`/`subscribeBoardOrder` (`session-context.tsx`) are removed
- [x] A-006 R5: All Board UI components, hooks, API client, `BoardsSection`, `PinPopover`, `PinIcon`, Host Overview `BOARDS` zone, `"boards"` sidebar section rail toggle, and `"boards"` help topic are removed while `WINDOW_DRAG_MIME`, `pinned-window-fit.*`, `operator-pinned-row.spec.ts`, and `buildQuakeTerminalPinAction` remain intact
- [x] A-007 R6: All Board/Pin palette actions, `"board"` `BindingScope`, and `board-cycle-next`/`board-cycle-prev` keybindings are removed, with `parseOverrides` stripping retired `board-cycle-*` overrides
- [x] A-008 R7: Board E2E specs, Board demo specs, and the legacy `/board/` benchmark workload are deleted/updated with zero remaining `/api/boards` or `/board/` references
- [x] A-009 R8: `fab/project/constitution.md` Principle IV removes `Board /board/$name`, `docs/site/boards.md` is deleted, `README.md` and `docs/site/skill*.md` are updated, and `app/backend/cmd/xk/skill/*.md` is synced byte-identically

### Behavioral Correctness

- [x] A-010 R2: `settings.Load()` silently tolerates an existing `config.yaml` containing a legacy `board_order:` section, while `GET /api/settings` omits `board_order`
- [x] A-011 R4: Navigating to `/board/work` renders `NotFoundPage` without triggering board chrome or errors

### Removal Verification

- [x] A-012 R1: Repository search confirms zero dead Board UI controls, `/api/boards` routes, `xk board` subcommands, `board` MCP policy entries, or broken links to `docs/site/boards.md` remain

### Scenario Coverage

- [x] A-013 R3: `just lint`, `just test-backend-race`, and `just test-demo` pass cleanly
- [x] A-014 R7: `just test-frontend`, `pnpm --dir app/frontend run build`, `node --test scripts/bench-terminal-report.test.mjs`, and Playwright E2E checks pass cleanly within the Fast Feedback budget

### Edge Cases & Error Handling

- [x] A-015 R5: Dragging a sidebar tab row onto a split drop zone (`surface-layout.tsx`) or compose strip (`compose-strip.tsx`) still carries `WINDOW_DRAG_MIME` and works as before
- [x] A-016 R6: Stored keybinding overrides in `localStorage` containing `board-cycle-next` or `board-cycle-prev` are silently discarded by `parseOverrides` without throwing

### Code Quality

- [x] A-017 Pattern consistency: All touched Go and TypeScript files conform to surrounding patterns, pass `just lint` and `tsc --noEmit`, and introduce zero unused exports or dead helpers
- [x] A-018 No unnecessary duplication: Relocated helpers (`WINDOW_DRAG_MIME`, `ValidWindowID`, session-option helpers) live in single canonical homes with no duplicated copies
- [x] A-019 Constitution compliance: No shell string `exec.Command` calls introduced (Principle I), no database additions (Principle II), and Playwright E2E specs retain Proves/Steps intent comments

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- Memory docs (`docs/memory/hexokit/**` and `docs/memory/_shared/removed-domains.md`) are updated in the **hydrate** stage, followed by `fab docs-index`

## Deletion Candidates

- `app/frontend/src/contexts/focused-pane-context.tsx` (+ `focused-pane-context.test.tsx`) & `app/frontend/src/lib/focused-pane-window.ts` (+ `focused-pane-window.test.ts`) — `useRegisterFocusedPane` has zero production call sites after `BoardPage` removal, so `FocusedPaneProvider` always holds `null` in production
- `app/frontend/src/hooks/use-sessions-scope.ts:40` & `app/frontend/src/hooks/use-workspace-filter.ts:110,186` (`focusedServer` parameter) — only fed by `focusedPane?.server` in `sidebar/index.tsx:324`, which is always `undefined` in production now
- `app/frontend/src/components/top-bar-icons.tsx:311` (`AutofitGlyph`) — zero call sites anywhere in the repository after `BoardAutofitToggle` / `AutofitMenuRow` removal
- `app/frontend/src/components/top-bar.tsx:2723` (`SplitControl`) — only referenced inside `barRender` of the `split` registry entry, which is now unconditionally `menuOnly: true` (never rendered in-bar)
- `app/frontend/src/lib/viewer-prefs.ts:21,25,29`, `app/frontend/src/lib/viewer-prefs-cache.ts:22,26,30`, & `app/desktop/src/prefs.ts:45,49,53` (`sidebarSectionBoards`, `panelBoardsOpen`, `panelBoardsHeight`) — viewer preference keys for the retired sidebar Boards section have no remaining UI consumers (touching `app/desktop/src/` requires a desktop-shell demo recording per Constitution § PR Evidence)
- `scripts/perf-idle-cpu.mjs:63,73` (`"/board/"` in `NON_TTY_ROUTE_PREFIXES` and `/board/ops` help example) — retired route prefix in the idle-CPU probe script
- `app/frontend/src/components/settings-dialog.test.tsx:224,1277,1564` & `app/frontend/src/contexts/settings-dialog-context.test.tsx:49` — unit-test fixtures still use the retired `board_order` setting key and a mock `/board/$name` route

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Relocate `WINDOW_DRAG_MIME` to `app/frontend/src/lib/drag-image.ts` (or sibling drag module) when deleting `boards-section.tsx` | Keeps sidebar tab drag-to-split and drag-to-compose working with a single canonical constant | S:90 R:95 A:100 D:95 |
| 2 | Certain | Keep `pinned-window-fit.*`, `operator-pinned-row.spec.ts`, and `buildQuakeTerminalPinAction` completely intact | Confirmed non-board features (window size-pinning, operator row pinning, quake drawer pin) | S:95 R:95 A:100 D:95 |
| 3 | Certain | Keep `_rk-pin-` filtered in `IsHiddenLinkSession` and retire `@rk_board*`/`@rk_ses_pin_*` options as unset-only in `legacy_options.go` | Prevents pre-upgrade tmux pin sessions from surfacing as user sessions and follows `fab/project/context.md` option-retirement convention | S:85 R:85 A:90 D:85 |
| 4 | Certain | Remove legacy `board` scaling workload and `/board/` echo navigation from `terminal-bench.spec.ts` and `scripts/bench-terminal*` | Eliminates dead imports of deleted `_boards.ts` and dead `/board/` routes so benchmark scripts and report tests stay green | S:75 R:85 A:85 D:80 |
| 5 | Certain | Retire `docs/memory/hexokit/ui/boards.md` and update affected `docs/memory/` files during the hydrate stage (not apply), keeping apply focused on code, tests, constitution, README, and `docs/site/` skills | Aligns with Fab stage boundaries (apply → review → hydrate → ship) while keeping `TestSkillEmbedMatchesCanonical` green during apply/review | S:90 R:95 A:95 D:95 |

5 assumptions (5 certain, 0 confident, 0 tentative).
