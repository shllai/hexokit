package gridstore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// IdempotencyRingCap bounds the per-target op_id ring (per scope in state.db).
const IdempotencyRingCap = 128

// OpSpec identifies an idempotent mutation operation and its request payload digest.
type OpSpec struct {
	OpID   string
	Digest string
}

// DigestPayload computes a deterministic SHA-256 hex digest of a JSON-serializable payload.
func DigestPayload(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("gridstore: digest payload: %w", err)
	}
	return DigestBytes(b), nil
}

// DigestBytes computes a SHA-256 hex digest of raw bytes.
func DigestBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// IdempotencyEntry records one committed operation for safe client retries.
type IdempotencyEntry struct {
	OpID       string          `json:"op_id"`
	Digest     string          `json:"digest"`
	Rev        int64           `json:"rev"`
	ResultJSON json.RawMessage `json:"result_json"`
	At         time.Time       `json:"at"`
}

// CheckOpReplay inspects SQLite idempotency for scope ("host" or ws_id) without
// mutating state. Used by Service before spawning hexomuxd PTYs.
func (s *Store) CheckOpReplay(scope string, op OpSpec) ([]byte, bool, error) {
	if op.OpID == "" {
		return nil, false, nil
	}
	if err := ValidateOpID(op.OpID); err != nil {
		return nil, false, err
	}
	if scope != "host" {
		if err := ValidateWorkspaceID(scope); err != nil {
			return nil, false, err
		}
	}
	var res []byte
	var found bool
	err := s.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		var cerr error
		res, found, cerr = checkIdempotencyTx(ctx, tx, scope, op)
		return cerr
	})
	if err != nil {
		return nil, false, err
	}
	return res, found, nil
}

func checkIdempotencyTx(ctx context.Context, tx *sql.Tx, scope string, op OpSpec) ([]byte, bool, error) {
	if op.OpID == "" {
		return nil, false, nil
	}
	var digest string
	var resultJSON string
	err := tx.QueryRowContext(ctx,
		`SELECT digest, result_json FROM idempotency WHERE scope = ? AND op_id = ?`,
		scope, op.OpID,
	).Scan(&digest, &resultJSON)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if digest != op.Digest {
		return nil, false, &IdempotencyConflictError{OpID: op.OpID}
	}
	return []byte(resultJSON), true, nil
}

func insertIdempotencyTx(ctx context.Context, tx *sql.Tx, scope string, entry IdempotencyEntry) error {
	var wsCol sql.NullString
	if scope != "host" {
		wsCol = sql.NullString{String: scope, Valid: true}
	}
	at := entry.At.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	resStr := string(entry.ResultJSON)
	if resStr == "" {
		resStr = "null"
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO idempotency (scope, workspace_id, op_id, digest, rev, result_json, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		scope, wsCol, entry.OpID, entry.Digest, entry.Rev, resStr, at.Format(time.RFC3339Nano),
	); err != nil {
		return fmt.Errorf("insert idempotency (%s/%s): %w", scope, entry.OpID, err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM idempotency
		 WHERE scope = ?
		   AND seq NOT IN (
		       SELECT seq FROM idempotency
		       WHERE scope = ?
		       ORDER BY seq DESC
		       LIMIT ?
		   )`,
		scope, scope, IdempotencyRingCap,
	); err != nil {
		return fmt.Errorf("prune idempotency (%s): %w", scope, err)
	}
	return nil
}

func countIdempotencyTx(ctx context.Context, tx *sql.Tx, scope string) (int, error) {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM idempotency WHERE scope = ?`, scope).Scan(&n)
	return n, err
}
