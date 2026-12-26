package operator

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestConcurrentMultiWorkspaceOperations_RaceSafe(t *testing.T) {
	e := newCheckEnv(t)
	e.probeJSON(`{"state":"OPEN"}`)
	e.panesByServer["ws-1"] = map[string]paneRow{"%1": {PaneID: "%1", Command: "claude", PanePID: 11, AgentState: tmuxStateActive}}
	e.panesByServer["ws-2"] = map[string]paneRow{"%2": {PaneID: "%2", Command: "claude", PanePID: 12, AgentState: tmuxStateActive}}
	e.panesByServer["ws-3"] = map[string]paneRow{"%3": {PaneID: "%3", Command: "claude", PanePID: 13, AgentState: tmuxStateActive}}
	e.panesByServer["ws-4"] = map[string]paneRow{"%4": {PaneID: "%4", Command: "claude", PanePID: 14, AgentState: tmuxStateActive}}

	workspaces := []string{"ws-1", "ws-2", "ws-3", "ws-4"}
	var seedAttempts []Attempt
	for i, ws := range workspaces {
		seedAttempts = append(seedAttempts, Attempt{
			ID:        AttemptID(ws, fmt.Sprintf("SHL-%d", i+1)),
			Workspace: ws,
			IssueKey:  fmt.Sprintf("SHL-%d", i+1),
			Pane:      fmt.Sprintf("%%%d", i+1),
			PanePID:   11 + i,
			Escalated: map[string]interface{}{},
			AddedAt:   checkAdded,
			UpdatedAt: checkAdded,
		})
	}
	seedAttempts = append(seedAttempts, Attempt{
		ID:        AttemptID("ws-dead", "SHL-99"),
		Workspace: "ws-dead",
		IssueKey:  "SHL-99",
		Escalated: map[string]interface{}{},
		AddedAt:   checkAdded,
		UpdatedAt: checkAdded,
	})
	e.seedAttempts(seedAttempts...)
	e.seedWatches(Watch{
		ID: "w-shared", Workspace: "", Kind: WatchKindNote,
		Probe: ProbeSpec{Mode: probeNone}, Scope: map[string]interface{}{}, Last: map[string]interface{}{},
		Notes: []Note{{At: checkAdded, By: ByUser, Text: "seed"}}, AddedAt: checkAdded, UpdatedAt: checkAdded,
	})

	ctx := context.Background()
	const goroutines = 8
	var wg sync.WaitGroup
	errs := make(chan error, goroutines*4)

	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			ws := workspaces[g%len(workspaces)]
			aid := AttemptID(ws, fmt.Sprintf("SHL-%d", (g%len(workspaces))+1))

			for iter := 0; iter < 5; iter++ {
				if err := AddNote(e.path, aid, ByRun, fmt.Sprintf("g%d-iter%d", g, iter)); err != nil {
					errs <- fmt.Errorf("AddNote(%s): %w", aid, err)
					return
				}
				if _, err := CheckAt(ctx, e.path, ws, CheckOptions{}); err != nil {
					errs <- fmt.Errorf("CheckAt(%s): %w", ws, err)
					return
				}
				if err := RecordRunEnd(e.path, time.Now().UTC().Format(time.RFC3339), []RunItemResult{{ID: aid, Kinds: []string{"note"}}}); err != nil {
					errs <- fmt.Errorf("RecordRunEnd(%s): %w", aid, err)
					return
				}
				if st, err := Load(e.path); err != nil {
					errs <- fmt.Errorf("Load: %w", err)
					return
				} else if st.Version != StateVersion {
					errs <- fmt.Errorf("Load version = %d, want %d", st.Version, StateVersion)
					return
				}
			}
		}(g)
	}

	// Concurrent GC + host-wide CheckHost + shared watch note writer.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for iter := 0; iter < 5; iter++ {
			if _, err := GCWorkspace(e.path, "ws-dead"); err != nil {
				errs <- fmt.Errorf("GCWorkspace: %w", err)
				return
			}
			if _, err := CheckHost(ctx, e.path, workspaces, CheckOptions{}); err != nil {
				errs <- fmt.Errorf("CheckHost: %w", err)
				return
			}
			if err := AddNote(e.path, "w-shared", ByUser, fmt.Sprintf("host-%d", iter)); err != nil {
				errs <- fmt.Errorf("AddNote(w-shared): %w", err)
				return
			}
		}
	}()

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	final, err := Load(e.path)
	if err != nil {
		t.Fatal(err)
	}
	if len(final.Attempts) != len(workspaces) {
		t.Fatalf("Attempts = %d, want %d (ws-dead purged, 4 live preserved)", len(final.Attempts), len(workspaces))
	}
	for i, ws := range workspaces {
		aid := AttemptID(ws, fmt.Sprintf("SHL-%d", i+1))
		idx := indexOfAttempt(final.Attempts, aid)
		if idx < 0 {
			t.Fatalf("missing %s", aid)
		}
		// 2 goroutines write 5 notes each to each workspace's attempt = 10 notes.
		if got := len(final.Attempts[idx].Notes); got != 10 {
			t.Errorf("%s notes = %d, want 10 (lost write)", aid, got)
		}
	}
	if got := len(final.Watches[indexOfWatch(final.Watches, "w-shared")].Notes); got != 6 {
		t.Errorf("w-shared notes = %d, want 6", got)
	}
}
