package operator

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"hexokit/internal/tmux"
)

const (
	checkTestServer = "chk"
	checkAdded      = "2026-11-11T11:00:00Z"
)

type checkEnv struct {
	t    *testing.T
	path string
	now  time.Time

	panes         map[string]paneRow
	panesByServer map[string]map[string]paneRow
	snapshotCalls int32
	snapshotErr   error

	alive      bool
	aliveCalls int32

	probeFn    func(argv []string) (string, error)
	probeCalls int32

	ghOK bool

	branch      string
	branchCalls int32
}

func newCheckEnv(t *testing.T) *checkEnv {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	e := &checkEnv{
		t:             t,
		now:           time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC),
		panes:         map[string]paneRow{},
		panesByServer: map[string]map[string]paneRow{},
		alive:         true,
		ghOK:          true,
		probeFn: func([]string) (string, error) {
			return "", errors.New("unstubbed probe")
		},
	}
	prev := struct {
		clock    func() time.Time
		snapshot func(context.Context, string) (map[string]paneRow, error)
		alive    func(context.Context, int, int) bool
		probe    func(context.Context, []string) (string, error)
		gh       func(context.Context) bool
		git      func(context.Context, string) (string, error)
	}{clock, paneSnapshotFn, agentAliveFn, probeRunnerFn, ghAvailableFn, gitBranchFn}
	t.Cleanup(func() {
		clock, paneSnapshotFn, agentAliveFn = prev.clock, prev.snapshot, prev.alive
		probeRunnerFn, ghAvailableFn, gitBranchFn = prev.probe, prev.gh, prev.git
	})
	clock = func() time.Time { return e.now }
	paneSnapshotFn = func(_ context.Context, srv string) (map[string]paneRow, error) {
		atomic.AddInt32(&e.snapshotCalls, 1)
		if e.snapshotErr != nil {
			return nil, e.snapshotErr
		}
		src := e.panes
		if m, ok := e.panesByServer[srv]; ok {
			src = m
		}
		out := make(map[string]paneRow, len(src))
		for k, v := range src {
			out[k] = v
		}
		return out, nil
	}
	agentAliveFn = func(context.Context, int, int) bool {
		atomic.AddInt32(&e.aliveCalls, 1)
		return e.alive
	}
	probeRunnerFn = func(_ context.Context, argv []string) (string, error) {
		atomic.AddInt32(&e.probeCalls, 1)
		return e.probeFn(argv)
	}
	ghAvailableFn = func(context.Context) bool { return e.ghOK }
	gitBranchFn = func(context.Context, string) (string, error) {
		atomic.AddInt32(&e.branchCalls, 1)
		return e.branch, nil
	}
	path, err := HostStatePath()
	if err != nil {
		t.Fatal(err)
	}
	e.path = path
	return e
}

func (e *checkEnv) seedWatches(watches ...Watch) {
	e.t.Helper()
	if err := Mutate(e.path, func(st *State) error {
		for _, w := range watches {
			normalizeWatch(&w)
			st.Watches = append(st.Watches, w)
		}
		return nil
	}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *checkEnv) seedAttempts(attempts ...Attempt) {
	e.t.Helper()
	if err := Mutate(e.path, func(st *State) error {
		for _, a := range attempts {
			normalizeAttempt(&a)
			st.Attempts = append(st.Attempts, a)
		}
		return nil
	}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *checkEnv) run() CheckResult {
	e.t.Helper()
	res, err := Check(context.Background(), checkTestServer, CheckOptions{})
	if err != nil {
		e.t.Fatalf("Check: %v", err)
	}
	return res
}

func (e *checkEnv) advance(d time.Duration) { e.now = e.now.Add(d) }

func (e *checkEnv) watch(id string) Watch { return watchItem(e.t, e.path, id) }

func (e *checkEnv) attempt(id string) Attempt {
	e.t.Helper()
	st := mustLoad(e.t, e.path)
	i := indexOfAttempt(st.Attempts, id)
	if i < 0 {
		e.t.Fatalf("no attempt %s in %+v", id, st.Attempts)
	}
	return st.Attempts[i]
}

func (e *checkEnv) probeJSON(out string) {
	e.probeFn = func([]string) (string, error) { return out, nil }
}

func baseWatch(id string, kind WatchKind, mode string) Watch {
	return Watch{
		ID: id, Workspace: checkTestServer, Kind: kind, Probe: ProbeSpec{Mode: mode},
		Scope: map[string]interface{}{}, Last: map[string]interface{}{},
		AddedAt: checkAdded, UpdatedAt: checkAdded,
	}
}

func paneWatch(id string, scope map[string]interface{}) Watch {
	w := baseWatch(id, WatchKindPane, probePane)
	w.Scope = paneScope()
	for k, v := range scope {
		w.Scope[k] = v
	}
	return w
}

func shellWatch(id string, fields ...string) Watch {
	w := baseWatch(id, WatchKindShell, probeShell)
	w.Probe.Argv = []string{"probe", id}
	w.Probe.Fields = fields
	ce := "5m"
	w.CheckEvery = &ce
	return w
}

func ghWatch(id string) Watch {
	w := shellWatch(id, "state")
	w.Kind = WatchKindGitHubPR
	dw := `state == "MERGED"`
	w.DoneWhen = &dw
	return w
}

func kindsOf(ds []CheckDelta) []string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		out = append(out, d.ID+":"+d.Kind)
	}
	return out
}

func wantKinds(t *testing.T, label string, ds []CheckDelta, want ...string) {
	t.Helper()
	got := kindsOf(ds)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("%s = %v, want %v", label, got, want)
	}
}

func TestCheck_EmptyListWritesLastCheckAtAndWorkspaceLastCheckAt(t *testing.T) {
	e := newCheckEnv(t)
	res := e.run()
	if res.Changed || len(res.Changes) != 0 || len(res.Open) != 0 || len(res.Notices) != 0 {
		t.Errorf("res = %+v, want empty no-change", res)
	}
	st := mustLoad(t, e.path)
	if st.LastCheckAt != "2026-11-11T12:00:00Z" || st.WorkspaceLastCheckAt[checkTestServer] != "2026-11-11T12:00:00Z" {
		t.Errorf("timestamps = %q / %+v", st.LastCheckAt, st.WorkspaceLastCheckAt)
	}
	b, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"checked_at":"2026-11-11T12:00:00Z","changed":false,"changes":[],"open":[],"notices":[]}`
	if string(b) != want {
		t.Errorf("json = %s\nwant   %s", b, want)
	}
}

func TestCheck_WritesLastCheckAtEveryTimeAndKeepsUnknownKeys(t *testing.T) {
	e := newCheckEnv(t)
	if err := os.MkdirAll(filepath.Dir(e.path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.path, []byte("version: 2\noperator_hint: keep me\nattempts: []\nwatches: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.run()
	e.advance(time.Minute)
	res := e.run()
	if res.CheckedAt != "2026-11-11T12:01:00Z" || mustLoad(t, e.path).LastCheckAt != res.CheckedAt {
		t.Errorf("checked_at = %q, last_check_at = %q", res.CheckedAt, mustLoad(t, e.path).LastCheckAt)
	}
	raw, _ := os.ReadFile(e.path)
	if !strings.Contains(string(raw), "operator_hint: keep me") {
		t.Errorf("unknown top-level key lost:\n%s", raw)
	}
}

func TestCheck_SnapshotFailureIsAnErrorAndWritesNothing(t *testing.T) {
	e := newCheckEnv(t)
	e.seedWatches(paneWatch("p", map[string]interface{}{"pane": "%1"}))
	before, _ := os.ReadFile(e.path)
	e.snapshotErr = errors.New("no server running")
	if _, err := Check(context.Background(), checkTestServer, CheckOptions{}); err == nil || !strings.Contains(err.Error(), "no server running") {
		t.Fatalf("err = %v, want tmux failure", err)
	}
	after, _ := os.ReadFile(e.path)
	if string(before) != string(after) {
		t.Error("a failed check wrote the state file")
	}
}

func TestCheck_StandingConditionIsNewThenOpenThenFiresAgainAfterClearing(t *testing.T) {
	e := newCheckEnv(t)
	e.seedWatches(paneWatch("p", map[string]interface{}{"pane": "%7"}))

	first := e.run()
	wantKinds(t, "first changes", first.Changes, "p:pane_death")
	if !first.Changed {
		t.Error("expected changed")
	}
	again := e.run()
	wantKinds(t, "repeat changes", again.Changes)
	wantKinds(t, "repeat open", again.Open, "p:pane_death")
	if again.Changed {
		t.Error("open condition must not set changed")
	}

	e.panes["%7"] = paneRow{PaneID: "%7", Command: "claude", PanePID: 10}
	cleared := e.run()
	wantKinds(t, "cleared changes", cleared.Changes)
	wantKinds(t, "cleared open", cleared.Open)
	if got := e.watch("p").Reported; len(got) != 0 {
		t.Errorf("Reported = %v, want cleared", got)
	}

	delete(e.panes, "%7")
	wantKinds(t, "returning changes", e.run().Changes, "p:pane_death")
}

func TestCheckHost_SweepsMultipleWorkspacesAndHostWideWatches(t *testing.T) {
	e := newCheckEnv(t)
	e.seedAttempts(
		Attempt{
			ID: AttemptID("ws-a", "SHL-22"), Workspace: "ws-a", IssueKey: "SHL-22",
			DoneAt: strPtr(checkAdded), Escalated: map[string]interface{}{},
			PR:        &AttemptPR{Number: 1540, RepoNWO: "shllai/hexokit", CheckEvery: "5m", DoneWhen: `state == "MERGED"`, Last: map[string]interface{}{"state": "OPEN", "mergeStateStatus": "CLEAN"}},
			AddedAt:   checkAdded, UpdatedAt: checkAdded,
		},
		Attempt{
			ID: AttemptID("ws-b", "SHL-23"), Workspace: "ws-b", IssueKey: "SHL-23",
			Pane: "%2", Escalated: map[string]interface{}{}, AddedAt: checkAdded, UpdatedAt: checkAdded,
		},
	)
	hostWatch := ghWatch("pr-host")
	hostWatch.Workspace = ""
	e.seedWatches(hostWatch)

	e.panesByServer["ws-b"] = map[string]paneRow{
		"%2": {PaneID: "%2", Command: "claude", PanePID: 20, AgentState: tmuxStateActive},
	}
	e.probeFn = func(argv []string) (string, error) {
		if strings.Contains(strings.Join(argv, " "), "1540") {
			return `{"state":"OPEN","mergedAt":null,"mergeable":"CONFLICTING","isDraft":false,"mergeStateStatus":"DIRTY"}`, nil
		}
		return `{"state":"OPEN"}`, nil
	}

	res, err := CheckHost(context.Background(), e.path, []string{"ws-a", "ws-b"}, CheckOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Changed {
		t.Fatal("expected HostCheckResult.Changed")
	}
	wantKinds(t, "ws-a", res.ByServer["ws-a"].Changes, "plan:ws-a:SHL-22:changed")
	if got := res.ByServer["ws-a"].Changes[0].Fields["mergeStateStatus"]; got.From != "CLEAN" || got.To != "DIRTY" {
		t.Errorf("mergeStateStatus delta = %+v", got)
	}
	wantKinds(t, "ws-b", res.ByServer["ws-b"].Changes)
	wantKinds(t, "host-wide", res.HostWide.Changes, "pr-host:changed")

	st := mustLoad(t, e.path)
	if st.WorkspaceLastCheckAt["ws-a"] == "" || st.WorkspaceLastCheckAt["ws-b"] == "" {
		t.Errorf("WorkspaceLastCheckAt = %+v", st.WorkspaceLastCheckAt)
	}
}

func TestCheckHost_SkipHostWideAndIgnoreIdleFloorServers(t *testing.T) {
	e := newCheckEnv(t)
	idleEpoch := e.now.Add(-30 * time.Second) // below 3m idle floor
	e.seedAttempts(
		Attempt{
			ID: AttemptID("ws2", "SHL-2"), Workspace: "ws2", IssueKey: "SHL-2",
			Pane: "%2", Escalated: map[string]interface{}{}, AddedAt: checkAdded, UpdatedAt: checkAdded,
		},
		Attempt{
			ID: AttemptID("ws3", "SHL-3"), Workspace: "ws3", IssueKey: "SHL-3",
			Pane: "%3", Escalated: map[string]interface{}{}, AddedAt: checkAdded, UpdatedAt: checkAdded,
		},
	)
	hostWatch := ghWatch("pr-host")
	hostWatch.Workspace = ""
	hostWatch.Notes = []Note{{At: checkAdded, By: ByUser, Text: "check this"}}
	e.seedWatches(hostWatch)

	e.panesByServer["ws2"] = map[string]paneRow{
		"%2": {PaneID: "%2", WindowID: "@1", Command: "claude", PanePID: 20, AgentState: tmux.AgentStateIdle, AgentEpoch: idleEpoch.Unix()},
	}
	e.panesByServer["ws3"] = map[string]paneRow{
		"%3": {PaneID: "%3", WindowID: "@1", Command: "claude", PanePID: 30, AgentState: tmux.AgentStateIdle, AgentEpoch: idleEpoch.Unix()},
	}
	e.probeFn = func([]string) (string, error) {
		t.Fatal("host-wide probe should not run when SkipHostWide is true")
		return "", nil
	}

	res, err := CheckHost(context.Background(), e.path, []string{"ws2", "ws3"}, CheckOptions{
		SkipHostWide:           true,
		IgnoreIdleFloorServers: map[string]bool{"ws2": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	wantKinds(t, "ws2", res.ByServer["ws2"].Changes, "plan:ws2:SHL-2:agent_state")
	wantKinds(t, "ws3", res.ByServer["ws3"].Changes)
	wantKinds(t, "host-wide", res.HostWide.Changes)
	if atomic.LoadInt32(&e.probeCalls) != 0 {
		t.Errorf("probeCalls = %d, want 0", e.probeCalls)
	}
	// Host-wide watch's reported and checked_at must stay untouched.
	hw := e.watch("pr-host")
	if hw.CheckedAt != nil || len(hw.Reported) != 0 {
		t.Errorf("host-wide watch mutated under SkipHostWide: checked_at=%v reported=%v", hw.CheckedAt, hw.Reported)
	}
}
