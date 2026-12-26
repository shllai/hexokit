package autopilot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hexokit/internal/operator"
)

func TestSpawn_CanonicalPlanKeyUsesGitSafeWorktreeName(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	id := operator.AttemptID(h.env.Server, "SHL-22")

	h.queue(operator.MergeModeMergeAuto, Entry{ID: id, Repo: foo.Dir, Task: "implement state.yaml", Plain: true})
	res := h.step()
	if !hasAction(res, ActSpawned, id) {
		t.Fatalf("expected spawned %s, got %+v", id, res)
	}
	if len(h.spawn.reqs) != 1 {
		t.Fatalf("reqs = %+v", h.spawn.reqs)
	}
	req := h.spawn.reqs[0]
	if req.WorktreeName != "plan-shl-22" {
		t.Fatalf("WorktreeName = %q, want plan-shl-22", req.WorktreeName)
	}
	a := h.attempt(id)
	if a.Branch != "plan-shl-22" || a.Pane == "" || a.Worktree == "" || a.BaseSHA == "" {
		t.Fatalf("attached attempt = %+v", a)
	}
	if bm := h.state().BranchMap[id]; bm.Branch != "plan-shl-22" || bm.Workspace != h.env.Server {
		t.Fatalf("BranchMap[%s] = %+v", id, bm)
	}
}

func TestSpawn_CherryPickNeedsCodeFrom(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	foo.branch("dep-branch", "main", "dep.txt", "from upstream\n")
	foo.pushBranch("dep-branch")

	h.queue("", Entry{
		ID:            "child",
		Repo:          foo.Dir,
		Task:          "build on dep",
		Plain:         true,
		StackStrategy: StackStrategyCherryPick,
		NeedsCodeFrom: []string{"dep-branch"},
	})
	res := h.step()
	if !hasAction(res, ActCherryPicked, "child") || !hasAction(res, ActSpawned, "child") {
		t.Fatalf("actions = %+v, escalations = %+v", res.Actions, res.Escalations)
	}
	wt := h.attempt("child").Worktree
	data, err := os.ReadFile(filepath.Join(wt, "dep.txt"))
	if err != nil || string(data) != "from upstream\n" {
		t.Fatalf("dep.txt in worktree = %q, err=%v", data, err)
	}
}

func TestSpawn_StackedNeedsCodeFrom(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	foo.branch("stack-base", "main", "base.txt", "stacked\n")
	foo.pushBranch("stack-base")

	h.queue("", Entry{
		ID:            "top",
		Repo:          foo.Dir,
		Task:          "stack on base",
		Plain:         true,
		StackStrategy: StackStrategyStacked,
		NeedsCodeFrom: []string{"stack-base"},
	})
	res := h.step()
	if !hasAction(res, ActSpawned, "top") {
		t.Fatalf("res = %+v", res)
	}
	if got := h.spawn.reqs[0].BaseRef; got != "origin/stack-base" {
		t.Fatalf("BaseRef = %q, want origin/stack-base", got)
	}
}

func TestSpawn_DeliverableResultCompletionOnIdlePane(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	id := operator.AttemptID(h.env.Server, "SHL-9")
	h.queue("", Entry{
		ID:          id,
		Repo:        foo.Dir,
		Task:        "research findings",
		Plain:       true,
		Runner:      RunnerPlain,
		Deliverable: DeliverableResult,
	})
	h.step()
	pane := h.attempt(id).Pane
	h.panes.panes[pane] = operator.PaneInfo{PaneID: pane, AgentState: "idle"}
	res := h.step()
	if !hasAction(res, ActDone, id) || !h.attempt(id).IsDone() || h.attempt(id).PR != nil {
		t.Fatalf("result completion = %+v, attempt=%+v", res, h.attempt(id))
	}
}

func TestSpawn_ConfidenceGateRefusesLowScore(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	if err := os.MkdirAll(filepath.Join(foo.Dir, "fab", "changes", "260101-low-folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(foo.Dir, "fab", "changes", "260101-low-folder", ".status.yaml"), "confidence:\n  score: 2.5\n")
	h.queue("", Entry{ID: "low", Repo: foo.Dir, Change: "low"})
	res := h.step()
	if !hasEscalation(res, "below confidence gate") || h.attempt("low").Pane != "" {
		t.Fatalf("expected confidence gate refusal, got %+v", res)
	}
}

func TestSpawn_PauseResumeStopRemove(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a", Paused: true}, Entry{ID: "b", Repo: foo.Dir, Task: "b"})

	// a is paused, b spawns.
	res := h.step()
	if hasAction(res, ActSpawned, "a") || !hasAction(res, ActSpawned, "b") {
		t.Fatalf("res = %+v", res)
	}

	// Resume a -> spawns.
	res, err := Resume(context.Background(), h.env, "a")
	if err != nil || !hasAction(res, ActResumed, "a") || !hasAction(res, ActSpawned, "a") {
		t.Fatalf("Resume = %+v, %v", res, err)
	}

	// Queue c, Stop -> pauses c.
	h.queue("", Entry{ID: "c", Repo: foo.Dir, Task: "c"})
	res, err = Stop(context.Background(), h.env)
	if err != nil || !hasAction(res, ActPaused, "c") || !h.attempt("c").Paused {
		t.Fatalf("Stop = %+v, %v", res, err)
	}

	// Remove c -> removed cleanly.
	res, err = Remove(context.Background(), h.env, "c")
	if err != nil || !hasAction(res, ActRemoved, "c") || h.has("c") {
		t.Fatalf("Remove = %+v, %v", res, err)
	}
}

func TestSpawn_ExternalWriteBetweenLoadAndWriteAborts(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})

	// Mutate attempt concurrently during spawn.
	h.spawn.failWith = errors.New("not reached")
	h.spawn.failWith = nil
	e := newEngine(h.env)
	_, d := h.decideFor("a")
	if err := e.patch("a", func(a *operator.Attempt) { a.Repo = "/other" }); err != nil {
		t.Fatal(err)
	}
	_ = e.spawn(context.Background(), d)
	if len(h.spawn.reqs) != 0 || !hasEscalation(e.res, "changed externally") {
		t.Fatalf("expected external-change skip, got reqs=%d res=%+v", len(h.spawn.reqs), e.res)
	}
}

func TestSpawn_WtInitFailureRecordsFailedWorktree(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	h.spawn.initFails = true
	res := h.step()
	if !hasEscalation(res, "wt init failed") || h.attempt("a").FailedWorktree == "" {
		t.Fatalf("expected FailedWorktree recorded, got %+v, attempt=%+v", res, h.attempt("a"))
	}
	if !strings.Contains(res.Escalations[0].Reason, "wt delete") {
		t.Errorf("escalation = %q", res.Escalations[0].Reason)
	}
}
