package autopilot

import (
	"os"
	"strings"
	"testing"
	"time"

	"hexokit/internal/operator"
)

func TestALongRunningQueueNeverEscalatesFromThePass(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	h.attachBranch("a", "a-branch")
	h.gh.add(1, "a-branch").Checks = []checkRun{{State: "PENDING"}}
	h.clock = h.clock.Add(3 * time.Hour)
	for i := 0; i < 2; i++ {
		res := h.step()
		if len(res.Actions) != 0 || len(res.Escalations) != 0 {
			t.Fatalf("pass %d acted on an aged, working queue: %+v", i, res)
		}
	}
	if got := h.stateOf(h.attempt("a")); got != QueueSpawned {
		t.Fatalf("a = %s, want spawned", got)
	}
}

func TestCrashedRespawnIsEscalatedNotSkippedOrRelaunched(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	h.attachBranch("a", "a-branch")
	delete(h.panes.panes, "%900")
	if err := newEngine(h.env).patch("a", func(a *operator.Attempt) {
		a.Respawned = true
		a.Spawning = "2026-01-01T00:00:00Z"
	}); err != nil {
		t.Fatal(err)
	}
	h.run.reset()
	res := h.step()
	if !hasEscalation(res, "spawn interrupted: a") || h.attempt("a").Skipped || h.spawn.n != 0 || h.run.called("git fetch") != 0 {
		t.Fatalf("res = %+v skipped=%v launches=%d", res, h.attempt("a").Skipped, h.spawn.n)
	}
}

func TestAnIdleStepIsIdempotent(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	h.attachBranch("a", "a-branch")
	h.gh.add(1, "a-branch").Checks = []checkRun{{State: "PENDING"}}
	// Run one check-like no-op pass first so migrated_legacy is already true.
	h.step()
	before, err := os.ReadFile(h.env.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	h.run.reset()
	res := h.step()
	if len(res.Actions)+len(res.Escalations) != 0 {
		t.Fatalf("idle step did something: %+v", res)
	}
	after, _ := os.ReadFile(h.env.StatePath)
	if string(before) != string(after) {
		t.Fatalf("idle step rewrote state:\n%s\n---\n%s", before, after)
	}
}

func TestDryRunListsTheChosenRowsAndRunsNone(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Change: "aaaa"}, Entry{ID: "b", Repo: foo.Dir, Task: "b"})
	h.attachBranch("a", "a-branch")
	h.panes.panes["%900"] = operator.PaneInfo{PaneID: "%900", Change: "260101-aaaa-x", Stage: "ship", DisplayState: "done"}
	h.env.DryRun = true
	h.run.reset()
	res := h.step()
	var got []string
	for _, a := range res.Actions {
		got = append(got, a.Kind+" "+a.Item+" "+a.Detail)
	}
	if !res.DryRun || strings.Join(got, "|") != "record-done a (Q1)|spawn b (Q2)" {
		t.Fatalf("dry-run actions = %q", got)
	}
	if h.attempt("a").IsDone() || h.spawn.n != 0 {
		t.Fatal("dry-run changed state or spawned")
	}
}
