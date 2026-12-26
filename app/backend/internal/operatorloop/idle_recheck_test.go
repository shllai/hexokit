package operatorloop

import (
	"context"
	"testing"
	"time"

	"hexokit/internal/operator"
	"hexokit/internal/tmux"
)

func TestIdleRecheckReadsCurrentLedger(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	idleAt := r.now.Add(-time.Minute)
	crossing := idleAt.Add(3 * time.Minute)
	windows := []tmux.WindowInfo{{WindowID: "@1", Panes: []tmux.PaneInfo{
		{PaneID: "%1", AgentState: tmux.AgentStateIdle, AgentStateEpoch: idleAt.Unix()},
	}}}
	if got := IdleRecheck(ctx, testServer, windows); !got.IsZero() {
		t.Fatalf("missing ledger gives deadline %v", got)
	}
	if err := operator.Mutate(r.statePath, func(st *operator.State) error {
		st.WorkspaceLastCheckAt[testServer] = r.now.Format(time.RFC3339)
		st.Watches = []operator.Watch{{
			ID: "pane-1", Workspace: testServer, Kind: operator.WatchKindPane, Probe: operator.ProbeSpec{Mode: "pane"},
			Scope: map[string]interface{}{"pane": "%1"},
		}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := IdleRecheck(ctx, testServer, windows); !got.Equal(crossing) {
		t.Fatalf("deadline = %v, want %v", got, crossing)
	}
	if err := operator.Mutate(r.statePath, func(st *operator.State) error {
		st.WorkspaceLastCheckAt[testServer] = crossing.Format(time.RFC3339)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := IdleRecheck(ctx, testServer, windows); !got.IsZero() {
		t.Errorf("current ledger already settled deadline %v", got)
	}
}
