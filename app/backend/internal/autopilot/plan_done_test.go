package autopilot

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"hexokit/internal/operator"
)

func TestPassReportsLastItemInSamePass(t *testing.T) {
	h := newHarness(t)
	repo := newRepo(t, "repo")
	var reports []PlanDone
	h.env.ReportPlanDone = func(_ context.Context, ev PlanDone) error {
		st := h.state()
		if len(st.Attempts) != 2 || st.Attempts[1].DoneAt == nil || st.PlanDone[h.env.workspace()+":"+ev.Group] != "" {
			t.Fatalf("event must follow done write and precede report write: %+v", st)
		}
		reports = append(reports, ev)
		return nil
	}
	h.queueGroup("auth",
		Entry{ID: "a", Repo: repo.Dir, Task: "first"},
		Entry{ID: "b", Repo: repo.Dir, Change: "bbbb"},
	)
	first := h.shipped(11, "a")[0]
	h.step()
	if len(reports) != 0 {
		t.Fatal("group reported while last item incomplete")
	}
	h.attachBranch("b", "b-branch")
	h.panes.panes["%900"] = operator.PaneInfo{PaneID: "%900", Change: "260101-bbbb-x", Stage: "ship", DisplayState: "done"}
	second := h.gh.add(12, "b-branch")
	h.clock = time.Now().Add(time.Minute)
	res := h.step()
	if !hasAction(res, ActDone, "b") || !hasAction(res, ActPlanDone, "auth") || len(reports) != 1 {
		t.Fatalf("last-item pass: actions=%+v reports=%+v", res.Actions, reports)
	}
	want := PlanDone{
		ID: fmt.Sprintf("plan-done:auth:%d", h.clock.Unix()), Group: "auth", Items: 2,
		PRs: []string{first.URL, second.URL},
	}
	if !reflect.DeepEqual(reports[0], want) {
		t.Fatalf("event = %+v, want %+v", reports[0], want)
	}
	if res := h.step(); len(reports) != 1 || hasAction(res, ActPlanDone, "auth") {
		t.Fatalf("unchanged group reported again: %+v", res.Actions)
	}
}

func TestPlanDonePreservesOtherWorkspacesAndRetries(t *testing.T) {
	h := newHarness(t)
	at := h.clock.UTC().Format(time.RFC3339)
	repo := newRepo(t, "repo")
	if err := operator.Mutate(h.env.StatePath, func(st *operator.State) error {
		st.PlanDone["other-ws:keep"] = at
		st.Attempts = []operator.Attempt{
			{ID: "a", Workspace: h.env.workspace(), Group: "auth", DoneAt: &at, Repo: repo.Dir, Branch: "correct", PR: &operator.AttemptPR{Terminal: prTrackedClosed}, Escalated: map[string]interface{}{}, AddedAt: at, UpdatedAt: at},
			{ID: "d", Workspace: h.env.workspace(), Group: "design", DoneAt: &at, PR: &operator.AttemptPR{Terminal: prTrackedClosed}, Escalated: map[string]interface{}{}, AddedAt: at, UpdatedAt: at},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	valid := h.gh.add(11, "correct")
	var reports []PlanDone
	fail := errors.New("event store unavailable")
	h.env.ReportPlanDone = func(_ context.Context, ev PlanDone) error {
		reports = append(reports, ev)
		if len(reports) == 1 {
			return fail
		}
		return nil
	}

	res, err := Step(context.Background(), h.env)
	if !errors.Is(err, fail) || !hasAction(res, ActPlanDone, "design") || hasAction(res, ActPlanDone, "auth") {
		t.Fatalf("first pass = %+v, %v", res, err)
	}
	st := h.state()
	if st.PlanDone["other-ws:keep"] != at || st.PlanDone[h.env.workspace()+":design"] != at {
		t.Fatalf("PlanDone = %+v", st.PlanDone)
	}
	h.step()
	if len(reports) != 3 || !reflect.DeepEqual(reports[2].PRs, []string{valid.URL}) {
		t.Fatalf("retry failed: %+v", reports)
	}
}

func TestPlanCompletionNeedsEveryItemDone(t *testing.T) {
	at := time.Now().UTC().Format(time.RFC3339)
	for _, tc := range []operator.Attempt{
		{ID: "pending"},
		{ID: "paused", Paused: true, DoneAt: &at},
		{ID: "skipped", Skipped: true, DoneAt: &at},
	} {
		t.Run(tc.ID, func(t *testing.T) {
			items := []operator.Attempt{{ID: "done", DoneAt: &at}, tc}
			if got, _ := planCompletion(items); got != "" {
				t.Fatalf("completion with %s item: %s", tc.ID, got)
			}
		})
	}
}
