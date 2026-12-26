package operator

import (
	"context"
)

// Helpers exported for internal/autopilot, internal/operatorloop, and cmd/xk.

// ErrNoWrite, returned from a Mutate callback, releases the lock without
// writing the file.
var ErrNoWrite = errNoWrite

// WatchDone reports whether the watch is done: a persisted done_at, or its
// done_when holding against the last observed fields.
func WatchDone(w Watch) bool { return watchDone(w) }

// ScopeString reads a string scope value ("" for absent, null or non-string).
func ScopeString(scope map[string]interface{}, key string) string { return scopeString(scope, key) }

// ScopePRNumber renders scope.pr as the PR-number argv token ("" when unset).
func ScopePRNumber(scope map[string]interface{}) string { return scopePRNumber(scope) }

// NowRFC3339 is the store's timestamp source.
func NowRFC3339() string { return nowRFC3339() }

// ValidMergeMode reports whether mode is one of MergeModes.
func ValidMergeMode(mode string) bool { return validMergeMode(mode) }

// BuiltInCompleted is the pane completion predicate: at the terminus (or past
// stop_stage) with the stage finished.
func BuiltInCompleted(stopStage, stage, displayState string) bool {
	return builtInCompleted(stopStage, stage, displayState)
}

// AppendNoteSlice validates and appends a note to notes, pruning past NoteCap.
// Callers batching multiple changes in one Mutate use this directly.
func AppendNoteSlice(notes *[]Note, by, text string) error {
	trimmed, err := validateNote(by, text)
	if err != nil {
		return err
	}
	*notes = append(*notes, Note{At: nowRFC3339(), By: by, Text: trimmed})
	if len(*notes) > NoteCap {
		*notes = append([]Note(nil), (*notes)[len(*notes)-NoteCap:]...)
	}
	return nil
}

// PaneInfo is one pane of the server snapshot: tmux's own facts plus the fab
// tier derived from the pane's cwd.
type PaneInfo struct {
	PaneID       string
	Cwd          string
	Command      string
	AgentState   string
	Change       string
	Stage        string
	DisplayState string
}

// SnapshotPanes lists every pane of the named server. A dead server is an
// error, never an empty snapshot.
func SnapshotPanes(ctx context.Context, server string) (map[string]PaneInfo, error) {
	rows, err := paneSnapshotFn(ctx, server)
	if err != nil {
		return nil, err
	}
	out := make(map[string]PaneInfo, len(rows))
	for id, r := range rows {
		out[id] = PaneInfo{
			PaneID: r.PaneID, Cwd: r.Cwd, Command: r.Command, AgentState: r.AgentState.String(),
			Change: r.Change, Stage: r.Stage, DisplayState: r.DisplayState,
		}
	}
	return out, nil
}
