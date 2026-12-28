package gridstore

import (
	"testing"
)

func TestResolveTargetAndTerminalOwner(t *testing.T) {
	store := NewStore(t.TempDir())
	wsID := NewWorkspaceID()
	tabID := NewTabID()
	stkID := NewStackID()
	sfcTerm := NewSurfaceID()
	resTerm := NewResourceID()
	sfcWeb1 := NewSurfaceID()
	resWeb1 := NewResourceID()
	sfcWeb2 := NewSurfaceID()
	resWeb2 := NewResourceID()
	sfcCode := NewSurfaceID()
	resCode := NewResourceID()

	doc := newTestWorkspace(wsID)
	doc.TabOrder = []string{tabID}
	doc.Tabs[tabID] = Tab{
		ID:             tabID,
		Title:          "work",
		LegacyWindowID: "@12",
		FocusedStackID: stkID,
		Layout: &LayoutNode{
			Type:            LayoutStack,
			ID:              stkID,
			ActiveSurfaceID: sfcTerm,
			SurfaceIDs:      []string{sfcTerm, sfcWeb1, sfcWeb2, sfcCode},
		},
	}
	doc.Surfaces[sfcTerm] = Surface{ID: sfcTerm, Kind: SurfaceTerminal, ResourceID: resTerm}
	doc.Surfaces[sfcWeb1] = Surface{ID: sfcWeb1, Kind: SurfaceWebview, ResourceID: resWeb1}
	doc.Surfaces[sfcWeb2] = Surface{ID: sfcWeb2, Kind: SurfaceWebview, ResourceID: resWeb2}
	doc.Surfaces[sfcCode] = Surface{ID: sfcCode, Kind: SurfaceVSCode, ResourceID: resCode}

	doc.Resources[resTerm] = Resource{
		ID:   resTerm,
		Kind: SurfaceTerminal,
		Terminal: &TerminalResource{
			MuxID:           wsID,
			TerminalID:      1001,
			LastIncarnation: 1,
			LegacyPaneID:    "%7",
		},
	}
	doc.Resources[resWeb1] = Resource{ID: resWeb1, Kind: SurfaceWebview, Webview: &WebviewResource{URL: "/one"}}
	doc.Resources[resWeb2] = Resource{ID: resWeb2, Kind: SurfaceWebview, Webview: &WebviewResource{URL: "/two"}}
	doc.Resources[resCode] = Resource{ID: resCode, Kind: SurfaceVSCode, VSCode: &VSCodeResource{Folder: "/tmp"}}

	if _, _, _, err := store.CreateWorkspace(doc, 0, OpSpec{}); err != nil {
		t.Fatalf("CreateWorkspace: %v", err)
	}

	cases := []struct {
		name    string
		ws      string
		tab     string
		frag    string
		wantSfc string
		wantRes string
	}{
		{"legacy window + pane", "hexokit", "@12", "%7", sfcTerm, resTerm},
		{"numeric window + web/2", "hexokit", "12", "web/2", sfcWeb2, resWeb2},
		{"canonical tab + surface", wsID, tabID, sfcCode, sfcCode, resCode},
		{"kind tty", "hexokit", tabID, "tty", sfcTerm, resTerm},
		{"kind code", "hexokit", tabID, "code", sfcCode, resCode},
		{"kind web", "hexokit", tabID, "web", sfcWeb1, resWeb1},
		{"no fragment", "hexokit", tabID, "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := store.ResolveTargetWithOrigin("https://hk.ts.net", tc.ws, tc.tab, tc.frag)
			if err != nil {
				t.Fatalf("ResolveTarget: %v", err)
			}
			if got.WorkspaceID != wsID || got.TabID != tabID || got.SurfaceID != tc.wantSfc || got.ResourceID != tc.wantRes {
				t.Fatalf("got %+v", got)
			}
			wantPath := "/workspace/hexokit/" + tabID
			if tc.wantSfc != "" {
				wantPath += "#" + tc.wantSfc
			}
			if got.CanonicalPath != wantPath {
				t.Fatalf("CanonicalPath = %q, want %q", got.CanonicalPath, wantPath)
			}
			wantURL := "https://hk.ts.net" + wantPath
			if got.CanonicalURL != wantURL {
				t.Fatalf("CanonicalURL = %q, want %q", got.CanonicalURL, wantURL)
			}
		})
	}

	// ResolveTerminalOwner
	gotDoc, gotTab, gotSfc, found, err := store.ResolveTerminalOwner(wsID, 1001)
	if err != nil || !found || gotDoc.ID != wsID || gotTab == nil || gotTab.ID != tabID || gotSfc == nil || gotSfc.ID != sfcTerm {
		t.Fatalf("ResolveTerminalOwner = (ws=%s tab=%v sfc=%v found=%v err=%v)", gotDoc.ID, gotTab, gotSfc, found, err)
	}
}
