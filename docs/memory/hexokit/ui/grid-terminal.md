---
type: memory
description: "Grid browser terminal renderer (<GridTerminal>): TypeScript HMXP v1 binary codec, GridTerminalState (?2026 sync output, resync, eventSeq dedup, bounded hyperlinks), GridTerminalMux (/ws/grid/terminals), shared WebGPU/WebGL2/Canvas2D glyph-atlas engine with context-loss recovery, owner/observer sizing and takeover, keyboard/IME/mouse/paste/selection, fail-closed OSC 52 consent and OSC 8 URL allowlist, OSC 9;4 progress, paged scrollback/find/export, and accessible text layer."
---
# HexoKit UI — Grid Browser Terminal Renderer

**Domain**: hexokit/ui

## Overview

`<GridTerminal>` (`app/frontend/src/components/grid-terminal/grid-terminal.tsx`) renders live `shllai/hexomux` (`hexomuxd`) terminal streams directly from frozen Wire Protocol v1 (`HMXP`) frames over `/ws/grid/terminals` ([api-and-sockets](/hexokit/api-and-sockets.md#grid-terminals-relay-wsgridterminals), [hexomux-relay](/hexokit/hexomux-relay.md)), sharing a single per-tab GPU/glyph-atlas rendering engine across arbitrary mounted panes while leaving HexoKit's existing tmux `/ws/terminals` relay, `RelayMux`, `TerminalClient`, and `/$server/$window` routes untouched (261227-s3gt-grid-browser-terminal-renderer).

## TypeScript HMXP v1 Codec & State (`src/lib/hexomux/`)

### Wire Codec & Envelope Demux (`types.ts`, `codec.ts`)

- **WebSocket binary envelopes (`decodeWsBinaryFrame`)**: Demuxes `[u32 BE streamId][u8 1][GRID_SNAPSHOT]`, `[u32 BE streamId][u8 2][GRID_UPDATE]`, and `[u32 BE streamId][u8 3][u32 BE reqId][SCROLLBACK_PAGE]`.
- **Strict HMXP v1 validation (`WireReader`, `Reassembler`, `decodeHmxpStream`)**: Enforces all v1 bounds (`MaxGridCols = 1024`, `MaxGridRows = 512`, `MaxGraphemeBytes = 64`, `MaxTitleLen = 512`, `MaxScrollbackPageRows = 512`), strict `0|1` booleans, fatal UTF-8 (`TextDecoder("utf-8", { fatal: true })`), unknown enum rejection, reserved-bit rejection (cell header bit 7, cell attrs bit 15, unknown row/scrollback flags), RLE column-sum equality, and zero trailing bytes. Decodes all 8 frozen golden `.hmx` binary fixtures in `app/backend/internal/hexomux/testdata/*.hmx`.

### Authoritative Grid Buffer & Event Dedup (`grid-state.ts`)

- **`GridTerminalState`**: Applies atomic `GRID_SNAPSHOT` frames and contiguous `GRID_UPDATE` deltas (`baseSeq === currentFrameSeq` and `frameSeq > baseSeq` with matching `incarnation` and dimensions). Any sequence gap or mismatch marks the stream out-of-sync, emits `onNeedResync(lastSeenSeq)`, and ignores subsequent deltas until a fresh `GRID_SNAPSHOT` arrives.
- **Synchronized output (`?2026`, `TerminalMode.SynchronizedOutput = 1<<11`)**: Buffers updates in working state (copy-on-write on `rowsData`) while `SynchronizedOutput` is set and commits the presented frame once cleared or after a bounded `150 ms` safety deadline (`SYNC_OUTPUT_SAFETY_TIMEOUT_MS`), preventing torn mid-frame output or wedged displays.
- **Ordered event deduplication & hyperlinks**: Tracks monotonic `lastEventSeq` per `(terminalId, incarnation)` (resetting only when `incarnation` advances), ignoring replayed `terminalEvent`s with `eventSeq <= lastEventSeq`. Maintains a bounded LRU hyperlink table (`MAX_HYPERLINK_ENTRIES = 4096`) per incarnation populated by `hyperlinkDefine` events.

### Multiplexed Transport Client (`grid-mux.ts`)

- **`GridTerminalMux` (`getGridTerminalMux()`)**: Owns a single `/ws/grid/terminals` WebSocket (`binaryType = "arraybuffer"`) per tab with monotonic non-zero `u32` `streamId` and `reqId` allocation across all client→server JSON ops (`subscribe`, `unsubscribe`, `resync`, `setPriority`, `focus`, `inputText`, `inputKey`, `inputPaste`, `inputRaw`, `inputMouse`, `inputFocus`, `resize`, `scrollbackGet`, `ping`).
- **Write gating**: `canWriteStream()` enforces `!closed && !readOnly && isOwner && incarnation > 0`, blocking input and resize frames client-side whenever a stream is read-only or demoted via `ownershipChanged`.
- **Lifecycle hygiene**: Exponential-backoff reconnect (`1s` → `30s`) re-subscribes active streams without escalating to `takeOwnership: true`; `30s` heartbeat / `60s` liveness timeout (`< 90s` server deadline) paired with `visibilitychange` priority throttling (`paused` when hidden, restored on `visible`) and `online`/`pageshow` wake probes; independent stream handles let panes switch target `terminalId`s without disturbing sibling streams.

## Shared GPU Glyph-Atlas Renderer (`src/lib/hexomux/renderer/`)

### Shared Engine & Context-Loss Recovery (`engine.ts`, `webgl2-backend.ts`, `webgpu-backend.ts`, `canvas2d-backend.ts`)

- **Reference-counted `GridRendererEngine`**: Shared per browser tab (`acquireGridRendererEngine` / `releaseGridRendererEngine`) with rAF-coalesced dirty-pane scheduling and diagnostics on `window.__rkGridRenderer`.
- **O(1) canvas architecture**: Every pane mounts a `"2d"` display `<canvas>`. `WebGPUBackend` renders onto a single shared offscreen WebGPU `<canvas>` (`GPUDevice`) and blits to each pane's `"2d"` canvas via `drawImage`; `WebGL2Backend` renders onto a single shared offscreen `WebGL2RenderingContext` and blits to each pane's `"2d"` canvas; `Canvas2DBackend` renders directly onto the pane's `"2d"` canvas. Keeping pane display canvases strictly `"2d"` prevents browser context-mode lock-in across `WebGPU` ↔ `WebGL2` ↔ `Canvas2D` transitions and limits WebGL contexts to 1 regardless of pane count.
- **Context-loss recovery**: `WebGL2Backend` caches the `WEBGL_lose_context` handle before loss (since `gl.getExtension` returns `null` while lost per the WebGL spec), falls back immediately to `Canvas2DBackend` on `webglcontextlost`, and rebuilds shaders/buffers/atlas texture on `webglcontextrestored`. `WebGPUBackend` handles `device.lost` by falling back cleanly to `WebGL2Backend` / `Canvas2DBackend`.

### Glyph Atlas, Palette & Cell Fidelity (`glyph-atlas.ts`, `palette.ts`, `gpu-instances.ts`)

- **DPR-aware `GlyphAtlas`**: Shelf-packed RGBA canvas texture (`1024×1024` initial, growing to `2048×2048`) keyed by `(text, bold, italic, wide)` with cache invalidation on `fontFamily`, `fontSizeCss`, or `devicePixelRatio` changes. Monochrome glyphs rasterize white for 24-bit RGB shader tinting; pictorial/ZWJ emoji clusters (`isColorEmojiText`) rasterize in full RGBA (`isColorGlyph = true`); `CellWidth.Wide` allocates two cells while `SpacerTail`/`SpacerHead` skip glyph draw. `PaneInstanceBuilder.build()` checks `atlas.atlasGeneration` after the cell loop and rebuilds once if mid-frame growth/compaction occurred.
- **`ResolvedPalette`**: Resolves `ThemePalette` (`ThemeContext`) + ANSI 0–15 + xterm 16–231 cube + 232–255 grayscale + 24-bit RGB, SGR `Bold`/`Faint`/`Italic`/`Inverse`/`Invisible`/`Blink` (paused under `prefers-reduced-motion`)/`Strikethrough`/`Overline`, all 5 underline variants (`Single`/`Double`/`Curly`/`Dotted`/`Dashed`) with independent `underlineColor`, `ModeReverseVideo`, selection/search highlights (via shared `blendRgb`), and all 4 cursor shapes (`block`, `underline`, `bar`, `hollowBlock`).

## Interaction, Safety & Scrollback (`src/components/grid-terminal/`)

- **Owner vs observer sizing & takeover**: Interactive owners (`isOwner && !readOnly`) emit debounced `ResizeObserver` `resize` ops and transmit inputs; observers (`!isOwner || readOnly`) send zero `resize` or `input*` frames and surface an inline `Observing · Read-only` pill with a `Take control` button (`takeOwnership: true`).
- **Keyboard & IME (`input-keyboard.ts`, `input-ime.ts`)**: Preserves global HexoKit chords (`shouldRefuseTerminalChord`, `isHostCycleChord`), supports macOS `Option as Meta`, emits Kitty `release` events when `ModeKittyKeyboardActive` is active, chunks pastes exceeding `256 KiB` at UTF-8 codepoint boundaries (`chunkPastePayloads`), and anchors a hidden `<textarea>` at cursor coordinates for `compositionstart`/`compositionupdate` preedit preview/`compositionend` single commit.
- **Mouse, focus & selection (`input-mouse.ts`, `selection.ts`)**: Forwards `inputMouse` when mouse tracking (`mouseTrackingFromModes` in `grid-state.ts`) is active unless `Shift` forces local selection; deduplicates `FocusTransitionTracker` transitions under `ModeFocusReporting`; supports character drag, double-click word, triple-click wrapped logical-line, and Shift-extend selection across live + scrollback rows, joining `RowFlag.Wrapped` lines via `copyToClipboard`.
- **OSC 52 clipboard consent (`clipboard-consent.ts`, `clipboard-consent-bar.tsx`)**: Fail-closed `"ask"` default gates inbound `clipboardSet` events behind an inline bar (`Allow once` / `Always allow` / `Deny`) displaying byte count and sanitized preview.
- **OSC 8 hyperlinks & OSC 9;4 progress (`safe-url.ts`)**: `validateSafeTerminalUrl` restricts activation strictly to `http:`, `https:`, and `mailto:` (blocking `javascript:`, `data:`, `file:`, `vbscript:`, control chars, and protocol-relative spoofs) before dispatching via `dispatchTerminalLink` / `TerminalLinkCard`; `progress` events drive HexoKit's `TtyProgress` reducer (`src/lib/tty-progress.ts`).
- **Paged scrollback, Find & Export (`scrollback-manager.ts`, `terminal-search.ts`)**: `ScrollbackManager` pages `CAP_SCROLLBACK` history via `scrollbackGet`, anchors `viewportOffset` as live output arrives, invalidates cached pages on `historyEpoch` changes, and handles `HasMoreOlder`/`HistoryTruncated`/`AnchorEvicted`/`AltScreenActive`. `loadAllForInspection` always fetches `offsetFromBottom: 0` before walking older pages with `beforeLineId`. Wires shared `FindBar` (case-sensitive & regex toggles, canvas highlights aligned across cache caps) and `.txt`/`.md` export via `downloadBlobFile`.
- **Accessible text layer (`accessible-layer.tsx`)**: Maintains a rAF-throttled semantic `role="log"` text mirror bounded to `<= rows` visible nodes plus an `aria-live="polite"` status announcer.

## Requirements

### Requirement: Single Shared GPU Context & Safe Fallback
`<GridTerminal>` panes in a tab SHALL share at most one GPU context/device (`WebGPU` → `WebGL2` → `Canvas2D`) over `"2d"` display canvases and recover from `webglcontextlost`/`device.lost` with zero blank frames or lost state.

#### Scenario: WebGL2 Context Loss & Restore
- **GIVEN** a live `<GridTerminal>` rendering via shared `WebGL2Backend`
- **WHEN** `webglcontextlost` fires and later `webglcontextrestored` fires via the cached `WEBGL_lose_context` extension
- **THEN** the engine immediately falls back to `Canvas2DBackend` on loss and restores `WebGL2Backend` cleanly without triggering a second context loss.

### Requirement: Safe Fail-Closed Clipboard & URL Handling
Inbound OSC 52 `clipboardSet` events SHALL require explicit user consent under the default `"ask"` policy, and OSC 8 hyperlinks SHALL permit only `http:`, `https:`, and `mailto:` schemes.

#### Scenario: Malicious OSC 8 & Unconsented OSC 52
- **GIVEN** an active terminal receiving an OSC 52 `clipboardSet` event and a `javascript:alert(1)` OSC 8 hyperlink
- **WHEN** the user has not granted clipboard consent or clicks the `javascript:` link
- **THEN** the system clipboard remains unmodified until explicit consent and the unsafe link is blocked without calling `window.open`.

## Design Decisions

### Single Shared GPU Context + Glyph Atlas Across All Mounted Panes
**Decision**: Use one reference-counted per-tab `GridRendererEngine` owning a single offscreen `GPUDevice` (WebGPU) or `WebGL2RenderingContext` blitting rendered pane frames onto each pane's `"2d"` display canvas with one shared shelf-packed `GlyphAtlas`, falling back to direct Canvas2D per pane.
**Why**: Chromium caps active WebGL contexts at ~16 per page and evicts older contexts; Grid targets 1–256 concurrent live terminals per tab. Keeping display canvases strictly `"2d"` avoids context-mode lock-in on backend promotion or `device.lost` fallback while holding GPU contexts at O(1).
**Rejected**: One WebGL2 context per mounted `<GridTerminal>` canvas (hits context eviction at scale) or swapping display canvases between `"webgpu"` and `"2d"` contexts (breaks fallback after lock-in).
*Introduced by*: 261227-s3gt-grid-browser-terminal-renderer

### Fail-Closed OSC 52 Consent Gate & Safe URL Scheme Allowlist
**Decision**: Gate every inbound `clipboardSet` (`OSC 52`) event behind an `"ask"` default with inline `Allow once` / `Always allow` / `Deny` controls, and restrict OSC 8 hyperlink activation strictly to `http:`, `https:`, and `mailto:`.
**Why**: Untrusted program output inside a multiplexed browser terminal must neither silently overwrite the user's clipboard nor execute script/file URIs on click.
**Rejected**: Silent automatic clipboard writes or unvalidated `window.open(uri)`.
*Introduced by*: 261227-s3gt-grid-browser-terminal-renderer

### Dev-Only `/__grid-terminal` Harness Route Matching `/__controls`
**Decision**: Mount the multi-pane verification & demo harness on `/__grid-terminal` gated strictly behind `import.meta.env.DEV` in `app/frontend/src/router.tsx`.
**Why**: Preserves Constitution §IV's fixed production route set (zero prod bundle footprint) while providing a real-`hexomuxd` verification and `just demo` target ahead of Grid shell integration.
**Rejected**: Adding a permanent production route prematurely or conditionally swapping out xterm.js inside `/$server/$window`.
*Introduced by*: 261227-s3gt-grid-browser-terminal-renderer
