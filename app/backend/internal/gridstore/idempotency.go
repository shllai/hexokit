package gridstore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"hexokit/internal/fsatomic"
)

// IdempotencyRingCap bounds the per-target op_id ring (grid/idempotency/<id>.json).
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

type idempotencyRing struct {
	SchemaVersion int                `json:"schema_version"`
	Entries       []IdempotencyEntry `json:"entries"`
}

func loadIdempotencyRing(path string) (idempotencyRing, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return idempotencyRing{SchemaVersion: SchemaVersion1}, nil
		}
		return idempotencyRing{}, err
	}
	var ring idempotencyRing
	if err := json.Unmarshal(data, &ring); err != nil {
		// Corrupt idempotency ring degrades safely to empty rather than blocking
		// future writes, while never touching the authoritative workspace/host JSON.
		return idempotencyRing{SchemaVersion: SchemaVersion1}, nil
	}
	if ring.SchemaVersion == 0 {
		ring.SchemaVersion = SchemaVersion1
	}
	return ring, nil
}

func (r *idempotencyRing) find(opID string) (IdempotencyEntry, bool) {
	for i := len(r.Entries) - 1; i >= 0; i-- {
		if r.Entries[i].OpID == opID {
			return r.Entries[i], true
		}
	}
	return IdempotencyEntry{}, false
}

func (r *idempotencyRing) appendBounded(entry IdempotencyEntry) {
	r.SchemaVersion = SchemaVersion1
	r.Entries = append(r.Entries, entry)
	if len(r.Entries) > IdempotencyRingCap {
		excess := len(r.Entries) - IdempotencyRingCap
		r.Entries = append([]IdempotencyEntry(nil), r.Entries[excess:]...)
	}
}

func saveIdempotencyRing(path string, ring idempotencyRing) error {
	_ = fsatomic.CleanTempFiles(path)
	data, err := json.MarshalIndent(ring, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal idempotency ring: %w", err)
	}
	if err := fsatomic.WriteFileSync(path, data, fileMode); err != nil {
		return fmt.Errorf("write idempotency ring: %w", err)
	}
	return nil
}
