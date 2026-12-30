package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"hexokit/internal/hop"
	"hexokit/internal/linear"
	"hexokit/internal/operator"
	"hexokit/internal/prstatus"
	"hexokit/internal/riff"
	"hexokit/internal/tmux"
)

const (
	planSlug = "573761b6c268"
	planKey  = "lin_api_secret_0123456789"
)

type fakeIssue struct {
	key, title, kind, state, repo, mode, parentKey string
	children                                       []string
	blockedBy                                      []string
	comments                                       []string
}

type fakeExtraProject struct {
	id        string
	slugID    string
	name      string
	state     string
	url       string
	updatedAt time.Time
	lead      *linear.ProjectLead
	labels    []string
	issues    []*fakeIssue
	failGraph bool
}

// fakeLinearAPI is an in-memory Linear GraphQL endpoint holding one project.
type fakeLinearAPI struct {
	mu              sync.Mutex
	content         string
	projectState    string
	lead            *linear.ProjectLead
	viewer          linear.Viewer
	labels          []string
	workspaceLabels []linear.ProjectLabel
	issues          []*fakeIssue
	extraProjects   []fakeExtraProject
	clock           time.Time
	// fail makes the next request whose query contains the key fail once.
	fail           map[string]bool
	rateLimitReset time.Time // when non-zero, returns HTTP 429 with X-RateLimit-Requests-Reset
	requests       int
	graphRequests  int
	writes         []string
	// onRequest runs once, before the next request is answered.
	onRequest func()
	// silent makes every request wait until it closes or the client gives up.
	silent chan struct{}
}

func newFakeLinearAPI() *fakeLinearAPI {
	return &fakeLinearAPI{
		content: "## Goal\nShip it.\n\n## Policy\n- authority: build\n- review_cap: 1\n- default_repo: hexokit\n",
		clock:   time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC),
		fail:    map[string]bool{},
		issues: []*fakeIssue{
			{key: "SHL-1", title: "Pick renderer", kind: "decision", state: "Ready"},
			{key: "SHL-2", title: "Build viewport", kind: "build", state: "In Progress", repo: "hexokit"},
			{key: "SHL-3", title: "Build overlay", kind: "build", state: "Ready", repo: "hexokit"},
			{key: "SHL-4", title: "Approve launch", kind: "gate", state: "Ready"},
			{key: "SHL-5", title: "Ship", kind: "build", state: "Ready", blockedBy: []string{"SHL-1"}},
		},
	}
}

func (f *fakeLinearAPI) issue(ref string) *fakeIssue {
	for _, iss := range f.issues {
		if iss.key == ref || "iss-"+iss.key == ref {
			return iss
		}
	}
	return nil
}

func (f *fakeLinearAPI) failNext(marker string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fail[marker] = true
}

func (f *fakeLinearAPI) setState(key, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.issue(key).state = state
	f.clock = f.clock.Add(time.Second)
}

func (f *fakeLinearAPI) snapshot() (content string, writes []string, requests int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.content, slices.Clone(f.writes), f.requests
}

func (f *fakeLinearAPI) comments(key string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.issue(key).comments)
}

func (f *fakeLinearAPI) state(key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.issue(key).state
}

var fakeStates = []string{"Backlog", "Ready", "Needs Input", "In Progress", "Done", "Canceled"}

func (f *fakeLinearAPI) projectLabelNodes(labels []string) map[string]any {
	out := make([]any, 0, len(labels))
	for _, l := range labels {
		out = append(out, map[string]any{
			"id":   "pl-" + strings.ToLower(l),
			"name": l,
		})
	}
	return nodes(out...)
}

func rawLeadNode(l *linear.ProjectLead) any {
	if l == nil {
		return nil
	}
	return map[string]any{
		"id":          l.ID,
		"name":        l.Name,
		"displayName": l.DisplayName,
		"email":       l.Email,
	}
}

func (f *fakeLinearAPI) project() map[string]any {
	state := f.projectState
	if state == "" {
		state = "started"
	}
	return map[string]any{
		"id": "proj-1", "name": "Plan to Plan", "slugId": planSlug, "state": state,
		"url": "https://linear.app/x/project/p-" + planSlug, "content": f.content,
		"updatedAt": f.clock, "lead": rawLeadNode(f.lead), "teams": map[string]any{"nodes": []any{}},
		"labels": f.projectLabelNodes(f.labels),
	}
}

func nodes(items ...any) map[string]any {
	return map[string]any{"nodes": append([]any{}, items...)}
}

func (f *fakeLinearAPI) rawIssue(iss *fakeIssue) map[string]any {
	var comments, inverse []any
	for i, body := range iss.comments {
		at := f.clock.Add(time.Duration(i) * time.Millisecond)
		comments = append(comments, map[string]any{"id": fmt.Sprintf("c-%s-%d", iss.key, i), "body": body, "createdAt": at, "updatedAt": at})
	}
	for _, dep := range iss.blockedBy {
		inverse = append(inverse, map[string]any{"id": "rel-" + dep, "type": "blocks", "issue": map[string]any{"id": "iss-" + dep, "identifier": dep}})
	}
	labels := []any{map[string]any{"name": iss.kind, "parent": map[string]any{"name": "kind"}}}
	if iss.repo != "" {
		labels = append(labels, map[string]any{"name": iss.repo, "parent": map[string]any{"name": "repo"}})
	}
	if iss.mode != "" {
		labels = append(labels, map[string]any{"name": iss.mode, "parent": map[string]any{"name": "mode"}})
	}
	var children []any
	for _, ck := range iss.children {
		children = append(children, map[string]any{"id": "iss-" + ck, "identifier": ck})
	}
	var parent any
	if iss.parentKey != "" {
		parent = map[string]any{"id": "iss-" + iss.parentKey, "identifier": iss.parentKey}
	}
	stateType := map[string]string{"Backlog": "backlog", "Done": "completed", "Canceled": "canceled", "In Progress": "started"}[iss.state]
	if stateType == "" {
		stateType = "unstarted"
	}
	return map[string]any{
		"id": "iss-" + iss.key, "identifier": iss.key, "title": iss.title, "description": "About " + iss.title,
		"url": "https://linear.app/x/issue/" + iss.key, "updatedAt": f.clock,
		"team":     map[string]any{"id": "team-1", "key": "SHL"},
		"state":    map[string]any{"id": "st-" + iss.state, "name": iss.state, "type": stateType},
		"parent":   parent, "children": nodes(children...), "labels": nodes(labels...), "relations": nodes(),
		"inverseRelations": nodes(inverse...), "comments": nodes(comments...),
	}
}

func (f *fakeLinearAPI) projectHasLabel(labels []string, want string) bool {
	for _, l := range labels {
		if strings.EqualFold(strings.TrimSpace(l), strings.TrimSpace(want)) {
			return true
		}
	}
	return false
}

func (f *fakeLinearAPI) answer(query string, vars map[string]any) (any, error) {
	str := func(k string) string { v, _ := vars[k].(string); return v }
	input, _ := vars["input"].(map[string]any)
	switch {
	case strings.Contains(query, "viewer {"):
		v := f.viewer
		if v.ID == "" && v.Email == "" {
			v = linear.Viewer{ID: "u-viewer", Name: "Viewer", Email: "viewer@shll.ai"}
		}
		return map[string]any{"viewer": map[string]any{
			"id": v.ID, "name": v.Name, "email": v.Email,
			"organization": map[string]any{"id": "org-1", "urlKey": "shllai", "name": "shll.ai"},
		}}, nil
	case strings.Contains(query, "eqIgnoreCase: $label"):
		want := str("label")
		list := []any{}
		if f.projectHasLabel(f.labels, want) {
			list = append(list, f.project())
		}
		for _, ep := range f.extraProjects {
			if f.projectHasLabel(ep.labels, want) {
				list = append(list, map[string]any{
					"id": ep.id, "name": ep.name, "slugId": ep.slugID, "state": ep.state,
					"url": ep.url, "updatedAt": ep.updatedAt, "lead": rawLeadNode(ep.lead), "labels": f.projectLabelNodes(ep.labels),
				})
			}
		}
		return map[string]any{"projects": nodes(list...)}, nil
	case strings.Contains(query, "projects(first: 50"):
		list := []any{f.project()}
		for _, ep := range f.extraProjects {
			list = append(list, map[string]any{
				"id": ep.id, "name": ep.name, "slugId": ep.slugID, "state": ep.state,
				"url": ep.url, "updatedAt": ep.updatedAt, "lead": rawLeadNode(ep.lead), "labels": f.projectLabelNodes(ep.labels),
			})
		}
		return map[string]any{"projects": nodes(list...)}, nil
	case strings.Contains(query, "bySlug: projects"):
		ref := str("ref")
		if ref == planSlug {
			return map[string]any{"bySlug": nodes(f.project())}, nil
		}
		for _, ep := range f.extraProjects {
			if ep.slugID == ref {
				return map[string]any{"bySlug": nodes(map[string]any{
					"id": ep.id, "name": ep.name, "slugId": ep.slugID, "state": ep.state,
					"url": ep.url, "content": "", "updatedAt": ep.updatedAt, "lead": rawLeadNode(ep.lead), "teams": nodes(),
					"labels": f.projectLabelNodes(ep.labels),
				})}, nil
			}
		}
		return map[string]any{"bySlug": nodes()}, nil
	case strings.Contains(query, "projectLabels("):
		seen := map[string]linear.ProjectLabel{}
		for _, wl := range f.workspaceLabels {
			seen[wl.ID] = wl
		}
		for _, l := range f.labels {
			id := "pl-" + strings.ToLower(l)
			if _, ok := seen[id]; !ok {
				seen[id] = linear.ProjectLabel{ID: id, Name: l}
			}
		}
		for _, ep := range f.extraProjects {
			for _, l := range ep.labels {
				id := "pl-" + strings.ToLower(l)
				if _, ok := seen[id]; !ok {
					seen[id] = linear.ProjectLabel{ID: id, Name: l}
				}
			}
		}
		all := make([]any, 0, len(seen))
		for _, wl := range seen {
			all = append(all, wl)
		}
		return map[string]any{"projectLabels": nodes(all...)}, nil
	case strings.Contains(query, "projectLabelCreate("):
		name, _ := input["name"].(string)
		color, _ := input["color"].(string)
		lbl := linear.ProjectLabel{ID: "pl-" + strings.ToLower(name), Name: name, Color: color}
		f.workspaceLabels = append(f.workspaceLabels, lbl)
		return map[string]any{"projectLabelCreate": map[string]any{"success": true, "projectLabel": lbl}}, nil
	case strings.Contains(query, "comments(filter:"):
		if strings.Contains(query, "p0_project:") {
			out := map[string]any{}
			for i := 0; ; i++ {
				rawID, ok := vars[fmt.Sprintf("id%d", i)]
				if !ok {
					break
				}
				id, _ := rawID.(string)
				rev := f.clock
				if id != "proj-1" {
					for _, ep := range f.extraProjects {
						if ep.id == id {
							rev = ep.updatedAt
							break
						}
					}
				}
				out[fmt.Sprintf("p%d_project", i)] = map[string]any{"updatedAt": rev}
				out[fmt.Sprintf("p%d_issues", i)] = nodes()
				out[fmt.Sprintf("p%d_comments", i)] = nodes()
			}
			return out, nil
		}
		return map[string]any{"project": map[string]any{"updatedAt": f.clock}, "issues": nodes(), "comments": nodes()}, nil
	case strings.Contains(query, "project(id: $id)"):
		id := str("id")
		if id == "proj-1" {
			return map[string]any{"project": f.project()}, nil
		}
		for _, ep := range f.extraProjects {
			if ep.id == id {
				return map[string]any{"project": map[string]any{
					"id": ep.id, "name": ep.name, "slugId": ep.slugID, "state": ep.state,
					"url": ep.url, "content": "", "updatedAt": ep.updatedAt, "lead": rawLeadNode(ep.lead), "teams": nodes(),
					"labels": f.projectLabelNodes(ep.labels),
				}}, nil
			}
		}
		return nil, errors.New("Entity not found: Project")
	case strings.Contains(query, "issues(filter:"):
		f.graphRequests++
		pid := str("pid")
		src := f.issues
		if pid != "" && pid != "proj-1" {
			found := false
			for _, ep := range f.extraProjects {
				if ep.id == pid {
					if ep.failGraph {
						return nil, errors.New("upstream graph failure")
					}
					src = ep.issues
					found = true
					break
				}
			}
			if !found {
				src = nil
			}
		}
		var all []any
		for _, iss := range src {
			all = append(all, f.rawIssue(iss))
		}
		page := nodes(all...)
		page["pageInfo"] = map[string]any{"hasNextPage": false, "endCursor": ""}
		return map[string]any{"issues": page}, nil
	case strings.Contains(query, "issue(id: $id)"):
		iss := f.issue(str("id"))
		if iss == nil {
			return nil, errors.New("Entity not found: Issue")
		}
		return map[string]any{"issue": f.rawIssue(iss)}, nil
	case strings.Contains(query, "team(id: $id)"):
		var states []any
		for _, s := range fakeStates {
			states = append(states, map[string]any{"id": "st-" + s, "name": s, "type": "unstarted"})
		}
		return map[string]any{"team": map[string]any{"id": "team-1", "key": "SHL", "states": nodes(states...), "labels": nodes()}}, nil
	case strings.Contains(query, "commentCreate"):
		issueID, _ := input["issueId"].(string)
		body, _ := input["body"].(string)
		iss := f.issue(issueID)
		iss.comments = append(iss.comments, body)
		f.clock = f.clock.Add(time.Second)
		f.writes = append(f.writes, "comment "+iss.key)
		return map[string]any{"commentCreate": map[string]any{"success": true, "comment": map[string]any{"id": "c-new", "body": body, "createdAt": f.clock, "updatedAt": f.clock}}}, nil
	case strings.Contains(query, "projectUpdate"):
		if content, ok := input["content"].(string); ok {
			f.content = content
			f.clock = f.clock.Add(time.Second)
			f.writes = append(f.writes, "map")
		}
		if rawIDs, ok := input["labelIds"].([]any); ok {
			pid := str("id")
			var names []string
			for _, raw := range rawIDs {
				idStr, _ := raw.(string)
				name := strings.TrimPrefix(idStr, "pl-")
				for _, wl := range f.workspaceLabels {
					if wl.ID == idStr {
						name = wl.Name
						break
					}
				}
				names = append(names, name)
			}
			if pid == "proj-1" {
				f.labels = names
			} else {
				for i := range f.extraProjects {
					if f.extraProjects[i].id == pid {
						f.extraProjects[i].labels = names
						break
					}
				}
			}
			f.clock = f.clock.Add(time.Second)
			f.writes = append(f.writes, "labels "+pid)
		}
		return map[string]any{"projectUpdate": map[string]any{"success": true}}, nil
	case strings.Contains(query, "issueUpdate"):
		iss := f.issue(str("id"))
		stateID, _ := input["stateId"].(string)
		iss.state = strings.TrimPrefix(stateID, "st-")
		f.clock = f.clock.Add(time.Second)
		f.writes = append(f.writes, "state "+iss.key+" "+iss.state)
		return map[string]any{"issueUpdate": map[string]any{"success": true, "issue": f.rawIssue(iss)}}, nil
	}
	return nil, fmt.Errorf("unexpected query: %s", query)
}

func (f *fakeLinearAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.mu.Lock()
	hook := f.onRequest
	f.onRequest = nil
	silent := f.silent
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	if silent != nil {
		select {
		case <-silent:
		case <-r.Context().Done():
			return
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	if !f.rateLimitReset.IsZero() {
		w.Header().Set("X-RateLimit-Requests-Limit", "2500")
		w.Header().Set("X-RateLimit-Requests-Remaining", "0")
		w.Header().Set("X-RateLimit-Requests-Reset", strconv.FormatInt(f.rateLimitReset.UnixMilli(), 10))
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"errors": []any{map[string]any{"message": "Rate limit exceeded", "extensions": map[string]any{"code": "RATELIMITED"}}},
		})
		return
	}
	for marker := range f.fail {
		if strings.Contains(req.Query, marker) {
			delete(f.fail, marker)
			// The body echoes the key, as a proxy error page might.
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = fmt.Fprintf(w, "upstream broke for %s", r.Header.Get("Authorization"))
			return
		}
	}
	data, err := f.answer(req.Query, req.Variables)
	if err != nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": err.Error()}}})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

// planTmux is the fake tmux state behind the plan seams.
type planTmux struct {
	mu       sync.Mutex
	bindings map[string]string
	windows  map[string][]tmux.PlanIssueWindow
	listErr  map[string]error
}

func (p *planTmux) setWindows(server string, w ...tmux.PlanIssueWindow) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.windows[server] = w
}

type planSpawner struct {
	mu    sync.Mutex
	tmux  *planTmux
	calls []riff.Options
	// result and err replace the default success when result is set.
	result *riff.Result
	err    error
}

func (p *planSpawner) Spawn(_ context.Context, opts riff.Options) (riff.Result, error) {
	// Long enough for a second request to reach the issue lock.
	time.Sleep(20 * time.Millisecond)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, opts)
	if p.result != nil && p.err != nil {
		return *p.result, p.err
	}
	// The engine links the window to the plan issue as it creates it.
	if opts.PlanIssue != "" {
		p.tmux.mu.Lock()
		p.tmux.windows[opts.Server] = append(p.tmux.windows[opts.Server], tmux.PlanIssueWindow{WindowID: "@9", Session: "main", Name: "riff-x", IssueKey: opts.PlanIssue})
		p.tmux.mu.Unlock()
	}
	if p.result != nil {
		return *p.result, nil
	}
	return riff.Result{Server: opts.Server, Session: opts.Session, WindowName: "riff-x", WindowID: "@9", PaneID: "%9"}, nil
}

func (p *planSpawner) spawned() []riff.Options {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls)
}

type planRig struct {
	router  chi.Router
	srv     *Server
	linear  *fakeLinearAPI
	tmux    *planTmux
	ops     *mockTmuxOps
	riff    *planSpawner
	fetcher *mockSessionFetcher
	cronDir string
	wakePath string
	// key is the stored Linear key; "" means none.
	key  string
	logs *syncBuffer
}

// syncBuffer collects log output written from several goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newPlanRig(t *testing.T) *planRig {
	t.Helper()
	cronDir := t.TempDir()
	t.Setenv("RK_CONFIG_DIR", t.TempDir())
	rig := &planRig{
		linear:   newFakeLinearAPI(),
		tmux:     &planTmux{bindings: map[string]string{"work": planSlug}, windows: map[string][]tmux.PlanIssueWindow{}, listErr: map[string]error{}},
		ops:      &mockTmuxOps{listServersResult: []string{"work", "spare"}},
		fetcher:  &mockSessionFetcher{},
		cronDir:  cronDir,
		wakePath: filepath.Join(cronDir, "host.wake"),
		key:      planKey,
		logs:     &syncBuffer{},
	}
	t.Cleanup(func() {
		if logs := rig.logs.String(); strings.Contains(logs, planKey) {
			t.Errorf("the Linear key was logged: %s", logs)
		}
	})
	rig.riff = &planSpawner{tmux: rig.tmux}
	gql := httptest.NewServer(rig.linear)
	t.Cleanup(gql.Close)

	router, srv := NewTestRouterWithRiffAndServer(slog.New(slog.NewTextHandler(rig.logs, nil)), rig.fetcher, rig.ops, rig.riff, "test-host")
	rig.router, rig.srv = router, srv
	srv.cronDirFn = func() (string, error) { return rig.cronDir, nil }
	srv.hostWakePathFn = func() (string, error) { return rig.wakePath, nil }
	srv.plans.cronTicker = func() bool { return true }
	srv.hop = planHop{}
	srv.SetPlanLinear(func() (PlanLinear, error) {
		if rig.key == "" {
			return nil, linear.ErrNoAPIKey
		}
		return linear.NewClient(rig.key,
			linear.WithEndpoint(gql.URL),
			linear.WithRateLimitGovernor(srv.PlanGovernor()),
			linear.WithClientClock(srv.now),
		)
	})
	srv.plans.boundProject = func(_ context.Context, server string) (string, error) {
		rig.tmux.mu.Lock()
		defer rig.tmux.mu.Unlock()
		return rig.tmux.bindings[server], nil
	}
	srv.plans.bindProject = func(_ context.Context, server, slug string) error {
		rig.tmux.mu.Lock()
		defer rig.tmux.mu.Unlock()
		rig.tmux.bindings[server] = slug
		return nil
	}
	srv.plans.issueWindows = func(_ context.Context, server string) ([]tmux.PlanIssueWindow, error) {
		rig.tmux.mu.Lock()
		defer rig.tmux.mu.Unlock()
		return slices.Clone(rig.tmux.windows[server]), rig.tmux.listErr[server]
	}
	srv.plans.listServers = rig.ops.ListServers
	srv.plans.paneWindow = func(context.Context, string, string) (string, error) { return "@9", nil }
	srv.plans.operatorRoot = func(context.Context, string) (string, error) { return "/op/root", nil }
	srv.plans.operatorAttempts = func() ([]operator.Attempt, error) { return nil, nil }
	srv.plans.prs = prstatus.NewCollector(time.Hour)
	return rig
}

// planHop is a registry that knows no repo, so resolution falls back to the
// operator root.
type planHop struct{ HopOps }

func (planHop) List(context.Context) (hop.ListResult, error) {
	return hop.ListResult{Status: hop.StatusUnconfigured}, nil
}

func (r *planRig) do(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	r.router.ServeHTTP(rec, req)
	raw := rec.Body.String()
	if strings.Contains(raw, planKey) {
		t.Fatalf("%s %s leaked the Linear key: %s", method, path, raw)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%s %s: status %d, body %q", method, path, rec.Code, raw)
	}
	return rec.Code, out
}
