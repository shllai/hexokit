package gridstore

import (
	"testing"
	"time"

	"hexokit/internal/snapshot"
	"hexokit/internal/validate"
)

func TestImportTmuxSnapshotPropagatesSessionPresetAndLegacyIDs(t *testing.T) {
	store := NewStore(t.TempDir())
	snap := &snapshot.Snapshot{
		Server:            "My_Server",
		TakenAt:           time.Now().UTC(),
		ServerAgentPreset: "ws-default",
		SessionOrder:      []string{"dev", "ops"},
		Sessions: []snapshot.Session{
			{
				Name:        "dev",
				Color:       "blue",
				AgentPreset: "session-preset",
				Windows: []snapshot.Window{
					{
						ID:     "@12",
						Name:   "editor",
						Color:  "green",
						Marker: validate.MarkerAuto,
						Note:   "1766797200:working on grid",
						Panes: []snapshot.Pane{
							{ID: "%7", Cwd: "/tmp/proj"},
						},
						WebTabs:  []string{"/present/My_Server/abc/index.html", "https://example.com"},
						WebRoots: []string{"/tmp/dist", ""},
						CodeRoot: "/tmp/proj",
					},
					{
						ID:          "@13",
						Name:        "custom",
						AgentPreset: "explicit-win-preset",
						Panes: []snapshot.Pane{
							{ID: "%8", Cwd: "/tmp/other"},
						},
					},
				},
			},
			{
				Name: "ops",
				Windows: []snapshot.Window{
					// Grouped window shared between dev & ops -> merged tags, single tab.
					{
						ID:   "@12",
						Name: "editor",
						Panes: []snapshot.Pane{
							{ID: "%7", Cwd: "/tmp/proj"},
						},
					},
				},
			},
		},
	}

	doc, err := ImportTmuxSnapshot(store, snap, ImportTmuxOptions{})
	if err != nil {
		t.Fatalf("ImportTmuxSnapshot: %v", err)
	}
	if doc.Slug != "my_server" || doc.AgentPreset != "ws-default" {
		t.Fatalf("unexpected workspace header: %+v", doc)
	}
	if doc.TagStyles["dev"].Color != "blue" {
		t.Fatalf("tag_styles[dev] = %+v, want blue", doc.TagStyles["dev"])
	}
	if len(doc.TabOrder) != 2 {
		t.Fatalf("TabOrder len = %d, want 2 (shared @12 deduplicated)", len(doc.TabOrder))
	}

	var tab12, tab13 Tab
	for _, tid := range doc.TabOrder {
		tab := doc.Tabs[tid]
		switch tab.LegacyWindowID {
		case "@12":
			tab12 = tab
		case "@13":
			tab13 = tab
		}
	}
	if tab12.ID == "" || tab13.ID == "" {
		t.Fatalf("missing imported tabs: tab12=%+v tab13=%+v", tab12, tab13)
	}
	// @12 had no @rk_win_agent_preset -> inherits dev's @rk_ses_agent_preset.
	if tab12.AgentPreset != "session-preset" {
		t.Fatalf("tab12.AgentPreset = %q, want session-preset", tab12.AgentPreset)
	}
	// @13 had explicit @rk_win_agent_preset -> preserved.
	if tab13.AgentPreset != "explicit-win-preset" {
		t.Fatalf("tab13.AgentPreset = %q, want explicit-win-preset", tab13.AgentPreset)
	}
	if len(tab12.Tags) != 2 || tab12.Tags[0] != "dev" || tab12.Tags[1] != "ops" {
		t.Fatalf("tab12.Tags = %v, want [dev ops]", tab12.Tags)
	}
	if tab12.Note == nil || tab12.Note.Text != "working on grid" || tab12.Note.At != 1766797200 {
		t.Fatalf("tab12.Note = %+v", tab12.Note)
	}

	// Verify URL bridge works directly on imported workspace!
	resolved, err := store.ResolveTarget(doc.Slug, "@12", "%7")
	if err != nil || resolved.TabID != tab12.ID {
		t.Fatalf("ResolveTarget(@12#%%7) = (%+v, %v)", resolved, err)
	}
	resolvedWeb, err := store.ResolveTarget(doc.Slug, "12", "web/2")
	if err != nil || doc.Surfaces[resolvedWeb.SurfaceID].Kind != SurfaceWebview {
		t.Fatalf("ResolveTarget(12#web/2) = (%+v, %v)", resolvedWeb, err)
	}
}
