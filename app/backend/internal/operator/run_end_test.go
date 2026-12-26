package operator

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

const (
	runEndStart = "2026-12-02T10:00:00Z"
	runEndOld   = "2026-12-02T09:00:00Z"
	runEndMid   = "2026-12-02T10:05:00Z"
)

func runEndEnv(t *testing.T, watches ...Watch) *checkEnv {
	t.Helper()
	e := newCheckEnv(t)
	e.seedWatches(watches...)
	return e
}

func noteWatch(id string, notes ...Note) Watch {
	w := baseWatch(id, WatchKindNote, probeNone)
	w.Workspace = checkTestServer
	w.Notes = notes
	return w
}

func userNote(at string) Note { return Note{At: at, By: ByUser, Text: "plan"} }

func TestWrapperFieldsSurviveCheckAndAddNote(t *testing.T) {
	w := noteWatch("a", userNote(runEndOld))
	w.AnsweredNoteAt = runEndOld
	w.Quiet = &QuietStreak{Kinds: map[string]int{"agent_aged": 2}, Keys: []string{"agent:waiting"}, At: runEndStart}
	e := runEndEnv(t, w)

	e.run()
	if err := AddNote(e.path, "a", ByChat, "later"); err != nil {
		t.Fatal(err)
	}
	got := e.watch("a")
	if got.AnsweredNoteAt != runEndOld {
		t.Errorf("answered_note_at = %q, want %q", got.AnsweredNoteAt, runEndOld)
	}
	if !reflect.DeepEqual(got.Quiet, w.Quiet) {
		t.Errorf("quiet = %+v, want %+v", got.Quiet, w.Quiet)
	}
}

func TestWatchYAMLOrderPlacesWrapperFieldsAfterReported(t *testing.T) {
	w := noteWatch("a")
	w.Reported = []string{"done"}
	w.AnsweredNoteAt = runEndOld
	w.Quiet = &QuietStreak{Kinds: map[string]int{"agent_aged": 1}, At: runEndStart}
	e := runEndEnv(t, w)
	data, err := os.ReadFile(e.path)
	if err != nil {
		t.Fatal(err)
	}
	raw := string(data)
	rep, ans, quiet, checked := strings.Index(raw, "reported:"), strings.Index(raw, "answered_note_at:"), strings.Index(raw, "quiet:"), strings.Index(raw, "checked_at:")
	if !(rep >= 0 && rep < ans && ans < quiet && quiet < checked) {
		t.Errorf("key order wrong (reported %d answered %d quiet %d checked_at %d):\n%s", rep, ans, quiet, checked, raw)
	}
}

func TestRecordRunEnd_AnswersInstructionsOnWatchesAndAttempts(t *testing.T) {
	e := runEndEnv(t, noteWatch("a", userNote(runEndOld)), noteWatch("untouched", userNote(runEndOld)))
	e.seedAttempts(Attempt{
		ID: AttemptID(checkTestServer, "SHL-22"), Workspace: checkTestServer, IssueKey: "SHL-22",
		Notes: []Note{userNote(runEndOld)}, Escalated: map[string]interface{}{}, AddedAt: checkAdded, UpdatedAt: checkAdded,
	})
	if err := RecordRunEnd(e.path, runEndStart, []RunItemResult{
		{ID: "a", Kinds: []string{"note"}},
		{ID: "plan:chk:SHL-22", Kinds: []string{"note"}},
	}); err != nil {
		t.Fatal(err)
	}
	if got := e.watch("a").AnsweredNoteAt; got != runEndOld {
		t.Errorf("a.answered_note_at = %q, want %q", got, runEndOld)
	}
	if got := e.attempt("plan:chk:SHL-22").AnsweredNoteAt; got != runEndOld {
		t.Errorf("attempt.answered_note_at = %q, want %q", got, runEndOld)
	}
	if got := e.watch("untouched").AnsweredNoteAt; got != "" {
		t.Errorf("an item outside the judgment set was answered: %q", got)
	}
}

func TestRecordRunEnd_InstructionWrittenDuringTheRunStaysPending(t *testing.T) {
	e := runEndEnv(t, noteWatch("a", userNote(runEndOld), Note{At: runEndMid, By: ByChat, Text: "during"}))
	if err := RecordRunEnd(e.path, runEndStart, []RunItemResult{{ID: "a", Kinds: []string{"note"}}}); err != nil {
		t.Fatal(err)
	}
	if got := e.watch("a").AnsweredNoteAt; got != runEndOld {
		t.Errorf("answered_note_at = %q, want %s", got, runEndOld)
	}
	if at, ok := PendingInstruction(e.watch("a").Notes); !ok || at != runEndMid {
		t.Errorf("pending = %q %v, want mid-run note", at, ok)
	}
}

func TestRecordRunEnd_NeverMovesAnsweredBackwards(t *testing.T) {
	w := noteWatch("a", userNote(runEndOld))
	w.AnsweredNoteAt = "2026-12-02T09:30:00Z"
	e := runEndEnv(t, w)
	if err := RecordRunEnd(e.path, runEndStart, []RunItemResult{{ID: "a", Kinds: []string{"note"}}}); err != nil {
		t.Fatal(err)
	}
	if got := e.watch("a").AnsweredNoteAt; got != "2026-12-02T09:30:00Z" {
		t.Errorf("answered_note_at moved to %q", got)
	}
}

func TestRecordRunEnd_QuietStreakAccumulatesResetsAndClears(t *testing.T) {
	w := noteWatch("a")
	w.Reported = []string{"agent:waiting"}
	e := runEndEnv(t, w)

	if err := RecordRunEnd(e.path, runEndStart, []RunItemResult{{ID: "a", Kinds: []string{"agent_state"}}}); err != nil {
		t.Fatal(err)
	}
	if err := RecordRunEnd(e.path, runEndMid, []RunItemResult{{ID: "a", Kinds: []string{"agent_state"}}}); err != nil {
		t.Fatal(err)
	}
	got := e.watch("a")
	if got.Quiet == nil || got.Quiet.Kinds["agent_state"] != 2 {
		t.Fatalf("quiet = %+v, want count 2", got.Quiet)
	}

	// Active run clears streak.
	if err := RecordRunEnd(e.path, "2026-12-02T10:10:00Z", []RunItemResult{{ID: "a", Kinds: []string{"agent_state"}, Active: true}}); err != nil {
		t.Fatal(err)
	}
	if e.watch("a").Quiet != nil {
		t.Errorf("expected quiet streak cleared after active run, got %+v", e.watch("a").Quiet)
	}
}
