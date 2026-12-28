package gridstore

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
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

func TestMuxManagerStopEdgeCases(t *testing.T) {
	muxDir := t.TempDir()
	mgr := NewMuxManager(muxDir, "")

	// Invalid muxID fails validation
	if err := mgr.Stop("../bad"); err == nil {
		t.Fatal("expected error for invalid mux_id")
	}

	// Missing hexomuxd.pid with stale socket cleans socket and returns nil
	muxID1 := NewWorkspaceID()
	stateDir1, err := mgr.StateDir(muxID1)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir1, 0o700); err != nil {
		t.Fatal(err)
	}
	sock1 := filepath.Join(stateDir1, "hexomux.sock")
	if err := os.WriteFile(sock1, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Stop(muxID1); err != nil {
		t.Fatalf("Stop missing pid: %v", err)
	}
	if _, err := os.Stat(sock1); !os.IsNotExist(err) {
		t.Fatalf("expected stale socket removed, got err=%v", err)
	}

	// SIGTERM-resistant process escalates to SIGKILL and cleans pid/sock
	muxID2 := NewWorkspaceID()
	stateDir2, err := mgr.StateDir(muxID2)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir2, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	readyFile := filepath.Join(stateDir2, "trap.ready")
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `trap '' TERM; printf ready > "$1"; sleep 30`, "_", readyFile)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start stubborn process: %v", err)
	}
	pid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	// Wait until /bin/sh has installed its SIGTERM trap so Stop deterministically exercises SIGKILL escalation.
	readyDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(readyDeadline) {
		if _, rerr := os.Stat(readyFile); rerr == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, rerr := os.Stat(readyFile); rerr != nil {
		t.Fatalf("stubborn process did not become ready: %v", rerr)
	}

	pidFile2 := filepath.Join(stateDir2, "hexomuxd.pid")
	sockFile2 := filepath.Join(stateDir2, "hexomux.sock")
	if err := os.WriteFile(pidFile2, []byte(fmt.Sprintf("%d\n", pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sockFile2, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := mgr.Stop(muxID2); err != nil {
		t.Fatalf("Stop stubborn process: %v", err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatalf("process %d did not exit after Stop SIGKILL escalation", pid)
	}
	if _, err := os.Stat(pidFile2); !os.IsNotExist(err) {
		t.Fatalf("expected pid file removed, got err=%v", err)
	}
	if _, err := os.Stat(sockFile2); !os.IsNotExist(err) {
		t.Fatalf("expected sock file removed, got err=%v", err)
	}
}
