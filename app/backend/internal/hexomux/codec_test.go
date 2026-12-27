package hexomux

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func i32Ptr(v int32) *int32   { return &v }
func u32Ptr(v uint32) *uint32 { return &v }
func u64Ptr(v uint64) *uint64 { return &v }
func strPtr(v string) *string { return &v }

func TestFrameHeaderValidation(t *testing.T) {
	validHdr := FrameHeader{
		Version:    ProtocolVersionV1,
		Opcode:     uint16(OpcodePing),
		Flags:      FrameFlagsNone,
		RequestID:  42,
		PayloadLen: 16,
	}
	encoded := validHdr.Encode()
	got, err := DecodeFrameHeader(encoded[:], DefaultMaxFramePayloadLen)
	if err != nil {
		t.Fatalf("DecodeFrameHeader valid failed: %v", err)
	}
	if got != validHdr {
		t.Fatalf("DecodeFrameHeader = %+v, want %+v", got, validHdr)
	}

	t.Run("bad magic", func(t *testing.T) {
		b := encoded
		b[0] = 'X'
		if _, err := DecodeFrameHeader(b[:], DefaultMaxFramePayloadLen); !errors.Is(err, ErrInvalidMagic) {
			t.Fatalf("expected ErrInvalidMagic, got %v", err)
		}
	})

	t.Run("unsupported version", func(t *testing.T) {
		b := encoded
		b[4] = 2
		b[5] = 0
		if _, err := DecodeFrameHeader(b[:], DefaultMaxFramePayloadLen); !errors.Is(err, ErrUnsupportedVersion) {
			t.Fatalf("expected ErrUnsupportedVersion, got %v", err)
		}
	})

	t.Run("unknown flags", func(t *testing.T) {
		b := encoded
		b[8] = 0x08
		if _, err := DecodeFrameHeader(b[:], DefaultMaxFramePayloadLen); !errors.Is(err, ErrInvalidFlags) {
			t.Fatalf("expected ErrInvalidFlags, got %v", err)
		}
	})

	t.Run("first flag without fragmented", func(t *testing.T) {
		b := encoded
		b[8] = uint8(FlagFragmentFirst)
		if _, err := DecodeFrameHeader(b[:], DefaultMaxFramePayloadLen); !errors.Is(err, ErrInvalidFlags) {
			t.Fatalf("expected ErrInvalidFlags, got %v", err)
		}
	})

	t.Run("non-zero reserved", func(t *testing.T) {
		b := encoded
		b[10] = 1
		if _, err := DecodeFrameHeader(b[:], DefaultMaxFramePayloadLen); !errors.Is(err, ErrNonZeroReserved) {
			t.Fatalf("expected ErrNonZeroReserved, got %v", err)
		}
	})

	t.Run("oversized payload", func(t *testing.T) {
		hdr := validHdr
		hdr.PayloadLen = MinFramePayloadLen + 1
		b := hdr.Encode()
		if _, err := DecodeFrameHeader(b[:], MinFramePayloadLen); !errors.Is(err, ErrFrameTooLarge) {
			t.Fatalf("expected ErrFrameTooLarge, got %v", err)
		}
	})

	t.Run("exceeds hard ceiling", func(t *testing.T) {
		hdr := validHdr
		hdr.PayloadLen = MaxFramePayloadLen + 1
		b := hdr.Encode()
		if _, err := DecodeFrameHeader(b[:], MaxFramePayloadLen*2); !errors.Is(err, ErrFrameTooLarge) {
			t.Fatalf("expected ErrFrameTooLarge, got %v", err)
		}
	})
}

func TestInterleavedFragmentationAndReassembly(t *testing.T) {
	payloadA := bytes.Repeat([]byte("A1B2C3D4"), 6000) // 48 KiB
	payloadB := bytes.Repeat([]byte("Z9Y8X7W6"), 5000) // 40 KiB
	maxPayload := MinFramePayloadLen                   // 16 KiB -> 3-4 fragments each

	framesA, err := FragmentPayload(uint16(OpcodeGridSnapshot), 0, payloadA, maxPayload, 101)
	if err != nil {
		t.Fatalf("FragmentPayload A: %v", err)
	}
	if len(framesA) < 3 {
		t.Fatalf("expected >=3 fragments for A, got %d", len(framesA))
	}
	framesB, err := FragmentPayload(uint16(OpcodeScrollbackPage), 77, payloadB, maxPayload, 202)
	if err != nil {
		t.Fatalf("FragmentPayload B: %v", err)
	}

	pongPayload, err := PongMsg{Nonce: 99, TimestampUs: 123456}.EncodePayload()
	if err != nil {
		t.Fatalf("EncodePayload Pong: %v", err)
	}
	pongFrame, err := NewUnfragmentedFrame(uint16(OpcodePong), 55, pongPayload)
	if err != nil {
		t.Fatalf("NewUnfragmentedFrame Pong: %v", err)
	}

	r := NewReassembler()

	// Interleave A[0], B[0], PONG, A[1..n-1], B[1..m-1].
	if rm, err := r.Push(framesA[0]); err != nil || rm != nil {
		t.Fatalf("A[0] expected (nil, nil), got (%v, %v)", rm, err)
	}
	if rm, err := r.Push(framesB[0]); err != nil || rm != nil {
		t.Fatalf("B[0] expected (nil, nil), got (%v, %v)", rm, err)
	}
	if r.InflightCount() != 2 {
		t.Fatalf("InflightCount = %d, want 2", r.InflightCount())
	}

	rmPong, err := r.Push(pongFrame)
	if err != nil || rmPong == nil {
		t.Fatalf("PONG expected immediate delivery, got (%v, %v)", rmPong, err)
	}
	if rmPong.Opcode != uint16(OpcodePong) || rmPong.RequestID != 55 {
		t.Fatalf("unexpected PONG reassembled: %+v", rmPong)
	}

	var gotA, gotB *ReassembledMessage
	for _, f := range framesA[1:] {
		gotA, err = r.Push(f)
		if err != nil {
			t.Fatalf("Push A fragment: %v", err)
		}
	}
	for _, f := range framesB[1:] {
		gotB, err = r.Push(f)
		if err != nil {
			t.Fatalf("Push B fragment: %v", err)
		}
	}
	if gotA == nil || !bytes.Equal(gotA.Payload, payloadA) {
		t.Fatalf("A payload mismatch")
	}
	if gotB == nil || !bytes.Equal(gotB.Payload, payloadB) || gotB.RequestID != 77 {
		t.Fatalf("B payload/reqID mismatch")
	}
	if r.InflightCount() != 0 {
		t.Fatalf("InflightCount = %d, want 0", r.InflightCount())
	}
}

func TestFragmentationErrorCases(t *testing.T) {
	payload := bytes.Repeat([]byte("X"), int(MinFramePayloadLen)*2)
	frames, err := FragmentPayload(uint16(OpcodeGridSnapshot), 0, payload, MinFramePayloadLen, 1)
	if err != nil {
		t.Fatalf("FragmentPayload: %v", err)
	}

	t.Run("out of order fragment", func(t *testing.T) {
		r := NewReassembler()
		if _, err := r.Push(frames[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Push(frames[2]); !errors.Is(err, ErrFragment) {
			t.Fatalf("expected ErrFragment, got %v", err)
		}
	})

	t.Run("opcode mismatch", func(t *testing.T) {
		r := NewReassembler()
		if _, err := r.Push(frames[0]); err != nil {
			t.Fatal(err)
		}
		bad := frames[1]
		bad.Header.Opcode = uint16(OpcodeGridUpdate)
		if _, err := r.Push(bad); !errors.Is(err, ErrFragment) {
			t.Fatalf("expected ErrFragment, got %v", err)
		}
	})

	t.Run("request_id mismatch", func(t *testing.T) {
		r := NewReassembler()
		if _, err := r.Push(frames[0]); err != nil {
			t.Fatal(err)
		}
		bad := frames[1]
		bad.Header.RequestID = 999
		if _, err := r.Push(bad); !errors.Is(err, ErrFragment) {
			t.Fatalf("expected ErrFragment, got %v", err)
		}
	})

	t.Run("duplicate stream_id", func(t *testing.T) {
		r := NewReassembler()
		if _, err := r.Push(frames[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Push(frames[0]); !errors.Is(err, ErrFragment) {
			t.Fatalf("expected ErrFragment, got %v", err)
		}
	})

	t.Run("unknown stream_id", func(t *testing.T) {
		r := NewReassembler()
		if _, err := r.Push(frames[1]); !errors.Is(err, ErrFragment) {
			t.Fatalf("expected ErrFragment, got %v", err)
		}
	})

	t.Run("max inflight streams", func(t *testing.T) {
		r := NewReassembler()
		for i := uint32(1); i <= MaxInflightFragmentStreams; i++ {
			fs, err := FragmentPayload(uint16(OpcodeGridSnapshot), 0, payload, MinFramePayloadLen, i)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.Push(fs[0]); err != nil {
				t.Fatalf("stream %d: %v", i, err)
			}
		}
		extra, err := FragmentPayload(uint16(OpcodeGridSnapshot), 0, payload, MinFramePayloadLen, 999)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Push(extra[0]); !errors.Is(err, ErrFragment) {
			t.Fatalf("expected ErrFragment on 65th stream, got %v", err)
		}
	})
}

func TestAllMessagesRoundTrip(t *testing.T) {
	ref := TerminalRef{TerminalID: 1001, Incarnation: 3}
	richStyle := CellStyle{
		FG:             Color{Kind: ColorRGB, R: 0x11, G: 0x22, B: 0x33},
		BG:             Color{Kind: ColorIndexed, Index: 235},
		UnderlineColor: Color{Kind: ColorRGB, R: 0xff, G: 0x00, B: 0x80},
		Attrs:          CellAttrBold | CellAttrUnderlineCurly,
		HyperlinkID:    42,
	}
	row1 := GridRow{
		Flags: RowFlagWrapped,
		Cells: []Cell{
			{Content: CellContent{Kind: CellContentASCII, Char: 'H'}, Width: CellWidthNormal, Style: richStyle},
			{Content: CellContent{Kind: CellContentASCII, Char: 'i'}, Width: CellWidthNormal, Style: richStyle},
			{Content: CellContent{Kind: CellContentRune, Char: '界'}, Width: CellWidthWide, Style: CellStyle{}},
			{Content: CellContent{Kind: CellContentEmpty}, Width: CellWidthSpacerTail, Style: CellStyle{}},
			{Content: CellContent{Kind: CellContentGrapheme, Grapheme: "👨‍👩‍👧‍👦"}, Width: CellWidthWide, Style: richStyle},
			{Content: CellContent{Kind: CellContentEmpty}, Width: CellWidthSpacerHead, Style: CellStyle{}},
		},
	}
	rowBlank := BlankGridRow(6)

	msgs := []Message{
		HelloMsg{ClientMinVersion: 1, ClientMaxVersion: 1, Capabilities: CapAllV1, MaxFramePayloadLen: DefaultMaxFramePayloadLen, ClientName: "hexokit-test"},
		WelcomeMsg{NegotiatedVersion: 1, ServerCapabilities: CapAllV1, NegotiatedCapabilities: CapAllV1, MaxFramePayloadLen: DefaultMaxFramePayloadLen, MaxPasteLen: MaxPasteLen, ServerName: "hexomuxd", ServerInstanceID: 987654},
		PingMsg{Nonce: 1, TimestampUs: 2},
		PongMsg{Nonce: 1, TimestampUs: 2},
		OkMsg{},
		ErrorMsg{Code: ErrorReadOnly, TerminalRef: &ref, Message: "observer cannot write"},
		TerminalCreateMsg{Cols: 80, Rows: 24, Argv: []string{"/bin/sh", "-i"}, Cwd: strPtr("/tmp"), Env: []EnvVar{{Key: "FOO", Val: "bar"}}},
		TerminalCreateResponseMsg{Info: TerminalInfo{Ref: ref, Cols: 80, Rows: 24, State: TerminalState{Kind: TerminalStateRunning}, Title: "sh", CreatedAtMs: 1234}},
		TerminalListMsg{},
		TerminalListResponseMsg{Terminals: []TerminalInfo{
			{Ref: ref, Cols: 80, Rows: 24, State: TerminalState{Kind: TerminalStateRestorable}, Title: "restorable", CreatedAtMs: 55},
			{Ref: TerminalRef{TerminalID: 1002, Incarnation: 1}, Cols: 80, Rows: 24, State: TerminalState{Kind: TerminalStateExited, ExitCode: i32Ptr(0), Signal: u32Ptr(15)}, Title: "done", CreatedAtMs: 99},
		}},
		TerminalCloseMsg{Ref: ref, Force: true},
		TerminalRespawnMsg{Ref: ref, Argv: []string{"bash"}, Cwd: nil, Env: []EnvVar{}},
		TerminalRespawnResponseMsg{Info: TerminalInfo{Ref: TerminalRef{TerminalID: 1001, Incarnation: 4}, Cols: 80, Rows: 24, State: TerminalState{Kind: TerminalStateRunning}, Title: "bash", CreatedAtMs: 777}},
		TerminalSignalMsg{Ref: ref, Signal: SignalSpec{Kind: SignalSigInt}},
		TerminalSignalMsg{Ref: ref, Signal: SignalSpec{Kind: SignalRaw, Raw: 31}},
		TerminalWaitMsg{Ref: ref, TimeoutMs: 500},
		TerminalWaitResponseMsg{Ref: ref, Status: WaitStatus{Kind: WaitExited, ExitCode: i32Ptr(1), Signal: nil}},
		TerminalStateChangedMsg{Ref: ref, State: TerminalState{Kind: TerminalStateRestorable}},
		SubscribeMsg{TerminalID: 1001, Incarnation: u64Ptr(3), Priority: PriorityHigh, MaxFPS: 60, Flags: SubscribeRequestInitialSnapshot | SubscribeIncludeEvents | SubscribeTakeOwnership},
		SubscribeResponseMsg{Ref: ref, Priority: PriorityHigh, EffectiveMaxFPS: 60},
		UnsubscribeMsg{TerminalID: 1001},
		ResyncMsg{Ref: ref, LastSeenSeq: 10},
		SetPriorityMsg{TerminalID: 1001, Priority: PriorityLow, MaxFPS: 15},
		GridSnapshotMsg{
			Ref:             ref,
			FrameSeq:        1,
			Cols:            6,
			Rows:            2,
			Screen:          ScreenAlternate,
			Cursor:          CursorState{Col: 2, Row: 0, Visible: true, Shape: CursorBar, Blinking: true},
			Modes:           ModeAutoWrap | ModeAltScreen | ModeKittyKeyboardActive,
			Title:           "vim",
			ScrollbackLines: 42,
			RowsData:        []GridRow{row1, rowBlank},
		},
		GridUpdateMsg{
			Ref:             ref,
			BaseSeq:         1,
			FrameSeq:        2,
			Cols:            6,
			Rows:            2,
			Screen:          ScreenNormal,
			Cursor:          CursorState{Col: 0, Row: 1, Visible: false, Shape: CursorHollowBlock, Blinking: false},
			Modes:           ModeAutoWrap,
			Title:           strPtr("new-title"),
			ScrollbackLines: 43,
			DirtyRows:       []DirtyRow{{RowIndex: 0, Row: row1}},
		},
		InputTextMsg{Ref: ref, Text: "echo hi\n"},
		InputKeyMsg{Ref: ref, Key: KeyCode{Kind: KeyF, FNum: 12}, Modifiers: ModifierCtrl | ModifierShift, EventKind: KeyPress},
		InputKeyMsg{Ref: ref, Key: KeyCode{Kind: KeyChar, Char: 'k'}, Modifiers: ModifierAlt, EventKind: KeyRepeat},
		InputPasteMsg{Ref: ref, Data: []byte("paste data")},
		InputRawMsg{Ref: ref, Bytes: []byte{0x1b, '[', 'A'}},
		ResizeMsg{Ref: ref, Cols: 120, Rows: 40, CellWidthPx: 9, CellHeightPx: 18},
		ScrollbackGetMsg{Ref: ref, Anchor: ScrollbackAnchor{Kind: ScrollbackAnchorOffsetFromBottom, Offset: 10}, Limit: 50},
		ScrollbackGetMsg{Ref: ref, Anchor: ScrollbackAnchor{Kind: ScrollbackAnchorBeforeLineID, LineID: 99}, Limit: 25},
		ScrollbackGetMsg{Ref: ref, Anchor: ScrollbackAnchor{Kind: ScrollbackAnchorFromLineID, LineID: 1}, Limit: 10},
		ScrollbackPageMsg{
			Ref:              ref,
			TotalLines:       100,
			OffsetFromBottom: 0,
			HistoryEpoch:     2,
			EarliestLineID:   1,
			FirstLineID:      99,
			TruncatedLines:   0,
			Flags:            ScrollbackHasMoreOlder,
			Cols:             6,
			Rows:             []GridRow{row1},
		},
		TerminalEventMsg{Ref: ref, EventSeq: 1, Event: TerminalEvent{Kind: TerminalEventBell}},
		TerminalEventMsg{Ref: ref, EventSeq: 2, Event: TerminalEvent{Kind: TerminalEventClipboardSet, Target: ClipboardPrimary, Data: []byte("clip")}},
		TerminalEventMsg{Ref: ref, EventSeq: 3, Event: TerminalEvent{Kind: TerminalEventProgress, ProgressState: ProgressNormal, Percent: 75}},
		TerminalEventMsg{Ref: ref, EventSeq: 4, Event: TerminalEvent{Kind: TerminalEventHyperlinkDefine, HyperlinkID: 42, URI: "https://shll.ai", IDParam: strPtr("id1")}},
		TerminalEventMsg{Ref: ref, EventSeq: 5, Event: TerminalEvent{Kind: TerminalEventFocusChanged, Focused: true}},
		TerminalEventMsg{Ref: ref, EventSeq: 6, Event: TerminalEvent{Kind: TerminalEventMouseModeChanged, Tracking: MouseTrackingAnyEvent, SGREncoding: true}},
		TerminalEventMsg{Ref: ref, EventSeq: 7, Event: TerminalEvent{Kind: TerminalEventOwnershipChanged, OwnerConnected: true, IsOwner: false}},
		InputMouseMsg{Ref: ref, Kind: MousePress, Button: MouseButton{Kind: MouseButtonExtra, Extra: 2}, Col: 5, Row: 10, Modifiers: ModifierShift},
		InputFocusMsg{Ref: ref, Focused: false},
		TerminalDescribeMsg{TerminalID: 1001, Incarnation: u64Ptr(3)},
		TerminalDescribeResponseMsg{Details: TerminalDetails{
			Info:            TerminalInfo{Ref: ref, Cols: 80, Rows: 24, State: TerminalState{Kind: TerminalStateRunning}, Title: "sh", CreatedAtMs: 10},
			Cwd:             "/home/ubuntu",
			ShellPID:        u32Ptr(1234),
			ForegroundPID:   u32Ptr(1235),
			ForegroundComm:  strPtr("vim"),
			Argv:            []string{"/bin/sh"},
			Labels:          map[string]string{"env": "dev", "role": "worker"},
			OwnerConnected:  true,
			SubscriberCount: 2,
		}},
		TerminalSetLabelsMsg{TerminalID: 1001, Incarnation: nil, Replace: false, Set: map[string]string{"k": "v"}, Remove: []string{"old"}},
		SubscribeLifecycleMsg{},
		UnsubscribeLifecycleMsg{},
		LifecycleEventMsg{Seq: 1, Event: LifecycleEvent{Kind: LifecycleCreated, Info: &TerminalInfo{Ref: ref, Cols: 80, Rows: 24, State: TerminalState{Kind: TerminalStateRunning}, Title: "a", CreatedAtMs: 1}}},
		LifecycleEventMsg{Seq: 2, Event: LifecycleEvent{Kind: LifecycleRespawned, Info: &TerminalInfo{Ref: ref, Cols: 80, Rows: 24, State: TerminalState{Kind: TerminalStateRunning}, Title: "b", CreatedAtMs: 2}}},
		LifecycleEventMsg{Seq: 3, Event: LifecycleEvent{Kind: LifecycleExited, Ref: &ref, ExitCode: i32Ptr(0), Signal: nil}},
		LifecycleEventMsg{Seq: 4, Event: LifecycleEvent{Kind: LifecycleClosed, Ref: &ref}},
		LifecycleEventMsg{Seq: 5, Event: LifecycleEvent{Kind: LifecycleTitleChanged, Ref: &ref, Title: "zsh"}},
		LifecycleEventMsg{Seq: 6, Event: LifecycleEvent{Kind: LifecycleCwdChanged, Ref: &ref, Cwd: "/tmp"}},
	}

	for i, msg := range msgs {
		payload, err := msg.EncodePayload()
		if err != nil {
			t.Fatalf("msg[%d] (%s) EncodePayload: %v", i, msg.Opcode(), err)
		}
		decoded, err := DecodeMessage(msg.Opcode(), payload)
		if err != nil {
			t.Fatalf("msg[%d] (%s) DecodeMessage: %v", i, msg.Opcode(), err)
		}
		if !reflect.DeepEqual(decoded, msg) {
			t.Fatalf("msg[%d] (%s) round-trip mismatch:\n got: %#v\nwant: %#v", i, msg.Opcode(), decoded, msg)
		}
	}
}

func TestMalformedPayloadsRejected(t *testing.T) {
	t.Run("trailing bytes", func(t *testing.T) {
		p, _ := PingMsg{Nonce: 1, TimestampUs: 2}.EncodePayload()
		p = append(p, 0x99)
		if _, err := DecodeMessage(OpcodePing, p); !errors.Is(err, ErrTrailingBytes) {
			t.Fatalf("expected ErrTrailingBytes, got %v", err)
		}
	})

	t.Run("invalid boolean byte", func(t *testing.T) {
		p, _ := InputFocusMsg{Ref: TerminalRef{1, 1}, Focused: true}.EncodePayload()
		p[len(p)-1] = 2
		if _, err := DecodeMessage(OpcodeInputFocus, p); !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("expected ErrInvalidValue, got %v", err)
		}
	})

	t.Run("invalid UTF-8 string", func(t *testing.T) {
		w := NewWireWriter()
		TerminalRef{1, 1}.encode(w)
		_ = w.WriteBytesU32("input.text", []byte{0xff, 0xfe, 0xfd}, MaxTextInputLen)
		if _, err := DecodeMessage(OpcodeInputText, w.Bytes()); !errors.Is(err, ErrInvalidUTF8) {
			t.Fatalf("expected ErrInvalidUTF8, got %v", err)
		}
	})

	t.Run("unknown enum tags", func(t *testing.T) {
		if _, err := DecodeErrorCode(99); !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("expected ErrInvalidValue, got %v", err)
		}
		if _, err := DecodePriority(9); !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("expected ErrInvalidValue, got %v", err)
		}
		if _, err := DecodeTerminalStateKind(9); !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("expected ErrInvalidValue, got %v", err)
		}
		if _, err := DecodeOpcode(0x9999); !errors.Is(err, ErrUnknownOpcode) {
			t.Fatalf("expected ErrUnknownOpcode, got %v", err)
		}
	})

	t.Run("grid row column sum mismatch", func(t *testing.T) {
		w := NewWireWriter()
		w.WriteUint8(0) // row_flags
		w.WriteUint16(1) // entry_count = 1
		w.WriteUint8(1<<5 | 1<<6) // default_style + has_repeat
		w.WriteUint16(3)          // repeat = 3, but expectedCols = 5
		if _, err := decodeGridRow(5, NewWireReader(w.Bytes())); !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("expected ErrInvalidValue for underflow, got %v", err)
		}

		w2 := NewWireWriter()
		w2.WriteUint8(0)
		w2.WriteUint16(1)
		w2.WriteUint8(1<<5 | 1<<6)
		w2.WriteUint16(6) // repeat = 6 > expectedCols = 5
		if _, err := decodeGridRow(5, NewWireReader(w2.Bytes())); !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("expected ErrInvalidValue for overflow, got %v", err)
		}
	})

	t.Run("reserved bits and mutually exclusive cell header", func(t *testing.T) {
		w := NewWireWriter()
		w.WriteUint8(0)
		w.WriteUint16(1)
		w.WriteUint8(1<<4 | 1<<5) // reuse_prev + default_style
		if _, err := decodeGridRow(1, NewWireReader(w.Bytes())); !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("expected ErrInvalidValue, got %v", err)
		}

		w2 := NewWireWriter()
		w2.WriteUint8(0)
		w2.WriteUint16(1)
		w2.WriteUint8(0x80) // reserved bit 7
		if _, err := decodeGridRow(1, NewWireReader(w2.Bytes())); !errors.Is(err, ErrInvalidValue) {
			t.Fatalf("expected ErrInvalidValue, got %v", err)
		}
	})
}

func TestEnumParseRoundTrips(t *testing.T) {
	for _, p := range []Priority{PriorityHigh, PriorityNormal, PriorityLow, PriorityPaused} {
		got, err := ParsePriority(p.String())
		if err != nil || got != p {
			t.Fatalf("ParsePriority(%q) = (%v, %v), want %v", p.String(), got, err, p)
		}
	}
	for _, c := range []ErrorCode{
		ErrorInternal, ErrorUnsupportedVersion, ErrorInvalidFrame, ErrorInvalidOpcode,
		ErrorCapabilityNotNegotiated, ErrorTerminalNotFound, ErrorIncarnationMismatch,
		ErrorInvalidArgument, ErrorLimitExceeded, ErrorTerminalExited, ErrorReadOnly,
	} {
		got, err := ParseErrorCode(c.String())
		if err != nil || got != c {
			t.Fatalf("ParseErrorCode(%q) = (%v, %v), want %v", c.String(), got, err, c)
		}
	}
	if kc, err := ParseKeyCode("Enter"); err != nil || kc.Kind != KeyEnter {
		t.Fatalf("ParseKeyCode(Enter) = (%+v, %v)", kc, err)
	}
	if kc, err := ParseKeyCode("F12"); err != nil || kc.Kind != KeyF || kc.FNum != 12 {
		t.Fatalf("ParseKeyCode(F12) = (%+v, %v)", kc, err)
	}
	if kc, err := ParseKeyCode("z"); err != nil || kc.Kind != KeyChar || kc.Char != 'z' {
		t.Fatalf("ParseKeyCode(z) = (%+v, %v)", kc, err)
	}
	if _, err := ParseKeyCode("invalid-key"); !errors.Is(err, ErrInvalidValue) {
		t.Fatalf("expected ErrInvalidValue, got %v", err)
	}
	if btn, err := ParseMouseButton("extra:3"); err != nil || btn.Kind != MouseButtonExtra || btn.Extra != 3 {
		t.Fatalf("ParseMouseButton(extra:3) = (%+v, %v)", btn, err)
	}
}

func TestValidateMuxIDAndResolvers(t *testing.T) {
	valid := []string{"a", "ws_01", "mux-1.2_3", strings.Repeat("a", 64)}
	for _, id := range valid {
		if err := ValidateMuxID(id); err != nil {
			t.Errorf("ValidateMuxID(%q) unexpected error: %v", id, err)
		}
	}

	invalid := []string{
		"",
		"../escape",
		"a..b",
		"foo/bar",
		`foo\bar`,
		"foo\x00bar",
		".leading-dot",
		"-leading-dash",
		"has space",
		strings.Repeat("a", 65),
	}
	for _, id := range invalid {
		if err := ValidateMuxID(id); !errors.Is(err, ErrInvalidMuxID) {
			t.Errorf("ValidateMuxID(%q) = %v, want ErrInvalidMuxID", id, err)
		}
	}

	t.Setenv("XDG_STATE_HOME", t.TempDir())
	p, err := (StateDirResolver{}).SocketPath("ws_01")
	if err != nil {
		t.Fatalf("StateDirResolver.SocketPath: %v", err)
	}
	if !strings.HasSuffix(p, filepath.Join("hexokit", "mux", "ws_01", "hexomux.sock")) {
		t.Fatalf("unexpected StateDirResolver path: %s", p)
	}
	if _, err := (StateDirResolver{}).SocketPath("../evil"); !errors.Is(err, ErrInvalidMuxID) {
		t.Fatalf("expected ErrInvalidMuxID, got %v", err)
	}
}

func TestGoldenFixturesDecodeAndRoundTrip(t *testing.T) {
	type fixtureExpect struct {
		name            string
		wireFrames      int
		logicalMessages int
	}
	fixtures := []fixtureExpect{
		{name: "normal_screen_basic.hmx", wireFrames: 4, logicalMessages: 4},
		{name: "alternate_screen_switch.hmx", wireFrames: 4, logicalMessages: 4},
		{name: "truecolor_gradient.hmx", wireFrames: 1, logicalMessages: 1},
		{name: "wide_cjk_and_wraps.hmx", wireFrames: 1, logicalMessages: 1},
		{name: "emoji_graphemes.hmx", wireFrames: 1, logicalMessages: 1},
		{name: "cursor_shapes_and_modes.hmx", wireFrames: 5, logicalMessages: 5},
		{name: "interleaved_streams_and_fragmentation.hmx", wireFrames: 28, logicalMessages: 9},
		{name: "metadata_ownership_and_lifecycle.hmx", wireFrames: 22, logicalMessages: 22},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("testdata", fx.name))
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}

			r := NewReassembler()
			offset := 0
			frameCount := 0
			msgCount := 0
			for offset < len(data) {
				f, consumed, err := DecodeFrameFromSlice(data[offset:], MaxFramePayloadLen)
				if err != nil {
					t.Fatalf("DecodeFrameFromSlice at offset %d: %v", offset, err)
				}
				offset += consumed
				frameCount++

				rm, err := r.Push(f)
				if err != nil {
					t.Fatalf("Reassembler.Push frame %d: %v", frameCount, err)
				}
				if rm == nil {
					continue
				}
				msgCount++

				_, msg, err := DecodeReassembled(rm)
				if err != nil {
					t.Fatalf("DecodeReassembled msg %d (opcode 0x%04x): %v", msgCount, rm.Opcode, err)
				}
				reencoded, err := msg.EncodePayload()
				if err != nil {
					t.Fatalf("re-encode msg %d (%s): %v", msgCount, msg.Opcode(), err)
				}
				if !bytes.Equal(reencoded, rm.Payload) {
					t.Fatalf("msg %d (%s) re-encoded payload bytes differ (got %d, want %d)",
						msgCount, msg.Opcode(), len(reencoded), len(rm.Payload))
				}
			}

			if r.InflightCount() != 0 {
				t.Fatalf("leftover inflight streams: %d", r.InflightCount())
			}
			if frameCount != fx.wireFrames {
				t.Fatalf("wire frames = %d, want %d", frameCount, fx.wireFrames)
			}
			if msgCount != fx.logicalMessages {
				t.Fatalf("logical messages = %d, want %d", msgCount, fx.logicalMessages)
			}
		})
	}
}
