package autopilot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"hexokit/internal/operator"
)

// observe reads state.yaml, takes one pane snapshot of the workspace server,
// and resolves completion for unfinished attempts that carry a live pane.
func (e *engine) observe(ctx context.Context) (*operator.State, *facts, error) {
	st, err := e.load()
	if err != nil {
		return nil, nil, err
	}
	f := newFacts()
	panes, perr := e.env.Panes.Snapshot(ctx)
	switch {
	case perr == nil:
		f.panes = panes
	case e.readOnly:
		f.panesKnown = false
	default:
		e.escalate("", "completion pane snapshot failed: "+perr.Error())
		return st, f, perr
	}
	e.observeCompletion(ctx, st, f)
	return st, f, nil
}

func (e *engine) observeCompletion(ctx context.Context, st *operator.State, f *facts) {
	ws := e.workspace()
	for _, a := range st.Attempts {
		if a.Workspace != ws || a.IsDone() || a.Pane == "" {
			continue
		}
		q := f.queueFor(a.ID)
		if a.EffectiveDeliverable() == DeliverableResult {
			q.completed = f.resultDeliverableDone(a.Pane)
			continue
		}
		if row, ok := f.panes[a.Pane]; ok && row.Change != "" && row.Stage != "" {
			q.completed = operator.BuiltInCompleted(a.StopStage, row.Stage, row.DisplayState)
		}
		if q.completed {
			continue
		}
		plain, err := isPlainAgent(a)
		if err != nil {
			e.escalate(a.ID, err.Error())
			continue
		}
		if plain {
			q.completed = e.plainAgentDone(ctx, st, a)
		}
	}
}

type checkRun struct {
	State string `json:"state"`
}

func (e *engine) requiredChecks(ctx context.Context, repo, n string) ([]checkRun, error) {
	out, err := e.gh(ctx, repo, "pr", "checks", n, "--required", "--json", "state")
	var runs []checkRun
	if jerr := json.Unmarshal([]byte(out), &runs); jerr == nil {
		return runs, nil
	}
	if err != nil && strings.Contains(strings.ToLower(stderrOf(err)), "no required checks") {
		return nil, nil
	}
	if err == nil {
		return nil, fmt.Errorf("unreadable gh pr checks output")
	}
	return nil, err
}

func checksPending(runs []checkRun) bool {
	for _, r := range runs {
		if !strings.EqualFold(r.State, "SUCCESS") && !strings.EqualFold(r.State, "SKIPPED") && !strings.EqualFold(r.State, "NEUTRAL") {
			return true
		}
	}
	return false
}
