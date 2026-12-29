package gridstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"hexokit/internal/apphome"
)

const (
	dirMode  os.FileMode = 0o700
	fileMode os.FileMode = 0o600
)

var (
	// ErrNotFound indicates a requested workspace, tab, surface, resource, or closed entry does not exist.
	ErrNotFound = errors.New("gridstore: not found")
	// ErrProtected indicates deleting a protected workspace without force=true.
	ErrProtected = errors.New("gridstore: workspace is protected")
	// ErrDuplicateSlug indicates a workspace slug already exists on the host.
	ErrDuplicateSlug = errors.New("gridstore: duplicate workspace slug")
)

// CorruptError indicates an existing store database or document is unreadable/corrupt
// and MUST NOT be overwritten.
type CorruptError struct {
	Path string
	Err  error
}

func (e *CorruptError) Error() string {
	return fmt.Sprintf("gridstore: corrupt store file %s: %v", e.Path, e.Err)
}

func (e *CorruptError) Unwrap() error { return e.Err }

// RevConflictError indicates a CAS expected_rev mismatch against disk state.
type RevConflictError struct {
	ExpectedRev      int64
	CurrentRev       int64
	CurrentHost      *HostDoc
	CurrentWorkspace *WorkspaceDoc
}

func (e *RevConflictError) Error() string {
	return fmt.Sprintf("gridstore: revision conflict (expected %d, current %d)", e.ExpectedRev, e.CurrentRev)
}

// IdempotencyConflictError indicates op_id was reused with a different payload digest.
type IdempotencyConflictError struct {
	OpID string
}

func (e *IdempotencyConflictError) Error() string {
	return fmt.Sprintf("gridstore: idempotency conflict for op_id %q (payload digest mismatch)", e.OpID)
}

// Store owns embedded SQLite persistence under <state>/grid/state.db.
type Store struct {
	dir string

	openMu sync.Mutex
	db     *sql.DB

	cpMu          sync.Mutex
	writesSinceCP int
}

// NewStore creates a Store rooted at dir (typically apphome.GridDir() or a temp dir in tests).
func NewStore(dir string) *Store {
	return &Store{dir: dir}
}

// OpenDefaultStore resolves apphome.GridDir() and returns a Store.
func OpenDefaultStore() (*Store, error) {
	dir, err := apphome.GridDir()
	if err != nil {
		return nil, fmt.Errorf("gridstore: resolve GridDir: %w", err)
	}
	return NewStore(dir), nil
}

// Dir returns the store's root directory path.
func (s *Store) Dir() string { return s.dir }

// EnsureDirs creates the grid store root directory if absent.
func (s *Store) EnsureDirs() error {
	if err := os.MkdirAll(s.dir, dirMode); err != nil {
		return fmt.Errorf("gridstore: mkdir %s: %w", s.dir, err)
	}
	return nil
}

// ReadHost reads host state fresh from state.db. Missing host row returns a
// valid rev-0 empty HostDoc; corrupt DB/JSON returns *CorruptError without overwriting.
func (s *Store) ReadHost() (HostDoc, error) {
	var doc HostDoc
	err := s.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		var rerr error
		doc, _, rerr = readHostStateTx(ctx, tx, s.DBPath())
		return rerr
	})
	if err != nil {
		return HostDoc{}, err
	}
	return doc, nil
}

func readHostStateTx(ctx context.Context, tx *sql.Tx, dbPath string) (HostDoc, bool, error) {
	var (
		schemaVer int
		rev       int64
		updatedAt string
		orderJSON string
		hostRow   = true
	)
	err := tx.QueryRowContext(ctx,
		`SELECT schema_version, rev, updated_at, workspace_order_json FROM host WHERE id = 1`,
	).Scan(&schemaVer, &rev, &updatedAt, &orderJSON)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return HostDoc{}, false, err
		}
		hostRow = false
	}

	rows, err := tx.QueryContext(ctx,
		`SELECT id, slug, name, mux_id FROM workspaces ORDER BY id`,
	)
	if err != nil {
		return HostDoc{}, false, err
	}
	defer rows.Close()

	workspaces := make(map[string]WorkspaceSummary)
	for rows.Next() {
		var sum WorkspaceSummary
		if err := rows.Scan(&sum.ID, &sum.Slug, &sum.Name, &sum.MuxID); err != nil {
			return HostDoc{}, false, err
		}
		workspaces[sum.ID] = sum
	}
	if err := rows.Err(); err != nil {
		return HostDoc{}, false, err
	}

	if !hostRow {
		if len(workspaces) == 0 {
			return HostDoc{
				SchemaVersion:  SchemaVersion1,
				Rev:            0,
				WorkspaceOrder: []string{},
				Workspaces:     map[string]WorkspaceSummary{},
			}, false, nil
		}
		return HostDoc{}, false, &CorruptError{
			Path: dbPath,
			Err:  errors.New("workspaces exist without host row"),
		}
	}

	var order []string
	if err := json.Unmarshal([]byte(orderJSON), &order); err != nil {
		return HostDoc{}, true, &CorruptError{Path: dbPath, Err: fmt.Errorf("decode host workspace_order: %w", err)}
	}
	if order == nil {
		order = []string{}
	}
	ts, err := time.Parse(time.RFC3339Nano, updatedAt)
	if err != nil {
		return HostDoc{}, true, &CorruptError{Path: dbPath, Err: fmt.Errorf("decode host updated_at: %w", err)}
	}
	doc := HostDoc{
		SchemaVersion:  schemaVer,
		Rev:            rev,
		UpdatedAt:      ts,
		WorkspaceOrder: order,
		Workspaces:     workspaces,
	}
	if err := ValidateHost(doc); err != nil {
		return HostDoc{}, true, &CorruptError{Path: dbPath, Err: err}
	}
	return doc, true, nil
}

func saveHostTx(ctx context.Context, tx *sql.Tx, doc HostDoc, existed bool, expectedRev int64) error {
	orderBytes, err := json.Marshal(doc.WorkspaceOrder)
	if err != nil {
		return fmt.Errorf("marshal host order: %w", err)
	}
	updatedStr := doc.UpdatedAt.UTC().Format(time.RFC3339Nano)
	if !existed {
		_, err = tx.ExecContext(ctx,
			`INSERT INTO host (id, schema_version, rev, updated_at, workspace_order_json)
			 VALUES (1, ?, ?, ?, ?)`,
			doc.SchemaVersion, doc.Rev, updatedStr, string(orderBytes),
		)
		return err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE host
		 SET schema_version = ?, rev = ?, updated_at = ?, workspace_order_json = ?
		 WHERE id = 1 AND rev = ?`,
		doc.SchemaVersion, doc.Rev, updatedStr, string(orderBytes), expectedRev,
	)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("host CAS update affected %d rows", n)
	}
	return nil
}

// ReadWorkspace reads wsID fresh from state.db. Returns ErrNotFound if absent
// or *CorruptError if DB/JSON/invariants are corrupt (never overwrites).
func (s *Store) ReadWorkspace(wsID string) (WorkspaceDoc, error) {
	if err := ValidateWorkspaceID(wsID); err != nil {
		return WorkspaceDoc{}, err
	}
	var doc WorkspaceDoc
	err := s.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		var rerr error
		doc, rerr = readWorkspaceTx(ctx, tx, s.DBPath(), wsID)
		return rerr
	})
	if err != nil {
		return WorkspaceDoc{}, err
	}
	return doc, nil
}

func readWorkspaceTx(ctx context.Context, tx *sql.Tx, dbPath, wsID string) (WorkspaceDoc, error) {
	var raw string
	err := tx.QueryRowContext(ctx,
		`SELECT doc_json FROM workspaces WHERE id = ?`,
		wsID,
	).Scan(&raw)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return WorkspaceDoc{}, ErrNotFound
		}
		return WorkspaceDoc{}, err
	}
	var doc WorkspaceDoc
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return WorkspaceDoc{}, &CorruptError{Path: dbPath, Err: err}
	}
	if doc.TabOrder == nil {
		doc.TabOrder = []string{}
	}
	if doc.Tabs == nil {
		doc.Tabs = map[string]Tab{}
	}
	if doc.Surfaces == nil {
		doc.Surfaces = map[string]Surface{}
	}
	if doc.Resources == nil {
		doc.Resources = map[string]Resource{}
	}
	if err := ValidateWorkspace(doc); err != nil {
		return WorkspaceDoc{}, &CorruptError{Path: dbPath, Err: err}
	}
	return doc, nil
}

func updateWorkspaceRowTx(ctx context.Context, tx *sql.Tx, doc WorkspaceDoc, expectedRev int64, docBytes []byte) error {
	res, err := tx.ExecContext(ctx,
		`UPDATE workspaces
		 SET slug = ?, name = ?, mux_id = ?, schema_version = ?, rev = ?, updated_at = ?, plan_project_slug = ?, doc_json = ?
		 WHERE id = ? AND rev = ?`,
		doc.Slug,
		doc.Name,
		doc.MuxID,
		doc.SchemaVersion,
		doc.Rev,
		doc.UpdatedAt.UTC().Format(time.RFC3339Nano),
		doc.PlanProject,
		string(docBytes),
		doc.ID,
		expectedRev,
	)
	if err != nil {
		if isSQLiteUniqueConstraint(err, "workspaces.slug") {
			return fmt.Errorf("%w: %q", ErrDuplicateSlug, doc.Slug)
		}
		return fmt.Errorf("update workspace %s: %w", doc.ID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("workspace %s CAS update affected %d rows", doc.ID, n)
	}
	return syncPlanIssueLinksTx(ctx, tx, doc)
}

func syncPlanIssueLinksTx(ctx context.Context, tx *sql.Tx, doc WorkspaceDoc) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM plan_issue_links WHERE workspace_id = ?`, doc.ID); err != nil {
		return fmt.Errorf("clear plan_issue_links for %s: %w", doc.ID, err)
	}
	for _, tabID := range doc.TabOrder {
		tab, ok := doc.Tabs[tabID]
		if !ok {
			continue
		}
		if tab.PlanIssue != "" {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO plan_issue_links (workspace_id, tab_id, surface_id, plan_issue_key) VALUES (?, ?, '', ?)`,
				doc.ID, tabID, tab.PlanIssue,
			); err != nil {
				return fmt.Errorf("insert tab plan_issue_link (%s, %s): %w", doc.ID, tabID, err)
			}
		}
		for _, sfcID := range DFSSurfaces(tab.Layout) {
			sfc, sok := doc.Surfaces[sfcID]
			if !sok || sfc.PlanIssue == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO plan_issue_links (workspace_id, tab_id, surface_id, plan_issue_key) VALUES (?, ?, ?, ?)`,
				doc.ID, tabID, sfcID, sfc.PlanIssue,
			); err != nil {
				return fmt.Errorf("insert surface plan_issue_link (%s, %s, %s): %w", doc.ID, tabID, sfcID, err)
			}
		}
	}
	return nil
}

// ListWorkspaceIDs returns all workspace IDs stored in state.db sorted lexicographically.
func (s *Store) ListWorkspaceIDs() ([]string, error) {
	var out []string
	err := s.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id FROM workspaces ORDER BY id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			if ValidateWorkspaceID(id) == nil {
				out = append(out, id)
			}
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ResolveWorkspaceID resolves either a ws_<ulid> or workspace slug to ws_id.
func (s *Store) ResolveWorkspaceID(wsIDOrSlug string) (string, error) {
	if ValidateWorkspaceID(wsIDOrSlug) == nil {
		return wsIDOrSlug, nil
	}
	if err := ValidateWorkspaceSlug(wsIDOrSlug); err != nil {
		return "", err
	}
	var resolved string
	err := s.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM workspaces WHERE slug = ?`,
			wsIDOrSlug,
		).Scan(&resolved)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	if err != nil {
		return "", err
	}
	return resolved, nil
}

// MutateHost executes an atomic single-transaction CAS mutation on host state
// with idempotency checking before CAS and external-writes-win fresh reads.
func (s *Store) MutateHost(
	expectedRev int64,
	op OpSpec,
	fn func(*HostDoc) ([]byte, error),
) (HostDoc, []byte, bool, error) {
	if op.OpID != "" {
		if err := ValidateOpID(op.OpID); err != nil {
			return HostDoc{}, nil, false, err
		}
	}

	var (
		outDoc    HostDoc
		outBytes  []byte
		outReplay bool
	)
	err := s.withImmediateTx(func(ctx context.Context, tx *sql.Tx) error {
		if prevBytes, found, ierr := checkIdempotencyTx(ctx, tx, "host", op); ierr != nil {
			return ierr
		} else if found {
			cur, _, rerr := readHostStateTx(ctx, tx, s.DBPath())
			if rerr != nil {
				return rerr
			}
			outDoc = cur
			outBytes = prevBytes
			outReplay = true
			return nil
		}

		current, existed, err := readHostStateTx(ctx, tx, s.DBPath())
		if err != nil {
			return err
		}
		if expectedRev != current.Rev {
			curCopy := cloneHost(current)
			return &RevConflictError{
				ExpectedRev: expectedRev,
				CurrentRev:  current.Rev,
				CurrentHost: &curCopy,
			}
		}

		next := cloneHost(current)
		resBytes, err := fn(&next)
		if err != nil {
			return err
		}
		next.SchemaVersion = SchemaVersion1
		next.Rev = current.Rev + 1
		next.UpdatedAt = time.Now().UTC()
		if err := ValidateHost(next); err != nil {
			return err
		}

		docBytes, err := json.Marshal(next)
		if err != nil {
			return fmt.Errorf("marshal host: %w", err)
		}
		if resBytes == nil {
			resBytes = docBytes
		}

		if err := saveHostTx(ctx, tx, next, existed, current.Rev); err != nil {
			return err
		}
		if op.OpID != "" {
			if err := insertIdempotencyTx(ctx, tx, "host", IdempotencyEntry{
				OpID:       op.OpID,
				Digest:     op.Digest,
				Rev:        next.Rev,
				ResultJSON: resBytes,
				At:         next.UpdatedAt,
			}); err != nil {
				return err
			}
		}

		outDoc = next
		outBytes = resBytes
		return nil
	})
	if err != nil {
		return HostDoc{}, nil, false, err
	}
	return outDoc, outBytes, outReplay, nil
}

// MutateWorkspace executes an atomic single-transaction CAS mutation on wsID
// with idempotency checking before CAS. Metadata changes affecting host
// (Slug, Name, MuxID) must use MutateWorkspaceWithHost.
func (s *Store) MutateWorkspace(
	wsID string,
	expectedRev int64,
	op OpSpec,
	fn func(*WorkspaceDoc) ([]byte, error),
) (WorkspaceDoc, []byte, bool, error) {
	doc, resBytes, _, replay, err := s.mutateWorkspace(wsID, expectedRev, op, false, "", func(d *WorkspaceDoc) ([]byte, *ClosedEntry, error) {
		rb, ferr := fn(d)
		return rb, nil, ferr
	})
	return doc, resBytes, replay, err
}

// MutateWorkspaceWithHost executes an atomic single-transaction CAS mutation on
// wsID coordinated with host state so slug collisions are rejected atomically.
func (s *Store) MutateWorkspaceWithHost(
	wsID string,
	expectedRev int64,
	op OpSpec,
	fn func(*WorkspaceDoc) ([]byte, error),
) (WorkspaceDoc, []byte, bool, error) {
	doc, resBytes, _, replay, err := s.mutateWorkspace(wsID, expectedRev, op, true, "", func(d *WorkspaceDoc) ([]byte, *ClosedEntry, error) {
		rb, ferr := fn(d)
		return rb, nil, ferr
	})
	return doc, resBytes, replay, err
}

// MutateWorkspaceWithClosed executes an atomic single-transaction CAS mutation on
// wsID together with an optional closed-ring push (returned by fn) or delete
// (deleteClosedID) inside the same SQLite transaction.
func (s *Store) MutateWorkspaceWithClosed(
	wsID string,
	expectedRev int64,
	op OpSpec,
	deleteClosedID string,
	fn func(*WorkspaceDoc) ([]byte, *ClosedEntry, error),
) (WorkspaceDoc, []byte, *ClosedEntry, bool, error) {
	return s.mutateWorkspace(wsID, expectedRev, op, false, deleteClosedID, fn)
}

func (s *Store) mutateWorkspace(
	wsID string,
	expectedRev int64,
	op OpSpec,
	withHost bool,
	deleteClosedID string,
	fn func(*WorkspaceDoc) ([]byte, *ClosedEntry, error),
) (WorkspaceDoc, []byte, *ClosedEntry, bool, error) {
	if err := ValidateWorkspaceID(wsID); err != nil {
		return WorkspaceDoc{}, nil, nil, false, err
	}
	if op.OpID != "" {
		if err := ValidateOpID(op.OpID); err != nil {
			return WorkspaceDoc{}, nil, nil, false, err
		}
	}
	if deleteClosedID != "" {
		if err := ValidateClosedID(deleteClosedID); err != nil {
			return WorkspaceDoc{}, nil, nil, false, err
		}
	}

	var (
		outDoc    WorkspaceDoc
		outBytes  []byte
		outClosed *ClosedEntry
		outReplay bool
	)
	err := s.withImmediateTx(func(ctx context.Context, tx *sql.Tx) error {
		if prevBytes, found, ierr := checkIdempotencyTx(ctx, tx, wsID, op); ierr != nil {
			return ierr
		} else if found {
			cur, rerr := readWorkspaceTx(ctx, tx, s.DBPath(), wsID)
			if rerr != nil {
				return rerr
			}
			outDoc = cur
			outBytes = prevBytes
			outReplay = true
			return nil
		}

		current, err := readWorkspaceTx(ctx, tx, s.DBPath(), wsID)
		if err != nil {
			return err
		}
		if expectedRev != current.Rev {
			curCopy := cloneWorkspace(current)
			return &RevConflictError{
				ExpectedRev:      expectedRev,
				CurrentRev:       current.Rev,
				CurrentWorkspace: &curCopy,
			}
		}

		next := cloneWorkspace(current)
		resBytes, closedReq, err := fn(&next)
		if err != nil {
			return err
		}
		next.SchemaVersion = SchemaVersion1
		next.Rev = current.Rev + 1
		next.UpdatedAt = time.Now().UTC()
		if err := ValidateWorkspace(next); err != nil {
			return err
		}

		summaryChanged := next.Slug != current.Slug || next.Name != current.Name || next.MuxID != current.MuxID
		if summaryChanged && !withHost {
			return fmt.Errorf("%w: workspace summary change requires MutateWorkspaceWithHost", ErrValidation)
		}

		if withHost && summaryChanged {
			var clashID string
			cerr := tx.QueryRowContext(ctx,
				`SELECT id FROM workspaces WHERE slug = ? AND id != ?`,
				next.Slug, next.ID,
			).Scan(&clashID)
			if cerr == nil {
				return fmt.Errorf("%w: %q", ErrDuplicateSlug, next.Slug)
			}
			if !errors.Is(cerr, sql.ErrNoRows) {
				return cerr
			}

			host, hostExisted, herr := readHostStateTx(ctx, tx, s.DBPath())
			if herr != nil {
				return herr
			}
			if _, ok := host.Workspaces[next.ID]; ok {
				nextHost := cloneHost(host)
				nextHost.Workspaces[next.ID] = WorkspaceSummary{
					ID:    next.ID,
					Slug:  next.Slug,
					Name:  next.Name,
					MuxID: next.MuxID,
				}
				nextHost.Rev = host.Rev + 1
				nextHost.UpdatedAt = next.UpdatedAt
				if err := ValidateHost(nextHost); err != nil {
					return err
				}
				if err := saveHostTx(ctx, tx, nextHost, hostExisted, host.Rev); err != nil {
					return err
				}
			}
		}

		docBytes, err := json.Marshal(next)
		if err != nil {
			return fmt.Errorf("marshal workspace %s: %w", wsID, err)
		}
		if resBytes == nil {
			resBytes = docBytes
		}

		if err := updateWorkspaceRowTx(ctx, tx, next, current.Rev, docBytes); err != nil {
			return err
		}
		if closedReq != nil {
			pushed, perr := pushClosedTx(ctx, tx, wsID, *closedReq)
			if perr != nil {
				return perr
			}
			outClosed = &pushed
		}
		if deleteClosedID != "" {
			if derr := deleteClosedTx(ctx, tx, wsID, deleteClosedID); derr != nil {
				return derr
			}
		}
		if op.OpID != "" {
			if err := insertIdempotencyTx(ctx, tx, wsID, IdempotencyEntry{
				OpID:       op.OpID,
				Digest:     op.Digest,
				Rev:        next.Rev,
				ResultJSON: resBytes,
				At:         next.UpdatedAt,
			}); err != nil {
				return err
			}
		}

		outDoc = next
		outBytes = resBytes
		return nil
	})
	if err != nil {
		return WorkspaceDoc{}, nil, nil, false, err
	}
	return outDoc, outBytes, outClosed, outReplay, nil
}

// MutateTwoWorkspaces atomically mutates srcID and dstID inside a single SQLite
// transaction, enforcing both CAS expected_rev checks and workspace invariants.
func (s *Store) MutateTwoWorkspaces(
	srcID, dstID string,
	expectedSrcRev, expectedDstRev int64,
	op OpSpec,
	fn func(src, dst *WorkspaceDoc) ([]byte, error),
) (WorkspaceDoc, WorkspaceDoc, []byte, bool, error) {
	if err := ValidateWorkspaceID(srcID); err != nil {
		return WorkspaceDoc{}, WorkspaceDoc{}, nil, false, err
	}
	if err := ValidateWorkspaceID(dstID); err != nil {
		return WorkspaceDoc{}, WorkspaceDoc{}, nil, false, err
	}
	if srcID == dstID {
		return WorkspaceDoc{}, WorkspaceDoc{}, nil, false, fmt.Errorf("%w: source and destination workspace IDs must differ", ErrValidation)
	}
	if op.OpID != "" {
		if err := ValidateOpID(op.OpID); err != nil {
			return WorkspaceDoc{}, WorkspaceDoc{}, nil, false, err
		}
	}

	type twoWorkspaceReplay struct {
		Src    WorkspaceDoc    `json:"src"`
		Dst    WorkspaceDoc    `json:"dst"`
		Result json.RawMessage `json:"result,omitempty"`
	}

	var (
		outSrc    WorkspaceDoc
		outDst    WorkspaceDoc
		outBytes  []byte
		outReplay bool
	)
	err := s.withImmediateTx(func(ctx context.Context, tx *sql.Tx) error {
		if prevBytes, found, ierr := checkIdempotencyTx(ctx, tx, srcID, op); ierr != nil {
			return ierr
		} else if found {
			var decoded twoWorkspaceReplay
			if uerr := json.Unmarshal(prevBytes, &decoded); uerr != nil || decoded.Src.ID == "" || decoded.Dst.ID == "" {
				return &CorruptError{Path: s.DBPath(), Err: fmt.Errorf("corrupt two-workspace idempotency entry for %s", op.OpID)}
			}
			outSrc = decoded.Src
			outDst = decoded.Dst
			outBytes = decoded.Result
			outReplay = true
			return nil
		}

		// Read in deterministic ID order.
		firstID, secondID := srcID, dstID
		if secondID < firstID {
			firstID, secondID = secondID, firstID
		}
		firstDoc, err := readWorkspaceTx(ctx, tx, s.DBPath(), firstID)
		if err != nil {
			return err
		}
		secondDoc, err := readWorkspaceTx(ctx, tx, s.DBPath(), secondID)
		if err != nil {
			return err
		}
		srcCur, dstCur := firstDoc, secondDoc
		if firstID != srcID {
			srcCur, dstCur = secondDoc, firstDoc
		}

		if expectedSrcRev != srcCur.Rev {
			cp := cloneWorkspace(srcCur)
			return &RevConflictError{
				ExpectedRev:      expectedSrcRev,
				CurrentRev:       srcCur.Rev,
				CurrentWorkspace: &cp,
			}
		}
		if expectedDstRev != dstCur.Rev {
			cp := cloneWorkspace(dstCur)
			return &RevConflictError{
				ExpectedRev:      expectedDstRev,
				CurrentRev:       dstCur.Rev,
				CurrentWorkspace: &cp,
			}
		}

		srcNext := cloneWorkspace(srcCur)
		dstNext := cloneWorkspace(dstCur)
		resBytes, err := fn(&srcNext, &dstNext)
		if err != nil {
			return err
		}

		now := time.Now().UTC()
		srcNext.SchemaVersion = SchemaVersion1
		srcNext.Rev = srcCur.Rev + 1
		srcNext.UpdatedAt = now
		dstNext.SchemaVersion = SchemaVersion1
		dstNext.Rev = dstCur.Rev + 1
		dstNext.UpdatedAt = now

		if srcNext.Slug != srcCur.Slug || srcNext.Name != srcCur.Name || srcNext.MuxID != srcCur.MuxID ||
			dstNext.Slug != dstCur.Slug || dstNext.Name != dstCur.Name || dstNext.MuxID != dstCur.MuxID {
			return fmt.Errorf("%w: MutateTwoWorkspaces cannot change workspace summary fields", ErrValidation)
		}
		if err := ValidateWorkspace(srcNext); err != nil {
			return err
		}
		if err := ValidateWorkspace(dstNext); err != nil {
			return err
		}

		srcBytes, err := json.Marshal(srcNext)
		if err != nil {
			return fmt.Errorf("marshal workspace %s: %w", srcID, err)
		}
		dstBytes, err := json.Marshal(dstNext)
		if err != nil {
			return fmt.Errorf("marshal workspace %s: %w", dstID, err)
		}

		if err := updateWorkspaceRowTx(ctx, tx, srcNext, srcCur.Rev, srcBytes); err != nil {
			return err
		}
		if err := updateWorkspaceRowTx(ctx, tx, dstNext, dstCur.Rev, dstBytes); err != nil {
			return err
		}

		if op.OpID != "" {
			storedResult, merr := json.Marshal(twoWorkspaceReplay{
				Src:    srcNext,
				Dst:    dstNext,
				Result: resBytes,
			})
			if merr != nil {
				return merr
			}
			if err := insertIdempotencyTx(ctx, tx, srcID, IdempotencyEntry{
				OpID:       op.OpID,
				Digest:     op.Digest,
				Rev:        srcNext.Rev,
				ResultJSON: storedResult,
				At:         now,
			}); err != nil {
				return err
			}
		}

		outSrc = srcNext
		outDst = dstNext
		outBytes = resBytes
		return nil
	})
	if err != nil {
		return WorkspaceDoc{}, WorkspaceDoc{}, nil, false, err
	}
	return outSrc, outDst, outBytes, outReplay, nil
}

// CreateWorkspace atomically persists a new workspace and registers it in host state.
func (s *Store) CreateWorkspace(
	doc WorkspaceDoc,
	expectedHostRev int64,
	op OpSpec,
) (HostDoc, WorkspaceDoc, bool, error) {
	if doc.ID == "" {
		doc.ID = NewWorkspaceID()
	}
	if doc.MuxID == "" {
		doc.MuxID = doc.ID
	}
	if doc.TabOrder == nil {
		doc.TabOrder = []string{}
	}
	if doc.Tabs == nil {
		doc.Tabs = map[string]Tab{}
	}
	if doc.Surfaces == nil {
		doc.Surfaces = map[string]Surface{}
	}
	if doc.Resources == nil {
		doc.Resources = map[string]Resource{}
	}
	doc.SchemaVersion = SchemaVersion1
	doc.Rev = 1
	doc.UpdatedAt = time.Now().UTC()

	if err := ValidateWorkspace(doc); err != nil {
		return HostDoc{}, WorkspaceDoc{}, false, err
	}
	if op.OpID != "" {
		if err := ValidateOpID(op.OpID); err != nil {
			return HostDoc{}, WorkspaceDoc{}, false, err
		}
	}

	type createResult struct {
		Host      HostDoc      `json:"host"`
		Workspace WorkspaceDoc `json:"workspace"`
	}

	var (
		outHost   HostDoc
		outWS     WorkspaceDoc
		outReplay bool
	)
	err := s.withImmediateTx(func(ctx context.Context, tx *sql.Tx) error {
		if prevBytes, found, ierr := checkIdempotencyTx(ctx, tx, "host", op); ierr != nil {
			return ierr
		} else if found {
			var decoded createResult
			if uerr := json.Unmarshal(prevBytes, &decoded); uerr == nil && decoded.Workspace.ID != "" {
				outHost = decoded.Host
				outWS = decoded.Workspace
				outReplay = true
				return nil
			}
		}

		host, existed, err := readHostStateTx(ctx, tx, s.DBPath())
		if err != nil {
			return err
		}
		if expectedHostRev != host.Rev {
			curCopy := cloneHost(host)
			return &RevConflictError{
				ExpectedRev: expectedHostRev,
				CurrentRev:  host.Rev,
				CurrentHost: &curCopy,
			}
		}
		for _, existing := range host.Workspaces {
			if existing.Slug == doc.Slug {
				return fmt.Errorf("%w: %q", ErrDuplicateSlug, doc.Slug)
			}
		}

		wsBytes, err := json.Marshal(doc)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO workspaces (id, slug, name, mux_id, schema_version, rev, updated_at, plan_project_slug, doc_json)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			doc.ID,
			doc.Slug,
			doc.Name,
			doc.MuxID,
			doc.SchemaVersion,
			doc.Rev,
			doc.UpdatedAt.UTC().Format(time.RFC3339Nano),
			doc.PlanProject,
			string(wsBytes),
		); err != nil {
			if isSQLiteUniqueConstraint(err, "workspaces.slug") {
				return fmt.Errorf("%w: %q", ErrDuplicateSlug, doc.Slug)
			}
			return fmt.Errorf("insert workspace %s: %w", doc.ID, err)
		}
		if err := syncPlanIssueLinksTx(ctx, tx, doc); err != nil {
			return err
		}

		nextHost := cloneHost(host)
		nextHost.WorkspaceOrder = append(nextHost.WorkspaceOrder, doc.ID)
		nextHost.Workspaces[doc.ID] = WorkspaceSummary{
			ID:    doc.ID,
			Slug:  doc.Slug,
			Name:  doc.Name,
			MuxID: doc.MuxID,
		}
		nextHost.SchemaVersion = SchemaVersion1
		nextHost.Rev = host.Rev + 1
		nextHost.UpdatedAt = time.Now().UTC()
		if err := ValidateHost(nextHost); err != nil {
			return err
		}
		if err := saveHostTx(ctx, tx, nextHost, existed, host.Rev); err != nil {
			return err
		}

		if op.OpID != "" {
			resBytes, merr := json.Marshal(createResult{Host: nextHost, Workspace: doc})
			if merr != nil {
				return merr
			}
			if err := insertIdempotencyTx(ctx, tx, "host", IdempotencyEntry{
				OpID:       op.OpID,
				Digest:     op.Digest,
				Rev:        nextHost.Rev,
				ResultJSON: resBytes,
				At:         nextHost.UpdatedAt,
			}); err != nil {
				return err
			}
		}

		outHost = nextHost
		outWS = doc
		return nil
	})
	if err != nil {
		return HostDoc{}, WorkspaceDoc{}, false, err
	}
	return outHost, outWS, outReplay, nil
}

// DeleteWorkspace removes wsID from host and workspaces inside one transaction
// (cascading workspace-scoped idempotency and closed rows via FK).
func (s *Store) DeleteWorkspace(
	wsID string,
	expectedHostRev int64,
	force bool,
	op OpSpec,
) (HostDoc, bool, error) {
	if err := ValidateWorkspaceID(wsID); err != nil {
		return HostDoc{}, false, err
	}
	if op.OpID != "" {
		if err := ValidateOpID(op.OpID); err != nil {
			return HostDoc{}, false, err
		}
	}

	var (
		outHost   HostDoc
		outReplay bool
	)
	err := s.withImmediateTx(func(ctx context.Context, tx *sql.Tx) error {
		if _, found, ierr := checkIdempotencyTx(ctx, tx, "host", op); ierr != nil {
			return ierr
		} else if found {
			cur, _, rerr := readHostStateTx(ctx, tx, s.DBPath())
			if rerr != nil {
				return rerr
			}
			outHost = cur
			outReplay = true
			return nil
		}

		host, existed, err := readHostStateTx(ctx, tx, s.DBPath())
		if err != nil {
			return err
		}
		if expectedHostRev != host.Rev {
			curCopy := cloneHost(host)
			return &RevConflictError{
				ExpectedRev: expectedHostRev,
				CurrentRev:  host.Rev,
				CurrentHost: &curCopy,
			}
		}
		if _, ok := host.Workspaces[wsID]; !ok {
			return ErrNotFound
		}

		if wsDoc, rerr := readWorkspaceTx(ctx, tx, s.DBPath(), wsID); rerr == nil {
			if wsDoc.Protected && !force {
				return ErrProtected
			}
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM workspaces WHERE id = ?`, wsID); err != nil {
			return fmt.Errorf("delete workspace %s: %w", wsID, err)
		}

		nextHost := cloneHost(host)
		delete(nextHost.Workspaces, wsID)
		filtered := make([]string, 0, len(nextHost.WorkspaceOrder))
		for _, id := range nextHost.WorkspaceOrder {
			if id != wsID {
				filtered = append(filtered, id)
			}
		}
		nextHost.WorkspaceOrder = filtered
		nextHost.SchemaVersion = SchemaVersion1
		nextHost.Rev = host.Rev + 1
		nextHost.UpdatedAt = time.Now().UTC()
		if err := ValidateHost(nextHost); err != nil {
			return err
		}
		if err := saveHostTx(ctx, tx, nextHost, existed, host.Rev); err != nil {
			return err
		}

		if op.OpID != "" {
			hostBytes, merr := json.Marshal(nextHost)
			if merr != nil {
				return merr
			}
			if err := insertIdempotencyTx(ctx, tx, "host", IdempotencyEntry{
				OpID:       op.OpID,
				Digest:     op.Digest,
				Rev:        nextHost.Rev,
				ResultJSON: hostBytes,
				At:         nextHost.UpdatedAt,
			}); err != nil {
				return err
			}
		}

		outHost = nextHost
		return nil
	})
	if err != nil {
		return HostDoc{}, false, err
	}
	return outHost, outReplay, nil
}

func cloneHost(in HostDoc) HostDoc {
	out := in
	out.WorkspaceOrder = append([]string(nil), in.WorkspaceOrder...)
	out.Workspaces = make(map[string]WorkspaceSummary, len(in.Workspaces))
	for k, v := range in.Workspaces {
		out.Workspaces[k] = v
	}
	return out
}

func cloneWorkspace(in WorkspaceDoc) WorkspaceDoc {
	raw, _ := json.Marshal(in)
	var out WorkspaceDoc
	_ = json.Unmarshal(raw, &out)
	if out.TabOrder == nil {
		out.TabOrder = []string{}
	}
	if out.Tabs == nil {
		out.Tabs = map[string]Tab{}
	}
	if out.Surfaces == nil {
		out.Surfaces = map[string]Surface{}
	}
	if out.Resources == nil {
		out.Resources = map[string]Resource{}
	}
	return out
}
