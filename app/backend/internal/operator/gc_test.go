package operator

import (
	"os"
	"testing"
	"time"
)

func seedGCState(t *testing.T) string {
	t.Helper()
	path := seededState(t, "")
	if err := Mutate(path, func(st *State) error {
		st.Attempts = []Attempt{
			{ID: AttemptID("ws-old", "SHL-1"), Workspace: "ws-old", IssueKey: "SHL-1", Escalated: map[string]interface{}{}, AddedAt: "2026-12-26T10:00:00Z", UpdatedAt: "2026-12-26T10:00:00Z"},
			{ID: AttemptID("ws-live", "SHL-2"), Workspace: "ws-live", IssueKey: "SHL-2", Escalated: map[string]interface{}{}, AddedAt: "2026-12-26T10:00:00Z", UpdatedAt: "2026-12-26T10:00:00Z"},
		}
		st.Watches = []Watch{
			{ID: "w-old", Workspace: "ws-old", Kind: WatchKindNote, Probe: ProbeSpec{Mode: probeNone}, Scope: map[string]interface{}{}, Last: map[string]interface{}{}, Notes: []Note{{At: "2026-12-26T10:00:00Z", By: ByUser, Text: "x"}}, AddedAt: "2026-12-26T10:00:00Z", UpdatedAt: "2026-12-26T10:00:00Z"},
			{ID: "w-live", Workspace: "ws-live", Kind: WatchKindNote, Probe: ProbeSpec{Mode: probeNone}, Scope: map[string]interface{}{}, Last: map[string]interface{}{}, Notes: []Note{{At: "2026-12-26T10:00:00Z", By: ByUser, Text: "y"}}, AddedAt: "2026-12-26T10:00:00Z", UpdatedAt: "2026-12-26T10:00:00Z"},
			{ID: "w-host", Workspace: "", Kind: WatchKindNote, Probe: ProbeSpec{Mode: probeNone}, Scope: map[string]interface{}{}, Last: map[string]interface{}{}, Notes: []Note{{At: "2026-12-26T10:00:00Z", By: ByUser, Text: "host"}}, AddedAt: "2026-12-26T10:00:00Z", UpdatedAt: "2026-12-26T10:00:00Z"},
		}
		st.WorkspaceLastCheckAt["ws-old"] = "2026-12-26T10:00:00Z"
		st.WorkspaceLastCheckAt["ws-live"] = "2026-12-26T10:00:00Z"
		st.PlanDone["ws-old:grp"] = "2026-12-26T10:00:00Z"
		st.PlanDone["ws-live:grp"] = "2026-12-26T10:00:00Z"
		st.BranchMap["c-old"] = BranchMapEntry{Branch: "b1", Repo: "/r1", Workspace: "ws-old"}
		st.BranchMap["c-live"] = BranchMapEntry{Branch: "b2", Repo: "/r2", Workspace: "ws-live"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGCWorkspace_ImmediatePurgePreservesLiveAndHostWide(t *testing.T) {
	path := seedGCState(t)

	res, err := GCWorkspace(path, "ws-old")
	if err != nil {
		t.Fatal(err)
	}
	if res.RemovedAttempts != 1 || res.RemovedWatches != 1 {
		t.Fatalf("GCWorkspace res = %+v", res)
	}

	st := mustLoad(t, path)
	if len(st.Attempts) != 1 || st.Attempts[0].Workspace != "ws-live" {
		t.Errorf("Attempts = %+v", st.Attempts)
	}
	if len(st.Watches) != 2 || indexOfWatch(st.Watches, "w-live") < 0 || indexOfWatch(st.Watches, "w-host") < 0 {
		t.Errorf("Watches = %+v (host-wide and live watches must remain)", st.Watches)
	}
	if _, ok := st.WorkspaceLastCheckAt["ws-old"]; ok {
		t.Error("ws-old remained in WorkspaceLastCheckAt")
	}
	if _, ok := st.PlanDone["ws-old:grp"]; ok {
		t.Error("ws-old:grp remained in PlanDone")
	}
	if _, ok := st.BranchMap["c-old"]; ok {
		t.Error("c-old remained in BranchMap")
	}
	if _, ok := st.BranchMap["c-live"]; !ok {
		t.Error("c-live disappeared from BranchMap")
	}

	// Second call is a no-write no-op.
	res2, err := GCWorkspace(path, "ws-old")
	if err != nil || res2.RemovedAttempts != 0 || res2.RemovedWatches != 0 {
		t.Fatalf("second GCWorkspace = %+v, %v", res2, err)
	}
}

func TestGCWorkspace_RejectsEmptyOrInvalidWorkspace(t *testing.T) {
	path := seedGCState(t)
	if _, err := GCWorkspace(path, ""); err == nil || !isInvalid(err) {
		t.Fatalf("empty workspace err = %v, want *InvalidError", err)
	}
	if _, err := GCWorkspace(path, "bad/ws"); err == nil || !isInvalid(err) {
		t.Fatalf("invalid workspace err = %v, want *InvalidError", err)
	}
}

func TestGCStaleWorkspaces_GraceWindowAndReappearanceReset(t *testing.T) {
	path := seedGCState(t)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	prev := clock
	clock = func() time.Time { return now }
	t.Cleanup(func() { clock = prev })

	// First miss stamps workspace_missing_since without purging.
	res, err := GCStaleWorkspaces(path, []string{"ws-live"}, DefaultStaleWorkspaceGrace)
	if err != nil {
		t.Fatal(err)
	}
	if res.RemovedAttempts != 0 || res.RemovedWatches != 0 {
		t.Fatalf("unexpected purge on first miss: %+v", res)
	}
	st := mustLoad(t, path)
	if st.WorkspaceMissingSince["ws-old"] != "2026-12-26T12:00:00Z" {
		t.Fatalf("WorkspaceMissingSince = %+v", st.WorkspaceMissingSince)
	}

	// Reappearance at +2m clears the stamp.
	now = now.Add(2 * time.Minute)
	if _, err := GCStaleWorkspaces(path, []string{"ws-live", "ws-old"}, DefaultStaleWorkspaceGrace); err != nil {
		t.Fatal(err)
	}
	st = mustLoad(t, path)
	if _, ok := st.WorkspaceMissingSince["ws-old"]; ok {
		t.Fatalf("reappearance did not clear WorkspaceMissingSince: %+v", st.WorkspaceMissingSince)
	}

	// Disappears again at 12:02; at +4m59s (12:06:59) still kept.
	if _, err := GCStaleWorkspaces(path, []string{"ws-live"}, DefaultStaleWorkspaceGrace); err != nil {
		t.Fatal(err)
	}
	now = now.Add(4*time.Minute + 59*time.Second)
	if res, err := GCStaleWorkspaces(path, []string{"ws-live"}, DefaultStaleWorkspaceGrace); err != nil || res.RemovedAttempts != 0 {
		t.Fatalf("purged before grace elapsed: %+v, %v", res, err)
	}

	// At +5m00s (12:07:00), purged cleanly while ws-live and w-host survive.
	now = now.Add(time.Second)
	res, err = GCStaleWorkspaces(path, []string{"ws-live"}, DefaultStaleWorkspaceGrace)
	if err != nil {
		t.Fatal(err)
	}
	if res.RemovedAttempts != 1 || res.RemovedWatches != 1 {
		t.Fatalf("expected purge after grace, got %+v", res)
	}
	st = mustLoad(t, path)
	if indexOfWatch(st.Watches, "w-host") < 0 || indexOfWatch(st.Watches, "w-live") < 0 {
		t.Errorf("Watches = %+v", st.Watches)
	}
	if _, ok := st.WorkspaceMissingSince["ws-old"]; ok {
		t.Error("ws-old stamp remained after purge")
	}
}

func TestGCStaleWorkspaces_MissingFileIsNoOp(t *testing.T) {
	path := seededState(t, "")
	res, err := GCStaleWorkspaces(path, []string{"ws-live"}, DefaultStaleWorkspaceGrace)
	if err != nil || res.RemovedAttempts != 0 || res.RemovedWatches != 0 {
		t.Fatalf("missing file = %+v, %v", res, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("GCStaleWorkspaces created missing state.yaml")
	}
}
