package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"hexokit/internal/linear"
	"hexokit/internal/prstatus"
	"hexokit/internal/sessions"
	"hexokit/internal/tmux"
)

// planSocket is a real /ws/state client that collects `plans` events.
type planSocket struct {
	t      *testing.T
	rig    *planRig
	events chan plansFrame
}

func dialPlanSocket(t *testing.T, rig *planRig) *planSocket {
	t.Helper()
	rig.srv.initSSEHub()
	srv := httptest.NewServer(rig.router)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/state", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	for _, msg := range []clientMsg{{Op: opHello, Conn: "plans-ws"}, {Op: opPing}} {
		if err := conn.WriteJSON(msg); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	// The pong proves the hello was processed, so the client is registered.
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var m map[string]json.RawMessage
		if err := conn.ReadJSON(&m); err != nil {
			t.Fatalf("read pong: %v", err)
		}
		if rawStr(m, "op") == "pong" {
			break
		}
	}
	conn.SetReadDeadline(time.Time{})
	sock := &planSocket{t: t, rig: rig, events: make(chan plansFrame, 16)}
	go func() {
		for {
			var m map[string]json.RawMessage
			if err := conn.ReadJSON(&m); err != nil {
				return
			}
			var frame plansFrame
			if rawStr(m, "type") == "plans" && json.Unmarshal(m["data"], &frame) == nil {
				sock.events <- frame
			}
		}
	}()
	return sock
}

func (p *planSocket) next() plansFrame {
	p.t.Helper()
	select {
	case f := <-p.events:
		return f
	case <-time.After(5 * time.Second):
		p.t.Fatal("no plans event")
		return plansFrame{}
	}
}

func (p *planSocket) expect(projects ...string) {
	p.t.Helper()
	if got := p.next(); !slices.Equal(got.Projects, projects) {
		p.t.Fatalf("plans event names %v, want %v", got.Projects, projects)
	}
}

// expectSilence proves nothing was sent: events are ordered, so a marker sent
// now must be the next one received.
func (p *planSocket) expectSilence() {
	p.t.Helper()
	p.rig.srv.NotifyPlansChanged("marker")
	p.expect("marker")
}

func TestPlanEventOnMutationAndTick(t *testing.T) {
	rig := newPlanRig(t)
	sock := dialPlanSocket(t, rig)

	if code, out := rig.do(t, http.MethodPost, answerPath, `{"result":"WebGL."}`); code != http.StatusOK {
		t.Fatalf("answer: %d %v", code, out)
	}
	sock.expect(planSlug)
	sock.expectSilence()

	// The daemon's tick wrote to Linear: both graph and project-list caches
	// are dropped before clients are told.
	rig.do(t, http.MethodGet, planPath, "")
	if _, err := rig.srv.planCache().ListProjects(context.Background()); err != nil {
		t.Fatalf("prime ListProjects: %v", err)
	}
	_, _, reqsBefore := rig.linear.snapshot()
	if _, err := rig.srv.planCache().ListProjects(context.Background()); err != nil {
		t.Fatalf("cached ListProjects: %v", err)
	}
	if _, _, reqsCached := rig.linear.snapshot(); reqsCached != reqsBefore {
		t.Fatalf("expected ListProjects cache hit, requests went %d -> %d", reqsBefore, reqsCached)
	}

	rig.linear.setState("SHL-3", "In Progress")
	rig.srv.PlanChanged(planSlug)
	sock.expect(planSlug)
	_, detail := rig.do(t, http.MethodGet, planPath, "")
	if got := detailIssue(t, detail, "SHL-3")["canonical_state"]; got != "In Progress" {
		t.Errorf("state after tick = %v", got)
	}
	_, _, reqsAfterGraph := rig.linear.snapshot()
	if _, err := rig.srv.planCache().ListProjects(context.Background()); err != nil {
		t.Fatalf("refetch ListProjects after PlanChanged: %v", err)
	}
	if _, _, reqsAfterList := rig.linear.snapshot(); reqsAfterList <= reqsAfterGraph {
		t.Errorf("expected ListProjects cache invalidated by PlanChanged (requests stayed at %d)", reqsAfterList)
	}
}

func TestPlanWatcher(t *testing.T) {
	rig := newPlanRig(t)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	rig.srv.nowFn = func() time.Time { return now }
	tab := tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "viewport", IssueKey: "SHL-2"}
	url := "https://github.com/x/y/pull/7"
	window := tabWindow("@3", linkedWorktree(t))
	window.PrURL = &url
	rig.fetcher.result = []sessions.ProjectSession{{Name: "main", Windows: []tmux.WindowInfo{window}}}
	prs := func(checks string) *prstatus.Collector { return planPRChecks(url, checks) }
	rig.srv.plans.prs = prs("pending")
	watch := newPlanWatcher(rig.srv)
	pass := func() { watch.pass(context.Background()) }

	// No state socket: no reads at all.
	rig.srv.initSSEHub()
	var reads atomic.Int32
	inner := rig.srv.plans.boundProject
	rig.srv.plans.boundProject = func(ctx context.Context, server string) (string, error) {
		reads.Add(1)
		return inner(ctx, server)
	}
	pass()
	if _, _, requests := rig.linear.snapshot(); reads.Load() != 0 || requests != 0 {
		t.Fatalf("idle watcher read tmux %d times and Linear %d times", reads.Load(), requests)
	}

	sock := dialPlanSocket(t, rig)
	pass() // the first observation
	sock.expect(planSlug)
	pass()
	sock.expectSilence()

	rig.tmux.setWindows("work", tab)
	pass()
	sock.expect(planSlug)

	rig.srv.plans.prs = prs("fail")
	pass()
	sock.expect(planSlug)
	pass()
	sock.expectSilence()

	// A failed read is not a change, going or coming.
	rig.tmux.listErr["work"] = errors.New("boom")
	pass()
	delete(rig.tmux.listErr, "work")
	rig.fetcher.err = errors.New("boom")
	pass()
	rig.fetcher.err = nil
	pass()
	sock.expectSilence()

	// An edit in Linear is seen at the next probe, not before.
	_, _, before := rig.linear.snapshot()
	rig.linear.setState("SHL-4", "Backlog")
	pass()
	if _, _, after := rig.linear.snapshot(); after != before {
		t.Fatalf("Linear probed again after %d requests within the probe interval", after-before)
	}
	now = now.Add(planProbeInterval)
	pass()
	sock.expect(planSlug)

	now = now.Add(planProbeInterval)
	rig.linear.failNext("comments(filter:")
	pass()
	sock.expectSilence()

	rig.tmux.bindings["spare"] = planSlug
	pass()
	sock.expect(planSlug)
	delete(rig.tmux.bindings, "spare")
	delete(rig.tmux.bindings, "work")
	pass()
	sock.expect(planSlug)
}

func planPRChecks(url, checks string) *prstatus.Collector {
	c := prstatus.NewCollector(0)
	c.Seed(map[string]prstatus.PRStatus{url: {Number: 7, URL: url, State: "open", Checks: checks}}, nil)
	return c
}

// planSnapshot is a session snapshot holding the windows.
func planSnapshot(windows ...tmux.WindowInfo) []sessions.ProjectSession {
	return []sessions.ProjectSession{{Name: "main", Windows: windows}}
}

// tmux helpers report most failed reads as an empty result with no error.
func TestPlanWatcherIgnoresEmptyTmuxReads(t *testing.T) {
	rig := newPlanRig(t)
	window := tabWindow("@3", linkedWorktree(t))
	window.AgentState = tmux.AgentState("active")
	rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "t", IssueKey: "SHL-2"})
	rig.fetcher.result = planSnapshot(window)
	sock := dialPlanSocket(t, rig)
	watch := newPlanWatcher(rig.srv)
	pass := func() { watch.pass(context.Background()) }
	pass()
	sock.expect(planSlug) // the first observation

	// A failed list-windows: sessions with no windows. A failed list-panes:
	// windows with no panes.
	bare := window
	bare.Panes, bare.AgentState = nil, ""
	for _, empty := range [][]sessions.ProjectSession{planSnapshot(), planSnapshot(bare), {}} {
		rig.fetcher.result = empty
		pass()
		rig.fetcher.result = planSnapshot(window)
		pass()
	}
	sock.expectSilence()

	// The window closes between the tab listing and the snapshot: announced
	// once a listing no longer has it.
	rig.fetcher.result = planSnapshot()
	pass()
	sock.expectSilence()
	rig.tmux.setWindows("work")
	pass()
	sock.expect(planSlug)
}

// An unreadable socket directory lists no server and no error through the
// lenient listing, which would read as every plan being unbound.
func TestPlanWatcherIgnoresAnUnreadableSocketDir(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads any directory")
	}
	rig := newPlanRig(t)
	sock := dialPlanSocket(t, rig)
	watch := newPlanWatcher(rig.srv)
	watch.pass(context.Background())
	sock.expect(planSlug) // the first observation

	base := t.TempDir()
	t.Setenv("TMUX_TMPDIR", base)
	dir := tmux.SocketDir()
	if err := os.Mkdir(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if servers, err := tmux.ListServers(context.Background()); err != nil || len(servers) != 0 {
		t.Fatalf("lenient listing = %v, %v; want the empty-result shape", servers, err)
	}
	rig.srv.plans.listServers = nil // the production listing
	if _, _, err := rig.srv.planBindings(context.Background()); err == nil {
		t.Fatal("an unreadable socket directory must be an error")
	}
	watch.pass(context.Background())
	sock.expectSilence()
}

// The tab opens while the first pass is waiting on a slow Linear, after the
// client's fetch: the client must still be told.
func TestPlanWatcherAnnouncesATabOpenedDuringTheProbe(t *testing.T) {
	rig := newPlanRig(t)
	rig.fetcher.result = planSnapshot(tabWindow("@3", ""))
	sock := dialPlanSocket(t, rig)
	watch := newPlanWatcher(rig.srv)
	_, before := rig.do(t, http.MethodGet, planPath, "")
	if tabs := detailIssue(t, before, "SHL-2")["tabs"].([]any); len(tabs) != 0 {
		t.Fatalf("tabs before = %v", tabs)
	}
	rig.linear.mu.Lock()
	rig.linear.onRequest = func() {
		time.Sleep(300 * time.Millisecond)
		rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "t", IssueKey: "SHL-2"})
	}
	rig.linear.mu.Unlock()

	watch.pass(context.Background())
	sock.expect(planSlug)
	_, after := rig.do(t, http.MethodGet, planPath, "")
	if tabs := detailIssue(t, after, "SHL-2")["tabs"].([]any); len(tabs) != 1 {
		t.Fatalf("tabs after = %v", tabs)
	}
	watch.pass(context.Background())
	sock.expectSilence()
}

func TestPlanWatcherAnnouncesOverAStaleCachedGraph(t *testing.T) {
	rig := newPlanRig(t)
	sock := dialPlanSocket(t, rig)
	watch := newPlanWatcher(rig.srv)
	rig.do(t, http.MethodGet, planPath, "")
	rig.linear.setState("SHL-3", "In Progress") // edited in Linear
	_, stale := rig.do(t, http.MethodGet, planPath, "")
	if got := detailIssue(t, stale, "SHL-3")["canonical_state"]; got != "Ready" {
		t.Fatalf("the client was served %v, want the cached Ready", got)
	}

	watch.pass(context.Background())
	sock.expect(planSlug)
	_, fresh := rig.do(t, http.MethodGet, planPath, "")
	if got := detailIssue(t, fresh, "SHL-3")["canonical_state"]; got != "In Progress" {
		t.Errorf("state after the event = %v", got)
	}
	watch.pass(context.Background())
	sock.expectSilence()
}

// What could not be read on the first pass is announced when it first is.
func TestPlanWatcherAnnouncesLateFirstReads(t *testing.T) {
	rig := newPlanRig(t)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	rig.srv.nowFn = func() time.Time { return now }
	sock := dialPlanSocket(t, rig)
	watch := newPlanWatcher(rig.srv)
	pass := func() { watch.pass(context.Background()) }

	// Neither Linear nor the tabs can be read: nothing was observed.
	rig.linear.failNext("")
	rig.tmux.listErr["work"] = errors.New("boom")
	pass()
	sock.expectSilence()

	delete(rig.tmux.listErr, "work")
	pass()
	sock.expect(planSlug)
	pass()
	sock.expectSilence()

	now = now.Add(planProbeInterval)
	pass()
	sock.expect(planSlug)
	now = now.Add(planProbeInterval)
	pass()
	sock.expectSilence()
}

func TestPlanWatcherAnnouncesAgainForNewClients(t *testing.T) {
	rig := newPlanRig(t)
	rig.srv.initSSEHub()
	watch := newPlanWatcher(rig.srv)
	for i := range 2 {
		conn := newTestStateConn(rig.srv.sseHub, fmt.Sprintf("plans-%d", i), 16)
		rig.srv.sseHub.replayGlobalSlots(conn)
		watch.pass(context.Background())
		watch.pass(context.Background())
		if got := plansFrames(t, conn); len(got) != 1 {
			t.Fatalf("client %d got %+v, want one event", i, got)
		}
		rig.srv.sseHub.dropStateConn(conn)
		watch.pass(context.Background()) // no client: forget what was read
	}
}

func TestPlanWatcherUnreadableWorkspaceDoesNotHoldBackOthers(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.bindings["spare"] = planSlug
	rig.fetcher.result = planSnapshot(tabWindow("@3", ""), tabWindow("@4", ""), tabWindow("@5", ""))
	tab := func(id, key string) tmux.PlanIssueWindow {
		return tmux.PlanIssueWindow{WindowID: id, Session: "main", Name: "t", IssueKey: key}
	}
	sock := dialPlanSocket(t, rig)
	watch := newPlanWatcher(rig.srv)
	pass := func() { watch.pass(context.Background()) }

	// Unreadable from the start.
	rig.tmux.listErr["spare"] = errors.New("boom")
	pass()
	sock.expect(planSlug)
	rig.tmux.setWindows("work", tab("@3", "SHL-1"))
	pass()
	sock.expect(planSlug)
	pass()
	sock.expectSilence()

	delete(rig.tmux.listErr, "spare")
	rig.tmux.setWindows("spare", tab("@4", "SHL-2"))
	pass()
	sock.expect(planSlug)

	// Unreadable after being read: its last tabs stand, so losing and regaining
	// it says nothing while a change elsewhere still does.
	rig.tmux.listErr["spare"] = errors.New("boom")
	pass()
	sock.expectSilence()
	rig.tmux.setWindows("work", tab("@3", "SHL-1"), tab("@5", "SHL-3"))
	pass()
	sock.expect(planSlug)
	delete(rig.tmux.listErr, "spare")
	pass()
	sock.expectSilence()
}

func TestPlanPRChangeAnnounces(t *testing.T) {
	rig := newPlanRig(t)
	url := "https://github.com/x/y/pull/7"
	window := tabWindow("@3", linkedWorktree(t))
	window.PrURL = &url
	rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "t", IssueKey: "SHL-2"})
	rig.fetcher.result = planSnapshot(window)
	rig.srv.plans.prs = planPRChecks(url, "pending")
	sock := dialPlanSocket(t, rig)
	watch := newPlanWatcher(rig.srv)
	watch.pass(context.Background())
	sock.expect(planSlug) // the first observation

	rig.srv.refreshCollectorFn = func(context.Context) { rig.srv.plans.prs = planPRChecks(url, "fail") }
	rig.srv.onPRChange(watch)(context.Background(), []prstatus.DetectedChange{{URL: url}})
	sock.expect(planSlug)
}

// A real snapshot must hold panes for every listed tab, or the watcher would
// treat the workspace as unread for good.
func TestPlanTabsReadRealTmux(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux unavailable")
	}
	server := testSocketName("plan-tabs")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	t.Cleanup(func() { _ = tmux.KillServer(server) })
	run := func(args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(ctx, "tmux", append([]string{"-L", server, "-f", "/dev/null"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	id := run("new-session", "-dP", "-F", "#{window_id}", "-s", "home")
	run("new-session", "-d", "-t", "home", "-s", "grouped")
	iso, _ := tmux.IsoSessionName(id)
	run("new-session", "-d", "-s", iso)
	run("link-window", "-s", id, "-t", iso+":")
	if err := tmux.SetWindowPlanIssue(ctx, server, id, "SHL-2"); err != nil {
		t.Fatalf("stamp: %v", err)
	}

	s := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), sessions: &prodSessionFetcher{}}
	tabs, unlisted, unread := s.planTabs(ctx, []string{server})
	if len(unlisted) != 0 || len(unread) != 0 || len(tabs["SHL-2"]) != 1 {
		t.Fatalf("tabs = %+v, unlisted = %v, unread = %v", tabs, unlisted, unread)
	}
}

func TestPlanWatcherRunsUntilCancelled(t *testing.T) {
	rig := newPlanRig(t)
	rig.fetcher.result = planSnapshot(tabWindow("@3", ""))
	sock := dialPlanSocket(t, rig)
	watch := newPlanWatcher(rig.srv)
	watch.interval = 5 * time.Millisecond
	watch.pass(context.Background())
	sock.expect(planSlug) // the first observation
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		watch.run(ctx)
	}()
	rig.tmux.setWindows("work", tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "t", IssueKey: "SHL-2"})
	sock.expect(planSlug)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("watcher did not stop")
	}
}

func TestPlanWatcherBatchesMultiPlanProbesAndSharesHostCacheSchedule(t *testing.T) {
	rig := newPlanRig(t)
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	rig.srv.nowFn = func() time.Time { return now }

	// Bind two additional active plans alongside planSlug (3 bound plans total).
	rig.linear.extraProjects = []fakeExtraProject{
		{
			id: "proj-2", slugID: "bbbb2222bbbb", name: "Plan Two", state: "started",
			url: "https://linear.app/x/project/p-bbbb2222bbbb", updatedAt: now,
			issues: []*fakeIssue{{key: "SHL-21", title: "Active two", kind: "build", state: "In Progress"}},
		},
		{
			id: "proj-3", slugID: "cccc3333cccc", name: "Plan Three", state: "started",
			url: "https://linear.app/x/project/p-cccc3333cccc", updatedAt: now,
			issues: []*fakeIssue{{key: "SHL-31", title: "Active three", kind: "build", state: "In Progress"}},
		},
	}
	rig.tmux.bindings["work2"] = "bbbb2222bbbb"
	rig.tmux.bindings["work3"] = "cccc3333cccc"
	rig.srv.plans.listServers = func(context.Context) ([]string, error) {
		return []string{"work", "work2", "work3"}, nil
	}

	sock := dialPlanSocket(t, rig)
	watch := newPlanWatcher(rig.srv)

	// Warm-up pass observes all 3 plans.
	watch.pass(context.Background())
	sock.expect(planSlug, "bbbb2222bbbb", "cccc3333cccc")

	// Advance past active cadence: all 3 bound plans are probed in ONE aliased HTTP call.
	now = now.Add(planProbeInterval)
	_, _, before := rig.linear.snapshot()
	watch.pass(context.Background())
	_, _, after := rig.linear.snapshot()
	if after-before != 1 {
		t.Fatalf("expected 1 batched Linear probe for 3 bound plans, got %d requests", after-before)
	}
	sock.expectSilence()

	// Advance another interval and run HostLoop's shared HostCache.ProbeBatch first:
	// planWatcher must reuse the shared probe timestamp and make 0 additional Linear calls!
	now = now.Add(planProbeInterval)
	_, _, beforeHost := rig.linear.snapshot()
	rig.srv.PlanCache().ProbeBatch(context.Background(), []string{planSlug, "bbbb2222bbbb", "cccc3333cccc"}, linear.ProbeBatchOptions{})
	_, _, afterHost := rig.linear.snapshot()
	if afterHost-beforeHost != 1 {
		t.Fatalf("HostLoop ProbeBatch expected 1 request, got %d", afterHost-beforeHost)
	}
	watch.pass(context.Background())
	_, _, afterWatch := rig.linear.snapshot()
	if afterWatch != afterHost {
		t.Fatalf("planWatcher duplicated probe after HostLoop: %d -> %d", afterHost, afterWatch)
	}
}

func TestPlanRoutes_StaleWhileErrorOnRateLimitAnd429OnWrites(t *testing.T) {
	rig := newPlanRig(t)
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	rig.srv.nowFn = func() time.Time { return now }

	// Warm the cache with a healthy read.
	code, detail := rig.do(t, http.MethodGet, planPath, "")
	if code != http.StatusOK || detail["stale"] != nil {
		t.Fatalf("initial GET = %d, stale=%v", code, detail["stale"])
	}

	// Expire cache TTL and trigger Linear HTTP 429 with 60-minute full-refill reset.
	now = now.Add(2 * time.Minute)
	resetAt := now.Add(60 * time.Minute)
	rig.linear.mu.Lock()
	rig.linear.rateLimitReset = resetAt
	rig.linear.mu.Unlock()

	// GET /api/plans/{id} returns 200 with cached issues + stale metadata instead of failing.
	code, staleDetail := rig.do(t, http.MethodGet, planPath, "")
	if code != http.StatusOK {
		t.Fatalf("stale GET detail = %d %v, want 200", code, staleDetail)
	}
	if staleDetail["stale"] != true || staleDetail["stale_reason"] == "" || staleDetail["rate_limited_until"] == nil {
		t.Fatalf("missing stale metadata on detail: %+v", staleDetail)
	}
	if untilStr, ok := staleDetail["rate_limited_until"].(string); !ok {
		t.Fatalf("rate_limited_until not string: %T", staleDetail["rate_limited_until"])
	} else if parsedUntil, err := time.Parse(time.RFC3339, untilStr); err != nil || parsedUntil.Sub(now) > 2*time.Minute {
		t.Fatalf("rate_limited_until = %q (err=%v), want bounded cooldown <= 2m", untilStr, err)
	}
	if issues, _ := staleDetail["issues"].([]any); len(issues) == 0 {
		t.Fatalf("stale detail lost cached issues: %+v", staleDetail)
	}

	// GET /api/plans returns 200 with cached row counts + stale: true and NO error.
	code, list := rig.do(t, http.MethodGet, "/api/plans", "")
	if code != http.StatusOK {
		t.Fatalf("stale GET list = %d %v, want 200", code, list)
	}
	rows, _ := list["plans"].([]any)
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
	row := rows[0].(map[string]any)
	if row["error"] != nil && row["error"] != "" {
		t.Fatalf("stale list row should not have error: %+v", row)
	}
	if row["stale"] != true || row["counts"] == nil {
		t.Fatalf("stale list row missing stale/counts: %+v", row)
	}

	// Writes MUST NOT serve stale data: POST .../answer returns HTTP 429.
	req := httptest.NewRequest(http.MethodPost, answerPath, strings.NewReader(`{"result":"WebGL."}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("write during 429 = %d %s, want 429", rec.Code, rec.Body.String())
	}

	// Explicit manual Refresh bypasses the active governor pause: once Linear
	// responds 200, POST /api/plans/{id}/refresh recovers immediately and unpauses.
	now = now.Add(5 * time.Second) // Still inside active cooldown.
	if paused, _ := rig.srv.PlanGovernor().IsPaused(now); !paused {
		t.Fatal("expected governor to be paused before manual refresh")
	}
	rig.linear.mu.Lock()
	rig.linear.rateLimitReset = time.Time{}
	rig.linear.mu.Unlock()

	code, refreshed := rig.do(t, http.MethodPost, planPath+"/refresh", "")
	if code != http.StatusOK {
		t.Fatalf("POST refresh during pause = %d %v, want 200", code, refreshed)
	}
	if refreshed["stale"] != nil || refreshed["rate_limited_until"] != nil {
		t.Fatalf("POST refresh did not clear stale state: stale=%v until=%v", refreshed["stale"], refreshed["rate_limited_until"])
	}
	if paused, _ := rig.srv.PlanGovernor().IsPaused(now); paused {
		t.Fatal("expected POST refresh 200 to clear governor pause immediately")
	}
}
