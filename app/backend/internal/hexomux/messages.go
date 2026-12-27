package hexomux

import "fmt"

// Message is implemented by every Wire Protocol v1 message struct.
type Message interface {
	Opcode() Opcode
	RequiredCapability() Capabilities
	EncodePayload() ([]byte, error)
}

// EncodeMessageFrames encodes msg into one or more bounded wire frames.
func EncodeMessageFrames(msg Message, requestID uint32, maxFramePayload uint32, streamID uint32) ([]Frame, error) {
	payload, err := msg.EncodePayload()
	if err != nil {
		return nil, err
	}
	return FragmentPayload(uint16(msg.Opcode()), requestID, payload, min(maxFramePayload, MaxFramePayloadLen), streamID)
}

// DecodeReassembled decodes a ReassembledMessage into its requestID and typed Message.
func DecodeReassembled(rm *ReassembledMessage) (uint32, Message, error) {
	if rm == nil {
		return 0, nil, fmt.Errorf("%w: nil reassembled message", ErrInvalidValue)
	}
	op, err := DecodeOpcode(rm.Opcode)
	if err != nil {
		return 0, nil, err
	}
	msg, err := DecodeMessage(op, rm.Payload)
	if err != nil {
		return 0, nil, err
	}
	return rm.RequestID, msg, nil
}

// --- Session / Handshake / Control ---

type HelloMsg struct {
	ClientMinVersion   uint16
	ClientMaxVersion   uint16
	Capabilities       Capabilities
	MaxFramePayloadLen uint32
	ClientName         string
}

func (m HelloMsg) Opcode() Opcode                  { return OpcodeHello }
func (m HelloMsg) RequiredCapability() Capabilities { return CapNone }
func (m HelloMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(64)
	w.WriteUint16(m.ClientMinVersion)
	w.WriteUint16(m.ClientMaxVersion)
	w.WriteUint64(uint64(m.Capabilities))
	w.WriteUint32(m.MaxFramePayloadLen)
	if err := w.WriteStrU16("client_name", m.ClientName, MaxPeerNameLen); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type WelcomeMsg struct {
	NegotiatedVersion      uint16
	ServerCapabilities     Capabilities
	NegotiatedCapabilities Capabilities
	MaxFramePayloadLen     uint32
	MaxPasteLen            uint32
	ServerName             string
	ServerInstanceID       uint64
}

func (m WelcomeMsg) Opcode() Opcode                  { return OpcodeWelcome }
func (m WelcomeMsg) RequiredCapability() Capabilities { return CapNone }
func (m WelcomeMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(64)
	w.WriteUint16(m.NegotiatedVersion)
	w.WriteUint64(uint64(m.ServerCapabilities))
	w.WriteUint64(uint64(m.NegotiatedCapabilities))
	w.WriteUint32(m.MaxFramePayloadLen)
	w.WriteUint32(m.MaxPasteLen)
	if err := w.WriteStrU16("server_name", m.ServerName, MaxPeerNameLen); err != nil {
		return nil, err
	}
	w.WriteUint64(m.ServerInstanceID)
	return w.Bytes(), nil
}

type PingMsg struct {
	Nonce       uint64
	TimestampUs uint64
}

func (m PingMsg) Opcode() Opcode                  { return OpcodePing }
func (m PingMsg) RequiredCapability() Capabilities { return CapNone }
func (m PingMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(16)
	w.WriteUint64(m.Nonce)
	w.WriteUint64(m.TimestampUs)
	return w.Bytes(), nil
}

type PongMsg struct {
	Nonce       uint64
	TimestampUs uint64
}

func (m PongMsg) Opcode() Opcode                  { return OpcodePong }
func (m PongMsg) RequiredCapability() Capabilities { return CapNone }
func (m PongMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(16)
	w.WriteUint64(m.Nonce)
	w.WriteUint64(m.TimestampUs)
	return w.Bytes(), nil
}

type OkMsg struct{}

func (m OkMsg) Opcode() Opcode                  { return OpcodeOk }
func (m OkMsg) RequiredCapability() Capabilities { return CapNone }
func (m OkMsg) EncodePayload() ([]byte, error)  { return nil, nil }

type ErrorMsg struct {
	Code        ErrorCode
	TerminalRef *TerminalRef
	Message     string
}

func (m ErrorMsg) Opcode() Opcode                  { return OpcodeError }
func (m ErrorMsg) RequiredCapability() Capabilities { return CapNone }
func (m ErrorMsg) ToWireError() *WireError {
	return &WireError{
		Code:        m.Code,
		TerminalRef: m.TerminalRef,
		Message:     m.Message,
	}
}
func (m ErrorMsg) EncodePayload() ([]byte, error) {
	if _, err := DecodeErrorCode(uint16(m.Code)); err != nil {
		return nil, err
	}
	w := NewWireWriterCap(64)
	w.WriteUint16(uint16(m.Code))
	if m.TerminalRef != nil {
		w.WriteBool(true)
		m.TerminalRef.encode(w)
	} else {
		w.WriteBool(false)
	}
	if err := w.WriteStrU16("error.message", m.Message, MaxErrorMsgLen); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

// --- Terminal Lifecycle ---

type EnvVar struct {
	Key string
	Val string
}

type TerminalCreateMsg struct {
	Cols uint16
	Rows uint16
	Argv []string
	Cwd  *string
	Env  []EnvVar
}

func (m TerminalCreateMsg) Opcode() Opcode                  { return OpcodeTerminalCreate }
func (m TerminalCreateMsg) RequiredCapability() Capabilities { return CapNone }
func (m TerminalCreateMsg) EncodePayload() ([]byte, error) {
	if err := ValidateGridDims(m.Cols, m.Rows); err != nil {
		return nil, err
	}
	w := NewWireWriterCap(128)
	w.WriteUint16(m.Cols)
	w.WriteUint16(m.Rows)
	if err := encodeSpawnParams(w, m.Argv, m.Cwd, m.Env); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type TerminalCreateResponseMsg struct {
	Info TerminalInfo
}

func (m TerminalCreateResponseMsg) Opcode() Opcode                  { return OpcodeTerminalCreateResponse }
func (m TerminalCreateResponseMsg) RequiredCapability() Capabilities { return CapNone }
func (m TerminalCreateResponseMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(64)
	if err := m.Info.encode(w); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type TerminalListMsg struct{}

func (m TerminalListMsg) Opcode() Opcode                  { return OpcodeTerminalList }
func (m TerminalListMsg) RequiredCapability() Capabilities { return CapNone }
func (m TerminalListMsg) EncodePayload() ([]byte, error)  { return nil, nil }

type TerminalListResponseMsg struct {
	Terminals []TerminalInfo
}

func (m TerminalListResponseMsg) Opcode() Opcode                  { return OpcodeTerminalListResponse }
func (m TerminalListResponseMsg) RequiredCapability() Capabilities { return CapNone }
func (m TerminalListResponseMsg) EncodePayload() ([]byte, error) {
	if len(m.Terminals) > MaxTerminalListLen {
		return nil, fmt.Errorf("%w: terminals count %d > %d", ErrLimitExceeded, len(m.Terminals), MaxTerminalListLen)
	}
	w := NewWireWriterCap(64 * len(m.Terminals))
	w.WriteUint32(uint32(len(m.Terminals)))
	for _, info := range m.Terminals {
		if err := info.encode(w); err != nil {
			return nil, err
		}
	}
	return w.Bytes(), nil
}

type TerminalCloseMsg struct {
	Ref   TerminalRef
	Force bool
}

func (m TerminalCloseMsg) Opcode() Opcode                  { return OpcodeTerminalClose }
func (m TerminalCloseMsg) RequiredCapability() Capabilities { return CapNone }
func (m TerminalCloseMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(20)
	m.Ref.encode(w)
	w.WriteBool(m.Force)
	return w.Bytes(), nil
}

type TerminalRespawnMsg struct {
	Ref  TerminalRef
	Argv []string
	Cwd  *string
	Env  []EnvVar
}

func (m TerminalRespawnMsg) Opcode() Opcode                  { return OpcodeTerminalRespawn }
func (m TerminalRespawnMsg) RequiredCapability() Capabilities { return CapNone }
func (m TerminalRespawnMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(128)
	m.Ref.encode(w)
	if err := encodeSpawnParams(w, m.Argv, m.Cwd, m.Env); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type TerminalRespawnResponseMsg struct {
	Info TerminalInfo
}

func (m TerminalRespawnResponseMsg) Opcode() Opcode                  { return OpcodeTerminalRespawnResponse }
func (m TerminalRespawnResponseMsg) RequiredCapability() Capabilities { return CapNone }
func (m TerminalRespawnResponseMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(64)
	if err := m.Info.encode(w); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type TerminalSignalMsg struct {
	Ref    TerminalRef
	Signal SignalSpec
}

func (m TerminalSignalMsg) Opcode() Opcode                  { return OpcodeTerminalSignal }
func (m TerminalSignalMsg) RequiredCapability() Capabilities { return CapNone }
func (m TerminalSignalMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(24)
	m.Ref.encode(w)
	if err := m.Signal.encode(w); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type TerminalWaitMsg struct {
	Ref       TerminalRef
	TimeoutMs uint32
}

func (m TerminalWaitMsg) Opcode() Opcode                  { return OpcodeTerminalWait }
func (m TerminalWaitMsg) RequiredCapability() Capabilities { return CapNone }
func (m TerminalWaitMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(20)
	m.Ref.encode(w)
	w.WriteUint32(m.TimeoutMs)
	return w.Bytes(), nil
}

type TerminalWaitResponseMsg struct {
	Ref    TerminalRef
	Status WaitStatus
}

func (m TerminalWaitResponseMsg) Opcode() Opcode                  { return OpcodeTerminalWaitResponse }
func (m TerminalWaitResponseMsg) RequiredCapability() Capabilities { return CapNone }
func (m TerminalWaitResponseMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(32)
	m.Ref.encode(w)
	if err := m.Status.encode(w); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type TerminalStateChangedMsg struct {
	Ref   TerminalRef
	State TerminalState
}

func (m TerminalStateChangedMsg) Opcode() Opcode                  { return OpcodeTerminalStateChanged }
func (m TerminalStateChangedMsg) RequiredCapability() Capabilities { return CapNone }
func (m TerminalStateChangedMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(32)
	m.Ref.encode(w)
	if err := m.State.encode(w); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

// --- Subscriptions & Priority ---

type SubscribeMsg struct {
	TerminalID  uint64
	Incarnation *uint64
	Priority    Priority
	MaxFPS      uint16
	Flags       SubscribeFlags
}

func (m SubscribeMsg) Opcode() Opcode { return OpcodeSubscribe }
func (m SubscribeMsg) RequiredCapability() Capabilities {
	if (m.Flags & SubscribeTakeOwnership) != 0 {
		return CapOwnershipTakeover
	}
	return CapNone
}
func (m SubscribeMsg) EncodePayload() ([]byte, error) {
	if err := m.Flags.Validate(); err != nil {
		return nil, err
	}
	if _, err := DecodePriority(uint8(m.Priority)); err != nil {
		return nil, err
	}
	w := NewWireWriterCap(32)
	w.WriteUint64(m.TerminalID)
	if m.Incarnation != nil {
		w.WriteBool(true)
		w.WriteUint64(*m.Incarnation)
	} else {
		w.WriteBool(false)
	}
	w.WriteUint8(uint8(m.Priority))
	w.WriteUint16(m.MaxFPS)
	w.WriteUint16(uint16(m.Flags))
	return w.Bytes(), nil
}

type SubscribeResponseMsg struct {
	Ref             TerminalRef
	Priority        Priority
	EffectiveMaxFPS uint16
}

func (m SubscribeResponseMsg) Opcode() Opcode                  { return OpcodeSubscribeResponse }
func (m SubscribeResponseMsg) RequiredCapability() Capabilities { return CapNone }
func (m SubscribeResponseMsg) EncodePayload() ([]byte, error) {
	if _, err := DecodePriority(uint8(m.Priority)); err != nil {
		return nil, err
	}
	w := NewWireWriterCap(24)
	m.Ref.encode(w)
	w.WriteUint8(uint8(m.Priority))
	w.WriteUint16(m.EffectiveMaxFPS)
	return w.Bytes(), nil
}

type UnsubscribeMsg struct {
	TerminalID uint64
}

func (m UnsubscribeMsg) Opcode() Opcode                  { return OpcodeUnsubscribe }
func (m UnsubscribeMsg) RequiredCapability() Capabilities { return CapNone }
func (m UnsubscribeMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(8)
	w.WriteUint64(m.TerminalID)
	return w.Bytes(), nil
}

type ResyncMsg struct {
	Ref         TerminalRef
	LastSeenSeq uint64
}

func (m ResyncMsg) Opcode() Opcode                  { return OpcodeResync }
func (m ResyncMsg) RequiredCapability() Capabilities { return CapNone }
func (m ResyncMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(24)
	m.Ref.encode(w)
	w.WriteUint64(m.LastSeenSeq)
	return w.Bytes(), nil
}

type SetPriorityMsg struct {
	TerminalID uint64
	Priority   Priority
	MaxFPS     uint16
}

func (m SetPriorityMsg) Opcode() Opcode                  { return OpcodeSetPriority }
func (m SetPriorityMsg) RequiredCapability() Capabilities { return CapNone }
func (m SetPriorityMsg) EncodePayload() ([]byte, error) {
	if _, err := DecodePriority(uint8(m.Priority)); err != nil {
		return nil, err
	}
	w := NewWireWriterCap(16)
	w.WriteUint64(m.TerminalID)
	w.WriteUint8(uint8(m.Priority))
	w.WriteUint16(m.MaxFPS)
	return w.Bytes(), nil
}

// --- Grid Frames ---

type GridSnapshotMsg struct {
	Ref             TerminalRef
	FrameSeq        uint64
	Cols            uint16
	Rows            uint16
	Screen          ScreenBuffer
	Cursor          CursorState
	Modes           TerminalModes
	Title           string
	ScrollbackLines uint32
	RowsData        []GridRow
}

func (m GridSnapshotMsg) Opcode() Opcode                  { return OpcodeGridSnapshot }
func (m GridSnapshotMsg) RequiredCapability() Capabilities { return CapNone }
func (m GridSnapshotMsg) EncodePayload() ([]byte, error) {
	if err := ValidateGridDims(m.Cols, m.Rows); err != nil {
		return nil, err
	}
	if m.FrameSeq == 0 {
		return nil, fmt.Errorf("%w: frame_seq must be >= 1", ErrInvalidValue)
	}
	if _, err := DecodeScreenBuffer(uint8(m.Screen)); err != nil {
		return nil, err
	}
	if len(m.RowsData) != int(m.Rows) {
		return nil, fmt.Errorf("%w: snapshot has %d rows, expected %d", ErrInvalidValue, len(m.RowsData), m.Rows)
	}
	w := NewWireWriterCap(128 + int(m.Rows)*16)
	m.Ref.encode(w)
	w.WriteUint64(m.FrameSeq)
	w.WriteUint16(m.Cols)
	w.WriteUint16(m.Rows)
	w.WriteUint8(uint8(m.Screen))
	if err := m.Cursor.encode(w); err != nil {
		return nil, err
	}
	w.WriteUint32(uint32(m.Modes))
	if err := w.WriteStrU16("title", m.Title, MaxTitleLen); err != nil {
		return nil, err
	}
	w.WriteUint32(m.ScrollbackLines)
	for _, row := range m.RowsData {
		if err := row.encode(m.Cols, w); err != nil {
			return nil, err
		}
	}
	return w.Bytes(), nil
}

type GridUpdateMsg struct {
	Ref             TerminalRef
	BaseSeq         uint64
	FrameSeq        uint64
	Cols            uint16
	Rows            uint16
	Screen          ScreenBuffer
	Cursor          CursorState
	Modes           TerminalModes
	Title           *string
	ScrollbackLines uint32
	DirtyRows       []DirtyRow
}

func (m GridUpdateMsg) Opcode() Opcode                  { return OpcodeGridUpdate }
func (m GridUpdateMsg) RequiredCapability() Capabilities { return CapNone }
func (m GridUpdateMsg) EncodePayload() ([]byte, error) {
	if err := ValidateGridDims(m.Cols, m.Rows); err != nil {
		return nil, err
	}
	if m.BaseSeq == 0 || m.FrameSeq <= m.BaseSeq {
		return nil, fmt.Errorf("%w: grid update requires 1 <= base_seq (%d) < frame_seq (%d)", ErrInvalidValue, m.BaseSeq, m.FrameSeq)
	}
	if _, err := DecodeScreenBuffer(uint8(m.Screen)); err != nil {
		return nil, err
	}
	if len(m.DirtyRows) > int(m.Rows) {
		return nil, fmt.Errorf("%w: dirty_rows count %d > rows %d", ErrLimitExceeded, len(m.DirtyRows), m.Rows)
	}
	w := NewWireWriterCap(128)
	m.Ref.encode(w)
	w.WriteUint64(m.BaseSeq)
	w.WriteUint64(m.FrameSeq)
	w.WriteUint16(m.Cols)
	w.WriteUint16(m.Rows)
	w.WriteUint8(uint8(m.Screen))
	if err := m.Cursor.encode(w); err != nil {
		return nil, err
	}
	w.WriteUint32(uint32(m.Modes))
	if err := w.WriteOptStrU16("title", m.Title, MaxTitleLen); err != nil {
		return nil, err
	}
	w.WriteUint32(m.ScrollbackLines)
	w.WriteUint16(uint16(len(m.DirtyRows)))
	for _, dr := range m.DirtyRows {
		if dr.RowIndex >= m.Rows {
			return nil, fmt.Errorf("%w: dirty row_index %d >= rows %d", ErrInvalidValue, dr.RowIndex, m.Rows)
		}
		w.WriteUint16(dr.RowIndex)
		if err := dr.Row.encode(m.Cols, w); err != nil {
			return nil, err
		}
	}
	return w.Bytes(), nil
}

// GridFrameSeqHeader extracts (TerminalRef, baseSeq, frameSeq) from raw GRID_SNAPSHOT or GRID_UPDATE
// payload bytes without decoding cell rows — used by the zero-reencode relay scheduler.
func ParseGridFrameHeader(opcode Opcode, payload []byte) (ref TerminalRef, baseSeq uint64, frameSeq uint64, err error) {
	r := NewWireReader(payload)
	ref, err = decodeTerminalRef(r)
	if err != nil {
		return TerminalRef{}, 0, 0, err
	}
	switch opcode {
	case OpcodeGridSnapshot:
		frameSeq, err = r.ReadUint64()
		if err != nil {
			return TerminalRef{}, 0, 0, err
		}
		if frameSeq == 0 {
			return TerminalRef{}, 0, 0, fmt.Errorf("%w: frame_seq must be >= 1", ErrInvalidValue)
		}
		return ref, 0, frameSeq, nil
	case OpcodeGridUpdate:
		baseSeq, err = r.ReadUint64()
		if err != nil {
			return TerminalRef{}, 0, 0, err
		}
		frameSeq, err = r.ReadUint64()
		if err != nil {
			return TerminalRef{}, 0, 0, err
		}
		if baseSeq == 0 || frameSeq <= baseSeq {
			return TerminalRef{}, 0, 0, fmt.Errorf("%w: invalid grid update seq %d -> %d", ErrInvalidValue, baseSeq, frameSeq)
		}
		return ref, baseSeq, frameSeq, nil
	default:
		return TerminalRef{}, 0, 0, fmt.Errorf("%w: expected grid frame opcode, got %s", ErrInvalidValue, opcode)
	}
}

// --- Interactive Input & Resize ---

type InputTextMsg struct {
	Ref  TerminalRef
	Text string
}

func (m InputTextMsg) Opcode() Opcode                  { return OpcodeInputText }
func (m InputTextMsg) RequiredCapability() Capabilities { return CapNone }
func (m InputTextMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(24 + len(m.Text))
	m.Ref.encode(w)
	if err := w.WriteStrU32("input.text", m.Text, MaxTextInputLen); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type InputKeyMsg struct {
	Ref       TerminalRef
	Key       KeyCode
	Modifiers Modifiers
	EventKind KeyEventKind
}

func (m InputKeyMsg) Opcode() Opcode                  { return OpcodeInputKey }
func (m InputKeyMsg) RequiredCapability() Capabilities { return CapNone }
func (m InputKeyMsg) EncodePayload() ([]byte, error) {
	if err := m.Modifiers.Validate(); err != nil {
		return nil, err
	}
	if _, err := DecodeKeyEventKind(uint8(m.EventKind)); err != nil {
		return nil, err
	}
	w := NewWireWriterCap(28)
	m.Ref.encode(w)
	if err := m.Key.encode(w); err != nil {
		return nil, err
	}
	w.WriteUint8(uint8(m.Modifiers))
	w.WriteUint8(uint8(m.EventKind))
	return w.Bytes(), nil
}

type InputPasteMsg struct {
	Ref  TerminalRef
	Data []byte
}

func (m InputPasteMsg) Opcode() Opcode                  { return OpcodeInputPaste }
func (m InputPasteMsg) RequiredCapability() Capabilities { return CapNone }
func (m InputPasteMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(24 + len(m.Data))
	m.Ref.encode(w)
	if err := w.WriteBytesU32("input.paste", m.Data, MaxPasteLen); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type InputRawMsg struct {
	Ref   TerminalRef
	Bytes []byte
}

func (m InputRawMsg) Opcode() Opcode                  { return OpcodeInputRaw }
func (m InputRawMsg) RequiredCapability() Capabilities { return CapNone }
func (m InputRawMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(24 + len(m.Bytes))
	m.Ref.encode(w)
	if err := w.WriteBytesU32("input.raw", m.Bytes, MaxTextInputLen); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type ResizeMsg struct {
	Ref          TerminalRef
	Cols         uint16
	Rows         uint16
	CellWidthPx  uint16
	CellHeightPx uint16
}

func (m ResizeMsg) Opcode() Opcode                  { return OpcodeResize }
func (m ResizeMsg) RequiredCapability() Capabilities { return CapNone }
func (m ResizeMsg) EncodePayload() ([]byte, error) {
	if err := ValidateGridDims(m.Cols, m.Rows); err != nil {
		return nil, err
	}
	w := NewWireWriterCap(24)
	m.Ref.encode(w)
	w.WriteUint16(m.Cols)
	w.WriteUint16(m.Rows)
	w.WriteUint16(m.CellWidthPx)
	w.WriteUint16(m.CellHeightPx)
	return w.Bytes(), nil
}

// --- Scrollback ---

type ScrollbackGetMsg struct {
	Ref    TerminalRef
	Anchor ScrollbackAnchor
	Limit  uint16
}

func (m ScrollbackGetMsg) Opcode() Opcode                  { return OpcodeScrollbackGet }
func (m ScrollbackGetMsg) RequiredCapability() Capabilities { return CapScrollback }
func (m ScrollbackGetMsg) EncodePayload() ([]byte, error) {
	if m.Limit == 0 || m.Limit > MaxScrollbackPageRows {
		return nil, fmt.Errorf("%w: scrollback.limit %d outside 1..=%d", ErrInvalidValue, m.Limit, MaxScrollbackPageRows)
	}
	w := NewWireWriterCap(32)
	m.Ref.encode(w)
	if err := m.Anchor.encode(w); err != nil {
		return nil, err
	}
	w.WriteUint16(m.Limit)
	return w.Bytes(), nil
}

type ScrollbackPageMsg struct {
	Ref              TerminalRef
	TotalLines       uint32
	OffsetFromBottom uint32
	HistoryEpoch     uint64
	EarliestLineID   uint64
	FirstLineID      uint64
	TruncatedLines   uint64
	Flags            ScrollbackPageFlags
	Cols             uint16
	Rows             []GridRow
}

func (m ScrollbackPageMsg) Opcode() Opcode                  { return OpcodeScrollbackPage }
func (m ScrollbackPageMsg) RequiredCapability() Capabilities { return CapScrollback }
func (m ScrollbackPageMsg) EncodePayload() ([]byte, error) {
	if err := ValidateGridDims(m.Cols, 1); err != nil {
		return nil, err
	}
	if err := m.Flags.Validate(); err != nil {
		return nil, err
	}
	if m.HistoryEpoch == 0 {
		return nil, fmt.Errorf("%w: scrollback.history_epoch must be >= 1", ErrInvalidValue)
	}
	if m.EarliestLineID == 0 {
		return nil, fmt.Errorf("%w: scrollback.earliest_line_id must be >= 1", ErrInvalidValue)
	}
	if len(m.Rows) == 0 && m.FirstLineID != 0 {
		return nil, fmt.Errorf("%w: scrollback.first_line_id must be 0 when rows is empty", ErrInvalidValue)
	}
	if len(m.Rows) > 0 && m.FirstLineID == 0 {
		return nil, fmt.Errorf("%w: scrollback.first_line_id must be >= 1 when rows is non-empty", ErrInvalidValue)
	}
	if len(m.Rows) > int(MaxScrollbackPageRows) {
		return nil, fmt.Errorf("%w: scrollback.rows %d > %d", ErrLimitExceeded, len(m.Rows), MaxScrollbackPageRows)
	}
	w := NewWireWriterCap(64 + len(m.Rows)*16)
	m.Ref.encode(w)
	w.WriteUint32(m.TotalLines)
	w.WriteUint32(m.OffsetFromBottom)
	w.WriteUint64(m.HistoryEpoch)
	w.WriteUint64(m.EarliestLineID)
	w.WriteUint64(m.FirstLineID)
	w.WriteUint64(m.TruncatedLines)
	w.WriteUint16(uint16(m.Flags))
	w.WriteUint16(m.Cols)
	w.WriteUint16(uint16(len(m.Rows)))
	for _, row := range m.Rows {
		if err := row.encode(m.Cols, w); err != nil {
			return nil, err
		}
	}
	return w.Bytes(), nil
}

// --- Ordered Terminal Events & UI Inputs ---

type TerminalEventMsg struct {
	Ref      TerminalRef
	EventSeq uint64
	Event    TerminalEvent
}

func (m TerminalEventMsg) Opcode() Opcode                  { return OpcodeTerminalEvent }
func (m TerminalEventMsg) RequiredCapability() Capabilities { return m.Event.RequiredCapability() }
func (m TerminalEventMsg) EncodePayload() ([]byte, error) {
	if m.EventSeq == 0 {
		return nil, fmt.Errorf("%w: event_seq must be >= 1", ErrInvalidValue)
	}
	w := NewWireWriterCap(32)
	m.Ref.encode(w)
	w.WriteUint64(m.EventSeq)
	if err := m.Event.encode(w); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type InputMouseMsg struct {
	Ref       TerminalRef
	Kind      MouseEventKind
	Button    MouseButton
	Col       uint16
	Row       uint16
	Modifiers Modifiers
}

func (m InputMouseMsg) Opcode() Opcode                  { return OpcodeInputMouse }
func (m InputMouseMsg) RequiredCapability() Capabilities { return CapEventsMouse }
func (m InputMouseMsg) EncodePayload() ([]byte, error) {
	if _, err := DecodeMouseEventKind(uint8(m.Kind)); err != nil {
		return nil, err
	}
	if err := m.Modifiers.Validate(); err != nil {
		return nil, err
	}
	w := NewWireWriterCap(28)
	m.Ref.encode(w)
	w.WriteUint8(uint8(m.Kind))
	if err := m.Button.encode(w); err != nil {
		return nil, err
	}
	w.WriteUint16(m.Col)
	w.WriteUint16(m.Row)
	w.WriteUint8(uint8(m.Modifiers))
	return w.Bytes(), nil
}

type InputFocusMsg struct {
	Ref     TerminalRef
	Focused bool
}

func (m InputFocusMsg) Opcode() Opcode                  { return OpcodeInputFocus }
func (m InputFocusMsg) RequiredCapability() Capabilities { return CapEventsFocus }
func (m InputFocusMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(20)
	m.Ref.encode(w)
	w.WriteBool(m.Focused)
	return w.Bytes(), nil
}

// --- Metadata ---

type TerminalDescribeMsg struct {
	TerminalID  uint64
	Incarnation *uint64
}

func (m TerminalDescribeMsg) Opcode() Opcode                  { return OpcodeTerminalDescribe }
func (m TerminalDescribeMsg) RequiredCapability() Capabilities { return CapTerminalMetadata }
func (m TerminalDescribeMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(20)
	w.WriteUint64(m.TerminalID)
	if m.Incarnation != nil {
		w.WriteBool(true)
		w.WriteUint64(*m.Incarnation)
	} else {
		w.WriteBool(false)
	}
	return w.Bytes(), nil
}

type TerminalDescribeResponseMsg struct {
	Details TerminalDetails
}

func (m TerminalDescribeResponseMsg) Opcode() Opcode                  { return OpcodeTerminalDescribeResponse }
func (m TerminalDescribeResponseMsg) RequiredCapability() Capabilities { return CapTerminalMetadata }
func (m TerminalDescribeResponseMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(128)
	if err := m.Details.encode(w); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

type TerminalSetLabelsMsg struct {
	TerminalID  uint64
	Incarnation *uint64
	Replace     bool
	Set         map[string]string
	Remove      []string
}

func (m TerminalSetLabelsMsg) Opcode() Opcode                  { return OpcodeTerminalSetLabels }
func (m TerminalSetLabelsMsg) RequiredCapability() Capabilities { return CapTerminalMetadata }
func (m TerminalSetLabelsMsg) EncodePayload() ([]byte, error) {
	w := NewWireWriterCap(64)
	w.WriteUint64(m.TerminalID)
	if m.Incarnation != nil {
		w.WriteBool(true)
		w.WriteUint64(*m.Incarnation)
	} else {
		w.WriteBool(false)
	}
	w.WriteBool(m.Replace)
	if err := encodeLabelsMap(w, m.Set); err != nil {
		return nil, err
	}
	if len(m.Remove) > MaxLabelsCount {
		return nil, fmt.Errorf("%w: labels.remove count %d > %d", ErrLimitExceeded, len(m.Remove), MaxLabelsCount)
	}
	w.WriteUint16(uint16(len(m.Remove)))
	for _, key := range m.Remove {
		if key == "" {
			return nil, fmt.Errorf("%w: labels.remove[] key must be non-empty", ErrInvalidValue)
		}
		if err := w.WriteStrU16("labels.remove[]", key, MaxLabelKeyLen); err != nil {
			return nil, err
		}
	}
	return w.Bytes(), nil
}

// --- Global Lifecycle Push Stream ---

type SubscribeLifecycleMsg struct{}

func (m SubscribeLifecycleMsg) Opcode() Opcode                  { return OpcodeSubscribeLifecycle }
func (m SubscribeLifecycleMsg) RequiredCapability() Capabilities { return CapLifecycleEvents }
func (m SubscribeLifecycleMsg) EncodePayload() ([]byte, error)  { return nil, nil }

type UnsubscribeLifecycleMsg struct{}

func (m UnsubscribeLifecycleMsg) Opcode() Opcode                  { return OpcodeUnsubscribeLifecycle }
func (m UnsubscribeLifecycleMsg) RequiredCapability() Capabilities { return CapLifecycleEvents }
func (m UnsubscribeLifecycleMsg) EncodePayload() ([]byte, error)  { return nil, nil }

type LifecycleEventMsg struct {
	Seq   uint64
	Event LifecycleEvent
}

func (m LifecycleEventMsg) Opcode() Opcode                  { return OpcodeLifecycleEvent }
func (m LifecycleEventMsg) RequiredCapability() Capabilities { return CapLifecycleEvents }
func (m LifecycleEventMsg) EncodePayload() ([]byte, error) {
	if m.Seq == 0 {
		return nil, fmt.Errorf("%w: lifecycle.seq must be >= 1", ErrInvalidValue)
	}
	w := NewWireWriterCap(64)
	w.WriteUint64(m.Seq)
	if err := m.Event.encode(w); err != nil {
		return nil, err
	}
	return w.Bytes(), nil
}

// --- Decoding ---

// DecodeMessage decodes a complete logical message payload for op and rejects trailing bytes.
func DecodeMessage(op Opcode, payload []byte) (Message, error) {
	r := NewWireReader(payload)
	var msg Message
	var err error

	//exhaustive:enforce
	switch op {
	case OpcodeHello:
		msg, err = decodeHello(r)
	case OpcodeWelcome:
		msg, err = decodeWelcome(r)
	case OpcodePing:
		msg, err = decodePing(r)
	case OpcodePong:
		msg, err = decodePong(r)
	case OpcodeOk:
		msg = OkMsg{}
	case OpcodeError:
		msg, err = decodeErrorMsg(r)
	case OpcodeTerminalCreate:
		msg, err = decodeTerminalCreate(r)
	case OpcodeTerminalCreateResponse:
		var info TerminalInfo
		info, err = decodeTerminalInfo(r)
		msg = TerminalCreateResponseMsg{Info: info}
	case OpcodeTerminalList:
		msg = TerminalListMsg{}
	case OpcodeTerminalListResponse:
		msg, err = decodeTerminalListResponse(r)
	case OpcodeTerminalClose:
		msg, err = decodeTerminalClose(r)
	case OpcodeTerminalRespawn:
		msg, err = decodeTerminalRespawn(r)
	case OpcodeTerminalRespawnResponse:
		var info TerminalInfo
		info, err = decodeTerminalInfo(r)
		msg = TerminalRespawnResponseMsg{Info: info}
	case OpcodeTerminalSignal:
		msg, err = decodeTerminalSignal(r)
	case OpcodeTerminalWait:
		msg, err = decodeTerminalWait(r)
	case OpcodeTerminalWaitResponse:
		msg, err = decodeTerminalWaitResponse(r)
	case OpcodeTerminalStateChanged:
		msg, err = decodeTerminalStateChanged(r)
	case OpcodeSubscribe:
		msg, err = decodeSubscribe(r)
	case OpcodeSubscribeResponse:
		msg, err = decodeSubscribeResponse(r)
	case OpcodeUnsubscribe:
		var id uint64
		id, err = r.ReadUint64()
		msg = UnsubscribeMsg{TerminalID: id}
	case OpcodeResync:
		msg, err = decodeResync(r)
	case OpcodeSetPriority:
		msg, err = decodeSetPriority(r)
	case OpcodeGridSnapshot:
		msg, err = decodeGridSnapshot(r)
	case OpcodeGridUpdate:
		msg, err = decodeGridUpdate(r)
	case OpcodeInputText:
		msg, err = decodeInputText(r)
	case OpcodeInputKey:
		msg, err = decodeInputKey(r)
	case OpcodeInputPaste:
		msg, err = decodeInputPaste(r)
	case OpcodeInputRaw:
		msg, err = decodeInputRaw(r)
	case OpcodeResize:
		msg, err = decodeResize(r)
	case OpcodeScrollbackGet:
		msg, err = decodeScrollbackGet(r)
	case OpcodeScrollbackPage:
		msg, err = decodeScrollbackPage(r)
	case OpcodeTerminalEvent:
		msg, err = decodeTerminalEventMsg(r)
	case OpcodeInputMouse:
		msg, err = decodeInputMouse(r)
	case OpcodeInputFocus:
		msg, err = decodeInputFocus(r)
	case OpcodeTerminalDescribe:
		msg, err = decodeTerminalDescribe(r)
	case OpcodeTerminalDescribeResponse:
		var details TerminalDetails
		details, err = decodeTerminalDetails(r)
		msg = TerminalDescribeResponseMsg{Details: details}
	case OpcodeTerminalSetLabels:
		msg, err = decodeTerminalSetLabels(r)
	case OpcodeSubscribeLifecycle:
		msg = SubscribeLifecycleMsg{}
	case OpcodeUnsubscribeLifecycle:
		msg = UnsubscribeLifecycleMsg{}
	case OpcodeLifecycleEvent:
		msg, err = decodeLifecycleEventMsg(r)
	}
	if msg == nil && err == nil {
		return nil, fmt.Errorf("%w: 0x%04x", ErrUnknownOpcode, uint16(op))
	}

	if err != nil {
		return nil, err
	}
	if err := r.Finish(); err != nil {
		return nil, err
	}
	return msg, nil
}

func decodeHello(r *WireReader) (HelloMsg, error) {
	minV, err := r.ReadUint16()
	if err != nil {
		return HelloMsg{}, err
	}
	maxV, err := r.ReadUint16()
	if err != nil {
		return HelloMsg{}, err
	}
	caps, err := r.ReadUint64()
	if err != nil {
		return HelloMsg{}, err
	}
	maxPayload, err := r.ReadUint32()
	if err != nil {
		return HelloMsg{}, err
	}
	name, err := r.ReadStrU16("client_name", MaxPeerNameLen)
	if err != nil {
		return HelloMsg{}, err
	}
	return HelloMsg{
		ClientMinVersion:   minV,
		ClientMaxVersion:   maxV,
		Capabilities:       Capabilities(caps),
		MaxFramePayloadLen: maxPayload,
		ClientName:         name,
	}, nil
}

func decodeWelcome(r *WireReader) (WelcomeMsg, error) {
	ver, err := r.ReadUint16()
	if err != nil {
		return WelcomeMsg{}, err
	}
	srvCaps, err := r.ReadUint64()
	if err != nil {
		return WelcomeMsg{}, err
	}
	negCaps, err := r.ReadUint64()
	if err != nil {
		return WelcomeMsg{}, err
	}
	maxPayload, err := r.ReadUint32()
	if err != nil {
		return WelcomeMsg{}, err
	}
	maxPaste, err := r.ReadUint32()
	if err != nil {
		return WelcomeMsg{}, err
	}
	name, err := r.ReadStrU16("server_name", MaxPeerNameLen)
	if err != nil {
		return WelcomeMsg{}, err
	}
	instID, err := r.ReadUint64()
	if err != nil {
		return WelcomeMsg{}, err
	}
	return WelcomeMsg{
		NegotiatedVersion:      ver,
		ServerCapabilities:     Capabilities(srvCaps),
		NegotiatedCapabilities: Capabilities(negCaps),
		MaxFramePayloadLen:     maxPayload,
		MaxPasteLen:            maxPaste,
		ServerName:             name,
		ServerInstanceID:       instID,
	}, nil
}

func decodePing(r *WireReader) (PingMsg, error) {
	nonce, err := r.ReadUint64()
	if err != nil {
		return PingMsg{}, err
	}
	ts, err := r.ReadUint64()
	if err != nil {
		return PingMsg{}, err
	}
	return PingMsg{Nonce: nonce, TimestampUs: ts}, nil
}

func decodePong(r *WireReader) (PongMsg, error) {
	nonce, err := r.ReadUint64()
	if err != nil {
		return PongMsg{}, err
	}
	ts, err := r.ReadUint64()
	if err != nil {
		return PongMsg{}, err
	}
	return PongMsg{Nonce: nonce, TimestampUs: ts}, nil
}

func decodeErrorMsg(r *WireReader) (ErrorMsg, error) {
	rawCode, err := r.ReadUint16()
	if err != nil {
		return ErrorMsg{}, err
	}
	code, err := DecodeErrorCode(rawCode)
	if err != nil {
		return ErrorMsg{}, err
	}
	hasRef, err := r.ReadBool("error.has_terminal_ref")
	if err != nil {
		return ErrorMsg{}, err
	}
	var ref *TerminalRef
	if hasRef {
		tr, err := decodeTerminalRef(r)
		if err != nil {
			return ErrorMsg{}, err
		}
		ref = &tr
	}
	msg, err := r.ReadStrU16("error.message", MaxErrorMsgLen)
	if err != nil {
		return ErrorMsg{}, err
	}
	return ErrorMsg{Code: code, TerminalRef: ref, Message: msg}, nil
}

func decodeTerminalCreate(r *WireReader) (TerminalCreateMsg, error) {
	cols, err := r.ReadUint16()
	if err != nil {
		return TerminalCreateMsg{}, err
	}
	rows, err := r.ReadUint16()
	if err != nil {
		return TerminalCreateMsg{}, err
	}
	if err := ValidateGridDims(cols, rows); err != nil {
		return TerminalCreateMsg{}, err
	}
	argv, cwd, env, err := decodeSpawnParams(r)
	if err != nil {
		return TerminalCreateMsg{}, err
	}
	return TerminalCreateMsg{Cols: cols, Rows: rows, Argv: argv, Cwd: cwd, Env: env}, nil
}

func decodeTerminalListResponse(r *WireReader) (TerminalListResponseMsg, error) {
	count, err := r.ReadUint32()
	if err != nil {
		return TerminalListResponseMsg{}, err
	}
	if int(count) > MaxTerminalListLen || uint64(count) > MaxTerminalListLen {
		return TerminalListResponseMsg{}, fmt.Errorf("%w: terminals count %d > %d", ErrLimitExceeded, count, MaxTerminalListLen)
	}
	list := make([]TerminalInfo, int(count))
	for i := 0; i < int(count); i++ {
		info, err := decodeTerminalInfo(r)
		if err != nil {
			return TerminalListResponseMsg{}, err
		}
		list[i] = info
	}
	return TerminalListResponseMsg{Terminals: list}, nil
}

func decodeTerminalClose(r *WireReader) (TerminalCloseMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return TerminalCloseMsg{}, err
	}
	force, err := r.ReadBool("close.force")
	if err != nil {
		return TerminalCloseMsg{}, err
	}
	return TerminalCloseMsg{Ref: ref, Force: force}, nil
}

func decodeTerminalRespawn(r *WireReader) (TerminalRespawnMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return TerminalRespawnMsg{}, err
	}
	argv, cwd, env, err := decodeSpawnParams(r)
	if err != nil {
		return TerminalRespawnMsg{}, err
	}
	return TerminalRespawnMsg{Ref: ref, Argv: argv, Cwd: cwd, Env: env}, nil
}

func decodeTerminalSignal(r *WireReader) (TerminalSignalMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return TerminalSignalMsg{}, err
	}
	sig, err := decodeSignalSpec(r)
	if err != nil {
		return TerminalSignalMsg{}, err
	}
	return TerminalSignalMsg{Ref: ref, Signal: sig}, nil
}

func decodeTerminalWait(r *WireReader) (TerminalWaitMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return TerminalWaitMsg{}, err
	}
	timeout, err := r.ReadUint32()
	if err != nil {
		return TerminalWaitMsg{}, err
	}
	return TerminalWaitMsg{Ref: ref, TimeoutMs: timeout}, nil
}

func decodeTerminalWaitResponse(r *WireReader) (TerminalWaitResponseMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return TerminalWaitResponseMsg{}, err
	}
	status, err := decodeWaitStatus(r)
	if err != nil {
		return TerminalWaitResponseMsg{}, err
	}
	return TerminalWaitResponseMsg{Ref: ref, Status: status}, nil
}

func decodeTerminalStateChanged(r *WireReader) (TerminalStateChangedMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return TerminalStateChangedMsg{}, err
	}
	state, err := decodeTerminalState(r)
	if err != nil {
		return TerminalStateChangedMsg{}, err
	}
	return TerminalStateChangedMsg{Ref: ref, State: state}, nil
}

func decodeSubscribe(r *WireReader) (SubscribeMsg, error) {
	id, err := r.ReadUint64()
	if err != nil {
		return SubscribeMsg{}, err
	}
	hasInc, err := r.ReadBool("subscribe.has_incarnation")
	if err != nil {
		return SubscribeMsg{}, err
	}
	var inc *uint64
	if hasInc {
		v, err := r.ReadUint64()
		if err != nil {
			return SubscribeMsg{}, err
		}
		inc = &v
	}
	rawPrio, err := r.ReadUint8()
	if err != nil {
		return SubscribeMsg{}, err
	}
	prio, err := DecodePriority(rawPrio)
	if err != nil {
		return SubscribeMsg{}, err
	}
	maxFPS, err := r.ReadUint16()
	if err != nil {
		return SubscribeMsg{}, err
	}
	rawFlags, err := r.ReadUint16()
	if err != nil {
		return SubscribeMsg{}, err
	}
	flags := SubscribeFlags(rawFlags)
	if err := flags.Validate(); err != nil {
		return SubscribeMsg{}, err
	}
	return SubscribeMsg{
		TerminalID:  id,
		Incarnation: inc,
		Priority:    prio,
		MaxFPS:      maxFPS,
		Flags:       flags,
	}, nil
}

func decodeSubscribeResponse(r *WireReader) (SubscribeResponseMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return SubscribeResponseMsg{}, err
	}
	rawPrio, err := r.ReadUint8()
	if err != nil {
		return SubscribeResponseMsg{}, err
	}
	prio, err := DecodePriority(rawPrio)
	if err != nil {
		return SubscribeResponseMsg{}, err
	}
	effFPS, err := r.ReadUint16()
	if err != nil {
		return SubscribeResponseMsg{}, err
	}
	return SubscribeResponseMsg{Ref: ref, Priority: prio, EffectiveMaxFPS: effFPS}, nil
}

func decodeResync(r *WireReader) (ResyncMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return ResyncMsg{}, err
	}
	seq, err := r.ReadUint64()
	if err != nil {
		return ResyncMsg{}, err
	}
	return ResyncMsg{Ref: ref, LastSeenSeq: seq}, nil
}

func decodeSetPriority(r *WireReader) (SetPriorityMsg, error) {
	id, err := r.ReadUint64()
	if err != nil {
		return SetPriorityMsg{}, err
	}
	rawPrio, err := r.ReadUint8()
	if err != nil {
		return SetPriorityMsg{}, err
	}
	prio, err := DecodePriority(rawPrio)
	if err != nil {
		return SetPriorityMsg{}, err
	}
	maxFPS, err := r.ReadUint16()
	if err != nil {
		return SetPriorityMsg{}, err
	}
	return SetPriorityMsg{TerminalID: id, Priority: prio, MaxFPS: maxFPS}, nil
}

func decodeGridSnapshot(r *WireReader) (GridSnapshotMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return GridSnapshotMsg{}, err
	}
	frameSeq, err := r.ReadUint64()
	if err != nil {
		return GridSnapshotMsg{}, err
	}
	if frameSeq == 0 {
		return GridSnapshotMsg{}, fmt.Errorf("%w: frame_seq must be >= 1", ErrInvalidValue)
	}
	cols, err := r.ReadUint16()
	if err != nil {
		return GridSnapshotMsg{}, err
	}
	rows, err := r.ReadUint16()
	if err != nil {
		return GridSnapshotMsg{}, err
	}
	if err := ValidateGridDims(cols, rows); err != nil {
		return GridSnapshotMsg{}, err
	}
	rawScreen, err := r.ReadUint8()
	if err != nil {
		return GridSnapshotMsg{}, err
	}
	screen, err := DecodeScreenBuffer(rawScreen)
	if err != nil {
		return GridSnapshotMsg{}, err
	}
	cursor, err := decodeCursorState(r)
	if err != nil {
		return GridSnapshotMsg{}, err
	}
	modes, err := r.ReadUint32()
	if err != nil {
		return GridSnapshotMsg{}, err
	}
	title, err := r.ReadStrU16("title", MaxTitleLen)
	if err != nil {
		return GridSnapshotMsg{}, err
	}
	sbLines, err := r.ReadUint32()
	if err != nil {
		return GridSnapshotMsg{}, err
	}
	rowsData := make([]GridRow, int(rows))
	for i := 0; i < int(rows); i++ {
		row, err := decodeGridRow(cols, r)
		if err != nil {
			return GridSnapshotMsg{}, err
		}
		rowsData[i] = row
	}
	return GridSnapshotMsg{
		Ref:             ref,
		FrameSeq:        frameSeq,
		Cols:            cols,
		Rows:            rows,
		Screen:          screen,
		Cursor:          cursor,
		Modes:           TerminalModes(modes),
		Title:           title,
		ScrollbackLines: sbLines,
		RowsData:        rowsData,
	}, nil
}

func decodeGridUpdate(r *WireReader) (GridUpdateMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return GridUpdateMsg{}, err
	}
	baseSeq, err := r.ReadUint64()
	if err != nil {
		return GridUpdateMsg{}, err
	}
	frameSeq, err := r.ReadUint64()
	if err != nil {
		return GridUpdateMsg{}, err
	}
	if baseSeq == 0 || frameSeq <= baseSeq {
		return GridUpdateMsg{}, fmt.Errorf("%w: grid update requires 1 <= base_seq (%d) < frame_seq (%d)", ErrInvalidValue, baseSeq, frameSeq)
	}
	cols, err := r.ReadUint16()
	if err != nil {
		return GridUpdateMsg{}, err
	}
	rows, err := r.ReadUint16()
	if err != nil {
		return GridUpdateMsg{}, err
	}
	if err := ValidateGridDims(cols, rows); err != nil {
		return GridUpdateMsg{}, err
	}
	rawScreen, err := r.ReadUint8()
	if err != nil {
		return GridUpdateMsg{}, err
	}
	screen, err := DecodeScreenBuffer(rawScreen)
	if err != nil {
		return GridUpdateMsg{}, err
	}
	cursor, err := decodeCursorState(r)
	if err != nil {
		return GridUpdateMsg{}, err
	}
	modes, err := r.ReadUint32()
	if err != nil {
		return GridUpdateMsg{}, err
	}
	title, err := r.ReadOptStrU16("title", MaxTitleLen)
	if err != nil {
		return GridUpdateMsg{}, err
	}
	sbLines, err := r.ReadUint32()
	if err != nil {
		return GridUpdateMsg{}, err
	}
	dirtyCount, err := r.ReadUint16()
	if err != nil {
		return GridUpdateMsg{}, err
	}
	if dirtyCount > rows {
		return GridUpdateMsg{}, fmt.Errorf("%w: dirty_rows count %d > rows %d", ErrLimitExceeded, dirtyCount, rows)
	}
	dirtyRows := make([]DirtyRow, int(dirtyCount))
	for i := 0; i < int(dirtyCount); i++ {
		rowIdx, err := r.ReadUint16()
		if err != nil {
			return GridUpdateMsg{}, err
		}
		if rowIdx >= rows {
			return GridUpdateMsg{}, fmt.Errorf("%w: dirty row_index %d >= rows %d", ErrInvalidValue, rowIdx, rows)
		}
		row, err := decodeGridRow(cols, r)
		if err != nil {
			return GridUpdateMsg{}, err
		}
		dirtyRows[i] = DirtyRow{RowIndex: rowIdx, Row: row}
	}
	return GridUpdateMsg{
		Ref:             ref,
		BaseSeq:         baseSeq,
		FrameSeq:        frameSeq,
		Cols:            cols,
		Rows:            rows,
		Screen:          screen,
		Cursor:          cursor,
		Modes:           TerminalModes(modes),
		Title:           title,
		ScrollbackLines: sbLines,
		DirtyRows:       dirtyRows,
	}, nil
}

func decodeInputText(r *WireReader) (InputTextMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return InputTextMsg{}, err
	}
	text, err := r.ReadStrU32("input.text", MaxTextInputLen)
	if err != nil {
		return InputTextMsg{}, err
	}
	return InputTextMsg{Ref: ref, Text: text}, nil
}

func decodeInputKey(r *WireReader) (InputKeyMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return InputKeyMsg{}, err
	}
	key, err := decodeKeyCode(r)
	if err != nil {
		return InputKeyMsg{}, err
	}
	rawMod, err := r.ReadUint8()
	if err != nil {
		return InputKeyMsg{}, err
	}
	mods := Modifiers(rawMod)
	if err := mods.Validate(); err != nil {
		return InputKeyMsg{}, err
	}
	rawKind, err := r.ReadUint8()
	if err != nil {
		return InputKeyMsg{}, err
	}
	kind, err := DecodeKeyEventKind(rawKind)
	if err != nil {
		return InputKeyMsg{}, err
	}
	return InputKeyMsg{Ref: ref, Key: key, Modifiers: mods, EventKind: kind}, nil
}

func decodeInputPaste(r *WireReader) (InputPasteMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return InputPasteMsg{}, err
	}
	data, err := r.ReadBytesU32("input.paste", MaxPasteLen)
	if err != nil {
		return InputPasteMsg{}, err
	}
	return InputPasteMsg{Ref: ref, Data: data}, nil
}

func decodeInputRaw(r *WireReader) (InputRawMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return InputRawMsg{}, err
	}
	raw, err := r.ReadBytesU32("input.raw", MaxTextInputLen)
	if err != nil {
		return InputRawMsg{}, err
	}
	return InputRawMsg{Ref: ref, Bytes: raw}, nil
}

func decodeResize(r *WireReader) (ResizeMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return ResizeMsg{}, err
	}
	cols, err := r.ReadUint16()
	if err != nil {
		return ResizeMsg{}, err
	}
	rows, err := r.ReadUint16()
	if err != nil {
		return ResizeMsg{}, err
	}
	if err := ValidateGridDims(cols, rows); err != nil {
		return ResizeMsg{}, err
	}
	cw, err := r.ReadUint16()
	if err != nil {
		return ResizeMsg{}, err
	}
	ch, err := r.ReadUint16()
	if err != nil {
		return ResizeMsg{}, err
	}
	return ResizeMsg{Ref: ref, Cols: cols, Rows: rows, CellWidthPx: cw, CellHeightPx: ch}, nil
}

func decodeScrollbackGet(r *WireReader) (ScrollbackGetMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return ScrollbackGetMsg{}, err
	}
	anchor, err := decodeScrollbackAnchor(r)
	if err != nil {
		return ScrollbackGetMsg{}, err
	}
	limit, err := r.ReadUint16()
	if err != nil {
		return ScrollbackGetMsg{}, err
	}
	if limit == 0 || limit > MaxScrollbackPageRows {
		return ScrollbackGetMsg{}, fmt.Errorf("%w: scrollback.limit %d outside 1..=%d", ErrInvalidValue, limit, MaxScrollbackPageRows)
	}
	return ScrollbackGetMsg{Ref: ref, Anchor: anchor, Limit: limit}, nil
}

func decodeScrollbackPage(r *WireReader) (ScrollbackPageMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return ScrollbackPageMsg{}, err
	}
	totalLines, err := r.ReadUint32()
	if err != nil {
		return ScrollbackPageMsg{}, err
	}
	offsetFromBottom, err := r.ReadUint32()
	if err != nil {
		return ScrollbackPageMsg{}, err
	}
	historyEpoch, err := r.ReadUint64()
	if err != nil {
		return ScrollbackPageMsg{}, err
	}
	if historyEpoch == 0 {
		return ScrollbackPageMsg{}, fmt.Errorf("%w: scrollback.history_epoch must be >= 1", ErrInvalidValue)
	}
	earliestLineID, err := r.ReadUint64()
	if err != nil {
		return ScrollbackPageMsg{}, err
	}
	if earliestLineID == 0 {
		return ScrollbackPageMsg{}, fmt.Errorf("%w: scrollback.earliest_line_id must be >= 1", ErrInvalidValue)
	}
	firstLineID, err := r.ReadUint64()
	if err != nil {
		return ScrollbackPageMsg{}, err
	}
	truncatedLines, err := r.ReadUint64()
	if err != nil {
		return ScrollbackPageMsg{}, err
	}
	rawFlags, err := r.ReadUint16()
	if err != nil {
		return ScrollbackPageMsg{}, err
	}
	flags := ScrollbackPageFlags(rawFlags)
	if err := flags.Validate(); err != nil {
		return ScrollbackPageMsg{}, err
	}
	cols, err := r.ReadUint16()
	if err != nil {
		return ScrollbackPageMsg{}, err
	}
	if err := ValidateGridDims(cols, 1); err != nil {
		return ScrollbackPageMsg{}, err
	}
	count, err := r.ReadUint16()
	if err != nil {
		return ScrollbackPageMsg{}, err
	}
	if count > MaxScrollbackPageRows {
		return ScrollbackPageMsg{}, fmt.Errorf("%w: scrollback.rows %d > %d", ErrLimitExceeded, count, MaxScrollbackPageRows)
	}
	if count == 0 && firstLineID != 0 {
		return ScrollbackPageMsg{}, fmt.Errorf("%w: scrollback.first_line_id must be 0 when rows is empty", ErrInvalidValue)
	}
	if count > 0 && firstLineID == 0 {
		return ScrollbackPageMsg{}, fmt.Errorf("%w: scrollback.first_line_id must be >= 1 when rows is non-empty", ErrInvalidValue)
	}
	rows := make([]GridRow, int(count))
	for i := 0; i < int(count); i++ {
		row, err := decodeGridRow(cols, r)
		if err != nil {
			return ScrollbackPageMsg{}, err
		}
		rows[i] = row
	}
	return ScrollbackPageMsg{
		Ref:              ref,
		TotalLines:       totalLines,
		OffsetFromBottom: offsetFromBottom,
		HistoryEpoch:     historyEpoch,
		EarliestLineID:   earliestLineID,
		FirstLineID:      firstLineID,
		TruncatedLines:   truncatedLines,
		Flags:            flags,
		Cols:             cols,
		Rows:             rows,
	}, nil
}

func decodeTerminalEventMsg(r *WireReader) (TerminalEventMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return TerminalEventMsg{}, err
	}
	seq, err := r.ReadUint64()
	if err != nil {
		return TerminalEventMsg{}, err
	}
	if seq == 0 {
		return TerminalEventMsg{}, fmt.Errorf("%w: event_seq must be >= 1", ErrInvalidValue)
	}
	ev, err := decodeTerminalEvent(r)
	if err != nil {
		return TerminalEventMsg{}, err
	}
	return TerminalEventMsg{Ref: ref, EventSeq: seq, Event: ev}, nil
}

func decodeInputMouse(r *WireReader) (InputMouseMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return InputMouseMsg{}, err
	}
	rawKind, err := r.ReadUint8()
	if err != nil {
		return InputMouseMsg{}, err
	}
	kind, err := DecodeMouseEventKind(rawKind)
	if err != nil {
		return InputMouseMsg{}, err
	}
	btn, err := decodeMouseButton(r)
	if err != nil {
		return InputMouseMsg{}, err
	}
	col, err := r.ReadUint16()
	if err != nil {
		return InputMouseMsg{}, err
	}
	row, err := r.ReadUint16()
	if err != nil {
		return InputMouseMsg{}, err
	}
	rawMod, err := r.ReadUint8()
	if err != nil {
		return InputMouseMsg{}, err
	}
	mods := Modifiers(rawMod)
	if err := mods.Validate(); err != nil {
		return InputMouseMsg{}, err
	}
	return InputMouseMsg{Ref: ref, Kind: kind, Button: btn, Col: col, Row: row, Modifiers: mods}, nil
}

func decodeInputFocus(r *WireReader) (InputFocusMsg, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return InputFocusMsg{}, err
	}
	focused, err := r.ReadBool("focus.focused")
	if err != nil {
		return InputFocusMsg{}, err
	}
	return InputFocusMsg{Ref: ref, Focused: focused}, nil
}

func decodeTerminalDescribe(r *WireReader) (TerminalDescribeMsg, error) {
	id, err := r.ReadUint64()
	if err != nil {
		return TerminalDescribeMsg{}, err
	}
	hasInc, err := r.ReadBool("describe.has_incarnation")
	if err != nil {
		return TerminalDescribeMsg{}, err
	}
	var inc *uint64
	if hasInc {
		v, err := r.ReadUint64()
		if err != nil {
			return TerminalDescribeMsg{}, err
		}
		inc = &v
	}
	return TerminalDescribeMsg{TerminalID: id, Incarnation: inc}, nil
}

func decodeTerminalSetLabels(r *WireReader) (TerminalSetLabelsMsg, error) {
	id, err := r.ReadUint64()
	if err != nil {
		return TerminalSetLabelsMsg{}, err
	}
	hasInc, err := r.ReadBool("set_labels.has_incarnation")
	if err != nil {
		return TerminalSetLabelsMsg{}, err
	}
	var inc *uint64
	if hasInc {
		v, err := r.ReadUint64()
		if err != nil {
			return TerminalSetLabelsMsg{}, err
		}
		inc = &v
	}
	replace, err := r.ReadBool("set_labels.replace")
	if err != nil {
		return TerminalSetLabelsMsg{}, err
	}
	set, err := decodeLabelsMap(r)
	if err != nil {
		return TerminalSetLabelsMsg{}, err
	}
	removeCount, err := r.ReadUint16()
	if err != nil {
		return TerminalSetLabelsMsg{}, err
	}
	if int(removeCount) > MaxLabelsCount {
		return TerminalSetLabelsMsg{}, fmt.Errorf("%w: labels.remove count %d > %d", ErrLimitExceeded, removeCount, MaxLabelsCount)
	}
	remove := make([]string, int(removeCount))
	for i := 0; i < int(removeCount); i++ {
		key, err := r.ReadStrU16("labels.remove[]", MaxLabelKeyLen)
		if err != nil {
			return TerminalSetLabelsMsg{}, err
		}
		if key == "" {
			return TerminalSetLabelsMsg{}, fmt.Errorf("%w: labels.remove[] key must be non-empty", ErrInvalidValue)
		}
		remove[i] = key
	}
	return TerminalSetLabelsMsg{
		TerminalID:  id,
		Incarnation: inc,
		Replace:     replace,
		Set:         set,
		Remove:      remove,
	}, nil
}

func decodeLifecycleEventMsg(r *WireReader) (LifecycleEventMsg, error) {
	seq, err := r.ReadUint64()
	if err != nil {
		return LifecycleEventMsg{}, err
	}
	if seq == 0 {
		return LifecycleEventMsg{}, fmt.Errorf("%w: lifecycle.seq must be >= 1", ErrInvalidValue)
	}
	ev, err := decodeLifecycleEvent(r)
	if err != nil {
		return LifecycleEventMsg{}, err
	}
	return LifecycleEventMsg{Seq: seq, Event: ev}, nil
}

func encodeSpawnParams(w *WireWriter, argv []string, cwd *string, env []EnvVar) error {
	if len(argv) > MaxArgvCount {
		return fmt.Errorf("%w: argv count %d > %d", ErrLimitExceeded, len(argv), MaxArgvCount)
	}
	w.WriteUint16(uint16(len(argv)))
	for _, arg := range argv {
		if err := w.WriteStrU16("argv[]", arg, MaxArgStrLen); err != nil {
			return err
		}
	}
	if err := w.WriteOptStrU16("cwd", cwd, MaxArgStrLen); err != nil {
		return err
	}
	if len(env) > MaxEnvCount {
		return fmt.Errorf("%w: env count %d > %d", ErrLimitExceeded, len(env), MaxEnvCount)
	}
	w.WriteUint16(uint16(len(env)))
	for _, kv := range env {
		if err := w.WriteStrU16("env.key", kv.Key, MaxArgStrLen); err != nil {
			return err
		}
		if err := w.WriteStrU16("env.val", kv.Val, MaxArgStrLen); err != nil {
			return err
		}
	}
	return nil
}

func decodeSpawnParams(r *WireReader) ([]string, *string, []EnvVar, error) {
	argc, err := r.ReadUint16()
	if err != nil {
		return nil, nil, nil, err
	}
	if int(argc) > MaxArgvCount {
		return nil, nil, nil, fmt.Errorf("%w: argv count %d > %d", ErrLimitExceeded, argc, MaxArgvCount)
	}
	argv := make([]string, int(argc))
	for i := 0; i < int(argc); i++ {
		arg, err := r.ReadStrU16("argv[]", MaxArgStrLen)
		if err != nil {
			return nil, nil, nil, err
		}
		argv[i] = arg
	}
	cwd, err := r.ReadOptStrU16("cwd", MaxArgStrLen)
	if err != nil {
		return nil, nil, nil, err
	}
	envc, err := r.ReadUint16()
	if err != nil {
		return nil, nil, nil, err
	}
	if int(envc) > MaxEnvCount {
		return nil, nil, nil, fmt.Errorf("%w: env count %d > %d", ErrLimitExceeded, envc, MaxEnvCount)
	}
	env := make([]EnvVar, int(envc))
	for i := 0; i < int(envc); i++ {
		k, err := r.ReadStrU16("env.key", MaxArgStrLen)
		if err != nil {
			return nil, nil, nil, err
		}
		v, err := r.ReadStrU16("env.val", MaxArgStrLen)
		if err != nil {
			return nil, nil, nil, err
		}
		env[i] = EnvVar{Key: k, Val: v}
	}
	return argv, cwd, env, nil
}
