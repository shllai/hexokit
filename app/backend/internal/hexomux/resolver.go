package hexomux

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"hexokit/internal/apphome"
)

// ErrInvalidMuxID indicates a mux_id failed strict allowlist validation.
var ErrInvalidMuxID = errors.New("hexomux: invalid mux_id")

var muxIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidateMuxID enforces the strict allowlist ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$
// and rejects path traversal ("..") or path separators before any filesystem
// or socket operation (Constitution §I).
func ValidateMuxID(id string) error {
	if id == "" || len(id) > 64 {
		return fmt.Errorf("%w: length %d outside 1..=64", ErrInvalidMuxID, len(id))
	}
	if strings.Contains(id, "..") || strings.ContainsAny(id, "/\\\x00") {
		return fmt.Errorf("%w: forbidden path sequence in %q", ErrInvalidMuxID, id)
	}
	if !muxIDPattern.MatchString(id) {
		return fmt.Errorf("%w: %q does not match ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$", ErrInvalidMuxID, id)
	}
	return nil
}

// SocketResolver maps a validated mux_id to its hexomuxd Unix socket path.
type SocketResolver interface {
	SocketPath(muxID string) (string, error)
}

// StateDirResolver resolves mux_id sockets under <apphome.StateDir()>/mux/<mux_id>/hexomux.sock.
type StateDirResolver struct{}

// SocketPath validates muxID and returns <apphome.StateDir()>/mux/<mux_id>/hexomux.sock.
func (StateDirResolver) SocketPath(muxID string) (string, error) {
	if err := ValidateMuxID(muxID); err != nil {
		return "", err
	}
	stateDir, err := apphome.StateDir()
	if err != nil {
		return "", fmt.Errorf("hexomux: resolve state dir: %w", err)
	}
	return filepath.Join(stateDir, "mux", muxID, "hexomux.sock"), nil
}

// BaseDirResolver resolves mux_id sockets under <BaseDir>/<mux_id>/hexomux.sock
// (used by isolated tests).
type BaseDirResolver struct {
	BaseDir string
}

// SocketPath validates muxID and returns <BaseDir>/<mux_id>/hexomux.sock.
func (r BaseDirResolver) SocketPath(muxID string) (string, error) {
	if err := ValidateMuxID(muxID); err != nil {
		return "", err
	}
	if r.BaseDir == "" {
		return "", errors.New("hexomux: BaseDirResolver requires non-empty BaseDir")
	}
	return filepath.Join(r.BaseDir, muxID, "hexomux.sock"), nil
}
