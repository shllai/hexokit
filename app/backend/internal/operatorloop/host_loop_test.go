package operatorloop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hexokit/internal/buildid"
	"hexokit/internal/cron"
	"hexokit/internal/daemon"
	"hexokit/internal/operator"
	"hexokit/internal/snapshot"
	"hexokit/internal/tmux"
)

type hostLoopRig struct {
	t          *testing.T
	root       string
	statePath  string
	logPath    string
	wakePath   string
	cursorPath string
	cronDir    string
	now        time.Time
	seq        int32
}

func newHostLoopRig(t *testing.T) *hostLoopRig {
	t.Helper()
	root := t.TempDir()
	opDir := filepath.Join(root, "operator")
	cronDir := filepath.Join(root, "cron")
	if err := os.MkdirAll(opDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cronDir, 0o700); err != nil {
		t.Fatal(err)
	}
	r := &hostLoopRig{
		t:          t,
		root:       root,
		statePath:  filepath.Join(opDir, operator.HostStateFileName),
		logPath:    filepath.Join(opDir, HostLogFileName),
		wakePath:   filepath.Join(opDir, operator.HostWakeFileName),
		cursorPath: filepath.Join(opDir, HostCursorFileName),
		cronDir:    cronDir,
		now:        time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC),
	}
	prevSelf, prevResolve, prevPreset, prevHome := selfPathFn, resolveHeadlessLaunchFn, resolvePresetFn, homeDirFn
	t.Cleanup(func() {
		selfPathFn, resolveHeadlessLaunchFn, resolvePresetFn, homeDirFn = prevSelf, prevResolve, prevPreset, prevHome
	})
	selfPathFn = func() (string, error) { return "/opt/rk/bin/xk", nil }
	homeDirFn = func() (string, error) { return "/home/tester", nil }
	resolvePresetFn = func(context.Context, string, string, string, string) string { return "" }
	resolveHeadlessLaunchFn = func(_ context.Context, _, role, preset string) (headlessLaunch, error) {
		return headlessLaunch{Stream: true, Role: role, Preset: preset}, nil
	}
	return r
}

func (r *hostLoopRig) baseDeps() HostLoopDeps {
	return HostLoopDeps{
		HostServer:        daemon.ServerSocket,
		StatePath:         func() (string, error) { return r.statePath, nil },
		LogPath:           func() (string, error) { return r.logPath, nil },
		WakePath:          func() (string, error) { return r.wakePath, nil },
		CursorPath:        func() (string, error) { return r.cursorPath, nil },
		CronDir:           func() (string, error) { return r.cronDir, nil },
		ListWindows:       func(context.Context, string) ([]tmux.WindowInfo, error) { return nil, nil },
		PlanProject:       func(context.Context, string) (string, error) { return "", nil },
		GCStaleWorkspaces: func(string, []string, time.Duration) (operator.GCResult, error) { return operator.GCResult{}, nil },
		CronTicker:        func() bool { return true },
		MaxConcurrentRuns: func() int { return 3 },
		Now:               func() time.Time { return r.now },
		NewRunID: func(now time.Time) (string, error) {
			n := atomic.AddInt32(&r.seq, 1)
			return fmt.Sprintf("%s-a%03d", now.UTC().Format(runIDTimeLayout), n), nil
		},
	}
}

func (r *hostLoopRig) seedState(fn func(*operator.State)) {
	r.t.Helper()
	if err := operator.Mutate(r.statePath, func(st *operator.State) error {
		st.MigratedLegacy = true
		fn(st)
		return nil
	}); err != nil {
		r.t.Fatal(err)
	}
}

func TestHostLoopDeterministicNotBlockedByActiveLLMRunAndGCFailClosed(t *testing.T) {
	r := newHostLoopRig(t)
	doneAt := r.now.Format(time.RFC3339)
	r.seedState(func(st *operator.State) {
		st.Attempts = []operator.Attempt{
			// Unbound active workspace needing autopilot step.
			{ID: "a-unbound", Workspace: "ws-unbound", Repo: "/repo", Escalated: map[string]interface{}{}},
			// Unbound finished result deliverable: does NOT need autopilot step.
			{ID: "a-done-res", Workspace: "ws-done", Deliverable: operator.DeliverableResult, DoneAt: &doneAt, Escalated: map[string]interface{}{}},
		}
	})

	var mu sync.Mutex
	var planTicks []string
	var apSteps []string
	var gcLive [][]string

	deps := r.baseDeps()
	deps.ListServers = func(context.Context) ([]string, error) {
		return []string{daemon.ServerSocket, "ws-bound", "ws-unbound", "ws-done"}, nil
	}
	// ws-bound has an active LLM triage run window on rk-daemon!
	deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) {
		return []tmux.RunWindow{{WindowID: "@1", RunID: runA, Workspace: "ws-bound"}}, nil
	}
	deps.PlanProject = func(_ context.Context, srv string) (string, error) {
		if srv == "ws-bound" {
			return "proj-slug", nil
		}
		return "", nil
	}
	deps.PlanTick = func(_ context.Context, srv, _ string) (bool, error) {
		mu.Lock()
		planTicks = append(planTicks, srv)
		mu.Unlock()
		return false, nil
	}
	deps.AutopilotStep = func(_ context.Context, srv string) (*PassRecord, error) {
		mu.Lock()
		apSteps = append(apSteps, srv)
		mu.Unlock()
		return &PassRecord{Escalations: []string{}}, nil
	}
	deps.GCStaleWorkspaces = func(_ string, live []string, _ time.Duration) (operator.GCResult, error) {
		mu.Lock()
		gcLive = append(gcLive, append([]string(nil), live...))
		mu.Unlock()
		return operator.GCResult{}, nil
	}
	deps.CheckHost = func(context.Context, string, []string, operator.CheckOptions) (operator.HostCheckResult, error) {
		return operator.HostCheckResult{}, nil
	}

	hl := NewHostLoop(deps)
	hl.Step(context.Background())

	if !reflect.DeepEqual(planTicks, []string{"ws-bound"}) {
		t.Errorf("planTicks = %v, want [ws-bound] even while LLM run is active", planTicks)
	}
	if !reflect.DeepEqual(apSteps, []string{"ws-unbound"}) {
		t.Errorf("apSteps = %v, want [ws-unbound] (excluding ws-done)", apSteps)
	}
	if len(gcLive) != 1 || !reflect.DeepEqual(gcLive[0], []string{"ws-bound", "ws-done", "ws-unbound"}) {
		t.Errorf("gcLive = %v, want rk-daemon filtered out", gcLive)
	}

	// Fail-closed GC when ListServers fails.
	deps.ListServers = func(context.Context) ([]string, error) {
		return nil, errors.New("socket dir unreadable")
	}
	hlFail := NewHostLoop(deps)
	hlFail.Step(context.Background())
	if len(gcLive) != 1 {
		t.Errorf("GCStaleWorkspaces called on ListServers failure: %v", gcLive)
	}
}

func TestHostLoopSingleCheckHostExcludesBusyAndPartitions(t *testing.T) {
	r := newHostLoopRig(t)
	r.seedState(func(st *operator.State) {
		st.Attempts = []operator.Attempt{
			{ID: "a-ws2", Workspace: "ws2", Pane: "%2", Escalated: map[string]interface{}{}},
			{ID: "a-ws4", Workspace: "ws4", Pane: "%4", Escalated: map[string]interface{}{}},
		}
		st.Watches = []operator.Watch{
			{ID: "w-host", Workspace: "", Kind: operator.WatchKindNote, Probe: operator.ProbeSpec{Mode: "none"}},
		}
	})
	if err := operator.WriteHostWake(r.wakePath, "ws2", "manual", r.now); err != nil {
		t.Fatal(err)
	}

	var checkCalls int
	var gotServers []string
	var gotOpts operator.CheckOptions
	type launchReq struct {
		host, ws, name, shellCmd, runID string
	}
	var launches []launchReq

	deps := r.baseDeps()
	deps.ListServers = func(context.Context) ([]string, error) {
		return []string{"ws1", "ws2", "ws3", "ws4"}, nil
	}
	deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) {
		return []tmux.RunWindow{
			{WindowID: "@1", RunID: runA, Workspace: "ws1"},
			{WindowID: "@2", RunID: runB, Workspace: operator.HostScope},
		}, nil
	}
	deps.MaxConcurrentRuns = func() int { return 5 }
	deps.CheckHost = func(_ context.Context, _ string, servers []string, opts operator.CheckOptions) (operator.HostCheckResult, error) {
		checkCalls++
		gotServers = append([]string(nil), servers...)
		gotOpts = opts
		return operator.HostCheckResult{
			Changed: true,
			ByServer: map[string]operator.CheckResult{
				"ws2": {Changed: true, Changes: []operator.CheckDelta{{Kind: operator.DeltaNote, ID: "a-ws2", At: "2026-12-26T12:00:00Z"}}},
				"ws3": {Changed: false},
				// Mechanical-only delta on Attempt (stage_advance does not enter judgment).
				"ws4": {Changed: true, Changes: []operator.CheckDelta{{Kind: operator.DeltaStageAdvance, ID: "a-ws4"}}},
			},
		}, nil
	}
	deps.LaunchWindow = func(_ context.Context, hostServer, workspace, name, _, shellCmd, runID string) (tmux.WindowBirth, error) {
		launches = append(launches, launchReq{hostServer, workspace, name, shellCmd, runID})
		return tmux.WindowBirth{WindowID: "@9"}, nil
	}

	hl := NewHostLoop(deps)
	hl.Step(context.Background())

	if checkCalls != 1 {
		t.Fatalf("checkCalls = %d, want 1", checkCalls)
	}
	if !reflect.DeepEqual(gotServers, []string{"ws2", "ws3", "ws4"}) {
		t.Errorf("eligibleServers = %v, want [ws2 ws3 ws4] (excluding busy ws1)", gotServers)
	}
	if !gotOpts.SkipHostWide || !gotOpts.IgnoreIdleFloorServers["ws2"] || gotOpts.IgnoreIdleFloorServers["ws3"] {
		t.Errorf("check opts = %+v", gotOpts)
	}
	if len(launches) != 1 || launches[0].host != daemon.ServerSocket || launches[0].ws != "ws2" {
		t.Fatalf("launches = %+v, want single launch on rk-daemon for ws2", launches)
	}
	if !strings.HasPrefix(launches[0].name, "run-ws2-") || !strings.Contains(launches[0].shellCmd, "--triage-only") {
		t.Errorf("launch details = %+v", launches[0])
	}

	logLines := ReadHostLog(r.logPath)
	if len(logLines) != 2 {
		t.Fatalf("logLines = %+v, want ws3 no change + ws4 mechanical", logLines)
	}
}

func TestHostLoopBoundedParallelAndDurableQueueAcrossRestart(t *testing.T) {
	r := newHostLoopRig(t)
	r.seedState(func(st *operator.State) {
		for _, ws := range []string{"ws1", "ws2", "ws3", "ws4", "ws5"} {
			st.Watches = append(st.Watches, operator.Watch{
				ID: "w-" + ws, Workspace: ws, Kind: operator.WatchKindNote, Probe: operator.ProbeSpec{Mode: "none"},
			})
		}
	})

	liveWindows := map[string]tmux.RunWindow{}
	var winMu sync.Mutex
	var launches []string

	makeDeps := func(checkChanged bool) HostLoopDeps {
		deps := r.baseDeps()
		deps.ListServers = func(context.Context) ([]string, error) {
			return []string{"ws1", "ws2", "ws3", "ws4", "ws5"}, nil
		}
		deps.ListRunWindows = func(_ context.Context, srv string) ([]tmux.RunWindow, error) {
			if srv != daemon.ServerSocket {
				t.Fatalf("ListRunWindows called on %q, want %q", srv, daemon.ServerSocket)
			}
			winMu.Lock()
			defer winMu.Unlock()
			var out []tmux.RunWindow
			for _, w := range liveWindows {
				out = append(out, w)
			}
			return out, nil
		}
		deps.CheckHost = func(_ context.Context, _ string, servers []string, _ operator.CheckOptions) (operator.HostCheckResult, error) {
			if !checkChanged {
				return operator.HostCheckResult{}, nil
			}
			by := map[string]operator.CheckResult{}
			for _, ws := range servers {
				by[ws] = operator.CheckResult{
					Changed: true,
					Changes: []operator.CheckDelta{{Kind: operator.DeltaNote, ID: "w-" + ws, At: "2026-12-26T12:00:00Z"}},
				}
			}
			return operator.HostCheckResult{Changed: true, ByServer: by}, nil
		}
		deps.LaunchWindow = func(_ context.Context, hostServer, workspace, name, _, _, runID string) (tmux.WindowBirth, error) {
			winMu.Lock()
			liveWindows[runID] = tmux.RunWindow{WindowID: "@" + runID, RunID: runID, Workspace: workspace, Name: name}
			launches = append(launches, workspace+":"+runID)
			winMu.Unlock()
			return tmux.WindowBirth{WindowID: "@" + runID}, nil
		}
		return deps
	}

	hl1 := NewHostLoop(makeDeps(true))
	r.now = r.now.Add(HostLoopMin)
	hl1.Step(context.Background())

	if len(launches) != 3 {
		t.Fatalf("launches = %v, want 3 (capped by MaxConcurrentRuns=3)", launches)
	}
	queued := hl1.listQueuedRecords(r.statePath, []string{"ws1", "ws2", "ws3", "ws4", "ws5"})
	if len(queued) != 2 || queued[0].Server != "ws4" || queued[1].Server != "ws5" {
		t.Fatalf("queued = %+v, want [ws4, ws5]", queued)
	}

	// TranscribeAll must NEVER mark Queued: true records lost.
	if tr := TranscribeAllAt(context.Background(), r.statePath, daemon.ServerSocket, nil, makeDeps(false).ListRunWindows); len(tr) != 0 {
		t.Fatalf("TranscribeAll must skip live & queued records: %+v", tr)
	}

	// While cap is saturated (3 active), CheckHost MUST be skipped!
	checkCalledWhileFull := false
	satDeps := makeDeps(false)
	satDeps.CheckHost = func(context.Context, string, []string, operator.CheckOptions) (operator.HostCheckResult, error) {
		checkCalledWhileFull = true
		return operator.HostCheckResult{}, nil
	}
	NewHostLoop(satDeps).Step(context.Background())
	if checkCalledWhileFull {
		t.Fatal("CheckHost must be skipped while host concurrency is saturated")
	}

	// Complete ws1's run on disk and remove its window, then construct a fresh HostLoop (restart).
	var finishedRunID string
	winMu.Lock()
	for id, w := range liveWindows {
		if w.Workspace == "ws1" {
			finishedRunID = id
			delete(liveWindows, id)
			break
		}
	}
	winMu.Unlock()
	ws1Dir, _ := DirForStatePath(r.statePath, "ws1")
	ws1RecPath, _ := RecordPath(ws1Dir, finishedRunID)
	zero := 0
	if err := UpdateRecord(ws1RecPath, func(rec *Record) {
		rec.EndedAt = FormatTime(r.now.Add(5 * time.Second))
		rec.ExitCode = &zero
		rec.Outcome = "triaged"
	}); err != nil {
		t.Fatal(err)
	}

	r.now = r.now.Add(10 * time.Second)
	hl2 := NewHostLoop(makeDeps(false))
	hl2.Step(context.Background())

	// ws1 transcribed to loop.log, and oldest queued workspace (ws4) launched!
	if len(launches) != 4 || !strings.HasPrefix(launches[3], "ws4:") {
		t.Fatalf("launches after slot freed = %v, want ws4 launched 4th", launches)
	}
	logLines := ReadHostLog(r.logPath)
	if !HasHostLogRun(logLines, finishedRunID) {
		t.Errorf("loop.log missing transcribed run %s: %+v", finishedRunID, logLines)
	}
	if rec, _ := ReadRecord(ws1RecPath); !rec.Logged {
		t.Error("finished run must be marked Logged")
	}
	remainingQueued := hl2.listQueuedRecords(r.statePath, []string{"ws1", "ws2", "ws3", "ws4", "ws5"})
	if len(remainingQueued) != 1 || remainingQueued[0].Server != "ws5" {
		t.Fatalf("remaining queued = %+v, want [ws5]", remainingQueued)
	}
}

func TestHostLoopLegacyWakeDrainAndKillSwitch(t *testing.T) {
	r := newHostLoopRig(t)
	r.seedState(func(st *operator.State) {
		st.Watches = []operator.Watch{
			{ID: "w1", Workspace: "ws1", Kind: operator.WatchKindNote, Probe: operator.ProbeSpec{Mode: "none"}},
		}
	})
	if err := cron.WriteWakeMarker(r.cronDir, "ws1", "pr:o/r#1:pull_request", r.now); err != nil {
		t.Fatal(err)
	}

	tickerOn := false
	checkCalls := 0
	deps := r.baseDeps()
	deps.CronTicker = func() bool { return tickerOn }
	deps.ListServers = func(context.Context) ([]string, error) { return []string{"ws1"}, nil }
	deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) { return nil, nil }
	deps.CheckHost = func(context.Context, string, []string, operator.CheckOptions) (operator.HostCheckResult, error) {
		checkCalls++
		return operator.HostCheckResult{}, nil
	}

	hl := NewHostLoop(deps)
	// With CronTicker off, Step is a no-op and wake stays on disk.
	hl.Step(context.Background())
	if checkCalls != 0 {
		t.Fatal("CheckHost ran while CronTicker=false")
	}
	if !hl.hasWakeOnDisk() {
		t.Fatal("wake marker consumed while CronTicker=false")
	}

	// Turn CronTicker on: legacy cron/ws1.wake is drained and triggers CheckHost.
	tickerOn = true
	hl.Step(context.Background())
	if checkCalls != 1 {
		t.Fatalf("checkCalls = %d, want 1 after wake drain", checkCalls)
	}
	if hl.hasWakeOnDisk() {
		t.Fatal("legacy wake marker not removed after consumption")
	}
}

func TestHostLoopConcurrentStartWakeAndStepsRace(t *testing.T) {
	r := newHostLoopRig(t)
	r.seedState(func(st *operator.State) {
		st.Watches = []operator.Watch{
			{ID: "w1", Workspace: "ws1", Kind: operator.WatchKindNote, Probe: operator.ProbeSpec{Mode: "none"}},
		}
	})

	deps := r.baseDeps()
	deps.DeterministicInterval = 25 * time.Millisecond
	deps.WakePollInterval = 15 * time.Millisecond
	deps.CheckMin = 40 * time.Millisecond
	deps.CheckMax = 80 * time.Millisecond
	deps.ListServers = func(context.Context) ([]string, error) { return []string{"ws1"}, nil }
	deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) { return nil, nil }
	deps.CheckHost = func(context.Context, string, []string, operator.CheckOptions) (operator.HostCheckResult, error) {
		return operator.HostCheckResult{}, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	hl := NewHostLoop(deps)
	hl.Start(ctx)

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 4; j++ {
				_ = operator.WriteHostWake(r.wakePath, "ws1", "manual", r.now)
				hl.NotifyWake()
				hl.Step(ctx)
				time.Sleep(5 * time.Millisecond)
			}
		}(i)
	}
	wg.Wait()
	cancel()
	hl.Wait()
}

func TestHostLoopErrorPathsAdvanceNextCheckAt(t *testing.T) {
	cases := []struct {
		name      string
		setup     func(r *hostLoopRig, deps *HostLoopDeps)
		wantLog   string
	}{
		{
			name: "CronTicker off",
			setup: func(_ *hostLoopRig, deps *HostLoopDeps) {
				deps.CronTicker = func() bool { return false }
			},
		},
		{
			name: "ListServers error",
			setup: func(_ *hostLoopRig, deps *HostLoopDeps) {
				deps.ListServers = func(context.Context) ([]string, error) { return nil, errors.New("servers down") }
			},
		},
		{
			name: "ListRunWindows error",
			setup: func(_ *hostLoopRig, deps *HostLoopDeps) {
				deps.ListServers = func(context.Context) ([]string, error) { return []string{"ws1"}, nil }
				deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) { return nil, errors.New("windows down") }
			},
		},
		{
			name: "corrupt state.yaml load error",
			setup: func(r *hostLoopRig, deps *HostLoopDeps) {
				if err := os.WriteFile(r.statePath, []byte(":::bad"), 0o600); err != nil {
					t.Fatal(err)
				}
				deps.ListServers = func(context.Context) ([]string, error) { return []string{"ws1"}, nil }
				deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) { return nil, nil }
			},
		},
		{
			name: "CheckHost error logs check-failed and advances nextCheckAt",
			setup: func(r *hostLoopRig, deps *HostLoopDeps) {
				r.seedState(func(st *operator.State) {})
				deps.ListServers = func(context.Context) ([]string, error) { return []string{"ws1"}, nil }
				deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) { return nil, nil }
				deps.CheckHost = func(context.Context, string, []string, operator.CheckOptions) (operator.HostCheckResult, error) {
					return operator.HostCheckResult{}, errors.New("probe exploded")
				}
			},
			wantLog: "check-failed: probe exploded",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newHostLoopRig(t)
			deps := r.baseDeps()
			tc.setup(r, &deps)
			hl := NewHostLoop(deps)
			r.now = r.now.Add(HostLoopMin)
			hl.Step(context.Background())

			if !hl.nextCheckAt.After(r.now) {
				t.Fatalf("nextCheckAt = %v, want strictly after now=%v (otherwise checkTimer spins at 50ms)", hl.nextCheckAt, r.now)
			}
			if tc.wantLog != "" {
				lines := ReadHostLog(r.logPath)
				if len(lines) == 0 || lines[len(lines)-1].Outcome != tc.wantLog {
					t.Fatalf("loop.log = %+v, want outcome %q", lines, tc.wantLog)
				}
			}
		})
	}
}

func TestHostLoopRkDaemonPaneIDDoesNotCollideWithWorkspacePaneID(t *testing.T) {
	r := newHostLoopRig(t)
	r.seedState(func(st *operator.State) {
		st.WorkspaceLastCheckAt["ws1"] = r.now.Format(time.RFC3339)
		st.Watches = []operator.Watch{
			{ID: "w1", Workspace: "ws1", Kind: operator.WatchKindPane, Probe: operator.ProbeSpec{Mode: "pane"}, Scope: map[string]interface{}{"pane": "%0"}},
		}
	})
	if err := WriteHostCursor(r.cursorPath, HostCursor{
		Workspaces: map[string]cron.WakeObservation{
			"ws1": {Fingerprint: "%0=active\n", ObservedAt: r.now.Unix()},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Advance past 60s debounce, but still BEFORE CheckMin (3m) so ONLY the
	// agent-state wake edge on ws1's %0 can trigger CheckHost.
	r.now = r.now.Add(70 * time.Second)
	checkCalls := 0
	deps := r.baseDeps()
	deps.ListServers = func(context.Context) ([]string, error) { return []string{"other-ws", "ws1"}, nil }
	// rk-daemon holds a live run window for other-ws whose pane is ALSO "%0"!
	deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) {
		return []tmux.RunWindow{{WindowID: "@1", RunID: runA, Workspace: "other-ws", PaneIDs: []string{"%0"}}}, nil
	}
	deps.ListWindows = func(_ context.Context, srv string) ([]tmux.WindowInfo, error) {
		if srv == "ws1" {
			return []tmux.WindowInfo{{WindowID: "@1", Panes: []tmux.PaneInfo{{PaneID: "%0", AgentState: tmux.AgentStateWaiting}}}}, nil
		}
		return nil, nil
	}
	deps.CheckHost = func(_ context.Context, _ string, servers []string, _ operator.CheckOptions) (operator.HostCheckResult, error) {
		checkCalls++
		return operator.HostCheckResult{}, nil
	}

	hl := NewHostLoop(deps)
	hl.Step(context.Background())

	if checkCalls != 1 {
		t.Fatalf("checkCalls = %d, want 1 (rk-daemon pane %%0 must not collide with ws1 pane %%0)", checkCalls)
	}
}

func TestHostLoopUnboundEscalationAndUnansweredNoteTriggerTriageOnUnchangedCheck(t *testing.T) {
	t.Run("escalation triggers triage when CheckHost reports Changed=false", func(t *testing.T) {
		r := newHostLoopRig(t)
		r.seedState(func(st *operator.State) {
			st.Attempts = []operator.Attempt{
				{ID: "a-unbound", Workspace: "ws1", Repo: "/repo", Escalated: map[string]interface{}{}},
			}
		})

		var launched []string
		deps := r.baseDeps()
		deps.ListServers = func(context.Context) ([]string, error) { return []string{"ws1"}, nil }
		deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) { return nil, nil }
		deps.AutopilotStep = func(context.Context, string) (*PassRecord, error) {
			return &PassRecord{Escalations: []string{"a-unbound"}}, nil
		}
		deps.CheckHost = func(context.Context, string, []string, operator.CheckOptions) (operator.HostCheckResult, error) {
			return operator.HostCheckResult{Changed: false}, nil
		}
		deps.LaunchWindow = func(_ context.Context, _, ws, _, _, _, runID string) (tmux.WindowBirth, error) {
			launched = append(launched, ws+":"+runID)
			return tmux.WindowBirth{WindowID: "@9"}, nil
		}

		// Step immediately (before CheckMin): pending escalation triggers check & triage!
		hl := NewHostLoop(deps)
		hl.Step(context.Background())

		if len(launched) != 1 {
			t.Fatalf("launched = %v, want 1 triage run for unbound escalation", launched)
		}
		dir, _ := DirForStatePath(r.statePath, "ws1")
		_, runID, _ := strings.Cut(launched[0], ":")
		recPath, _ := RecordPath(dir, runID)
		rec, err := ReadRecord(recPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(rec.Judgment) != 1 || rec.Judgment[0].ID != "a-unbound" || rec.Judgment[0].Reasons[0] != "mechanical pass escalation" {
			t.Errorf("record judgment = %+v, want a-unbound mechanical pass escalation", rec.Judgment)
		}
	})

	t.Run("escalation from deterministic tick while busy is preserved until eligible", func(t *testing.T) {
		r := newHostLoopRig(t)
		r.seedState(func(st *operator.State) {
			st.Attempts = []operator.Attempt{
				{ID: "a-unbound", Workspace: "ws1", Repo: "/repo", Escalated: map[string]interface{}{}},
			}
		})

		busy := true
		var launched []string
		deps := r.baseDeps()
		deps.ListServers = func(context.Context) ([]string, error) { return []string{"ws1"}, nil }
		deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) {
			if busy {
				return []tmux.RunWindow{{WindowID: "@1", RunID: runA, Workspace: "ws1"}}, nil
			}
			return nil, nil
		}
		deps.AutopilotStep = func(context.Context, string) (*PassRecord, error) {
			return &PassRecord{Escalations: []string{"a-unbound"}}, nil
		}
		deps.CheckHost = func(context.Context, string, []string, operator.CheckOptions) (operator.HostCheckResult, error) {
			return operator.HostCheckResult{Changed: false}, nil
		}
		deps.LaunchWindow = func(_ context.Context, _, ws, _, _, _, runID string) (tmux.WindowBirth, error) {
			launched = append(launched, ws+":"+runID)
			return tmux.WindowBirth{WindowID: "@9"}, nil
		}

		hl := NewHostLoop(deps)
		// Tick 1 (deterministic): ws1 is busy so CheckHost excludes ws1, but escalation is preserved.
		hl.Step(context.Background())
		if len(launched) != 0 {
			t.Fatalf("unexpected launch while busy: %v", launched)
		}

		// Tick 2 (non-deterministic check timer): ws1 is now free; preserved escalation triggers triage!
		busy = false
		r.now = r.now.Add(5 * time.Second)
		hl.step(context.Background(), false, false)
		if len(launched) != 1 {
			t.Fatalf("launched = %v, want preserved escalation to launch triage once free", launched)
		}
	})

	t.Run("unanswered ByUser note triggers triage when CheckHost reports Changed=false", func(t *testing.T) {
		r := newHostLoopRig(t)
		r.seedState(func(st *operator.State) {
			st.Watches = []operator.Watch{
				{
					ID: "w-note", Workspace: "ws1", Kind: operator.WatchKindNote, Probe: operator.ProbeSpec{Mode: "none"},
					Notes: []operator.Note{{At: r.now.Format(time.RFC3339), By: operator.ByUser, Text: "please look"}},
				},
			}
		})

		var launched []string
		deps := r.baseDeps()
		deps.ListServers = func(context.Context) ([]string, error) { return []string{"ws1"}, nil }
		deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) { return nil, nil }
		deps.CheckHost = func(context.Context, string, []string, operator.CheckOptions) (operator.HostCheckResult, error) {
			return operator.HostCheckResult{Changed: false}, nil
		}
		deps.LaunchWindow = func(_ context.Context, _, ws, _, _, _, runID string) (tmux.WindowBirth, error) {
			launched = append(launched, ws+":"+runID)
			return tmux.WindowBirth{WindowID: "@9"}, nil
		}

		hl := NewHostLoop(deps)
		r.now = r.now.Add(HostLoopMin)
		hl.Step(context.Background())
		if len(launched) != 1 {
			t.Fatalf("launched = %v, want 1 triage run for unanswered note", launched)
		}
	})
}

func TestHostLoopPreRecordLaunchFailureLogsRunLost(t *testing.T) {
	r := newHostLoopRig(t)
	r.seedState(func(st *operator.State) {
		st.Watches = []operator.Watch{
			{ID: "w1", Workspace: "ws1", Kind: operator.WatchKindNote, Probe: operator.ProbeSpec{Mode: "none"}},
		}
	})
	// Block EnsureDir(runs/ws1) by creating a regular file at runs.
	runsPath := filepath.Join(filepath.Dir(r.statePath), runsSubdir)
	if err := os.WriteFile(runsPath, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}

	deps := r.baseDeps()
	deps.ListServers = func(context.Context) ([]string, error) { return []string{"ws1"}, nil }
	deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) { return nil, nil }
	deps.CheckHost = func(context.Context, string, []string, operator.CheckOptions) (operator.HostCheckResult, error) {
		return operator.HostCheckResult{
			Changed: true,
			ByServer: map[string]operator.CheckResult{
				"ws1": {Changed: true, Changes: []operator.CheckDelta{{Kind: operator.DeltaNote, ID: "w1", At: r.now.Format(time.RFC3339)}}},
			},
		}, nil
	}

	hl := NewHostLoop(deps)
	r.now = r.now.Add(HostLoopMin)
	hl.Step(context.Background())

	lines := HostLogForServer(ReadHostLog(r.logPath), "ws1")
	if len(lines) != 1 || !strings.HasPrefix(lines[0].Outcome, "run-lost: launch:") || lines[0].Fire == "" {
		t.Fatalf("ws1 loop.log = %+v, want run-lost: launch: with Fire ID", lines)
	}
	st, err := operator.Load(r.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Watches[0].Notes) == 0 || !strings.HasPrefix(st.Watches[0].Notes[0].Text, operator.FailureNotePrefix+"launch:") {
		t.Errorf("notes = %+v, want run failed: launch: note", st.Watches[0].Notes)
	}
}

func TestHostLoop_GridChannelHostServerAndWorkspaceDiscovery(t *testing.T) {
	t.Cleanup(buildid.OverrideForTest(buildid.ChannelGrid))

	r := newHostLoopRig(t)
	deps := r.baseDeps()
	deps.HostServer = ""
	deps.ListServers = func(context.Context) ([]string, error) {
		return []string{"rk-grid-daemon", "ws-alpha"}, nil
	}
	hl := NewHostLoop(deps)
	if hl.deps.HostServer != "rk-grid-daemon" {
		t.Fatalf("HostServer = %q, want rk-grid-daemon", hl.deps.HostServer)
	}
	got, err := hl.discoverLiveWorkspaces(context.Background())
	if err != nil {
		t.Fatalf("discoverLiveWorkspaces: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"ws-alpha"}) {
		t.Errorf("discoverLiveWorkspaces = %v, want [ws-alpha]", got)
	}
}

func TestHostLoopGCPreservesRestorableSnapshotAndDefersStartupPurge(t *testing.T) {
	r := newHostLoopRig(t)
	snapStore := snapshot.NewStore(filepath.Join(r.root, "snapshots"))
	if _, err := snapStore.Write(&snapshot.Snapshot{
		Server:      "hexokit",
		TakenAt:     r.now,
		PlanProject: "a8be2eda5241",
		Sessions: []snapshot.Session{
			{Name: "main", Windows: []snapshot.Window{{Index: 0, ID: "@1", Name: "w", Panes: []snapshot.Pane{{ID: "%0", Cwd: "/proj"}}}}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	expiredStamp := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	r.seedState(func(st *operator.State) {
		st.Attempts = []operator.Attempt{
			{ID: operator.AttemptID("hexokit", "SHL-97"), Workspace: "hexokit", IssueKey: "SHL-97", Escalated: map[string]interface{}{}},
			{ID: operator.AttemptID("ws-dead", "SHL-1"), Workspace: "ws-dead", IssueKey: "SHL-1", Escalated: map[string]interface{}{}},
		}
		// Pre-seed already-expired stamps for both absent workspaces.
		st.WorkspaceMissingSince["hexokit"] = expiredStamp
		st.WorkspaceMissingSince["ws-dead"] = expiredStamp
	})

	deps := r.baseDeps()
	deps.GCStaleWorkspaces = nil // use production GCStaleWorkspacesWithOptions default
	deps.ListServers = func(context.Context) ([]string, error) { return nil, nil }
	deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) { return nil, nil }
	deps.CheckHost = func(context.Context, string, []string, operator.CheckOptions) (operator.HostCheckResult, error) {
		return operator.HostCheckResult{}, nil
	}

	hl := NewHostLoop(deps)

	// Step 1 (at boot, within DefaultStartupGCGrace): neither workspace is
	// purged; hexokit's stamp is cleared because its snapshot is restorable.
	hl.Step(context.Background())
	st, err := operator.Load(r.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Attempts) != 2 {
		t.Fatalf("within startup grace: attempts = %+v, want both preserved", st.Attempts)
	}
	if _, ok := st.WorkspaceMissingSince["hexokit"]; ok {
		t.Errorf("restorable hexokit kept stale missing stamp: %+v", st.WorkspaceMissingSince)
	}

	// Step 2 (after DefaultStartupGCGrace elapses): ws-dead (no snapshot, no
	// open PR, expired stamp) purges cleanly, while hexokit stays preserved.
	r.now = r.now.Add(DefaultStartupGCGrace)
	hl.Step(context.Background())
	st, err = operator.Load(r.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Attempts) != 1 || st.Attempts[0].Workspace != "hexokit" {
		t.Fatalf("after startup grace: attempts = %+v, want only hexokit preserved", st.Attempts)
	}

	// Step 3: once hexokit's snapshot is dismissed (tombstoned), it stamps
	// missing_since and purges cleanly once grace elapses.
	if err := snapStore.Dismiss("hexokit"); err != nil {
		t.Fatal(err)
	}
	hl.Step(context.Background())
	st, err = operator.Load(r.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Attempts) != 1 {
		t.Fatalf("first sweep after dismiss should stamp, not purge: %+v", st.Attempts)
	}
	if _, ok := st.WorkspaceMissingSince["hexokit"]; !ok {
		t.Fatal("first sweep after dismiss did not stamp WorkspaceMissingSince[hexokit]")
	}
	if err := operator.Mutate(r.statePath, func(s *operator.State) error {
		s.WorkspaceMissingSince["hexokit"] = time.Now().UTC().Add(-operator.DefaultStaleWorkspaceGrace - time.Minute).Format(time.RFC3339)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	hl.Step(context.Background())
	st, err = operator.Load(r.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Attempts) != 0 {
		t.Fatalf("dismissed hexokit not purged after grace: %+v", st.Attempts)
	}
}

func TestHostLoopPlanBatchProbeGatesQuiescentAndHonorsLocalWake(t *testing.T) {
	r := newHostLoopRig(t)
	r.seedState(func(*operator.State) {})

	deps := r.baseDeps()
	deps.ListServers = func(context.Context) ([]string, error) {
		return []string{"ws-active", "ws-hitl", "ws-done"}, nil
	}
	deps.ListRunWindows = func(context.Context, string) ([]tmux.RunWindow, error) { return nil, nil }
	deps.PlanProject = func(_ context.Context, srv string) (string, error) {
		return map[string]string{
			"ws-active": "slug-active",
			"ws-hitl":   "slug-hitl",
			"ws-done":   "slug-done",
		}[srv], nil
	}
	deps.CheckHost = func(context.Context, string, []string, operator.CheckOptions) (operator.HostCheckResult, error) {
		return operator.HostCheckResult{}, nil
	}

	var batchCalls [][]string
	var lastForced map[string]bool
	deps.PlanBatchProbe = func(_ context.Context, refs []string, forced map[string]bool) map[string]bool {
		batchCalls = append(batchCalls, append([]string(nil), refs...))
		lastForced = make(map[string]bool, len(forced))
		for k, v := range forced {
			lastForced[k] = v
		}
		return map[string]bool{
			"slug-active": true,
			"slug-hitl":   false,
			"slug-done":   false,
		}
	}

	var tickMu sync.Mutex
	var ticked []string
	deps.PlanTick = func(_ context.Context, srv, _ string) (bool, error) {
		tickMu.Lock()
		ticked = append(ticked, srv)
		tickMu.Unlock()
		return false, nil
	}

	hl := NewHostLoop(deps)

	// Periodic pass: all 3 bound refs are passed in ONE PlanBatchProbe call,
	// and only ws-active ticks while quiescent/completed plans are skipped.
	hl.Step(context.Background())
	if len(batchCalls) != 1 || len(batchCalls[0]) != 3 {
		t.Fatalf("batchCalls = %v, want 1 call with 3 refs", batchCalls)
	}
	if !reflect.DeepEqual(ticked, []string{"ws-active"}) {
		t.Fatalf("periodic ticked = %v, want [ws-active]", ticked)
	}

	// Local wake on ws-hitl: PlanBatchProbe sees forcedRefs["slug-hitl"]=true
	// and HostLoop dispatches PlanTick for ws-hitl immediately!
	ticked = nil
	if err := operator.WriteHostWake(r.wakePath, "ws-hitl", "plan-answer:SHL-1", r.now); err != nil {
		t.Fatal(err)
	}
	hl.Step(context.Background())
	if !lastForced["slug-hitl"] {
		t.Fatalf("expected slug-hitl forced on local wake, got forced=%v", lastForced)
	}
	sort.Strings(ticked)
	if !reflect.DeepEqual(ticked, []string{"ws-active", "ws-hitl"}) {
		t.Fatalf("woken ticked = %v, want [ws-active ws-hitl]", ticked)
	}
}
