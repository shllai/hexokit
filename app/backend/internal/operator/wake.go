package operator

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"hexokit/internal/apphome"
	"hexokit/internal/fsatomic"
	"hexokit/internal/validate"
)

const (
	// HostScope is the scope key used in host.wake, run directories, and
	// @rk_win_operator_workspace for host-wide watches (workspace: "").
	HostScope = "_rk-host"

	// HostWakeFileName is the single host-level operator wake marker file.
	HostWakeFileName = "host.wake"

	// DefaultWakeReason is used when no wake reason is supplied or a stored
	// wake reason cannot be normalized.
	DefaultWakeReason = "manual"

	// MaxWakeReasonRunes bounds a wake trigger reason.
	MaxWakeReasonRunes = 120
)

// WakeEntry is one pending workspace (or HostScope) trigger inside host.wake.
type WakeEntry struct {
	At     int64  `json:"at"`
	Reason string `json:"reason"`
}

type hostWakeFile struct {
	Triggers map[string]WakeEntry `json:"triggers"`
}

// HostWakePath resolves <state home>/operator/host.wake.
func HostWakePath() (string, error) {
	root, err := apphome.StateDir()
	if err != nil {
		return "", fmt.Errorf("resolving host wake path: %w", err)
	}
	return filepath.Join(root, stateSubdir, HostWakeFileName), nil
}

// NormalizeWakeReason trims reason, maps empty to DefaultWakeReason, and
// rejects control characters or strings exceeding MaxWakeReasonRunes.
func NormalizeWakeReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return DefaultWakeReason, nil
	}
	for _, r := range reason {
		if unicode.IsControl(r) {
			return "", errors.New("wake reason must not contain control characters")
		}
	}
	if utf8.RuneCountInString(reason) > MaxWakeReasonRunes {
		return "", fmt.Errorf("wake reason must be at most %d characters", MaxWakeReasonRunes)
	}
	return reason, nil
}

func normalizeWakeScope(workspace string) (string, error) {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return HostScope, nil
	}
	if msg := validate.ValidateServerName(ws); msg != "" {
		return "", errors.New(msg)
	}
	return ws, nil
}

// WriteHostWake atomically coalesces a wake trigger for workspace ("" maps to
// HostScope) into host.wake under host.wake.lock. Newest reason wins per
// workspace without clobbering other pending workspaces.
func WriteHostWake(path, workspace, reason string, now time.Time) error {
	scope, err := normalizeWakeScope(workspace)
	if err != nil {
		return err
	}
	normReason, err := NormalizeWakeReason(reason)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return fmt.Errorf("cannot create %s: %w", filepath.Dir(path), err)
	}
	release, err := acquireLock(path + lockSuffix)
	if err != nil {
		return err
	}
	defer release()

	triggers := map[string]WakeEntry{}
	if existing, rerr := ReadHostWake(path); rerr == nil && len(existing) > 0 {
		for k, v := range existing {
			triggers[k] = v
		}
	} else if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		// Preserve a fallback host-wide wake if an existing file was corrupt.
		triggers[HostScope] = WakeEntry{At: now.Unix(), Reason: DefaultWakeReason}
	}
	triggers[scope] = WakeEntry{At: now.Unix(), Reason: normReason}

	payload, err := json.MarshalIndent(hostWakeFile{Triggers: triggers}, "", "  ")
	if err != nil {
		return err
	}
	return fsatomic.WriteFile(path, append(payload, '\n'), fileMode)
}

// ReadHostWake reads pending triggers from host.wake without deleting it.
// Returns (nil, nil) when the file is absent.
func ReadHostWake(path string) (map[string]WakeEntry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var doc hostWakeFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if len(doc.Triggers) == 0 {
		return nil, nil
	}
	out := make(map[string]WakeEntry, len(doc.Triggers))
	for k, v := range doc.Triggers {
		scope, serr := normalizeWakeScope(k)
		if serr != nil {
			continue
		}
		reason, rerr := NormalizeWakeReason(v.Reason)
		if rerr != nil {
			reason = DefaultWakeReason
		}
		out[scope] = WakeEntry{At: v.At, Reason: reason}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// ConsumeHostWake atomically reads and removes host.wake under host.wake.lock.
// Absent file returns (nil, nil). A corrupt file is removed and treated as a
// single HostScope "manual" trigger so a bad file never wedges wakes.
func ConsumeHostWake(path string) (map[string]WakeEntry, error) {
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), dirMode); err != nil {
		return nil, fmt.Errorf("cannot create %s: %w", filepath.Dir(path), err)
	}
	release, err := acquireLock(path + lockSuffix)
	if err != nil {
		return nil, err
	}
	defer release()

	triggers, readErr := ReadHostWake(path)
	if rmErr := os.Remove(path); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
		return nil, rmErr
	}
	if readErr != nil {
		return map[string]WakeEntry{
			HostScope: {At: clock().UTC().Unix(), Reason: DefaultWakeReason},
		}, nil
	}
	return triggers, nil
}
