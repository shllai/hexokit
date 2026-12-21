package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hexokit/internal/gigfacts"
	"hexokit/internal/tmux"
)

func TestParseAgentHookMomentMapsGigVocabulary(t *testing.T) {
	cases := map[string]string{
		"active":         agentStateActive,
		"waiting":        agentStateWaiting,
		"idle":           agentStateIdle,
		"stamp":          agentHookStampToken,
		"session_start":  agentHookStampToken,
		"turn_start":     agentStateActive,
		"tool_start":     agentStateActive,
		"tool_end":       agentStateActive,
		"session_end":    agentStateIdle,
		"compact":        agentStateActive,
		"subagent_start": agentStateActive,
		"subagent_end":   agentStateActive,
	}
	for token, want := range cases {
		moment, ok := parseAgentHookMoment(token)
		if !ok {
			t.Errorf("parseAgentHookMoment(%q) rejected a known token", token)
			continue
		}
		if got := moment.token(); got != want {
			t.Errorf("%s token = %q, want %q", token, got, want)
		}
	}
	if _, ok := parseAgentHookMoment("busy"); ok {
		t.Error("an unknown token parsed")
	}
}

func TestRunAgentHookGigMomentsWrite(t *testing.T) {
	cases := map[string]string{
		"turn_start":     agentStateActive,
		"tool_start":     agentStateActive,
		"tool_end":       agentStateActive,
		"session_end":    agentStateIdle,
		"compact":        agentStateActive,
		"subagent_start": agentStateActive,
		"subagent_end":   agentStateActive,
	}
	for token, want := range cases {
		t.Run(token, func(t *testing.T) {
			t.Setenv("TMUX_PANE", "%9")
			rec := captureWrite(t)
			runAgentHook(context.Background(), "future-cli", token, hookFlagSet{})
			if !rec.called || rec.state != want {
				t.Errorf("%s wrote %+v, want state %q", token, rec, want)
			}
		})
	}
}

func TestRunAgentHookSessionStartBehavesAsStamp(t *testing.T) {
	t.Setenv("TMUX_PANE", "%9")
	stateRec := captureWrite(t)
	sessRec := captureAgentSession(t)
	setHookStdin(t, `{"session_id":"abc","source":"startup"}`)
	runAgentHook(context.Background(), "claude", "session_start", hookFlagSet{})
	if !stateRec.called || stateRec.state != agentStateIdle {
		t.Errorf("session_start boot write = %+v, want idle", stateRec)
	}
	if !sessRec.called || sessRec.provider != "claude" || sessRec.id != "abc" {
		t.Errorf("session stamp = %+v", sessRec)
	}
}

func TestRunAgentHookFlagsBeatTheCache(t *testing.T) {
	t.Setenv("TMUX_PANE", "%9")
	stateRec := captureWrite(t)
	sessRec := captureAgentSession(t)
	// claude's cached chat field is session_id; the flag asks for conversationId.
	setHookStdin(t, `{"session_id":"snake","conversationId":"camel","source":"compact"}`)
	runAgentHook(context.Background(), "claude", agentHookStampToken, hookFlagSet{
		chatField:         "conversationId",
		chatFieldSet:      true,
		midTurnSourcesSet: true, // --mid-turn-sources= (empty) is authoritative
	})
	if !sessRec.called || sessRec.id != "camel" {
		t.Errorf("session stamp = %+v, want the flag's field", sessRec)
	}
	// The empty flag list means no mid-turn source, so the boot write is not
	// withheld even for source=compact.
	if !stateRec.called {
		t.Error("an authoritative empty --mid-turn-sources must allow the boot write")
	}
}

func TestRunAgentHookAbsentFlagsReadTheCache(t *testing.T) {
	t.Setenv("TMUX_PANE", "%9")
	stateRec := captureWrite(t)
	sessRec := captureAgentSession(t)
	setHookStdin(t, `{"session_id":"legacy-id","source":"startup"}`)
	// The gen-3 line shape: only --agent and the state.
	runAgentHook(context.Background(), "claude", agentHookStampToken, hookFlagSet{})
	if !stateRec.called || stateRec.state != agentStateIdle {
		t.Errorf("boot write = %+v, want idle from the cache's facts", stateRec)
	}
	if !sessRec.called || sessRec.id != "legacy-id" {
		t.Errorf("session stamp = %+v, want the cache's chat field", sessRec)
	}
}

func TestRunAgentHookMidTurnSourceWithholdsBootWrite(t *testing.T) {
	t.Setenv("TMUX_PANE", "%9")
	stateRec := captureWrite(t)
	sessRec := captureAgentSession(t)
	setHookStdin(t, `{"session_id":"abc","source":"compact"}`)
	runAgentHook(context.Background(), "claude", agentHookStampToken, hookFlagSet{})
	if stateRec.called {
		t.Error("a cached mid-turn source must withhold the boot idle write")
	}
	if !sessRec.called {
		t.Error("the session stamp still lands on a mid-turn source")
	}
}

func TestRunAgentHookIdleFieldGatesIdle(t *testing.T) {
	t.Setenv("TMUX_PANE", "%9")
	setHookStdin(t, `{"conversationId":"abc","fullyIdle":false}`)
	rec := captureWrite(t)
	captureAgentSession(t)
	runAgentHook(context.Background(), "agy", agentStateIdle, hookFlagSet{})
	if rec.called {
		t.Error("idle landed without fullyIdle=true")
	}
	setHookStdin(t, `{"conversationId":"abc","fullyIdle":true}`)
	runAgentHook(context.Background(), "agy", agentStateIdle, hookFlagSet{})
	if !rec.called || rec.state != agentStateIdle {
		t.Errorf("idle with fullyIdle = %+v, want the write", rec)
	}
}

func TestRunAgentHookNoFlagsNoCacheIsFailSafe(t *testing.T) {
	t.Setenv("TMUX_PANE", "%9")
	orig := gigFactsCacheFn
	gigFactsCacheFn = func() (gigfacts.Facts, error) { return gigfacts.Facts{}, errors.New("no cache") }
	t.Cleanup(func() { gigFactsCacheFn = orig })

	rec := captureWrite(t)
	runAgentHook(context.Background(), "future-cli", agentStateActive, hookFlagSet{})
	if !rec.called || rec.state != agentStateActive {
		t.Errorf("state write = %+v, want active even with no facts", rec)
	}

	rec.called = false
	sessRec := captureAgentSession(t)
	setHookStdin(t, `{"session_id":"abc","source":"startup"}`)
	runAgentHook(context.Background(), "future-cli", agentHookStampToken, hookFlagSet{})
	if rec.called {
		t.Error("the boot idle write must be withheld when the mid-turn facts are unknown")
	}
	if sessRec.called {
		t.Error("no chat field means no session stamp")
	}
}

func TestRunAgentHookCanonicalizesProcessName(t *testing.T) {
	t.Setenv("TMUX_PANE", "%9")
	captureWrite(t)
	sessRec := captureAgentSession(t)
	setHookStdin(t, `{"session_id":"abc"}`)
	runAgentHook(context.Background(), "kimi-code", agentStateActive, hookFlagSet{})
	if !sessRec.called || sessRec.provider != "kimi" {
		t.Errorf("session stamp = %+v, want the canonical CLI name kimi", sessRec)
	}
}

func TestRunAgentHookIdleFieldFlagOverridesCache(t *testing.T) {
	t.Setenv("TMUX_PANE", "%9")
	rec := captureWrite(t)
	captureAgentSession(t)
	// A non-agy CLI with an idle gate supplied by the flag.
	setHookStdin(t, `{"session_id":"abc","customIdle":false}`)
	runAgentHook(context.Background(), "claude", agentStateIdle, hookFlagSet{
		idleField:    "customIdle",
		idleFieldSet: true,
	})
	if rec.called {
		t.Error("the flag's idle gate must withhold the write when false")
	}
}

// A payload value the Codex-shaped projection cannot hold (an object-valued
// prompt) must not drop the whole decode: the flag's chat field still stamps,
// and the boot write still lands.
func TestRunAgentHookCodexShapedFieldFailureDoesNotDropCommonFields(t *testing.T) {
	t.Setenv("TMUX_PANE", "%9")
	stateRec := captureWrite(t)
	sessRec := captureAgentSession(t)
	setHookStdin(t, `{"chat":"abc","prompt":{"unexpected":"object"},"hook_event_name":"session_start","source":"startup"}`)
	runAgentHook(context.Background(), "future-cli", "session_start", hookFlagSet{
		chatField:         "chat",
		chatFieldSet:      true,
		midTurnSourcesSet: true,
		idleFieldSet:      true,
	})
	if !sessRec.called || sessRec.id != "abc" {
		t.Errorf("session stamp = %+v, want the flag's chat field", sessRec)
	}
	if !stateRec.called || stateRec.state != agentStateIdle {
		t.Errorf("boot write = %+v, want idle", stateRec)
	}
}

func TestRunAgentHookCompactAndSubagentContextUsageOps(t *testing.T) {
	t.Setenv("TMUX_PANE", "%9")
	installFakeProcTree(t, nil)

	options := map[string]string{
		tmux.PaneContextUsageOption: "50000|200000|80|1765516060|1|claude:s1|claude-opus-4-6",
		tmux.PaneStepStartOption:    "1765516060000:42",
	}
	origRun, origOut := agentHookTmuxRun, agentHookTmuxOutput
	agentHookTmuxRun = func(_ context.Context, args []string) error {
		for _, op := range parseHookBatchOps(args) {
			if op.unset {
				delete(options, op.option)
			} else {
				options[op.option] = op.value
			}
		}
		return nil
	}
	agentHookTmuxOutput = func(_ context.Context, _ []string) ([]byte, error) {
		return []byte(options[tmux.AgentStateOption] + "\t" + options[tmux.AgentSessionOption] + "\t" + options[tmux.PaneContextUsageOption] + "\t" + options[tmux.PaneStepStartOption]), nil
	}
	t.Cleanup(func() { agentHookTmuxRun, agentHookTmuxOutput = origRun, origOut })

	// subagent_start and subagent_end preserve @rk_pane_step_start and write active.
	for _, moment := range []string{"subagent_start", "subagent_end"} {
		setHookStdin(t, `{"schema":1,"cli":"claude","moment":"`+moment+`","session_id":"s1","pid":42}`)
		runAgentHookGigEvent(context.Background())
		if !strings.HasPrefix(options[tmux.AgentStateOption], "active:") {
			t.Errorf("%s: @rk_pane_agent_state = %q, want active:*", moment, options[tmux.AgentStateOption])
		}
		if options[tmux.PaneStepStartOption] != "1765516060000:42" {
			t.Errorf("%s: @rk_pane_step_start = %q, want preserved", moment, options[tmux.PaneStepStartOption])
		}
	}

	// compact writes active and unsets both @rk_pane_context_usage and @rk_pane_step_start.
	setHookStdin(t, `{"schema":1,"cli":"claude","moment":"compact","session_id":"s1","pid":42}`)
	runAgentHookGigEvent(context.Background())
	if !strings.HasPrefix(options[tmux.AgentStateOption], "active:") {
		t.Errorf("compact: @rk_pane_agent_state = %q, want active:*", options[tmux.AgentStateOption])
	}
	if options[tmux.PaneContextUsageOption] != "" || options[tmux.PaneStepStartOption] != "" {
		t.Errorf("compact: usage=%q step=%q, want both unset", options[tmux.PaneContextUsageOption], options[tmux.PaneStepStartOption])
	}

	// Legacy positional compact also unsets both.
	options[tmux.PaneContextUsageOption] = "50000|200000|80|1765516060|1|claude:s1|claude-opus-4-6"
	options[tmux.PaneStepStartOption] = "1765516060000:42"
	setHookStdin(t, `{"session_id":"s1"}`)
	runAgentHook(context.Background(), "claude", "compact", hookFlagSet{})
	if options[tmux.PaneContextUsageOption] != "" || options[tmux.PaneStepStartOption] != "" {
		t.Errorf("legacy compact: usage=%q step=%q, want both unset", options[tmux.PaneContextUsageOption], options[tmux.PaneStepStartOption])
	}
}

func TestRunAgentHookGigEventAllMomentsAndSemantics(t *testing.T) {
	t.Run("all 10 moments map to expected states", func(t *testing.T) {
		cases := map[string]string{
			"session_start":  agentStateIdle,
			"turn_start":     agentStateActive,
			"tool_start":     agentStateActive,
			"tool_end":       agentStateActive,
			"waiting":        agentStateWaiting,
			"idle":           agentStateIdle,
			"session_end":    agentStateIdle,
			"compact":        agentStateActive,
			"subagent_start": agentStateActive,
			"subagent_end":   agentStateActive,
		}
		for moment, want := range cases {
			t.Run(moment, func(t *testing.T) {
				t.Setenv("TMUX_PANE", "%5")
				rec := captureWrite(t)
				sessRec := captureAgentSession(t)
				setHookStdin(t, `{"schema":1,"cli":"claude","moment":"`+moment+`","session_id":"abc","idle":true,"pid":48123}`)
				runAgentHookGigEvent(context.Background())
				if !rec.called || rec.state != want || rec.pid != 48123 {
					t.Errorf("%s wrote %+v, want state=%q pid=48123", moment, rec, want)
				}
				if !sessRec.called || sessRec.provider != "claude" || sessRec.id != "abc" {
					t.Errorf("%s session = %+v", moment, sessRec)
				}
			})
		}
	})

	t.Run("direct pid skips ancestor walk while null pid falls back", func(t *testing.T) {
		t.Setenv("TMUX_PANE", "%5")
		walkCalls := 0
		origComm, origPPID := processCommFn, processPPIDFn
		processCommFn = func(_ context.Context, _ int) string {
			walkCalls++
			return "claude"
		}
		processPPIDFn = func(_ context.Context, _ int) int {
			walkCalls++
			return 0
		}
		t.Cleanup(func() { processCommFn, processPPIDFn = origComm, origPPID })

		rec := captureWrite(t)
		captureAgentSession(t)
		setHookStdin(t, `{"schema":1,"cli":"claude","moment":"tool_start","session_id":"abc","pid":48123}`)
		runAgentHookGigEvent(context.Background())
		if !rec.called || rec.pid != 48123 {
			t.Fatalf("wrote %+v, want pid=48123", rec)
		}
		if walkCalls != 0 {
			t.Errorf("ancestor walk ran %d times despite pid>0", walkCalls)
		}

		// pid: null falls back to resolveAgentPID.
		rec.called = false
		setHookStdin(t, `{"schema":1,"cli":"claude","moment":"tool_start","session_id":"abc","pid":null}`)
		runAgentHookGigEvent(context.Background())
		if !rec.called || rec.pid <= 0 || walkCalls == 0 {
			t.Errorf("null pid fallback wrote %+v walkCalls=%d", rec, walkCalls)
		}
	})

	t.Run("chat fallback extracts session_id after first colon", func(t *testing.T) {
		t.Setenv("TMUX_PANE", "%5")
		captureWrite(t)
		sessRec := captureAgentSession(t)
		setHookStdin(t, `{"schema":1,"cli":"claude","moment":"tool_start","session_id":"","chat":"claude:from-chat","pid":10}`)
		runAgentHookGigEvent(context.Background())
		if !sessRec.called || sessRec.provider != "claude" || sessRec.id != "from-chat" {
			t.Errorf("session = %+v, want claude:from-chat", sessRec)
		}
	})

	t.Run("mid_turn session_start stamps session without clobbering active", func(t *testing.T) {
		t.Setenv("TMUX_PANE", "%5")
		stateRec := captureWrite(t)
		sessRec := captureAgentSession(t)
		setHookStdin(t, `{"schema":1,"cli":"claude","moment":"session_start","session_id":"s1","source":"compact","mid_turn":true,"pid":10}`)
		runAgentHookGigEvent(context.Background())
		if stateRec.called {
			t.Errorf("mid_turn session_start must not write state, got %+v", stateRec)
		}
		if !sessRec.called || sessRec.id != "s1" {
			t.Errorf("session = %+v, want s1", sessRec)
		}
	})

	t.Run("idle false withholds state while cancelled true stamps turn before idle", func(t *testing.T) {
		t.Setenv("TMUX_PANE", "%5")
		stateRec := captureWrite(t)
		sessRec := captureAgentSession(t)
		setHookStdin(t, `{"schema":1,"cli":"agy","moment":"idle","session_id":"c1","idle":false,"cancelled":false,"pid":10}`)
		runAgentHookGigEvent(context.Background())
		if stateRec.called {
			t.Errorf("idle=false must withhold state, got %+v", stateRec)
		}
		if !sessRec.called || sessRec.provider != "agy" || sessRec.id != "c1" {
			t.Errorf("session = %+v, want agy:c1", sessRec)
		}

		// cancelled: true writes @rk_pane_agent_turn before @rk_pane_agent_state.
		captured := captureDualWriteArgv(t)
		setHookStdin(t, `{"schema":1,"cli":"agy","moment":"idle","session_id":"c1","idle":false,"cancelled":true,"pid":10}`)
		runAgentHookGigEvent(context.Background())
		if len(*captured) != 1 {
			t.Fatalf("write invocations = %d, want 1", len(*captured))
		}
		ops := parseHookBatchOps((*captured)[0])
		turnIdx, stateIdx := -1, -1
		var turnVal, stateVal string
		for i, op := range ops {
			if op.option == tmux.AgentTurnOption && turnIdx < 0 {
				turnIdx, turnVal = i, op.value
			}
			if op.option == tmux.AgentStateOption && stateIdx < 0 {
				stateIdx, stateVal = i, op.value
			}
		}
		if turnIdx < 0 || stateIdx < 0 || turnIdx >= stateIdx || turnVal != "cancelled|agy:c1" || !strings.HasPrefix(stateVal, "idle:") {
			t.Fatalf("ops=%+v, want cancelled|agy:c1 before idle:*", ops)
		}
	})

	t.Run("raw decodes Stop result and codex projection", func(t *testing.T) {
		t.Setenv("TMUX_PANE", "%5")
		opts := captureHookOptions(t)
		setHookStdin(t, `{"schema":1,"cli":"claude","moment":"idle","session_id":"s1","idle":true,"pid":10,"raw":{"hook_event_name":"Stop","last_assistant_message":"done"}}`)
		runAgentHookGigEvent(context.Background())
		if !strings.HasSuffix(opts[tmux.AgentResultOption], "|claude:s1") {
			t.Errorf("@rk_pane_agent_result = %q, want *|claude:s1", opts[tmux.AgentResultOption])
		}

		// Codex PermissionRequest with non-user reviewer resolves to active via codexHookState.
		dir := t.TempDir()
		transcript := filepath.Join(dir, "rollout.jsonl")
		if err := os.WriteFile(transcript, []byte(`{"type":"turn_context","payload":{"turn_id":"t1","approval_policy":"never"}}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		installFakeProcTree(t, nil)
		opts = captureHookOptions(t)
		setHookStdin(t, `{"schema":1,"cli":"codex","moment":"waiting","session_id":"cx1","pid":10,"raw":{"hook_event_name":"PermissionRequest","turn_id":"t1","transcript_path":`+`"`+transcript+`"`+`}}`)
		runAgentHookGigEvent(context.Background())
		if !strings.HasPrefix(opts[tmux.AgentStateOption], "active:") {
			t.Errorf("codex projection @rk_pane_agent_state = %q, want active:*", opts[tmux.AgentStateOption])
		}
	})

	t.Run("never-fail exits 0 with zero tmux calls on invalid inputs", func(t *testing.T) {
		for name, tc := range map[string]struct {
			pane  string
			stdin string
		}{
			"unset TMUX_PANE": {"", `{"schema":1,"cli":"claude","moment":"tool_start","session_id":"s1"}`},
			"empty stdin":     {"%5", ""},
			"garbage json":    {"%5", "not json"},
			"schema 2":        {"%5", `{"schema":2,"cli":"claude","moment":"tool_start","session_id":"s1"}`},
			"unknown moment":  {"%5", `{"schema":1,"cli":"claude","moment":"unknown_moment","session_id":"s1"}`},
			"invalid cli":     {"%5", `{"schema":1,"cli":"BAD CLI!","moment":"tool_start","session_id":"s1"}`},
		} {
			t.Run(name, func(t *testing.T) {
				t.Setenv("TMUX_PANE", tc.pane)
				writes := 0
				origRun := agentHookTmuxRun
				agentHookTmuxRun = func(_ context.Context, _ []string) error {
					writes++
					return nil
				}
				t.Cleanup(func() { agentHookTmuxRun = origRun })
				setHookStdin(t, tc.stdin)

				for _, args := range [][]string{{"agent", "hook", "--gig-event"}, {"agent-hook", "--gig-event"}} {
					root := newRootCmd()
					var stdout, stderr bytes.Buffer
					root.SetOut(&stdout)
					root.SetErr(&stderr)
					root.SetArgs(args)
					if err := root.Execute(); err != nil {
						t.Fatalf("%v returned error %v, want nil (exit 0)", args, err)
					}
					if stdout.Len() != 0 || stderr.Len() != 0 {
						t.Errorf("%v wrote stdout=%q stderr=%q, want silence", args, stdout.String(), stderr.String())
					}
				}
				if writes != 0 {
					t.Errorf("writes = %d, want 0", writes)
				}
			})
		}
	})
}
