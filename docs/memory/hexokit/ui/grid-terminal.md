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

- **`GridTerminal` imperative frame pipeline (`src/components/grid-terminal/grid-terminal.tsx`)**: Holds presented frames exclusively in `gridStateRef` and schedules repaints directly through `GridRendererEngine.requestRender(paneId)` without per-frame React `setState` reconciliation. `scrollOffset` state updates only when numeric offset changes (`scrollOffsetRef` guard), hidden IME `<textarea>` anchor coordinates update imperatively on `textareaRef.current.style` when focused, and FindBar live search refresh runs throttled (`150 ms`) only while `findOpen && findQuery` is active (`261228-vuei-grid-terminal-perf-webview-teardown`).
- **Dynamic priority & focus updates**: `priority` and `maxFps` prop updates apply to active streams via `GridStreamHandle.setPriority(...)`, and `focused` transitions apply via `handle.focus()`, without unsubscribing or re-subscribing the HMXP stream. Unfocused `normal`/`paused` Grid splits suppress the `Observing · Read-only` pill unless `readOnly` is active or `priority === "high"` without ownership (`261228-vuei-grid-terminal-perf-webview-teardown`).

## Shared GPU Glyph-Atlas Renderer (`src/lib/hexomux/renderer/`)

- **Reference-counted `GridRendererEngine`**: Shared per browser tab (`acquireGridRendererEngine` / `releaseGridRendererEngine`) with rAF-coalesced dirty-pane scheduling and diagnostics on `window.__rkGridRenderer`.
- **O(1) canvas architecture**: Every pane mounts a `"2d"` display `<canvas>`. `WebGPUBackend` renders onto a single shared offscreen WebGPU `<canvas>` (`GPUDevice`) and blits to each pane's `"2d"` canvas via `drawImage`; `WebGL2Backend` renders onto a single shared offscreen `WebGL2RenderingContext` and blits to each pane's `"2d"` canvas; `Canvas2DBackend` renders directly onto the pane's `"2d"` canvas. Keeping pane display canvases strictly `"2d"` prevents browser context-mode lock-in across `WebGPU` ↔ `WebGL2` ↔ `Canvas2D` transitions and limits WebGL contexts to 1 regardless of pane count.
- **Software-GL detection & `auto` Canvas2D routing (`webgl2-backend.ts`, `webgpu-backend.ts`, `engine.ts`)**: `detectSoftwareWebGLRenderer` inspects `WEBGL_debug_renderer_info` (`UNMASKED_RENDERER_WEBGL` / `UNMASKED_VENDOR_WEBGL`) and `gl.RENDERER` / `gl.VENDOR` for software rasterizers (`SwiftShader`, `llvmpipe`, `softpipe`, `Software`, `Basic Render Driver`, `Mesa OffScreen`, `Microsoft Basic Render`), and `WebGPUBackend.create()` checks `adapter.isFallbackAdapter`. Under `preferredBackend === "auto"`, `GridRendererEngine` skips software WebGL2 (explicitly calling `WEBGL_lose_context.loseContext()` and zeroing probe canvas dimensions so `webglContextCount === 0` with zero offscreen `drawImage` `ReadPixels` stalls) and software WebGPU fallback adapters, selecting `Canvas2DBackend` directly. Explicit `preferredBackend="webgl2"` or `"webgpu"` overrides still select their requested GPU backend (`261228-vuei-grid-terminal-perf-webview-teardown`).
- **`Canvas2DBackend` fast path (`canvas2d-backend.ts`)**: Skips default-styled empty cells, caches CSS color strings up to `MAX_COLOR_CSS_CACHE = 4096`, aligns monospace runs via cached `ctx.letterSpacing`, batches contiguous printable ASCII runs into single `ctx.fillText` calls without per-cell `save/clip/restore`, and resets `letterSpacing` to `"0px"` before non-ASCII, wide, or emoji glyphs (`261228-vuei-grid-terminal-perf-webview-teardown`).
- **Context-loss recovery**: `WebGL2Backend` caches the `WEBGL_lose_context` handle before loss (since `gl.getExtension` returns `null` while lost per the WebGL spec), falls back immediately to `Canvas2DBackend` on `webglcontextlost`, and rebuilds shaders/buffers/atlas texture on `webglcontextrestored`; `dispose()` releases GL buffers/programs/textures, triggers `loseContext()`, and zeroes canvas dimensions. `WebGPUBackend` handles `device.lost` by falling back cleanly to `WebGL2Backend` / `Canvas2DBackend`.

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
- **Accessible text layer (`accessible-layer.tsx`)**: Maintains a semantic `role="log"` text mirror bounded to `<= maxVisibleRows` visible nodes plus an `aria-live="polite"` status announcer via pull-based imperative sync (`getSnapshot` + `AccessibleTextLayerHandle.scheduleSync`/`flush`). Coalesces rapid live frame bursts with a `>= 250 ms` trailing debounce (`ACCESSIBLE_SYNC_INTERVAL_MS = 250`), skips `setLines` when computed row strings match the prior rendered lines (`linesEqual`), and flushes promptly on initial snapshot, terminal focus, and scrollback offset changes while preserving declarative `rows` prop compatibility (`261228-vuei-grid-terminal-perf-webview-teardown`).

## Grid Terminal Surface Chrome (`GridTerminalSurface`)

`GridTerminalSurface` (`app/frontend/src/components/grid/surfaces/grid-terminal-surface.tsx`) wraps `<GridTerminal>` on `/workspace` with HexoKit's shared terminal chrome primitives:

- **Live stream capture & active terminal registry (`surfaces/grid-active-terminal.ts`)**: Passes a `Proxy`-based delegating `GridTerminalMux` to `<GridTerminal mux={...} />` that captures the owner `GridStreamHandle` returned by `subscribe(...)` without modifying `grid-terminal.tsx` or `grid-mux.ts`. When `focused && activeInStack && term.state === "live"`, registers `{ surfaceId, muxId, terminalId, title, canWrite, sendText, sendKey, sendPaste, sendRaw, focusTerminal }` in `grid-active-terminal.ts` (consumed by both docked `ComposeStrip` and `GridMobileStackBar`), clearing on unmount or focus/liveness loss.
- **Docked `ComposeStrip` (`compose-strip.tsx`)**: Mounts `<ComposeStrip dockedInTile terminalAdapter={...} onEscapeToTerminal={focusTerminal} />` on live focused desktop surfaces (and on mobile when `composeStripEnabled` is true) with per-surface draft key `grid:${mux_id}:${terminal_id}`. `onSend(text, mode)` maps `"submit"` to `chunkPastePayloads` + `inputPaste` + `inputKey("Enter")`, `"enter"` to `inputKey("Enter")`, and `"insert"` (`Alt+Enter`) to `inputPaste` without Enter, rejecting when `!isOwner || readOnly || incarnation <= 0` so the unsent draft is preserved.
- **Utility bar (`TtyUsagePopover` & `TtyOverflowMenu`) and `FindBar`**: Renders a 28px top utility bar (`data-testid="grid-terminal-utility-bar"`) hosting `<TtyUsagePopover compact hasRightActions />` (projecting `ReconciledTerminal.agent` pipe-delimited or JSON `context_usage` into a `WindowInfo` measured by `ResizeObserver` on the surface container) and `<TtyOverflowMenu canFindAndExport canExportChat={false} />`. Controls `<GridTerminal>`'s `findOpen`/`onFindOpenChange`, opening `FindBar` from `TtyOverflowMenu`, `TERMINAL_FIND_OPEN_EVENT`, or the `terminal-find` chord when `focused && activeInStack`.
- **Hyperlink hover & single-open routing**: Preserves `<GridTerminal>`'s container-clamped `<TerminalLinkCard>` (`app/frontend/src/components/terminal-link-card.tsx` stops `onMouseMove` propagation so pointer travel onto the card does not clear hover). Listens for `TERMINAL_LINK_EVENT` (`rk:terminal-link`) while `focused && activeInStack` and calls `e.preventDefault()`: `mode === "external"` (`Cmd/Ctrl+click` or card external button) opens `detail.uri` once via `window.open(..., "_blank", "noopener,noreferrer")`; `mode === "internal"` routes same-origin canonical tab and app-route links in-app via TanStack Router (`navigate`), opens validated HTTP(S)/proxy URLs in a Grid webview surface (`onOpenWebviewLink` or `GridWorkspaceContext.addSurface`), and falls back to a single `window.open` only in isolated mounts (`261229-datl-grid-surface-keybindings-mobile-parity`).

## Requirements

### Requirement: Imperative Frame Painting & Software-GL Avoidance
`<GridTerminal>` SHALL paint incoming HMXP frames onto `<canvas>` through `GridRendererEngine`'s rAF loop with zero per-frame React `setState` reconciliation, coalesce `<AccessibleTextLayer>` live bursts with a `>= 250 ms` trailing debounce, update `priority`/`maxFps`/`focused` dynamically without re-subscribing, and skip software WebGL2/WebGPU fallback adapters under `preferredBackend="auto"`.

#### Scenario: Live Stream Burst & Software-GL Auto Fallback
- **GIVEN** mounted `<GridTerminal>` panes streaming live `GRID_UPDATE` frames under headless SwiftShader with `preferredBackend="auto"` and FindBar closed
- **WHEN** consecutive `GRID_UPDATE` frames arrive
- **THEN** `<GridTerminal>` incurs zero React re-renders, `<AccessibleTextLayer>` debounces DOM rebuilds to `>= 250 ms`, and `GridRendererEngine` selects `"canvas2d"` with `webglContextCount === 0` after disposing any software-GL probe context.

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

### Imperative Ref-Backed `<GridTerminal>` Frame Pipeline with Pull-Based `<AccessibleTextLayer>`
**Decision**: Store presented grid frames exclusively in `gridStateRef` (never React `useState`), trigger canvas repaints via `GridRendererEngine.requestRender(paneId)`, update IME `<textarea>` position via direct DOM `style` writes when focused, and drive `<AccessibleTextLayer>` via an imperative `scheduleSync` handle with a `250 ms` trailing debounce and shallow line-equality check.
**Why**: Eliminates 10–60 Hz React reconciliation and DOM tree rebuilds per pane, which saturated Chromium's main thread to ~98% at 4–16 active panes during `SHL-101`.
**Rejected**: Throttling `setPresented` in React state (still re-renders the entire `<GridTerminal>` component tree and children during active streams) or removing `<AccessibleTextLayer>` (breaks screen-reader accessibility and Playwright accessible text assertions).
*Introduced by*: 261228-vuei-grid-terminal-perf-webview-teardown

### Software-GL Avoidance Scoped to `preferredBackend="auto"`
**Decision**: Detect software WebGL2 rasterizers (`SwiftShader`, `llvmpipe`, `softpipe`, `Software`, `Basic Render Driver`, `Mesa OffScreen`, `Microsoft Basic Render`) via `WEBGL_debug_renderer_info` + `gl.RENDERER` and skip WebGL2 (explicitly calling `WEBGL_lose_context.loseContext()` and zeroing probe canvas dimensions) in `GridRendererEngine` when `preferredBackend === "auto"`, while honoring explicit `preferredBackend === "webgl2"`.
**Why**: Eliminates Chromium's `GPU stall due to ReadPixels` on offscreen WebGL2 → 2D `drawImage` blits on software GL environments without breaking hardware GPU rendering or explicit WebGL2 context-loss E2E/unit tests running in headless Chromium.
**Rejected**: Unconditionally banning WebGL2 on software GL even for explicit overrides (breaks headless WebGL context-loss testing) or removing the shared offscreen blit architecture (hits Chromium's ~16-context WebGL eviction limit on hardware GPUs).
*Introduced by*: 261228-vuei-grid-terminal-perf-webview-teardown

### Delegating `GridTerminalMux` Proxy for Stream Capture
**Decision**: Wrap `getGridTerminalMux()` in a `Proxy` inside `GridTerminalSurface` passed via `<GridTerminal mux={proxy} />` to capture the live owner `GridStreamHandle` returned by `subscribe(...)` and expose it through `grid-active-terminal.ts`.
**Why**: Keeps `grid-terminal.tsx` and `grid-mux.ts` untouched while giving docked `ComposeStrip` and `GridMobileStackBar` direct write access to the active owner HMXP stream without opening a duplicate observer subscription.
**Rejected**: Opening a second `mux.subscribe(...)` call from `GridTerminalSurface` — a second subscription on the same terminal is demoted to observer (`isOwner === false`), failing `canWriteStream()`.
*Introduced by*: 261229-datl-grid-surface-keybindings-mobile-parity
