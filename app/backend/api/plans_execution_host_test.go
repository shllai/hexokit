package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"hexokit/internal/autopilot"
	"hexokit/internal/hosts"
	"hexokit/internal/linear"
	"hexokit/internal/operator"
	"hexokit/internal/planmachine"
	"hexokit/internal/prstatus"
	"hexokit/internal/tmux"
)

var errFakeIssueNotFound = errors.New("issue not found")

const (
	twoHostPlanOneSlug = "111111111111"
	twoHostPlanTwoSlug = "222222222222"
)

// sharedMultiPlanLinear is a thread-safe in-memory Linear store supporting
// multiple plans, implementing both api.PlanLinear and planmachine.LinearClient.
type sharedMultiPlanLinear struct {
	mu       sync.Mutex
	projects map[string]*linear.Project
	labels   map[string][]string
	issues   map[string][]*linear.Issue
	byKey    map[string]*linear.Issue
	schema   linear.TeamSchema
	now      time.Time
}

func newSharedMultiPlanLinear() *sharedMultiPlanLinear {
	s := &sharedMultiPlanLinear{
		projects: map[string]*linear.Project{},
		labels:   map[string][]string{},
		issues:   map[string][]*linear.Issue{},
		byKey:    map[string]*linear.Issue{},
		now:      time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC),
		schema: linear.TeamSchema{
			TeamID:  "team-shl",
			TeamKey: "SHL",
			States: []linear.WorkflowState{
				{ID: "st-backlog", Name: linear.StateBacklog, Type: "backlog"},
				{ID: "st-ready", Name: linear.StateReady, Type: "unstarted"},
				{ID: "st-needs-input", Name: linear.StateNeedsInput, Type: "unstarted"},
				{ID: "st-in-progress", Name: linear.StateInProgress, Type: "started"},
				{ID: "st-in-review", Name: linear.StateInReview, Type: "started"},
				{ID: "st-done", Name: linear.StateDone, Type: "completed"},
				{ID: "st-canceled", Name: linear.StateCanceled, Type: "canceled"},
			},
		},
	}
	s.addPlan(twoHostPlanOneSlug, "Plan Alpha", "## Goal\nBuild Alpha.\n\n## Policy\n- **authority:** `build`\n- **merge_mode:** `merge-auto`\n- **review_cap:** `3`\n- **default_repo:** `hexokit`\n",
		&linear.Issue{
			ID:             "iss-SHL-10",
			Identifier:     "SHL-10",
			Title:          "Alpha worker one",
			URL:            "https://linear.app/shllai/issue/SHL-10",
			TeamID:         "team-shl",
			TeamKey:        "SHL",
			Kind:           linear.KindBuild,
			Actor:          linear.ActorAI,
			Repo:           "hexokit",
			StateName:      linear.StateReady,
			CanonicalState: linear.StateReady,
		},
	)
	s.addPlan(twoHostPlanTwoSlug, "Plan Beta", "## Goal\nBuild Beta.\n\n## Policy\n- **authority:** `build`\n- **merge_mode:** `merge-auto`\n- **review_cap:** `3`\n- **default_repo:** `hexokit`\n",
		&linear.Issue{
			ID:             "iss-SHL-20",
			Identifier:     "SHL-20",
			Title:          "Beta worker one",
			URL:            "https://linear.app/shllai/issue/SHL-20",
			TeamID:         "team-shl",
			TeamKey:        "SHL",
			Kind:           linear.KindBuild,
			Actor:          linear.ActorAI,
			Repo:           "hexokit",
			StateName:      linear.StateReady,
			CanonicalState: linear.StateReady,
		},
	)
	return s
}

func (s *sharedMultiPlanLinear) addPlan(slug, name, content string, issues ...*linear.Issue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := &linear.Project{
		ID:      "proj-" + slug,
		Name:    name,
		SlugID:  slug,
		State:   "started",
		URL:     "https://linear.app/shllai/project/" + slug,
		Content: content,
		Policy:  linear.ParseProjectPolicy(content),
		Teams:   []linear.TeamRef{{ID: "team-shl", Key: "SHL"}},
	}
	s.projects[slug] = p
	s.issues[slug] = issues
	for _, iss := range issues {
		s.byKey[iss.Identifier] = iss
		s.byKey[iss.ID] = iss
	}
}

func (s *sharedMultiPlanLinear) addIssue(slug string, iss *linear.Issue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.issues[slug] = append(s.issues[slug], iss)
	s.byKey[iss.Identifier] = iss
	s.byKey[iss.ID] = iss
	s.now = s.now.Add(time.Second)
}

func (s *sharedMultiPlanLinear) setState(key, state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if iss, ok := s.byKey[key]; ok {
		iss.StateName = state
		iss.CanonicalState = state
		s.now = s.now.Add(time.Second)
	}
}

func (s *sharedMultiPlanLinear) ownerHost(slug string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.projects[slug]; ok {
		return p.Policy.OwnerHost
	}
	return ""
}

func (s *sharedMultiPlanLinear) findProjectLocked(idOrSlug string) (*linear.Project, bool) {
	ref := linear.ExtractProjectSlug(idOrSlug)
	if p, ok := s.projects[ref]; ok {
		return p, true
	}
	for _, p := range s.projects {
		if p.ID == ref {
			return p, true
		}
	}
	return nil, false
}

func (s *sharedMultiPlanLinear) ListProjects(context.Context) ([]linear.ProjectSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]linear.ProjectSummary, 0, len(s.projects))
	for _, p := range s.projects {
		out = append(out, linear.ProjectSummary{
			ID:        p.ID,
			Name:      p.Name,
			SlugID:    p.SlugID,
			State:     p.State,
			URL:       p.URL,
			Labels:    slices.Clone(s.labels[p.SlugID]),
			UpdatedAt: s.now,
		})
	}
	return out, nil
}

func (s *sharedMultiPlanLinear) ListProjectsByLabel(_ context.Context, label string) ([]linear.ProjectSummary, error) {
	want := strings.TrimSpace(label)
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]linear.ProjectSummary, 0, len(s.projects))
	for _, p := range s.projects {
		sum := linear.ProjectSummary{
			ID:        p.ID,
			Name:      p.Name,
			SlugID:    p.SlugID,
			State:     p.State,
			URL:       p.URL,
			Labels:    slices.Clone(s.labels[p.SlugID]),
			UpdatedAt: s.now,
		}
		if sum.HasLabel(want) {
			out = append(out, sum)
		}
	}
	return out, nil
}

func (s *sharedMultiPlanLinear) AddProjectLabel(_ context.Context, projectIDOrSlug, labelName, _ string) (linear.Project, bool, error) {
	want := strings.TrimSpace(labelName)
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.findProjectLocked(projectIDOrSlug)
	if !ok {
		return linear.Project{}, false, linear.ErrProjectNotFound
	}
	for _, l := range s.labels[p.SlugID] {
		if strings.EqualFold(l, want) {
			return *p, false, nil
		}
	}
	s.labels[p.SlugID] = append(s.labels[p.SlugID], want)
	s.now = s.now.Add(time.Second)
	return *p, true, nil
}

func (s *sharedMultiPlanLinear) RemoveProjectLabel(_ context.Context, projectIDOrSlug, labelName string) (linear.Project, bool, error) {
	want := strings.TrimSpace(labelName)
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.findProjectLocked(projectIDOrSlug)
	if !ok {
		return linear.Project{}, false, linear.ErrProjectNotFound
	}
	cur := s.labels[p.SlugID]
	kept := make([]string, 0, len(cur))
	removed := false
	for _, l := range cur {
		if strings.EqualFold(l, want) {
			removed = true
			continue
		}
		kept = append(kept, l)
	}
	if !removed {
		return *p, false, nil
	}
	s.labels[p.SlugID] = kept
	s.now = s.now.Add(time.Second)
	return *p, true, nil
}

func (s *sharedMultiPlanLinear) GetProject(_ context.Context, idOrSlug string) (linear.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.findProjectLocked(idOrSlug)
	if !ok {
		return linear.Project{}, linear.ErrProjectNotFound
	}
	return *p, nil
}

func (s *sharedMultiPlanLinear) GetProjectGraph(_ context.Context, idOrSlug string) (*linear.PlanGraph, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.findProjectLocked(idOrSlug)
	if !ok {
		return nil, linear.ErrProjectNotFound
	}
	issues := make([]linear.Issue, 0, len(s.issues[p.SlugID]))
	for _, iss := range s.issues[p.SlugID] {
		issues = append(issues, *iss)
	}
	return &linear.PlanGraph{
		Project:   *p,
		Issues:    issues,
		FetchedAt: s.now,
	}, nil
}

func (s *sharedMultiPlanLinear) GetProjectRevision(_ context.Context, projectID string) (time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.findProjectLocked(projectID); !ok {
		return time.Time{}, linear.ErrProjectNotFound
	}
	return s.now, nil
}

func (s *sharedMultiPlanLinear) GetTeamSchema(_ context.Context, _ string) (linear.TeamSchema, error) {
	return s.schema, nil
}

func (s *sharedMultiPlanLinear) GetIssue(_ context.Context, keyOrID string) (linear.Issue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	iss, ok := s.byKey[keyOrID]
	if !ok {
		return linear.Issue{}, errFakeIssueNotFound
	}
	return *iss, nil
}

func (s *sharedMultiPlanLinear) CreateComment(_ context.Context, issueID, body string) (linear.Comment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	iss, ok := s.byKey[issueID]
	if !ok {
		return linear.Comment{}, errFakeIssueNotFound
	}
	c := linear.Comment{ID: "c-" + iss.Identifier, Body: body, CreatedAt: s.now, UpdatedAt: s.now}
	iss.Comments = append(iss.Comments, c)
	s.now = s.now.Add(time.Second)
	return c, nil
}

func (s *sharedMultiPlanLinear) UpdateProjectContent(_ context.Context, projectID, content string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.findProjectLocked(projectID)
	if !ok {
		return linear.ErrProjectNotFound
	}
	p.Content = content
	p.Policy = linear.ParseProjectPolicy(content)
	s.now = s.now.Add(time.Second)
	return nil
}

func (s *sharedMultiPlanLinear) UpdateIssueState(_ context.Context, issueID, stateID string) (linear.Issue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	iss, ok := s.byKey[issueID]
	if !ok {
		return linear.Issue{}, errFakeIssueNotFound
	}
	name := stateID
	for _, st := range s.schema.States {
		if st.ID == stateID {
			name = st.Name
			break
		}
	}
	iss.StateName = name
	iss.CanonicalState = name
	s.now = s.now.Add(time.Second)
	return *iss, nil
}

func (s *sharedMultiPlanLinear) UpdateProjectStatus(_ context.Context, projectID string, statusType linear.ProjectStatusType) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.findProjectLocked(projectID); ok {
		p.State = string(statusType)
	}
	return nil
}

type fakeHostDaemon struct {
	name      string
	srv       *Server
	httpSrv   *httptest.Server
	hostsFile string

	mu          sync.Mutex
	servers     []string
	bindings    map[string]string
	attempts    []operator.Attempt
	dispatches  []string // "<workspace>:<issueKey>"
	bindErr     error
	linearReady bool
	hidePlans   map[string]bool
}

func newFakeHostDaemon(t *testing.T, hostname string, lin *sharedMultiPlanLinear, liveServers []string, initialBindings map[string]string) *fakeHostDaemon {
	t.Helper()
	dir := t.TempDir()
	hFile := filepath.Join(dir, "hosts.yaml")
	wakePath := filepath.Join(dir, "host.wake")

	d := &fakeHostDaemon{
		name:        hostname,
		hostsFile:   hFile,
		servers:     slices.Clone(liveServers),
		bindings:    map[string]string{},
		linearReady: true,
		hidePlans:   map[string]bool{},
	}
	for k, v := range initialBindings {
		d.bindings[k] = v
	}

	ops := &mockTmuxOps{}
	ops.listServersResult = slices.Clone(liveServers)
	fetcher := &mockSessionFetcher{}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	router, srv := NewTestRouterWithRiffAndServer(logger, fetcher, ops, nil, hostname)

	srv.hostsPathFn = func() (string, error) { return hFile, nil }
	srv.hostWakePathFn = func() (string, error) { return wakePath, nil }
	srv.plans.cronTicker = func() bool { return true }
	srv.plans.prs = prstatus.NewCollector(time.Hour)
	srv.plans.listServers = func(context.Context) ([]string, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		return slices.Clone(d.servers), nil
	}
	srv.plans.boundProject = func(_ context.Context, server string) (string, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.bindings[server], nil
	}
	srv.plans.bindProject = func(_ context.Context, server, slug string) error {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.bindErr != nil {
			return d.bindErr
		}
		d.bindings[server] = slug
		return nil
	}
	srv.plans.issueWindows = func(context.Context, string) ([]tmux.PlanIssueWindow, error) { return nil, nil }
	srv.plans.operatorRoot = func(context.Context, string) (string, error) { return "/repo/hexokit", nil }
	srv.plans.operatorAttempts = func() ([]operator.Attempt, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		return slices.Clone(d.attempts), nil
	}
	srv.SetPlanLinear(func() (PlanLinear, error) {
		d.mu.Lock()
		ready := d.linearReady
		d.mu.Unlock()
		if !ready {
			return nil, linear.ErrNoAPIKey
		}
		return &scopedLinearClient{shared: lin, host: d}, nil
	})

	// Keep mockTmuxOps.ListServers synchronized with d.servers for GET /api/servers.
	d.srv = srv
	d.httpSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		ops.listServersResult = slices.Clone(d.servers)
		d.mu.Unlock()
		router.ServeHTTP(w, r)
	}))
	t.Cleanup(d.httpSrv.Close)
	return d
}

// scopedLinearClient wraps sharedMultiPlanLinear so a test host can simulate
// an inaccessible plan (404) without affecting the other host.
type scopedLinearClient struct {
	shared *sharedMultiPlanLinear
	host   *fakeHostDaemon
}

func (c *scopedLinearClient) hidden(idOrSlug string) bool {
	c.host.mu.Lock()
	defer c.host.mu.Unlock()
	return c.host.hidePlans[linear.ExtractProjectSlug(idOrSlug)]
}

func (c *scopedLinearClient) ListProjects(ctx context.Context) ([]linear.ProjectSummary, error) {
	return c.shared.ListProjects(ctx)
}

func (c *scopedLinearClient) ListProjectsByLabel(ctx context.Context, label string) ([]linear.ProjectSummary, error) {
	all, err := c.shared.ListProjectsByLabel(ctx, label)
	if err != nil {
		return nil, err
	}
	out := make([]linear.ProjectSummary, 0, len(all))
	for _, p := range all {
		if !c.hidden(p.SlugID) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (c *scopedLinearClient) AddProjectLabel(ctx context.Context, projectIDOrSlug, labelName, color string) (linear.Project, bool, error) {
	if c.hidden(projectIDOrSlug) {
		return linear.Project{}, false, linear.ErrProjectNotFound
	}
	return c.shared.AddProjectLabel(ctx, projectIDOrSlug, labelName, color)
}

func (c *scopedLinearClient) RemoveProjectLabel(ctx context.Context, projectIDOrSlug, labelName string) (linear.Project, bool, error) {
	if c.hidden(projectIDOrSlug) {
		return linear.Project{}, false, linear.ErrProjectNotFound
	}
	return c.shared.RemoveProjectLabel(ctx, projectIDOrSlug, labelName)
}

func (c *scopedLinearClient) GetProject(ctx context.Context, idOrSlug string) (linear.Project, error) {
	if c.hidden(idOrSlug) {
		return linear.Project{}, linear.ErrProjectNotFound
	}
	return c.shared.GetProject(ctx, idOrSlug)
}

func (c *scopedLinearClient) GetProjectGraph(ctx context.Context, idOrSlug string) (*linear.PlanGraph, error) {
	if c.hidden(idOrSlug) {
		return nil, linear.ErrProjectNotFound
	}
	return c.shared.GetProjectGraph(ctx, idOrSlug)
}

func (c *scopedLinearClient) GetProjectRevision(ctx context.Context, projectID string) (time.Time, error) {
	return c.shared.GetProjectRevision(ctx, projectID)
}

func (c *scopedLinearClient) GetTeamSchema(ctx context.Context, teamID string) (linear.TeamSchema, error) {
	return c.shared.GetTeamSchema(ctx, teamID)
}

func (c *scopedLinearClient) GetIssue(ctx context.Context, keyOrID string) (linear.Issue, error) {
	return c.shared.GetIssue(ctx, keyOrID)
}

func (c *scopedLinearClient) CreateComment(ctx context.Context, issueID, body string) (linear.Comment, error) {
	return c.shared.CreateComment(ctx, issueID, body)
}

func (c *scopedLinearClient) UpdateProjectContent(ctx context.Context, projectID, content string) error {
	return c.shared.UpdateProjectContent(ctx, projectID, content)
}

func (c *scopedLinearClient) UpdateIssueState(ctx context.Context, issueID, stateID string) (linear.Issue, error) {
	return c.shared.UpdateIssueState(ctx, issueID, stateID)
}

func (d *fakeHostDaemon) registerRemote(t *testing.T, name, origin string) {
	t.Helper()
	err := hosts.Save(d.hostsFile, hosts.File{
		Version: hosts.StoreVersion,
		Hosts: []hosts.Host{
			{Name: name, URL: origin},
		},
	})
	if err != nil {
		t.Fatalf("save hosts.yaml: %v", err)
	}
}

func (d *fakeHostDaemon) doJSON(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, d.httpSrv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s %s: status %d raw=%q", method, path, resp.StatusCode, string(raw))
	}
	return resp.StatusCode, out
}

// tickBoundWorkspaces runs planmachine.Tick for every workspace bound to any
// plan on this host, mirroring HostLoop's deterministic PlanTick phase.
func (d *fakeHostDaemon) tickBoundWorkspaces(t *testing.T, lin *sharedMultiPlanLinear) map[string]planmachine.TickResult {
	t.Helper()
	d.mu.Lock()
	bindingsCopy := map[string]string{}
	for ws, slug := range d.bindings {
		if slug != "" {
			bindingsCopy[ws] = slug
		}
	}
	d.mu.Unlock()

	selfHost, isSelf := d.srv.selfOwnerIdentity()
	results := map[string]planmachine.TickResult{}
	for ws, rawSlug := range bindingsCopy {
		slug := linear.ExtractProjectSlug(rawSlug)
		wsName := ws
		env := planmachine.Env{
			Linear:     lin,
			Workspace:  wsName,
			SelfHost:   selfHost,
			IsSelfHost: isSelf,
			ResolveRepo: func(context.Context, string, string) (string, error) {
				return "/repo/hexokit", nil
			},
			HasFab: func(string) bool { return false },
			QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
				d.mu.Lock()
				defer d.mu.Unlock()
				var items []autopilot.QueueSnapshotItem
				for _, att := range d.attempts {
					if att.Workspace != wsName {
						continue
					}
					items = append(items, autopilot.QueueSnapshotItem{
						ID:   att.ID,
						Pane: att.Pane,
						Done: att.IsDone(),
					})
				}
				return items, nil
			},
			Enqueue: func(_ context.Context, entries []autopilot.Entry, _ string) error {
				d.mu.Lock()
				defer d.mu.Unlock()
				for _, e := range entries {
					key := strings.TrimPrefix(e.ID, operator.AttemptID(wsName, ""))
					d.dispatches = append(d.dispatches, wsName+":"+key)
					d.attempts = append(d.attempts, operator.Attempt{
						ID:        e.ID,
						Workspace: wsName,
						IssueKey:  key,
						Pane:      "%1",
					})
				}
				return nil
			},
			LivePanes: func(context.Context) (map[string]operator.PaneInfo, error) {
				return map[string]operator.PaneInfo{"%1": {PaneID: "%1"}}, nil
			},
			PlanTabs: func(context.Context) ([]tmux.PlanIssueWindow, error) { return nil, nil },
		}
		res, err := planmachine.Tick(context.Background(), env, slug, planmachine.TickOptions{})
		if err != nil {
			t.Fatalf("host %s tick(%s, %s): %v", d.name, wsName, slug, err)
		}
		results[wsName] = res
	}
	return results
}

func TestPlanExecutionHostTwoHostRouting(t *testing.T) {
	t.Setenv("RK_CONFIG_DIR", t.TempDir())
	lin := newSharedMultiPlanLinear()

	hostA := newFakeHostDaemon(t, "mac-mini", lin, []string{"ws-alpha", "ws-beta"}, map[string]string{
		"ws-alpha": twoHostPlanOneSlug,
		"ws-beta":  twoHostPlanTwoSlug,
	})
	hostB := newFakeHostDaemon(t, "aws-01", lin, []string{"rk-daemon", "ws-remote-alpha"}, map[string]string{})
	hostA.registerRemote(t, "aws-01", hostB.httpSrv.URL)
	hostB.registerRemote(t, "mac-mini", hostA.httpSrv.URL)

	// 1. Default local behavior on both plans.
	code, detail1 := hostA.doJSON(t, http.MethodGet, "/api/plans/"+twoHostPlanOneSlug, "")
	if code != http.StatusOK {
		t.Fatalf("GET plan1: %d %v", code, detail1)
	}
	eh1 := detail1["execution_host"].(map[string]any)
	if eh1["current"] != "mac-mini" || eh1["is_local"] != true {
		t.Fatalf("plan1 default execution_host = %v, want local mac-mini", eh1)
	}
	if got := asJSON(t, eh1["active_workers"]); got != "[]" {
		t.Fatalf("plan1 active_workers = %s, want []", got)
	}

	// 2. Switch Plan Alpha to remote host aws-01; Plan Beta stays on mac-mini.
	code, switchOut := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/execution-host", `{"host":"aws-01"}`)
	if code != http.StatusOK {
		t.Fatalf("switch plan1 to aws-01: %d %v", code, switchOut)
	}
	if switchOut["owner_host"] != "aws-01" || switchOut["workspace"] != "ws-remote-alpha" {
		t.Fatalf("switch response = %v", switchOut)
	}

	// Choice persists across reloads (fresh GET on hostA).
	code, reloaded1 := hostA.doJSON(t, http.MethodGet, "/api/plans/"+twoHostPlanOneSlug, "")
	if code != http.StatusOK {
		t.Fatalf("reload plan1: %d %v", code, reloaded1)
	}
	ehReload := reloaded1["execution_host"].(map[string]any)
	if ehReload["current"] != "aws-01" || ehReload["is_local"] != false {
		t.Fatalf("reloaded plan1 execution_host = %v, want aws-01", ehReload)
	}
	// Plan Beta keeps its own local default setting.
	code, detail2 := hostA.doJSON(t, http.MethodGet, "/api/plans/"+twoHostPlanTwoSlug, "")
	if code != http.StatusOK {
		t.Fatalf("GET plan2: %d %v", code, detail2)
	}
	eh2 := detail2["execution_host"].(map[string]any)
	if eh2["current"] != "mac-mini" || eh2["is_local"] != true || lin.ownerHost(twoHostPlanTwoSlug) != "" {
		t.Fatalf("plan2 changed unexpectedly: eh=%v owner=%q", eh2, lin.ownerHost(twoHostPlanTwoSlug))
	}

	// 3. Tick BOTH hosts twice: Plan Alpha's SHL-10 routes EXACTLY ONCE to aws-01,
	//    and Plan Beta's SHL-20 routes EXACTLY ONCE to mac-mini.
	resA1 := hostA.tickBoundWorkspaces(t, lin)
	resB1 := hostB.tickBoundWorkspaces(t, lin)
	// Second pass on both hosts verifies zero duplicate dispatches.
	hostA.tickBoundWorkspaces(t, lin)
	hostB.tickBoundWorkspaces(t, lin)

	if !resA1["ws-alpha"].Skipped || resA1["ws-alpha"].OwnerHost != "aws-01" {
		t.Fatalf("hostA should have skipped ws-alpha owned by aws-01: %+v", resA1["ws-alpha"])
	}
	if resB1["ws-remote-alpha"].Skipped {
		t.Fatalf("hostB should not have skipped ws-remote-alpha: %+v", resB1["ws-remote-alpha"])
	}
	if !slices.Equal(hostB.dispatches, []string{"ws-remote-alpha:SHL-10"}) {
		t.Fatalf("hostB dispatches = %v, want [ws-remote-alpha:SHL-10]", hostB.dispatches)
	}
	if !slices.Equal(hostA.dispatches, []string{"ws-beta:SHL-20"}) {
		t.Fatalf("hostA dispatches = %v, want [ws-beta:SHL-20]", hostA.dispatches)
	}

	// 4. While SHL-10 is active (In Progress), switching Plan Alpha is refused with 409
	//    even if hostA's read cache is still warm, and explains that active workers must finish.
	code, blocked := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/execution-host", `{"host":"mac-mini"}`)
	if code != http.StatusConflict || !strings.Contains(asJSON(t, blocked), "SHL-10") || !strings.Contains(strings.ToLower(asJSON(t, blocked)), "finish before switching") {
		t.Fatalf("expected 409 active-worker refusal, got %d %v", code, blocked)
	}
	if lin.ownerHost(twoHostPlanOneSlug) != "aws-01" {
		t.Fatalf("active-worker refusal mutated owner_host: %q", lin.ownerHost(twoHostPlanOneSlug))
	}
	// Refreshing hostA also surfaces SHL-10 in execution_host.active_workers for the UI.
	code, activeDetail := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/refresh", "")
	if code != http.StatusOK {
		t.Fatalf("POST refresh active plan1: %d %v", code, activeDetail)
	}
	if got := asJSON(t, activeDetail["execution_host"].(map[string]any)["active_workers"]); got != `["SHL-10"]` {
		t.Fatalf("active_workers = %s, want [\"SHL-10\"]", got)
	}

	// 5. Once SHL-10 finishes, switching Plan Alpha back to mac-mini routes the
	//    next worker SHL-11 exactly once to mac-mini and fences aws-01.
	lin.setState("SHL-10", linear.StateDone)
	doneAt := "2026-12-30T10:15:00Z"
	hostB.mu.Lock()
	hostB.attempts[0].DoneAt = &doneAt
	hostB.mu.Unlock()
	lin.addIssue(twoHostPlanOneSlug, &linear.Issue{
		ID:             "iss-SHL-11",
		Identifier:     "SHL-11",
		Title:          "Alpha worker two",
		URL:            "https://linear.app/shllai/issue/SHL-11",
		TeamID:         "team-shl",
		TeamKey:        "SHL",
		Kind:           linear.KindBuild,
		Actor:          linear.ActorAI,
		Repo:           "hexokit",
		StateName:      linear.StateReady,
		CanonicalState: linear.StateReady,
	})

	code, backOut := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/execution-host", `{"host":"mac-mini"}`)
	if code != http.StatusOK || backOut["owner_host"] != "mac-mini" || backOut["workspace"] != "ws-alpha" {
		t.Fatalf("switch back to mac-mini: %d %v", code, backOut)
	}

	resB2 := hostB.tickBoundWorkspaces(t, lin)
	resA2 := hostA.tickBoundWorkspaces(t, lin)
	hostB.tickBoundWorkspaces(t, lin)
	hostA.tickBoundWorkspaces(t, lin)

	if !resB2["ws-remote-alpha"].Skipped || resB2["ws-remote-alpha"].OwnerHost != "mac-mini" {
		t.Fatalf("hostB should skip after switch back to mac-mini: %+v", resB2["ws-remote-alpha"])
	}
	if resA2["ws-alpha"].Skipped {
		t.Fatalf("hostA should dispatch SHL-11 after switch back: %+v", resA2["ws-alpha"])
	}
	if !slices.Equal(hostA.dispatches, []string{"ws-beta:SHL-20", "ws-alpha:SHL-11"}) {
		t.Fatalf("hostA dispatches = %v, want [ws-beta:SHL-20 ws-alpha:SHL-11]", hostA.dispatches)
	}
	if !slices.Equal(hostB.dispatches, []string{"ws-remote-alpha:SHL-10"}) {
		t.Fatalf("hostB dispatches changed unexpectedly: %v", hostB.dispatches)
	}
}

func TestPlanExecutionHostFailuresPreserveWorkingBinding(t *testing.T) {
	t.Setenv("RK_CONFIG_DIR", t.TempDir())

	t.Run("unreachable destination returns 502 and preserves binding", func(t *testing.T) {
		lin := newSharedMultiPlanLinear()
		hostA := newFakeHostDaemon(t, "mac-mini", lin, []string{"ws-alpha"}, map[string]string{
			"ws-alpha": twoHostPlanOneSlug,
		})
		dead := httptest.NewServer(http.NewServeMux())
		deadURL := dead.URL
		dead.Close()
		hostA.registerRemote(t, "offline-box", deadURL)

		code, out := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/execution-host", `{"host":"offline-box"}`)
		if code != http.StatusBadGateway || !strings.Contains(asJSON(t, out), "unavailable") {
			t.Fatalf("expected 502 unavailable, got %d %v", code, out)
		}
		if hostA.bindings["ws-alpha"] != twoHostPlanOneSlug || lin.ownerHost(twoHostPlanOneSlug) != "" {
			t.Fatalf("binding mutated on unreachable destination: binding=%q owner=%q", hostA.bindings["ws-alpha"], lin.ownerHost(twoHostPlanOneSlug))
		}
	})

	t.Run("destination without Linear auth returns 409 and preserves binding", func(t *testing.T) {
		lin := newSharedMultiPlanLinear()
		hostA := newFakeHostDaemon(t, "mac-mini", lin, []string{"ws-alpha"}, map[string]string{
			"ws-alpha": twoHostPlanOneSlug,
		})
		hostB := newFakeHostDaemon(t, "aws-01", lin, []string{"ws-remote"}, map[string]string{})
		hostB.linearReady = false
		hostA.registerRemote(t, "aws-01", hostB.httpSrv.URL)

		code, out := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/execution-host", `{"host":"aws-01"}`)
		if code != http.StatusConflict || !strings.Contains(asJSON(t, out), "Linear authentication is not configured") {
			t.Fatalf("expected 409 unprepared Linear auth, got %d %v", code, out)
		}
		if hostA.bindings["ws-alpha"] != twoHostPlanOneSlug || lin.ownerHost(twoHostPlanOneSlug) != "" || hostB.bindings["ws-remote"] != "" {
			t.Fatalf("binding mutated when destination lacked Linear auth")
		}
	})

	t.Run("destination unable to access plan returns 409 and preserves binding", func(t *testing.T) {
		lin := newSharedMultiPlanLinear()
		hostA := newFakeHostDaemon(t, "mac-mini", lin, []string{"ws-alpha"}, map[string]string{
			"ws-alpha": twoHostPlanOneSlug,
		})
		hostB := newFakeHostDaemon(t, "aws-01", lin, []string{"ws-remote"}, map[string]string{})
		hostB.hidePlans[twoHostPlanOneSlug] = true
		hostA.registerRemote(t, "aws-01", hostB.httpSrv.URL)

		code, out := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/execution-host", `{"host":"aws-01"}`)
		if code != http.StatusConflict || !strings.Contains(asJSON(t, out), "not accessible from Linear") {
			t.Fatalf("expected 409 plan inaccessible, got %d %v", code, out)
		}
		if hostA.bindings["ws-alpha"] != twoHostPlanOneSlug || lin.ownerHost(twoHostPlanOneSlug) != "" {
			t.Fatalf("binding mutated when plan inaccessible on destination")
		}
	})

	t.Run("destination with no running user workspaces returns 409 and preserves binding", func(t *testing.T) {
		lin := newSharedMultiPlanLinear()
		hostA := newFakeHostDaemon(t, "mac-mini", lin, []string{"ws-alpha"}, map[string]string{
			"ws-alpha": twoHostPlanOneSlug,
		})
		hostB := newFakeHostDaemon(t, "aws-01", lin, []string{"rk-daemon"}, map[string]string{})
		hostA.registerRemote(t, "aws-01", hostB.httpSrv.URL)

		code, out := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/execution-host", `{"host":"aws-01"}`)
		if code != http.StatusConflict || !strings.Contains(asJSON(t, out), "no running workspace is available") {
			t.Fatalf("expected 409 no running workspace, got %d %v", code, out)
		}
		if hostA.bindings["ws-alpha"] != twoHostPlanOneSlug || lin.ownerHost(twoHostPlanOneSlug) != "" {
			t.Fatalf("binding mutated when destination had no workspace")
		}
	})

	t.Run("destination whose only workspace is bound to another plan returns 409 and preserves both plans", func(t *testing.T) {
		lin := newSharedMultiPlanLinear()
		hostA := newFakeHostDaemon(t, "mac-mini", lin, []string{"ws-alpha"}, map[string]string{
			"ws-alpha": twoHostPlanOneSlug,
		})
		hostB := newFakeHostDaemon(t, "aws-01", lin, []string{"ws-beta-only"}, map[string]string{
			"ws-beta-only": twoHostPlanTwoSlug,
		})
		hostA.registerRemote(t, "aws-01", hostB.httpSrv.URL)

		code, out := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/execution-host", `{"host":"aws-01"}`)
		if code != http.StatusConflict || !strings.Contains(asJSON(t, out), "bound to other plans") {
			t.Fatalf("expected 409 bound to other plans, got %d %v", code, out)
		}
		if hostA.bindings["ws-alpha"] != twoHostPlanOneSlug || hostB.bindings["ws-beta-only"] != twoHostPlanTwoSlug || lin.ownerHost(twoHostPlanOneSlug) != "" {
			t.Fatalf("existing bindings mutated on busy destination")
		}
	})

	t.Run("destination mid-bind tmux failure rolls back Linear owner_host", func(t *testing.T) {
		lin := newSharedMultiPlanLinear()
		hostA := newFakeHostDaemon(t, "mac-mini", lin, []string{"ws-alpha"}, map[string]string{
			"ws-alpha": twoHostPlanOneSlug,
		})
		hostB := newFakeHostDaemon(t, "aws-01", lin, []string{"ws-remote"}, map[string]string{})
		hostB.bindErr = errors.New("tmux set-option failed")
		hostA.registerRemote(t, "aws-01", hostB.httpSrv.URL)

		code, out := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/execution-host", `{"host":"aws-01"}`)
		if code != http.StatusBadGateway || !strings.Contains(asJSON(t, out), "tmux set-option failed") {
			t.Fatalf("expected 502 with tmux error, got %d %v", code, out)
		}
		if lin.ownerHost(twoHostPlanOneSlug) != "" || hostA.bindings["ws-alpha"] != twoHostPlanOneSlug {
			t.Fatalf("owner_host not rolled back after mid-bind failure: owner=%q binding=%q", lin.ownerHost(twoHostPlanOneSlug), hostA.bindings["ws-alpha"])
		}
	})

	t.Run("local active Autopilot attempt blocks switching even before Linear In Progress", func(t *testing.T) {
		lin := newSharedMultiPlanLinear()
		hostA := newFakeHostDaemon(t, "mac-mini", lin, []string{"ws-alpha"}, map[string]string{
			"ws-alpha": twoHostPlanOneSlug,
		})
		hostA.attempts = []operator.Attempt{
			{ID: operator.AttemptID("ws-alpha", "SHL-10"), Workspace: "ws-alpha", IssueKey: "SHL-10"},
		}
		hostB := newFakeHostDaemon(t, "aws-01", lin, []string{"ws-remote"}, map[string]string{})
		hostA.registerRemote(t, "aws-01", hostB.httpSrv.URL)

		code, out := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/execution-host", `{"host":"aws-01"}`)
		if code != http.StatusConflict || !strings.Contains(asJSON(t, out), "SHL-10") {
			t.Fatalf("expected 409 for active local attempt, got %d %v", code, out)
		}
		if lin.ownerHost(twoHostPlanOneSlug) != "" || hostB.bindings["ws-remote"] != "" {
			t.Fatalf("active local attempt did not block switch")
		}
	})

	t.Run("unknown host and invalid inputs return 400 or 403", func(t *testing.T) {
		lin := newSharedMultiPlanLinear()
		hostA := newFakeHostDaemon(t, "mac-mini", lin, []string{"ws-alpha"}, map[string]string{
			"ws-alpha": twoHostPlanOneSlug,
		})

		for _, tc := range []struct {
			body string
			want int
		}{
			{`{}`, http.StatusBadRequest},
			{`{"host":"unknown-host"}`, http.StatusBadRequest},
			{`{"host":"mac-mini","extra":1}`, http.StatusBadRequest},
			{`{"host":"mac-mini","workspace":"bad name"}`, http.StatusBadRequest},
			{`{"host":"mac-mini","workspace":"rk-daemon"}`, http.StatusForbidden},
		} {
			code, out := hostA.doJSON(t, http.MethodPost, "/api/plans/"+twoHostPlanOneSlug+"/execution-host", tc.body)
			if code != tc.want {
				t.Errorf("body %s -> %d (%v), want %d", tc.body, code, out, tc.want)
			}
		}
	})
}
