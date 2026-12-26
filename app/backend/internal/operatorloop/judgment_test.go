package operatorloop

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"hexokit/internal/operator"
)

func TestJudgmentSetReasonKinds(t *testing.T) {
	then := "continue"
	state := &operator.State{
		Attempts: []operator.Attempt{
			{ID: "owned-attempt", Workspace: "ws", Escalated: map[string]interface{}{}},
			{ID: "attempt-pr", Workspace: "ws", PR: &operator.AttemptPR{Number: 41, RepoNWO: "o/r", Terminal: "merged", Then: then}, Escalated: map[string]interface{}{}},
		},
		Watches: []operator.Watch{
			{ID: "item", Workspace: "ws", Kind: operator.WatchKindNote, Then: &then},
			{ID: "without-then", Workspace: "ws", Kind: operator.WatchKindNote},
			{ID: "pr", Workspace: "ws", Kind: operator.WatchKindGitHubPR},
			{ID: "pane", Workspace: "ws", Kind: operator.WatchKindPane},
		},
	}
	cases := []struct {
		name, reason, id string
		want             bool
	}{
		{"agent waiting", "agent_state active→waiting", "item", true},
		{"agent idle", "agent_state active→idle", "item", true},
		{"agent active", "agent_state waiting→active", "item", false},
		{"agent aged idle", "agent_aged idle 31m", "item", true},
		{"agent aged waiting on attempt", "agent_aged waiting 45m", "owned-attempt", true},
		{"due", "due 5m", "item", true},
		{"stale", "stale 2h", "item", true},
		{"paused", "paused exit 1", "item", true},
		{"done with then", "done", "item", true},
		{"done without then", "done", "without-then", false},
		{"pane death unowned", "pane_death", "item", true},
		{"pane death on attempt", "pane_death", "owned-attempt", false},
		{"pane mismatch on attempt", "pane_mismatch", "owned-attempt", false},
		{"agent exited on attempt", "agent_exited", "owned-attempt", false},
		{"stage advance", "stage_advance apply→review", "item", false},
		{"review failure", "review_fail review→apply", "item", false},
		{"unanswered note", "note 2026-11-20T10:00:00Z", "item", true},
		{"unanswered note on attempt", "note 2026-11-20T10:00:00Z", "owned-attempt", true},
		{"PR changed on a non-PR watch", "changed state", "item", false},
		{"changed on a github-pr watch", "changed state", "pr", true},
		{"changed on an attempt inline PR", "changed state", "attempt-pr", true},
		{"done on an attempt inline PR", "done", "attempt-pr", true},
		{"pane change on an attempt without PR", "changed change", "owned-attempt", false},
		{"changed on a pane watch", "changed state", "pane", false},
		{"done on a github-pr watch without then", "done", "pr", true},
		{"done on a pane watch without then", "done", "pane", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := judgmentSet([]ChangeRecord{{ID: tc.id, Reasons: []string{tc.reason}}}, nil, state, "ws")
			if (len(got) == 1) != tc.want {
				t.Fatalf("judgment = %+v, want %v", got, tc.want)
			}
		})
	}
}

func TestJudgmentSetPRTransitions(t *testing.T) {
	const prID = "pr-41"
	state := &operator.State{Watches: []operator.Watch{{ID: prID, Kind: operator.WatchKindGitHubPR}}}
	first := false
	for _, tc := range []struct {
		field    string
		from, to interface{}
		want     bool
	}{
		{"state", "OPEN", "MERGED", true},
		{"state", "CLOSED", "OPEN", true},
		{"isDraft", true, false, true},
		{"isDraft", false, true, true},
		{"mergeable", "MERGEABLE", "CONFLICTING", true},
		{"mergeable", "CONFLICTING", "MERGEABLE", false},
		{"mergeable", "MERGEABLE", "UNKNOWN", false},
		{"mergeStateStatus", "BLOCKED", "DIRTY", true},
		{"mergeStateStatus", "DIRTY", "BLOCKED", false},
		{"mergeStateStatus", "BLOCKED", "CLEAN", true},
		{"mergeStateStatus", "BLOCKED", "UNSTABLE", true},
		{"mergeStateStatus", "BLOCKED", "HAS_HOOKS", true},
		{"mergeStateStatus", "CLEAN", "BLOCKED", true},
		{"mergeStateStatus", "UNSTABLE", "BLOCKED", true},
		{"mergeStateStatus", "HAS_HOOKS", "BLOCKED", true},
		{"mergeStateStatus", "DRAFT", "BLOCKED", false},
		{"mergeStateStatus", "BLOCKED", "DRAFT", false},
		{"mergeStateStatus", "CLEAN", "UNKNOWN", false},
		{"mergedAt", "old", "new", false},
		{"reviewDecision", "REVIEW_REQUIRED", "APPROVED", true},
		{"mergeable", nil, "UNKNOWN", false},
	} {
		t.Run(fmt.Sprintf("%s %v → %v", tc.field, tc.from, tc.to), func(t *testing.T) {
			reason := "changed " + tc.field
			fields := map[string]operator.FieldChange{tc.field: {From: tc.from, To: tc.to}}
			got, suppressed := judgmentSet([]ChangeRecord{{ID: prID, Reasons: []string{reason}, Fields: fields, First: &first}}, nil, state, "")
			var want []operator.ChangedItem
			if tc.want {
				want = []operator.ChangedItem{{ID: prID, Reasons: []string{reason}}}
			}
			if !reflect.DeepEqual(got, want) || len(suppressed) != 0 {
				t.Fatalf("judgment = %+v, want %+v, suppressed = %+v", got, want, suppressed)
			}
		})
	}
}

func TestJudgmentSetPRLegacyFirstProbe(t *testing.T) {
	const prID = "pr-41"
	state := &operator.State{Watches: []operator.Watch{{ID: prID, Kind: operator.WatchKindGitHubPR}}}
	var change ChangeRecord
	if err := json.Unmarshal([]byte(`{"id":"pr-41","reasons":["changed mergeable"],"fields":{"mergeable":{"from":null,"to":"MERGEABLE"}}}`), &change); err != nil {
		t.Fatal(err)
	}
	got, _ := judgmentSet([]ChangeRecord{change}, nil, state, "")
	want := []operator.ChangedItem{{ID: prID, Reasons: []string{"changed mergeable"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("judgment = %+v, want %+v", got, want)
	}
}

func TestJudgmentSetPRFieldDataAndQuietStreak(t *testing.T) {
	const prID = "pr-41"
	pr := quietWatch(prID, operator.DeltaChanged, 3, nil, nil)
	pr.Kind = operator.WatchKindGitHubPR
	state := &operator.State{Watches: []operator.Watch{pr}}
	for _, tc := range []struct {
		name, reason string
		fields       map[string]operator.FieldChange
		want         bool
	}{
		{"no field data", "changed mergeable", nil, true},
		{"conflict", "changed mergeable", map[string]operator.FieldChange{"mergeable": {From: "MERGEABLE", To: "CONFLICTING"}}, true},
		{"ordinary change", "changed mergeable", map[string]operator.FieldChange{"mergeable": {From: "UNKNOWN", To: "MERGEABLE"}}, false},
		{"all from null", "changed mergeStateStatus,mergeable", map[string]operator.FieldChange{
			"mergeable": {To: "MERGEABLE"}, "mergeStateStatus": {To: "BLOCKED"},
		}, true},
		{"mixed from null", "changed mergeStateStatus,mergeable", map[string]operator.FieldChange{
			"mergeable": {To: "MERGEABLE"}, "mergeStateStatus": {From: "DRAFT", To: "BLOCKED"},
		}, false},
		{"one actionable field", "changed mergeStateStatus,mergeable", map[string]operator.FieldChange{
			"mergeable": {From: "UNKNOWN", To: "MERGEABLE"}, "mergeStateStatus": {From: "BLOCKED", To: "DIRTY"},
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			change := ChangeRecord{ID: prID, Reasons: []string{tc.reason}, Fields: tc.fields}
			got, suppressed := judgmentSet([]ChangeRecord{change}, nil, state, "")
			if (len(got) == 1) != tc.want || len(suppressed) != 0 {
				t.Fatalf("judgment = %+v, want %t, suppressed = %+v", got, tc.want, suppressed)
			}
		})
	}
}

func TestJudgmentSetAttemptInlinePRBehindUsesAttemptMergeMode(t *testing.T) {
	const id = "plan:ws:SHL-22"
	for _, tc := range []struct {
		name  string
		mode  string
		from  interface{}
		first bool
		want  bool
	}{
		{"merge-auto", operator.MergeModeMergeAuto, "CLEAN", false, true},
		{"ladder", operator.MergeModeCherryPickLadder, "CLEAN", false, false},
		{"ladder already observed", operator.MergeModeCherryPickLadder, nil, false, false},
		{"ladder first probe", operator.MergeModeCherryPickLadder, nil, true, true},
		{"stacked", operator.MergeModeStackedPRs, "CLEAN", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := &operator.State{
				Attempts: []operator.Attempt{{
					ID: id, Workspace: "ws", MergeMode: tc.mode,
					PR:        &operator.AttemptPR{Number: 41, RepoNWO: "o/r"},
					Escalated: map[string]interface{}{},
				}},
			}
			change := ChangeRecord{
				ID: id, Reasons: []string{"changed mergeStateStatus"}, First: &tc.first,
				Fields: map[string]operator.FieldChange{"mergeStateStatus": {From: tc.from, To: "BEHIND"}},
			}
			got, _ := judgmentSet([]ChangeRecord{change}, nil, state, "ws")
			if (len(got) == 1) != tc.want {
				t.Fatalf("judgment = %+v, want %t", got, tc.want)
			}
		})
	}
}

func TestJudgmentSetAddsEscalationsAndNewInstructionsOnce(t *testing.T) {
	then := ""
	state := &operator.State{Watches: []operator.Watch{
		{ID: "a", Workspace: "ws", Kind: operator.WatchKindNote, Then: &then, Notes: []operator.Note{
			{At: "2026-11-16T10:00:00Z", By: operator.ByUser, Text: "older"},
			{At: "2026-11-16T11:00:00Z", By: operator.ByRun, Text: "handled"},
		}},
		{ID: "b", Workspace: "ws", Kind: operator.WatchKindNote, Notes: []operator.Note{
			{At: "2026-11-16T10:00:00Z", By: operator.ByRun, Text: "older"},
			{At: "2026-11-16T11:00:00Z", By: operator.ByChat, Text: "new instruction"},
		}},
		{ID: "c", Workspace: "ws", Kind: operator.WatchKindNote, Notes: []operator.Note{{At: "2026-11-16T11:00:00Z", By: operator.ByUser, Text: "ask"}}},
	}}
	got, _ := judgmentSet(
		[]ChangeRecord{{ID: "a", Reasons: []string{"done"}}, {ID: "c", Reasons: []string{"stage_advance apply→review"}}},
		&PassRecord{Escalations: []string{"a", "c", "missing"}}, state, "ws")

	var ids []string
	for _, item := range got {
		ids = append(ids, item.ID)
	}
	want := []string{"a", "c", "missing", "b"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
}

func TestJudgmentSetEmptyForMechanicalChanges(t *testing.T) {
	state := &operator.State{
		Attempts: []operator.Attempt{{ID: "a1", Workspace: "ws", Escalated: map[string]interface{}{}}},
	}
	got, _ := judgmentSet([]ChangeRecord{
		{ID: "a1", Reasons: []string{"stage_advance apply→review"}},
		{ID: "a1", Reasons: []string{"pane_death", "done"}},
	}, nil, state, "ws")

	if len(got) != 0 {
		t.Fatalf("mechanical changes entered judgment set: %+v", got)
	}
}

func TestReasonForAgentAged(t *testing.T) {
	idle, dur := "idle", "31m"
	cases := []struct {
		d    operator.CheckDelta
		want string
	}{
		{operator.CheckDelta{Kind: operator.DeltaAgentAged, To: &idle, Duration: &dur}, "agent_aged idle 31m"},
		{operator.CheckDelta{Kind: operator.DeltaAgentAged, To: &idle}, "agent_aged idle"},
	}
	for _, tc := range cases {
		if got := reasonFor(tc.d); got != tc.want {
			t.Errorf("reasonFor(%+v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestJudgmentSetListsAnUnansweredNoteOnce(t *testing.T) {
	state := &operator.State{Watches: []operator.Watch{
		{ID: "x", Workspace: "ws", Kind: operator.WatchKindNote, Notes: []operator.Note{{At: "2026-11-20T10:00:00Z", By: operator.ByUser, Text: "look"}}},
		{ID: "y", Workspace: "ws", Kind: operator.WatchKindNote, Notes: []operator.Note{{At: "2026-11-20T10:00:00Z", By: operator.ByChat, Text: "look"}}},
	}}
	got, _ := judgmentSet([]ChangeRecord{{ID: "x", Reasons: []string{"note 2026-11-20T10:00:00Z"}}}, nil, state, "ws")
	want := []operator.ChangedItem{
		{ID: "x", Reasons: []string{"note 2026-11-20T10:00:00Z"}},
		{ID: "y", Reasons: []string{pendingNoteReason}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("judgment = %+v, want %+v", got, want)
	}
}

const (
	answeredAt = "2026-12-02T09:00:00Z"
	newerAt    = "2026-12-02T09:30:00Z"
	quietAt    = "2026-12-02T10:00:00Z"
)

func instructionWatch(id, at string) operator.Watch {
	return operator.Watch{ID: id, Workspace: "ws", Kind: operator.WatchKindNote, Notes: []operator.Note{{At: at, By: operator.ByUser, Text: "standing instruction"}}}
}

func reasonsOf(set []operator.ChangedItem, id string) ([]string, bool) {
	for _, item := range set {
		if item.ID == id {
			return item.Reasons, true
		}
	}
	return nil, false
}

func TestJudgmentSetSkipsAnsweredInstructionsUntilANewerOneArrives(t *testing.T) {
	answered := instructionWatch("a", answeredAt)
	answered.AnsweredNoteAt = answeredAt
	newer := instructionWatch("b", newerAt)
	newer.AnsweredNoteAt = answeredAt
	failed := instructionWatch("c", answeredAt)
	state := &operator.State{Watches: []operator.Watch{answered, newer, failed, {ID: "other", Workspace: "ws", Kind: operator.WatchKindNote}}}

	got, _ := judgmentSet([]ChangeRecord{{ID: "other", Reasons: []string{"due 5m"}}}, nil, state, "ws")
	if _, ok := reasonsOf(got, "a"); ok {
		t.Errorf("answered instruction re-entered judgment set: %+v", got)
	}
	for _, id := range []string{"b", "c"} {
		if reasons, ok := reasonsOf(got, id); !ok || !reflect.DeepEqual(reasons, []string{pendingNoteReason}) {
			t.Errorf("%s reasons = %v (in set %v), want pending-note reason", id, reasons, ok)
		}
	}
}

func TestJudgmentSetKeepsNoteEdgeAndBriefShowsAnsweredInstruction(t *testing.T) {
	it := instructionWatch("a", newerAt)
	it.AnsweredNoteAt = answeredAt
	got, _ := judgmentSet([]ChangeRecord{{ID: "a", Reasons: []string{"note " + newerAt}}}, nil, &operator.State{Watches: []operator.Watch{it}}, "ws")
	if reasons, _ := reasonsOf(got, "a"); !reflect.DeepEqual(reasons, []string{"note " + newerAt}) {
		t.Errorf("reasons = %v", reasons)
	}

	answered := instructionWatch("b", answeredAt)
	answered.AnsweredNoteAt = answeredAt
	state := &operator.State{Watches: []operator.Watch{answered}}
	set, _ := judgmentSet([]ChangeRecord{{ID: "b", Reasons: []string{"agent_aged waiting 1h"}}}, nil, state, "ws")
	brief := operator.RenderBrief(operator.BriefInput{State: state, Server: "ws", Now: time.Date(2026, 12, 2, 11, 0, 0, 0, time.UTC), Changed: set})
	if !strings.Contains(brief, "standing instruction") {
		t.Errorf("brief lost standing instruction:\n%s", brief)
	}
}

func quietWatch(id, kind string, count int, reported, keys []string) operator.Watch {
	w := operator.Watch{ID: id, Workspace: "ws", Kind: operator.WatchKindPane, Reported: reported}
	w.Quiet = &operator.QuietStreak{Kinds: map[string]int{kind: count}, Keys: keys, At: quietAt}
	return w
}

func TestJudgmentSetQuietStreakSuppression(t *testing.T) {
	aged := "agent_aged waiting 2h"
	t.Run("three quiet runs drop the reason", func(t *testing.T) {
		state := &operator.State{Watches: []operator.Watch{
			quietWatch("a", "agent_aged", 3, []string{"agent:waiting:aged:2"}, []string{"agent:waiting:aged:2"})}}
		got, suppressed := judgmentSet([]ChangeRecord{{ID: "a", Reasons: []string{aged}}}, nil, state, "ws")
		if len(got) != 0 {
			t.Errorf("judgment = %+v", got)
		}
		want := []Suppression{{ID: "a", Kind: "agent_aged", Reason: aged, Quiet: 3}}
		if !reflect.DeepEqual(suppressed, want) {
			t.Errorf("suppressed = %+v, want %+v", suppressed, want)
		}
	})
	t.Run("a new condition key brings it back", func(t *testing.T) {
		state := &operator.State{Watches: []operator.Watch{
			quietWatch("a", "agent_aged", 3, []string{"agent:waiting:aged:3"}, []string{"agent:waiting:aged:2"})}}
		got, suppressed := judgmentSet([]ChangeRecord{{ID: "a", Reasons: []string{aged}}}, nil, state, "ws")
		if len(got) != 1 || len(suppressed) != 0 {
			t.Errorf("judgment = %+v suppressed = %+v", got, suppressed)
		}
	})
	t.Run("a newer user or chat note brings it back", func(t *testing.T) {
		for _, by := range []string{operator.ByUser, operator.ByChat} {
			w := quietWatch("a", "agent_aged", 3, nil, nil)
			w.Notes = []operator.Note{{At: "2026-12-02T10:30:00Z", By: by, Text: "look"}}
			got, _ := judgmentSet([]ChangeRecord{{ID: "a", Reasons: []string{aged}}}, nil, &operator.State{Watches: []operator.Watch{w}}, "ws")
			if len(got) != 1 {
				t.Errorf("%s note: judgment = %+v", by, got)
			}
		}
	})
}

func TestJudgmentSetNeverSuppressesTheExemptKinds(t *testing.T) {
	cases := []struct {
		name, kind string
		watchKind  operator.WatchKind
		reason     string
		isAttempt  bool
	}{
		{"failed", "failed", operator.WatchKindPane, "failed " + quietAt, false},
		{"failed on an attempt", "failed", operator.WatchKindPane, "failed " + quietAt, true},
		{"prompt itself", "agent_state", operator.WatchKindPane, "agent_state idle→waiting", false},
		{"done on a github-pr", "done", operator.WatchKindGitHubPR, "done", false},
		{"pane death on a watch", "pane_death", operator.WatchKindPane, "pane_death", false},
		{"agent exited on a watch", "agent_exited", operator.WatchKindPane, "agent_exited", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var state *operator.State
			if tc.isAttempt {
				a := operator.Attempt{ID: "a", Workspace: "ws", Quiet: &operator.QuietStreak{Kinds: map[string]int{tc.kind: 9}, At: quietAt}, Escalated: map[string]interface{}{}}
				state = &operator.State{Attempts: []operator.Attempt{a}}
			} else {
				w := quietWatch("a", tc.kind, 9, nil, nil)
				w.Kind = tc.watchKind
				state = &operator.State{Watches: []operator.Watch{w}}
			}
			got, suppressed := judgmentSet([]ChangeRecord{{ID: "a", Reasons: []string{tc.reason}}}, nil, state, "ws")
			if len(got) != 1 || len(suppressed) != 0 {
				t.Errorf("judgment = %+v suppressed = %+v", got, suppressed)
			}
		})
	}
}
