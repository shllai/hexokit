package planmachine

import (
	"context"
	"strings"
	"testing"

	"hexokit/internal/buildid"
	"hexokit/internal/linear"
)

type push struct{ title, body, link string }

func notifyRig(issues ...linear.Issue) (*fakeLinear, *[]push, func(t *testing.T, dryRun bool) []push) {
	fl := newFakeLinear(linear.DefaultPolicy(), issues...)
	sent := &[]push{}
	env := Env{
		Linear:    fl,
		Workspace: "p2p",
		Notify: func(_ context.Context, title, body, link string) {
			*sent = append(*sent, push{title, body, link})
		},
		Dedupe: NewNotifyDedupe(),
	}
	return fl, sent, func(t *testing.T, dryRun bool) []push {
		t.Helper()
		before := len(*sent)
		if _, err := Tick(context.Background(), env, "abc123def456", TickOptions{DryRun: dryRun}); err != nil {
			t.Fatal(err)
		}
		return (*sent)[before:]
	}
}

func setState(fl *fakeLinear, key, state string) {
	for i := range fl.graph.Issues {
		if fl.graph.Issues[i].Identifier == key {
			fl.graph.Issues[i].StateName, fl.graph.Issues[i].CanonicalState = state, state
		}
	}
}

func TestNotifyOnEnteringQuiescence(t *testing.T) {
	fl, _, tick := notifyRig(
		planIssue("SHL-1", linear.KindDecision, linear.StateNeedsInput),
		planIssue("SHL-2", linear.KindResearch, linear.StateInProgress),
	)
	first := tick(t, false)
	if len(first) != 1 || strings.Contains(first[0].body, "Quiescent") || first[0].link != "/p2p?plan=queue" {
		t.Fatalf("first = %+v", first)
	}

	setState(fl, "SHL-2", linear.StateDone)
	if got := tick(t, true); len(got) != 0 {
		t.Fatalf("a dry run pushed: %+v", got)
	}
	rest := tick(t, false)
	if len(rest) != 1 || !strings.Contains(rest[0].body, "HITL Quiescent") || !strings.Contains(rest[0].body, "top: SHL-1 (unlocks 0)") {
		t.Fatalf("entering quiescence = %+v", rest)
	}
	if got := tick(t, false); len(got) != 0 {
		t.Fatalf("repeated: %+v", got)
	}

	setState(fl, "SHL-2", linear.StateInProgress)
	if got := tick(t, false); len(got) != 0 {
		t.Fatalf("leaving quiescence pushed: %+v", got)
	}
	setState(fl, "SHL-2", linear.StateDone)
	if got := tick(t, false); len(got) != 1 {
		t.Fatalf("re-entering = %+v", got)
	}
}

func TestNotifyAgainWhenABlockerReturns(t *testing.T) {
	fl, _, tick := notifyRig(
		planIssue("SHL-1", linear.KindDecision, linear.StateNeedsInput),
		planIssue("SHL-2", linear.KindResearch, linear.StateInProgress),
	)
	tick(t, false)
	setState(fl, "SHL-1", linear.StateInProgress)
	if got := tick(t, false); len(got) != 0 {
		t.Fatalf("no blocker, yet pushed: %+v", got)
	}
	setState(fl, "SHL-1", linear.StateNeedsInput)
	if got := tick(t, false); len(got) != 1 {
		t.Fatalf("a returning blocker = %+v", got)
	}
}

func TestNotifyOncePerPassForBothEvents(t *testing.T) {
	_, _, tick := notifyRig(planIssue("SHL-1", linear.KindDecision, linear.StateNeedsInput))
	if got := tick(t, true); len(got) != 0 {
		t.Fatalf("a dry run pushed: %+v", got)
	}
	got := tick(t, false)
	if len(got) != 1 || !strings.Contains(got[0].body, "1 human blocker(s); top: SHL-1") || !strings.Contains(got[0].body, "HITL Quiescent") {
		t.Fatalf("a dry run must not mark, and both events share one push: %+v", got)
	}
}

func TestNotifyGridQueueLink(t *testing.T) {
	// ChannelGrid routes queue notifications to /workspace/<ws>?plan=queue.
	t.Run("channel_grid", func(t *testing.T) {
		t.Cleanup(buildid.OverrideForTest(buildid.ChannelGrid))
		_, _, tick := notifyRig(planIssue("SHL-1", linear.KindDecision, linear.StateNeedsInput))
		got := tick(t, false)
		if len(got) != 1 || got[0].link != "/workspace/p2p?plan=queue" {
			t.Fatalf("ChannelGrid link = %+v, want /workspace/p2p?plan=queue", got)
		}
	})

	// Explicit Env.GridMode overrides ChannelStable.
	t.Run("env_grid_mode", func(t *testing.T) {
		t.Cleanup(buildid.OverrideForTest(buildid.ChannelStable))
		fl := newFakeLinear(linear.DefaultPolicy(), planIssue("SHL-1", linear.KindDecision, linear.StateNeedsInput))
		var sent []push
		env := Env{
			Linear:    fl,
			Workspace: "hexokit",
			GridMode:  true,
			Notify: func(_ context.Context, title, body, link string) {
				sent = append(sent, push{title, body, link})
			},
			Dedupe: NewNotifyDedupe(),
		}
		if _, err := Tick(context.Background(), env, "abc123def456", TickOptions{}); err != nil {
			t.Fatal(err)
		}
		if len(sent) != 1 || sent[0].link != "/workspace/hexokit?plan=queue" {
			t.Fatalf("Env.GridMode link = %+v, want /workspace/hexokit?plan=queue", sent)
		}
	})
}
