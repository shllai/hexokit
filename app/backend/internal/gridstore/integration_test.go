package gridstore

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"hexokit/internal/hexomux"
)

func newShortMuxDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "gs-mux-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func killDaemonForMux(t *testing.T, muxDir, muxID string) {
	t.Helper()
	pidPath := filepath.Join(muxDir, muxID, "hexomuxd.pid")
	data, err := os.ReadFile(pidPath)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func TestIntegration_EmptyWorkspaceAndWebviewOnlyTabZeroDaemons(t *testing.T) {
	store := NewStore(t.TempDir())
	muxDir := newShortMuxDir(t)
	muxMgr := NewMuxManager(muxDir, "")
	svc := NewService(store, muxMgr, ServiceOptions{
		Probes: ServiceProbes{
			CodeServerAvailable: func(context.Context) bool { return true },
			GUIAvailable:        func(context.Context) bool { return false },
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Create empty workspace -> 0 hexomuxd processes.
	_, ws, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: 0,
		Slug:        "empty-ws",
		Name:        "Empty Workspace",
	})
	if err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}
	if muxMgr.IsSocketPresent(ws.MuxID) {
		t.Fatal("hexomuxd socket must not exist for empty workspace")
	}

	// Create webview-only tab + add vscode/gui surfaces -> still 0 hexomuxd processes.
	ws, tab, _, err := svc.CreateTab(ctx, ws.ID, CreateTabReq{
		ExpectedRev: ws.Rev,
		Title:       "web-only",
		Surface: &SurfaceSpec{
			Kind:    SurfaceWebview,
			Webview: &WebviewResource{URL: "https://shll.ai"},
		},
	})
	if err != nil {
		t.Fatalf("CreateTab webview: %v", err)
	}
	ws, _, _, err = svc.AddSurface(ctx, ws.ID, AddSurfaceReq{
		ExpectedRev: ws.Rev,
		TabID:       tab.ID,
		Surface:     SurfaceSpec{Kind: SurfaceVSCode, VSCode: &VSCodeResource{Folder: "/tmp"}},
	})
	if err != nil {
		t.Fatalf("AddSurface vscode: %v", err)
	}
	ws, _, _, err = svc.AddSurface(ctx, ws.ID, AddSurfaceReq{
		ExpectedRev: ws.Rev,
		TabID:       tab.ID,
		Surface:     SurfaceSpec{Kind: SurfaceGUI, GUI: &GuiResource{App: "Preview"}},
	})
	if err != nil {
		t.Fatalf("AddSurface gui: %v", err)
	}

	if entries, rerr := os.ReadDir(muxDir); rerr == nil && len(entries) != 0 {
		t.Fatalf("muxDir must remain empty for zero-terminal workspace, got %v", entries)
	}

	rec, err := svc.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatalf("ReconcileWorkspace: %v", err)
	}
	if rec.StoreState != StoreOK || len(rec.Surfaces) != 3 {
		t.Fatalf("unexpected reconciled workspace: %+v", rec)
	}
	for _, s := range rec.Surfaces {
		//exhaustive:enforce
		switch s.Kind {
		case SurfaceWebview, SurfaceVSCode:
			if s.State != SurfaceReady {
				t.Errorf("surface %s (%s) state = %s, want ready", s.ID, s.Kind, s.State)
			}
		case SurfaceGUI:
			if s.State != SurfaceGUIUnavailable {
				t.Errorf("gui surface state = %s, want gui_unavailable", s.State)
			}
		case SurfaceTerminal:
			t.Errorf("unexpected terminal surface %s", s.ID)
		}
	}
}

func TestIntegration_AtomicCrossTabMoveDetachTerminateAndDaemonRestart(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}

	gridDir := t.TempDir()
	muxDir := newShortMuxDir(t)
	agentDir := t.TempDir()

	store1 := NewStore(gridDir)
	mux1 := NewMuxManager(muxDir, "")
	svc1 := NewService(store1, mux1, ServiceOptions{AgentStateDir: agentDir})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	_, ws, _, err := svc1.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: 0,
		Slug:        "grid-int",
		Name:        "Grid Integration",
		Ephemeral:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killDaemonForMux(t, muxDir, ws.MuxID) })

	// Create Tab A with terminal 1 + split terminal 2, and Tab B with a webview.
	ws, tabA, _, err := svc1.CreateTab(ctx, ws.ID, CreateTabReq{
		ExpectedRev: ws.Rev,
		Title:       "Tab A",
		Surface: &SurfaceSpec{
			Kind:     SurfaceTerminal,
			Terminal: &TerminalSpawnSpec{Cwd: t.TempDir(), Argv: []string{"/bin/sh", "-c", "sleep 60"}},
		},
	})
	if err != nil {
		t.Fatalf("CreateTab A: %v", err)
	}
	ws, sfcMove, _, err := svc1.AddSurface(ctx, ws.ID, AddSurfaceReq{
		ExpectedRev: ws.Rev,
		TabID:       tabA.ID,
		SplitDir:    "h",
		SplitAfter:  true,
		Surface: SurfaceSpec{
			Kind:     SurfaceTerminal,
			Terminal: &TerminalSpawnSpec{Cwd: t.TempDir(), Argv: []string{"/bin/sh", "-c", "sleep 60"}},
		},
	})
	if err != nil {
		t.Fatalf("AddSurface split: %v", err)
	}
	ws, tabB, _, err := svc1.CreateTab(ctx, ws.ID, CreateTabReq{
		ExpectedRev: ws.Rev,
		Title:       "Tab B",
		Surface: &SurfaceSpec{
			Kind:    SurfaceWebview,
			Webview: &WebviewResource{URL: "https://example.com"},
		},
	})
	if err != nil {
		t.Fatalf("CreateTab B: %v", err)
	}

	// Capture live terminal_id, incarnation, and shell_pid before cross-tab move.
	recBefore, err := svc1.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeTerm := recBefore.Surfaces[sfcMove.ID].Terminal
	if beforeTerm == nil || beforeTerm.State != TerminalLive || beforeTerm.ShellPID == nil {
		t.Fatalf("expected live terminal with ShellPID before move, got %+v", beforeTerm)
	}
	origTID := beforeTerm.TerminalID
	origInc := beforeTerm.Incarnation
	origPID := *beforeTerm.ShellPID
	preMoveRev := ws.Rev

	// Atomic cross-tab move from Tab A -> Tab B: increments rev by 1, collapses Tab A split, zero PTY restart.
	ws, _, err = svc1.MoveSurface(ctx, ws.ID, MoveSurfaceReq{
		ExpectedRev: preMoveRev,
		SurfaceID:   sfcMove.ID,
		TargetTabID: tabB.ID,
	})
	if err != nil {
		t.Fatalf("MoveSurface: %v", err)
	}
	if ws.Rev != preMoveRev+1 {
		t.Fatalf("rev = %d, want %d (single atomic write)", ws.Rev, preMoveRev+1)
	}
	if ws.Tabs[tabA.ID].Layout == nil || ws.Tabs[tabA.ID].Layout.Type != LayoutStack {
		t.Fatalf("Tab A should collapse to single stack after move, got %+v", ws.Tabs[tabA.ID].Layout)
	}

	// Simulate Go daemon restart: brand-new Store/MuxManager/Service on the same dirs!
	store2 := NewStore(gridDir)
	mux2 := NewMuxManager(muxDir, "")
	svc2 := NewService(store2, mux2, ServiceOptions{AgentStateDir: agentDir})

	recAfterRestart, err := svc2.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatalf("ReconcileWorkspace after Go restart: %v", err)
	}
	afterTerm := recAfterRestart.Surfaces[sfcMove.ID].Terminal
	if afterTerm == nil || afterTerm.State != TerminalLive || afterTerm.ShellPID == nil {
		t.Fatalf("expected live terminal after Go restart, got %+v", afterTerm)
	}
	if afterTerm.TerminalID != origTID || afterTerm.Incarnation != origInc || *afterTerm.ShellPID != origPID {
		t.Fatalf("terminal restarted across move/Go-restart: before=(%d,%d,%d) after=(%d,%d,%d)",
			origTID, origInc, origPID, afterTerm.TerminalID, afterTerm.Incarnation, *afterTerm.ShellPID)
	}

	// CloseDetach keeps Resource unattached and PTY alive in detached_resources; AttachResource re-attaches without restart.
	movedResID := sfcMove.ResourceID
	ws, _, err = svc2.CloseSurface(ctx, ws.ID, sfcMove.ID, CloseReq{
		ExpectedRev: ws.Rev,
		Mode:        string(CloseDetach),
	})
	if err != nil {
		t.Fatalf("CloseDetach: %v", err)
	}
	recDetached, err := svc2.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(recDetached.DetachedResources) != 1 || recDetached.DetachedResources[0].ID != movedResID ||
		recDetached.DetachedResources[0].Terminal == nil || recDetached.DetachedResources[0].Terminal.State != TerminalLive {
		t.Fatalf("expected live detached resource %s, got %+v", movedResID, recDetached.DetachedResources)
	}

	ws, reattachedSfc, _, err := svc2.AttachResource(ctx, ws.ID, movedResID, AttachResourceReq{
		ExpectedRev: ws.Rev,
		TabID:       tabB.ID,
	})
	if err != nil {
		t.Fatalf("AttachResource: %v", err)
	}
	recReattached, err := svc2.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := recReattached.Surfaces[reattachedSfc.ID].Terminal; got == nil || got.ShellPID == nil || *got.ShellPID != origPID {
		t.Fatalf("reattached terminal shell_pid changed: got %+v, want %d", got, origPID)
	}

	// CloseTerminate closes PTY on hexomuxd and records undo entry in grid/closed/<ws_id>/.
	ws, _, err = svc2.CloseSurface(ctx, ws.ID, reattachedSfc.ID, CloseReq{
		ExpectedRev: ws.Rev,
		Mode:        string(CloseTerminate),
	})
	if err != nil {
		t.Fatalf("CloseTerminate: %v", err)
	}
	closedList, err := svc2.ListClosed(ctx, ws.ID)
	if err != nil || len(closedList) != 1 || closedList[0].Kind != ClosedSurface {
		t.Fatalf("expected 1 closed surface entry, got (%+v, %v)", closedList, err)
	}
}

func TestIntegration_HexomuxdRestartManifestRestorableAndRespawn(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}

	store := NewStore(t.TempDir())
	muxDir := newShortMuxDir(t)
	muxMgr := NewMuxManager(muxDir, "")
	svc := NewService(store, muxMgr, ServiceOptions{})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Persistent (non-ephemeral) workspace -> hexomuxd runs WITH manifest.json enabled.
	_, ws, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: 0,
		Slug:        "persist-ws",
		Name:        "Persistent Workspace",
		Ephemeral:   false,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killDaemonForMux(t, muxDir, ws.MuxID) })

	termCwd := t.TempDir()
	ws, tab, _, err := svc.CreateTab(ctx, ws.ID, CreateTabReq{
		ExpectedRev: ws.Rev,
		Title:       "restorable-tab",
		Surface: &SurfaceSpec{
			Kind: SurfaceTerminal,
			Terminal: &TerminalSpawnSpec{
				Cwd:  termCwd,
				Argv: []string{"/bin/sh", "-c", "sleep 60"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sfcID := DFSSurfaces(tab.Layout)[0]
	resID := ws.Surfaces[sfcID].ResourceID
	origTermID := ws.Resources[resID].Terminal.TerminalID
	origInc := ws.Resources[resID].Terminal.LastIncarnation

	// Wait briefly for hexomuxd to flush manifest.json.
	manifestPath := filepath.Join(muxDir, ws.MuxID, "manifest.json")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if data, rerr := os.ReadFile(manifestPath); rerr == nil && strings.Contains(string(data), strconv.FormatUint(origTermID, 10)) {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Kill hexomuxd -> offline reconciliation reports daemon_unavailable + manifest metadata.
	killDaemonForMux(t, muxDir, ws.MuxID)
	_ = os.Remove(filepath.Join(muxDir, ws.MuxID, "hexomux.sock"))

	recOffline, err := svc.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	offTerm := recOffline.Surfaces[sfcID].Terminal
	if offTerm == nil || offTerm.State != TerminalDaemonUnavailable || offTerm.ManifestCwd != termCwd {
		t.Fatalf("expected daemon_unavailable with manifest cwd %q, got %+v", termCwd, offTerm)
	}

	// Restart hexomuxd on the same state dir -> loads manifest.json -> terminal is restorable (never auto-launched).
	c, err := muxMgr.EnsureRunning(ctx, ws.MuxID, false)
	if err != nil {
		t.Fatalf("restart hexomuxd: %v", err)
	}
	_ = c.Close()

	recRestorable, err := svc.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	restTerm := recRestorable.Surfaces[sfcID].Terminal
	if restTerm == nil || restTerm.State != TerminalRestorable || restTerm.TerminalID != origTermID || restTerm.Cwd != termCwd {
		t.Fatalf("expected restorable terminal %d with cwd %q, got %+v", origTermID, termCwd, restTerm)
	}

	// Respawn preserves terminal_id, increments incarnation, and updates WorkspaceDoc atomically.
	wsAfter, respTerm, _, err := svc.RespawnResource(ctx, ws.ID, resID, RespawnResourceReq{
		ExpectedRev: ws.Rev,
	})
	if err != nil {
		t.Fatalf("RespawnResource: %v", err)
	}
	if respTerm.TerminalID != origTermID || respTerm.Incarnation != origInc+1 {
		t.Fatalf("respawned = (%d, %d), want (%d, %d)", respTerm.TerminalID, respTerm.Incarnation, origTermID, origInc+1)
	}
	if got := wsAfter.Resources[resID].Terminal.LastIncarnation; got != origInc+1 {
		t.Fatalf("WorkspaceDoc.last_incarnation = %d, want %d", got, origInc+1)
	}

	recLive, err := svc.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := recLive.Surfaces[sfcID].Terminal; got == nil || got.State != TerminalLive {
		t.Fatalf("expected live after respawn, got %+v", got)
	}
}

func TestIntegration_CorruptJSONPreserved(t *testing.T) {
	store := NewStore(t.TempDir())
	t.Cleanup(func() { _ = store.Close() })
	muxMgr := NewMuxManager(newShortMuxDir(t), "")
	svc := NewService(store, muxMgr, ServiceOptions{})
	ctx := context.Background()

	_, ws, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{ExpectedRev: 0, Slug: "corrupt-ws", Name: "Corrupt"})
	if err != nil {
		t.Fatal(err)
	}
	dbPath := store.DBPath()
	bad := "{not-json"
	db, err := store.ensureOpen()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE workspaces SET doc_json = ? WHERE id = ?`, bad, ws.ID); err != nil {
		t.Fatal(err)
	}

	rec, err := svc.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatalf("ReconcileWorkspace corrupt should return StoreCorrupt, got err=%v", err)
	}
	if rec.StoreState != StoreCorrupt || rec.Path != dbPath {
		t.Fatalf("expected StoreCorrupt for %s, got %+v", dbPath, rec)
	}
	var gotRaw string
	if err := db.QueryRow(`SELECT doc_json FROM workspaces WHERE id = ?`, ws.ID).Scan(&gotRaw); err != nil || gotRaw != bad {
		t.Fatalf("corrupt workspace row was altered: %q (err=%v)", gotRaw, err)
	}

	// ReconcileHost also surfaces corrupt workspace honestly without overwriting.
	hostRec, err := svc.ReconcileHost(ctx)
	if err != nil || len(hostRec.Workspaces) != 1 || hostRec.Workspaces[0].StoreState != StoreCorrupt {
		t.Fatalf("ReconcileHost = (%+v, %v)", hostRec, err)
	}

	// Ensure MutateWorkspace returns *CorruptError
	if _, _, _, merr := store.MutateWorkspace(ws.ID, 1, OpSpec{}, func(d *WorkspaceDoc) ([]byte, error) { return nil, nil }); merr == nil {
		t.Fatal("expected error on MutateWorkspace of corrupt row")
	} else {
		var ce *CorruptError
		if !errors.As(merr, &ce) {
			t.Fatalf("expected *CorruptError, got %T", merr)
		}
	}
	_ = json.Valid([]byte(bad))
}

func TestIntegration_ReopenClosedIdempotentAndResourceLabel(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}

	store := NewStore(t.TempDir())
	muxDir := newShortMuxDir(t)
	muxMgr := NewMuxManager(muxDir, "")
	svc := NewService(store, muxMgr, ServiceOptions{})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_, ws, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: 0,
		Slug:        "reopen-ws",
		Name:        "Reopen",
		Ephemeral:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { muxMgr.StopForTest(ws.MuxID) })

	ws, tab, _, err := svc.CreateTab(ctx, ws.ID, CreateTabReq{
		ExpectedRev: ws.Rev,
		Title:       "t1",
		Surface: &SurfaceSpec{
			Kind:     SurfaceTerminal,
			Terminal: &TerminalSpawnSpec{Cwd: t.TempDir(), Argv: []string{"/bin/sh", "-c", "sleep 30"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ws, _, err = svc.CloseTab(ctx, ws.ID, tab.ID, CloseReq{ExpectedRev: ws.Rev, Mode: string(CloseTerminate)})
	if err != nil {
		t.Fatal(err)
	}

	entries, err := svc.ListClosed(ctx, ws.ID)
	if err != nil || len(entries) != 1 {
		t.Fatalf("ListClosed = (%+v, %v)", entries, err)
	}
	closedID := entries[0].ID

	reopenReq := ReopenClosedReq{ExpectedRev: ws.Rev, OpID: "reopen-1"}
	wsAfter, wasReplay, err := svc.ReopenClosed(ctx, ws.ID, closedID, reopenReq)
	if err != nil || wasReplay || len(wsAfter.TabOrder) != 1 {
		t.Fatalf("ReopenClosed = (replay=%v, tabs=%v, err=%v)", wasReplay, wsAfter.TabOrder, err)
	}

	// Verify hexomuxd label matches persisted Resource.ID.
	reopenedTab := wsAfter.Tabs[wsAfter.TabOrder[0]]
	reopenedSfc := wsAfter.Surfaces[DFSSurfaces(reopenedTab.Layout)[0]]
	reopenedRes := wsAfter.Resources[reopenedSfc.ResourceID]
	rec, err := svc.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotLabel := rec.Surfaces[reopenedSfc.ID].Terminal.Labels["resource"]; gotLabel != reopenedRes.ID {
		t.Fatalf("hexomuxd resource label = %q, want %q", gotLabel, reopenedRes.ID)
	}

	// Idempotent retry after DeleteClosed replays cleanly without spawning a duplicate terminal.
	wsReplay, wasReplay2, err := svc.ReopenClosed(ctx, ws.ID, closedID, reopenReq)
	if err != nil || !wasReplay2 || wsReplay.Rev != wsAfter.Rev {
		t.Fatalf("ReopenClosed replay = (replay=%v, rev=%d, err=%v)", wasReplay2, wsReplay.Rev, err)
	}
	c, derr := muxMgr.DialExisting(ctx, ws.MuxID)
	if derr != nil {
		t.Fatal(derr)
	}
	defer c.Close()
	terms, lerr := c.ListTerminals(ctx)
	if lerr != nil || len(terms) != 1 {
		t.Fatalf("expected exactly 1 terminal after idempotent retry, got %d (err=%v)", len(terms), lerr)
	}

	// Reusing op_id with mismatched payload returns *IdempotencyConflictError.
	_, _, err = svc.ReopenClosed(ctx, ws.ID, closedID, ReopenClosedReq{
		ExpectedRev: ws.Rev,
		OpID:        "reopen-1",
		TargetTabID: tab.ID,
	})
	var icErr *IdempotencyConflictError
	if !errors.As(err, &icErr) {
		t.Fatalf("expected *IdempotencyConflictError, got %v", err)
	}
}

func TestIntegration_UpdateWorkspaceSlugCollisionAtomicity(t *testing.T) {
	store := NewStore(t.TempDir())
	svc := NewService(store, NewMuxManager(newShortMuxDir(t), ""), ServiceOptions{})
	ctx := context.Background()

	host, ws1, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{ExpectedRev: 0, Slug: "alpha", Name: "Alpha"})
	if err != nil {
		t.Fatal(err)
	}
	host, ws2, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{ExpectedRev: host.Rev, Slug: "beta", Name: "Beta"})
	if err != nil {
		t.Fatal(err)
	}

	// Attempt to rename beta -> alpha must fail with ErrDuplicateSlug and leave both files consistent.
	dupSlug := "alpha"
	if _, _, err := svc.UpdateWorkspace(ctx, ws2.ID, UpdateWorkspaceReq{
		ExpectedRev: ws2.Rev,
		Slug:        &dupSlug,
	}); !errors.Is(err, ErrDuplicateSlug) {
		t.Fatalf("expected ErrDuplicateSlug, got %v", err)
	}

	ws2Disk, err := store.ReadWorkspace(ws2.ID)
	if err != nil || ws2Disk.Slug != "beta" || ws2Disk.Rev != ws2.Rev {
		t.Fatalf("ws2 mutated on failed slug collision: %+v, err=%v", ws2Disk, err)
	}
	hostDisk, err := store.ReadHost()
	if err != nil || hostDisk.Workspaces[ws2.ID].Slug != "beta" || hostDisk.Rev != host.Rev {
		t.Fatalf("host.json diverged on failed slug collision: %+v, err=%v", hostDisk, err)
	}
	_ = ws1
}

func TestIntegration_CASRollbackClosesLeakedPTYAndUnattachedSurfaces(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}

	store := NewStore(t.TempDir())
	muxDir := newShortMuxDir(t)
	muxMgr := NewMuxManager(muxDir, "")
	svc := NewService(store, muxMgr, ServiceOptions{})

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_, ws, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: 0,
		Slug:        "rollback-ws",
		Name:        "Rollback",
		Ephemeral:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { muxMgr.StopForTest(ws.MuxID) })

	// Create one initial terminal tab (rev=2).
	ws, tab, _, err := svc.CreateTab(ctx, ws.ID, CreateTabReq{
		ExpectedRev: ws.Rev,
		Title:       "t1",
		Surface: &SurfaceSpec{
			Kind:     SurfaceTerminal,
			Terminal: &TerminalSpawnSpec{Cwd: t.TempDir(), Argv: []string{"/bin/sh", "-c", "sleep 30"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Stale expected_rev on CreateTab & AddSurface must roll back the spawned PTY on hexomuxd.
	if _, _, _, err := svc.CreateTab(ctx, ws.ID, CreateTabReq{
		ExpectedRev: 1, // stale!
		Title:       "leaked",
		Surface: &SurfaceSpec{
			Kind:     SurfaceTerminal,
			Terminal: &TerminalSpawnSpec{Cwd: t.TempDir(), Argv: []string{"/bin/sh", "-c", "sleep 30"}},
		},
	}); err == nil {
		t.Fatal("expected RevConflictError on CreateTab")
	}

	if _, _, _, err := svc.AddSurface(ctx, ws.ID, AddSurfaceReq{
		ExpectedRev: 1, // stale!
		TabID:       tab.ID,
		Surface: SurfaceSpec{
			Kind:     SurfaceTerminal,
			Terminal: &TerminalSpawnSpec{Cwd: t.TempDir(), Argv: []string{"/bin/sh", "-c", "sleep 30"}},
		},
	}); err == nil {
		t.Fatal("expected RevConflictError on AddSurface")
	}

	c, err := muxMgr.DialExisting(ctx, ws.MuxID)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	terms, err := c.ListTerminals(ctx)
	if err != nil || len(terms) != 1 {
		t.Fatalf("expected exactly 1 terminal after CAS rollbacks, got %d (err=%v)", len(terms), err)
	}

	// Create an unreferenced PTY directly on hexomuxd -> must appear in unattached_terminals.
	extra, err := c.CreateTerminal(ctx, hexomux.TerminalCreateMsg{
		Cols: 80,
		Rows: 24,
		Argv: []string{"/bin/sh", "-c", "sleep 30"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := svc.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rec.UnattachedTerminals) != 1 || rec.UnattachedTerminals[0].TerminalID != extra.Ref.TerminalID || rec.UnattachedTerminals[0].State != TerminalUnattached {
		t.Fatalf("expected unattached terminal %d, got %+v", extra.Ref.TerminalID, rec.UnattachedTerminals)
	}
}

func TestIntegration_MoveSurfaceSelfStackNoOpAndIndexZero(t *testing.T) {
	store := NewStore(t.TempDir())
	svc := NewService(store, NewMuxManager(newShortMuxDir(t), ""), ServiceOptions{})
	ctx := context.Background()

	_, ws, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{ExpectedRev: 0, Slug: "stack-ws", Name: "Stack"})
	if err != nil {
		t.Fatal(err)
	}
	ws, tab, _, err := svc.CreateTab(ctx, ws.ID, CreateTabReq{
		ExpectedRev: ws.Rev,
		Title:       "t1",
		Surface:     &SurfaceSpec{Kind: SurfaceWebview, Webview: &WebviewResource{URL: "/a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sfcA := DFSSurfaces(tab.Layout)[0]

	// Moving sole surface back onto its own stack must succeed cleanly as a no-op.
	ws, _, err = svc.MoveSurface(ctx, ws.ID, MoveSurfaceReq{
		ExpectedRev:   ws.Rev,
		SurfaceID:     sfcA,
		TargetTabID:   tab.ID,
		TargetStackID: tab.FocusedStackID,
	})
	if err != nil {
		t.Fatalf("MoveSurface self-stack no-op failed: %v", err)
	}

	// AddSurface with Index: ptr(0) inserts at index 0 (front of stack).
	zero := 0
	ws, sfcB, _, err := svc.AddSurface(ctx, ws.ID, AddSurfaceReq{
		ExpectedRev: ws.Rev,
		TabID:       tab.ID,
		Index:       &zero,
		Surface:     SurfaceSpec{Kind: SurfaceWebview, Webview: &WebviewResource{URL: "/b"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	gotOrder := DFSSurfaces(ws.Tabs[tab.ID].Layout)
	if len(gotOrder) != 2 || gotOrder[0] != sfcB.ID || gotOrder[1] != sfcA {
		t.Fatalf("expected [%s, %s] after Index=0 insert, got %v", sfcB.ID, sfcA, gotOrder)
	}
}

func TestIntegration_AtomicSplitOnMovePreservesLivePTY(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}

	store := NewStore(t.TempDir())
	muxDir := newShortMuxDir(t)
	muxMgr := NewMuxManager(muxDir, "")
	svc := NewService(store, muxMgr, ServiceOptions{})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	_, ws, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: 0,
		Slug:        "split-move-ws",
		Name:        "Split Move",
		Ephemeral:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killDaemonForMux(t, muxDir, ws.MuxID) })

	ws, tabA, _, err := svc.CreateTab(ctx, ws.ID, CreateTabReq{
		ExpectedRev: ws.Rev,
		Title:       "Tab A",
		Surface: &SurfaceSpec{
			Kind:     SurfaceTerminal,
			Terminal: &TerminalSpawnSpec{Cwd: t.TempDir(), Argv: []string{"/bin/sh", "-c", "sleep 60"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sfcTerm := DFSSurfaces(tabA.Layout)[0]

	ws, tabB, _, err := svc.CreateTab(ctx, ws.ID, CreateTabReq{
		ExpectedRev: ws.Rev,
		Title:       "Tab B",
		Surface: &SurfaceSpec{
			Kind:    SurfaceWebview,
			Webview: &WebviewResource{URL: "https://example.com"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	stkB := tabB.FocusedStackID

	recBefore, err := svc.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	beforeTerm := recBefore.Surfaces[sfcTerm].Terminal
	if beforeTerm == nil || beforeTerm.State != TerminalLive || beforeTerm.ShellPID == nil {
		t.Fatalf("expected live terminal before split-move, got %+v", beforeTerm)
	}

	preRev := ws.Rev
	ws, _, err = svc.MoveSurface(ctx, ws.ID, MoveSurfaceReq{
		ExpectedRev:   preRev,
		OpID:          "split-move-1",
		SurfaceID:     sfcTerm,
		TargetTabID:   tabB.ID,
		TargetStackID: stkB,
		SplitDir:      "h",
		SplitAfter:    true,
		SplitRatio:    0.5,
	})
	if err != nil {
		t.Fatalf("MoveSurface split-on-move: %v", err)
	}
	if ws.Rev != preRev+1 {
		t.Fatalf("rev = %d, want %d", ws.Rev, preRev+1)
	}
	if ws.Tabs[tabA.ID].Layout != nil {
		t.Fatalf("Tab A should have nil layout after sole surface split-moved out, got %+v", ws.Tabs[tabA.ID].Layout)
	}
	if ws.Tabs[tabB.ID].Layout == nil || ws.Tabs[tabB.ID].Layout.Type != LayoutSplit {
		t.Fatalf("Tab B should be a split layout, got %+v", ws.Tabs[tabB.ID].Layout)
	}

	recAfter, err := svc.ReconcileWorkspace(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	afterTerm := recAfter.Surfaces[sfcTerm].Terminal
	if afterTerm == nil || afterTerm.State != TerminalLive || afterTerm.ShellPID == nil {
		t.Fatalf("expected live terminal after split-move, got %+v", afterTerm)
	}
	if afterTerm.TerminalID != beforeTerm.TerminalID ||
		afterTerm.Incarnation != beforeTerm.Incarnation ||
		*afterTerm.ShellPID != *beforeTerm.ShellPID {
		t.Fatalf("terminal restarted on split-move: before=(%d,%d,%d) after=(%d,%d,%d)",
			beforeTerm.TerminalID, beforeTerm.Incarnation, *beforeTerm.ShellPID,
			afterTerm.TerminalID, afterTerm.Incarnation, *afterTerm.ShellPID)
	}
}

func TestIntegration_DeleteWorkspaceTerminatesUnreferencedHexomuxdAndPreservesSharedMuxID(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}

	store := NewStore(t.TempDir())
	t.Cleanup(func() { _ = store.Close() })
	muxDir := newShortMuxDir(t)
	muxMgr := NewMuxManager(muxDir, "")
	svc := NewService(store, muxMgr, ServiceOptions{})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. Protected workspace with running hexomuxd -> DeleteWorkspace(force: true) terminates daemon + removes socket/pid.
	host, wsA, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: 0,
		Slug:        "del-ws-a",
		Name:        "Delete A",
		Ephemeral:   true,
		Protected:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { muxMgr.StopForTest(wsA.MuxID) })

	wsA, _, _, err = svc.CreateTab(ctx, wsA.ID, CreateTabReq{
		ExpectedRev: wsA.Rev,
		Title:       "shell-a",
		Surface: &SurfaceSpec{
			Kind:     SurfaceTerminal,
			Terminal: &TerminalSpawnSpec{Cwd: t.TempDir(), Argv: []string{"/bin/sh", "-c", "sleep 60"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	pidPathA := filepath.Join(muxDir, wsA.MuxID, "hexomuxd.pid")
	sockPathA := filepath.Join(muxDir, wsA.MuxID, "hexomux.sock")
	pidBytesA, err := os.ReadFile(pidPathA)
	if err != nil {
		t.Fatalf("expected hexomuxd.pid for wsA: %v", err)
	}
	pidA, err := strconv.Atoi(strings.TrimSpace(string(pidBytesA)))
	if err != nil || pidA <= 0 || syscall.Kill(pidA, 0) != nil {
		t.Fatalf("expected alive hexomuxd pid for wsA, got %q", string(pidBytesA))
	}

	host, _, err = svc.DeleteWorkspace(ctx, wsA.ID, DeleteWorkspaceReq{
		ExpectedRev: host.Rev,
		Force:       true,
	})
	if err != nil {
		t.Fatalf("DeleteWorkspace(force=true) wsA: %v", err)
	}
	if syscall.Kill(pidA, 0) == nil {
		t.Fatalf("expected hexomuxd pid %d to be terminated after DeleteWorkspace", pidA)
	}
	if _, err := os.Stat(pidPathA); !os.IsNotExist(err) {
		t.Fatalf("expected hexomuxd.pid removed, got err=%v", err)
	}
	if _, err := os.Stat(sockPathA); !os.IsNotExist(err) {
		t.Fatalf("expected hexomux.sock removed, got err=%v", err)
	}

	// 2. Shared mux_id across workspaces (terminal moved from wsB -> wsC):
	// deleting wsB must preserve wsB.MuxID daemon while wsC still references it,
	// and deleting wsC afterward must terminate it.
	host, wsB, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: host.Rev,
		Slug:        "del-ws-b",
		Name:        "Delete B",
		Ephemeral:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { muxMgr.StopForTest(wsB.MuxID) })

	wsB, tabB, _, err := svc.CreateTab(ctx, wsB.ID, CreateTabReq{
		ExpectedRev: wsB.Rev,
		Title:       "shell-b",
		Surface: &SurfaceSpec{
			Kind:     SurfaceTerminal,
			Terminal: &TerminalSpawnSpec{Cwd: t.TempDir(), Argv: []string{"/bin/sh", "-c", "sleep 60"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sfcB := DFSSurfaces(tabB.Layout)[0]
	resB := wsB.Surfaces[sfcB].ResourceID

	host, wsC, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: host.Rev,
		Slug:        "del-ws-c",
		Name:        "Delete C",
		Ephemeral:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wsC, tabC, _, err := svc.CreateTab(ctx, wsC.ID, CreateTabReq{
		ExpectedRev: wsC.Rev,
		Title:       "target-c",
		Surface: &SurfaceSpec{
			Kind:    SurfaceWebview,
			Webview: &WebviewResource{URL: "/present/doc.html"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, wsC, _, _, err = store.MutateTwoWorkspaces(
		wsB.ID, wsC.ID, wsB.Rev, wsC.Rev,
		OpSpec{OpID: "move-shared-mux", Digest: "d-shared"},
		func(src, dst *WorkspaceDoc) ([]byte, error) {
			sfc := src.Surfaces[sfcB]
			res := src.Resources[resB]
			tb := src.Tabs[tabB.ID]
			if _, derr := DetachSurface(&tb, sfcB); derr != nil {
				return nil, derr
			}
			src.Tabs[tabB.ID] = tb
			delete(src.Surfaces, sfcB)
			delete(src.Resources, resB)

			dst.Resources[resB] = res
			dst.Surfaces[sfcB] = sfc
			tc := dst.Tabs[tabC.ID]
			if ierr := InsertIntoStack(&tc, "", sfcB, -1); ierr != nil {
				return nil, ierr
			}
			dst.Tabs[tabC.ID] = tc
			return nil, nil
		},
	)
	if err != nil {
		t.Fatalf("MutateTwoWorkspaces: %v", err)
	}

	pidBytesB, err := os.ReadFile(filepath.Join(muxDir, wsB.MuxID, "hexomuxd.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pidB, err := strconv.Atoi(strings.TrimSpace(string(pidBytesB)))
	if err != nil || pidB <= 0 || syscall.Kill(pidB, 0) != nil {
		t.Fatalf("expected alive hexomuxd pid for wsB, got %q", string(pidBytesB))
	}

	// Delete wsB: wsC still references wsB.MuxID on its moved terminal resource, so daemon MUST stay alive.
	host, _, err = svc.DeleteWorkspace(ctx, wsB.ID, DeleteWorkspaceReq{
		ExpectedRev: host.Rev,
		Force:       true,
	})
	if err != nil {
		t.Fatalf("DeleteWorkspace wsB: %v", err)
	}
	if syscall.Kill(pidB, 0) != nil {
		t.Fatalf("shared hexomuxd pid %d was killed prematurely while still referenced by wsC", pidB)
	}
	recC, err := svc.ReconcileWorkspace(ctx, wsC.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := recC.Surfaces[sfcB].Terminal; got == nil || got.State != TerminalLive {
		t.Fatalf("moved terminal in wsC should remain live, got %+v", got)
	}

	// Delete wsC: now wsB.MuxID is unreferenced, so daemon MUST terminate cleanly.
	_, _, err = svc.DeleteWorkspace(ctx, wsC.ID, DeleteWorkspaceReq{
		ExpectedRev: host.Rev,
		Force:       true,
	})
	if err != nil {
		t.Fatalf("DeleteWorkspace wsC: %v", err)
	}
	if syscall.Kill(pidB, 0) == nil {
		t.Fatalf("expected shared hexomuxd pid %d to terminate after last referencing workspace wsC deleted", pidB)
	}
}
