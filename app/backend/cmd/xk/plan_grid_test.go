package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"hexokit/internal/autopilot"
	"hexokit/internal/buildid"
	"hexokit/internal/fabconfig"
	"hexokit/internal/gridstore"
	"hexokit/internal/linear"
	"hexokit/internal/planmachine"
	"hexokit/internal/riff"
)

func setupPlanGridTestStore(t *testing.T) (*gridstore.Store, *gridstore.MuxManager, string, string) {
	t.Helper()
	t.Cleanup(buildid.OverrideForTest(buildid.ChannelGrid))

	store := gridstore.NewStore(t.TempDir())
	t.Cleanup(func() { _ = store.Close() })
	muxDir, err := os.MkdirTemp("", "xk-pg-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(muxDir) })
	muxMgr := gridstore.NewMuxManager(muxDir, "")

	wsID := gridstore.NewWorkspaceID()
	t.Cleanup(func() { muxMgr.StopForTest(wsID) })
	host, _, _, err := store.CreateWorkspace(gridstore.WorkspaceDoc{
		SchemaVersion: gridstore.SchemaVersion1,
		Rev:           1,
		UpdatedAt:     time.Now().UTC(),
		ID:            wsID,
		Slug:          "hexokit",
		Name:          "HexoKit",
		MuxID:         wsID,
		OperatorRoot:  t.TempDir(),
		Ephemeral:     true,
		TabOrder:      []string{},
		Tabs:          map[string]gridstore.Tab{},
		Surfaces:      map[string]gridstore.Surface{},
		Resources:     map[string]gridstore.Resource{},
	}, 0, gridstore.OpSpec{})
	if err != nil {
		t.Fatal(err)
	}

	protID := gridstore.NewWorkspaceID()
	_, _, _, err = store.CreateWorkspace(gridstore.WorkspaceDoc{
		SchemaVersion: gridstore.SchemaVersion1,
		Rev:           1,
		UpdatedAt:     time.Now().UTC(),
		ID:            protID,
		Slug:          "operator-sys",
		Name:          "Operator",
		MuxID:         protID,
		Protected:     true,
		TabOrder:      []string{},
		Tabs:          map[string]gridstore.Tab{},
		Surfaces:      map[string]gridstore.Surface{},
		Resources:     map[string]gridstore.Resource{},
	}, host.Rev, gridstore.OpSpec{})
	if err != nil {
		t.Fatal(err)
	}

	origStoreFn := planGridStoreFn
	origMuxFn := planGridMuxManagerFn
	origOriginFn := planGridOriginFn
	t.Cleanup(func() {
		planGridStoreFn = origStoreFn
		planGridMuxManagerFn = origMuxFn
		planGridOriginFn = origOriginFn
	})
	planGridStoreFn = func() (*gridstore.Store, error) {
		return gridstore.NewStore(store.Dir()), nil
	}
	planGridMuxManagerFn = func() *gridstore.MuxManager { return muxMgr }
	planGridOriginFn = func(context.Context) string { return "https://hk.example.test" }

	return store, muxMgr, wsID, protID
}

func TestChannelGridPlanBindShowListUnbindAndChartURL(t *testing.T) {
	t.Setenv(linear.EnvAPIKey, "lin_api_test_grid_12345")
	store, _, _, _ := setupPlanGridTestStore(t)

	setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		q, _ := body["query"].(string)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "bySlug:"):
			_, _ = w.Write([]byte(`{"data":{"bySlug":{"nodes":[{"id":"p1","slugId":"6b716d6d3be3","name":"Pure HexoMux","description":"","content":"## Policy\n* **authority:** build\n","state":"started","url":"https://linear.app/shl/project/p1","updatedAt":"2026-12-25T20:00:00Z","teams":{"nodes":[{"id":"t1","key":"SHL","name":"Shll"}]}}]}}}`))
		case strings.Contains(q, "issues(filter:"):
			_, _ = w.Write([]byte(`{"data":{"issues":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}`))
		case strings.Contains(q, "projects("):
			_, _ = w.Write([]byte(`{"data":{"projects":{"pageInfo":{"hasNextPage":false,"endCursor":""},"nodes":[{"id":"p1","slugId":"6b716d6d3be3","name":"Pure HexoMux","state":"started","url":"https://linear.app/shl/project/p1"}]}}}`))
		case strings.Contains(q, "projectUpdate"):
			_, _ = w.Write([]byte(`{"data":{"projectUpdate":{"success":true}}}`))
		case strings.Contains(q, "workflowStates"):
			_, _ = w.Write([]byte(`{"data":{"team":{"id":"t1","key":"SHL","states":{"nodes":[{"id":"s1","name":"Ready","type":"unstarted"}]},"labels":{"nodes":[]}}}}`))
		default:
			_, _ = w.Write([]byte(`{"data":{}}`))
		}
	})
	// Ensure tmux seams fail if ever called on ChannelGrid.
	planGetBindingFn = func(context.Context, string) (string, error) {
		t.Fatal("tmux planGetBindingFn must not be called in Grid mode")
		return "", nil
	}
	planSetBindingFn = func(context.Context, string, string) error {
		t.Fatal("tmux planSetBindingFn must not be called in Grid mode")
		return nil
	}
	planClearBindingFn = func(context.Context, string) error {
		t.Fatal("tmux planClearBindingFn must not be called in Grid mode")
		return nil
	}
	planListServersFn = func(context.Context) ([]string, error) {
		t.Fatal("tmux planListServersFn must not be called in Grid mode")
		return nil, nil
	}

	// Protected workspace cannot be bound.
	if _, err := runPlanCLI(t, "", "bind", "6b716d6d3be3", "--workspace", "operator-sys"); err == nil || !strings.Contains(err.Error(), "protected") {
		t.Fatalf("expected protected workspace refusal, got %v", err)
	}

	// Bind single user workspace without --workspace flag.
	out, err := runPlanCLI(t, "", "bind", "6b716d6d3be3", "--json")
	if err != nil {
		t.Fatalf("xk-grid plan bind failed: %v (%s)", err, out)
	}
	var bindEnv struct {
		OK     bool           `json:"ok"`
		Result map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &bindEnv); err != nil {
		t.Fatal(err)
	}
	if !bindEnv.OK || bindEnv.Result["store"] != "grid_sqlite" || bindEnv.Result["workspace"] != "hexokit" {
		t.Fatalf("unexpected Grid bind receipt: %+v", bindEnv)
	}
	if got, gerr := store.GetPlanProject("hexokit"); gerr != nil || got != "6b716d6d3be3" {
		t.Fatalf("state.db binding = (%q, %v), want 6b716d6d3be3", got, gerr)
	}

	// List shows bound Grid workspace.
	listOut, err := runPlanCLI(t, "", "list", "--json")
	if err != nil {
		t.Fatalf("xk-grid plan list failed: %v (%s)", err, listOut)
	}
	if !strings.Contains(listOut, `"hexokit"`) {
		t.Fatalf("expected hexokit in plan list output, got %s", listOut)
	}

	// Show resolves bound plan from state.db with no argument.
	showOut, err := runPlanCLI(t, "", "show", "--json")
	if err != nil {
		t.Fatalf("xk-grid plan show failed: %v (%s)", err, showOut)
	}
	if !strings.Contains(showOut, `"6b716d6d3be3"`) {
		t.Fatalf("expected project slug in plan show output, got %s", showOut)
	}

	// Cron operator loop helpers resolve Grid workspaces and bindings from state.db.
	wsSlugs, err := listGridWorkspacesForOperatorLoop(context.Background())
	if err != nil || len(wsSlugs) != 1 || wsSlugs[0] != "hexokit" {
		t.Fatalf("listGridWorkspacesForOperatorLoop = (%v, %v), want [hexokit]", wsSlugs, err)
	}
	projSlug, err := getGridWorkspacePlanProject(context.Background(), "hexokit")
	if err != nil || projSlug != "6b716d6d3be3" {
		t.Fatalf("getGridWorkspacePlanProject = (%q, %v)", projSlug, err)
	}

	// Chart emits canonical /workspace/{ws}/{tab_id}#{sfc_id} URL.
	tabID := gridstore.NewTabID()
	sfcID := gridstore.NewSurfaceID()
	useDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), `"workspace":"hexokit"`) {
			t.Errorf("expected workspace in chart body, got %s", raw)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"server":     "hexokit",
			"workspace":  "hexokit",
			"window_id":  tabID,
			"tab_id":     tabID,
			"surface_id": sfcID,
			"created":    true,
		})
	})
	chartOut, err := runPlanCLI(t, "", "chart", "SHL-105")
	if err != nil {
		t.Fatalf("xk-grid plan chart failed: %v (%s)", err, chartOut)
	}
	if !strings.Contains(chartOut, "/workspace/hexokit/"+tabID+"#"+sfcID) {
		t.Fatalf("expected canonical Grid URL in chart output, got %q", chartOut)
	}

	// Unbind clears state.db cleanly.
	unbindOut, err := runPlanCLI(t, "", "unbind", "--json")
	if err != nil {
		t.Fatalf("xk-grid plan unbind failed: %v (%s)", err, unbindOut)
	}
	if got, gerr := store.GetPlanProject("hexokit"); gerr != nil || got != "" {
		t.Fatalf("expected empty plan binding after unbind, got (%q, %v)", got, gerr)
	}
}

type fakeGridLinearClient struct {
	mu       sync.Mutex
	graph    *linear.PlanGraph
	schema   linear.TeamSchema
	comments []string
}

func (f *fakeGridLinearClient) GetProjectGraph(context.Context, string) (*linear.PlanGraph, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.graph, nil
}

func (f *fakeGridLinearClient) GetTeamSchema(context.Context, string) (linear.TeamSchema, error) {
	return f.schema, nil
}

func (f *fakeGridLinearClient) GetIssue(_ context.Context, keyOrID string) (linear.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, iss := range f.graph.Issues {
		if iss.Identifier == keyOrID || iss.ID == keyOrID {
			return iss, nil
		}
	}
	return linear.Issue{}, errors.New("issue not found")
}

func (f *fakeGridLinearClient) UpdateIssueState(_ context.Context, issueID, stateID string) (linear.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.graph.Issues {
		if f.graph.Issues[i].ID == issueID {
			for _, st := range f.schema.States {
				if st.ID == stateID {
					f.graph.Issues[i].StateName = st.Name
					f.graph.Issues[i].CanonicalState = st.Name
					break
				}
			}
			return f.graph.Issues[i], nil
		}
	}
	return linear.Issue{}, errors.New("issue not found")
}

func (f *fakeGridLinearClient) CreateComment(_ context.Context, _ string, body string) (linear.Comment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.comments = append(f.comments, body)
	return linear.Comment{ID: "c1", Body: body}, nil
}

func (f *fakeGridLinearClient) UpdateProjectStatus(context.Context, string, linear.ProjectStatusType) error {
	return nil
}

type fakeWtRunner struct {
	wtPath string
	branch string
}

func (r fakeWtRunner) Run(ctx context.Context, dir string, argv ...string) (string, error) {
	if len(argv) >= 2 && argv[0] == "wt" && argv[1] == "create" {
		b, _ := json.Marshal(map[string]any{
			"ok": true,
			"result": map[string]any{
				"path":     r.wtPath,
				"branch":   r.branch,
				"base_sha": "deadbeef",
			},
		})
		return string(b), nil
	}
	return autopilot.ExecRunner{}.Run(ctx, dir, argv...)
}

func TestChannelGridPlanTickDispatchesIntoHexomuxdAndStampsCanonicalURL(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}
	store, muxMgr, wsID, _ := setupPlanGridTestStore(t)

	repoRoot := initTestGitRepo(t)
	if err := os.MkdirAll(filepath.Join(repoRoot, "fab"), 0o755); err != nil {
		t.Fatal(err)
	}
	wtDir := initTestGitRepo(t)
	if err := os.MkdirAll(filepath.Join(wtDir, "fab"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.SetPlanProject("hexokit", "6b716d6d3be3"); err != nil {
		t.Fatal(err)
	}
	// Point operator_root to our fab test repo so ResolveRepo resolves without hop config.
	wsDoc, err := store.ReadWorkspace(wsID)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, err = store.MutateWorkspace(wsID, wsDoc.Rev, gridstore.OpSpec{}, func(d *gridstore.WorkspaceDoc) ([]byte, error) {
		d.OperatorRoot = repoRoot
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	fl := &fakeGridLinearClient{
		graph: &linear.PlanGraph{
			Project: linear.Project{
				ID:     "p1",
				SlugID: "6b716d6d3be3",
				Name:   "Pure HexoMux",
				Policy: linear.DefaultPolicy(),
			},
			Issues: []linear.Issue{
				{
					ID:             "iss-40",
					Identifier:     "SHL-40",
					Title:          "Grid dispatch test",
					Kind:           linear.KindBuild,
					Actor:          linear.ActorAI,
					StateName:      linear.StateReady,
					CanonicalState: linear.StateReady,
					TeamID:         "t1",
				},
			},
		},
		schema: linear.TeamSchema{
			TeamID:  "t1",
			TeamKey: "SHL",
			States: []linear.WorkflowState{
				{ID: "s0", Name: linear.StateBacklog, Type: "backlog"},
				{ID: "s1", Name: linear.StateReady, Type: "unstarted"},
				{ID: "s2", Name: linear.StateInProgress, Type: "started"},
				{ID: "s3", Name: linear.StateInReview, Type: "started"},
				{ID: "s4", Name: linear.StateDone, Type: "completed"},
				{ID: "s5", Name: linear.StateCanceled, Type: "canceled"},
			},
		},
	}

	statePath := filepath.Join(t.TempDir(), "operator", "state.yaml")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	env, err := buildGridPlanMachineEnv(ctx, gridPlanEnvOptions{
		Workspace: "hexokit",
		StatePath: statePath,
		Origin:    "https://hk.example.test",
		Linear:    fl,
		Run:       fakeWtRunner{wtPath: wtDir, branch: "feat/shl-40"},
		StoreFn:   planGridStoreFn,
		MuxMgr:    muxMgr,
		ResolveArgv: func(context.Context, riff.PaneSpec, string, string) ([]string, error) {
			return []string{"/bin/sh", "-c", "sleep 30"}, nil
		},
	})
	if err != nil {
		t.Fatalf("buildGridPlanMachineEnv: %v", err)
	}
	env.HasFab = func(p string) bool { return fabconfig.IsFabProject(p) || p == repoRoot || p == wtDir }

	tickRes, err := planmachine.Tick(ctx, env, "6b716d6d3be3", planmachine.TickOptions{})
	if err != nil {
		t.Fatalf("planmachine.Tick: %v", err)
	}
	if !tickRes.Changed || len(tickRes.Actions) != 1 || tickRes.Actions[0].Kind != planmachine.ActionDispatch {
		t.Fatalf("unexpected TickResult: %+v", tickRes)
	}

	urlPattern := regexp.MustCompile(`^https://hk\.example\.test/workspace/hexokit/tab_[0-9A-Z]{26}#sfc_[0-9A-Z]{26}$`)
	if !urlPattern.MatchString(tickRes.Actions[0].TabURL) {
		t.Fatalf("expected canonical Grid TabURL, got %q", tickRes.Actions[0].TabURL)
	}
	if len(fl.comments) == 0 || !strings.Contains(fl.comments[0], tickRes.Actions[0].TabURL) {
		t.Fatalf("expected dispatch comment to carry canonical Grid URL %q, got %v", tickRes.Actions[0].TabURL, fl.comments)
	}

	// Verify state.db has plan_issue_links stamped and hexomuxd terminal is live.
	links, err := store.ListPlanIssueTabs("hexokit")
	if err != nil || len(links) != 1 || links[0].IssueKey != "SHL-40" {
		t.Fatalf("expected SHL-40 stamped in plan_issue_links, got %+v (err=%v)", links, err)
	}
	panes, err := env.LivePanes(ctx)
	if err != nil || len(panes) != 1 {
		t.Fatalf("expected 1 live Grid pane, got %+v (err=%v)", panes, err)
	}
	if _, ok := panes[links[0].SurfaceID]; !ok {
		t.Fatalf("expected LivePanes keyed by surface ID %s, got %+v", links[0].SurfaceID, panes)
	}

	// Verify PlanTabs returns the stamped tab and second Tick is a clean no-op while live.
	tabs, err := env.PlanTabs(ctx)
	if err != nil || len(tabs) != 1 || tabs[0].IssueKey != "SHL-40" || tabs[0].WindowID != links[0].TabID {
		t.Fatalf("unexpected PlanTabs: %+v (err=%v)", tabs, err)
	}
	tickRes2, err := planmachine.Tick(ctx, env, "6b716d6d3be3", planmachine.TickOptions{})
	if err != nil {
		t.Fatalf("second Tick: %v", err)
	}
	if tickRes2.Changed || len(tickRes2.Actions) != 0 {
		t.Fatalf("expected second Tick no-op while worker is live, got %+v", tickRes2)
	}
}

type recordingRollbackRunner struct {
	wtPath     string
	branch     string
	wtDeletes  []string
}

func (r *recordingRollbackRunner) Run(ctx context.Context, dir string, argv ...string) (string, error) {
	if len(argv) >= 2 && argv[0] == "wt" && argv[1] == "create" {
		b, _ := json.Marshal(map[string]any{
			"ok": true,
			"result": map[string]any{
				"path":     r.wtPath,
				"branch":   r.branch,
				"base_sha": "deadbeef",
			},
		})
		return string(b), nil
	}
	if len(argv) >= 3 && argv[0] == "wt" && argv[1] == "delete" {
		r.wtDeletes = append(r.wtDeletes, argv[2])
		return "", nil
	}
	return autopilot.ExecRunner{}.Run(ctx, dir, argv...)
}

func TestGridPlanSpawnerRollsBackNewWorktreeOnPostCreateFailure(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}
	store, muxMgr, wsID, _ := setupPlanGridTestStore(t)

	repoRoot := initTestGitRepo(t)
	wtDir := initTestGitRepo(t)
	runner := &recordingRollbackRunner{wtPath: wtDir, branch: "feat/rollback-test"}

	spawner := gridPlanSpawner{
		workspace: "hexokit",
		storeFn:   planGridStoreFn,
		muxMgr:    muxMgr,
		run:       runner,
		resolveArgv: func(context.Context, riff.PaneSpec, string, string) ([]string, error) {
			return []string{"/bin/sh", "-c", "sleep 30"}, nil
		},
	}

	injectedErr := errors.New("opened persistence failed")
	_, err := spawner.Spawn(context.Background(), autopilot.SpawnRequest{
		Repo:    repoRoot,
		Session: "hexokit",
		Prompt:  "/fab-discuss",
		Opened: func(autopilot.SpawnResult) error {
			return injectedErr
		},
	})
	if !errors.Is(err, injectedErr) {
		t.Fatalf("expected injected Opened error, got %v", err)
	}
	if len(runner.wtDeletes) != 1 || runner.wtDeletes[0] != wtDir {
		t.Fatalf("expected wt delete %q on post-wt-create failure, got %v", wtDir, runner.wtDeletes)
	}
	if doc, rerr := store.ReadWorkspace(wsID); rerr != nil || len(doc.TabOrder) != 0 {
		t.Fatalf("expected 0 committed tabs after rollback, got %v (err=%v)", doc.TabOrder, rerr)
	}
}
