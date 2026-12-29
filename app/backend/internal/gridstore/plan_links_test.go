package gridstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSQLiteV1UpgradeBackfillsPlanColumnsAndLinks(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	dsn, err := sqliteDSN(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	rawDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}

	v1DDL := []string{
		`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);`,
		`CREATE TABLE host (id INTEGER PRIMARY KEY CHECK (id = 1), schema_version INTEGER NOT NULL DEFAULT 1, rev INTEGER NOT NULL DEFAULT 0 CHECK (rev >= 0), updated_at TEXT NOT NULL, workspace_order_json TEXT NOT NULL);`,
		`CREATE TABLE workspaces (id TEXT PRIMARY KEY, slug TEXT NOT NULL UNIQUE, name TEXT NOT NULL, mux_id TEXT NOT NULL, schema_version INTEGER NOT NULL DEFAULT 1, rev INTEGER NOT NULL CHECK (rev >= 0), updated_at TEXT NOT NULL, doc_json TEXT NOT NULL);`,
		`CREATE TABLE idempotency (seq INTEGER PRIMARY KEY AUTOINCREMENT, scope TEXT NOT NULL, workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE, op_id TEXT NOT NULL, digest TEXT NOT NULL, rev INTEGER NOT NULL, result_json TEXT NOT NULL, created_at TEXT NOT NULL, UNIQUE (scope, op_id));`,
		`CREATE TABLE closed (workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE, id TEXT NOT NULL, closed_at_ns INTEGER NOT NULL, kind TEXT NOT NULL CHECK (kind IN ('tab', 'surface')), entry_json TEXT NOT NULL, PRIMARY KEY (workspace_id, id));`,
	}
	for _, stmt := range v1DDL {
		if _, err := rawDB.Exec(stmt); err != nil {
			_ = rawDB.Close()
			t.Fatalf("v1 DDL: %v", err)
		}
	}

	wsID := NewWorkspaceID()
	tabID := NewTabID()
	stkID := NewStackID()
	sfcID := NewSurfaceID()
	resID := NewResourceID()
	now := time.Now().UTC()

	wsDoc := WorkspaceDoc{
		SchemaVersion: SchemaVersion1,
		Rev:           2,
		UpdatedAt:     now,
		ID:            wsID,
		Slug:          "v1-ws",
		Name:          "V1 Workspace",
		MuxID:         wsID,
		DefaultCwd:    "/tmp/v1-default",
		PlanProject:   "6b716d6d3be3",
		TabOrder:      []string{tabID},
		Tabs: map[string]Tab{
			tabID: {
				ID:             tabID,
				Title:          "SHL-128",
				PlanIssue:      "SHL-128",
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
			sfcID: {ID: sfcID, Kind: SurfaceTerminal, ResourceID: resID, PlanIssue: "SHL-128"},
		},
		Resources: map[string]Resource{
			resID: {
				ID:   resID,
				Kind: SurfaceTerminal,
				Terminal: &TerminalResource{
					MuxID:      wsID,
					TerminalID: 42,
					Spawn:      &TerminalSpawnSpec{Cwd: "/tmp/wt-128"},
				},
			},
		},
	}
	docBytes, _ := json.Marshal(wsDoc)
	orderBytes, _ := json.Marshal([]string{wsID})
	if _, err := rawDB.Exec(
		`INSERT INTO host (id, schema_version, rev, updated_at, workspace_order_json) VALUES (1, 1, 1, ?, ?)`,
		now.Format(time.RFC3339Nano), string(orderBytes),
	); err != nil {
		_ = rawDB.Close()
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(
		`INSERT INTO workspaces (id, slug, name, mux_id, schema_version, rev, updated_at, doc_json) VALUES (?, ?, ?, ?, 1, 2, ?, ?)`,
		wsID, wsDoc.Slug, wsDoc.Name, wsDoc.MuxID, now.Format(time.RFC3339Nano), string(docBytes),
	); err != nil {
		_ = rawDB.Close()
		t.Fatal(err)
	}
	_ = rawDB.Close()

	store := NewStore(dir)
	t.Cleanup(func() { _ = store.Close() })

	bound, err := store.GetPlanProject("v1-ws")
	if err != nil || bound != "6b716d6d3be3" {
		t.Fatalf("GetPlanProject after v1 upgrade = (%q, %v), want 6b716d6d3be3", bound, err)
	}
	bindings, err := store.ListPlanBindings()
	if err != nil || bindings["v1-ws"] != "6b716d6d3be3" {
		t.Fatalf("ListPlanBindings = %+v, err=%v", bindings, err)
	}
	tabs, err := store.ListPlanIssueTabs("v1-ws")
	if err != nil || len(tabs) != 1 {
		t.Fatalf("ListPlanIssueTabs = %+v, err=%v", tabs, err)
	}
	if tabs[0].IssueKey != "SHL-128" || tabs[0].TabID != tabID || tabs[0].SurfaceID != sfcID || tabs[0].Cwd != "/tmp/wt-128" || tabs[0].TerminalID != 42 {
		t.Fatalf("unexpected backfilled PlanIssueTab: %+v", tabs[0])
	}

	// Reopening is idempotent.
	_ = store.Close()
	store2 := NewStore(dir)
	t.Cleanup(func() { _ = store2.Close() })
	if got, err := store2.GetPlanProject(wsID); err != nil || got != "6b716d6d3be3" {
		t.Fatalf("second open GetPlanProject = (%q, %v)", got, err)
	}
}

func TestPlanLinksCRUDProtectedCascadeAndTwoWorkspaceMove(t *testing.T) {
	store := NewStore(t.TempDir())
	t.Cleanup(func() { _ = store.Close() })
	svc := NewService(store, NewMuxManager(newShortMuxDir(t), ""), ServiceOptions{})
	ctx := context.Background()

	host, wsA, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev:  0,
		Slug:         "alpha",
		Name:         "Alpha",
		DefaultCwd:   "/tmp/alpha-default",
		OperatorRoot: "/tmp/alpha-op",
	})
	if err != nil {
		t.Fatal(err)
	}
	host, wsB, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: host.Rev,
		Slug:        "beta",
		Name:        "Beta",
		DefaultCwd:  "/tmp/beta-default",
	})
	if err != nil {
		t.Fatal(err)
	}
	host, wsOp, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: host.Rev,
		Slug:        "operator-sys",
		Name:        "Operator",
		Protected:   true,
	})
	if err != nil {
		t.Fatal(err)
	}

	allSlugs, err := store.ListWorkspaceSlugs()
	if err != nil || len(allSlugs) != 3 || allSlugs[0] != "alpha" || allSlugs[1] != "beta" || allSlugs[2] != "operator-sys" {
		t.Fatalf("ListWorkspaceSlugs = %v, err=%v", allSlugs, err)
	}
	userSlugs, err := store.ListUserWorkspaceSlugs()
	if err != nil || len(userSlugs) != 2 || userSlugs[0] != "alpha" || userSlugs[1] != "beta" {
		t.Fatalf("ListUserWorkspaceSlugs = %v, err=%v", userSlugs, err)
	}

	if root, err := store.GetOperatorRoot("alpha"); err != nil || root != "/tmp/alpha-op" {
		t.Fatalf("GetOperatorRoot(alpha) = (%q, %v)", root, err)
	}
	if root, err := store.GetOperatorRoot("beta"); err != nil || root != "/tmp/beta-default" {
		t.Fatalf("GetOperatorRoot(beta) fallback = (%q, %v)", root, err)
	}

	// Protected workspace cannot be bound.
	if err := store.SetPlanProject(wsOp.ID, "plan-1"); !errors.Is(err, ErrProtected) {
		t.Fatalf("expected ErrProtected binding _operator, got %v", err)
	}
	if err := store.SetPlanProject("alpha", "bad slug!"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for invalid project slug, got %v", err)
	}
	for _, bad := range []string{"SHL:573761b6c268", ":573761b6c268", "acme:", "acme:../escape", "-acme:573761b6c268"} {
		if err := store.SetPlanProject("alpha", bad); !errors.Is(err, ErrValidation) {
			t.Fatalf("expected ErrValidation for %q, got %v", bad, err)
		}
	}

	// Qualified org_slug:project_slug persists alongside legacy bare slugs.
	if err := store.SetPlanProject("alpha", "acme:a1b2c3d4e5f6"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetPlanProject("beta", "573761b6c268"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetPlanProject("alpha"); err != nil || got != "acme:a1b2c3d4e5f6" {
		t.Fatalf("GetPlanProject qualified = (%q, %v)", got, err)
	}
	if bindings, err := store.ListPlanBindings(); err != nil || len(bindings) != 2 || bindings["alpha"] != "acme:a1b2c3d4e5f6" || bindings["beta"] != "573761b6c268" {
		t.Fatalf("ListPlanBindings qualified+legacy = %+v, err=%v", bindings, err)
	}
	if err := store.ClearPlanProject("beta"); err != nil {
		t.Fatal(err)
	}

	if err := store.SetPlanProject("alpha", "proj-alpha"); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetPlanProject("alpha"); err != nil || got != "proj-alpha" {
		t.Fatalf("GetPlanProject = (%q, %v)", got, err)
	}
	if bindings, err := store.ListPlanBindings(); err != nil || len(bindings) != 1 || bindings["alpha"] != "proj-alpha" {
		t.Fatalf("ListPlanBindings = %+v, err=%v", bindings, err)
	}
	if err := store.ClearPlanProject("alpha"); err != nil {
		t.Fatal(err)
	}
	if bindings, err := store.ListPlanBindings(); err != nil || len(bindings) != 0 {
		t.Fatalf("expected empty bindings after clear, got %+v (err=%v)", bindings, err)
	}

	// Create webview tabs in wsA and wsB to test SetTabPlanIssue / ClearTabPlanIssue / Move.
	wsA, tabA, _, err := svc.CreateTab(ctx, wsA.ID, CreateTabReq{
		ExpectedRev: wsA.Rev + 3, // +1 qualified SetPlanProject, +1 SetPlanProject, +1 ClearPlanProject
		Title:       "Tab A",
		Surface:     &SurfaceSpec{Kind: SurfaceWebview, Webview: &WebviewResource{URL: "https://shll.ai"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	wsB, tabB, _, err := svc.CreateTab(ctx, wsB.ID, CreateTabReq{
		ExpectedRev: wsB.Rev + 2, // +1 bare SetPlanProject, +1 ClearPlanProject
		Title:       "Tab B",
	})
	if err != nil {
		t.Fatal(err)
	}
	sfcA := DFSSurfaces(tabA.Layout)[0]

	if err := store.SetTabPlanIssue("alpha", sfcA, "bad;key"); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected ErrValidation for bad issue key, got %v", err)
	}
	if err := store.SetTabPlanIssue("alpha", sfcA, "SHL-99"); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTabPlanIssue("alpha", tabA.ID, "SHL-99"); err != nil {
		t.Fatal(err)
	}
	tabsA, err := store.ListPlanIssueTabs("alpha")
	if err != nil || len(tabsA) != 1 || tabsA[0].IssueKey != "SHL-99" || tabsA[0].SurfaceID != sfcA {
		t.Fatalf("expected deduplicated tab/surface link, got %+v (err=%v)", tabsA, err)
	}

	// Move sfcA from wsA to wsB via MutateTwoWorkspaces and verify plan_issue_links moves atomically.
	wsARead, _ := store.ReadWorkspace(wsA.ID)
	wsBRead, _ := store.ReadWorkspace(wsB.ID)
	_, _, _, _, err = store.MutateTwoWorkspaces(wsA.ID, wsB.ID, wsARead.Rev, wsBRead.Rev, OpSpec{}, func(src, dst *WorkspaceDoc) ([]byte, error) {
		sfc := src.Surfaces[sfcA]
		res := src.Resources[sfc.ResourceID]
		tSrc := src.Tabs[tabA.ID]
		tSrc.PlanIssue = ""
		if _, derr := DetachSurface(&tSrc, sfcA); derr != nil {
			return nil, derr
		}
		src.Tabs[tabA.ID] = tSrc
		delete(src.Surfaces, sfcA)
		delete(src.Resources, sfc.ResourceID)

		dst.Resources[res.ID] = res
		dst.Surfaces[sfcA] = sfc
		tDst := dst.Tabs[tabB.ID]
		if ierr := InsertIntoStack(&tDst, "", sfcA, -1); ierr != nil {
			return nil, ierr
		}
		dst.Tabs[tabB.ID] = tDst
		return nil, nil
	})
	if err != nil {
		t.Fatalf("MutateTwoWorkspaces: %v", err)
	}
	if remA, _ := store.ListPlanIssueTabs("alpha"); len(remA) != 0 {
		t.Fatalf("expected 0 links in alpha after move, got %+v", remA)
	}
	tabsB, err := store.ListPlanIssueTabs("beta")
	if err != nil || len(tabsB) != 1 || tabsB[0].IssueKey != "SHL-99" || tabsB[0].SurfaceID != sfcA {
		t.Fatalf("expected moved link in beta, got %+v (err=%v)", tabsB, err)
	}

	if err := store.ClearTabPlanIssue("beta", sfcA); err != nil {
		t.Fatal(err)
	}
	if remB, _ := store.ListPlanIssueTabs("beta"); len(remB) != 0 {
		t.Fatalf("expected 0 links after ClearTabPlanIssue, got %+v", remB)
	}

	// Re-stamp and delete workspace -> FK cascades plan_issue_links.
	if err := store.SetTabPlanIssue("beta", tabB.ID, "SHL-100"); err != nil {
		t.Fatal(err)
	}
	hostNow, _ := store.ReadHost()
	if _, _, err := store.DeleteWorkspace(wsB.ID, hostNow.Rev, true, OpSpec{}); err != nil {
		t.Fatal(err)
	}
	db, err := store.ensureOpen()
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM plan_issue_links WHERE workspace_id = ?`, wsB.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("expected FK cascade delete of plan_issue_links, got count=%d", count)
	}
}

func TestServicePlanSnapshotsAndCaptureTailWithHexomuxd(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}

	store := NewStore(t.TempDir())
	t.Cleanup(func() { _ = store.Close() })
	muxDir := newShortMuxDir(t)
	agentDir := t.TempDir()
	muxMgr := NewMuxManager(muxDir, "")
	svc := NewService(store, muxMgr, ServiceOptions{AgentStateDir: agentDir})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	host, ws, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceReq{
		ExpectedRev: 0,
		Slug:        "grid-snap",
		Name:        "Grid Snap",
		Ephemeral:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = host
	t.Cleanup(func() { muxMgr.StopForTest(ws.MuxID) })

	// Offline daemon tail capture degrades gracefully to ("", nil).
	tailOffline, err := svc.CaptureTerminalTail(ctx, ws.MuxID, 1, 20)
	if err != nil || tailOffline != "" {
		t.Fatalf("offline CaptureTerminalTail = (%q, %v), want (\"\", nil)", tailOffline, err)
	}

	cwd := t.TempDir()
	ws, tab, _, err := svc.CreateTab(ctx, ws.ID, CreateTabReq{
		ExpectedRev: ws.Rev,
		Title:       "Worker",
		PlanIssue:   "SHL-128",
		Surface: &SurfaceSpec{
			Kind: SurfaceTerminal,
			Terminal: &TerminalSpawnSpec{
				Cwd:  cwd,
				Argv: []string{"/bin/sh", "-c", "printf 'TAIL_MARKER_1\\nTAIL_MARKER_2\\n'; sleep 30"},
				Cols: 80,
				Rows: 24,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sfcID := DFSSurfaces(tab.Layout)[0]
	termID := ws.Resources[ws.Surfaces[sfcID].ResourceID].Terminal.TerminalID

	if err := WriteAgentState(agentDir, AgentStateSidecar{
		MuxID:      ws.MuxID,
		TerminalID: termID,
		State:      "waiting",
		StateAt:    time.Now().Unix(),
		PID:        4242,
	}); err != nil {
		t.Fatal(err)
	}

	panes, err := svc.SnapshotWorkspacePanes(ctx, "grid-snap")
	if err != nil {
		t.Fatal(err)
	}
	p, ok := panes[sfcID]
	if !ok {
		t.Fatalf("missing surface %s in SnapshotWorkspacePanes: %+v", sfcID, panes)
	}
	if p.Dead || p.AgentState != "waiting" || p.PID != 4242 || p.TerminalID != termID {
		t.Fatalf("unexpected WorkspacePane snapshot: %+v", p)
	}

	cwds, err := svc.SnapshotHostPaneCwds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(cwds) != 1 || cwds[0] == "" {
		t.Fatalf("unexpected SnapshotHostPaneCwds: %v", cwds)
	}

	// Wait briefly for the printf output to hit hexomuxd screen, then capture tail.
	var tail string
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tail, err = svc.CaptureTerminalTail(ctx, ws.MuxID, termID, 20)
		if err == nil && strings.Contains(tail, "TAIL_MARKER_2") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil || !strings.Contains(tail, "TAIL_MARKER_2") {
		t.Fatalf("CaptureTerminalTail = (%q, %v), expected TAIL_MARKER_2", tail, err)
	}
}
