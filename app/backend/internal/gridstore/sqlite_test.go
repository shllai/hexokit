package gridstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSQLitePragmasPermissionsAndCloseCheckpoint(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "grid")
	store := NewStore(dir)

	wsID := NewWorkspaceID()
	host, ws, _, err := store.CreateWorkspace(newTestWorkspace(wsID), 0, OpSpec{})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if host.Rev != 1 || ws.Rev != 1 {
		t.Fatalf("unexpected revs host=%d ws=%d", host.Rev, ws.Rev)
	}

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("grid dir mode = %#o, want 0700", got)
	}
	dbInfo, err := os.Stat(store.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if got := dbInfo.Mode().Perm(); got != 0o600 {
		t.Fatalf("state.db mode = %#o, want 0600", got)
	}

	db, err := store.ensureOpen()
	if err != nil {
		t.Fatal(err)
	}

	var (
		journalMode       string
		synchronous       int
		foreignKeys       int
		busyTimeout       int
		walAutocheckpoint int
	)
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`PRAGMA synchronous`).Scan(&synchronous); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`PRAGMA wal_autocheckpoint`).Scan(&walAutocheckpoint); err != nil {
		t.Fatal(err)
	}

	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}
	if synchronous != 2 {
		t.Fatalf("synchronous = %d, want 2 (FULL)", synchronous)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}
	if busyTimeout != busyTimeoutMs {
		t.Fatalf("busy_timeout = %d, want %d", busyTimeout, busyTimeoutMs)
	}
	if walAutocheckpoint != walAutoCheckpointPages {
		t.Fatalf("wal_autocheckpoint = %d, want %d", walAutocheckpoint, walAutoCheckpointPages)
	}

	// Perform enough writes to cross walCheckpointEveryWrites and ensure bounded WAL + Close truncate.
	curRev := ws.Rev
	for i := 0; i < walCheckpointEveryWrites+4; i++ {
		next, _, _, merr := store.MutateWorkspace(wsID, curRev, OpSpec{}, func(d *WorkspaceDoc) ([]byte, error) {
			d.DefaultCwd = fmt.Sprintf("/tmp/ws-%d", i)
			return nil, nil
		})
		if merr != nil {
			t.Fatalf("write %d: %v", i, merr)
		}
		curRev = next.Rev
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if walInfo, err := os.Stat(store.DBPath() + "-wal"); err == nil && walInfo.Size() != 0 {
		t.Fatalf("expected truncated WAL size 0 after Close, got %d", walInfo.Size())
	}
}

func TestSQLiteMultiTableACIDAtomicityAndRollback(t *testing.T) {
	store := NewStore(t.TempDir())
	t.Cleanup(func() { _ = store.Close() })
	svc := NewService(store, NewMuxManager(newShortMuxDir(t), ""), ServiceOptions{})
	ctx := context.Background()

	// FK constraint prevents orphan closed row for nonexistent workspace.
	if _, err := store.PushClosed(NewWorkspaceID(), ClosedEntry{
		Kind: ClosedTab,
		Tab:  &Tab{ID: NewTabID(), Title: "orphan"},
	}); err == nil {
		t.Fatal("expected FK failure pushing closed row for nonexistent workspace")
	}

	// Create wsA (with webview tab) and wsB (empty tab).
	host, wsA, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: 0,
		Slug:        "ws-alpha",
		Name:        "Alpha",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, wsB, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: host.Rev,
		Slug:        "ws-beta",
		Name:        "Beta",
	})
	if err != nil {
		t.Fatal(err)
	}

	wsA, tabA, _, err := svc.CreateTab(ctx, wsA.ID, CreateTabReq{
		ExpectedRev: wsA.Rev,
		Title:       "Tab A",
		Surface:     &SurfaceSpec{Kind: SurfaceWebview, Webview: &WebviewResource{URL: "https://shll.ai"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	wsB, tabB, _, err := svc.CreateTab(ctx, wsB.ID, CreateTabReq{
		ExpectedRev: wsB.Rev,
		Title:       "Tab B",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Rollback test on MutateWorkspaceWithClosed: failing fn rolls back workspace, idempotency, and closed.
	errInjected := errors.New("injected failure")
	if _, _, _, _, err := store.MutateWorkspaceWithClosed(
		wsA.ID,
		wsA.Rev,
		OpSpec{OpID: "fail-close-op", Digest: "d-fail"},
		"",
		func(d *WorkspaceDoc) ([]byte, *ClosedEntry, error) {
			delete(d.Tabs, tabA.ID)
			d.TabOrder = nil
			return nil, &ClosedEntry{Kind: ClosedTab, TabID: tabA.ID, Tab: &tabA}, errInjected
		},
	); !errors.Is(err, errInjected) {
		t.Fatalf("expected injected error, got %v", err)
	}
	if _, found, err := store.CheckOpReplay(wsA.ID, OpSpec{OpID: "fail-close-op", Digest: "d-fail"}); err != nil || found {
		t.Fatalf("rolled back op_id must not exist in idempotency (found=%v, err=%v)", found, err)
	}
	if list, err := store.ListClosed(wsA.ID); err != nil || len(list) != 0 {
		t.Fatalf("rolled back closed entry must not exist (len=%d, err=%v)", len(list), err)
	}
	if curA, err := store.ReadWorkspace(wsA.ID); err != nil || curA.Rev != wsA.Rev || len(curA.TabOrder) != 1 {
		t.Fatalf("rolled back workspace altered: %+v, err=%v", curA, err)
	}

	// CloseTab (terminate) commits workspaces + idempotency + closed in one ACID transaction.
	wsA, replay, err := svc.CloseTab(ctx, wsA.ID, tabA.ID, CloseReq{
		ExpectedRev: wsA.Rev,
		OpID:        "close-tab-acid",
		Mode:        string(CloseTerminate),
	})
	if err != nil || replay || len(wsA.TabOrder) != 0 {
		t.Fatalf("CloseTab failed: replay=%v tabs=%v err=%v", replay, wsA.TabOrder, err)
	}
	closedList, err := svc.ListClosed(ctx, wsA.ID)
	if err != nil || len(closedList) != 1 {
		t.Fatalf("expected 1 closed row after CloseTab, got %d (err=%v)", len(closedList), err)
	}
	closedID := closedList[0].ID

	// Idempotent retry of CloseTab replays without creating a duplicate closed entry.
	wsACloseReplay, replay2, err := svc.CloseTab(ctx, wsA.ID, tabA.ID, CloseReq{
		ExpectedRev: wsA.Rev - 1,
		OpID:        "close-tab-acid",
		Mode:        string(CloseTerminate),
	})
	if err != nil || !replay2 || wsACloseReplay.Rev != wsA.Rev {
		t.Fatalf("CloseTab replay failed: replay=%v rev=%d err=%v", replay2, wsACloseReplay.Rev, err)
	}
	if closedList2, _ := store.ListClosed(wsA.ID); len(closedList2) != 1 {
		t.Fatalf("duplicate closed row created on replay: %d", len(closedList2))
	}

	// ReopenClosed commits workspaces + idempotency + closed DELETE in one ACID transaction.
	wsA, _, err = svc.ReopenClosed(ctx, wsA.ID, closedID, ReopenClosedReq{
		ExpectedRev: wsA.Rev,
		OpID:        "reopen-acid",
	})
	if err != nil || len(wsA.TabOrder) != 1 {
		t.Fatalf("ReopenClosed failed: tabs=%v err=%v", wsA.TabOrder, err)
	}
	if closedAfterReopen, _ := store.ListClosed(wsA.ID); len(closedAfterReopen) != 0 {
		t.Fatalf("expected closed entry deleted atomically on reopen, got %d", len(closedAfterReopen))
	}

	// MutateTwoWorkspaces rollback on validation failure leaves both workspaces untouched.
	reopenedTabID := wsA.TabOrder[0]
	sfcID := DFSSurfaces(wsA.Tabs[reopenedTabID].Layout)[0]
	resID := wsA.Surfaces[sfcID].ResourceID
	prevRevA, prevRevB := wsA.Rev, wsB.Rev

	if _, _, _, _, err := store.MutateTwoWorkspaces(
		wsA.ID, wsB.ID, prevRevA, prevRevB,
		OpSpec{OpID: "two-ws-invalid", Digest: "d1"},
		func(src, dst *WorkspaceDoc) ([]byte, error) {
			// Detach from src without adding to dst (or corrupt dst reference).
			sfc := src.Surfaces[sfcID]
			delete(src.Surfaces, sfcID)
			dst.Surfaces[sfcID] = sfc // missing resource in dst -> ValidateWorkspace fails!
			return nil, nil
		},
	); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation on invalid two-workspace move, got %v", err)
	}
	if checkA, _ := store.ReadWorkspace(wsA.ID); checkA.Rev != prevRevA || len(checkA.Surfaces) != 1 {
		t.Fatalf("src workspace mutated on rollback: %+v", checkA)
	}
	if checkB, _ := store.ReadWorkspace(wsB.ID); checkB.Rev != prevRevB || len(checkB.Surfaces) != 0 {
		t.Fatalf("dst workspace mutated on rollback: %+v", checkB)
	}

	// MutateTwoWorkspaces valid move commits both workspaces + idempotency atomically.
	moveOp := OpSpec{OpID: "two-ws-move-1", Digest: "d-move-1"}
	srcAfter, dstAfter, resPayload, twoReplay, err := store.MutateTwoWorkspaces(
		wsA.ID, wsB.ID, prevRevA, prevRevB, moveOp,
		func(src, dst *WorkspaceDoc) ([]byte, error) {
			sfc := src.Surfaces[sfcID]
			res := src.Resources[resID]
			srcTab := src.Tabs[reopenedTabID]
			if _, derr := DetachSurface(&srcTab, sfcID); derr != nil {
				return nil, derr
			}
			src.Tabs[reopenedTabID] = srcTab
			delete(src.Surfaces, sfcID)
			delete(src.Resources, resID)

			dst.Resources[resID] = res
			dst.Surfaces[sfcID] = sfc
			dstTab := dst.Tabs[tabB.ID]
			if ierr := InsertIntoStack(&dstTab, "", sfcID, -1); ierr != nil {
				return nil, ierr
			}
			dst.Tabs[tabB.ID] = dstTab
			return []byte(`{"moved":true}`), nil
		},
	)
	if err != nil || twoReplay || srcAfter.Rev != prevRevA+1 || dstAfter.Rev != prevRevB+1 || string(resPayload) != `{"moved":true}` {
		t.Fatalf("MutateTwoWorkspaces commit failed: replay=%v srcRev=%d dstRev=%d res=%q err=%v",
			twoReplay, srcAfter.Rev, dstAfter.Rev, resPayload, err)
	}
	if _, ok := srcAfter.Surfaces[sfcID]; ok {
		t.Fatalf("surface still present in src after move")
	}
	if _, ok := dstAfter.Surfaces[sfcID]; !ok {
		t.Fatalf("surface missing from dst after move")
	}

	// Idempotent replay of MutateTwoWorkspaces with stale expected revs.
	srcRep, dstRep, resRep, twoReplay2, err := store.MutateTwoWorkspaces(
		wsA.ID, wsB.ID, prevRevA, prevRevB, moveOp,
		func(src, dst *WorkspaceDoc) ([]byte, error) {
			t.Fatal("fn must not execute on MutateTwoWorkspaces replay")
			return nil, nil
		},
	)
	if err != nil || !twoReplay2 || srcRep.Rev != srcAfter.Rev || dstRep.Rev != dstAfter.Rev || string(resRep) != `{"moved":true}` {
		t.Fatalf("MutateTwoWorkspaces replay failed: replay=%v srcRev=%d dstRev=%d res=%q err=%v",
			twoReplay2, srcRep.Rev, dstRep.Rev, resRep, err)
	}

	// DeleteWorkspace cascades workspace-scoped idempotency & closed rows in one transaction.
	if _, err := store.PushClosed(wsB.ID, ClosedEntry{Kind: ClosedSurface, Surfaces: []Surface{dstAfter.Surfaces[sfcID]}}); err != nil {
		t.Fatal(err)
	}
	hostNow, err := store.ReadHost()
	if err != nil {
		t.Fatal(err)
	}
	hostAfterDel, _, err := store.DeleteWorkspace(wsB.ID, hostNow.Rev, true, OpSpec{OpID: "del-wsb", Digest: "d-del"})
	if err != nil {
		t.Fatalf("DeleteWorkspace: %v", err)
	}
	if _, exists := hostAfterDel.Workspaces[wsB.ID]; exists {
		t.Fatal("deleted workspace still in host")
	}
	db, err := store.ensureOpen()
	if err != nil {
		t.Fatal(err)
	}
	var closedCount, idemCount int
	_ = db.QueryRow(`SELECT COUNT(*) FROM closed WHERE workspace_id = ?`, wsB.ID).Scan(&closedCount)
	_ = db.QueryRow(`SELECT COUNT(*) FROM idempotency WHERE workspace_id = ?`, wsB.ID).Scan(&idemCount)
	if closedCount != 0 || idemCount != 0 {
		t.Fatalf("FK cascade failed: closed=%d idempotency=%d", closedCount, idemCount)
	}
}

func TestSQLiteConcurrentWriterCASAndSlugRaces(t *testing.T) {
	dir := t.TempDir()
	seed := NewStore(dir)
	t.Cleanup(func() { _ = seed.Close() })

	wsID := NewWorkspaceID()
	host, ws, _, err := seed.CreateWorkspace(newTestWorkspace(wsID), 0, OpSpec{})
	if err != nil {
		t.Fatal(err)
	}

	// 12 independent Store instances racing on the same expected_rev.
	const workers = 12
	var wins atomic.Int32
	var conflicts atomic.Int32
	var otherErrs atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			st := NewStore(dir)
			defer func() { _ = st.Close() }()
			<-start

			_, _, _, merr := st.MutateWorkspace(wsID, ws.Rev, OpSpec{}, func(d *WorkspaceDoc) ([]byte, error) {
				d.DefaultCwd = fmt.Sprintf("/tmp/winner-%d", idx)
				return nil, nil
			})
			if merr == nil {
				wins.Add(1)
				return
			}
			var rc *RevConflictError
			if errors.As(merr, &rc) {
				conflicts.Add(1)
				return
			}
			t.Errorf("worker %d unexpected err: %v", idx, merr)
			otherErrs.Add(1)
		}(i)
	}
	close(start)
	wg.Wait()

	if wins.Load() != 1 || conflicts.Load() != workers-1 || otherErrs.Load() != 0 {
		t.Fatalf("CAS race results: wins=%d conflicts=%d other=%d", wins.Load(), conflicts.Load(), otherErrs.Load())
	}

	// Create 6 distinct workspaces and race MutateWorkspaceWithHost to rename all to the same slug.
	const slugRacers = 6
	wsIDs := make([]string, slugRacers)
	wsRevs := make([]int64, slugRacers)
	curHostRev := host.Rev
	for i := 0; i < slugRacers; i++ {
		id := NewWorkspaceID()
		doc := newTestWorkspace(id)
		doc.Slug = fmt.Sprintf("racer-%d", i)
		h, created, _, cerr := seed.CreateWorkspace(doc, curHostRev, OpSpec{})
		if cerr != nil {
			t.Fatal(cerr)
		}
		wsIDs[i] = id
		wsRevs[i] = created.Rev
		curHostRev = h.Rev
	}

	var slugWins atomic.Int32
	var slugDups atomic.Int32
	var slugOther atomic.Int32
	startSlug := make(chan struct{})
	for i := 0; i < slugRacers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			st := NewStore(dir)
			defer func() { _ = st.Close() }()
			<-startSlug

			_, _, _, merr := st.MutateWorkspaceWithHost(wsIDs[idx], wsRevs[idx], OpSpec{}, func(d *WorkspaceDoc) ([]byte, error) {
				d.Slug = "contended-slug"
				return nil, nil
			})
			if merr == nil {
				slugWins.Add(1)
				return
			}
			if errors.Is(merr, ErrDuplicateSlug) {
				slugDups.Add(1)
				return
			}
			t.Errorf("slug racer %d unexpected err: %v", idx, merr)
			slugOther.Add(1)
		}(i)
	}
	close(startSlug)
	wg.Wait()

	if slugWins.Load() != 1 || slugDups.Load() != slugRacers-1 || slugOther.Load() != 0 {
		t.Fatalf("slug race results: wins=%d dups=%d other=%d", slugWins.Load(), slugDups.Load(), slugOther.Load())
	}
}

func TestSQLitePartialWALRecovery(t *testing.T) {
	liveDir := t.TempDir()
	store := NewStore(liveDir)

	wsID := NewWorkspaceID()
	_, ws, _, err := store.CreateWorkspace(newTestWorkspace(wsID), 0, OpSpec{})
	if err != nil {
		t.Fatal(err)
	}
	tabID := NewTabID()
	ws, _, _, err = store.MutateWorkspace(wsID, ws.Rev, OpSpec{OpID: "wal-tab", Digest: "d1"}, func(d *WorkspaceDoc) ([]byte, error) {
		d.TabOrder = append(d.TabOrder, tabID)
		d.Tabs[tabID] = Tab{ID: tabID, Title: "WAL Durable"}
		return nil, nil
	})
	if err != nil || ws.Rev != 2 {
		t.Fatalf("MutateWorkspace: rev=%d err=%v", ws.Rev, err)
	}

	// Capture state.db + state.db-wal BEFORE Close() checkpoints, simulating an
	// abrupt process crash with a trailing torn/partial WAL frame and no -shm.
	dbBytes, err := os.ReadFile(store.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	walBytes, err := os.ReadFile(store.DBPath() + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if len(walBytes) <= 32 {
		t.Fatalf("expected active WAL frames before Close, got len=%d", len(walBytes))
	}
	_ = store.Close()

	crashDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(crashDir, "state.db"), dbBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	tornWAL := append(append([]byte(nil), walBytes...), []byte("torn-incomplete-wal-frame-bytes")...)
	if err := os.WriteFile(filepath.Join(crashDir, "state.db-wal"), tornWAL, 0o600); err != nil {
		t.Fatal(err)
	}

	recovered := NewStore(crashDir)
	t.Cleanup(func() { _ = recovered.Close() })
	got, err := recovered.ReadWorkspace(wsID)
	if err != nil {
		t.Fatalf("ReadWorkspace after torn WAL recovery: %v", err)
	}
	if got.Rev != 2 || got.Tabs[tabID].Title != "WAL Durable" {
		t.Fatalf("unexpected recovered workspace: %+v", got)
	}
}

func TestSQLiteLegacyPlainJSONAutoImport(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"workspaces", "idempotency"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	ws1ID := NewWorkspaceID()
	ws2ID := NewWorkspaceID()
	tabID := NewTabID()
	stkID := NewStackID()
	sfcID := NewSurfaceID()
	resID := NewResourceID()

	ws1 := WorkspaceDoc{
		SchemaVersion: SchemaVersion1,
		Rev:           3,
		UpdatedAt:     time.Now().UTC().Add(-time.Minute),
		ID:            ws1ID,
		Slug:          "legacy-one",
		Name:          "Legacy One",
		MuxID:         ws1ID,
		TabOrder:      []string{tabID},
		Tabs: map[string]Tab{
			tabID: {
				ID:             tabID,
				Title:          "Imported Tab",
				FocusedStackID: stkID,
				Layout: &LayoutNode{
					Type:            LayoutStack,
					ID:              stkID,
					ActiveSurfaceID: sfcID,
					SurfaceIDs:      []string{sfcID},
				},
			},
		},
		Surfaces: map[string]Surface{
			sfcID: {ID: sfcID, Kind: SurfaceWebview, ResourceID: resID},
		},
		Resources: map[string]Resource{
			resID: {ID: resID, Kind: SurfaceWebview, Webview: &WebviewResource{URL: "https://shll.ai"}},
		},
	}
	ws2 := newTestWorkspace(ws2ID)
	ws2.Slug = "legacy-two"
	ws2.Name = "Legacy Two"
	ws2.Rev = 2

	host := HostDoc{
		SchemaVersion:  SchemaVersion1,
		Rev:            4,
		UpdatedAt:      time.Now().UTC(),
		WorkspaceOrder: []string{ws2ID, ws1ID},
		Workspaces: map[string]WorkspaceSummary{
			ws1ID: {ID: ws1ID, Slug: ws1.Slug, Name: ws1.Name, MuxID: ws1.MuxID},
			ws2ID: {ID: ws2ID, Slug: ws2.Slug, Name: ws2.Name, MuxID: ws2.MuxID},
		},
	}

	writeJSON := func(path string, v any) []byte {
		b, merr := json.MarshalIndent(v, "", "  ")
		if merr != nil {
			t.Fatal(merr)
		}
		if werr := os.WriteFile(path, b, 0o600); werr != nil {
			t.Fatal(werr)
		}
		return b
	}

	hostPath := filepath.Join(dir, "host.json")
	ws1Path := filepath.Join(dir, "workspaces", ws1ID+".json")
	ws2Path := filepath.Join(dir, "workspaces", ws2ID+".json")
	origHostBytes := writeJSON(hostPath, host)
	origWS1Bytes := writeJSON(ws1Path, ws1)
	writeJSON(ws2Path, ws2)

	ws1Op := OpSpec{OpID: "legacy-ws1-op", Digest: "digest-legacy-1"}
	ws1ReplayDoc, _ := json.Marshal(ws1)
	writeJSON(filepath.Join(dir, "idempotency", ws1ID+".json"), map[string]any{
		"schema_version": 1,
		"entries": []IdempotencyEntry{{
			OpID:       ws1Op.OpID,
			Digest:     ws1Op.Digest,
			Rev:        3,
			ResultJSON: ws1ReplayDoc,
			At:         time.Now().UTC(),
		}},
	})
	writeJSON(filepath.Join(dir, "idempotency", "host.json"), map[string]any{
		"schema_version": 1,
		"entries": []IdempotencyEntry{{
			OpID:       "legacy-host-op",
			Digest:     "digest-host-1",
			Rev:        4,
			ResultJSON: origHostBytes,
			At:         time.Now().UTC(),
		}},
	})

	closedDir := filepath.Join(dir, "closed", ws1ID)
	if err := os.MkdirAll(closedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	baseNS := time.Now().UTC().UnixNano() - 1000
	for i := 0; i < ClosedRingCap+2; i++ {
		id := fmt.Sprintf("%d", baseNS+int64(i))
		writeJSON(filepath.Join(closedDir, id+".json"), ClosedEntry{
			ID:          id,
			ClosedAt:    time.Unix(0, baseNS+int64(i)).UTC(),
			WorkspaceID: ws1ID,
			Kind:        ClosedTab,
			TabID:       NewTabID(),
			Tab:         &Tab{ID: NewTabID(), Title: fmt.Sprintf("old-%d", i)},
		})
	}

	// First open triggers one-time import into state.db.
	store := NewStore(dir)
	gotHost, err := store.ReadHost()
	if err != nil {
		t.Fatalf("ReadHost after import: %v", err)
	}
	if gotHost.Rev != 4 || len(gotHost.WorkspaceOrder) != 2 || gotHost.WorkspaceOrder[0] != ws2ID || gotHost.WorkspaceOrder[1] != ws1ID {
		t.Fatalf("unexpected imported host: %+v", gotHost)
	}
	gotWS1, err := store.ReadWorkspace(ws1ID)
	if err != nil || gotWS1.Rev != 3 || gotWS1.Tabs[tabID].Title != "Imported Tab" {
		t.Fatalf("unexpected imported ws1: %+v err=%v", gotWS1, err)
	}
	// Idempotency entry imported cleanly.
	_, _, wasReplay, err := store.MutateWorkspace(ws1ID, 1, ws1Op, func(d *WorkspaceDoc) ([]byte, error) {
		t.Fatal("legacy imported op_id must replay without running fn")
		return nil, nil
	})
	if err != nil || !wasReplay {
		t.Fatalf("legacy idempotency replay failed: replay=%v err=%v", wasReplay, err)
	}
	// Closed entries imported and capped at ClosedRingCap.
	closedImported, err := store.ListClosed(ws1ID)
	if err != nil || len(closedImported) != ClosedRingCap {
		t.Fatalf("imported closed len = %d, want %d (err=%v)", len(closedImported), ClosedRingCap, err)
	}
	if closedImported[0].Tab.Title != fmt.Sprintf("old-%d", ClosedRingCap+1) {
		t.Fatalf("newest imported closed = %q, want old-%d", closedImported[0].Tab.Title, ClosedRingCap+1)
	}

	// Legacy files remain completely untouched on disk.
	if b, _ := os.ReadFile(hostPath); string(b) != string(origHostBytes) {
		t.Fatal("legacy host.json was modified during import")
	}
	if b, _ := os.ReadFile(ws1Path); string(b) != string(origWS1Bytes) {
		t.Fatal("legacy workspace JSON was modified during import")
	}

	// Mutate ws2 -> rev=3, close, and reopen: second open must NOT re-import legacy JSON.
	ws2After, _, _, err := store.MutateWorkspace(ws2ID, 2, OpSpec{}, func(d *WorkspaceDoc) ([]byte, error) {
		d.DefaultCwd = "/tmp/post-import"
		return nil, nil
	})
	if err != nil || ws2After.Rev != 3 {
		t.Fatalf("MutateWorkspace post-import: %+v err=%v", ws2After, err)
	}
	_ = store.Close()

	store2 := NewStore(dir)
	t.Cleanup(func() { _ = store2.Close() })
	gotWS2, err := store2.ReadWorkspace(ws2ID)
	if err != nil || gotWS2.Rev != 3 || gotWS2.DefaultCwd != "/tmp/post-import" {
		t.Fatalf("second open re-imported legacy state instead of reading state.db: %+v err=%v", gotWS2, err)
	}
}

func TestSQLiteLegacyImportMissingHostAndCorruptAbort(t *testing.T) {
	// Missing host.json with valid workspaces/*.json synthesizes HostDoc.
	synthDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(synthDir, "workspaces"), 0o700); err != nil {
		t.Fatal(err)
	}
	wsID := NewWorkspaceID()
	wsDoc := newTestWorkspace(wsID)
	raw, _ := json.MarshalIndent(wsDoc, "", "  ")
	if err := os.WriteFile(filepath.Join(synthDir, "workspaces", wsID+".json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	synthStore := NewStore(synthDir)
	t.Cleanup(func() { _ = synthStore.Close() })
	synthHost, err := synthStore.ReadHost()
	if err != nil || len(synthHost.WorkspaceOrder) != 1 || synthHost.WorkspaceOrder[0] != wsID {
		t.Fatalf("synthesized host failed: %+v err=%v", synthHost, err)
	}

	// Corrupt authoritative legacy workspace JSON aborts import with *CorruptError
	// and leaves NO state.db on disk and legacy files untouched.
	badDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(badDir, "workspaces"), 0o700); err != nil {
		t.Fatal(err)
	}
	badWSPath := filepath.Join(badDir, "workspaces", wsID+".json")
	badPayload := []byte(`{"schema_version":1,"broken":`)
	if err := os.WriteFile(badWSPath, badPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	badStore := NewStore(badDir)
	t.Cleanup(func() { _ = badStore.Close() })
	if _, err := badStore.ReadHost(); err == nil {
		t.Fatal("expected *CorruptError on corrupt legacy workspace")
	} else {
		var ce *CorruptError
		if !errors.As(err, &ce) || ce.Path != badWSPath {
			t.Fatalf("expected *CorruptError(%s), got %T (%v)", badWSPath, err, err)
		}
	}
	if _, err := os.Stat(badStore.DBPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state.db must not be created when legacy import aborts (stat err=%v)", err)
	}
	if got, _ := os.ReadFile(badWSPath); string(got) != string(badPayload) {
		t.Fatalf("corrupt legacy file was modified: %q", got)
	}
}

func TestSQLiteHotPathIsolationFromHexomux(t *testing.T) {
	forbidden := map[string]bool{
		"hexokit/internal/gridstore": true,
		"database/sql":               true,
		"modernc.org/sqlite":         true,
		"modernc.org/sqlite/lib":     true,
	}
	checkDir := func(dir string, filesFilter func(name string) bool) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("ReadDir(%s): %v", dir, err)
		}
		fset := token.NewFileSet()
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			if filesFilter != nil && !filesFilter(e.Name()) {
				continue
			}
			full := filepath.Join(dir, e.Name())
			f, err := parser.ParseFile(fset, full, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("ParseFile(%s): %v", full, err)
			}
			for _, imp := range f.Imports {
				pkg := strings.Trim(imp.Path.Value, `"`)
				if forbidden[pkg] {
					t.Errorf("hot-path file %s must not import %s", full, pkg)
				}
			}
		}
	}

	checkDir(filepath.Join("..", "hexomux"), nil)
	checkDir(filepath.Join("..", "..", "api"), func(name string) bool {
		return strings.HasPrefix(name, "hexomux_")
	})
}
