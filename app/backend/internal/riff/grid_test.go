package riff

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"hexokit/internal/gridstore"
)

func setupGridRiffTest(t *testing.T) (*gridstore.Store, *gridstore.MuxManager, string) {
	t.Helper()
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}
	store := gridstore.NewStore(t.TempDir())
	t.Cleanup(func() { _ = store.Close() })

	muxDir, err := os.MkdirTemp("", "rf-mux-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(muxDir) })
	muxMgr := gridstore.NewMuxManager(muxDir, "")

	wsID := gridstore.NewWorkspaceID()
	t.Cleanup(func() { muxMgr.StopForTest(wsID) })
	_, _, _, err = store.CreateWorkspace(gridstore.WorkspaceDoc{
		SchemaVersion: gridstore.SchemaVersion1,
		Rev:           1,
		UpdatedAt:     time.Now().UTC(),
		ID:            wsID,
		Slug:          "hexokit",
		Name:          "HexoKit",
		MuxID:         wsID,
		AgentPreset:   "ws-preset",
		Ephemeral:     true,
		TabOrder:      []string{},
		Tabs:          map[string]gridstore.Tab{},
		Surfaces:      map[string]gridstore.Surface{},
		Resources:     map[string]gridstore.Resource{},
	}, 0, gridstore.OpSpec{})
	if err != nil {
		t.Fatal(err)
	}
	return store, muxMgr, wsID
}

func TestSpawnGridMultiTerminalSplitTab(t *testing.T) {
	store, muxMgr, wsID := setupGridRiffTest(t)

	wtDir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := SpawnGrid(ctx, GridOptions{
		Store:     store,
		Mux:       muxMgr,
		Workspace: "hexokit",
		Group:     "plan-grid",
		RepoRoot:  t.TempDir(),
		PlanIssue: "SHL-128",
		Owner:     "operator",
		Marker:    "auto",
		Note:      "spawned for SHL-128",
		Origin:    "https://hk.example.test",
		EffectiveSpec: EffectiveSpec{
			Panes: []PaneSpec{
				{Kind: PaneKindCmd, Value: "sleep 30"},
				{Kind: PaneKindCmd, Value: "sleep 30"},
			},
			Layout: "auto",
		},
		WtCreateFn: func(_ context.Context, _ GridOptions) (string, string, error) {
			return wtDir, "feat/grid-riff", nil
		},
	})
	if err != nil {
		t.Fatalf("SpawnGrid: %v", err)
	}

	if len(res.TerminalIDs) != 2 || len(res.SurfaceIDs) != 2 || res.Branch != "feat/grid-riff" {
		t.Fatalf("unexpected GridResult: %+v", res)
	}
	wantURL := "https://hk.example.test/workspace/hexokit/" + res.TabID + "#" + res.SurfaceIDs[0]
	if res.URL != wantURL {
		t.Fatalf("res.URL = %q, want %q", res.URL, wantURL)
	}

	doc, err := store.ReadWorkspace(wsID)
	if err != nil {
		t.Fatal(err)
	}
	tab := doc.Tabs[res.TabID]
	if tab.OriginGroup != "plan-grid" || len(tab.Tags) != 1 || tab.Tags[0] != "plan-grid" ||
		tab.PlanIssue != "SHL-128" || tab.Owner != "operator" || tab.Marker != "auto" || tab.Note == nil || tab.Note.Text != "spawned for SHL-128" {
		t.Fatalf("unexpected tab metadata: %+v", tab)
	}
	if doc.Surfaces[res.SurfaceIDs[0]].PlanIssue != "SHL-128" || doc.Surfaces[res.SurfaceIDs[1]].PlanIssue != "" {
		t.Fatalf("unexpected surface plan_issue stamps: s0=%q s1=%q", doc.Surfaces[res.SurfaceIDs[0]].PlanIssue, doc.Surfaces[res.SurfaceIDs[1]].PlanIssue)
	}
	if tab.Layout == nil || tab.Layout.Type != gridstore.LayoutSplit || tab.Layout.Dir != gridstore.SplitHorizontal || len(tab.Layout.Children) != 2 {
		t.Fatalf("expected 2-child horizontal SplitNode for autoLayout(2), got %+v", tab.Layout)
	}
	links, err := store.ListPlanIssueTabs("hexokit")
	if err != nil || len(links) != 1 || links[0].IssueKey != "SHL-128" || links[0].SurfaceID != res.SurfaceIDs[0] {
		t.Fatalf("unexpected ListPlanIssueTabs: %+v, err=%v", links, err)
	}
}

func TestSpawnGridCheckoutModeWithTaskAndRelativeURL(t *testing.T) {
	store, muxMgr, wsID := setupGridRiffTest(t)

	repoDir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var capturedPane PaneSpec
	var capturedWorktree string
	res, err := SpawnGrid(ctx, GridOptions{
		Store:     store,
		Mux:       muxMgr,
		Workspace: "hexokit",
		RepoRoot:  repoDir,
		Where:     whereCheckout,
		Task:      "# Chart: SHL-128\nInspect status",
		PlanIssue: "SHL-128",
		WtCreateFn: func(_ context.Context, _ GridOptions) (string, string, error) {
			t.Fatal("WtCreateFn must not run in checkout mode")
			return "", "", nil
		},
		ResolveArgvFn: func(_ context.Context, pane PaneSpec, _ string, worktree string) ([]string, error) {
			capturedPane = pane
			capturedWorktree = worktree
			return []string{"/bin/sh", "-c", "sleep 30"}, nil
		},
	})
	if err != nil {
		t.Fatalf("SpawnGrid checkout: %v", err)
	}
	if capturedWorktree != repoDir || capturedPane.Kind != PaneKindSkill || !strings.HasPrefix(capturedPane.Value, "# Chart: SHL-128") {
		t.Fatalf("unexpected captured task resolution: wt=%q pane=%+v", capturedWorktree, capturedPane)
	}
	wantRel := "/workspace/hexokit/" + res.TabID + "#" + res.SurfaceIDs[0]
	if res.URL != wantRel {
		t.Fatalf("res.URL = %q, want %q", res.URL, wantRel)
	}
	doc, err := store.ReadWorkspace(wsID)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Tabs[res.TabID].Title != "SHL-128" {
		t.Fatalf("expected default tab title SHL-128, got %q", doc.Tabs[res.TabID].Title)
	}
}

func TestSpawnGridCommitFailureRollsBackTerminals(t *testing.T) {
	store, muxMgr, wsID := setupGridRiffTest(t)

	wtDir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := SpawnGrid(ctx, GridOptions{
		Store:     store,
		Mux:       muxMgr,
		Workspace: "hexokit",
		RepoRoot:  t.TempDir(),
		EffectiveSpec: EffectiveSpec{
			Panes: []PaneSpec{{Kind: PaneKindCmd, Value: "sleep 30"}},
		},
		WtCreateFn: func(_ context.Context, _ GridOptions) (string, string, error) {
			// Advance workspace rev behind SpawnGrid's back so MutateWorkspace fails
			// with RevConflictError AFTER CreateTerminal has spawned on hexomuxd.
			cur, rerr := store.ReadWorkspace(wsID)
			if rerr != nil {
				return "", "", rerr
			}
			if _, _, _, merr := store.MutateWorkspace(wsID, cur.Rev, gridstore.OpSpec{}, func(d *gridstore.WorkspaceDoc) ([]byte, error) {
				d.DefaultCwd = "/tmp/concurrent-bump"
				return nil, nil
			}); merr != nil {
				return "", "", merr
			}
			return wtDir, "feat/race", nil
		},
	})
	var rc *gridstore.RevConflictError
	if !errors.As(err, &rc) {
		t.Fatalf("expected RevConflictError on commit failure, got %v", err)
	}

	doc, rerr := store.ReadWorkspace(wsID)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if len(doc.TabOrder) != 0 {
		t.Fatalf("expected 0 tabs committed on rollback, got %v", doc.TabOrder)
	}
	if muxMgr.IsSocketPresent(wsID) {
		c, derr := muxMgr.DialExisting(ctx, wsID)
		if derr == nil {
			defer c.Close()
			terms, lerr := c.ListTerminals(ctx)
			if lerr == nil && len(terms) != 0 {
				t.Fatalf("expected rolled-back hexomuxd terminals closed, still found %d", len(terms))
			}
		}
	}
}

func TestSpawnGridValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		opts GridOptions
	}{
		{"invalid where", GridOptions{Where: "bogus"}},
		{"invalid plan issue", GridOptions{PlanIssue: "bad;key"}},
		{"invalid group", GridOptions{Group: "bad/group"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := SpawnGrid(context.Background(), tc.opts)
			var ec *ExitCodeError
			if !errors.As(err, &ec) || ec.Code != ExitValidation {
				t.Fatalf("expected ExitValidation error, got %v", err)
			}
		})
	}
}
