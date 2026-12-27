package gridstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"hexokit/internal/fsatomic"
)

// ClosedRingCap bounds the per-workspace recently-closed undo ring
// (grid/closed/<ws_id>/<unix-nanos>.json).
const ClosedRingCap = 10

const closedJSONExt = ".json"

// ClosedEntry is one record in grid/closed/<ws_id>/ capturing closed tab or
// surface metadata for reopen (Cmd+Shift+T).
type ClosedEntry struct {
	ID          string     `json:"id"`
	ClosedAt    time.Time  `json:"closed_at"`
	WorkspaceID string     `json:"workspace_id"`
	Kind        ClosedKind `json:"kind"`
	TabID       string     `json:"tab_id,omitempty"`
	Tab         *Tab       `json:"tab,omitempty"`
	Surfaces    []Surface  `json:"surfaces,omitempty"`
	Resources   []Resource `json:"resources,omitempty"`
}

func (s *Store) closedDir(wsID string) (string, error) {
	if err := ValidateWorkspaceID(wsID); err != nil {
		return "", err
	}
	return filepath.Join(s.dir, "closed", wsID), nil
}

// PushClosed appends entry to <dir>/closed/<ws_id>/<unix-nanos>.json, assigning
// ID and ClosedAt, and prunes oldest entries beyond ClosedRingCap.
func (s *Store) PushClosed(wsID string, entry ClosedEntry) (ClosedEntry, error) {
	if _, err := ParseClosedKind(string(entry.Kind)); err != nil {
		return entry, err
	}
	dir, err := s.closedDir(wsID)
	if err != nil {
		return entry, err
	}
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return entry, fmt.Errorf("closed push mkdir %s: %w", wsID, err)
	}

	now := time.Now().UTC()
	entry.ClosedAt = now
	entry.WorkspaceID = wsID

	nanos := now.UnixNano()
	path := filepath.Join(dir, strconv.FormatInt(nanos, 10)+closedJSONExt)
	for {
		if _, err := os.Lstat(path); err != nil {
			break
		}
		nanos++
		path = filepath.Join(dir, strconv.FormatInt(nanos, 10)+closedJSONExt)
	}
	entry.ID = strconv.FormatInt(nanos, 10)

	data, err := json.MarshalIndent(entry, "", "  ")
	if err != nil {
		return entry, fmt.Errorf("closed push marshal %s: %w", wsID, err)
	}
	if err := fsatomic.WriteFileSync(path, data, fileMode); err != nil {
		return entry, fmt.Errorf("closed push write %s: %w", wsID, err)
	}
	if err := s.pruneClosed(wsID); err != nil {
		return entry, fmt.Errorf("closed prune %s: %w", wsID, err)
	}
	return entry, nil
}

func (s *Store) pruneClosed(wsID string) error {
	ids, err := s.closedIDs(wsID)
	if err != nil {
		return err
	}
	dir, err := s.closedDir(wsID)
	if err != nil {
		return err
	}
	for len(ids) > ClosedRingCap {
		oldest := ids[0]
		ids = ids[1:]
		if err := os.Remove(filepath.Join(dir, oldest+closedJSONExt)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (s *Store) closedIDs(wsID string) ([]string, error) {
	dir, err := s.closedDir(wsID)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), closedJSONExt) {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), closedJSONExt)
		if ValidateClosedID(stem) != nil {
			continue
		}
		out = append(out, stem)
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := strconv.ParseInt(out[i], 10, 64)
		b, _ := strconv.ParseInt(out[j], 10, 64)
		return a < b
	})
	return out, nil
}

// ListClosed returns the workspace's recently-closed entries newest-first.
func (s *Store) ListClosed(wsID string) ([]ClosedEntry, error) {
	ids, err := s.closedIDs(wsID)
	if err != nil {
		return nil, err
	}
	out := make([]ClosedEntry, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- {
		rec, err := s.LoadClosed(wsID, ids[i])
		if err != nil || rec == nil {
			continue
		}
		out = append(out, *rec)
	}
	return out, nil
}

// LoadClosed loads a single closed entry by ID, returning (nil, nil) when absent.
func (s *Store) LoadClosed(wsID, closedID string) (*ClosedEntry, error) {
	dir, err := s.closedDir(wsID)
	if err != nil {
		return nil, err
	}
	if err := ValidateClosedID(closedID); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, closedID+closedJSONExt))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var entry ClosedEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return nil, fmt.Errorf("decode closed entry %s/%s: %w", wsID, closedID, err)
	}
	return &entry, nil
}

// DeleteClosed removes a closed entry by ID (idempotent when missing).
func (s *Store) DeleteClosed(wsID, closedID string) error {
	dir, err := s.closedDir(wsID)
	if err != nil {
		return err
	}
	if err := ValidateClosedID(closedID); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, closedID+closedJSONExt)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
