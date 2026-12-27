package api

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"time"

	"github.com/gorilla/websocket"

	"hexokit/internal/hexomux"
)

const (
	hexomuxWriteWait               = 10 * time.Second
	hexomuxCleanupWait             = 100 * time.Millisecond
	hexomuxReadLimit               = 4 << 20 // 4 MiB
	hexomuxDefaultControlDepth     = 256
	hexomuxDefaultVisualDepth      = 8
	hexomuxDefaultConnByteCap      = 8 << 20 // 8 MiB
	hexomuxRPCTimeout              = 5 * time.Second
	gridBinKindSnapshot       byte = 1
	gridBinKindUpdate         byte = 2
	gridBinKindScrollback     byte = 3
)

// hexomuxLivenessTimeout is the inbound-silence deadline on /ws/grid/terminals.
// A var rather than const so unit tests can shorten it.
var hexomuxLivenessTimeout = 90 * time.Second

// HexomuxSchedConfig overrides queue bounds in tests (zero values use defaults).
type HexomuxSchedConfig struct {
	ControlQueueDepth int
	VisualQueueDepth  int
	ConnByteCap       int
	WriteWait         time.Duration
}

func (c HexomuxSchedConfig) resolved() HexomuxSchedConfig {
	if c.ControlQueueDepth <= 0 {
		c.ControlQueueDepth = hexomuxDefaultControlDepth
	}
	if c.VisualQueueDepth <= 0 {
		c.VisualQueueDepth = hexomuxDefaultVisualDepth
	}
	if c.ConnByteCap <= 0 {
		c.ConnByteCap = hexomuxDefaultConnByteCap
	}
	if c.WriteWait <= 0 {
		c.WriteWait = hexomuxWriteWait
	}
	return c
}

type gridOutFrame struct {
	isText  bool
	payload []byte
}

type visualQueueItem struct {
	isSnapshot bool
	frameSeq   uint64
	payload    []byte
}

func encodeGridBinaryFrame(streamID uint32, kind byte, hmxpPayload []byte) []byte {
	out := make([]byte, 5+len(hmxpPayload))
	binary.BigEndian.PutUint32(out[0:4], streamID)
	out[4] = kind
	copy(out[5:], hmxpPayload)
	return out
}

func encodeScrollbackBinaryFrame(streamID uint32, reqID uint32, hmxpPayload []byte) []byte {
	out := make([]byte, 9+len(hmxpPayload))
	binary.BigEndian.PutUint32(out[0:4], streamID)
	out[4] = gridBinKindScrollback
	binary.BigEndian.PutUint32(out[5:9], reqID)
	copy(out[9:], hmxpPayload)
	return out
}

func (hc *gridWSConn) signalWake() {
	select {
	case hc.wake <- struct{}{}:
	default:
	}
}

// triggerSlowClose forces the stalled WebSocket connection to close without
// blocking the caller.
func (hc *gridWSConn) triggerSlowClose(reason string) {
	if hc.slowClose.CompareAndSwap(false, true) {
		slog.Warn("hexomux ws: closing slow client", "clientId", hc.clientID, "reason", reason)
		hc.writerDead.Store(true)
		if hc.conn != nil {
			hc.conn.SetReadDeadline(time.Now().Add(hexomuxCleanupWait))
		}
		hc.signalWake()
	}
}

// enqueueControl pushes a JSON text frame or binary SCROLLBACK_PAGE onto the
// strict-priority ordered control queue. Ordered events are never dropped
// silently; queue saturation closes the stalled WebSocket cleanly.
func (hc *gridWSConn) enqueueControl(f gridOutFrame) {
	hc.schedMu.Lock()
	if hc.closed || hc.slowClose.Load() {
		hc.schedMu.Unlock()
		return
	}
	if len(hc.controlQueue) >= hc.schedCfg.ControlQueueDepth {
		hc.schedMu.Unlock()
		hc.triggerSlowClose("control queue saturated")
		return
	}
	hc.controlQueue = append(hc.controlQueue, f)
	hc.schedMu.Unlock()
	hc.signalWake()
}

// enqueueVisual enqueues a raw GRID_SNAPSHOT or GRID_UPDATE onto st's bounded
// visual queue, coalescing/dropping superseded updates and scheduling RESYNC on
// overflow or sequence gaps.
func (hc *gridWSConn) enqueueVisual(st *gridStream, isSnapshot bool, baseSeq, frameSeq uint64, binFrame []byte) {
	hc.schedMu.Lock()
	if hc.closed || hc.slowClose.Load() || st.closed {
		hc.schedMu.Unlock()
		return
	}
	if st.pendingSub {
		st.deferredVisual = append(st.deferredVisual, deferredVisualMsg{
			isSnapshot: isSnapshot,
			baseSeq:    baseSeq,
			frameSeq:   frameSeq,
			binFrame:   binFrame,
		})
		hc.schedMu.Unlock()
		return
	}
	hc.enqueueVisualLocked(st, isSnapshot, baseSeq, frameSeq, binFrame)
	hc.schedMu.Unlock()
	hc.signalWake()
}

func (hc *gridWSConn) enqueueVisualLocked(st *gridStream, isSnapshot bool, baseSeq, frameSeq uint64, binFrame []byte) {
	if !isSnapshot {
		if st.needsResync {
			// Waiting for a fresh atomic snapshot; drop superseded deltas.
			return
		}
		if st.lastVisualSeq != 0 && baseSeq != st.lastVisualSeq {
			st.needsResync = true
			st.resyncPending = true
			hc.clearStreamVisualQueueLocked(st)
			hc.dispatchResyncsLocked()
			return
		}
	}

	if isSnapshot {
		// A fresh snapshot supersedes everything queued on this stream.
		hc.clearStreamVisualQueueLocked(st)
		st.needsResync = false
		st.resyncPending = false
		st.resyncInFlight = false

		// If the connection-wide byte cap is saturated by sibling updates,
		// shed sibling updates first (marking them for resync) so a snapshot
		// has room when possible.
		if hc.queuedVisualBytes+len(binFrame) > hc.schedCfg.ConnByteCap {
			hc.evictOtherUpdatesLocked(st.id, len(binFrame))
		}
		if hc.queuedVisualBytes+len(binFrame) > hc.schedCfg.ConnByteCap && hc.queuedVisualBytes > 0 {
			st.needsResync = true
			st.resyncPending = true
			return
		}

		st.visualQueue = append(st.visualQueue, visualQueueItem{
			isSnapshot: true,
			frameSeq:   frameSeq,
			payload:    binFrame,
		})
		hc.queuedVisualBytes += len(binFrame)
		st.lastVisualSeq = frameSeq
		return
	}

	// GRID_UPDATE path: enforce per-stream depth and per-connection byte cap.
	if len(st.visualQueue) >= hc.schedCfg.VisualQueueDepth || hc.queuedVisualBytes+len(binFrame) > hc.schedCfg.ConnByteCap {
		hc.dropStreamUpdatesLocked(st)
		st.needsResync = true
		st.resyncPending = true
		hc.dispatchResyncsLocked()
		return
	}

	st.visualQueue = append(st.visualQueue, visualQueueItem{
		isSnapshot: false,
		frameSeq:   frameSeq,
		payload:    binFrame,
	})
	hc.queuedVisualBytes += len(binFrame)
	st.lastVisualSeq = frameSeq
}

func (hc *gridWSConn) clearStreamVisualQueueLocked(st *gridStream) {
	for _, item := range st.visualQueue {
		hc.queuedVisualBytes -= len(item.payload)
	}
	if hc.queuedVisualBytes < 0 {
		hc.queuedVisualBytes = 0
	}
	st.visualQueue = st.visualQueue[:0]
}

func (hc *gridWSConn) dropStreamUpdatesLocked(st *gridStream) {
	kept := st.visualQueue[:0]
	for _, item := range st.visualQueue {
		if item.isSnapshot {
			kept = append(kept, item)
		} else {
			hc.queuedVisualBytes -= len(item.payload)
		}
	}
	if hc.queuedVisualBytes < 0 {
		hc.queuedVisualBytes = 0
	}
	st.visualQueue = kept
}

func (hc *gridWSConn) evictOtherUpdatesLocked(keepStreamID uint32, neededBytes int) {
	for _, other := range hc.streams {
		if other.id == keepStreamID || other.closed {
			continue
		}
		before := hc.queuedVisualBytes
		hc.dropStreamUpdatesLocked(other)
		if hc.queuedVisualBytes < before {
			other.needsResync = true
			other.resyncPending = true
		}
		if hc.queuedVisualBytes+neededBytes <= hc.schedCfg.ConnByteCap {
			return
		}
	}
}

func (hc *gridWSConn) dispatchResyncsLocked() {
	if hc.closed || hc.slowClose.Load() {
		return
	}
	for _, st := range hc.streams {
		if st.closed || !st.resyncPending || st.resyncInFlight {
			continue
		}
		if len(st.visualQueue) >= hc.schedCfg.VisualQueueDepth || hc.queuedVisualBytes >= hc.schedCfg.ConnByteCap {
			continue
		}
		if st.muxEntry == nil || st.muxEntry.client == nil {
			continue
		}
		st.resyncPending = false
		st.resyncInFlight = true
		ref := hexomux.TerminalRef{TerminalID: st.terminalID, Incarnation: st.incarnation}
		lastSeq := st.lastVisualSeq
		client := st.muxEntry.client
		go hc.sendResync(st, client, ref, lastSeq)
	}
}

func (hc *gridWSConn) sendResync(st *gridStream, client *hexomux.Client, ref hexomux.TerminalRef, lastSeq uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), hexomuxRPCTimeout)
	defer cancel()
	err := client.Resync(ctx, ref, lastSeq)
	if err == nil {
		return
	}
	var we *hexomux.WireError
	permanent := errors.Is(err, hexomux.ErrClientClosed) ||
		(errors.As(err, &we) && (we.Code == hexomux.ErrorTerminalNotFound || we.Code == hexomux.ErrorIncarnationMismatch || we.Code == hexomux.ErrorTerminalExited))
	if permanent {
		hc.schedMu.Lock()
		st.resyncInFlight = false
		st.resyncPending = false
		st.needsResync = false
		hc.schedMu.Unlock()
		return
	}
	select {
	case <-hc.done:
		return
	case <-time.After(50 * time.Millisecond):
	}
	hc.schedMu.Lock()
	st.resyncInFlight = false
	if !hc.closed && !hc.slowClose.Load() && !st.closed && st.needsResync {
		st.resyncPending = true
		hc.dispatchResyncsLocked()
	}
	hc.schedMu.Unlock()
}

// runWriter is the single writer goroutine draining priority lanes:
// 1. Control & ordered-event queue
// 2. Focused stream's visual queue
// 3. Fair round-robin across remaining streams' visual queues
func (hc *gridWSConn) runWriter() {
	for {
		if hc.slowClose.Load() {
			return
		}
		frame, ok := hc.nextOutFrame()
		if ok {
			if err := hc.writeFrame(frame); err != nil {
				hc.writerDead.Store(true)
				if hc.conn != nil {
					hc.conn.SetReadDeadline(time.Now().Add(hexomuxCleanupWait))
				}
				return
			}
			continue
		}
		select {
		case <-hc.done:
			return
		case <-hc.wake:
		}
	}
}

func (hc *gridWSConn) nextOutFrame() (gridOutFrame, bool) {
	hc.schedMu.Lock()
	defer hc.schedMu.Unlock()

	if hc.closed || hc.slowClose.Load() {
		return gridOutFrame{}, false
	}

	// Lane 1: Control & ordered-event queue.
	if len(hc.controlQueue) > 0 {
		f := hc.controlQueue[0]
		copy(hc.controlQueue, hc.controlQueue[1:])
		hc.controlQueue[len(hc.controlQueue)-1] = gridOutFrame{}
		hc.controlQueue = hc.controlQueue[:len(hc.controlQueue)-1]
		return f, true
	}

	// Lane 2: Focused stream's visual queue.
	if hc.focusedStreamID != 0 {
		if st := hc.streams[hc.focusedStreamID]; st != nil && len(st.visualQueue) > 0 {
			return hc.popStreamVisualLocked(st), true
		}
	}

	// Lane 3: Fair round-robin across remaining visual queues.
	if len(hc.streamOrder) == 0 {
		return gridOutFrame{}, false
	}
	n := len(hc.streamOrder)
	start := hc.rrCursor % n
	for i := 0; i < n; i++ {
		idx := (start + i) % n
		id := hc.streamOrder[idx]
		if id == hc.focusedStreamID {
			continue
		}
		st := hc.streams[id]
		if st == nil || len(st.visualQueue) == 0 {
			continue
		}
		hc.rrCursor = (idx + 1) % n
		return hc.popStreamVisualLocked(st), true
	}

	return gridOutFrame{}, false
}

func (hc *gridWSConn) popStreamVisualLocked(st *gridStream) gridOutFrame {
	item := st.visualQueue[0]
	copy(st.visualQueue, st.visualQueue[1:])
	st.visualQueue[len(st.visualQueue)-1] = visualQueueItem{}
	st.visualQueue = st.visualQueue[:len(st.visualQueue)-1]

	hc.queuedVisualBytes -= len(item.payload)
	if hc.queuedVisualBytes < 0 {
		hc.queuedVisualBytes = 0
	}
	hc.dispatchResyncsLocked()

	return gridOutFrame{
		isText:  false,
		payload: item.payload,
	}
}

func (hc *gridWSConn) defaultWriteFrame(f gridOutFrame) error {
	hc.conn.SetWriteDeadline(time.Now().Add(hc.schedCfg.WriteWait))
	if f.isText {
		return hc.conn.WriteMessage(websocket.TextMessage, f.payload)
	}
	return hc.conn.WriteMessage(websocket.BinaryMessage, f.payload)
}
