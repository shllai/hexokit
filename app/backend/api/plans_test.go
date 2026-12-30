package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"hexokit/internal/hosts"
	"hexokit/internal/linear"
	"hexokit/internal/operator"
	"hexokit/internal/planmachine"
	"hexokit/internal/prstatus"
	"hexokit/internal/riff"
	"hexokit/internal/sessions"
	"hexokit/internal/tmux"
)

const (
	planPath   = "/api/plans/" + planSlug
	answerPath = planPath + "/issues/SHL-1/answer"
)

func detailIssue(t *testing.T, detail map[string]any, key string) map[string]any {
	t.Helper()
	for _, raw := range detail["issues"].([]any) {
		if iss := raw.(map[string]any); iss["identifier"] == key {
			return iss
		}
	}
	t.Fatalf("issue %s missing from %v", key, detail)
	return nil
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// linkedWorktree and mainCheckout are repo roots a tab can run in.
func linkedWorktree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: /repo/.git/worktrees/wt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

func mainCheckout(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

func tabWindow(id, root string) tmux.WindowInfo {
	return tmux.WindowInfo{WindowID: id, GitRoot: root, Panes: []tmux.PaneInfo{{PaneID: "%3", Cwd: root, IsActive: true}}}
}

func TestPlanGet(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "viewport", IssueKey: "SHL-2"})
	url, number := "https://github.com/x/y/pull/7", 7
	window := tabWindow("@3", linkedWorktree(t))
	window.AgentState, window.PrURL, window.PrNumber, window.PrState, window.PrIsDraft = tmux.AgentState("active"), &url, &number, "open", true
	rig.fetcher.result = []sessions.ProjectSession{{Name: "main", Windows: []tmux.WindowInfo{window}}}
	prs := prstatus.NewCollector(0)
	prs.Seed(map[string]prstatus.PRStatus{url: {Number: 7, URL: url, State: "open", Checks: "pending", ReviewDecision: "none"}}, nil)
	rig.srv.plans.prs = prs

	code, detail := rig.do(t, http.MethodGet, planPath, "")
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, detail)
	}
	if got := asJSON(t, detail["human_queue"]); got != `["SHL-1","SHL-4"]` {
		t.Errorf("human_queue = %s", got)
	}
	if got := asJSON(t, detail["workspaces"]); got != `["work"]` {
		t.Errorf("workspaces = %s", got)
	}
	build := detailIssue(t, detail, "SHL-2")
	if build["bucket"] != "AI_RUNNING" || build["description"] != "About Build viewport" {
		t.Errorf("SHL-2 = %v", build)
	}
	wantTab := `[{"agent_state":"active","name":"viewport","server":"work","session":"main","window_id":"@3"}]`
	if got := asJSON(t, build["tabs"]); got != wantTab {
		t.Errorf("tabs = %s", got)
	}
	wantPR := `{"checks":"pending","is_draft":false,"number":7,"review":"none","state":"open","url":"` + url + `"}`
	if got := asJSON(t, build["pr"]); got != wantPR {
		t.Errorf("pr = %s", got)
	}
	if _, has := build["comments"]; has {
		t.Error("raw comments must be omitted")
	}
	if got := asJSON(t, detailIssue(t, detail, "SHL-5")["unmet_blockers"]); got != `["SHL-1"]` {
		t.Errorf("unmet_blockers = %s", got)
	}

	// A workspace whose tabs cannot be listed degrades only its tabs.
	rig.tmux.listErr["work"] = errors.New("boom")
	if code, detail = rig.do(t, http.MethodGet, planPath, ""); code != http.StatusOK {
		t.Fatalf("degraded status %d: %v", code, detail)
	}
	if got := asJSON(t, detailIssue(t, detail, "SHL-2")["tabs"]); got != `[]` {
		t.Errorf("degraded tabs = %s", got)
	}
}

func TestPlanGetWaitingCapacity(t *testing.T) {
	rig := newPlanRig(t)
	// review_cap is 1: one build in review holds the other ready build.
	rig.linear.setState("SHL-2", "In Review")
	_, detail := rig.do(t, http.MethodGet, planPath, "")
	held := detailIssue(t, detail, "SHL-3")
	if held["bucket"] != "WAITING_CAPACITY" || held["reason"] != "review_cap 1 reached" {
		t.Errorf("SHL-3 = %v", held)
	}
	exp, ok := held["explanation"].(map[string]any)
	if !ok || exp["why"] != "held by review_cap 1 reached" || exp["next_to_run"] == "" {
		t.Errorf("SHL-3 explanation = %v", held["explanation"])
	}
	_, list := rig.do(t, http.MethodGet, "/api/plans", "")
	counts := list["plans"].([]any)[0].(map[string]any)["counts"].(map[string]any)
	if counts["waiting_capacity"] != 1.0 || counts["ai_ready"] != 0.0 || counts["in_review"] != 1.0 {
		t.Errorf("counts = %v", counts)
	}
}

func TestPlanList(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.bindings["spare"] = "ffffffffffff"
	code, list := rig.do(t, http.MethodGet, "/api/plans", "")
	if code != http.StatusOK || list["configured"] != true {
		t.Fatalf("status %d: %v", code, list)
	}
	rows := list["plans"].([]any)
	good, bad := rows[0].(map[string]any), rows[1].(map[string]any)
	if good["slug_id"] != planSlug || good["name"] != "Plan to Plan" || good["error"] != nil {
		t.Errorf("row = %v", good)
	}
	wantCounts := `{"ai_ready":1,"backlog":0,"blocked":1,"done":0,"in_review":0,"needs_you":2,"running":1,"waiting_capacity":0}`
	if got := asJSON(t, good["counts"]); got != wantCounts {
		t.Errorf("counts = %s", got)
	}
	if bad["slug_id"] != "ffffffffffff" || bad["error"] != "unknown plan" || bad["counts"] != nil {
		t.Errorf("failing row = %v", bad)
	}

	rig.key = ""
	_, list = rig.do(t, http.MethodGet, "/api/plans", "")
	row := list["plans"].([]any)[0].(map[string]any)
	if list["configured"] != false || asJSON(t, row) != `{"slug_id":"573761b6c268","workspaces":["work"]}` {
		t.Errorf("unconfigured list = %v", list)
	}
}

func TestPlanErrors(t *testing.T) {
	tests := []struct {
		name, method, path, body string
		want                     int
	}{
		{"bad plan id", "GET", "/api/plans/a_b", "", 400},
		{"bad issue key", "POST", planPath + "/issues/shl-1/answer", `{"result":"x"}`, 400},
		{"bad json", "POST", answerPath, `{`, 400},
		{"empty result", "POST", answerPath, `{"result":"  \n## Result\n"}`, 400},
		{"empty reject reason", "POST", planPath + "/issues/SHL-4/reject", `{"reason":"  "}`, 400},
		{"bad json reject", "POST", planPath + "/issues/SHL-4/reject", `{`, 400},
		{"oversized body", "POST", answerPath, `{"result":"` + strings.Repeat("a", maxPlanBodyBytes) + `"}`, 400},
		{"bad server", "POST", planPath + "/bind", `{"server":"a b;"}`, 400},
		{"bad session", "POST", planPath + "/issues/SHL-1/chart", `{"session":"a:b"}`, 400},
		{"bad preset", "POST", planPath + "/issues/SHL-1/chart", `{"agent_preset":"a b"}`, 400},
		{"state done", "POST", planPath + "/issues/SHL-1/state", `{"state":"Done"}`, 400},
		{"state claimed", "POST", planPath + "/issues/SHL-1/state", `{"state":"In Progress"}`, 400},
		{"daemon bind", "POST", planPath + "/bind", `{"server":"rk-daemon"}`, 403},
		{"dead workspace", "POST", planPath + "/bind", `{"server":"gone"}`, 404},
		{"unknown plan", "GET", "/api/plans/ffffffffffff", "", 404},
		{"unknown plan refresh", "POST", "/api/plans/ffffffffffff/refresh", "", 404},
		{"unknown plan bind", "POST", "/api/plans/ffffffffffff/bind", `{"server":"work"}`, 404},
		{"unknown plan policy", "POST", "/api/plans/ffffffffffff/policy", `{"authority":"deliver"}`, 404},
		{"policy bad json", "POST", planPath + "/policy", `{`, 400},
		{"policy unknown field", "POST", planPath + "/policy", `{"authority":"deliver","extra":1}`, 400},
		{"policy empty patch", "POST", planPath + "/policy", `{}`, 400},
		{"policy bad authority", "POST", planPath + "/policy", `{"authority":"root"}`, 400},
		{"policy bad merge_mode", "POST", planPath + "/policy", `{"merge_mode":"rebase"}`, 400},
		{"policy negative review_cap", "POST", planPath + "/policy", `{"review_cap":-1}`, 400},
		{"policy bad base_branch range", "POST", planPath + "/policy", `{"base_branch":"a..b"}`, 400},
		{"policy bad base_branch dash", "POST", planPath + "/policy", `{"base_branch":"-main"}`, 400},
		{"policy bad base_branch space", "POST", planPath + "/policy", `{"base_branch":"bad branch"}`, 400},
		{"policy oversized body", "POST", planPath + "/policy", `{"default_repo":"` + strings.Repeat("a", maxPlanBodyBytes) + `"}`, 400},
		{"unknown issue", "POST", planPath + "/issues/SHL-99/answer", `{"result":"x"}`, 404},
		{"unknown issue state", "POST", planPath + "/issues/SHL-99/state", `{"state":"Ready"}`, 404},
		{"unknown issue reject", "POST", planPath + "/issues/SHL-99/reject", `{"reason":"no"}`, 404},
		{"unknown issue chart", "POST", planPath + "/issues/SHL-99/chart", ``, 404},
		{"answer a build", "POST", planPath + "/issues/SHL-2/answer", `{"result":"x"}`, 409},
		{"reject a build", "POST", planPath + "/issues/SHL-2/reject", `{"reason":"nope"}`, 409},
		{"chart unbound server", "POST", planPath + "/issues/SHL-1/chart", `{"server":"spare"}`, 409},
	}
	rig := newPlanRig(t)
	for _, tc := range tests {
		if code, out := rig.do(t, tc.method, tc.path, tc.body); code != tc.want || out["error"] == "" {
			t.Errorf("%s: status %d, want %d (%v)", tc.name, code, tc.want, out)
		}
	}
	if _, writes, _ := rig.linear.snapshot(); len(writes) != 0 {
		t.Errorf("rejected requests wrote to Linear: %v", writes)
	}
	if spawned := rig.riff.spawned(); len(spawned) != 0 {
		t.Errorf("rejected requests spawned: %v", spawned)
	}
	if _, out := rig.do(t, "POST", planPath+"/issues/SHL-1/state", `{"state":"Done"}`); !strings.Contains(out["error"].(string), "/answer") {
		t.Errorf("Done must point at /answer: %v", out)
	}
}

func TestPlanKeyAndUpstreamFailures(t *testing.T) {
	routes := []struct{ method, path, body string }{
		{"GET", planPath, ""},
		{"POST", planPath + "/bind", `{"server":"work"}`},
		{"POST", planPath + "/refresh", ""},
		{"POST", planPath + "/policy", `{"authority":"deliver"}`},
		{"POST", answerPath, `{"result":"x"}`},
		{"POST", planPath + "/issues/SHL-1/state", `{"state":"Backlog"}`},
		{"POST", planPath + "/issues/SHL-1/chart", ""},
	}
	rig := newPlanRig(t)
	rig.key = ""
	for _, rt := range routes {
		if code, out := rig.do(t, rt.method, rt.path, rt.body); code != http.StatusServiceUnavailable {
			t.Errorf("%s %s without a key: %d %v", rt.method, rt.path, code, out)
		}
	}
	if _, _, requests := rig.linear.snapshot(); requests != 0 {
		t.Errorf("Linear contacted %d times without a key", requests)
	}

	// A key stored after startup works on the next call.
	rig.key = planKey
	if code, out := rig.do(t, "GET", planPath, ""); code != http.StatusOK {
		t.Fatalf("after storing a key: %d %v", code, out)
	}

	for _, rt := range routes {
		rig := newPlanRig(t)
		rig.linear.failNext("query")
		rig.linear.failNext("mutation")
		if code, out := rig.do(t, rt.method, rt.path, rt.body); code != http.StatusBadGateway {
			t.Errorf("%s %s with Linear down: %d %v", rt.method, rt.path, code, out)
		}
	}
}

func TestPlanBindAndRefresh(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.bindings["spare"] = "aaaaaaaaaaaa"
	code, out := rig.do(t, "POST", planPath+"/bind", `{"server":"spare"}`)
	want := `{"name":"Plan to Plan","owner_host":"test-host","previous":"aaaaaaaaaaaa","slug_id":"573761b6c268","workspace":"spare"}`
	if code != http.StatusOK || asJSON(t, out) != want || rig.tmux.bindings["spare"] != planSlug {
		t.Fatalf("bind: %d %s, binding %q", code, asJSON(t, out), rig.tmux.bindings["spare"])
	}
	assertWake(t, rig, "spare", "plan-bind")
	content, _, _ := rig.linear.snapshot()
	if pol := linear.ParseProjectPolicy(content); pol.OwnerHost != "test-host" {
		t.Fatalf("bind did not stamp owner_host: %+v", pol)
	}

	rig.do(t, "GET", planPath, "")
	rig.linear.setState("SHL-1", "Backlog")
	code, out = rig.do(t, "POST", planPath+"/refresh", "")
	if code != http.StatusOK || detailIssue(t, out, "SHL-1")["canonical_state"] != "Backlog" {
		t.Fatalf("refresh must bypass the cache: %d %v", code, out)
	}
}

func TestPlanBindOwnerHostFencing(t *testing.T) {
	rig := newPlanRig(t)
	rig.linear.mu.Lock()
	rig.linear.content = "## Goal\nShip it.\n\n## Policy\n- **authority:** `build`\n- **owner_host:** `aws-01`\n"
	rig.linear.mu.Unlock()

	// Without takeover -> 409 Conflict, no tmux bind, owner_host preserved.
	code, out := rig.do(t, "POST", planPath+"/bind", `{"server":"spare"}`)
	if code != http.StatusConflict || !strings.Contains(asJSON(t, out), "aws-01") {
		t.Fatalf("expected 409 conflict naming aws-01, got %d %s", code, asJSON(t, out))
	}
	if rig.tmux.bindings["spare"] != "" {
		t.Fatalf("refused bind mutated tmux: %q", rig.tmux.bindings["spare"])
	}

	// With takeover: true -> 200 OK, owner_host transferred, previous_owner reported.
	code, out = rig.do(t, "POST", planPath+"/bind", `{"server":"spare","takeover":true}`)
	if code != http.StatusOK || out["owner_host"] != "test-host" || out["previous_owner"] != "aws-01" {
		t.Fatalf("takeover bind: %d %s", code, asJSON(t, out))
	}
	if rig.tmux.bindings["spare"] != planSlug {
		t.Fatalf("takeover bind did not bind tmux: %q", rig.tmux.bindings["spare"])
	}
	content, _, _ := rig.linear.snapshot()
	if pol := linear.ParseProjectPolicy(content); pol.OwnerHost != "test-host" {
		t.Fatalf("takeover did not update owner_host in Linear: %+v", pol)
	}
}

func assertWake(t *testing.T, rig *planRig, server, reason string) {
	t.Helper()
	triggers, err := operator.ReadHostWake(rig.wakePath)
	marker, ok := triggers[server]
	if err != nil || !ok || marker.Reason != reason {
		t.Errorf("host.wake for %s = %+v ok=%v err=%v, want reason %q", server, marker, ok, err, reason)
	}
}

func TestPlanAnswer(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.bindings["spare"] = planSlug
	rig.do(t, "GET", planPath, "")

	code, out := rig.do(t, "POST", answerPath, `{"result":"- WebGL wins.\nDetail."}`)
	if code != http.StatusOK || out["state"] != "Done" || out["issue"] != "SHL-1" {
		t.Fatalf("answer: %d %v", code, out)
	}
	if got := asJSON(t, out["woke"]); got != `[{"loop":true,"workspace":"spare"},{"loop":true,"workspace":"work"}]` {
		t.Errorf("woke = %s", got)
	}
	assertWake(t, rig, "work", "plan-answer:SHL-1")
	assertWake(t, rig, "spare", "plan-answer:SHL-1")
	content, writes, _ := rig.linear.snapshot()
	if want := []string{"comment SHL-1", "map", "state SHL-1 Done"}; !slices.Equal(writes, want) {
		t.Errorf("writes = %v, want %v", writes, want)
	}
	if !strings.Contains(content, "SHL-1: Pick renderer](https://linear.app/x/issue/SHL-1): WebGL wins.") {
		t.Errorf("map = %q", content)
	}
	_, detail := rig.do(t, "GET", planPath, "")
	if detailIssue(t, detail, "SHL-1")["canonical_state"] != "Done" {
		t.Error("the cache must be dropped after an answer")
	}

	if code, out := rig.do(t, "POST", answerPath, `{"result":"again"}`); code != http.StatusConflict {
		t.Errorf("answering a Done issue: %d %v", code, out)
	}
}

func TestPlanAnswerGateLeavesMapAlone(t *testing.T) {
	rig := newPlanRig(t)
	code, out := rig.do(t, "POST", planPath+"/issues/SHL-4/answer", `{"result":"Approved."}`)
	_, writes, _ := rig.linear.snapshot()
	if code != http.StatusOK || !slices.Equal(writes, []string{"comment SHL-4", "state SHL-4 Done"}) {
		t.Fatalf("%d %v writes=%v", code, out, writes)
	}
}

func TestPlanAnswerRetriesAfterEachStep(t *testing.T) {
	for name, marker := range map[string]string{
		"read issue":   "issue(id: $id)",
		"comment":      "commentCreate",
		"read map":     "bySlug: projects",
		"write map":    "projectUpdate",
		"team schema":  "team(id: $id)",
		"move to Done": "issueUpdate",
	} {
		t.Run(name, func(t *testing.T) {
			rig := newPlanRig(t)
			// Warm the graph so the failure lands in the answer's own steps.
			rig.do(t, "GET", planPath, "")
			rig.linear.failNext(marker)
			if code, out := rig.do(t, "POST", answerPath, `{"result":"- WebGL wins.","gist":"WebGL"}`); code != http.StatusBadGateway {
				t.Fatalf("first attempt: %d %v", code, out)
			}
			if rig.linear.state("SHL-1") != "Ready" {
				t.Fatal("a failed answer must leave the issue open")
			}
			if code, out := rig.do(t, "POST", answerPath, `{"result":"- WebGL wins.","gist":"WebGL"}`); code != http.StatusOK {
				t.Fatalf("retry: %d %v", code, out)
			}
			content, _, _ := rig.linear.snapshot()
			if n := len(rig.linear.comments("SHL-1")); n != 1 {
				t.Errorf("%d comments, want 1", n)
			}
			if n := strings.Count(content, "SHL-1:"); n != 1 {
				t.Errorf("%d map bullets, want 1:\n%s", n, content)
			}
			if rig.linear.state("SHL-1") != "Done" {
				t.Error("issue not Done after the retry")
			}
		})
	}
}

func TestPlanState(t *testing.T) {
	for body, want := range map[string]string{"Backlog": "Backlog", "Todo": "Ready", "Ready": "Ready", "Needs Input": "Needs Input", "Canceled": "Canceled"} {
		rig := newPlanRig(t)
		code, out := rig.do(t, "POST", planPath+"/issues/SHL-4/state", `{"state":"`+body+`"}`)
		if code != http.StatusOK || out["state"] != want || rig.linear.state("SHL-4") != want {
			t.Errorf("%s: %d %v, stored %q", body, code, out, rig.linear.state("SHL-4"))
		}
		assertWake(t, rig, "work", "plan-state:SHL-4")
	}
}

func TestPlanChart(t *testing.T) {
	rig := newPlanRig(t)
	rig.ops.listSessionsResult = []tmux.SessionInfo{{Name: tmux.OperatorSessionName}, {Name: "main"}}
	rig.ops.resolveWindowSessionResult = "main"
	chart := planPath + "/issues/SHL-1/chart"

	var wg sync.WaitGroup
	results := make([]string, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, out := rig.do(t, "POST", chart, "")
			b, _ := json.Marshal(out)
			results[i] = http.StatusText(code) + " " + string(b)
		}()
	}
	wg.Wait()
	slices.Sort(results)
	want := []string{
		`OK {"created":false,"server":"work","session":"main","window_id":"@9"}`,
		`OK {"created":true,"server":"work","session":"main","window_id":"@9"}`,
	}
	if !slices.Equal(results, want) {
		t.Fatalf("double click = %v", results)
	}
	spawned := rig.riff.spawned()
	if len(spawned) != 1 {
		t.Fatalf("spawned %d windows", len(spawned))
	}
	opts := spawned[0]
	if opts.PlanIssue != "SHL-1" || opts.Where != "checkout" || opts.RepoRoot != "/op/root" || opts.Session != "main" || !strings.HasPrefix(opts.Task, "# Chart: SHL-1") {
		t.Errorf("spawn options = %+v", opts)
	}
	if !rig.ops.selectWindowInSessionCalled || rig.ops.selectWindowInSessionWindowID != "@9" {
		t.Error("the existing tab must be focused")
	}
}

func TestPlanChartSeveralWorkspaces(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.bindings["spare"] = planSlug
	chart := planPath + "/issues/SHL-1/chart"
	if code, out := rig.do(t, "POST", chart, `{}`); code != http.StatusBadRequest {
		t.Errorf("no server named: %d %v", code, out)
	}
	if code, out := rig.do(t, "POST", chart, `{"server":"spare","session":"side"}`); code != http.StatusOK || out["server"] != "spare" || out["session"] != "side" {
		t.Errorf("named server: %d %v", code, out)
	}
}

func TestPlanChartResolvesAnEmptyWindowID(t *testing.T) {
	rig := newPlanRig(t)
	rig.riff.result = &riff.Result{Server: "work", Session: "main", PaneID: "%9"}
	chart := planPath + "/issues/SHL-1/chart"
	code, out := rig.do(t, "POST", chart, `{"session":"main"}`)
	if code != http.StatusOK || out["window_id"] != "@9" {
		t.Fatalf("%d %v", code, out)
	}
	if rig.ops.killWindowCalled {
		t.Error("a resolved tab must survive")
	}

	rig = newPlanRig(t)
	rig.riff.result = &riff.Result{Server: "work", Session: "main", PaneID: "%9"}
	rig.srv.plans.paneWindow = func(context.Context, string, string) (string, error) { return "", errors.New("no such pane") }
	code, out = rig.do(t, "POST", chart, `{"session":"main"}`)
	if code != http.StatusInternalServerError || rig.ops.killWindowID != "%9" {
		t.Fatalf("%d %v killed %q", code, out, rig.ops.killWindowID)
	}
}

func TestPlanChartRemovesTheWindowOfAFailedSpawn(t *testing.T) {
	for name, tc := range map[string]struct {
		result riff.Result
		killed string
	}{
		// A failed link or a failed later step both report the pane.
		"failed after new-window": {riff.Result{PaneID: "%9"}, "%9"},
		// An empty kill target would hit the current window.
		"failed before new-window": {riff.Result{}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newPlanRig(t)
			rig.riff.result, rig.riff.err = &tc.result, errors.New("select-pane timed out")
			code, out := rig.do(t, "POST", planPath+"/issues/SHL-1/chart", `{"session":"main"}`)
			if code != http.StatusInternalServerError {
				t.Fatalf("%d %v", code, out)
			}
			if rig.ops.killWindowID != tc.killed || rig.ops.killWindowCalled != (tc.killed != "") {
				t.Errorf("killed %q (called %v), want %q", rig.ops.killWindowID, rig.ops.killWindowCalled, tc.killed)
			}
		})
	}
}

// When cron_ticker is off, wakePlanWorkspaces reports loop: false.
func TestPlanAnswerReportsDisabledLoop(t *testing.T) {
	rig := newPlanRig(t)
	rig.srv.plans.cronTicker = func() bool { return false }
	_, out := rig.do(t, "POST", planPath+"/issues/SHL-4/state", `{"state":"Ready"}`)
	if got := asJSON(t, out["woke"]); got != `[{"loop":false,"workspace":"work"}]` {
		t.Errorf("woke = %s", got)
	}
}

func TestPlanAnswerCapsTheGist(t *testing.T) {
	rig := newPlanRig(t)
	long := strings.Repeat("é", 1000)
	code, out := rig.do(t, "POST", answerPath, `{"result":"WebGL.","gist":"`+long+`"}`)
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	content, _, _ := rig.linear.snapshot()
	bullet := content[strings.Index(content, "SHL-1"):]
	if n := strings.Count(bullet, "é"); n == 0 || n*len("é") > planmachine.MaxGistBytes || !utf8.ValidString(content) {
		t.Errorf("map carries %d runes of the gist: %q", n, content)
	}
}

func TestPlanChartRefusesWhenTabsCannotBeListed(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.listErr["work"] = errors.New("boom")
	code, out := rig.do(t, "POST", planPath+"/issues/SHL-1/chart", `{"session":"main"}`)
	if code != http.StatusInternalServerError || len(rig.riff.spawned()) != 0 {
		t.Fatalf("%d %v spawned=%d", code, out, len(rig.riff.spawned()))
	}
}

// unreadableBinding makes one workspace's binding fail to read.
func unreadableBinding(rig *planRig, hidden string) {
	bound := rig.srv.plans.boundProject
	rig.srv.plans.boundProject = func(ctx context.Context, server string) (string, error) {
		if server == hidden {
			return "", errors.New("boom")
		}
		return bound(ctx, server)
	}
}

func TestPlanChartRefusesWithAnUnreadableBinding(t *testing.T) {
	rig := newPlanRig(t)
	rig.ops.resolveWindowSessionResult = "main"
	unreadableBinding(rig, "spare")
	chart := planPath + "/issues/SHL-1/chart"
	for _, body := range []string{`{"session":"main"}`, `{"session":"main","server":"work"}`, `{"session":"main","server":"spare"}`} {
		code, out := rig.do(t, "POST", chart, body)
		msg, _ := out["error"].(string)
		if code != http.StatusInternalServerError || !strings.Contains(msg, `"spare"`) || len(rig.riff.spawned()) != 0 {
			t.Errorf("%s: %d %v spawned=%d", body, code, out, len(rig.riff.spawned()))
		}
	}

	// A tab in sight is focused whatever else cannot be read.
	rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "t", IssueKey: "SHL-1"})
	code, out := rig.do(t, "POST", chart, `{"session":"main"}`)
	if code != http.StatusOK || out["created"] != false || out["window_id"] != "@3" {
		t.Fatalf("visible tab: %d %v", code, out)
	}
}

func TestPlanWritesNameUnreadableWorkspaces(t *testing.T) {
	rig := newPlanRig(t)
	code, out := rig.do(t, "POST", planPath+"/issues/SHL-4/state", `{"state":"Backlog"}`)
	if code != http.StatusOK || asJSON(t, out["unreadable"]) != `[]` {
		t.Fatalf("all readable: %d %v", code, out)
	}
	unreadableBinding(rig, "spare")
	for path, body := range map[string]string{
		"/issues/SHL-4/state":  `{"state":"Todo"}`,
		"/issues/SHL-1/answer": `{"result":"WebGL."}`,
	} {
		code, out := rig.do(t, "POST", planPath+path, body)
		if code != http.StatusOK || asJSON(t, out["unreadable"]) != `["spare"]` {
			t.Fatalf("%s: %d %v", path, code, out)
		}
		if got := asJSON(t, out["woke"]); got != `[{"loop":true,"workspace":"work"}]` {
			t.Errorf("%s: woke = %s", path, got)
		}
	}
}

// A tab's PR is the issue's only for a build running in a linked worktree: a
// chart tab sits in the repo checkout and carries that checkout's PR.
func TestPlanGetAttributesTabPRs(t *testing.T) {
	url := "https://github.com/x/y/pull/7"
	for name, tc := range map[string]struct {
		issue string
		root  func(*testing.T) string
		want  bool
	}{
		"build in a worktree":         {"SHL-2", linkedWorktree, true},
		"build charted from checkout": {"SHL-2", mainCheckout, false},
		"decision in the checkout":    {"SHL-1", mainCheckout, false},
		"decision in a worktree":      {"SHL-1", linkedWorktree, false},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newPlanRig(t)
			rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "t", IssueKey: tc.issue})
			window := tabWindow("@3", tc.root(t))
			window.PrURL = &url
			rig.fetcher.result = []sessions.ProjectSession{{Name: "main", Windows: []tmux.WindowInfo{window}}}
			_, detail := rig.do(t, http.MethodGet, planPath, "")
			iss := detailIssue(t, detail, tc.issue)
			if got := iss["pr"] != nil; got != tc.want {
				t.Errorf("pr = %v, want one: %v", iss["pr"], tc.want)
			}
			if len(iss["tabs"].([]any)) != 1 {
				t.Errorf("tabs = %v", iss["tabs"])
			}
		})
	}
}

// Without a live tab the PR comes from the cached snapshot, by issue key.
func TestPlanGetPRByIssueKey(t *testing.T) {
	rig := newPlanRig(t)
	url := "https://github.com/x/y/pull/8"
	prs := prstatus.NewCollector(0)
	prs.Seed(
		map[string]prstatus.PRStatus{url: {Number: 8, URL: url, State: "merged", Checks: "pass", ReviewDecision: "approved"}},
		[]prstatus.ViewerPR{{URL: url, Number: 8, State: "merged", HeadRef: "plan-shl-3"}},
	)
	rig.srv.plans.prs = prs
	_, detail := rig.do(t, http.MethodGet, planPath, "")
	want := `{"checks":"pass","is_draft":false,"number":8,"review":"approved","state":"merged","url":"` + url + `"}`
	if got := asJSON(t, detailIssue(t, detail, "SHL-3")["pr"]); got != want {
		t.Errorf("pr = %s", got)
	}
	if detailIssue(t, detail, "SHL-2")["pr"] != nil {
		t.Error("SHL-2 has no PR")
	}
}

func TestPlanDetailClearQueue(t *testing.T) {
	rig := newPlanRig(t)
	for _, req := range [][2]string{{http.MethodGet, planPath}, {http.MethodPost, planPath + "/refresh"}} {
		code, detail := rig.do(t, req[0], req[1], "")
		if code != http.StatusOK {
			t.Fatalf("%s %s: %d %v", req[0], req[1], code, detail)
		}
		var keys []string
		for _, raw := range detail["clear_queue"].([]any) {
			keys = append(keys, raw.(map[string]any)["key"].(string))
		}
		if got := asJSON(t, keys); got != asJSON(t, detail["human_queue"]) || len(keys) != 2 {
			t.Fatalf("clear_queue keys = %s, human_queue = %v", got, detail["human_queue"])
		}
		want := `{"actions":["answer","chart"],"explanation":{"next_to_run":"human answers via Clear Queue or xk plan answer","why":"unblocked decision awaiting human choice"},"key":"SHL-1","kind":"decision","options":[],"question":"About Pick renderer",` +
			`"reason":"unblocked decision (ready for human)","title":"Pick renderer","type":"decision","unlock_count":0,` +
			`"upstream":[],"url":"https://linear.app/x/issue/SHL-1"}`
		if got := asJSON(t, detail["clear_queue"].([]any)[0]); got != want {
			t.Errorf("card = %s\nwant %s", got, want)
		}
	}

	rig.linear.setState("SHL-1", "Done")
	rig.linear.setState("SHL-4", "Done")
	_, detail := rig.do(t, http.MethodPost, planPath+"/refresh", "")
	if got := asJSON(t, detail["clear_queue"]); got != `[]` {
		t.Errorf("empty clear_queue = %s", got)
	}
}

func TestPlanPolicy(t *testing.T) {
	rig := newPlanRig(t)
	sock := dialPlanSocket(t, rig)
	// Warm the graph cache so we prove policy invalidates it.
	rig.do(t, http.MethodGet, planPath, "")

	code, out := rig.do(t, http.MethodPost, planPath+"/policy", `{"authority":"deliver","merge_mode":"merge-auto","review_cap":5}`)
	if code != http.StatusOK {
		t.Fatalf("policy: %d %v", code, out)
	}
	if out["project_slug"] != planSlug {
		t.Errorf("project_slug = %v", out["project_slug"])
	}
	wantPol := `{"authority":"deliver","default_repo":"hexokit","merge_mode":"merge-auto","review_cap":5}`
	if got := asJSON(t, out["policy"]); got != wantPol {
		t.Errorf("policy = %s, want %s", got, wantPol)
	}
	if got := asJSON(t, out["woke"]); got != `[{"loop":true,"workspace":"work"}]` {
		t.Errorf("woke = %s", got)
	}
	assertWake(t, rig, "work", "plan-policy:"+planSlug)
	sock.expect(planSlug)
	sock.expectSilence()

	// Cache was invalidated: GET reflects the updated policy and preserves ## Goal.
	_, detail := rig.do(t, http.MethodGet, planPath, "")
	if got := asJSON(t, detail["project"].(map[string]any)["policy"]); got != wantPol {
		t.Errorf("cached policy after GET = %s, want %s", got, wantPol)
	}
	content, _, _ := rig.linear.snapshot()
	if !strings.Contains(content, "## Goal\nShip it.") {
		t.Errorf("goal lost from Project.content:\n%s", content)
	}

	// Set and clear base_branch via POST /api/plans/{id}/policy.
	code, out = rig.do(t, http.MethodPost, planPath+"/policy", `{"merge_mode":"integration-branch","base_branch":"feat/unified-op"}`)
	if code != http.StatusOK {
		t.Fatalf("policy base_branch set: %d %v", code, out)
	}
	wantWithBase := `{"authority":"deliver","base_branch":"feat/unified-op","default_repo":"hexokit","merge_mode":"integration-branch","review_cap":5}`
	if got := asJSON(t, out["policy"]); got != wantWithBase {
		t.Errorf("policy with base_branch = %s, want %s", got, wantWithBase)
	}
	sock.expect(planSlug)
	_, detail = rig.do(t, http.MethodGet, planPath, "")
	if got := asJSON(t, detail["project"].(map[string]any)["policy"]); got != wantWithBase {
		t.Errorf("GET policy with base_branch = %s, want %s", got, wantWithBase)
	}

	code, out = rig.do(t, http.MethodPost, planPath+"/policy", `{"base_branch":""}`)
	if code != http.StatusOK {
		t.Fatalf("policy base_branch clear: %d %v", code, out)
	}
	wantCleared := `{"authority":"deliver","default_repo":"hexokit","merge_mode":"integration-branch","review_cap":5}`
	if got := asJSON(t, out["policy"]); got != wantCleared {
		t.Errorf("policy after base_branch clear = %s, want %s", got, wantCleared)
	}
	sock.expect(planSlug)
}

func TestPlanPolicyAndAnswerShareContentLock(t *testing.T) {
	rig := newPlanRig(t)
	// Warm graph so both handlers hit the content lock cleanly.
	rig.do(t, http.MethodGet, planPath, "")

	var wg sync.WaitGroup
	codes := make([]int, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		codes[0], _ = rig.do(t, http.MethodPost, answerPath, `{"result":"- WebGL wins.","gist":"WebGL"}`)
	}()
	go func() {
		defer wg.Done()
		codes[1], _ = rig.do(t, http.MethodPost, planPath+"/policy", `{"authority":"deliver","review_cap":4}`)
	}()
	wg.Wait()
	if codes[0] != http.StatusOK || codes[1] != http.StatusOK {
		t.Fatalf("concurrent codes = %v", codes)
	}
	content, _, _ := rig.linear.snapshot()
	if !strings.Contains(content, "SHL-1: Pick renderer") || !strings.Contains(content, "deliver") || !strings.Contains(content, "review_cap:") {
		t.Fatalf("concurrent content writes clobbered each other:\n%s", content)
	}
}

func TestPlanGetHierarchyAndMode(t *testing.T) {
	rig := newPlanRig(t)
	rig.linear.issues = append(rig.linear.issues,
		&fakeIssue{key: "SHL-9", title: "Parent Container", kind: "build", state: "In Progress", repo: "hexokit", children: []string{"SHL-15"}},
		&fakeIssue{key: "SHL-15", title: "Child Leaf", kind: "build", state: "Ready", repo: "hexokit", mode: "stacked-prs", parentKey: "SHL-9"},
	)

	code, detail := rig.do(t, http.MethodGet, planPath, "")
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, detail)
	}

	parent := detailIssue(t, detail, "SHL-9")
	if parent["bucket"] != "CONTAINER" || parent["has_sub_issues"] != true {
		t.Errorf("SHL-9 = %v", parent)
	}
	if _, has := parent["parent_key"]; has {
		t.Errorf("SHL-9 should omit parent_key: %v", parent)
	}
	if _, has := parent["mode"]; has {
		t.Errorf("SHL-9 should omit mode: %v", parent)
	}

	child := detailIssue(t, detail, "SHL-15")
	if child["parent_key"] != "SHL-9" || child["mode"] != "stacked-prs" {
		t.Errorf("SHL-15 = %v", child)
	}
	if _, has := child["has_sub_issues"]; has {
		t.Errorf("SHL-15 should omit has_sub_issues: %v", child)
	}

	plain := detailIssue(t, detail, "SHL-1")
	for _, field := range []string{"parent_key", "has_sub_issues", "mode"} {
		if _, has := plain[field]; has {
			t.Errorf("SHL-1 should omit %s: %v", field, plain)
		}
	}
}

func TestPlanReject(t *testing.T) {
	rig := newPlanRig(t)
	code, out := rig.do(t, "POST", planPath+"/issues/SHL-4/reject", `{"reason":"Scope exceeds Q1 budget"}`)
	if code != http.StatusOK || out["state"] != "Canceled" || out["issue"] != "SHL-4" {
		t.Fatalf("reject: %d %v", code, out)
	}
	assertWake(t, rig, "work", "plan-reject:SHL-4")
	_, writes, _ := rig.linear.snapshot()
	if want := []string{"comment SHL-4", "state SHL-4 Canceled"}; !slices.Equal(writes, want) {
		t.Errorf("writes = %v, want %v", writes, want)
	}
	if comments := rig.linear.comments("SHL-4"); len(comments) != 1 || !strings.Contains(comments[0], "Scope exceeds Q1 budget") {
		t.Errorf("comments = %v", comments)
	}
	// Rejecting an already-Canceled gate returns 409 with no extra writes.
	if code, out := rig.do(t, "POST", planPath+"/issues/SHL-4/reject", `{"reason":"again"}`); code != http.StatusConflict {
		t.Errorf("re-reject: %d %v", code, out)
	}
}

func TestPlanRejectSharesContentLock(t *testing.T) {
	rig := newPlanRig(t)
	// Warm the cache so handlePlanReject blocks specifically on the per-plan content lock.
	rig.do(t, http.MethodGet, planPath, "")

	unlock := rig.srv.plans.locks.lock("content:" + planSlug)
	done := make(chan int, 1)
	go func() {
		code, _ := rig.do(t, http.MethodPost, planPath+"/issues/SHL-4/reject", `{"reason":"Blocked by lock"}`)
		done <- code
	}()

	select {
	case code := <-done:
		unlock()
		t.Fatalf("handlePlanReject completed (%d) while content:%s lock was held", code, planSlug)
	case <-time.After(25 * time.Millisecond):
	}
	unlock()
	if code := <-done; code != http.StatusOK {
		t.Fatalf("handlePlanReject after lock release = %d, want 200", code)
	}
}

func TestPlanGetStuckAgentPaneTail(t *testing.T) {
	rig := newPlanRig(t)
	rig.linear.setState("SHL-2", "Needs Input")
	rig.tmux.setWindows("work",
		tmux.PlanIssueWindow{WindowID: "@2", Session: "main", Name: "stuck-worker", IssueKey: "SHL-2"},
		tmux.PlanIssueWindow{WindowID: "@1", Session: "main", Name: "chart-tab", IssueKey: "SHL-1"},
	)
	stuckWin := tmux.WindowInfo{
		WindowID:          "@2",
		AgentState:        tmux.AgentState("waiting"),
		AgentIdleDuration: "9m",
		Panes: []tmux.PaneInfo{
			{PaneID: "%20", IsActive: false},
			{PaneID: "%21", IsActive: true},
		},
	}
	decisionWin := tmux.WindowInfo{
		WindowID:          "@1",
		AgentState:        tmux.AgentState("active"),
		AgentIdleDuration: "1m",
		Panes:             []tmux.PaneInfo{{PaneID: "%10", IsActive: true}},
	}
	rig.fetcher.result = []sessions.ProjectSession{{Name: "main", Windows: []tmux.WindowInfo{stuckWin, decisionWin}}}

	var mu sync.Mutex
	var captured []string
	rig.srv.plans.capturePane = func(_ context.Context, paneID string, lines int, server string) (string, error) {
		mu.Lock()
		captured = append(captured, server+":"+paneID)
		mu.Unlock()
		if lines != stuckPaneTailLines {
			return "", errors.New("unexpected lines arg")
		}
		var out []string
		for i := 1; i <= 20; i++ {
			out = append(out, "line-"+string(rune('a'+i-1)))
		}
		out[19] = "FAIL internal/operator/state_test.go:118\nBody Timeout Error"
		out = append(out, "", "   ", "")
		return strings.Join(out, "\n"), nil
	}

	code, detail := rig.do(t, http.MethodGet, planPath, "")
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, detail)
	}
	mu.Lock()
	gotCaptured := slices.Clone(captured)
	mu.Unlock()
	if !slices.Equal(gotCaptured, []string{"work:%21"}) {
		t.Fatalf("captured panes = %v, want only [work:%%21]", gotCaptured)
	}

	stuckIss := detailIssue(t, detail, "SHL-2")
	stuckTab := stuckIss["tabs"].([]any)[0].(map[string]any)
	if stuckTab["idle_duration"] != "9m" {
		t.Errorf("idle_duration = %v, want 9m", stuckTab["idle_duration"])
	}
	tail, _ := stuckTab["pane_tail"].(string)
	if !strings.Contains(tail, "Body Timeout Error") {
		t.Errorf("pane_tail = %q, want Body Timeout Error", tail)
	}
	if lines := strings.Split(tail, "\n"); len(lines) != stuckPaneTailLines {
		t.Errorf("pane_tail line count = %d, want %d\n%q", len(lines), stuckPaneTailLines, tail)
	}

	decIss := detailIssue(t, detail, "SHL-1")
	decTab := decIss["tabs"].([]any)[0].(map[string]any)
	if _, has := decTab["pane_tail"]; has {
		t.Errorf("non-stuck tab must omit pane_tail: %v", decTab)
	}
}

func TestPlanGetStuckAgentPaneTailDegradesOnError(t *testing.T) {
	rig := newPlanRig(t)
	rig.linear.setState("SHL-2", "Needs Input")
	rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@2", Session: "main", Name: "stuck-worker", IssueKey: "SHL-2"})
	stuckWin := tmux.WindowInfo{
		WindowID:          "@2",
		AgentState:        tmux.AgentState("waiting"),
		AgentIdleDuration: "4m",
		Panes:             []tmux.PaneInfo{{PaneID: "%21", IsActive: true}},
	}
	rig.fetcher.result = []sessions.ProjectSession{{Name: "main", Windows: []tmux.WindowInfo{stuckWin}}}
	rig.srv.plans.capturePane = func(context.Context, string, int, string) (string, error) {
		return "", context.DeadlineExceeded
	}

	code, detail := rig.do(t, http.MethodGet, planPath, "")
	if code != http.StatusOK {
		t.Fatalf("capture failure must not fail GET /api/plans/{id}: status %d %v", code, detail)
	}
	stuckTab := detailIssue(t, detail, "SHL-2")["tabs"].([]any)[0].(map[string]any)
	if _, has := stuckTab["pane_tail"]; has {
		t.Errorf("failed capture must omit pane_tail: %v", stuckTab)
	}
	if stuckTab["idle_duration"] != "4m" {
		t.Errorf("idle_duration = %v, want 4m", stuckTab["idle_duration"])
	}
}

func TestPlanListIncludeUnbound(t *testing.T) {
	rig := newPlanRig(t)
	base := rig.linear.clock
	rig.linear.projectState = "completed" // Bound completed plan must still be retained (even without `plan` label).
	rig.linear.extraProjects = []fakeExtraProject{
		{
			id:        "proj-unbound-old",
			slugID:    "9a4f12e01234",
			name:      "Multi-Host Sync",
			state:     "started",
			url:       "https://linear.app/x/project/p-9a4f12e01234",
			updatedAt: base.Add(-10 * time.Minute),
			labels:    []string{"Plan"}, // case-insensitive match
			issues: []*fakeIssue{
				{key: "SHL-21", title: "Choose protocol", kind: "decision", state: "Ready"},
			},
		},
		{
			id:        "proj-unbound-new",
			slugID:    "8b3e01f09876",
			name:      "Newest Unbound",
			state:     "planned",
			url:       "https://linear.app/x/project/p-8b3e01f09876",
			updatedAt: base.Add(10 * time.Minute),
			labels:    []string{"plan", "roadmap"},
			issues: []*fakeIssue{
				{key: "SHL-31", title: "Design spec", kind: "research", state: "Ready"},
				{key: "SHL-32", title: "Gate launch", kind: "gate", state: "Ready"},
			},
		},
		{
			id:        "proj-unlabeled",
			slugID:    "cafe00001111",
			name:      "Company Ops",
			state:     "started",
			url:       "https://linear.app/x/project/p-cafe00001111",
			updatedAt: base.Add(15 * time.Minute),
			labels:    []string{"ops"},
			issues: []*fakeIssue{
				{key: "SHL-99", title: "Should not hydrate", kind: "build", state: "Ready"},
			},
		},
		{
			id:        "proj-done",
			slugID:    "deadbeef0001",
			name:      "Archived Completed",
			state:     "completed",
			url:       "https://linear.app/x/project/p-deadbeef0001",
			updatedAt: base.Add(20 * time.Minute),
			labels:    []string{"plan"},
		},
		{
			id:        "proj-canceled",
			slugID:    "deadbeef0002",
			name:      "Dropped Plan",
			state:     "Canceled",
			url:       "https://linear.app/x/project/p-deadbeef0002",
			updatedAt: base.Add(30 * time.Minute),
			labels:    []string{"plan"},
		},
	}

	// Default GET /api/plans and explicit falsy include_unbound remain bound-only.
	for _, path := range []string{"/api/plans", "/api/plans?include_unbound=0", "/api/plans?include_unbound=false"} {
		code, list := rig.do(t, http.MethodGet, path, "")
		if code != http.StatusOK {
			t.Fatalf("%s: status %d %v", path, code, list)
		}
		rows := list["plans"].([]any)
		if len(rows) != 1 || rows[0].(map[string]any)["slug_id"] != planSlug {
			t.Fatalf("%s: expected only bound plan %s, got %v", path, planSlug, rows)
		}
	}

	// ?include_unbound=1 returns bound first, then active plan-labeled unbound ordered by UpdatedAt desc.
	// Unlabeled projects and terminal projects must never trigger GetProjectGraph.
	code, list := rig.do(t, http.MethodGet, "/api/plans?include_unbound=1", "")
	if code != http.StatusOK || list["configured"] != true {
		t.Fatalf("status %d: %v", code, list)
	}
	rig.linear.mu.Lock()
	gReqs := rig.linear.graphRequests
	rig.linear.mu.Unlock()
	if gReqs != 3 {
		t.Fatalf("expected exactly 3 GetProjectGraph calls (1 bound + 2 labeled unbound), got %d", gReqs)
	}
	rows := list["plans"].([]any)
	if len(rows) != 3 {
		t.Fatalf("expected 3 plans (1 bound + 2 active unbound), got %d: %v", len(rows), rows)
	}
	r0 := rows[0].(map[string]any)
	r1 := rows[1].(map[string]any)
	r2 := rows[2].(map[string]any)
	if r0["slug_id"] != planSlug || asJSON(t, r0["workspaces"]) != `["work"]` {
		t.Errorf("row[0] = %v, want bound %s", r0, planSlug)
	}
	if r1["slug_id"] != "8b3e01f09876" || r1["name"] != "Newest Unbound" || asJSON(t, r1["workspaces"]) != `[]` {
		t.Errorf("row[1] = %v, want Newest Unbound with empty workspaces []", r1)
	}
	if c1 := r1["counts"].(map[string]any); c1["needs_you"] != 1.0 || c1["ai_ready"] != 1.0 {
		t.Errorf("row[1] counts = %v", c1)
	}
	if r2["slug_id"] != "9a4f12e01234" || r2["name"] != "Multi-Host Sync" || asJSON(t, r2["workspaces"]) != `[]` {
		t.Errorf("row[2] = %v, want Multi-Host Sync with empty workspaces []", r2)
	}
	if c2 := r2["counts"].(map[string]any); c2["needs_you"] != 1.0 {
		t.Errorf("row[2] counts = %v", c2)
	}

	// Second request hits HostCache for ListProjects and graphs (zero new Linear requests).
	_, _, reqsBefore := rig.linear.snapshot()
	code, _ = rig.do(t, http.MethodGet, "/api/plans?include_unbound=true", "")
	if code != http.StatusOK {
		t.Fatalf("cached ?include_unbound=true failed: %d", code)
	}
	_, _, reqsAfter := rig.linear.snapshot()
	if reqsAfter != reqsBefore {
		t.Errorf("expected HostCache hit with 0 Linear requests, got %d -> %d", reqsBefore, reqsAfter)
	}

	// Binding an unbound plan invalidates the project list cache and moves it into bound rows.
	code, _ = rig.do(t, http.MethodPost, "/api/plans/8b3e01f09876/bind", `{"server":"spare"}`)
	if code != http.StatusOK {
		t.Fatalf("bind unbound plan: %d", code)
	}
	code, list = rig.do(t, http.MethodGet, "/api/plans?include_unbound=1", "")
	if code != http.StatusOK {
		t.Fatalf("after bind: %d", code)
	}
	rows = list["plans"].([]any)
	if len(rows) != 3 {
		t.Fatalf("expected 3 plans after bind, got %d: %v", len(rows), rows)
	}
	// Bound plans are sorted by slug_id: 573761b6c268 then 8b3e01f09876, then unbound 9a4f12e01234.
	if rows[0].(map[string]any)["slug_id"] != planSlug || rows[1].(map[string]any)["slug_id"] != "8b3e01f09876" || asJSON(t, rows[1].(map[string]any)["workspaces"]) != `["spare"]` {
		t.Errorf("expected bound plans sorted first, got %v", rows)
	}
	if rows[2].(map[string]any)["slug_id"] != "9a4f12e01234" || asJSON(t, rows[2].(map[string]any)["workspaces"]) != `[]` {
		t.Errorf("expected remaining unbound plan last, got %v", rows)
	}
}

func TestPlanListIncludeUnbound_UUIDDedupAndDegradation(t *testing.T) {
	// 1. Workspace bound by UUID deduplicates against ListProjects SlugID.
	rig := newPlanRig(t)
	rig.tmux.bindings["work"] = "proj-1"
	rig.linear.extraProjects = []fakeExtraProject{
		{
			id:        "proj-ok",
			slugID:    "111122223333",
			name:      "Healthy Unbound",
			state:     "started",
			url:       "https://linear.app/x/project/p-111122223333",
			updatedAt: rig.linear.clock.Add(time.Minute),
			labels:    []string{"plan"},
			issues:    []*fakeIssue{{key: "SHL-41", title: "Ready task", kind: "build", state: "Ready"}},
		},
		{
			id:        "proj-bad",
			slugID:    "444455556666",
			name:      "Broken Unbound",
			state:     "started",
			url:       "https://linear.app/x/project/p-444455556666",
			updatedAt: rig.linear.clock,
			labels:    []string{"plan"},
			failGraph: true,
		},
	}

	code, list := rig.do(t, http.MethodGet, "/api/plans?include_unbound=1", "")
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, list)
	}
	rows := list["plans"].([]any)
	if len(rows) != 3 {
		t.Fatalf("expected 3 deduplicated rows (1 bound + 2 unbound), got %d: %v", len(rows), rows)
	}
	if rows[0].(map[string]any)["slug_id"] != planSlug {
		t.Errorf("bound UUID row should resolve to %s: %v", planSlug, rows[0])
	}
	okRow := rows[1].(map[string]any)
	if okRow["slug_id"] != "111122223333" || okRow["error"] != nil || okRow["counts"] == nil {
		t.Errorf("healthy unbound row = %v", okRow)
	}
	badRow := rows[2].(map[string]any)
	if badRow["slug_id"] != "444455556666" || badRow["name"] != "Broken Unbound" || badRow["url"] != "https://linear.app/x/project/p-444455556666" || asJSON(t, badRow["workspaces"]) != `[]` {
		t.Errorf("failing unbound row metadata = %v", badRow)
	}
	if badRow["error"] == nil || badRow["error"] == "" || badRow["counts"] != nil {
		t.Errorf("failing unbound row should have error and omit counts: %v", badRow)
	}

	// 2. ListProjects failure gracefully degrades to returning bound plans with HTTP 200.
	rig2 := newPlanRig(t)
	rig2.linear.failNext("projects(first: 50, orderBy: updatedAt)")
	code, list = rig2.do(t, http.MethodGet, "/api/plans?include_unbound=1", "")
	if code != http.StatusOK {
		t.Fatalf("ListProjects failure must return 200 with bound plans: %d %v", code, list)
	}
	rows = list["plans"].([]any)
	if len(rows) != 1 || rows[0].(map[string]any)["slug_id"] != planSlug {
		t.Errorf("expected degraded bound-only list, got %v", rows)
	}
}

func TestPlanDiscover(t *testing.T) {
	rig := newPlanRig(t)
	base := rig.linear.clock
	rig.linear.extraProjects = []fakeExtraProject{
		{
			id:        "proj-linked",
			slugID:    "111122223333",
			name:      "Grid Layout",
			state:     "started",
			url:       "https://linear.app/x/project/p-111122223333",
			updatedAt: base.Add(2 * time.Minute),
			labels:    []string{"plan"},
		},
		{
			id:        "proj-unlinked",
			slugID:    "444455556666",
			name:      "Grid Migration",
			state:     "planned",
			url:       "https://linear.app/x/project/p-444455556666",
			updatedAt: base.Add(time.Minute),
			labels:    []string{"infra"},
		},
		{
			id:        "proj-done",
			slugID:    "999988887777",
			name:      "Old Grid",
			state:     "completed",
			url:       "https://linear.app/x/project/p-999988887777",
			updatedAt: base.Add(3 * time.Minute),
			labels:    []string{"plan"},
		},
	}

	// Unfiltered discover returns all 3 non-terminal projects (bound Plan to Plan + Grid Layout + Grid Migration),
	// excludes completed, joins bound_workspaces, and makes zero GetProjectGraph calls.
	code, out := rig.do(t, http.MethodGet, "/api/plans/discover", "")
	if code != http.StatusOK || out["configured"] != true {
		t.Fatalf("GET /api/plans/discover = %d %v", code, out)
	}
	projects := out["projects"].([]any)
	if len(projects) != 3 {
		t.Fatalf("expected 3 non-terminal discover rows, got %d: %v", len(projects), projects)
	}
	rig.linear.mu.Lock()
	gReqs := rig.linear.graphRequests
	rig.linear.mu.Unlock()
	if gReqs != 0 {
		t.Fatalf("GET /api/plans/discover must make 0 GetProjectGraph calls, got %d", gReqs)
	}

	// Verify linked + bound_workspaces join.
	bySlug := map[string]map[string]any{}
	for _, raw := range projects {
		m := raw.(map[string]any)
		bySlug[m["slug_id"].(string)] = m
	}
	if bySlug["111122223333"]["linked"] != true || bySlug["444455556666"]["linked"] != false {
		t.Fatalf("unexpected linked flags: %v", bySlug)
	}
	if asJSON(t, bySlug[planSlug]["bound_workspaces"]) != `["work"]` || bySlug[planSlug]["linked"] != false {
		t.Fatalf("bound project row = %v", bySlug[planSlug])
	}

	// ?q=grid filters case-insensitively and excludes Plan to Plan.
	code, out = rig.do(t, http.MethodGet, "/api/plans/discover?q=GRID", "")
	if code != http.StatusOK {
		t.Fatalf("?q=GRID = %d %v", code, out)
	}
	filtered := out["projects"].([]any)
	if len(filtered) != 2 {
		t.Fatalf("expected 2 ?q=GRID matches, got %d: %v", len(filtered), filtered)
	}

	// Unconfigured returns 200 {configured: false, projects: []}.
	rig.key = ""
	code, out = rig.do(t, http.MethodGet, "/api/plans/discover", "")
	if code != http.StatusOK || out["configured"] != false || asJSON(t, out["projects"]) != `[]` {
		t.Fatalf("unconfigured discover = %d %v", code, out)
	}
}

func TestPlanLinkAndUnlink(t *testing.T) {
	rig := newPlanRig(t)
	rig.linear.extraProjects = []fakeExtraProject{
		{
			id:        "proj-alpha",
			slugID:    "111122223333",
			name:      "Alpha Plan",
			state:     "started",
			url:       "https://linear.app/x/project/p-111122223333",
			updatedAt: rig.linear.clock,
			labels:    []string{"roadmap"},
			issues:    []*fakeIssue{{key: "SHL-11", title: "Build Alpha", kind: "build", state: "Ready"}},
		},
	}

	// 1. Before linking, Alpha Plan is absent from ?include_unbound=1.
	code, list := rig.do(t, http.MethodGet, "/api/plans?include_unbound=1", "")
	if code != http.StatusOK || len(list["plans"].([]any)) != 1 {
		t.Fatalf("expected only bound plan before link, got %d %v", code, list)
	}

	// 2. POST /api/plans/{id}/link attaches `plan` while preserving `roadmap` and invalidates projects cache.
	code, res := rig.do(t, http.MethodPost, "/api/plans/111122223333/link", `{}`)
	if code != http.StatusOK || res["slug_id"] != "111122223333" || res["label"] != "plan" || res["linked"] != true || res["changed"] != true {
		t.Fatalf("link response = %d %v", code, res)
	}
	if !slices.Equal(rig.linear.extraProjects[0].labels, []string{"roadmap", "plan"}) {
		t.Fatalf("expected preserved roadmap + plan labels, got %v", rig.linear.extraProjects[0].labels)
	}

	// Now Alpha Plan appears in ?include_unbound=1 immediately (cache invalidated).
	code, list = rig.do(t, http.MethodGet, "/api/plans?include_unbound=1", "")
	if code != http.StatusOK || len(list["plans"].([]any)) != 2 {
		t.Fatalf("expected bound + linked plan after link, got %d %v", code, list)
	}

	// 3. Repeat link is idempotent (changed: false).
	code, res = rig.do(t, http.MethodPost, "/api/plans/111122223333/link", ``)
	if code != http.StatusOK || res["linked"] != true || res["changed"] != false {
		t.Fatalf("repeat link = %d %v", code, res)
	}

	// 4. Unlink removes `plan` while preserving `roadmap` and removes it from ?include_unbound=1.
	code, res = rig.do(t, http.MethodPost, "/api/plans/111122223333/unlink", ``)
	if code != http.StatusOK || res["linked"] != false || res["changed"] != true {
		t.Fatalf("unlink = %d %v", code, res)
	}
	if !slices.Equal(rig.linear.extraProjects[0].labels, []string{"roadmap"}) {
		t.Fatalf("expected roadmap preserved after unlink, got %v", rig.linear.extraProjects[0].labels)
	}
	code, list = rig.do(t, http.MethodGet, "/api/plans?include_unbound=1", "")
	if code != http.StatusOK || len(list["plans"].([]any)) != 1 {
		t.Fatalf("expected unlinked plan removed from ?include_unbound=1, got %d %v", code, list)
	}

	// Repeat unlink is idempotent (changed: false).
	code, res = rig.do(t, http.MethodPost, "/api/plans/111122223333/unlink", ``)
	if code != http.StatusOK || res["linked"] != false || res["changed"] != false {
		t.Fatalf("repeat unlink = %d %v", code, res)
	}

	// 5. Validation & error mapping (400 / 404 / 429 / 503).
	if code, _ = rig.do(t, http.MethodPost, "/api/plans/bad_id/link", ``); code != http.StatusBadRequest {
		t.Errorf("bad id status = %d, want 400", code)
	}
	if code, _ = rig.do(t, http.MethodPost, "/api/plans/111122223333/link", `{"extra":1}`); code != http.StatusBadRequest {
		t.Errorf("unknown field status = %d, want 400", code)
	}
	if code, _ = rig.do(t, http.MethodPost, "/api/plans/ffffffffffff/link", ``); code != http.StatusNotFound {
		t.Errorf("unknown plan status = %d, want 404", code)
	}

	rig.linear.mu.Lock()
	rig.linear.rateLimitReset = rig.srv.now().Add(45 * time.Second)
	rig.linear.mu.Unlock()
	req := httptest.NewRequest(http.MethodPost, "/api/plans/111122223333/link", nil)
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("rate-limited link = %d Retry-After=%q, want 429 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
	rig.linear.mu.Lock()
	rig.linear.rateLimitReset = time.Time{}
	rig.linear.mu.Unlock()

	rig.key = ""
	if code, _ = rig.do(t, http.MethodPost, "/api/plans/111122223333/link", ``); code != http.StatusServiceUnavailable {
		t.Errorf("unconfigured link = %d, want 503", code)
	}
	if code, _ = rig.do(t, http.MethodPost, "/api/plans/111122223333/unlink", ``); code != http.StatusServiceUnavailable {
		t.Errorf("unconfigured unlink = %d, want 503", code)
	}
}

func TestPlanBind_BestEffortAutoLabel(t *testing.T) {
	// 1. Successful bind applies `plan` label automatically.
	rig := newPlanRig(t)
	code, _ := rig.do(t, http.MethodPost, planPath+"/bind", `{"server":"spare"}`)
	if code != http.StatusOK {
		t.Fatalf("bind status = %d", code)
	}
	if !slices.Contains(rig.linear.labels, "plan") {
		t.Fatalf("expected bind to auto-apply plan label, got %v", rig.linear.labels)
	}

	// 2. Failure during projectLabelCreate logs warning and still succeeds bind (200).
	rig2 := newPlanRig(t)
	rig2.linear.failNext("projectLabelCreate")
	code, _ = rig2.do(t, http.MethodPost, planPath+"/bind", `{"server":"spare"}`)
	if code != http.StatusOK || rig2.tmux.bindings["spare"] != planSlug {
		t.Fatalf("bind should succeed even if auto-label fails: code=%d binding=%q", code, rig2.tmux.bindings["spare"])
	}
	if !strings.Contains(rig2.logs.String(), "plan bind auto-label failed") {
		t.Errorf("expected warning in logs on auto-label failure, got %s", rig2.logs.String())
	}
}

func TestPlanList_LeadOwnerHostAndKnownHosts(t *testing.T) {
	rig := newPlanRig(t)
	hostsFile := filepath.Join(t.TempDir(), "hosts.yaml")
	if err := hosts.Save(hostsFile, hosts.File{
		Version: hosts.StoreVersion,
		Hosts:   []hosts.Host{{Name: "aws-02", URL: "https://aws-02.example.ts.net"}},
	}); err != nil {
		t.Fatal(err)
	}
	rig.srv.hostsPathFn = func() (string, error) { return hostsFile, nil }
	rig.srv.hostname = "aws-01.internal"
	rig.linear.viewer = linear.Viewer{ID: "u-me", Name: "Sahil", Email: "sahil@shll.ai"}
	rig.linear.lead = &linear.ProjectLead{ID: "u-me", Name: "Sahil", DisplayName: "sahil", Email: "sahil@shll.ai"}
	rig.linear.content = "## Goal\nShip it.\n\n## Policy\n- authority: build\n- owner_host: aws-01\n"
	rig.linear.extraProjects = []fakeExtraProject{
		{
			id:        "proj-priya",
			slugID:    "111122223333",
			name:      "Teammate Plan",
			state:     "started",
			url:       "https://linear.app/x/project/p-111122223333",
			updatedAt: rig.linear.clock.Add(time.Minute),
			lead:      &linear.ProjectLead{ID: "u-priya", Name: "Priya", DisplayName: "priya", Email: "priya@shll.ai"},
			labels:    []string{"plan"},
		},
		{
			id:        "proj-unassigned",
			slugID:    "444455556666",
			name:      "Unassigned Plan",
			state:     "started",
			url:       "https://linear.app/x/project/p-444455556666",
			updatedAt: rig.linear.clock,
			labels:    []string{"plan"},
		},
	}

	code, list := rig.do(t, http.MethodGet, "/api/plans?include_unbound=1", "")
	if code != http.StatusOK {
		t.Fatalf("GET /api/plans = %d %v", code, list)
	}
	if list["local_host"] != "aws-01" {
		t.Errorf("local_host = %v, want aws-01", list["local_host"])
	}
	if asJSON(t, list["known_hosts"]) != `["aws-01","aws-02"]` {
		t.Errorf("known_hosts = %v, want [aws-01 aws-02]", list["known_hosts"])
	}
	rows := list["plans"].([]any)
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d: %v", len(rows), rows)
	}
	r0 := rows[0].(map[string]any)
	lead0 := r0["lead"].(map[string]any)
	if lead0["id"] != "u-me" || lead0["is_me"] != true || r0["owner_host"] != "aws-01" {
		t.Errorf("row[0] lead/owner_host = %v", r0)
	}
	r1 := rows[1].(map[string]any)
	lead1 := r1["lead"].(map[string]any)
	if lead1["id"] != "u-priya" || lead1["is_me"] != nil || r1["owner_host"] != nil {
		t.Errorf("row[1] lead/owner_host = %v", r1)
	}
	r2 := rows[2].(map[string]any)
	if r2["lead"] != nil {
		t.Errorf("row[2] expected nil lead, got %v", r2["lead"])
	}

	// GET /api/plans/{id} includes project.lead with is_me.
	code, detail := rig.do(t, http.MethodGet, planPath, "")
	if code != http.StatusOK {
		t.Fatalf("GET %s = %d %v", planPath, code, detail)
	}
	proj := detail["project"].(map[string]any)
	projLead := proj["lead"].(map[string]any)
	if projLead["id"] != "u-me" || projLead["is_me"] != true {
		t.Errorf("project.lead = %v, want u-me with is_me=true", projLead)
	}
}

func TestPlanDiscover_TokenizedSearchAndLead(t *testing.T) {
	rig := newPlanRig(t)
	base := rig.linear.clock
	rig.linear.viewer = linear.Viewer{ID: "u-me", Name: "Sahil", Email: "sahil@shll.ai"}
	rig.linear.lead = &linear.ProjectLead{ID: "u-me", Name: "Sahil", Email: "sahil@shll.ai"}
	rig.linear.extraProjects = []fakeExtraProject{
		{
			id:        "proj-grid-disc",
			slugID:    "51817d4c0aaf",
			name:      "Grid · Discussion backlog",
			state:     "started",
			url:       "https://linear.app/shllai/project/grid-discussion-51817d4c0aaf",
			updatedAt: base.Add(2 * time.Minute),
			lead:      &linear.ProjectLead{ID: "u-priya", Name: "Priya", DisplayName: "priya", Email: "priya@shll.ai"},
			labels:    []string{"plan"},
		},
	}

	// Tokenized query "grid discussion" matches "Grid · Discussion backlog" despite middle dot.
	code, out := rig.do(t, http.MethodGet, "/api/plans/discover?q=grid+discussion", "")
	if code != http.StatusOK {
		t.Fatalf("discover = %d %v", code, out)
	}
	projs := out["projects"].([]any)
	if len(projs) != 1 || projs[0].(map[string]any)["slug_id"] != "51817d4c0aaf" {
		t.Fatalf("expected Grid · Discussion backlog, got %v", projs)
	}
	lead := projs[0].(map[string]any)["lead"].(map[string]any)
	if lead["name"] != "Priya" || lead["is_me"] != nil {
		t.Errorf("discover row lead = %v", lead)
	}

	// Tokenized query can also match across lead name + project name.
	code, out = rig.do(t, http.MethodGet, "/api/plans/discover?q=priya+backlog", "")
	if code != http.StatusOK || len(out["projects"].([]any)) != 1 {
		t.Fatalf("lead+name tokenized discover = %d %v", code, out)
	}
}

func TestPlanList_ViewerFailureDegradesIsMe(t *testing.T) {
	rig := newPlanRig(t)
	rig.linear.lead = &linear.ProjectLead{ID: "u-me", Name: "Sahil", Email: "sahil@shll.ai"}
	rig.linear.failNext("viewer {")

	code, list := rig.do(t, http.MethodGet, "/api/plans", "")
	if code != http.StatusOK {
		t.Fatalf("GET /api/plans with failing viewer must still return 200, got %d %v", code, list)
	}
	rows := list["plans"].([]any)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %v", rows)
	}
	lead := rows[0].(map[string]any)["lead"].(map[string]any)
	if lead["id"] != "u-me" || lead["is_me"] != nil {
		t.Errorf("expected is_me degraded to false/omitted when viewer lookup fails, got %v", lead)
	}
}
