package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"hexokit/internal/linear"
	"hexokit/internal/operator"
)

const clearSlug = "573761b6c268"

type clearIssue struct {
	key, kind, state, description string
	blocks, blockedBy             []string
	comments                      []string
}

// clearLinear is an in-memory Linear endpoint holding one plan.
type clearLinear struct {
	mu      sync.Mutex
	content string
	issues  []*clearIssue
	writes  []string
	// fail makes the next mutation of that name fail once.
	fail map[string]bool
}

var clearStates = map[string]string{
	"s-ready": "Ready", "s-needs": "Needs Input", "s-prog": "In Progress",
	"s-done": "Done", "s-cancel": "Canceled",
}

func newClearLinear() *clearLinear {
	return &clearLinear{
		content: "## Goal\nShip it.\n",
		fail:    map[string]bool{},
		issues: []*clearIssue{
			{
				key: "SHL-105", kind: "decision", state: "Needs Input", blocks: []string{"SHL-107"},
				description: "## Question\nWhich switching model?\n\n## Options\n1. **Ship both** — badges stay, Cmd+K jumps\n2. **Sidebar only** — simpler\n\nRecommendation: Ship both\n",
			},
			{key: "SHL-106", kind: "gate", state: "Needs Input", description: "Approve the \x1b[31mrollout"},
			{key: "SHL-107", kind: "build", state: "Ready", blockedBy: []string{"SHL-105"}},
		},
	}
}

func (f *clearLinear) node(i *clearIssue) map[string]any {
	stateID := ""
	for id, name := range clearStates {
		if name == i.state {
			stateID = id
		}
	}
	relations := []map[string]any{}
	for _, k := range i.blocks {
		relations = append(relations, map[string]any{"id": "r" + k, "type": "blocks", "relatedIssue": map[string]any{"id": "id-" + k, "identifier": k}})
	}
	inverse := []map[string]any{}
	for _, k := range i.blockedBy {
		inverse = append(inverse, map[string]any{"id": "r" + k, "type": "blocks", "issue": map[string]any{"id": "id-" + k, "identifier": k}})
	}
	comments := []map[string]any{}
	for _, body := range i.comments {
		comments = append(comments, map[string]any{"id": "cm", "body": body, "createdAt": "2026-12-25T21:00:00Z", "updatedAt": "2026-12-25T21:00:00Z"})
	}
	return map[string]any{
		"id": "id-" + i.key, "identifier": i.key, "title": "Title " + i.key, "description": i.description,
		"url": "https://linear.app/shllai/issue/" + i.key, "updatedAt": "2026-12-25T20:00:00Z",
		"team": map[string]any{"id": "t1", "key": "SHL"}, "state": map[string]any{"id": stateID, "name": i.state, "type": "unstarted"},
		"children":  map[string]any{"nodes": []any{}},
		"labels":    map[string]any{"nodes": []any{map[string]any{"name": i.kind, "parent": map[string]any{"name": "kind"}}}},
		"relations": map[string]any{"nodes": relations}, "inverseRelations": map[string]any{"nodes": inverse},
		"comments": map[string]any{"nodes": comments},
	}
}

func (f *clearLinear) find(ref string) *clearIssue {
	for _, i := range f.issues {
		if i.key == ref || "id-"+i.key == ref {
			return i
		}
	}
	return nil
}

func (f *clearLinear) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var body struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	q := body.Query
	project := map[string]any{
		"id": "p1", "name": "Plan Machine", "slugId": clearSlug, "content": f.content,
		"url": "https://linear.app/shllai/project/p-" + clearSlug, "updatedAt": "2026-12-25T20:00:00Z",
		"teams": map[string]any{"nodes": []any{map[string]any{"id": "t1", "key": "SHL", "name": "Shll"}}},
	}
	reply := func(data map[string]any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": data}) }
	mutation := func(name string) bool {
		if f.fail[name] {
			delete(f.fail, name)
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": name + " refused"}}})
			return false
		}
		f.writes = append(f.writes, name)
		return true
	}
	input, _ := body.Variables["input"].(map[string]any)
	switch {
	case strings.Contains(q, "bySlug:"):
		reply(map[string]any{"bySlug": map[string]any{"nodes": []any{project}}})
	case strings.Contains(q, "issues(filter:"):
		nodes := []any{}
		for _, i := range f.issues {
			nodes = append(nodes, f.node(i))
		}
		reply(map[string]any{"issues": map[string]any{"nodes": nodes, "pageInfo": map[string]any{"hasNextPage": false}}})
	case strings.Contains(q, "commentCreate"):
		if !mutation("comment") {
			return
		}
		id, _ := input["issueId"].(string)
		text, _ := input["body"].(string)
		issue := f.find(id)
		issue.comments = append(issue.comments, text)
		reply(map[string]any{"commentCreate": map[string]any{"success": true, "comment": map[string]any{"id": "cm", "body": text}}})
	case strings.Contains(q, "projectUpdate"):
		if mutation("map") {
			if c, ok := input["content"].(string); ok {
				f.content = c
			}
			reply(map[string]any{"projectUpdate": map[string]any{"success": true}})
		}
	case strings.Contains(q, "issueUpdate"):
		if !mutation("state") {
			return
		}
		id, _ := body.Variables["id"].(string)
		stateID, _ := input["stateId"].(string)
		issue := f.find(id)
		issue.state = clearStates[stateID]
		reply(map[string]any{"issueUpdate": map[string]any{"success": true, "issue": f.node(issue)}})
	case strings.Contains(q, "issue(id:"):
		ref, _ := body.Variables["id"].(string)
		reply(map[string]any{"issue": f.node(f.find(ref))})
	case strings.Contains(q, "team(id:"):
		states := []any{}
		for id, name := range clearStates {
			states = append(states, map[string]any{"id": id, "name": name, "type": "unstarted"})
		}
		reply(map[string]any{"team": map[string]any{
			"id": "t1", "key": "SHL", "states": map[string]any{"nodes": states}, "labels": map[string]any{"nodes": []any{}},
		}})
	default:
		http.Error(w, "unexpected query", http.StatusBadRequest)
	}
}

// clearRig wires the CLI to a fake Linear and no daemon, with the current
// workspace bound to the plan.
func clearRig(t *testing.T) (fake *clearLinear, cronDir string) {
	t.Helper()
	fake = newClearLinear()
	keyPath, bindings := setupPlanTestSeams(t, fake.ServeHTTP)
	if err := linear.WriteKey(keyPath, "lin_api_file_key_123456"); err != nil {
		t.Fatal(err)
	}
	bindings["work-ws"], bindings["other-ws"] = clearSlug, clearSlug
	cronDir = t.TempDir()
	origWake, origOrigin := hostWakePathFn, planDaemonOriginFn
	t.Cleanup(func() { hostWakePathFn, planDaemonOriginFn = origWake, origOrigin })
	hostWakePathFn = func() (string, error) { return filepath.Join(cronDir, "host.wake"), nil }
	useDaemon(t, nil)
	return fake, cronDir
}

// useDaemon points the CLI at handler, or at a closed port when it is nil.
func useDaemon(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	if handler == nil {
		srv.Close()
	} else {
		t.Cleanup(srv.Close)
	}
	planDaemonOriginFn = func(context.Context) string { return srv.URL }
}

func woken(t *testing.T, cronDir string) []string {
	t.Helper()
	triggers, err := operator.ReadHostWake(filepath.Join(cronDir, "host.wake"))
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, ws := range []string{"other-ws", "work-ws"} {
		if _, ok := triggers[ws]; ok {
			out = append(out, ws)
		}
	}
	return out
}

func TestPlanInbox(t *testing.T) {
	clearRig(t)
	out, err := runPlanCLI(t, "", "inbox")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"SHL-105", "decision", "Ship both", "SHL-106", "gate"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %s", want, out)
		}
	}
	if strings.ContainsRune(out, '\x1b') {
		t.Fatalf("control characters reached the terminal: %q", out)
	}
	out, err = runPlanCLI(t, "", "inbox", "https://linear.app/shllai/project/p-"+clearSlug, "-L", "nowhere", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OK     bool `json:"ok"`
		Result []struct {
			Key         string `json:"key"`
			UnlockCount int    `json:"unlock_count"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || !doc.OK || len(doc.Result) != 2 || doc.Result[0].Key != "SHL-105" || doc.Result[0].UnlockCount != 1 {
		t.Fatalf("inbox --json = %s (%v)", out, err)
	}
}

func TestPlanAnswerGoesToTheDaemon(t *testing.T) {
	fake, cronDir := clearRig(t)
	var path, sent string
	useDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		path, sent = r.URL.Path, string(raw)
		_, _ = w.Write([]byte(`{"issue":"SHL-105","state":"Done","woke":[{"workspace":"work-ws","loop":false}],"unreadable":[]}`))
	})
	out, err := runPlanCLI(t, "", "answer", "shl-105", "--option", "1")
	if err != nil {
		t.Fatalf("%v (%s)", err, out)
	}
	if path != "/api/plans/"+clearSlug+"/issues/SHL-105/answer" || sent != `{"gist":"Ship both","result":"- **Outcome:** Ship both"}` {
		t.Fatalf("path %s body %s", path, sent)
	}
	for _, want := range []string{"✓ SHL-105 Done · 1 workspace woken", "work-ws has no running loop"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %s", want, out)
		}
	}
	if len(fake.writes) != 0 || len(woken(t, cronDir)) != 0 {
		t.Fatalf("the daemon took it, yet writes=%v woken=%v", fake.writes, woken(t, cronDir))
	}
}

func TestPlanAnswerFallsBackWithoutADaemon(t *testing.T) {
	daemons := map[string]http.HandlerFunc{
		"unreachable": nil,
		"no route":    func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) },
		"no key": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": linear.ErrNoAPIKey.Error()})
		},
	}
	for name, daemon := range daemons {
		t.Run(name, func(t *testing.T) {
			fake, cronDir := clearRig(t)
			useDaemon(t, daemon)
			out, err := runPlanCLI(t, "Ship both\n", "answer", "SHL-105", "-", "--project", clearSlug, "--json")
			if err != nil {
				t.Fatalf("%v (%s)", err, out)
			}
			if !slices.Equal(fake.writes, []string{"comment", "map", "state"}) {
				t.Fatalf("writes = %v", fake.writes)
			}
			if got := woken(t, cronDir); len(got) != 2 {
				t.Fatalf("woken = %v, want every bound workspace", got)
			}
			if !strings.Contains(out, `"direct": true`) || !strings.Contains(fake.find("SHL-105").comments[0], "- **Outcome:** Ship both") {
				t.Fatalf("out = %s comment = %q", out, fake.find("SHL-105").comments)
			}
		})
	}
}

func TestPlanAnswerRefusalIsNotAFallback(t *testing.T) {
	refusals := map[string]struct {
		status int
		msg    string
	}{
		"unknown plan":  {http.StatusNotFound, "unknown plan"},
		"unknown issue": {http.StatusNotFound, "issue SHL-105 is not in this plan"},
		"not allowed":   {http.StatusConflict, "SHL-105 is already Done"},
		"linear down":   {http.StatusBadGateway, "Linear request failed"},
	}
	for name, refusal := range refusals {
		t.Run(name, func(t *testing.T) {
			fake, cronDir := clearRig(t)
			useDaemon(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(refusal.status)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": refusal.msg})
			})
			_, err := runPlanCLI(t, "", "answer", "SHL-105", "Ship both")
			if err == nil || !strings.Contains(err.Error(), refusal.msg) {
				t.Fatalf("err = %v", err)
			}
			if len(fake.writes) != 0 || len(woken(t, cronDir)) != 0 {
				t.Fatalf("writes = %v woken = %v", fake.writes, woken(t, cronDir))
			}
		})
	}
	t.Run("unknown issue without a daemon", func(t *testing.T) {
		fake, _ := clearRig(t)
		if _, err := runPlanCLI(t, "", "answer", "SHL-999", "x"); err == nil || len(fake.writes) != 0 {
			t.Fatalf("err = %v writes = %v", err, fake.writes)
		}
	})
}

func TestPlanAnswerUsage(t *testing.T) {
	fake, _ := clearRig(t)
	for _, args := range [][]string{
		{"answer", "SHL-105"},
		{"answer", "SHL-105", "text", "--option", "1"},
		{"answer", "SHL-105", "--option", "3"},
		{"answer", "SHL-105", "--option", "0"},
		{"answer", "SHL-105", "  "},
		{"answer", "not a key", "text"},
	} {
		_, err := runPlanCLI(t, "", args...)
		if err == nil || exitCode(err) != exitUsage {
			t.Errorf("%v: err = %v, want a usage error", args, err)
		}
	}
	if len(fake.writes) != 0 {
		t.Fatalf("writes = %v", fake.writes)
	}
}

func TestPlanChart(t *testing.T) {
	clearRig(t)
	if _, err := runPlanCLI(t, "", "chart", "SHL-105"); err == nil || !strings.Contains(err.Error(), "needs a running HexoKit daemon") {
		t.Fatalf("err = %v", err)
	}
	var sent string
	useDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sent = string(raw)
		_, _ = w.Write([]byte(`{"server":"work-ws","session":"hexokit","window_id":"@7","created":true}`))
	})
	out, err := runPlanCLI(t, "", "chart", "SHL-105")
	if err != nil || !strings.HasSuffix(strings.TrimSpace(out), "/work-ws/7") || sent != `{"server":"work-ws"}` {
		t.Fatalf("out = %q sent = %s err = %v", out, sent, err)
	}
}

func TestTerminalTextDropsControlAndBidiRunes(t *testing.T) {
	got := terminalText("a\x1bb\u202ec\u2066d\u200fe\nf")
	if got != "a b c d e\nf" {
		t.Fatalf("terminalText = %q", got)
	}
}

func TestPlanRejectDaemonAndFallback(t *testing.T) {
	t.Run("daemon", func(t *testing.T) {
		fake, cronDir := clearRig(t)
		var path, sent string
		useDaemon(t, func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			path, sent = r.URL.Path, string(raw)
			_, _ = w.Write([]byte(`{"issue":"SHL-106","state":"Canceled","woke":[{"workspace":"work-ws","loop":true}],"unreadable":[]}`))
		})
		out, err := runPlanCLI(t, "", "reject", "shl-106", "Scope exceeds Q1 budget")
		if err != nil {
			t.Fatalf("%v (%s)", err, out)
		}
		if path != "/api/plans/"+clearSlug+"/issues/SHL-106/reject" || sent != `{"reason":"Scope exceeds Q1 budget"}` {
			t.Fatalf("path=%s sent=%s", path, sent)
		}
		if !strings.Contains(out, "✓ SHL-106 Canceled") {
			t.Fatalf("out = %s", out)
		}
		if len(fake.writes) != 0 || len(woken(t, cronDir)) != 0 {
			t.Fatalf("daemon took write yet fake=%v woken=%v", fake.writes, woken(t, cronDir))
		}
	})

	t.Run("direct fallback", func(t *testing.T) {
		fake, cronDir := clearRig(t)
		out, err := runPlanCLI(t, "Too risky\n", "reject", "SHL-106", "-", "--project", clearSlug, "--json")
		if err != nil {
			t.Fatalf("%v (%s)", err, out)
		}
		if !slices.Equal(fake.writes, []string{"comment", "state"}) || fake.find("SHL-106").state != "Canceled" {
			t.Fatalf("writes=%v state=%s", fake.writes, fake.find("SHL-106").state)
		}
		if !strings.Contains(fake.find("SHL-106").comments[0], "- **Rejected:** Too risky") {
			t.Fatalf("comments = %v", fake.find("SHL-106").comments)
		}
		if len(woken(t, cronDir)) != 2 || !strings.Contains(out, `"direct": true`) {
			t.Fatalf("woken=%v out=%s", woken(t, cronDir), out)
		}
	})

	t.Run("empty reason usage error", func(t *testing.T) {
		fake, _ := clearRig(t)
		_, err := runPlanCLI(t, "", "reject", "SHL-106", "  ")
		if err == nil || exitCode(err) != exitUsage || len(fake.writes) != 0 {
			t.Fatalf("err=%v writes=%v", err, fake.writes)
		}
	})
}
