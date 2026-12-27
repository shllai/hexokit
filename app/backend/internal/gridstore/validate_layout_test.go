package gridstore

import (
	"math"
	"testing"
	"time"
)

func newTestWorkspace(wsID string) WorkspaceDoc {
	return WorkspaceDoc{
		SchemaVersion: SchemaVersion1,
		Rev:           1,
		UpdatedAt:     time.Now().UTC(),
		ID:            wsID,
		Slug:          "hexokit",
		Name:          "HexoKit",
		MuxID:         wsID,
		TabOrder:      []string{},
		Tabs:          map[string]Tab{},
		Surfaces:      map[string]Surface{},
		Resources:     map[string]Resource{},
	}
}

func TestValidateHostAndEmptyWorkspace(t *testing.T) {
	wsID := NewWorkspaceID()
	host := HostDoc{
		SchemaVersion:  SchemaVersion1,
		Rev:            1,
		UpdatedAt:      time.Now().UTC(),
		WorkspaceOrder: []string{wsID},
		Workspaces: map[string]WorkspaceSummary{
			wsID: {ID: wsID, Slug: "hexokit", Name: "HexoKit", MuxID: wsID},
		},
	}
	if err := ValidateHost(host); err != nil {
		t.Fatalf("ValidateHost valid: %v", err)
	}

	// Empty workspace (tab_order: []) must validate cleanly.
	doc := newTestWorkspace(wsID)
	if err := ValidateWorkspace(doc); err != nil {
		t.Fatalf("ValidateWorkspace empty: %v", err)
	}

	// Webview/VSCode/GUI-only tab with zero terminals must validate cleanly.
	tabID := NewTabID()
	stkID := NewStackID()
	sfcWeb := NewSurfaceID()
	resWeb := NewResourceID()
	sfcCode := NewSurfaceID()
	resCode := NewResourceID()
	sfcGUI := NewSurfaceID()
	resGUI := NewResourceID()

	doc.TabOrder = []string{tabID}
	doc.Tabs[tabID] = Tab{
		ID:             tabID,
		Title:          "docs-and-ide",
		FocusedStackID: stkID,
		Layout: &LayoutNode{
			Type:            LayoutStack,
			ID:              stkID,
			ActiveSurfaceID: sfcWeb,
			SurfaceIDs:      []string{sfcWeb, sfcCode, sfcGUI},
		},
	}
	doc.Surfaces[sfcWeb] = Surface{ID: sfcWeb, Kind: SurfaceWebview, ResourceID: resWeb}
	doc.Surfaces[sfcCode] = Surface{ID: sfcCode, Kind: SurfaceVSCode, ResourceID: resCode}
	doc.Surfaces[sfcGUI] = Surface{ID: sfcGUI, Kind: SurfaceGUI, ResourceID: resGUI}
	doc.Resources[resWeb] = Resource{ID: resWeb, Kind: SurfaceWebview, Webview: &WebviewResource{URL: "https://example.com"}}
	doc.Resources[resCode] = Resource{ID: resCode, Kind: SurfaceVSCode, VSCode: &VSCodeResource{Folder: "/tmp"}}
	doc.Resources[resGUI] = Resource{ID: resGUI, Kind: SurfaceGUI, GUI: &GuiResource{App: "Preview"}}

	if err := ValidateWorkspace(doc); err != nil {
		t.Fatalf("ValidateWorkspace zero-terminal tab: %v", err)
	}

	// Unattached terminal resource (0 referencing surfaces, post-CloseDetach) is permitted.
	unattachedRes := NewResourceID()
	doc.Resources[unattachedRes] = Resource{
		ID:       unattachedRes,
		Kind:     SurfaceTerminal,
		Terminal: &TerminalResource{MuxID: wsID, TerminalID: 99, LastIncarnation: 1},
	}
	if err := ValidateWorkspace(doc); err != nil {
		t.Fatalf("ValidateWorkspace unattached resource: %v", err)
	}
}

func TestValidateWorkspaceRejectsInvariants(t *testing.T) {
	wsID := NewWorkspaceID()
	tabA := NewTabID()
	tabB := NewTabID()
	stkA := NewStackID()
	stkB := NewStackID()
	sfc1 := NewSurfaceID()
	res1 := NewResourceID()

	makeValid := func() WorkspaceDoc {
		d := newTestWorkspace(wsID)
		d.TabOrder = []string{tabA, tabB}
		d.Tabs[tabA] = Tab{
			ID:             tabA,
			Title:          "A",
			FocusedStackID: stkA,
			Layout: &LayoutNode{
				Type:            LayoutStack,
				ID:              stkA,
				ActiveSurfaceID: sfc1,
				SurfaceIDs:      []string{sfc1},
			},
		}
		d.Tabs[tabB] = Tab{ID: tabB, Title: "B", Layout: nil}
		d.Surfaces[sfc1] = Surface{ID: sfc1, Kind: SurfaceWebview, ResourceID: res1}
		d.Resources[res1] = Resource{ID: res1, Kind: SurfaceWebview, Webview: &WebviewResource{URL: "/a"}}
		return d
	}

	// Duplicate surface placement across tabs
	dupPlace := makeValid()
	tb := dupPlace.Tabs[tabB]
	tb.FocusedStackID = stkB
	tb.Layout = &LayoutNode{Type: LayoutStack, ID: stkB, ActiveSurfaceID: sfc1, SurfaceIDs: []string{sfc1}}
	dupPlace.Tabs[tabB] = tb
	if err := ValidateWorkspace(dupPlace); err == nil {
		t.Error("expected duplicate surface placement error")
	}

	// Two surfaces pointing to same resource
	dupRes := makeValid()
	sfc2 := NewSurfaceID()
	dupRes.Surfaces[sfc2] = Surface{ID: sfc2, Kind: SurfaceWebview, ResourceID: res1}
	if err := ValidateWorkspace(dupRes); err == nil {
		t.Error("expected 1:1 resource violation error")
	}

	// Bad split weights
	badWeights := makeValid()
	ta := badWeights.Tabs[tabA]
	sfc3 := NewSurfaceID()
	res3 := NewResourceID()
	badWeights.Surfaces[sfc3] = Surface{ID: sfc3, Kind: SurfaceWebview, ResourceID: res3}
	badWeights.Resources[res3] = Resource{ID: res3, Kind: SurfaceWebview, Webview: &WebviewResource{URL: "/b"}}
	ta.Layout = &LayoutNode{
		Type:    LayoutSplit,
		Dir:     SplitHorizontal,
		Weights: []float64{0.6, 0.6},
		Children: []*LayoutNode{
			{Type: LayoutStack, ID: stkA, ActiveSurfaceID: sfc1, SurfaceIDs: []string{sfc1}},
			{Type: LayoutStack, ID: stkB, ActiveSurfaceID: sfc3, SurfaceIDs: []string{sfc3}},
		},
	}
	badWeights.Tabs[tabA] = ta
	if err := ValidateWorkspace(badWeights); err == nil {
		t.Error("expected split weights sum error")
	}
}

func TestLayoutTreeOpsSplitMoveCollapseAndDFS(t *testing.T) {
	wsID := NewWorkspaceID()
	doc := newTestWorkspace(wsID)

	tabA := NewTabID()
	tabB := NewTabID()
	doc.TabOrder = []string{tabA, tabB}
	doc.Tabs[tabA] = Tab{ID: tabA, Title: "Tab A"}
	doc.Tabs[tabB] = Tab{ID: tabB, Title: "Tab B"}

	sfc1 := NewSurfaceID()
	sfc2 := NewSurfaceID()
	sfc3 := NewSurfaceID()
	res1 := NewResourceID()
	res2 := NewResourceID()
	res3 := NewResourceID()
	for i, pair := range [][2]string{{sfc1, res1}, {sfc2, res2}, {sfc3, res3}} {
		doc.Surfaces[pair[0]] = Surface{ID: pair[0], Kind: SurfaceWebview, ResourceID: pair[1]}
		doc.Resources[pair[1]] = Resource{ID: pair[1], Kind: SurfaceWebview, Webview: &WebviewResource{URL: string(rune('a' + i))}}
	}

	// Insert sfc1 into empty Tab A, split horizontally with sfc2, insert sfc3 into Tab B.
	ta := doc.Tabs[tabA]
	if err := InsertIntoStack(&ta, "", sfc1, -1); err != nil {
		t.Fatalf("InsertIntoStack: %v", err)
	}
	stk1 := ta.FocusedStackID
	stk2, err := SplitStack(&ta, stk1, SplitHorizontal, true, 0.4, sfc2)
	if err != nil {
		t.Fatalf("SplitStack: %v", err)
	}
	doc.Tabs[tabA] = ta

	tb := doc.Tabs[tabB]
	if err := InsertIntoStack(&tb, "", sfc3, -1); err != nil {
		t.Fatalf("InsertIntoStack B: %v", err)
	}
	doc.Tabs[tabB] = tb

	if err := ValidateWorkspace(doc); err != nil {
		t.Fatalf("ValidateWorkspace after split: %v", err)
	}

	// Verify DFS order in Tab A: sfc1 then sfc2.
	dfs := DFSSurfaces(doc.Tabs[tabA].Layout)
	if len(dfs) != 2 || dfs[0] != sfc1 || dfs[1] != sfc2 {
		t.Fatalf("DFSSurfaces = %v, want [%s %s]", dfs, sfc1, sfc2)
	}

	// SetSplitWeights on root
	ta = doc.Tabs[tabA]
	if err := SetSplitWeights(&ta, nil, []float64{3, 1}); err != nil {
		t.Fatalf("SetSplitWeights: %v", err)
	}
	if math.Abs(ta.Layout.Weights[0]-0.75) > 1e-6 || math.Abs(ta.Layout.Weights[1]-0.25) > 1e-6 {
		t.Fatalf("normalized weights = %v, want [0.75 0.25]", ta.Layout.Weights)
	}
	doc.Tabs[tabA] = ta

	// MoveSurface sfc2 from Tab A -> Tab B (Tab A split must collapse back to single stack stk1).
	if err := MoveSurface(&doc, sfc2, tabB, "", -1); err != nil {
		t.Fatalf("MoveSurface cross-tab: %v", err)
	}
	if doc.Tabs[tabA].Layout == nil || doc.Tabs[tabA].Layout.Type != LayoutStack || doc.Tabs[tabA].Layout.ID != stk1 {
		t.Fatalf("Tab A did not collapse single-child split: %+v", doc.Tabs[tabA].Layout)
	}
	if doc.Tabs[tabA].FocusedStackID != stk1 {
		t.Fatalf("Tab A focused_stack_id = %s, want %s", doc.Tabs[tabA].FocusedStackID, stk1)
	}
	dfsB := DFSSurfaces(doc.Tabs[tabB].Layout)
	if len(dfsB) != 2 || dfsB[0] != sfc3 || dfsB[1] != sfc2 {
		t.Fatalf("Tab B DFSSurfaces = %v, want [%s %s]", dfsB, sfc3, sfc2)
	}

	// ReorderStackSurfaces & SelectSurface & FocusStack
	tb = doc.Tabs[tabB]
	if err := ReorderStackSurfaces(&tb, tb.FocusedStackID, []string{sfc2, sfc3}); err != nil {
		t.Fatalf("ReorderStackSurfaces: %v", err)
	}
	if err := SelectSurface(&tb, sfc3); err != nil {
		t.Fatalf("SelectSurface: %v", err)
	}
	if err := FocusStack(&tb, tb.FocusedStackID); err != nil {
		t.Fatalf("FocusStack: %v", err)
	}
	if tb.Layout.ActiveSurfaceID != sfc3 {
		t.Fatalf("ActiveSurfaceID = %s, want %s", tb.Layout.ActiveSurfaceID, sfc3)
	}
	doc.Tabs[tabB] = tb
	_ = stk2

	if err := ValidateWorkspace(doc); err != nil {
		t.Fatalf("ValidateWorkspace final: %v", err)
	}
}

func TestMoveSurfaceWithOptionsSplitAndNoOp(t *testing.T) {
	wsID := NewWorkspaceID()
	doc := newTestWorkspace(wsID)

	tabA := NewTabID()
	tabB := NewTabID()
	doc.TabOrder = []string{tabA, tabB}
	doc.Tabs[tabA] = Tab{ID: tabA, Title: "Tab A"}
	doc.Tabs[tabB] = Tab{ID: tabB, Title: "Tab B"}

	sfc1 := NewSurfaceID()
	sfc2 := NewSurfaceID()
	sfc3 := NewSurfaceID()
	res1 := NewResourceID()
	res2 := NewResourceID()
	res3 := NewResourceID()
	for i, pair := range [][2]string{{sfc1, res1}, {sfc2, res2}, {sfc3, res3}} {
		doc.Surfaces[pair[0]] = Surface{ID: pair[0], Kind: SurfaceWebview, ResourceID: pair[1]}
		doc.Resources[pair[1]] = Resource{ID: pair[1], Kind: SurfaceWebview, Webview: &WebviewResource{URL: string(rune('a' + i))}}
	}

	ta := doc.Tabs[tabA]
	if err := InsertIntoStack(&ta, "", sfc1, -1); err != nil {
		t.Fatal(err)
	}
	stk1 := ta.FocusedStackID
	if err := InsertIntoStack(&ta, stk1, sfc2, -1); err != nil {
		t.Fatal(err)
	}
	doc.Tabs[tabA] = ta

	tb := doc.Tabs[tabB]
	if err := InsertIntoStack(&tb, "", sfc3, -1); err != nil {
		t.Fatal(err)
	}
	stk3 := tb.FocusedStackID
	doc.Tabs[tabB] = tb

	// 1. Splitting sfc3 (sole surface in stk3) onto stk3 or root of Tab B is a safe no-op.
	if err := MoveSurfaceWithOptions(&doc, MoveSurfaceOptions{
		SurfaceID:     sfc3,
		TargetTabID:   tabB,
		TargetStackID: stk3,
		SplitDir:      "h",
		SplitAfter:    true,
	}); err != nil {
		t.Fatalf("self split no-op failed: %v", err)
	}
	if doc.Tabs[tabB].Layout.Type != LayoutStack {
		t.Fatalf("expected Tab B layout to stay single stack, got %+v", doc.Tabs[tabB].Layout)
	}
	if err := MoveSurfaceWithOptions(&doc, MoveSurfaceOptions{
		SurfaceID:   sfc3,
		TargetTabID: tabB,
		SplitDir:    "v",
		SplitRoot:   true,
	}); err != nil {
		t.Fatalf("self root split no-op failed: %v", err)
	}
	if doc.Tabs[tabB].Layout.Type != LayoutStack {
		t.Fatalf("expected Tab B layout to stay single stack after root no-op, got %+v", doc.Tabs[tabB].Layout)
	}

	// 2. Splitting sfc2 out of multi-surface stk1 beside stk1 (SplitAfter: true).
	if err := MoveSurfaceWithOptions(&doc, MoveSurfaceOptions{
		SurfaceID:     sfc2,
		TargetTabID:   tabA,
		TargetStackID: stk1,
		SplitDir:      "h",
		SplitAfter:    true,
		SplitRatio:    0.4,
	}); err != nil {
		t.Fatalf("split out of multi-surface stack failed: %v", err)
	}
	if doc.Tabs[tabA].Layout.Type != LayoutSplit || len(doc.Tabs[tabA].Layout.Children) != 2 {
		t.Fatalf("expected Tab A root split with 2 children, got %+v", doc.Tabs[tabA].Layout)
	}
	if got := DFSSurfaces(doc.Tabs[tabA].Layout); len(got) != 2 || got[0] != sfc1 || got[1] != sfc2 {
		t.Fatalf("Tab A DFS = %v, want [%s %s]", got, sfc1, sfc2)
	}

	// 3. Split sfc1 onto Tab A root (SplitAfter: false, vertical) — insert-before-remove
	// wraps [stk1, stk2], places newStack(sfc1) on top, and collapses old stk1 leaving [newStack(sfc1), stk2].
	if err := MoveSurfaceWithOptions(&doc, MoveSurfaceOptions{
		SurfaceID:   sfc1,
		TargetTabID: tabA,
		SplitDir:    "v",
		SplitAfter:  false,
		SplitRoot:   true,
	}); err != nil {
		t.Fatalf("SplitRoot move failed: %v", err)
	}
	if doc.Tabs[tabA].Layout.Type != LayoutSplit || doc.Tabs[tabA].Layout.Dir != SplitVertical {
		t.Fatalf("expected vertical root split, got %+v", doc.Tabs[tabA].Layout)
	}
	if got := DFSSurfaces(doc.Tabs[tabA].Layout); len(got) != 2 || got[0] != sfc1 || got[1] != sfc2 {
		t.Fatalf("Tab A DFS after root split = %v, want [%s %s]", got, sfc1, sfc2)
	}

	// 4. Cross-tab split-on-move: move sfc2 from Tab A to left of stk3 in Tab B.
	// Tab A must collapse its vertical split back to a single stack holding sfc1.
	if err := MoveSurfaceWithOptions(&doc, MoveSurfaceOptions{
		SurfaceID:     sfc2,
		TargetTabID:   tabB,
		TargetStackID: stk3,
		SplitDir:      "h",
		SplitAfter:    false,
	}); err != nil {
		t.Fatalf("cross-tab split-on-move failed: %v", err)
	}
	if doc.Tabs[tabA].Layout.Type != LayoutStack {
		t.Fatalf("Tab A did not collapse to stack after cross-tab split move: %+v", doc.Tabs[tabA].Layout)
	}
	if gotB := DFSSurfaces(doc.Tabs[tabB].Layout); len(gotB) != 2 || gotB[0] != sfc2 || gotB[1] != sfc3 {
		t.Fatalf("Tab B DFS = %v, want [%s %s]", gotB, sfc2, sfc3)
	}

	// 5. Same-stack reorder with empty TargetStackID (resolves via FocusedStackID/first stack).
	tb = doc.Tabs[tabB]
	tb.Layout = &LayoutNode{
		Type:            LayoutStack,
		ID:              stk3,
		ActiveSurfaceID: sfc2,
		SurfaceIDs:      []string{sfc2, sfc3},
	}
	tb.FocusedStackID = stk3
	doc.Tabs[tabB] = tb
	if err := MoveSurfaceWithOptions(&doc, MoveSurfaceOptions{
		SurfaceID:   sfc3,
		TargetTabID: tabB,
		Index:       0,
	}); err != nil {
		t.Fatalf("same-stack reorder with empty TargetStackID failed: %v", err)
	}
	if gotB := DFSSurfaces(doc.Tabs[tabB].Layout); len(gotB) != 2 || gotB[0] != sfc3 || gotB[1] != sfc2 {
		t.Fatalf("Tab B DFS after empty-TargetStackID reorder = %v, want [%s %s]", gotB, sfc3, sfc2)
	}

	// 6. Solo-self split no-op when TargetStackID == "" AND FocusedStackID == "".
	ta = doc.Tabs[tabA]
	ta.FocusedStackID = ""
	doc.Tabs[tabA] = ta
	if err := MoveSurfaceWithOptions(&doc, MoveSurfaceOptions{
		SurfaceID:   sfc1,
		TargetTabID: tabA,
		SplitDir:    "h",
		SplitAfter:  true,
	}); err != nil {
		t.Fatalf("solo-self split no-op with empty TargetStackID/FocusedStackID failed: %v", err)
	}
	if doc.Tabs[tabA].Layout.Type != LayoutStack {
		t.Fatalf("expected Tab A to stay single stack, got %+v", doc.Tabs[tabA].Layout)
	}
}
