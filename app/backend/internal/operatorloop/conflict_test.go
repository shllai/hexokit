package operatorloop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"hexokit/internal/autopilot"
	"hexokit/internal/cron"
	"hexokit/internal/ghprobe"
	"hexokit/internal/operator"
	"hexokit/internal/testutil"
	"hexokit/internal/tmux"
)

const conflictAttemptID = "a"

func TestLadderPRConflictReachesJudgment(t *testing.T) {
	probePath := filepath.Join(t.TempDir(), "probe.json")
	installConflictProbe(t, probePath)
	server := isolatedTmux(t)
	ctx := context.Background()
	statePath, err := statePathFn(ctx, server)
	if err != nil {
		t.Fatal(err)
	}
	projectShippedLadderPR(t, server, statePath)

	setConflictProbe(t, statePath, probePath, "MERGEABLE", "BLOCKED")
	if _, err := operator.Check(ctx, server, operator.CheckOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := loadConflictAttempt(t, statePath).PR.Last["mergeable"]; got != "MERGEABLE" {
		t.Fatalf("baseline mergeable = %v", got)
	}

	fire := fire()
	fire.Server = server
	runID := runA
	useConflictTestLauncher(t, &runID)
	dir, err := Dir(ctx, server)
	if err != nil {
		t.Fatal(err)
	}

	setConflictProbe(t, statePath, probePath, "CONFLICTING", "BLOCKED")
	conflict := runConflictFire(t, fire, dir, runID)
	want := []ChangeRecord{{ID: conflictAttemptID, Reasons: []string{"changed mergeable"}}}
	if !reflect.DeepEqual(conflict.Judgment, want) || conflict.Outcome != "conflict seen" {
		t.Fatalf("conflict judgment = %+v, outcome = %q", conflict.Judgment, conflict.Outcome)
	}

	runID = runB
	setConflictProbe(t, statePath, probePath, "UNKNOWN", "UNKNOWN")
	if got := Run(ctx, fire); got.Status != cron.OutcomeNoChange || got.Held || got.Fire != runID {
		t.Fatalf("unknown reading = %+v, want no change", got)
	}
	a := loadConflictAttempt(t, statePath)
	if a.PR.Unchanged != 1 || a.PR.Last["mergeable"] != "CONFLICTING" || a.PR.Last["mergeStateStatus"] != "BLOCKED" {
		t.Fatalf("after UNKNOWN: unchanged = %d, last = %+v", a.PR.Unchanged, a.PR.Last)
	}
	path, _ := RecordPath(dir, runID)
	if exists(t, path) {
		t.Fatal("UNKNOWN reading created a run record")
	}

	runID = runC
	setConflictProbe(t, statePath, probePath, "MERGEABLE", "BLOCKED")
	mechanical := runConflictFire(t, fire, dir, runID)
	if len(mechanical.Judgment) != 0 || mechanical.Outcome != "mechanical · 0 actions" {
		t.Fatalf("non-actionable transition: %+v", mechanical)
	}
	assertRecordedMergeabilityChange(t, dir, mechanical)
}

func installConflictProbe(t *testing.T, probePath string) {
	t.Helper()
	t.Setenv("RK_TEST_PR_PROBE_FILE", probePath)
	ghprobe.Reset()
	t.Cleanup(ghprobe.Reset)
	testutil.StubOnPath(t, "gh", `#!/bin/sh
case "$*" in
  "auth status") exit 0 ;;
  "pr view a-branch --json number,url,state,headRefName")
    printf '%s\n' '{"number":41,"url":"https://example.test/pull/41","state":"OPEN","headRefName":"a-branch"}' ;;
  "repo view --json nameWithOwner -q .nameWithOwner") printf '%s\n' owner/name ;;
  "pr view 41 --repo owner/name --json state,mergedAt,mergeable,isDraft,mergeStateStatus")
    cat "$RK_TEST_PR_PROBE_FILE" ;;
  *) printf 'unexpected gh call: %s\n' "$*" >&2; exit 1 ;;
esac
`)
}

func projectShippedLadderPR(t *testing.T, server, statePath string) {
	t.Helper()
	done := "2026-11-12T10:00:00Z"
	if err := operator.Mutate(statePath, func(st *operator.State) error {
		st.Attempts = append(st.Attempts, operator.Attempt{
			ID:        conflictAttemptID,
			Workspace: server,
			Repo:      t.TempDir(),
			Branch:    "a-branch",
			MergeMode: operator.MergeModeCherryPickLadder,
			DoneAt:    &done,
			Escalated: map[string]interface{}{},
			AddedAt:   done,
			UpdatedAt: done,
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	env := autopilot.Env{Server: server, StatePath: statePath, Run: autopilot.ExecRunner{}, Panes: helperPanes{server: server}}
	pass, err := autopilot.Step(context.Background(), env)
	if err != nil || len(pass.Actions) != 1 || pass.Actions[0].Kind != autopilot.ActPRTracked || len(pass.Escalations) != 0 {
		t.Fatalf("projection pass = %+v, err = %v", pass, err)
	}
	a := loadConflictAttempt(t, statePath)
	if a.PR == nil || !strings.HasPrefix(a.PR.Then, "watch: ") {
		t.Fatalf("inline PR = %+v", a.PR)
	}
}

func loadConflictAttempt(t *testing.T, statePath string) operator.Attempt {
	t.Helper()
	st, err := operator.Load(statePath)
	if err != nil {
		t.Fatal(err)
	}
	idx := operator.IndexOfAttempt(st.Attempts, conflictAttemptID)
	if idx == -1 || st.Attempts[idx].PR == nil {
		t.Fatal("ladder PR was not recorded on Attempt")
	}
	return st.Attempts[idx]
}

func setConflictProbe(t *testing.T, statePath, probePath, mergeable, mergeStateStatus string) {
	t.Helper()
	output := fmt.Sprintf(`{"state":"OPEN","mergedAt":null,"mergeable":%q,"isDraft":false,"mergeStateStatus":%q}`, mergeable, mergeStateStatus)
	if err := os.WriteFile(probePath, []byte(output), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := operator.Mutate(statePath, func(st *operator.State) error {
		st.Attempts[operator.IndexOfAttempt(st.Attempts, conflictAttemptID)].PR.CheckedAt = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func useConflictTestLauncher(t *testing.T, runID *string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	savedSelf, savedResolve, savedID := selfPathFn, resolveHeadlessLaunchFn, newRunIDFn
	t.Cleanup(func() { selfPathFn, resolveHeadlessLaunchFn, newRunIDFn = savedSelf, savedResolve, savedID })
	selfPathFn = func() (string, error) { return self, nil }
	resolveHeadlessLaunchFn = shellStubLaunch("echo 'outcome: conflict seen'")
	newRunIDFn = func() (string, error) { return *runID, nil }
}

func runConflictFire(t *testing.T, fire cron.Fire, dir, runID string) Record {
	t.Helper()
	ctx := context.Background()
	if got := Run(ctx, fire); !got.Held {
		t.Fatalf("fire = %+v, want launched run", got)
	}
	path, err := RecordPath(dir, runID)
	if err != nil {
		t.Fatal(err)
	}
	var rec Record
	waitFor(t, "run record and window to finish", 10*time.Second, func() bool {
		var err error
		rec, err = ReadRecord(path)
		if err != nil || !rec.Ended() {
			return false
		}
		windows, err := tmux.ListOperatorRunWindows(ctx, fire.Server)
		return err == nil && len(windows) == 0
	})
	return rec
}

func assertRecordedMergeabilityChange(t *testing.T, dir string, run Record) {
	t.Helper()
	want := operator.FieldChange{From: "CONFLICTING", To: "MERGEABLE"}
	path, _ := CheckRecordPath(dir, run.ID)
	check, err := ReadCheckRecord(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Changes) != 1 || run.Changes[0].Fields["mergeable"] != want ||
		len(check.Changes) != 1 || check.Changes[0].Fields["mergeable"] != want {
		t.Fatalf("non-actionable transition missing from run or check: run=%+v check=%+v", run.Changes, check.Changes)
	}
}
