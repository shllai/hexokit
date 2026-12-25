package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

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

	// The daemon's tick wrote to Linear: the cache is dropped before clients
	// are told.
	rig.do(t, http.MethodGet, planPath, "")
	rig.linear.setState("SHL-3", "In Progress")
	rig.srv.PlanChanged(planSlug)
	sock.expect(planSlug)
	_, detail := rig.do(t, http.MethodGet, planPath, "")
	if got := detailIssue(t, detail, "SHL-3")["canonical_state"]; got != "In Progress" {
		t.Errorf("state after tick = %v", got)
	}
}

func TestPlanWatcher(t *testing.T) {
	rig := newPlanRig(t)
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	rig.srv.nowFn = func() time.Time { return now }
	tab := tmux.PlanIssueWindow{WindowID: "@3", Session: "main", Name: "viewport", IssueKey: "SHL-2"}
	url := "https://github.com/x/y/pull/7"
	window := tmux.WindowInfo{WindowID: "@3", PrURL: &url}
	rig.fetcher.result = []sessions.ProjectSession{{Name: "main", Windows: []tmux.WindowInfo{window}}}
	prs := func(checks string) *prstatus.Collector {
		c := prstatus.NewCollector(0)
		c.Seed(map[string]prstatus.PRStatus{url: {Number: 7, URL: url, State: "open", Checks: checks}}, nil)
		return c
	}
	rig.srv.plans.prs = prs("pending")
	watch := newPlanWatcher(rig.srv)
	pass := func() { watch.pass(context.Background()) }

	// No state socket: no reads at all.
	rig.srv.initSSEHub()
	reads := 0
	inner := rig.srv.plans.boundProject
	rig.srv.plans.boundProject = func(ctx context.Context, server string) (string, error) {
		reads++
		return inner(ctx, server)
	}
	pass()
	if _, _, requests := rig.linear.snapshot(); reads != 0 || requests != 0 {
		t.Fatalf("idle watcher read tmux %d times and Linear %d times", reads, requests)
	}

	sock := dialPlanSocket(t, rig)
	pass() // baseline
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

func TestPlanWatcherRunsUntilCancelled(t *testing.T) {
	rig := newPlanRig(t)
	sock := dialPlanSocket(t, rig)
	watch := newPlanWatcher(rig.srv)
	watch.interval = 5 * time.Millisecond
	watch.pass(context.Background())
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
