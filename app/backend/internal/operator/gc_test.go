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

	// Disappears again at 12:02; at +29m59s (12:31:59) still kept.
	if _, err := GCStaleWorkspaces(path, []string{"ws-live"}, DefaultStaleWorkspaceGrace); err != nil {
		t.Fatal(err)
	}
	now = now.Add(DefaultStaleWorkspaceGrace - time.Second)
	if res, err := GCStaleWorkspaces(path, []string{"ws-live"}, DefaultStaleWorkspaceGrace); err != nil || res.RemovedAttempts != 0 {
		t.Fatalf("purged before grace elapsed: %+v, %v", res, err)
	}

	// At +30m00s (12:32:00), purged cleanly while ws-live and w-host survive.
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

func TestGCStaleWorkspacesWithOptions_PreservesRestorableSnapshotAndClearsStamp(t *testing.T) {
	path := seedGCState(t)
	now := time.Date(2026, 12, 27, 11, 48, 0, 0, time.UTC)
	prev := clock
	clock = func() time.Time { return now }
	t.Cleanup(func() { clock = prev })

	// Pre-seed a stale missing_since stamp from before recovery to confirm
	// restorability clears it rather than expiring immediately when dismissed.
	if err := Mutate(path, func(st *State) error {
		st.WorkspaceMissingSince["ws-old"] = now.Add(-2 * time.Hour).Format(time.RFC3339)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	restorable := true
	opts := GCStaleOptions{
		Grace: DefaultStaleWorkspaceGrace,
		PreserveWorkspace: func(ws string) bool {
			return ws == "ws-old" && restorable
		},
	}

	// Even hours after reboot while pending restore, ws-old is preserved and
	// its missing stamp is cleared.
	res, err := GCStaleWorkspacesWithOptions(path, []string{"ws-live"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.RemovedAttempts != 0 || res.RemovedWatches != 0 {
		t.Fatalf("restorable workspace purged: %+v", res)
	}
	st := mustLoad(t, path)
	if _, ok := st.WorkspaceMissingSince["ws-old"]; ok {
		t.Errorf("restorable workspace kept stale missing stamp: %+v", st.WorkspaceMissingSince)
	}

	now = now.Add(2 * time.Hour)
	res, err = GCStaleWorkspacesWithOptions(path, []string{"ws-live"}, opts)
	if err != nil || res.RemovedAttempts != 0 {
		t.Fatalf("restorable workspace purged after 2h: %+v, %v", res, err)
	}

	// Once dismissed/tombstoned (restorable = false), grace starts fresh.
	restorable = false
	res, err = GCStaleWorkspacesWithOptions(path, []string{"ws-live"}, opts)
	if err != nil || res.RemovedAttempts != 0 {
		t.Fatalf("purged immediately on first sweep after dismiss: %+v, %v", res, err)
	}
	now = now.Add(DefaultStaleWorkspaceGrace - time.Second)
	res, err = GCStaleWorkspacesWithOptions(path, []string{"ws-live"}, opts)
	if err != nil || res.RemovedAttempts != 0 {
		t.Fatalf("purged before fresh grace elapsed after dismiss: %+v, %v", res, err)
	}
	now = now.Add(time.Second)
	res, err = GCStaleWorkspacesWithOptions(path, []string{"ws-live"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.RemovedAttempts != 1 || res.RemovedWatches != 1 {
		t.Fatalf("dismissed workspace not purged after grace: %+v", res)
	}
}

func TestGCStaleWorkspacesWithOptions_PreservesOpenPRAttemptAndWatch(t *testing.T) {
	path := seededState(t, "")
	now := time.Date(2026, 12, 27, 11, 48, 0, 0, time.UTC)
	prev := clock
	clock = func() time.Time { return now }
	t.Cleanup(func() { clock = prev })

	doneWhen := `state == "MERGED"`
	if err := Mutate(path, func(st *State) error {
		autoMerge := true
		st.Attempts = []Attempt{
			{
				ID:        AttemptID("hexokit", "SHL-97"),
				Workspace: "hexokit",
				IssueKey:  "SHL-97",
				AutoMerge: &autoMerge,
				PR: &AttemptPR{
					Number:   1550,
					RepoNWO:  "shllai/hexokit",
					Terminal: "", // open Draft PR
				},
				Escalated: map[string]interface{}{},
				AddedAt:   "2026-12-27T10:00:00Z",
				UpdatedAt: "2026-12-27T10:00:00Z",
			},
		}
		st.Watches = []Watch{
			{
				ID:        "pr-1551",
				Workspace: "ws-pr-watch",
				Kind:      WatchKindGitHubPR,
				Probe:     ProbeSpec{Mode: probeShell, Argv: []string{"gh", "pr", "view", "1551"}, Fields: []string{"state"}},
				DoneWhen:  &doneWhen,
				Scope:     map[string]interface{}{"pr": 1551},
				Last:      map[string]interface{}{"state": "OPEN"},
				AddedAt:   "2026-12-27T10:00:00Z",
				UpdatedAt: "2026-12-27T10:00:00Z",
			},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Even with no restorable snapshot and across >2h of sweeps, both open-PR
	// workspaces survive.
	for _, step := range []time.Duration{0, 35 * time.Minute, 2 * time.Hour} {
		now = now.Add(step)
		res, err := GCStaleWorkspacesWithOptions(path, nil, GCStaleOptions{Grace: DefaultStaleWorkspaceGrace})
		if err != nil {
			t.Fatal(err)
		}
		if res.RemovedAttempts != 0 || res.RemovedWatches != 0 {
			t.Fatalf("open-PR workspace purged at +%v: %+v", step, res)
		}
	}

	// Explicit GCWorkspace (user kill) still purges immediately.
	// First verify normal GC purges once PRs become terminal.
	if err := Mutate(path, func(st *State) error {
		st.Attempts[0].PR.Terminal = "merged"
		st.Watches[0].Last["state"] = "MERGED"
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// First sweep after PRs turn terminal stamps missing_since.
	if res, err := GCStaleWorkspacesWithOptions(path, nil, GCStaleOptions{Grace: DefaultStaleWorkspaceGrace}); err != nil || res.RemovedAttempts != 0 || res.RemovedWatches != 0 {
		t.Fatalf("expected stamp on first sweep after PR terminal, got %+v, %v", res, err)
	}
	now = now.Add(DefaultStaleWorkspaceGrace)
	res, err := GCStaleWorkspacesWithOptions(path, nil, GCStaleOptions{Grace: DefaultStaleWorkspaceGrace})
	if err != nil {
		t.Fatal(err)
	}
	if res.RemovedAttempts != 1 || res.RemovedWatches != 1 {
		t.Fatalf("expected terminal-PR workspaces to purge after grace, got %+v", res)
	}
}

func TestGCStaleWorkspacesWithOptions_DeferPurgeSkipsExpiredSweep(t *testing.T) {
	path := seedGCState(t)
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	prev := clock
	clock = func() time.Time { return now }
	t.Cleanup(func() { clock = prev })

	// Pre-seed an already-expired stamp (e.g. daemon was off overnight).
	if err := Mutate(path, func(st *State) error {
		st.WorkspaceMissingSince["ws-old"] = now.Add(-2 * time.Hour).Format(time.RFC3339)
		st.WorkspaceMissingSince["ws-live"] = now.Add(-2 * time.Hour).Format(time.RFC3339)
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// While DeferPurge is true (post-startup window), expired ws-old is NOT
	// purged, while live ws-live still clears its stamp.
	res, err := GCStaleWorkspacesWithOptions(path, []string{"ws-live"}, GCStaleOptions{
		Grace:      DefaultStaleWorkspaceGrace,
		DeferPurge: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.RemovedAttempts != 0 || res.RemovedWatches != 0 {
		t.Fatalf("DeferPurge purged expired workspace: %+v", res)
	}
	st := mustLoad(t, path)
	if _, ok := st.WorkspaceMissingSince["ws-live"]; ok {
		t.Error("DeferPurge failed to clear live workspace stamp")
	}
	if _, ok := st.WorkspaceMissingSince["ws-old"]; !ok {
		t.Error("DeferPurge dropped ws-old stamp")
	}

	// Once DeferPurge is false, the expired workspace purges cleanly.
	res, err = GCStaleWorkspacesWithOptions(path, []string{"ws-live"}, GCStaleOptions{
		Grace:      DefaultStaleWorkspaceGrace,
		DeferPurge: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.RemovedAttempts != 1 || res.RemovedWatches != 1 {
		t.Fatalf("expected purge after DeferPurge cleared, got %+v", res)
	}
}
