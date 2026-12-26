package operator

import (
	"strings"
	"time"
)

// run_end.go — the run wrapper's post-run ledger write. A clean run answers
// the instructions its brief showed and updates each briefed item's quiet
// streak across both Attempts and Watches in one atomic Mutate.

// RunItemResult is one judgment-set item as the finished run saw it.
type RunItemResult struct {
	ID string
	// Kinds is the distinct reason kinds the item carried into the run.
	Kinds []string
	// Active reports that the run acted on the item outside the ledger (a
	// self-logged notify or autopilot call). A `by: run` note the run wrote is
	// detected here, under the lock.
	Active bool
}

// RecordRunEnd applies a clean run's end state to the listed Attempts or
// Watches of state.yaml at statePath. An item removed since the run began is
// skipped. startedAt is the run record's started_at; an unparseable one writes
// nothing.
func RecordRunEnd(statePath, startedAt string, results []RunItemResult) error {
	start, err := time.Parse(time.RFC3339, startedAt)
	if err != nil {
		return nil
	}
	return Mutate(statePath, func(st *State) error {
		changed := false
		for _, res := range results {
			if idx := indexOfAttempt(st.Attempts, res.ID); idx >= 0 {
				a := &st.Attempts[idx]
				if answerInstruction(a.Notes, &a.AnsweredNoteAt, start) {
					changed = true
				}
				if updateQuiet(a.Notes, a.Reported, &a.Quiet, res, start, startedAt) {
					changed = true
				}
				continue
			}
			if idx := indexOfWatch(st.Watches, res.ID); idx >= 0 {
				w := &st.Watches[idx]
				if answerInstruction(w.Notes, &w.AnsweredNoteAt, start) {
					changed = true
				}
				if updateQuiet(w.Notes, w.Reported, &w.Quiet, res, start, startedAt) {
					changed = true
				}
			}
		}
		if !changed {
			return errNoWrite
		}
		return nil
	})
}

func answerInstruction(notes []Note, answeredNoteAt *string, start time.Time) bool {
	var shown []Note
	for _, n := range notes {
		if t, err := time.Parse(time.RFC3339, n.At); err == nil && !t.After(start) {
			shown = append(shown, n)
		}
	}
	at, ok := PendingInstruction(shown)
	if !ok || at == *answeredNoteAt {
		return false
	}
	if answered, err := time.Parse(time.RFC3339, *answeredNoteAt); err == nil {
		if t, _ := time.Parse(time.RFC3339, at); !t.After(answered) {
			return false
		}
	}
	*answeredNoteAt = at
	return true
}

func updateQuiet(notes []Note, reported []string, quiet **QuietStreak, res RunItemResult, start time.Time, startedAt string) bool {
	if res.Active || runNotedItem(notes, start) {
		if *quiet == nil {
			return false
		}
		*quiet = nil
		return true
	}
	if len(res.Kinds) == 0 {
		return false
	}
	q := *quiet
	if q == nil || QuietReset(notes, reported, q) {
		q = &QuietStreak{Kinds: map[string]int{}}
	}
	if q.Kinds == nil {
		q.Kinds = map[string]int{}
	}
	for _, kind := range res.Kinds {
		q.Kinds[kind]++
	}
	q.Keys = append([]string(nil), reported...)
	q.At = startedAt
	*quiet = q
	return true
}

func runNotedItem(notes []Note, start time.Time) bool {
	for _, n := range notes {
		if n.By != ByRun || strings.HasPrefix(n.Text, FailureNotePrefix) {
			continue
		}
		if t, err := time.Parse(time.RFC3339, n.At); err == nil && !t.Before(start) {
			return true
		}
	}
	return false
}

// QuietReset reports that something new has reached an Attempt or Watch since
// its last quiet run: a Reported condition key the streak did not have, or a
// user/chat note newer than the streak's At.
func QuietReset(notes []Note, reported []string, q *QuietStreak) bool {
	if q == nil {
		return false
	}
	had := make(map[string]bool, len(q.Keys))
	for _, k := range q.Keys {
		had[k] = true
	}
	for _, k := range reported {
		if !had[k] {
			return true
		}
	}
	at, err := time.Parse(time.RFC3339, q.At)
	if err != nil {
		return true
	}
	for _, n := range notes {
		if n.By != ByUser && n.By != ByChat {
			continue
		}
		if t, err := time.Parse(time.RFC3339, n.At); err == nil && t.After(at) {
			return true
		}
	}
	return false
}
