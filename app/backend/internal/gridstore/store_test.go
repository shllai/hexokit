package gridstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
)

func TestStoreCASExternalWriteIdempotencyAndCorruptSafety(t *testing.T) {
	store := NewStore(t.TempDir())
	t.Cleanup(func() { _ = store.Close() })
	wsID := NewWorkspaceID()
	doc := newTestWorkspace(wsID)

	host, created, replay, err := store.CreateWorkspace(doc, 0, OpSpec{OpID: "create-1", Digest: "d1"})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if replay || host.Rev != 1 || created.Rev != 1 {
		t.Fatalf("unexpected create state: replay=%v hostRev=%d wsRev=%d", replay, host.Rev, created.Rev)
	}

	// Idempotent retry of CreateWorkspace with same op_id + digest after host rev advanced.
	hostReplay, wsReplay, replay2, err := store.CreateWorkspace(doc, 0, OpSpec{OpID: "create-1", Digest: "d1"})
	if err != nil {
		t.Fatalf("CreateWorkspace replay: %v", err)
	}
	if !replay2 || hostReplay.Rev != 1 || wsReplay.ID != wsID {
		t.Fatalf("expected replay=true, got replay=%v hostRev=%d", replay2, hostReplay.Rev)
	}

	// Idempotent retry with mismatched digest -> IdempotencyConflictError.
	if _, _, _, err := store.CreateWorkspace(doc, 0, OpSpec{OpID: "create-1", Digest: "different"}); err == nil {
		t.Fatal("expected IdempotencyConflictError on mismatched digest")
	} else {
		var ic *IdempotencyConflictError
		if !errors.As(err, &ic) {
			t.Fatalf("expected *IdempotencyConflictError, got %T (%v)", err, err)
		}
	}

	// MutateWorkspace succeeds with rev=1 -> rev=2.
	opAdd := OpSpec{OpID: "add-tab-1", Digest: DigestBytes([]byte("title=one"))}
	tabID := NewTabID()
	updated, _, _, err := store.MutateWorkspace(wsID, 1, opAdd, func(d *WorkspaceDoc) ([]byte, error) {
		d.TabOrder = append(d.TabOrder, tabID)
		d.Tabs[tabID] = Tab{ID: tabID, Title: "one"}
		return []byte(`{"ok":true}`), nil
	})
	if err != nil || updated.Rev != 2 {
		t.Fatalf("MutateWorkspace: updated=%+v err=%v", updated, err)
	}

	// Retry same op_id + digest with old expected_rev=1 -> replays cleanly!
	_, resBytes, wasReplay, err := store.MutateWorkspace(wsID, 1, opAdd, func(d *WorkspaceDoc) ([]byte, error) {
		t.Fatal("mutation fn must not run on idempotent replay")
		return nil, nil
	})
	var resObj map[string]bool
	if err != nil || !wasReplay || json.Unmarshal(resBytes, &resObj) != nil || !resObj["ok"] {
		t.Fatalf("replay failed: wasReplay=%v res=%q err=%v", wasReplay, resBytes, err)
	}

	// Same op_id with different digest -> IdempotencyConflictError.
	_, _, _, err = store.MutateWorkspace(wsID, 1, OpSpec{OpID: "add-tab-1", Digest: "wrong"}, func(d *WorkspaceDoc) ([]byte, error) {
		return nil, nil
	})
	var icErr *IdempotencyConflictError
	if !errors.As(err, &icErr) {
		t.Fatalf("expected *IdempotencyConflictError, got %v", err)
	}

	// Stale expected_rev -> RevConflictError with CurrentRev=2 and leaves disk untouched.
	_, _, _, err = store.MutateWorkspace(wsID, 1, OpSpec{}, func(d *WorkspaceDoc) ([]byte, error) {
		return nil, nil
	})
	var rcErr *RevConflictError
	if !errors.As(err, &rcErr) || rcErr.CurrentRev != 2 || rcErr.CurrentWorkspace == nil {
		t.Fatalf("expected *RevConflictError(current=2), got %v", err)
	}

	// External direct SQLite write (rev=7) wins on next read and mutation.
	extDoc, err := store.ReadWorkspace(wsID)
	if err != nil {
		t.Fatal(err)
	}
	extDoc.Rev = 7
	extDoc.Name = "ExternalEdit"
	rawExt, _ := json.Marshal(extDoc)
	extDSN, err := sqliteDSN(store.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	extDB, err := sql.Open("sqlite", extDSN)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extDB.Exec(`UPDATE workspaces SET rev = ?, name = ?, doc_json = ? WHERE id = ?`,
		extDoc.Rev, extDoc.Name, string(rawExt), wsID); err != nil {
		_ = extDB.Close()
		t.Fatal(err)
	}
	_ = extDB.Close()

	gotExt, err := store.ReadWorkspace(wsID)
	if err != nil || gotExt.Rev != 7 || gotExt.Name != "ExternalEdit" {
		t.Fatalf("external edit not observed: %+v err=%v", gotExt, err)
	}
	afterExt, _, _, err := store.MutateWorkspace(wsID, 7, OpSpec{}, func(d *WorkspaceDoc) ([]byte, error) {
		if d.Name != "ExternalEdit" {
			t.Fatalf("expected ExternalEdit inside MutateWorkspace, got %q", d.Name)
		}
		return nil, nil
	})
	if err != nil || afterExt.Rev != 8 {
		t.Fatalf("MutateWorkspace after external edit: rev=%d err=%v", afterExt.Rev, err)
	}

	// Idempotency ring bounds at IdempotencyRingCap (128).
	curRev := afterExt.Rev
	for i := 0; i < IdempotencyRingCap+10; i++ {
		next, _, _, err := store.MutateWorkspace(wsID, curRev, OpSpec{
			OpID:   fmt.Sprintf("ring-%d", i),
			Digest: fmt.Sprintf("d-%d", i),
		}, func(d *WorkspaceDoc) ([]byte, error) { return nil, nil })
		if err != nil {
			t.Fatalf("ring fill step %d: %v", i, err)
		}
		curRev = next.Rev
	}
	var ringCount int
	if err := store.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		var cerr error
		ringCount, cerr = countIdempotencyTx(ctx, tx, wsID)
		return cerr
	}); err != nil || ringCount != IdempotencyRingCap {
		t.Fatalf("idempotency ring len = %d, want %d (err=%v)", ringCount, IdempotencyRingCap, err)
	}

	// Corrupt doc_json must return *CorruptError and NEVER be overwritten.
	corruptJSON := `{"schema_version":1,"broken":`
	db, err := store.ensureOpen()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE workspaces SET doc_json = ? WHERE id = ?`, corruptJSON, wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadWorkspace(wsID); err == nil {
		t.Fatal("expected CorruptError on ReadWorkspace")
	} else {
		var ce *CorruptError
		if !errors.As(err, &ce) {
			t.Fatalf("expected *CorruptError, got %T (%v)", err, err)
		}
	}
	if _, _, _, err := store.MutateWorkspace(wsID, curRev, OpSpec{}, func(d *WorkspaceDoc) ([]byte, error) {
		return nil, nil
	}); err == nil {
		t.Fatal("expected CorruptError on MutateWorkspace")
	}
	var storedRaw string
	if err := db.QueryRow(`SELECT doc_json FROM workspaces WHERE id = ?`, wsID).Scan(&storedRaw); err != nil {
		t.Fatal(err)
	}
	if storedRaw != corruptJSON {
		t.Fatalf("corrupt doc_json was overwritten: %q", storedRaw)
	}

	// Corrupt state.db file bytes on fresh open must return *CorruptError and NEVER be overwritten.
	_ = store.Close()
	corruptBytes := []byte("not-a-sqlite-database-header")
	if err := os.WriteFile(store.DBPath(), corruptBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := NewStore(store.Dir())
	t.Cleanup(func() { _ = fresh.Close() })
	if _, err := fresh.ReadWorkspace(wsID); err == nil {
		t.Fatal("expected CorruptError on corrupt state.db")
	} else {
		var ce *CorruptError
		if !errors.As(err, &ce) || ce.Path != fresh.DBPath() {
			t.Fatalf("expected *CorruptError(%s), got %T (%v)", fresh.DBPath(), err, err)
		}
	}
	stillCorrupt, _ := os.ReadFile(fresh.DBPath())
	if string(stillCorrupt) != string(corruptBytes) {
		t.Fatalf("corrupt state.db was overwritten: %q", stillCorrupt)
	}
}

func TestClosedUndoRingCapAndOrder(t *testing.T) {
	store := NewStore(t.TempDir())
	t.Cleanup(func() { _ = store.Close() })
	wsID := NewWorkspaceID()
	if _, _, _, err := store.CreateWorkspace(newTestWorkspace(wsID), 0, OpSpec{}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	for i := 0; i < ClosedRingCap+4; i++ {
		_, err := store.PushClosed(wsID, ClosedEntry{
			Kind:  ClosedTab,
			TabID: NewTabID(),
			Tab:   &Tab{ID: NewTabID(), Title: fmt.Sprintf("closed-%d", i)},
		})
		if err != nil {
			t.Fatalf("PushClosed %d: %v", i, err)
		}
	}

	list, err := store.ListClosed(wsID)
	if err != nil {
		t.Fatalf("ListClosed: %v", err)
	}
	if len(list) != ClosedRingCap {
		t.Fatalf("ListClosed len = %d, want %d", len(list), ClosedRingCap)
	}
	// Newest-first: index 0 should be closed-13
	if list[0].Tab.Title != fmt.Sprintf("closed-%d", ClosedRingCap+3) {
		t.Fatalf("newest closed title = %q, want closed-%d", list[0].Tab.Title, ClosedRingCap+3)
	}

	loaded, err := store.LoadClosed(wsID, list[0].ID)
	if err != nil || loaded == nil || loaded.ID != list[0].ID {
		t.Fatalf("LoadClosed: %+v err=%v", loaded, err)
	}
	if err := store.DeleteClosed(wsID, list[0].ID); err != nil {
		t.Fatalf("DeleteClosed: %v", err)
	}
	list2, err := store.ListClosed(wsID)
	if err != nil || len(list2) != ClosedRingCap-1 {
		t.Fatalf("after delete len = %d, err=%v", len(list2), err)
	}
}
