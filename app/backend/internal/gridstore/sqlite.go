package gridstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	sqliteTimeout            = 5 * time.Second
	walCheckpointEveryWrites = 64
	walAutoCheckpointPages   = 1000
	busyTimeoutMs            = 5000
)

var schemaDDL = []string{
	`CREATE TABLE IF NOT EXISTS meta (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`,
	`CREATE TABLE IF NOT EXISTS host (
		id                   INTEGER PRIMARY KEY CHECK (id = 1),
		schema_version       INTEGER NOT NULL DEFAULT 1,
		rev                  INTEGER NOT NULL DEFAULT 0 CHECK (rev >= 0),
		updated_at           TEXT    NOT NULL,
		workspace_order_json TEXT    NOT NULL
	);`,
	`CREATE TABLE IF NOT EXISTS workspaces (
		id             TEXT    PRIMARY KEY,
		slug           TEXT    NOT NULL UNIQUE,
		name           TEXT    NOT NULL,
		mux_id         TEXT    NOT NULL,
		schema_version INTEGER NOT NULL DEFAULT 1,
		rev            INTEGER NOT NULL CHECK (rev >= 0),
		updated_at     TEXT    NOT NULL,
		doc_json       TEXT    NOT NULL
	);`,
	`CREATE TABLE IF NOT EXISTS idempotency (
		seq          INTEGER PRIMARY KEY AUTOINCREMENT,
		scope        TEXT    NOT NULL,
		workspace_id TEXT    REFERENCES workspaces(id) ON DELETE CASCADE,
		op_id        TEXT    NOT NULL,
		digest       TEXT    NOT NULL,
		rev          INTEGER NOT NULL,
		result_json  TEXT    NOT NULL,
		created_at   TEXT    NOT NULL,
		UNIQUE (scope, op_id),
		CHECK ((scope = 'host' AND workspace_id IS NULL) OR (scope = workspace_id))
	);`,
	`CREATE INDEX IF NOT EXISTS idx_idempotency_scope_seq
		ON idempotency(scope, seq DESC);`,
	`CREATE TABLE IF NOT EXISTS closed (
		workspace_id TEXT    NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		id           TEXT    NOT NULL,
		closed_at_ns INTEGER NOT NULL,
		kind         TEXT    NOT NULL CHECK (kind IN ('tab', 'surface')),
		entry_json   TEXT    NOT NULL,
		PRIMARY KEY (workspace_id, id)
	);`,
	`CREATE INDEX IF NOT EXISTS idx_closed_ws_time
		ON closed(workspace_id, closed_at_ns DESC);`,
}

// DBPath returns the SQLite database file path (<dir>/state.db).
func (s *Store) DBPath() string {
	return filepath.Join(s.dir, "state.db")
}

func sqliteDSN(dbPath string) (string, error) {
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return "", fmt.Errorf("gridstore: resolve db path %s: %w", dbPath, err)
	}
	q := url.Values{}
	q.Add("_busy_timeout", fmt.Sprintf("%d", busyTimeoutMs))
	q.Add("_journal_mode", "WAL")
	q.Add("_synchronous", "FULL")
	q.Add("_foreign_keys", "ON")
	q.Add("_pragma", fmt.Sprintf("wal_autocheckpoint(%d)", walAutoCheckpointPages))
	q.Add("_txlock", "immediate")

	u := url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(absPath),
		RawQuery: q.Encode(),
	}
	return u.String(), nil
}

func (s *Store) ensureOpen() (*sql.DB, error) {
	s.openMu.Lock()
	defer s.openMu.Unlock()

	if s.db != nil {
		return s.db, nil
	}
	if err := s.EnsureDirs(); err != nil {
		return nil, err
	}

	dbPath := s.DBPath()
	_, statErr := os.Lstat(dbPath)
	existed := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, statErr
	}

	var legacy *legacySnapshot
	if !existed {
		var lerr error
		legacy, lerr = loadLegacyDir(s.dir)
		if lerr != nil {
			return nil, lerr
		}
	}

	dsn, err := sqliteDSN(dbPath)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, wrapSQLiteErr(dbPath, err)
	}
	// Single connection per Store prevents in-process write-upgrade races while
	// BEGIN IMMEDIATE + busy_timeout=5000 coordinates cross-process writers.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	ctx, cancel := context.WithTimeout(context.Background(), sqliteTimeout)
	defer cancel()

	cleanupFreshOnFail := func() {
		_ = db.Close()
		if !existed {
			_ = os.Remove(dbPath)
			_ = os.Remove(dbPath + "-wal")
			_ = os.Remove(dbPath + "-shm")
		}
	}

	if err := db.PingContext(ctx); err != nil {
		cleanupFreshOnFail()
		return nil, wrapSQLiteErr(dbPath, err)
	}
	if !existed {
		_ = os.Chmod(dbPath, fileMode)
	}

	if err := bootstrapSchema(ctx, db); err != nil {
		cleanupFreshOnFail()
		return nil, wrapSQLiteErr(dbPath, err)
	}

	if !existed && legacy != nil {
		if err := importLegacyIntoDB(ctx, db, legacy); err != nil {
			cleanupFreshOnFail()
			return nil, wrapSQLiteErr(dbPath, err)
		}
	}

	s.db = db
	return s.db, nil
}

func bootstrapSchema(ctx context.Context, db *sql.DB) error {
	for _, stmt := range schemaDDL {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO meta (key, value) VALUES ('schema_version', '1')`); err != nil {
		return err
	}
	return nil
}

// Close runs a bounded WAL truncate checkpoint and closes the underlying SQLite DB.
func (s *Store) Close() error {
	s.openMu.Lock()
	defer s.openMu.Unlock()

	if s.db == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	_, cpErr := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	cancel()

	closeErr := s.db.Close()
	s.db = nil
	return errors.Join(cpErr, closeErr)
}

func (s *Store) noteCommittedWrite() {
	s.cpMu.Lock()
	s.writesSinceCP++
	shouldCheckpoint := s.writesSinceCP >= walCheckpointEveryWrites
	if shouldCheckpoint {
		s.writesSinceCP = 0
	}
	s.cpMu.Unlock()

	if !shouldCheckpoint {
		return
	}

	s.openMu.Lock()
	db := s.db
	s.openMu.Unlock()
	if db == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, _ = db.ExecContext(ctx, "PRAGMA wal_checkpoint(PASSIVE)")
	cancel()
}

func (s *Store) withImmediateTx(fn func(ctx context.Context, tx *sql.Tx) error) error {
	db, err := s.ensureOpen()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), sqliteTimeout)
	defer cancel()

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return wrapSQLiteErr(s.DBPath(), err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := fn(ctx, tx); err != nil {
		return wrapSQLiteErr(s.DBPath(), err)
	}
	if err := tx.Commit(); err != nil {
		return wrapSQLiteErr(s.DBPath(), err)
	}
	s.noteCommittedWrite()
	return nil
}

func (s *Store) withReadTx(fn func(ctx context.Context, tx *sql.Tx) error) error {
	db, err := s.ensureOpen()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), sqliteTimeout)
	defer cancel()

	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return wrapSQLiteErr(s.DBPath(), err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := fn(ctx, tx); err != nil {
		return wrapSQLiteErr(s.DBPath(), err)
	}
	return nil
}

func isSQLiteCorrupt(err error) bool {
	if err == nil {
		return false
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		base := se.Code() & 0xff
		if base == sqlite3.SQLITE_CORRUPT || base == sqlite3.SQLITE_NOTADB || base == sqlite3.SQLITE_FORMAT {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "file is not a database") ||
		strings.Contains(msg, "database disk image is malformed")
}

func isSQLiteUniqueConstraint(err error, fragment string) bool {
	if err == nil {
		return false
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		if (se.Code() & 0xff) == sqlite3.SQLITE_CONSTRAINT {
			return fragment == "" || strings.Contains(err.Error(), fragment)
		}
	}
	return false
}

func wrapSQLiteErr(dbPath string, err error) error {
	if err == nil {
		return nil
	}
	var ce *CorruptError
	if errors.As(err, &ce) {
		return err
	}
	if isSQLiteCorrupt(err) {
		return &CorruptError{Path: dbPath, Err: err}
	}
	return err
}
