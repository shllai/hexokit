package main

import (
	"testing"
	"time"

	"hexokit/internal/gridstore"
)

func TestGigContextGridPrecedenceAndBuiltin(t *testing.T) {
	store := gridstore.NewStore(t.TempDir())
	wsID := gridstore.NewWorkspaceID()
	tabID := gridstore.NewTabID()
	stkID := gridstore.NewStackID()
	sfcID := gridstore.NewSurfaceID()
	resID := gridstore.NewResourceID()

	doc := gridstore.WorkspaceDoc{
		SchemaVersion: gridstore.SchemaVersion1,
		Rev:           1,
		UpdatedAt:     time.Now().UTC(),
		ID:            wsID,
		Slug:          "hexokit",
		Name:          "HexoKit",
		MuxID:         wsID,
		AgentPreset:   "ws-preset",
		TabOrder:      []string{tabID},
		Tabs: map[string]gridstore.Tab{
			tabID: {
				ID:             tabID,
				Title:          "tab-one",
				AgentPreset:    "tab-preset",
				FocusedStackID: stkID,
				Layout: &gridstore.LayoutNode{
					Type:            gridstore.LayoutStack,
					ID:              stkID,
					ActiveSurfaceID: sfcID,
					SurfaceIDs:      []string{sfcID},
				},
			},
		},
		Surfaces: map[string]gridstore.Surface{
			sfcID: {ID: sfcID, Kind: gridstore.SurfaceTerminal, ResourceID: resID},
		},
		Resources: map[string]gridstore.Resource{
			resID: {
				ID:   resID,
				Kind: gridstore.SurfaceTerminal,
				Terminal: &gridstore.TerminalResource{
					MuxID:           wsID,
					TerminalID:      1001,
					LastIncarnation: 1,
				},
			},
		},
	}
	if _, _, _, err := store.CreateWorkspace(doc, 0, gridstore.OpSpec{}); err != nil {
		t.Fatal(err)
	}

	origEnv := gigCtxHexomuxEnvFn
	origStore := gigCtxGridStoreFn
	gigCtxHexomuxEnvFn = func() (string, string) {
		return "1001", "/tmp/state/mux/" + wsID + "/hexomux.sock"
	}
	gigCtxGridStoreFn = func() (*gridstore.Store, error) { return store, nil }
	t.Cleanup(func() {
		gigCtxHexomuxEnvFn = origEnv
		gigCtxGridStoreFn = origStore
	})
	t.Setenv("TMUX_PANE", "")

	// Tab > Workspace
	if p, src := answer(t, execGigContext(t)); p != "tab-preset" || src != "tab tab-one" {
		t.Fatalf("got (%q, %q), want (tab-preset, tab tab-one)", p, src)
	}

	// Clear tab -> falls back to workspace
	if err := store.UpdatePresetBinding(wsID, tabID, ""); err != nil {
		t.Fatal(err)
	}
	if p, src := answer(t, execGigContext(t)); p != "ws-preset" || src != "workspace hexokit" {
		t.Fatalf("got (%q, %q), want (ws-preset, workspace hexokit)", p, src)
	}

	// "none" -> builtin: true
	if err := store.UpdatePresetBinding(wsID, "", "none"); err != nil {
		t.Fatal(err)
	}
	if out := execGigContext(t); out != "{\"builtin\":true,\"source\":\"workspace hexokit\"}\n" {
		t.Fatalf("got %q, want builtin=true", out)
	}
}
