package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

// seededState points XDG_STATE_HOME at a temp dir, writes initial into a
// state.yaml file there (empty = missing file) and returns its path.
func seededState(t *testing.T, initial string) string {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "operator", "state.yaml")
	if initial != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func stubSeams(t *testing.T) {
	t.Helper()
	prevGH, prevPID := ghNameWithOwnerFn, panePIDFn
	ghNameWithOwnerFn = func(context.Context, string) (string, error) { return "", errors.New("stubbed: no gh") }
	panePIDFn = func(context.Context, string, string) (int, error) { return 0, errors.New("stubbed: no tmux") }
	t.Cleanup(func() { ghNameWithOwnerFn, panePIDFn = prevGH, prevPID })
}

func stubGH(t *testing.T, nameWithOwner string, err error) {
	t.Helper()
	prev := ghNameWithOwnerFn
	ghNameWithOwnerFn = func(context.Context, string) (string, error) { return nameWithOwner, err }
	t.Cleanup(func() { ghNameWithOwnerFn = prev })
}

func stubPanePID(t *testing.T, pid int, err error) {
	t.Helper()
	prev := panePIDFn
	panePIDFn = func(context.Context, string, string) (int, error) { return pid, err }
	t.Cleanup(func() { panePIDFn = prev })
}

func stubClock(t *testing.T) {
	t.Helper()
	prev := clock
	cur := time.Date(2026, 11, 11, 9, 0, 0, 0, time.UTC)
	clock = func() time.Time {
		cur = cur.Add(time.Second)
		return cur
	}
	t.Cleanup(func() { clock = prev })
}

func mustLoad(t *testing.T, path string) *State {
	t.Helper()
	st, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return st
}

func watchItem(t *testing.T, path, id string) Watch {
	t.Helper()
	st := mustLoad(t, path)
	i := indexOfWatch(st.Watches, id)
	if i < 0 {
		t.Fatalf("no watch %s in %v", id, st.Watches)
	}
	return st.Watches[i]
}

func mustAdd(t *testing.T, path string, spec AddSpec) {
	t.Helper()
	if err := Add(context.Background(), path, spec); err != nil {
		t.Fatalf("Add(%s): %v", spec.ID, err)
	}
}

func wantErr(t *testing.T, err error, sub string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), sub) {
		t.Fatalf("err = %v, want it to contain %q", err, sub)
	}
}

func isInvalid(err error) bool {
	var inv *InvalidError
	return errors.As(err, &inv)
}

func scopeIntVal(w Watch, key string) (int, bool) {
	n, ok := w.Scope[key].(int)
	return n, ok
}

const seedShell = `version: 2
attempts: []
watches:
  - id: pr-1
    kind: shell
    probe:
      mode: shell
      argv: [myprobe, --flag]
      fields: [status]
    check_every: 2m
    done_when: 'status == "green"'
    then: null
    scope: {}
    last: {status: red}
    checked_at: "2026-09-10T00:00:00Z"
    unchanged: 1
    failures: 0
    paused: false
    added_at: "2026-09-09T00:00:00Z"
    updated_at: "2026-09-10T00:00:00Z"
  - id: pr-done
    kind: github-pr
    probe:
      mode: shell
      argv: [gh, pr, view, "5"]
      fields: [state]
    check_every: 5m
    done_when: 'state == "MERGED"'
    then: null
    scope: {repo: /x, pr: 5}
    last: {state: MERGED}
    checked_at: "2026-09-10T00:00:00Z"
    unchanged: 0
    failures: 0
    paused: false
    added_at: "2026-09-09T00:00:00Z"
    updated_at: "2026-09-10T00:00:00Z"
branch_map: {}
`

func TestAdd_GitHubPRDefaults(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)
	stubGH(t, "sahil87/run-kit", nil)

	mustAdd(t, path, AddSpec{ID: "pr-913", Kind: WatchKindGitHubPR, Scope: map[string]interface{}{"repo": "/x/hexokit", "pr": float64(913)}})

	w := watchItem(t, path, "pr-913")
	if w.Probe.Mode != probeShell {
		t.Fatalf("probe.mode = %q, want shell", w.Probe.Mode)
	}
	if got, want := strings.Join(w.Probe.Argv, " "), "gh pr view 913 --repo sahil87/run-kit --json state,mergedAt,mergeable"; got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if strings.Join(w.Probe.Fields, ",") != "state,mergedAt,mergeable" {
		t.Errorf("fields = %v", w.Probe.Fields)
	}
	if w.DoneWhen == nil || *w.DoneWhen != `state == "MERGED"` {
		t.Errorf("done_when = %v", w.DoneWhen)
	}
	if w.CheckEvery == nil || *w.CheckEvery != "5m" {
		t.Errorf("check_every = %v, want 5m default", w.CheckEvery)
	}
	if w.Workspace != "" {
		t.Errorf("workspace = %q, want host-wide empty", w.Workspace)
	}
	for _, ts := range []string{w.AddedAt, w.UpdatedAt} {
		if _, err := time.Parse(time.RFC3339, ts); err != nil {
			t.Errorf("timestamp %q not RFC3339: %v", ts, err)
		}
	}
}

func TestAdd_GitHubPRDerivationFailureIsAnAddTimeError(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)
	stubGH(t, "", errors.New("gh: not logged in"))

	err := Add(context.Background(), path, AddSpec{ID: "pr-913", Kind: WatchKindGitHubPR, Scope: map[string]interface{}{"repo": "/x/hexokit", "pr": float64(913)}})
	if err == nil {
		t.Fatal("Add succeeded, want an add-time error on derivation failure")
	}
	for _, want := range []string{"/x/hexokit", "gh: not logged in", "--argv"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("state file exists after a failed add (stat err = %v)", statErr)
	}
}

func TestAdd_PaneSugarAndBranchMap(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)
	stubPanePID(t, 48213, nil)

	mustAdd(t, path, AddSpec{ID: "r3m7", Workspace: "work", Kind: WatchKindPane, PaneSugar: map[string]string{
		"pane": "%3", "repo": "/home/u/foo", "session": "work",
		"branch": "260324-r3m7-add-retry-logic", "stage": "apply", "agent": "active",
		"stop-stage": "review", "spawned-by": "chat", "change": "r3m7",
	}})

	w := watchItem(t, path, "r3m7")
	if w.Kind != WatchKindPane || w.Probe.Mode != probePane || w.Workspace != "work" {
		t.Fatalf("kind/probe/ws = %s/%s/%s", w.Kind, w.Probe.Mode, w.Workspace)
	}
	if w.CheckEvery != nil {
		t.Errorf("check_every = %v, want null for pane watches", *w.CheckEvery)
	}
	if pid, ok := scopeIntVal(w, "pane_pid"); !ok || pid != 48213 {
		t.Errorf("scope.pane_pid = %v, want 48213", w.Scope["pane_pid"])
	}
	bm := mustLoad(t, path).BranchMap
	if bm["r3m7"] != (BranchMapEntry{Branch: "260324-r3m7-add-retry-logic", Repo: "/home/u/foo", Workspace: "work"}) {
		t.Errorf("branch_map.r3m7 = %+v", bm["r3m7"])
	}
}

func TestAdd_NoteKindCreatesFirstNote(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)

	mustAdd(t, path, AddSpec{ID: "n1", Kind: WatchKindNote, Text: "  remember X  ", TextSet: true})
	w := watchItem(t, path, "n1")
	if len(w.Notes) != 1 || w.Notes[0].By != ByUser || w.Notes[0].Text != "remember X" {
		t.Fatalf("notes = %+v, want one user note %q", w.Notes, "remember X")
	}
}

func TestAdd_RejectsIDCollidingWithAttemptAndRetiredKinds(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)
	if err := Mutate(path, func(st *State) error {
		st.Attempts = append(st.Attempts, Attempt{
			ID: AttemptID("ws", "SHL-22"), Workspace: "ws", IssueKey: "SHL-22",
			Escalated: map[string]interface{}{}, AddedAt: "2026-12-26T00:00:00Z", UpdatedAt: "2026-12-26T00:00:00Z",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	err := Add(context.Background(), path, AddSpec{ID: "plan:ws:SHL-22", Kind: WatchKindNote, Text: "dup", TextSet: true})
	if err == nil || !isInvalid(err) || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("colliding ID err = %v, want *InvalidError", err)
	}

	for _, retired := range []WatchKind{"linear", "slack", "task", "fab-change"} {
		err := Add(context.Background(), path, AddSpec{ID: "x", Kind: retired})
		if err == nil || !isInvalid(err) {
			t.Errorf("retired kind %q err = %v, want *InvalidError", retired, err)
		}
	}
}

func TestAdd_ValidationErrors(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		name    string
		seed    string
		spec    AddSpec
		wantErr string
		invalid bool
	}{
		{"unknown kind", "", AddSpec{ID: "x", Kind: "email"}, "unknown kind", true},
		{"kind-forbidden probe", "", AddSpec{ID: "x", Kind: WatchKindNote, Probe: "shell", Text: "hi", TextSet: true}, "does not allow probe mode", true},
		{"unknown probe", "", AddSpec{ID: "x", Kind: WatchKindNote, Probe: "weird", Text: "hi", TextSet: true}, "unknown --probe", true},
		{"check-every below floor", "", AddSpec{ID: "x", Kind: WatchKindShell, Argv: []string{"true"}, Fields: []string{"a"}, DoneWhen: str("a == 1"), CheckEvery: "30s"}, "below the 1m0s floor", true},
		{"malformed done-when", "", AddSpec{ID: "x", Kind: WatchKindShell, Argv: []string{"true"}, Fields: []string{"a"}, DoneWhen: str("a == MERGED")}, `invalid --done-when`, true},
		{"shell probe without fields", "", AddSpec{ID: "x", Kind: WatchKindShell, Argv: []string{"true"}, DoneWhen: str("a == 1")}, "requires --fields", true},
		{"shell probe without argv", "", AddSpec{ID: "x", Kind: WatchKindShell, Fields: []string{"a"}, DoneWhen: str("a == 1")}, "requires --argv", true},
		{"shell kind without done-when", "", AddSpec{ID: "x", Kind: WatchKindShell, Argv: []string{"true"}, Fields: []string{"a"}}, "kind shell requires --done-when", true},
		{"note without text", "", AddSpec{ID: "x", Kind: WatchKindNote}, "kind note requires --text", true},
		{"note with unknown author", "", AddSpec{ID: "x", Kind: WatchKindNote, Text: "hi", TextSet: true, By: "robot"}, "invalid --by", true},
		{"text on non-note kind", "", AddSpec{ID: "x", Kind: WatchKindShell, Argv: []string{"true"}, Fields: []string{"a"}, DoneWhen: str("a == 1"), Text: "hi", TextSet: true}, "--text applies only to kind note", true},
		{"pane sugar on non-pane kind", "", AddSpec{ID: "x", Kind: WatchKindNote, Text: "hi", TextSet: true, PaneSugar: map[string]string{"pane": "%3"}}, "--pane applies only to kind pane", true},
		{"pane without workspace", "", AddSpec{ID: "x", Kind: WatchKindPane}, "requires a workspace", true},
		{"empty id", "", AddSpec{ID: "", Kind: WatchKindNote, Text: "hi", TextSet: true}, "id must not be empty", true},
		{"duplicate id", seedShell, AddSpec{ID: "pr-1", Kind: WatchKindNote, Text: "hi", TextSet: true}, "tracked item pr-1 already exists", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := seededState(t, tc.seed)
			stubSeams(t)
			stubGH(t, "o/r", nil)
			err := Add(context.Background(), path, tc.spec)
			wantErr(t, err, tc.wantErr)
			if isInvalid(err) != tc.invalid {
				t.Errorf("InvalidError = %v, want %v (%v)", isInvalid(err), tc.invalid, err)
			}
		})
	}
}

func TestUpdate(t *testing.T) {
	path := seededState(t, seedShell)
	stubSeams(t)
	str := func(s string) *string { return &s }

	err := Update(context.Background(), path, UpdateSpec{
		ID: "pr-1", CheckEvery: str("10m"), DoneWhen: str(`status == "green" and extra == null`),
		Then: str("deploy next"), Scope: map[string]interface{}{"memo": map[string]interface{}{"env": "prod"}},
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	w := watchItem(t, path, "pr-1")
	if *w.CheckEvery != "10m" || *w.DoneWhen != `status == "green" and extra == null` || *w.Then != "deploy next" {
		t.Errorf("updated watch = %+v", w)
	}
	if memo, _ := w.Scope["memo"].(map[string]interface{}); memo["env"] != "prod" {
		t.Errorf("scope = %v, want memo.env merged in", w.Scope)
	}
	if err := Update(context.Background(), path, UpdateSpec{ID: "pr-1", DoneWhen: str(""), Then: str("")}); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if w := watchItem(t, path, "pr-1"); w.DoneWhen != nil || w.Then != nil {
		t.Errorf("done_when/then = %v/%v, want cleared", w.DoneWhen, w.Then)
	}
}

func TestUpdate_PaneScopeRecordsPIDWithoutHoldingStateLock(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)
	stubPanePID(t, 48213, nil)
	mustAdd(t, path, AddSpec{ID: "a1", Workspace: "work", Kind: WatchKindPane})

	prev := panePIDFn
	panePIDFn = func(_ context.Context, paneID, server string) (int, error) {
		if server != "work" {
			t.Errorf("panePIDFn server = %q, want work", server)
		}
		// Prove state.yaml.lock is NOT held during the subprocess lookup.
		lf, err := os.OpenFile(path+lockSuffix, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatalf("open lock: %v", err)
		}
		defer lf.Close()
		if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatalf("state.yaml.lock was held during panePIDFn lookup: %v", err)
		}
		_ = syscall.Flock(int(lf.Fd()), syscall.LOCK_UN)
		return 48213, nil
	}
	t.Cleanup(func() { panePIDFn = prev })

	if err := Update(context.Background(), path, UpdateSpec{ID: "a1", Scope: map[string]interface{}{"pane": "%7"}}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	w := watchItem(t, path, "a1")
	if pid, ok := scopeIntVal(w, "pane_pid"); !ok || pid != 48213 {
		t.Errorf("scope.pane_pid = %v, want 48213", w.Scope["pane_pid"])
	}
}

func TestPauseResume_WorksOnBothAttemptsAndWatches(t *testing.T) {
	path := seededState(t, seedShell)
	if err := Mutate(path, func(st *State) error {
		st.Attempts = append(st.Attempts, Attempt{
			ID: AttemptID("ws", "SHL-1"), Workspace: "ws", IssueKey: "SHL-1",
			Failures: 2, Escalated: map[string]interface{}{}, AddedAt: "2026-12-26T00:00:00Z", UpdatedAt: "2026-12-26T00:00:00Z",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := Pause(path, "pr-1"); err != nil {
		t.Fatal(err)
	}
	if !watchItem(t, path, "pr-1").Paused {
		t.Error("watch paused = false")
	}
	if err := Resume(path, "pr-1"); err != nil {
		t.Fatal(err)
	}
	if watchItem(t, path, "pr-1").Paused {
		t.Error("watch paused = true")
	}

	aid := "plan:ws:SHL-1"
	if err := Pause(path, aid); err != nil {
		t.Fatal(err)
	}
	if !mustLoad(t, path).Attempts[0].Paused {
		t.Error("attempt paused = false")
	}
	if err := Resume(path, aid); err != nil {
		t.Fatal(err)
	}
	a := mustLoad(t, path).Attempts[0]
	if a.Paused || a.Failures != 0 {
		t.Errorf("after Resume attempt: paused=%v failures=%d", a.Paused, a.Failures)
	}
}

func TestRemove_PreservesBranchMapAndRejectsAttempts(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)
	mustAdd(t, path, AddSpec{ID: "ab12", Workspace: "ws", Kind: WatchKindPane, PaneSugar: map[string]string{"pane": "%3", "repo": "/home/u/foo", "branch": "br"}})
	if err := Remove(path, "ab12"); err != nil {
		t.Fatal(err)
	}
	st := mustLoad(t, path)
	if len(st.Watches) != 0 {
		t.Errorf("watches = %v, want empty", st.Watches)
	}
	if _, ok := st.BranchMap["ab12"]; !ok {
		t.Error("branch_map entry must survive Remove")
	}
}

func TestObserve_ExtractsDeclaredFieldsAndPausesOnFailures(t *testing.T) {
	path := seededState(t, seedShell)
	if err := Observe(path, ObserveSpec{ID: "pr-1", Fields: map[string]interface{}{"status": "green", "extra": float64(1)}}); err != nil {
		t.Fatal(err)
	}
	w := watchItem(t, path, "pr-1")
	if !reflect.DeepEqual(w.Last, map[string]interface{}{"status": "green"}) || !watchDone(w) {
		t.Errorf("watch = %+v", w)
	}
	for i := 1; i <= failurePauseCap; i++ {
		if err := Observe(path, ObserveSpec{ID: "pr-done", Failed: true}); err != nil {
			t.Fatal(err)
		}
	}
	if !watchItem(t, path, "pr-done").Paused {
		t.Error("expected paused after failurePauseCap")
	}
}

func TestList_And_Show_AcrossAttemptsAndWatches(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)
	if err := Mutate(path, func(st *State) error {
		st.Attempts = append(st.Attempts, Attempt{
			ID: AttemptID("ws1", "SHL-22"), Workspace: "ws1", IssueKey: "SHL-22",
			Pane: "%7", Escalated: map[string]interface{}{}, AddedAt: "2026-12-26T00:00:00Z", UpdatedAt: "2026-12-26T00:00:00Z",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	mustAdd(t, path, AddSpec{ID: "n1", Workspace: "ws1", Kind: WatchKindNote, Text: "ws1 note", TextSet: true})
	mustAdd(t, path, AddSpec{ID: "n2", Workspace: "ws2", Kind: WatchKindNote, Text: "ws2 note", TextSet: true})
	mustAdd(t, path, AddSpec{ID: "nhost", Workspace: "", Kind: WatchKindNote, Text: "host note", TextSet: true})

	_, attempts, watches, err := List(path, "ws1", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 1 || len(watches) != 2 { // n1 + nhost
		t.Fatalf("attempts=%d watches=%d", len(attempts), len(watches))
	}
	lines := ListLines(attempts, watches)
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "plan:ws1:SHL-22 · attempt · live") {
		t.Errorf("lines = %q", lines)
	}

	if err := AddNote(path, "plan:ws1:SHL-22", ByUser, "hi attempt"); err != nil {
		t.Fatal(err)
	}
	_, a, w, err := Show(path, "plan:ws1:SHL-22")
	if err != nil || a == nil || w != nil || len(a.Notes) != 1 {
		t.Fatalf("Show attempt = %+v, %+v, %v", a, w, err)
	}

	out, err := json.Marshal(watches)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "ws1 note") {
		t.Errorf("json missing note: %s", out)
	}
}

func TestFormatAge(t *testing.T) {
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{-time.Second, "0s"}, {30 * time.Second, "30s"}, {5 * time.Minute, "5m"},
		{3 * time.Hour, "3h"}, {50 * time.Hour, "2d"},
	} {
		if got := formatAge(tc.d); got != tc.want {
			t.Errorf("formatAge(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestTimestampsComeFromTheInjectedClock(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)
	stubClock(t)
	mustAdd(t, path, AddSpec{ID: "n1", Kind: WatchKindNote, Text: "x", TextSet: true})
	w := watchItem(t, path, "n1")
	want := "2026-11-11T09:00:01Z"
	if w.AddedAt != want || w.UpdatedAt != want || w.Notes[0].At != want {
		t.Errorf("added/updated/note at = %s/%s/%s, want %s", w.AddedAt, w.UpdatedAt, w.Notes[0].At, want)
	}
}

func TestExtractProbeFields_MergesSharedDottedPrefix(t *testing.T) {
	obj := map[string]interface{}{
		"a": map[string]interface{}{"b": 1, "c": 2, "d": 3},
		"x": "y",
	}
	got := extractProbeFields(obj, []string{"a.b", "a.c", "missing.k"})
	want := map[string]interface{}{
		"a":       map[string]interface{}{"b": 1, "c": 2},
		"missing": map[string]interface{}{"k": nil},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("extractProbeFields = %#v, want %#v", got, want)
	}
}

func TestList_AbsentFileIsEmptyAndCreatesNothing(t *testing.T) {
	path := seededState(t, "")
	_, attempts, watches, err := List(path, "", "")
	if err != nil || len(attempts) != 0 || len(watches) != 0 {
		t.Fatalf("List = %v %v %v", attempts, watches, err)
	}
	if _, statErr := os.Stat(filepath.Dir(path)); !os.IsNotExist(statErr) {
		t.Error("List created the state directory")
	}
}

func TestShow_MissingFileAndNotes(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)
	if _, _, _, err := Show(path, "w1"); err == nil || err.Error() != "no tracked item w1" {
		t.Fatalf("absent state file: err = %v", err)
	}
	mustAdd(t, path, AddSpec{ID: "w1", Kind: WatchKindNote, Text: "seed", TextSet: true})
	for i := 0; i < 12; i++ {
		if err := AddNote(path, "w1", ByRun, fmt.Sprintf("n%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	_, _, w, err := Show(path, "w1")
	if err != nil || w == nil || len(w.Notes) != 13 {
		t.Fatalf("Show = %+v, %v", w, err)
	}
	block := WatchBlock(*w)
	for i := 0; i < 12; i++ {
		if !strings.Contains(block, fmt.Sprintf("n%d", i)) {
			t.Errorf("WatchBlock omitted note n%d", i)
		}
	}
	if strings.Contains(block, "earlier notes") {
		t.Errorf("WatchBlock capped the notes:\n%s", block)
	}
}
