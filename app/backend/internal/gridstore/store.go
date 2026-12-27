package gridstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hexokit/internal/apphome"
	"hexokit/internal/fsatomic"
)

const (
	dirMode  os.FileMode = 0o700
	fileMode os.FileMode = 0o600

	lockTimeout = 5 * time.Second
	lockPoll    = 10 * time.Millisecond
)

var (
	// ErrNotFound indicates a requested workspace, tab, surface, resource, or closed entry does not exist.
	ErrNotFound = errors.New("gridstore: not found")
	// ErrProtected indicates deleting a protected workspace without force=true.
	ErrProtected = errors.New("gridstore: workspace is protected")
	// ErrDuplicateSlug indicates a workspace slug already exists on the host.
	ErrDuplicateSlug = errors.New("gridstore: duplicate workspace slug")
)

// CorruptError indicates an existing plain-file JSON document is unreadable/corrupt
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

// Store owns locked atomic plain-file persistence under <state>/grid.
type Store struct {
	dir string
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

// EnsureDirs creates the grid store directory hierarchy if absent.
func (s *Store) EnsureDirs() error {
	for _, sub := range []string{
		s.dir,
		filepath.Join(s.dir, "workspaces"),
		filepath.Join(s.dir, "idempotency"),
		filepath.Join(s.dir, "closed"),
	} {
		if err := os.MkdirAll(sub, dirMode); err != nil {
			return fmt.Errorf("gridstore: mkdir %s: %w", sub, err)
		}
	}
	return nil
}

func (s *Store) hostPath() string            { return filepath.Join(s.dir, "host.json") }
func (s *Store) hostLockPath() string        { return filepath.Join(s.dir, "host.json.lock") }
func (s *Store) hostIdempotencyPath() string { return filepath.Join(s.dir, "idempotency", "host.json") }

func (s *Store) workspacePath(wsID string) (string, error) {
	if err := ValidateWorkspaceID(wsID); err != nil {
		return "", err
	}
	return filepath.Join(s.dir, "workspaces", wsID+".json"), nil
}

func (s *Store) workspaceLockPath(wsID string) (string, error) {
	if err := ValidateWorkspaceID(wsID); err != nil {
		return "", err
	}
	return filepath.Join(s.dir, "workspaces", wsID+".json.lock"), nil
}

func (s *Store) workspaceIdempotencyPath(wsID string) (string, error) {
	if err := ValidateWorkspaceID(wsID); err != nil {
		return "", err
	}
	return filepath.Join(s.dir, "idempotency", wsID+".json"), nil
}

// ReadHost reads host.json fresh from disk. Missing host.json returns a valid
// rev-0 empty HostDoc; corrupt JSON returns *CorruptError without overwriting.
func (s *Store) ReadHost() (HostDoc, error) {
	path := s.hostPath()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return HostDoc{
				SchemaVersion:  SchemaVersion1,
				Rev:            0,
				WorkspaceOrder: []string{},
				Workspaces:     map[string]WorkspaceSummary{},
			}, nil
		}
		return HostDoc{}, err
	}
	var doc HostDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return HostDoc{}, &CorruptError{Path: path, Err: err}
	}
	if doc.WorkspaceOrder == nil {
		doc.WorkspaceOrder = []string{}
	}
	if doc.Workspaces == nil {
		doc.Workspaces = map[string]WorkspaceSummary{}
	}
	if err := ValidateHost(doc); err != nil {
		return HostDoc{}, &CorruptError{Path: path, Err: err}
	}
	return doc, nil
}

// ReadWorkspace reads <ws_id>.json fresh from disk. Returns ErrNotFound if absent
// or *CorruptError if JSON/invariants are corrupt (never overwrites).
func (s *Store) ReadWorkspace(wsID string) (WorkspaceDoc, error) {
	path, err := s.workspacePath(wsID)
	if err != nil {
		return WorkspaceDoc{}, err
	}
	return s.readWorkspacePath(path)
}

func (s *Store) readWorkspacePath(path string) (WorkspaceDoc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return WorkspaceDoc{}, ErrNotFound
		}
		return WorkspaceDoc{}, err
	}
	var doc WorkspaceDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return WorkspaceDoc{}, &CorruptError{Path: path, Err: err}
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
		return WorkspaceDoc{}, &CorruptError{Path: path, Err: err}
	}
	return doc, nil
}

// ListWorkspaceIDs returns all valid ws_<ulid> filenames under grid/workspaces/.
func (s *Store) ListWorkspaceIDs() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "workspaces"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if ValidateWorkspaceID(id) == nil {
			out = append(out, id)
		}
	}
	sort.Strings(out)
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
	host, err := s.ReadHost()
	if err == nil {
		for _, id := range host.WorkspaceOrder {
			if summary, ok := host.Workspaces[id]; ok && summary.Slug == wsIDOrSlug {
				return id, nil
			}
		}
	}
	ids, err := s.ListWorkspaceIDs()
	if err != nil {
		return "", err
	}
	for _, id := range ids {
		doc, rerr := s.ReadWorkspace(id)
		if rerr == nil && doc.Slug == wsIDOrSlug {
			return id, nil
		}
	}
	return "", ErrNotFound
}

// MutateHost executes an atomic locked CAS mutation on host.json with
// idempotency checking before CAS and external-writes-win fresh reads.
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
	if err := s.EnsureDirs(); err != nil {
		return HostDoc{}, nil, false, err
	}
	unlock, err := fsatomic.AcquireLock(s.hostLockPath(), lockTimeout, lockPoll)
	if err != nil {
		return HostDoc{}, nil, false, err
	}
	defer unlock()

	_ = fsatomic.CleanTempFiles(s.hostPath())

	current, err := s.ReadHost()
	if err != nil {
		return HostDoc{}, nil, false, err
	}

	var ring idempotencyRing
	if op.OpID != "" {
		ring, err = loadIdempotencyRing(s.hostIdempotencyPath())
		if err != nil {
			return HostDoc{}, nil, false, err
		}
		if prev, found := ring.find(op.OpID); found {
			if prev.Digest != op.Digest {
				return HostDoc{}, nil, false, &IdempotencyConflictError{OpID: op.OpID}
			}
			return current, append([]byte(nil), prev.ResultJSON...), true, nil
		}
	}

	if expectedRev != current.Rev {
		curCopy := cloneHost(current)
		return HostDoc{}, nil, false, &RevConflictError{
			ExpectedRev: expectedRev,
			CurrentRev:  current.Rev,
			CurrentHost: &curCopy,
		}
	}

	next := cloneHost(current)
	resBytes, err := fn(&next)
	if err != nil {
		return HostDoc{}, nil, false, err
	}
	next.SchemaVersion = SchemaVersion1
	next.Rev = current.Rev + 1
	next.UpdatedAt = time.Now().UTC()
	if err := ValidateHost(next); err != nil {
		return HostDoc{}, nil, false, err
	}

	docBytes, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return HostDoc{}, nil, false, fmt.Errorf("marshal host.json: %w", err)
	}
	if resBytes == nil {
		resBytes = docBytes
	}

	if op.OpID != "" {
		ring.appendBounded(IdempotencyEntry{
			OpID:       op.OpID,
			Digest:     op.Digest,
			Rev:        next.Rev,
			ResultJSON: append([]byte(nil), resBytes...),
			At:         next.UpdatedAt,
		})
		if err := saveIdempotencyRing(s.hostIdempotencyPath(), ring); err != nil {
			return HostDoc{}, nil, false, err
		}
	}
	if err := fsatomic.WriteFileSync(s.hostPath(), docBytes, fileMode); err != nil {
		return HostDoc{}, nil, false, fmt.Errorf("write host.json: %w", err)
	}
	return next, resBytes, false, nil
}

// MutateWorkspace executes an atomic locked CAS mutation on <ws_id>.json with
// idempotency checking before CAS, external-writes-win fresh reads, and
// WriteFileSync durability before returning. Metadata changes affecting host.json
// (Slug, Name, MuxID) must use MutateWorkspaceWithHost.
func (s *Store) MutateWorkspace(
	wsID string,
	expectedRev int64,
	op OpSpec,
	fn func(*WorkspaceDoc) ([]byte, error),
) (WorkspaceDoc, []byte, bool, error) {
	return s.mutateWorkspace(wsID, expectedRev, op, false, fn)
}

// MutateWorkspaceWithHost executes an atomic locked CAS mutation on <ws_id>.json
// coordinated with host.json (locking host.json.lock -> <ws_id>.json.lock in fixed
// order) so slug collisions are rejected before <ws_id>.json is written and
// host.json stays consistent on every return.
func (s *Store) MutateWorkspaceWithHost(
	wsID string,
	expectedRev int64,
	op OpSpec,
	fn func(*WorkspaceDoc) ([]byte, error),
) (WorkspaceDoc, []byte, bool, error) {
	return s.mutateWorkspace(wsID, expectedRev, op, true, fn)
}

func (s *Store) mutateWorkspace(
	wsID string,
	expectedRev int64,
	op OpSpec,
	withHost bool,
	fn func(*WorkspaceDoc) ([]byte, error),
) (WorkspaceDoc, []byte, bool, error) {
	wsPath, err := s.workspacePath(wsID)
	if err != nil {
		return WorkspaceDoc{}, nil, false, err
	}
	wsLock, err := s.workspaceLockPath(wsID)
	if err != nil {
		return WorkspaceDoc{}, nil, false, err
	}
	idemPath, err := s.workspaceIdempotencyPath(wsID)
	if err != nil {
		return WorkspaceDoc{}, nil, false, err
	}
	if op.OpID != "" {
		if err := ValidateOpID(op.OpID); err != nil {
			return WorkspaceDoc{}, nil, false, err
		}
	}
	if err := s.EnsureDirs(); err != nil {
		return WorkspaceDoc{}, nil, false, err
	}

	// Fixed global lock order: host.json.lock (when coordinating host summary)
	// before <ws_id>.json.lock.
	if withHost {
		unlockHost, err := fsatomic.AcquireLock(s.hostLockPath(), lockTimeout, lockPoll)
		if err != nil {
			return WorkspaceDoc{}, nil, false, err
		}
		defer unlockHost()
		_ = fsatomic.CleanTempFiles(s.hostPath())
	}

	unlock, err := fsatomic.AcquireLock(wsLock, lockTimeout, lockPoll)
	if err != nil {
		return WorkspaceDoc{}, nil, false, err
	}
	defer unlock()

	_ = fsatomic.CleanTempFiles(wsPath)

	current, err := s.readWorkspacePath(wsPath)
	if err != nil {
		return WorkspaceDoc{}, nil, false, err
	}

	var ring idempotencyRing
	if op.OpID != "" {
		ring, err = loadIdempotencyRing(idemPath)
		if err != nil {
			return WorkspaceDoc{}, nil, false, err
		}
		if prev, found := ring.find(op.OpID); found {
			if prev.Digest != op.Digest {
				return WorkspaceDoc{}, nil, false, &IdempotencyConflictError{OpID: op.OpID}
			}
			return current, append([]byte(nil), prev.ResultJSON...), true, nil
		}
	}

	if expectedRev != current.Rev {
		curCopy := cloneWorkspace(current)
		return WorkspaceDoc{}, nil, false, &RevConflictError{
			ExpectedRev:      expectedRev,
			CurrentRev:       current.Rev,
			CurrentWorkspace: &curCopy,
		}
	}

	next := cloneWorkspace(current)
	resBytes, err := fn(&next)
	if err != nil {
		return WorkspaceDoc{}, nil, false, err
	}
	next.SchemaVersion = SchemaVersion1
	next.Rev = current.Rev + 1
	next.UpdatedAt = time.Now().UTC()
	if err := ValidateWorkspace(next); err != nil {
		return WorkspaceDoc{}, nil, false, err
	}

	summaryChanged := next.Slug != current.Slug || next.Name != current.Name || next.MuxID != current.MuxID
	if summaryChanged && !withHost {
		return WorkspaceDoc{}, nil, false, fmt.Errorf("%w: workspace summary change requires MutateWorkspaceWithHost", ErrValidation)
	}

	var nextHostBytes []byte
	if withHost && summaryChanged {
		host, herr := s.ReadHost()
		if herr != nil {
			return WorkspaceDoc{}, nil, false, herr
		}
		for otherID, other := range host.Workspaces {
			if otherID != next.ID && other.Slug == next.Slug {
				return WorkspaceDoc{}, nil, false, fmt.Errorf("%w: %q", ErrDuplicateSlug, next.Slug)
			}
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
				return WorkspaceDoc{}, nil, false, err
			}
			nextHostBytes, err = json.MarshalIndent(nextHost, "", "  ")
			if err != nil {
				return WorkspaceDoc{}, nil, false, fmt.Errorf("marshal host.json: %w", err)
			}
		}
	}

	docBytes, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return WorkspaceDoc{}, nil, false, fmt.Errorf("marshal workspace %s: %w", wsID, err)
	}
	if resBytes == nil {
		resBytes = docBytes
	}

	if op.OpID != "" {
		ring.appendBounded(IdempotencyEntry{
			OpID:       op.OpID,
			Digest:     op.Digest,
			Rev:        next.Rev,
			ResultJSON: append([]byte(nil), resBytes...),
			At:         next.UpdatedAt,
		})
		if err := saveIdempotencyRing(idemPath, ring); err != nil {
			return WorkspaceDoc{}, nil, false, err
		}
	}
	if err := fsatomic.WriteFileSync(wsPath, docBytes, fileMode); err != nil {
		return WorkspaceDoc{}, nil, false, fmt.Errorf("write workspace %s: %w", wsID, err)
	}
	if nextHostBytes != nil {
		if err := fsatomic.WriteFileSync(s.hostPath(), nextHostBytes, fileMode); err != nil {
			return WorkspaceDoc{}, nil, false, fmt.Errorf("write host.json: %w", err)
		}
	}
	return next, resBytes, false, nil
}

// CreateWorkspace atomically persists a new <ws_id>.json and registers it in host.json.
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
	if err := s.EnsureDirs(); err != nil {
		return HostDoc{}, WorkspaceDoc{}, false, err
	}

	wsPath, err := s.workspacePath(doc.ID)
	if err != nil {
		return HostDoc{}, WorkspaceDoc{}, false, err
	}
	wsLock, err := s.workspaceLockPath(doc.ID)
	if err != nil {
		return HostDoc{}, WorkspaceDoc{}, false, err
	}

	unlockHost, err := fsatomic.AcquireLock(s.hostLockPath(), lockTimeout, lockPoll)
	if err != nil {
		return HostDoc{}, WorkspaceDoc{}, false, err
	}
	defer unlockHost()

	_ = fsatomic.CleanTempFiles(s.hostPath())
	host, err := s.ReadHost()
	if err != nil {
		return HostDoc{}, WorkspaceDoc{}, false, err
	}

	type createResult struct {
		Host      HostDoc      `json:"host"`
		Workspace WorkspaceDoc `json:"workspace"`
	}

	var ring idempotencyRing
	if op.OpID != "" {
		ring, err = loadIdempotencyRing(s.hostIdempotencyPath())
		if err != nil {
			return HostDoc{}, WorkspaceDoc{}, false, err
		}
		if prev, found := ring.find(op.OpID); found {
			if prev.Digest != op.Digest {
				return HostDoc{}, WorkspaceDoc{}, false, &IdempotencyConflictError{OpID: op.OpID}
			}
			var decoded createResult
			if uerr := json.Unmarshal(prev.ResultJSON, &decoded); uerr == nil && decoded.Workspace.ID != "" {
				return decoded.Host, decoded.Workspace, true, nil
			}
		}
	}

	if expectedHostRev != host.Rev {
		curCopy := cloneHost(host)
		return HostDoc{}, WorkspaceDoc{}, false, &RevConflictError{
			ExpectedRev: expectedHostRev,
			CurrentRev:  host.Rev,
			CurrentHost: &curCopy,
		}
	}

	for _, existing := range host.Workspaces {
		if existing.Slug == doc.Slug {
			return HostDoc{}, WorkspaceDoc{}, false, fmt.Errorf("%w: %q", ErrDuplicateSlug, doc.Slug)
		}
	}

	unlockWS, err := fsatomic.AcquireLock(wsLock, lockTimeout, lockPoll)
	if err != nil {
		return HostDoc{}, WorkspaceDoc{}, false, err
	}
	wsBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		unlockWS()
		return HostDoc{}, WorkspaceDoc{}, false, err
	}
	if err := fsatomic.WriteFileSync(wsPath, wsBytes, fileMode); err != nil {
		unlockWS()
		return HostDoc{}, WorkspaceDoc{}, false, fmt.Errorf("write workspace %s: %w", doc.ID, err)
	}
	unlockWS()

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
		_ = os.Remove(wsPath)
		return HostDoc{}, WorkspaceDoc{}, false, err
	}

	hostBytes, err := json.MarshalIndent(nextHost, "", "  ")
	if err != nil {
		_ = os.Remove(wsPath)
		return HostDoc{}, WorkspaceDoc{}, false, err
	}
	if op.OpID != "" {
		resBytes, _ := json.Marshal(createResult{Host: nextHost, Workspace: doc})
		ring.appendBounded(IdempotencyEntry{
			OpID:       op.OpID,
			Digest:     op.Digest,
			Rev:        nextHost.Rev,
			ResultJSON: resBytes,
			At:         nextHost.UpdatedAt,
		})
		if err := saveIdempotencyRing(s.hostIdempotencyPath(), ring); err != nil {
			return HostDoc{}, WorkspaceDoc{}, false, err
		}
	}
	if err := fsatomic.WriteFileSync(s.hostPath(), hostBytes, fileMode); err != nil {
		return HostDoc{}, WorkspaceDoc{}, false, fmt.Errorf("write host.json: %w", err)
	}
	return nextHost, doc, false, nil
}

// DeleteWorkspace removes wsID from host.json and deletes its workspace files.
func (s *Store) DeleteWorkspace(
	wsID string,
	expectedHostRev int64,
	force bool,
	op OpSpec,
) (HostDoc, bool, error) {
	wsPath, err := s.workspacePath(wsID)
	if err != nil {
		return HostDoc{}, false, err
	}
	wsLock, err := s.workspaceLockPath(wsID)
	if err != nil {
		return HostDoc{}, false, err
	}
	idemPath, err := s.workspaceIdempotencyPath(wsID)
	if err != nil {
		return HostDoc{}, false, err
	}
	if op.OpID != "" {
		if err := ValidateOpID(op.OpID); err != nil {
			return HostDoc{}, false, err
		}
	}
	if err := s.EnsureDirs(); err != nil {
		return HostDoc{}, false, err
	}

	unlockHost, err := fsatomic.AcquireLock(s.hostLockPath(), lockTimeout, lockPoll)
	if err != nil {
		return HostDoc{}, false, err
	}
	defer unlockHost()

	host, err := s.ReadHost()
	if err != nil {
		return HostDoc{}, false, err
	}

	var ring idempotencyRing
	if op.OpID != "" {
		ring, err = loadIdempotencyRing(s.hostIdempotencyPath())
		if err != nil {
			return HostDoc{}, false, err
		}
		if prev, found := ring.find(op.OpID); found {
			if prev.Digest != op.Digest {
				return HostDoc{}, false, &IdempotencyConflictError{OpID: op.OpID}
			}
			return host, true, nil
		}
	}

	if expectedHostRev != host.Rev {
		curCopy := cloneHost(host)
		return HostDoc{}, false, &RevConflictError{
			ExpectedRev: expectedHostRev,
			CurrentRev:  host.Rev,
			CurrentHost: &curCopy,
		}
	}

	if _, ok := host.Workspaces[wsID]; !ok {
		return HostDoc{}, false, ErrNotFound
	}

	// Check protected flag on disk if readable.
	if wsDoc, rerr := s.readWorkspacePath(wsPath); rerr == nil {
		if wsDoc.Protected && !force {
			return HostDoc{}, false, ErrProtected
		}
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

	hostBytes, err := json.MarshalIndent(nextHost, "", "  ")
	if err != nil {
		return HostDoc{}, false, err
	}
	if op.OpID != "" {
		ring.appendBounded(IdempotencyEntry{
			OpID:       op.OpID,
			Digest:     op.Digest,
			Rev:        nextHost.Rev,
			ResultJSON: hostBytes,
			At:         nextHost.UpdatedAt,
		})
		if err := saveIdempotencyRing(s.hostIdempotencyPath(), ring); err != nil {
			return HostDoc{}, false, err
		}
	}
	if err := fsatomic.WriteFileSync(s.hostPath(), hostBytes, fileMode); err != nil {
		return HostDoc{}, false, err
	}

	_ = os.Remove(wsPath)
	_ = os.Remove(wsLock)
	_ = os.Remove(idemPath)
	if cdir, cerr := s.closedDir(wsID); cerr == nil {
		_ = os.RemoveAll(cdir)
	}
	return nextHost, false, nil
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
