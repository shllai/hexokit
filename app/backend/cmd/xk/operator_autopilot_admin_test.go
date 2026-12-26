package main

import (
	"strings"
	"testing"

	"hexokit/internal/operator"

	"github.com/spf13/cobra"
)

func TestAutopilotRemoveAndResumeCommands(t *testing.T) {
	t.Run("remove unspawned", func(t *testing.T) {
		path, _ := autopilotSandbox(t, "")
		if _, err := autopilotCLI(t, queueJSON(t.TempDir()), "queue"); err != nil {
			t.Fatal(err)
		}
		out, err := autopilotCLI(t, "", "rm", "q1", "--json")
		if err != nil || !strings.Contains(out, `"removed"`) || !strings.Contains(out, `"q1"`) {
			t.Fatalf("rm = %q, err=%v", out, err)
		}
		if st, err := operator.Load(path); err != nil || len(st.Attempts) != 0 {
			t.Fatalf("attempts = %+v, %v", st, err)
		}
	})

	t.Run("resume stopped", func(t *testing.T) {
		path, _ := autopilotSandbox(t, "")
		if _, err := autopilotCLI(t, queueJSON(t.TempDir()), "queue"); err != nil {
			t.Fatal(err)
		}
		if _, err := autopilotCLI(t, "", "stop"); err != nil {
			t.Fatal(err)
		}
		out, err := autopilotCLI(t, "", "resume", "q1")
		if err != nil || !strings.Contains(out, "resumed q1") {
			t.Fatalf("resume = %q, err=%v", out, err)
		}
		if st, err := operator.Load(path); err != nil || len(st.Attempts) != 1 || st.Attempts[0].Paused {
			t.Fatalf("attempts = %+v, %v", st, err)
		}
	})

	t.Run("usage error", func(t *testing.T) {
		autopilotSandbox(t, "")
		_, err := autopilotCLI(t, "", "resume", "missing")
		wantExit(t, err, 2, "unknown autopilot item")
	})
}

// pause is registered beside the other admin verbs, takes one id, carries
// --json, and its help names what it holds and what releases it.
func TestAutopilotPauseCommandRegistered(t *testing.T) {
	var pause *cobra.Command
	for _, c := range newOperatorAutopilotCmd().Commands() {
		if c.Name() == "pause" {
			pause = c
		}
	}
	if pause == nil {
		t.Fatal("pause is not registered under rk operator autopilot")
	}
	for _, want := range []string{"unspawned", "resume", "paused\": true", "usage error"} {
		if !strings.Contains(pause.Long, want) {
			t.Errorf("pause help missing %q", want)
		}
	}
	if pause.Flags().Lookup("json") == nil {
		t.Error("pause lacks --json")
	}
	if err := pause.Args(pause, []string{}); err == nil {
		t.Error("pause must require exactly one id")
	}
}
