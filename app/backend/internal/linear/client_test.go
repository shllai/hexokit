package linear

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestClient_GetProjectGraph_PaginatedAndComplexitySafe(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "lin_api_test_123456" {
			t.Errorf("unexpected auth header: %q", r.Header.Get("Authorization"))
		}
		var req gqlRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode: %v", err)
		}
		queries = append(queries, req.Query)

		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.Query, "bySlug:"):
			_, _ = w.Write([]byte(`{"data":{"bySlug":{"nodes":[{
				"id":"proj-1","name":"Plan Machine","slugId":"573761b6c268","state":"started",
				"content":"## Policy\n* **authority:** ` + "`build`" + `\n* **default_repo:** ` + "`hexokit`" + `",
				"url":"https://linear.app/shllai/project/plan-to-plan-573761b6c268",
				"updatedAt":"2026-12-25T20:00:00Z",
				"teams":{"nodes":[{"id":"team-1","key":"SHL","name":"Shll"}]}
			}]}}}`))
		case strings.Contains(req.Query, "issues(filter:"):
			if req.Variables["after"] == nil {
				_, _ = w.Write([]byte(`{"data":{"issues":{
					"nodes":[{
						"id":"iss-1","identifier":"SHL-1","title":"Research","url":"https://linear.app/shllai/issue/SHL-1",
						"updatedAt":"2026-12-25T20:00:00Z",
						"team":{"id":"team-1","key":"SHL"},
						"state":{"id":"st-done","name":"Done","type":"completed"},
						"children":{"nodes":[]},
						"labels":{"nodes":[{"name":"research","parent":{"name":"kind"}}]},
						"relations":{"nodes":[{"id":"rel-1","type":"blocks","relatedIssue":{"id":"iss-2","identifier":"SHL-2"}}]},
						"inverseRelations":{"nodes":[]},
						"comments":{"nodes":[{"id":"cm-1","body":"## Result\nWebGL wins.","createdAt":"2026-12-25T20:00:00Z","updatedAt":"2026-12-25T20:00:00Z"}]}
					}],
					"pageInfo":{"hasNextPage":true,"endCursor":"cursor-1"}
				}}}`))
			} else {
				_, _ = w.Write([]byte(`{"data":{"issues":{
					"nodes":[{
						"id":"iss-2","identifier":"SHL-2","title":"Build viewport","url":"https://linear.app/shllai/issue/SHL-2",
						"updatedAt":"2026-12-25T20:05:00Z",
						"team":{"id":"team-1","key":"SHL"},
						"state":{"id":"st-todo","name":"Todo","type":"unstarted"},
						"children":{"nodes":[]},
						"labels":{"nodes":[{"name":"build","parent":{"name":"kind"}},{"name":"hexokit","parent":{"name":"repo"}}]},
						"relations":{"nodes":[]},
						"inverseRelations":{"nodes":[{"id":"rel-1","type":"blocks","issue":{"id":"iss-1","identifier":"SHL-1"}}]},
						"comments":{"nodes":[]}
					}],
					"pageInfo":{"hasNextPage":false,"endCursor":""}
				}}}`))
			}
		default:
			t.Fatalf("unexpected query: %s", req.Query)
		}
	}))
	defer srv.Close()

	c, err := NewClient("lin_api_test_123456", WithEndpoint(srv.URL))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	g, err := c.GetProjectGraph(context.Background(), "https://linear.app/shllai/project/plan-to-plan-573761b6c268/overview")
	if err != nil {
		t.Fatalf("GetProjectGraph: %v", err)
	}
	if len(g.Issues) != 2 {
		t.Fatalf("expected 2 paginated issues, got %d", len(g.Issues))
	}
	if g.Issues[0].Result == nil || !strings.Contains(g.Issues[0].Result.Body, "WebGL wins") {
		t.Fatalf("expected extracted ## Result on SHL-1, got %+v", g.Issues[0].Result)
	}
	if g.Issues[1].CanonicalState != StateReady || g.Issues[1].Repo != "hexokit" {
		t.Fatalf("expected Todo->Ready and repo=hexokit on SHL-2, got %+v", g.Issues[1])
	}
	// Verify frontier computes SHL-2 as AI_READY immediately.
	f := ComputeFrontier(g)
	if len(f.AIFrontier) != 1 || f.AIFrontier[0].Issue.Identifier != "SHL-2" {
		t.Fatalf("expected SHL-2 in AIFrontier, got %+v", f.AIFrontier)
	}
	if len(queries) != 3 {
		t.Fatalf("expected 3 queries (1 project + 2 issue pages), got %d", len(queries))
	}
}

func TestClient_EnsureTeamSchema_CreatesMissingOnly(t *testing.T) {
	createdStates := 0
	createdLabels := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.Query, "team(id:"):
			_, _ = w.Write([]byte(`{"data":{"team":{
				"id":"t1","key":"ENG",
				"states":{"nodes":[{"id":"s1","name":"Todo","type":"unstarted"}]},
				"labels":{"nodes":[{"id":"g1","name":"kind","isGroup":true},{"id":"l1","name":"build","isGroup":false,"parent":{"id":"g1","name":"kind"}}]}
			}}}`))
		case strings.Contains(req.Query, "workflowStateCreate"):
			createdStates++
			_, _ = w.Write([]byte(`{"data":{"workflowStateCreate":{"success":true}}}`))
		case strings.Contains(req.Query, "issueLabelCreate"):
			createdLabels++
			_, _ = w.Write([]byte(`{"data":{"issueLabelCreate":{"success":true,"issueLabel":{"id":"new-lbl"}}}}`))
		default:
			t.Fatalf("unexpected query: %s", req.Query)
		}
	}))
	defer srv.Close()

	c, _ := NewClient("lin_api_test_123456", WithEndpoint(srv.URL))
	res, err := c.EnsureTeamSchema(context.Background(), "t1")
	if err != nil {
		t.Fatalf("EnsureTeamSchema: %v", err)
	}
	if createdStates != 1 || len(res.CreatedStates) != 1 || res.CreatedStates[0] != StateNeedsInput {
		t.Fatalf("expected 1 created state (Needs Input), got %+v", res)
	}
	// build already existed; research, prototype, decision, gate created = 4.
	if createdLabels != 4 || len(res.CreatedLabels) != 4 {
		t.Fatalf("expected 4 created kind labels, got %d (%+v)", createdLabels, res.CreatedLabels)
	}
}

func TestClient_GetProjectRevision_NewestOfProjectIssueComment(t *testing.T) {
	var query string
	body := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		query = req.Query
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c, err := NewClient("lin_api_test_123456", WithEndpoint(srv.URL))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	for _, tc := range []struct{ name, project, issue, comment, want string }{
		{"issue newest", "2026-12-25T10:00:00Z", "2026-12-25T12:00:00Z", "2026-12-25T11:00:00Z", "2026-12-25T12:00:00Z"},
		{"comment newest", "2026-12-25T10:00:00Z", "2026-12-25T11:00:00Z", "2026-12-25T13:00:00Z", "2026-12-25T13:00:00Z"},
		{"project newest", "2026-12-25T14:00:00Z", "2026-12-25T11:00:00Z", "2026-12-25T13:00:00Z", "2026-12-25T14:00:00Z"},
	} {
		body = `{"data":{"project":{"updatedAt":"` + tc.project + `"},` +
			`"issues":{"nodes":[{"updatedAt":"` + tc.issue + `"}]},` +
			`"comments":{"nodes":[{"updatedAt":"` + tc.comment + `"}]}}}`
		got, err := c.GetProjectRevision(context.Background(), "proj-1")
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.Format(time.RFC3339) != tc.want {
			t.Errorf("%s: revision = %s, want %s", tc.name, got.Format(time.RFC3339), tc.want)
		}
	}
	// Issues stay a top-level connection (query complexity).
	if !strings.Contains(query, "issues(filter:") || strings.Contains(query, "project(id: $id) { updatedAt issues") {
		t.Errorf("unexpected probe shape: %s", query)
	}
}

// A proxy's error page reaches logs and responses, so only its start is kept,
// with the key redacted even where the cut would split it.
func TestClient_NonJSONErrorBodyIsTruncated(t *testing.T) {
	const key = "lin_api_test_123456"
	page := strings.Repeat("x", maxErrorBodyBytes-5) + key + strings.Repeat("é", 4000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(page))
	}))
	defer srv.Close()
	c, err := NewClient(key, WithEndpoint(srv.URL))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	_, err = c.Viewer(context.Background())
	if err == nil {
		t.Fatal("want an error")
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "linear HTTP 502: xxx") || len(msg) > maxErrorBodyBytes+40 || !utf8.ValidString(msg) {
		t.Errorf("error of %d bytes: %s", len(msg), msg)
	}
	if strings.Contains(msg, "lin_a") {
		t.Errorf("part of the key survived: %s", msg)
	}
}

func TestClient_UpdateProjectStatus_ResolvesAndCaches(t *testing.T) {
	statusQueries := 0
	var updates []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.Query, "projectStatuses("):
			statusQueries++
			_, _ = w.Write([]byte(`{"data":{"projectStatuses":{"nodes":[
				{"id":"ps-backlog","name":"Backlog","type":"backlog"},
				{"id":"ps-custom-started","name":"Testing","type":"started"},
				{"id":"ps-started","name":"In Progress","type":"started"},
				{"id":"ps-completed","name":"Completed","type":"completed"},
				{"id":"ps-canceled","name":"Canceled","type":"canceled"}
			]}}}`))
		case strings.Contains(req.Query, "projectUpdate("):
			updates = append(updates, req.Variables)
			_, _ = w.Write([]byte(`{"data":{"projectUpdate":{"success":true}}}`))
		default:
			t.Fatalf("unexpected query: %s", req.Query)
		}
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	c, err := NewClient(
		"lin_api_test_123456",
		WithEndpoint(srv.URL),
		WithProjectStatusesTTL(5*time.Minute),
		WithClientClock(func() time.Time { return now }),
	)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// First update fetches projectStatuses and prefers canonical "In Progress" over custom "Testing".
	if err := c.UpdateProjectStatus(context.Background(), "proj-1", ProjectStatusStarted); err != nil {
		t.Fatalf("UpdateProjectStatus(started): %v", err)
	}
	// Second update within TTL reuses cached projectStatuses (zero extra query).
	now = now.Add(2 * time.Minute)
	if err := c.UpdateProjectStatus(context.Background(), "proj-1", ProjectStatusCompleted); err != nil {
		t.Fatalf("UpdateProjectStatus(completed): %v", err)
	}
	if statusQueries != 1 {
		t.Fatalf("projectStatuses queries = %d, want 1 (cached)", statusQueries)
	}
	if len(updates) != 2 {
		t.Fatalf("projectUpdate calls = %d, want 2", len(updates))
	}
	in0 := updates[0]["input"].(map[string]any)
	in1 := updates[1]["input"].(map[string]any)
	if updates[0]["id"] != "proj-1" || in0["statusId"] != "ps-started" {
		t.Errorf("first projectUpdate = %+v, want id=proj-1 statusId=ps-started", updates[0])
	}
	if updates[1]["id"] != "proj-1" || in1["statusId"] != "ps-completed" {
		t.Errorf("second projectUpdate = %+v, want id=proj-1 statusId=ps-completed", updates[1])
	}

	// Advancing past TTL triggers a fresh projectStatuses query.
	now = now.Add(4 * time.Minute)
	if err := c.UpdateProjectStatus(context.Background(), "proj-1", ProjectStatusStarted); err != nil {
		t.Fatalf("UpdateProjectStatus after TTL: %v", err)
	}
	if statusQueries != 2 {
		t.Fatalf("projectStatuses queries after TTL = %d, want 2", statusQueries)
	}
}

func TestClient_UpdateProjectStatus_ErrorsAndFallbackName(t *testing.T) {
	updateSuccess := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.Query, "projectStatuses("):
			_, _ = w.Write([]byte(`{"data":{"projectStatuses":{"nodes":[
				{"id":"ps-custom","name":"Executing","type":"started"}
			]}}}`))
		case strings.Contains(req.Query, "projectUpdate("):
			if updateSuccess {
				_, _ = w.Write([]byte(`{"data":{"projectUpdate":{"success":true}}}`))
			} else {
				_, _ = w.Write([]byte(`{"data":{"projectUpdate":{"success":false}}}`))
			}
		default:
			t.Fatalf("unexpected query: %s", req.Query)
		}
	}))
	defer srv.Close()

	c, err := NewClient("lin_api_test_123456", WithEndpoint(srv.URL))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// Falls back to first matching status when canonical name isn't present.
	if err := c.UpdateProjectStatus(context.Background(), "proj-1", ProjectStatusStarted); err != nil {
		t.Fatalf("fallback started status failed: %v", err)
	}
	// Missing status type in workspace returns descriptive error.
	if err := c.UpdateProjectStatus(context.Background(), "proj-1", ProjectStatusCompleted); err == nil || !strings.Contains(err.Error(), "completed") {
		t.Fatalf("expected missing completed status error, got %v", err)
	}
	// Invalid status type fails before hitting network.
	if err := c.UpdateProjectStatus(context.Background(), "proj-1", ProjectStatusType("bogus")); err == nil {
		t.Fatal("expected invalid status type error")
	}
	// Empty projectID fails validation.
	if err := c.UpdateProjectStatus(context.Background(), "   ", ProjectStatusStarted); err == nil {
		t.Fatal("expected empty projectID error")
	}
	// projectUpdate returning success=false fails.
	updateSuccess = false
	if err := c.UpdateProjectStatus(context.Background(), "proj-1", ProjectStatusStarted); err == nil || !strings.Contains(err.Error(), "success=false") {
		t.Fatalf("expected success=false error, got %v", err)
	}
}

func TestClient_GetProject_PrefersStatusTypeOverLegacyState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.Query, "bySlug:"):
			_, _ = w.Write([]byte(`{"data":{"bySlug":{"nodes":[{
				"id":"proj-1","name":"Custom","slugId":"abc123def456",
				"state":"executing",
				"status":{"id":"ps-1","name":"Executing","type":"started"},
				"url":"https://linear.app/shllai/project/custom-abc123def456",
				"updatedAt":"2026-12-27T10:00:00Z",
				"teams":{"nodes":[{"id":"team-1","key":"SHL","name":"Shll"}]}
			}]}}}`))
		case strings.Contains(req.Query, "projects(first:"):
			_, _ = w.Write([]byte(`{"data":{"projects":{"nodes":[{
				"id":"proj-1","name":"Custom","slugId":"abc123def456",
				"state":"executing",
				"status":{"id":"ps-1","name":"Executing","type":"started"},
				"url":"https://linear.app/shllai/project/custom-abc123def456",
				"updatedAt":"2026-12-27T10:00:00Z"
			}]}}}`))
		default:
			t.Fatalf("unexpected query: %s", req.Query)
		}
	}))
	defer srv.Close()

	c, _ := NewClient("lin_api_test_123456", WithEndpoint(srv.URL))
	proj, err := c.GetProject(context.Background(), "abc123def456")
	if err != nil {
		t.Fatalf("GetProject: %v", err)
	}
	if proj.State != string(ProjectStatusStarted) {
		t.Errorf("GetProject State = %q, want %q", proj.State, ProjectStatusStarted)
	}
	list, err := c.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("ListProjects: %v", err)
	}
	if len(list) != 1 || list[0].State != string(ProjectStatusStarted) {
		t.Errorf("ListProjects = %+v, want State=%q", list, ProjectStatusStarted)
	}
}

func TestClient_GetProjectRevisions_BatchesAliasedQueryAndChunks(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Minute)
	t2 := t0.Add(5 * time.Minute)

	var reqCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqCount++
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if !strings.Contains(body.Query, "p0_project:") {
			// Single-ID path delegates to GetProjectRevision.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"project":  map[string]any{"updatedAt": t0},
					"issues":   map[string]any{"nodes": []any{}},
					"comments": map[string]any{"nodes": []any{}},
				},
			})
			return
		}
		data := map[string]any{}
		for i := 0; ; i++ {
			idKey := fmt.Sprintf("id%d", i)
			rawID, ok := body.Variables[idKey]
			if !ok {
				break
			}
			id, _ := rawID.(string)
			pTime, iTime, cTime := t0, t0, t0
			if id == "proj-2" {
				iTime = t1
			}
			if id == "proj-4" {
				cTime = t2
			}
			data[fmt.Sprintf("p%d_project", i)] = map[string]any{"updatedAt": pTime}
			data[fmt.Sprintf("p%d_issues", i)] = map[string]any{"nodes": []any{map[string]any{"updatedAt": iTime}}}
			data[fmt.Sprintf("p%d_comments", i)] = map[string]any{"nodes": []any{map[string]any{"updatedAt": cTime}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()

	c, err := NewClient("lin_api_test_123456", WithEndpoint(srv.URL))
	if err != nil {
		t.Fatal(err)
	}

	// 0 IDs -> 0 HTTP requests.
	revs, err := c.GetProjectRevisions(context.Background(), nil)
	if err != nil || len(revs) != 0 || reqCount != 0 {
		t.Fatalf("0 IDs: revs=%v err=%v reqCount=%d", revs, err, reqCount)
	}

	// 1 ID -> delegates to single GetProjectRevision.
	revs, err = c.GetProjectRevisions(context.Background(), []string{"proj-0"})
	if err != nil || !revs["proj-0"].Equal(t0) || reqCount != 1 {
		t.Fatalf("1 ID: revs=%v err=%v reqCount=%d", revs, err, reqCount)
	}

	// 5 IDs (with duplicate) -> exactly 1 batched HTTP request.
	reqCount = 0
	revs, err = c.GetProjectRevisions(context.Background(), []string{"proj-0", "proj-1", "proj-2", "proj-3", "proj-4", "proj-2"})
	if err != nil {
		t.Fatalf("5 IDs: %v", err)
	}
	if reqCount != 1 {
		t.Fatalf("5 IDs sent %d HTTP requests, want 1", reqCount)
	}
	if !revs["proj-0"].Equal(t0) || !revs["proj-2"].Equal(t1) || !revs["proj-4"].Equal(t2) {
		t.Fatalf("unexpected batched revisions: %v", revs)
	}

	// 18 IDs -> 2 chunked HTTP requests (15 + 3).
	reqCount = 0
	var many []string
	for i := 0; i < 18; i++ {
		many = append(many, fmt.Sprintf("p-%02d", i))
	}
	revs, err = c.GetProjectRevisions(context.Background(), many)
	if err != nil || len(revs) != 18 || reqCount != 2 {
		t.Fatalf("18 IDs: len=%d err=%v reqCount=%d, want len=18 reqCount=2", len(revs), err, reqCount)
	}
}

func TestClient_Viewer_FetchesOrganization(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotQuery = req.Query
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"viewer":{
			"id":"user-1","name":"Sahil","email":"sahil@shll.ai",
			"organization":{"id":"org-1","urlKey":"ShllAI","name":"shll.ai"}
		}}}`))
	}))
	defer srv.Close()

	c, err := NewClient("lin_api_test_123456", WithEndpoint(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	v, err := c.Viewer(context.Background())
	if err != nil {
		t.Fatalf("Viewer: %v", err)
	}
	if !strings.Contains(gotQuery, "organization") || !strings.Contains(gotQuery, "urlKey") {
		t.Errorf("Viewer query missing organization { id urlKey name }: %s", gotQuery)
	}
	if v.ID != "user-1" || v.Email != "sahil@shll.ai" {
		t.Errorf("unexpected viewer: %+v", v)
	}
	if v.Organization == nil || v.Organization.ID != "org-1" || v.Organization.URLKey != "shllai" || v.Organization.Name != "shll.ai" {
		t.Fatalf("unexpected organization: %+v", v.Organization)
	}
}
