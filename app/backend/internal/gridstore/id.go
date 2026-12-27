package gridstore

import (
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	PrefixWorkspace = "ws_"
	PrefixTab       = "tab_"
	PrefixStack     = "stk_"
	PrefixSurface   = "sfc_"
	PrefixResource  = "res_"

	ulidEncodedLen  = 26
	crockfordBase32 = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
)

var (
	ErrInvalidID   = errors.New("gridstore: invalid id")
	ErrInvalidSlug = errors.New("gridstore: invalid workspace slug")
	ErrInvalidTag  = errors.New("gridstore: invalid tag")
	ErrInvalidOpID = errors.New("gridstore: invalid op_id")

	slugPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	tagPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
	opIDPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)
	closedIDPattern = regexp.MustCompile(`^[0-9]{1,32}$`)
)

var crockfordDecode = func() [256]int8 {
	var t [256]int8
	for i := range t {
		t[i] = -1
	}
	for i := 0; i < len(crockfordBase32); i++ {
		t[crockfordBase32[i]] = int8(i)
	}
	return t
}()

type ulidGen struct {
	mu     sync.Mutex
	lastMs uint64
	lastR  [10]byte
}

var defaultULIDGen ulidGen

func (g *ulidGen) next(now time.Time) string {
	ms := uint64(now.UnixMilli())

	g.mu.Lock()
	defer g.mu.Unlock()

	var ent [10]byte
	if ms == g.lastMs {
		ent = g.lastR
		carry := true
		for i := len(ent) - 1; i >= 0 && carry; i-- {
			ent[i]++
			carry = ent[i] == 0
		}
		if carry {
			// Extremely unlikely 80-bit overflow within 1ms: bump ms by 1.
			ms++
			_, _ = rand.Read(ent[:])
		}
	} else {
		if ms < g.lastMs {
			ms = g.lastMs
		}
		_, _ = rand.Read(ent[:])
	}
	g.lastMs = ms
	g.lastR = ent

	var raw [16]byte
	raw[0] = byte(ms >> 40)
	raw[1] = byte(ms >> 32)
	raw[2] = byte(ms >> 24)
	raw[3] = byte(ms >> 16)
	raw[4] = byte(ms >> 8)
	raw[5] = byte(ms)
	copy(raw[6:], ent[:])

	return encodeULID(raw)
}

func encodeULID(b [16]byte) string {
	var dst [ulidEncodedLen]byte
	// 48-bit timestamp (10 chars) from b[0..5]
	dst[0] = crockfordBase32[(b[0]&224)>>5]
	dst[1] = crockfordBase32[b[0]&31]
	dst[2] = crockfordBase32[(b[1]&248)>>3]
	dst[3] = crockfordBase32[((b[1]&7)<<2)|((b[2]&192)>>6)]
	dst[4] = crockfordBase32[(b[2]&62)>>1]
	dst[5] = crockfordBase32[((b[2]&1)<<4)|((b[3]&240)>>4)]
	dst[6] = crockfordBase32[((b[3]&15)<<1)|((b[4]&128)>>7)]
	dst[7] = crockfordBase32[(b[4]&124)>>2]
	dst[8] = crockfordBase32[((b[4]&3)<<3)|((b[5]&224)>>5)]
	dst[9] = crockfordBase32[b[5]&31]

	// 80-bit entropy (16 chars) from b[6..15]
	dst[10] = crockfordBase32[(b[6]&248)>>3]
	dst[11] = crockfordBase32[((b[6]&7)<<2)|((b[7]&192)>>6)]
	dst[12] = crockfordBase32[(b[7]&62)>>1]
	dst[13] = crockfordBase32[((b[7]&1)<<4)|((b[8]&240)>>4)]
	dst[14] = crockfordBase32[((b[8]&15)<<1)|((b[9]&128)>>7)]
	dst[15] = crockfordBase32[(b[9]&124)>>2]
	dst[16] = crockfordBase32[((b[9]&3)<<3)|((b[10]&224)>>5)]
	dst[17] = crockfordBase32[b[10]&31]
	dst[18] = crockfordBase32[(b[11]&248)>>3]
	dst[19] = crockfordBase32[((b[11]&7)<<2)|((b[12]&192)>>6)]
	dst[20] = crockfordBase32[(b[12]&62)>>1]
	dst[21] = crockfordBase32[((b[12]&1)<<4)|((b[13]&240)>>4)]
	dst[22] = crockfordBase32[((b[13]&15)<<1)|((b[14]&128)>>7)]
	dst[23] = crockfordBase32[(b[14]&124)>>2]
	dst[24] = crockfordBase32[((b[14]&3)<<3)|((b[15]&224)>>5)]
	dst[25] = crockfordBase32[b[15]&31]

	return string(dst[:])
}

// NewWorkspaceID generates a prefixed monotonic ULID for a workspace.
func NewWorkspaceID() string { return PrefixWorkspace + defaultULIDGen.next(time.Now()) }

// NewTabID generates a prefixed monotonic ULID for a tab.
func NewTabID() string { return PrefixTab + defaultULIDGen.next(time.Now()) }

// NewStackID generates a prefixed monotonic ULID for a layout stack node.
func NewStackID() string { return PrefixStack + defaultULIDGen.next(time.Now()) }

// NewSurfaceID generates a prefixed monotonic ULID for a surface.
func NewSurfaceID() string { return PrefixSurface + defaultULIDGen.next(time.Now()) }

// NewResourceID generates a prefixed monotonic ULID for a resource.
func NewResourceID() string { return PrefixResource + defaultULIDGen.next(time.Now()) }

func hasUnsafePathOrControl(s string) bool {
	if strings.Contains(s, "..") || strings.ContainsAny(s, "/\\\x00") {
		return true
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// ValidateID validates that id starts with prefix followed by a 26-character
// canonical Crockford Base32 ULID and contains no path traversal or control bytes.
func ValidateID(prefix, id string) error {
	if prefix == "" {
		return fmt.Errorf("%w: empty prefix", ErrInvalidID)
	}
	if hasUnsafePathOrControl(id) {
		return fmt.Errorf("%w: forbidden characters in %q", ErrInvalidID, id)
	}
	if !strings.HasPrefix(id, prefix) {
		return fmt.Errorf("%w: %q missing prefix %q", ErrInvalidID, id, prefix)
	}
	body := id[len(prefix):]
	if len(body) != ulidEncodedLen {
		return fmt.Errorf("%w: %q body length %d != %d", ErrInvalidID, id, len(body), ulidEncodedLen)
	}
	for i := 0; i < len(body); i++ {
		if crockfordDecode[body[i]] < 0 {
			return fmt.Errorf("%w: invalid Crockford Base32 character %q in %q", ErrInvalidID, body[i], id)
		}
	}
	// ULID top bit of 130 bits (max 2 bits overflow) -> first char must be <= '7'.
	if crockfordDecode[body[0]] > 7 {
		return fmt.Errorf("%w: ULID timestamp overflow in %q", ErrInvalidID, id)
	}
	return nil
}

// ValidateWorkspaceID validates a ws_<ulid> identifier.
func ValidateWorkspaceID(id string) error { return ValidateID(PrefixWorkspace, id) }

// ValidateTabID validates a tab_<ulid> identifier.
func ValidateTabID(id string) error { return ValidateID(PrefixTab, id) }

// ValidateStackID validates a stk_<ulid> identifier.
func ValidateStackID(id string) error { return ValidateID(PrefixStack, id) }

// ValidateSurfaceID validates a sfc_<ulid> identifier.
func ValidateSurfaceID(id string) error { return ValidateID(PrefixSurface, id) }

// ValidateResourceID validates a res_<ulid> identifier.
func ValidateResourceID(id string) error { return ValidateID(PrefixResource, id) }

// ValidateWorkspaceSlug enforces ^[a-z0-9][a-z0-9._-]{0,63}$ without ".." or path separators.
func ValidateWorkspaceSlug(slug string) error {
	if hasUnsafePathOrControl(slug) {
		return fmt.Errorf("%w: forbidden characters in %q", ErrInvalidSlug, slug)
	}
	if !slugPattern.MatchString(slug) {
		return fmt.Errorf("%w: %q must match ^[a-z0-9][a-z0-9._-]{0,63}$", ErrInvalidSlug, slug)
	}
	return nil
}

// ValidateTag enforces a safe tag token without path separators or control chars.
func ValidateTag(tag string) error {
	if hasUnsafePathOrControl(tag) {
		return fmt.Errorf("%w: forbidden characters in %q", ErrInvalidTag, tag)
	}
	if !tagPattern.MatchString(tag) {
		return fmt.Errorf("%w: %q must match ^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$", ErrInvalidTag, tag)
	}
	return nil
}

// ValidateOpID validates an idempotency operation identifier.
func ValidateOpID(opID string) error {
	if hasUnsafePathOrControl(opID) {
		return fmt.Errorf("%w: forbidden characters in %q", ErrInvalidOpID, opID)
	}
	if !opIDPattern.MatchString(opID) {
		return fmt.Errorf("%w: %q must match ^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$", ErrInvalidOpID, opID)
	}
	return nil
}

// ValidateClosedID validates a closed-ring filename stem (bare unix-nanos digits).
func ValidateClosedID(id string) error {
	if hasUnsafePathOrControl(id) || !closedIDPattern.MatchString(id) {
		return fmt.Errorf("%w: invalid closed entry id %q", ErrInvalidID, id)
	}
	return nil
}
