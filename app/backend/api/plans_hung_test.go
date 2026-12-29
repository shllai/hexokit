package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"hexokit/internal/tmux"
)

// finishWithin fails when call is still running after limit.
func finishWithin(t *testing.T, name string, limit time.Duration, call func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		call()
	}()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("%s still running after %s", name, limit)
	}
}

// hubClient attaches a state client that subscribes to no server, so nothing
// but the watcher reads tmux.
func hubClient(t *testing.T, srv *Server) *stateConn {
	t.Helper()
	srv.initSSEHub()
	conn := newTestStateConn(srv.sseHub, "plans-hung", 16)
	srv.sseHub.replayGlobalSlots(conn)
	t.Cleanup(func() { srv.sseHub.dropStateConn(conn) })
	return conn
}

func expectPlanEvents(t *testing.T, conn *stateConn, want int, when string) {
	t.Helper()
	if got := plansFrames(t, conn); len(got) != want {
		t.Fatalf("%s: %d plans events, want %d", when, len(got), want)
	}
}

func tabServers(t *testing.T, detail map[string]any, key string) []string {
	t.Helper()
	out := []string{}
	for _, tab := range detailIssue(t, detail, key)["tabs"].([]any) {
		out = append(out, tab.(map[string]any)["server"].(string))
	}
	return out
}

// newPlanTwoServerRig binds a plan to two real servers, run as xk serve runs
// them. The second sorts first; stop suspends it until the returned resume or
// the test's end.
func newPlanTwoServerRig(t *testing.T) (rig *planTmuxRig, hung string, stop func() (resume func())) {
	t.Helper()
	rig = newPlanTmuxRig(t, "")
	hung = testSocketName("plan-a-hung")
	t.Cleanup(func() { _ = tmux.KillServer(hung) })
	other := &planTmuxRig{planRig: rig.planRig, server: hung}
	other.tmuxRun(t, "-f", "/dev/null", "new-session", "-d", "-s", "home")
	pid, err := strconv.Atoi(other.tmuxRun(t, "display-message", "-p", "#{pid}"))
	if err != nil {
		t.Fatalf("server pid: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := tmux.SetPlanProject(ctx, hung, planSlug); err != nil {
		t.Fatalf("bind: %v", err)
	}
	rig.srv.plans.listServers = func(context.Context) ([]string, error) { return []string{hung, rig.server}, nil }
	rig.srv.plans.workspaceTimeout = time.Second
	tmux.EnableCommandPipe()
	t.Cleanup(tmux.DisableCommandPipe)
	return rig, hung, func() func() {
		if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
			t.Fatalf("stop server: %v", err)
		}
		resume := func() { _ = syscall.Kill(pid, syscall.SIGCONT) }
		// Registered last, so no later cleanup waits on a stopped server.
		t.Cleanup(resume)
		return resume
	}
}

// Two of a plan's workspaces run on real tmux servers and one is stopped with
// SIGSTOP, so it accepts connections and answers nothing.
func TestPlanWithAHungServerOnRealTmux(t *testing.T) {
	rig, _, stop := newPlanTwoServerRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	conn := hubClient(t, rig.srv)
	watch := newPlanWatcher(rig.srv)
	pass := func() {
		t.Helper()
		finishWithin(t, "watcher pass", 10*time.Second, func() { watch.pass(context.Background()) })
	}
	pass()
	expectPlanEvents(t, conn, 1, "first observation")
	pass()
	expectPlanEvents(t, conn, 0, "no change")

	stop()
	pass()
	expectPlanEvents(t, conn, 0, "a server hangs")

	window := rig.tmuxRun(t, "new-window", "-d", "-P", "-F", "#{window_id}")
	if err := tmux.SetWindowPlanIssue(ctx, rig.server, window, "SHL-2"); err != nil {
		t.Fatalf("link tab: %v", err)
	}
	pass()
	expectPlanEvents(t, conn, 1, "tab opened in the healthy workspace")

	var code int
	var detail map[string]any
	finishWithin(t, "GET plan", 10*time.Second, func() { code, detail = rig.do(t, http.MethodGet, planPath, "") })
	if code != http.StatusOK || !slices.Equal(tabServers(t, detail, "SHL-2"), []string{rig.server}) {
		t.Fatalf("GET plan: %d %v", code, detail)
	}
	finishWithin(t, "GET plans", 10*time.Second, func() { code, detail = rig.do(t, http.MethodGet, "/api/plans", "") })
	if code != http.StatusOK {
		t.Fatalf("GET plans: %d %v", code, detail)
	}
}

// The issue's tab is on the server that stops answering: charting must not open
// a second one, and focuses it again once the server resumes.
func TestPlanChartWhileTheTabsServerHangs(t *testing.T) {
	rig, hung, stop := newPlanTwoServerRig(t)
	other := &planTmuxRig{planRig: rig.planRig, server: hung}
	chart := func(server string) (code int, out map[string]any) {
		t.Helper()
		body := `{"session":"home"}`
		if server != "" {
			body = `{"session":"home","server":"` + server + `"}`
		}
		finishWithin(t, "chart", 20*time.Second, func() {
			code, out = rig.do(t, http.MethodPost, planPath+"/issues/SHL-1/chart", body)
		})
		return code, out
	}
	linked := func() int {
		t.Helper()
		n := 0
		for _, window := range append(rig.windows(t), other.windows(t)...) {
			if strings.HasSuffix(window, "=SHL-1") {
				n++
			}
		}
		return n
	}
	code, out := chart(hung)
	id, _ := out["window_id"].(string)
	if code != http.StatusOK || out["created"] != true {
		t.Fatalf("chart: %d %v", code, out)
	}
	healthy := rig.windows(t)

	resume := stop()
	for _, server := range []string{"", rig.server, hung} {
		code, out := chart(server)
		msg, _ := out["error"].(string)
		if code != http.StatusInternalServerError || !strings.Contains(msg, hung) {
			t.Fatalf("chart naming %q while hung: %d %v", server, code, out)
		}
	}
	if got := rig.windows(t); !slices.Equal(got, healthy) {
		t.Fatalf("healthy windows = %q, want %q", got, healthy)
	}

	resume()
	code, out = chart("")
	if code != http.StatusOK || out["created"] != false || out["server"] != hung || out["window_id"] != id {
		t.Fatalf("chart after resume: %d %v", code, out)
	}
	if n := linked(); n != 1 {
		t.Errorf("%d tabs for the issue, want 1", n)
	}
}

// Two hung workspaces sort before a healthy one. Read one after another they
// would use up the pass before it reached the healthy one.
func TestPlanHungWorkspacesDoNotStarveAHealthyOne(t *testing.T) {
	rig := newPlanRig(t)
	rig.ops.listServersResult = []string{"a", "b", "work"}
	rig.tmux.bindings = map[string]string{"a": planSlug, "b": planSlug, "work": planSlug}
	var hung bool
	stall := func(ctx context.Context, server string) error {
		if hung && server != "work" {
			<-ctx.Done()
		}
		return ctx.Err() // like tmux, nothing answers an expired call
	}
	bound, windows := rig.srv.plans.boundProject, rig.srv.plans.issueWindows
	rig.srv.plans.boundProject = func(ctx context.Context, server string) (string, error) {
		if err := stall(ctx, server); err != nil {
			return "", err
		}
		return bound(ctx, server)
	}
	rig.srv.plans.issueWindows = func(ctx context.Context, server string) ([]tmux.PlanIssueWindow, error) {
		if err := stall(ctx, server); err != nil {
			return nil, err
		}
		return windows(ctx, server)
	}
	rig.srv.plans.workspaceTimeout = 800 * time.Millisecond
	conn := hubClient(t, rig.srv)
	watch := newPlanWatcher(rig.srv)
	watch.passTimeout = 2 * time.Second

	watch.pass(context.Background())
	expectPlanEvents(t, conn, 1, "first observation")

	hung = true
	rig.fetcher.result = planSnapshot(tabWindow("@3", ""))
	rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "t", IssueKey: "SHL-2"})
	finishWithin(t, "watcher pass", 10*time.Second, func() { watch.pass(context.Background()) })
	expectPlanEvents(t, conn, 1, "tab opened in the healthy workspace")
}

// The order tabs are listed in follows the workspaces, not which read finishes
// first.
func TestPlanTabOrderIgnoresCompletionOrder(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.bindings["spare"] = planSlug
	rig.fetcher.result = planSnapshot(tabWindow("@3", ""))
	for _, server := range []string{"spare", "work"} {
		rig.tmux.setWindows(server, tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "t", IssueKey: "SHL-2"})
	}
	windows := rig.srv.plans.issueWindows
	workDone := make(chan struct{})
	rig.srv.plans.issueWindows = func(ctx context.Context, server string) ([]tmux.PlanIssueWindow, error) {
		if server == "spare" {
			<-workDone
		} else {
			defer close(workDone)
		}
		return windows(ctx, server)
	}
	var code int
	var detail map[string]any
	finishWithin(t, "GET plan", 10*time.Second, func() { code, detail = rig.do(t, http.MethodGet, planPath, "") })
	if code != http.StatusOK || !slices.Equal(tabServers(t, detail, "SHL-2"), []string{"spare", "work"}) {
		t.Fatalf("GET plan: %d %v", code, detail)
	}
}

// silenceLinear makes the fake answer nothing until the test ends or release.
func silenceLinear(t *testing.T, rig *planRig) (release func()) {
	t.Helper()
	silent := make(chan struct{})
	release = sync.OnceFunc(func() { close(silent) })
	// Runs before the fake's Close, which waits for open requests.
	t.Cleanup(release)
	rig.linear.mu.Lock()
	rig.linear.silent = silent
	rig.linear.mu.Unlock()
	return release
}

// expiring makes the fake tab reads fail on an expired context, as tmux does.
func expiring(rig *planRig) {
	windows := rig.srv.plans.issueWindows
	rig.srv.plans.issueWindows = func(ctx context.Context, server string) ([]tmux.PlanIssueWindow, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return windows(ctx, server)
	}
}

func TestPlanWatcherUnresponsiveLinear(t *testing.T) {
	const otherPlan = "0123456789ab"
	rig := newPlanRig(t)
	rig.tmux.bindings["spare"] = otherPlan
	rig.fetcher.result = planSnapshot(tabWindow("@3", ""), tabWindow("@4", ""))
	expiring(rig)
	silenceLinear(t, rig)
	var nowMu sync.Mutex
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	rig.srv.nowFn = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	conn := hubClient(t, rig.srv)
	watch := newPlanWatcher(rig.srv)
	watch.probeWait = 100 * time.Millisecond
	watch.passTimeout = 2 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	announced := func(when string, want ...string) {
		t.Helper()
		finishWithin(t, "watcher pass", time.Second, func() { watch.pass(ctx) })
		got := []string{}
		for _, frame := range plansFrames(t, conn) {
			got = append(got, frame.Projects...)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: announced %v, want %v", when, got, want)
		}
	}

	announced("first tab read", otherPlan, planSlug)
	rig.tmux.setWindows("spare", tmux.PlanIssueWindow{WindowID: "@4", Session: "main", Name: "t", IssueKey: "SHL-2"})
	announced("tab in one plan", otherPlan)
	rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "t", IssueKey: "SHL-1"})
	announced("tab in the other", planSlug)
	nowMu.Lock()
	now = now.Add(planProbeInterval)
	nowMu.Unlock()
	announced("probes still unanswered", []string{}...)
}

// A probe slower than a pass waits for is read by a later one, not dropped.
func TestPlanWatcherReadsASlowProbeLater(t *testing.T) {
	rig := newPlanRig(t)
	rig.fetcher.result = planSnapshot(tabWindow("@3", ""))
	release := silenceLinear(t, rig)
	conn := hubClient(t, rig.srv)
	watch := newPlanWatcher(rig.srv)
	watch.probeWait = 50 * time.Millisecond
	pass := func(when string, want int) {
		t.Helper()
		finishWithin(t, "watcher pass", 3*time.Second, func() { watch.pass(context.Background()) })
		expectPlanEvents(t, conn, want, when)
	}

	pass("first tab read", 1)
	rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "t", IssueKey: "SHL-2"})
	pass("tab opened during the probe", 1)
	probe := watch.batchProbe
	if probe == nil {
		t.Fatal("the unanswered probe was dropped")
	}
	release()
	finishWithin(t, "probe", 10*time.Second, func() { <-probe.done })
	pass("the graph arrives", 1)
	pass("no change", 0)
}
