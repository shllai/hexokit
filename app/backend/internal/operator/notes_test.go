package operator

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func noteFixture(t *testing.T) string {
	t.Helper()
	path := seededState(t, "")
	stubSeams(t)
	mustAdd(t, path, AddSpec{ID: "n1", Kind: WatchKindNote, Text: "seed", TextSet: true})
	return path
}

func TestAddNote_AppendsInOrderAndTouchesUpdatedAt(t *testing.T) {
	path := noteFixture(t)
	stubClock(t)
	before := watchItem(t, path, "n1")

	if err := AddNote(path, "n1", ByChat, "  second note \n"); err != nil {
		t.Fatal(err)
	}
	w := watchItem(t, path, "n1")
	if len(w.Notes) != 2 {
		t.Fatalf("notes = %+v", w.Notes)
	}
	last := w.Notes[1]
	if last.By != ByChat || last.Text != "second note" {
		t.Errorf("note = %+v, want chat/%q (trimmed)", last, "second note")
	}
	if _, err := time.Parse(time.RFC3339, last.At); err != nil {
		t.Errorf("note at %q not RFC3339", last.At)
	}
	if w.UpdatedAt == before.UpdatedAt || w.UpdatedAt != last.At {
		t.Errorf("updated_at = %s, want bumped to the note's at %s", w.UpdatedAt, last.At)
	}
}

func TestAddNote_PrunesOldestPastTheCap(t *testing.T) {
	path := noteFixture(t)
	for i := 1; i < NoteCap; i++ {
		if err := AddNote(path, "n1", ByUser, fmt.Sprintf("note %d", i)); err != nil {
			t.Fatal(err)
		}
	}
	w := watchItem(t, path, "n1")
	if len(w.Notes) != NoteCap || w.Notes[0].Text != "seed" {
		t.Fatalf("setup: %d notes, first %q", len(w.Notes), w.Notes[0].Text)
	}

	if err := AddNote(path, "n1", ByUser, "the 51st"); err != nil {
		t.Fatal(err)
	}
	w = watchItem(t, path, "n1")
	if len(w.Notes) != NoteCap {
		t.Fatalf("notes = %d, want the %d cap", len(w.Notes), NoteCap)
	}
	if w.Notes[0].Text != "note 1" {
		t.Errorf("oldest = %q, want the seed pruned", w.Notes[0].Text)
	}
	if w.Notes[NoteCap-1].Text != "the 51st" {
		t.Errorf("newest = %q, want the 51st last", w.Notes[NoteCap-1].Text)
	}
}

func TestAddNote_RuneCap(t *testing.T) {
	path := noteFixture(t)

	if err := AddNote(path, "n1", ByUser, strings.Repeat("é", NoteTextCap)); err != nil {
		t.Fatalf("a %d-rune note was rejected: %v", NoteTextCap, err)
	}
	err := AddNote(path, "n1", ByUser, strings.Repeat("x", NoteTextCap+1))
	wantErr(t, err, "over the 1000-character cap")
	if !isInvalid(err) {
		t.Error("an over-length note must be a usage error")
	}
	for _, n := range watchItem(t, path, "n1").Notes {
		if strings.Count(n.Text, "x") > 0 {
			t.Error("an over-length note was stored (or truncated)")
		}
	}
}

func TestAddNote_ValidatesAuthorAndText(t *testing.T) {
	path := noteFixture(t)
	for _, tc := range []struct {
		by, text, want string
	}{
		{"robot", "hi", `invalid --by "robot"`},
		{"", "hi", "invalid --by"},
		{ByUser, "   \n\t", "must not be empty"},
		{ByUser, "", "must not be empty"},
	} {
		err := AddNote(path, "n1", tc.by, tc.text)
		wantErr(t, err, tc.want)
		if !isInvalid(err) {
			t.Errorf("AddNote(%q, %q): want a usage error", tc.by, tc.text)
		}
	}
	if got := len(watchItem(t, path, "n1").Notes); got != 1 {
		t.Errorf("notes = %d after rejected appends, want 1", got)
	}
	wantErr(t, AddNote(path, "zz", ByUser, "hi"), "no tracked item zz")
}

func TestNotes_AttachToAttemptsAndWatches(t *testing.T) {
	path := seededState(t, seedShell)
	if err := Mutate(path, func(st *State) error {
		st.Attempts = append(st.Attempts, Attempt{
			ID: AttemptID("ws", "SHL-22"), Workspace: "ws", IssueKey: "SHL-22",
			Escalated: map[string]interface{}{}, AddedAt: "2026-12-26T00:00:00Z", UpdatedAt: "2026-12-26T00:00:00Z",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := AddNote(path, "pr-1", ByRun, "ran the probe by hand"); err != nil {
		t.Fatal(err)
	}
	if err := AddNote(path, "plan:ws:SHL-22", ByChat, "check PR"); err != nil {
		t.Fatal(err)
	}
	if got := watchItem(t, path, "pr-1").Notes; len(got) != 1 || got[0].By != ByRun {
		t.Errorf("watch notes = %+v", got)
	}
	if got := mustLoad(t, path).Attempts[0].Notes; len(got) != 1 || got[0].By != ByChat {
		t.Errorf("attempt notes = %+v", got)
	}
}

func TestRemove_TakesTheNotesWithTheWatch(t *testing.T) {
	path := noteFixture(t)
	if err := Remove(path, "n1"); err != nil {
		t.Fatal(err)
	}
	if st := mustLoad(t, path); len(st.Watches) != 0 {
		t.Errorf("watches = %+v", st.Watches)
	}
}

func TestSchemaHasNoTextOrClockOverride(t *testing.T) {
	path := noteFixture(t)
	st := mustLoad(t, path)
	out, err := st.marshal()
	if err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"clock_override", "\n    text:"} {
		if strings.Contains(string(out), banned) {
			t.Errorf("serialized state contains %q:\n%s", banned, out)
		}
	}
	if !strings.Contains(string(out), "notes:") {
		t.Errorf("serialized state lacks notes:\n%s", out)
	}
}
