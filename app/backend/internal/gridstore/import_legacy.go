package gridstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

type legacySnapshot struct {
	HasHost             bool
	Host                HostDoc
	Workspaces          []WorkspaceDoc
	HostIdempotency     []IdempotencyEntry
	WorkspaceIdempotency map[string][]IdempotencyEntry
	Closed              map[string][]ClosedEntry
}

func loadLegacyDir(dir string) (*legacySnapshot, error) {
	hostPath := filepath.Join(dir, "host.json")
	_, hostStatErr := os.Lstat(hostPath)
	hostExists := hostStatErr == nil
	if hostStatErr != nil && !errors.Is(hostStatErr, os.ErrNotExist) {
		return nil, hostStatErr
	}

	wsFiles, err := listLegacyWorkspaceFiles(filepath.Join(dir, "workspaces"))
	if err != nil {
		return nil, err
	}

	idemDir := filepath.Join(dir, "idempotency")
	hasIdem := dirHasJSONFiles(idemDir)
	closedDir := filepath.Join(dir, "closed")
	hasClosed := dirHasSubEntries(closedDir)

	if !hostExists && len(wsFiles) == 0 && !hasIdem && !hasClosed {
		return nil, nil
	}

	parsedWS := make(map[string]WorkspaceDoc, len(wsFiles))
	for wsID, wsPath := range wsFiles {
		doc, rerr := readLegacyWorkspaceFile(wsID, wsPath)
		if rerr != nil {
			return nil, rerr
		}
		parsedWS[wsID] = doc
	}

	snap := &legacySnapshot{
		WorkspaceIdempotency: make(map[string][]IdempotencyEntry),
		Closed:               make(map[string][]ClosedEntry),
	}

	var importedIDs []string
	if hostExists {
		host, herr := readLegacyHostFile(hostPath)
		if herr != nil {
			return nil, herr
		}
		for _, wsID := range host.WorkspaceOrder {
			doc, ok := parsedWS[wsID]
			if !ok {
				return nil, &CorruptError{
					Path: hostPath,
					Err:  fmt.Errorf("references missing workspace %s", wsID),
				}
			}
			snap.Workspaces = append(snap.Workspaces, doc)
			importedIDs = append(importedIDs, wsID)
		}
		snap.HasHost = true
		snap.Host = host
	} else if len(parsedWS) > 0 {
		ids := make([]string, 0, len(parsedWS))
		for id := range parsedWS {
			ids = append(ids, id)
		}
		sort.Strings(ids)

		summaries := make(map[string]WorkspaceSummary, len(ids))
		var latest time.Time
		for _, id := range ids {
			doc := parsedWS[id]
			snap.Workspaces = append(snap.Workspaces, doc)
			importedIDs = append(importedIDs, id)
			summaries[id] = WorkspaceSummary{
				ID:    doc.ID,
				Slug:  doc.Slug,
				Name:  doc.Name,
				MuxID: doc.MuxID,
			}
			if doc.UpdatedAt.After(latest) {
				latest = doc.UpdatedAt
			}
		}
		if latest.IsZero() {
			latest = time.Now().UTC()
		}
		synth := HostDoc{
			SchemaVersion:  SchemaVersion1,
			Rev:            1,
			UpdatedAt:      latest.UTC(),
			WorkspaceOrder: ids,
			Workspaces:     summaries,
		}
		if verr := ValidateHost(synth); verr != nil {
			return nil, &CorruptError{Path: filepath.Join(dir, "workspaces"), Err: verr}
		}
		snap.HasHost = true
		snap.Host = synth
	}

	snap.HostIdempotency = readLegacyIdempotencyFile(filepath.Join(idemDir, "host.json"))
	for _, wsID := range importedIDs {
		if entries := readLegacyIdempotencyFile(filepath.Join(idemDir, wsID+".json")); len(entries) > 0 {
			snap.WorkspaceIdempotency[wsID] = entries
		}
		if entries := readLegacyClosedDir(filepath.Join(closedDir, wsID), wsID); len(entries) > 0 {
			snap.Closed[wsID] = entries
		}
	}

	return snap, nil
}

func listLegacyWorkspaceFiles(wsDir string) (map[string]string, error) {
	entries, err := os.ReadDir(wsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	out := make(map[string]string)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".json")
		if ValidateWorkspaceID(id) == nil {
			out[id] = filepath.Join(wsDir, e.Name())
		}
	}
	return out, nil
}

func dirHasJSONFiles(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			return true
		}
	}
	return false
}

func dirHasSubEntries(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	return len(entries) > 0
}

func readLegacyHostFile(path string) (HostDoc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return HostDoc{}, &CorruptError{Path: path, Err: err}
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

func readLegacyWorkspaceFile(expectedID, path string) (WorkspaceDoc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return WorkspaceDoc{}, &CorruptError{Path: path, Err: err}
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
	if doc.ID != expectedID {
		return WorkspaceDoc{}, &CorruptError{
			Path: path,
			Err:  fmt.Errorf("workspace id %q does not match filename %q", doc.ID, expectedID),
		}
	}
	return doc, nil
}

func readLegacyIdempotencyFile(path string) []IdempotencyEntry {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var ring struct {
		Entries []IdempotencyEntry `json:"entries"`
	}
	if err := json.Unmarshal(data, &ring); err != nil {
		return nil
	}
	valid := make([]IdempotencyEntry, 0, len(ring.Entries))
	seen := make(map[string]struct{}, len(ring.Entries))
	for i := len(ring.Entries) - 1; i >= 0; i-- {
		e := ring.Entries[i]
		if e.OpID == "" || ValidateOpID(e.OpID) != nil {
			continue
		}
		if _, dup := seen[e.OpID]; dup {
			continue
		}
		seen[e.OpID] = struct{}{}
		valid = append(valid, e)
	}
	// Reverse back to chronological order and bound to IdempotencyRingCap.
	for l, r := 0, len(valid)-1; l < r; l, r = l+1, r-1 {
		valid[l], valid[r] = valid[r], valid[l]
	}
	if len(valid) > IdempotencyRingCap {
		valid = valid[len(valid)-IdempotencyRingCap:]
	}
	return valid
}

func readLegacyClosedDir(dir, wsID string) []ClosedEntry {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type numbered struct {
		nanos int64
		id    string
		path  string
	}
	var files []numbered
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), closedJSONExt) {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), closedJSONExt)
		if ValidateClosedID(stem) != nil {
			continue
		}
		n, perr := strconv.ParseInt(stem, 10, 64)
		if perr != nil {
			continue
		}
		files = append(files, numbered{nanos: n, id: stem, path: filepath.Join(dir, e.Name())})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].nanos < files[j].nanos
	})

	var out []ClosedEntry
	for _, f := range files {
		data, rerr := os.ReadFile(f.path)
		if rerr != nil {
			continue
		}
		var rec ClosedEntry
		if uerr := json.Unmarshal(data, &rec); uerr != nil {
			continue
		}
		if _, kerr := ParseClosedKind(string(rec.Kind)); kerr != nil {
			continue
		}
		rec.ID = f.id
		rec.WorkspaceID = wsID
		if rec.ClosedAt.IsZero() {
			rec.ClosedAt = time.Unix(0, f.nanos).UTC()
		}
		out = append(out, rec)
	}
	if len(out) > ClosedRingCap {
		out = out[len(out)-ClosedRingCap:]
	}
	return out
}

func importLegacyIntoDB(ctx context.Context, db *sql.DB, snap *legacySnapshot) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var existingWS int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM workspaces`).Scan(&existingWS); err != nil {
		return err
	}
	var marker string
	err = tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'legacy_imported'`).Scan(&marker)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if existingWS > 0 || marker != "" {
		return tx.Commit()
	}

	if snap.HasHost {
		orderBytes, merr := json.Marshal(snap.Host.WorkspaceOrder)
		if merr != nil {
			return merr
		}
		updatedAt := snap.Host.UpdatedAt.UTC()
		if updatedAt.IsZero() {
			updatedAt = time.Now().UTC()
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO host (id, schema_version, rev, updated_at, workspace_order_json) VALUES (1, ?, ?, ?, ?)`,
			snap.Host.SchemaVersion,
			snap.Host.Rev,
			updatedAt.Format(time.RFC3339Nano),
			string(orderBytes),
		); err != nil {
			return err
		}
	}

	for _, ws := range snap.Workspaces {
		docBytes, merr := json.Marshal(ws)
		if merr != nil {
			return merr
		}
		updatedAt := ws.UpdatedAt.UTC()
		if updatedAt.IsZero() {
			updatedAt = time.Now().UTC()
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO workspaces (id, slug, name, mux_id, schema_version, rev, updated_at, plan_project_slug, doc_json)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			ws.ID,
			ws.Slug,
			ws.Name,
			ws.MuxID,
			ws.SchemaVersion,
			ws.Rev,
			updatedAt.Format(time.RFC3339Nano),
			ws.PlanProject,
			string(docBytes),
		); err != nil {
			return err
		}
		if err := syncPlanIssueLinksTx(ctx, tx, ws); err != nil {
			return err
		}
	}

	for _, entry := range snap.HostIdempotency {
		if err := insertIdempotencyTx(ctx, tx, "host", entry); err != nil {
			return err
		}
	}
	for wsID, entries := range snap.WorkspaceIdempotency {
		for _, entry := range entries {
			if err := insertIdempotencyTx(ctx, tx, wsID, entry); err != nil {
				return err
			}
		}
	}
	for wsID, entries := range snap.Closed {
		for _, entry := range entries {
			entryBytes, merr := json.Marshal(entry)
			if merr != nil {
				return merr
			}
			nanos, perr := strconv.ParseInt(entry.ID, 10, 64)
			if perr != nil {
				nanos = entry.ClosedAt.UnixNano()
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO closed (workspace_id, id, closed_at_ns, kind, entry_json)
				 VALUES (?, ?, ?, ?, ?)`,
				wsID,
				entry.ID,
				nanos,
				string(entry.Kind),
				string(entryBytes),
			); err != nil {
				return err
			}
		}
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT OR REPLACE INTO meta (key, value) VALUES ('legacy_imported', ?)`,
		time.Now().UTC().Format(time.RFC3339Nano),
	); err != nil {
		return err
	}

	return tx.Commit()
}
