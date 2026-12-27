package gridstore

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAgentStateSidecarReadWriteUpdateAndCorruptTolerance(t *testing.T) {
	base := t.TempDir()
	muxID := NewWorkspaceID()

	// Missing returns (nil, nil)
	got, err := ReadAgentState(base, muxID, 42)
	if err != nil || got != nil {
		t.Fatalf("missing sidecar = (%+v, %v), want (nil, nil)", got, err)
	}

	// Update preserves fields across fires
	if err := UpdateAgentState(base, muxID, 42, func(sc *AgentStateSidecar) {
		sc.AgentSession = "claude:abc"
		sc.State = "active"
		sc.StateAt = 100
	}); err != nil {
		t.Fatalf("UpdateAgentState 1: %v", err)
	}
	if err := UpdateAgentState(base, muxID, 42, func(sc *AgentStateSidecar) {
		sc.State = "waiting"
		sc.StateAt = 105
	}); err != nil {
		t.Fatalf("UpdateAgentState 2: %v", err)
	}

	got, err = ReadAgentState(base, muxID, 42)
	if err != nil || got == nil {
		t.Fatalf("ReadAgentState: (%+v, %v)", got, err)
	}
	if got.AgentSession != "claude:abc" || got.State != "waiting" || got.StateAt != 105 {
		t.Fatalf("unexpected sidecar: %+v", got)
	}

	all := ReadAllAgentStates(base, muxID)
	if len(all) != 1 || all[42].State != "waiting" {
		t.Fatalf("ReadAllAgentStates = %+v", all)
	}

	// Corrupt JSON degrades silently
	path, _ := AgentStatePath(base, muxID, 42)
	if err := os.WriteFile(path, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	gotCorrupt, err := ReadAgentState(base, muxID, 42)
	if err != nil || gotCorrupt != nil {
		t.Fatalf("corrupt sidecar = (%+v, %v), want (nil, nil)", gotCorrupt, err)
	}
	if all2 := ReadAllAgentStates(base, muxID); len(all2) != 0 {
		t.Fatalf("corrupt sidecar should be ignored in ReadAllAgentStates, got %+v", all2)
	}

	// Traversal rejection
	if _, err := AgentStatePath(base, "../bad", 1); err == nil {
		t.Fatal("expected error for invalid mux_id")
	}
}

func TestMuxManagerDialExistingDoesNotSpawn(t *testing.T) {
	muxDir := t.TempDir()
	mgr := NewMuxManager(muxDir, "")
	muxID := NewWorkspaceID()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if mgr.IsSocketPresent(muxID) {
		t.Fatal("expected IsSocketPresent false before any socket exists")
	}
	if _, err := mgr.DialExisting(ctx, muxID); err == nil {
		t.Fatal("expected DialExisting error when socket absent")
	}
	if _, err := os.Stat(filepath.Join(muxDir, muxID)); !os.IsNotExist(err) {
		t.Fatalf("DialExisting must not create state dir %s", muxID)
	}
}
