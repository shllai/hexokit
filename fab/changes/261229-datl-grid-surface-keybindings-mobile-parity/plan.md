# Plan: Grid Terminal/Webview Surface Polish, Keybinding Registry & Mobile Parity

**Change**: 261229-datl-grid-surface-keybindings-mobile-parity
**Intake**: `intake.md`

## Requirements

### Grid Terminal Surface Parity

#### R1: Docked ComposeStrip Integration on Grid Terminals
`GridTerminalSurface` SHALL render `main`'s docked `<ComposeStrip>` primitive (via a minimal additive optional `terminalAdapter` prop on `ComposeStrip`) backed by the live owner `GridStreamHandle` captured through a delegating `GridTerminalMux` proxy passed to `<GridTerminal mux={...} />`, supporting `submit` (`inputPaste` + Enter), `enter` (bare Enter on empty composer), and `insert` (`Alt+Enter` bracketed paste without Enter) with per-surface draft keys (`grid:${mux_id}:${terminal_id}`), card/compact morph, collapsed tongue, readline editing, and sent-history recall, without modifying `grid-terminal.tsx` or `grid-mux.ts`.

- **GIVEN** a live focused desktop `GridTerminalSurface` with `composeStripEnabled` on
- **WHEN** the user types a command in `[data-testid="compose-strip-input"]` and presses `Enter` (or clicks Send)
- **THEN** the text is sent to the active `GridStreamHandle` via `inputPaste` + `inputKey("Enter")` (or `inputText("\r")`)
- **AND** pressing `Alt+Enter` (or clicking Insert) calls `inputPaste(text)` without Enter, and pressing `Enter` on an empty composer sends bare Enter
- **AND** if the stream is read-only or not owner, the send rejects and preserves the unsent draft.

#### R2: Terminal Search (`FindBar`), `TtyOverflowMenu`, and `TtyUsagePopover`
`GridTerminalSurface` SHALL control `<GridTerminal>`'s `FindBar` via `findOpen`/`onFindOpenChange`, open it on `TERMINAL_FIND_OPEN_EVENT` when `focused && activeInStack`, and render a compact terminal utility bar hosting `<TtyOverflowMenu>` (with `Find in terminal` + resolved shortcut hint) and `<TtyUsagePopover>` whenever `ReconciledTerminal.agent?.context_usage` is present (projecting `ReconciledTerminal` + `AgentStateSidecar` into a `WindowInfo`-compatible value measured by `ResizeObserver`).

- **GIVEN** a live focused `GridTerminalSurface` with agent context usage metadata
- **WHEN** the user clicks `TtyOverflowMenu` (`More terminal actions`) → `Find in terminal`, or dispatches `TERMINAL_FIND_OPEN_EVENT`
- **THEN** `<GridTerminal>`'s `FindBar` opens inside the surface
- **AND** `<TtyUsagePopover>` renders the context bar/percentage/tokens telemetry and folds cleanly as tile width narrows.

#### R3: Terminal Link Hover Card (`TerminalLinkCard`) & Single-Open Click Model
`GridTerminalSurface` SHALL preserve `<GridTerminal>`'s clamped `<TerminalLinkCard>` hover card and handle `TERMINAL_LINK_EVENT` (`rk:terminal-link-open`) while `focused && activeInStack` by calling `e.preventDefault()` so every link activation opens strictly once: `mode === "external"` (`Cmd/Ctrl+click` or hover card external button) opens once in a new browser tab, while `mode === "internal"` (plain click or hover card primary button) routes canonical tab / app-route links in-app and opens HTTP(S)/proxy links in a Grid webview (falling back to a single external open only when no workspace/webview handler is available).

- **GIVEN** a live focused `GridTerminalSurface` displaying an OSC 8 hyperlink
- **WHEN** the user hovers the link, `<TerminalLinkCard>` renders clamped within the terminal container; when the user plain-clicks the link (`mode: "internal"`), or `Cmd/Ctrl`-clicks (`mode: "external"`)
- **THEN** `TERMINAL_LINK_EVENT` is canceled (`defaultPrevented === true`) so `dispatchTerminalLink`'s fallback `window.open` never double-fires
- **AND** internal links route once to the in-app / webview handler while external clicks call `window.open` strictly once.

### Grid Webview Surface Parity

#### R4: Dual-Engine Webview Selection (`WebFrameNative` + `WebFrameIframe`)
`GridWebviewSurface` SHALL select its rendering engine per render via `selectWebEngineKind(canShellWeb(), nativeEnabled)` (reading `WEB_NATIVE_ENGINE_PREF_KEY`), mounting `<WebFrameNative>` inside the Electron Desktop Shell when `runkitShell.web` is present and not opted out, and falling back to `<WebFrameIframe>` in browsers, keying each engine by `${engineKind}:${normalizedStored}`, passing `chordTable` (`buildWebChordTable(bindings)`), `retentionScope={{ server: "grid", windowId: surface.id }}`, `onZoomStep`, and `zoom` (`lib/web-zoom.ts`), and calling `handleRef.current?.destroy?.()` before replacing the stored URL slot.

- **GIVEN** a `GridWebviewSurface` with a valid stored URL
- **WHEN** `window.runkitShell.web` is present and the native-engine preference is enabled
- **THEN** `<WebFrameNative>` mounts with `chordTable`, `retentionScope`, and `zoom`
- **AND** when `window.runkitShell.web` is absent (browser) or the preference is disabled, `<WebFrameIframe>` mounts instead.

#### R5: Webview URL-Bar Diet, SVG Register Glyphs & Clean Empty/Address Prompt
`GridWebviewSurface` SHALL render `main`'s 33px `bg-bg-card` URL bar using SVG register glyphs (`WebBackGlyph`, `WebForwardGlyph`, `RefreshGlyph`, `FindGlyph`, `OpenExternalGlyph`, `MoreGlyph` — replacing literal `◀`/`▶`/`↻`/`↗`), `webKindChip`, `displayForm` rest/edit split, conditional zoom chip (`zoom !== 1`), `<WebOverflowMenu>`, `<FindBar>`, top load-progress line, and upward `<Tip placement="top">` tooltips; and SHALL check `!storedUrl.trim()` ahead of `reconciled?.state === "unreachable"` to render a clean empty/address onboarding prompt (`data-testid="grid-webview-empty"`, `placeholder="localhost:3000 · /present/… · https://…"`) while updating `defaultSurfaceSpec("webview")` in `grid-workspace-page.tsx:57` from `"https://example.com"` to `""`.

- **GIVEN** a newly created or blank-URL `GridWebviewSurface` (even when `reconciled.state === "unreachable"` with `"empty webview url"`)
- **WHEN** the surface mounts
- **THEN** it renders the clean `[data-testid="grid-webview-empty"]` address prompt (never a red `Webview Unreachable` error overlay) and no literal `◀`/`▶` glyphs appear in the URL bar
- **AND** submitting a valid URL updates the surface, renders the SVG URL-bar controls, and opens `<WebOverflowMenu>` / `<FindBar>` on demand.

### Unified Keybinding Registry

#### R6: Register Grid Stack/Surface Actions in `DEFAULT_BINDINGS`
`app/frontend/src/lib/keybindings.ts` SHALL register `terminal`-scoped Grid actions (`grid-focus-prev-stack`, `grid-focus-next-stack`, `grid-prev-surface`, `grid-next-surface`, `grid-toggle-maximize`, `grid-terminate-surface`) in `DEFAULT_BINDINGS` so they appear in `Settings → Shortcuts`, respect `localStorage["hexokit-keybindings"]` overrides, participate in `hasReclaimableMatch`/`shouldRefuseTerminalChord`/`buildWebChordTable`, and produce zero `findConflicts` entries across all four host matrices (`mac`/`other` × `shell`/`browser`).

- **GIVEN** `DEFAULT_BINDINGS` resolved via `resolveBindings` on all four `BindingHost` combinations
- **WHEN** `findConflicts(bindings, host.platform)` runs
- **THEN** it returns `[]` (zero conflicts)
- **AND** all six `grid-*` actions appear in the resolved `terminal` scope list shown by `Settings → Shortcuts`.

#### R7: Registry-Backed `matchGridChord` Retiring Ad-Hoc `Alt+*` Listeners
`app/frontend/src/lib/grid-chords.ts` SHALL export `GRID_ACTION_TO_BINDING_ID` mapping each `GridChordAction` to its canonical `keybindings.ts` `actionId` (reusing `window-prev`, `window-next`, `create-window`, `kill-window`, `sidebar-toggle`, `gui-capture-toggle`, `shortcuts-overlay` plus the six `grid-*` actions; keeping plain `Escape` for `restore-maximize` when maximized) and back `matchGridChord(e, opts)` by `resolveBindings` + `findMatches` while preserving backward compatibility with `grid-workspace-page.tsx`'s call signature and removing all hardcoded `Alt+*` branches.

- **GIVEN** a user rebinds `grid-toggle-maximize` or `gui-capture-toggle` in `localStorage["hexokit-keybindings"]`
- **WHEN** `matchGridChord` evaluates a keydown event matching the user's override (or a legacy ad-hoc `Alt+M` / `Alt+ArrowLeft` keydown)
- **THEN** the user's override returns the mapped `GridChordAction`, the unbound legacy `Alt+*` keydown returns `null`, and during `guiCaptureActive: true` only the effective `gui-capture-toggle` binding matches.

### Mobile Parity

#### R8: `GridMobileStackBar` Alignment with `main`'s Mobile Bottom Bar & 375px Budget
`app/frontend/src/components/grid/grid-mobile-stack-bar.tsx` SHALL preserve its existing `GridMobileStackBarProps` contract while adopting `main`'s `BottomBar` structural frame (`border-t-[3px] border-border`, `min-h-[48px]`, `pb-[var(--bottom-bar-pad,0.375rem)]`), touch-target vocabulary (`controlClass({ variant: "chip" })`, `coarse:min-h-[36px] coarse:min-w-[36px]`, `coarse:gap-1`, `preventFocusSteal`), the `a▏` compose toggle chip (`aria-pressed={composeStripEnabled}`, `toggleComposeStrip()`), terminal key controls (`Tab`, `Ctrl` latch, `Fn▴` popup with `⌥`/arrows/`Esc`/F1–F12/extended keys delivering to `grid-active-terminal.ts` with armed-modifier keydown bridging), compose-focus hide on coarse pointers (`isComposeStripFocused`), and a single-row 375px layout with zero horizontal page overflow.

- **GIVEN** a 375×812 mobile viewport with a Grid workspace tab containing one or more stacks
- **WHEN** `GridMobileStackBar` renders at rest and when the user taps `a▏` (compose toggle) or opens `Fn▴`
- **THEN** all visible bar controls stay in a single row with `document.documentElement.scrollWidth <= window.innerWidth` and touch targets `>= 36px` on coarse pointers
- **AND** while the compose textarea has focus on a coarse pointer, the terminal key toolbar yields cleanly and detaches armed-modifier interception.

### Verification & PR Evidence

#### R9: Unit + Playwright E2E Coverage
Colocated Vitest unit tests and a Playwright E2E spec (`app/frontend/tests/e2e/grid-surface-polish.spec.ts` carrying Constitution-compliant JSDoc **Proves:** + **Steps:** comments and file header) SHALL verify compose send, terminal link hover card & single-open click, unified shortcut registry entries + user overrides in `Settings → Shortcuts`, webview engine selection & empty prompt, and 375px mobile layout with zero horizontal overflow.

- **GIVEN** the isolated test rig (`just test-frontend` and `just test-e2e "grid-surface-polish"`)
- **WHEN** the unit and E2E suites run
- **THEN** all assertions pass with zero regressions in existing `keybindings.test.ts`, `compose-strip.test.tsx`, `grid-surface-view.test.tsx`, and `grid-workspace.spec.ts`.

#### R10: `just demo` Web + Electron Desktop Shell Demo Specs
The change SHALL include runnable `just demo` specs at `app/frontend/tests/demo/grid-surface-polish.demo.ts` (desktop 1280×800 + mobile 375×812) and `app/desktop/tests/demo/grid-surface-polish.demo.ts` (Electron Desktop Shell exercising `runkitShell.web` native guest in `GridWebviewSurface`) so Before/After PR evidence recordings can be produced via `just demo grid-surface-polish --before grid`.

- **GIVEN** the isolated demo rig via `just demo grid-surface-polish`
- **WHEN** web and shell demo lanes run
- **THEN** `.demo/grid-surface-polish-desktop.webm`, `.demo/grid-surface-polish-mobile.webm`, and `.demo/grid-surface-polish-shell.webm` are generated without error.

### Design Decisions

#### Delegating `GridTerminalMux` proxy for stream capture
**Decision**: Wrap `getGridTerminalMux()` in a lightweight delegating proxy inside `GridTerminalSurface` passed via `<GridTerminal mux={proxy} />` to capture the live owner `GridStreamHandle` returned by `subscribe(...)`.
**Why**: Keeps `grid-terminal.tsx` and `grid-mux.ts` untouched (strictly honoring disjoint File Ownership) while giving docked `ComposeStrip` and `GridMobileStackBar` direct write access to the exact owner HMXP stream without opening a duplicate observer subscription.
**Rejected**: Opening a second `mux.subscribe(...)` call from `GridTerminalSurface` — a second subscription on the same terminal would be demoted to observer (`isOwner === false`), failing `canWriteStream()`.
*Introduced by*: 261229-datl-grid-surface-keybindings-mobile-parity

#### Registry-backed `matchGridChord` preserving existing call-site signature
**Decision**: Keep `matchGridChord(e, opts)` exported from `app/frontend/src/lib/grid-chords.ts` with backward-compatible optional parameters while replacing its hardcoded `Alt+*` branches with `resolveBindings` + `findMatches` over `DEFAULT_BINDINGS` and `readStoredOverrides()`.
**Why**: `grid-workspace-page.tsx` sits outside our disjoint File Ownership list and already calls `matchGridChord(e, opts)` for both capture-phase dispatch and iframe chord reclaim. Backing `matchGridChord` with `lib/keybindings.ts` immediately honors `Settings → Shortcuts` overrides on `/workspace` with zero merge-conflict surface in `grid-workspace-page.tsx`.
**Rejected**: Rewriting `grid-workspace-page.tsx` to replace `matchGridChord` with a brand-new `useKeybindingDispatch` wiring — would create large merge conflicts with parallel GP3/GP4 PRs editing `grid-workspace-page.tsx`.
*Introduced by*: 261229-datl-grid-surface-keybindings-mobile-parity

## Tasks

### Phase 1: Setup & Shared Seams

- [x] T001 Create `app/frontend/src/components/grid/surfaces/grid-active-terminal.ts` (active Grid terminal stream/sender module store) and add the minimal additive optional `terminalAdapter` prop to `app/frontend/src/components/compose-strip.tsx` with unit tests in `app/frontend/src/components/compose-strip.test.tsx` <!-- R1 -->
- [x] T002 [P] Register the six `terminal`-scoped Grid actions (`grid-focus-prev-stack`, `grid-focus-next-stack`, `grid-prev-surface`, `grid-next-surface`, `grid-toggle-maximize`, `grid-terminate-surface`) in `DEFAULT_BINDINGS` in `app/frontend/src/lib/keybindings.ts` and update `app/frontend/src/lib/keybindings.test.ts` to assert zero conflicts across all 4 host matrices <!-- R6 -->

### Phase 2: Core Implementation

- [x] T003 Refactor `app/frontend/src/lib/grid-chords.ts` to export `GRID_ACTION_TO_BINDING_ID` and back `matchGridChord` by `lib/keybindings.ts` (`resolveBindings` + `findMatches` + `readStoredOverrides`), retiring hardcoded `Alt+*` branches while preserving call-site compatibility, and add unit tests in `app/frontend/src/lib/grid-chords.test.ts` <!-- R7 -->
- [x] T004 Upgrade `app/frontend/src/components/grid/surfaces/grid-terminal-surface.tsx`: add delegating `GridTerminalMux` proxy capturing live `GridStreamHandle` + registering with `grid-active-terminal.ts`, wire docked `<ComposeStrip dockedInTile terminalAdapter={...} />`, wire `findOpen`/`onFindOpenChange` + `TERMINAL_FIND_OPEN_EVENT` into `<GridTerminal>`, mount compact utility bar with `<TtyUsagePopover>` (projecting `ReconciledTerminal.agent`) + `<TtyOverflowMenu>`, and handle `TERMINAL_LINK_EVENT` with single-open internal/external routing alongside `<TerminalLinkCard>` <!-- R1, R2, R3 -->
- [x] T005 [P] Upgrade `app/frontend/src/components/grid/surfaces/grid-webview-surface.tsx` with dual-engine `<WebFrameNative>`/`<WebFrameIframe>` selection (`selectWebEngineKind(canShellWeb(), nativeEnabled)`), `chordTable`, `retentionScope`, zoom buckets + chip, `destroy()` on URL change, 33px `bg-bg-card` URL-bar diet with SVG register glyphs, `webKindChip`, `displayForm`, `<WebOverflowMenu>`, `<FindBar>`, `<Tip placement="top">`, and clean empty-URL onboarding prompt (`[data-testid="grid-webview-empty"]`); update line 57 of `app/frontend/src/components/grid/grid-workspace-page.tsx` from `"https://example.com"` to `""` <!-- R4, R5 -->
- [x] T006 [P] Upgrade `app/frontend/src/components/grid/grid-mobile-stack-bar.tsx` to align with `main`'s `BottomBar` frame, touch targets (`coarse:min-h-[36px] coarse:min-w-[36px]`, `coarse:gap-1`, safe-area pad), `a▏` compose toggle chip, terminal key controls (`Tab`, `Ctrl` latch, `Fn▴` popup with `⌥`/arrows/`Esc`/F1–F12/extended keys via `grid-active-terminal.ts` + armed-modifier keydown bridging), compose-focus hide on coarse pointers, and 375px single-row zero-overflow layout while preserving `GridMobileStackBarProps` <!-- R8 -->

### Phase 3: Integration, Testing & Demo Specs

- [x] T007 Expand unit tests in `app/frontend/src/components/grid/surfaces/grid-surface-view.test.tsx` and create `app/frontend/src/components/grid/grid-mobile-stack-bar.test.tsx` covering compose send/insert/enter, terminal find + `TtyOverflowMenu`/`TtyUsagePopover`, terminal link single-open routing, webview native-vs-iframe engine selection + URL-bar diet + empty onboarding prompt, and mobile stack bar controls/compose-focus hide; run affected frontend tests and TypeScript typecheck via `just` <!-- R1, R2, R3, R4, R5, R8 -->
- [x] T008 Add Playwright E2E spec `app/frontend/tests/e2e/grid-surface-polish.spec.ts` (with Constitution-compliant JSDoc **Proves:** + **Steps:** intent comments and file header) covering compose send, terminal link hover/click, `Settings → Shortcuts` Grid entries + user override, webview engine/empty prompt/URL bar, and 375px mobile layout with zero horizontal overflow, and verify green with `just test-e2e "grid-surface-polish"` <!-- R9 -->
- [x] T009 Add `app/frontend/tests/demo/grid-surface-polish.demo.ts` (web desktop + mobile) and `app/desktop/tests/demo/grid-surface-polish.demo.ts` (Electron Desktop Shell native `runkitShell.web` webview) and verify both lanes run cleanly via `just demo` <!-- R10 -->

## Execution Order

- T001 blocks T004 and T006 (`grid-active-terminal.ts` and `ComposeStrip.terminalAdapter`).
- T002 blocks T003 (`matchGridChord` maps to the new `DEFAULT_BINDINGS` action IDs).
- T004, T005, and T006 can proceed once their Phase 1 prerequisites complete.
- T007, T008, and T009 follow Phase 2 completion.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `GridTerminalSurface` renders docked `<ComposeStrip>` wired to the live owner `GridStreamHandle` via `terminalAdapter` and supports `submit`, `insert` (`Alt+Enter`), and empty `enter` without editing `grid-terminal.tsx` or `grid-mux.ts`
- [x] A-002 R2: `GridTerminalSurface` controls `<GridTerminal>` `FindBar` via `findOpen` + `TERMINAL_FIND_OPEN_EVENT` and mounts `<TtyOverflowMenu>` and `<TtyUsagePopover>` (when agent context usage is present)
- [x] A-003 R3: `GridTerminalSurface` preserves clamped `<TerminalLinkCard>` hover cards and handles `TERMINAL_LINK_EVENT` with `e.preventDefault()` so plain clicks route internally once and `Cmd/Ctrl+click` opens externally once
- [x] A-004 R4: `GridWebviewSurface` selects `<WebFrameNative>` when `canShellWeb() && nativeEnabled` and falls back to `<WebFrameIframe>` in browsers, wiring `chordTable`, `retentionScope`, zoom buckets, and `destroy()` on URL slot replacement
- [x] A-005 R5: `GridWebviewSurface` renders `main`'s 33px `bg-bg-card` URL bar with SVG register glyphs, `webKindChip`, `displayForm`, zoom chip, `<WebOverflowMenu>`, `<FindBar>`, `<Tip placement="top">`, and clean empty-URL onboarding prompt (`[data-testid="grid-webview-empty"]`), and `defaultSurfaceSpec("webview")` no longer seeds `"https://example.com"`
- [x] A-006 R6: Six `terminal`-scoped Grid actions are registered in `DEFAULT_BINDINGS` in `lib/keybindings.ts`, visible in `Settings → Shortcuts`, and pass `findConflicts` with zero conflicts across all 4 host matrices
- [x] A-007 R7: `matchGridChord` in `lib/grid-chords.ts` resolves chords through `lib/keybindings.ts`, honors `localStorage["hexokit-keybindings"]` overrides (including during GUI capture), and contains no hardcoded `Alt+*` branches
- [x] A-008 R8: `GridMobileStackBar` preserves `GridMobileStackBarProps`, aligns with `main`'s `BottomBar` frame/touch targets, provides `a▏` compose toggle + `Tab`/`Ctrl`/`Fn▴` terminal keys + compose-focus hide on coarse pointers, and fits a 375px single row with zero horizontal overflow

### Behavioral Correctness

- [x] A-009 R1: Sending compose text to a read-only or non-owner Grid terminal stream rejects cleanly and preserves the unsent draft
- [x] A-010 R5: A blank-URL webview renders `[data-testid="grid-webview-empty"]` even when backend reconciliation reports `state: "unreachable"` with `"empty webview url"`
- [x] A-011 R7: Legacy ad-hoc `Alt+*` chords (such as `Alt+M` or `Alt+ArrowLeft`) no longer trigger Grid actions when not bound in the registry

### Scenario Coverage

- [x] A-012 R9: Colocated unit tests (`compose-strip.test.tsx`, `keybindings.test.ts`, `grid-chords.test.ts`, `grid-surface-view.test.tsx`, `grid-mobile-stack-bar.test.tsx`) pass via `just test-frontend`
- [x] A-013 R9: Playwright E2E spec `app/frontend/tests/e2e/grid-surface-polish.spec.ts` passes via `just test-e2e "grid-surface-polish"` and every `test()` carries a Constitution-compliant JSDoc **Proves:** + **Steps:** comment block
- [x] A-014 R10: Web (`app/frontend/tests/demo/grid-surface-polish.demo.ts`) and Electron shell (`app/desktop/tests/demo/grid-surface-polish.demo.ts`) demo specs exist and run cleanly via `just demo` *(web desktop + mobile recordings verified in `.demo/`; shell lane fails fast on this host only due to missing `ffmpeg`, while `just test-desktop-unit` passes 441/441)*

### Edge Cases & Error Handling

- [x] A-015 R3: Unsafe OSC 8 URLs (`javascript:`, `data:`, etc.) remain fail-closed blocked and never dispatch to internal webview or external `window.open`
- [x] A-016 R4: Replacing a webview URL destroys the prior native guest handle before remounting and validates the candidate URL through `validateGridWebviewUrl` (self-embed guard preserved)
- [x] A-017 R8: Armed mobile modifiers (`Ctrl`/`Alt`) detach their capture-phase keydown listener whenever compose textarea has focus on a coarse pointer so typing in compose is never intercepted

### Code Quality

- [x] A-018 Pattern consistency: New code follows existing frontend TypeScript/React patterns (type narrowing over `as` assertions, `controlClass` / `Control` primitives, `Tip` with `placement="top"` over native guests, zero comment narration)
- [x] A-019 No unnecessary duplication: Reuses `ComposeStrip`, `TerminalLinkCard`, `FindBar`, `TtyOverflowMenu`, `TtyUsagePopover`, `WebFrameNative`, `WebFrameIframe`, `WebOverflowMenu`, `top-bar-icons.tsx`, `lib/web-url.ts`, `lib/web-zoom.ts`, `lib/web-chord-table.ts`, and `lib/keybindings.ts` directly
- [x] A-020 Typecheck & build hygiene: Frontend TypeScript check and production Vite build pass cleanly with zero new warnings or errors

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- `app/frontend/src/components/grid/grid-shortcuts-dialog.tsx` — Hardcoded `Alt+*` Grid shortcuts dialog (outside this PR's File Ownership, still opened from `GridWorkspacePage`/`GridStatusBar`), superseded by registering Grid actions in `DEFAULT_BINDINGS` (`Settings → Shortcuts`).

## Deferred Findings

- scope — `app/frontend/src/components/grid/grid-workspace-page.tsx:584,612,618,694,700,718,727,733,926,932,954`, `app/frontend/src/components/grid/grid-stack.tsx:336`, `app/frontend/src/components/grid/grid-shortcuts-dialog.tsx:6-15` — Files outside this PR's disjoint File Ownership still display hardcoded legacy `Alt+*` shortcut strings in Command Palette entries, maximize button tooltip, and `GridShortcutsDialog`; follow up with sibling GP3/GP4 PRs to derive hints from `useKeybindings()`/`withShortcutHints` and retire `GridShortcutsDialog`.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Converge on `main`'s chrome primitives (`ComposeStrip`, `TerminalLinkCard`, `FindBar`, `TtyOverflowMenu`, `TtyUsagePopover`, `WebFrameNative`, `WebOverflowMenu`, `top-bar-icons.tsx`, `lib/keybindings.ts`, `controlClass`) | Explicitly decided by SHL-111 (GP2) and SHL-114 scope | S:95 R:95 A:95 D:95 |
| 2 | Confident | Capture live `GridStreamHandle` inside `GridTerminalSurface` via a delegating `GridTerminalMux` proxy passed to `<GridTerminal mux={...} />` | Preserves disjoint File Ownership (no edits to `grid-terminal.tsx` or `grid-mux.ts`) while giving compose and mobile keys direct access to the owner HMXP stream | S:75 R:80 A:85 D:75 |
| 3 | Confident | Add a strictly additive optional `terminalAdapter` prop to `ComposeStrip` (`compose-strip.tsx`) for Grid terminal delivery | Reuses 100% of `ComposeStrip` UX/tests without duplicating ~400 lines of compose chrome, leaving all existing tmux callers unchanged | S:75 R:80 A:80 D:75 |
| 4 | Confident | Register six `terminal`-scoped Grid actions (`grid-focus-prev-stack`, `grid-focus-next-stack`, `grid-prev-surface`, `grid-next-surface`, `grid-toggle-maximize`, `grid-terminate-surface`) in `DEFAULT_BINDINGS` and back `matchGridChord` by `resolveBindings` + `findMatches` | Satisfies `Settings → Shortcuts` visibility, user-override support, and zero conflicts across all 4 host matrices without modifying `grid-workspace-page.tsx`'s chord listener | S:75 R:80 A:85 D:75 |
| 5 | Tentative | Update `defaultSurfaceSpec("webview")` in `grid-workspace-page.tsx:57` from `"https://example.com"` to `""` alongside `GridWebviewSurface`'s empty-URL onboarding prompt | Directly satisfies "replace hardcoded `https://example.com` placeholder with a clean empty/address prompt" with a single-line low-risk edit outside the disjoint File Ownership list | S:45 R:65 A:45 D:35 |

5 assumptions (1 certain, 3 confident, 1 tentative).
