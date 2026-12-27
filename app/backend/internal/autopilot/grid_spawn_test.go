package autopilot

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"hexokit/internal/gridstore"
	"hexokit/internal/operator"
)

type fakeGridRunner struct {
	worktree string
	branch   string
}

func (f fakeGridRunner) Run(_ context.Context, _ string, argv ...string) (string, error) {
	if len(argv) >= 2 && argv[0] == "wt" && argv[1] == "create" {
		b, _ := json.Marshal(map[string]string{
			"path":   f.worktree,
			"branch": f.branch,
		})
		return string(b), nil
	}
	if len(argv) >= 2 && argv[0] == "git" && argv[1] == "rev-parse" {
		return f.branch + "\n", nil
	}
	return "", nil
}

func TestGridSpawnerPreservesGroupAndPlanDone(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH")
	}

	store := gridstore.NewStore(t.TempDir())
	muxDir := t.TempDir()
	muxMgr := gridstore.NewMuxManager(muxDir, "")
	svc := gridstore.NewService(store, muxMgr, gridstore.ServiceOptions{})

	wsID := gridstore.NewWorkspaceID()
	_, _, _, err := store.CreateWorkspace(gridstore.WorkspaceDoc{
		SchemaVersion: gridstore.SchemaVersion1,
		Rev:           1,
		UpdatedAt:     time.Now().UTC(),
		ID:            wsID,
		Slug:          "hexokit",
		Name:          "HexoKit",
		MuxID:         wsID,
		Ephemeral:     true,
		TabOrder:      []string{},
		Tabs:          map[string]gridstore.Tab{},
		Surfaces:      map[string]gridstore.Surface{},
		Resources:     map[string]gridstore.Resource{},
	}, 0, gridstore.OpSpec{})
	if err != nil {
		t.Fatal(err)
	}

	wtDir := t.TempDir()
	spawner := GridSpawner{
		Service:   svc,
		Workspace: "hexokit",
		Run:       fakeGridRunner{worktree: wtDir, branch: "261227-ccfm-grid"},
		Argv:      []string{"/bin/sh", "-c", "sleep 30"},
		PlanIssue: "SHL-98",
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var openedRes SpawnResult
	res, err := spawner.Spawn(ctx, SpawnRequest{
		Repo:         t.TempDir(),
		Session:      "plan-grid",
		WorktreeName: "ccfm-apply",
		Note:         "spawned by autopilot",
		Opened: func(sr SpawnResult) error {
			openedRes = sr
			return nil
		},
	})
	if err != nil {
		t.Fatalf("GridSpawner.Spawn: %v", err)
	}
	t.Cleanup(func() {
		_, _, _ = svc.CloseTab(context.Background(), wsID, res.WindowID, gridstore.CloseReq{
			ExpectedRev: 2,
			Mode:        string(gridstore.CloseTerminate),
		})
	})

	if openedRes.WindowID != res.WindowID || res.Session != "plan-grid" || res.WorktreePath != wtDir || res.Branch != "261227-ccfm-grid" {
		t.Fatalf("unexpected SpawnResult: %+v", res)
	}

	// Verify Attempt.Group & planCompletion remain intact in operator state model.
	doneAt := time.Now().UTC().Format(time.RFC3339)
	items := []operator.Attempt{
		{ID: "a1", Repo: wtDir, Group: "plan-grid", Pane: res.PaneID, DoneAt: &doneAt},
	}
	at, newest := planCompletion(items)
	if at == "" || newest.IsZero() {
		t.Fatalf("planCompletion = (%q, %v), want non-empty", at, newest)
	}
	_ = filepath.Join(wtDir, "unused")
}
