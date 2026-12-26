package autopilot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"hexokit/internal/operator"
)

func TestDeriveQueuePrecedence(t *testing.T) {
	x := newFx(t)
	done := x.attempt("done", operator.MergeModeCherryPickLadder)
	now := fxNow.Format(time.RFC3339)
	done.DoneAt = &now
	done.Paused = true
	paused := x.attempt("paused", operator.MergeModeCherryPickLadder)
	paused.Paused = true
	paused.Skipped = true
	skippedAttempt := x.attempt("skipped", operator.MergeModeCherryPickLadder)
	skippedAttempt.Skipped = true

	st := x.state()
	want := map[string]QueueStatus{"done": QueueDone, "paused": QueuePaused, "skipped": QueueSkipped}
	for id, w := range want {
		if got := deriveQueue(x.f, st.Attempts[operator.IndexOfAttempt(st.Attempts, id)]); got != w {
			t.Errorf("%s = %s, want %s", id, got, w)
		}
	}
}

func TestDeriveQueuePaneStatuses(t *testing.T) {
	cases := []struct {
		name  string
		setup func(x *fx, a *operator.Attempt)
		want  QueueStatus
	}{
		{"no pane, no marker", func(x *fx, a *operator.Attempt) {}, QueuePending},
		{"marker, no pane", func(x *fx, a *operator.Attempt) { a.Spawning = "t" }, QueueSpawnUnknown},
		{"live pane", func(x *fx, a *operator.Attempt) { x.pane(a, true) }, QueueSpawned},
		{"recorded pane gone", func(x *fx, a *operator.Attempt) { x.pane(a, false) }, QueueDead},
		{"crashed respawn leaves old pane id and spawning", func(x *fx, a *operator.Attempt) {
			x.pane(a, false)
			a.Spawning = "t"
			a.Respawned = true
		}, QueueSpawnUnknown},
		{"completion observed", func(x *fx, a *operator.Attempt) {
			x.pane(a, true)
			x.f.queueFor(a.ID).completed = true
		}, QueueDone},
		{"pane snapshot unavailable reads recorded pane as alive", func(x *fx, a *operator.Attempt) {
			x.pane(a, false)
			x.f.panesKnown = false
		}, QueueSpawned},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := newFx(t)
			a := x.attempt("a", operator.MergeModeCherryPickLadder)
			c.setup(x, a)
			st := x.state()
			if got := deriveQueue(x.f, st.Attempts[0]); got != c.want {
				t.Fatalf("status = %s, want %s", got, c.want)
			}
		})
	}
}

func TestFingerprintCoversDecisionInputsNotObservationClocks(t *testing.T) {
	x := newFx(t)
	a := x.attempt("p", operator.MergeModeCherryPickLadder)
	base := fingerprint(*a)
	noise := *a
	noise.UpdatedAt, noise.Unchanged, noise.Failures = "2030-01-01T00:00:00Z", 5, 2
	checked := "2030-01-01T00:00:00Z"
	noise.CheckedAt = &checked
	noise.Notes = []operator.Note{{Text: "hello"}}
	noise.Stage, noise.Agent, noise.PanePID = "apply", "active", 999
	noise.Escalated = map[string]interface{}{"k": "v"}
	if got := fingerprint(noise); got != base {
		t.Fatalf("observation clocks changed fingerprint:\n%s\n%s", base, got)
	}
	for name, mutate := range map[string]func(*operator.Attempt){
		"repo":      func(i *operator.Attempt) { i.Repo = "/other" },
		"branch":    func(i *operator.Attempt) { i.Branch = "other-branch" },
		"respawned": func(i *operator.Attempt) { i.Respawned = true },
		"paused":    func(i *operator.Attempt) { i.Paused = true },
		"done_at":   func(i *operator.Attempt) { now := "2030-01-01T00:00:00Z"; i.DoneAt = &now },
	} {
		changed := *a
		mutate(&changed)
		if fingerprint(changed) == base {
			t.Errorf("a change to %s did not change the fingerprint", name)
		}
	}
}

func TestStatusCarriesWorkspaceAttemptsOnly(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("merge-auto", Entry{ID: "a", Repo: foo.Dir, Change: "aaaa", StopStage: ptr("hydrate")}, Entry{ID: "b", Repo: foo.Dir, Task: "b"})
	h.attachBranch("a", "a-branch")
	h.setDone("a")
	h.setDone("b")
	h.attachBranch("b", "b-branch")
	h.gh.add(1, "a-branch").State = "MERGED"
	h.gh.add(2, "b-branch")

	// Attempt in another workspace must not appear.
	other := h.env
	other.Server = "other-ws"
	if _, err := enqueue(context.Background(), other, []Entry{{ID: "c", Repo: foo.Dir, Task: "c"}}, QueueOptions{}, "", false); err != nil {
		t.Fatal(err)
	}

	res, err := Status(context.Background(), h.env)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 2 || res.Items[0].ID != "a" || res.Items[1].ID != "b" || !res.Complete || res.Summary == "" {
		t.Fatalf("status = %+v", res)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"pr_status", "fixes", "halted", "depends_on"} {
		if strings.Contains(string(raw), gone) {
			t.Fatalf("status JSON carries %q: %s", gone, raw)
		}
	}
}

func TestStatusShowsPlainAndBaseOnlyWhenSet(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	runGit(t, foo.Dir, "push", "origin", "main:eng-v2")
	h.queue("merge-auto",
		Entry{ID: "a", Repo: foo.Dir, Task: "bump deps", Plain: true, Base: "eng-v2"},
		Entry{ID: "b", Repo: foo.Dir, Task: "plain old task"},
	)
	res, err := Status(context.Background(), h.env)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"plain":true`) || !strings.Contains(string(raw), `"base":"eng-v2"`) {
		t.Errorf("missing plain/base in %s", raw)
	}
}

func TestStatusHostAggregatesAllWorkspaces(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	beta := h.env
	beta.Server = "beta"
	if _, err := enqueue(context.Background(), beta, []Entry{{ID: "b1", Repo: foo.Dir, Task: "beta work"}}, QueueOptions{}, "", false); err != nil {
		t.Fatal(err)
	}
	alpha := h.env
	alpha.Server = "alpha"
	if _, err := enqueue(context.Background(), alpha, []Entry{{ID: "a1", Repo: foo.Dir, Task: "alpha work"}}, QueueOptions{}, "", false); err != nil {
		t.Fatal(err)
	}

	res, err := StatusHost(context.Background(), h.env.StatePath, func(ws string) (Env, error) {
		e := h.env
		e.Server = ws
		return e, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 2 || res.Items[0].Workspace != "alpha" || res.Items[0].ID != "a1" ||
		res.Items[1].Workspace != "beta" || res.Items[1].ID != "b1" {
		t.Fatalf("StatusHost items = %+v, want [alpha/a1, beta/b1]", res.Items)
	}
	if res.Complete {
		t.Errorf("Complete = true, want false for pending items")
	}
}
