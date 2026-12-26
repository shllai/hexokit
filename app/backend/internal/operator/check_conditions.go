package operator

import (
	"strings"
	"time"
)

// Condition keys stored in Attempt.Reported / Watch.Reported.
const (
	condDone         = "done"
	condPRDone       = "pr_done"
	condPaneDeath    = "pane_death"
	condPaneMismatch = "pane_mismatch"
	condAgentExited  = "agent_exited"
	condAgentWaiting = "agent:waiting"
	condAgentIdle    = "agent:idle"
	// The waiting key carries a reminder-ladder index (`agent:waiting:aged:1`
	// at an hour; see waitingLadderIndex), so an unanswered prompt is a change
	// again at each rung; the idle key has none and fires once per stretch.
	condAgentWaitingAged = "agent:waiting:aged"
	condAgentIdleAged    = "agent:idle:aged"
	condPaused           = "paused"
	// condNotePrefix is completed with the unanswered instruction note's own `at`.
	condNotePrefix = "note@"
	// condFailedPrefix is completed with the unanswered failure note's own `at`.
	condFailedPrefix = "failed@"
)

const agentAgedAfter = 30 * time.Minute
const waitingLadderStep = 4 * time.Hour

var waitingLadderRungs = [...]time.Duration{agentAgedAfter, time.Hour, 2 * time.Hour, waitingLadderStep}

func waitingLadderIndex(held time.Duration) int {
	if held < waitingLadderRungs[0] {
		return -1
	}
	if last := len(waitingLadderRungs) - 1; held >= waitingLadderRungs[last] {
		return last + int((held-waitingLadderRungs[last])/waitingLadderStep)
	}
	idx := 0
	for i, rung := range waitingLadderRungs {
		if held >= rung {
			idx = i
		}
	}
	return idx
}

const idleFloor = 3 * time.Minute

type condDelta struct {
	key   string
	delta CheckDelta
}

func paneConditionKeys(keys []string) []string {
	var out []string
	for _, k := range keys {
		switch k {
		case condPaneDeath, condPaneMismatch, condAgentExited, condAgentWaiting, condAgentIdle:
			out = append(out, k)
		default:
			if strings.HasPrefix(k, condAgentWaitingAged) || strings.HasPrefix(k, condAgentIdleAged) {
				out = append(out, k)
			}
		}
	}
	return out
}

func (c condDelta) openDelta() CheckDelta {
	d := c.delta
	if d.Kind == DeltaAgentState {
		d.From = nil
	}
	return d
}

func attemptConditions(a Attempt, pane []condDelta) []condDelta {
	var conds []condDelta
	switch {
	case a.IsDone():
		if a.PR != nil && a.PR.Terminal == "" {
			if a.Paused && a.Failures >= failurePauseCap {
				conds = append(conds, condDelta{condPaused, CheckDelta{
					Kind: DeltaPaused, ID: a.ID, Error: pausedErrorText(a.Failures),
					Failures: a.Failures, Paused: true,
				}})
			}
		} else if a.PR != nil {
			conds = append(conds, condDelta{condPRDone, CheckDelta{Kind: DeltaDone, ID: a.ID, Then: nullable(a.PR.Then)}})
		} else {
			conds = append(conds, condDelta{condDone, CheckDelta{Kind: DeltaDone, ID: a.ID}})
		}
	case a.Paused:
		if a.Failures >= failurePauseCap {
			conds = append(conds, condDelta{condPaused, CheckDelta{
				Kind: DeltaPaused, ID: a.ID, Error: pausedErrorText(a.Failures),
				Failures: a.Failures, Paused: true,
			}})
		}
	default:
		conds = append(conds, pane...)
	}
	return appendNoteAndFailureConds(conds, a.ID, a.Notes)
}

func watchConditions(w Watch, pane []condDelta) []condDelta {
	var conds []condDelta
	switch {
	case watchDone(w):
		conds = append(conds, condDelta{condDone, CheckDelta{Kind: DeltaDone, ID: w.ID, Then: w.Then}})
	case w.Paused:
		if w.Failures >= failurePauseCap {
			conds = append(conds, condDelta{condPaused, CheckDelta{
				Kind: DeltaPaused, ID: w.ID, Error: pausedErrorText(w.Failures),
				Failures: w.Failures, Paused: true,
			}})
		}
	default:
		conds = append(conds, pane...)
	}
	return appendNoteAndFailureConds(conds, w.ID, w.Notes)
}

func appendNoteAndFailureConds(conds []condDelta, id string, notes []Note) []condDelta {
	if at, ok := PendingInstruction(notes); ok {
		conds = append(conds, condDelta{condNotePrefix + at, CheckDelta{Kind: DeltaNote, ID: id, At: at}})
	}
	if at, ok := PendingFailure(notes); ok {
		conds = append(conds, condDelta{condFailedPrefix + at, CheckDelta{Kind: DeltaFailed, ID: id, At: at}})
	}
	return conds
}
