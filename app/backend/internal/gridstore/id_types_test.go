package gridstore

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestULIDGenerationAndValidation(t *testing.T) {
	ws := NewWorkspaceID()
	tab := NewTabID()
	stk := NewStackID()
	sfc := NewSurfaceID()
	res := NewResourceID()

	if err := ValidateWorkspaceID(ws); err != nil {
		t.Fatalf("ValidateWorkspaceID(%q): %v", ws, err)
	}
	if err := ValidateTabID(tab); err != nil {
		t.Fatalf("ValidateTabID(%q): %v", tab, err)
	}
	if err := ValidateStackID(stk); err != nil {
		t.Fatalf("ValidateStackID(%q): %v", stk, err)
	}
	if err := ValidateSurfaceID(sfc); err != nil {
		t.Fatalf("ValidateSurfaceID(%q): %v", sfc, err)
	}
	if err := ValidateResourceID(res); err != nil {
		t.Fatalf("ValidateResourceID(%q): %v", res, err)
	}

	// Cross-prefix rejection
	if err := ValidateWorkspaceID(tab); err == nil {
		t.Errorf("expected ValidateWorkspaceID to reject tab id %q", tab)
	}

	// Monotonic within the same millisecond
	fixed := time.UnixMilli(1766797200000)
	var gen ulidGen
	prev := gen.next(fixed)
	for i := 0; i < 64; i++ {
		cur := gen.next(fixed)
		if cur <= prev {
			t.Fatalf("non-monotonic ULID at step %d: prev=%q cur=%q", i, prev, cur)
		}
		prev = cur
	}
}

func TestAllowlistValidatorsRejectTraversalAndControl(t *testing.T) {
	bad := []string{
		"",
		"../etc/passwd",
		"ws_01JH8888888888888888888888/../../x",
		"foo/bar",
		`foo\bar`,
		"foo\x00bar",
		"foo\nbar",
		"foo..bar",
	}
	for _, s := range bad {
		if err := ValidateID(PrefixWorkspace, s); err == nil {
			t.Errorf("ValidateID accepted %q", s)
		}
		if err := ValidateWorkspaceSlug(s); err == nil {
			t.Errorf("ValidateWorkspaceSlug accepted %q", s)
		}
		if err := ValidateTag(s); err == nil {
			t.Errorf("ValidateTag accepted %q", s)
		}
		if err := ValidateOpID(s); err == nil {
			t.Errorf("ValidateOpID accepted %q", s)
		}
		if err := ValidateClosedID(s); err == nil {
			t.Errorf("ValidateClosedID accepted %q", s)
		}
	}

	if err := ValidateWorkspaceSlug("hexokit-main.v1"); err != nil {
		t.Errorf("ValidateWorkspaceSlug valid rejected: %v", err)
	}
	if err := ValidateWorkspaceSlug("UpperCase"); err == nil {
		t.Errorf("ValidateWorkspaceSlug must reject uppercase")
	}
	if err := ValidateWorkspaceSlug(strings.Repeat("a", 65)); err == nil {
		t.Errorf("ValidateWorkspaceSlug must reject >64 chars")
	}
	if err := ValidateTag("plan-grid"); err != nil {
		t.Errorf("ValidateTag valid rejected: %v", err)
	}
	if err := ValidateOpID("op_123:abc"); err != nil {
		t.Errorf("ValidateOpID valid rejected: %v", err)
	}
	if err := ValidateClosedID("1766797200000000000"); err != nil {
		t.Errorf("ValidateClosedID valid rejected: %v", err)
	}
}

func TestClosedSetEnumsRoundTrip(t *testing.T) {
	for _, k := range []SurfaceKind{SurfaceTerminal, SurfaceWebview, SurfaceVSCode, SurfaceGUI} {
		parsed, err := ParseSurfaceKind(k.String())
		if err != nil || parsed != k {
			t.Fatalf("SurfaceKind %q roundtrip = (%q, %v)", k, parsed, err)
		}
	}
	if _, err := ParseSurfaceKind("bogus"); err == nil {
		t.Fatal("expected error for bogus SurfaceKind")
	}

	for _, n := range []LayoutNodeType{LayoutSplit, LayoutStack} {
		parsed, err := ParseLayoutNodeType(n.String())
		if err != nil || parsed != n {
			t.Fatalf("LayoutNodeType %q roundtrip = (%q, %v)", n, parsed, err)
		}
	}
	if _, err := ParseLayoutNodeType("bogus"); err == nil {
		t.Fatal("expected error for bogus LayoutNodeType")
	}

	for _, d := range []SplitDir{SplitHorizontal, SplitVertical} {
		parsed, err := ParseSplitDir(d.String())
		if err != nil || parsed != d {
			t.Fatalf("SplitDir %q roundtrip = (%q, %v)", d, parsed, err)
		}
	}
	if _, err := ParseSplitDir("x"); err == nil {
		t.Fatal("expected error for bogus SplitDir")
	}

	for _, s := range []TerminalLiveState{
		TerminalLive, TerminalExited, TerminalRestorable,
		TerminalMissing, TerminalDaemonUnavailable, TerminalUnattached,
	} {
		parsed, err := ParseTerminalLiveState(s.String())
		if err != nil || parsed != s {
			t.Fatalf("TerminalLiveState %q roundtrip = (%q, %v)", s, parsed, err)
		}
	}
	if _, err := ParseTerminalLiveState("bogus"); err == nil {
		t.Fatal("expected error for bogus TerminalLiveState")
	}

	for _, s := range []SurfaceLiveState{
		SurfaceLoading, SurfaceReady, SurfaceUnreachable,
		SurfaceBlocked, SurfaceCodeServerUnavailable, SurfaceGUIUnavailable,
	} {
		parsed, err := ParseSurfaceLiveState(s.String())
		if err != nil || parsed != s {
			t.Fatalf("SurfaceLiveState %q roundtrip = (%q, %v)", s, parsed, err)
		}
	}
	if _, err := ParseSurfaceLiveState("bogus"); err == nil {
		t.Fatal("expected error for bogus SurfaceLiveState")
	}

	for _, m := range []CloseMode{CloseDetach, CloseTerminate} {
		parsed, err := ParseCloseMode(m.String())
		if err != nil || parsed != m {
			t.Fatalf("CloseMode %q roundtrip = (%q, %v)", m, parsed, err)
		}
	}
	if _, err := ParseCloseMode("bogus"); err == nil {
		t.Fatal("expected error for bogus CloseMode")
	}

	for _, h := range []StoreHealth{StoreOK, StoreCorrupt} {
		parsed, err := ParseStoreHealth(h.String())
		if err != nil || parsed != h {
			t.Fatalf("StoreHealth %q roundtrip = (%q, %v)", h, parsed, err)
		}
	}
	if _, err := ParseStoreHealth("bogus"); err == nil {
		t.Fatal("expected error for bogus StoreHealth")
	}

	for _, a := range []LayoutAction{
		LayoutActionFocusStack, LayoutActionSelectSurface,
		LayoutActionReorderStack, LayoutActionSetSplitWeights,
	} {
		parsed, err := ParseLayoutAction(a.String())
		if err != nil || parsed != a {
			t.Fatalf("LayoutAction %q roundtrip = (%q, %v)", a, parsed, err)
		}
	}
	if _, err := ParseLayoutAction("bogus"); err == nil {
		t.Fatal("expected error for bogus LayoutAction")
	}

	for _, k := range []ClosedKind{ClosedTab, ClosedSurface} {
		parsed, err := ParseClosedKind(k.String())
		if err != nil || parsed != k {
			t.Fatalf("ClosedKind %q roundtrip = (%q, %v)", k, parsed, err)
		}
	}
	if _, err := ParseClosedKind("bogus"); err == nil {
		t.Fatal("expected error for bogus ClosedKind")
	}
}

func TestSchemaJSONRoundTrip(t *testing.T) {
	wsID := NewWorkspaceID()
	tabID := NewTabID()
	stkID := NewStackID()
	sfcID := NewSurfaceID()
	resID := NewResourceID()

	doc := WorkspaceDoc{
		SchemaVersion: SchemaVersion1,
		Rev:           42,
		UpdatedAt:     time.Unix(1766797200, 0).UTC(),
		ID:            wsID,
		Slug:          "hexokit",
		Name:          "HexoKit",
		MuxID:         wsID,
		TabOrder:      []string{tabID},
		Tabs: map[string]Tab{
			tabID: {
				ID:             tabID,
				Title:          "grid-dev",
				Tags:           []string{"plan-grid"},
				FocusedStackID: stkID,
				Layout: &LayoutNode{
					Type:            LayoutStack,
					ID:              stkID,
					ActiveSurfaceID: sfcID,
					SurfaceIDs:      []string{sfcID},
				},
			},
		},
		Surfaces: map[string]Surface{
			sfcID: {ID: sfcID, Kind: SurfaceTerminal, ResourceID: resID},
		},
		Resources: map[string]Resource{
			resID: {
				ID:   resID,
				Kind: SurfaceTerminal,
				Terminal: &TerminalResource{
					MuxID:           wsID,
					TerminalID:      1001,
					LastIncarnation: 1,
					Spawn:           &TerminalSpawnSpec{Cwd: "/tmp", Argv: []string{"/bin/sh"}, Cols: 120, Rows: 36},
				},
			},
		},
	}

	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded WorkspaceDoc
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if decoded.ID != wsID || decoded.Rev != 42 || decoded.Tabs[tabID].Layout.ID != stkID {
		t.Fatalf("decoded mismatch: %+v", decoded)
	}
}
