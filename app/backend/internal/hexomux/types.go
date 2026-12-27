package hexomux

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Protocol limits for message fields and grids.
const (
	MaxGridCols           uint16 = 1024
	MaxGridRows           uint16 = 512
	MaxGraphemeBytes             = 64
	MaxPasteLen                  = 256 * 1024
	MaxTextInputLen              = 64 * 1024
	MaxTitleLen                  = 512
	MaxPeerNameLen               = 128
	MaxErrorMsgLen               = 1024
	MaxHyperlinkURILen           = 2048
	MaxHyperlinkParamLen         = 256
	MaxScrollbackPageRows uint16 = 512
	MaxArgvCount                 = 256
	MaxArgStrLen                 = 4096
	MaxEnvCount                  = 256
	MaxTerminalListLen           = 4096
	MaxLabelsCount               = 128
	MaxLabelKeyLen               = 128
	MaxLabelValLen               = 1024
	MaxCommLen                   = 256
)

// Capabilities is the 64-bit capability bitmask negotiated during HELLO / WELCOME.
type Capabilities uint64

const (
	CapNone               Capabilities = 0
	CapFragmentation      Capabilities = 1 << 0
	CapScrollback         Capabilities = 1 << 1
	CapEventsMouse        Capabilities = 1 << 2
	CapEventsFocus        Capabilities = 1 << 3
	CapEventsHyperlinks   Capabilities = 1 << 4
	CapEventsClipboard    Capabilities = 1 << 5
	CapEventsBell         Capabilities = 1 << 6
	CapEventsProgress     Capabilities = 1 << 7
	CapKittyKeyboard      Capabilities = 1 << 8
	CapSynchronizedOutput Capabilities = 1 << 9
	CapPriorityScheduling Capabilities = 1 << 10
	CapRestorableState    Capabilities = 1 << 11
	CapTerminalMetadata   Capabilities = 1 << 12
	CapOwnershipTakeover  Capabilities = 1 << 13
	CapLifecycleEvents    Capabilities = 1 << 14

	CapV1Base = CapFragmentation |
		CapScrollback |
		CapEventsMouse |
		CapEventsFocus |
		CapEventsHyperlinks |
		CapEventsClipboard |
		CapEventsBell |
		CapEventsProgress |
		CapKittyKeyboard |
		CapSynchronizedOutput |
		CapPriorityScheduling

	CapAllV1 = CapV1Base |
		CapRestorableState |
		CapTerminalMetadata |
		CapOwnershipTakeover |
		CapLifecycleEvents
)

// Contains reports whether all bits in required are set in c.
func (c Capabilities) Contains(required Capabilities) bool {
	return (c & required) == required
}

// Opcode identifies a Wire Protocol v1 message type.
type Opcode uint16

const (
	OpcodeHello                    Opcode = 0x0001
	OpcodeWelcome                  Opcode = 0x0002
	OpcodePing                     Opcode = 0x0003
	OpcodePong                     Opcode = 0x0004
	OpcodeOk                       Opcode = 0x0005
	OpcodeError                    Opcode = 0x0006
	OpcodeTerminalCreate           Opcode = 0x0101
	OpcodeTerminalCreateResponse   Opcode = 0x0102
	OpcodeTerminalList             Opcode = 0x0103
	OpcodeTerminalListResponse     Opcode = 0x0104
	OpcodeTerminalClose            Opcode = 0x0105
	OpcodeTerminalRespawn          Opcode = 0x0106
	OpcodeTerminalRespawnResponse  Opcode = 0x0107
	OpcodeTerminalSignal           Opcode = 0x0108
	OpcodeTerminalWait             Opcode = 0x0109
	OpcodeTerminalWaitResponse     Opcode = 0x010A
	OpcodeTerminalStateChanged     Opcode = 0x010B
	OpcodeSubscribe                Opcode = 0x0201
	OpcodeSubscribeResponse        Opcode = 0x0202
	OpcodeUnsubscribe              Opcode = 0x0203
	OpcodeResync                   Opcode = 0x0204
	OpcodeSetPriority              Opcode = 0x0205
	OpcodeGridSnapshot             Opcode = 0x0301
	OpcodeGridUpdate               Opcode = 0x0302
	OpcodeInputText                Opcode = 0x0401
	OpcodeInputKey                 Opcode = 0x0402
	OpcodeInputPaste               Opcode = 0x0403
	OpcodeInputRaw                 Opcode = 0x0404
	OpcodeResize                   Opcode = 0x0405
	OpcodeScrollbackGet            Opcode = 0x0501
	OpcodeScrollbackPage           Opcode = 0x0502
	OpcodeTerminalEvent            Opcode = 0x0601
	OpcodeInputMouse               Opcode = 0x0602
	OpcodeInputFocus               Opcode = 0x0603
	OpcodeTerminalDescribe         Opcode = 0x0701
	OpcodeTerminalDescribeResponse Opcode = 0x0702
	OpcodeTerminalSetLabels        Opcode = 0x0703
	OpcodeSubscribeLifecycle       Opcode = 0x0801
	OpcodeUnsubscribeLifecycle     Opcode = 0x0802
	OpcodeLifecycleEvent           Opcode = 0x0803
)

// DecodeOpcode validates a raw u16 opcode against frozen v1 opcodes.
func DecodeOpcode(raw uint16) (Opcode, error) {
	op := Opcode(raw)
	//exhaustive:enforce
	switch op {
	case OpcodeHello,
		OpcodeWelcome,
		OpcodePing,
		OpcodePong,
		OpcodeOk,
		OpcodeError,
		OpcodeTerminalCreate,
		OpcodeTerminalCreateResponse,
		OpcodeTerminalList,
		OpcodeTerminalListResponse,
		OpcodeTerminalClose,
		OpcodeTerminalRespawn,
		OpcodeTerminalRespawnResponse,
		OpcodeTerminalSignal,
		OpcodeTerminalWait,
		OpcodeTerminalWaitResponse,
		OpcodeTerminalStateChanged,
		OpcodeSubscribe,
		OpcodeSubscribeResponse,
		OpcodeUnsubscribe,
		OpcodeResync,
		OpcodeSetPriority,
		OpcodeGridSnapshot,
		OpcodeGridUpdate,
		OpcodeInputText,
		OpcodeInputKey,
		OpcodeInputPaste,
		OpcodeInputRaw,
		OpcodeResize,
		OpcodeScrollbackGet,
		OpcodeScrollbackPage,
		OpcodeTerminalEvent,
		OpcodeInputMouse,
		OpcodeInputFocus,
		OpcodeTerminalDescribe,
		OpcodeTerminalDescribeResponse,
		OpcodeTerminalSetLabels,
		OpcodeSubscribeLifecycle,
		OpcodeUnsubscribeLifecycle,
		OpcodeLifecycleEvent:
		return op, nil
	}
	return 0, fmt.Errorf("%w: 0x%04x", ErrUnknownOpcode, raw)
}

// String returns the canonical wire name of the opcode.
func (op Opcode) String() string {
	//exhaustive:enforce
	switch op {
	case OpcodeHello:
		return "HELLO"
	case OpcodeWelcome:
		return "WELCOME"
	case OpcodePing:
		return "PING"
	case OpcodePong:
		return "PONG"
	case OpcodeOk:
		return "OK"
	case OpcodeError:
		return "ERROR"
	case OpcodeTerminalCreate:
		return "TERMINAL_CREATE"
	case OpcodeTerminalCreateResponse:
		return "TERMINAL_CREATE_RESPONSE"
	case OpcodeTerminalList:
		return "TERMINAL_LIST"
	case OpcodeTerminalListResponse:
		return "TERMINAL_LIST_RESPONSE"
	case OpcodeTerminalClose:
		return "TERMINAL_CLOSE"
	case OpcodeTerminalRespawn:
		return "TERMINAL_RESPAWN"
	case OpcodeTerminalRespawnResponse:
		return "TERMINAL_RESPAWN_RESPONSE"
	case OpcodeTerminalSignal:
		return "TERMINAL_SIGNAL"
	case OpcodeTerminalWait:
		return "TERMINAL_WAIT"
	case OpcodeTerminalWaitResponse:
		return "TERMINAL_WAIT_RESPONSE"
	case OpcodeTerminalStateChanged:
		return "TERMINAL_STATE_CHANGED"
	case OpcodeSubscribe:
		return "SUBSCRIBE"
	case OpcodeSubscribeResponse:
		return "SUBSCRIBE_RESPONSE"
	case OpcodeUnsubscribe:
		return "UNSUBSCRIBE"
	case OpcodeResync:
		return "RESYNC"
	case OpcodeSetPriority:
		return "SET_PRIORITY"
	case OpcodeGridSnapshot:
		return "GRID_SNAPSHOT"
	case OpcodeGridUpdate:
		return "GRID_UPDATE"
	case OpcodeInputText:
		return "INPUT_TEXT"
	case OpcodeInputKey:
		return "INPUT_KEY"
	case OpcodeInputPaste:
		return "INPUT_PASTE"
	case OpcodeInputRaw:
		return "INPUT_RAW"
	case OpcodeResize:
		return "RESIZE"
	case OpcodeScrollbackGet:
		return "SCROLLBACK_GET"
	case OpcodeScrollbackPage:
		return "SCROLLBACK_PAGE"
	case OpcodeTerminalEvent:
		return "TERMINAL_EVENT"
	case OpcodeInputMouse:
		return "INPUT_MOUSE"
	case OpcodeInputFocus:
		return "INPUT_FOCUS"
	case OpcodeTerminalDescribe:
		return "TERMINAL_DESCRIBE"
	case OpcodeTerminalDescribeResponse:
		return "TERMINAL_DESCRIBE_RESPONSE"
	case OpcodeTerminalSetLabels:
		return "TERMINAL_SET_LABELS"
	case OpcodeSubscribeLifecycle:
		return "SUBSCRIBE_LIFECYCLE"
	case OpcodeUnsubscribeLifecycle:
		return "UNSUBSCRIBE_LIFECYCLE"
	case OpcodeLifecycleEvent:
		return "LIFECYCLE_EVENT"
	}
	return fmt.Sprintf("Opcode(0x%04x)", uint16(op))
}

var opcodeByName = map[string]Opcode{
	"HELLO":                      OpcodeHello,
	"WELCOME":                    OpcodeWelcome,
	"PING":                       OpcodePing,
	"PONG":                       OpcodePong,
	"OK":                         OpcodeOk,
	"ERROR":                      OpcodeError,
	"TERMINAL_CREATE":            OpcodeTerminalCreate,
	"TERMINAL_CREATE_RESPONSE":   OpcodeTerminalCreateResponse,
	"TERMINAL_LIST":              OpcodeTerminalList,
	"TERMINAL_LIST_RESPONSE":     OpcodeTerminalListResponse,
	"TERMINAL_CLOSE":             OpcodeTerminalClose,
	"TERMINAL_RESPAWN":           OpcodeTerminalRespawn,
	"TERMINAL_RESPAWN_RESPONSE":  OpcodeTerminalRespawnResponse,
	"TERMINAL_SIGNAL":            OpcodeTerminalSignal,
	"TERMINAL_WAIT":              OpcodeTerminalWait,
	"TERMINAL_WAIT_RESPONSE":     OpcodeTerminalWaitResponse,
	"TERMINAL_STATE_CHANGED":     OpcodeTerminalStateChanged,
	"SUBSCRIBE":                  OpcodeSubscribe,
	"SUBSCRIBE_RESPONSE":         OpcodeSubscribeResponse,
	"UNSUBSCRIBE":                OpcodeUnsubscribe,
	"RESYNC":                     OpcodeResync,
	"SET_PRIORITY":               OpcodeSetPriority,
	"GRID_SNAPSHOT":              OpcodeGridSnapshot,
	"GRID_UPDATE":                OpcodeGridUpdate,
	"INPUT_TEXT":                 OpcodeInputText,
	"INPUT_KEY":                  OpcodeInputKey,
	"INPUT_PASTE":                OpcodeInputPaste,
	"INPUT_RAW":                  OpcodeInputRaw,
	"RESIZE":                     OpcodeResize,
	"SCROLLBACK_GET":             OpcodeScrollbackGet,
	"SCROLLBACK_PAGE":            OpcodeScrollbackPage,
	"TERMINAL_EVENT":             OpcodeTerminalEvent,
	"INPUT_MOUSE":                OpcodeInputMouse,
	"INPUT_FOCUS":                OpcodeInputFocus,
	"TERMINAL_DESCRIBE":          OpcodeTerminalDescribe,
	"TERMINAL_DESCRIBE_RESPONSE": OpcodeTerminalDescribeResponse,
	"TERMINAL_SET_LABELS":        OpcodeTerminalSetLabels,
	"SUBSCRIBE_LIFECYCLE":        OpcodeSubscribeLifecycle,
	"UNSUBSCRIBE_LIFECYCLE":      OpcodeUnsubscribeLifecycle,
	"LIFECYCLE_EVENT":            OpcodeLifecycleEvent,
}

// ParseOpcode parses a canonical opcode name into Opcode.
func ParseOpcode(s string) (Opcode, error) {
	if op, ok := opcodeByName[strings.ToUpper(strings.TrimSpace(s))]; ok {
		return op, nil
	}
	return 0, fmt.Errorf("%w: %q", ErrUnknownOpcode, s)
}

// ErrorCode identifies wire-level error codes returned in ERROR messages.
type ErrorCode uint16

const (
	ErrorInternal                ErrorCode = 1
	ErrorUnsupportedVersion      ErrorCode = 2
	ErrorInvalidFrame            ErrorCode = 3
	ErrorInvalidOpcode           ErrorCode = 4
	ErrorCapabilityNotNegotiated ErrorCode = 5
	ErrorTerminalNotFound        ErrorCode = 6
	ErrorIncarnationMismatch     ErrorCode = 7
	ErrorInvalidArgument         ErrorCode = 8
	ErrorLimitExceeded           ErrorCode = 9
	ErrorTerminalExited          ErrorCode = 10
	ErrorReadOnly                ErrorCode = 11
)

// DecodeErrorCode validates a raw u16 error code.
func DecodeErrorCode(raw uint16) (ErrorCode, error) {
	c := ErrorCode(raw)
	//exhaustive:enforce
	switch c {
	case ErrorInternal,
		ErrorUnsupportedVersion,
		ErrorInvalidFrame,
		ErrorInvalidOpcode,
		ErrorCapabilityNotNegotiated,
		ErrorTerminalNotFound,
		ErrorIncarnationMismatch,
		ErrorInvalidArgument,
		ErrorLimitExceeded,
		ErrorTerminalExited,
		ErrorReadOnly:
		return c, nil
	}
	return 0, fmt.Errorf("%w: unknown error code %d", ErrInvalidValue, raw)
}

// String returns the canonical HMXP v1 ErrorCode name.
func (c ErrorCode) String() string {
	//exhaustive:enforce
	switch c {
	case ErrorInternal:
		return "Internal"
	case ErrorUnsupportedVersion:
		return "UnsupportedVersion"
	case ErrorInvalidFrame:
		return "InvalidFrame"
	case ErrorInvalidOpcode:
		return "InvalidOpcode"
	case ErrorCapabilityNotNegotiated:
		return "CapabilityNotNegotiated"
	case ErrorTerminalNotFound:
		return "TerminalNotFound"
	case ErrorIncarnationMismatch:
		return "IncarnationMismatch"
	case ErrorInvalidArgument:
		return "InvalidArgument"
	case ErrorLimitExceeded:
		return "LimitExceeded"
	case ErrorTerminalExited:
		return "TerminalExited"
	case ErrorReadOnly:
		return "ReadOnly"
	}
	return fmt.Sprintf("ErrorCode(%d)", uint16(c))
}

// ParseErrorCode parses a canonical ErrorCode name.
func ParseErrorCode(s string) (ErrorCode, error) {
	switch s {
	case "Internal":
		return ErrorInternal, nil
	case "UnsupportedVersion":
		return ErrorUnsupportedVersion, nil
	case "InvalidFrame":
		return ErrorInvalidFrame, nil
	case "InvalidOpcode":
		return ErrorInvalidOpcode, nil
	case "CapabilityNotNegotiated":
		return ErrorCapabilityNotNegotiated, nil
	case "TerminalNotFound":
		return ErrorTerminalNotFound, nil
	case "IncarnationMismatch":
		return ErrorIncarnationMismatch, nil
	case "InvalidArgument":
		return ErrorInvalidArgument, nil
	case "LimitExceeded":
		return ErrorLimitExceeded, nil
	case "TerminalExited":
		return ErrorTerminalExited, nil
	case "ReadOnly":
		return ErrorReadOnly, nil
	default:
		return 0, fmt.Errorf("%w: unknown error code %q", ErrInvalidValue, s)
	}
}

// WireError represents an ERROR frame returned by hexomuxd and implements Go's error interface.
type WireError struct {
	Code        ErrorCode
	TerminalRef *TerminalRef
	Message     string
}

// Error formats the WireError as a human-readable string.
func (e *WireError) Error() string {
	if e.TerminalRef != nil {
		return fmt.Sprintf("hexomux error %s (terminal=%d#%d): %s", e.Code, e.TerminalRef.TerminalID, e.TerminalRef.Incarnation, e.Message)
	}
	return fmt.Sprintf("hexomux error %s: %s", e.Code, e.Message)
}

// TerminalRef is the versioned opaque handle identifying a terminal incarnation.
type TerminalRef struct {
	TerminalID  uint64
	Incarnation uint64
}

func (r TerminalRef) encode(w *WireWriter) {
	w.WriteUint64(r.TerminalID)
	w.WriteUint64(r.Incarnation)
}

func decodeTerminalRef(rd *WireReader) (TerminalRef, error) {
	id, err := rd.ReadUint64()
	if err != nil {
		return TerminalRef{}, err
	}
	inc, err := rd.ReadUint64()
	if err != nil {
		return TerminalRef{}, err
	}
	return TerminalRef{TerminalID: id, Incarnation: inc}, nil
}

// TerminalStateKind identifies the lifecycle state tag of a terminal.
type TerminalStateKind uint8

const (
	TerminalStateRunning    TerminalStateKind = 0
	TerminalStateExited     TerminalStateKind = 1
	TerminalStateRestorable TerminalStateKind = 2
)

// DecodeTerminalStateKind validates a raw u8 TerminalState tag.
func DecodeTerminalStateKind(raw uint8) (TerminalStateKind, error) {
	k := TerminalStateKind(raw)
	//exhaustive:enforce
	switch k {
	case TerminalStateRunning, TerminalStateExited, TerminalStateRestorable:
		return k, nil
	}
	return 0, fmt.Errorf("%w: unknown terminal_state tag %d", ErrInvalidValue, raw)
}

// String returns the canonical lowercase name.
func (k TerminalStateKind) String() string {
	//exhaustive:enforce
	switch k {
	case TerminalStateRunning:
		return "running"
	case TerminalStateExited:
		return "exited"
	case TerminalStateRestorable:
		return "restorable"
	}
	return fmt.Sprintf("TerminalStateKind(%d)", uint8(k))
}

// ParseTerminalStateKind parses a canonical TerminalStateKind name.
func ParseTerminalStateKind(s string) (TerminalStateKind, error) {
	switch s {
	case "running":
		return TerminalStateRunning, nil
	case "exited":
		return TerminalStateExited, nil
	case "restorable":
		return TerminalStateRestorable, nil
	default:
		return 0, fmt.Errorf("%w: unknown terminal state %q", ErrInvalidValue, s)
	}
}

// TerminalState represents the lifecycle state of a terminal.
type TerminalState struct {
	Kind     TerminalStateKind
	ExitCode *int32
	Signal   *uint32
}

func (s TerminalState) encode(w *WireWriter) error {
	//exhaustive:enforce
	switch s.Kind {
	case TerminalStateRunning:
		w.WriteUint8(0)
		return nil
	case TerminalStateExited:
		w.WriteUint8(1)
		if s.ExitCode != nil {
			w.WriteBool(true)
			w.WriteInt32(*s.ExitCode)
		} else {
			w.WriteBool(false)
		}
		if s.Signal != nil {
			w.WriteBool(true)
			w.WriteUint32(*s.Signal)
		} else {
			w.WriteBool(false)
		}
		return nil
	case TerminalStateRestorable:
		w.WriteUint8(2)
		return nil
	}
	return fmt.Errorf("%w: unknown terminal_state kind %d", ErrInvalidValue, s.Kind)
}

func decodeTerminalState(r *WireReader) (TerminalState, error) {
	raw, err := r.ReadUint8()
	if err != nil {
		return TerminalState{}, err
	}
	kind, err := DecodeTerminalStateKind(raw)
	if err != nil {
		return TerminalState{}, err
	}
	//exhaustive:enforce
	switch kind {
	case TerminalStateRunning:
		return TerminalState{Kind: TerminalStateRunning}, nil
	case TerminalStateExited:
		hasCode, err := r.ReadBool("exit_code_present")
		if err != nil {
			return TerminalState{}, err
		}
		var code *int32
		if hasCode {
			c, err := r.ReadInt32()
			if err != nil {
				return TerminalState{}, err
			}
			code = &c
		}
		hasSig, err := r.ReadBool("signal_present")
		if err != nil {
			return TerminalState{}, err
		}
		var sig *uint32
		if hasSig {
			s, err := r.ReadUint32()
			if err != nil {
				return TerminalState{}, err
			}
			sig = &s
		}
		return TerminalState{Kind: TerminalStateExited, ExitCode: code, Signal: sig}, nil
	case TerminalStateRestorable:
		return TerminalState{Kind: TerminalStateRestorable}, nil
	}
	return TerminalState{}, fmt.Errorf("%w: unknown terminal_state kind %d", ErrInvalidValue, kind)
}

// TerminalInfo holds summary metadata for a terminal instance.
type TerminalInfo struct {
	Ref         TerminalRef
	Cols        uint16
	Rows        uint16
	State       TerminalState
	Title       string
	CreatedAtMs uint64
}

func (info TerminalInfo) encode(w *WireWriter) error {
	if err := ValidateGridDims(info.Cols, info.Rows); err != nil {
		return err
	}
	info.Ref.encode(w)
	w.WriteUint16(info.Cols)
	w.WriteUint16(info.Rows)
	if err := info.State.encode(w); err != nil {
		return err
	}
	if err := w.WriteStrU16("title", info.Title, MaxTitleLen); err != nil {
		return err
	}
	w.WriteUint64(info.CreatedAtMs)
	return nil
}

func decodeTerminalInfo(r *WireReader) (TerminalInfo, error) {
	ref, err := decodeTerminalRef(r)
	if err != nil {
		return TerminalInfo{}, err
	}
	cols, err := r.ReadUint16()
	if err != nil {
		return TerminalInfo{}, err
	}
	rows, err := r.ReadUint16()
	if err != nil {
		return TerminalInfo{}, err
	}
	if err := ValidateGridDims(cols, rows); err != nil {
		return TerminalInfo{}, err
	}
	state, err := decodeTerminalState(r)
	if err != nil {
		return TerminalInfo{}, err
	}
	title, err := r.ReadStrU16("title", MaxTitleLen)
	if err != nil {
		return TerminalInfo{}, err
	}
	createdAt, err := r.ReadUint64()
	if err != nil {
		return TerminalInfo{}, err
	}
	return TerminalInfo{
		Ref:         ref,
		Cols:        cols,
		Rows:        rows,
		State:       state,
		Title:       title,
		CreatedAtMs: createdAt,
	}, nil
}

// SignalKind identifies a POSIX signal tag in TERMINAL_SIGNAL.
type SignalKind uint8

const (
	SignalSigInt  SignalKind = 1
	SignalSigTerm SignalKind = 2
	SignalSigKill SignalKind = 3
	SignalSigHup  SignalKind = 4
	SignalSigQuit SignalKind = 5
	SignalSigStop SignalKind = 6
	SignalSigCont SignalKind = 7
	SignalSigUsr1 SignalKind = 8
	SignalSigUsr2 SignalKind = 9
	SignalRaw     SignalKind = 255
)

// DecodeSignalKind validates a raw u8 SignalKind tag.
func DecodeSignalKind(raw uint8) (SignalKind, error) {
	k := SignalKind(raw)
	//exhaustive:enforce
	switch k {
	case SignalSigInt,
		SignalSigTerm,
		SignalSigKill,
		SignalSigHup,
		SignalSigQuit,
		SignalSigStop,
		SignalSigCont,
		SignalSigUsr1,
		SignalSigUsr2,
		SignalRaw:
		return k, nil
	}
	return 0, fmt.Errorf("%w: unknown signal tag %d", ErrInvalidValue, raw)
}

// String returns the canonical signal name.
func (k SignalKind) String() string {
	//exhaustive:enforce
	switch k {
	case SignalSigInt:
		return "SIGINT"
	case SignalSigTerm:
		return "SIGTERM"
	case SignalSigKill:
		return "SIGKILL"
	case SignalSigHup:
		return "SIGHUP"
	case SignalSigQuit:
		return "SIGQUIT"
	case SignalSigStop:
		return "SIGSTOP"
	case SignalSigCont:
		return "SIGCONT"
	case SignalSigUsr1:
		return "SIGUSR1"
	case SignalSigUsr2:
		return "SIGUSR2"
	case SignalRaw:
		return "RAW"
	}
	return fmt.Sprintf("SignalKind(%d)", uint8(k))
}

// ParseSignalKind parses a canonical signal name into SignalKind.
func ParseSignalKind(s string) (SignalKind, error) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "SIGINT":
		return SignalSigInt, nil
	case "SIGTERM":
		return SignalSigTerm, nil
	case "SIGKILL":
		return SignalSigKill, nil
	case "SIGHUP":
		return SignalSigHup, nil
	case "SIGQUIT":
		return SignalSigQuit, nil
	case "SIGSTOP":
		return SignalSigStop, nil
	case "SIGCONT":
		return SignalSigCont, nil
	case "SIGUSR1":
		return SignalSigUsr1, nil
	case "SIGUSR2":
		return SignalSigUsr2, nil
	case "RAW":
		return SignalRaw, nil
	default:
		return 0, fmt.Errorf("%w: unknown signal %q", ErrInvalidValue, s)
	}
}

// SignalSpec carries a SignalKind plus the raw signal number when Kind == SignalRaw.
type SignalSpec struct {
	Kind SignalKind
	Raw  uint32
}

func (s SignalSpec) encode(w *WireWriter) error {
	if _, err := DecodeSignalKind(uint8(s.Kind)); err != nil {
		return err
	}
	w.WriteUint8(uint8(s.Kind))
	if s.Kind == SignalRaw {
		w.WriteUint32(s.Raw)
	}
	return nil
}

func decodeSignalSpec(r *WireReader) (SignalSpec, error) {
	rawTag, err := r.ReadUint8()
	if err != nil {
		return SignalSpec{}, err
	}
	kind, err := DecodeSignalKind(rawTag)
	if err != nil {
		return SignalSpec{}, err
	}
	if kind == SignalRaw {
		num, err := r.ReadUint32()
		if err != nil {
			return SignalSpec{}, err
		}
		return SignalSpec{Kind: SignalRaw, Raw: num}, nil
	}
	return SignalSpec{Kind: kind}, nil
}

// WaitStatusKind identifies the outcome tag of TERMINAL_WAIT_RESPONSE.
type WaitStatusKind uint8

const (
	WaitRunning  WaitStatusKind = 0
	WaitExited   WaitStatusKind = 1
	WaitTimedOut WaitStatusKind = 2
)

// DecodeWaitStatusKind validates a raw u8 WaitStatusKind tag.
func DecodeWaitStatusKind(raw uint8) (WaitStatusKind, error) {
	k := WaitStatusKind(raw)
	//exhaustive:enforce
	switch k {
	case WaitRunning, WaitExited, WaitTimedOut:
		return k, nil
	}
	return 0, fmt.Errorf("%w: unknown wait_status tag %d", ErrInvalidValue, raw)
}

// String returns the canonical WaitStatusKind string.
func (k WaitStatusKind) String() string {
	//exhaustive:enforce
	switch k {
	case WaitRunning:
		return "running"
	case WaitExited:
		return "exited"
	case WaitTimedOut:
		return "timedOut"
	}
	return fmt.Sprintf("WaitStatusKind(%d)", uint8(k))
}

// ParseWaitStatusKind parses a canonical WaitStatusKind string.
func ParseWaitStatusKind(s string) (WaitStatusKind, error) {
	switch s {
	case "running":
		return WaitRunning, nil
	case "exited":
		return WaitExited, nil
	case "timedOut":
		return WaitTimedOut, nil
	default:
		return 0, fmt.Errorf("%w: unknown wait status %q", ErrInvalidValue, s)
	}
}

// WaitStatus is the outcome returned by TERMINAL_WAIT_RESPONSE.
type WaitStatus struct {
	Kind     WaitStatusKind
	ExitCode *int32
	Signal   *uint32
}

func (ws WaitStatus) encode(w *WireWriter) error {
	//exhaustive:enforce
	switch ws.Kind {
	case WaitRunning:
		w.WriteUint8(0)
		return nil
	case WaitExited:
		w.WriteUint8(1)
		if ws.ExitCode != nil {
			w.WriteBool(true)
			w.WriteInt32(*ws.ExitCode)
		} else {
			w.WriteBool(false)
		}
		if ws.Signal != nil {
			w.WriteBool(true)
			w.WriteUint32(*ws.Signal)
		} else {
			w.WriteBool(false)
		}
		return nil
	case WaitTimedOut:
		w.WriteUint8(2)
		return nil
	}
	return fmt.Errorf("%w: unknown wait_status kind %d", ErrInvalidValue, ws.Kind)
}

func decodeWaitStatus(r *WireReader) (WaitStatus, error) {
	raw, err := r.ReadUint8()
	if err != nil {
		return WaitStatus{}, err
	}
	kind, err := DecodeWaitStatusKind(raw)
	if err != nil {
		return WaitStatus{}, err
	}
	//exhaustive:enforce
	switch kind {
	case WaitRunning:
		return WaitStatus{Kind: WaitRunning}, nil
	case WaitExited:
		hasCode, err := r.ReadBool("exit_code_present")
		if err != nil {
			return WaitStatus{}, err
		}
		var code *int32
		if hasCode {
			c, err := r.ReadInt32()
			if err != nil {
				return WaitStatus{}, err
			}
			code = &c
		}
		hasSig, err := r.ReadBool("signal_present")
		if err != nil {
			return WaitStatus{}, err
		}
		var sig *uint32
		if hasSig {
			s, err := r.ReadUint32()
			if err != nil {
				return WaitStatus{}, err
			}
			sig = &s
		}
		return WaitStatus{Kind: WaitExited, ExitCode: code, Signal: sig}, nil
	case WaitTimedOut:
		return WaitStatus{Kind: WaitTimedOut}, nil
	}
	return WaitStatus{}, fmt.Errorf("%w: unknown wait_status kind %d", ErrInvalidValue, kind)
}

// Priority is the scheduling priority for a terminal subscription.
type Priority uint8

const (
	PriorityHigh   Priority = 0
	PriorityNormal Priority = 1
	PriorityLow    Priority = 2
	PriorityPaused Priority = 3
)

// DecodePriority validates a raw u8 priority byte.
func DecodePriority(raw uint8) (Priority, error) {
	p := Priority(raw)
	//exhaustive:enforce
	switch p {
	case PriorityHigh, PriorityNormal, PriorityLow, PriorityPaused:
		return p, nil
	}
	return 0, fmt.Errorf("%w: unknown priority %d", ErrInvalidValue, raw)
}

// String returns the canonical JSON priority string.
func (p Priority) String() string {
	//exhaustive:enforce
	switch p {
	case PriorityHigh:
		return "high"
	case PriorityNormal:
		return "normal"
	case PriorityLow:
		return "low"
	case PriorityPaused:
		return "paused"
	}
	return fmt.Sprintf("Priority(%d)", uint8(p))
}

// ParsePriority parses a canonical priority string.
func ParsePriority(s string) (Priority, error) {
	switch s {
	case "high":
		return PriorityHigh, nil
	case "normal":
		return PriorityNormal, nil
	case "low":
		return PriorityLow, nil
	case "paused":
		return PriorityPaused, nil
	default:
		return 0, fmt.Errorf("%w: unknown priority %q", ErrInvalidValue, s)
	}
}

// SubscribeFlags represents bitflags on SUBSCRIBE.
type SubscribeFlags uint16

const (
	SubscribeFlagsNone              SubscribeFlags = 0
	SubscribeRequestInitialSnapshot SubscribeFlags = 0x0001
	SubscribeIncludeEvents          SubscribeFlags = 0x0002
	SubscribeReadOnly               SubscribeFlags = 0x0004
	SubscribeTakeOwnership          SubscribeFlags = 0x0008

	knownSubscribeFlagsMask = SubscribeRequestInitialSnapshot |
		SubscribeIncludeEvents |
		SubscribeReadOnly |
		SubscribeTakeOwnership
)

// Validate rejects unknown SubscribeFlags bits.
func (f SubscribeFlags) Validate() error {
	if (f & ^knownSubscribeFlagsMask) != 0 {
		return fmt.Errorf("%w: unknown subscribe flags 0x%04x", ErrInvalidValue, uint16(f))
	}
	return nil
}

// ScreenBuffer identifies the active screen buffer in grid frames.
type ScreenBuffer uint8

const (
	ScreenNormal    ScreenBuffer = 0
	ScreenAlternate ScreenBuffer = 1
)

// DecodeScreenBuffer validates a raw u8 screen kind byte.
func DecodeScreenBuffer(raw uint8) (ScreenBuffer, error) {
	s := ScreenBuffer(raw)
	//exhaustive:enforce
	switch s {
	case ScreenNormal, ScreenAlternate:
		return s, nil
	}
	return 0, fmt.Errorf("%w: unknown screen kind %d", ErrInvalidValue, raw)
}

// String returns the canonical ScreenBuffer string.
func (s ScreenBuffer) String() string {
	//exhaustive:enforce
	switch s {
	case ScreenNormal:
		return "normal"
	case ScreenAlternate:
		return "alternate"
	}
	return fmt.Sprintf("ScreenBuffer(%d)", uint8(s))
}

// ParseScreenBuffer parses a canonical ScreenBuffer string.
func ParseScreenBuffer(s string) (ScreenBuffer, error) {
	switch s {
	case "normal":
		return ScreenNormal, nil
	case "alternate":
		return ScreenAlternate, nil
	default:
		return 0, fmt.Errorf("%w: unknown screen buffer %q", ErrInvalidValue, s)
	}
}

// CursorShape identifies the cursor presentation style.
type CursorShape uint8

const (
	CursorBlock       CursorShape = 0
	CursorUnderline   CursorShape = 1
	CursorBar         CursorShape = 2
	CursorHollowBlock CursorShape = 3
)

// DecodeCursorShape validates a raw u8 cursor shape byte.
func DecodeCursorShape(raw uint8) (CursorShape, error) {
	c := CursorShape(raw)
	//exhaustive:enforce
	switch c {
	case CursorBlock, CursorUnderline, CursorBar, CursorHollowBlock:
		return c, nil
	}
	return 0, fmt.Errorf("%w: unknown cursor shape %d", ErrInvalidValue, raw)
}

// String returns the canonical CursorShape string.
func (c CursorShape) String() string {
	//exhaustive:enforce
	switch c {
	case CursorBlock:
		return "block"
	case CursorUnderline:
		return "underline"
	case CursorBar:
		return "bar"
	case CursorHollowBlock:
		return "hollowBlock"
	}
	return fmt.Sprintf("CursorShape(%d)", uint8(c))
}

// ParseCursorShape parses a canonical CursorShape string.
func ParseCursorShape(s string) (CursorShape, error) {
	switch s {
	case "block":
		return CursorBlock, nil
	case "underline":
		return CursorUnderline, nil
	case "bar":
		return CursorBar, nil
	case "hollowBlock":
		return CursorHollowBlock, nil
	default:
		return 0, fmt.Errorf("%w: unknown cursor shape %q", ErrInvalidValue, s)
	}
}

// CursorState holds cursor coordinates and presentation state (7 bytes on wire).
type CursorState struct {
	Col      uint16
	Row      uint16
	Visible  bool
	Shape    CursorShape
	Blinking bool
}

func (c CursorState) encode(w *WireWriter) error {
	if _, err := DecodeCursorShape(uint8(c.Shape)); err != nil {
		return err
	}
	w.WriteUint16(c.Col)
	w.WriteUint16(c.Row)
	w.WriteBool(c.Visible)
	w.WriteUint8(uint8(c.Shape))
	w.WriteBool(c.Blinking)
	return nil
}

func decodeCursorState(r *WireReader) (CursorState, error) {
	col, err := r.ReadUint16()
	if err != nil {
		return CursorState{}, err
	}
	row, err := r.ReadUint16()
	if err != nil {
		return CursorState{}, err
	}
	visible, err := r.ReadBool("cursor.visible")
	if err != nil {
		return CursorState{}, err
	}
	rawShape, err := r.ReadUint8()
	if err != nil {
		return CursorState{}, err
	}
	shape, err := DecodeCursorShape(rawShape)
	if err != nil {
		return CursorState{}, err
	}
	blinking, err := r.ReadBool("cursor.blinking")
	if err != nil {
		return CursorState{}, err
	}
	return CursorState{
		Col:      col,
		Row:      row,
		Visible:  visible,
		Shape:    shape,
		Blinking: blinking,
	}, nil
}

// TerminalModes is the active terminal mode bitmask carried in grid frames.
type TerminalModes uint32

const (
	ModeNone                  TerminalModes = 0
	ModeAutoWrap              TerminalModes = 1 << 0
	ModeOriginMode            TerminalModes = 1 << 1
	ModeApplicationCursorKeys TerminalModes = 1 << 2
	ModeApplicationKeypad     TerminalModes = 1 << 3
	ModeBracketedPaste        TerminalModes = 1 << 4
	ModeFocusReporting        TerminalModes = 1 << 5
	ModeMouseX10              TerminalModes = 1 << 6
	ModeMouseButtonEvent      TerminalModes = 1 << 7
	ModeMouseAnyEvent         TerminalModes = 1 << 8
	ModeMouseSGRExt           TerminalModes = 1 << 9
	ModeAltScreen             TerminalModes = 1 << 10
	ModeSynchronizedOutput    TerminalModes = 1 << 11
	ModeReverseVideo          TerminalModes = 1 << 12
	ModeInsertMode            TerminalModes = 1 << 13
	ModeLinefeedNewline       TerminalModes = 1 << 14
	ModeKittyKeyboardActive   TerminalModes = 1 << 15
)

// KeyCodeKind identifies the tag of a KeyCode in INPUT_KEY.
type KeyCodeKind uint8

const (
	KeyChar      KeyCodeKind = 1
	KeyEnter     KeyCodeKind = 2
	KeyTab       KeyCodeKind = 3
	KeyBackspace KeyCodeKind = 4
	KeyEscape    KeyCodeKind = 5
	KeyUp        KeyCodeKind = 6
	KeyDown      KeyCodeKind = 7
	KeyLeft      KeyCodeKind = 8
	KeyRight     KeyCodeKind = 9
	KeyHome      KeyCodeKind = 10
	KeyEnd       KeyCodeKind = 11
	KeyPageUp    KeyCodeKind = 12
	KeyPageDown  KeyCodeKind = 13
	KeyInsert    KeyCodeKind = 14
	KeyDelete    KeyCodeKind = 15
	KeyF         KeyCodeKind = 16
	KeyNull      KeyCodeKind = 17
)

// DecodeKeyCodeKind validates a raw u8 KeyCode tag.
func DecodeKeyCodeKind(raw uint8) (KeyCodeKind, error) {
	k := KeyCodeKind(raw)
	//exhaustive:enforce
	switch k {
	case KeyChar,
		KeyEnter,
		KeyTab,
		KeyBackspace,
		KeyEscape,
		KeyUp,
		KeyDown,
		KeyLeft,
		KeyRight,
		KeyHome,
		KeyEnd,
		KeyPageUp,
		KeyPageDown,
		KeyInsert,
		KeyDelete,
		KeyF,
		KeyNull:
		return k, nil
	}
	return 0, fmt.Errorf("%w: unknown key_code tag %d", ErrInvalidValue, raw)
}

// String returns the canonical KeyCodeKind name.
func (k KeyCodeKind) String() string {
	//exhaustive:enforce
	switch k {
	case KeyChar:
		return "Char"
	case KeyEnter:
		return "Enter"
	case KeyTab:
		return "Tab"
	case KeyBackspace:
		return "Backspace"
	case KeyEscape:
		return "Escape"
	case KeyUp:
		return "Up"
	case KeyDown:
		return "Down"
	case KeyLeft:
		return "Left"
	case KeyRight:
		return "Right"
	case KeyHome:
		return "Home"
	case KeyEnd:
		return "End"
	case KeyPageUp:
		return "PageUp"
	case KeyPageDown:
		return "PageDown"
	case KeyInsert:
		return "Insert"
	case KeyDelete:
		return "Delete"
	case KeyF:
		return "F"
	case KeyNull:
		return "Null"
	}
	return fmt.Sprintf("KeyCodeKind(%d)", uint8(k))
}

// ParseKeyCodeKind parses a canonical KeyCodeKind name.
func ParseKeyCodeKind(s string) (KeyCodeKind, error) {
	switch s {
	case "Char":
		return KeyChar, nil
	case "Enter":
		return KeyEnter, nil
	case "Tab":
		return KeyTab, nil
	case "Backspace":
		return KeyBackspace, nil
	case "Escape":
		return KeyEscape, nil
	case "Up":
		return KeyUp, nil
	case "Down":
		return KeyDown, nil
	case "Left":
		return KeyLeft, nil
	case "Right":
		return KeyRight, nil
	case "Home":
		return KeyHome, nil
	case "End":
		return KeyEnd, nil
	case "PageUp":
		return KeyPageUp, nil
	case "PageDown":
		return KeyPageDown, nil
	case "Insert":
		return KeyInsert, nil
	case "Delete":
		return KeyDelete, nil
	case "F":
		return KeyF, nil
	case "Null":
		return KeyNull, nil
	default:
		return 0, fmt.Errorf("%w: unknown key_code kind %q", ErrInvalidValue, s)
	}
}

// KeyCode represents a logical key in INPUT_KEY.
type KeyCode struct {
	Kind KeyCodeKind
	Char rune
	FNum uint8
}

// ParseKeyCode parses a named key ("Enter", "Up", "F12", "Null") or single Unicode character ("a") into KeyCode.
func ParseKeyCode(s string) (KeyCode, error) {
	if s == "" {
		return KeyCode{}, fmt.Errorf("%w: empty key code", ErrInvalidValue)
	}
	if strings.HasPrefix(s, "F") && len(s) >= 2 {
		if n, err := strconv.Atoi(s[1:]); err == nil && n >= 1 && n <= 35 {
			return KeyCode{Kind: KeyF, FNum: uint8(n)}, nil
		}
	}
	if kind, err := ParseKeyCodeKind(s); err == nil && kind != KeyChar && kind != KeyF {
		return KeyCode{Kind: kind}, nil
	}
	runes := []rune(s)
	if len(runes) == 1 {
		return KeyCode{Kind: KeyChar, Char: runes[0]}, nil
	}
	return KeyCode{}, fmt.Errorf("%w: unknown key code %q", ErrInvalidValue, s)
}

func (k KeyCode) encode(w *WireWriter) error {
	//exhaustive:enforce
	switch k.Kind {
	case KeyChar:
		w.WriteUint8(uint8(KeyChar))
		w.WriteUint32(uint32(k.Char))
		return nil
	case KeyEnter, KeyTab, KeyBackspace, KeyEscape, KeyUp, KeyDown, KeyLeft, KeyRight,
		KeyHome, KeyEnd, KeyPageUp, KeyPageDown, KeyInsert, KeyDelete, KeyNull:
		w.WriteUint8(uint8(k.Kind))
		return nil
	case KeyF:
		if k.FNum == 0 || k.FNum > 35 {
			return fmt.Errorf("%w: function key F%d out of range 1..=35", ErrInvalidValue, k.FNum)
		}
		w.WriteUint8(uint8(KeyF))
		w.WriteUint8(k.FNum)
		return nil
	}
	return fmt.Errorf("%w: unknown key_code kind %d", ErrInvalidValue, k.Kind)
}

func decodeKeyCode(r *WireReader) (KeyCode, error) {
	raw, err := r.ReadUint8()
	if err != nil {
		return KeyCode{}, err
	}
	kind, err := DecodeKeyCodeKind(raw)
	if err != nil {
		return KeyCode{}, err
	}
	//exhaustive:enforce
	switch kind {
	case KeyChar:
		scalar, err := r.ReadUint32()
		if err != nil {
			return KeyCode{}, err
		}
		ch, err := decodeUnicodeScalar("key.char", scalar)
		if err != nil {
			return KeyCode{}, err
		}
		return KeyCode{Kind: KeyChar, Char: ch}, nil
	case KeyEnter, KeyTab, KeyBackspace, KeyEscape, KeyUp, KeyDown, KeyLeft, KeyRight,
		KeyHome, KeyEnd, KeyPageUp, KeyPageDown, KeyInsert, KeyDelete, KeyNull:
		return KeyCode{Kind: kind}, nil
	case KeyF:
		n, err := r.ReadUint8()
		if err != nil {
			return KeyCode{}, err
		}
		if n == 0 || n > 35 {
			return KeyCode{}, fmt.Errorf("%w: function key F%d out of range 1..=35", ErrInvalidValue, n)
		}
		return KeyCode{Kind: KeyF, FNum: n}, nil
	}
	return KeyCode{}, fmt.Errorf("%w: unknown key_code kind %d", ErrInvalidValue, kind)
}

// Modifiers represents keyboard and pointer modifier bitflags.
type Modifiers uint8

const (
	ModifierNone     Modifiers = 0
	ModifierShift    Modifiers = 1 << 0
	ModifierAlt      Modifiers = 1 << 1
	ModifierCtrl     Modifiers = 1 << 2
	ModifierSuper    Modifiers = 1 << 3
	ModifierMeta     Modifiers = 1 << 4
	ModifierCapsLock Modifiers = 1 << 5
	ModifierNumLock  Modifiers = 1 << 6

	knownModifiersMask = Modifiers((1 << 7) - 1)
)

// Validate rejects unknown modifier bits.
func (m Modifiers) Validate() error {
	if (m & ^knownModifiersMask) != 0 {
		return fmt.Errorf("%w: unknown modifier bit in 0x%02x", ErrInvalidValue, uint8(m))
	}
	return nil
}

// KeyEventKind identifies the key transition in INPUT_KEY.
type KeyEventKind uint8

const (
	KeyPress   KeyEventKind = 0
	KeyRepeat  KeyEventKind = 1
	KeyRelease KeyEventKind = 2
)

// DecodeKeyEventKind validates a raw u8 KeyEventKind byte.
func DecodeKeyEventKind(raw uint8) (KeyEventKind, error) {
	k := KeyEventKind(raw)
	//exhaustive:enforce
	switch k {
	case KeyPress, KeyRepeat, KeyRelease:
		return k, nil
	}
	return 0, fmt.Errorf("%w: unknown key_event_kind %d", ErrInvalidValue, raw)
}

// String returns the canonical KeyEventKind string.
func (k KeyEventKind) String() string {
	//exhaustive:enforce
	switch k {
	case KeyPress:
		return "press"
	case KeyRepeat:
		return "repeat"
	case KeyRelease:
		return "release"
	}
	return fmt.Sprintf("KeyEventKind(%d)", uint8(k))
}

// ParseKeyEventKind parses a canonical KeyEventKind string.
func ParseKeyEventKind(s string) (KeyEventKind, error) {
	switch s {
	case "press":
		return KeyPress, nil
	case "repeat":
		return KeyRepeat, nil
	case "release":
		return KeyRelease, nil
	default:
		return 0, fmt.Errorf("%w: unknown key event kind %q", ErrInvalidValue, s)
	}
}

// ClipboardTarget identifies the clipboard selection in OSC 52 events.
type ClipboardTarget uint8

const (
	ClipboardMain      ClipboardTarget = 0
	ClipboardPrimary   ClipboardTarget = 1
	ClipboardSecondary ClipboardTarget = 2
)

// DecodeClipboardTarget validates a raw u8 ClipboardTarget byte.
func DecodeClipboardTarget(raw uint8) (ClipboardTarget, error) {
	t := ClipboardTarget(raw)
	//exhaustive:enforce
	switch t {
	case ClipboardMain, ClipboardPrimary, ClipboardSecondary:
		return t, nil
	}
	return 0, fmt.Errorf("%w: unknown clipboard_target %d", ErrInvalidValue, raw)
}

// String returns the canonical ClipboardTarget string.
func (t ClipboardTarget) String() string {
	//exhaustive:enforce
	switch t {
	case ClipboardMain:
		return "clipboard"
	case ClipboardPrimary:
		return "primary"
	case ClipboardSecondary:
		return "secondary"
	}
	return fmt.Sprintf("ClipboardTarget(%d)", uint8(t))
}

// ParseClipboardTarget parses a canonical ClipboardTarget string.
func ParseClipboardTarget(s string) (ClipboardTarget, error) {
	switch s {
	case "clipboard":
		return ClipboardMain, nil
	case "primary":
		return ClipboardPrimary, nil
	case "secondary":
		return ClipboardSecondary, nil
	default:
		return 0, fmt.Errorf("%w: unknown clipboard target %q", ErrInvalidValue, s)
	}
}

// ProgressState identifies OSC 9;4 progress indicator states.
type ProgressState uint8

const (
	ProgressHidden        ProgressState = 0
	ProgressNormal        ProgressState = 1
	ProgressError         ProgressState = 2
	ProgressIndeterminate ProgressState = 3
	ProgressPaused        ProgressState = 4
)

// DecodeProgressState validates a raw u8 ProgressState byte.
func DecodeProgressState(raw uint8) (ProgressState, error) {
	p := ProgressState(raw)
	//exhaustive:enforce
	switch p {
	case ProgressHidden, ProgressNormal, ProgressError, ProgressIndeterminate, ProgressPaused:
		return p, nil
	}
	return 0, fmt.Errorf("%w: unknown progress_state %d", ErrInvalidValue, raw)
}

// String returns the canonical ProgressState string.
func (p ProgressState) String() string {
	//exhaustive:enforce
	switch p {
	case ProgressHidden:
		return "hidden"
	case ProgressNormal:
		return "normal"
	case ProgressError:
		return "error"
	case ProgressIndeterminate:
		return "indeterminate"
	case ProgressPaused:
		return "paused"
	}
	return fmt.Sprintf("ProgressState(%d)", uint8(p))
}

// ParseProgressState parses a canonical ProgressState string.
func ParseProgressState(s string) (ProgressState, error) {
	switch s {
	case "hidden":
		return ProgressHidden, nil
	case "normal":
		return ProgressNormal, nil
	case "error":
		return ProgressError, nil
	case "indeterminate":
		return ProgressIndeterminate, nil
	case "paused":
		return ProgressPaused, nil
	default:
		return 0, fmt.Errorf("%w: unknown progress state %q", ErrInvalidValue, s)
	}
}

// MouseTrackingMode identifies mouse reporting modes in MouseModeChanged.
type MouseTrackingMode uint8

const (
	MouseTrackingOff         MouseTrackingMode = 0
	MouseTrackingX10         MouseTrackingMode = 1
	MouseTrackingButtonEvent MouseTrackingMode = 2
	MouseTrackingAnyEvent    MouseTrackingMode = 3
)

// DecodeMouseTrackingMode validates a raw u8 MouseTrackingMode byte.
func DecodeMouseTrackingMode(raw uint8) (MouseTrackingMode, error) {
	m := MouseTrackingMode(raw)
	//exhaustive:enforce
	switch m {
	case MouseTrackingOff, MouseTrackingX10, MouseTrackingButtonEvent, MouseTrackingAnyEvent:
		return m, nil
	}
	return 0, fmt.Errorf("%w: unknown mouse_tracking_mode %d", ErrInvalidValue, raw)
}

// String returns the canonical MouseTrackingMode string.
func (m MouseTrackingMode) String() string {
	//exhaustive:enforce
	switch m {
	case MouseTrackingOff:
		return "off"
	case MouseTrackingX10:
		return "x10"
	case MouseTrackingButtonEvent:
		return "buttonEvent"
	case MouseTrackingAnyEvent:
		return "anyEvent"
	}
	return fmt.Sprintf("MouseTrackingMode(%d)", uint8(m))
}

// ParseMouseTrackingMode parses a canonical MouseTrackingMode string.
func ParseMouseTrackingMode(s string) (MouseTrackingMode, error) {
	switch s {
	case "off":
		return MouseTrackingOff, nil
	case "x10":
		return MouseTrackingX10, nil
	case "buttonEvent":
		return MouseTrackingButtonEvent, nil
	case "anyEvent":
		return MouseTrackingAnyEvent, nil
	default:
		return 0, fmt.Errorf("%w: unknown mouse tracking mode %q", ErrInvalidValue, s)
	}
}

// MouseEventKind identifies mouse actions in INPUT_MOUSE.
type MouseEventKind uint8

const (
	MousePress       MouseEventKind = 0
	MouseRelease     MouseEventKind = 1
	MouseMove        MouseEventKind = 2
	MouseScrollUp    MouseEventKind = 3
	MouseScrollDown  MouseEventKind = 4
	MouseScrollLeft  MouseEventKind = 5
	MouseScrollRight MouseEventKind = 6
)

// DecodeMouseEventKind validates a raw u8 MouseEventKind byte.
func DecodeMouseEventKind(raw uint8) (MouseEventKind, error) {
	m := MouseEventKind(raw)
	//exhaustive:enforce
	switch m {
	case MousePress, MouseRelease, MouseMove, MouseScrollUp, MouseScrollDown, MouseScrollLeft, MouseScrollRight:
		return m, nil
	}
	return 0, fmt.Errorf("%w: unknown mouse_event_kind %d", ErrInvalidValue, raw)
}

// String returns the canonical MouseEventKind string.
func (m MouseEventKind) String() string {
	//exhaustive:enforce
	switch m {
	case MousePress:
		return "press"
	case MouseRelease:
		return "release"
	case MouseMove:
		return "move"
	case MouseScrollUp:
		return "scrollUp"
	case MouseScrollDown:
		return "scrollDown"
	case MouseScrollLeft:
		return "scrollLeft"
	case MouseScrollRight:
		return "scrollRight"
	}
	return fmt.Sprintf("MouseEventKind(%d)", uint8(m))
}

// ParseMouseEventKind parses a canonical MouseEventKind string.
func ParseMouseEventKind(s string) (MouseEventKind, error) {
	switch s {
	case "press":
		return MousePress, nil
	case "release":
		return MouseRelease, nil
	case "move":
		return MouseMove, nil
	case "scrollUp":
		return MouseScrollUp, nil
	case "scrollDown":
		return MouseScrollDown, nil
	case "scrollLeft":
		return MouseScrollLeft, nil
	case "scrollRight":
		return MouseScrollRight, nil
	default:
		return 0, fmt.Errorf("%w: unknown mouse event kind %q", ErrInvalidValue, s)
	}
}

// MouseButtonKind identifies a mouse button tag in INPUT_MOUSE.
type MouseButtonKind uint8

const (
	MouseButtonNone   MouseButtonKind = 0
	MouseButtonLeft   MouseButtonKind = 1
	MouseButtonMiddle MouseButtonKind = 2
	MouseButtonRight  MouseButtonKind = 3
	MouseButtonExtra  MouseButtonKind = 4
)

// DecodeMouseButtonKind validates a raw u8 MouseButtonKind byte.
func DecodeMouseButtonKind(raw uint8) (MouseButtonKind, error) {
	b := MouseButtonKind(raw)
	//exhaustive:enforce
	switch b {
	case MouseButtonNone, MouseButtonLeft, MouseButtonMiddle, MouseButtonRight, MouseButtonExtra:
		return b, nil
	}
	return 0, fmt.Errorf("%w: unknown mouse_button tag %d", ErrInvalidValue, raw)
}

// String returns the canonical MouseButtonKind string.
func (b MouseButtonKind) String() string {
	//exhaustive:enforce
	switch b {
	case MouseButtonNone:
		return "none"
	case MouseButtonLeft:
		return "left"
	case MouseButtonMiddle:
		return "middle"
	case MouseButtonRight:
		return "right"
	case MouseButtonExtra:
		return "extra"
	}
	return fmt.Sprintf("MouseButtonKind(%d)", uint8(b))
}

// ParseMouseButtonKind parses a canonical MouseButtonKind string.
func ParseMouseButtonKind(s string) (MouseButtonKind, error) {
	switch s {
	case "none":
		return MouseButtonNone, nil
	case "left":
		return MouseButtonLeft, nil
	case "middle":
		return MouseButtonMiddle, nil
	case "right":
		return MouseButtonRight, nil
	case "extra":
		return MouseButtonExtra, nil
	default:
		return 0, fmt.Errorf("%w: unknown mouse button %q", ErrInvalidValue, s)
	}
}

// MouseButton represents a mouse button identifier in INPUT_MOUSE.
type MouseButton struct {
	Kind  MouseButtonKind
	Extra uint8
}

// ParseMouseButton parses "none", "left", "middle", "right", or "extra:<n>".
func ParseMouseButton(s string) (MouseButton, error) {
	if strings.HasPrefix(s, "extra:") {
		n, err := strconv.ParseUint(strings.TrimPrefix(s, "extra:"), 10, 8)
		if err != nil {
			return MouseButton{}, fmt.Errorf("%w: invalid extra mouse button %q", ErrInvalidValue, s)
		}
		return MouseButton{Kind: MouseButtonExtra, Extra: uint8(n)}, nil
	}
	k, err := ParseMouseButtonKind(s)
	if err != nil {
		return MouseButton{}, err
	}
	if k == MouseButtonExtra {
		return MouseButton{}, fmt.Errorf("%w: extra mouse button requires extra:<n>", ErrInvalidValue)
	}
	return MouseButton{Kind: k}, nil
}

func (b MouseButton) encode(w *WireWriter) error {
	if _, err := DecodeMouseButtonKind(uint8(b.Kind)); err != nil {
		return err
	}
	w.WriteUint8(uint8(b.Kind))
	if b.Kind == MouseButtonExtra {
		w.WriteUint8(b.Extra)
	}
	return nil
}

func decodeMouseButton(r *WireReader) (MouseButton, error) {
	raw, err := r.ReadUint8()
	if err != nil {
		return MouseButton{}, err
	}
	kind, err := DecodeMouseButtonKind(raw)
	if err != nil {
		return MouseButton{}, err
	}
	if kind == MouseButtonExtra {
		n, err := r.ReadUint8()
		if err != nil {
			return MouseButton{}, err
		}
		return MouseButton{Kind: MouseButtonExtra, Extra: n}, nil
	}
	return MouseButton{Kind: kind}, nil
}

// TerminalEventKind identifies ordered one-shot terminal event variants.
type TerminalEventKind uint8

const (
	TerminalEventBell             TerminalEventKind = 1
	TerminalEventClipboardSet     TerminalEventKind = 2
	TerminalEventProgress         TerminalEventKind = 3
	TerminalEventHyperlinkDefine  TerminalEventKind = 4
	TerminalEventFocusChanged     TerminalEventKind = 5
	TerminalEventMouseModeChanged TerminalEventKind = 6
	TerminalEventOwnershipChanged TerminalEventKind = 7
)

// DecodeTerminalEventKind validates a raw u8 TerminalEvent tag.
func DecodeTerminalEventKind(raw uint8) (TerminalEventKind, error) {
	k := TerminalEventKind(raw)
	//exhaustive:enforce
	switch k {
	case TerminalEventBell,
		TerminalEventClipboardSet,
		TerminalEventProgress,
		TerminalEventHyperlinkDefine,
		TerminalEventFocusChanged,
		TerminalEventMouseModeChanged,
		TerminalEventOwnershipChanged:
		return k, nil
	}
	return 0, fmt.Errorf("%w: unknown terminal_event tag %d", ErrInvalidValue, raw)
}

// String returns the canonical JSON event type string.
func (k TerminalEventKind) String() string {
	//exhaustive:enforce
	switch k {
	case TerminalEventBell:
		return "bell"
	case TerminalEventClipboardSet:
		return "clipboardSet"
	case TerminalEventProgress:
		return "progress"
	case TerminalEventHyperlinkDefine:
		return "hyperlinkDefine"
	case TerminalEventFocusChanged:
		return "focusChanged"
	case TerminalEventMouseModeChanged:
		return "mouseModeChanged"
	case TerminalEventOwnershipChanged:
		return "ownershipChanged"
	}
	return fmt.Sprintf("TerminalEventKind(%d)", uint8(k))
}

// ParseTerminalEventKind parses a canonical TerminalEventKind string.
func ParseTerminalEventKind(s string) (TerminalEventKind, error) {
	switch s {
	case "bell":
		return TerminalEventBell, nil
	case "clipboardSet":
		return TerminalEventClipboardSet, nil
	case "progress":
		return TerminalEventProgress, nil
	case "hyperlinkDefine":
		return TerminalEventHyperlinkDefine, nil
	case "focusChanged":
		return TerminalEventFocusChanged, nil
	case "mouseModeChanged":
		return TerminalEventMouseModeChanged, nil
	case "ownershipChanged":
		return TerminalEventOwnershipChanged, nil
	default:
		return 0, fmt.Errorf("%w: unknown terminal event kind %q", ErrInvalidValue, s)
	}
}

// TerminalEvent represents a capability-gated ordered one-shot terminal event.
type TerminalEvent struct {
	Kind           TerminalEventKind
	Target         ClipboardTarget
	Data           []byte
	ProgressState  ProgressState
	Percent        uint8
	HyperlinkID    uint32
	URI            string
	IDParam        *string
	Focused        bool
	Tracking       MouseTrackingMode
	SGREncoding    bool
	OwnerConnected bool
	IsOwner        bool
}

// RequiredCapability returns the capability bit required by this event variant.
func (e TerminalEvent) RequiredCapability() Capabilities {
	//exhaustive:enforce
	switch e.Kind {
	case TerminalEventBell:
		return CapEventsBell
	case TerminalEventClipboardSet:
		return CapEventsClipboard
	case TerminalEventProgress:
		return CapEventsProgress
	case TerminalEventHyperlinkDefine:
		return CapEventsHyperlinks
	case TerminalEventFocusChanged:
		return CapEventsFocus
	case TerminalEventMouseModeChanged:
		return CapEventsMouse
	case TerminalEventOwnershipChanged:
		return CapOwnershipTakeover
	}
	return CapNone
}

func (e TerminalEvent) encode(w *WireWriter) error {
	//exhaustive:enforce
	switch e.Kind {
	case TerminalEventBell:
		w.WriteUint8(uint8(TerminalEventBell))
		return nil
	case TerminalEventClipboardSet:
		if _, err := DecodeClipboardTarget(uint8(e.Target)); err != nil {
			return err
		}
		w.WriteUint8(uint8(TerminalEventClipboardSet))
		w.WriteUint8(uint8(e.Target))
		if err := w.WriteBytesU32("clipboard.data", e.Data, MaxPasteLen); err != nil {
			return err
		}
		return nil
	case TerminalEventProgress:
		if _, err := DecodeProgressState(uint8(e.ProgressState)); err != nil {
			return err
		}
		if e.Percent > 100 {
			return fmt.Errorf("%w: progress.percent %d > 100", ErrInvalidValue, e.Percent)
		}
		w.WriteUint8(uint8(TerminalEventProgress))
		w.WriteUint8(uint8(e.ProgressState))
		w.WriteUint8(e.Percent)
		return nil
	case TerminalEventHyperlinkDefine:
		if e.HyperlinkID == 0 {
			return fmt.Errorf("%w: hyperlink_id must be non-zero", ErrInvalidValue)
		}
		w.WriteUint8(uint8(TerminalEventHyperlinkDefine))
		w.WriteUint32(e.HyperlinkID)
		if err := w.WriteStrU16("hyperlink.uri", e.URI, MaxHyperlinkURILen); err != nil {
			return err
		}
		if err := w.WriteOptStrU16("hyperlink.id_param", e.IDParam, MaxHyperlinkParamLen); err != nil {
			return err
		}
		return nil
	case TerminalEventFocusChanged:
		w.WriteUint8(uint8(TerminalEventFocusChanged))
		w.WriteBool(e.Focused)
		return nil
	case TerminalEventMouseModeChanged:
		if _, err := DecodeMouseTrackingMode(uint8(e.Tracking)); err != nil {
			return err
		}
		w.WriteUint8(uint8(TerminalEventMouseModeChanged))
		w.WriteUint8(uint8(e.Tracking))
		w.WriteBool(e.SGREncoding)
		return nil
	case TerminalEventOwnershipChanged:
		if e.IsOwner && !e.OwnerConnected {
			return fmt.Errorf("%w: is_owner cannot be true when owner_connected is false", ErrInvalidValue)
		}
		w.WriteUint8(uint8(TerminalEventOwnershipChanged))
		w.WriteBool(e.OwnerConnected)
		w.WriteBool(e.IsOwner)
		return nil
	}
	return fmt.Errorf("%w: unknown terminal_event kind %d", ErrInvalidValue, e.Kind)
}

func decodeTerminalEvent(r *WireReader) (TerminalEvent, error) {
	raw, err := r.ReadUint8()
	if err != nil {
		return TerminalEvent{}, err
	}
	kind, err := DecodeTerminalEventKind(raw)
	if err != nil {
		return TerminalEvent{}, err
	}
	//exhaustive:enforce
	switch kind {
	case TerminalEventBell:
		return TerminalEvent{Kind: TerminalEventBell}, nil
	case TerminalEventClipboardSet:
		rawTarget, err := r.ReadUint8()
		if err != nil {
			return TerminalEvent{}, err
		}
		target, err := DecodeClipboardTarget(rawTarget)
		if err != nil {
			return TerminalEvent{}, err
		}
		data, err := r.ReadBytesU32("clipboard.data", MaxPasteLen)
		if err != nil {
			return TerminalEvent{}, err
		}
		return TerminalEvent{Kind: TerminalEventClipboardSet, Target: target, Data: data}, nil
	case TerminalEventProgress:
		rawState, err := r.ReadUint8()
		if err != nil {
			return TerminalEvent{}, err
		}
		state, err := DecodeProgressState(rawState)
		if err != nil {
			return TerminalEvent{}, err
		}
		pct, err := r.ReadUint8()
		if err != nil {
			return TerminalEvent{}, err
		}
		if pct > 100 {
			return TerminalEvent{}, fmt.Errorf("%w: progress.percent %d > 100", ErrInvalidValue, pct)
		}
		return TerminalEvent{Kind: TerminalEventProgress, ProgressState: state, Percent: pct}, nil
	case TerminalEventHyperlinkDefine:
		linkID, err := r.ReadUint32()
		if err != nil {
			return TerminalEvent{}, err
		}
		if linkID == 0 {
			return TerminalEvent{}, fmt.Errorf("%w: hyperlink_id must be non-zero", ErrInvalidValue)
		}
		uri, err := r.ReadStrU16("hyperlink.uri", MaxHyperlinkURILen)
		if err != nil {
			return TerminalEvent{}, err
		}
		idParam, err := r.ReadOptStrU16("hyperlink.id_param", MaxHyperlinkParamLen)
		if err != nil {
			return TerminalEvent{}, err
		}
		return TerminalEvent{
			Kind:        TerminalEventHyperlinkDefine,
			HyperlinkID: linkID,
			URI:         uri,
			IDParam:     idParam,
		}, nil
	case TerminalEventFocusChanged:
		focused, err := r.ReadBool("focus.focused")
		if err != nil {
			return TerminalEvent{}, err
		}
		return TerminalEvent{Kind: TerminalEventFocusChanged, Focused: focused}, nil
	case TerminalEventMouseModeChanged:
		rawTracking, err := r.ReadUint8()
		if err != nil {
			return TerminalEvent{}, err
		}
		tracking, err := DecodeMouseTrackingMode(rawTracking)
		if err != nil {
			return TerminalEvent{}, err
		}
		sgr, err := r.ReadBool("mouse.sgr_encoding")
		if err != nil {
			return TerminalEvent{}, err
		}
		return TerminalEvent{Kind: TerminalEventMouseModeChanged, Tracking: tracking, SGREncoding: sgr}, nil
	case TerminalEventOwnershipChanged:
		ownerConnected, err := r.ReadBool("ownership.owner_connected")
		if err != nil {
			return TerminalEvent{}, err
		}
		isOwner, err := r.ReadBool("ownership.is_owner")
		if err != nil {
			return TerminalEvent{}, err
		}
		if isOwner && !ownerConnected {
			return TerminalEvent{}, fmt.Errorf("%w: is_owner cannot be true when owner_connected is false", ErrInvalidValue)
		}
		return TerminalEvent{
			Kind:           TerminalEventOwnershipChanged,
			OwnerConnected: ownerConnected,
			IsOwner:        isOwner,
		}, nil
	}
	return TerminalEvent{}, fmt.Errorf("%w: unknown terminal_event kind %d", ErrInvalidValue, kind)
}

// ScrollbackAnchorKind identifies the positioning mode of a SCROLLBACK_GET query.
type ScrollbackAnchorKind uint8

const (
	ScrollbackAnchorOffsetFromBottom ScrollbackAnchorKind = 0
	ScrollbackAnchorBeforeLineID     ScrollbackAnchorKind = 1
	ScrollbackAnchorFromLineID       ScrollbackAnchorKind = 2
)

// DecodeScrollbackAnchorKind validates a raw u8 ScrollbackAnchor tag.
func DecodeScrollbackAnchorKind(raw uint8) (ScrollbackAnchorKind, error) {
	k := ScrollbackAnchorKind(raw)
	//exhaustive:enforce
	switch k {
	case ScrollbackAnchorOffsetFromBottom, ScrollbackAnchorBeforeLineID, ScrollbackAnchorFromLineID:
		return k, nil
	}
	return 0, fmt.Errorf("%w: unknown scrollback.anchor tag %d", ErrInvalidValue, raw)
}

// String returns the canonical JSON ScrollbackAnchorKind string.
func (k ScrollbackAnchorKind) String() string {
	//exhaustive:enforce
	switch k {
	case ScrollbackAnchorOffsetFromBottom:
		return "offsetFromBottom"
	case ScrollbackAnchorBeforeLineID:
		return "beforeLineId"
	case ScrollbackAnchorFromLineID:
		return "fromLineId"
	}
	return fmt.Sprintf("ScrollbackAnchorKind(%d)", uint8(k))
}

// ParseScrollbackAnchorKind parses a canonical ScrollbackAnchorKind string.
func ParseScrollbackAnchorKind(s string) (ScrollbackAnchorKind, error) {
	switch s {
	case "offsetFromBottom":
		return ScrollbackAnchorOffsetFromBottom, nil
	case "beforeLineId":
		return ScrollbackAnchorBeforeLineID, nil
	case "fromLineId":
		return ScrollbackAnchorFromLineID, nil
	default:
		return 0, fmt.Errorf("%w: unknown scrollback anchor kind %q", ErrInvalidValue, s)
	}
}

// ScrollbackAnchor positions a SCROLLBACK_GET history query.
type ScrollbackAnchor struct {
	Kind   ScrollbackAnchorKind
	Offset uint32
	LineID uint64
}

func (a ScrollbackAnchor) encode(w *WireWriter) error {
	//exhaustive:enforce
	switch a.Kind {
	case ScrollbackAnchorOffsetFromBottom:
		w.WriteUint8(0)
		w.WriteUint32(a.Offset)
		return nil
	case ScrollbackAnchorBeforeLineID:
		if a.LineID == 0 {
			return fmt.Errorf("%w: scrollback.before_line_id must be >= 1", ErrInvalidValue)
		}
		w.WriteUint8(1)
		w.WriteUint64(a.LineID)
		return nil
	case ScrollbackAnchorFromLineID:
		if a.LineID == 0 {
			return fmt.Errorf("%w: scrollback.from_line_id must be >= 1", ErrInvalidValue)
		}
		w.WriteUint8(2)
		w.WriteUint64(a.LineID)
		return nil
	}
	return fmt.Errorf("%w: unknown scrollback.anchor kind %d", ErrInvalidValue, a.Kind)
}

func decodeScrollbackAnchor(r *WireReader) (ScrollbackAnchor, error) {
	raw, err := r.ReadUint8()
	if err != nil {
		return ScrollbackAnchor{}, err
	}
	kind, err := DecodeScrollbackAnchorKind(raw)
	if err != nil {
		return ScrollbackAnchor{}, err
	}
	//exhaustive:enforce
	switch kind {
	case ScrollbackAnchorOffsetFromBottom:
		offset, err := r.ReadUint32()
		if err != nil {
			return ScrollbackAnchor{}, err
		}
		return ScrollbackAnchor{Kind: ScrollbackAnchorOffsetFromBottom, Offset: offset}, nil
	case ScrollbackAnchorBeforeLineID:
		lineID, err := r.ReadUint64()
		if err != nil {
			return ScrollbackAnchor{}, err
		}
		if lineID == 0 {
			return ScrollbackAnchor{}, fmt.Errorf("%w: scrollback.before_line_id must be >= 1", ErrInvalidValue)
		}
		return ScrollbackAnchor{Kind: ScrollbackAnchorBeforeLineID, LineID: lineID}, nil
	case ScrollbackAnchorFromLineID:
		lineID, err := r.ReadUint64()
		if err != nil {
			return ScrollbackAnchor{}, err
		}
		if lineID == 0 {
			return ScrollbackAnchor{}, fmt.Errorf("%w: scrollback.from_line_id must be >= 1", ErrInvalidValue)
		}
		return ScrollbackAnchor{Kind: ScrollbackAnchorFromLineID, LineID: lineID}, nil
	}
	return ScrollbackAnchor{}, fmt.Errorf("%w: unknown scrollback.anchor kind %d", ErrInvalidValue, kind)
}

// ScrollbackPageFlags holds bitflags on SCROLLBACK_PAGE.
type ScrollbackPageFlags uint16

const (
	ScrollbackFlagsNone         ScrollbackPageFlags = 0
	ScrollbackHasMoreOlder      ScrollbackPageFlags = 0x0001
	ScrollbackHistoryTruncated  ScrollbackPageFlags = 0x0002
	ScrollbackAnchorEvicted     ScrollbackPageFlags = 0x0004
	ScrollbackAltScreenActive   ScrollbackPageFlags = 0x0008
	knownScrollbackPageFlagMask                     = ScrollbackHasMoreOlder | ScrollbackHistoryTruncated | ScrollbackAnchorEvicted | ScrollbackAltScreenActive
)

// Validate rejects unknown ScrollbackPageFlags bits.
func (f ScrollbackPageFlags) Validate() error {
	if (f & ^knownScrollbackPageFlagMask) != 0 {
		return fmt.Errorf("%w: unknown scrollback flags 0x%04x", ErrInvalidValue, uint16(f))
	}
	return nil
}

// TerminalDetails holds rich live metadata returned by TERMINAL_DESCRIBE_RESPONSE.
type TerminalDetails struct {
	Info            TerminalInfo
	Cwd             string
	ShellPID        *uint32
	ForegroundPID   *uint32
	ForegroundComm  *string
	Argv            []string
	Labels          map[string]string
	OwnerConnected  bool
	SubscriberCount uint32
}

func (d TerminalDetails) encode(w *WireWriter) error {
	if err := d.Info.encode(w); err != nil {
		return err
	}
	if err := w.WriteStrU16("details.cwd", d.Cwd, MaxArgStrLen); err != nil {
		return err
	}
	if d.ShellPID != nil {
		w.WriteBool(true)
		w.WriteUint32(*d.ShellPID)
	} else {
		w.WriteBool(false)
	}
	if d.ForegroundPID != nil {
		w.WriteBool(true)
		w.WriteUint32(*d.ForegroundPID)
	} else {
		w.WriteBool(false)
	}
	if err := w.WriteOptStrU16("details.foreground_comm", d.ForegroundComm, MaxCommLen); err != nil {
		return err
	}
	if len(d.Argv) > MaxArgvCount {
		return fmt.Errorf("%w: details.argv count %d > %d", ErrLimitExceeded, len(d.Argv), MaxArgvCount)
	}
	w.WriteUint16(uint16(len(d.Argv)))
	for _, arg := range d.Argv {
		if err := w.WriteStrU16("details.argv[]", arg, MaxArgStrLen); err != nil {
			return err
		}
	}
	if err := encodeLabelsMap(w, d.Labels); err != nil {
		return err
	}
	w.WriteBool(d.OwnerConnected)
	w.WriteUint32(d.SubscriberCount)
	return nil
}

func decodeTerminalDetails(r *WireReader) (TerminalDetails, error) {
	info, err := decodeTerminalInfo(r)
	if err != nil {
		return TerminalDetails{}, err
	}
	cwd, err := r.ReadStrU16("details.cwd", MaxArgStrLen)
	if err != nil {
		return TerminalDetails{}, err
	}
	hasShellPID, err := r.ReadBool("details.has_shell_pid")
	if err != nil {
		return TerminalDetails{}, err
	}
	var shellPID *uint32
	if hasShellPID {
		p, err := r.ReadUint32()
		if err != nil {
			return TerminalDetails{}, err
		}
		shellPID = &p
	}
	hasFGPID, err := r.ReadBool("details.has_foreground_pid")
	if err != nil {
		return TerminalDetails{}, err
	}
	var fgPID *uint32
	if hasFGPID {
		p, err := r.ReadUint32()
		if err != nil {
			return TerminalDetails{}, err
		}
		fgPID = &p
	}
	fgComm, err := r.ReadOptStrU16("details.foreground_comm", MaxCommLen)
	if err != nil {
		return TerminalDetails{}, err
	}
	argc, err := r.ReadUint16()
	if err != nil {
		return TerminalDetails{}, err
	}
	if int(argc) > MaxArgvCount {
		return TerminalDetails{}, fmt.Errorf("%w: details.argv count %d > %d", ErrLimitExceeded, argc, MaxArgvCount)
	}
	argv := make([]string, int(argc))
	for i := 0; i < int(argc); i++ {
		arg, err := r.ReadStrU16("details.argv[]", MaxArgStrLen)
		if err != nil {
			return TerminalDetails{}, err
		}
		argv[i] = arg
	}
	labels, err := decodeLabelsMap(r)
	if err != nil {
		return TerminalDetails{}, err
	}
	ownerConnected, err := r.ReadBool("details.owner_connected")
	if err != nil {
		return TerminalDetails{}, err
	}
	subCount, err := r.ReadUint32()
	if err != nil {
		return TerminalDetails{}, err
	}
	return TerminalDetails{
		Info:            info,
		Cwd:             cwd,
		ShellPID:        shellPID,
		ForegroundPID:   fgPID,
		ForegroundComm:  fgComm,
		Argv:            argv,
		Labels:          labels,
		OwnerConnected:  ownerConnected,
		SubscriberCount: subCount,
	}, nil
}

func encodeLabelsMap(w *WireWriter, labels map[string]string) error {
	if len(labels) > MaxLabelsCount {
		return fmt.Errorf("%w: labels count %d > %d", ErrLimitExceeded, len(labels), MaxLabelsCount)
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if k == "" {
			return fmt.Errorf("%w: label key must be non-empty", ErrInvalidValue)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	w.WriteUint16(uint16(len(keys)))
	for _, k := range keys {
		if err := w.WriteStrU16("labels.key", k, MaxLabelKeyLen); err != nil {
			return err
		}
		if err := w.WriteStrU16("labels.val", labels[k], MaxLabelValLen); err != nil {
			return err
		}
	}
	return nil
}

func decodeLabelsMap(r *WireReader) (map[string]string, error) {
	count, err := r.ReadUint16()
	if err != nil {
		return nil, err
	}
	if int(count) > MaxLabelsCount {
		return nil, fmt.Errorf("%w: labels count %d > %d", ErrLimitExceeded, count, MaxLabelsCount)
	}
	out := make(map[string]string, int(count))
	for i := 0; i < int(count); i++ {
		k, err := r.ReadStrU16("labels.key", MaxLabelKeyLen)
		if err != nil {
			return nil, err
		}
		if k == "" {
			return nil, fmt.Errorf("%w: label key must be non-empty", ErrInvalidValue)
		}
		v, err := r.ReadStrU16("labels.val", MaxLabelValLen)
		if err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

// LifecycleEventKind identifies global daemon lifecycle push event variants.
type LifecycleEventKind uint8

const (
	LifecycleCreated      LifecycleEventKind = 1
	LifecycleRespawned    LifecycleEventKind = 2
	LifecycleExited       LifecycleEventKind = 3
	LifecycleClosed       LifecycleEventKind = 4
	LifecycleTitleChanged LifecycleEventKind = 5
	LifecycleCwdChanged   LifecycleEventKind = 6
)

// DecodeLifecycleEventKind validates a raw u8 LifecycleEvent tag.
func DecodeLifecycleEventKind(raw uint8) (LifecycleEventKind, error) {
	k := LifecycleEventKind(raw)
	//exhaustive:enforce
	switch k {
	case LifecycleCreated,
		LifecycleRespawned,
		LifecycleExited,
		LifecycleClosed,
		LifecycleTitleChanged,
		LifecycleCwdChanged:
		return k, nil
	}
	return 0, fmt.Errorf("%w: unknown lifecycle_event tag %d", ErrInvalidValue, raw)
}

// String returns the canonical LifecycleEventKind string.
func (k LifecycleEventKind) String() string {
	//exhaustive:enforce
	switch k {
	case LifecycleCreated:
		return "created"
	case LifecycleRespawned:
		return "respawned"
	case LifecycleExited:
		return "exited"
	case LifecycleClosed:
		return "closed"
	case LifecycleTitleChanged:
		return "titleChanged"
	case LifecycleCwdChanged:
		return "cwdChanged"
	}
	return fmt.Sprintf("LifecycleEventKind(%d)", uint8(k))
}

// ParseLifecycleEventKind parses a canonical LifecycleEventKind string.
func ParseLifecycleEventKind(s string) (LifecycleEventKind, error) {
	switch s {
	case "created":
		return LifecycleCreated, nil
	case "respawned":
		return LifecycleRespawned, nil
	case "exited":
		return LifecycleExited, nil
	case "closed":
		return LifecycleClosed, nil
	case "titleChanged":
		return LifecycleTitleChanged, nil
	case "cwdChanged":
		return LifecycleCwdChanged, nil
	default:
		return 0, fmt.Errorf("%w: unknown lifecycle event kind %q", ErrInvalidValue, s)
	}
}

// LifecycleEvent represents a global daemon lifecycle push event.
type LifecycleEvent struct {
	Kind     LifecycleEventKind
	Info     *TerminalInfo
	Ref      *TerminalRef
	ExitCode *int32
	Signal   *uint32
	Title    string
	Cwd      string
}

func (e LifecycleEvent) encode(w *WireWriter) error {
	//exhaustive:enforce
	switch e.Kind {
	case LifecycleCreated, LifecycleRespawned:
		if e.Info == nil {
			return fmt.Errorf("%w: lifecycle event %s requires info", ErrInvalidValue, e.Kind)
		}
		w.WriteUint8(uint8(e.Kind))
		return e.Info.encode(w)
	case LifecycleExited:
		if e.Ref == nil {
			return fmt.Errorf("%w: lifecycle exited requires terminal_ref", ErrInvalidValue)
		}
		w.WriteUint8(uint8(LifecycleExited))
		e.Ref.encode(w)
		if e.ExitCode != nil {
			w.WriteBool(true)
			w.WriteInt32(*e.ExitCode)
		} else {
			w.WriteBool(false)
		}
		if e.Signal != nil {
			w.WriteBool(true)
			w.WriteUint32(*e.Signal)
		} else {
			w.WriteBool(false)
		}
		return nil
	case LifecycleClosed:
		if e.Ref == nil {
			return fmt.Errorf("%w: lifecycle closed requires terminal_ref", ErrInvalidValue)
		}
		w.WriteUint8(uint8(LifecycleClosed))
		e.Ref.encode(w)
		return nil
	case LifecycleTitleChanged:
		if e.Ref == nil {
			return fmt.Errorf("%w: lifecycle titleChanged requires terminal_ref", ErrInvalidValue)
		}
		w.WriteUint8(uint8(LifecycleTitleChanged))
		e.Ref.encode(w)
		return w.WriteStrU16("lifecycle.title", e.Title, MaxTitleLen)
	case LifecycleCwdChanged:
		if e.Ref == nil {
			return fmt.Errorf("%w: lifecycle cwdChanged requires terminal_ref", ErrInvalidValue)
		}
		w.WriteUint8(uint8(LifecycleCwdChanged))
		e.Ref.encode(w)
		return w.WriteStrU16("lifecycle.cwd", e.Cwd, MaxArgStrLen)
	}
	return fmt.Errorf("%w: unknown lifecycle_event kind %d", ErrInvalidValue, e.Kind)
}

func decodeLifecycleEvent(r *WireReader) (LifecycleEvent, error) {
	raw, err := r.ReadUint8()
	if err != nil {
		return LifecycleEvent{}, err
	}
	kind, err := DecodeLifecycleEventKind(raw)
	if err != nil {
		return LifecycleEvent{}, err
	}
	//exhaustive:enforce
	switch kind {
	case LifecycleCreated, LifecycleRespawned:
		info, err := decodeTerminalInfo(r)
		if err != nil {
			return LifecycleEvent{}, err
		}
		return LifecycleEvent{Kind: kind, Info: &info}, nil
	case LifecycleExited:
		ref, err := decodeTerminalRef(r)
		if err != nil {
			return LifecycleEvent{}, err
		}
		hasCode, err := r.ReadBool("lifecycle.exit_code_present")
		if err != nil {
			return LifecycleEvent{}, err
		}
		var code *int32
		if hasCode {
			c, err := r.ReadInt32()
			if err != nil {
				return LifecycleEvent{}, err
			}
			code = &c
		}
		hasSig, err := r.ReadBool("lifecycle.signal_present")
		if err != nil {
			return LifecycleEvent{}, err
		}
		var sig *uint32
		if hasSig {
			s, err := r.ReadUint32()
			if err != nil {
				return LifecycleEvent{}, err
			}
			sig = &s
		}
		return LifecycleEvent{Kind: LifecycleExited, Ref: &ref, ExitCode: code, Signal: sig}, nil
	case LifecycleClosed:
		ref, err := decodeTerminalRef(r)
		if err != nil {
			return LifecycleEvent{}, err
		}
		return LifecycleEvent{Kind: LifecycleClosed, Ref: &ref}, nil
	case LifecycleTitleChanged:
		ref, err := decodeTerminalRef(r)
		if err != nil {
			return LifecycleEvent{}, err
		}
		title, err := r.ReadStrU16("lifecycle.title", MaxTitleLen)
		if err != nil {
			return LifecycleEvent{}, err
		}
		return LifecycleEvent{Kind: LifecycleTitleChanged, Ref: &ref, Title: title}, nil
	case LifecycleCwdChanged:
		ref, err := decodeTerminalRef(r)
		if err != nil {
			return LifecycleEvent{}, err
		}
		cwd, err := r.ReadStrU16("lifecycle.cwd", MaxArgStrLen)
		if err != nil {
			return LifecycleEvent{}, err
		}
		return LifecycleEvent{Kind: LifecycleCwdChanged, Ref: &ref, Cwd: cwd}, nil
	}
	return LifecycleEvent{}, fmt.Errorf("%w: unknown lifecycle_event kind %d", ErrInvalidValue, kind)
}

// ValidateGridDims ensures cols and rows are non-zero and within protocol limits.
func ValidateGridDims(cols, rows uint16) error {
	if cols == 0 || cols > MaxGridCols {
		return fmt.Errorf("%w: cols %d outside 1..=%d", ErrInvalidValue, cols, MaxGridCols)
	}
	if rows == 0 || rows > MaxGridRows {
		return fmt.Errorf("%w: rows %d outside 1..=%d", ErrInvalidValue, rows, MaxGridRows)
	}
	return nil
}
