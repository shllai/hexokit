package autopilot

import (
	"context"
	"testing"

	"hexokit/internal/operator"
)

func TestTrackPR_PopulatesInlineAttemptPRWithoutSyntheticWatch(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	id := operator.AttemptID(h.env.Server, "SHL-22")

	// Auto-merge: true -> prTrackThen.
	h.queue(operator.MergeModeMergeAuto, Entry{ID: id, Repo: foo.Dir, Task: "build it"})
	h.setDone(id)
	h.attachBranch(id, "plan-shl-22")
	h.gh.add(1540, "plan-shl-22")

	res := h.step()
	if !hasAction(res, ActPRTracked, id) {
		t.Fatalf("expected pr-tracked action: %+v", res)
	}
	st := h.state()
	if len(st.Watches) != 0 {
		t.Fatalf("expected zero synthetic pr-<n> watches, got %+v", st.Watches)
	}
	a := h.attempt(id)
	if a.PR == nil || a.PR.Number != 1540 || a.PR.RepoNWO != "owner/name" || a.PR.Then != prTrackThen || a.PR.CheckEvery != prTrackCheckEvery {
		t.Fatalf("inline PR = %+v", a.PR)
	}
	// Next step does not re-probe or re-record PR.
	res2 := h.step()
	if len(res2.Actions) != 0 {
		t.Fatalf("second step unexpectedly acted: %+v", res2)
	}
}

func TestTrackPR_WatchOnlyModeAndTerminalStates(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue(operator.MergeModeCherryPickLadder,
		Entry{ID: "open-pr", Repo: foo.Dir, Task: "t1"},
		Entry{ID: "merged-pr", Repo: foo.Dir, Task: "t2"},
		Entry{ID: "closed-pr", Repo: foo.Dir, Task: "t3"},
		Entry{ID: "result-only", Repo: foo.Dir, Task: "t4", Deliverable: DeliverableResult, Plain: true},
	)
	h.setDone("open-pr")
	h.attachBranch("open-pr", "b-open")
	h.gh.add(10, "b-open")

	h.setDone("merged-pr")
	h.attachBranch("merged-pr", "b-merged")
	h.gh.add(11, "b-merged").State = "MERGED"

	h.setDone("closed-pr")
	h.attachBranch("closed-pr", "b-closed")
	h.gh.add(12, "b-closed").State = "CLOSED"

	h.setDone("result-only")
	h.attachBranch("result-only", "b-res")

	h.step()
	if a := h.attempt("open-pr"); a.PR == nil || a.PR.Then != prWatchThen || a.PR.Terminal != "" {
		t.Errorf("open-pr.PR = %+v", a.PR)
	}
	if a := h.attempt("merged-pr"); a.PR == nil || a.PR.Terminal != prTrackedMerged {
		t.Errorf("merged-pr.PR = %+v", a.PR)
	}
	if a := h.attempt("closed-pr"); a.PR == nil || a.PR.Terminal != prTrackedClosed {
		t.Errorf("closed-pr.PR = %+v", a.PR)
	}
	if a := h.attempt("result-only"); a.PR != nil {
		t.Errorf("result-only should have nil PR, got %+v", a.PR)
	}
}

func TestTrackPR_RejectsDigitRefMismatch(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue(operator.MergeModeMergeAuto, Entry{ID: "num", Repo: foo.Dir, Task: "t"})
	h.setDone("num")
	h.attachBranch("num", "42")
	h.gh.add(42, "completely-different-branch")

	res := h.step()
	if !hasEscalation(res, "expected \"42\"") {
		t.Fatalf("expected headRefName mismatch escalation, got %+v", res)
	}
	if h.attempt("num").PR != nil {
		t.Fatal("mismatched PR must not be recorded")
	}
	// Repeating step does not duplicate the escalation note.
	res2 := h.step()
	if len(res2.Escalations) != 0 {
		t.Fatalf("repeated escalation: %+v", res2.Escalations)
	}
}

func TestTrackPR_DryRunLeavesAttemptUnchanged(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue(operator.MergeModeMergeAuto, Entry{ID: "a", Repo: foo.Dir, Task: "t"})
	h.setDone("a")
	h.attachBranch("a", "a-branch")
	h.gh.add(1, "a-branch")
	h.env.DryRun = true
	res, err := Step(context.Background(), h.env)
	if err != nil || !hasAction(res, string(ActionRecordDone), "a") {
		t.Fatalf("dry-run = %+v, %v", res, err)
	}
	if h.attempt("a").PR != nil {
		t.Fatal("dry-run wrote PR")
	}
}
