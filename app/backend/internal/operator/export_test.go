package operator

import (
	"testing"
)

func TestAppendNoteSlice_EnforcesCap(t *testing.T) {
	var notes []Note
	for i := 0; i < NoteCap+3; i++ {
		if err := AppendNoteSlice(&notes, ByRun, "entry"); err != nil {
			t.Fatal(err)
		}
	}
	if len(notes) != NoteCap {
		t.Fatalf("len(notes) = %d, want %d", len(notes), NoteCap)
	}
}
