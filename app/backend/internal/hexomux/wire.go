// Package hexomux implements Wire Protocol v1 (HMXP) framing, message
// encoding/decoding, Unix domain socket client management, and mux_id socket
// resolution for shllai/hexomux (hexomuxd).
package hexomux

import (
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf8"
)

// Sentinel errors returned during HMXP v1 wire decoding, encoding, and framing.
var (
	ErrInvalidMagic       = errors.New("hexomux: invalid protocol magic")
	ErrUnsupportedVersion = errors.New("hexomux: unsupported protocol version")
	ErrNonZeroReserved    = errors.New("hexomux: non-zero reserved header field")
	ErrInvalidFlags       = errors.New("hexomux: invalid frame flags")
	ErrFrameTooLarge      = errors.New("hexomux: frame payload exceeds maximum")
	ErrMessageTooLarge    = errors.New("hexomux: reassembled message exceeds maximum")
	ErrUnknownOpcode      = errors.New("hexomux: unknown opcode")
	ErrUnexpectedEOF      = errors.New("hexomux: unexpected end of buffer")
	ErrTrailingBytes      = errors.New("hexomux: unexpected trailing bytes")
	ErrInvalidUTF8        = errors.New("hexomux: invalid UTF-8 sequence")
	ErrInvalidValue       = errors.New("hexomux: invalid field value")
	ErrLimitExceeded      = errors.New("hexomux: protocol limit exceeded")
	ErrFragment           = errors.New("hexomux: fragmentation protocol error")
)

// WireWriter encodes little-endian HMXP v1 binary payloads with bounds checks.
type WireWriter struct {
	buf []byte
}

// NewWireWriter returns an empty WireWriter.
func NewWireWriter() *WireWriter {
	return &WireWriter{}
}

// NewWireWriterCap returns a WireWriter pre-allocated for capHint bytes.
func NewWireWriterCap(capHint int) *WireWriter {
	return &WireWriter{buf: make([]byte, 0, capHint)}
}

// Bytes returns the encoded bytes.
func (w *WireWriter) Bytes() []byte {
	return w.buf
}

// Len returns the current number of written bytes.
func (w *WireWriter) Len() int {
	return len(w.buf)
}

// PatchUint16 overwrites a little-endian uint16 at offset.
func (w *WireWriter) PatchUint16(offset int, v uint16) {
	binary.LittleEndian.PutUint16(w.buf[offset:offset+2], v)
}

// WriteUint8 writes a single byte.
func (w *WireWriter) WriteUint8(v uint8) {
	w.buf = append(w.buf, v)
}

// WriteBool writes a strict HMXP boolean byte (0 or 1).
func (w *WireWriter) WriteBool(v bool) {
	if v {
		w.buf = append(w.buf, 1)
	} else {
		w.buf = append(w.buf, 0)
	}
}

// WriteUint16 writes a little-endian uint16.
func (w *WireWriter) WriteUint16(v uint16) {
	w.buf = binary.LittleEndian.AppendUint16(w.buf, v)
}

// WriteUint32 writes a little-endian uint32.
func (w *WireWriter) WriteUint32(v uint32) {
	w.buf = binary.LittleEndian.AppendUint32(w.buf, v)
}

// WriteInt32 writes a little-endian int32.
func (w *WireWriter) WriteInt32(v int32) {
	w.buf = binary.LittleEndian.AppendUint32(w.buf, uint32(v))
}

// WriteUint64 writes a little-endian uint64.
func (w *WireWriter) WriteUint64(v uint64) {
	w.buf = binary.LittleEndian.AppendUint64(w.buf, v)
}

// WriteRaw appends raw bytes directly to the buffer.
func (w *WireWriter) WriteRaw(b []byte) {
	w.buf = append(w.buf, b...)
}

// WriteBytesU32 writes a u32-length-prefixed byte slice up to maxLen.
func (w *WireWriter) WriteBytesU32(field string, b []byte, maxLen int) error {
	if len(b) > maxLen || len(b) > int(^uint32(0)) {
		return fmt.Errorf("%w: %s length %d exceeds max %d", ErrLimitExceeded, field, len(b), maxLen)
	}
	w.WriteUint32(uint32(len(b)))
	w.buf = append(w.buf, b...)
	return nil
}

// WriteStrU16 writes a UTF-8 validated, u16-length-prefixed string up to maxLen.
func (w *WireWriter) WriteStrU16(field string, s string, maxLen int) error {
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: %s", ErrInvalidUTF8, field)
	}
	if len(s) > maxLen || len(s) > int(^uint16(0)) {
		return fmt.Errorf("%w: %s length %d exceeds max %d", ErrLimitExceeded, field, len(s), maxLen)
	}
	w.WriteUint16(uint16(len(s)))
	w.buf = append(w.buf, s...)
	return nil
}

// WriteStrU32 writes a UTF-8 validated, u32-length-prefixed string up to maxLen.
func (w *WireWriter) WriteStrU32(field string, s string, maxLen int) error {
	if !utf8.ValidString(s) {
		return fmt.Errorf("%w: %s", ErrInvalidUTF8, field)
	}
	return w.WriteBytesU32(field, []byte(s), maxLen)
}

// WriteOptStrU16 writes a bool presence tag followed by a u16-length-prefixed string when present.
func (w *WireWriter) WriteOptStrU16(field string, s *string, maxLen int) error {
	if s == nil {
		w.WriteBool(false)
		return nil
	}
	w.WriteBool(true)
	return w.WriteStrU16(field, *s, maxLen)
}

// WireReader decodes little-endian HMXP v1 binary payloads with strict EOF and bounds validation.
type WireReader struct {
	buf []byte
	pos int
}

// NewWireReader returns a WireReader positioned at the start of buf.
func NewWireReader(buf []byte) *WireReader {
	return &WireReader{buf: buf}
}

// Remaining returns the number of unread bytes.
func (r *WireReader) Remaining() int {
	if r.pos >= len(r.buf) {
		return 0
	}
	return len(r.buf) - r.pos
}

// Finish verifies that no trailing unread bytes remain.
func (r *WireReader) Finish() error {
	if rem := r.Remaining(); rem != 0 {
		return fmt.Errorf("%w: %d bytes remaining", ErrTrailingBytes, rem)
	}
	return nil
}

// ReadExact returns a slice of the next n bytes or ErrUnexpectedEOF.
func (r *WireReader) ReadExact(n int) ([]byte, error) {
	if n < 0 || n > r.Remaining() {
		return nil, ErrUnexpectedEOF
	}
	slice := r.buf[r.pos : r.pos+n]
	r.pos += n
	return slice, nil
}

// ReadUint8 reads a single byte.
func (r *WireReader) ReadUint8() (uint8, error) {
	b, err := r.ReadExact(1)
	if err != nil {
		return 0, err
	}
	return b[0], nil
}

// ReadBool reads a strict boolean byte (only 0 or 1 accepted).
func (r *WireReader) ReadBool(field string) (bool, error) {
	v, err := r.ReadUint8()
	if err != nil {
		return false, err
	}
	switch v {
	case 0:
		return false, nil
	case 1:
		return true, nil
	default:
		return false, fmt.Errorf("%w: %s expected boolean 0 or 1, got %d", ErrInvalidValue, field, v)
	}
}

// ReadUint16 reads a little-endian uint16.
func (r *WireReader) ReadUint16() (uint16, error) {
	b, err := r.ReadExact(2)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint16(b), nil
}

// ReadUint32 reads a little-endian uint32.
func (r *WireReader) ReadUint32() (uint32, error) {
	b, err := r.ReadExact(4)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b), nil
}

// ReadInt32 reads a little-endian int32.
func (r *WireReader) ReadInt32() (int32, error) {
	u, err := r.ReadUint32()
	if err != nil {
		return 0, err
	}
	return int32(u), nil
}

// ReadUint64 reads a little-endian uint64.
func (r *WireReader) ReadUint64() (uint64, error) {
	b, err := r.ReadExact(8)
	if err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b), nil
}

// ReadBytesU32 reads a u32-length-prefixed byte slice bounded by maxLen.
func (r *WireReader) ReadBytesU32(field string, maxLen int) ([]byte, error) {
	n, err := r.ReadUint32()
	if err != nil {
		return nil, err
	}
	if int(n) > maxLen || uint64(n) > uint64(maxLen) {
		return nil, fmt.Errorf("%w: %s length %d exceeds max %d", ErrLimitExceeded, field, n, maxLen)
	}
	raw, err := r.ReadExact(int(n))
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(raw))
	copy(out, raw)
	return out, nil
}

// ReadStrU16 reads a UTF-8 validated, u16-length-prefixed string bounded by maxLen.
func (r *WireReader) ReadStrU16(field string, maxLen int) (string, error) {
	n, err := r.ReadUint16()
	if err != nil {
		return "", err
	}
	if int(n) > maxLen {
		return "", fmt.Errorf("%w: %s length %d exceeds max %d", ErrLimitExceeded, field, n, maxLen)
	}
	raw, err := r.ReadExact(int(n))
	if err != nil {
		return "", err
	}
	if !utf8.Valid(raw) {
		return "", fmt.Errorf("%w: %s", ErrInvalidUTF8, field)
	}
	return string(raw), nil
}

// ReadStrU32 reads a UTF-8 validated, u32-length-prefixed string bounded by maxLen.
func (r *WireReader) ReadStrU32(field string, maxLen int) (string, error) {
	raw, err := r.ReadBytesU32(field, maxLen)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(raw) {
		return "", fmt.Errorf("%w: %s", ErrInvalidUTF8, field)
	}
	return string(raw), nil
}

// ReadOptStrU16 reads an optional u16-length-prefixed string.
func (r *WireReader) ReadOptStrU16(field string, maxLen int) (*string, error) {
	present, err := r.ReadBool(field)
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, nil
	}
	s, err := r.ReadStrU16(field, maxLen)
	if err != nil {
		return nil, err
	}
	return &s, nil
}
