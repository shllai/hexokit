# Intake: Grid Browser Terminal Renderer Wired to Live HexoMux Relay

**Change**: 261227-s3gt-grid-browser-terminal-renderer
**Created**: 2026-12-27

## Origin

Initiated from Linear Plan **The Grid Project (`a8be2eda5241`)**, issue **SHL-99** (`GR2 · Browser terminal renderer wired to live HexoMux relay`), targeting base branch `grid` in `shllai/hexokit`.

> Build the browser terminal renderer chosen in `GR-D2` directly against the live `HMXP` v1 WebSocket relay from `GR1a`.
>
> **Branch target:** `grid` in `shllai/hexokit`. If any renderer/protocol bottleneck belongs in `shllai/hexomux`, fix it upstream in `shllai/hexomux`.
>
> **Scope:**
> - Full `HMXP` v1 client decoding atomic snapshots, dirty-row updates, cursor shapes, themes/ANSI palettes, truecolor, CJK/emoji/graphemes, synchronized output (`?2026`), shared GPU/atlas resources, and context-loss recovery.
> - Complete terminal interaction: safe owner vs observer sizing, keyboard shortcuts, IME, mouse reporting, focus events, large bracketed paste, selection, clipboard consent, OSC 8 hyperlinks, OSC 9;4 progress, `CAP_SCROLLBACK` paged scrollback + find/export, and accessible text layer.
>
> **Acceptance:**
> - Unit + Playwright e2e tests against a real isolated `hexomuxd` verify rendering fidelity, no duplicate ordered effects across resync, safe clipboard/URL handling, independent switching of multiple visible terminals, and feature-inventory coverage (≤5 min per shard, 6 min wall timeout).
> - One PR to `shllai/hexokit` targeting `grid` with `just demo` PR evidence.

Upstream decisions feeding directly into this change:
- **SHL-94 (`GR-D2`)**: Selected **Shared WebGL2/WebGPU glyph-atlas renderer (Canvas2D fallback)** as the browser terminal rendering architecture.
- **SHL-97 (`GR1a`, PR #1550)**: Shipped Go `internal/hexomux` + authenticated multiplexed `GET /ws/grid/terminals` WebSocket relay using dual JSON control/events + raw HMXP v1 binary grid/scrollback frames, per-`(wsClient, mux_id)` Unix sockets, single-owner input/resize + `takeOwnership`, stale-incarnation rejection, bounded queues with focused-stream priority & slow-client coalesce+`RESYNC`, and pinned `shllai/hexomux` `v0.1.3` (`scripts/ensure-pinned-hexomux.sh`).

## Why

HexoKit's Grid UI targets 1–256 live terminal streams across mixed-surface splits and tab stacks directly on top of `shllai/hexomux` (`hexomuxd`), which already runs server-side VT emulation (`libghostty-vt`) and emits structured RLE-compressed cell grids, dirty-row diffs, paged scrollback, and ordered one-shot terminal events over Wire Protocol v1 (`HMXP`).

Using xterm.js on top of `HMXP` is architecturally mismatched: xterm.js expects a raw PTY byte stream (re-running a second VT parser in JS) and allocates one WebGL context per mounted terminal, hitting Chromium's 16-context-per-page eviction ceiling well before Grid's target stream density. Conversely, rendering directly from `HMXP` v1 snapshots and dirty-row updates through a **shared GPU glyph-atlas engine** (WebGPU / WebGL2 with automatic Canvas2D fallback) eliminates duplicate VT parsing, shares one GPU device/context and glyph atlas across all visible terminals in a browser tab, survives GPU context loss gracefully, and maps 1:1 onto `hexomuxd`'s authoritative ownership, scrollback paging, and ordered event semantics.

Shipping the complete renderer, transport client, interaction stack, and real-`hexomuxd` verification harness on `grid` establishes the browser terminal component that downstream Grid layout/shell issues will mount while leaving HexoKit's existing tmux `/ws/terminals` and `/$server/$window` routes completely untouched.

## What Changes

### 1. TypeScript HMXP v1 Binary Codec & Grid State Model (`app/frontend/src/lib/hexomux/`)

Create a zero-dependency, strictly validated TypeScript decoder and state store under `app/frontend/src/lib/hexomux/` matching the frozen Wire Protocol v1 (`HMXP`) payloads forwarded by `/ws/grid/terminals` (verbatim mirror of `app/backend/internal/hexomux/{frame,grid,messages,types}.go`):

- **Binary WebSocket envelope demux (`codec.ts`)**:
  - `kind = 1`: `[u32 BE streamId][u8 1][raw HMXP v1 GRID_SNAPSHOT payload]`
  - `kind = 2`: `[u32 BE streamId][u8 2][raw HMXP v1 GRID_UPDATE payload]`
  - `kind = 3`: `[u32 BE streamId][u8 3][u32 BE reqId][raw HMXP v1 SCROLLBACK_PAGE payload]`
  - Little-endian binary reader (`WireReader`) enforcing protocol bounds (`MaxGridCols = 1024`, `MaxGridRows = 512`, `MaxGraphemeBytes = 64`, `MaxTitleLen = 512`, `MaxScrollbackPageRows = 512`), boolean `0|1` validation, strict UTF-8 decoding (`TextDecoder("utf-8", { fatal: true })`), unknown enum rejection, reserved bit rejection (cell header bit 7, cell attrs bit 15, unknown row/scrollback flags), column-sum equality checks, and zero trailing bytes.
  - Decode `TerminalRef` (`terminalId: bigint`, `incarnation: bigint`), `GridSnapshot`, `GridUpdate`, `ScrollbackPage`, `CursorState` (`col`, `row`, `visible`, `shape: block|underline|bar|hollowBlock`, `blinking`), `TerminalModes` (all 16 bits `1<<0..1<<15`), `RowFlags` (`wrapped`, `doubleWidth`, `doubleHeightTop`, `doubleHeightBot`), and `GridRow` RLE + `reuse_prev_style` / `default_style` + `Color` (`default`/`indexed`/`rgb`) + `CellAttrs` (bold, faint, italic, single/double/curly/dotted/dashed underline, blink, inverse, invisible, strikethrough, overline, optional `underlineColor`, optional `hyperlinkId`) + `CellWidth` (`normal`/`wide`/`spacerTail`/`spacerHead`) + `CellContent` (`empty`/`ascii`/`rune`/`grapheme`).
  - Also export an HMXP v1 frame reader (`decodeHmxpStream`) so unit tests validate the TypeScript decoder directly against all 8 golden `.hmx` binary fixtures in `app/backend/internal/hexomux/testdata/*.hmx`.

- **Authoritative Grid Buffer & Synchronized Output (`grid-state.ts`)**:
  - Maintain per-terminal screen state (`cols`, `rows`, `screen: "normal" | "alternate"`, `frameSeq`, `cursor`, `modes`, `title`, `scrollbackLines`, row storage optimized for fast dirty-row updates and zero-GC hot-path rendering).
  - Verify `GRID_UPDATE.baseSeq === currentFrameSeq` and `frameSeq > baseSeq` (and matching `incarnation` / dimensions); on any sequence gap or dimension mismatch, mark the stream out-of-sync and trigger `resync` with `lastSeenSeq` while ignoring further deltas until an atomic `GRID_SNAPSHOT` arrives.
  - **Synchronized output (`ModeSynchronizedOutput` / DEC `?2026`, bit `1<<11`)**: When a snapshot/update arrives with `ModeSynchronizedOutput` active, stage updates into a pending/back buffer and freeze the presented frame until a subsequent frame clears `ModeSynchronizedOutput` (or a bounded safety deadline of 150 ms expires so a misbehaving app cannot wedge the display forever), ensuring zero torn mid-frame flashes.
  - **Ordered one-shot event deduplication**: Track `lastEventSeq: bigint` per `(terminalId, incarnation)` (resetting only when `incarnation` advances). Any `terminalEvent` with `eventSeq <= lastEventSeq` is strictly ignored — guaranteeing zero duplicate bells, OSC 52 clipboard prompts, OSC 9;4 progress updates, or hyperlink definitions across `resync` or WebSocket reconnects.
  - **Hyperlink table**: Store `Map<number, { uri: string; idParam?: string }>` per `(terminalId, incarnation)` populated by `hyperlinkDefine` events, with bounded LRU eviction (e.g., max 4096 entries) so long-running sessions never leak memory.

### 2. Multiplexed `/ws/grid/terminals` Client (`app/frontend/src/lib/hexomux/grid-mux.ts`)

Create a singleton-per-tab WebSocket client mirroring `RelayMux`'s lifecycle hygiene while speaking the exact `/ws/grid/terminals` protocol (`app/backend/api/hexomux_ws.go`):

- **Connection & framing**:
  - Connects to `${wsProto}//${location.host}/ws/grid/terminals` with `binaryType = "arraybuffer"`.
  - Allocates monotonic non-zero `u32` `streamId` per subscription and monotonic `u32` `reqId` for `scrollbackGet` RPCs.
  - Supports all client → server JSON ops: `subscribe`, `unsubscribe`, `resync`, `setPriority`, `focus`, `inputText`, `inputKey`, `inputPaste`, `inputRaw`, `inputMouse`, `inputFocus`, `resize`, `scrollbackGet`, `ping`.
  - Dispatches all server → client JSON messages (`subscribed`, `unsubscribed`, `error` with optional `reqId`, `stateChanged`, `terminalEvent`, `pong`) and binary frames (`snapshot`, `update`, `scrollbackPage`).
- **Safe reconnect, visibility & liveness**:
  - Exponential backoff reconnect (`1s` → `30s`) when live streams exist; on reconnect, re-issues `subscribe` for active streams using their latest target `(muxId, terminalId, incarnation?, priority, maxFps, readOnly, includeEvents)` without taking ownership unexpectedly unless explicitly configured.
  - Heartbeat `ping`/`pong` (matching the server's 90s liveness deadline) and browser `visibilitychange` / `online` wake probes; pauses/lowers priority for hidden/off-screen panes via `setPriority("paused" | "low")` and restores `"high"`/`"normal"` on visibility without dropping stream identity.
  - Exposes `setFocusedStream(streamId)` sending `{ op: "focus", id: streamId }` so the server prioritizes the focused terminal's visual queue.
  - Supports independent switching of multiple visible streams (e.g., switching pane A from terminal 1 to terminal 2 while pane B continues streaming terminal 3 without disturbing pane B's subscription, scrollback, or ownership).

### 3. Shared WebGL2 / WebGPU Glyph-Atlas Renderer + Canvas2D Fallback (`app/frontend/src/lib/hexomux/renderer/`)

Implement the `GR-D2` architecture: a **shared per-tab rendering engine** serving arbitrary numbers of mounted `<GridTerminal>` viewports from a single GPU backend and shared glyph atlas:

- **Backend selection & shared resource pool (`engine.ts`)**:
  - Single shared `GridRendererEngine` instance per browser tab (reference-counted across mounted panes; disposes GPU resources when pane count hits 0).
  - Backend cascade:
    1. **WebGPU** (`navigator.gpu` when adapter + device acquire cleanly and WebGPU canvas presentation is supported)
    2. **WebGL2** (primary widely-available GPU path: a single shared offscreen/compositor WebGL2 context or shared atlas manager rendering per-pane canvases via `transferFromImageBitmap` / `drawImage` from one WebGL2 context so 1–256 mounted terminals consume **exactly 1 WebGL2 context total**, never hitting Chromium's 16-context eviction limit!)
    3. **Canvas2D** (automatic fallback whenever WebGPU/WebGL2 is unavailable, disabled, or after unrecoverable GPU context loss, plus explicit test override for deterministic testing).
  - Expose diagnostic telemetry (`backend: "webgpu" | "webgl2" | "canvas2d"`, atlas occupancy, context-loss count) on the engine and via `window.__rkGridRenderer` for tests/benchmarks.

- **Shared Glyph Atlas (`glyph-atlas.ts`)**:
  - Shelf/skyline-packed RGBA texture atlas (e.g., 2048×2048 initial, growing/evicting LRU pages on pressure, honoring `devicePixelRatio` so text is razor-sharp on HiDPI and zoom changes).
  - Rasterizes glyphs via an offscreen 2D canvas using the active font family (`"MonaspiceNe", ui-monospace, ...`), font size, bold/italic style variants, and supports:
    - Monochrome/alpha-tinted text glyphs (crisp subpixel/antialiased rendering tinted with arbitrary 24-bit RGB foreground in the shader/blit)
    - Color emoji / multi-codepoint ZWJ grapheme clusters (`CellContentGrapheme`) rasterized in full RGBA (`isColorGlyph = true`) so color emoji are never tinted monochrome
    - Double-width CJK & wide symbols (`CellWidthWide` occupying 2 cell widths; `CellWidthSpacerTail` / `CellWidthSpacerHead` skipped during glyph draw while preserving background fill)
    - Box-drawing / block-element alignment & underline/strikethrough/overline decorations (single, double, curly sine-wave, dotted, dashed, with independent `underlineColor`).
  - Cache invalidation on font-size, DPR, or font-family change.

- **Instanced / Batched Cell Rendering & Theme Palette Resolution (`palette.ts`, `webgl2-backend.ts`, `webgpu-backend.ts`, `canvas2d-backend.ts`)**:
  - Resolves `Color` (`Default`, `Indexed` 0–15 from active `ThemePalette.ansi`, 16–231 6×6×6 xterm cube, 232–255 grayscale ramp, and `RGB` 24-bit truecolor) against HexoKit's `ThemeContext` (`ThemePalette`: `foreground`, `background`, `cursorColor`, `cursorText`, `selectionBackground`, `selectionForeground`, `ansi[0..15]`).
  - Applies SGR attributes cleanly: `Bold`, `Faint` (alpha/dim), `Italic`, `Inverse` (swap fg/bg), `Invisible` (suppress glyph, keep bg), `Blink` (optional gentle pulse disabled under `prefers-reduced-motion`), `Strikethrough`, `Overline`, all 5 underline variants + custom `underlineColor`, and `ModeReverseVideo` (screen-wide inverse).
  - Renders all 4 cursor shapes (`block`, `underline`, `bar`, `hollowBlock`) with focus-aware styling (hollow block when unfocused if block cursor), visibility toggle, and blink cadence (stopped under `prefers-reduced-motion` or when unfocused).
  - Renders selection highlight, search match highlights (active match vs other matches), and hovered OSC 8 hyperlink underline.
  - rAF-coalesced dirty-pane scheduler: only panes with dirty rows, cursor/selection/scroll changes, or theme/resize changes redraw on the next animation frame.

- **Context-Loss Recovery**:
  - WebGL2: listens for `webglcontextlost` (`e.preventDefault()`) and `webglcontextrestored`. On context loss, immediately routes active panes to the Canvas2D fallback (zero blank frames, zero dropped terminal state), logs a structured warning, and on `webglcontextrestored` rebuilds shaders/buffers/glyph atlas and seamlessly resumes WebGL2 rendering.
  - WebGPU: handles `device.lost` promise by attempting bounded re-acquisition or falling back cleanly to WebGL2 → Canvas2D without losing state or throwing unhandled rejections.
  - Expose a deterministic recovery hook for unit and Playwright e2e tests (including simulated `WEBGL_lose_context`).

### 4. Complete Terminal Interaction Layer (`app/frontend/src/components/grid-terminal/`)

Build the composable `<GridTerminal>` React component and interaction controllers under `app/frontend/src/components/grid-terminal/`:

- **Safe Owner vs Observer Sizing & Handoff**:
  - Tracks authoritative `isOwner` and `ownerConnected` from `subscribed` and `ownershipChanged` events.
  - **Owner mode (`isOwner === true && !readOnly`)**: `ResizeObserver` measures container dimensions against glyph cell metrics `(cellWidthPx, cellHeightPx)`, clamps to `1..MaxGridCols` × `1..MaxGridRows`, and emits debounced `resize` only when `(cols, rows, cellWidthPx, cellHeightPx)` actually change. Keyboard, IME, paste, mouse, and focus inputs transmit normally.
  - **Observer / Read-Only mode (`isOwner === false || readOnly === true`)**: **Never** sends `resize` (preserving the owner's PTY geometry; scales or scrolls cleanly to display the owner's grid) and **never** transmits `input*` frames to the relay. Displays a subtle non-intrusive status pill (`Observing · Read-only` with a `Take control` button when interactive takeover is permitted, which re-subscribes with `takeOwnership: true`). Stale incarnations are rejected client-side before send as defense-in-depth alongside server enforcement.

- **Keyboard Shortcuts & Input Encoding (`input-keyboard.ts`)**:
  - Respects HexoKit's global app keybinding registry (`keybindings.ts` / `Cmd+K` command palette / pane navigation chords) so app chords are not swallowed.
  - Supports macOS `Option as Meta` preference.
  - Encodes special keys and modified chords (`Enter`, `Tab`, `Backspace`, `Escape`, arrows, `Home`/`End`/`PageUp`/`PageDown`/`Insert`/`Delete`, `F1`–`F35`, `Ctrl+*`, `Alt+*`, `Shift+*`) via `inputKey` with exact `Modifiers` bitmask (`Shift=1, Alt=2, Ctrl=4, Super=8, Meta=16, CapsLock=32, NumLock=64`) and `Kind` (`press`/`repeat`/`release`, emitting `release` when `ModeKittyKeyboardActive` is set).
  - Emits unmodified printable text via `inputText`, respecting UTF-8 byte bounds (`MaxTextInputLen = 64 KiB`).
  - Supports local shortcuts when not consumed by terminal: Copy selection (`Cmd/Ctrl+C` when selection non-empty, or `Ctrl+Shift+C`), Paste (`Cmd/Ctrl+V` / `Ctrl+Shift+V`), Find (`Cmd/Ctrl+F` when terminal focused), Scrollback page up/down (`Shift+PageUp`/`Shift+PageDown`/`Shift+Home`/`Shift+End`).

- **IME Composition (`input-ime.ts`)**:
  - Hidden off-screen/cursor-anchored `<textarea>` (`aria-label` / `autocapitalize="off"` / `autocomplete="off"` / `spellcheck={false}`) positioned at the terminal cursor coordinates so OS IME candidate windows pop up directly beside the cursor.
  - Handles `compositionstart`, `compositionupdate` (renders live preedit underline preview overlay at the cursor), and `compositionend` (commits final UTF-8 string once via `inputText`). Suppresses duplicate `keydown` emission while `event.isComposing || keyCode === 229`.

- **Mouse Reporting & Focus Events (`input-mouse.ts`)**:
  - Translates pointer coordinates into clamped 0-based `(col, row)` cell coordinates.
  - When mouse reporting is active (`ModeMouseX10`, `ModeMouseButtonEvent`, `ModeMouseAnyEvent`, or `MouseModeChanged` tracking != `"off"`) and the user is NOT holding `Shift` (Shift forces local text selection):
    - Sends `inputMouse` for `press`, `release`, `move` (gated on button-held for `buttonEvent`, always for `anyEvent`), and wheel `scrollUp`/`scrollDown`/`scrollLeft`/`scrollRight` with `left`/`middle`/`right`/`none` button and modifier bits.
  - When mouse reporting is off (or Shift held): wheel events scroll the viewport through paged scrollback history; pointer drag performs local text selection.
  - When `ModeFocusReporting` (`1<<5`) is active (and stream is owner): emits `inputFocus(true)` on terminal focus and `inputFocus(false)` on blur, deduplicating redundant transitions.

- **Large Bracketed Paste**:
  - Intercepts `paste` events (and programmatic paste), encodes UTF-8 bytes, and transmits via `inputPaste` (which `hexomuxd` wraps in bracketed paste sequences when `ModeBracketedPaste` is active).
  - Handles payloads up to `MaxPasteLen` (`256 KiB`) seamlessly (using UTF-8 or base64 encoding as appropriate) and cleanly chunks or confirms pastes exceeding `256 KiB` (splitting at UTF-8 codepoint boundaries so multi-byte characters are never torn and the relay's 256 KiB limit is never violated).

- **Selection & Clipboard Consent**:
  - Supports character drag selection, double-click word selection, triple-click logical-line selection (following `RowFlagWrapped` across wrapped physical rows), and Shift+click selection extension, working across both live grid rows and loaded scrollback rows.
  - Copies selected text via `copyToClipboard` (`src/lib/clipboard.ts`), joining soft-wrapped rows without spurious newlines and trimming trailing empty cells.
  - **OSC 52 Clipboard Consent Gate (`clipboard-consent.ts`)**: When a `terminalEvent` of type `clipboardSet` arrives:
    - Validates target (`clipboard` allowed; ignores unsupported targets if configured) and enforces size bounds (`MaxPasteLen`).
    - Never silently overwrites the system clipboard by default: prompts the user with an inline non-blocking consent banner/bar on the terminal (`Terminal wants to copy N bytes to clipboard — [Allow once] [Always allow for this terminal] [Deny]`) with preview snippet and byte count.
    - Respects per-terminal session consent policy (`"ask" | "allow" | "deny"`), rejects stale/duplicate `eventSeq`, and writes to clipboard only upon explicit user gesture / granted consent.

- **OSC 8 Hyperlinks & Safe URL Handling**:
  - Cells carrying a non-zero `hyperlinkId` resolve their target URI through the terminal's `hyperlinkDefine` table (plus optional bare-URL detection on hover for plain URLs).
  - **Strict URL safety validation (`safe-url.ts`)**: Allows ONLY safe schemes (`http:`, `https:`, `mailto:`); strictly blocks `javascript:`, `data:`, `vbscript:`, `file:`, `blob:`, protocol-relative spoofs, and control characters — displaying a blocked/unsafe indicator or refusing activation when unsafe.
  - On hover: underlines all contiguous cells sharing the same `hyperlinkId` (or `idParam` group) and surfaces an adaptive hover card showing the full resolved URI (reusing HexoKit's `TerminalLinkCard` / `dispatchTerminalLink` pattern so plain click opens safely and `Cmd/Ctrl+click` opens externally with `noopener,noreferrer`).

- **OSC 9;4 Progress Integration**:
  - Maps `terminalEvent` `{ type: "progress", state, percent }` directly onto HexoKit's existing `TtyProgress` model (`src/lib/tty-progress.ts`: `hidden`/`normal`/`error`/`indeterminate`/`paused`) and exposes `onProgressChange?: (progress: TtyProgress) => void` + optional built-in slim 2px top progress bar.

- **`CAP_SCROLLBACK` Paged Scrollback + Find + Export (`scrollback-manager.ts`, `terminal-search.ts`)**:
  - Tracks `scrollbackLines` from snapshots/updates and lazily pages history via `scrollbackGet` (`offsetFromBottom`, `beforeLineId`, `fromLineId`, `limit <= 512`) into a bounded in-memory line cache keyed by `(historyEpoch, lineId)`.
  - Handles all scrollback flags cleanly: `HasMoreOlder`, `HistoryTruncated`, `AnchorEvicted` (gracefully re-anchoring when ring buffer trims), `AltScreenActive` (disabling scrollback viewport scroll while alt screen is active), and `historyEpoch` bumps (invalidating stale cached pages).
  - Viewport scroll offset pins to the user's reading position when scrolled up (staying anchored as new output arrives unless scrolled to bottom) and jumps back to live bottom on keypress or "Jump to bottom" button.
  - **Find-in-terminal**: Wires HexoKit's shared `FindBar` (`src/components/find-bar.tsx`) with case-sensitive and regex toggles, searching both live grid rows and paged scrollback (incrementally fetching older pages up to a bounded cap when requested), highlighting matches on the canvas, scrolling to the active match, and reporting `matchIndex / matchCount`.
  - **Export**: Exports full available scrollback + live grid (joining soft-wrapped lines, trimming trailing whitespace) to plain text (`.txt`) or fenced Markdown (`.md`) via `downloadBlobFile` (`src/lib/terminal-export.ts`).

- **Accessible Text Layer (`accessible-layer.tsx`)**:
  - Renders a lightweight, visually-transparent / screen-reader-accessible DOM text mirror (`role="log"` / `role="region"` with `aria-label`, per-row text nodes synchronized via rAF throttling with the visible viewport rows, plus an `aria-live="polite"` status announcer for terminal state changes, ownership transitions, bell/progress/consent notices).
  - Keeps DOM node count strictly bounded to the visible rows (`<= rows`, typically 24–60 nodes) so accessibility works without hurting 60fps performance at high stream counts.

### 5. Dev-Only Verification Harness Route, Test Infrastructure & `just demo`

- **Dev-only harness route (`/__grid-terminal`)**:
  - Registered only under `import.meta.env.DEV` in `app/frontend/src/router.tsx` (following the exact `/__controls` precedent — dead-code-eliminated in production builds, preserving Constitution §IV Minimal Surface Area).
  - Supports mounting 1 or multiple live `<GridTerminal>` panes side-by-side connected to `/ws/grid/terminals` with query/UI controls for `muxId`, `terminalId` switching per pane, `readOnly` / `takeOwnership` toggling, theme switching, backend selector (`auto` / `webgpu` / `webgl2` / `canvas2d`), simulated WebGL context loss, FindBar, Export, and live diagnostics readout.
- **E2E pinned `hexomuxd` wiring**:
  - Update `scripts/test-e2e.sh` (and `just setup` in `justfile`) to prepend `scripts/ensure-pinned-hexomux.sh` to `PATH` (unless `RK_TEST_STOCK_HEXOMUX=1`), matching `scripts/test-backend.sh` so Playwright e2e tests and `just demo` spawn real isolated `hexomuxd` daemons under the rig's `$XDG_STATE_HOME/hexokit/mux/<mux_id>/hexomux.sock` with zero manual setup and clean teardown.
- **Unit & Playwright E2E + Demo Coverage**:
  - **Vitest unit tests**: HMXP v1 binary decoder verified against all 8 golden `.hmx` fixtures (`app/backend/internal/hexomux/testdata/*.hmx`), `GridState` + `?2026` synchronized output + `eventSeq` dedup, `GridTerminalMux` reconnect/resync/priority/focus, `GlyphAtlas` & renderer backends (Canvas2D + mocked WebGL2/WebGPU + context-loss recovery), keyboard/IME/mouse/paste/selection encoders, clipboard consent gate, safe OSC 8 URL validator, OSC 9;4 progress reducer, scrollback paging + find + export, and accessible text layer.
  - **Playwright e2e tests (`app/frontend/tests/e2e/grid-terminal.spec.ts` + feature-inventory tests)**: Against a real isolated `hexomuxd` via `/ws/grid/terminals`, verifying:
    1. Rendering fidelity (truecolor RGB, ANSI 16/256, SGR styles, cursor shapes, wide CJK, color emoji/ZWJ graphemes, alternate screen, `?2026` synchronized output, theme switch).
    2. No duplicate ordered effects across resync/reconnect (bell, OSC 52 clipboard event, OSC 9;4 progress, hyperlink define).
    3. Safe clipboard consent (OSC 52 prompts instead of silent copy; Allow/Deny respected) & safe OSC 8 URL handling (`https:` opens safely; `javascript:`/`data:` blocked).
    4. Independent switching of multiple visible terminals (two+ live panes switching targets independently, owner vs observer sizing & input protection, explicit `Take control` handoff).
    5. Complete interaction inventory (keyboard shortcuts, IME composition, mouse reporting, focus events, large bracketed paste, selection + copy, `CAP_SCROLLBACK` paged scrollback + find + export, GPU context-loss recovery, accessible text layer).
    - Every `test()` carries the required JSDoc `Proves:` + `Steps:` intent comment (Constitution § Test Intent Comments) and runs well under the 5 min / 6 min wall-clock budget (Constitution § Fast Feedback).
  - **PR Evidence (`just demo grid-terminal-renderer`)**: Add `app/frontend/tests/demo/grid-terminal-renderer.demo.ts` exercising the live `hexomuxd`-backed renderer on desktop and mobile viewports via the throwaway rig.

## Affected Memory

- `hexokit/ui/grid-terminal`: (new) Architecture and contracts for the HMXP v1 TypeScript client (`GridTerminalMux`), binary grid/scrollback codec, shared WebGL2/WebGPU/Canvas2D glyph-atlas renderer, context-loss recovery, owner/observer sizing & takeover, interaction handlers (keyboard/IME/mouse/focus/paste/selection/clipboard-consent/OSC 8/OSC 9;4), paged scrollback/find/export, and accessible text layer.
- `hexokit/hexomux-relay`: (modify) Document pinned `hexomuxd` wiring in `scripts/test-e2e.sh` / `just setup` and note the frontend `/ws/grid/terminals` consumer contract.
- `hexokit/ui/routes-and-shell`: (modify) Document the dev-only `/__grid-terminal` harness route (registered only under `import.meta.env.DEV`, matching `/__controls`).

## Impact

- **New frontend modules**:
  - `app/frontend/src/lib/hexomux/` (`types.ts`, `codec.ts`, `grid-state.ts`, `grid-mux.ts`, `scrollback-manager.ts`, `terminal-search.ts`, `safe-url.ts`, `clipboard-consent.ts`, `renderer/{engine,glyph-atlas,palette,webgl2-backend,webgpu-backend,canvas2d-backend}.ts`, plus colocated `*.test.ts` files)
  - `app/frontend/src/components/grid-terminal/` (`grid-terminal.tsx`, `input-keyboard.ts`, `input-ime.ts`, `input-mouse.ts`, `selection.ts`, `accessible-layer.tsx`, `clipboard-consent-bar.tsx`, `grid-terminal-harness.tsx`, plus colocated `*.test.tsx` files)
- **Modified existing files (minimal, additive)**:
  - `app/frontend/src/router.tsx` (dev-only lazy `/__grid-terminal` route under `import.meta.env.DEV`)
  - `scripts/test-e2e.sh` & `justfile` (prepend `scripts/ensure-pinned-hexomux.sh` to `PATH` when `RK_TEST_STOCK_HEXOMUX != 1`)
- **Tests & Demo**:
  - `app/frontend/tests/e2e/grid-terminal.spec.ts` (and helper for spawning isolated `hexomuxd` under `$XDG_STATE_HOME/hexokit/mux/<mux_id>`)
  - `app/frontend/tests/demo/grid-terminal-renderer.demo.ts`
- **Explicit non-impact**:
  - Existing tmux `/ws/terminals` relay, `RelayMux`, `TerminalClient` (xterm.js), and `/$server/$window` routes remain completely untouched.
  - No new backend HTTP/WS routes or external runtime npm dependencies required (pure browser WebGPU / WebGL2 / Canvas2D + standard `DataView` / `TextDecoder`).

## Open Questions

- None blocking; all protocol details are frozen by `GR1a` (`app/backend/internal/hexomux/` + `app/backend/api/hexomux_ws.go`) and renderer architecture is locked by `GR-D2` (SHL-94).

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Use a single shared per-tab WebGL2/WebGPU glyph-atlas engine with automatic Canvas2D fallback (zero external WebGL libraries) | Explicitly decided in upstream SHL-94 (`GR-D2`: "Shared WebGL2/WebGPU glyph-atlas renderer (Canvas2D fallback)"); single shared GPU context prevents Chromium's 16-context eviction limit at 1–256 streams | S:95 R:80 A:95 D:95 |
| 2 | Certain | Consume the exact `/ws/grid/terminals` dual JSON + raw HMXP v1 binary framing shipped in SHL-97 (`GR1a`) without modifying legacy `/ws/terminals` or tmux routes | `app/backend/api/hexomux_ws.go` and `hexomux_ws_sched.go` define the frozen wire protocol on `grid`; coexistence with tmux routes is an explicit plan invariant | S:95 R:90 A:95 D:95 |
| 3 | Certain | Target base branch `grid` and leave existing `/$server/$window` routes untouched, exposing a `import.meta.env.DEV`-only `/__grid-terminal` harness route for Playwright e2e & `just demo` | Matches SHL-99 brief ("Branch target: `grid`"), Constitution §IV (Minimal Surface Area), and the established `/__controls` dev-only route precedent in `app/frontend/src/router.tsx` | S:90 R:90 A:95 D:90 |
| 4 | Confident | Default OSC 52 (`clipboardSet`) consent policy to explicit user confirmation (`"ask"`) with per-terminal `"Allow once"` / `"Always allow"` / `"Deny"` controls | Brief requires "clipboard consent" and "safe clipboard/URL handling"; fail-closed ask-first prevents silent clipboard hijacking while supporting ergonomic session opt-in | S:85 R:85 A:90 D:80 |
| 5 | Confident | Restrict OSC 8 hyperlink activation to `http:`, `https:`, and `mailto:` schemes, rejecting `javascript:`, `data:`, `file:`, `vbscript:`, and control characters | Standard browser terminal security posture matching brief's "safe clipboard/URL handling" requirement and HexoKit's existing `terminal-links.ts` link flow | S:90 R:90 A:95 D:90 |
| 6 | Confident | Cap synchronized output (`?2026` / `ModeSynchronizedOutput`) frame hold at 150 ms safety timeout before presenting staged updates | Standard terminal emulator convention (Ghostty/Kitty/WezTerm/Foot use ~100–200 ms) so well-behaved apps get atomic tear-free frames while a crashed app cannot permanently freeze the display | S:80 R:95 A:90 D:85 |
| 7 | Confident | Prepend `scripts/ensure-pinned-hexomux.sh` to `PATH` in `scripts/test-e2e.sh` and `just setup` (honoring `RK_TEST_STOCK_HEXOMUX=1`) so Playwright e2e and `just demo` spawn isolated `hexomuxd` instances under the rig's `$XDG_STATE_HOME/hexokit/mux/<mux_id>/` | Mirrors `scripts/test-backend.sh` and `scripts/ensure-pinned-tmux.sh`; Go backend's `StateDirResolver` already resolves `<XDG_STATE_HOME>/hexokit/mux/<mux_id>/hexomux.sock` with zero backend code changes | S:85 R:90 A:95 D:90 |
| 8 | Confident | Keep a single shared WebGL2 offscreen context transferring rendered pane frames onto per-pane display `<canvas>` elements (or WebGPU multi-canvas swapchains from one `GPUDevice`), falling back to direct Canvas2D per pane | WebGPU natively supports multiple canvas contexts on a single `GPUDevice`; WebGL2 natively supports one context per canvas, so drawing to a shared WebGL2 canvas and blitting via `drawImage` / `ImageBitmap` guarantees O(1) WebGL contexts across 256 panes | S:85 R:85 A:90 D:85 |
| 9 | Confident | Chunk pastes exceeding `MaxPasteLen` (`256 KiB`) at UTF-8 codepoint boundaries (or reject/split cleanly without tearing multi-byte runes) while passing pastes ≤ `256 KiB` as a single `inputPaste` frame | `hexomuxd` enforces `MaxPasteLen = 256 KiB` per `INPUT_PASTE` frame (`app/backend/internal/hexomux/types.go`); safe codepoint-boundary chunking guarantees large bracketed paste never fails with `LimitExceeded` or corrupts UTF-8 | S:80 R:85 A:90 D:80 |
| 10 | Confident | Reuse HexoKit's existing `FindBar`, `TtyProgress`, `ThemeContext`/`ThemePalette`, `copyToClipboard`, `downloadBlobFile`, and `TerminalLinkCard` primitives rather than duplicating UI chrome | Aligns with `fab/project/code-quality.md` ("Duplicating existing utilities") and guarantees consistent visual vocabulary across dark/light themes and desktop/mobile viewports | S:85 R:90 A:95 D:90 |

10 assumptions (3 certain, 7 confident, 0 tentative, 0 unresolved).
