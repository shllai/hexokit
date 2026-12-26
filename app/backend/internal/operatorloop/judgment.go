package operatorloop

import (
	"slices"
	"strings"
	"time"

	"hexokit/internal/operator"
)

// quietSuppressAfter is the consecutive quiet runs after which a reason kind
// stops being judgment for an item until something new reaches it.
const quietSuppressAfter = 3

type judgmentItem struct {
	id             string
	isAttempt      bool
	isGitHubPR     bool
	hasInlinePR    bool
	hasTerminalPR  bool
	then           string
	mergeMode      string
	notes          []operator.Note
	reported       []string
	answeredNoteAt string
	quiet          *operator.QuietStreak
}

// judgmentSet is the pure selection of items that need a model run after the
// mechanical pass, reading Attempt and Watch records directly from *operator.State.
func judgmentSet(changes []ChangeRecord, pass *PassRecord, state *operator.State, server string) ([]operator.ChangedItem, []Suppression) {
	var out []operator.ChangedItem
	var suppressed []Suppression
	pos := map[string]int{}
	add := func(id, reason string) {
		if id == "" {
			return
		}
		i, ok := pos[id]
		if !ok {
			i = len(out)
			pos[id] = i
			out = append(out, operator.ChangedItem{ID: id})
		}
		if reason != "" {
			out[i].Reasons = append(out[i].Reasons, reason)
		}
	}

	items := map[string]judgmentItem{}
	var ordered []judgmentItem
	hostScope := server == operator.HostScope
	if state != nil {
		for _, a := range state.Attempts {
			if hostScope || (server != "" && a.Workspace != server) {
				continue
			}
			then := ""
			hasTerminalPR := false
			if a.PR != nil {
				then = a.PR.Then
				hasTerminalPR = a.PR.Terminal != ""
			}
			ji := judgmentItem{
				id:             a.ID,
				isAttempt:      true,
				hasInlinePR:    a.PR != nil,
				hasTerminalPR:  hasTerminalPR,
				then:           then,
				mergeMode:      a.EffectiveMergeMode(),
				notes:          a.Notes,
				reported:       a.Reported,
				answeredNoteAt: a.AnsweredNoteAt,
				quiet:          a.Quiet,
			}
			items[a.ID] = ji
			ordered = append(ordered, ji)
		}
		for _, w := range state.Watches {
			if hostScope {
				if w.Workspace != "" {
					continue
				}
			} else if server != "" && w.Workspace != server {
				continue
			}
			then := ""
			if w.Then != nil {
				then = *w.Then
			}
			ji := judgmentItem{
				id:             w.ID,
				isGitHubPR:     w.Kind == operator.WatchKindGitHubPR,
				then:           then,
				notes:          w.Notes,
				reported:       w.Reported,
				answeredNoteAt: w.AnsweredNoteAt,
				quiet:          w.Quiet,
			}
			items[w.ID] = ji
			ordered = append(ordered, ji)
		}
	}

	for _, change := range changes {
		item := items[change.ID]
		for _, reason := range change.Reasons {
			if !reasonNeedsJudgment(reason, item, change) {
				continue
			}
			if quiet, ok := quietSuppressed(reason, item); ok {
				suppressed = append(suppressed, Suppression{ID: change.ID, Kind: reasonKind(reason), Reason: reason, Quiet: quiet})
				continue
			}
			add(change.ID, reason)
		}
	}
	if pass != nil {
		for _, id := range pass.Escalations {
			add(id, "mechanical pass escalation")
		}
	}
	for _, item := range ordered {
		at, pending := operator.PendingInstruction(item.notes)
		if pending && newerThanAnswered(at, item.answeredNoteAt) && !hasReasonKind(out, pos, item.id, operator.DeltaNote) {
			add(item.id, pendingNoteReason)
		}
	}
	return out, suppressed
}

const pendingNoteReason = "new user or chat note"

func newerThanAnswered(at, answered string) bool {
	answeredAt, err := time.Parse(time.RFC3339, answered)
	if err != nil {
		return true
	}
	t, err := time.Parse(time.RFC3339, at)
	return err != nil || t.After(answeredAt)
}

func quietSuppressed(reason string, item judgmentItem) (int, bool) {
	q := item.quiet
	if q == nil || neverSuppressed(reason, item) {
		return 0, false
	}
	count := q.Kinds[reasonKind(reason)]
	if count < quietSuppressAfter || operator.QuietReset(item.notes, item.reported, q) {
		return 0, false
	}
	return count, true
}

func neverSuppressed(reason string, item judgmentItem) bool {
	switch reasonKind(reason) {
	case operator.DeltaFailed:
		return true
	case operator.DeltaAgentState:
		return strings.HasSuffix(reason, "→waiting")
	case operator.DeltaDone:
		if item.isAttempt {
			return item.hasTerminalPR && strings.TrimSpace(item.then) != ""
		}
		return item.isGitHubPR
	case operator.DeltaChanged:
		return item.isGitHubPR || (item.isAttempt && item.hasInlinePR)
	case operator.DeltaPaneDeath, operator.DeltaAgentExited:
		return !item.isAttempt
	}
	return false
}

func hasReasonKind(out []operator.ChangedItem, pos map[string]int, id, kind string) bool {
	i, ok := pos[id]
	if !ok {
		return false
	}
	for _, reason := range out[i].Reasons {
		if reasonKind(reason) == kind {
			return true
		}
	}
	return false
}

func reasonKind(reason string) string {
	if fields := strings.Fields(reason); len(fields) > 0 {
		return fields[0]
	}
	return reason
}

func reasonNeedsJudgment(reason string, item judgmentItem, change ChangeRecord) bool {
	switch reasonKind(reason) {
	case operator.DeltaAgentState:
		return strings.HasSuffix(reason, "→waiting") || strings.HasSuffix(reason, "→idle")
	case operator.DeltaAgentAged, operator.DeltaDue, operator.DeltaStale, operator.DeltaPaused, operator.DeltaNote, operator.DeltaFailed:
		return true
	case operator.DeltaChanged:
		if item.isGitHubPR {
			return prChangeNeedsJudgment(change, "")
		}
		if item.isAttempt && item.hasInlinePR {
			// Ignore pane-level `change` field transitions; judge PR deltas.
			if len(change.Fields) == 1 {
				if _, isPaneChange := change.Fields["change"]; isPaneChange {
					return false
				}
			}
			return prChangeNeedsJudgment(change, item.mergeMode)
		}
		return false
	case operator.DeltaDone:
		if item.isAttempt {
			return item.hasTerminalPR && strings.TrimSpace(item.then) != ""
		}
		return item.isGitHubPR || strings.TrimSpace(item.then) != ""
	case operator.DeltaPaneDeath, operator.DeltaPaneMismatch, operator.DeltaAgentExited:
		return !item.isAttempt
	}
	return false
}

const (
	prConflicting = "CONFLICTING"
	prDirty       = "DIRTY"
	prClean       = "CLEAN"
	prUnstable    = "UNSTABLE"
	prHasHooks    = "HAS_HOOKS"
	prBlocked     = "BLOCKED"
	prBehind      = "BEHIND"
)

type prTransition struct {
	to            []string
	from          []string
	mergeAutoOnly bool
}

var prMergeableStatuses = []string{prClean, prUnstable, prHasHooks}

var prTransitions = map[string][]prTransition{
	operator.PRFieldState:     {{}},
	operator.PRFieldIsDraft:   {{}},
	operator.PRFieldMergedAt:  nil,
	operator.PRFieldMergeable: {{to: []string{prConflicting}}},
	operator.PRFieldMergeStateStatus: {
		{to: []string{prDirty}},
		{to: prMergeableStatuses},
		{to: []string{prBlocked}, from: prMergeableStatuses},
		{to: []string{prBehind}, mergeAutoOnly: true},
	},
}

func prChangeNeedsJudgment(change ChangeRecord, sourceMode string) bool {
	if len(change.Fields) == 0 || isFirstPRProbe(change) {
		return true
	}
	for field, delta := range change.Fields {
		rules, known := prTransitions[field]
		if !known {
			return true
		}
		from, _ := delta.From.(string)
		to, _ := delta.To.(string)
		for _, rule := range rules {
			if (len(rule.to) == 0 || slices.Contains(rule.to, to)) &&
				(len(rule.from) == 0 || slices.Contains(rule.from, from)) &&
				(!rule.mergeAutoOnly || sourceMode == operator.MergeModeMergeAuto) {
				return true
			}
		}
	}
	return false
}

func isFirstPRProbe(change ChangeRecord) bool {
	if change.First != nil {
		return *change.First
	}
	for _, delta := range change.Fields {
		if delta.From != nil {
			return false
		}
	}
	return true
}
