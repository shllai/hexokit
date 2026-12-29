package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"hexokit/internal/buildid"
	"hexokit/internal/gridstore"
	"hexokit/internal/linear"
	"hexokit/internal/prstatus"
	"hexokit/internal/riff"
)

type panicOnTmuxOps struct {
	*mockTmuxOps
	t *testing.T
}

func (p panicOnTmuxOps) ListServers(context.Context) ([]string, error) {
	p.t.Fatal("tmux ListServers must not be called in Grid mode")
	return nil, nil
}
func (p panicOnTmuxOps) ResolveWindowSession(context.Context, string, string) (string, error) {
	p.t.Fatal("tmux ResolveWindowSession must not be called in Grid mode")
	return "", nil
}
func (p panicOnTmuxOps) SelectWindowInSession(string, string, string) error {
	p.t.Fatal("tmux SelectWindowInSession must not be called in Grid mode")
	return nil
}

type gridPlanRig struct {
	router   chi.Router
	srv      *Server
	linear   *fakeLinearAPI
	store    *gridstore.Store
	muxMgr   *gridstore.MuxManager
	svc      *gridstore.Service
	agentDir string
	wsID     string
	wsSlug   string
	protID   string
	protSlug string
	repoRoot string
	logs     *syncBuffer
}

func newGridPlanRig(t *testing.T) *gridPlanRig {
	t.Helper()
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}
	t.Cleanup(buildid.OverrideForTest(buildid.ChannelGrid))
	t.Setenv("RK_CONFIG_DIR", t.TempDir())
	t.Setenv("TMUX", "")

	store := gridstore.NewStore(t.TempDir())
	t.Cleanup(func() { _ = store.Close() })

	muxDir, err := os.MkdirTemp("", "api-gp-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(muxDir) })
	muxMgr := gridstore.NewMuxManager(muxDir, "")
	agentDir := t.TempDir()
	svc := gridstore.NewService(store, muxMgr, gridstore.ServiceOptions{AgentStateDir: agentDir})

	repoRoot := t.TempDir()
	wsID := gridstore.NewWorkspaceID()
	t.Cleanup(func() { muxMgr.StopForTest(wsID) })
	host, _, _, err := svc.CreateWorkspace(context.Background(), gridstore.CreateWorkspaceReq{
		ExpectedRev:  0,
		Slug:         "ws.grid",
		Name:         "Grid Workspace",
		DefaultCwd:   repoRoot,
		OperatorRoot: repoRoot,
		Ephemeral:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Read back created ID (CreateWorkspace generates wsID).
	wsID, err = store.ResolveWorkspaceID("ws.grid")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { muxMgr.StopForTest(wsID) })

	_, protDoc, _, err := svc.CreateWorkspace(context.Background(), gridstore.CreateWorkspaceReq{
		ExpectedRev: host.Rev,
		Slug:        "operator-sys",
		Name:        "Operator System",
		Protected:   true,
		Ephemeral:   true,
	})
	if err != nil {
		t.Fatal(err)
	}

	fl := newFakeLinearAPI()
	gql := httptest.NewServer(fl)
	t.Cleanup(gql.Close)

	logs := &syncBuffer{}
	ops := panicOnTmuxOps{mockTmuxOps: &mockTmuxOps{}, t: t}
	router, srv := NewTestRouterWithRiffAndServer(
		slog.New(slog.NewTextHandler(logs, nil)),
		&mockSessionFetcher{},
		ops,
		&planSpawner{},
		"test-host",
	)
	srv.SetGridService(svc)
	cronDir := t.TempDir()
	srv.cronDirFn = func() (string, error) { return cronDir, nil }
	srv.hostWakePathFn = func() (string, error) { return filepath.Join(cronDir, "host.wake"), nil }
	srv.plans.cronTicker = func() bool { return true }
	srv.hop = planHop{}
	srv.SetPlanLinear(func() (PlanLinear, error) {
		return linear.NewClient(planKey, linear.WithEndpoint(gql.URL))
	})
	srv.plans.prs = prstatus.NewCollector(time.Hour)
	srv.plans.spawnGrid = func(ctx context.Context, opts riff.GridOptions) (riff.GridResult, error) {
		opts.ResolveArgvFn = func(_ context.Context, pane riff.PaneSpec, _ string, _ string) ([]string, error) {
			return []string{"/bin/sh", "-c", "printf 'CHART_PACKET_OK\\n'; sleep 30"}, nil
		}
		return riff.SpawnGrid(ctx, opts)
	}

	return &gridPlanRig{
		router:   router,
		srv:      srv,
		linear:   fl,
		store:    store,
		muxMgr:   muxMgr,
		svc:      svc,
		agentDir: agentDir,
		wsID:     wsID,
		wsSlug:   "ws.grid",
		protID:   protDoc.ID,
		protSlug: protDoc.Slug,
		repoRoot: repoRoot,
		logs:     logs,
	}
}

func doPlanReq(t *testing.T, router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestGridPlansBindListDetailStuckTailAndChartDedupe(t *testing.T) {
	rig := newGridPlanRig(t)
	ctx := context.Background()

	// 1. Bind refuses protected workspace with 403 and unknown workspace with 404.
	protRec := doPlanReq(t, rig.router, http.MethodPost, "/api/plans/"+planSlug+"/bind", `{"server":"`+rig.protSlug+`"}`)
	if protRec.Code != http.StatusForbidden {
		t.Fatalf("protected bind status = %d, want 403: %s", protRec.Code, protRec.Body.String())
	}
	missRec := doPlanReq(t, rig.router, http.MethodPost, "/api/plans/"+planSlug+"/bind", `{"server":"missing-ws"}`)
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("missing bind status = %d, want 404: %s", missRec.Code, missRec.Body.String())
	}

	// 2. Bind regular dotted-slug Grid workspace.
	bindRec := doPlanReq(t, rig.router, http.MethodPost, "/api/plans/"+planSlug+"/bind", `{"server":"`+rig.wsSlug+`"}`)
	if bindRec.Code != http.StatusOK {
		t.Fatalf("bind status = %d, want 200: %s", bindRec.Code, bindRec.Body.String())
	}
	if got, err := rig.store.GetPlanProject(rig.wsSlug); err != nil || got != planSlug {
		t.Fatalf("state.db plan_project_slug = (%q, %v), want %q", got, err, planSlug)
	}

	// 3. GET /api/plans lists the Grid-bound plan.
	listRec := doPlanReq(t, rig.router, http.MethodGet, "/api/plans", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", listRec.Code, listRec.Body.String())
	}
	var listBody struct {
		Configured bool `json:"configured"`
		Plans      []struct {
			SlugID     string   `json:"slug_id"`
			Workspaces []string `json:"workspaces"`
		} `json:"plans"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listBody); err != nil {
		t.Fatal(err)
	}
	if !listBody.Configured || len(listBody.Plans) != 1 || listBody.Plans[0].SlugID != planSlug ||
		len(listBody.Plans[0].Workspaces) != 1 || listBody.Plans[0].Workspaces[0] != rig.wsSlug {
		t.Fatalf("unexpected GET /api/plans response: %+v", listBody)
	}

	// 4. Create a live stuck_agent Grid terminal linked to SHL-2 on hexomuxd.
	rig.linear.setState("SHL-2", "Needs Input")
	rig.srv.planCache().InvalidateGraph(planSlug)
	wsDoc, err := rig.store.ReadWorkspace(rig.wsID)
	if err != nil {
		t.Fatal(err)
	}
	wsDoc, stuckTab, _, err := rig.svc.CreateTab(ctx, rig.wsID, gridstore.CreateTabReq{
		ExpectedRev: wsDoc.Rev,
		Title:       "stuck-worker",
		PlanIssue:   "SHL-2",
		Surface: &gridstore.SurfaceSpec{
			Kind: gridstore.SurfaceTerminal,
			Terminal: &gridstore.TerminalSpawnSpec{
				Cwd:  rig.repoRoot,
				Argv: []string{"/bin/sh", "-c", "printf 'STUCK_GRID_LINE\\n'; sleep 30"},
				Cols: 80,
				Rows: 24,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	stuckSfcID := gridstore.DFSSurfaces(stuckTab.Layout)[0]
	stuckTermID := wsDoc.Resources[wsDoc.Surfaces[stuckSfcID].ResourceID].Terminal.TerminalID
	if err := gridstore.WriteAgentState(rig.agentDir, gridstore.AgentStateSidecar{
		MuxID:      wsDoc.MuxID,
		TerminalID: stuckTermID,
		State:      "waiting",
		StateAt:    time.Now().Add(-5 * time.Minute).Unix(),
		PID:        1234,
	}); err != nil {
		t.Fatal(err)
	}

	// Wait until hexomuxd terminal prints STUCK_GRID_LINE, then verify GET /api/plans/{id}.
	var detailBody struct {
		Workspaces []string `json:"workspaces"`
		Issues     []struct {
			Identifier string        `json:"identifier"`
			Tabs       []planTabView `json:"tabs"`
		} `json:"issues"`
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		detRec := doPlanReq(t, rig.router, http.MethodGet, "/api/plans/"+planSlug, "")
		if detRec.Code != http.StatusOK {
			t.Fatalf("GET /api/plans/{id} status = %d: %s", detRec.Code, detRec.Body.String())
		}
		if err := json.Unmarshal(detRec.Body.Bytes(), &detailBody); err != nil {
			t.Fatal(err)
		}
		foundTail := false
		for _, iss := range detailBody.Issues {
			if iss.Identifier == "SHL-2" && len(iss.Tabs) == 1 && strings.Contains(iss.Tabs[0].PaneTail, "STUCK_GRID_LINE") {
				foundTail = true
				tab := iss.Tabs[0]
				if tab.Workspace != rig.wsSlug || tab.TabID != stuckTab.ID || tab.SurfaceID != stuckSfcID ||
					tab.URL != "/workspace/"+rig.wsSlug+"/"+stuckTab.ID+"#"+stuckSfcID ||
					tab.AgentState != "waiting" || tab.IdleDuration == "" {
					t.Fatalf("unexpected Grid planTabView: %+v", tab)
				}
			}
		}
		if foundTail {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	var shl2Tail string
	for _, iss := range detailBody.Issues {
		if iss.Identifier == "SHL-2" && len(iss.Tabs) > 0 {
			shl2Tail = iss.Tabs[0].PaneTail
		}
	}
	if !strings.Contains(shl2Tail, "STUCK_GRID_LINE") {
		t.Fatalf("expected STUCK_GRID_LINE in pane_tail, got %q", shl2Tail)
	}

	// 5. POST /api/plans/{id}/issues/SHL-1/chart spawns checkout Grid tab, and second call dedupes.
	chartRec1 := doPlanReq(t, rig.router, http.MethodPost, "/api/plans/"+planSlug+"/issues/SHL-1/chart", `{"workspace":"`+rig.wsSlug+`"}`)
	if chartRec1.Code != http.StatusOK {
		t.Fatalf("chart #1 status = %d: %s", chartRec1.Code, chartRec1.Body.String())
	}
	var c1 planChartResponse
	if err := json.Unmarshal(chartRec1.Body.Bytes(), &c1); err != nil {
		t.Fatal(err)
	}
	urlRe := regexp.MustCompile(`^/workspace/ws\.grid/tab_[0-9A-Z]{26}#sfc_[0-9A-Z]{26}$`)
	if !c1.Created || c1.Workspace != rig.wsSlug || c1.TabID == "" || c1.SurfaceID == "" || !urlRe.MatchString(c1.URL) {
		t.Fatalf("unexpected chart #1 response: %+v", c1)
	}

	chartRec2 := doPlanReq(t, rig.router, http.MethodPost, "/api/plans/"+planSlug+"/issues/SHL-1/chart", `{}`)
	if chartRec2.Code != http.StatusOK {
		t.Fatalf("chart #2 status = %d: %s", chartRec2.Code, chartRec2.Body.String())
	}
	var c2 planChartResponse
	if err := json.Unmarshal(chartRec2.Body.Bytes(), &c2); err != nil {
		t.Fatal(err)
	}
	if c2.Created || c2.TabID != c1.TabID || c2.SurfaceID != c1.SurfaceID || c2.URL != c1.URL {
		t.Fatalf("expected chart #2 to focus existing Grid tab without spawning: c1=%+v c2=%+v", c1, c2)
	}
}

func TestGridPlanWatcherEmitsEventsAndOfflineTailDegradesGracefully(t *testing.T) {
	rig := newGridPlanRig(t)
	ctx := context.Background()

	if err := rig.store.SetPlanProject(rig.wsSlug, planSlug); err != nil {
		t.Fatal(err)
	}

	// Create a terminal tab WITHOUT running hexomuxd (or stop hexomuxd) to verify offline tail degradation.
	wsDoc, err := rig.store.ReadWorkspace(rig.wsID)
	if err != nil {
		t.Fatal(err)
	}
	wsDoc, stuckTab, _, err := rig.svc.CreateTab(ctx, rig.wsID, gridstore.CreateTabReq{
		ExpectedRev: wsDoc.Rev,
		Title:       "offline-worker",
		PlanIssue:   "SHL-2",
		Surface: &gridstore.SurfaceSpec{
			Kind: gridstore.SurfaceTerminal,
			Terminal: &gridstore.TerminalSpawnSpec{
				Cwd:  rig.repoRoot,
				Argv: []string{"/bin/sh", "-c", "sleep 30"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rig.muxMgr.StopForTest(wsDoc.MuxID)
	rig.linear.setState("SHL-2", "Needs Input")

	// Offline hexomuxd degrades silently to empty pane_tail and HTTP 200.
	detRec := doPlanReq(t, rig.router, http.MethodGet, "/api/plans/"+planSlug, "")
	if detRec.Code != http.StatusOK {
		t.Fatalf("GET /api/plans/{id} with offline hexomuxd status = %d: %s", detRec.Code, detRec.Body.String())
	}

	// Watcher pass detects Grid tabs & links without tmux and pushes plans frames to /ws/state.
	rig.srv.initSSEHub()
	httpSrv := httptest.NewServer(rig.router)
	t.Cleanup(httpSrv.Close)
	dialCtx, dialCancel := context.WithTimeout(ctx, 5*time.Second)
	defer dialCancel()
	wsConn, _, err := websocket.DefaultDialer.DialContext(dialCtx, "ws"+strings.TrimPrefix(httpSrv.URL, "http")+"/ws/state", nil)
	if err != nil {
		t.Fatalf("dial /ws/state: %v", err)
	}
	t.Cleanup(func() { _ = wsConn.Close() })
	for _, msg := range []clientMsg{{Op: opHello, Conn: "grid-plans-ws"}, {Op: opPing}} {
		if err := wsConn.WriteJSON(msg); err != nil {
			t.Fatal(err)
		}
	}
	_ = wsConn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var m map[string]json.RawMessage
		if err := wsConn.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		if rawStr(m, "op") == "pong" {
			break
		}
	}
	_ = wsConn.SetReadDeadline(time.Time{})

	events := make(chan plansFrame, 8)
	go func() {
		for {
			var m map[string]json.RawMessage
			if err := wsConn.ReadJSON(&m); err != nil {
				return
			}
			var f plansFrame
			if rawStr(m, "type") == "plans" && json.Unmarshal(m["data"], &f) == nil {
				events <- f
			}
		}
	}()

	w := newPlanWatcher(rig.srv)
	w.pass(ctx)
	select {
	case f := <-events:
		if len(f.Projects) == 0 || f.Projects[0] != planSlug {
			t.Fatalf("unexpected plans frame on initial pass: %+v", f)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for initial Grid plans event")
	}

	// Second pass with no changes -> no new broadcast.
	w.pass(ctx)
	select {
	case f := <-events:
		t.Fatalf("unexpected plans event on unchanged pass: %+v", f)
	case <-time.After(100 * time.Millisecond):
	}

	// Mutating Grid tab issue link triggers watcher broadcast.
	if err := rig.store.SetTabPlanIssue(rig.wsSlug, stuckTab.ID, "SHL-1"); err != nil {
		t.Fatal(err)
	}
	w.pass(ctx)
	select {
	case f := <-events:
		if len(f.Projects) == 0 || f.Projects[0] != planSlug {
			t.Fatalf("unexpected plans frame after link update: %+v", f)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for post-link-change Grid plans event")
	}
}

type snapshotOnlyPRSource struct {
	snapshot map[string]prstatus.PRStatus
}

func (s snapshotOnlyPRSource) Snapshot() map[string]prstatus.PRStatus { return s.snapshot }
func (s snapshotOnlyPRSource) FindByIssueKey(string) (prstatus.PRStatus, bool) {
	return prstatus.PRStatus{}, false
}

func initGridTestRepoWithWorktree(t *testing.T) (mainRepo, linkedWT string) {
	t.Helper()
	base := t.TempDir()
	mainRepo = filepath.Join(base, "repo")
	linkedWT = filepath.Join(base, "repo.worktrees", "feat-grid-pr")
	if err := os.MkdirAll(mainRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run(mainRepo, "init", "-q")
	run(mainRepo, "config", "user.email", "test@example.com")
	run(mainRepo, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(mainRepo, "README.md"), []byte("hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run(mainRepo, "add", "README.md")
	run(mainRepo, "commit", "-q", "-m", "init")
	run(mainRepo, "worktree", "add", "-b", "feat/grid-pr", linkedWT)
	return mainRepo, linkedWT
}

func writeFabStatusWithPR(t *testing.T, root, changeName, prURL string) {
	t.Helper()
	changeDir := filepath.Join(root, "fab", "changes", changeName)
	if err := os.MkdirAll(changeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(changeDir, ".status.yaml")
	content := "progress:\n  intake: done\n  apply: active\nprs:\n  - " + prURL + "\n"
	if err := os.WriteFile(statusPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(root, ".fab-status.yaml")
	relTarget := filepath.Join("fab", "changes", changeName, ".status.yaml")
	if err := os.Symlink(relTarget, linkPath); err != nil {
		t.Fatal(err)
	}
}

func TestGridPlansLinkedWorktreePRResolutionAndCheckoutExclusion(t *testing.T) {
	rig := newGridPlanRig(t)
	ctx := context.Background()

	if err := rig.store.SetPlanProject(rig.wsSlug, planSlug); err != nil {
		t.Fatal(err)
	}

	mainRepo, linkedWT := initGridTestRepoWithWorktree(t)
	linkedPR := "https://github.com/shllai/hexokit/pull/991"
	mainPR := "https://github.com/shllai/hexokit/pull/992"
	writeFabStatusWithPR(t, linkedWT, "261229-grid-wt", linkedPR)
	writeFabStatusWithPR(t, mainRepo, "261229-main-co", mainPR)

	// Snapshot carries live PR overlay; FindByIssueKey deliberately returns false
	// so only linked-worktree gridCwd derivation can resolve SHL-2's PR.
	rig.srv.plans.prs = snapshotOnlyPRSource{
		snapshot: map[string]prstatus.PRStatus{
			linkedPR: {
				Number:         991,
				URL:            linkedPR,
				State:          "OPEN",
				Checks:         "pass",
				ReviewDecision: "approved",
			},
			mainPR: {
				Number:         992,
				URL:            mainPR,
				State:          "OPEN",
				Checks:         "pass",
				ReviewDecision: "approved",
			},
		},
	}

	// SHL-2 (build): live Grid tab inside linked worktree subdirectory (verifies FindGitRoot + IsLinkedWorktree).
	wtSubdir := filepath.Join(linkedWT, "sub")
	if err := os.MkdirAll(wtSubdir, 0o755); err != nil {
		t.Fatal(err)
	}
	wsDoc, err := rig.store.ReadWorkspace(rig.wsID)
	if err != nil {
		t.Fatal(err)
	}
	wsDoc, _, _, err = rig.svc.CreateTab(ctx, rig.wsID, gridstore.CreateTabReq{
		ExpectedRev: wsDoc.Rev,
		Title:       "build-wt",
		PlanIssue:   "SHL-2",
		Surface: &gridstore.SurfaceSpec{
			Kind: gridstore.SurfaceTerminal,
			Terminal: &gridstore.TerminalSpawnSpec{
				Cwd:  wtSubdir,
				Argv: []string{"/bin/sh", "-c", "sleep 30"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// SHL-3 (build): live Grid tab in main checkout (non-worktree) must NOT inherit mainPR.
	_, _, _, err = rig.svc.CreateTab(ctx, rig.wsID, gridstore.CreateTabReq{
		ExpectedRev: wsDoc.Rev,
		Title:       "checkout-tab",
		PlanIssue:   "SHL-3",
		Surface: &gridstore.SurfaceSpec{
			Kind: gridstore.SurfaceTerminal,
			Terminal: &gridstore.TerminalSpawnSpec{
				Cwd:  mainRepo,
				Argv: []string{"/bin/sh", "-c", "sleep 30"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Ensure offline hexomuxd is fine — spawn cwd still lives on the resource/tab.
	rig.muxMgr.StopForTest(wsDoc.MuxID)

	detRec := doPlanReq(t, rig.router, http.MethodGet, "/api/plans/"+planSlug, "")
	if detRec.Code != http.StatusOK {
		t.Fatalf("GET /api/plans/{id} status = %d: %s", detRec.Code, detRec.Body.String())
	}
	var detail struct {
		Issues []struct {
			Identifier string      `json:"identifier"`
			PR         *planPRView `json:"pr"`
		} `json:"issues"`
	}
	if err := json.Unmarshal(detRec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}

	byID := make(map[string]*planPRView, len(detail.Issues))
	for _, iss := range detail.Issues {
		byID[iss.Identifier] = iss.PR
	}
	shl2PR := byID["SHL-2"]
	if shl2PR == nil || shl2PR.Number != 991 || shl2PR.URL != linkedPR || shl2PR.Checks != "pass" || shl2PR.Review != "approved" {
		t.Fatalf("expected SHL-2 linked-worktree PR #991 with snapshot overlay, got %+v", shl2PR)
	}
	if shl3PR := byID["SHL-3"]; shl3PR != nil {
		t.Fatalf("expected non-worktree checkout tab SHL-3 to have nil PR, got %+v", shl3PR)
	}
}

func TestGridPlanMultiAccountQualifiedBinding(t *testing.T) {
	rig := newGridPlanRig(t)
	mock := newMultiOrgMockLinear()
	gqlSrv := httptest.NewServer(http.HandlerFunc(mock.ServeGraphQL))
	t.Cleanup(gqlSrv.Close)

	accStore := linear.NewAccountStore(filepath.Join(t.TempDir(), "linear-accounts.json"))
	if _, err := accStore.UpsertAccount(linear.AccountEntry{
		OrgID:    "org-acm-1",
		OrgSlug:  "acme",
		OrgName:  "Acme Corp",
		AuthKind: linear.AccountAuthKindAPIKey,
		APIKey:   "lin_api_acme_secret_222",
	}); err != nil {
		t.Fatal(err)
	}
	rig.srv.SetLinearAccountStore(accStore)
	rig.srv.SetLinearEndpoints(gqlSrv.URL, "", "")

	bindRec := doPlanReq(t, rig.router, http.MethodPost, "/api/plans/acme:a1b2c3d4e5f6/bind", `{"server":"`+rig.wsSlug+`"}`)
	if bindRec.Code != http.StatusOK {
		t.Fatalf("grid bind status = %d: %s", bindRec.Code, bindRec.Body.String())
	}
	bound, err := rig.store.GetPlanProject(rig.wsSlug)
	if err != nil || bound != "acme:a1b2c3d4e5f6" {
		t.Fatalf("expected qualified binding acme:a1b2c3d4e5f6 in state.db, got (%q, %v)", bound, err)
	}

	listRec := doPlanReq(t, rig.router, http.MethodGet, "/api/plans", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("grid GET /api/plans = %d: %s", listRec.Code, listRec.Body.String())
	}
	var list struct {
		Configured bool `json:"configured"`
		Plans      []struct {
			SlugID     string   `json:"slug_id"`
			OrgSlug    string   `json:"org_slug"`
			OrgName    string   `json:"org_name"`
			Workspaces []string `json:"workspaces"`
		} `json:"plans"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if !list.Configured || len(list.Plans) != 1 || list.Plans[0].SlugID != "a1b2c3d4e5f6" || list.Plans[0].OrgSlug != "acme" || list.Plans[0].OrgName != "Acme Corp" {
		t.Fatalf("unexpected grid multi-account plan list: %+v", list)
	}
}
