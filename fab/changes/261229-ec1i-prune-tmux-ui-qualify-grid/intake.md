# Intake: Prune Dead Tmux UI/Xterm Plumbing & Full Pure-HexoMux Qualification

**Change**: 261229-ec1i-prune-tmux-ui-qualify-grid
**Created**: 2026-12-29

## Origin

Initiated from Linear Plan Machine issue **SHL-129** (*PG6 · Prune dead tmux UI/xterm plumbing & full pure-HexoMux qualification*, part of project **Pure HexoMux hexokit-grid** `6b716d6d3be3`, targeting base branch `grid`).

> Clean up now-unreachable legacy tmux UI/xterm code on branch `grid` after `PG4` (SHL-127) and `PG5` (SHL-128) land, and qualify the pure-HexoMux `hexokit-grid` app end-to-end.
>
> Scope:
> - Remove unused legacy tmux UI components and dead xterm.js code paths that are no longer referenced by any route on `grid` (preserving any backend sibling-supervision helpers still required by `rk-grid-daemon`, `code-server`, or `gui`).
> - Update `xk-grid doctor` and `HostOverviewPage` health checks to highlight `hexomux` / `hexomuxd` as primary and treat `tmux` as optional/internal.
> - Add end-to-end Playwright + Electron shell verification covering fresh start → create Grid workspace → mixed surfaces → Plan DAG → `Chart in Tab` → pure HexoMux flow (`just demo` web + shell).
>
> Acceptance:
> - Full CI passes (`just lint`, `just test-backend`, `just test-frontend`, Playwright E2E, production build, desktop checks).
> - Include `just demo` recordings (desktop, mobile, and Electron shell) in PR body.
> - Targets branch `grid`.

Upstream context carried forward from SHL-127, SHL-128, and SHL-131:
- **SHL-127 (PG4, PR #1570)** removed `/$server` and `/$server/$window` routes, `ServerShell`/`AppShell`, and initial zero-caller tmux UI modules (`session-tiles`, `recovery-section`, `server-dialogs`, `pinned-window-fit`, `tmux-commands-dialog`, `surface-layout`, legacy `sidebar/index.tsx`), leaving `/` pure Grid-native while explicitly deferring deeper frontend pruning and `@xterm/*` / `terminal-client.tsx` cleanup to PG5/PG6.
- **SHL-128 (PG5, PR #1567)** migrated Plan Machine bindings, `xk plan tick`, `Chart in Tab`, `xk riff`, and operator attempt spawning onto native Grid workspaces (`hexomuxd` / `internal/gridstore`), while keeping the singleton Host Operator chat window on the daemon tmux sibling session (`rk-daemon/_rk-operator` / `rk-grid-daemon/_rk-operator`).
- **SHL-131 (PG8, PR #1577)** synced `origin/main` into `grid` and noted one deferred caveat: `PlansSection`'s Bind popover still reads `SessionContext.servers` instead of Grid workspaces.

## Why

1. **Orphaned frontend footprint & maintenance drag**: Static reachability analysis from the frontend entrypoints (`src/main.tsx`, `src/sw.ts`, `src/viewer/main.ts`) shows **79 unreachable non-test TypeScript/TSX modules** (plus their colocated unit tests) left behind after SHL-127 removed the legacy tmux routes, alongside dead xterm.js addons (`@xterm/addon-search`, `@xterm/addon-progress`) and dead route/board/layout code paths inside `terminal-client.tsx` and `terminal-find.ts`. Leaving unreachable legacy UI code and dead xterm plumbing on `grid` bloats typechecking, test runtime, bundle dependencies, and makes future Grid work error-prone.
2. **Misleading health diagnostics on pure-HexoMux installs**: `app/backend/cmd/xk/doctor.go` currently has zero `hexomux` / `hexomuxd` checks and unconditionally fails (`OK: false`) when `tmux` is absent—even on `ChannelGrid` (`xk-grid doctor`), where workspaces run natively on `hexomuxd` and `tmux` is only needed for optional internal sibling services (`code-server`, `gui`, Host Operator) or one-way `import-tmux`. Similarly, `HostOverviewPage`'s `Host Health` zone (`SystemCard`) surfaces only daemon version/autostart and tmux-derived `jobs`/`code-server` rows without reporting `hexomuxd` or Grid store health.
3. **End-to-end pure-HexoMux qualification gap**: Individual Grid and Plan Machine pieces have unit/focused E2E tests, but no unified Playwright + Electron shell verification proves the complete pure-HexoMux user journey (fresh start → Host Health → create Grid workspace → mixed surfaces → Plan DAG → `Chart in Tab` → Grid workspace tab) across desktop web, mobile web, and the compiled Electron shell with `just demo` PR evidence.

## What Changes

### 1. Prune Unreachable Legacy Tmux UI Components, Hooks, Libs & Palette Modules

Audit and remove unreachable non-test modules under `app/frontend/src/` (and their colocated `*.test.ts`/`*.test.tsx` files) that have zero live callers from `src/main.tsx`, `src/sw.ts`, or `src/viewer/main.ts` and are not required by `app/desktop/` or E2E harnesses:

- **Legacy tmux UI components**:
  - `components/bottom-bar.tsx` (replaced by `GridMobileStackBar` on `/workspace`)
  - `components/iframe-window.tsx` (replaced by `GridWebviewSurface`)
  - `components/gui-toolbar.tsx`, `components/gui-toolbar-menu.tsx`, `components/gui-geometry-prompt.tsx`, `components/gui-send-key-prompt.tsx` (replaced by Grid GUI surface chrome; `gui-surface.tsx` remains live via `GridGuiSurface`)
  - `components/open-button.tsx`, `components/open-app-icons.tsx`
  - `components/layout-chip.tsx`, `components/surface-placeholder.tsx`, `components/popout-states.tsx`
  - `components/breadcrumb-dropdown.tsx`, `components/theme-selector.tsx`, `components/waiting-badge.tsx`
  - `components/braille-snake.tsx`, `components/clock-spinner.tsx`, `components/star-twinkle.tsx`
  - `components/desktop-shell/key-hint-pill.tsx`
  - `components/server-watched-zone/index.tsx`, `components/server-watched-zone/watched-zone.tsx`
  - `components/session-name-prompt.tsx`, `components/window-note-prompt.tsx`, `components/spawn-agent-dialog.tsx`, `components/operator-compose-dialog.tsx`
  - `components/sidebar/agent-preset-card.tsx`, `components/sidebar/agent-preset-chooser.tsx`, `components/sidebar/marker-pad.tsx`
  - `marker.tsx`
  - Dead exports inside `components/minimal-terminal.tsx` (prune unused `MinimalTerminal` component/helpers while preserving `TtyOverflowMenu` and `TtyUsagePopover` imported by `components/grid/surfaces/grid-terminal-surface.tsx`, or extract the surviving two exports cleanly).
- **Legacy contexts, hooks, stores & libs**:
  - `contexts/server-dialogs-context.tsx`
  - `hooks/use-browser-title.ts`, `hooks/use-code-workspace.ts`, `hooks/use-dialog-state.ts`, `hooks/use-fork-window.ts`, `hooks/use-optimistic-action.ts`, `hooks/use-popout.ts`, `hooks/use-recently-closed.ts`, `hooks/use-server-reorder.ts`, `hooks/use-sessions.ts`, `hooks/use-split-pane.ts`, `hooks/use-window-rename.ts`, `hooks/use-workspace-colors.ts`
  - `store/selection-store.ts`
  - `lib/code-folder-latch.ts`, `lib/crumb-collapse.ts`, `lib/gui-send-key.ts`, `lib/gui-toolbar-fold.ts`, `lib/initial-landing.ts`, `lib/navigation.ts`, `lib/operator-request.ts`, `lib/popout.ts`, `lib/right-panel.ts`, `lib/selection.ts`, `lib/sidebar-split.ts`, `lib/switch-overlay.ts`, `lib/tile-chord.ts`, `lib/web-capture.ts`, `lib/web-tab-ladder.ts`, `lib/window-cycle.ts`, `lib/zen-mode.ts`
  - Zero-caller `lib/palette/*` modules: `agent-nav.ts`, `agent-preset.ts`, `code.ts`, `cron.ts`, `data-table.ts`, `fork.ts`, `layout.ts`, `move.ts`, `open.ts`, `recovery.ts`, `selection.ts`, `server-adopt.ts`, `server-color.ts`, `server-kill.ts`, `server-protect.ts`, `sort.ts`, `status-refresh.ts`, `web-engine.ts`, `web-tabs.ts`, `zen.ts`
- **Iterative transitive sweep**: After removing the first wave, re-run reachability analysis to remove any newly orphaned helpers (e.g., unused CSS rules/types/hooks) while ensuring zero regressions in `control-gallery.tsx` (dev-only) and all remaining E2E specs.
- **Plans sidebar Grid-native Bind popover fix** (deferred caveat from SHL-131): Update `app/frontend/src/components/sidebar/plans-section.tsx` so its `Bind existing` popover lists live Grid workspaces (via `useOptionalGridWorkspace()` / `fetchGridHost()`, matching `PlanOperatorPane`) rather than legacy tmux `SessionContext.servers`.

### 2. Prune Dead Xterm.js Code Paths While Preserving Host Operator Terminal

`TerminalClient` (`app/frontend/src/components/terminal-client.tsx`) currently has exactly two live callers on `grid`:
- `app/frontend/src/components/quake-terminal.tsx` (singleton Host Operator drawer on `rk-daemon`/`rk-grid-daemon`)
- `app/frontend/src/components/plan/plan-operator-pane.tsx` (Plan Page Operator tab targeting the same singleton Host Operator tmux window)

Both callers pass only `{ sessionName, windowId, server, wsRef, focusRef, registerFocus: false }` (plus `transparent` in `quake-terminal.tsx`). Neither uses any legacy route/board/split-layout xterm features.

Prune all dead xterm.js code paths and dependencies:
- **Remove unused `@xterm/*` packages from `app/frontend/package.json` & `pnpm-lock.yaml`**:
  - Remove `@xterm/addon-search` (zero runtime callers — `GridTerminal` uses `lib/hexomux/terminal-search.ts`).
  - Remove `@xterm/addon-progress` (zero runtime callers — `GridTerminal` parses OSC 9;4 directly using `lib/tty-progress.ts`).
- **Trim `app/frontend/src/lib/terminal-find.ts`**: Keep `TERMINAL_FIND_OPEN_EVENT` (imported by `grid-terminal-surface.tsx` and `TtyOverflowMenu`), remove dead xterm `SearchAddon` helper functions (`runFind`, `findPrevious`, `clearFind`) and `@xterm/addon-search` type imports.
- **Remove `app/frontend/src/lib/terminal-visibility.ts`** (only used by `terminal-client.tsx`'s unused `hidden` prop) and prune dead `window-transition.ts` route-switch slide gate code paths if no live caller remains (keeping any shared compose-draft / CSS tokens still referenced).
- **Trim dead props & branches in `app/frontend/src/components/terminal-client.tsx`**: Remove dead props and their supporting code paths (`hideTmuxStatus`, `onSessionNotFound`, `onFocusReady`, `searchAddonRef`, `onGridChange`, `onProgressChange`, `switchReceiptSource`, `clearOnRide`, `scrollLocked`, `scrollback`, `isolate`, `hidden`, and `registerFocus` BottomBar registration) while keeping the Host Operator terminal path (`FitAddon`, `ClipboardAddon`, `WebLinksAddon`, `UnicodeGraphemesAddon`, `WebglAddon`, `RelayMux`, transparent mode, link click/hover card, font sizing, focus ref, and reconnect) intact and covered by updated unit tests.
- **Preserve all required backend tmux sibling-supervision helpers**: Keep `internal/tmux/`, `internal/daemon/` (`rk-grid-daemon`, `rk-jobs`, `rk-code-server`, `rk-gui`, `rk-openai-mcp`, `rk-gh-hooks`, `_rk-operator`), `api/terminals_ws.go`, and `POST /api/grid/import-tmux` untouched.

### 3. Update `xk-grid doctor` to Highlight `hexomux`/`hexomuxd` as Primary and Treat `tmux` as Optional/Internal

Update `app/backend/cmd/xk/doctor.go` (and add unit tests in `app/backend/cmd/xk/doctor_test.go`):

- **Add `hexomuxd` doctor check** (with injectable test seams `hexomuxdLookPathFn`, `hexomuxdVersionFn`, `hexomuxdMuxDirFn`, following `doctor.go`'s existing seam convention):
  - Locates `hexomuxd` on `PATH` and probes its version (`hexomuxd --version`, with `exec.CommandContext` timeout per Constitution I).
  - Inspects `apphome.MuxDir()` read-only for live `hexomux.sock` / `hexomuxd.pid` counts (without spawning any daemon) and checks Grid SQLite store accessibility (`internal/gridstore` state path).
  - **On `ChannelGrid` (`buildid.Current().Channel == buildid.ChannelGrid`, i.e., `xk-grid doctor`)**:
    - `hexomuxd` runs **first** in `runDoctorChecks()` as the **primary** multiplexer check.
    - When `hexomuxd` is missing from `PATH`, `OK: false` (flips overall verdict to fail) with an actionable install hint referencing `shllai/hexomux`.
    - When present, reports `[ OK ] hexomuxd — <version> (primary; N active workspace daemon(s))`.
  - **On `ChannelStable` (`xk doctor`)**:
    - `hexomuxd` is reported as an informational/optional check (`OK: true` even when absent) so stable tmux-mode doctor verdicts never regress.
- **Treat `tmux` as optional/internal on `ChannelGrid`**:
  - On `ChannelGrid`, when `tmux` is **missing**, emit `doctorCheck{Name: "tmux", OK: true, Note: "not installed (optional — internal sibling services & tmux import)"}` (does **not** set `report.OK = false`).
  - On `ChannelGrid`, when `tmux` is **present**, keep version + drift diagnostics and annotate as `(optional — internal sibling services & tmux import)`.
  - On `ChannelGrid`, when `tmux` is absent, tmux-specific secondary rows (`tmux guard`, `tmux config`, `legacy tmux options`, `ephemeral servers`, `locale` server probe) remain `OK: true` with concise skipped/not-applicable notes rather than failing.
  - On `ChannelStable`, preserve the existing `tmux`-primary `[FAIL]` behavior verbatim.

### 4. Update `HostOverviewPage` / `SystemCard` Host Health to Highlight `hexomux`/`hexomuxd` as Primary

- **Extend `GET /api/health` (`app/backend/api/health.go`)** with additive, request-derived runtime capability fields (Constitution II & IV — no new route):
  ```json
  {
    "status": "ok",
    "hostname": "...",
    "channel": "grid",
    "hexomux": {
      "available": true,
      "version": "hexomuxd version v0.x.y",
      "running": 2
    },
    "tmux": {
      "available": true,
      "version": "tmux 3.8a-hk4",
      "optional": true
    }
  }
  ```
  - `hexomux` probes `hexomuxd` availability/version (cached or bounded `exec.CommandContext` timeout so `/api/health` stays fast) and counts active sockets under `apphome.MuxDir()` without spawning daemons.
  - `tmux.optional` is `true` on `ChannelGrid` and `false` on `ChannelStable`.
- **Update `SystemCard` (`app/frontend/src/components/system-card.tsx`) & `HostOverviewPage` (`app/frontend/src/components/host-overview-page.tsx`)**:
  - Pass or consume `/api/health` + `hostData` (`ReconciledHost`) so `SystemCard` displays:
    1. **`hexomuxd` (primary)** row prominently at the top of the service rows: e.g. `hexomuxd  v0.x.y · N active · store ok` (or `unavailable` warning styling if missing/store error).
    2. Sibling internal daemon rows (`jobs`, `code-server`).
    3. **`tmux` (optional)** row clearly labelled as optional/internal (e.g. `tmux (optional)  3.8a-hk4 · internal services` or `not installed · optional`).
  - Keep existing `HostOverviewPage` sections (Grid Workspaces, Plans, hop launchpad, conditional Import from tmux, Host Health, Services) and existing `host-health-home.spec.ts` / `host-system-card.spec.ts` contracts intact and updated for the new rows.

### 5. End-to-End Pure-HexoMux Qualification (Playwright + Electron Shell + `just demo`)

Add comprehensive E2E specs (with Constitution-mandated `Proves:` / `Steps:` JSDoc comments) and PR evidence demos:

1. **Web Playwright E2E** (`app/frontend/tests/e2e/grid-pure-hexomux.spec.ts`):
   - Fresh start at `/` → verify `Host Health` highlights `hexomuxd` as primary and treats `tmux` as optional/internal, and zero legacy `/$server` links appear.
   - Create a Grid workspace via UI (`+ New workspace`) → land on `/workspace/$slug/$tab` with live `GridTerminal` over real `hexomuxd` (verify shell command round-trip output).
   - Add mixed surfaces in the workspace (e.g., split/add a `GridWebviewSurface` pointing at a spec-owned loopback HTTP stub + switch/verify code or secondary terminal surface).
   - Open Plan DAG (`/plan/$id`, using the existing mock Linear server fixture `_plan-dag-mock.ts`) bound to the Grid workspace → inspect a Needs You / AI-ready issue → trigger `Chart in Tab` → verify navigation lands on `/workspace/$workspace/$tab#<surface>` inside the pure HexoMux workspace.
2. **Electron Desktop Shell E2E** (`app/desktop/tests/e2e/grid-pure-hexomux.spec.ts`):
   - Launch compiled Electron shell against isolated rig → verify Host Overview health (`hexomuxd` primary) → create Grid workspace → verify live `GridTerminal` + native `WebContentsView` webview guest (`runkitShell.web`) in mixed-surface split → navigate to Plan DAG → trigger `Chart in Tab` → verify Grid workspace tab focus in the Electron shell.
3. **`just demo` PR Evidence Recordings & Transcripts**:
   - `app/backend/tests/demo/grid-doctor-health.demo` — CLI Before/After transcript for `xk doctor` / `xk-grid doctor` showing `hexomuxd` primary and `tmux` optional/internal.
   - `app/frontend/tests/demo/grid-pure-hexomux.demo.ts` — Desktop (1280×800) + Mobile (375×812) recordings of the full pure-HexoMux flow (Host Health → create Grid workspace → mixed surfaces → Plan DAG → `Chart in Tab` → Grid tab).
   - `app/desktop/tests/demo/grid-pure-hexomux.demo.ts` — Electron shell Xvfb recording of the pure-HexoMux flow with native `WebContentsView` mixed surface + Plan DAG → `Chart in Tab`.
4. **Full CI Qualification**:
   - Run and verify: `just lint`, `just test-release`, `just test-backend` (including `-race` on touched packages), `just test-frontend`, `just test-demo`, `just test-e2e` (all shards / full suite), `just build`, and desktop checks (`app/desktop` typecheck, unit tests, Electron E2E).

## Affected Memory

- `hexokit/ui/routes-and-shell`: (modify) Document the pruned legacy tmux UI modules, Host Health `hexomuxd`-primary / `tmux`-optional display in `SystemCard` / `HostOverviewPage`, and Grid-native `PlansSection` bind popover.
- `hexokit/ui/terminal`: (modify) Document trimmed `TerminalClient` scope (Host Operator sibling-session renderer only; `@xterm/addon-search`, `@xterm/addon-progress`, `terminal-visibility`, and dead route/board props removed).
- `hexokit/ui/sidebar`: (modify) Document removal of dead legacy sidebar leaf modules (`agent-preset-card`, `agent-preset-chooser`, `marker-pad`) and `PlansSection` binding against Grid workspaces.
- `hexokit/architecture/cli`: (modify) Document `xk-grid doctor` checking `hexomuxd` as primary (verdict-flipping on `ChannelGrid`) and treating `tmux` as optional/internal.
- `hexokit/api-and-sockets`: (modify) Document additive `hexomux` and `tmux` capability fields on `GET /api/health`.
- `hexokit/architecture/testing`: (modify) Document the pure-HexoMux web + Electron shell E2E specs and `just demo` coverage.

## Impact

- **Frontend (`app/frontend/`)**: Removal of ~79 dead source files + colocated unit tests, pruning dead xterm.js addons (`@xterm/addon-search`, `@xterm/addon-progress`) and dead `terminal-client.tsx` branches, updating `system-card.tsx`, `host-overview-page.tsx`, `sidebar/plans-section.tsx`, `api/client.ts`, and adding `tests/e2e/grid-pure-hexomux.spec.ts` + `tests/demo/grid-pure-hexomux.demo.ts`.
- **Backend (`app/backend/`)**: Updating `cmd/xk/doctor.go` + `cmd/xk/doctor_test.go`, `api/health.go` + `api/health_test.go`, and adding `tests/demo/grid-doctor-health.demo`. Zero removal of backend sibling-supervision helpers (`internal/tmux/`, `internal/daemon/`, `api/terminals_ws.go`, `import-tmux`).
- **Desktop (`app/desktop/`)**: Adding `tests/e2e/grid-pure-hexomux.spec.ts` and `tests/demo/grid-pure-hexomux.demo.ts`; running desktop build/typecheck/E2E verification.
- **Dependencies**: Removal of `@xterm/addon-search` and `@xterm/addon-progress` from `app/frontend/package.json` and `pnpm-lock.yaml` (retaining `@xterm/xterm` and core addons solely for Host Operator in `QuakeTerminal` and `PlanOperatorPane`).

## Open Questions

None — all scope boundaries and technical constraints are resolved from the SHL-129 brief, upstream SHL-127/128/131 results, and direct codebase inspection.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Retain trimmed `TerminalClient` + `@xterm/xterm` (core addons) for `QuakeTerminal` and `PlanOperatorPane`, while removing `@xterm/addon-search`, `@xterm/addon-progress`, `terminal-visibility.ts`, and dead route/board xterm props | `QuakeTerminal` and `PlanOperatorPane` still mount `TerminalClient` for the singleton Host Operator on `rk-daemon`/`rk-grid-daemon`, and SHL-129 explicitly preserves sibling-supervision plumbing while pruning dead xterm.js code paths | S:90 R:85 A:95 D:90 |
| 2 | Certain | Delete all ~79 unreachable legacy tmux UI components/hooks/libs/palette modules and their colocated tests, preserving `TtyOverflowMenu` and `TtyUsagePopover` used by `GridTerminalSurface` | Transitive reachability from `main.tsx`, `sw.ts`, and `viewer/main.ts` confirms zero live callers after SHL-127; keeping Grid's two reused exports prevents regressions | S:90 R:90 A:95 D:90 |
| 3 | Certain | Preserve all backend tmux sibling-supervision helpers (`rk-grid-daemon`, `rk-jobs`, `rk-code-server`, `rk-gui`, `rk-openai-mcp`, `rk-gh-hooks`, `_rk-operator`, `import-tmux`) and `/ws/terminals` | Explicitly required by SHL-129 scope and needed for sibling services and Host Operator | S:95 R:90 A:95 D:95 |
| 4 | Confident | Make `doctor.go` channel-aware via `buildid.Current().Channel`: on `ChannelGrid`, `hexomuxd` is primary (missing → `[FAIL]`) and `tmux` is optional/internal (missing → `[OK]` with optional note); on `ChannelStable`, `tmux` stays primary and `hexomuxd` is informational | Matches `buildid.ChannelGrid` pattern used across `cmd/xk/` and keeps `ChannelStable` tests and behavior unregressed while fulfilling `xk-grid doctor` acceptance | S:80 R:85 A:80 D:70 |
| 5 | Confident | Surface `hexomux` and `tmux` health summary additively on `GET /api/health` and render `hexomuxd` as primary and `tmux (optional)` as secondary in `SystemCard` on `HostOverviewPage` | Conforms to Constitution II (derived at request time) and IV (no new API routes); avoids breaking existing `/api/health` consumers and extends existing Host Health UI | S:80 R:85 A:80 D:70 |
| 6 | Certain | Update `PlansSection` Bind popover to list Grid workspaces (`useOptionalGridWorkspace()` / `fetchGridHost()`) instead of `SessionContext.servers` | Closes the explicit deferred caveat from SHL-131 so sidebar Plan binding matches `PlanOperatorPane` and works purely on Grid without tmux servers | S:70 R:85 A:85 D:75 |
| 7 | Certain | Add dedicated pure-HexoMux E2E specs and `just demo` recordings for CLI (`grid-doctor-health.demo`), web desktop+mobile (`grid-pure-hexomux.demo.ts`), and Electron shell (`app/desktop/tests/demo/grid-pure-hexomux.demo.ts`) | Directly satisfies SHL-129 acceptance criteria and Constitution § PR Evidence (web desktop+mobile, shell Xvfb, and CLI Before/After transcript for doctor output changes) | S:90 R:85 A:90 D:85 |

7 assumptions (5 certain, 2 confident, 0 tentative, 0 unresolved).
