package hexomux

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultHandshakeTimeout = 5 * time.Second
	defaultWriteTimeout     = 5 * time.Second
)

// ErrClientClosed is returned when operations are attempted on a closed Client.
var ErrClientClosed = errors.New("hexomux: client closed")

// DialOptions configures a hexomuxd Unix socket client connection.
type DialOptions struct {
	// Capabilities requested in HELLO. If zero and AllowEmptyCapabilities is false,
	// defaults to CapAllV1.
	Capabilities           Capabilities
	AllowEmptyCapabilities bool
	// MaxFramePayloadLen requested in HELLO. Zero defaults to DefaultMaxFramePayloadLen.
	MaxFramePayloadLen uint32
	// ClientName sent in HELLO. Empty defaults to "hexokit".
	ClientName string
	// WriteTimeout bounds each socket write. Zero defaults to 5s.
	WriteTimeout time.Duration

	// Push callbacks invoked sequentially from the client's read goroutine.
	// Callbacks MUST NOT block indefinitely or call Client.Close synchronously.
	OnGridSnapshot         func(msg GridSnapshotMsg, rawPayload []byte)
	OnGridUpdate           func(msg GridUpdateMsg, rawPayload []byte)
	OnTerminalEvent        func(msg TerminalEventMsg)
	OnTerminalStateChanged func(msg TerminalStateChangedMsg)
	OnLifecycleEvent       func(msg LifecycleEventMsg)
	OnDisconnect           func(err error)
}

type rpcResult struct {
	msg        Message
	rawPayload []byte
	err        error
}

// Client is a concurrent-safe HMXP v1 client connected to a single hexomuxd Unix domain socket.
type Client struct {
	conn         net.Conn
	welcome      WelcomeMsg
	opts         DialOptions
	writeTimeout time.Duration

	writeMu      sync.Mutex
	nextReqID    atomic.Uint32
	nextStreamID atomic.Uint32

	pendingMu sync.Mutex
	pending   map[uint32]chan rpcResult

	closeOnce sync.Once
	closing   atomic.Bool
	done      chan struct{}
	discMu    sync.Mutex
	discErr   error
}

// Dial connects to socketPath over AF_UNIX, performs unfragmented HELLO/WELCOME
// negotiation honoring ctx, and starts the background read loop.
func Dial(ctx context.Context, socketPath string, opts DialOptions) (*Client, error) {
	if socketPath == "" {
		return nil, errors.New("hexomux: empty socket path")
	}
	caps := opts.Capabilities
	if caps == 0 && !opts.AllowEmptyCapabilities {
		caps = CapAllV1
	}
	maxPayload := opts.MaxFramePayloadLen
	if maxPayload == 0 {
		maxPayload = DefaultMaxFramePayloadLen
	}
	clientName := opts.ClientName
	if clientName == "" {
		clientName = "hexokit"
	}
	writeTimeout := opts.WriteTimeout
	if writeTimeout <= 0 {
		writeTimeout = defaultWriteTimeout
	}

	dialer := &net.Dialer{}
	conn, err := dialer.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("hexomux: dial %s: %w", socketPath, err)
	}

	// Bound the synchronous HELLO/WELCOME exchange by ctx or defaultHandshakeTimeout.
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		deadline = time.Now().Add(defaultHandshakeTimeout)
	}
	_ = conn.SetDeadline(deadline)

	hello := HelloMsg{
		ClientMinVersion:   ProtocolVersionV1,
		ClientMaxVersion:   ProtocolVersionV1,
		Capabilities:       caps,
		MaxFramePayloadLen: maxPayload,
		ClientName:         clientName,
	}
	helloPayload, err := hello.EncodePayload()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	helloFrame, err := NewUnfragmentedFrame(uint16(OpcodeHello), 1, helloPayload)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	helloBytes, err := helloFrame.EncodeToBytes()
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := conn.Write(helloBytes); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("hexomux: write HELLO: %w", err)
	}

	respFrame, err := ReadFrame(conn, MaxFramePayloadLen)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("hexomux: read WELCOME: %w", err)
	}
	if respFrame.Header.Flags.IsFragmented() {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: unexpected fragmented handshake response", ErrFragment)
	}
	op, err := DecodeOpcode(respFrame.Header.Opcode)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	respMsg, err := DecodeMessage(op, respFrame.Payload)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	switch m := respMsg.(type) {
	case WelcomeMsg:
		if respFrame.Header.RequestID != 1 {
			_ = conn.Close()
			return nil, fmt.Errorf("%w: WELCOME request_id %d != 1", ErrInvalidValue, respFrame.Header.RequestID)
		}
		if m.NegotiatedVersion != ProtocolVersionV1 {
			_ = conn.Close()
			return nil, fmt.Errorf("%w: negotiated version %d", ErrUnsupportedVersion, m.NegotiatedVersion)
		}
		_ = conn.SetDeadline(time.Time{})

		c := &Client{
			conn:         conn,
			welcome:      m,
			opts:         opts,
			writeTimeout: writeTimeout,
			pending:      make(map[uint32]chan rpcResult),
			done:         make(chan struct{}),
		}
		c.nextReqID.Store(1) // first RPC gets 2; 0 is reserved for push frames
		go c.readLoop()
		return c, nil
	case ErrorMsg:
		_ = conn.Close()
		return nil, m.ToWireError()
	default:
		_ = conn.Close()
		return nil, fmt.Errorf("%w: expected WELCOME, got %s", ErrInvalidValue, op)
	}
}

// Welcome returns the negotiated WELCOME message from handshake.
func (c *Client) Welcome() WelcomeMsg {
	return c.welcome
}

// NegotiatedCapabilities returns the intersection capabilities negotiated with hexomuxd.
func (c *Client) NegotiatedCapabilities() Capabilities {
	return c.welcome.NegotiatedCapabilities
}

// Done returns a channel closed when the client's read loop exits.
func (c *Client) Done() <-chan struct{} {
	return c.done
}

// DisconnectErr returns the error that terminated the read loop, if any.
func (c *Client) DisconnectErr() error {
	c.discMu.Lock()
	defer c.discMu.Unlock()
	return c.discErr
}

// Close closes the Unix socket cleanly without terminating any running hexomuxd terminals.
// It unblocks all pending RPCs and waits for the read loop to exit.
func (c *Client) Close() error {
	var closeErr error
	c.closeOnce.Do(func() {
		c.closing.Store(true)
		closeErr = c.conn.Close()
	})
	<-c.done
	return closeErr
}

func (c *Client) nextRequestID() uint32 {
	for {
		id := c.nextReqID.Add(1)
		if id != 0 {
			return id
		}
	}
}

func (c *Client) nextStreamIDVal() uint32 {
	return c.nextStreamID.Add(1)
}

func (c *Client) readLoop() {
	reasm := NewReassembler()
	var loopErr error
	defer func() {
		c.discMu.Lock()
		c.discErr = loopErr
		c.discMu.Unlock()

		c.failAllPending(loopErr)
		_ = c.conn.Close()
		close(c.done)
		if c.opts.OnDisconnect != nil && !c.closing.Load() {
			c.opts.OnDisconnect(loopErr)
		}
	}()

	maxFrame := c.welcome.MaxFramePayloadLen
	if maxFrame == 0 {
		maxFrame = MaxFramePayloadLen
	}
	for {
		frame, err := ReadFrame(c.conn, maxFrame)
		if err != nil {
			if c.closing.Load() || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				loopErr = ErrClientClosed
			} else {
				loopErr = err
			}
			return
		}
		rm, err := reasm.Push(frame)
		if err != nil {
			loopErr = err
			return
		}
		if rm == nil {
			continue
		}
		c.dispatchReassembled(rm)
	}
}

func (c *Client) dispatchReassembled(rm *ReassembledMessage) {
	op, err := DecodeOpcode(rm.Opcode)
	var decoded Message
	if err == nil {
		decoded, err = DecodeMessage(op, rm.Payload)
	}

	if rm.RequestID != 0 {
		c.pendingMu.Lock()
		ch, ok := c.pending[rm.RequestID]
		if ok {
			delete(c.pending, rm.RequestID)
		}
		c.pendingMu.Unlock()
		if ok {
			ch <- rpcResult{msg: decoded, rawPayload: rm.Payload, err: err}
			return
		}
		if err == nil {
			if ping, isPing := decoded.(PingMsg); isPing {
				go c.sendPong(rm.RequestID, ping)
			}
		}
		return
	}

	if err != nil {
		return
	}
	switch m := decoded.(type) {
	case GridSnapshotMsg:
		if c.opts.OnGridSnapshot != nil {
			c.opts.OnGridSnapshot(m, rm.Payload)
		}
	case GridUpdateMsg:
		if c.opts.OnGridUpdate != nil {
			c.opts.OnGridUpdate(m, rm.Payload)
		}
	case TerminalEventMsg:
		if c.opts.OnTerminalEvent != nil {
			c.opts.OnTerminalEvent(m)
		}
	case TerminalStateChangedMsg:
		if c.opts.OnTerminalStateChanged != nil {
			c.opts.OnTerminalStateChanged(m)
		}
	case LifecycleEventMsg:
		if c.opts.OnLifecycleEvent != nil {
			c.opts.OnLifecycleEvent(m)
		}
	case PingMsg:
		go c.sendPong(0, m)
	}
}

func (c *Client) sendPong(reqID uint32, ping PingMsg) {
	_ = c.writeMessage(context.Background(), reqID, PongMsg(ping))
}

func (c *Client) failAllPending(err error) {
	if err == nil {
		err = ErrClientClosed
	}
	c.pendingMu.Lock()
	pending := c.pending
	c.pending = make(map[uint32]chan rpcResult)
	c.pendingMu.Unlock()

	for _, ch := range pending {
		ch <- rpcResult{err: err}
	}
}

func (c *Client) writeMessage(ctx context.Context, reqID uint32, msg Message) error {
	payload, err := msg.EncodePayload()
	if err != nil {
		return err
	}
	maxPayload := c.welcome.MaxFramePayloadLen
	if maxPayload == 0 {
		maxPayload = DefaultMaxFramePayloadLen
	}
	if len(payload) > int(maxPayload) && !c.welcome.NegotiatedCapabilities.Contains(CapFragmentation) {
		return fmt.Errorf("%w: payload %d exceeds negotiated max_frame_payload_len %d without CapFragmentation", ErrFrameTooLarge, len(payload), maxPayload)
	}

	var streamID uint32
	if len(payload) > int(maxPayload) {
		streamID = c.nextStreamIDVal()
	}
	frames, err := FragmentPayload(uint16(msg.Opcode()), reqID, payload, maxPayload, streamID)
	if err != nil {
		return err
	}

	wireBufs := make([][]byte, len(frames))
	for i, f := range frames {
		b, err := f.EncodeToBytes()
		if err != nil {
			return err
		}
		wireBufs[i] = b
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closing.Load() {
		return ErrClientClosed
	}
	select {
	case <-c.done:
		return ErrClientClosed
	case <-ctx.Done():
		return ctx.Err()
	default:
	}

	deadline := time.Now().Add(c.writeTimeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = c.conn.SetWriteDeadline(deadline)
	defer func() { _ = c.conn.SetWriteDeadline(time.Time{}) }()

	for _, b := range wireBufs {
		if _, err := c.conn.Write(b); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) call(ctx context.Context, msg Message) (Message, []byte, error) {
	reqID := c.nextRequestID()
	ch := make(chan rpcResult, 1)

	c.pendingMu.Lock()
	select {
	case <-c.done:
		c.pendingMu.Unlock()
		return nil, nil, ErrClientClosed
	default:
	}
	c.pending[reqID] = ch
	c.pendingMu.Unlock()

	if err := c.writeMessage(ctx, reqID, msg); err != nil {
		c.pendingMu.Lock()
		delete(c.pending, reqID)
		c.pendingMu.Unlock()
		return nil, nil, err
	}

	select {
	case res := <-ch:
		if res.err != nil {
			return nil, nil, res.err
		}
		if errMsg, isErr := res.msg.(ErrorMsg); isErr {
			return nil, nil, errMsg.ToWireError()
		}
		return res.msg, res.rawPayload, nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, reqID)
		c.pendingMu.Unlock()
		return nil, nil, ctx.Err()
	case <-c.done:
		return nil, nil, ErrClientClosed
	}
}

func (c *Client) callOK(ctx context.Context, msg Message) error {
	resp, _, err := c.call(ctx, msg)
	if err != nil {
		return err
	}
	if _, ok := resp.(OkMsg); !ok {
		return fmt.Errorf("%w: expected OK, got %s", ErrInvalidValue, resp.Opcode())
	}
	return nil
}

// Ping sends a PING and waits for the matching PONG.
func (c *Client) Ping(ctx context.Context) (PongMsg, error) {
	now := uint64(time.Now().UnixMicro())
	resp, _, err := c.call(ctx, PingMsg{Nonce: now, TimestampUs: now})
	if err != nil {
		return PongMsg{}, err
	}
	pong, ok := resp.(PongMsg)
	if !ok {
		return PongMsg{}, fmt.Errorf("%w: expected PONG, got %s", ErrInvalidValue, resp.Opcode())
	}
	return pong, nil
}

// CreateTerminal creates a new PTY terminal on hexomuxd.
func (c *Client) CreateTerminal(ctx context.Context, req TerminalCreateMsg) (TerminalInfo, error) {
	resp, _, err := c.call(ctx, req)
	if err != nil {
		return TerminalInfo{}, err
	}
	cr, ok := resp.(TerminalCreateResponseMsg)
	if !ok {
		return TerminalInfo{}, fmt.Errorf("%w: expected TERMINAL_CREATE_RESPONSE, got %s", ErrInvalidValue, resp.Opcode())
	}
	return cr.Info, nil
}

// ListTerminals returns all terminals managed by hexomuxd.
func (c *Client) ListTerminals(ctx context.Context) ([]TerminalInfo, error) {
	resp, _, err := c.call(ctx, TerminalListMsg{})
	if err != nil {
		return nil, err
	}
	lr, ok := resp.(TerminalListResponseMsg)
	if !ok {
		return nil, fmt.Errorf("%w: expected TERMINAL_LIST_RESPONSE, got %s", ErrInvalidValue, resp.Opcode())
	}
	return lr.Terminals, nil
}

// CloseTerminal closes a terminal on hexomuxd.
func (c *Client) CloseTerminal(ctx context.Context, ref TerminalRef, force bool) error {
	return c.callOK(ctx, TerminalCloseMsg{Ref: ref, Force: force})
}

// RespawnTerminal respawns a terminal, returning the new TerminalInfo with incremented incarnation.
func (c *Client) RespawnTerminal(ctx context.Context, req TerminalRespawnMsg) (TerminalInfo, error) {
	resp, _, err := c.call(ctx, req)
	if err != nil {
		return TerminalInfo{}, err
	}
	rr, ok := resp.(TerminalRespawnResponseMsg)
	if !ok {
		return TerminalInfo{}, fmt.Errorf("%w: expected TERMINAL_RESPAWN_RESPONSE, got %s", ErrInvalidValue, resp.Opcode())
	}
	return rr.Info, nil
}

// SignalTerminal sends a POSIX signal to a running terminal.
func (c *Client) SignalTerminal(ctx context.Context, ref TerminalRef, sig SignalSpec) error {
	return c.callOK(ctx, TerminalSignalMsg{Ref: ref, Signal: sig})
}

// WaitTerminal waits up to timeoutMs for a terminal to exit.
func (c *Client) WaitTerminal(ctx context.Context, ref TerminalRef, timeoutMs uint32) (WaitStatus, error) {
	resp, _, err := c.call(ctx, TerminalWaitMsg{Ref: ref, TimeoutMs: timeoutMs})
	if err != nil {
		return WaitStatus{}, err
	}
	wr, ok := resp.(TerminalWaitResponseMsg)
	if !ok {
		return WaitStatus{}, fmt.Errorf("%w: expected TERMINAL_WAIT_RESPONSE, got %s", ErrInvalidValue, resp.Opcode())
	}
	return wr.Status, nil
}

// DescribeTerminal fetches live metadata for a terminal.
func (c *Client) DescribeTerminal(ctx context.Context, terminalID uint64, incarnation *uint64) (TerminalDetails, error) {
	resp, _, err := c.call(ctx, TerminalDescribeMsg{TerminalID: terminalID, Incarnation: incarnation})
	if err != nil {
		return TerminalDetails{}, err
	}
	dr, ok := resp.(TerminalDescribeResponseMsg)
	if !ok {
		return TerminalDetails{}, fmt.Errorf("%w: expected TERMINAL_DESCRIBE_RESPONSE, got %s", ErrInvalidValue, resp.Opcode())
	}
	return dr.Details, nil
}

// SetLabels updates or replaces labels on a terminal.
func (c *Client) SetLabels(ctx context.Context, req TerminalSetLabelsMsg) error {
	return c.callOK(ctx, req)
}

// Subscribe subscribes this connection to a terminal's live stream.
func (c *Client) Subscribe(ctx context.Context, req SubscribeMsg) (SubscribeResponseMsg, error) {
	resp, _, err := c.call(ctx, req)
	if err != nil {
		return SubscribeResponseMsg{}, err
	}
	sr, ok := resp.(SubscribeResponseMsg)
	if !ok {
		return SubscribeResponseMsg{}, fmt.Errorf("%w: expected SUBSCRIBE_RESPONSE, got %s", ErrInvalidValue, resp.Opcode())
	}
	return sr, nil
}

// Unsubscribe removes this connection's subscription to terminalID.
func (c *Client) Unsubscribe(ctx context.Context, terminalID uint64) error {
	return c.callOK(ctx, UnsubscribeMsg{TerminalID: terminalID})
}

// Resync requests a fresh atomic GRID_SNAPSHOT from hexomuxd.
func (c *Client) Resync(ctx context.Context, ref TerminalRef, lastSeenSeq uint64) error {
	return c.callOK(ctx, ResyncMsg{Ref: ref, LastSeenSeq: lastSeenSeq})
}

// SetPriority updates scheduling priority and max FPS for an active subscription.
func (c *Client) SetPriority(ctx context.Context, terminalID uint64, priority Priority, maxFPS uint16) error {
	return c.callOK(ctx, SetPriorityMsg{TerminalID: terminalID, Priority: priority, MaxFPS: maxFPS})
}

// InputText sends UTF-8 text input to the terminal.
func (c *Client) InputText(ctx context.Context, ref TerminalRef, text string) error {
	return c.callOK(ctx, InputTextMsg{Ref: ref, Text: text})
}

// InputKey sends a logical key event to the terminal.
func (c *Client) InputKey(ctx context.Context, ref TerminalRef, key KeyCode, mods Modifiers, kind KeyEventKind) error {
	return c.callOK(ctx, InputKeyMsg{Ref: ref, Key: key, Modifiers: mods, EventKind: kind})
}

// InputPaste sends bracketed/raw paste bytes to the terminal.
func (c *Client) InputPaste(ctx context.Context, ref TerminalRef, data []byte) error {
	return c.callOK(ctx, InputPasteMsg{Ref: ref, Data: data})
}

// InputRaw sends raw bytes to the terminal PTY.
func (c *Client) InputRaw(ctx context.Context, ref TerminalRef, raw []byte) error {
	return c.callOK(ctx, InputRawMsg{Ref: ref, Bytes: raw})
}

// InputMouse sends a mouse input event to the terminal.
func (c *Client) InputMouse(ctx context.Context, ref TerminalRef, kind MouseEventKind, btn MouseButton, col, row uint16, mods Modifiers) error {
	return c.callOK(ctx, InputMouseMsg{Ref: ref, Kind: kind, Button: btn, Col: col, Row: row, Modifiers: mods})
}

// InputFocus sends a focus-in/out report to the terminal.
func (c *Client) InputFocus(ctx context.Context, ref TerminalRef, focused bool) error {
	return c.callOK(ctx, InputFocusMsg{Ref: ref, Focused: focused})
}

// Resize resizes a terminal (owner-only on hexomuxd).
func (c *Client) Resize(ctx context.Context, ref TerminalRef, cols, rows, cellWidthPx, cellHeightPx uint16) error {
	return c.callOK(ctx, ResizeMsg{
		Ref:          ref,
		Cols:         cols,
		Rows:         rows,
		CellWidthPx:  cellWidthPx,
		CellHeightPx: cellHeightPx,
	})
}

// GetScrollback fetches a scrollback page, returning both the decoded ScrollbackPageMsg
// and the raw HMXP v1 payload bytes.
func (c *Client) GetScrollback(ctx context.Context, ref TerminalRef, anchor ScrollbackAnchor, limit uint16) (ScrollbackPageMsg, []byte, error) {
	resp, raw, err := c.call(ctx, ScrollbackGetMsg{Ref: ref, Anchor: anchor, Limit: limit})
	if err != nil {
		return ScrollbackPageMsg{}, nil, err
	}
	page, ok := resp.(ScrollbackPageMsg)
	if !ok {
		return ScrollbackPageMsg{}, nil, fmt.Errorf("%w: expected SCROLLBACK_PAGE, got %s", ErrInvalidValue, resp.Opcode())
	}
	return page, raw, nil
}

// SubscribeLifecycle enables global daemon lifecycle push events on this connection.
func (c *Client) SubscribeLifecycle(ctx context.Context) error {
	return c.callOK(ctx, SubscribeLifecycleMsg{})
}

// UnsubscribeLifecycle disables global daemon lifecycle push events on this connection.
func (c *Client) UnsubscribeLifecycle(ctx context.Context) error {
	return c.callOK(ctx, UnsubscribeLifecycleMsg{})
}
