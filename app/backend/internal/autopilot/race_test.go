package autopilot

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"hexokit/internal/operator"
)

func TestConcurrentMultiWorkspaceAutopilot_RaceSafe(t *testing.T) {
	h := newHarness(t)
	repos := make([]*testRepo, 4)
	for i := range repos {
		repos[i] = newRepo(t, fmt.Sprintf("repo-%d", i))
	}
	statePath := filepath.Join(t.TempDir(), "operator", operator.HostStateFileName)

	ctx := context.Background()
	const workspaces = 4
	var wg sync.WaitGroup
	errs := make(chan error, workspaces*2)

	for i := 0; i < workspaces; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ws := fmt.Sprintf("ws-%d", i+1)
			env := h.env
			env.Server = ws
			env.StatePath = statePath
			env.Spawn = newFakeSpawner(t)

			id := operator.AttemptID(ws, fmt.Sprintf("SHL-%d", i+1))
			rec, err := Enqueue(ctx, env, []Entry{{
				ID:    id,
				Repo:  repos[i].Dir,
				Task:  "parallel task",
				Plain: true,
			}}, QueueOptions{Mode: operator.MergeModeMergeAuto}, "")
			if err != nil {
				errs <- fmt.Errorf("Enqueue(%s): %w", ws, err)
				return
			}
			if len(rec.Items) != 1 || rec.Items[0] != id {
				errs <- fmt.Errorf("Enqueue(%s) items = %v", ws, rec.Items)
				return
			}
			res, err := Step(ctx, env)
			if err != nil {
				errs <- fmt.Errorf("Step(%s): %w", ws, err)
				return
			}
			if res.Busy {
				errs <- fmt.Errorf("Step(%s) reported busy on distinct workspace lock", ws)
				return
			}
			if _, err := Status(ctx, env); err != nil {
				errs <- fmt.Errorf("Status(%s): %w", ws, err)
				return
			}
			if _, err := SnapshotQueue(statePath, ws); err != nil {
				errs <- fmt.Errorf("SnapshotQueue(%s): %w", ws, err)
				return
			}
		}(i)
	}

	// Concurrent lock-free readers on shared state.yaml.
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for iter := 0; iter < 10; iter++ {
				if _, err := operator.Load(statePath); err != nil {
					errs <- fmt.Errorf("Load: %w", err)
					return
				}
			}
		}()
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	st, err := operator.Load(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Attempts) != workspaces {
		t.Fatalf("Attempts = %d, want %d", len(st.Attempts), workspaces)
	}
	for i := 0; i < workspaces; i++ {
		ws := fmt.Sprintf("ws-%d", i+1)
		id := operator.AttemptID(ws, fmt.Sprintf("SHL-%d", i+1))
		idx := operator.IndexOfAttempt(st.Attempts, id)
		if idx < 0 || st.Attempts[idx].Pane == "" {
			t.Errorf("attempt %s missing or unspawned: %+v", id, st.Attempts)
		}
	}
}
