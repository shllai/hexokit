package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"hexokit/internal/cron"
	"hexokit/internal/prstatus"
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

func TestPlanGet(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "viewport", IssueKey: "SHL-2"})
	url, number := "https://github.com/x/y/pull/7", 7
	rig.fetcher.result = []sessions.ProjectSession{{Name: "main", Windows: []tmux.WindowInfo{
		{WindowID: "@3", AgentState: tmux.AgentState("active"), PrURL: &url, PrNumber: &number, PrState: "open", PrIsDraft: true},
	}}}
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
		{"unknown issue", "POST", planPath + "/issues/SHL-99/answer", `{"result":"x"}`, 404},
		{"unknown issue state", "POST", planPath + "/issues/SHL-99/state", `{"state":"Ready"}`, 404},
		{"unknown issue chart", "POST", planPath + "/issues/SHL-99/chart", ``, 404},
		{"answer a build", "POST", planPath + "/issues/SHL-2/answer", `{"result":"x"}`, 409},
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
	want := `{"name":"Plan to Plan","previous":"aaaaaaaaaaaa","slug_id":"573761b6c268","workspace":"spare"}`
	if code != http.StatusOK || asJSON(t, out) != want || rig.tmux.bindings["spare"] != planSlug {
		t.Fatalf("bind: %d %s, binding %q", code, asJSON(t, out), rig.tmux.bindings["spare"])
	}
	assertWake(t, rig, "spare", "plan-bind")

	rig.do(t, "GET", planPath, "")
	rig.linear.setState("SHL-1", "Backlog")
	code, out = rig.do(t, "POST", planPath+"/refresh", "")
	if code != http.StatusOK || detailIssue(t, out, "SHL-1")["canonical_state"] != "Backlog" {
		t.Fatalf("refresh must bypass the cache: %d %v", code, out)
	}
}

func assertWake(t *testing.T, rig *planRig, server, reason string) {
	t.Helper()
	marker, ok, err := cron.ReadWakeMarker(rig.cronDir, server)
	if err != nil || !ok || marker.Reason != reason {
		t.Errorf("wake marker for %s = %+v ok=%v err=%v, want reason %q", server, marker, ok, err, reason)
	}
}

func TestPlanAnswer(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.bindings["spare"] = planSlug
	if _, err := cron.SeedOperatorLoop(rig.cronDir, "work", rig.srv.now()); err != nil {
		t.Fatal(err)
	}
	rig.do(t, "GET", planPath, "")

	code, out := rig.do(t, "POST", answerPath, `{"result":"- WebGL wins.\nDetail."}`)
	if code != http.StatusOK || out["state"] != "Done" || out["issue"] != "SHL-1" {
		t.Fatalf("answer: %d %v", code, out)
	}
	if got := asJSON(t, out["woke"]); got != `[{"loop":false,"workspace":"spare"},{"loop":true,"workspace":"work"}]` {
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
	if opts.Where != "checkout" || opts.RepoRoot != "/op/root" || opts.Session != "main" || !strings.HasPrefix(opts.Task, "# Chart: SHL-1") {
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

func TestPlanChartRollsBackAnUnstampedTab(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.stampErr = errors.New("set-option failed")
	code, out := rig.do(t, "POST", planPath+"/issues/SHL-1/chart", `{"session":"main"}`)
	if code != http.StatusInternalServerError {
		t.Fatalf("status %d: %v", code, out)
	}
	if !rig.ops.killWindowCalled || rig.ops.killWindowID != "@9" {
		t.Errorf("window not killed: called=%v id=%q", rig.ops.killWindowCalled, rig.ops.killWindowID)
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
