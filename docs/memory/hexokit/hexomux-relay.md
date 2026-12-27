---
type: memory
description: "HexoMux Go relay client (`internal/hexomux`) implementing frozen HMXP v1 binary framing, fragmentation/reassembly, message & GridRow codecs, mux_id Unix socket resolution, per-(wsClient, mux_id) topology, Go daemon restart survival, and pinned hexomuxd test infrastructure."
---
# HexoMux Relay (HMXP v1)

**Domain**: hexokit

## Overview

`internal/hexomux` implements HexoKit's authenticated Go client for `shllai/hexomux` (`hexomuxd`) Unix domain sockets over frozen Wire Protocol v1 (`HMXP`). It pairs with the `/ws/grid/terminals` multiplexed WebSocket relay in [api-and-sockets](api-and-sockets.md#grid-terminals-relay-wsgridterminals) and the frontend HMXP v1 client and shared GPU renderer in [ui/grid-terminal](/hexokit/ui/grid-terminal.md), while leaving the existing tmux `/ws/terminals` path untouched (261227-v7e7-hexomux-go-relay-hmxp, 261227-s3gt-grid-browser-terminal-renderer).

## Wire Protocol v1 Codec & Client (`internal/hexomux`)

### Framing, Bounds, and Interleaved Fragmentation (`wire.go`, `frame.go`)

- **Fixed 20-byte little-endian header**: `magic = "HMXP"`, `version = 1`, `opcode u16`, `flags u16`, `reserved = 0`, `request_id u32`, `payload_len u32`.
- **Flags & strict rejection**: `FlagFragmented (0x0001)`, `FlagFragmentFirst (0x0002)`, `FlagFragmentLast (0x0004)`. Decoders reject wrong magic, unsupported versions, unknown flag bits (`0xFFF8`), `First`/`Last` flags without `FlagFragmented`, non-zero `reserved`, invalid booleans (anything outside `0|1`), invalid UTF-8, out-of-bounds lengths, unknown enum tags, and trailing unread payload bytes.
- **Protocol bounds**: `MinFramePayloadLen = 16 KiB`, `DefaultMaxFramePayloadLen = 256 KiB`, `MaxFramePayloadLen = 1 MiB`, `MaxReassembledMessageLen = 8 MiB`, `MaxFragmentCount = 64`, `MaxInflightFragmentStreams = 64`, `MaxGridCols = 1024`, `MaxGridRows = 512`, `MaxGraphemeBytes = 64`, `MaxTextInputLen = 64 KiB`, `MaxPasteLen = 256 KiB`, `MaxScrollbackPageRows = 512`.
- **Interleaved reassembly**: `FragmentPayload` splits oversized payloads using 8-byte `FragmentHeader` prefixes (`stream_id`, `fragment_index`, `fragment_count`). `Reassembler.Push` passes unfragmented frames (`PONG`, `GRID_UPDATE`) through immediately while maintaining independent per-`stream_id` reassembly buffers with strict index monotonicity and matching `opcode`/`request_id`/`fragment_count` checks.

### Complete v1 Types, Grid Codec & Messages (`types.go`, `grid.go`, `messages.go`)

- **Closed-set enums**: Every wire enum is a named Go type with constants, `Decode*`, `String()`, and `Parse*` functions (`Opcode`, `ErrorCode`, `Priority`, `TerminalStateKind`, `ScreenBuffer`, `CursorShape`, `CellWidth`, `ColorKind`, `CellContentKind`, `SignalKind`, `WaitStatusKind`, `KeyCodeKind`, `KeyEventKind`, `ClipboardTarget`, `ProgressState`, `MouseTrackingMode`, `MouseEventKind`, `MouseButtonKind`, `ScrollbackAnchorKind`, `TerminalEventKind`, `LifecycleEventKind`), keeping all switches `exhaustive`-clean.
- **Capabilities (`Capabilities uint64`)**: Covers bits `1<<0` through `1<<14` (`CapFragmentation`, `CapScrollback`, `CapEventsMouse`, `CapEventsFocus`, `CapEventsHyperlinks`, `CapEventsClipboard`, `CapEventsBell`, `CapEventsProgress`, `CapKittyKeyboard`, `CapSynchronizedOutput`, `CapPriorityScheduling`, `CapRestorableState`, `CapTerminalMetadata`, `CapOwnershipTakeover`, `CapLifecycleEvents`), grouped as `CapV1Base` and `CapAllV1`.
- **GridRow RLE + style reuse (`grid.go`)**: Encodes and decodes `RowFlags`, RLE repeat counts (`1..=65535`), `reuse_prev_style` / `default_style` bits, `Color` (`Default`/`Indexed`/`RGB`), `CellAttrs` (`wire_attrs` with optional `underline_color` and `hyperlink_id`, rejecting reserved bit 15), `CellWidth` (`Normal`/`Wide`/`SpacerTail`/`SpacerHead`), and `CellContent` (`Empty`/`ASCII`/`Rune`/`Grapheme`), validating that decoded cell repeats sum strictly to `cols`.
- **Full v1 opcode coverage (`0x0001..=0x0803`)**: Session/control (`Hello`, `Welcome`, `Ping`, `Pong`, `Ok`, `Error`/`*WireError`), terminal lifecycle (`TerminalCreate`, `TerminalList`, `TerminalClose`, `TerminalRespawn`, `TerminalSignal`, `TerminalWait`, `TerminalStateChanged`), subscriptions (`Subscribe`, `Unsubscribe`, `Resync`, `SetPriority`), grid frames (`GridSnapshot`, `GridUpdate`), interactive inputs/resize (`InputText`, `InputKey`, `InputPaste`, `InputRaw`, `Resize`), scrollback (`ScrollbackGet`, `ScrollbackPage`), ordered terminal events & UI inputs (`TerminalEvent` all 7 variants, `InputMouse`, `InputFocus`), metadata (`TerminalDescribe`, `TerminalSetLabels`), and global lifecycle push (`SubscribeLifecycle`, `UnsubscribeLifecycle`, `LifecycleEvent` all 6 variants).

### Stateful Unix Socket Client & `mux_id` Socket Resolution (`client.go`, `resolver.go`)

- **Handshake & concurrency**: `Dial(ctx, socketPath, opts)` connects over `AF_UNIX`, executes an unfragmented `HELLO` → `WELCOME` exchange under `ctx`, records `NegotiatedCapabilities`, `MaxFramePayloadLen`, `MaxPasteLen`, and `ServerInstanceID`, and runs a background read loop. Concurrent RPCs correlate via monotonic non-zero `request_id` (`0` reserved for push frames) and automatically fragment outbound requests above `MaxFramePayloadLen` when `CapFragmentation` is negotiated.
- **Push dispatch**: `OnGridSnapshot` and `OnGridUpdate` deliver both the decoded Go struct and the raw reassembled HMXP v1 payload bytes so `/ws/grid/terminals` forwards binary grid frames without re-encoding. `GetScrollback` similarly returns `(ScrollbackPageMsg, rawPayload, error)`. Server-initiated `PING` frames receive automatic `PONG` replies.
- **`mux_id` validation & resolution**: `ValidateMuxID(id)` enforces `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$` and rejects `..`, `/`, `\`, and NUL bytes before any filesystem or dial call (Constitution §I). `SocketResolver` defaults to `StateDirResolver` (`<apphome.StateDir()>/mux/<mux_id>/hexomux.sock`); `BaseDirResolver` supports isolated temp directories in tests.

## Per-`(wsClient, mux_id)` Topology & Daemon Restart Survival

- Each `/ws/grid/terminals` WebSocket connection lazily opens at most one `hexomux.Client` Unix socket per `mux_id` it subscribes to and closes it when that `mux_id`'s last subscription ends or the WebSocket disconnects.
- Because `hexomuxd` enforces interactive ownership (`ReadOnly`, `TAKE_OWNERSHIP`, `OwnershipChanged`) and per-subscriber `SET_PRIORITY`/`max_fps` pacing per Unix socket connection, separate browser tabs hold separate `hexomux.Client` sockets while multiplexing all streams on a workspace over one Unix socket per tab.
- **Daemon restart survival**: `(*Client).Close()` closes only the Go client's Unix domain socket and never issues `TERMINAL_CLOSE` or terminates `hexomuxd` processes. A restarted Go daemon reconnects to live `hexomuxd` sockets, reattaches browser clients to the same `(terminal_id, incarnation)` with fresh `GRID_SNAPSHOT`s, and rebuilds ephemeral viewer accounting in `HexomuxViewerRegistry`.

## Pinned `hexomuxd` Test Infrastructure

- `configs/hexomux/pinned-version.env` pins `HEXOMUX_VERSION=0.1.3` with SHA256 digests for `darwin/linux` × `amd64/arm64`.
- `scripts/ensure-pinned-hexomux.sh` mirrors `scripts/ensure-pinned-tmux.sh`: downloads, SHA256-verifies fail-closed, verifies `hexomuxd --version`, and caches binaries under `${XDG_CACHE_HOME:-$HOME/.cache}/hexokit/hexomux/<ver>/bin`.
- `scripts/test-backend.sh`, `scripts/test-backend-race.sh`, `scripts/test-e2e.sh` (including `just demo`), and `just setup` prepend the cached bin dir to `PATH` (unless `RK_TEST_STOCK_HEXOMUX=1`), enabling hermetic real-`hexomuxd` Go, Playwright E2E, and demo tests without Rust or Zig toolchains (261227-v7e7-hexomux-go-relay-hmxp, 261227-s3gt-grid-browser-terminal-renderer).
- Hermetic golden v1 binary fixtures (`app/backend/internal/hexomux/testdata/*.hmx` and `manifest.txt`) pin wire compatibility across all screen modes, truecolor attributes, wide CJK, emoji graphemes, interleaved fragmentation, ownership, and lifecycle streams.

## Requirements

### Requirement: HMXP v1 Framing, Bounds, and Reassembly
`internal/hexomux` SHALL enforce all HMXP v1 framing headers, bounds, and interleaved fragmentation invariants, rejecting malformed packets fail-closed.

#### Scenario: Interleaved Fragmented Streams
- **GIVEN** an oversized logical payload fragmented into chunks exceeding `max_frame_payload_len` and a second stream or unfragmented `PONG` interleaved mid-stream
- **WHEN** `Reassembler.Push` processes the frames
- **THEN** unfragmented frames deliver immediately and the fragmented message reassembles byte-identically upon `FlagFragmentLast`.

### Requirement: Validated `mux_id` Resolution & Daemon Restart Survival
`ValidateMuxID` SHALL reject path traversal and invalid characters before dialing, and closing or restarting the Go server SHALL leave `hexomuxd` terminals running.

#### Scenario: Go Server Restart
- **GIVEN** a running `hexomuxd` terminal attached through Go `api.Server` #1
- **WHEN** `Server` #1 shuts down and `Server` #2 starts against the same `SocketResolver`
- **THEN** the `hexomuxd` process keeps the same `terminal_id`, `incarnation`, and shell PID, and reconnecting clients receive a fresh `GRID_SNAPSHOT` and resume input.

## Design Decisions

### Per-`(wsClient, mux_id)` Unix Socket Topology
**Decision**: Open one lazy `hexomux.Client` Unix socket per `(wsClient, mux_id)` rather than sharing a single Go-to-`hexomuxd` socket across all browser tabs.
**Why**: `hexomuxd` enforces interactive ownership (`ReadOnly`, `TAKE_OWNERSHIP`, `OwnershipChanged`) and per-subscriber `SET_PRIORITY`/`max_fps` pacing per Unix socket connection. One socket per `(wsClient, mux_id)` lets `hexomuxd` remain the sole authority on ownership and pacing with zero viewer PTYs, zero duplicate ownership lock state in Go, and automatic ownership release on viewer disconnect, while a browser tab watching N terminals in a workspace still uses only 1 Unix socket.
**Rejected**: Multiplexing all browser tabs onto one shared `hexomuxd` socket per `mux_id` and reimplementing ownership arbitration in Go — that would duplicate protocol state, risk split-brain with CLI/external `hexomux` clients, and defeat `hexomuxd`'s per-connection pacing.
*Introduced by*: 261227-v7e7-hexomux-go-relay-hmxp

### Dual JSON + Raw HMXP v1 Binary WebSocket Framing
**Decision**: Carry control operations, input commands, errors, state transitions, and ordered `TERMINAL_EVENT`s as JSON text frames while carrying `GRID_SNAPSHOT`, `GRID_UPDATE`, and `SCROLLBACK_PAGE` as binary frames (`[u32 BE streamId][u8 kind][...raw HMXP v1 payload]`).
**Why**: Mirrors `/ws/terminals`'s proven dual-frame design, avoids allocating and JSON-marshaling thousands of terminal cells per frame in Go, and lets GR1b's browser/TypeScript decoder consume the exact frozen HMXP v1 binary payload format directly.
**Rejected**: Re-encoding grid rows as JSON — high CPU/GC overhead in Go and bandwidth bloat on high-rate redraws.
*Introduced by*: 261227-v7e7-hexomux-go-relay-hmxp
