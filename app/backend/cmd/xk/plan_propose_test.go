package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"hexokit/internal/linear"
)

type proposeFakeLinear struct {
	mu           sync.Mutex
	issues       map[string]map[string]any
	createdInput map[string]any
	createCalls  int
	relations    [][2]string
}

func newProposeFakeLinear() *proposeFakeLinear {
	return &proposeFakeLinear{
		issues: map[string]map[string]any{
			"SHL-12": {
				"id": "iss-12", "identifier": "SHL-12", "title": "Upstream", "url": "https://linear.app/shllai/issue/SHL-12",
				"updatedAt": "2026-12-26T00:00:00Z", "team": map[string]any{"id": "t1", "key": "SHL"},
				"state": map[string]any{"id": "st-done", "name": "Done", "type": "completed"},
				"children": map[string]any{"nodes": []any{}}, "labels": map[string]any{"nodes": []any{}},
				"relations": map[string]any{"nodes": []any{}}, "inverseRelations": map[string]any{"nodes": []any{}}, "comments": map[string]any{"nodes": []any{}},
			},
			"SHL-13": {
				"id": "iss-13", "identifier": "SHL-13", "title": "Parent", "url": "https://linear.app/shllai/issue/SHL-13",
				"updatedAt": "2026-12-26T00:00:00Z", "team": map[string]any{"id": "t1", "key": "SHL"},
				"state": map[string]any{"id": "st-prog", "name": "In Progress", "type": "started"},
				"children": map[string]any{"nodes": []any{}}, "labels": map[string]any{"nodes": []any{}},
				"relations": map[string]any{"nodes": []any{}}, "inverseRelations": map[string]any{"nodes": []any{}}, "comments": map[string]any{"nodes": []any{}},
			},
			"SHL-20": {
				"id": "iss-20", "identifier": "SHL-20", "title": "Downstream", "url": "https://linear.app/shllai/issue/SHL-20",
				"updatedAt": "2026-12-26T00:00:00Z", "team": map[string]any{"id": "t1", "key": "SHL"},
				"state": map[string]any{"id": "st-backlog", "name": "Backlog", "type": "backlog"},
				"children": map[string]any{"nodes": []any{}}, "labels": map[string]any{"nodes": []any{}},
				"relations": map[string]any{"nodes": []any{}}, "inverseRelations": map[string]any{"nodes": []any{}}, "comments": map[string]any{"nodes": []any{}},
			},
		},
	}
}

func (f *proposeFakeLinear) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	reply := func(data map[string]any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": data}) }
	fail := func(msg string) { _ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": msg}}}) }

	q := body.Query
	switch {
	case strings.Contains(q, "bySlug:"):
		reply(map[string]any{"bySlug": map[string]any{"nodes": []any{map[string]any{
			"id": "p1", "name": "Plan to Plan", "slugId": "573761b6c268", "state": "started",
			"url": "https://linear.app/shllai/project/p-573761b6c268", "updatedAt": "2026-12-26T00:00:00Z",
			"teams": map[string]any{"nodes": []any{map[string]any{"id": "t1", "key": "SHL", "name": "Shll"}}},
		}}}})
	case strings.Contains(q, "team(id:"):
		reply(map[string]any{"team": map[string]any{
			"id": "t1", "key": "SHL",
			"states": map[string]any{"nodes": []any{
				map[string]any{"id": "st-backlog", "name": "Backlog", "type": "backlog"},
				map[string]any{"id": "st-ready", "name": "Ready", "type": "unstarted"},
			}},
			"labels": map[string]any{"nodes": []any{
				map[string]any{"id": "lbl-build", "name": "build", "parent": map[string]any{"id": "grp-kind", "name": "kind"}},
				map[string]any{"id": "lbl-hexokit", "name": "hexokit", "parent": map[string]any{"id": "grp-repo", "name": "repo"}},
			}},
		}})
	case strings.Contains(q, "issue(id:"):
		id, _ := body.Variables["id"].(string)
		iss, ok := f.issues[strings.ToUpper(id)]
		if !ok {
			fail("Entity not found: Issue")
			return
		}
		reply(map[string]any{"issue": iss})
	case strings.Contains(q, "issueCreate"):
		input, _ := body.Variables["input"].(map[string]any)
		f.createCalls++
		f.createdInput = input
		reply(map[string]any{"issueCreate": map[string]any{
			"success": true,
			"issue": map[string]any{
				"id": "iss-99", "identifier": "SHL-99", "title": input["title"], "description": input["description"],
				"url": "https://linear.app/shllai/issue/SHL-99", "updatedAt": "2026-12-26T00:00:00Z",
				"team": map[string]any{"id": "t1", "key": "SHL"},
				"state": map[string]any{"id": input["stateId"], "name": "Backlog", "type": "backlog"},
				"parent": map[string]any{"id": input["parentId"], "identifier": "SHL-13"},
				"labels": map[string]any{"nodes": []any{
					map[string]any{"name": "build", "parent": map[string]any{"name": "kind"}},
					map[string]any{"name": "hexokit", "parent": map[string]any{"name": "repo"}},
				}},
			},
		}})
	case strings.Contains(q, "issueRelationCreate"):
		input, _ := body.Variables["input"].(map[string]any)
		src, _ := input["issueId"].(string)
		dst, _ := input["relatedIssueId"].(string)
		f.relations = append(f.relations, [2]string{src, dst})
		relID := "rel-" + src + "-" + dst
		reply(map[string]any{"issueRelationCreate": map[string]any{
			"success": true, "issueRelation": map[string]any{"id": relID},
		}})
	default:
		fail("unexpected query: " + q)
	}
}

func TestPlanPropose_BacklogOnlyAndAtomicEdges(t *testing.T) {
	fake := newProposeFakeLinear()
	keyPath, _ := setupPlanTestSeams(t, fake.ServeHTTP)
	if err := linear.WriteKey(keyPath, "lin_api_file_key_123456"); err != nil {
		t.Fatal(err)
	}

	out, err := runPlanCLI(t, "Detailed markdown body.\n",
		"propose", "573761b6c268",
		"--title", "Split parser",
		"--kind", "build",
		"--repo", "hexokit",
		"--parent", "shl-13",
		"--desc", "-",
		"--blocked-by", "shl-12",
		"--blocks", "SHL-20,shl-20",
		"--json",
	)
	if err != nil {
		t.Fatalf("propose failed: %v (%s)", err, out)
	}
	if fake.createCalls != 1 || fake.createdInput["stateId"] != "st-backlog" || fake.createdInput["parentId"] != "iss-13" {
		t.Fatalf("unexpected CreateIssue input: calls=%d input=%+v", fake.createCalls, fake.createdInput)
	}
	if fake.createdInput["description"] != "Detailed markdown body." {
		t.Fatalf("desc = %q", fake.createdInput["description"])
	}
	wantRels := [][2]string{{"iss-99", "iss-20"}, {"iss-12", "iss-99"}}
	if len(fake.relations) != 2 || fake.relations[0] != wantRels[0] || fake.relations[1] != wantRels[1] {
		t.Fatalf("relations = %+v, want %+v", fake.relations, wantRels)
	}

	var doc struct {
		OK     bool              `json:"ok"`
		Result planProposeResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, out)
	}
	if !doc.OK || doc.Result.Issue.Identifier != "SHL-99" || doc.Result.Issue.StateName != "Backlog" || doc.Result.Parent != "SHL-13" {
		t.Fatalf("unexpected JSON result: %+v", doc)
	}
	if len(doc.Result.Blocks) != 1 || doc.Result.Blocks[0] != "SHL-20" || len(doc.Result.BlockedBy) != 1 || doc.Result.BlockedBy[0] != "SHL-12" || len(doc.Result.RelationIDs) != 2 {
		t.Fatalf("unexpected edges in JSON: %+v", doc.Result)
	}
}

func TestPlanPropose_RejectsStateFlagAndValidationBeforeCreateIssue(t *testing.T) {
	fake := newProposeFakeLinear()
	keyPath, _ := setupPlanTestSeams(t, fake.ServeHTTP)
	if err := linear.WriteKey(keyPath, "lin_api_file_key_123456"); err != nil {
		t.Fatal(err)
	}

	t.Run("no --state flag exposed", func(t *testing.T) {
		if f := newPlanProposeCmd().Flags().Lookup("state"); f != nil {
			t.Fatal("propose must NOT expose a --state flag")
		}
	})

	t.Run("missing title", func(t *testing.T) {
		_, err := runPlanCLI(t, "", "propose", "573761b6c268")
		var ue *exitCodeError
		if !errors.As(err, &ue) || ue.code != exitUsage {
			t.Fatalf("err = %v, want usage error", err)
		}
	})

	t.Run("contradictory blocks and blocked-by", func(t *testing.T) {
		_, err := runPlanCLI(t, "", "propose", "573761b6c268", "--title", "X", "--blocks", "SHL-12", "--blocked-by", "shl-12")
		var ue *exitCodeError
		if !errors.As(err, &ue) || ue.code != exitUsage {
			t.Fatalf("err = %v, want usage error", err)
		}
	})

	t.Run("nonexistent edge key fails before CreateIssue", func(t *testing.T) {
		_, err := runPlanCLI(t, "", "propose", "573761b6c268", "--title", "X", "--blocks", "SHL-999")
		if err == nil {
			t.Fatal("expected error for nonexistent SHL-999")
		}
		if fake.createCalls != 0 {
			t.Fatalf("CreateIssue called %d times on invalid edge key (orphan created)", fake.createCalls)
		}
	})

	t.Run("nonexistent parent key fails before CreateIssue", func(t *testing.T) {
		_, err := runPlanCLI(t, "", "propose", "573761b6c268", "--title", "X", "--parent", "SHL-999")
		if err == nil {
			t.Fatal("expected error for nonexistent parent")
		}
		if fake.createCalls != 0 {
			t.Fatalf("CreateIssue called %d times on invalid parent (orphan created)", fake.createCalls)
		}
	})
}
