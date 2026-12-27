package main

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"hexokit/internal/gridstore"
)

func TestAgentHookHexomuxSidecarAndNeverFail(t *testing.T) {
	stateDir := t.TempDir()
	muxID := gridstore.NewWorkspaceID()

	origEnv := agentHookHexomuxEnvFn
	origDir := agentHookStateDirFn
	origStdin := hookStdinFn
	origNow := hookNowFn

	agentHookStateDirFn = func() string { return stateDir }
	agentHookHexomuxEnvFn = func() (string, string, string) {
		return "1001", "2", "/tmp/state/mux/" + muxID + "/hexomux.sock"
	}
	hookNowFn = func() time.Time { return time.Unix(1766797200, 0).UTC() }
	t.Cleanup(func() {
		agentHookHexomuxEnvFn = origEnv
		agentHookStateDirFn = origDir
		hookStdinFn = origStdin
		hookNowFn = origNow
	})
	t.Setenv("TMUX_PANE", "")

	// Active turn hook with session_id
	hookStdinFn = func() io.Reader {
		return strings.NewReader(`{"session_id":"sess-abc","hook_event_name":"UserPromptSubmit"}`)
	}
	runAgentHook(context.Background(), "claude", "active", hookFlagSet{chatField: "session_id", chatFieldSet: true})

	sc, err := gridstore.ReadAgentState(stateDir, muxID, 1001)
	if err != nil || sc == nil {
		t.Fatalf("ReadAgentState = (%+v, %v)", sc, err)
	}
	if sc.State != "active" || sc.Incarnation != 2 || sc.AgentSession != "claude:sess-abc" || sc.StateAt != 1766797200 {
		t.Fatalf("unexpected sidecar: %+v", sc)
	}

	// Stop idle with last_assistant_message sets AgentResult
	hookStdinFn = func() io.Reader {
		return strings.NewReader(`{"session_id":"sess-abc","hook_event_name":"Stop","last_assistant_message":"done"}`)
	}
	runAgentHook(context.Background(), "claude", "idle", hookFlagSet{chatField: "session_id", chatFieldSet: true})
	sc2, err := gridstore.ReadAgentState(stateDir, muxID, 1001)
	if err != nil || sc2 == nil || sc2.State != "idle" || sc2.AgentResult == "" {
		t.Fatalf("after idle: %+v, err=%v", sc2, err)
	}

	// Invalid HEXOMUX_* inputs must still exit 0 silently (never-fail contract)
	agentHookHexomuxEnvFn = func() (string, string, string) {
		return "not-a-number", "1", "/tmp/state/mux/../evil/hexomux.sock"
	}
	_, _, err = runRootArgs(t, "agent", "hook", "--agent", "claude", "active")
	if err != nil {
		t.Fatalf("expected exit 0 on invalid HEXOMUX_*, got %v", err)
	}
}
