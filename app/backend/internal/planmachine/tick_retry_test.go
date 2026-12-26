package planmachine

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"hexokit/internal/autopilot"
	"hexokit/internal/linear"
	"hexokit/internal/operator"
)

func retryEnv(fl *fakeLinear, queue *[]autopilot.QueueSnapshotItem, entries *[]autopilot.Entry) Env {
	return Env{
		Linear:    fl,
		Workspace: "p2p",
		ResolveRepo: func(context.Context, string, string) (string, error) {
			return "/repo", nil
		},
		QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
			return *queue, nil
		},
		Enqueue: func(_ context.Context, es []autopilot.Entry, _ string) error {
			*entries = append(*entries, es...)
			return nil
		},
		CheckDead: func(context.Context, string) error { return nil },
		DropDead: func(context.Context, string) (autopilot.Leftover, error) {
			*queue = nil
			return autopilot.Leftover{Worktree: "/repo.worktrees/plan-shl-1", Branch: "plan-shl-1"}, nil
		},
		LivePanes: func(context.Context) (map[string]operator.PaneInfo, error) {
			return map[string]operator.PaneInfo{}, nil
		},
	}
}

func TestTickRetriesADeadAttempt(t *testing.T) {
	tests := []struct {
		name       string
		edit       func(env *Env)
		dryRun     bool
		dropped    bool
		dispatched bool
		state      string
		warning    string
		writes     int
	}{
		{name: "dead pane", dropped: true, dispatched: true, state: linear.StateInProgress, writes: 1},
		{
			name: "live pane is repaired, not replaced",
			edit: func(env *Env) {
				env.LivePanes = func(context.Context) (map[string]operator.PaneInfo, error) {
					return map[string]operator.PaneInfo{"%1": {}}, nil
				}
			},
			state: linear.StateInProgress, writes: 1,
		},
		{
			name: "busy queue",
			edit: func(env *Env) {
				env.CheckDead = func(context.Context, string) error { return autopilot.ErrQueueBusy }
			},
			state: linear.StateReady, warning: "busy",
		},
		{
			name: "unreadable panes",
			edit: func(env *Env) {
				env.LivePanes = func(context.Context) (map[string]operator.PaneInfo, error) {
					return nil, errors.New("tmux hung")
				}
			},
			state: linear.StateReady, warning: "unreadable",
		},
		{
			name: "drop refused after the check",
			edit: func(env *Env) {
				env.DropDead = func(context.Context, string) (autopilot.Leftover, error) {
					return autopilot.Leftover{}, errors.New("queue busy")
				}
			},
			state: linear.StateReady, warning: "queue busy", writes: 0,
		},
		{name: "dry run", dryRun: true, state: linear.StateReady},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fl := newFakeLinear(linear.DefaultPolicy(), planIssue("SHL-1", linear.KindBuild, linear.StateReady))
			queue := []autopilot.QueueSnapshotItem{{ID: "plan:p2p:SHL-1", Pane: "%1", EscalatedKeys: []string{"pane died"}}}
			var entries []autopilot.Entry
			env := retryEnv(fl, &queue, &entries)
			if tc.edit != nil {
				tc.edit(&env)
			}

			res, err := Tick(context.Background(), env, "abc123def456", TickOptions{DryRun: tc.dryRun})
			if err != nil {
				t.Fatal(err)
			}
			if dropped := len(queue) == 0; dropped != tc.dropped {
				t.Fatalf("dropped = %v, want %v", dropped, tc.dropped)
			}
			if dispatched := len(entries) == 1; dispatched != tc.dispatched {
				t.Fatalf("entries = %+v, want dispatched %v", entries, tc.dispatched)
			}
			if tc.dispatched && (entries[0].ID != "plan:p2p:SHL-1" || entries[0].Leftover.Worktree != "/repo.worktrees/plan-shl-1") {
				t.Fatalf("entry = %+v", entries[0])
			}
			if got := fl.graph.Issues[0].CanonicalState; got != tc.state {
				t.Fatalf("state = %s, want %s", got, tc.state)
			}
			if fl.stateCalls != tc.writes {
				t.Fatalf("state writes = %d, want %d", fl.stateCalls, tc.writes)
			}
			if warnings := strings.Join(res.Warnings, "\n"); tc.warning != "" && !strings.Contains(warnings, tc.warning) {
				t.Fatalf("warnings = %q, want %q", warnings, tc.warning)
			}
			if tc.dryRun && (len(res.Actions) != 1 || res.Actions[0].Kind != ActionDispatch || res.Actions[0].Applied) {
				t.Fatalf("actions = %+v", res.Actions)
			}
		})
	}
}

// ctxLinear fails a state change on a cancelled context, as the HTTP client does.
type ctxLinear struct{ *fakeLinear }

func (c ctxLinear) UpdateIssueState(ctx context.Context, issueID, stateID string) (linear.Issue, error) {
	if err := ctx.Err(); err != nil {
		return linear.Issue{}, err
	}
	return c.fakeLinear.UpdateIssueState(ctx, issueID, stateID)
}

func TestTickReleasesTheClaimWhenCancelled(t *testing.T) {
	fl := newFakeLinear(linear.DefaultPolicy(), planIssue("SHL-1", linear.KindBuild, linear.StateReady))
	var queue []autopilot.QueueSnapshotItem
	var entries []autopilot.Entry
	env := retryEnv(fl, &queue, &entries)
	env.Linear = ctxLinear{fl}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env.Enqueue = func(context.Context, []autopilot.Entry, string) error {
		cancel()
		return context.Canceled
	}

	if _, err := Tick(ctx, env, "abc123def456", TickOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := fl.graph.Issues[0].CanonicalState; got != linear.StateReady {
		t.Fatalf("state = %s, want Ready", got)
	}
}

func TestTickNamesTheWorktreeWhenTheRetryCannotBeQueued(t *testing.T) {
	fl := newFakeLinear(linear.DefaultPolicy(), planIssue("SHL-1", linear.KindBuild, linear.StateReady))
	queue := []autopilot.QueueSnapshotItem{{ID: "plan:p2p:SHL-1", Pane: "%1", EscalatedKeys: []string{"pane died"}}}
	var entries []autopilot.Entry
	env := retryEnv(fl, &queue, &entries)
	env.Enqueue = func(context.Context, []autopilot.Entry, string) error { return errors.New("disk full") }

	res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if warnings := strings.Join(res.Warnings, "\n"); !strings.Contains(warnings, "/repo.worktrees/plan-shl-1") {
		t.Fatalf("warnings = %q", warnings)
	}
	if got := fl.graph.Issues[0].CanonicalState; got != linear.StateReady {
		t.Fatalf("state = %s, want Ready", got)
	}
}

// A retry held by capacity keeps the dead attempt, which holds the only record
// of its worktree.
func TestTickKeepsTheAttemptWhileCapacityIsFull(t *testing.T) {
	fl := newFakeLinear(linear.DefaultPolicy(),
		planIssue("SHL-1", linear.KindBuild, linear.StateReady),
		planIssue("SHL-2", linear.KindBuild, linear.StateInProgress))
	queue := []autopilot.QueueSnapshotItem{
		{ID: "plan:p2p:SHL-1", Pane: "%1", EscalatedKeys: []string{"pane died"}},
		{ID: "plan:p2p:SHL-2", Pane: "%2"},
	}
	var entries []autopilot.Entry
	env := retryEnv(fl, &queue, &entries)

	res, err := Tick(context.Background(), env, "abc123def456", TickOptions{MaxWorkers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(queue) != 2 || len(entries) != 0 || len(res.WaitingCapacity) != 1 {
		t.Fatalf("queue = %+v entries = %+v waiting = %v", queue, entries, res.WaitingCapacity)
	}
}

type noPanes struct{}

func (noPanes) Snapshot(context.Context) (map[string]operator.PaneInfo, error) {
	return map[string]operator.PaneInfo{}, nil
}
func (noPanes) PID(context.Context, string) (int, error) { return 0, errors.New("no pane") }

// A daemon killed while a tab opens leaves an item no retry can replace. The
// human hears it once, and removing the item makes the next retry work.
func TestTickReturnsAStuckRetryToTheHuman(t *testing.T) {
	ctx := context.Background()
	statePath := filepath.Join(t.TempDir(), "state.yaml")
	if err := operator.Mutate(statePath, func(st *operator.State) error {
		st.Attempts = append(st.Attempts, operator.Attempt{
			ID:        "plan:p2p:SHL-1",
			Workspace: "p2p",
			IssueKey:  "SHL-1",
			Repo:      "/repo",
			Task:      "do it",
			Spawning:  "2026-12-26T00:00:00Z",
			Escalated: map[string]interface{}{"spawn interrupted": "2026-12-26T00:01:00Z"},
			AddedAt:   "2026-12-26T00:00:00Z",
			UpdatedAt: "2026-12-26T00:00:00Z",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	apEnv := autopilot.Env{Server: "p2p", StatePath: statePath, Panes: noPanes{}}
	fl := newFakeLinear(linear.DefaultPolicy(), planIssue("SHL-1", linear.KindBuild, linear.StateReady))
	var queue []autopilot.QueueSnapshotItem
	var entries []autopilot.Entry
	env := retryEnv(fl, &queue, &entries)
	env.QueueSnapshot = func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
		return autopilot.SnapshotQueue(statePath, "p2p")
	}
	env.CheckDead = func(ctx context.Context, id string) error { return autopilot.CheckDead(ctx, apEnv, id) }
	env.DropDead = func(ctx context.Context, id string) (autopilot.Leftover, error) {
		return autopilot.RemoveDead(ctx, apEnv, id)
	}
	tick := func() TickResult {
		t.Helper()
		res, err := Tick(ctx, env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	var last TickResult
	for range 4 {
		last = tick()
	}

	iss := fl.graph.Issues[0]
	if iss.CanonicalState != linear.StateNeedsInput || len(last.Frontier.HumanFrontier) != 1 {
		t.Fatalf("state = %s, human frontier = %d", iss.CanonicalState, len(last.Frontier.HumanFrontier))
	}
	if fl.stateCalls != 1 || len(fl.comments[iss.ID]) != 1 || len(entries) != 0 {
		t.Fatalf("state writes = %d comments = %q entries = %d", fl.stateCalls, fl.comments[iss.ID], len(entries))
	}
	for _, want := range []string{"`p2p`", "xk operator autopilot rm plan:p2p:SHL-1 -L p2p", "wt delete plan-shl-1", "rename the branch", "on origin too"} {
		if !strings.Contains(fl.comments[iss.ID][0], want) {
			t.Fatalf("comment = %q, want %q", fl.comments[iss.ID][0], want)
		}
	}

	if _, err := autopilot.Remove(ctx, apEnv, "plan:p2p:SHL-1"); err != nil {
		t.Fatalf("the advised command failed: %v", err)
	}
	fl.graph.Issues[0].StateName, fl.graph.Issues[0].CanonicalState = linear.StateReady, linear.StateReady
	tick()
	if len(entries) != 1 {
		t.Fatalf("the retry after the removal did not dispatch: %+v", entries)
	}
}

// flakyLinear fails the reads that follow a failed enqueue.
type flakyLinear struct {
	*fakeLinear
	failing *int
}

func (f flakyLinear) GetIssue(ctx context.Context, id string) (linear.Issue, error) {
	if *f.failing > 0 {
		*f.failing--
		return linear.Issue{}, errors.New("linear is down")
	}
	return f.fakeLinear.GetIssue(ctx, id)
}

func TestTickReleaseSurvivesAFailedRead(t *testing.T) {
	fl := newFakeLinear(linear.DefaultPolicy(), planIssue("SHL-1", linear.KindBuild, linear.StateReady))
	var queue []autopilot.QueueSnapshotItem
	var entries []autopilot.Entry
	failing := 0
	env := retryEnv(fl, &queue, &entries)
	env.Linear = flakyLinear{fl, &failing}
	env.Enqueue = func(context.Context, []autopilot.Entry, string) error {
		failing = 2
		return autopilot.ErrQueueBusy
	}

	if _, err := Tick(context.Background(), env, "abc123def456", TickOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := fl.graph.Issues[0].CanonicalState; got != linear.StateReady {
		t.Fatalf("state = %s, want Ready", got)
	}
}

func TestTickReleaseKeepsAStateSetMeanwhile(t *testing.T) {
	fl := newFakeLinear(linear.DefaultPolicy(), planIssue("SHL-1", linear.KindBuild, linear.StateReady))
	var queue []autopilot.QueueSnapshotItem
	var entries []autopilot.Entry
	env := retryEnv(fl, &queue, &entries)
	env.Enqueue = func(context.Context, []autopilot.Entry, string) error {
		fl.graph.Issues[0].StateName, fl.graph.Issues[0].CanonicalState = linear.StateCanceled, linear.StateCanceled
		return errors.New("disk full")
	}

	if _, err := Tick(context.Background(), env, "abc123def456", TickOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := fl.graph.Issues[0].CanonicalState; got != linear.StateCanceled {
		t.Fatalf("state = %s, want Canceled", got)
	}
}

func TestTickRetriesNonEscalatedDeadAndFinishedAttempts(t *testing.T) {
	t.Run("dead spawned pane without EscalatedKeys retries via DropDead", func(t *testing.T) {
		fl := newFakeLinear(linear.DefaultPolicy(),
			planIssue("SHL-0", linear.KindResearch, linear.StateDone, func(i *linear.Issue) {
				i.Result = &linear.ResultRecord{Body: "## Result\nFresh upstream", Hash: "freshhash1234"}
			}),
			planIssue("SHL-1", linear.KindBuild, linear.StateReady, blockedBy("SHL-0")),
		)
		queue := []autopilot.QueueSnapshotItem{{ID: "plan:p2p:SHL-1", Pane: "%9"}}
		var entries []autopilot.Entry
		env := retryEnv(fl, &queue, &entries)

		res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(queue) != 0 || len(entries) != 1 {
			t.Fatalf("queue=%+v entries=%+v, want dropped & re-dispatched", queue, entries)
		}
		if entries[0].Leftover.Worktree != "/repo.worktrees/plan-shl-1" {
			t.Fatalf("leftover = %+v, want reused worktree", entries[0].Leftover)
		}
		if entries[0].UpstreamResults["SHL-0"].Hash != "freshhash1234" {
			t.Fatalf("upstream snapshot = %+v, want fresh hash", entries[0].UpstreamResults)
		}
		if fl.graph.Issues[1].CanonicalState != linear.StateInProgress || len(res.Actions) != 1 || res.Actions[0].Kind != ActionDispatch {
			t.Fatalf("state=%s actions=%+v", fl.graph.Issues[1].CanonicalState, res.Actions)
		}
	})

	t.Run("dead finished attempt retries via DropRetryable with fresh worktree", func(t *testing.T) {
		fl := newFakeLinear(linear.DefaultPolicy(), planIssue("SHL-1", linear.KindBuild, linear.StateReady))
		queue := []autopilot.QueueSnapshotItem{{ID: "plan:p2p:SHL-1", Pane: "%9", Done: true}}
		var entries []autopilot.Entry
		env := retryEnv(fl, &queue, &entries)
		checkedRetryable, droppedRetryable := false, false
		env.CheckRetryable = func(context.Context, string) error {
			checkedRetryable = true
			return nil
		}
		env.DropRetryable = func(context.Context, string) (autopilot.Leftover, error) {
			droppedRetryable = true
			queue = nil
			return autopilot.Leftover{}, nil
		}

		res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if !checkedRetryable || !droppedRetryable {
			t.Fatalf("checked=%v dropped=%v, want CheckRetryable & DropRetryable called", checkedRetryable, droppedRetryable)
		}
		if len(entries) != 1 || entries[0].Leftover != (autopilot.Leftover{}) {
			t.Fatalf("entries = %+v, want fresh worktree (empty Leftover)", entries)
		}
		if fl.graph.Issues[0].CanonicalState != linear.StateInProgress || len(res.Actions) != 1 || res.Actions[0].Kind != ActionDispatch {
			t.Fatalf("state=%s actions=%+v", fl.graph.Issues[0].CanonicalState, res.Actions)
		}
	})

	t.Run("finished attempt StuckError returns issue to Needs Input without claiming", func(t *testing.T) {
		ctx := context.Background()
		statePath := filepath.Join(t.TempDir(), "state.yaml")
		done := "2026-12-26T00:00:00Z"
		if err := operator.Mutate(statePath, func(st *operator.State) error {
			st.Attempts = append(st.Attempts, operator.Attempt{
				ID:        "plan:p2p:SHL-1",
				Workspace: "p2p",
				IssueKey:  "SHL-1",
				Repo:      "/repo",
				Task:      "do it",
				DoneAt:    &done,
				Spawning:  "2026-12-26T00:00:00Z",
				Escalated: map[string]interface{}{},
				AddedAt:   "2026-12-26T00:00:00Z",
				UpdatedAt: "2026-12-26T00:00:00Z",
			})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		apEnv := autopilot.Env{Server: "p2p", StatePath: statePath, Panes: noPanes{}}
		fl := newFakeLinear(linear.DefaultPolicy(), planIssue("SHL-1", linear.KindBuild, linear.StateReady))
		var queue []autopilot.QueueSnapshotItem
		var entries []autopilot.Entry
		env := retryEnv(fl, &queue, &entries)
		env.QueueSnapshot = func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
			return autopilot.SnapshotQueue(statePath, "p2p")
		}
		env.CheckRetryable = func(ctx context.Context, id string) error { return autopilot.CheckRetryable(ctx, apEnv, id) }
		env.DropRetryable = func(ctx context.Context, id string) (autopilot.Leftover, error) {
			return autopilot.RemoveRetryable(ctx, apEnv, id)
		}

		if _, err := Tick(ctx, env, "abc123def456", TickOptions{}); err != nil {
			t.Fatal(err)
		}
		if fl.graph.Issues[0].CanonicalState != linear.StateNeedsInput || fl.stateCalls != 1 || len(entries) != 0 {
			t.Fatalf("state=%s writes=%d entries=%d", fl.graph.Issues[0].CanonicalState, fl.stateCalls, len(entries))
		}
	})

	t.Run("unspawned pending attempt still repairs claim without duplicate spawn", func(t *testing.T) {
		fl := newFakeLinear(linear.DefaultPolicy(), planIssue("SHL-1", linear.KindBuild, linear.StateReady))
		queue := []autopilot.QueueSnapshotItem{{ID: "plan:p2p:SHL-1", Pane: ""}}
		var entries []autopilot.Entry
		env := retryEnv(fl, &queue, &entries)

		res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 || len(queue) != 1 {
			t.Fatalf("entries=%+v queue=%+v, want claim repair only", entries, queue)
		}
		if fl.graph.Issues[0].CanonicalState != linear.StateInProgress || len(res.Actions) != 1 || res.Actions[0].Kind != ActionRepairClaim {
			t.Fatalf("state=%s actions=%+v", fl.graph.Issues[0].CanonicalState, res.Actions)
		}
	})
}

func TestTick_AutopilotFirstDispatch_QueueBusyAndCrashRepair(t *testing.T) {
	t.Run("ErrQueueBusy leaves Linear untouched", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{Authority: linear.AuthorityBuild, MergeMode: linear.MergeModeMergeAuto, ReviewCap: 3, DefaultRepo: "hexokit"},
			planIssue("SHL-30", linear.KindBuild, linear.StateReady),
		)
		var queue []autopilot.QueueSnapshotItem
		var entries []autopilot.Entry
		env := retryEnv(fl, &queue, &entries)
		env.Enqueue = func(context.Context, []autopilot.Entry, string) error {
			return autopilot.ErrQueueBusy
		}
		res, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if fl.stateCalls != 0 || fl.graph.Issues[0].CanonicalState != linear.StateReady {
			t.Fatalf("ErrQueueBusy touched Linear: calls=%d state=%s", fl.stateCalls, fl.graph.Issues[0].CanonicalState)
		}
		if !strings.Contains(strings.Join(res.Warnings, "\n"), "busy") {
			t.Fatalf("expected busy warning, got %v", res.Warnings)
		}
	})

	t.Run("Enqueue succeeds and Linear fails transiently -> next tick repairs without duplicate spawn", func(t *testing.T) {
		fl := newFakeLinear(
			linear.ProjectPolicy{Authority: linear.AuthorityBuild, MergeMode: linear.MergeModeMergeAuto, ReviewCap: 3, DefaultRepo: "hexokit"},
			planIssue("SHL-30", linear.KindBuild, linear.StateReady),
		)
		var queue []autopilot.QueueSnapshotItem
		var entries []autopilot.Entry
		env := retryEnv(fl, &queue, &entries)
		failState := true
		env.Linear = failingUpdateLinear{fakeLinear: fl, fail: &failState}
		livePanes := map[string]operator.PaneInfo{}
		env.LivePanes = func(context.Context) (map[string]operator.PaneInfo, error) { return livePanes, nil }
		env.Enqueue = func(_ context.Context, es []autopilot.Entry, _ string) error {
			entries = append(entries, es...)
			queue = append(queue, autopilot.QueueSnapshotItem{ID: es[0].ID, Repo: es[0].Repo, Pane: "%99"})
			livePanes["%99"] = operator.PaneInfo{PaneID: "%99", AgentState: "working"}
			return nil
		}

		res1, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || fl.graph.Issues[0].CanonicalState != linear.StateReady {
			t.Fatalf("after failed Linear update: entries=%d state=%s", len(entries), fl.graph.Issues[0].CanonicalState)
		}
		if !strings.Contains(strings.Join(res1.Warnings, "\n"), "mirror In Progress") {
			t.Fatalf("expected mirror In Progress warning, got %v", res1.Warnings)
		}

		// Second tick repairs Linear without calling Enqueue again.
		failState = false
		res2, err := Tick(context.Background(), env, "abc123def456", TickOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 {
			t.Fatalf("expected 0 extra enqueues, got %d", len(entries))
		}
		if fl.graph.Issues[0].CanonicalState != linear.StateInProgress {
			t.Fatalf("state = %s, want In Progress", fl.graph.Issues[0].CanonicalState)
		}
		if len(res2.Actions) != 1 || res2.Actions[0].Kind != ActionRepairClaim {
			t.Fatalf("actions = %+v, want ActionRepairClaim", res2.Actions)
		}
	})
}

type failingUpdateLinear struct {
	*fakeLinear
	fail *bool
}

func (f failingUpdateLinear) UpdateIssueState(ctx context.Context, issueID, stateID string) (linear.Issue, error) {
	if *f.fail {
		return linear.Issue{}, errors.New("transient linear 502")
	}
	return f.fakeLinear.UpdateIssueState(ctx, issueID, stateID)
}
