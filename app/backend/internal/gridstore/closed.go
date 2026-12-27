package gridstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// ClosedRingCap bounds the per-workspace recently-closed undo ring in state.db.
const ClosedRingCap = 10

const closedJSONExt = ".json"

// ClosedEntry is one record in the closed ring capturing closed tab or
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

// PushClosed appends entry to the workspace's closed ring in state.db,
// assigning ID and ClosedAt, and prunes oldest entries beyond ClosedRingCap.
func (s *Store) PushClosed(wsID string, entry ClosedEntry) (ClosedEntry, error) {
	var out ClosedEntry
	err := s.withImmediateTx(func(ctx context.Context, tx *sql.Tx) error {
		var perr error
		out, perr = pushClosedTx(ctx, tx, wsID, entry)
		return perr
	})
	if err != nil {
		return entry, err
	}
	return out, nil
}

func pushClosedTx(ctx context.Context, tx *sql.Tx, wsID string, entry ClosedEntry) (ClosedEntry, error) {
	if _, err := ParseClosedKind(string(entry.Kind)); err != nil {
		return entry, err
	}
	if err := ValidateWorkspaceID(wsID); err != nil {
		return entry, err
	}

	now := time.Now().UTC()
	entry.ClosedAt = now
	entry.WorkspaceID = wsID

	nanos := now.UnixNano()
	for {
		candidate := strconv.FormatInt(nanos, 10)
		var exists int
		err := tx.QueryRowContext(ctx,
			`SELECT 1 FROM closed WHERE workspace_id = ? AND id = ?`,
			wsID, candidate,
		).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			entry.ID = candidate
			break
		}
		if err != nil {
			return entry, fmt.Errorf("closed id check %s: %w", wsID, err)
		}
		nanos++
	}

	data, err := json.Marshal(entry)
	if err != nil {
		return entry, fmt.Errorf("closed push marshal %s: %w", wsID, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO closed (workspace_id, id, closed_at_ns, kind, entry_json)
		 VALUES (?, ?, ?, ?, ?)`,
		wsID, entry.ID, nanos, string(entry.Kind), string(data),
	); err != nil {
		return entry, fmt.Errorf("closed push insert %s: %w", wsID, err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM closed
		 WHERE workspace_id = ?
		   AND id NOT IN (
		       SELECT id FROM closed
		       WHERE workspace_id = ?
		       ORDER BY closed_at_ns DESC, id DESC
		       LIMIT ?
		   )`,
		wsID, wsID, ClosedRingCap,
	); err != nil {
		return entry, fmt.Errorf("closed prune %s: %w", wsID, err)
	}
	return entry, nil
}

// ListClosed returns the workspace's recently-closed entries newest-first.
func (s *Store) ListClosed(wsID string) ([]ClosedEntry, error) {
	if err := ValidateWorkspaceID(wsID); err != nil {
		return nil, err
	}
	var out []ClosedEntry
	err := s.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			`SELECT entry_json FROM closed
			 WHERE workspace_id = ?
			 ORDER BY closed_at_ns DESC, id DESC`,
			wsID,
		)
		if err != nil {
			return err
		}
		defer rows.Close()

		for rows.Next() {
			var raw string
			if err := rows.Scan(&raw); err != nil {
				return err
			}
			var rec ClosedEntry
			if err := json.Unmarshal([]byte(raw), &rec); err != nil {
				continue
			}
			out = append(out, rec)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// LoadClosed loads a single closed entry by ID, returning (nil, nil) when absent.
func (s *Store) LoadClosed(wsID, closedID string) (*ClosedEntry, error) {
	if err := ValidateWorkspaceID(wsID); err != nil {
		return nil, err
	}
	if err := ValidateClosedID(closedID); err != nil {
		return nil, err
	}
	var entry *ClosedEntry
	err := s.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		var raw string
		err := tx.QueryRowContext(ctx,
			`SELECT entry_json FROM closed WHERE workspace_id = ? AND id = ?`,
			wsID, closedID,
		).Scan(&raw)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		var rec ClosedEntry
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			return fmt.Errorf("decode closed entry %s/%s: %w", wsID, closedID, err)
		}
		entry = &rec
		return nil
	})
	if err != nil {
		return nil, err
	}
	return entry, nil
}

// DeleteClosed removes a closed entry by ID (idempotent when missing).
func (s *Store) DeleteClosed(wsID, closedID string) error {
	if err := ValidateWorkspaceID(wsID); err != nil {
		return err
	}
	if err := ValidateClosedID(closedID); err != nil {
		return err
	}
	return s.withImmediateTx(func(ctx context.Context, tx *sql.Tx) error {
		return deleteClosedTx(ctx, tx, wsID, closedID)
	})
}

func deleteClosedTx(ctx context.Context, tx *sql.Tx, wsID, closedID string) error {
	if err := ValidateWorkspaceID(wsID); err != nil {
		return err
	}
	if err := ValidateClosedID(closedID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx,
		`DELETE FROM closed WHERE workspace_id = ? AND id = ?`,
		wsID, closedID,
	)
	return err
}
