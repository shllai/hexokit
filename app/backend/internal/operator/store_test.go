package operator

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestHostStatePath(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/x")
	got, err := HostStatePath()
	if err != nil {
		t.Fatal(err)
	}
	if want := "/x/hexokit/operator/state.yaml"; got != want {
		t.Errorf("HostStatePath = %q, want %q", got, want)
	}
}

func TestLoad_MissingFileIsEmptyAndWritesNothing(t *testing.T) {
	path := seededState(t, "")
	st, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Version != StateVersion || len(st.Attempts) != 0 || len(st.Watches) != 0 || len(st.BranchMap) != 0 {
		t.Errorf("state = %+v, want empty version 2", st)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Error("Load created the file")
	}
	if _, statErr := os.Stat(path + lockSuffix); !os.IsNotExist(statErr) {
		t.Error("Load took a lock")
	}
}

func TestLoad_UnparsableFileErrorsNamingThePath(t *testing.T) {
	path := seededState(t, "watches: [unclosed\n")
	_, err := Load(path)
	wantErr(t, err, path)
	wantErr(t, err, "cannot parse")
	before, _ := os.ReadFile(path)
	wantErr(t, Pause(path, "x"), path)
	if after, _ := os.ReadFile(path); string(before) != string(after) {
		t.Error("an unparsable file was rewritten")
	}
}

func TestLoad_EmptyFileIsEmptyState(t *testing.T) {
	path := seededState(t, "\n")
	st, err := Load(path)
	if err != nil || len(st.Watches) != 0 || len(st.Attempts) != 0 {
		t.Fatalf("Load = %+v, %v", st, err)
	}
}

func TestMutate_UnknownTopLevelKeysSurviveAndInSectionDriftIsDropped(t *testing.T) {
	seed := `version: 2
tick_count: 9
operator_hint: keep me
attempts: []
watches:
  - id: a
    kind: note
    probe: {mode: none}
    invented_field: gone
    scope: {}
    last: {}
    added_at: "2026-09-09T00:00:00Z"
    updated_at: "2026-09-09T00:00:00Z"
branch_map:
  a: {branch: b, repo: /r, invented: gone}
`
	path := seededState(t, seed)
	if err := Pause(path, "a"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var data map[string]interface{}
	if err := yaml.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data["tick_count"] != 9 || data["operator_hint"] != "keep me" {
		t.Errorf("unknown top-level keys lost: %v", data)
	}
	if strings.Contains(string(raw), "invented") {
		t.Errorf("in-section drift survived the rewrite:\n%s", raw)
	}
	if !watchItem(t, path, "a").Paused {
		t.Error("the mutation itself was lost")
	}
}

func TestMutate_RoundTripsAttemptsAndWatches(t *testing.T) {
	path := seededState(t, "")
	am := true
	attempt := Attempt{
		ID:            AttemptID("host-operator", "SHL-22"),
		Workspace:     "host-operator",
		IssueKey:      "SHL-22",
		Group:         "hexokit",
		Repo:          "/src/hexokit",
		Runner:        RunnerFab,
		Deliverable:   DeliverablePR,
		StackStrategy: StackStrategyNone,
		AutoMerge:     &am,
		MergeMode:     MergeModeMergeAuto,
		Worktree:      "/src/hexokit.worktrees/plan-shl-22",
		Branch:        "plan-shl-22",
		BaseSHA:       "415b8a182",
		Pane:          "%42",
		PanePID:       12345,
		Session:       "hexokit",
		UpstreamResults: map[string]UpstreamResultSnapshot{
			"SHL-17": {Hash: "abc123", Summary: "D2"},
		},
		PR: &AttemptPR{
			Number:     1540,
			RepoNWO:    "shllai/hexokit",
			CheckEvery: "5m",
			DoneWhen:   `state == "MERGED"`,
			Then:       "merge-auto",
			Last:       map[string]interface{}{"state": "OPEN"},
		},
		Escalated: map[string]interface{}{},
		AddedAt:   "2026-12-26T17:20:00Z",
		UpdatedAt: "2026-12-26T17:25:00Z",
	}
	if err := Mutate(path, func(st *State) error {
		st.Attempts = append(st.Attempts, attempt)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := Add(t.Context(), path, AddSpec{
		ID:     "pr-99",
		Kind:   WatchKindGitHubPR,
		Scope:  map[string]interface{}{"pr": 99},
		Argv:   []string{"gh", "pr", "view", "99", "--repo", "shllai/hexokit", "--json", "state"},
		Fields: []string{"state"},
	}); err != nil {
		t.Fatal(err)
	}

	got := mustLoad(t, path)
	if len(got.Attempts) != 1 || len(got.Watches) != 1 {
		t.Fatalf("attempts=%d watches=%d", len(got.Attempts), len(got.Watches))
	}
	a := got.Attempts[0]
	if a.ID != "plan:host-operator:SHL-22" || a.PR == nil || a.PR.Number != 1540 || !reflect.DeepEqual(a.UpstreamResults, attempt.UpstreamResults) {
		t.Fatalf("roundtrip attempt = %+v", a)
	}
	if got.Watches[0].Workspace != "" {
		t.Errorf("host-wide watch workspace = %q, want empty", got.Watches[0].Workspace)
	}
}

func TestMutate_ModesAndSidecarLock(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)
	mustAdd(t, path, AddSpec{ID: "a", Kind: WatchKindNote, Text: "hi", TextSet: true})

	dirInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %v, want 0700", dirInfo.Mode().Perm())
	}
	for _, p := range []string{path, path + lockSuffix} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, want 0600", p, info.Mode().Perm())
		}
	}
}

func TestMutate_CreatesDirectoryWith0700WhenAbsent(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "hexokit", "operator", "s.yaml")
	if err := Mutate(path, func(*State) error { return nil }); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Errorf("dir mode = %v, want 0700", info.Mode().Perm())
	}
}

func TestMutate_FnErrorWritesNothing(t *testing.T) {
	path := seededState(t, seedShell)
	before, _ := os.ReadFile(path)
	boom := errors.New("boom")
	err := Mutate(path, func(st *State) error {
		st.Watches = nil
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if after, _ := os.ReadFile(path); string(before) != string(after) {
		t.Error("an fn error still wrote")
	}
	if err := Pause(path, "pr-1"); err != nil {
		t.Errorf("lock leaked after an fn error: %v", err)
	}
}

func TestMutate_RereadsInsideTheLock(t *testing.T) {
	path := seededState(t, seedShell)
	stale := mustLoad(t, path)
	if err := Pause(path, "pr-1"); err != nil {
		t.Fatal(err)
	}
	if err := Mutate(path, func(st *State) error {
		if !st.Watches[indexOfWatch(st.Watches, "pr-1")].Paused {
			t.Error("Mutate saw a stale state")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if stale.Watches[0].Paused {
		t.Fatal("test setup: the stale copy changed")
	}
}

func TestMutate_LockTimeoutErrorsAndWritesNothing(t *testing.T) {
	path := seededState(t, seedShell)
	prev := lockTimeout
	lockTimeout = 150 * time.Millisecond
	t.Cleanup(func() { lockTimeout = prev })

	lf, err := os.OpenFile(path+lockSuffix, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lf.Close()
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}

	before, _ := os.ReadFile(path)
	start := time.Now()
	err = Pause(path, "pr-1")
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
	wantErr(t, err, "state file busy")
	if elapsed := time.Since(start); elapsed < lockTimeout {
		t.Errorf("returned after %v, before the %v timeout", elapsed, lockTimeout)
	}
	if after, _ := os.ReadFile(path); string(before) != string(after) {
		t.Error("a busy lock still wrote")
	}

	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := Pause(path, "pr-1"); err != nil {
		t.Errorf("after release: %v", err)
	}
}

func TestMutate_DoesNotLockTheDataFile(t *testing.T) {
	path := seededState(t, seedShell)
	df, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer df.Close()
	if err := syscall.Flock(int(df.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if err := Pause(path, "pr-1"); err != nil {
		t.Fatalf("a lock on the data file blocked the writer: %v", err)
	}
}

func TestMutate_ConcurrentWritersLoseNothing(t *testing.T) {
	path := seededState(t, "")
	stubSeams(t)
	mustAdd(t, path, AddSpec{ID: "n1", Kind: WatchKindNote, Text: "first", TextSet: true})

	const writers = 8
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- AddNote(path, "n1", ByRun, strings.Repeat("x", i+1))
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("AddNote: %v", err)
		}
	}
	if got := len(watchItem(t, path, "n1").Notes); got != writers+1 {
		t.Errorf("notes = %d, want %d (a concurrent write was lost)", got, writers+1)
	}
}

const lastCheckSeed = `version: 2
last_check_at: "2026-11-11T08:00:00Z"
attempts: []
watches:
  - id: a
    kind: note
    probe: {mode: none}
    scope: {}
    last: {}
    reported: [done, pane_death]
    added_at: "2026-09-09T00:00:00Z"
    updated_at: "2026-09-09T00:00:00Z"
`

func TestLastCheckAt_TypedAndPreservedByOtherVerbs(t *testing.T) {
	path := seededState(t, lastCheckSeed)
	st := mustLoad(t, path)
	if st.LastCheckAt != "2026-11-11T08:00:00Z" {
		t.Fatalf("LastCheckAt = %q", st.LastCheckAt)
	}
	if _, extra := st.extra[keyLastCheck]; extra {
		t.Error("last_check_at leaked into the extra keys")
	}

	if err := AddNote(path, "a", ByUser, "hello"); err != nil {
		t.Fatal(err)
	}
	if got := mustLoad(t, path).LastCheckAt; got != "2026-11-11T08:00:00Z" {
		t.Errorf("LastCheckAt after another verb = %q, want it unchanged", got)
	}
	raw, _ := os.ReadFile(path)
	if strings.Count(string(raw), "last_check_at") != 1 {
		t.Errorf("last_check_at must appear exactly once:\n%s", raw)
	}
}

func TestLastCheckAt_OmittedWhenEmptyAndRoundTrips(t *testing.T) {
	path := seededState(t, "")
	if err := Mutate(path, func(st *State) error {
		st.Watches = append(st.Watches, Watch{ID: "n", Kind: WatchKindNote, Probe: ProbeSpec{Mode: probeNone}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "last_check_at") {
		t.Errorf("an empty LastCheckAt must not be written:\n%s", raw)
	}
	if err := Mutate(path, func(st *State) error { st.LastCheckAt = "2026-11-11T09:00:00Z"; return nil }); err != nil {
		t.Fatal(err)
	}
	if got := mustLoad(t, path).LastCheckAt; got != "2026-11-11T09:00:00Z" {
		t.Errorf("LastCheckAt = %q after roundtrip", got)
	}
}

func TestReported_SurvivesTypedRewrite(t *testing.T) {
	path := seededState(t, lastCheckSeed)
	if err := Pause(path, "a"); err != nil {
		t.Fatal(err)
	}
	got := watchItem(t, path, "a").Reported
	if len(got) != 2 || got[0] != "done" || got[1] != "pane_death" {
		t.Errorf("Reported = %v, want [done pane_death]", got)
	}
}

func TestServerLabel(t *testing.T) {
	if got := ServerLabel(""); got != DefaultServer {
		t.Errorf("ServerLabel(\"\") = %q, want %q", got, DefaultServer)
	}
	if got := ServerLabel("loom"); got != "loom" {
		t.Errorf("ServerLabel(loom) = %q", got)
	}
}
