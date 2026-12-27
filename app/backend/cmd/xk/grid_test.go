package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"hexokit/internal/gridstore"
	"hexokit/internal/hexomux"
	"hexokit/internal/snapshot"
)

func TestGridImportTmuxCLI(t *testing.T) {
	store := gridstore.NewStore(t.TempDir())
	origCap := gridImportCaptureFn
	origStore := gridImportStoreFn
	gridImportCaptureFn = func(_ context.Context, server string) (*snapshot.Snapshot, error) {
		return &snapshot.Snapshot{
			Server:  server,
			TakenAt: time.Now().UTC(),
			Sessions: []snapshot.Session{
				{
					Name:        "main",
					AgentPreset: "claude",
					Windows: []snapshot.Window{
						{ID: "@1", Name: "shell", Panes: []snapshot.Pane{{ID: "%1", Cwd: "/tmp"}}},
					},
				},
			},
		}, nil
	}
	gridImportStoreFn = func() (*gridstore.Store, error) { return store, nil }
	t.Cleanup(func() {
		gridImportCaptureFn = origCap
		gridImportStoreFn = origStore
	})

	stdout, _, err := runRootArgs(t, "grid", "import-tmux", "demo", "--json")
	if err != nil {
		t.Fatalf("xk grid import-tmux: %v", err)
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			WorkspaceID string `json:"workspace_id"`
			Slug        string `json:"slug"`
			Tabs        int    `json:"tabs"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Fatalf("unmarshal: %v (%q)", err, stdout)
	}
	if !env.OK || env.Result.Slug != "demo" || env.Result.Tabs != 1 {
		t.Fatalf("unexpected envelope: %+v", env)
	}
}

func TestMuxGridSendCapturePanesKill(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}

	store := gridstore.NewStore(t.TempDir())
	muxDir := t.TempDir()
	muxMgr := gridstore.NewMuxManager(muxDir, "")
	stateDir := t.TempDir()
	svc := gridstore.NewService(store, muxMgr, gridstore.ServiceOptions{AgentStateDir: stateDir})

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

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	wsDoc, tab, _, err := svc.CreateTab(ctx, wsID, gridstore.CreateTabReq{
		ExpectedRev: 1,
		Title:       "mux-cli",
		Surface: &gridstore.SurfaceSpec{
			Kind: gridstore.SurfaceTerminal,
			Terminal: &gridstore.TerminalSpawnSpec{
				Cwd:  t.TempDir(),
				Argv: []string{"/bin/sh"},
				Cols: 80,
				Rows: 24,
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateTab: %v", err)
	}
	sfcID := gridstore.DFSSurfaces(tab.Layout)[0]
	resID := wsDoc.Surfaces[sfcID].ResourceID
	termID := wsDoc.Resources[resID].Terminal.TerminalID

	t.Cleanup(func() {
		if c, cerr := muxMgr.DialExisting(context.Background(), wsID); cerr == nil {
			defer c.Close()
			if list, lerr := c.ListTerminals(context.Background()); lerr == nil {
				for _, tm := range list {
					_ = c.CloseTerminal(context.Background(), tm.Ref, true)
				}
			}
		}
	})

	origStore := muxGridStoreFn
	origMux := muxGridMuxManagerFn
	origState := muxGridStateDirFn
	muxGridStoreFn = func() (*gridstore.Store, error) { return store, nil }
	muxGridMuxManagerFn = func() *gridstore.MuxManager { return muxMgr }
	muxGridStateDirFn = func() string { return stateDir }
	t.Cleanup(func() {
		muxGridStoreFn = origStore
		muxGridMuxManagerFn = origMux
		muxGridStateDirFn = origState
	})

	// xk mux panes --mux <wsID>
	panesOut, _, err := runRootArgs(t, "mux", "panes", "--mux", wsID, "--json")
	if err != nil || !strings.Contains(panesOut, fmt.Sprintf(`"%d"`, termID)) {
		t.Fatalf("mux panes = %q, err=%v", panesOut, err)
	}

	// xk mux send <sfc_id> "echo GRID_MUX_HELLO"
	sendOut, _, err := runRootArgs(t, "mux", "send", sfcID, "echo GRID_MUX_HELLO")
	if err != nil || !strings.HasPrefix(sendOut, "delivered ") {
		t.Fatalf("mux send = %q, err=%v", sendOut, err)
	}

	// Wait briefly for shell to echo GRID_MUX_HELLO then capture via xk mux capture
	deadline := time.Now().Add(3 * time.Second)
	captured := ""
	for time.Now().Before(deadline) {
		capOut, _, cerr := runRootArgs(t, "mux", "capture", sfcID, "--raw")
		if cerr == nil && strings.Contains(capOut, "GRID_MUX_HELLO") {
			captured = capOut
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(captured, "GRID_MUX_HELLO") {
		t.Fatalf("mux capture did not observe GRID_MUX_HELLO; got %q", captured)
	}

	// xk mux await with agent-state sidecar
	if err := gridstore.WriteAgentState(stateDir, gridstore.AgentStateSidecar{
		MuxID:      wsID,
		TerminalID: termID,
		State:      "idle",
		StateAt:    time.Now().Unix(),
	}); err != nil {
		t.Fatal(err)
	}
	awaitOut, _, err := runRootArgs(t, "mux", "await", sfcID, "--until", "idle", "--timeout", "2")
	if err != nil || strings.TrimSpace(awaitOut) != "idle" {
		t.Fatalf("mux await = %q, err=%v", awaitOut, err)
	}

	// xk mux kill <sfc_id>
	killOut, _, err := runRootArgs(t, "mux", "kill", sfcID)
	if err != nil || !strings.HasPrefix(killOut, "killed ") {
		t.Fatalf("mux kill = %q, err=%v", killOut, err)
	}

	// Verify terminal is closed on hexomuxd
	c, err := muxMgr.DialExisting(ctx, wsID)
	if err == nil {
		defer c.Close()
		list, _ := c.ListTerminals(ctx)
		for _, tm := range list {
			if tm.Ref.TerminalID == termID && tm.State.Kind == hexomux.TerminalStateRunning {
				t.Fatalf("expected terminal %d to be closed after mux kill", termID)
			}
		}
	}
}
