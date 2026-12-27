package riff

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"hexokit/internal/gridstore"
)

func TestSpawnGridMultiTerminalSplitTab(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}

	store := gridstore.NewStore(t.TempDir())
	muxDir := t.TempDir()
	muxMgr := gridstore.NewMuxManager(muxDir, "")

	wsID := gridstore.NewWorkspaceID()
	_, _, _, err := store.CreateWorkspace(gridstore.WorkspaceDoc{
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

	wtDir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := SpawnGrid(ctx, GridOptions{
		Store:     store,
		Mux:       muxMgr,
		Workspace: "hexokit",
		Group:     "plan-grid",
		RepoRoot:  t.TempDir(),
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
	t.Cleanup(func() {
		c, cerr := muxMgr.DialExisting(context.Background(), wsID)
		if cerr == nil {
			defer c.Close()
			if list, lerr := c.ListTerminals(context.Background()); lerr == nil {
				for _, tm := range list {
					_ = c.CloseTerminal(context.Background(), tm.Ref, true)
				}
			}
		}
	})

	if len(res.TerminalIDs) != 2 || len(res.SurfaceIDs) != 2 || res.Branch != "feat/grid-riff" {
		t.Fatalf("unexpected GridResult: %+v", res)
	}

	doc, err := store.ReadWorkspace(wsID)
	if err != nil {
		t.Fatal(err)
	}
	tab := doc.Tabs[res.TabID]
	if tab.OriginGroup != "plan-grid" || len(tab.Tags) != 1 || tab.Tags[0] != "plan-grid" {
		t.Fatalf("unexpected tab tags/group: %+v", tab)
	}
	if tab.Layout == nil || tab.Layout.Type != gridstore.LayoutSplit || tab.Layout.Dir != gridstore.SplitHorizontal || len(tab.Layout.Children) != 2 {
		t.Fatalf("expected 2-child horizontal SplitNode for autoLayout(2), got %+v", tab.Layout)
	}
}
