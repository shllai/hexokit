package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"hexokit/internal/hexomux"
)

var nextGridClientSeq atomic.Uint64

// gridControlIn is the union of all JSON text frames accepted on /ws/grid/terminals.
type gridControlIn struct {
	Op string `json:"op"`
	ID uint32 `json:"id"`

	// subscribe fields
	MuxID         string  `json:"muxId"`
	TerminalID    uint64  `json:"terminalId"`
	Incarnation   *uint64 `json:"incarnation"`
	Priority      string  `json:"priority"`
	MaxFPS        uint16  `json:"maxFps"`
	ReadOnly      bool    `json:"readOnly"`
	TakeOwnership bool    `json:"takeOwnership"`
	IncludeEvents *bool   `json:"includeEvents"`

	// resync
	LastSeenSeq uint64 `json:"lastSeenSeq"`

	// inputText
	Text string `json:"text"`

	// inputKey
	Key       string `json:"key"`
	Modifiers uint8  `json:"modifiers"`
	Kind      string `json:"kind"`

	// inputPaste
	Data     string `json:"data"`
	Encoding string `json:"encoding"`

	// inputRaw
	DataBase64 string `json:"dataBase64"`

	// inputMouse
	Button string `json:"button"`
	Col    uint16 `json:"col"`
	Row    uint16 `json:"row"`

	// inputFocus
	Focused bool `json:"focused"`

	// resize
	Cols         uint16 `json:"cols"`
	Rows         uint16 `json:"rows"`
	CellWidthPx  uint16 `json:"cellWidthPx"`
	CellHeightPx uint16 `json:"cellHeightPx"`

	// scrollbackGet
	ReqID  uint32               `json:"reqId"`
	Anchor *scrollbackAnchorIn  `json:"anchor"`
	Limit  uint16               `json:"limit"`

	// ping
	Ts int64 `json:"ts"`
}

type scrollbackAnchorIn struct {
	Kind   string `json:"kind"`
	Offset uint32 `json:"offset"`
	LineID uint64 `json:"lineId"`
}

type subscribedOut struct {
	Op              string `json:"op"`
	ID              uint32 `json:"id"`
	MuxID           string `json:"muxId"`
	TerminalID      uint64 `json:"terminalId"`
	Incarnation     uint64 `json:"incarnation"`
	Priority        string `json:"priority"`
	EffectiveMaxFPS uint16 `json:"effectiveMaxFps"`
	IsOwner         bool   `json:"isOwner"`
}

type unsubscribedOut struct {
	Op     string `json:"op"`
	ID     uint32 `json:"id"`
	Code   int    `json:"code"`
	Reason string `json:"reason"`
}

type gridErrorOut struct {
	Op      string `json:"op"`
	ID      uint32 `json:"id"`
	ReqID   uint32 `json:"reqId,omitempty"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type stateChangedOut struct {
	Op          string  `json:"op"`
	ID          uint32  `json:"id"`
	TerminalID  uint64  `json:"terminalId"`
	Incarnation uint64  `json:"incarnation"`
	State       string  `json:"state"`
	ExitCode    *int32  `json:"exitCode"`
	Signal      *uint32 `json:"signal"`
}

type terminalEventOut struct {
	Op          string            `json:"op"`
	ID          uint32            `json:"id"`
	TerminalID  uint64            `json:"terminalId"`
	Incarnation uint64            `json:"incarnation"`
	EventSeq    uint64            `json:"eventSeq"`
	Event       terminalEventBody `json:"event"`
}

type terminalEventBody struct {
	Type           string  `json:"type"`
	Target         string  `json:"target,omitempty"`
	DataBase64     string  `json:"dataBase64,omitempty"`
	State          string  `json:"state,omitempty"`
	Percent        *uint8  `json:"percent,omitempty"`
	HyperlinkID    uint32  `json:"hyperlinkId,omitempty"`
	URI            string  `json:"uri,omitempty"`
	IDParam        *string `json:"idParam,omitempty"`
	Focused        *bool   `json:"focused,omitempty"`
	Tracking       string  `json:"tracking,omitempty"`
	SGREncoding    *bool   `json:"sgrEncoding,omitempty"`
	OwnerConnected *bool   `json:"ownerConnected,omitempty"`
	IsOwner        *bool   `json:"isOwner,omitempty"`
}

type gridPongOut struct {
	Op string `json:"op"`
	Ts int64  `json:"ts"`
}

type deferredVisualMsg struct {
	isSnapshot bool
	baseSeq    uint64
	frameSeq   uint64
	binFrame   []byte
}

type muxClientEntry struct {
	muxID  string
	client *hexomux.Client
	byTerm map[uint64]*gridStream
}

type gridStream struct {
	id          uint32
	muxID       string
	muxEntry    *muxClientEntry
	terminalID  uint64
	incarnation uint64
	readOnly    bool

	// Protected by hc.schedMu:
	pendingSub      bool
	deferredControl [][]byte
	deferredVisual  []deferredVisualMsg
	visualQueue     []visualQueueItem
	lastVisualSeq   uint64
	needsResync     bool
	resyncPending   bool
	resyncInFlight  bool
	closed          bool
}

type gridWSConn struct {
	s        *Server
	conn     *websocket.Conn
	clientID string
	peer     string
	device   string

	schedCfg HexomuxSchedConfig
	wake     chan struct{}
	done     chan struct{}

	writeFrame func(f gridOutFrame) error
	writerDead atomic.Bool
	slowClose  atomic.Bool

	// Lock ordering: clientsMu -> schedMu (never acquire clientsMu while holding schedMu).
	clientsMu  sync.Mutex
	muxClients map[string]*muxClientEntry

	schedMu           sync.Mutex
	closed            bool
	controlQueue      []gridOutFrame
	streams           map[uint32]*gridStream
	streamOrder       []uint32
	focusedStreamID   uint32
	rrCursor          int
	queuedVisualBytes int
}

// handleGridTerminalsWS upgrades an authenticated same-origin WebSocket to
// /ws/grid/terminals and multiplexes live hexomuxd terminal subscriptions.
func (s *Server) handleGridTerminalsWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		slog.Error("hexomux ws upgrade failed", "err", err)
		return
	}
	defer conn.Close()

	clientID := fmt.Sprintf("gws-%d", nextGridClientSeq.Add(1))
	hc := &gridWSConn{
		s:          s,
		conn:       conn,
		clientID:   clientID,
		peer:       s.resolvePeerName(r),
		device:     deviceClass(r.UserAgent()),
		schedCfg:   s.hexomuxSchedCfg.resolved(),
		wake:       make(chan struct{}, 1),
		done:       make(chan struct{}),
		muxClients: make(map[string]*muxClientEntry),
		streams:    make(map[uint32]*gridStream),
	}
	hc.writeFrame = hc.defaultWriteFrame

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		hc.runWriter()
	}()

	conn.SetReadLimit(hexomuxReadLimit)
	conn.SetReadDeadline(time.Now().Add(hexomuxLivenessTimeout))
	for {
		msgType, raw, err := conn.ReadMessage()
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() && !hc.writerDead.Load() {
				slog.Info("hexomux ws: liveness deadline expired; tearing down",
					"clientId", hc.clientID, "peer", hc.peer, "device", hc.device)
			}
			break
		}
		conn.SetReadDeadline(time.Now().Add(hexomuxLivenessTimeout))
		s.HexomuxViewers().Touch(hc.clientID, time.Now())
		if hc.writerDead.Load() {
			conn.SetReadDeadline(time.Now().Add(hexomuxCleanupWait))
		}
		if msgType != websocket.TextMessage {
			continue
		}
		var ctl gridControlIn
		if err := json.Unmarshal(raw, &ctl); err != nil {
			hc.emitError(0, 0, hexomux.ErrorInvalidArgument.String(), "malformed JSON control frame")
			continue
		}
		hc.dispatchControl(ctl)
	}

	hc.teardown()
	<-writerDone
}

func (hc *gridWSConn) dispatchControl(ctl gridControlIn) {
	switch ctl.Op {
	case "subscribe":
		hc.handleSubscribe(ctl)
	case "unsubscribe":
		hc.handleUnsubscribe(ctl.ID)
	case "resync":
		hc.handleResync(ctl)
	case "setPriority":
		hc.handleSetPriority(ctl)
	case "focus":
		hc.handleFocus(ctl.ID)
	case "inputText":
		hc.handleInputText(ctl)
	case "inputKey":
		hc.handleInputKey(ctl)
	case "inputPaste":
		hc.handleInputPaste(ctl)
	case "inputRaw":
		hc.handleInputRaw(ctl)
	case "inputMouse":
		hc.handleInputMouse(ctl)
	case "inputFocus":
		hc.handleInputFocus(ctl)
	case "resize":
		hc.handleResize(ctl)
	case "scrollbackGet":
		hc.handleScrollbackGet(ctl)
	case "ping":
		b, _ := json.Marshal(gridPongOut{Op: "pong", Ts: ctl.Ts})
		hc.enqueueControl(gridOutFrame{isText: true, payload: b})
	default:
		hc.emitError(ctl.ID, ctl.ReqID, hexomux.ErrorInvalidOpcode.String(), fmt.Sprintf("unknown op %q", ctl.Op))
	}
}

func (hc *gridWSConn) handleSubscribe(ctl gridControlIn) {
	if ctl.ID == 0 {
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), "stream id must be non-zero")
		return
	}
	if err := hexomux.ValidateMuxID(ctl.MuxID); err != nil {
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), err.Error())
		return
	}

	var prio hexomux.Priority
	if ctl.Priority == "" {
		if ctl.ReadOnly {
			prio = hexomux.PriorityNormal
		} else {
			prio = hexomux.PriorityHigh
		}
	} else {
		parsed, err := hexomux.ParsePriority(ctl.Priority)
		if err != nil {
			hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), err.Error())
			return
		}
		prio = parsed
	}

	includeEvents := true
	if ctl.IncludeEvents != nil {
		includeEvents = *ctl.IncludeEvents
	}

	flags := hexomux.SubscribeRequestInitialSnapshot
	if includeEvents {
		flags |= hexomux.SubscribeIncludeEvents
	}
	if ctl.ReadOnly {
		flags |= hexomux.SubscribeReadOnly
	}
	if ctl.TakeOwnership {
		flags |= hexomux.SubscribeTakeOwnership
	}

	// Ensure stream ID is unused.
	hc.schedMu.Lock()
	if hc.closed {
		hc.schedMu.Unlock()
		return
	}
	if _, exists := hc.streams[ctl.ID]; exists {
		hc.schedMu.Unlock()
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), fmt.Sprintf("stream id %d already subscribed", ctl.ID))
		return
	}
	hc.schedMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
	defer cancel()

	entry, err := hc.getOrDialMuxClient(ctx, ctl.MuxID)
	if err != nil {
		hc.emitWireOrInternalError(ctl.ID, 0, err)
		return
	}

	st := &gridStream{
		id:         ctl.ID,
		muxID:      ctl.MuxID,
		muxEntry:   entry,
		terminalID: ctl.TerminalID,
		readOnly:   ctl.ReadOnly,
		pendingSub: true,
	}
	if ctl.Incarnation != nil {
		st.incarnation = *ctl.Incarnation
	}

	// Register placeholder under clientsMu -> schedMu before sending SUBSCRIBE
	// so any initial GRID_SNAPSHOT or event is buffered until `subscribed` is queued.
	hc.clientsMu.Lock()
	if hc.muxClients[ctl.MuxID] != entry {
		hc.clientsMu.Unlock()
		hc.emitError(ctl.ID, 0, hexomux.ErrorInternal.String(), "mux connection closed during subscribe")
		return
	}
	if _, dup := entry.byTerm[ctl.TerminalID]; dup {
		hc.clientsMu.Unlock()
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), fmt.Sprintf("already subscribed to terminal %d on %s", ctl.TerminalID, ctl.MuxID))
		return
	}
	entry.byTerm[ctl.TerminalID] = st
	hc.schedMu.Lock()
	if hc.closed {
		delete(entry.byTerm, ctl.TerminalID)
		hc.schedMu.Unlock()
		hc.clientsMu.Unlock()
		return
	}
	hc.streams[ctl.ID] = st
	hc.streamOrder = append(hc.streamOrder, ctl.ID)
	hc.schedMu.Unlock()
	hc.clientsMu.Unlock()

	resp, err := entry.client.Subscribe(ctx, hexomux.SubscribeMsg{
		TerminalID:  ctl.TerminalID,
		Incarnation: ctl.Incarnation,
		Priority:    prio,
		MaxFPS:      ctl.MaxFPS,
		Flags:       flags,
	})
	if err != nil {
		hc.removeStreamOnFailedSubscribe(entry, st)
		hc.emitWireOrInternalError(ctl.ID, 0, err)
		return
	}

	isOwner := !ctl.ReadOnly && prio == hexomux.PriorityHigh && resp.Priority == hexomux.PriorityHigh
	subPayload, _ := json.Marshal(subscribedOut{
		Op:              "subscribed",
		ID:              ctl.ID,
		MuxID:           ctl.MuxID,
		TerminalID:      resp.Ref.TerminalID,
		Incarnation:     resp.Ref.Incarnation,
		Priority:        resp.Priority.String(),
		EffectiveMaxFPS: resp.EffectiveMaxFPS,
		IsOwner:         isOwner,
	})

	hc.schedMu.Lock()
	if hc.closed || st.closed {
		hc.schedMu.Unlock()
		return
	}
	st.incarnation = resp.Ref.Incarnation
	st.pendingSub = false

	// Queue `subscribed` FIRST, then flush any buffered push frames in order.
	if len(hc.controlQueue) >= hc.schedCfg.ControlQueueDepth {
		hc.schedMu.Unlock()
		hc.triggerSlowClose("control queue saturated on subscribe")
		return
	}
	hc.controlQueue = append(hc.controlQueue, gridOutFrame{isText: true, payload: subPayload})

	for _, cPayload := range st.deferredControl {
		if len(hc.controlQueue) >= hc.schedCfg.ControlQueueDepth {
			hc.schedMu.Unlock()
			hc.triggerSlowClose("control queue saturated on subscribe flush")
			return
		}
		hc.controlQueue = append(hc.controlQueue, gridOutFrame{isText: true, payload: cPayload})
	}
	st.deferredControl = nil

	for _, dv := range st.deferredVisual {
		hc.enqueueVisualLocked(st, dv.isSnapshot, dv.baseSeq, dv.frameSeq, dv.binFrame)
	}
	st.deferredVisual = nil
	hc.schedMu.Unlock()
	hc.signalWake()

	now := time.Now()
	hc.s.HexomuxViewers().Upsert(HexomuxViewer{
		ClientID:     hc.clientID,
		MuxID:        ctl.MuxID,
		TerminalID:   resp.Ref.TerminalID,
		Incarnation:  resp.Ref.Incarnation,
		IsOwner:      isOwner,
		Priority:     resp.Priority,
		Device:       hc.device,
		Peer:         hc.peer,
		ConnectedAt:  now,
		LastActiveAt: now,
	})
}

func (hc *gridWSConn) removeStreamOnFailedSubscribe(entry *muxClientEntry, st *gridStream) {
	var closeClient *hexomux.Client
	hc.clientsMu.Lock()
	if hc.muxClients[st.muxID] == entry {
		delete(entry.byTerm, st.terminalID)
		if len(entry.byTerm) == 0 {
			delete(hc.muxClients, st.muxID)
			closeClient = entry.client
		}
	}
	hc.schedMu.Lock()
	st.closed = true
	st.deferredControl = nil
	st.deferredVisual = nil
	delete(hc.streams, st.id)
	hc.removeStreamOrderLocked(st.id)
	hc.schedMu.Unlock()
	hc.clientsMu.Unlock()

	if closeClient != nil {
		_ = closeClient.Close()
	}
}

func (hc *gridWSConn) getOrDialMuxClient(ctx context.Context, muxID string) (*muxClientEntry, error) {
	hc.clientsMu.Lock()
	if entry, ok := hc.muxClients[muxID]; ok {
		hc.clientsMu.Unlock()
		return entry, nil
	}
	hc.clientsMu.Unlock()

	sockPath, err := hc.s.getHexomuxResolver().SocketPath(muxID)
	if err != nil {
		return nil, err
	}

	var entry *muxClientEntry
	entry = &muxClientEntry{
		muxID:  muxID,
		byTerm: make(map[uint64]*gridStream),
	}

	client, err := hexomux.Dial(ctx, sockPath, hexomux.DialOptions{
		Capabilities: hexomux.CapAllV1,
		ClientName:   fmt.Sprintf("hexokit-%s", hc.clientID),
		OnGridSnapshot: func(msg hexomux.GridSnapshotMsg, rawPayload []byte) {
			hc.onMuxGridSnapshot(entry, msg, rawPayload)
		},
		OnGridUpdate: func(msg hexomux.GridUpdateMsg, rawPayload []byte) {
			hc.onMuxGridUpdate(entry, msg, rawPayload)
		},
		OnTerminalEvent: func(msg hexomux.TerminalEventMsg) {
			hc.onMuxTerminalEvent(entry, msg)
		},
		OnTerminalStateChanged: func(msg hexomux.TerminalStateChangedMsg) {
			hc.onMuxStateChanged(entry, msg)
		},
		OnDisconnect: func(err error) {
			hc.onMuxDisconnect(entry, err)
		},
	})
	if err != nil {
		return nil, err
	}
	entry.client = client

	hc.clientsMu.Lock()
	hc.schedMu.Lock()
	wsClosed := hc.closed
	hc.schedMu.Unlock()
	if wsClosed {
		hc.clientsMu.Unlock()
		_ = client.Close()
		return nil, hexomux.ErrClientClosed
	}
	if existing, ok := hc.muxClients[muxID]; ok {
		hc.clientsMu.Unlock()
		_ = client.Close()
		return existing, nil
	}
	hc.muxClients[muxID] = entry
	hc.clientsMu.Unlock()
	return entry, nil
}

func (hc *gridWSConn) lookupMuxStream(entry *muxClientEntry, terminalID uint64) *gridStream {
	hc.clientsMu.Lock()
	st := entry.byTerm[terminalID]
	hc.clientsMu.Unlock()
	return st
}

func (hc *gridWSConn) onMuxGridSnapshot(entry *muxClientEntry, msg hexomux.GridSnapshotMsg, rawPayload []byte) {
	st := hc.lookupMuxStream(entry, msg.Ref.TerminalID)
	if st == nil {
		return
	}
	hc.schedMu.Lock()
	if msg.Ref.Incarnation > st.incarnation {
		st.incarnation = msg.Ref.Incarnation
	}
	hc.schedMu.Unlock()

	bin := encodeGridBinaryFrame(st.id, gridBinKindSnapshot, rawPayload)
	hc.enqueueVisual(st, true, 0, msg.FrameSeq, bin)
}

func (hc *gridWSConn) onMuxGridUpdate(entry *muxClientEntry, msg hexomux.GridUpdateMsg, rawPayload []byte) {
	st := hc.lookupMuxStream(entry, msg.Ref.TerminalID)
	if st == nil {
		return
	}
	bin := encodeGridBinaryFrame(st.id, gridBinKindUpdate, rawPayload)
	hc.enqueueVisual(st, false, msg.BaseSeq, msg.FrameSeq, bin)
}

func (hc *gridWSConn) onMuxTerminalEvent(entry *muxClientEntry, msg hexomux.TerminalEventMsg) {
	st := hc.lookupMuxStream(entry, msg.Ref.TerminalID)
	if st == nil {
		return
	}
	if msg.Event.Kind == hexomux.TerminalEventOwnershipChanged {
		hc.s.HexomuxViewers().UpdateOwner(hc.clientID, entry.muxID, msg.Ref.TerminalID, msg.Event.IsOwner)
	}

	payload, _ := json.Marshal(terminalEventOut{
		Op:          "terminalEvent",
		ID:          st.id,
		TerminalID:  msg.Ref.TerminalID,
		Incarnation: msg.Ref.Incarnation,
		EventSeq:    msg.EventSeq,
		Event:       buildTerminalEventBody(msg.Event),
	})

	hc.schedMu.Lock()
	if hc.closed || hc.slowClose.Load() || st.closed {
		hc.schedMu.Unlock()
		return
	}
	if st.pendingSub {
		st.deferredControl = append(st.deferredControl, payload)
		hc.schedMu.Unlock()
		return
	}
	hc.schedMu.Unlock()
	hc.enqueueControl(gridOutFrame{isText: true, payload: payload})
}

func (hc *gridWSConn) onMuxStateChanged(entry *muxClientEntry, msg hexomux.TerminalStateChangedMsg) {
	st := hc.lookupMuxStream(entry, msg.Ref.TerminalID)
	if st == nil {
		return
	}
	payload, _ := json.Marshal(stateChangedOut{
		Op:          "stateChanged",
		ID:          st.id,
		TerminalID:  msg.Ref.TerminalID,
		Incarnation: msg.Ref.Incarnation,
		State:       msg.State.Kind.String(),
		ExitCode:    msg.State.ExitCode,
		Signal:      msg.State.Signal,
	})

	hc.schedMu.Lock()
	if hc.closed || hc.slowClose.Load() || st.closed {
		hc.schedMu.Unlock()
		return
	}
	if msg.Ref.Incarnation > st.incarnation {
		st.incarnation = msg.Ref.Incarnation
	}
	if st.pendingSub {
		st.deferredControl = append(st.deferredControl, payload)
		hc.schedMu.Unlock()
		return
	}
	hc.schedMu.Unlock()
	hc.enqueueControl(gridOutFrame{isText: true, payload: payload})
}

func (hc *gridWSConn) onMuxDisconnect(entry *muxClientEntry, _ error) {
	hc.clientsMu.Lock()
	if hc.muxClients[entry.muxID] != entry {
		hc.clientsMu.Unlock()
		return
	}
	delete(hc.muxClients, entry.muxID)
	removed := make([]*gridStream, 0, len(entry.byTerm))
	for _, st := range entry.byTerm {
		removed = append(removed, st)
	}
	clear(entry.byTerm)

	hc.schedMu.Lock()
	for _, st := range removed {
		st.closed = true
		hc.clearStreamVisualQueueLocked(st)
		delete(hc.streams, st.id)
		hc.removeStreamOrderLocked(st.id)
		if hc.focusedStreamID == st.id {
			hc.focusedStreamID = 0
		}
	}
	hc.schedMu.Unlock()
	hc.clientsMu.Unlock()

	for _, st := range removed {
		hc.s.HexomuxViewers().Remove(hc.clientID, entry.muxID, st.terminalID)
		hc.emitUnsubscribed(st.id, closeAttachFailed, "mux disconnected")
	}
}

func (hc *gridWSConn) handleUnsubscribe(id uint32) {
	hc.schedMu.Lock()
	st := hc.streams[id]
	if st == nil {
		hc.schedMu.Unlock()
		return
	}
	st.closed = true
	hc.clearStreamVisualQueueLocked(st)
	delete(hc.streams, id)
	hc.removeStreamOrderLocked(id)
	if hc.focusedStreamID == id {
		hc.focusedStreamID = 0
	}
	hc.schedMu.Unlock()

	var closeClient *hexomux.Client
	hc.clientsMu.Lock()
	if hc.muxClients[st.muxID] == st.muxEntry {
		delete(st.muxEntry.byTerm, st.terminalID)
		if len(st.muxEntry.byTerm) == 0 {
			delete(hc.muxClients, st.muxID)
			closeClient = st.muxEntry.client
		}
	}
	hc.clientsMu.Unlock()

	hc.s.HexomuxViewers().Remove(hc.clientID, st.muxID, st.terminalID)

	if closeClient != nil {
		_ = closeClient.Close()
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
		_ = st.muxEntry.client.Unsubscribe(ctx, st.terminalID)
		cancel()
	}

	hc.emitUnsubscribed(id, closeNormal, "closed")
}

func (hc *gridWSConn) handleResync(ctl gridControlIn) {
	_, termID, inc, client, ok := hc.snapshotActiveStream(ctl.ID)
	if !ok {
		hc.emitError(ctl.ID, 0, hexomux.ErrorTerminalNotFound.String(), "stream not subscribed")
		return
	}
	ref := hexomux.TerminalRef{TerminalID: termID, Incarnation: inc}
	ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
	defer cancel()
	if err := client.Resync(ctx, ref, ctl.LastSeenSeq); err != nil {
		hc.emitWireOrInternalError(ctl.ID, 0, err)
	}
}

func (hc *gridWSConn) handleSetPriority(ctl gridControlIn) {
	prio, err := hexomux.ParsePriority(ctl.Priority)
	if err != nil {
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), err.Error())
		return
	}
	muxID, termID, _, client, ok := hc.snapshotActiveStream(ctl.ID)
	if !ok {
		hc.emitError(ctl.ID, 0, hexomux.ErrorTerminalNotFound.String(), "stream not subscribed")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
	defer cancel()
	if err := client.SetPriority(ctx, termID, prio, ctl.MaxFPS); err != nil {
		hc.emitWireOrInternalError(ctl.ID, 0, err)
		return
	}
	hc.s.HexomuxViewers().UpdatePriority(hc.clientID, muxID, termID, prio)
}

func (hc *gridWSConn) handleFocus(id uint32) {
	hc.schedMu.Lock()
	if id == 0 {
		hc.focusedStreamID = 0
	} else if _, ok := hc.streams[id]; ok {
		hc.focusedStreamID = id
	}
	hc.schedMu.Unlock()
	hc.signalWake()
}

func (hc *gridWSConn) validateStreamOp(id uint32, reqID uint32, incarnation *uint64, requireWrite bool) (*hexomux.Client, hexomux.TerminalRef, bool) {
	hc.schedMu.Lock()
	st := hc.streams[id]
	if st == nil || st.closed || st.pendingSub || st.muxEntry == nil || st.muxEntry.client == nil {
		hc.schedMu.Unlock()
		hc.emitError(id, reqID, hexomux.ErrorTerminalNotFound.String(), "stream not subscribed")
		return nil, hexomux.TerminalRef{}, false
	}
	knownInc := st.incarnation
	readOnly := st.readOnly
	termID := st.terminalID
	client := st.muxEntry.client
	hc.schedMu.Unlock()

	if incarnation == nil || *incarnation == 0 {
		hc.emitError(id, reqID, hexomux.ErrorInvalidArgument.String(), "incarnation is required")
		return nil, hexomux.TerminalRef{}, false
	}
	if knownInc > 0 && *incarnation < knownInc {
		hc.emitError(id, reqID, hexomux.ErrorIncarnationMismatch.String(), fmt.Sprintf("stale incarnation %d (current %d)", *incarnation, knownInc))
		return nil, hexomux.TerminalRef{}, false
	}
	if requireWrite && readOnly {
		hc.emitError(id, reqID, hexomux.ErrorReadOnly.String(), "subscription is read-only")
		return nil, hexomux.TerminalRef{}, false
	}
	return client, hexomux.TerminalRef{TerminalID: termID, Incarnation: *incarnation}, true
}

func (hc *gridWSConn) handleInputText(ctl gridControlIn) {
	client, ref, ok := hc.validateStreamOp(ctl.ID, 0, ctl.Incarnation, true)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
	defer cancel()
	if err := client.InputText(ctx, ref, ctl.Text); err != nil {
		hc.emitWireOrInternalError(ctl.ID, 0, err)
	}
}

func (hc *gridWSConn) handleInputKey(ctl gridControlIn) {
	client, ref, ok := hc.validateStreamOp(ctl.ID, 0, ctl.Incarnation, true)
	if !ok {
		return
	}
	key, err := hexomux.ParseKeyCode(ctl.Key)
	if err != nil {
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), err.Error())
		return
	}
	kind := hexomux.KeyPress
	if ctl.Kind != "" {
		parsed, err := hexomux.ParseKeyEventKind(ctl.Kind)
		if err != nil {
			hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), err.Error())
			return
		}
		kind = parsed
	}
	mods := hexomux.Modifiers(ctl.Modifiers)
	if err := mods.Validate(); err != nil {
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
	defer cancel()
	if err := client.InputKey(ctx, ref, key, mods, kind); err != nil {
		hc.emitWireOrInternalError(ctl.ID, 0, err)
	}
}

func (hc *gridWSConn) handleInputPaste(ctl gridControlIn) {
	client, ref, ok := hc.validateStreamOp(ctl.ID, 0, ctl.Incarnation, true)
	if !ok {
		return
	}
	var data []byte
	switch ctl.Encoding {
	case "", "utf8":
		data = []byte(ctl.Data)
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(ctl.Data)
		if err != nil {
			hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), "invalid base64 paste data")
			return
		}
		data = decoded
	default:
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), fmt.Sprintf("unsupported paste encoding %q", ctl.Encoding))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
	defer cancel()
	if err := client.InputPaste(ctx, ref, data); err != nil {
		hc.emitWireOrInternalError(ctl.ID, 0, err)
	}
}

func (hc *gridWSConn) handleInputRaw(ctl gridControlIn) {
	client, ref, ok := hc.validateStreamOp(ctl.ID, 0, ctl.Incarnation, true)
	if !ok {
		return
	}
	raw, err := base64.StdEncoding.DecodeString(ctl.DataBase64)
	if err != nil {
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), "invalid base64 dataBase64")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
	defer cancel()
	if err := client.InputRaw(ctx, ref, raw); err != nil {
		hc.emitWireOrInternalError(ctl.ID, 0, err)
	}
}

func (hc *gridWSConn) handleInputMouse(ctl gridControlIn) {
	client, ref, ok := hc.validateStreamOp(ctl.ID, 0, ctl.Incarnation, true)
	if !ok {
		return
	}
	kind, err := hexomux.ParseMouseEventKind(ctl.Kind)
	if err != nil {
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), err.Error())
		return
	}
	btn, err := hexomux.ParseMouseButton(ctl.Button)
	if err != nil {
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), err.Error())
		return
	}
	mods := hexomux.Modifiers(ctl.Modifiers)
	if err := mods.Validate(); err != nil {
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
	defer cancel()
	if err := client.InputMouse(ctx, ref, kind, btn, ctl.Col, ctl.Row, mods); err != nil {
		hc.emitWireOrInternalError(ctl.ID, 0, err)
	}
}

func (hc *gridWSConn) handleInputFocus(ctl gridControlIn) {
	client, ref, ok := hc.validateStreamOp(ctl.ID, 0, ctl.Incarnation, true)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
	defer cancel()
	if err := client.InputFocus(ctx, ref, ctl.Focused); err != nil {
		hc.emitWireOrInternalError(ctl.ID, 0, err)
	}
}

func (hc *gridWSConn) handleResize(ctl gridControlIn) {
	client, ref, ok := hc.validateStreamOp(ctl.ID, 0, ctl.Incarnation, true)
	if !ok {
		return
	}
	if err := hexomux.ValidateGridDims(ctl.Cols, ctl.Rows); err != nil {
		hc.emitError(ctl.ID, 0, hexomux.ErrorInvalidArgument.String(), err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
	defer cancel()
	if err := client.Resize(ctx, ref, ctl.Cols, ctl.Rows, ctl.CellWidthPx, ctl.CellHeightPx); err != nil {
		hc.emitWireOrInternalError(ctl.ID, 0, err)
	}
}

func (hc *gridWSConn) handleScrollbackGet(ctl gridControlIn) {
	client, ref, ok := hc.validateStreamOp(ctl.ID, ctl.ReqID, ctl.Incarnation, false)
	if !ok {
		return
	}
	if ctl.Anchor == nil {
		hc.emitError(ctl.ID, ctl.ReqID, hexomux.ErrorInvalidArgument.String(), "scrollback anchor is required")
		return
	}
	anchorKind, err := hexomux.ParseScrollbackAnchorKind(ctl.Anchor.Kind)
	if err != nil {
		hc.emitError(ctl.ID, ctl.ReqID, hexomux.ErrorInvalidArgument.String(), err.Error())
		return
	}
	anchor := hexomux.ScrollbackAnchor{
		Kind:   anchorKind,
		Offset: ctl.Anchor.Offset,
		LineID: ctl.Anchor.LineID,
	}
	if ctl.Limit == 0 || ctl.Limit > hexomux.MaxScrollbackPageRows {
		hc.emitError(ctl.ID, ctl.ReqID, hexomux.ErrorInvalidArgument.String(), fmt.Sprintf("scrollback limit %d outside 1..=%d", ctl.Limit, hexomux.MaxScrollbackPageRows))
		return
	}

	reqID := ctl.ReqID
	limit := ctl.Limit
	streamID := ctl.ID

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
		defer cancel()
		_, rawPayload, err := client.GetScrollback(ctx, ref, anchor, limit)
		if err != nil {
			hc.emitWireOrInternalError(streamID, reqID, err)
			return
		}
		bin := encodeScrollbackBinaryFrame(streamID, reqID, rawPayload)
		hc.enqueueControl(gridOutFrame{isText: false, payload: bin})
	}()
}

func (hc *gridWSConn) snapshotActiveStream(id uint32) (muxID string, termID uint64, inc uint64, client *hexomux.Client, ok bool) {
	hc.schedMu.Lock()
	st := hc.streams[id]
	if st != nil && !st.closed && !st.pendingSub && st.muxEntry != nil && st.muxEntry.client != nil {
		muxID = st.muxID
		termID = st.terminalID
		inc = st.incarnation
		client = st.muxEntry.client
		ok = true
	}
	hc.schedMu.Unlock()
	return muxID, termID, inc, client, ok
}

func (hc *gridWSConn) removeStreamOrderLocked(id uint32) {
	for i, existing := range hc.streamOrder {
		if existing == id {
			hc.streamOrder = append(hc.streamOrder[:i], hc.streamOrder[i+1:]...)
			break
		}
	}
}

func (hc *gridWSConn) teardown() {
	hc.schedMu.Lock()
	if hc.closed {
		hc.schedMu.Unlock()
		return
	}
	hc.closed = true
	close(hc.done)
	hc.controlQueue = nil
	for _, st := range hc.streams {
		st.closed = true
		hc.clearStreamVisualQueueLocked(st)
	}
	clear(hc.streams)
	hc.streamOrder = nil
	hc.schedMu.Unlock()

	hc.clientsMu.Lock()
	entries := make([]*muxClientEntry, 0, len(hc.muxClients))
	for k, e := range hc.muxClients {
		entries = append(entries, e)
		delete(hc.muxClients, k)
	}
	hc.clientsMu.Unlock()

	for _, e := range entries {
		_ = e.client.Close()
	}
	hc.s.HexomuxViewers().RemoveClient(hc.clientID)
	hc.signalWake()
}

func (hc *gridWSConn) emitUnsubscribed(id uint32, code int, reason string) {
	b, _ := json.Marshal(unsubscribedOut{
		Op:     "unsubscribed",
		ID:     id,
		Code:   code,
		Reason: reason,
	})
	hc.enqueueControl(gridOutFrame{isText: true, payload: b})
}

func (hc *gridWSConn) emitError(id uint32, reqID uint32, code, message string) {
	b, _ := json.Marshal(gridErrorOut{
		Op:      "error",
		ID:      id,
		ReqID:   reqID,
		Code:    code,
		Message: message,
	})
	hc.enqueueControl(gridOutFrame{isText: true, payload: b})
}

func (hc *gridWSConn) emitWireOrInternalError(id uint32, reqID uint32, err error) {
	var we *hexomux.WireError
	if errors.As(err, &we) {
		hc.emitError(id, reqID, we.Code.String(), we.Message)
		return
	}
	if errors.Is(err, hexomux.ErrInvalidMuxID) || errors.Is(err, hexomux.ErrInvalidValue) || errors.Is(err, hexomux.ErrLimitExceeded) {
		hc.emitError(id, reqID, hexomux.ErrorInvalidArgument.String(), err.Error())
		return
	}
	hc.emitError(id, reqID, hexomux.ErrorInternal.String(), err.Error())
}

func buildTerminalEventBody(ev hexomux.TerminalEvent) terminalEventBody {
	body := terminalEventBody{Type: ev.Kind.String()}
	//exhaustive:enforce
	switch ev.Kind {
	case hexomux.TerminalEventBell:
		// No additional fields for bell.
	case hexomux.TerminalEventClipboardSet:
		body.Target = ev.Target.String()
		body.DataBase64 = base64.StdEncoding.EncodeToString(ev.Data)
	case hexomux.TerminalEventProgress:
		body.State = ev.ProgressState.String()
		pct := ev.Percent
		body.Percent = &pct
	case hexomux.TerminalEventHyperlinkDefine:
		body.HyperlinkID = ev.HyperlinkID
		body.URI = ev.URI
		body.IDParam = ev.IDParam
	case hexomux.TerminalEventFocusChanged:
		focused := ev.Focused
		body.Focused = &focused
	case hexomux.TerminalEventMouseModeChanged:
		body.Tracking = ev.Tracking.String()
		sgr := ev.SGREncoding
		body.SGREncoding = &sgr
	case hexomux.TerminalEventOwnershipChanged:
		oc := ev.OwnerConnected
		io := ev.IsOwner
		body.OwnerConnected = &oc
		body.IsOwner = &io
	}
	return body
}
