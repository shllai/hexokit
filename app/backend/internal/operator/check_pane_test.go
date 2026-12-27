package operator

import (
	"context"
	"errors"
	"testing"
	"time"

	"hexokit/internal/proctree"
	"hexokit/internal/tmux"
)

const tmuxStateActive = tmux.AgentStateActive

func TestPendingIdleRecheck_AttemptsAndWatchesWithWorkspaceTimestamp(t *testing.T) {
	idleAt := time.Date(2026, 12, 6, 14, 38, 43, 0, time.UTC)
	crossing := idleAt.Add(idleFloor)
	done := idleAt.Format(time.RFC3339)

	for _, tc := range []struct {
		name      string
		lastCheck string
		set       func(*Attempt, *tmux.WindowInfo)
		want      time.Time
	}{
		{name: "under floor at last check", lastCheck: idleAt.Add(time.Second).Format(time.RFC3339), want: crossing},
		{name: "check at crossing", lastCheck: crossing.Format(time.RFC3339)},
		{name: "check after crossing", lastCheck: crossing.Add(time.Second).Format(time.RFC3339)},
		{name: "missing last check", want: crossing},
		{name: "running again", set: func(_ *Attempt, w *tmux.WindowInfo) {
			w.Panes[0].AgentState = tmux.AgentStateActive
		}},
		{name: "active sibling", set: func(_ *Attempt, w *tmux.WindowInfo) {
			w.Panes = append(w.Panes, tmux.PaneInfo{PaneID: "%9", AgentState: tmux.AgentStateActive})
		}},
		{name: "done", set: func(a *Attempt, _ *tmux.WindowInfo) { a.DoneAt = &done }},
		{name: "paused", set: func(a *Attempt, _ *tmux.WindowInfo) { a.Paused = true }},
		{name: "recycled pane", set: func(a *Attempt, _ *tmux.WindowInfo) { a.PanePID = 123 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := Attempt{ID: AttemptID("ws", "SHL-1"), Workspace: "ws", Pane: "%1", Escalated: map[string]interface{}{}}
			win := tmux.WindowInfo{WindowID: "@1", Panes: []tmux.PaneInfo{{
				PaneID: "%1", PanePID: 456, AgentState: tmux.AgentStateIdle, AgentStateEpoch: idleAt.Unix(),
			}}}
			if tc.set != nil {
				tc.set(&a, &win)
			}
			st := &State{
				Attempts:             []Attempt{a},
				WorkspaceLastCheckAt: map[string]string{"ws": tc.lastCheck},
			}
			if got := PendingIdleRecheck(st, "ws", []tmux.WindowInfo{win}); !got.Equal(tc.want) {
				t.Errorf("recheck = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCheck_AttemptPaneLifecycleStageAdvanceAndBuiltInCompletion(t *testing.T) {
	e := newCheckEnv(t)
	e.seedAttempts(Attempt{
		ID: AttemptID(checkTestServer, "SHL-22"), Workspace: checkTestServer, IssueKey: "SHL-22",
		Repo: "/src/app", Pane: "%1", PanePID: 100, Escalated: map[string]interface{}{},
		AddedAt: checkAdded, UpdatedAt: checkAdded,
	})
	e.branch = "plan-shl-22"
	e.panes["%1"] = paneRow{PaneID: "%1", Cwd: "/src/app", Command: "claude", PanePID: 100, Change: "c1", Stage: "apply", AgentState: tmux.AgentStateActive}

	res := e.run()
	wantKinds(t, "appear", res.Changes, "plan:chk:SHL-22:changed")
	a := e.attempt("plan:chk:SHL-22")
	if a.Change != "c1" || a.Stage != "apply" {
		t.Errorf("attempt = %+v", a)
	}
	if bm := mustLoad(t, e.path).BranchMap["c1"]; bm.Branch != "plan-shl-22" || bm.Workspace != checkTestServer {
		t.Errorf("BranchMap[c1] = %+v", bm)
	}

	e.panes["%1"] = paneRow{PaneID: "%1", Cwd: "/src/app", Command: "claude", PanePID: 100, Change: "c1", Stage: "review", AgentState: tmux.AgentStateWaiting}
	res = e.run()
	wantKinds(t, "advance+waiting", res.Changes, "plan:chk:SHL-22:stage_advance", "plan:chk:SHL-22:agent_state")

	// Review -> apply is review_fail.
	e.panes["%1"] = paneRow{PaneID: "%1", Cwd: "/src/app", Command: "claude", PanePID: 100, Change: "c1", Stage: "apply", AgentState: tmux.AgentStateActive}
	res = e.run()
	wantKinds(t, "rework", res.Changes, "plan:chk:SHL-22:review_fail")

	// Terminus ship done completes built-in.
	e.panes["%1"] = paneRow{PaneID: "%1", Cwd: "/src/app", Command: "claude", PanePID: 100, Change: "c1", Stage: "ship", DisplayState: "done", AgentState: tmux.AgentStateIdle}
	res = e.run()
	wantKinds(t, "done", res.Changes, "plan:chk:SHL-22:stage_advance", "plan:chk:SHL-22:done")
	if !e.attempt("plan:chk:SHL-22").IsDone() {
		t.Error("expected Attempt.DoneAt set")
	}
}

func TestCheck_WatchPaneMismatchAndAgentExited(t *testing.T) {
	e := newCheckEnv(t)
	e.alive = false
	e.seedWatches(
		paneWatch("mm", map[string]interface{}{"pane": "%5", "pane_pid": 100, "stage": "apply"}),
		paneWatch("ex", map[string]interface{}{"pane": "%6"}),
	)
	e.panes["%5"] = paneRow{PaneID: "%5", Command: "claude", PanePID: 200, Change: "c-new", Stage: "review"}
	e.panes["%6"] = paneRow{PaneID: "%6", Command: "zsh", PanePID: 300}

	res := e.run()
	wantKinds(t, "changes", res.Changes, "mm:pane_mismatch", "ex:agent_exited")
	if e.watch("mm").Scope["stage"] != "apply" {
		t.Error("mismatch touched baseline")
	}
}

func TestAgentAliveViaTreatsAWalkErrorAsAlive(t *testing.T) {
	boom := func(context.Context, int) ([]proctree.Node, error) { return nil, errors.New("boom") }
	if !agentAliveVia(context.Background(), boom, 9, 0) {
		t.Error("walk error must count as alive")
	}
	empty := func(context.Context, int) ([]proctree.Node, error) { return []proctree.Node{}, nil }
	if agentAliveVia(context.Background(), empty, 9, 0) {
		t.Error("empty tree has no agent")
	}
}

func TestCheck_BranchMapUpdatesAfterFabNewBranchSwitchAndPreservesPRURL(t *testing.T) {
	e := newCheckEnv(t)
	e.seedAttempts(Attempt{
		ID: AttemptID(checkTestServer, "SHL-98"), Workspace: checkTestServer, IssueKey: "SHL-98",
		Repo: "/src/app", Branch: "plan-shl-98", Pane: "%1", PanePID: 100,
		Escalated: map[string]interface{}{}, AddedAt: checkAdded, UpdatedAt: checkAdded,
	})
	e.seedWatches(paneWatch("w-98", map[string]interface{}{
		"pane": "%2", "pane_pid": 200, "repo": "/src/app", "branch": "plan-shl-98",
	}))

	// Tick 1: /fab-new creates the change before /git-branch switches away from plan-shl-98.
	e.branch = "plan-shl-98"
	e.panes["%1"] = paneRow{PaneID: "%1", Cwd: "/src/wt-a", Command: "claude", PanePID: 100, Change: "261227-ccfm-grid", Stage: "intake", DisplayState: "ready", AgentState: tmux.AgentStateActive}
	e.panes["%2"] = paneRow{PaneID: "%2", Cwd: "/src/wt-w", Command: "claude", PanePID: 200, Change: "261227-w98-grid", Stage: "intake", DisplayState: "ready", AgentState: tmux.AgentStateActive}
	e.run()

	st := mustLoad(t, e.path)
	if bm := st.BranchMap["261227-ccfm-grid"]; bm.Branch != "plan-shl-98" {
		t.Fatalf("tick 1 attempt BranchMap = %+v, want plan-shl-98", bm)
	}
	if bm := st.BranchMap["261227-w98-grid"]; bm.Branch != "plan-shl-98" {
		t.Fatalf("tick 1 watch BranchMap = %+v, want plan-shl-98", bm)
	}

	// Tick 2: /git-branch switches to the change branch and .status.yaml records prs:.
	const prURL = "https://github.com/shllai/hexokit/pull/1553"
	e.branch = "261227-ccfm-grid"
	e.panes["%1"] = paneRow{PaneID: "%1", Cwd: "/src/wt-a", Command: "claude", PanePID: 100, Change: "261227-ccfm-grid", Stage: "apply", DisplayState: "active", PRURL: prURL, AgentState: tmux.AgentStateActive}
	e.panes["%2"] = paneRow{PaneID: "%2", Cwd: "/src/wt-w", Command: "claude", PanePID: 200, Change: "261227-w98-grid", Stage: "apply", DisplayState: "active", PRURL: prURL, AgentState: tmux.AgentStateActive}
	e.run()

	st = mustLoad(t, e.path)
	if bm := st.BranchMap["261227-ccfm-grid"]; bm.Branch != "261227-ccfm-grid" || bm.PRURL != prURL || bm.Workspace != checkTestServer {
		t.Fatalf("tick 2 attempt BranchMap = %+v", bm)
	}
	if a := e.attempt("plan:chk:SHL-98"); a.Branch != "261227-ccfm-grid" {
		t.Fatalf("tick 2 Attempt.Branch = %q, want 261227-ccfm-grid", a.Branch)
	}
	if bm := st.BranchMap["261227-w98-grid"]; bm.Branch != "261227-ccfm-grid" || bm.PRURL != prURL {
		t.Fatalf("tick 2 watch BranchMap = %+v", bm)
	}
	if got := scopeString(e.watch("w-98").Scope, "branch"); got != "261227-ccfm-grid" {
		t.Fatalf("tick 2 Watch.Scope[branch] = %q, want 261227-ccfm-grid", got)
	}

	// Tick 3: a later branch update with empty row.PRURL preserves the recorded PRURL.
	e.branch = "261227-ccfm-grid-v2"
	e.panes["%1"] = paneRow{PaneID: "%1", Cwd: "/src/wt-a", Command: "claude", PanePID: 100, Change: "261227-ccfm-grid", Stage: "review", DisplayState: "active", PRURL: "", AgentState: tmux.AgentStateActive}
	e.run()

	st = mustLoad(t, e.path)
	if bm := st.BranchMap["261227-ccfm-grid"]; bm.Branch != "261227-ccfm-grid-v2" || bm.PRURL != prURL {
		t.Fatalf("tick 3 BranchMap = %+v, want branch updated and PRURL preserved", bm)
	}
}

func TestCheck_AutoMergePRDefersDoneAtOnShipDoneWhilePreservingOtherModes(t *testing.T) {
	trueVal := true
	falseVal := false

	cases := []struct {
		name         string
		attempt      Attempt
		stage        string
		displayState string
		wantDone     bool
	}{
		{
			name: "deliverable=pr auto_merge=true defers DoneAt on ship done",
			attempt: Attempt{
				ID: AttemptID(checkTestServer, "SHL-98"), Workspace: checkTestServer, IssueKey: "SHL-98",
				Repo: "/src/app", Pane: "%1", PanePID: 100, Change: "c1", Stage: "hydrate",
				Deliverable: DeliverablePR, AutoMerge: &trueVal, MergeMode: MergeModeMergeAuto,
				Escalated: map[string]interface{}{}, AddedAt: checkAdded, UpdatedAt: checkAdded,
			},
			stage: "ship", displayState: "done", wantDone: false,
		},
		{
			name: "deliverable=pr auto_merge=false with merge-auto still stamps DoneAt on ship done",
			attempt: Attempt{
				ID: AttemptID(checkTestServer, "SHL-99"), Workspace: checkTestServer, IssueKey: "SHL-99",
				Repo: "/src/app", Pane: "%1", PanePID: 100, Change: "c1", Stage: "hydrate",
				Deliverable: DeliverablePR, AutoMerge: &falseVal, MergeMode: MergeModeMergeAuto,
				Escalated: map[string]interface{}{}, AddedAt: checkAdded, UpdatedAt: checkAdded,
			},
			stage: "ship", displayState: "done", wantDone: true,
		},
		{
			name: "deliverable=result auto_merge=true still stamps DoneAt",
			attempt: Attempt{
				ID: AttemptID(checkTestServer, "SHL-100"), Workspace: checkTestServer, IssueKey: "SHL-100",
				Repo: "/src/app", Pane: "%1", PanePID: 100, Change: "c1", Stage: "hydrate",
				Deliverable: DeliverableResult, AutoMerge: &trueVal, MergeMode: MergeModeMergeAuto,
				Escalated: map[string]interface{}{}, AddedAt: checkAdded, UpdatedAt: checkAdded,
			},
			stage: "ship", displayState: "done", wantDone: true,
		},
		{
			name: "early stop_stage=hydrate with auto_merge=true still stamps DoneAt at hydrate done",
			attempt: Attempt{
				ID: AttemptID(checkTestServer, "SHL-101"), Workspace: checkTestServer, IssueKey: "SHL-101",
				Repo: "/src/app", Pane: "%1", PanePID: 100, Change: "c1", Stage: "review",
				Deliverable: DeliverablePR, AutoMerge: &trueVal, MergeMode: MergeModeMergeAuto, StopStage: "hydrate",
				Escalated: map[string]interface{}{}, AddedAt: checkAdded, UpdatedAt: checkAdded,
			},
			stage: "hydrate", displayState: "done", wantDone: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newCheckEnv(t)
			e.seedAttempts(tc.attempt)
			e.panes["%1"] = paneRow{
				PaneID: "%1", Cwd: "/src/app", Command: "claude", PanePID: 100,
				Change: "c1", Stage: tc.stage, DisplayState: tc.displayState, AgentState: tmux.AgentStateActive,
			}
			res := e.run()
			got := e.attempt(tc.attempt.ID)
			if got.IsDone() != tc.wantDone {
				t.Fatalf("IsDone() = %v, want %v (attempt=%+v, changes=%+v)", got.IsDone(), tc.wantDone, got, res.Changes)
			}
			if got.Stage != tc.stage {
				t.Fatalf("Stage = %q, want %q", got.Stage, tc.stage)
			}
			if tc.wantDone {
				wantKinds(t, "done", res.Changes, tc.attempt.ID+":stage_advance", tc.attempt.ID+":done")
			} else {
				wantKinds(t, "deferred", res.Changes, tc.attempt.ID+":stage_advance")
				for _, k := range got.Reported {
					if k == condDone {
						t.Fatalf("deferred attempt unexpectedly recorded condDone in Reported: %v", got.Reported)
					}
				}
			}
		})
	}
}
