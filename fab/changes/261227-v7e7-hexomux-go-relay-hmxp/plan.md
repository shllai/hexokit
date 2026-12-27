# Plan: HexoKit Go Relay for hexomuxd (Wire Protocol v1 HMXP)

**Change**: 261227-v7e7-hexomux-go-relay-hmxp
**Intake**: `intake.md`

## Requirements

### HexoMux Wire Protocol v1 (`internal/hexomux`)

#### R1: HMXP v1 Binary Framing, Bounds, and Interleaved Fragmentation
The `internal/hexomux` package SHALL implement Wire Protocol v1 (`HMXP`) framing with the fixed 20-byte little-endian header (`magic="HMXP"`, `version=1`, `opcode`, `flags`, `reserved=0`, `request_id`, `payload_len`), enforce all protocol bounds (`MIN_FRAME_PAYLOAD_LEN=16 KiB`, `DEFAULT_MAX_FRAME_PAYLOAD_LEN=256 KiB`, `MAX_FRAME_PAYLOAD_LEN=1 MiB`, `MAX_REASSEMBLED_MESSAGE_LEN=8 MiB`, `MAX_FRAGMENT_COUNT=64`, `MAX_INFLIGHT_FRAGMENT_STREAMS=64`), reject malformed frames (wrong magic, unsupported version, unknown flag bits `0xFFF8`, non-zero reserved field, invalid UTF-8, invalid boolean bytes, out-of-bounds lengths, trailing unread bytes), and support multi-frame fragmentation and interleaved stream reassembly.

- **GIVEN** an oversized logical payload exceeding the negotiated `max_frame_payload_len`
- **WHEN** the fragmenter splits it into chunks and an unfragmented high-priority frame (`PONG` or `GRID_UPDATE`) or another `stream_id` interleaves between fragments
- **THEN** the reassembler delivers each interleaved frame immediately and reassembles the fragmented logical message byte-identically when `FLAG_FRAGMENT_LAST` arrives
- **AND** any out-of-order fragment index, mismatched opcode/request_id/fragment_count, or exceeded stream/size bound returns a framing error.

#### R2: Complete HMXP v1 Message, GridRow, Scrollback, Event, and Metadata Codec
The `internal/hexomux` package SHALL provide strongly typed Go structs, closed-set enums with `Parse*` and `String()` (no bare strings for closed sets), capability bitmask constants (`1<<0` through `1<<14`), and strict encode/decode functions for all frozen v1 message groups (`0x0001..=0x0803`), including `GridRow` RLE + style reuse + `Color` (Default/Indexed/RGB) + `CellWidth` (`Normal`/`Wide`/`SpacerTail`/`SpacerHead`) + ASCII/Unicode/grapheme + `wire_attrs` + optional `underline_color` and `hyperlink_id` with exact row column-sum validation (`sum(repeat) == cols`).

- **GIVEN** raw binary HMXP v1 frames (including golden v1 wire streams covering normal/alt screens, truecolor RGB + colored curly underlines, wide CJK + spacer cells + soft wraps, multi-codepoint emoji graphemes, cursor shapes/modes, fragmented snapshots, all 7 `TerminalEvent` variants, `TerminalState::Restorable`, `TerminalDetails`, and all 6 `LifecycleEvent` variants)
- **WHEN** decoded and re-encoded by `internal/hexomux`
- **THEN** every field matches the frozen `shllai/hexomux/docs/protocol-v1.md` contract and round-trips losslessly
- **AND** unknown enum tags, invalid row column sums, or trailing payload bytes are rejected with explicit errors.

#### R3: Stateful Unix Socket Client and `mux_id` Socket Resolver
The `internal/hexomux` package SHALL provide a concurrent-safe `Client` dialing same-user `AF_UNIX` sockets with context timeouts, performing unfragmented `HELLO`/`WELCOME` negotiation, correlating concurrent RPCs via non-zero monotonic `request_id`, fragmenting outbound messages above `MaxFramePayloadLen` when `CAP_FRAGMENTATION` is negotiated, dispatching push frames (`GRID_SNAPSHOT`, `GRID_UPDATE`, `TERMINAL_EVENT`, `TERMINAL_STATE_CHANGED`, `LIFECYCLE_EVENT`) with both decoded structs and raw reassembled payload bytes, and closing cleanly without terminating any running `hexomuxd` terminals. Socket resolution SHALL validate `mux_id` against `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$` and resolve through an injectable `SocketResolver` defaulting to `<apphome.StateDir()>/mux/<mux_id>/hexomux.sock`.

- **GIVEN** a running `hexomuxd` socket and an invalid `mux_id` containing path traversal (`../foo`) or control characters
- **WHEN** `ValidateMuxID` / `SocketResolver.SocketPath` is called
- **THEN** resolution fails closed before any dial attempt
- **AND** for a valid `mux_id`, `Dial` negotiates v1 capabilities, correlates concurrent RPCs cleanly, and `Client.Close()` leaves all `hexomuxd` PTY processes running.

### Authenticated Multiplexed WebSocket Relay (`app/backend/api`)

#### R4: Authenticated `/ws/grid/terminals` Multiplexed WebSocket Endpoint
`Server` SHALL expose `GET /ws/grid/terminals` using the shared `checkSharedWSOrigin` upgrader, resolving peer display identity (`resolvePeerName`) and device class (`clientkind.TerminalDevice`) once at upgrade, enforcing a 4 MiB read limit and 90 s inbound liveness deadline, and leaving the existing tmux `/ws/terminals` endpoint completely untouched. One browser WebSocket connection SHALL multiplex multiple live terminal subscriptions across one or more `mux_id` daemons using one lazy `hexomux.Client` Unix socket per `(wsClient, mux_id)` (closed when that `mux_id`'s last subscription ends or the WebSocket closes), transmitting JSON control/input/event text frames and raw HMXP v1 binary frames (`[u32 BE streamId][u8 kind][payload]` for `GRID_SNAPSHOT=1` and `GRID_UPDATE=2`; `[u32 BE streamId][u8 3][u32 BE reqId][payload]` for `SCROLLBACK_PAGE=3`).

- **GIVEN** a cross-site WebSocket upgrade request (`Sec-Fetch-Site: cross-site` or mismatched `Origin`) to `/ws/grid/terminals`
- **WHEN** the server handles the upgrade
- **THEN** the connection is rejected before touching any `hexomuxd` socket
- **AND** for an authorized same-origin WebSocket subscribing to streams on two distinct `mux_id` daemons, all streams operate independently over the single WebSocket and stream-level errors emit JSON `error` frames without closing the socket.

#### R5: Single-Owner Input, Owner-Only Resize, Ownership Takeover, and Stale-Incarnation Safety
The relay SHALL require `incarnation` on every `input*`, `resize`, and `scrollbackGet` request, validate stream existence and known incarnation/read-only state, and delegate authoritative single-owner enforcement to `hexomuxd` via per-viewer Unix sockets. Non-owner/observer input and resize requests MUST return structured `ReadOnly` error frames while keeping the observer's live stream intact; `subscribe` with `takeOwnership: true` MUST transfer interactive ownership and deliver `OwnershipChanged` events; requests carrying a stale `incarnation` after respawn MUST return `IncarnationMismatch` without injecting bytes into the new process.

- **GIVEN** Viewer A subscribed as interactive owner and Viewer B subscribed as observer to the same terminal
- **WHEN** Viewer B sends `inputText` or `resize`
- **THEN** Viewer B receives an `error` frame with `code: "ReadOnly"` and zero bytes reach the PTY, while Viewer A's `resize` propagates an atomic `GRID_SNAPSHOT` to both viewers
- **WHEN** the terminal is respawned (incrementing `incarnation`) and a client sends `inputText` with the previous `incarnation`
- **THEN** the request fails with `code: "IncarnationMismatch"` and delivers zero bytes to the new incarnation.

#### R6: Capability-Gated Scrollback Paging and Ordered Terminal Events
The relay SHALL negotiate `CAP_SCROLLBACK` and all `CAP_EVENTS_*` + `CAP_OWNERSHIP_TAKEOVER` capabilities with `hexomuxd`, expose `scrollbackGet` (`offsetFromBottom`, `beforeLineId`, `fromLineId`) returning correlated binary `SCROLLBACK_PAGE` frames, and deliver ordered one-shot `TERMINAL_EVENT` frames (`Bell`, `ClipboardSet`, `Progress`, `HyperlinkDefine`, `FocusChanged`, `MouseModeChanged`, `OwnershipChanged`) with monotonic `event_seq` on the control channel without replaying prior one-shot events on `RESYNC` or reconnect.

- **GIVEN** a subscribed terminal with scrollback history and an application emitting `Bell` / `Progress` / `ClipboardSet` / `HyperlinkDefine` events
- **WHEN** the client requests `scrollbackGet` and subsequently issues `resync`
- **THEN** `scrollbackGet` returns accurate correlated `SCROLLBACK_PAGE` binary frames for the requested anchor, ordered `terminalEvent` frames arrive with strictly monotonic `eventSeq`, and `resync` emits a fresh `GRID_SNAPSHOT` without replaying prior one-shot events.

#### R7: Bounded Queues, Focused-Stream Priority, Slow-Client Bounds, and Viewer Accounting
Each `/ws/grid/terminals` connection SHALL run a single writer goroutine (`writeWait = 10s`) draining strict priority lanes: (1) bounded control & ordered-event queue (depth 256), (2) focused stream's bounded visual queue, and (3) fair round-robin across remaining streams' bounded visual queues (8 frames/stream, 8 MiB/connection byte cap). Under visual queue overflow on a slow client, the relay MUST drop superseded `GRID_UPDATE` frames for that slow stream and schedule a coalesced `RESYNC` once headroom returns (never dropping ordered `TERMINAL_EVENT`s silently and never blocking sibling WebSocket clients); control-queue saturation, write timeout, or liveness expiry MUST cleanly close only the stalled WebSocket and release its resources. An ephemeral in-memory `HexomuxViewerRegistry` on `Server` SHALL track live viewers per `(mux_id, terminal_id)` with `isOwner` synchronized across subscribe, unsubscribe, `OwnershipChanged`, and disconnect.

- **GIVEN** two WebSocket clients watching a flooding terminal — one stalled/unreading and one healthy — plus a focused interactive stream sharing the healthy client's socket
- **WHEN** the flooding terminal emits continuous high-rate output
- **THEN** the healthy client's focused stream stays responsive, the stalled client's queued memory remains bounded and eventually resyncs or disconnects cleanly without leaking goroutines or stalling the healthy client, and `HexomuxViewerRegistry` accurately reflects active owners and observers before and after disconnect.

#### R8: Clean Go Daemon Restart Survival
Shutting down or replacing the Go `api.Server` MUST close its client Unix sockets to `hexomuxd` without issuing `TERMINAL_CLOSE` or killing any `hexomuxd` process. A freshly instantiated Go `api.Server` MUST reconnect to the already-running `hexomuxd` sockets, reattach reconnecting WebSocket viewers to live `(terminal_id, incarnation)` terminals with fresh atomic `GRID_SNAPSHOT`s, accept new interactive input, and rebuild ephemeral viewer accounting cleanly.

- **GIVEN** a running isolated `hexomuxd` with an active shell terminal streaming through Go `Server` #1
- **WHEN** Go `Server` #1 shuts down and Go `Server` #2 starts against the same `SocketResolver`
- **THEN** the `hexomuxd` terminal process stays alive with the same `terminal_id`, `incarnation`, and shell PID, and a WebSocket client connected to `Server` #2 subscribes, receives a fresh `GRID_SNAPSHOT`, sends input, and observes output with rebuilt viewer accounting.

### Hermetic Test Infrastructure

#### R9: Pinned `hexomuxd` Test Binary & Fast-Feedback Real-Daemon Verification
HexoKit SHALL pin `shllai/hexomux` `v0.1.3` with SHA256 verification via `configs/hexomux/pinned-version.env` and `scripts/ensure-pinned-hexomux.sh` (mirroring `configs/tmux/pinned-version.env` and `scripts/ensure-pinned-tmux.sh`), wire the cached bin directory onto `PATH` in `scripts/test-backend.sh` and `scripts/test-backend-race.sh` (with `RK_TEST_STOCK_HEXOMUX=1` opt-out), and verify all unit and real isolated `hexomuxd` integration tests under `go test` and `-race` within Constitution § Fast Feedback limits (≤5 min target, 6 min wall timeout).

- **GIVEN** a clean checkout without Rust or Zig installed
- **WHEN** `just test-backend ./internal/hexomux/... ./api -run "TestHexomux|TestGridWS"` and `just test-backend-race ./internal/hexomux/... ./api -run "TestHexomux|TestGridWS"` run
- **THEN** `ensure-pinned-hexomux.sh` downloads, SHA256-verifies, and caches `hexomuxd v0.1.3`, all unit and real-`hexomuxd` integration tests pass with zero races or leaks, and total runtime stays well below 5 minutes.

### Design Decisions

#### Per-`(wsClient, mux_id)` Unix Socket Topology
**Decision**: Open one lazy `hexomux.Client` Unix socket per `(wsClient, mux_id)` rather than sharing a single Go-to-`hexomuxd` socket across all browser tabs.
**Why**: `hexomuxd` enforces interactive ownership (`ReadOnly`, `TAKE_OWNERSHIP`, `OwnershipChanged`) and per-subscriber `SET_PRIORITY`/`max_fps` pacing per Unix socket connection. One socket per `(wsClient, mux_id)` lets `hexomuxd` remain the sole authority on ownership and pacing with zero viewer PTYs, zero duplicate ownership lock state in Go, and automatic ownership release on viewer disconnect, while a browser tab watching N terminals in a workspace still uses only 1 Unix socket.
**Rejected**: Multiplexing all browser tabs onto one shared `hexomuxd` socket per `mux_id` and reimplementing ownership arbitration in Go — that would duplicate protocol state, risk split-brain with CLI/external `hexomux` clients, and defeat `hexomuxd`'s per-connection pacing.
*Introduced by*: 261227-v7e7-hexomux-go-relay-hmxp

#### Dual JSON + Raw HMXP v1 Binary WebSocket Framing
**Decision**: Carry control operations, input commands, errors, state transitions, and ordered `TERMINAL_EVENT`s as JSON text frames while carrying `GRID_SNAPSHOT`, `GRID_UPDATE`, and `SCROLLBACK_PAGE` as binary frames (`[u32 BE streamId][u8 kind][...raw HMXP v1 payload]`).
**Why**: Mirrors `/ws/terminals`'s proven dual-frame design, avoids allocating and JSON-marshaling thousands of terminal cells per frame in Go, and lets GR1b's browser/TypeScript decoder consume the exact frozen HMXP v1 binary payload format directly.
**Rejected**: Re-encoding grid rows as JSON — high CPU/GC overhead in Go and bandwidth bloat on high-rate redraws.
*Introduced by*: 261227-v7e7-hexomux-go-relay-hmxp

### Non-Goals

- Frontend browser renderer / TypeScript HMXP decoder (`GR1b`) — out of scope for SHL-97.
- Plain-file Grid workspace metadata store (`grid/workspaces/*.json`) or lazy `hexomuxd` process spawning/supervision in production daemon startup — separate Grid milestone; SHL-97 resolves sockets via `SocketResolver` and spawns isolated `hexomuxd` only inside tests.
- Modifying or retiring the existing tmux `/ws/terminals` relay — stays completely untouched.

## Tasks

### Phase 1: Setup

- [x] T001 [P] Add `configs/hexomux/pinned-version.env` (`HEXOMUX_VERSION=0.1.3` with all 4 platform SHA256 digests), add `scripts/ensure-pinned-hexomux.sh` (fail-closed SHA256 + `hexomuxd --version` verification + cache), and prepend the pinned hexomux bin dir to `PATH` in `scripts/test-backend.sh` and `scripts/test-backend-race.sh` (respecting `RK_TEST_STOCK_HEXOMUX=1`) <!-- R9 -->
- [x] T002 [P] Implement HMXP v1 binary reader/writer primitives, 20-byte frame header, protocol limits, `Fragmenter`, and interleaved `Reassembler` in `app/backend/internal/hexomux/wire.go` and `app/backend/internal/hexomux/frame.go` <!-- R1 --> <!-- rework: remove zero-call-sites (*Reassembler).Clear -->

### Phase 2: Core Implementation

- [x] T003 Implement all HMXP v1 closed-set enums (with `Parse*` and `String()`), capability bitmask constants (`1<<0..1<<14`), `GridRow` RLE/style/color/wide-CJK/grapheme/hyperlink codec, and encode/decode for all v1 opcodes (`0x0001..=0x0803`) in `app/backend/internal/hexomux/types.go`, `app/backend/internal/hexomux/grid.go`, and `app/backend/internal/hexomux/messages.go` <!-- R2 --> <!-- rework: remove zero-call-sites ParseGridFrameHeader, EncodeMessageFrames, DecodeCellContentKind -->
- [x] T004 Implement concurrent-safe `Client` over `AF_UNIX` (`Dial`, `HELLO`/`WELCOME` negotiation, `request_id` RPC correlation, outbound fragmentation, typed lifecycle/subscribe/input/resize/scrollback/metadata/ping methods, decoded + raw-payload push dispatch, and clean `Close()`) in `app/backend/internal/hexomux/client.go` <!-- R3 -->
- [x] T005 [P] Implement `ValidateMuxID` (`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`) and `SocketResolver` / `StateDirResolver` (`<apphome.StateDir()>/mux/<mux_id>/hexomux.sock`) in `app/backend/internal/hexomux/resolver.go` <!-- R3 -->
- [x] T006 Implement the `/ws/grid/terminals` WebSocket relay protocol, per-`(wsClient, mux_id)` lazy `hexomux.Client` pool, JSON control/input/event + raw HMXP v1 binary frame dispatch, stale-incarnation & read-only gating, ownership takeover, scrollback paging, and ordered terminal event forwarding in `app/backend/api/hexomux_ws.go` <!-- R4 --> <!-- rework: fix st.incarnation data race in handleResync; preserve reqId on validateStreamOp errors -->
- [x] T007 Implement the single-writer priority scheduler (control/events > focused stream > round-robin streams), bounded visual queues (8 frames/stream, 8 MiB/connection byte cap) with `GRID_UPDATE` coalesce + automatic `RESYNC` on overflow/seq-gap, slow-client disconnect cleanup, and ephemeral `HexomuxViewerRegistry` accounting in `app/backend/api/hexomux_ws_sched.go` and `app/backend/api/hexomux_viewers.go` <!-- R7 --> <!-- rework: remove zero-call-sites HexomuxViewerKey and write-only gridOutFrame.visualBytes; re-arm resyncPending on transient sendResync RPC error -->

### Phase 3: Integration & Edge Cases

- [x] T008 Wire `hexomux.SocketResolver`, `HexomuxViewerRegistry`, `Server` options/getters, and `GET /ws/grid/terminals` route into `app/backend/api/router.go` (leaving `/ws/terminals` untouched) <!-- R4 -->
- [x] T009 [P] Write comprehensive unit tests in `app/backend/internal/hexomux/codec_test.go` covering framing bounds, malformed input rejection, interleaved fragmentation/reassembly, all v1 message & `GridRow` round-trips, `ValidateMuxID`, and golden v1 `.hmx` wire stream decoding <!-- R1 -->
- [x] T010 Write real isolated `hexomuxd` integration tests in `app/backend/internal/hexomux/client_integration_test.go` verifying handshake/capabilities, terminal lifecycle, streaming, single-owner input & owner-only resize, `TAKE_OWNERSHIP`, stale-incarnation rejection, `CAP_SCROLLBACK` paging, ordered `TERMINAL_EVENT`s, and client disconnect survival <!-- R3 -->
- [x] T011 Write real isolated `hexomuxd` WebSocket relay integration tests in `app/backend/api/hexomux_ws_test.go` verifying Origin policy, cross-stream isolation & focused-stream priority, reconnect/resync, owner vs observer rejection & takeover, stale-incarnation safety, scrollback & ordered events, slow-client bounds, viewer accounting, and Go daemon restart survival <!-- R5 --> <!-- rework: add real-hexomuxd sibling-flood focused-stream responsiveness test (A-010); cover beforeLineId/fromLineId anchors + reqId error correlation; strengthen slow-client backpressure volume -->

### Phase 4: Polish

- [x] T012 Run `just lint`, `just test-backend ./internal/hexomux/... ./api`, and `just test-backend-race ./internal/hexomux/... ./api -run "TestHexomux|TestGridWS"` and verify all checks pass cleanly within Fast Feedback budgets <!-- R9 --> <!-- rework: re-verify lint + race tests after rework -->

## Execution Order

- T002 blocks T003; T003 blocks T004; T004 and T005 block T006–T008.
- T001 (pinned `hexomuxd` script) blocks running T010, T011, and T012.
- T009 (codec unit tests) can run as soon as T002, T003, and T005 are complete.

## Acceptance

### Functional Completeness

- [x] A-001 R1: `internal/hexomux` encodes/decodes 20-byte HMXP v1 frames, enforces all protocol payload/fragment/stream limits, and reassembles interleaved fragmented streams without blocking unfragmented frames
- [x] A-002 R2: `internal/hexomux` encodes/decodes all v1 message groups (`0x0001..=0x0803`), capabilities (`1<<0..1<<14`), `GridRow` RLE/style/wide-CJK/grapheme/RGB/hyperlink cells, and decodes v1 golden binary wire fixtures accurately
- [x] A-003 R3: `internal/hexomux.Client` dials Unix domain sockets with context timeouts, negotiates `HELLO`/`WELCOME`, correlates concurrent RPCs, dispatches decoded + raw push payloads, closes cleanly without killing terminals, and resolves `mux_id` sockets through `ValidateMuxID` + `SocketResolver`
- [x] A-004 R4: `GET /ws/grid/terminals` enforces `checkSharedWSOrigin`, multiplexes multiple terminal subscriptions across one or more `mux_id` daemons over JSON + raw HMXP v1 binary frames using one lazy Unix socket per `(wsClient, mux_id)`, and leaves `/ws/terminals` untouched
- [x] A-005 R5: Relay enforces `incarnation` addressing, rejects observer `input*`/`resize` with `ReadOnly` while keeping the observer live, supports `takeOwnership: true` with `OwnershipChanged`, and rejects stale incarnations after respawn with `IncarnationMismatch`
- [x] A-006 R6: Relay supports `CAP_SCROLLBACK` paging (`offsetFromBottom`, `beforeLineId`, `fromLineId`) with correlated binary `SCROLLBACK_PAGE` frames and forwards ordered one-shot `TERMINAL_EVENT` frames with monotonic `eventSeq` without replaying them on `RESYNC`
- [x] A-007 R7: Relay runs a single-writer priority scheduler (control/events > focused stream > round-robin streams) with bounded visual queues (8 frames/stream, 8 MiB/conn) that coalesce+`RESYNC` slow streams or close stalled clients without blocking siblings, and maintains accurate ephemeral `HexomuxViewerRegistry` accounting
- [x] A-008 R8: Stopping and restarting Go `api.Server` leaves running `hexomuxd` terminals alive and allows reconnecting WebSocket clients to reattach to the same `(terminal_id, incarnation)`, receive fresh snapshots, send input, and rebuild viewer accounting
- [x] A-009 R9: `configs/hexomux/pinned-version.env` + `scripts/ensure-pinned-hexomux.sh` download and SHA256-verify `hexomuxd v0.1.3` fail-closed, wired into `scripts/test-backend.sh` and `scripts/test-backend-race.sh`

### Scenario Coverage

- [x] A-010 R4: Real isolated `hexomuxd` integration test verifies cross-stream isolation across multiple terminals on one WebSocket and focused-stream responsiveness under sibling flood
- [x] A-011 R6: Real isolated `hexomuxd` integration test verifies reconnect/resync fresh snapshot recovery with zero one-shot event replay and `CAP_SCROLLBACK` paging across anchors
- [x] A-012 R5: Real isolated `hexomuxd` integration test verifies owner vs observer `ReadOnly` rejection, owner-only resize propagation, `TAKE_OWNERSHIP` handoff, and stale-incarnation `IncarnationMismatch` after respawn
- [x] A-013 R7: Real isolated `hexomuxd` integration test verifies slow-client memory bounds, healthy sibling non-blocking progress, clean disconnect teardown, and accurate `HexomuxViewerRegistry` updates
- [x] A-014 R8: Real isolated `hexomuxd` integration test verifies Go `api.Server` shutdown/restart survival against a continuously running `hexomuxd` terminal

### Edge Cases & Error Handling

- [x] A-015 R1: Unit tests verify strict rejection of bad magic, unsupported protocol version, unknown flags, non-zero reserved bytes, invalid booleans, invalid UTF-8, bad enum tags, column-sum mismatches, oversized payloads, and trailing unread bytes
- [x] A-016 R4: Stream-level errors (`TerminalNotFound`, `ReadOnly`, `IncarnationMismatch`, `TerminalExited`, invalid `muxId`) emit JSON `error` frames and never close the multiplexed WebSocket

### Security

- [x] A-017 R3: `ValidateMuxID` rejects path traversal (`..`, `/`, `\`), control bytes, and overlong IDs before any socket path construction or dial; all test `hexomuxd` subprocess spawns use `exec.CommandContext` with explicit argument slices and bounded timeouts (Constitution §I)
- [x] A-018 R4: `/ws/grid/terminals` enforces `checkSharedWSOrigin` rejecting cross-site browser upgrades and bounds inbound frame reads to 4 MiB

### Code Quality

- [x] A-019 Pattern consistency: New Go packages and handlers match HexoKit conventions (`api/terminals_ws.go`, `internal/apphome`, closed-set types with `Parse*`, `exhaustive`-clean `switch` statements)
- [x] A-020 No unnecessary duplication: Reuses `checkSharedWSOrigin`, `resolvePeerName`, `clientkind.TerminalDevice`, and `apphome.StateDir` rather than duplicating Origin/peer/path utilities
- [x] A-021 Lint & race clean: `just lint` and `just test-backend-race` pass on all touched packages within Constitution § Fast Feedback budgets (≤5 min target, 6 min wall limit)

## Notes

- Check items as you review: `- [x]`
- All acceptance items must pass before `/fab-continue` (hydrate)
- If an item is not applicable, mark checked and prefix with **N/A**: `- [x] A-NNN **N/A**: {reason}`

## Deletion Candidates

None — this change adds new functionality without making existing code redundant

## Assumptions

| # | Grade | Decision | Rationale | Scores |
|---|-------|----------|-----------|--------|
| 1 | Confident | Split relay scheduling and viewer accounting into dedicated files (`hexomux_ws.go`, `hexomux_ws_sched.go`, `hexomux_viewers.go`) alongside `api/terminals_ws.go` | Keeps functions focused and under anti-pattern size limits while mirroring `api/` package conventions | S:80 R:95 A:90 D:90 |
| 2 | Confident | Carry `SCROLLBACK_PAGE` binary responses with a 4-byte `reqId` prefix (`[u32 BE streamId][u8 3][u32 BE reqId][HMXP v1 payload]`) | Allows a browser tab to issue concurrent scrollback paging requests on the same stream and correlate each binary response deterministically | S:75 R:85 A:90 D:80 |
| 3 | Certain | Embed or commit deterministic HMXP v1 golden wire test vectors under `app/backend/internal/hexomux/testdata/` copied from `shllai/hexomux/fixtures/v1/*.hmx` | Makes codec golden-fixture verification hermetic inside `shllai/hexokit` CI without requiring a sibling `shllai/hexomux` checkout | S:85 R:95 A:95 D:90 |

3 assumptions (1 certain, 2 confident, 0 tentative).
