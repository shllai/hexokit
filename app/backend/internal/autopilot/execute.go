package autopilot

import (
	"context"
	"errors"
	"fmt"
	"time"

	"hexokit/internal/operator"
)

func (e *engine) execute(ctx context.Context, ds []Decision) error {
	var errs error
	for _, d := range ds {
		var err error
		//exhaustive:enforce
		switch d.Action {
		case ActionRecordDone:
			err = e.recordDone(ctx, d)
		case ActionSpawn:
			err = e.spawn(ctx, d)
		case ActionRespawn:
			err = e.respawnItem(ctx, d)
		case ActionSkip:
			err = e.skip(d)
		case ActionEscalate:
			err = e.escalateRow(d)
		case ActionWait:
			// Nothing to run: a wait is the absence of an action.
		}
		errs = errors.Join(errs, err)
	}
	return errs
}

func (e *engine) renderDecisions(ds []Decision) {
	for _, d := range ds {
		if d.Action == ActionWait {
			continue
		}
		detail := "(" + d.Row + ")"
		if d.Reason != "" {
			detail += " " + d.Reason
		}
		e.act(string(d.Action), d.Item, detail)
	}
}

func (e *engine) reread(d Decision) (*operator.State, operator.Attempt, bool) {
	st, err := e.load(d.Item)
	if err != nil {
		return nil, operator.Attempt{}, false
	}
	i := operator.IndexOfAttempt(st.Attempts, d.Item)
	if i < 0 || fingerprint(st.Attempts[i]) != d.fp {
		e.escalate(d.Item, changedText(d.Item))
		return nil, operator.Attempt{}, false
	}
	return st, st.Attempts[i], true
}

func (e *engine) guarded(id, fp string, fn func(*operator.Attempt)) error {
	if e.env.DryRun {
		return nil
	}
	return operator.Mutate(e.env.StatePath, func(st *operator.State) error {
		i := operator.IndexOfAttempt(st.Attempts, id)
		if i < 0 {
			return fmt.Errorf("item %s is no longer tracked", id)
		}
		a := &st.Attempts[i]
		if fp != "" && fingerprint(*a) != fp {
			return errItemChanged
		}
		fn(a)
		a.UpdatedAt = operator.NowRFC3339()
		return nil
	})
}

func changedText(id string) string {
	return fmt.Sprintf("item %s changed externally; skipped", id)
}

func (e *engine) writeFailed(id, what string, err error) {
	if errors.Is(err, errItemChanged) {
		e.escalate(id, changedText(id))
		return
	}
	e.escalate(id, what+": "+err.Error())
}

func (e *engine) recordDone(ctx context.Context, d Decision) error {
	_, a, ok := e.reread(d)
	if !ok {
		return nil
	}
	if !a.IsDone() && !a.DeferDoneUntilPRTerminal() {
		now := e.env.now().UTC().Format(time.RFC3339)
		if err := e.guarded(d.Item, d.fp, func(t *operator.Attempt) { t.DoneAt = &now }); err != nil {
			e.writeFailed(d.Item, "completion marker not written", err)
			if errors.Is(err, errItemChanged) {
				return nil
			}
			return err
		}
		e.act(ActDone, d.Item, "completion observed")
	}
	if needsPRTrack(a) {
		return e.trackPR(ctx, d)
	}
	return nil
}

func (e *engine) escalateRow(d Decision) error {
	err := e.recordEscalation(d.Item, d.Key, d.Reason, d.fp)
	switch {
	case errors.Is(err, errItemChanged):
		e.res.Escalations = append(e.res.Escalations, Escalation{Item: d.Item, Reason: changedText(d.Item)})
	case err != nil:
		e.res.Escalations = append(e.res.Escalations, Escalation{Item: d.Item, Reason: d.Reason},
			Escalation{Item: d.Item, Reason: "escalation note not written: " + err.Error()})
	default:
		e.res.Escalations = append(e.res.Escalations, Escalation{Item: d.Item, Reason: d.Reason})
	}
	return nil
}

func (e *engine) skip(d Decision) error {
	if err := e.guarded(d.Item, d.fp, func(t *operator.Attempt) { t.Skipped = true }); err != nil {
		e.writeFailed(d.Item, "skipped marker not written", err)
		return nil
	}
	e.escalate(d.Item, "pane died after its one respawn: skipped")
	return nil
}
