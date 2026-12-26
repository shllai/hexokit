package autopilot

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"hexokit/internal/operator"
	"hexokit/internal/riff"
)

func TestSpawnMarkerIsDurableBeforeTheLaunchAndClearedByTheAttach(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	var atLaunch operator.Attempt
	h.spawn.during = func() { atLaunch = h.attempt("a") }
	h.step()
	if atLaunch.Spawning == "" || atLaunch.Pane != "" {
		t.Fatalf("marker must be durable with no pane at launch: %+v", atLaunch)
	}
	a := h.attempt("a")
	if a.Spawning != "" || a.Pane == "" || a.Session == "" || a.Branch == "" {
		t.Fatalf("attach must record pane, session, branch and clear spawning: %+v", a)
	}
}

func TestMarkerWithoutAPaneEscalatesAndNeverLaunches(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	if err := newEngine(h.env).patch("a", func(a *operator.Attempt) {
		a.Spawning = "2026-01-01T00:00:00Z"
	}); err != nil {
		t.Fatal(err)
	}
	h.run.reset()
	want := "spawn interrupted: a"
	notified := 0
	h.env.Notify = func(context.Context, string, string) { notified++ }
	for i := 0; i < 3; i++ {
		res := h.step()
		if got := hasEscalation(res, want); got != (i == 0) {
			t.Fatalf("pass %d escalation = %v, want first sighting only: %+v", i, got, res.Escalations)
		}
	}
	if notes := len(h.attempt("a").Notes); notes != 1 || notified != 1 {
		t.Fatalf("interrupted spawn wrote %d notes and %d notifications, want one each", notes, notified)
	}
	if h.spawn.n != 0 || h.run.called("git fetch") != 0 {
		t.Fatalf("interrupted spawn relaunched: launches=%d", h.spawn.n)
	}
}

func TestSpawnFailureBeforeAWindowClearsTheMarkerAndRetries(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	h.spawn.failWith = errors.New("wt create failed")
	res := h.step()
	if !hasEscalation(res, "spawn failed: wt create failed") || h.attempt("a").Spawning != "" || h.stateOf(h.attempt("a")) != QueuePending {
		t.Fatalf("res=%+v attempt=%+v", res, h.attempt("a"))
	}
	h.spawn.failWith = nil
	if res := h.step(); !hasAction(res, ActSpawned, "a") {
		t.Fatalf("cleared item was not retried: %+v", res)
	}
}

func TestAttachWriteFailureEscalatesNamingThePaneAndNeverRelaunches(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	h.spawn.during = func() { readOnlyState(t, h) }
	res := h.step()
	if !hasEscalation(res, "window %101 opened but recording its binding failed") || hasAction(res, ActSpawned, "") {
		t.Fatalf("res=%+v", res)
	}
	restoreStateWrites(t, h)
	h.spawn.during = nil
	if h.attempt("a").Spawning == "" || h.attempt("a").Pane != "" {
		t.Fatalf("marker must stay set: %+v", h.attempt("a"))
	}
	res = h.step()
	if h.spawn.n != 1 || !hasEscalation(res, "spawn interrupted: a") {
		t.Fatalf("launches=%d res=%+v", h.spawn.n, res)
	}
}

func TestRespawnWritesItsMarkersFirstAndASecondDeathEscalates(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	h.step()
	var atLaunch operator.Attempt
	h.spawn.during = func() { atLaunch = h.attempt("a") }
	if res := h.step(); !hasAction(res, ActRespawned, "a") {
		t.Fatalf("no respawn: %+v", res)
	}
	if atLaunch.Spawning == "" || !atLaunch.Respawned {
		t.Fatalf("respawned and spawning must both be durable before launch: %+v", atLaunch)
	}
	if h.attempt("a").Spawning != "" || !h.attempt("a").Respawned {
		t.Fatalf("after respawn: %+v", h.attempt("a"))
	}
	launches := h.spawn.n
	res := h.step()
	if h.spawn.n != launches || !hasEscalation(res, "after its one respawn") {
		t.Fatalf("launches=%d res=%+v", h.spawn.n, res)
	}
}

func TestRespawnFailureBeforeAWindowDoesNotSpendTheRespawn(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	h.step()
	h.spawn.failWith = errors.New("launcher failed")
	h.step()
	a := h.attempt("a")
	if a.Spawning != "" || a.Respawned {
		t.Fatalf("respawn that opened no window must clear both markers: %+v", a)
	}
	h.spawn.failWith = nil
	if res := h.step(); !hasAction(res, ActRespawned, "a") {
		t.Fatalf("respawn was not retried: %+v", res)
	}
}

func TestOpenedBranchTakesTheReceiptWhenTheRequestFixedNone(t *testing.T) {
	foo := newRepo(t, "foo")
	wt := filepath.Join(t.TempDir(), "fix-login")
	runGit(t, foo.Dir, "worktree", "add", "-b", "fix-login", wt, "main")
	ctx := context.Background()

	got, err := openedBranch(ctx, nil, SpawnRequest{Repo: foo.Dir, WorktreeName: "fix-login"}, riff.OpenedWindow{WorktreePath: wt, Branch: "fix-login"})
	if err != nil || got != "fix-login" {
		t.Fatalf("branch = %q err %v", got, err)
	}
	if got, _ := openedBranch(ctx, nil, SpawnRequest{NewBranch: "260101-ab12-folder"}, riff.OpenedWindow{Branch: "fix-login"}); got != "260101-ab12-folder" {
		t.Fatalf("fixed branch must win: %q", got)
	}
	existing := SpawnRequest{ExistingWorktree: wt}
	if got, err := openedBranch(ctx, ExecRunner{}, existing, riff.OpenedWindow{}); err != nil || got != "fix-login" {
		t.Fatalf("existing worktree reads branch from git: %q err %v", got, err)
	}
}

func TestRawTaskAndBareSpawnsRecordTheCreatedBranch(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "raw", Repo: foo.Dir, Task: "do it"}, Entry{ID: "bare", Repo: foo.Dir})
	h.step()
	for _, id := range []string{"raw", "bare"} {
		a := h.attempt(id)
		if a.Branch != id || h.state().BranchMap[id].Branch != id {
			t.Fatalf("%s: branch=%q branch_map=%+v", id, a.Branch, h.state().BranchMap[id])
		}
	}
}
