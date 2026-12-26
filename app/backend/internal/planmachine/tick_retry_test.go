package planmachine

import (
	"context"
	"errors"
	"strings"
	"testing"

	"hexokit/internal/autopilot"
	"hexokit/internal/linear"
	"hexokit/internal/operator"
)

func retryEnv(fl *fakeLinear, queue *[]autopilot.QueueSnapshotItem, entries *[]autopilot.Entry) Env {
	return Env{
		Linear:    fl,
		Workspace: "p2p",
		ResolveRepo: func(context.Context, string, string) (string, error) {
			return "/repo", nil
		},
		QueueSnapshot: func(context.Context) ([]autopilot.QueueSnapshotItem, error) {
			return *queue, nil
		},
		Enqueue: func(_ context.Context, es []autopilot.Entry, _ string) error {
			*entries = append(*entries, es...)
			return nil
		},
		DropDead: func(context.Context, string) error {
			*queue = nil
			return nil
		},
		LivePanes: func(context.Context) (map[string]operator.PaneInfo, error) {
			return map[string]operator.PaneInfo{}, nil
		},
	}
}

func TestTickRetriesADeadAttempt(t *testing.T) {
	tests := []struct {
		name       string
		edit       func(env *Env)
		dryRun     bool
		dropped    bool
		dispatched bool
		state      string
		warning    string
	}{
		{name: "dead pane", dropped: true, dispatched: true, state: linear.StateInProgress},
		{
			name: "live pane is repaired, not replaced",
			edit: func(env *Env) {
				env.LivePanes = func(context.Context) (map[string]operator.PaneInfo, error) {
					return map[string]operator.PaneInfo{"%1": {}}, nil
				}
			},
			state: linear.StateInProgress,
		},
		{
			name: "unreadable panes",
			edit: func(env *Env) {
				env.LivePanes = func(context.Context) (map[string]operator.PaneInfo, error) {
					return nil, errors.New("tmux hung")
				}
			},
			state: linear.StateReady, warning: "unreadable",
		},
		{
			name: "refused drop",
			edit: func(env *Env) {
				env.DropDead = func(context.Context, string) error { return errors.New("queue busy") }
			},
			state: linear.StateReady, warning: "queue busy",
		},
		{name: "dry run", dryRun: true, state: linear.StateReady},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fl := newFakeLinear(linear.DefaultPolicy(), planIssue("SHL-1", linear.KindBuild, linear.StateReady))
			queue := []autopilot.QueueSnapshotItem{{ID: "plan-shl-1", Pane: "%1", EscalatedKeys: []string{"pane died"}}}
			var entries []autopilot.Entry
			env := retryEnv(fl, &queue, &entries)
			if tc.edit != nil {
				tc.edit(&env)
			}

			res, err := Tick(context.Background(), env, "abc123def456", TickOptions{DryRun: tc.dryRun})
			if err != nil {
				t.Fatal(err)
			}
			if dropped := len(queue) == 0; dropped != tc.dropped {
				t.Fatalf("dropped = %v, want %v", dropped, tc.dropped)
			}
			if dispatched := len(entries) == 1; dispatched != tc.dispatched {
				t.Fatalf("entries = %+v, want dispatched %v", entries, tc.dispatched)
			}
			if tc.dispatched && (entries[0].ID != "plan-shl-1" || !entries[0].ReuseWorktree) {
				t.Fatalf("entry = %+v", entries[0])
			}
			if got := fl.graph.Issues[0].CanonicalState; got != tc.state {
				t.Fatalf("state = %s, want %s", got, tc.state)
			}
			if warnings := strings.Join(res.Warnings, "\n"); tc.warning != "" && !strings.Contains(warnings, tc.warning) {
				t.Fatalf("warnings = %q, want %q", warnings, tc.warning)
			}
			if tc.dryRun && (len(res.Actions) != 1 || res.Actions[0].Kind != ActionDispatch || res.Actions[0].Applied) {
				t.Fatalf("actions = %+v", res.Actions)
			}
		})
	}
}
