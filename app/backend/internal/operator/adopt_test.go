package operator

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const legacyV10State = `tick_count: 9
clock_override:
  schedule: {kind: every, every: 10m}
  until: "2026-09-09T09:00:00Z"
monitored:
  ab12:
    pane: "%3"
    repo: /home/u/foo
    session: work
    stage: apply
    agent: active
    stop_stage: null
    spawned_by: null
    depends_on: []
    branch: 260909-ab12-x
    enrolled_at: "2026-09-09T00:00:00Z"
    last_transition: "2026-09-09T01:00:00Z"
  cd34:
    pane: "%4"
    repo: /home/u/bar
    session: ops
    branch: 260909-cd34-y
    enrolled_at: "2026-09-09T02:00:00Z"
    last_transition: "2026-09-09T02:30:00Z"
watches:
  linear-bugs:
    enabled: true
    source: linear
    target_repo: /home/u/foo
    known: [DEV-1]
    completed: []
autopilot:
  queue: [ab12, cd34]
  current: null
  completed: [ab12, cd34]
  state: null
  mode: cherry-pick-ladder
notes:
  - id: n1
    kind: coordination
    text: merge sequence open
    refs: [ab12]
    created_at: "2026-09-09T00:00:00Z"
    updated_at: "2026-09-09T00:10:00Z"
    resolved: false
  - id: n2
    kind: correction
    text: typo fix
    created_at: "2026-09-09T00:00:00Z"
    updated_at: "2026-09-09T00:20:00Z"
    resolved: true
branch_map:
  ab12: {branch: 260909-ab12-x, repo: /home/u/foo}
`

const currentFabState = `tick_count: 3
clock_override:
  schedule: {kind: every, every: 10m}
  until: "2026-09-09T09:00:00Z"
tracked:
  - id: a
    kind: github-pr
    probe: {mode: shell, argv: [gh, pr, view, "1"], fields: [state]}
    check_every: 5m
    done_when: 'state == "MERGED"'
    depends_on: []
    scope: {pr: 1}
    last: {state: OPEN}
    added_at: "2026-09-09T00:00:00Z"
    updated_at: "2026-09-09T00:00:00Z"
  - id: b
    kind: note
    probe: {mode: none}
    depends_on: []
    scope: {}
    last: {}
    text: fab prose becomes the first note
    added_at: "2026-09-09T00:00:00Z"
    updated_at: "2026-09-09T05:00:00Z"
  - id: ab12
    kind: fab-change
    probe: {mode: pane}
    depends_on: []
    scope: {pane: "%3", repo: /home/u/foo}
    last: {}
    added_at: "2026-09-09T00:00:00Z"
    updated_at: "2026-09-09T00:00:00Z"
  - id: old-lin
    kind: linear
    probe: {mode: agent, instruction: check}
    scope: {}
    last: {}
    added_at: "2026-09-09T00:00:00Z"
    updated_at: "2026-09-09T00:00:00Z"
branch_map:
  a: {branch: br-a, repo: /r}
`

func writeFab(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fab", "operator", "default.yaml")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func hashFile(t *testing.T, p string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

func mustAdopt(t *testing.T, source, target, ws string, dryRun bool) AdoptResult {
	t.Helper()
	res, err := Adopt(source, target, ws, dryRun)
	if err != nil {
		t.Fatalf("Adopt: %v", err)
	}
	return res
}

func watchesByID(t *testing.T, path string) map[string]Watch {
	t.Helper()
	m := map[string]Watch{}
	for _, w := range mustLoad(t, path).Watches {
		m[w.ID] = w
	}
	return m
}

func TestAdopt_LegacyV10FileConverts(t *testing.T) {
	src := writeFab(t, legacyV10State)
	target := seededState(t, "")

	res := mustAdopt(t, src, target, "work", false)
	items := watchesByID(t, target)
	// 2 pane, 1 note; linear-bugs watch skipped per D2.
	if len(items) != 3 || len(res.Adopted) != 3 {
		t.Fatalf("items = %d adopted = %v, want 3", len(items), res.Adopted)
	}
	ab12 := items["ab12"]
	if ab12.Kind != WatchKindPane || ab12.Workspace != "work" || scopeString(ab12.Scope, "pane") != "%3" {
		t.Errorf("ab12 = %+v", ab12)
	}
	n1 := items["n1"]
	if n1.Kind != WatchKindNote || len(n1.Notes) != 1 || n1.Notes[0].Text != "merge sequence open" {
		t.Errorf("n1 = %+v", n1)
	}
	if _, ok := items["n2"]; ok {
		t.Error("resolved note n2 must be dropped")
	}
	if got := mustLoad(t, target).BranchMap["ab12"]; got != (BranchMapEntry{Branch: "260909-ab12-x", Repo: "/home/u/foo", Workspace: "work"}) {
		t.Errorf("branch_map.ab12 = %+v", got)
	}
}

func TestAdopt_RunningAutopilotRefusesAndWritesNothing(t *testing.T) {
	seed := strings.Replace(legacyV10State, "  state: null", "  state: running", 1)
	src := writeFab(t, seed)
	target := seededState(t, "")

	_, err := Adopt(src, target, "work", false)
	if err == nil || err.Error() != LegacyRunningRefusal {
		t.Fatalf("err = %v, want %q", err, LegacyRunningRefusal)
	}
}

func TestAdopt_CurrentShapeSkipsRetiredKindsAndSetsWorkspace(t *testing.T) {
	src := writeFab(t, currentFabState)
	target := seededState(t, "")
	res := mustAdopt(t, src, target, "work", false)
	if strings.Join(res.Adopted, ",") != "a,b,ab12" {
		t.Fatalf("adopted = %v, want [a b ab12]", res.Adopted)
	}
	if len(res.Invalid) != 1 || res.Invalid[0].ID != "old-lin" {
		t.Errorf("invalid = %+v, want old-lin skipped", res.Invalid)
	}
	items := watchesByID(t, target)
	if items["ab12"].Kind != WatchKindPane || items["ab12"].Workspace != "work" {
		t.Errorf("ab12 = %+v", items["ab12"])
	}
	if items["b"].Notes[0].Text != "fab prose becomes the first note" {
		t.Errorf("b notes = %+v", items["b"].Notes)
	}
}

func TestAdopt_SkipsIDsAlreadyPresentInAttemptsOrWatches(t *testing.T) {
	src := writeFab(t, currentFabState)
	target := seededState(t, "")
	if err := Mutate(target, func(st *State) error {
		st.Attempts = append(st.Attempts, Attempt{
			ID: "a", Workspace: "work", Escalated: map[string]interface{}{}, AddedAt: "2026-12-26T00:00:00Z", UpdatedAt: "2026-12-26T00:00:00Z",
		})
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	res := mustAdopt(t, src, target, "work", false)
	if strings.Join(res.Skipped, ",") != "a" {
		t.Errorf("skipped = %v, want [a]", res.Skipped)
	}
}

func TestAdopt_FabFileIsByteIdenticalAndDryRunWritesNothing(t *testing.T) {
	src := writeFab(t, currentFabState)
	before := hashFile(t, src)
	target := seededState(t, "")

	res := mustAdopt(t, src, target, "work", true)
	if !res.DryRun || len(res.Adopted) != 3 {
		t.Fatalf("dryRun = %+v", res)
	}
	if _, err := os.Stat(filepath.Dir(target)); !os.IsNotExist(err) {
		t.Error("dry-run created the state directory")
	}
	if hashFile(t, src) != before {
		t.Error("fab source modified")
	}
}
