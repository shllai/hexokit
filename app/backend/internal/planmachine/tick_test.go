package planmachine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hexokit/internal/autopilot"
	"hexokit/internal/linear"
	"hexokit/internal/operator"
	"hexokit/internal/tmux"
)

// fakeLinear is an in-memory LinearClient for deterministic multi-pass loop tests.
type fakeLinear struct {
	graph              *linear.PlanGraph
	schema             linear.TeamSchema
	comments           map[string][]string
	stateCalls         int
	projectStatusCalls []linear.ProjectStatusType
	projectStatusErr   error
}

func newFakeLinear(pol linear.ProjectPolicy, issues ...linear.Issue) *fakeLinear {
	return &fakeLinear{
		graph: &linear.PlanGraph{
			Project: linear.Project{
				ID:      "proj-1",
				Name:    "Test Plan",
				SlugID:  "abc123def456",
				URL:     "https://linear.app/shllai/project/test-abc123def456",
				Content: "## Goal\nShip Plan Machine reliably.\n",
				Teams:   []linear.TeamRef{{ID: "team-1", Key: "SHL", Name: "Shll"}},
				Policy:  pol,
			},
			Issues: issues,
		},
		schema: linear.TeamSchema{
			TeamID:  "team-1",
			TeamKey: "SHL",
			States: []linear.WorkflowState{
				{ID: "st-backlog", Name: linear.StateBacklog, Type: "backlog"},
				{ID: "st-ready", Name: linear.StateReady, Type: "unstarted"},
				{ID: "st-needs", Name: linear.StateNeedsInput, Type: "unstarted"},
				{ID: "st-prog", Name: linear.StateInProgress, Type: "started"},
				{ID: "st-rev", Name: linear.StateInReview, Type: "started"},
				{ID: "st-done", Name: linear.StateDone, Type: "completed"},
				{ID: "st-cancel", Name: linear.StateCanceled, Type: "canceled"},
			},
		},
		comments: map[string][]string{},
	}
}

func (f *fakeLinear) GetProjectGraph(_ context.Context, _ string) (*linear.PlanGraph, error) {
	cp := *f.graph
	cp.Issues = make([]linear.Issue, len(f.graph.Issues))
	copy(cp.Issues, f.graph.Issues)
	return &cp, nil
}

func (f *fakeLinear) GetTeamSchema(_ context.Context, _ string) (linear.TeamSchema, error) {
	return f.schema, nil
}

func (f *fakeLinear) GetIssue(_ context.Context, keyOrID string) (linear.Issue, error) {
	for _, iss := range f.graph.Issues {
		if iss.ID == keyOrID || iss.Identifier == keyOrID {
			return iss, nil
		}
	}
	return linear.Issue{}, context.DeadlineExceeded
}

func (f *fakeLinear) UpdateIssueState(_ context.Context, issueID, stateID string) (linear.Issue, error) {
	f.stateCalls++
	var stName, stType string
	for _, st := range f.schema.States {
		if st.ID == stateID {
			stName, stType = st.Name, st.Type
			break
		}
	}
	for i := range f.graph.Issues {
		if f.graph.Issues[i].ID == issueID {
			f.graph.Issues[i].StateID = stateID
			f.graph.Issues[i].StateName = stName
			f.graph.Issues[i].StateType = stType
			f.graph.Issues[i].CanonicalState = linear.CanonicalState(stName, stType)
			return f.graph.Issues[i], nil
		}
	}
	return linear.Issue{}, nil
}

func (f *fakeLinear) CreateComment(_ context.Context, issueID, body string) (linear.Comment, error) {
	f.comments[issueID] = append(f.comments[issueID], body)
	cm := linear.Comment{ID: "cm-new", Body: body, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	for i := range f.graph.Issues {
		if f.graph.Issues[i].ID == issueID {
			f.graph.Issues[i].Comments = append(f.graph.Issues[i].Comments, cm)
			f.graph.Issues[i].Result = linear.ExtractResult(f.graph.Issues[i].Comments)
		}
	}
	return cm, nil
}

func (f *fakeLinear) UpdateProjectStatus(_ context.Context, _ string, statusType linear.ProjectStatusType) error {
	f.projectStatusCalls = append(f.projectStatusCalls, statusType)
	if f.projectStatusErr != nil {
		return f.projectStatusErr
	}
	f.graph.Project.State = string(statusType)
	return nil
}

type fakePRProbe struct {
	prs      map[string]PRInfo
	readied  []int
	readyErr error
	merged   []int
}

func (p *fakePRProbe) FindIssuePR(_ context.Context, _, _, key string) (PRInfo, error) {
	if pr, ok := p.prs[key]; ok {
		return pr, nil
	}
	return PRInfo{State: PRNone}, nil
}

func (p *fakePRProbe) ReadyPR(_ context.Context, _ string, num int) error {
	p.readied = append(p.readied, num)
	return p.readyErr
}

func (p *fakePRProbe) MergePR(_ context.Context, _ string, num int) error {
	p.merged = append(p.merged, num)
	return nil
}

func TestTick_MultiWaveChainUntilHITLQuiescence(t *testing.T) {
	fl := newFakeLinear(
		linear.ProjectPolicy{Authority: linear.AuthorityBuild, MergeMode: linear.MergeModeMergeAuto, ReviewCap: 3, DefaultRepo: "hexokit"},
		linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Benchmark renderer", Kind: linear.KindResearch, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady, Blocks: []string{"SHL-2"}},
		linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Build viewport", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady, BlockedBy: []string{"SHL-1"}, Blocks: []string{"SHL-3"}},
		linear.Issue{ID: "i3", Identifier: "SHL-3", Title: "Pick ship target", Kind: linear.KindDecision, Actor: linear.ActorHuman, CanonicalState: linear.StateReady, BlockedBy: []string{"SHL-2"}},
	)

	var queue []autopilot.QueueSnapshotItem
	var enqueued []autopilot.Entry
	var stamped []string
	var notifications []string
	panes := map[string]operator.PaneInfo{}
	prProbe := &fakePRProbe{prs: map[string]PRInfo{}}
	dedupe := NewNotifyDedupe()

	env := Env{
		Linear:      fl,
		Workspace:   "plan-ws",
		ResolveRepo: func(_ context.Context, _, _ string) (string, error) { return "/src/hexokit", nil },
		HasFab:      func(string) bool { return true },
		QueueSnapshot: func(_ context.Context) ([]autopilot.QueueSnapshotItem, error) {
			return append([]autopilot.QueueSnapshotItem(nil), queue...), nil
		},
		Enqueue: func(_ context.Context, entries []autopilot.Entry, _ string) error {
			for _, e := range entries {
				enqueued = append(enqueued, e)
				paneID := "%10"
				if e.ID == "plan:plan-ws:SHL-2" {
					paneID = "%11"
				}
				queue = append(queue, autopilot.QueueSnapshotItem{ID: e.ID, Repo: e.Repo, Pane: paneID, Plain: e.Plain})
				panes[paneID] = operator.PaneInfo{PaneID: paneID, AgentState: "working"}
			}
			return nil
		},
		LivePanes: func(_ context.Context) (map[string]operator.PaneInfo, error) { return panes, nil },
		StampTab: func(_ context.Context, paneID, key string) error {
			stamped = append(stamped, paneID+"="+key)
			return nil
		},
		TabURL: func(_ context.Context, paneID string) string { return "https://host/plan-ws/#" + paneID },
		PR:     prProbe,
		Dedupe: dedupe,
		Notify: func(_ context.Context, title, body, _ string) { notifications = append(notifications, title+": "+body) },
	}

	// Pass 1: Dispatches SHL-1 (research -> plain=true, depends_on=[]).
	r1, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
	if err != nil {
		t.Fatalf("Pass 1: %v", err)
	}
	if len(enqueued) != 1 || enqueued[0].ID != "plan:plan-ws:SHL-1" || !enqueued[0].Plain || enqueued[0].DependsOn != nil {
		t.Fatalf("unexpected Pass 1 enqueue: %+v", enqueued)
	}
	if fl.graph.Issues[0].CanonicalState != linear.StateInProgress {
		t.Fatalf("expected SHL-1 In Progress, got %s", fl.graph.Issues[0].CanonicalState)
	}
	if len(stamped) == 0 || stamped[0] != "%10=SHL-1" {
		t.Fatalf("expected tab stamped with SHL-1, got %v", stamped)
	}
	if r1.HITLQuiescent {
		t.Fatalf("should not be HITLQuiescent while SHL-1 is running")
	}

	// Simulate SHL-1 posting ## Result and going idle -> Pass 2 marks SHL-1 Done AND dispatches SHL-2 with SHL-1's Result!
	_, _ = fl.CreateComment(context.Background(), "i1", "## Result\n\nWebGL is 3.4x faster.")
	panes["%10"] = operator.PaneInfo{PaneID: "%10", AgentState: "idle"}

	r2, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
	if err != nil {
		t.Fatalf("Pass 2: %v", err)
	}
	if fl.graph.Issues[0].CanonicalState != linear.StateDone {
		t.Fatalf("expected SHL-1 Done, got %s", fl.graph.Issues[0].CanonicalState)
	}
	if len(enqueued) != 2 || enqueued[1].ID != "plan:plan-ws:SHL-2" || enqueued[1].Plain {
		t.Fatalf("expected SHL-2 dispatched as fab build (plain=false), got %+v", enqueued)
	}
	if !strings.Contains(enqueued[1].Task, "WebGL is 3.4x faster.") {
		t.Fatalf("expected SHL-1 ## Result injected into SHL-2 prompt:\n%s", enqueued[1].Task)
	}
	if !r2.Changed {
		t.Fatalf("expected Pass 2 Changed=true")
	}

	// Simulate SHL-2 opening PR #42 -> Pass 3 moves SHL-2 to In Review.
	prProbe.prs["SHL-2"] = PRInfo{Number: 42, URL: "https://github.com/org/repo/pull/42", Title: "Build viewport (SHL-2)", State: PROpen}
	_, err = Tick(context.Background(), env, "abc123def456", TickOptions{})
	if err != nil {
		t.Fatalf("Pass 3: %v", err)
	}
	if fl.graph.Issues[1].CanonicalState != linear.StateInReview {
		t.Fatalf("expected SHL-2 In Review, got %s", fl.graph.Issues[1].CanonicalState)
	}

	// Simulate PR #42 merging on GitHub -> Pass 4 marks SHL-2 Done (with fallback ## Result), promotes SHL-3 to Needs Input, notifies ONCE, and enters HITL Quiescence!
	prProbe.prs["SHL-2"] = PRInfo{Number: 42, URL: "https://github.com/org/repo/pull/42", Title: "Build viewport (SHL-2)", State: PRMerged}
	r4, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
	if err != nil {
		t.Fatalf("Pass 4: %v", err)
	}
	if fl.graph.Issues[1].CanonicalState != linear.StateDone || fl.graph.Issues[1].Result == nil {
		t.Fatalf("expected SHL-2 Done with fallback ## Result, got state=%s result=%v", fl.graph.Issues[1].CanonicalState, fl.graph.Issues[1].Result)
	}
	if fl.graph.Issues[2].CanonicalState != linear.StateNeedsInput {
		t.Fatalf("expected SHL-3 auto-promoted to Needs Input, got %s", fl.graph.Issues[2].CanonicalState)
	}
	if !r4.HITLQuiescent {
		t.Fatalf("expected HITLQuiescent=true after all AI finished and SHL-3 Needs Input")
	}
	if len(notifications) != 1 {
		t.Fatalf("expected 1 HITL notification, got %d (%v)", len(notifications), notifications)
	}

	// Pass 5 (unchanged): dedupe prevents repeat notifications.
	r5, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
	if err != nil {
		t.Fatalf("Pass 5: %v", err)
	}
	if r5.Changed || len(notifications) != 1 {
		t.Fatalf("expected unchanged Pass 5 with no duplicate notify, got changed=%v notifies=%d", r5.Changed, len(notifications))
	}
}

func TestTick_CrashRecoveryRepairsWithoutDuplicateSpawn(t *testing.T) {
	fl := newFakeLinear(
		linear.DefaultPolicy(),
		linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Build X", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateReady},
	)
	enqueueCalls := 0
	env := Env{
		Linear: fl,
		QueueSnapshot: func(_ context.Context) ([]autopilot.QueueSnapshotItem, error) {
			// Pretend a previous pass wrote plan:default:SHL-1 before crashing prior to updating Linear!
			return []autopilot.QueueSnapshotItem{{ID: "plan:default:SHL-1", Repo: "/src/app", Pane: "%5"}}, nil
		},
		Enqueue: func(_ context.Context, _ []autopilot.Entry, _ string) error {
			enqueueCalls++
			return nil
		},
	}

	res, err := Tick(context.Background(), env, "abc", TickOptions{})
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if enqueueCalls != 0 {
		t.Fatalf("expected 0 duplicate enqueues, got %d", enqueueCalls)
	}
	if fl.graph.Issues[0].CanonicalState != linear.StateInProgress {
		t.Fatalf("expected SHL-1 repaired to In Progress, got %s", fl.graph.Issues[0].CanonicalState)
	}
	if len(res.Actions) != 1 || res.Actions[0].Kind != ActionRepairClaim {
		t.Fatalf("expected ActionRepairClaim, got %+v", res.Actions)
	}
}

func TestTick_FailClosedCanceledAndEscalatedWorkerAndClosedPR(t *testing.T) {
	fl := newFakeLinear(
		linear.DefaultPolicy(),
		linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Dropped", Kind: linear.KindResearch, Actor: linear.ActorAI, CanonicalState: linear.StateCanceled, Blocks: []string{"SHL-2"}},
		linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Depends on dropped", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateReady, BlockedBy: []string{"SHL-1"}},
		linear.Issue{ID: "i3", Identifier: "SHL-3", Title: "Stuck worker", Kind: linear.KindResearch, Actor: linear.ActorAI, CanonicalState: linear.StateInProgress},
		linear.Issue{ID: "i4", Identifier: "SHL-4", Title: "Closed PR", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview},
	)
	enqueueCalls := 0
	env := Env{
		Linear: fl,
		QueueSnapshot: func(_ context.Context) ([]autopilot.QueueSnapshotItem, error) {
			return []autopilot.QueueSnapshotItem{
				{ID: "plan:default:SHL-3", EscalatedKeys: []string{"respawn-failed"}},
			}, nil
		},
		PR: &fakePRProbe{prs: map[string]PRInfo{
			"SHL-4": {Number: 99, URL: "https://github.com/org/repo/pull/99", State: PRClosed},
		}},
		Enqueue: func(_ context.Context, _ []autopilot.Entry, _ string) error {
			enqueueCalls++
			return nil
		},
	}

	_, err := Tick(context.Background(), env, "abc", TickOptions{})
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if enqueueCalls != 0 {
		t.Fatalf("fail-closed must never dispatch canceled-edge dependent")
	}
	for _, idx := range []int{1, 2, 3} {
		if fl.graph.Issues[idx].CanonicalState != linear.StateNeedsInput {
			t.Errorf("expected %s -> Needs Input, got %s", fl.graph.Issues[idx].Identifier, fl.graph.Issues[idx].CanonicalState)
		}
	}
}

func TestTick_StaleEscalationIgnoredWhileWorkerPaneAlive(t *testing.T) {
	fl := newFakeLinear(
		linear.DefaultPolicy(),
		linear.Issue{ID: "i8", Identifier: "SHL-8", Title: "Recovered build", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInProgress},
	)
	env := Env{
		Linear: fl,
		QueueSnapshot: func(_ context.Context) ([]autopilot.QueueSnapshotItem, error) {
			return []autopilot.QueueSnapshotItem{
				{ID: "plan:default:SHL-8", Pane: "%4", EscalatedKeys: []string{"prior-spawn-failed"}},
			}, nil
		},
		LivePanes: func(_ context.Context) (map[string]operator.PaneInfo, error) {
			return map[string]operator.PaneInfo{
				"%4": {PaneID: "%4", AgentState: "active"},
			}, nil
		},
	}

	res, err := Tick(context.Background(), env, "abc", TickOptions{})
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if fl.graph.Issues[0].CanonicalState != linear.StateInProgress {
		t.Fatalf("expected SHL-8 to stay In Progress while pane %%4 is alive, got %s", fl.graph.Issues[0].CanonicalState)
	}
	if res.Changed || res.HITLQuiescent {
		t.Fatalf("expected no escalation while worker pane is alive, got %+v", res)
	}
}

func TestTick_ReviewCapAndDeliverAutoMergeAndDryRun(t *testing.T) {
	// 1. Review cap holds new build while allowing research through; non-fab build gets plain=true.
	fl := newFakeLinear(
		linear.ProjectPolicy{Authority: linear.AuthorityBuild, MergeMode: linear.MergeModeMergeAuto, ReviewCap: 1, DefaultRepo: "plain-repo"},
		linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Open PR", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview},
		linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Held build", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateReady},
		linear.Issue{ID: "i3", Identifier: "SHL-3", Title: "Uncapped research", Kind: linear.KindResearch, Actor: linear.ActorAI, CanonicalState: linear.StateReady},
	)
	var enqueued []autopilot.Entry
	env := Env{
		Linear:      fl,
		ResolveRepo: func(_ context.Context, _, _ string) (string, error) { return "/src/plain-repo", nil },
		HasFab:      func(string) bool { return false },
		Enqueue: func(_ context.Context, entries []autopilot.Entry, _ string) error {
			enqueued = append(enqueued, entries...)
			return nil
		},
	}

	// DryRun first -> zero writes!
	dry, err := Tick(context.Background(), env, "abc", TickOptions{DryRun: true})
	if err != nil {
		t.Fatalf("DryRun: %v", err)
	}
	if fl.stateCalls != 0 || len(enqueued) != 0 || len(dry.WaitingCapacity) != 1 {
		t.Fatalf("DryRun violated read-only or review_cap: stateCalls=%d enq=%d cap=%v", fl.stateCalls, len(enqueued), dry.WaitingCapacity)
	}

	// Live run -> research dispatches, build held by review_cap=1.
	live, err := Tick(context.Background(), env, "abc", TickOptions{})
	if err != nil {
		t.Fatalf("Live: %v", err)
	}
	if len(enqueued) != 1 || enqueued[0].ID != "plan:default:SHL-3" || !enqueued[0].Plain {
		t.Fatalf("expected only research SHL-3 dispatched plain=true, got %+v", enqueued)
	}
	if len(live.WaitingCapacity) != 1 || !strings.Contains(live.WaitingCapacity[0], "SHL-2") {
		t.Fatalf("expected SHL-2 in WaitingCapacity, got %v", live.WaitingCapacity)
	}

	// 2. Deliver + merge-auto auto-merges green non-draft PR and marks Done.
	flDeliver := newFakeLinear(
		linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, ReviewCap: 3},
		linear.Issue{ID: "i1", Identifier: "SHL-10", Title: "Green PR", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview},
	)
	prp := &fakePRProbe{prs: map[string]PRInfo{
		"SHL-10": {Number: 77, URL: "https://github.com/org/repo/pull/77", Title: "Green PR", State: PROpen, ChecksGreen: true, IsDraft: false},
	}}
	resDel, err := Tick(context.Background(), Env{Linear: flDeliver, PR: prp}, "abc", TickOptions{})
	if err != nil {
		t.Fatalf("Deliver tick: %v", err)
	}
	if len(prp.merged) != 1 || prp.merged[0] != 77 || flDeliver.graph.Issues[0].CanonicalState != linear.StateDone || !resDel.PlanComplete {
		t.Fatalf("expected PR #77 auto-merged and PlanComplete, got merged=%v state=%s complete=%v", prp.merged, flDeliver.graph.Issues[0].CanonicalState, resDel.PlanComplete)
	}
}

func TestTick_UpstreamResultDriftDetection(t *testing.T) {
	t.Run("pauses only drifted dependent while parallel branch continues and ignores initially empty upstream", func(t *testing.T) {
		up1 := linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Research", Kind: linear.KindResearch, Actor: linear.ActorAI, CanonicalState: linear.StateDone}
		up2 := linear.Issue{ID: "i4", Identifier: "SHL-4", Title: "Stacked base", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateInReview}
		dep := linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Dependent", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady, BlockedBy: []string{"SHL-1", "SHL-4"}}
		parallel := linear.Issue{ID: "i3", Identifier: "SHL-3", Title: "Parallel", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateInProgress}

		fl := newFakeLinear(
			linear.ProjectPolicy{Authority: linear.AuthorityBuild, MergeMode: linear.MergeModeStackedPRs, ReviewCap: 5, DefaultRepo: "hexokit"},
			up1, up2, dep, parallel,
		)
		_, _ = fl.CreateComment(context.Background(), "i1", "## Result\nUse chi router v5.")
		initialHash := fl.graph.Issues[0].Result.Hash

		queue := []autopilot.QueueSnapshotItem{{ID: "plan:default:SHL-3", Repo: "/repo", Pane: "%3"}}
		var enqueued []autopilot.Entry
		panes := map[string]operator.PaneInfo{
			"%3": {PaneID: "%3", AgentState: "working"},
		}
		env := Env{
			Linear:      fl,
			ResolveRepo: func(context.Context, string, string) (string, error) { return "/repo", nil },
			HasFab:      func(string) bool { return true },
			QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
				return append([]autopilot.QueueSnapshotItem(nil), queue...), nil
			},
			Enqueue: func(_ context.Context, entries []autopilot.Entry, _ string) error {
				for _, e := range entries {
					enqueued = append(enqueued, e)
					queue = append(queue, autopilot.QueueSnapshotItem{
						ID:              e.ID,
						Repo:            e.Repo,
						Pane:            "%2",
						UpstreamResults: e.UpstreamResults,
					})
					panes["%2"] = operator.PaneInfo{PaneID: "%2", AgentState: "working"}
				}
				return nil
			},
			LivePanes: func(context.Context) (map[string]operator.PaneInfo, error) { return panes, nil },
		}

		// Dispatch SHL-2: captures SHL-1 hash, ignores empty SHL-4.
		if _, err := Tick(context.Background(), env, "abc123def456", TickOptions{}); err != nil {
			t.Fatalf("dispatch Tick: %v", err)
		}
		if len(enqueued) != 1 || len(enqueued[0].UpstreamResults) != 1 {
			t.Fatalf("expected 1 recorded upstream snapshot for SHL-2, got %+v", enqueued)
		}
		snap := enqueued[0].UpstreamResults["SHL-1"]
		if snap.Hash != initialHash || !strings.Contains(snap.Summary, "Use chi router v5.") {
			t.Fatalf("unexpected snapshot: %+v", snap)
		}

		// Adding initial ## Result to SHL-4 (which had none at dispatch) must NOT trigger drift.
		_, _ = fl.CreateComment(context.Background(), "i4", "## Result\nStacked base PR merged.")
		resNoDrift, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatalf("no-drift Tick: %v", err)
		}
		if fl.graph.Issues[2].CanonicalState != linear.StateInProgress || resNoDrift.Changed {
			t.Fatalf("unexpected drift on initially empty upstream: state=%s res=%+v", fl.graph.Issues[2].CanonicalState, resNoDrift)
		}

		// Edit SHL-1 ## Result -> pauses ONLY SHL-2, leaving SHL-3 running.
		_, _ = fl.CreateComment(context.Background(), "i1", "## Result\nSwitch to stdlib http.ServeMux.")
		newHash := fl.graph.Issues[0].Result.Hash
		resDrift, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatalf("drift Tick: %v", err)
		}
		if fl.graph.Issues[2].CanonicalState != linear.StateNeedsInput {
			t.Fatalf("SHL-2 state = %s, want Needs Input", fl.graph.Issues[2].CanonicalState)
		}
		if fl.graph.Issues[3].CanonicalState != linear.StateInProgress {
			t.Fatalf("parallel SHL-3 state = %s, want In Progress untouched", fl.graph.Issues[3].CanonicalState)
		}
		if len(resDrift.Actions) == 0 || resDrift.Actions[0].Kind != ActionDriftPause || resDrift.Actions[0].IssueKey != "SHL-2" {
			t.Fatalf("actions = %+v, want ActionDriftPause for SHL-2", resDrift.Actions)
		}
		comments := fl.comments["i2"]
		if len(comments) == 0 || !strings.HasPrefix(comments[len(comments)-1], DriftCommentPrefix) {
			t.Fatalf("expected drift comment on SHL-2, got %v", comments)
		}
		note := comments[len(comments)-1]
		for _, want := range []string{initialHash[:12], newHash[:12], "Use chi router v5.", "Switch to stdlib http.ServeMux.", "xk plan retry SHL-2"} {
			if !strings.Contains(note, want) {
				t.Fatalf("drift comment missing %q:\n%s", want, note)
			}
		}
	})

	t.Run("pauses open green PR before deliver auto-merge but completes merged PR normally", func(t *testing.T) {
		up := linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Decision", Kind: linear.KindDecision, Actor: linear.ActorHuman, CanonicalState: linear.StateDone}
		depOpen := linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Open PR build", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, BlockedBy: []string{"SHL-1"}}
		depMerged := linear.Issue{ID: "i3", Identifier: "SHL-3", Title: "Merged PR build", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, BlockedBy: []string{"SHL-1"}}

		fl := newFakeLinear(
			linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, ReviewCap: 5},
			up, depOpen, depMerged,
		)
		_, _ = fl.CreateComment(context.Background(), "i1", "## Result\nUpdated answer.")
		prp := &fakePRProbe{prs: map[string]PRInfo{
			"SHL-2": {Number: 51, URL: "https://github.com/org/repo/pull/51", Title: "Open", State: PROpen, ChecksGreen: true, IsDraft: false},
			"SHL-3": {Number: 52, URL: "https://github.com/org/repo/pull/52", Title: "Merged", State: PRMerged},
		}}
		queue := []autopilot.QueueSnapshotItem{
			{ID: "plan:default:SHL-2", UpstreamResults: map[string]autopilot.UpstreamResultSnapshot{"SHL-1": {Hash: "oldhash000000", Summary: "Old answer."}}},
			{ID: "plan:default:SHL-3", UpstreamResults: map[string]autopilot.UpstreamResultSnapshot{"SHL-1": {Hash: "oldhash000000", Summary: "Old answer."}}},
		}
		env := Env{
			Linear: fl,
			PR:     prp,
			QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
				return queue, nil
			},
		}

		res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatalf("Tick: %v", err)
		}
		if len(prp.merged) != 0 {
			t.Fatalf("drifted open PR #51 must NOT be auto-merged, got merged=%v", prp.merged)
		}
		if fl.graph.Issues[1].CanonicalState != linear.StateNeedsInput {
			t.Fatalf("SHL-2 state = %s, want Needs Input", fl.graph.Issues[1].CanonicalState)
		}
		if fl.graph.Issues[2].CanonicalState != linear.StateDone {
			t.Fatalf("already-merged SHL-3 state = %s, want Done", fl.graph.Issues[2].CanonicalState)
		}
		_ = res
	})

	t.Run("deleting recorded upstream result triggers drift", func(t *testing.T) {
		up := linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Research", Kind: linear.KindResearch, Actor: linear.ActorAI, CanonicalState: linear.StateDone}
		dep := linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Dependent", Kind: linear.KindResearch, Actor: linear.ActorAI, CanonicalState: linear.StateInProgress, BlockedBy: []string{"SHL-1"}}
		fl := newFakeLinear(linear.DefaultPolicy(), up, dep)
		env := Env{
			Linear: fl,
			QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
				return []autopilot.QueueSnapshotItem{
					{ID: "plan:default:SHL-2", Pane: "%2", UpstreamResults: map[string]autopilot.UpstreamResultSnapshot{"SHL-1": {Hash: "oldhash123456", Summary: "Was here"}}},
				}, nil
			},
			LivePanes: func(context.Context) (map[string]operator.PaneInfo, error) {
				return map[string]operator.PaneInfo{"%2": {PaneID: "%2", AgentState: "working"}}, nil
			},
		}
		if _, err := Tick(context.Background(), env, "abc123def456", TickOptions{}); err != nil {
			t.Fatalf("Tick: %v", err)
		}
		if fl.graph.Issues[1].CanonicalState != linear.StateNeedsInput {
			t.Fatalf("SHL-2 state = %s, want Needs Input on deleted upstream result", fl.graph.Issues[1].CanonicalState)
		}
		if !strings.Contains(fl.comments["i2"][0], "(removed)") {
			t.Fatalf("expected (removed) in drift note, got %q", fl.comments["i2"][0])
		}
	})
}

func TestTick_OrthogonalDispatchFieldsAndNeedsCodeFrom(t *testing.T) {
	t.Run("authority=build + merge-auto stamps auto_merge=false and result for research", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{Authority: linear.AuthorityBuild, MergeMode: linear.MergeModeMergeAuto, ReviewCap: 3, DefaultRepo: "hexokit"},
			linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Build A", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
			linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Research B", Kind: linear.KindResearch, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
		)
		var enqueued []autopilot.Entry
		env := Env{
			Linear:      fl,
			ResolveRepo: func(_ context.Context, _, _ string) (string, error) { return "/src/hexokit", nil },
			HasFab:      func(string) bool { return true },
			Enqueue: func(_ context.Context, entries []autopilot.Entry, _ string) error {
				enqueued = append(enqueued, entries...)
				return nil
			},
		}
		if _, err := Tick(context.Background(), env, "abc", TickOptions{}); err != nil {
			t.Fatal(err)
		}
		if len(enqueued) != 2 {
			t.Fatalf("enqueued = %d, want 2", len(enqueued))
		}
		b, r := enqueued[0], enqueued[1]
		if b.Runner != autopilot.RunnerFab || b.Deliverable != autopilot.DeliverablePR || b.StackStrategy != autopilot.StackStrategyNone || b.AutoMerge == nil || *b.AutoMerge {
			t.Fatalf("build entry = %+v", b)
		}
		if r.Runner != autopilot.RunnerPlain || r.Deliverable != autopilot.DeliverableResult || r.StackStrategy != autopilot.StackStrategyNone || r.AutoMerge == nil || *r.AutoMerge {
			t.Fatalf("research entry = %+v", r)
		}
	})

	t.Run("authority=deliver sets auto_merge=true for build only", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, ReviewCap: 3, DefaultRepo: "hexokit"},
			linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Build A", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
			linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Proto B", Kind: linear.KindPrototype, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
		)
		var enqueued []autopilot.Entry
		env := Env{
			Linear:      fl,
			ResolveRepo: func(_ context.Context, _, _ string) (string, error) { return "/src/hexokit", nil },
			HasFab:      func(string) bool { return true },
			Enqueue: func(_ context.Context, entries []autopilot.Entry, _ string) error {
				enqueued = append(enqueued, entries...)
				return nil
			},
		}
		if _, err := Tick(context.Background(), env, "abc", TickOptions{}); err != nil {
			t.Fatal(err)
		}
		if enqueued[0].AutoMerge == nil || !*enqueued[0].AutoMerge {
			t.Fatalf("deliver build AutoMerge = %v, want true", enqueued[0].AutoMerge)
		}
		if enqueued[1].AutoMerge == nil || *enqueued[1].AutoMerge {
			t.Fatalf("deliver prototype AutoMerge = %v, want false", enqueued[1].AutoMerge)
		}
	})

	t.Run("stacked-prs and cherry-pick-ladder populate needs_code_from from In Review same-repo blockers", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{Authority: linear.AuthorityBuild, MergeMode: linear.MergeModeCherryPickLadder, ReviewCap: 3, DefaultRepo: "hexokit"},
			linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Pred A", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateInReview},
			linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Pred B", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateInReview},
			linear.Issue{ID: "i3", Identifier: "SHL-3", Title: "Cross repo", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "other", CanonicalState: linear.StateDone},
			linear.Issue{ID: "i4", Identifier: "SHL-4", Title: "Child", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady, BlockedBy: []string{"SHL-1", "SHL-2", "SHL-3"}},
		)
		var enqueued []autopilot.Entry
		env := Env{
			Linear:      fl,
			ResolveRepo: func(_ context.Context, _, _ string) (string, error) { return "/src/hexokit", nil },
			HasFab:      func(string) bool { return true },
			QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
				return []autopilot.QueueSnapshotItem{{ID: "plan:default:SHL-1", Branch: "feat-shl-1"}}, nil
			},
			PR: &fakePRProbe{prs: map[string]PRInfo{
				"SHL-1": {Number: 1, State: PROpen, HeadRef: "feat-shl-1"},
				"SHL-2": {Number: 2, State: PROpen, HeadRef: "feat-shl-2"},
			}},
			Enqueue: func(_ context.Context, entries []autopilot.Entry, _ string) error {
				enqueued = append(enqueued, entries...)
				return nil
			},
		}
		if _, err := Tick(context.Background(), env, "abc", TickOptions{}); err != nil {
			t.Fatal(err)
		}
		if len(enqueued) != 1 || enqueued[0].StackStrategy != autopilot.StackStrategyCherryPick {
			t.Fatalf("enqueued = %+v", enqueued)
		}
		if strings.Join(enqueued[0].NeedsCodeFrom, ",") != "feat-shl-1,feat-shl-2" {
			t.Fatalf("needs_code_from = %v, want [feat-shl-1 feat-shl-2]", enqueued[0].NeedsCodeFrom)
		}
	})

	t.Run("stacked-prs diamond DAG (>1 In Review same-repo blockers) falls back to cherry-pick", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{Authority: linear.AuthorityBuild, MergeMode: linear.MergeModeStackedPRs, ReviewCap: 3, DefaultRepo: "hexokit"},
			linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Pred A", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateInReview},
			linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Pred B", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateInReview},
			linear.Issue{ID: "i3", Identifier: "SHL-3", Title: "Diamond Child", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady, BlockedBy: []string{"SHL-1", "SHL-2"}},
		)
		var enqueued []autopilot.Entry
		env := Env{
			Linear:      fl,
			ResolveRepo: func(_ context.Context, _, _ string) (string, error) { return "/src/hexokit", nil },
			HasFab:      func(string) bool { return true },
			QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
				return []autopilot.QueueSnapshotItem{
					{ID: "plan:default:SHL-1", Branch: "feat-shl-1"},
					{ID: "plan:default:SHL-2", Branch: "feat-shl-2"},
				}, nil
			},
			Enqueue: func(_ context.Context, entries []autopilot.Entry, _ string) error {
				enqueued = append(enqueued, entries...)
				return nil
			},
		}
		if _, err := Tick(context.Background(), env, "abc", TickOptions{}); err != nil {
			t.Fatal(err)
		}
		if len(enqueued) != 1 || enqueued[0].StackStrategy != autopilot.StackStrategyCherryPick {
			t.Fatalf("expected StackStrategyCherryPick fallback, got %+v", enqueued)
		}
		if strings.Join(enqueued[0].NeedsCodeFrom, ",") != "feat-shl-1,feat-shl-2" {
			t.Fatalf("needs_code_from = %v, want [feat-shl-1 feat-shl-2]", enqueued[0].NeedsCodeFrom)
		}
	})
}

func TestTick_OrphanInProgressSafeguardAndMissingResultEscalation(t *testing.T) {
	t.Run("orphaned build in In Progress escalates when all 3 probes are negative", func(t *testing.T) {
		fl := newFakeLinear(
			linear.DefaultPolicy(),
			linear.Issue{ID: "i40", Identifier: "SHL-40", Title: "Orphaned", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInProgress},
		)
		env := Env{
			Linear:        fl,
			QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) { return nil, nil },
			PlanTabs:      func(context.Context) ([]tmux.PlanIssueWindow, error) { return nil, nil },
			PR:            &fakePRProbe{prs: map[string]PRInfo{}},
		}
		res, err := Tick(context.Background(), env, "abc", TickOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if fl.graph.Issues[0].CanonicalState != linear.StateNeedsInput {
			t.Fatalf("state = %s, want Needs Input", fl.graph.Issues[0].CanonicalState)
		}
		if len(res.Actions) == 0 || res.Actions[0].Kind != ActionEscalate {
			t.Fatalf("actions = %+v", res.Actions)
		}
		if len(fl.comments["i40"]) != 1 || !strings.Contains(fl.comments["i40"][0], "plan:default:SHL-40") {
			t.Fatalf("comments = %v", fl.comments["i40"])
		}
	})

	t.Run("does not false-escalate when PlanTabs, QueueSnapshot, or PR probe errors or tab exists", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			edit func(*Env)
		}{
			{"PlanTabs error", func(e *Env) {
				e.PlanTabs = func(context.Context) ([]tmux.PlanIssueWindow, error) { return nil, errors.New("tmux down") }
			}},
			{"QueueSnapshot error", func(e *Env) {
				e.QueueSnapshot = func(context.Context) ([]autopilot.QueueSnapshotItem, error) { return nil, errors.New("read failed") }
			}},
			{"PR error", func(e *Env) { e.PR = errPRProbe{} }},
			{"live tab exists", func(e *Env) {
				e.PlanTabs = func(context.Context) ([]tmux.PlanIssueWindow, error) {
					return []tmux.PlanIssueWindow{{IssueKey: "SHL-40", WindowID: "@5"}}, nil
				}
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fl := newFakeLinear(
					linear.DefaultPolicy(),
					linear.Issue{ID: "i40", Identifier: "SHL-40", Title: "Active", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInProgress},
				)
				env := Env{
					Linear:        fl,
					QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) { return nil, nil },
					PlanTabs:      func(context.Context) ([]tmux.PlanIssueWindow, error) { return nil, nil },
					PR:            &fakePRProbe{prs: map[string]PRInfo{}},
				}
				tc.edit(&env)
				if _, err := Tick(context.Background(), env, "abc", TickOptions{}); err != nil {
					t.Fatal(err)
				}
				if fl.graph.Issues[0].CanonicalState != linear.StateInProgress {
					t.Fatalf("false escalated to %s", fl.graph.Issues[0].CanonicalState)
				}
			})
		}
	})

	t.Run("research worker finishing without ## Result escalates to Needs Input", func(t *testing.T) {
		fl := newFakeLinear(
			linear.DefaultPolicy(),
			linear.Issue{ID: "i50", Identifier: "SHL-50", Title: "Research", Kind: linear.KindResearch, Actor: linear.ActorAI, CanonicalState: linear.StateInProgress},
		)
		env := Env{
			Linear: fl,
			QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
				return []autopilot.QueueSnapshotItem{{ID: "plan:default:SHL-50", Pane: "%5", Done: true}}, nil
			},
			LivePanes: func(context.Context) (map[string]operator.PaneInfo, error) {
				return map[string]operator.PaneInfo{}, nil
			},
		}
		if _, err := Tick(context.Background(), env, "abc", TickOptions{}); err != nil {
			t.Fatal(err)
		}
		if fl.graph.Issues[0].CanonicalState != linear.StateNeedsInput {
			t.Fatalf("state = %s, want Needs Input", fl.graph.Issues[0].CanonicalState)
		}
		if len(fl.comments["i50"]) != 1 || !strings.Contains(fl.comments["i50"][0], "## Result") {
			t.Fatalf("comments = %v", fl.comments["i50"])
		}
	})

	t.Run("unspawned research item (Pane empty, Done false) is NOT escalated without ## Result", func(t *testing.T) {
		fl := newFakeLinear(
			linear.DefaultPolicy(),
			linear.Issue{ID: "i51", Identifier: "SHL-51", Title: "Pending Research", Kind: linear.KindResearch, Actor: linear.ActorAI, CanonicalState: linear.StateInProgress},
		)
		env := Env{
			Linear: fl,
			QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
				return []autopilot.QueueSnapshotItem{{ID: "plan:default:SHL-51", Pane: "", Done: false}}, nil
			},
			LivePanes: func(context.Context) (map[string]operator.PaneInfo, error) {
				return map[string]operator.PaneInfo{}, nil
			},
		}
		res, err := Tick(context.Background(), env, "abc", TickOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if fl.graph.Issues[0].CanonicalState != linear.StateInProgress {
			t.Fatalf("unspawned research false-escalated to %s (actions=%+v)", fl.graph.Issues[0].CanonicalState, res.Actions)
		}
		if len(fl.comments["i51"]) != 0 {
			t.Fatalf("unexpected comments on unspawned research: %v", fl.comments["i51"])
		}
	})
}

type errPRProbe struct{}

func (errPRProbe) FindIssuePR(context.Context, string, string, string) (PRInfo, error) {
	return PRInfo{}, errors.New("gh unavailable")
}

func (errPRProbe) ReadyPR(context.Context, string, int) error { return nil }

func (errPRProbe) MergePR(context.Context, string, int) error { return nil }

func TestTick_OwnerHostFencing(t *testing.T) {
	t.Run("foreign owner_host skips all mutations, dispatches, probes, and pushes", func(t *testing.T) {
		pol := linear.DefaultPolicy()
		pol.OwnerHost = "aws-01"
		fl := newFakeLinear(
			pol,
			linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Ready build", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateReady},
			linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Ready decision", Kind: linear.KindDecision, Actor: linear.ActorHuman, CanonicalState: linear.StateReady},
		)
		var enqueued, stepped, notified int
		env := Env{
			Linear:    fl,
			Workspace: "work",
			SelfHost:  "mac-mini",
			Enqueue: func(context.Context, []autopilot.Entry, string) error {
				enqueued++
				return nil
			},
			StepAutopilot: func(context.Context) error {
				stepped++
				return nil
			},
			Notify: func(context.Context, string, string, string) {
				notified++
			},
			PR: errPRProbe{},
		}
		res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatalf("Tick returned error: %v", err)
		}
		if !res.Skipped {
			t.Fatal("expected res.Skipped == true for foreign owner_host")
		}
		if res.Changed {
			t.Fatal("expected res.Changed == false when skipped")
		}
		if res.OwnerHost != "aws-01" {
			t.Errorf("OwnerHost = %q, want aws-01", res.OwnerHost)
		}
		if !strings.Contains(res.SkipReason, "aws-01") || !strings.Contains(res.SkipReason, "--takeover") {
			t.Errorf("SkipReason = %q, want owner and --takeover hint", res.SkipReason)
		}
		if fl.stateCalls != 0 || enqueued != 0 || stepped != 0 || notified != 0 {
			t.Errorf("side effects occurred on skipped tick: stateCalls=%d enqueued=%d stepped=%d notified=%d",
				fl.stateCalls, enqueued, stepped, notified)
		}
		if len(res.Frontier.AIFrontier) != 1 || len(res.Frontier.HumanFrontier) != 1 {
			t.Errorf("expected read-only Frontier populated on skipped tick: %+v", res.Frontier)
		}
	})

	t.Run("matching self owner_host ticks normally", func(t *testing.T) {
		pol := linear.DefaultPolicy()
		pol.OwnerHost = "MAC-MINI"
		fl := newFakeLinear(
			pol,
			linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Ready decision", Kind: linear.KindDecision, Actor: linear.ActorHuman, CanonicalState: linear.StateReady},
		)
		env := Env{
			Linear:    fl,
			Workspace: "work",
			SelfHost:  "mac-mini",
		}
		res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatalf("Tick returned error: %v", err)
		}
		if res.Skipped {
			t.Fatalf("expected self-owned plan not to skip: %s", res.SkipReason)
		}
		if !res.Changed || fl.stateCalls != 1 {
			t.Fatalf("expected self-owned plan to promote HITL: changed=%v stateCalls=%d", res.Changed, fl.stateCalls)
		}
	})

	t.Run("unowned legacy plan ticks normally", func(t *testing.T) {
		fl := newFakeLinear(
			linear.DefaultPolicy(),
			linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Ready decision", Kind: linear.KindDecision, Actor: linear.ActorHuman, CanonicalState: linear.StateReady},
		)
		env := Env{
			Linear:     fl,
			Workspace:  "work",
			SelfHost:   "mac-mini",
			IsSelfHost: func(string) bool { return false },
		}
		res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatalf("Tick returned error: %v", err)
		}
		if res.Skipped || !res.Changed {
			t.Fatalf("expected unowned plan to tick normally: skipped=%v changed=%v", res.Skipped, res.Changed)
		}
	})
}

func findProjectStatusAction(actions []Action) (Action, bool) {
	for _, a := range actions {
		if a.Kind == ActionProjectStatus {
			return a, true
		}
	}
	return Action{}, false
}

func TestTick_ProjectStatusAutoSync(t *testing.T) {
	t.Run("Backlog -> In Progress on first AI dispatch", func(t *testing.T) {
		fl := newFakeLinear(
			linear.DefaultPolicy(),
			linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Build feature", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
		)
		fl.graph.Project.State = string(linear.ProjectStatusBacklog)

		env := Env{
			Linear:      fl,
			Workspace:   "work",
			ResolveRepo: func(context.Context, string, string) (string, error) { return "/tmp/hexokit", nil },
			HasFab:      func(string) bool { return true },
			Enqueue:     func(context.Context, []autopilot.Entry, string) error { return nil },
		}

		res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatalf("Tick: %v", err)
		}
		if len(fl.projectStatusCalls) != 1 || fl.projectStatusCalls[0] != linear.ProjectStatusStarted {
			t.Fatalf("projectStatusCalls = %v, want [started]", fl.projectStatusCalls)
		}
		if fl.graph.Project.State != string(linear.ProjectStatusStarted) || res.Frontier.Project.State != string(linear.ProjectStatusStarted) {
			t.Fatalf("project state = %q / frontier %q, want started", fl.graph.Project.State, res.Frontier.Project.State)
		}
		act, ok := findProjectStatusAction(res.Actions)
		if !ok || !act.Applied || !res.Changed {
			t.Fatalf("expected applied ActionProjectStatus and Changed=true, got act=%+v ok=%v changed=%v", act, ok, res.Changed)
		}

		// Steady-state tick makes zero extra UpdateProjectStatus calls.
		res2, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatalf("steady Tick: %v", err)
		}
		if len(fl.projectStatusCalls) != 1 || res2.Changed {
			t.Fatalf("steady-state tick should not call UpdateProjectStatus again: calls=%v changed=%v", fl.projectStatusCalls, res2.Changed)
		}
	})

	t.Run("Planned -> In Progress on observed In Progress, In Review, or Done issue", func(t *testing.T) {
		for _, state := range []string{linear.StateInProgress, linear.StateInReview, linear.StateDone} {
			t.Run(state, func(t *testing.T) {
				issues := []linear.Issue{
					{ID: "i1", Identifier: "SHL-1", Title: "Active or done", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: state},
					// Keep one Backlog issue so Done case tests Planned->started rather than Planned->completed.
					{ID: "i2", Identifier: "SHL-2", Title: "Future", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateBacklog},
				}
				fl := newFakeLinear(linear.DefaultPolicy(), issues...)
				fl.graph.Project.State = string(linear.ProjectStatusPlanned)

				res, err := Tick(context.Background(), Env{Linear: fl, Workspace: "work"}, "abc123def456", TickOptions{})
				if err != nil {
					t.Fatalf("Tick: %v", err)
				}
				if len(fl.projectStatusCalls) != 1 || fl.projectStatusCalls[0] != linear.ProjectStatusStarted {
					t.Fatalf("projectStatusCalls = %v, want [started]", fl.projectStatusCalls)
				}
				if act, ok := findProjectStatusAction(res.Actions); !ok || !act.Applied || !res.Changed {
					t.Fatalf("expected applied ActionProjectStatus, got %+v", res.Actions)
				}
			})
		}
	})

	t.Run("In Progress -> Completed when all leaf issues are terminal with >= 1 Done", func(t *testing.T) {
		fl := newFakeLinear(
			linear.DefaultPolicy(),
			// Parent container remains open in Linear while all leaves are terminal.
			linear.Issue{ID: "i0", Identifier: "SHL-0", Title: "Parent container", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInProgress, HasSubIssues: true},
			linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Done leaf", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateDone, ParentKey: "SHL-0"},
			linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Canceled leaf", Kind: linear.KindResearch, Actor: linear.ActorAI, CanonicalState: linear.StateCanceled},
			linear.Issue{ID: "i3", Identifier: "SHL-3", Title: "Duplicate leaf", Kind: linear.KindResearch, Actor: linear.ActorAI, CanonicalState: linear.StateDuplicate},
		)
		fl.graph.Project.State = string(linear.ProjectStatusStarted)

		res, err := Tick(context.Background(), Env{Linear: fl, Workspace: "work"}, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatalf("Tick: %v", err)
		}
		if len(fl.projectStatusCalls) != 1 || fl.projectStatusCalls[0] != linear.ProjectStatusCompleted {
			t.Fatalf("projectStatusCalls = %v, want [completed]", fl.projectStatusCalls)
		}
		if fl.graph.Project.State != string(linear.ProjectStatusCompleted) || res.Frontier.Project.State != string(linear.ProjectStatusCompleted) {
			t.Fatalf("project state = %q / frontier %q, want completed", fl.graph.Project.State, res.Frontier.Project.State)
		}
		if act, ok := findProjectStatusAction(res.Actions); !ok || !act.Applied || !res.Changed {
			t.Fatalf("expected applied ActionProjectStatus, got %+v", res.Actions)
		}
	})

	t.Run("Backlog or open issues or zero Done prevent premature Completed", func(t *testing.T) {
		cases := []struct {
			name   string
			issues []linear.Issue
		}{
			{
				name: "Backlog issue remains",
				issues: []linear.Issue{
					{ID: "i1", Identifier: "SHL-1", Title: "Done", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateDone},
					{ID: "i2", Identifier: "SHL-2", Title: "Backlog", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateBacklog},
				},
			},
			{
				name: "Needs Input issue remains",
				issues: []linear.Issue{
					{ID: "i1", Identifier: "SHL-1", Title: "Done", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateDone},
					{ID: "i2", Identifier: "SHL-2", Title: "Decision", Kind: linear.KindDecision, Actor: linear.ActorHuman, CanonicalState: linear.StateNeedsInput},
				},
			},
			{
				name: "In Review issue remains",
				issues: []linear.Issue{
					{ID: "i1", Identifier: "SHL-1", Title: "Done", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateDone},
					{ID: "i2", Identifier: "SHL-2", Title: "Open PR", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview},
				},
			},
			{
				name: "all canceled with zero Done",
				issues: []linear.Issue{
					{ID: "i1", Identifier: "SHL-1", Title: "Dropped", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateCanceled},
					{ID: "i2", Identifier: "SHL-2", Title: "Dup", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateDuplicate},
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fl := newFakeLinear(linear.DefaultPolicy(), tc.issues...)
				fl.graph.Project.State = string(linear.ProjectStatusStarted)

				res, err := Tick(context.Background(), Env{Linear: fl, Workspace: "work"}, "abc123def456", TickOptions{})
				if err != nil {
					t.Fatalf("Tick: %v", err)
				}
				if len(fl.projectStatusCalls) != 0 {
					t.Fatalf("expected no UpdateProjectStatus call, got %v", fl.projectStatusCalls)
				}
				if _, ok := findProjectStatusAction(res.Actions); ok {
					t.Fatalf("unexpected ActionProjectStatus in %+v", res.Actions)
				}
			})
		}
	})

	t.Run("Completed -> In Progress reopen on new active work", func(t *testing.T) {
		t.Run("on dispatch", func(t *testing.T) {
			fl := newFakeLinear(
				linear.DefaultPolicy(),
				linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Old done", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateDone},
				linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "New ready", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
			)
			fl.graph.Project.State = string(linear.ProjectStatusCompleted)
			env := Env{
				Linear:      fl,
				Workspace:   "work",
				ResolveRepo: func(context.Context, string, string) (string, error) { return "/tmp/hexokit", nil },
				HasFab:      func(string) bool { return true },
				Enqueue:     func(context.Context, []autopilot.Entry, string) error { return nil },
			}
			res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
			if err != nil {
				t.Fatalf("Tick: %v", err)
			}
			if len(fl.projectStatusCalls) != 1 || fl.projectStatusCalls[0] != linear.ProjectStatusStarted {
				t.Fatalf("projectStatusCalls = %v, want [started]", fl.projectStatusCalls)
			}
			if act, ok := findProjectStatusAction(res.Actions); !ok || !act.Applied {
				t.Fatalf("expected applied ActionProjectStatus, got %+v", res.Actions)
			}
		})

		t.Run("on observed In Review", func(t *testing.T) {
			fl := newFakeLinear(
				linear.DefaultPolicy(),
				linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Old done", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateDone},
				linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Follow-up PR", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview},
			)
			fl.graph.Project.State = string(linear.ProjectStatusCompleted)
			res, err := Tick(context.Background(), Env{Linear: fl, Workspace: "work"}, "abc123def456", TickOptions{})
			if err != nil {
				t.Fatalf("Tick: %v", err)
			}
			if len(fl.projectStatusCalls) != 1 || fl.projectStatusCalls[0] != linear.ProjectStatusStarted {
				t.Fatalf("projectStatusCalls = %v, want [started]", fl.projectStatusCalls)
			}
			if act, ok := findProjectStatusAction(res.Actions); !ok || !act.Applied {
				t.Fatalf("expected applied ActionProjectStatus, got %+v", res.Actions)
			}
		})

		t.Run("does not reopen for Done + Backlog only", func(t *testing.T) {
			fl := newFakeLinear(
				linear.DefaultPolicy(),
				linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Old done", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateDone},
				linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Speculative backlog", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateBacklog},
			)
			fl.graph.Project.State = string(linear.ProjectStatusCompleted)
			res, err := Tick(context.Background(), Env{Linear: fl, Workspace: "work"}, "abc123def456", TickOptions{})
			if err != nil {
				t.Fatalf("Tick: %v", err)
			}
			if len(fl.projectStatusCalls) != 0 || res.Changed {
				t.Fatalf("should stay completed without active work: calls=%v changed=%v", fl.projectStatusCalls, res.Changed)
			}
		})
	})

	t.Run("Canceled and Paused human overrides are never overwritten", func(t *testing.T) {
		for _, status := range []linear.ProjectStatusType{linear.ProjectStatusCanceled, linear.ProjectStatusPaused} {
			t.Run(string(status), func(t *testing.T) {
				fl := newFakeLinear(
					linear.DefaultPolicy(),
					linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Done", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateDone},
					linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Ready", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
				)
				fl.graph.Project.State = string(status)
				env := Env{
					Linear:      fl,
					Workspace:   "work",
					ResolveRepo: func(context.Context, string, string) (string, error) { return "/tmp/hexokit", nil },
					HasFab:      func(string) bool { return true },
					Enqueue:     func(context.Context, []autopilot.Entry, string) error { return nil },
				}
				res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
				if err != nil {
					t.Fatalf("Tick: %v", err)
				}
				if len(fl.projectStatusCalls) != 0 {
					t.Fatalf("%s project was overwritten: calls=%v", status, fl.projectStatusCalls)
				}
				if fl.graph.Project.State != string(status) {
					t.Fatalf("project state = %q, want %q", fl.graph.Project.State, status)
				}
				if _, ok := findProjectStatusAction(res.Actions); ok {
					t.Fatalf("unexpected ActionProjectStatus for %s project: %+v", status, res.Actions)
				}
			})
		}
	})

	t.Run("dry-run reports planned ActionProjectStatus without mutating Linear", func(t *testing.T) {
		fl := newFakeLinear(
			linear.DefaultPolicy(),
			linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Ready", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
		)
		fl.graph.Project.State = string(linear.ProjectStatusBacklog)
		env := Env{
			Linear:      fl,
			Workspace:   "work",
			ResolveRepo: func(context.Context, string, string) (string, error) { return "/tmp/hexokit", nil },
			HasFab:      func(string) bool { return true },
		}

		res, err := Tick(context.Background(), env, "abc123def456", TickOptions{DryRun: true})
		if err != nil {
			t.Fatalf("Tick dry-run: %v", err)
		}
		if len(fl.projectStatusCalls) != 0 {
			t.Fatalf("dry-run must not call UpdateProjectStatus, got %v", fl.projectStatusCalls)
		}
		if fl.graph.Project.State != string(linear.ProjectStatusBacklog) {
			t.Fatalf("dry-run mutated project state to %q", fl.graph.Project.State)
		}
		act, ok := findProjectStatusAction(res.Actions)
		if !ok || act.Applied || !res.Changed || !strings.Contains(act.Detail, "backlog -> started") {
			t.Fatalf("expected planned dry-run ActionProjectStatus, got act=%+v ok=%v changed=%v", act, ok, res.Changed)
		}
	})

	t.Run("transient UpdateProjectStatus failure logs warning and does not fail tick", func(t *testing.T) {
		fl := newFakeLinear(
			linear.DefaultPolicy(),
			linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Done", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateDone},
		)
		fl.graph.Project.State = string(linear.ProjectStatusStarted)
		fl.projectStatusErr = errors.New("linear 502 bad gateway")

		res, err := Tick(context.Background(), Env{Linear: fl, Workspace: "work"}, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatalf("Tick must not fail on transient project status error: %v", err)
		}
		if len(fl.projectStatusCalls) != 1 || fl.projectStatusCalls[0] != linear.ProjectStatusCompleted {
			t.Fatalf("projectStatusCalls = %v, want [completed]", fl.projectStatusCalls)
		}
		if fl.graph.Project.State != string(linear.ProjectStatusStarted) {
			t.Fatalf("project state mutated despite error: %q", fl.graph.Project.State)
		}
		if _, ok := findProjectStatusAction(res.Actions); ok {
			t.Fatalf("must not record ActionProjectStatus on failed update: %+v", res.Actions)
		}
		if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "project status started -> completed") {
			t.Fatalf("expected project status warning, got %+v", res.Warnings)
		}
	})
}

func TestTick_BaseBranchDispatchAndPRSafetyGuard(t *testing.T) {
	t.Run("dispatch sets entry.Base for build issues and omits for non-build", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{
				Authority:   linear.AuthorityDeliver,
				MergeMode:   linear.MergeModeIntegrationBranch,
				ReviewCap:   3,
				DefaultRepo: "hexokit",
				BaseBranch:  "feat/unified-op",
			},
			linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Build A", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
			linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Research B", Kind: linear.KindResearch, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
		)
		var enqueued []autopilot.Entry
		env := Env{
			Linear:      fl,
			ResolveRepo: func(_ context.Context, _, _ string) (string, error) { return "/src/hexokit", nil },
			HasFab:      func(string) bool { return true },
			Enqueue: func(_ context.Context, entries []autopilot.Entry, _ string) error {
				enqueued = append(enqueued, entries...)
				return nil
			},
		}
		if _, err := Tick(context.Background(), env, "abc", TickOptions{}); err != nil {
			t.Fatal(err)
		}
		if len(enqueued) != 2 {
			t.Fatalf("enqueued = %d, want 2", len(enqueued))
		}
		if enqueued[0].Base != "feat/unified-op" || enqueued[0].AutoMerge == nil || !*enqueued[0].AutoMerge {
			t.Fatalf("build entry = %+v, want Base=feat/unified-op AutoMerge=true", enqueued[0])
		}
		if enqueued[1].Base != "" || enqueued[1].AutoMerge == nil || *enqueued[1].AutoMerge {
			t.Fatalf("research entry = %+v, want Base='' AutoMerge=false", enqueued[1])
		}
	})

	t.Run("stacked-prs omits entry.Base when needs_code_from present, keeps on root and diamond fallback", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{
				Authority:   linear.AuthorityBuild,
				MergeMode:   linear.MergeModeStackedPRs,
				ReviewCap:   5,
				DefaultRepo: "hexokit",
				BaseBranch:  "feat/unified-op",
			},
			linear.Issue{ID: "i1", Identifier: "SHL-1", Title: "Pred A", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateInReview},
			linear.Issue{ID: "i2", Identifier: "SHL-2", Title: "Pred B", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateInReview},
			linear.Issue{ID: "i3", Identifier: "SHL-3", Title: "Root build", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
			linear.Issue{ID: "i4", Identifier: "SHL-4", Title: "Stacked child", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady, BlockedBy: []string{"SHL-1"}},
			linear.Issue{ID: "i5", Identifier: "SHL-5", Title: "Diamond child", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady, BlockedBy: []string{"SHL-1", "SHL-2"}},
		)
		var enqueued []autopilot.Entry
		env := Env{
			Linear:      fl,
			ResolveRepo: func(_ context.Context, _, _ string) (string, error) { return "/src/hexokit", nil },
			HasFab:      func(string) bool { return true },
			QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
				return []autopilot.QueueSnapshotItem{
					{ID: "plan:default:SHL-1", Branch: "feat-shl-1"},
					{ID: "plan:default:SHL-2", Branch: "feat-shl-2"},
				}, nil
			},
			Enqueue: func(_ context.Context, entries []autopilot.Entry, _ string) error {
				enqueued = append(enqueued, entries...)
				return nil
			},
		}
		if _, err := Tick(context.Background(), env, "abc", TickOptions{MaxWorkers: 10}); err != nil {
			t.Fatal(err)
		}
		byID := map[string]autopilot.Entry{}
		for _, e := range enqueued {
			byID[e.ID] = e
		}
		if e := byID["plan:default:SHL-3"]; e.Base != "feat/unified-op" || e.StackStrategy != autopilot.StackStrategyStacked {
			t.Fatalf("root build = %+v, want Base=feat/unified-op StackStrategy=stacked", e)
		}
		if e := byID["plan:default:SHL-4"]; e.Base != "" || e.StackStrategy != autopilot.StackStrategyStacked || len(e.NeedsCodeFrom) != 1 {
			t.Fatalf("stacked child = %+v, want Base='' StackStrategy=stacked NeedsCodeFrom=[feat-shl-1]", e)
		}
		if e := byID["plan:default:SHL-5"]; e.Base != "feat/unified-op" || e.StackStrategy != autopilot.StackStrategyCherryPick || len(e.NeedsCodeFrom) != 2 {
			t.Fatalf("diamond child = %+v, want Base=feat/unified-op StackStrategy=cherry-pick", e)
		}
	})

	t.Run("wrong-base open PR blocks auto-merge and escalates to Needs Input", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{
				Authority:  linear.AuthorityDeliver,
				MergeMode:  linear.MergeModeMergeAuto,
				ReviewCap:  3,
				BaseBranch: "feat/unified-op",
			},
			linear.Issue{ID: "i1", Identifier: "SHL-10", Title: "Wrong base PR", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview},
		)
		prp := &fakePRProbe{prs: map[string]PRInfo{
			"SHL-10": {
				Number:      88,
				URL:         "https://github.com/org/repo/pull/88",
				Title:       "feat: work (SHL-10)",
				State:       PROpen,
				BaseRefName: "main",
				ChecksGreen: true,
				IsDraft:     false,
			},
		}}
		res, err := Tick(context.Background(), Env{Linear: fl, PR: prp}, "abc", TickOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(prp.merged) != 0 {
			t.Fatalf("wrong-base PR was auto-merged: %v", prp.merged)
		}
		if fl.graph.Issues[0].CanonicalState != linear.StateNeedsInput {
			t.Fatalf("state = %s, want Needs Input", fl.graph.Issues[0].CanonicalState)
		}
		if len(res.Actions) == 0 || res.Actions[0].Kind != ActionEscalate || !strings.Contains(res.Actions[0].Detail, "PR #88 targets main, expected base_branch feat/unified-op") {
			t.Fatalf("actions = %+v, want leading ActionEscalate naming actual vs expected base", res.Actions)
		}
		if len(fl.comments["i1"]) != 1 ||
			!strings.Contains(fl.comments["i1"][0], "PR #88") ||
			!strings.Contains(fl.comments["i1"][0], "main") ||
			!strings.Contains(fl.comments["i1"][0], "feat/unified-op") {
			t.Fatalf("unexpected escalation comments: %v", fl.comments["i1"])
		}
	})

	t.Run("matching-base open PR auto-merges under deliver + merge-auto and deliver + integration-branch", func(t *testing.T) {
		for _, mode := range []string{linear.MergeModeMergeAuto, linear.MergeModeIntegrationBranch} {
			t.Run(mode, func(t *testing.T) {
				fl := newFakeLinear(
					linear.ProjectPolicy{
						Authority:  linear.AuthorityDeliver,
						MergeMode:  mode,
						ReviewCap:  3,
						BaseBranch: "feat/unified-op",
					},
					linear.Issue{ID: "i1", Identifier: "SHL-11", Title: "Matching base PR", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview},
				)
				prp := &fakePRProbe{prs: map[string]PRInfo{
					"SHL-11": {
						Number:      91,
						URL:         "https://github.com/org/repo/pull/91",
						Title:       "feat: work (SHL-11)",
						State:       PROpen,
						BaseRefName: "feat/unified-op",
						ChecksGreen: true,
						IsDraft:     false,
					},
				}}
				res, err := Tick(context.Background(), Env{Linear: fl, PR: prp}, "abc", TickOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if len(prp.merged) != 1 || prp.merged[0] != 91 {
					t.Fatalf("merged = %v, want [91]", prp.merged)
				}
				if fl.graph.Issues[0].CanonicalState != linear.StateDone {
					t.Fatalf("state = %s, want Done", fl.graph.Issues[0].CanonicalState)
				}
				var sawAutoMerge bool
				for _, a := range res.Actions {
					if a.Kind == ActionAutoMerge {
						sawAutoMerge = true
					}
				}
				if !sawAutoMerge {
					t.Fatalf("expected ActionAutoMerge in %+v", res.Actions)
				}
			})
		}
	})

	t.Run("integration-branch without base_branch never auto-merges into default branch", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{
				Authority:  linear.AuthorityDeliver,
				MergeMode:  linear.MergeModeIntegrationBranch,
				ReviewCap:  3,
				BaseBranch: "",
			},
			linear.Issue{ID: "i1", Identifier: "SHL-12", Title: "Open PR", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInProgress},
			linear.Issue{ID: "i2", Identifier: "SHL-13", Title: "Ready build", Kind: linear.KindBuild, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: linear.StateReady},
		)
		prp := &fakePRProbe{prs: map[string]PRInfo{
			"SHL-12": {
				Number:      92,
				URL:         "https://github.com/org/repo/pull/92",
				Title:       "feat: work (SHL-12)",
				State:       PROpen,
				BaseRefName: "main",
				ChecksGreen: true,
				IsDraft:     false,
			},
		}}
		var enqueued []autopilot.Entry
		env := Env{
			Linear:      fl,
			PR:          prp,
			ResolveRepo: func(_ context.Context, _, _ string) (string, error) { return "/src/hexokit", nil },
			HasFab:      func(string) bool { return true },
			Enqueue: func(_ context.Context, entries []autopilot.Entry, _ string) error {
				enqueued = append(enqueued, entries...)
				return nil
			},
		}
		if _, err := Tick(context.Background(), env, "abc", TickOptions{}); err != nil {
			t.Fatal(err)
		}
		if len(prp.merged) != 0 {
			t.Fatalf("integration-branch without base_branch auto-merged: %v", prp.merged)
		}
		if fl.graph.Issues[0].CanonicalState != linear.StateInReview {
			t.Fatalf("SHL-12 state = %s, want In Review", fl.graph.Issues[0].CanonicalState)
		}
		if len(enqueued) != 1 || enqueued[0].AutoMerge == nil || *enqueued[0].AutoMerge {
			t.Fatalf("SHL-13 entry = %+v, want AutoMerge=false", enqueued)
		}
	})

	t.Run("policy base_branch set with empty PR BaseRefName refuses auto-merge fail-closed", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{
				Authority:  linear.AuthorityDeliver,
				MergeMode:  linear.MergeModeMergeAuto,
				ReviewCap:  3,
				BaseBranch: "feat/unified-op",
			},
			linear.Issue{ID: "i1", Identifier: "SHL-14", Title: "Missing baseRef", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview},
		)
		prp := &fakePRProbe{prs: map[string]PRInfo{
			"SHL-14": {
				Number:      93,
				URL:         "https://github.com/org/repo/pull/93",
				Title:       "feat: work (SHL-14)",
				State:       PROpen,
				BaseRefName: "",
				ChecksGreen: true,
				IsDraft:     false,
			},
		}}
		if _, err := Tick(context.Background(), Env{Linear: fl, PR: prp}, "abc", TickOptions{}); err != nil {
			t.Fatal(err)
		}
		if len(prp.merged) != 0 {
			t.Fatalf("empty BaseRefName should not auto-merge when base_branch is set: %v", prp.merged)
		}
		if fl.graph.Issues[0].CanonicalState != linear.StateInReview {
			t.Fatalf("state = %s, want In Review (no false escalation)", fl.graph.Issues[0].CanonicalState)
		}
	})
}

func TestTick_AutoReadyCompletedDraftPR(t *testing.T) {
	resultComment := &linear.ResultRecord{Body: "## Result\n\nShipped PR #1553 cleanly.", Hash: "abc123"}

	t.Run("completed green draft PR un-drafts and auto-merges under deliver + merge-auto and integration-branch", func(t *testing.T) {
		for _, mode := range []string{linear.MergeModeMergeAuto, linear.MergeModeIntegrationBranch} {
			t.Run(mode, func(t *testing.T) {
				fl := newFakeLinear(
					linear.ProjectPolicy{
						Authority:  linear.AuthorityDeliver,
						MergeMode:  mode,
						ReviewCap:  3,
						BaseBranch: "grid",
					},
					linear.Issue{
						ID: "i1", Identifier: "SHL-98", Title: "Completed draft PR",
						Kind: linear.KindBuild, Actor: linear.ActorAI,
						CanonicalState: linear.StateInReview, Result: resultComment,
					},
				)
				prp := &fakePRProbe{prs: map[string]PRInfo{
					"SHL-98": {
						Number: 1553, URL: "https://github.com/shllai/hexokit/pull/1553",
						Title: "fix: SHL-98", State: PROpen,
						HeadRef: "261227-ccfm-grid", BaseRefName: "grid",
						IsDraft: true, ChecksGreen: true,
					},
				}}
				env := Env{
					Linear:    fl,
					Workspace: "ws",
					PR:        prp,
					QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
						return []autopilot.QueueSnapshotItem{{
							ID: AutopilotItemID("ws", "SHL-98"), Pane: "%1",
							Runner: autopilot.RunnerFab, Stage: "ship", Done: false,
						}}, nil
					},
					LivePanes: func(context.Context) (map[string]operator.PaneInfo, error) {
						return map[string]operator.PaneInfo{
							"%1": {PaneID: "%1", Stage: "ship", DisplayState: "done", AgentState: "idle"},
						}, nil
					},
				}

				res, err := Tick(context.Background(), env, "abc", TickOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if len(prp.readied) != 1 || prp.readied[0] != 1553 {
					t.Fatalf("readied = %v, want [1553]", prp.readied)
				}
				if len(prp.merged) != 1 || prp.merged[0] != 1553 {
					t.Fatalf("merged = %v, want [1553]", prp.merged)
				}
				if fl.graph.Issues[0].CanonicalState != linear.StateDone {
					t.Fatalf("state = %s, want Done", fl.graph.Issues[0].CanonicalState)
				}
				var sawAutoMerge bool
				for _, a := range res.Actions {
					if a.Kind == ActionAutoMerge && strings.Contains(a.Detail, "readied and auto-merged") {
						sawAutoMerge = true
					}
				}
				if !sawAutoMerge {
					t.Fatalf("expected readied ActionAutoMerge in %+v", res.Actions)
				}
			})
		}
	})

	t.Run("completed green draft PR with closed pane after ship un-drafts and auto-merges", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
			linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, Result: resultComment},
		)
		prp := &fakePRProbe{prs: map[string]PRInfo{
			"SHL-98": {Number: 1553, URL: "https://github.com/shllai/hexokit/pull/1553", State: PROpen, BaseRefName: "grid", IsDraft: true, ChecksGreen: true},
		}}
		env := Env{
			Linear: fl, Workspace: "ws", PR: prp,
			QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
				return []autopilot.QueueSnapshotItem{{ID: AutopilotItemID("ws", "SHL-98"), Pane: "%1", Runner: autopilot.RunnerFab, Stage: "ship"}}, nil
			},
			LivePanes: func(context.Context) (map[string]operator.PaneInfo, error) {
				return map[string]operator.PaneInfo{}, nil
			},
		}
		if _, err := Tick(context.Background(), env, "abc", TickOptions{}); err != nil {
			t.Fatal(err)
		}
		if len(prp.readied) != 1 || len(prp.merged) != 1 || fl.graph.Issues[0].CanonicalState != linear.StateDone {
			t.Fatalf("readied=%v merged=%v state=%s", prp.readied, prp.merged, fl.graph.Issues[0].CanonicalState)
		}
	})

	t.Run("dry-run reports would ready and auto-merge without calling ReadyPR or MergePR", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
			linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, Result: resultComment},
		)
		prp := &fakePRProbe{prs: map[string]PRInfo{
			"SHL-98": {Number: 1553, URL: "https://github.com/shllai/hexokit/pull/1553", State: PROpen, BaseRefName: "grid", IsDraft: true, ChecksGreen: true},
		}}
		res, err := Tick(context.Background(), Env{Linear: fl, PR: prp}, "abc", TickOptions{DryRun: true})
		if err != nil {
			t.Fatal(err)
		}
		if len(prp.readied) != 0 || len(prp.merged) != 0 {
			t.Fatalf("dry-run mutated PR: readied=%v merged=%v", prp.readied, prp.merged)
		}
		if !res.Changed || len(res.Actions) == 0 || res.Actions[0].Kind != ActionAutoMerge || res.Actions[0].Applied {
			t.Fatalf("unexpected dry-run result: %+v", res)
		}
	})

	t.Run("ReadyPR error logs warning and skips MergePR", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
			linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, Result: resultComment},
		)
		prp := &fakePRProbe{
			prs: map[string]PRInfo{
				"SHL-98": {Number: 1553, URL: "https://github.com/shllai/hexokit/pull/1553", State: PROpen, BaseRefName: "grid", IsDraft: true, ChecksGreen: true},
			},
			readyErr: errors.New("gh pr ready: HTTP 500"),
		}
		res, err := Tick(context.Background(), Env{Linear: fl, PR: prp}, "abc", TickOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(prp.readied) != 1 || len(prp.merged) != 0 {
			t.Fatalf("readied=%v merged=%v, want [1553] and []", prp.readied, prp.merged)
		}
		if fl.graph.Issues[0].CanonicalState != linear.StateInReview {
			t.Fatalf("state = %s, want In Review", fl.graph.Issues[0].CanonicalState)
		}
		if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "auto-ready PR #1553") {
			t.Fatalf("warnings = %v, want auto-ready warning", res.Warnings)
		}
	})

	t.Run("never un-drafts in-flight fab apply/review/hydrate/ship:active draft PRs", func(t *testing.T) {
		for _, tc := range []struct {
			stage   string
			display string
		}{
			{"apply", "done"},
			{"review", "active"},
			{"hydrate", "done"},
			{"ship", "active"},
		} {
			t.Run(tc.stage+":"+tc.display, func(t *testing.T) {
				fl := newFakeLinear(
					linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
					linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInProgress, Result: resultComment},
				)
				prp := &fakePRProbe{prs: map[string]PRInfo{
					"SHL-98": {Number: 1553, URL: "https://github.com/shllai/hexokit/pull/1553", State: PROpen, BaseRefName: "grid", IsDraft: true, ChecksGreen: true},
				}}
				env := Env{
					Linear: fl, Workspace: "ws", PR: prp,
					QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
						return []autopilot.QueueSnapshotItem{{ID: AutopilotItemID("ws", "SHL-98"), Pane: "%1", Runner: autopilot.RunnerFab, Stage: tc.stage}}, nil
					},
					LivePanes: func(context.Context) (map[string]operator.PaneInfo, error) {
						return map[string]operator.PaneInfo{"%1": {PaneID: "%1", Stage: tc.stage, DisplayState: tc.display, AgentState: "working"}}, nil
					},
				}
				if _, err := Tick(context.Background(), env, "abc", TickOptions{}); err != nil {
					t.Fatal(err)
				}
				if len(prp.readied) != 0 || len(prp.merged) != 0 {
					t.Fatalf("in-flight %s:%s draft PR was mutated: readied=%v merged=%v", tc.stage, tc.display, prp.readied, prp.merged)
				}
			})
		}
	})

	t.Run("never un-drafts missing Result, wrong base, empty base, red checks, build authority, LivePanes error, or working plain pane", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			pol       linear.ProjectPolicy
			iss       linear.Issue
			pr        PRInfo
			ap        []autopilot.QueueSnapshotItem
			panes     map[string]operator.PaneInfo
			panesErr  error
			wantState string
		}{
			{
				name:      "missing Result even at ship:done",
				pol:       linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
				iss:       linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, Result: nil},
				pr:        PRInfo{Number: 1553, State: PROpen, BaseRefName: "grid", IsDraft: true, ChecksGreen: true},
				ap:        []autopilot.QueueSnapshotItem{{ID: AutopilotItemID("ws", "SHL-98"), Pane: "%1", Stage: "ship"}},
				panes:     map[string]operator.PaneInfo{"%1": {PaneID: "%1", Stage: "ship", DisplayState: "done", AgentState: "idle"}},
				wantState: linear.StateInReview,
			},
			{
				name:      "wrong base_branch escalates without ReadyPR or MergePR",
				pol:       linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
				iss:       linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, Result: resultComment},
				pr:        PRInfo{Number: 1553, URL: "https://github.com/shllai/hexokit/pull/1553", State: PROpen, BaseRefName: "main", IsDraft: true, ChecksGreen: true},
				wantState: linear.StateNeedsInput,
			},
			{
				name:      "empty BaseRefName with policy base_branch fails closed",
				pol:       linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
				iss:       linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, Result: resultComment},
				pr:        PRInfo{Number: 1553, State: PROpen, BaseRefName: "", IsDraft: true, ChecksGreen: true},
				wantState: linear.StateInReview,
			},
			{
				name:      "red/pending checks",
				pol:       linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
				iss:       linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, Result: resultComment},
				pr:        PRInfo{Number: 1553, State: PROpen, BaseRefName: "grid", IsDraft: true, ChecksGreen: false},
				wantState: linear.StateInReview,
			},
			{
				name:      "authority=build",
				pol:       linear.ProjectPolicy{Authority: linear.AuthorityBuild, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
				iss:       linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, Result: resultComment},
				pr:        PRInfo{Number: 1553, State: PROpen, BaseRefName: "grid", IsDraft: true, ChecksGreen: true},
				wantState: linear.StateInReview,
			},
			{
				name:      "LivePanes error fails closed for unfinished live attempt",
				pol:       linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
				iss:       linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, Result: resultComment},
				pr:        PRInfo{Number: 1553, State: PROpen, BaseRefName: "grid", IsDraft: true, ChecksGreen: true},
				ap:        []autopilot.QueueSnapshotItem{{ID: AutopilotItemID("ws", "SHL-98"), Pane: "%1", Runner: autopilot.RunnerFab}},
				panesErr:  errors.New("tmux unavailable"),
				wantState: linear.StateInReview,
			},
			{
				name:      "working plain pane",
				pol:       linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
				iss:       linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, Result: resultComment},
				pr:        PRInfo{Number: 1553, State: PROpen, BaseRefName: "grid", IsDraft: true, ChecksGreen: true},
				ap:        []autopilot.QueueSnapshotItem{{ID: AutopilotItemID("ws", "SHL-98"), Pane: "%1", Runner: autopilot.RunnerPlain}},
				panes:     map[string]operator.PaneInfo{"%1": {PaneID: "%1", AgentState: "working"}},
				wantState: linear.StateInReview,
			},
			{
				name:      "crashed pre-ship fab attempt with gone pane",
				pol:       linear.ProjectPolicy{Authority: linear.AuthorityDeliver, MergeMode: linear.MergeModeMergeAuto, BaseBranch: "grid"},
				iss:       linear.Issue{ID: "i1", Identifier: "SHL-98", Kind: linear.KindBuild, Actor: linear.ActorAI, CanonicalState: linear.StateInReview, Result: resultComment},
				pr:        PRInfo{Number: 1553, State: PROpen, BaseRefName: "grid", IsDraft: true, ChecksGreen: true},
				ap:        []autopilot.QueueSnapshotItem{{ID: AutopilotItemID("ws", "SHL-98"), Pane: "%1", Runner: autopilot.RunnerFab, Stage: "apply"}},
				panes:     map[string]operator.PaneInfo{},
				wantState: linear.StateInReview,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				fl := newFakeLinear(tc.pol, tc.iss)
				prp := &fakePRProbe{prs: map[string]PRInfo{"SHL-98": tc.pr}}
				env := Env{Linear: fl, Workspace: "ws", PR: prp}
				if tc.ap != nil {
					ap := tc.ap
					env.QueueSnapshot = func(context.Context) ([]autopilot.QueueSnapshotItem, error) { return ap, nil }
				}
				if tc.panes != nil || tc.panesErr != nil {
					panes, pErr := tc.panes, tc.panesErr
					env.LivePanes = func(context.Context) (map[string]operator.PaneInfo, error) { return panes, pErr }
				}
				if _, err := Tick(context.Background(), env, "abc", TickOptions{}); err != nil {
					t.Fatal(err)
				}
				if len(prp.readied) != 0 || len(prp.merged) != 0 {
					t.Fatalf("%s: unexpectedly mutated PR: readied=%v merged=%v", tc.name, prp.readied, prp.merged)
				}
				if fl.graph.Issues[0].CanonicalState != tc.wantState {
					t.Fatalf("%s: state = %s, want %s", tc.name, fl.graph.Issues[0].CanonicalState, tc.wantState)
				}
			})
		}
	})
}

func TestTick_IntegrationBranchDispatchesThroughRealAutopilotEnqueue(t *testing.T) {
	// Verify merge_mode: integration-branch with base_branch passes
	// autopilot.ResolveMode and real autopilot.Enqueue without "invalid --mode".
	pol := linear.ProjectPolicy{
		Authority:   linear.AuthorityDeliver,
		MergeMode:   linear.MergeModeIntegrationBranch,
		ReviewCap:   3,
		DefaultRepo: "repo",
		BaseBranch:  "feat/integration",
	}
	fl := newFakeLinear(pol, linear.Issue{
		ID:             "i1",
		Identifier:     "SHL-77",
		Title:          "Implement feature on integration branch",
		Kind:           linear.KindBuild,
		Actor:          linear.ActorAI,
		CanonicalState: linear.StateReady,
	})

	// Build a minimal real git repo with origin/feat/integration so
	// autopilot.Enqueue validates repo + base branch for real.
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	repo := filepath.Join(root, "repo")
	git := func(dir string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git(root, "init", "--bare", "-b", "main", origin)
	git(root, "init", "-b", "main", repo)
	git(repo, "remote", "add", "origin", origin)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(repo, "add", "README.md")
	git(repo, "commit", "-m", "init")
	git(repo, "push", "-u", "origin", "main")
	git(repo, "push", "origin", "main:feat/integration")

	statePath := filepath.Join(root, "state.yaml")
	apEnv := autopilot.Env{
		Server:    "ws",
		StatePath: statePath,
		Run:       autopilot.ExecRunner{},
		DryRun:    true, // Validate full ResolveMode + buildAttempts + base check without spawning tmux.
	}

	var gotMode string
	env := Env{
		Linear:      fl,
		Workspace:   "ws",
		ResolveRepo: func(context.Context, string, string) (string, error) { return repo, nil },
		HasFab:      func(string) bool { return false },
		Enqueue: func(ctx context.Context, entries []autopilot.Entry, mode string) error {
			gotMode = mode
			_, err := autopilot.Enqueue(ctx, apEnv, entries, autopilot.QueueOptions{Mode: mode, ModeSet: mode != ""}, "")
			return err
		},
	}

	res, err := Tick(context.Background(), env, "abc", TickOptions{})
	if err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(res.Warnings) > 0 {
		t.Fatalf("unexpected warnings: %v", res.Warnings)
	}
	if gotMode != linear.MergeModeIntegrationBranch {
		t.Fatalf("Enqueue mode = %q, want %q", gotMode, linear.MergeModeIntegrationBranch)
	}
	if fl.graph.Issues[0].CanonicalState != linear.StateInProgress {
		t.Fatalf("issue state = %s, want In Progress", fl.graph.Issues[0].CanonicalState)
	}
}
