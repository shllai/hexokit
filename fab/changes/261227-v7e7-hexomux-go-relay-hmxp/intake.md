# Intake: HexoKit Go Relay for hexomuxd (Wire Protocol v1 HMXP)

**Change**: 261227-v7e7-hexomux-go-relay-hmxp
**Created**: 2026-12-27

## Origin

Initiated from Linear Plan **The Grid Project (`a8be2eda5241`)**, issue **SHL-97** (`GR1a · HexoKit Go relay for hexomuxd (Wire Protocol v1 HMXP)`), targeting base branch `grid` in `shllai/hexokit`.

> Implement the authenticated Go client and multiplexed WebSocket relay in `shllai/hexokit` connecting directly to `shllai/hexomux` (`hexomuxd` Unix domain sockets over Wire Protocol v1 `HMXP`).
>
> **Scope:**
> - Go `internal/hexomux` client implementing `HMXP` v1 framing, capability negotiation, `terminal_id` + `incarnation` addressing, live `GRID_SNAPSHOT` / `GRID_UPDATE` streaming, safe single-owner input & owner-only resize, `CAP_SCROLLBACK` paging, and ordered terminal events.
> - Authenticated multiplexed WebSocket endpoint carrying multiple live terminal subscriptions per browser tab with bounded per-client queues, focused-stream priority, viewer accounting, and clean Go daemon restart survival without killing running `hexomuxd` terminals.
>
> **Acceptance:**
> - Go unit & integration tests against a real isolated `hexomuxd` binary verify cross-stream isolation, reconnect/resync, owner vs observer rejection, stale-incarnation safety, slow-client bounds, and Go daemon restart survival (≤5 min, 6 min wall timeout).
> - One PR to `shllai/hexokit` targeting `grid`.

**Direct Upstream Context (`SHL-93` · GR-D1):**
- Workspace hierarchy uses lazy-started per-workspace `hexomuxd` daemons addressed via opaque `mux_id`, living under `$XDG_STATE_HOME/hexokit/mux/<mux_id>/` (socket `hexomux.sock`), so the Go relay resolves and connects to `hexomuxd` sockets by `mux_id`.
- `shllai/hexomux` `v0.1.3` (frozen Wire Protocol v1 `HMXP`, `shllai/hexomux/docs/protocol-v1.md`) already ships all required P0/P1/P2 capabilities (`CAP_RESTORABLE_STATE`, `CAP_TERMINAL_METADATA`, `CAP_OWNERSHIP_TAKEOVER`, `CAP_LIFECYCLE_EVENTS`, plus `CAP_FRAGMENTATION`, `CAP_SCROLLBACK`, `CAP_EVENTS_*`, `CAP_KITTY_KEYBOARD`, `CAP_SYNCHRONIZED_OUTPUT`, `CAP_PRIORITY_SCHEDULING`).

## Why

HexoKit's existing terminal WebSocket relay (`/ws/terminals` in `app/backend/api/terminals_ws.go`) attaches to tmux panes by spawning a per-stream `tmux attach-session` child process over a Go-allocated `creack/pty` and streaming raw VT byte streams. That architecture incurs per-viewer PTY and process overhead, lacks native structured grid diffs, forces lowest-common-denominator `window-size` clamping across viewers, and cannot scale cleanly to 64–256 concurrent live terminal streams for The Grid Project.

`shllai/hexomux` (`hexomuxd`) replaces the tmux PTY attach path with a standalone Rust terminal multiplexer backed by `libghostty-vt`, serving structured cell grids, dirty-row updates, capability-gated scrollback paging, ordered one-shot terminal events, and strict single-owner input/resize enforcement over Wire Protocol v1 (`HMXP`) on same-user Unix domain sockets.

Implementing the Go `internal/hexomux` client and a dedicated authenticated multiplexed WebSocket relay (`/ws/grid/terminals`) establishes the backend transport foundation for Grid's browser renderer (`GR1b`) while leaving the existing tmux `/ws/terminals` path completely untouched for safe coexistence and rollback.

## What Changes

### 1. Go `internal/hexomux` Package — Frozen HMXP v1 Wire Codec & Framing

Create `app/backend/internal/hexomux/` implementing the frozen Wire Protocol v1 (`HMXP`) contract defined in `shllai/hexomux/docs/protocol-v1.md`:

- **Wire Framing & Bounds (`frame.go`, `wire.go`)**:
  - Fixed 20-byte little-endian header:
    `magic = "HMXP"` (4B), `version u16 = 1`, `opcode u16`, `flags u16`, `reserved u16 = 0`, `request_id u32`, `payload_len u32`.
  - Frame flags: `FlagFragmented (0x0001)`, `FlagFragmentFirst (0x0002)`, `FlagFragmentLast (0x0004)`. Unknown bits (`0xFFF8`) and non-zero `reserved` MUST be rejected.
  - Protocol constants: `FrameHeaderLen = 20`, `FragmentHeaderLen = 8`, `MinFramePayloadLen = 16 KiB`, `DefaultMaxFramePayloadLen = 256 KiB`, `MaxFramePayloadLen = 1 MiB`, `MaxReassembledMessageLen = 8 MiB`, `MaxFragmentCount = 64`, `MaxInflightFragmentStreams = 64`, `MaxGridCols = 1024`, `MaxGridRows = 512`, `MaxGraphemeBytes = 64`, `MaxTextInputLen = 64 KiB`, `MaxPasteLen = 256 KiB`, `MaxScrollbackPageRows = 512`.
  - Fragmentation & reassembly (`Fragmenter` / `Reassembler`): 8-byte `FragmentHeader` (`stream_id u32`, `fragment_index u16`, `fragment_count u16`), supporting arbitrary interleaving of unfragmented frames and distinct `stream_id` streams while enforcing strict per-stream monotonicity, matching `opcode`/`request_id`/`fragment_count`, flag invariants, and memory/count ceilings.
  - Strict binary decoder (`Reader` / `Writer`): little-endian integers, strict 1-byte booleans (`0|1`), UTF-8 validated length-prefixed strings (`u16` / `u32`), optional presence flags, rejection of unknown enum tags, non-zero reserved bits, out-of-bounds lengths, and trailing unread bytes.

- **Capabilities, Types & Opcodes (`types.go`, `messages.go`, `grid.go`)**:
  - Typed closed-set enums with `Parse*` and `String()` (per `code-quality.md`): `Opcode`, `ErrorCode` (`1..=11`), `Priority` (`High=0, Normal=1, Low=2, Paused=3`), `TerminalStateKind` (`Running=0, Exited=1, Restorable=2`), `ScreenBuffer` (`Normal=0, Alternate=1`), `CursorShape` (`Block=0, Underline=1, Bar=2, HollowBlock=3`), `CellWidth` (`Normal=0, Wide=1, SpacerTail=2, SpacerHead=3`), `ColorKind` (`Default=0, Indexed=1, RGB=2`), `SignalKind`, `WaitStatus`, `KeyCode`, `KeyEventKind`, `ClipboardTarget`, `ProgressState`, `MouseTrackingMode`, `MouseEventKind`, `MouseButton`, `ScrollbackAnchorKind`, `TerminalEventKind`, `LifecycleEventKind`.
  - Capability bitmask (`Capabilities uint64`) covering all v1 bits `1<<0` through `1<<14`:
    `CapFragmentation`, `CapScrollback`, `CapEventsMouse`, `CapEventsFocus`, `CapEventsHyperlinks`, `CapEventsClipboard`, `CapEventsBell`, `CapEventsProgress`, `CapKittyKeyboard`, `CapSynchronizedOutput`, `CapPriorityScheduling`, `CapRestorableState`, `CapTerminalMetadata`, `CapOwnershipTakeover`, `CapLifecycleEvents`.
  - Full encode/decode support for all v1 message groups:
    - **Session & Control (`0x0001..=0x0006`)**: `Hello`, `Welcome`, `Ping`, `Pong`, `Ok`, `Error` (`WireError` implementing Go `error` with `Code`, `TerminalRef`, `Message`).
    - **Terminal Lifecycle (`0x0101..=0x010B`)**: `TerminalCreate`/`Response`, `TerminalList`/`Response`, `TerminalClose`, `TerminalRespawn`/`Response`, `TerminalSignal`, `TerminalWait`/`Response`, `TerminalStateChanged`.
    - **Subscriptions & Priority (`0x0201..=0x0205`)**: `Subscribe`/`Response` (`SubscribeFlags`: `RequestInitialSnapshot=0x1`, `IncludeEvents=0x2`, `ReadOnly=0x4`, `TakeOwnership=0x8`), `Unsubscribe`, `Resync`, `SetPriority`.
    - **Grid Frames (`0x0301..=0x0302`)**: `GridSnapshot` and `GridUpdate` including `CursorState`, `TerminalModes` bitmask, and full `GridRow` RLE + style-reuse + `Color` + `wire_attrs` + optional `underline_color`/`hyperlink_id` + ASCII/Unicode/grapheme cell codec (verifying sum of repeats == `cols`).
    - **Interactive Input & Resize (`0x0401..=0x0405`)**: `InputText`, `InputKey`, `InputPaste`, `InputRaw`, `Resize`.
    - **Scrollback History (`0x0501..=0x0502`, `CAP_SCROLLBACK`)**: `ScrollbackGet` (`OffsetFromBottom`, `BeforeLineId`, `FromLineId`) and `ScrollbackPage` (`ScrollbackPageFlags`, `history_epoch`, `earliest_line_id`, `first_line_id`, `rows`).
    - **Ordered Terminal Events & UI Inputs (`0x0601..=0x0603`)**: `TerminalEventFrame` (`event_seq` + all 7 `TerminalEvent` variants including `OwnershipChanged { owner_connected, is_owner }`), `InputMouse`, `InputFocus`.
    - **Metadata (`0x0701..=0x0703`, `CAP_TERMINAL_METADATA`)**: `TerminalDescribe`/`Response`, `TerminalSetLabels`.
    - **Global Lifecycle Push (`0x0801..=0x0803`, `CAP_LIFECYCLE_EVENTS`)**: `SubscribeLifecycle`, `UnsubscribeLifecycle`, `LifecycleEventFrame` (all 6 variants).

### 2. Go `internal/hexomux` Stateful Client, Socket Resolution & Viewer Topology

- **Unix Domain Socket Client (`client.go`)**:
  - `Dial(ctx, socketPath, DialOptions)` connects via `net.Dialer.DialContext("unix", socketPath)` (honoring context timeout, verifying same-user Unix socket access), performs unfragmented `HELLO` → `WELCOME` negotiation, records `NegotiatedCapabilities`, `MaxFramePayloadLen`, `MaxPasteLen`, and `ServerInstanceID`, and starts dedicated read/write loops.
  - Concurrent RPC correlation via monotonic `request_id` (`uint32`, skipping `0` reserved for push frames), automatically fragmenting outbound requests larger than `MaxFramePayloadLen` when `CAP_FRAGMENTATION` is negotiated.
  - Typed Go methods covering lifecycle (`CreateTerminal`, `ListTerminals`, `CloseTerminal`, `RespawnTerminal`, `SignalTerminal`, `WaitTerminal`, `DescribeTerminal`, `SetLabels`), streaming (`Subscribe`, `Unsubscribe`, `Resync`, `SetPriority`), interactive I/O (`InputText`, `InputKey`, `InputPaste`, `InputRaw`, `InputMouse`, `InputFocus`, `Resize`), scrollback (`GetScrollback`), and health (`Ping`).
  - Push dispatch hooks/callbacks for `GridSnapshot` (both decoded struct AND raw reassembled HMXP payload bytes for zero-reencode relay forwarding), `GridUpdate`, `TerminalEventFrame`, `TerminalStateChanged`, `LifecycleEventFrame`, and disconnect notification.
  - `Close()` closes the Unix socket cleanly and unblocks all pending RPCs without terminating any `hexomuxd` terminals (guaranteeing Go daemon restart survival).

- **`mux_id` Validation & Socket Resolution (`resolver.go`)**:
  - `ValidateMuxID(id string) error`: strict allowlist (`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`, rejecting `/`, `\`, `..`, NUL, control chars — Constitution §I).
  - `SocketResolver` interface (`SocketPath(muxID string) (string, error)`): default `StateDirResolver` maps `mux_id` → `<apphome.StateDir()>/mux/<mux_id>/hexomux.sock` (aligning with SHL-93); tests inject a temp-dir resolver for isolated `hexomuxd` instances.

- **Per-`(wsClient, mux_id)` Connection Model**:
  - Each WebSocket relay client maintains at most one lazy-opened `hexomux.Client` Unix socket connection per `mux_id` it subscribes to (closed automatically when the last subscription for that `mux_id` ends or the WebSocket disconnects).
  - Because `hexomuxd` enforces interactive ownership per Unix socket connection, two browser tabs (two WebSocket clients) automatically hold distinct `hexomuxd` connections — letting `hexomuxd` authoritatively enforce single-owner input, owner-only resize, `ErrorCode::ReadOnly` rejection for observers, `SubscribeFlags::TAKE_OWNERSHIP` handoff, `OwnershipChanged` push events, and per-viewer `SET_PRIORITY`/`max_fps` pacing with zero duplicate ownership state in Go and zero viewer PTYs.
  - A browser tab viewing N terminals inside one workspace (`mux_id`) multiplexes all N subscriptions over a single Unix socket to `hexomuxd` and a single WebSocket to the browser.

### 3. Authenticated Multiplexed WebSocket Relay Endpoint (`app/backend/api/hexomux_ws.go`)

Register `GET /ws/grid/terminals` in `app/backend/api/router.go` using the shared `upgrader` (`checkSharedWSOrigin` — Fetch-Metadata-first same-origin policy, matching `/ws/terminals` and `/ws/state`), resolving display peer identity once at upgrade (`s.resolvePeerName(r)` and `clientkind.TerminalDevice(r.UserAgent())`), with `ReadLimit = 4 MiB` and inbound liveness deadline `hexomuxLivenessTimeout = 90s` (var for fast unit tests).

- **Multiplexed WebSocket Wire Contract**:
  - **JSON Text Frames (Control, Input & Ordered Events)**:
    - Client → Server:
      - `{"op":"subscribe","id":1,"muxId":"ws_01","terminalId":1001,"incarnation":1,"priority":"high","maxFps":60,"readOnly":false,"takeOwnership":false,"includeEvents":true}` (`incarnation`, `priority`, `maxFps`, `readOnly`, `takeOwnership`, `includeEvents` optional with safe defaults)
      - `{"op":"unsubscribe","id":1}`
      - `{"op":"resync","id":1,"lastSeenSeq":42}`
      - `{"op":"setPriority","id":1,"priority":"normal","maxFps":30}`
      - `{"op":"focus","id":1}` (sets this stream as the connection's focused priority lane in the Go scheduler; `id: 0` clears focus)
      - `{"op":"inputText","id":1,"incarnation":1,"text":"ls\n"}`
      - `{"op":"inputKey","id":1,"incarnation":1,"key":"Enter","modifiers":0,"kind":"press"}`
      - `{"op":"inputPaste","id":1,"incarnation":1,"data":"..."}` (UTF-8 string or base64 for arbitrary bytes via `encoding:"base64"`)
      - `{"op":"inputRaw","id":1,"incarnation":1,"dataBase64":"..."}`
      - `{"op":"inputMouse","id":1,"incarnation":1,"kind":"press","button":"left","col":10,"row":5,"modifiers":0}`
      - `{"op":"inputFocus","id":1,"incarnation":1,"focused":true}`
      - `{"op":"resize","id":1,"incarnation":1,"cols":120,"rows":40,"cellWidthPx":0,"cellHeightPx":0}`
      - `{"op":"scrollbackGet","id":1,"reqId":7,"incarnation":1,"anchor":{"kind":"offsetFromBottom","offset":0},"limit":100}`
      - `{"op":"ping","ts":1735290000}`
    - Server → Client:
      - `{"op":"subscribed","id":1,"muxId":"ws_01","terminalId":1001,"incarnation":1,"priority":"high","effectiveMaxFps":60,"isOwner":true}`
      - `{"op":"unsubscribed","id":1,"code":1000,"reason":"closed"}`
      - `{"op":"error","id":1,"reqId":7,"code":"ReadOnly","message":"..."}` (stream/op errors NEVER tear down the multiplexed WebSocket)
      - `{"op":"stateChanged","id":1,"terminalId":1001,"incarnation":1,"state":"exited","exitCode":0,"signal":null}`
      - `{"op":"terminalEvent","id":1,"terminalId":1001,"incarnation":1,"eventSeq":3,"event":{"type":"ownershipChanged","ownerConnected":true,"isOwner":false}}` (covers all 7 `TerminalEvent` variants)
      - `{"op":"pong","ts":1735290000}`
  - **Binary Frames (Native HMXP v1 Grid & Scrollback Payloads — Zero Double-Encoding)**:
    - `GRID_SNAPSHOT` (`kind = 1`): `[u32 BE streamId][u8 1][raw HMXP v1 GRID_SNAPSHOT payload]`
    - `GRID_UPDATE` (`kind = 2`): `[u32 BE streamId][u8 2][raw HMXP v1 GRID_UPDATE payload]`
    - `SCROLLBACK_PAGE` (`kind = 3`): `[u32 BE streamId][u8 3][u32 BE reqId][raw HMXP v1 SCROLLBACK_PAGE payload]`

- **Stale-Incarnation & Ownership Enforcement**:
  - Every `input*`, `resize`, and `scrollbackGet` op MUST carry `incarnation`. The relay validates the stream exists and passes `(terminalId, incarnation)` verbatim to `hexomuxd`, which authoritatively rejects stale incarnations (`IncarnationMismatch`) and non-owner input/resize (`ReadOnly`). If the relay already observed a newer incarnation on that stream or an explicit `readOnly` subscription, it fails closed immediately with `IncarnationMismatch`/`ReadOnly` without sending bytes to `hexomuxd`.

- **Bounded Queues, Focused-Stream Priority & Slow-Client Safety**:
  - Single writer goroutine per WebSocket connection (`writeWait = 10s`).
  - Strict scheduling order:
    1. Bounded control & ordered-event queue (depth 256) — carries `subscribed`, `unsubscribed`, `error`, `stateChanged`, `terminalEvent`, `pong`, and `SCROLLBACK_PAGE` frames. Never drops ordered one-shot events; if the queue saturates, the slow WebSocket is closed cleanly.
    2. Focused stream's visual grid queue (`GRID_SNAPSHOT`/`GRID_UPDATE`).
    3. Fair round-robin across remaining subscribed streams' visual grid queues.
  - Per-stream visual queue depth is bounded (8 frames) with a per-connection total queued byte ceiling (8 MiB, configurable via options for tests).
  - When a slow client's per-stream visual queue fills or the connection byte ceiling is reached on a `GRID_UPDATE`: the relay drops superseded visual `GRID_UPDATE` frames for that stream, sets `needsResync = true`, and triggers a coalesced `RESYNC` (`GRID_SNAPSHOT`) from `hexomuxd` once queue headroom returns — guaranteeing bounded memory, zero head-of-line blocking for sibling clients, and gap-free visual recovery.
  - When a `GRID_UPDATE` arrives with `base_seq != lastEnqueuedSeq` (gap), the relay automatically requests `RESYNC` from `hexomuxd`.

- **Viewer Accounting (`HexomuxViewerRegistry`)**:
  - Ephemeral in-memory registry on `Server` tracking active `/ws/grid/terminals` viewers keyed by `(mux_id, terminal_id)`: `{ClientID, MuxID, TerminalID, Incarnation, IsOwner, Priority, Device, Peer, ConnectedAt, LastActiveAt}`.
  - Updated on `subscribe`, `unsubscribe`, `OwnershipChanged` push events (updating `IsOwner`), and WebSocket disconnect (guaranteed cleanup via `defer`).
  - Exposes read-only snapshot methods (`ViewersFor(muxID, terminalID)`, `AllViewers()`) for inspection/tests and upcoming Grid state-socket integration.

### 4. Pinned `hexomuxd` Binary Management for Hermetic Integration Tests

Mirror `configs/tmux/pinned-version.env` + `scripts/ensure-pinned-tmux.sh`:
- Add `configs/hexomux/pinned-version.env` pinning `HEXOMUX_VERSION=0.1.3` with the 4 SHA256 digests from `shllai/hexomux` `v0.1.3/checksums.txt`.
- Add `scripts/ensure-pinned-hexomux.sh` (fail-closed SHA256 verification, version check `hexomuxd version v0.1.3`, cached under `${XDG_CACHE_HOME:-$HOME/.cache}/hexokit/hexomux/<ver>/bin`).
- Update `scripts/test-backend.sh` and `scripts/test-backend-race.sh` to prepend the cached pinned `hexomux` bin dir to `PATH` (with `RK_TEST_STOCK_HEXOMUX=1` opt-out), so `just test-backend`, `just test-backend-race`, and CI run real isolated `hexomuxd` integration tests without requiring Rust or Zig toolchains.

### 5. Verification Suite (Unit + Real Isolated `hexomuxd` Integration Tests)

All tests live in `app/backend/internal/hexomux/*_test.go` and `app/backend/api/hexomux_ws_test.go` and run via `just test-backend` / `just test-backend-race` well within the 5 min target (6 min wall limit):
- Wire codec unit tests: framing bounds, header/reserved-bit/enum rejection, fragmentation & interleaved reassembly, all message types round-trip, `GridRow` RLE/style/wide-CJK/grapheme/RGB/hyperlink encoding, golden `.hmx` fixture decoding.
- Real isolated `hexomuxd` integration tests (spawning private `hexomuxd --state-dir <t.TempDir()> --shards 2 --no-manifest` per test with `exec.CommandContext` + `t.Cleanup`):
  1. **Cross-stream isolation**: multiple terminals multiplexed over one WebSocket (and across two `hexomuxd` daemons); input/output isolation; focused stream echo stays responsive while a sibling floods output.
  2. **Reconnect & resync**: WebSocket disconnect/reconnect and explicit `RESYNC` deliver fresh atomic `GRID_SNAPSHOT` with matching grid content and zero replay of prior one-shot `TERMINAL_EVENT`s.
  3. **Owner vs observer rejection & takeover**: first viewer owns input & resize; second viewer is observer whose `input*` and `resize` return `ReadOnly` error while receiving live updates and owner-triggered resize snapshots; `takeOwnership: true` flips ownership and emits `OwnershipChanged` to both viewers.
  4. **Stale-incarnation safety**: after `TERMINAL_RESPAWN` increments `incarnation`, `input*`/`resize`/`scrollbackGet` with the stale incarnation return `IncarnationMismatch` and inject zero bytes into the new process.
  5. **Scrollback paging & ordered terminal events**: `CAP_SCROLLBACK` paging across all anchor kinds (`OffsetFromBottom`, `BeforeLineId`, `FromLineId`) and ordered `TERMINAL_EVENT` delivery (`Bell`, `ClipboardSet`, `Progress`, `HyperlinkDefine`) with monotonic `event_seq`.
  6. **Slow-client bounds**: a stalled WebSocket reader stays bounded in memory, triggers visual coalescing/resync or clean timeout disconnect, leaks zero goroutines/connections, and never stalls a healthy sibling viewer.
  7. **Go daemon restart survival**: shutting down and instantiating a brand-new Go `api.Server` while `hexomuxd` continues running leaves PTY processes alive; reconnecting through the new Go server reattaches to the same `(terminal_id, incarnation)`, streams live grids, accepts input, and rebuilds viewer accounting cleanly.

## Affected Memory

- `hexokit/api-and-sockets`: (modify) Document `/ws/grid/terminals` multiplexed HMXP v1 WebSocket relay, Origin/auth gate, dual JSON+binary framing, slow-client bounds, and viewer accounting.
- `hexokit/hexomux-relay`: (new) Document `internal/hexomux` HMXP v1 Go client, `mux_id` socket resolution, per-viewer Unix socket topology, pinned `hexomuxd` test binary management, and Go daemon restart survival invariants.
- `hexokit/architecture/backend-packages`: (modify) Add `internal/hexomux` package entry.

## Impact

- **New Go package**: `app/backend/internal/hexomux/` (HMXP v1 codec, framing/fragmentation, Unix socket client, `mux_id` resolver, tests + golden fixtures).
- **Backend API**: `app/backend/api/hexomux_ws.go`, `app/backend/api/hexomux_ws_test.go`, and wiring in `app/backend/api/router.go` (`Server` options for `hexomux.SocketResolver` + `HexomuxViewerRegistry`, `GET /ws/grid/terminals` route).
- **Test tooling / scripts**: `configs/hexomux/pinned-version.env`, `scripts/ensure-pinned-hexomux.sh`, and PATH wiring in `scripts/test-backend.sh` and `scripts/test-backend-race.sh`.
- **Untouched surfaces**: Legacy tmux `/ws/terminals`, `/ws/state`, frontend SPA, Electron shell, and CLI commands remain untouched (no UI changes, no PR video evidence required; Go unit + real `hexomuxd` integration tests verify everything).
- **Dependencies**: Pure Go stdlib + existing `github.com/gorilla/websocket` and `github.com/go-chi/chi/v5` (zero new Go module dependencies).

## Open Questions

None. All protocol contracts (`HMXP` v1 in `shllai/hexomux` `v0.1.3`), workspace topology (`mux_id` from `SHL-93`), security policies (HexoKit Constitution §I/§II + `checkSharedWSOrigin`), and acceptance tests are fully specified.

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Certain | Implement frozen HMXP v1 wire protocol (`shllai/hexomux/docs/protocol-v1.md`, `v0.1.3`, capabilities `1<<0..1<<14`) over same-user Unix domain sockets | Frozen contract explicitly specified in SHL-97 scope and verified against `shllai/hexomux` `v0.1.3` | S:95 R:85 A:95 D:95 |
| 2 | Certain | Register dedicated `/ws/grid/terminals` route using shared `checkSharedWSOrigin` + `resolvePeerName`, leaving existing tmux `/ws/terminals` untouched | Matches HexoKit's existing authenticated WebSocket security gate while enabling incremental Grid development on `grid` with zero tmux regression | S:90 R:95 A:95 D:90 |
| 3 | Confident | Maintain one lazy `hexomux.Client` Unix socket per `(wsClient, mux_id)` for streaming subscriptions | `hexomuxd` enforces single interactive owner per Unix socket connection; per-viewer sockets let `hexomuxd` authoritatively enforce `ReadOnly`, `TAKE_OWNERSHIP`, `OwnershipChanged`, and per-viewer pacing with zero duplicate state and zero viewer PTYs, while still multiplexing all N streams of a browser tab on one workspace over 1 socket | S:80 R:70 A:90 D:75 |
| 4 | Confident | Use JSON text frames for control/input/events and binary frames `[u32 BE streamId][u8 kind][HMXP v1 payload]` for `GRID_SNAPSHOT`, `GRID_UPDATE`, and `[u32 BE streamId][u8 kind][u32 BE reqId][HMXP v1 payload]` for `SCROLLBACK_PAGE` | Mirrors `/ws/terminals` dual-frame pattern, eliminates JSON cell-grid bloat in Go, and lets GR1b's frontend decoder consume raw frozen HMXP v1 binary payloads directly | S:70 R:75 A:85 D:75 |
| 5 | Certain | Pin `shllai/hexomux` `v0.1.3` via `configs/hexomux/pinned-version.env` and `scripts/ensure-pinned-hexomux.sh` (mirroring `ensure-pinned-tmux.sh`) and wire into `scripts/test-backend*.sh` | Enables real isolated `hexomuxd` integration tests in `just test-backend` and CI with fail-closed SHA256 verification and zero Rust/Zig build dependency | S:75 R:90 A:95 D:85 |
| 6 | Certain | Resolve `mux_id` sockets to `<apphome.StateDir()>/mux/<mux_id>/hexomux.sock` behind an injectable `SocketResolver` interface with strict `ValidateMuxID` allowlist | Matches SHL-93 storage topology (`$XDG_STATE_HOME/hexokit/mux/<mux_id>/`), satisfies Constitution §I path validation, and enables isolated temp-dir tests | S:90 R:85 A:95 D:90 |
| 7 | Confident | Bound visual queues (8 frames/stream, 8 MiB/connection) by coalescing/dropping superseded `GRID_UPDATE`s + triggering `RESYNC`, while preserving ordered `TERMINAL_EVENT`s in a separate bounded control queue (closing stalled peers on overflow or write/liveness timeout) | Guarantees bounded memory and zero head-of-line blocking under slow readers while strictly preserving HMXP's separation of coalesced visual state vs ordered one-shot events | S:75 R:80 A:85 D:75 |
| 8 | Certain | No upfront `shllai/hexomux` changes required (`v0.1.3` already ships all P0/P1/P2 capabilities); if any `hexomuxd` limitation is discovered during apply, propose a sub-issue via `xk plan propose a8be2eda5241 --parent SHL-97` rather than hacking around it | Verified `shllai/hexomux` `v0.1.3` release against SHL-93 and SHL-97 requirements; conforms to Completion & Handoff Rule | S:85 R:80 A:90 D:85 |

8 assumptions (5 certain, 3 confident, 0 tentative, 0 unresolved).
