package autopilot

import (
	"reflect"
	"testing"
	"time"

	"hexokit/internal/operator"
)

var fxNow = time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)

var fxModes = []string{operator.MergeModeCherryPickLadder, operator.MergeModeMergeAuto, operator.MergeModeStackedPRs}

type fx struct {
	t        *testing.T
	attempts []operator.Attempt
	f        *facts
}

func newFx(t *testing.T) *fx { return &fx{t: t, f: newFacts()} }

func (x *fx) state() *operator.State {
	return &operator.State{Attempts: x.attempts, BranchMap: map[string]operator.BranchMapEntry{}}
}

func (x *fx) attempt(id, mode string) *operator.Attempt {
	stamp := fxNow.Format(time.RFC3339)
	a := operator.Attempt{
		ID:        id,
		Workspace: "ws",
		Repo:      "/r",
		MergeMode: mode,
		Queue:     "q",
		Task:      "t",
		Branch:    id + "-branch",
		Escalated: map[string]interface{}{},
		AddedAt:   stamp,
		UpdatedAt: stamp,
	}
	x.attempts = append(x.attempts, a)
	return &x.attempts[len(x.attempts)-1]
}

func (x *fx) pane(a *operator.Attempt, alive bool) {
	a.Pane = "%1"
	if alive {
		x.f.panes["%1"] = operator.PaneInfo{PaneID: "%1"}
	}
}

func (x *fx) outcome(id string) Decision {
	x.t.Helper()
	ds := decide(x.state(), x.f, "ws")
	var out []Decision
	for _, d := range ds {
		if d.Item == id {
			out = append(out, d)
		}
	}
	if len(out) != 1 {
		x.t.Fatalf("%d decisions for %s, want exactly one: %+v", len(out), id, ds)
	}
	return out[0]
}

type ruleCase struct {
	name   string
	status string
	row    string
	build  func(x *fx, mode string) string
}

func actionFor(row string) ActionKind {
	for _, r := range ruleTable {
		if r.id == row {
			return r.action
		}
	}
	return ActionWait
}

func queueRuleCases() []ruleCase {
	return []ruleCase{
		{name: "done with done_at unset records it (Q1)", status: "done", row: "Q1", build: func(x *fx, m string) string {
			a := x.attempt("a", m)
			x.pane(a, true)
			x.f.queueFor("a").completed = true
			return "a"
		}},
		{name: "done with PR recorded waits", status: "done", row: "", build: func(x *fx, m string) string {
			a := x.attempt("a", m)
			now := fxNow.Format(time.RFC3339)
			a.DoneAt = &now
			a.PR = &operator.AttemptPR{Number: 41, RepoNWO: "o/r"}
			return "a"
		}},
		{name: "paused waits", status: "paused", row: "", build: func(x *fx, m string) string {
			x.attempt("a", m).Paused = true
			return "a"
		}},
		{name: "skipped waits", status: "skipped", row: "", build: func(x *fx, m string) string {
			x.attempt("a", m).Skipped = true
			return "a"
		}},
		{name: "pending spawns (Q2)", status: "pending", row: "Q2", build: func(x *fx, m string) string {
			x.attempt("a", m)
			return "a"
		}},
		{name: "spawn-unknown escalates once (Q3)", status: "spawn-unknown", row: "Q3", build: func(x *fx, m string) string {
			x.attempt("a", m).Spawning = "2026-01-01T00:00:00Z"
			return "a"
		}},
		{name: "spawn-unknown already escalated waits", status: "spawn-unknown", row: "", build: func(x *fx, m string) string {
			a := x.attempt("a", m)
			a.Spawning = "2026-01-01T00:00:00Z"
			key, _ := spawnInterruptedText(&ruleCtx{a: *a})
			a.Escalated[key] = "2026-01-01T00:00:00Z"
			return "a"
		}},
		{name: "spawn-unknown with stale dead pane id is Q3", status: "spawn-unknown", row: "Q3", build: func(x *fx, m string) string {
			a := x.attempt("a", m)
			x.pane(a, false)
			a.Spawning = "2026-01-01T00:00:00Z"
			a.Respawned = true
			return "a"
		}},
		{name: "spawned waits", status: "spawned", row: "", build: func(x *fx, m string) string {
			x.pane(x.attempt("a", m), true)
			return "a"
		}},
		{name: "dead with respawn unspent respawns (Q4)", status: "dead", row: "Q4", build: func(x *fx, m string) string {
			x.pane(x.attempt("a", m), false)
			return "a"
		}},
		{name: "dead with respawn spent skips (Q5)", status: "dead", row: "Q5", build: func(x *fx, m string) string {
			a := x.attempt("a", m)
			x.pane(a, false)
			a.Respawned = true
			return "a"
		}},
	}
}

func TestDecideDonePRTracking(t *testing.T) {
	cases := []struct {
		name string
		pr   *operator.AttemptPR
		row  string
	}{
		{"nil PR", nil, "Q1"},
		{"open PR", &operator.AttemptPR{Number: 41, RepoNWO: "o/r"}, ""},
		{"merged PR", &operator.AttemptPR{Terminal: prTrackedMerged}, ""},
		{"closed PR", &operator.AttemptPR{Terminal: prTrackedClosed}, ""},
	}
	for _, mode := range fxModes {
		for _, c := range cases {
			t.Run(mode+"/"+c.name, func(t *testing.T) {
				x := newFx(t)
				a := x.attempt("a", mode)
				now := fxNow.Format(time.RFC3339)
				a.DoneAt = &now
				a.PR = c.pr
				d := x.outcome("a")
				if d.Status != string(QueueDone) || d.Row != c.row {
					t.Fatalf("status %q row %q, want done and %q", d.Status, d.Row, c.row)
				}
				if c.row == "Q1" && d.Action != ActionRecordDone {
					t.Fatalf("action = %q, want record-done", d.Action)
				}
			})
		}
	}
}

func TestDecideTable(t *testing.T) {
	fired := map[string]bool{}
	seen := map[string]bool{}
	for _, c := range queueRuleCases() {
		for _, mode := range fxModes {
			t.Run(c.name+" ["+mode+"]", func(t *testing.T) {
				x := newFx(t)
				id := c.build(x, mode)
				d := x.outcome(id)
				if d.Row != c.row {
					t.Fatalf("row = %q (%s), want %q", d.Row, d.Action, c.row)
				}
				if d.Status != c.status {
					t.Fatalf("status = %q, want %q", d.Status, c.status)
				}
				if d.Row == rowUnmatched {
					t.Fatalf("unmatched reachable combination: %+v", d)
				}
				if wantAction := actionFor(c.row); d.Action != wantAction {
					t.Fatalf("action = %q, want %q", d.Action, wantAction)
				}
				if c.row != "" {
					fired[c.row] = true
				}
				seen[mode+"/"+d.Status] = true
			})
		}
	}
	for _, r := range ruleTable {
		if !fired[r.id] {
			t.Errorf("row %s never exercised", r.id)
		}
	}
	for _, mode := range fxModes {
		for _, s := range allQueueStatuses {
			if !seen[mode+"/"+string(s)] {
				t.Errorf("%s/%s not covered", mode, s)
			}
		}
	}
}

func TestRuleTableShape(t *testing.T) {
	var ids []string
	for _, r := range ruleTable {
		ids = append(ids, r.id)
	}
	want := []string{"Q1", "Q2", "Q3", "Q4", "Q5"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("rule table order = %v, want %v", ids, want)
	}
}

func TestEveryStatusHasARowOrADeclaredWait(t *testing.T) {
	for _, s := range allQueueStatuses {
		has := waitDeclared(s)
		for _, r := range ruleTable {
			if r.queue == s {
				has = true
			}
		}
		if !has {
			t.Errorf("queue status %s has neither a row nor a declared wait", s)
		}
	}
}

func TestUndeclaredCombinationIsReportedNotActed(t *testing.T) {
	saved := waitTable
	t.Cleanup(func() { waitTable = saved })
	waitTable = nil
	x := newFx(t)
	x.attempt("a", operator.MergeModeCherryPickLadder).Paused = true
	if d := x.outcome("a"); d.Row != rowUnmatched || d.Action != ActionWait {
		t.Fatalf("decision = %+v, want unmatched wait", d)
	}
}
