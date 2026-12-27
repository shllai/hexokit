package hexomux

import (
	"encoding/binary"
	"fmt"
	"io"
)

// Frozen HMXP v1 wire framing constants.
const (
	ProtocolVersionV1          uint16 = 1
	FrameHeaderLen                    = 20
	FragmentHeaderLen                 = 8
	MinFramePayloadLen         uint32 = 16 * 1024
	DefaultMaxFramePayloadLen  uint32 = 256 * 1024
	MaxFramePayloadLen         uint32 = 1024 * 1024
	MaxReassembledMessageLen          = 8 * 1024 * 1024
	MaxFragmentCount           uint16 = 64
	MaxInflightFragmentStreams        = 64
)

// ProtocolMagic is the 4-byte ASCII magic prefix on every HMXP frame ("HMXP").
var ProtocolMagic = [4]byte{'H', 'M', 'X', 'P'}

// FrameFlags represents the 16-bit flags field of a wire frame header.
type FrameFlags uint16

const (
	FrameFlagsNone    FrameFlags = 0
	FlagFragmented    FrameFlags = 0x0001
	FlagFragmentFirst FrameFlags = 0x0002
	FlagFragmentLast  FrameFlags = 0x0004

	knownFrameFlagsMask = FlagFragmented | FlagFragmentFirst | FlagFragmentLast
)

// IsFragmented reports whether FlagFragmented is set.
func (f FrameFlags) IsFragmented() bool {
	return (f & FlagFragmented) != 0
}

// IsFirst reports whether FlagFragmentFirst is set.
func (f FrameFlags) IsFirst() bool {
	return (f & FlagFragmentFirst) != 0
}

// IsLast reports whether FlagFragmentLast is set.
func (f FrameFlags) IsLast() bool {
	return (f & FlagFragmentLast) != 0
}

// Validate rejects unknown flag bits and first/last flags without FlagFragmented.
func (f FrameFlags) Validate() error {
	if (f & ^knownFrameFlagsMask) != 0 {
		return fmt.Errorf("%w: 0x%04x", ErrInvalidFlags, uint16(f))
	}
	if !f.IsFragmented() && (f.IsFirst() || f.IsLast()) {
		return fmt.Errorf("%w: 0x%04x", ErrInvalidFlags, uint16(f))
	}
	return nil
}

// FrameHeader is the decoded 20-byte HMXP v1 frame header.
type FrameHeader struct {
	Version    uint16
	Opcode     uint16
	Flags      FrameFlags
	RequestID  uint32
	PayloadLen uint32
}

// Encode serializes the FrameHeader into a 20-byte little-endian array.
func (h FrameHeader) Encode() [FrameHeaderLen]byte {
	var out [FrameHeaderLen]byte
	copy(out[0:4], ProtocolMagic[:])
	binary.LittleEndian.PutUint16(out[4:6], h.Version)
	binary.LittleEndian.PutUint16(out[6:8], h.Opcode)
	binary.LittleEndian.PutUint16(out[8:10], uint16(h.Flags))
	// Bytes 10..12 are reserved = 0 in v1.
	binary.LittleEndian.PutUint32(out[12:16], h.RequestID)
	binary.LittleEndian.PutUint32(out[16:20], h.PayloadLen)
	return out
}

// DecodeFrameHeader validates and decodes a 20-byte HMXP v1 frame header.
func DecodeFrameHeader(b []byte, maxFramePayload uint32) (FrameHeader, error) {
	if len(b) < FrameHeaderLen {
		return FrameHeader{}, ErrUnexpectedEOF
	}
	if b[0] != ProtocolMagic[0] || b[1] != ProtocolMagic[1] || b[2] != ProtocolMagic[2] || b[3] != ProtocolMagic[3] {
		return FrameHeader{}, fmt.Errorf("%w: %x", ErrInvalidMagic, b[:4])
	}
	version := binary.LittleEndian.Uint16(b[4:6])
	if version != ProtocolVersionV1 {
		return FrameHeader{}, fmt.Errorf("%w: found %d (supported %d)", ErrUnsupportedVersion, version, ProtocolVersionV1)
	}
	opcode := binary.LittleEndian.Uint16(b[6:8])
	flags := FrameFlags(binary.LittleEndian.Uint16(b[8:10]))
	if err := flags.Validate(); err != nil {
		return FrameHeader{}, err
	}
	reserved := binary.LittleEndian.Uint16(b[10:12])
	if reserved != 0 {
		return FrameHeader{}, fmt.Errorf("%w: 0x%04x", ErrNonZeroReserved, reserved)
	}
	requestID := binary.LittleEndian.Uint32(b[12:16])
	payloadLen := binary.LittleEndian.Uint32(b[16:20])

	effectiveMax := min(maxFramePayload, MaxFramePayloadLen)
	if payloadLen > effectiveMax {
		return FrameHeader{}, fmt.Errorf("%w: payload_len %d > max %d", ErrFrameTooLarge, payloadLen, effectiveMax)
	}
	return FrameHeader{
		Version:    version,
		Opcode:     opcode,
		Flags:      flags,
		RequestID:  requestID,
		PayloadLen: payloadLen,
	}, nil
}

// Frame is a single framed binary packet on the wire.
type Frame struct {
	Header  FrameHeader
	Payload []byte
}

// NewUnfragmentedFrame constructs a v1 unfragmented wire frame.
func NewUnfragmentedFrame(opcode uint16, requestID uint32, payload []byte) (Frame, error) {
	if len(payload) > int(MaxFramePayloadLen) {
		return Frame{}, fmt.Errorf("%w: payload %d > %d", ErrFrameTooLarge, len(payload), MaxFramePayloadLen)
	}
	return Frame{
		Header: FrameHeader{
			Version:    ProtocolVersionV1,
			Opcode:     opcode,
			Flags:      FrameFlagsNone,
			RequestID:  requestID,
			PayloadLen: uint32(len(payload)),
		},
		Payload: payload,
	}, nil
}

// EncodeToBytes serializes the frame into header || payload bytes.
func (f Frame) EncodeToBytes() ([]byte, error) {
	if len(f.Payload) != int(f.Header.PayloadLen) {
		return nil, fmt.Errorf("%w: header payload_len %d != actual %d", ErrInvalidValue, f.Header.PayloadLen, len(f.Payload))
	}
	hdr := f.Header.Encode()
	out := make([]byte, FrameHeaderLen+len(f.Payload))
	copy(out[:FrameHeaderLen], hdr[:])
	copy(out[FrameHeaderLen:], f.Payload)
	return out, nil
}

// DecodeFrameFromSlice decodes one frame from input, returning the frame and bytes consumed.
func DecodeFrameFromSlice(input []byte, maxFramePayload uint32) (Frame, int, error) {
	if len(input) < FrameHeaderLen {
		return Frame{}, 0, ErrUnexpectedEOF
	}
	hdr, err := DecodeFrameHeader(input[:FrameHeaderLen], maxFramePayload)
	if err != nil {
		return Frame{}, 0, err
	}
	total := FrameHeaderLen + int(hdr.PayloadLen)
	if len(input) < total {
		return Frame{}, 0, ErrUnexpectedEOF
	}
	payload := make([]byte, int(hdr.PayloadLen))
	copy(payload, input[FrameHeaderLen:total])
	return Frame{Header: hdr, Payload: payload}, total, nil
}

// ReadFrame reads and validates one complete wire frame from r.
func ReadFrame(r io.Reader, maxFramePayload uint32) (Frame, error) {
	var hdrBuf [FrameHeaderLen]byte
	if _, err := io.ReadFull(r, hdrBuf[:]); err != nil {
		return Frame{}, err
	}
	hdr, err := DecodeFrameHeader(hdrBuf[:], maxFramePayload)
	if err != nil {
		return Frame{}, err
	}
	payload := make([]byte, int(hdr.PayloadLen))
	if _, err := io.ReadFull(r, payload); err != nil {
		return Frame{}, err
	}
	return Frame{Header: hdr, Payload: payload}, nil
}

// FragmentHeader is the 8-byte header prepended to fragmented frame payloads.
type FragmentHeader struct {
	StreamID      uint32
	FragmentIndex uint16
	FragmentCount uint16
}

// Encode serializes the FragmentHeader into an 8-byte little-endian array.
func (h FragmentHeader) Encode() [FragmentHeaderLen]byte {
	var out [FragmentHeaderLen]byte
	binary.LittleEndian.PutUint32(out[0:4], h.StreamID)
	binary.LittleEndian.PutUint16(out[4:6], h.FragmentIndex)
	binary.LittleEndian.PutUint16(out[6:8], h.FragmentCount)
	return out
}

// DecodeFragmentHeader validates and decodes an 8-byte FragmentHeader.
func DecodeFragmentHeader(b []byte) (FragmentHeader, error) {
	if len(b) < FragmentHeaderLen {
		return FragmentHeader{}, fmt.Errorf("%w: fragment payload shorter than %d-byte FragmentHeader", ErrFragment, FragmentHeaderLen)
	}
	streamID := binary.LittleEndian.Uint32(b[0:4])
	fragIndex := binary.LittleEndian.Uint16(b[4:6])
	fragCount := binary.LittleEndian.Uint16(b[6:8])
	if fragCount == 0 || fragCount > MaxFragmentCount {
		return FragmentHeader{}, fmt.Errorf("%w: invalid fragment_count %d (allowed 1..=%d)", ErrFragment, fragCount, MaxFragmentCount)
	}
	if fragIndex >= fragCount {
		return FragmentHeader{}, fmt.Errorf("%w: fragment_index %d >= fragment_count %d", ErrFragment, fragIndex, fragCount)
	}
	return FragmentHeader{
		StreamID:      streamID,
		FragmentIndex: fragIndex,
		FragmentCount: fragCount,
	}, nil
}

// FragmentPayload splits a logical payload into one or more bounded wire frames.
// If len(payload) <= effectiveMax, a single unfragmented frame is returned.
func FragmentPayload(opcode uint16, requestID uint32, payload []byte, maxFramePayload uint32, streamID uint32) ([]Frame, error) {
	if len(payload) > MaxReassembledMessageLen {
		return nil, fmt.Errorf("%w: message length %d > %d", ErrMessageTooLarge, len(payload), MaxReassembledMessageLen)
	}
	effectiveMax := int(min(maxFramePayload, MaxFramePayloadLen))
	if effectiveMax <= FragmentHeaderLen {
		return nil, fmt.Errorf("%w: max_frame_payload %d must exceed %d", ErrInvalidValue, effectiveMax, FragmentHeaderLen)
	}
	if len(payload) <= effectiveMax {
		f, err := NewUnfragmentedFrame(opcode, requestID, payload)
		if err != nil {
			return nil, err
		}
		return []Frame{f}, nil
	}

	chunkCap := effectiveMax - FragmentHeaderLen
	totalChunks := (len(payload) + chunkCap - 1) / chunkCap
	if totalChunks > int(MaxFragmentCount) {
		return nil, fmt.Errorf("%w: message requires %d fragments, exceeding max %d", ErrFragment, totalChunks, MaxFragmentCount)
	}

	fragCount := uint16(totalChunks)
	frames := make([]Frame, 0, totalChunks)
	for idx := 0; idx < totalChunks; idx++ {
		start := idx * chunkCap
		end := min(start+chunkCap, len(payload))
		chunk := payload[start:end]

		fragIndex := uint16(idx)
		flags := FlagFragmented
		if fragIndex == 0 {
			flags |= FlagFragmentFirst
		}
		if fragIndex+1 == fragCount {
			flags |= FlagFragmentLast
		}

		fh := FragmentHeader{
			StreamID:      streamID,
			FragmentIndex: fragIndex,
			FragmentCount: fragCount,
		}.Encode()

		framePayload := make([]byte, FragmentHeaderLen+len(chunk))
		copy(framePayload[:FragmentHeaderLen], fh[:])
		copy(framePayload[FragmentHeaderLen:], chunk)

		frames = append(frames, Frame{
			Header: FrameHeader{
				Version:    ProtocolVersionV1,
				Opcode:     opcode,
				Flags:      flags,
				RequestID:  requestID,
				PayloadLen: uint32(len(framePayload)),
			},
			Payload: framePayload,
		})
	}
	return frames, nil
}

// ReassembledMessage holds a complete logical message after optional reassembly.
type ReassembledMessage struct {
	Opcode    uint16
	RequestID uint32
	Payload   []byte
}

type inflightStream struct {
	opcode        uint16
	requestID     uint32
	fragmentCount uint16
	nextIndex     uint16
	buf           []byte
}

// Reassembler reassembles interleaved fragmented HMXP v1 wire frames while
// passing unfragmented frames through immediately.
type Reassembler struct {
	inflight map[uint32]*inflightStream
}

// NewReassembler constructs an empty Reassembler.
func NewReassembler() *Reassembler {
	return &Reassembler{
		inflight: make(map[uint32]*inflightStream),
	}
}

// InflightCount returns the number of incomplete fragmented streams.
func (r *Reassembler) InflightCount() int {
	return len(r.inflight)
}

// Clear drops all in-flight fragmented streams.
func (r *Reassembler) Clear() {
	clear(r.inflight)
}

// Push feeds a validated Frame into the reassembler.
// Returns (msg, nil) when a logical message completes, or (nil, nil) when
// awaiting additional fragments.
func (r *Reassembler) Push(frame Frame) (*ReassembledMessage, error) {
	if err := frame.Header.Flags.Validate(); err != nil {
		return nil, err
	}
	if !frame.Header.Flags.IsFragmented() {
		return &ReassembledMessage{
			Opcode:    frame.Header.Opcode,
			RequestID: frame.Header.RequestID,
			Payload:   frame.Payload,
		}, nil
	}

	fh, err := DecodeFragmentHeader(frame.Payload)
	if err != nil {
		return nil, err
	}
	chunk := frame.Payload[FragmentHeaderLen:]

	expectedFirst := fh.FragmentIndex == 0
	expectedLast := fh.FragmentIndex+1 == fh.FragmentCount
	if frame.Header.Flags.IsFirst() != expectedFirst {
		return nil, fmt.Errorf("%w: FlagFragmentFirst mismatch for fragment_index %d", ErrFragment, fh.FragmentIndex)
	}
	if frame.Header.Flags.IsLast() != expectedLast {
		return nil, fmt.Errorf("%w: FlagFragmentLast mismatch for fragment_index %d/%d", ErrFragment, fh.FragmentIndex, fh.FragmentCount)
	}

	if fh.FragmentIndex == 0 {
		if _, exists := r.inflight[fh.StreamID]; exists {
			return nil, fmt.Errorf("%w: duplicate stream_id %d already in flight", ErrFragment, fh.StreamID)
		}
		if fh.FragmentCount == 1 {
			if len(chunk) > MaxReassembledMessageLen {
				return nil, fmt.Errorf("%w: length %d > %d", ErrMessageTooLarge, len(chunk), MaxReassembledMessageLen)
			}
			out := make([]byte, len(chunk))
			copy(out, chunk)
			return &ReassembledMessage{
				Opcode:    frame.Header.Opcode,
				RequestID: frame.Header.RequestID,
				Payload:   out,
			}, nil
		}
		if len(r.inflight) >= MaxInflightFragmentStreams {
			return nil, fmt.Errorf("%w: exceeded max in-flight fragment streams (%d)", ErrFragment, MaxInflightFragmentStreams)
		}
		if len(chunk) > MaxReassembledMessageLen {
			return nil, fmt.Errorf("%w: length %d > %d", ErrMessageTooLarge, len(chunk), MaxReassembledMessageLen)
		}
		buf := make([]byte, len(chunk))
		copy(buf, chunk)
		r.inflight[fh.StreamID] = &inflightStream{
			opcode:        frame.Header.Opcode,
			requestID:     frame.Header.RequestID,
			fragmentCount: fh.FragmentCount,
			nextIndex:     1,
			buf:           buf,
		}
		return nil, nil
	}

	stream, ok := r.inflight[fh.StreamID]
	if !ok {
		return nil, fmt.Errorf("%w: unexpected fragment for unknown stream_id %d", ErrFragment, fh.StreamID)
	}
	if stream.opcode != frame.Header.Opcode {
		expected := stream.opcode
		delete(r.inflight, fh.StreamID)
		return nil, fmt.Errorf("%w: opcode mismatch on stream %d: expected 0x%04x, got 0x%04x", ErrFragment, fh.StreamID, expected, frame.Header.Opcode)
	}
	if stream.requestID != frame.Header.RequestID {
		expected := stream.requestID
		delete(r.inflight, fh.StreamID)
		return nil, fmt.Errorf("%w: request_id mismatch on stream %d: expected %d, got %d", ErrFragment, fh.StreamID, expected, frame.Header.RequestID)
	}
	if stream.fragmentCount != fh.FragmentCount {
		expected := stream.fragmentCount
		delete(r.inflight, fh.StreamID)
		return nil, fmt.Errorf("%w: fragment_count mismatch on stream %d: expected %d, got %d", ErrFragment, fh.StreamID, expected, fh.FragmentCount)
	}
	if stream.nextIndex != fh.FragmentIndex {
		expected := stream.nextIndex
		delete(r.inflight, fh.StreamID)
		return nil, fmt.Errorf("%w: out-of-order fragment on stream %d: expected %d, got %d", ErrFragment, fh.StreamID, expected, fh.FragmentIndex)
	}
	if len(stream.buf)+len(chunk) > MaxReassembledMessageLen {
		newLen := len(stream.buf) + len(chunk)
		delete(r.inflight, fh.StreamID)
		return nil, fmt.Errorf("%w: reassembled length %d > %d", ErrMessageTooLarge, newLen, MaxReassembledMessageLen)
	}
	stream.buf = append(stream.buf, chunk...)
	stream.nextIndex++

	if stream.nextIndex == stream.fragmentCount {
		delete(r.inflight, fh.StreamID)
		return &ReassembledMessage{
			Opcode:    stream.opcode,
			RequestID: stream.requestID,
			Payload:   stream.buf,
		}, nil
	}
	return nil, nil
}
