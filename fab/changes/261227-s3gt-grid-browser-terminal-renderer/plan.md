# Plan: Grid Browser Terminal Renderer Wired to Live HexoMux Relay

**Change**: 261227-s3gt-grid-browser-terminal-renderer
**Intake**: `intake.md`

## Requirements

### HexoMux Wire Protocol v1 Client & State (`hexomux`)

#### R1: Strict HMXP v1 Binary Codec & Golden Fixture Fidelity
The TypeScript codec in `app/frontend/src/lib/hexomux/codec.ts` SHALL decode `/ws/grid/terminals` binary envelopes (`kind=1` `GRID_SNAPSHOT`, `kind=2` `GRID_UPDATE`, `kind=3` `SCROLLBACK_PAGE` with `reqId`) and raw HMXP v1 frame streams (`decodeHmxpStream`) with strict validation of all v1 bounds (`MaxGridCols=1024`, `MaxGridRows=512`, `MaxGraphemeBytes=64`, `MaxTitleLen=512`, `MaxScrollbackPageRows=512`), boolean `0|1` checks, fatal UTF-8 decoding, reserved-bit rejection (cell header bit 7, cell attrs bit 15, unknown row/scrollback flags), RLE column-sum equality, and zero trailing bytes.

- **GIVEN** all 8 frozen v1 golden `.hmx` binary fixtures in `app/backend/internal/hexomux/testdata/*.hmx`
- **WHEN** `decodeHmxpStream` and the snapshot/update/scrollback decoders parse each fixture
- **THEN** every frame and grid row decodes without error with exact dimensions, cell widths (`normal`/`wide`/`spacerTail`/`spacerHead`), colors (`default`/`indexed`/`rgb`), SGR attributes, underline colors, hyperlink IDs, cursor states, and grapheme clusters
- **AND** malformed payloads (truncated buffers, non-0/1 booleans, reserved bits, invalid UTF-8, column-sum mismatch, trailing bytes) throw typed decode errors fail-closed.

#### R2: Authoritative Grid Buffer, Resync Recovery, Synchronized Output (`?2026`), and Ordered Event Deduplication
`GridTerminalState` in `app/frontend/src/lib/hexomux/grid-state.ts` SHALL apply atomic `GRID_SNAPSHOT` frames and contiguous `GRID_UPDATE` deltas (`baseSeq === currentFrameSeq` and `frameSeq > baseSeq`), stage frames while `ModeSynchronizedOutput` (`1<<11`) is active until cleared or a bounded `150 ms` safety timer fires, deduplicate ordered one-shot `terminalEvent` frames by monotonic `eventSeq` per `(terminalId, incarnation)`, and maintain a bounded per-incarnation hyperlink table (`max 4096` entries).

- **GIVEN** an active terminal stream receiving `GRID_SNAPSHOT` followed by `GRID_UPDATE` frames
- **WHEN** a `GRID_UPDATE` arrives with `baseSeq !== currentFrameSeq` (or mismatched dimensions/incarnation)
- **THEN** the state flags out-of-sync, requests `resync` with `lastSeenSeq`, and ignores subsequent deltas until an atomic `GRID_SNAPSHOT` restores consistency
- **AND** when `ModeSynchronizedOutput` is set, intermediate updates stay buffered until cleared (or 150 ms elapses) so torn mid-frame output never flashes
- **AND** any `terminalEvent` replayed across resync or reconnect with `eventSeq <= lastEventSeq` for the same `(terminalId, incarnation)` is ignored so no bell, clipboard prompt, progress update, or hyperlink definition fires twice.

#### R3: Multiplexed `/ws/grid/terminals` Client (`GridTerminalMux`)
`GridTerminalMux` in `app/frontend/src/lib/hexomux/grid-mux.ts` SHALL multiplex arbitrary concurrent terminal subscriptions over one per-tab `/ws/grid/terminals` WebSocket connection, supporting all client→server JSON ops (`subscribe`, `unsubscribe`, `resync`, `setPriority`, `focus`, `inputText`, `inputKey`, `inputPaste`, `inputRaw`, `inputMouse`, `inputFocus`, `resize`, `scrollbackGet`, `ping`), exponential-backoff reconnect with safe re-subscribe (never escalating to `takeOwnership` automatically on reconnect), heartbeat ping/pong, visibility-based priority throttling, focused-stream signaling, and independent switching of multiple visible streams.

- **GIVEN** two visible terminal panes subscribed on the same `GridTerminalMux` instance (Pane A → terminal 1, Pane B → terminal 2)
- **WHEN** Pane A switches to terminal 3 (or disconnects/resubscribes)
- **THEN** Pane A cleanly unsubscribes terminal 1 and subscribes terminal 3 with a fresh stream ID while Pane B continues streaming terminal 2 with zero interruption, reset, or ownership change.

### Shared GPU Glyph-Atlas Renderer (`renderer`)

#### R4: Shared Per-Tab WebGPU / WebGL2 Glyph-Atlas Engine with Canvas2D Fallback & Context-Loss Recovery
`GridRendererEngine` (`app/frontend/src/lib/hexomux/renderer/engine.ts`) and `GlyphAtlas` (`glyph-atlas.ts`) SHALL share a single GPU backend and shelf-packed DPR-aware glyph atlas across all mounted `<GridTerminal>` panes in a tab, cascading `WebGPU` → `WebGL2` (single shared WebGL2 context blitting to per-pane display canvases so 1–256 panes use at most 1 WebGL2 context) → `Canvas2D`, and recovering cleanly from `webglcontextlost`/`webglcontextrestored` and WebGPU `device.lost` without losing terminal state.

- **GIVEN** multiple mounted `<GridTerminal>` panes sharing one `GridRendererEngine`
- **WHEN** WebGL2 triggers `webglcontextlost` (or WebGPU loses its device)
- **THEN** all active panes immediately continue rendering via the Canvas2D fallback with zero blank frames or lost grid state
- **AND** when `webglcontextrestored` fires, the engine rebuilds GPU programs/buffers and the glyph atlas and resumes GPU rendering automatically.

#### R5: Rendering Fidelity — Themes, ANSI/Truecolor, SGR Styles, Cursor Shapes, Wide CJK & Color Emoji Graphemes
The renderer backends (`palette.ts`, `webgl2-backend.ts`, `webgpu-backend.ts`, `canvas2d-backend.ts`) SHALL resolve `Color` (`default`, ANSI 0–15 from `ThemePalette`, 16–231 cube, 232–255 grayscale, and 24-bit RGB truecolor), render all SGR attributes (`bold`, `faint`, `italic`, `inverse`, `invisible`, `blink` honoring `prefers-reduced-motion`, `strikethrough`, `overline`, and all 5 underline styles with independent `underlineColor`), render all 4 cursor shapes (`block`, `underline`, `bar`, `hollowBlock` + visibility/blink/focus states), rasterize wide CJK (`CellWidthWide` + spacer skip) and multi-codepoint color emoji/ZWJ graphemes in full RGBA, and repaint reactively when `ThemeContext` changes.

- **GIVEN** a terminal grid containing truecolor RGB gradients, ANSI 16/256 palette colors, curly colored underlines, wide CJK characters, ZWJ color emoji, and cursor shape changes across `block`/`underline`/`bar`/`hollowBlock`
- **WHEN** rendered through the active backend (WebGPU, WebGL2, or Canvas2D) and when the user switches dark/light theme
- **THEN** cells align on exact grid coordinates without glyph overlap or clipping, color emoji retain full color, all 4 cursor shapes render accurately, and default/ANSI colors immediately reflect the active `ThemePalette`.

### Complete Terminal Interaction (`grid-terminal`)

#### R6: Safe Owner vs Observer Sizing & Explicit Ownership Takeover
`<GridTerminal>` (`app/frontend/src/components/grid-terminal/grid-terminal.tsx`) SHALL distinguish interactive owners (`isOwner && !readOnly`) from observers (`!isOwner || readOnly`), allowing only owners to transmit `resize` and `input*` ops, guarding against stale incarnations client-side before sending, and giving observers a clear read-only indicator plus an explicit `Take control` action that re-subscribes with `takeOwnership: true`.

- **GIVEN** Terminal 1 has an active interactive owner (Client A) and an observer (Client B subscribed `readOnly: true` or demoted via `ownershipChanged`)
- **WHEN** Client B resizes its viewport or receives keyboard/mouse input
- **THEN** Client B emits zero `resize` and zero `input*` frames on `/ws/grid/terminals` and leaves Client A's PTY dimensions untouched
- **AND** when Client B clicks `Take control` (when takeover is allowed), it re-subscribes with `takeOwnership: true`, receives `isOwner: true`, and Client A transitions to observer via `ownershipChanged`.

#### R7: Keyboard Shortcuts, `Option as Meta`, and Cursor-Anchored IME Composition
`input-keyboard.ts` and `input-ime.ts` SHALL encode terminal keys via `inputKey` (with exact `Modifiers` bitmask and `press`/`repeat`/`release` transitions when `ModeKittyKeyboardActive` is set) and printable text via `inputText`, preserve HexoKit's global app keybinding chords (such as `Cmd+K`), support `Option as Meta`, and anchor an invisible `<textarea>` at the terminal cursor for full IME composition (`compositionstart`/`compositionupdate` preedit preview/`compositionend` single commit with zero duplicate keydown input).

- **GIVEN** a focused owner `<GridTerminal>`
- **WHEN** the user composes CJK text via IME (`compositionstart` → `compositionupdate` → `compositionend`)
- **THEN** the preedit string previews at the cursor location, keydown events with `isComposing` are suppressed, and the committed string is sent exactly once via `inputText`
- **AND** global app shortcuts (e.g. `Cmd+K`) are not swallowed by the terminal.

#### R8: Mouse Reporting, Focus Events, and Large Bracketed Paste
`input-mouse.ts` and `<GridTerminal>` SHALL forward `inputMouse` events (`press`/`release`/`move`/wheel scrolls with 0-based col/row, button, and modifiers) whenever mouse tracking is active (unless `Shift` is held to force local selection), emit `inputFocus` transitions when `ModeFocusReporting` is active, and transmit paste payloads via `inputPaste` (preserving bracketed paste on `hexomuxd`) while safely chunking payloads exceeding `MaxPasteLen` (`256 KiB`) at UTF-8 codepoint boundaries.

- **GIVEN** a terminal application with mouse reporting and focus reporting enabled
- **WHEN** the user clicks/scrolls inside the terminal (without Shift), blurs/focuses the terminal, or pastes a large (>64 KiB or >256 KiB) multi-line UTF-8 payload
- **THEN** `inputMouse` and `inputFocus` frames transmit with accurate coordinates/state, Shift+drag bypasses mouse reporting for local text selection, and large pastes deliver intact without UTF-8 corruption or `LimitExceeded` errors.

#### R9: Selection, Copy, and OSC 52 Clipboard Consent Gate
`selection.ts` and `clipboard-consent.ts` / `clipboard-consent-bar.tsx` SHALL support character drag, double-click word, triple-click wrapped logical-line, and Shift+click selection across live and scrolled-back rows (joining `RowFlagWrapped` lines on copy via `copyToClipboard`), and SHALL gate inbound OSC 52 `clipboardSet` events behind an explicit fail-closed consent prompt (`Allow once` / `Always allow for this terminal` / `Deny`, defaulting to `ask`) so remote terminal output can never silently overwrite the user's clipboard.

- **GIVEN** a terminal running a program that emits an OSC 52 clipboard write (`clipboardSet` event)
- **WHEN** the terminal's clipboard consent policy is the default `"ask"`
- **THEN** the system clipboard is NOT modified automatically and an inline consent bar shows the byte count and preview with `Allow once`, `Always allow`, and `Deny` controls
- **AND** clicking `Deny` discards the payload without writing to the clipboard, whereas clicking `Allow once` writes the payload once under the user gesture.

#### R10: OSC 8 Hyperlinks with Safe URL Validation & OSC 9;4 Progress Integration
`safe-url.ts` and `<GridTerminal>` SHALL resolve cell `hyperlinkId` references through the per-incarnation `hyperlinkDefine` table, strictly restrict activatable URLs to `http:`, `https:`, and `mailto:` (blocking `javascript:`, `data:`, `file:`, `vbscript:`, control chars, and protocol-relative spoofs), highlight contiguous hyperlink spans on hover with an adaptive link card and safe click opening (`noopener,noreferrer` / `dispatchTerminalLink`), and feed OSC 9;4 `progress` events into HexoKit's `TtyProgress` model (`src/lib/tty-progress.ts`) with a built-in progress bar and `onProgressChange` callback.

- **GIVEN** a terminal displaying both an `https://example.com` OSC 8 link and a malicious `javascript:alert(1)` or `data:text/html,...` OSC 8 link, plus OSC 9;4 progress events
- **WHEN** the user hovers and clicks each link and receives progress transitions (`normal 50%` → `indeterminate` → `error` → `hidden`)
- **THEN** the `https:` link displays in the hover card and activates safely, the `javascript:`/`data:` links are flagged blocked and never navigated or passed to `window.open`, and the progress indicator reflects each `TtyProgress` state accurately.

#### R11: `CAP_SCROLLBACK` Paged Scrollback, Find-in-Terminal, and Export
`scrollback-manager.ts` and `terminal-search.ts` SHALL page scrollback history on demand via `scrollbackGet` (`offsetFromBottom`/`beforeLineId`/`fromLineId`, `limit <= 512`), handle `historyEpoch` invalidation and all `ScrollbackPageFlags` (`HasMoreOlder`, `HistoryTruncated`, `AnchorEvicted`, `AltScreenActive`), anchor the user's scrolled-up reading position as new live output arrives, wire HexoKit's shared `FindBar` (case-sensitive & regex toggles, canvas match highlights, scroll-to-match, prev/next navigation across live + paged scrollback), and export scrollback + live rows to `.txt` or `.md` via `downloadBlobFile`.

- **GIVEN** a terminal with >200 lines of scrollback output in `hexomuxd`
- **WHEN** the user scrolls up, opens Find (`Cmd/Ctrl+F`) to search for a string in older scrollback, navigates matches, and triggers Export
- **THEN** scrollback pages load seamlessly without jumping the viewport, matches highlight and jump into view with accurate `matchIndex / matchCount`, and exported output joins soft-wrapped lines cleanly in chronological order.

#### R12: Accessible Text Layer
`accessible-layer.tsx` SHALL maintain a bounded, rAF-throttled semantic DOM text layer (`role="region"` / `role="log"` with `aria-label` and `<= rows` visible row elements plus an `aria-live="polite"` status announcer) synchronized with the rendered viewport (live or scrolled-back) so screen readers and assistive/automation tooling can inspect terminal content and lifecycle/ownership/consent announcements without degrading GPU rendering performance.

- **GIVEN** a live `<GridTerminal>` rendering terminal output and transitioning ownership or progress state
- **WHEN** assistive technology or Playwright inspects the accessible text layer
- **THEN** visible viewport lines appear in order with bounded DOM node count (`<= rows`) and polite live-region announcements report ownership/state/consent updates.

### Dev-Only Harness, Test Rig Wiring & Verification (`testing`)

#### R13: Dev-Only `/__grid-terminal` Harness Route & Pinned `hexomuxd` E2E Rig Wiring
`app/frontend/src/router.tsx` SHALL register a lazy dev-only route `/__grid-terminal` exclusively when `import.meta.env.DEV` is true (dead-code-eliminated in production builds, preserving existing `/$server/$window` routes untouched), and `scripts/test-e2e.sh` plus `justfile` (`setup`) SHALL prepend `scripts/ensure-pinned-hexomux.sh` to `PATH` (unless `RK_TEST_STOCK_HEXOMUX=1`) so Playwright e2e tests and `just demo` launch isolated `hexomuxd` daemons under the rig's `$XDG_STATE_HOME/hexokit/mux/<mux_id>/hexomux.sock`.

- **GIVEN** a production Vite build (`pnpm build`) and an isolated e2e rig (`just test-e2e`)
- **WHEN** checking the production route table and running Playwright e2e specs
- **THEN** `/__grid-terminal` is absent from the production bundle (falling through to Not Found), while `just test-e2e` and `just demo` resolve pinned `hexomuxd` on `PATH` and connect browser panes through `/ws/grid/terminals` with full per-run isolation and teardown.

#### R14: Comprehensive Unit, Real-`hexomuxd` Playwright E2E, and `just demo` Evidence
The change SHALL ship colocated Vitest unit tests, a real-`hexomuxd` Playwright e2e suite (`app/frontend/tests/e2e/grid-terminal.spec.ts` with mandatory `Proves:` + `Steps:` JSDoc intent comments running well under the 5 min target / 6 min wall-clock limit), and a `just demo` recording spec (`app/frontend/tests/demo/grid-terminal-renderer.demo.ts`) verifying rendering fidelity, zero duplicate ordered effects across resync, safe clipboard/URL handling, independent multi-pane switching, owner/observer sizing & takeover, and full feature-inventory coverage on desktop and mobile viewports.

- **GIVEN** `just test-frontend`, `just test-e2e grid-terminal`, and `just demo grid-terminal-renderer`
- **WHEN** executed against the isolated rig with pinned `hexomuxd`
- **THEN** all unit and Playwright e2e assertions pass within budget with zero skipped core scenarios and `just demo` captures clean desktop and mobile evidence recordings.

### Non-Goals

- Replacing or altering HexoKit's existing tmux `/ws/terminals` relay, `RelayMux`, xterm.js `TerminalClient`, or `/$server/$window` production routes — Grid shell/layout cutover belongs to downstream Plan issues.
- Adding new backend HTTP/WebSocket endpoints or modifying `shllai/hexomux` unless a genuine upstream protocol bottleneck is uncovered during testing.
- Adding third-party WebGL/WebGPU wrapper libraries (Three.js, PixiJS, etc.) — the renderer stays lightweight and zero-dependency on browser WebGPU/WebGL2/Canvas2D APIs.

### Design Decisions

#### Single Shared GPU Context + Glyph Atlas Across All Mounted Panes
**Decision**: Use one reference-counted per-tab `GridRendererEngine` owning a single `GPUDevice` (WebGPU) or single shared offscreen `WebGL2RenderingContext` (blitting rendered pane frames onto each pane's 2D display canvas) with one shared shelf-packed `GlyphAtlas`, falling back seamlessly to direct Canvas2D per pane.
**Why**: Chromium caps active WebGL contexts at ~16 per page and evicts the oldest contexts; Grid targets 1–256 concurrent live terminals per tab. A single shared GPU context + glyph atlas keeps GPU context count at O(1) regardless of pane count, avoids duplicating font rasterization across panes, and simplifies context-loss recovery to one central handler.
**Rejected**: One WebGL2 context per mounted `<GridTerminal>` canvas — guaranteed context eviction above 16 visible panes and multiplied atlas VRAM usage.
*Introduced by*: 261227-s3gt-grid-browser-terminal-renderer

#### Fail-Closed OSC 52 Consent Gate & Safe URL Scheme Allowlist
**Decision**: Gate every inbound `clipboardSet` (`OSC 52`) event behind an explicit `"ask"` default with inline `Allow once` / `Always allow` / `Deny` user controls, and restrict OSC 8 hyperlink activation strictly to `http:`, `https:`, and `mailto:` (blocking `javascript:`, `data:`, `file:`, `vbscript:`, control chars).
**Why**: Untrusted program output inside a multiplexed browser terminal must neither silently overwrite/poison the user's clipboard nor execute script/file URIs on click, while still allowing intentional OSC 52 copies via an explicit user gesture.
**Rejected**: Silent automatic clipboard writes or unvalidated `window.open(uri)` — creates silent clipboard hijacking and XSS/scheme-abuse vectors.
*Introduced by*: 261227-s3gt-grid-browser-terminal-renderer

#### Dev-Only `/__grid-terminal` Harness Route Matching `/__controls`
**Decision**: Mount the multi-pane verification & demo harness on `/__grid-terminal` gated strictly behind `import.meta.env.DEV` in `app/frontend/src/router.tsx`.
**Why**: Respects Constitution §IV (Minimal Surface Area — fixed production route set, zero prod bundle impact) while giving Playwright e2e tests and `just demo` a clean, deterministic multi-pane surface wired to real `hexomuxd` sockets through `/ws/grid/terminals` ahead of downstream Grid shell integration.
**Rejected**: Adding a permanent production route before Grid shell integration, or hacking `/$server/$window` to conditionally swap out xterm.js prematurely.
*Introduced by*: 261227-s3gt-grid-browser-terminal-renderer

## Tasks

### Phase 1: Setup & Protocol Foundation

- [x] T001 Wire pinned `hexomuxd` into e2e rig & setup (`scripts/test-e2e.sh`, `justfile`) so `ensure-pinned-hexomux.sh` is prepended to `PATH` unless `RK_TEST_STOCK_HEXOMUX=1` <!-- R13 -->
- [x] T002 Create TypeScript HMXP v1 wire types, constants, bitflags, and strict binary codec (`app/frontend/src/lib/hexomux/types.ts`, `app/frontend/src/lib/hexomux/codec.ts`) with unit tests verifying all 8 golden `.hmx` fixtures and malformed-frame rejection (`app/frontend/src/lib/hexomux/codec.test.ts`) <!-- R1 -->
- [x] T003 Implement authoritative `GridTerminalState` buffer, `baseSeq` gap resync signaling, `?2026` synchronized output staging with 150 ms safety cap, monotonic `eventSeq` deduplication, and bounded hyperlink table (`app/frontend/src/lib/hexomux/grid-state.ts`, `app/frontend/src/lib/hexomux/grid-state.test.ts`) <!-- R2 -->
- [x] T004 Implement singleton multiplexed `/ws/grid/terminals` transport client (`app/frontend/src/lib/hexomux/grid-mux.ts`, `app/frontend/src/lib/hexomux/grid-mux.test.ts`) with reconnect, heartbeat, visibility/priority scheduling, focus routing, and independent multi-stream switching <!-- R3 --> <!-- rework: enforce st.isOwner in GridTerminalMux.canWriteStream() -->

### Phase 2: Shared GPU / Glyph-Atlas Renderer

- [x] T005 [P] Implement theme & ANSI/256/truecolor palette resolver (`app/frontend/src/lib/hexomux/renderer/palette.ts`, `palette.test.ts`) wired to HexoKit's `ThemePalette` <!-- R5 --> <!-- rework: remove unused packRgbaFloat and export shared blendRgb -->
- [x] T006 [P] Implement DPR-aware shared shelf-packed `GlyphAtlas` supporting monochrome text, bold/italic variants, wide CJK, and full-RGBA color emoji/ZWJ graphemes (`app/frontend/src/lib/hexomux/renderer/glyph-atlas.ts`, `glyph-atlas.test.ts`) <!-- R4 --> <!-- rework: remove unused GlyphAtlas.invalidate() and GlyphAtlas.readPixels() -->
- [x] T007 Implement Canvas2D, shared single-context WebGL2, and WebGPU renderer backends plus shared `GridRendererEngine` with backend cascade, rAF dirty-pane scheduling, all SGR/underline/cursor styles, and context-loss recovery (`app/frontend/src/lib/hexomux/renderer/{canvas2d-backend,webgl2-backend,webgpu-backend,engine}.ts`, `engine.test.ts`) <!-- R4 --> <!-- rework: cache WEBGL_lose_context extension before loseContext() so simulateRestore() calls restoreContext() instead of returning null on lost context -->

### Phase 3: Terminal Interaction, Scrollback, Safety & Component Integration

- [x] T008 [P] Implement safe URL validator (`app/frontend/src/lib/hexomux/safe-url.ts`, `safe-url.test.ts`) and OSC 52 clipboard consent controller + UI bar (`app/frontend/src/lib/hexomux/clipboard-consent.ts`, `clipboard-consent.test.ts`, `app/frontend/src/components/grid-terminal/clipboard-consent-bar.tsx`) <!-- R9 -->
- [x] T009 [P] Implement `CAP_SCROLLBACK` paged scrollback manager (`app/frontend/src/lib/hexomux/scrollback-manager.ts`, `scrollback-manager.test.ts`) and search + plain-text/Markdown export engine (`app/frontend/src/lib/hexomux/terminal-search.ts`, `terminal-search.test.ts`) <!-- R11 --> <!-- rework: make loadAllForInspection always fetch newest scrollback from offsetFromBottom=0 before walking backwards -->
- [x] T010 [P] Implement keyboard shortcuts + `Option as Meta`, cursor-anchored IME composition, mouse reporting + focus events, large UTF-8 paste chunker, and wrapped-line-aware selection helpers (`app/frontend/src/components/grid-terminal/{input-keyboard,input-ime,input-mouse,selection}.ts`, plus colocated unit tests) <!-- R7 --> <!-- rework: deduplicate mouseTrackingFromModes by importing single shared helper from grid-state.ts -->
- [x] T011 Implement bounded accessible text layer (`app/frontend/src/components/grid-terminal/accessible-layer.tsx`, `accessible-layer.test.tsx`) and assemble full `<GridTerminal>` component integrating owner/observer sizing & takeover, FindBar, OSC 8 hover card, OSC 9;4 `TtyProgress`, clipboard consent, scrollback/export, and shared GPU engine (`app/frontend/src/components/grid-terminal/grid-terminal.tsx`, `grid-terminal.test.tsx`) <!-- R6 --> <!-- rework: read hoveredLink from ref inside registerPane callback so OSC 8 hover underline renders; add .then(requestPaneRender).catch(() => {}) on onScrollToTop; fix search highlight offset alignment when totalScrollbackLines exceeds cache cap -->

### Phase 4: Dev Harness, Real-`hexomuxd` Playwright E2E & `just demo`

- [x] T012 Create dev-only multi-pane harness component (`app/frontend/src/components/grid-terminal/grid-terminal-harness.tsx`) and register lazy `/__grid-terminal` route exclusively under `import.meta.env.DEV` in `app/frontend/src/router.tsx` <!-- R13 -->
- [x] T013 Build isolated `hexomuxd` Playwright helper (`app/frontend/tests/e2e/_hexomux.ts`) and full Playwright e2e test suite (`app/frontend/tests/e2e/grid-terminal.spec.ts`) with Test Intent JSDoc comments covering rendering fidelity, no duplicate ordered effects across resync, safe clipboard/URL handling, independent multi-pane switching, owner/observer takeover, context-loss recovery, and complete interaction inventory <!-- R14 --> <!-- rework: assert data-backend actually returns to webgl2 after Restore WebGL in grid-terminal.spec.ts -->
- [x] T014 Create `just demo` PR evidence spec (`app/frontend/tests/demo/grid-terminal-renderer.demo.ts`), run full verification (`just test-frontend`, `just test-e2e grid-terminal`, `just lint`, `just build`, `just demo grid-terminal-renderer`), and ensure all shards stay well within the 5 min / 6 min budget <!-- R14 -->

## Execution Order

- T002 → T003 → T004 (types/codec feed state model and mux client)
- T005, T006 can run in parallel and block T007 (renderer engine & backends)
- T008, T009, T010 can run in parallel once T002–T004 exist, and block T011 (`<GridTerminal>`)
- T007 + T011 block T012 (dev harness), which together with T001 blocks T013 (Playwright e2e) and T014 (`just demo` & full qualification)

## Acceptance

### Functional Completeness

- [x] A-001 R1: TypeScript HMXP v1 binary codec decodes all 8 golden `.hmx` fixtures cleanly and rejects malformed payloads fail-closed
- [x] A-002 R2: `GridTerminalState` applies atomic snapshots and dirty-row updates, triggers `resync` on `baseSeq` gaps, buffers `?2026` synchronized output with a bounded 150 ms cap, and deduplicates ordered `terminalEvent` frames by monotonic `eventSeq`
- [x] A-003 R3: `GridTerminalMux` multiplexes concurrent subscriptions on one `/ws/grid/terminals` socket with reconnect, heartbeat, focus/priority routing, and independent multi-stream switching
- [x] A-004 R4: Shared `GridRendererEngine` and `GlyphAtlas` cascade WebGPU → single-context WebGL2 → Canvas2D across multiple panes and recover cleanly from GPU context loss
- [x] A-005 R5: Renderer accurately displays ThemePalette + ANSI 16/256 + 24-bit RGB truecolor, all SGR & underline styles, all 4 cursor shapes, wide CJK, and color emoji/ZWJ graphemes
- [x] A-006 R6: Owner vs observer sizing and input gating prevent observers from sending `resize`/`input*` frames and support explicit `Take control` (`takeOwnership`) handoff
- [x] A-007 R7: Keyboard shortcuts (preserving global app chords), `Option as Meta`, and cursor-anchored IME composition with preedit preview work cleanly without double-sending
- [x] A-008 R8: Mouse reporting (with Shift-bypass selection), focus events, and large bracketed paste (with safe UTF-8 chunking above 256 KiB) work end-to-end
- [x] A-009 R9: Text selection (drag, word, wrapped logical line, Shift-extend) copies cleanly, and OSC 52 `clipboardSet` events require explicit user consent under the default `"ask"` policy
- [x] A-010 R10: OSC 8 hyperlinks validate schemes strictly (`http:`/`https:`/`mailto:` only), highlight on hover with safe card/activation, and OSC 9;4 progress events drive `TtyProgress`
- [x] A-011 R11: `CAP_SCROLLBACK` paged scrollback handles `historyEpoch` and all page flags, supports `FindBar` search with highlights/navigation, and exports scrollback + live rows
- [x] A-012 R12: Accessible text layer mirrors visible rows with bounded DOM size (`<= rows`) and announces status/ownership/consent changes politely
- [x] A-013 R13: `/__grid-terminal` is strictly `import.meta.env.DEV`-only (absent in prod build) and `scripts/test-e2e.sh` + `justfile` wire pinned `hexomuxd` cleanly

### Behavioral Correctness

- [x] A-014 R2: Resyncing or reconnecting a stream never replays already-processed ordered effects (bell, OSC 52 consent prompt, OSC 9;4 progress, hyperlink define)
- [x] A-015 R3: Existing tmux `/ws/terminals` relay, `RelayMux`, `TerminalClient`, and `/$server/$window` routes remain completely untouched and passing

### Scenario Coverage

- [x] A-016 R14: Colocated Vitest unit tests cover codec (8 golden fixtures), state/sync/dedup, mux, atlas/backends/context-loss, input/IME/mouse/paste/selection, clipboard consent, safe URL, scrollback/find/export, and accessible layer
- [x] A-017 R14: Real-`hexomuxd` Playwright e2e suite (`grid-terminal.spec.ts`) passes within the ≤5 min target / 6 min wall-clock limit and carries required `Proves:` + `Steps:` JSDoc intent comments
- [x] A-018 R14: `just demo grid-terminal-renderer` succeeds on desktop and mobile viewports against the isolated rig and real `hexomuxd`

### Edge Cases & Error Handling

- [x] A-019 R4: Simulated WebGL2 context loss immediately falls back to Canvas2D with zero uncaught errors and restores GPU rendering cleanly upon `webglcontextrestored`
- [x] A-020 R11: `ScrollbackPageFlags` (`AnchorEvicted`, `HistoryTruncated`, `AltScreenActive`) and `historyEpoch` invalidation recover gracefully without crashing or displaying corrupted rows
- [x] A-021 R6: Stale incarnation operations are rejected safely and closed/exited terminals transition cleanly to exited state without unhandled promise rejections

### Code Quality

- [x] A-022 Pattern consistency: TypeScript modules use strict type narrowing (no unsafe `as` casts), clean decomposition (no >50-line god functions without clear reason), and follow existing HexoKit frontend conventions
- [x] A-023 No unnecessary duplication: Reuses existing `FindBar`, `TtyProgress`, `ThemePalette`/`ThemeContext`, `copyToClipboard`, `downloadBlobFile`, and `dispatchTerminalLink` utilities
- [x] A-024 Build and lint clean: `pnpm --dir app/frontend build` (TypeScript 7 `tsc --noEmit && vite build`), `just test-frontend`, and `just lint` pass with zero errors

### Security

- [x] A-025 R9: Untrusted OSC 52 `clipboardSet` events cannot overwrite the system clipboard without explicit user consent
- [x] A-026 R10: Unsafe OSC 8 URL schemes (`javascript:`, `data:`, `file:`, `vbscript:`, control characters) are strictly blocked from navigation and `window.open`

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

- None — this change adds new functionality without making existing code redundant

## Deferred Findings

- should-fix — `docs/memory/hexokit/ui/routes-and-shell.md` — Missing cross-reference for the dev-only `/__grid-terminal` harness route and frontend `/ws/grid/terminals` consumer (hydrate stage should document these).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use a single shared per-tab WebGPU/WebGL2 glyph-atlas engine with Canvas2D fallback (zero external GPU libraries) | Locked by SHL-94 (`GR-D2`); keeps WebGL2 context count at 1 across 1–256 mounted panes | S:95 R:80 A:95 D:95 |
| 2 | Certain | Consume the frozen `/ws/grid/terminals` dual JSON + raw HMXP v1 binary contract from SHL-97 (`GR1a`) without altering legacy `/ws/terminals` | Frozen contract in `app/backend/api/hexomux_ws.go` and `hexomux_ws_sched.go` | S:95 R:90 A:95 D:95 |
| 3 | Certain | Expose dev-only `/__grid-terminal` harness gated on `import.meta.env.DEV` (matching `/__controls`) while keeping production routes fixed | Satisfies Constitution §IV and provides deterministic multi-pane Playwright e2e & `just demo` target | S:90 R:90 A:95 D:90 |
| 4 | Confident | Default OSC 52 consent policy to `"ask"` with inline `Allow once` / `Always allow` / `Deny` controls | Fail-closed clipboard safety matching SHL-99 acceptance criteria | S:85 R:85 A:90 D:80 |
| 5 | Confident | Allow only `http:`, `https:`, and `mailto:` for OSC 8 hyperlink activation | Prevents `javascript:`/`data:`/`file:` scheme abuse while covering all safe terminal links | S:90 R:90 A:95 D:90 |
| 6 | Confident | Bound `?2026` synchronized output frame staging at 150 ms before presenting | Matches Ghostty/Kitty/WezTerm safety bounds against wedged apps | S:80 R:95 A:90 D:85 |
| 7 | Confident | Chunk pastes exceeding `MaxPasteLen` (`256 KiB`) on UTF-8 codepoint boundaries | Respects `hexomuxd` frame cap without corrupting multi-byte sequences | S:80 R:85 A:90 D:80 |

7 assumptions (3 certain, 4 confident, 0 tentative).
