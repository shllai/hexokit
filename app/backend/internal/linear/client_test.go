package linear

import (
	"context"
	"encoding/json"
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
