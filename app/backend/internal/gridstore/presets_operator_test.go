package gridstore

import (
	"context"
	"os/exec"
	"testing"
	"time"
)

func TestGridPresetsPrecedenceAndSweep(t *testing.T) {
	store := NewStore(t.TempDir())
	wsID := NewWorkspaceID()
	tab1 := NewTabID()
	tab2 := NewTabID()

	doc := newTestWorkspace(wsID)
	doc.AgentPreset = "night"
	doc.TabOrder = []string{tab1, tab2}
	doc.Tabs[tab1] = Tab{ID: tab1, Title: "t1", AgentPreset: "claude-codex"}
	doc.Tabs[tab2] = Tab{ID: tab2, Title: "t2"}

	if _, _, _, err := store.CreateWorkspace(doc, 0, OpSpec{}); err != nil {
		t.Fatal(err)
	}

	// Tab > Workspace
	p1, src1 := ResolveGridPreset(doc.Tabs[tab1].AgentPreset, doc.AgentPreset, "t1", doc.Slug)
	if p1 != "claude-codex" || src1 != "tab t1" {
		t.Fatalf("t1 preset = (%q, %q)", p1, src1)
	}
	p2, src2 := ResolveGridPreset(doc.Tabs[tab2].AgentPreset, doc.AgentPreset, "t2", doc.Slug)
	if p2 != "night" || src2 != "workspace hexokit" {
		t.Fatalf("t2 preset = (%q, %q)", p2, src2)
	}

	// SweepPresetRename night -> late
	n, err := store.SweepPresetRename("night", "late")
	if err != nil || n != 1 {
		t.Fatalf("SweepPresetRename = (%d, %v)", n, err)
	}
	after, err := store.ReadWorkspace(wsID)
	if err != nil || after.AgentPreset != "late" || after.Tabs[tab1].AgentPreset != "claude-codex" {
		t.Fatalf("after rename = %+v, err=%v", after, err)
	}

	// SweepPresetDelete claude-codex -> ""
	n2, err := store.SweepPresetDelete("claude-codex")
	if err != nil || n2 != 1 {
		t.Fatalf("SweepPresetDelete = (%d, %v)", n2, err)
	}
	after2, err := store.ReadWorkspace(wsID)
	if err != nil || after2.Tabs[tab1].AgentPreset != "" || after2.AgentPreset != "late" {
		t.Fatalf("after delete = %+v, err=%v", after2, err)
	}
}

func TestSpawnOperatorTabBridge(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH")
	}

	store := NewStore(t.TempDir())
	muxDir := t.TempDir()
	muxMgr := NewMuxManager(muxDir, "")
	svc := NewService(store, muxMgr, ServiceOptions{})

	wsID := NewWorkspaceID()
	doc := newTestWorkspace(wsID)
	doc.Ephemeral = true
	if _, _, _, err := store.CreateWorkspace(doc, 0, OpSpec{}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := svc.SpawnOperatorTab(ctx, OperatorTabSpec{
		Workspace: "hexokit",
		Group:     "plan-grid",
		PlanIssue: "SHL-98",
		Note:      "auto-spawned",
		Cwd:       t.TempDir(),
		Argv:      []string{"/bin/sh", "-c", "sleep 30"},
	})
	if err != nil {
		t.Fatalf("SpawnOperatorTab: %v", err)
	}
	t.Cleanup(func() {
		_, _, _ = svc.CloseTab(context.Background(), wsID, res.TabID, CloseReq{
			ExpectedRev: 2,
			Mode:        string(CloseTerminate),
		})
		killMuxSocket(t, muxMgr, wsID)
	})

	wsAfter, err := store.ReadWorkspace(wsID)
	if err != nil {
		t.Fatal(err)
	}
	tab := wsAfter.Tabs[res.TabID]
	if len(tab.Tags) != 1 || tab.Tags[0] != "plan-grid" || tab.OriginGroup != "plan-grid" || tab.Owner != "operator" || tab.PlanIssue != "SHL-98" {
		t.Fatalf("unexpected operator tab metadata: %+v", tab)
	}
	if tab.Note == nil || tab.Note.Text != "auto-spawned" {
		t.Fatalf("expected note, got %+v", tab.Note)
	}
}

func killMuxSocket(t *testing.T, mgr *MuxManager, muxID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := mgr.DialExisting(ctx, muxID)
	if err != nil {
		return
	}
	defer c.Close()
	terms, err := c.ListTerminals(ctx)
	if err != nil {
		return
	}
	for _, tm := range terms {
		_ = c.CloseTerminal(ctx, tm.Ref, true)
	}
}
