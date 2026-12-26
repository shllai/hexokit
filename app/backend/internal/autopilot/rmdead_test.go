package autopilot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"hexokit/internal/operator"
)

func queuedPlanItem(t *testing.T) (*harness, string) {
	t.Helper()
	h := newHarness(t)
	repo := newRepo(t, "app").Dir
	h.queue(operator.MergeModeCherryPickLadder, Entry{ID: "plan-shl-1", Repo: repo, Task: "do it", Plain: true, ReuseWorktree: true})
	h.step()
	if len(h.spawn.reqs) != 1 {
		t.Fatalf("item not spawned: %+v", h.spawn.reqs)
	}
	return h, repo
}

func TestRemoveDead(t *testing.T) {
	ctx := context.Background()
	t.Run("dead pane", func(t *testing.T) {
		h, _ := queuedPlanItem(t)
		h.panes.panes = map[string]operator.PaneInfo{}
		if err := RemoveDead(ctx, h.env, "plan-shl-1"); err != nil {
			t.Fatal(err)
		}
		if h.has("plan-shl-1") {
			t.Fatal("item kept")
		}
		st, err := operator.Load(h.env.StatePath)
		if err != nil || operator.IndexOf(st.Tracked, "plan-shl-1") >= 0 {
			t.Fatalf("projection kept: %v %v", st.Tracked, err)
		}
	})
	t.Run("live pane", func(t *testing.T) {
		h, _ := queuedPlanItem(t)
		h.livePanes()
		if err := RemoveDead(ctx, h.env, "plan-shl-1"); err == nil || !h.has("plan-shl-1") {
			t.Fatalf("a live item was dropped: %v", err)
		}
		if _, err := Remove(ctx, h.env, "plan-shl-1"); err == nil {
			t.Fatal("rm must keep refusing a spawned item")
		}
	})
	t.Run("unreadable panes", func(t *testing.T) {
		h, _ := queuedPlanItem(t)
		h.env.Panes = faultPanes{Panes: h.panes, snapshotErr: errors.New("tmux hung")}
		if err := RemoveDead(ctx, h.env, "plan-shl-1"); err == nil || !h.has("plan-shl-1") {
			t.Fatalf("an unreadable item was dropped: %v", err)
		}
	})
	t.Run("unspawned", func(t *testing.T) {
		h := newHarness(t)
		h.spawn.failWith = errors.New("no window")
		repo := newRepo(t, "app").Dir
		h.queue(operator.MergeModeCherryPickLadder, Entry{ID: "plan-shl-1", Repo: repo, Task: "do it", Plain: true})
		h.step()
		if err := RemoveDead(ctx, h.env, "plan-shl-1"); err != nil || h.has("plan-shl-1") {
			t.Fatalf("unspawned item: %v", err)
		}
	})
	t.Run("interrupted spawn", func(t *testing.T) {
		h, _ := queuedPlanItem(t)
		e := newEngine(h.env)
		if err := e.mutateEngine(func(st *engineState) error {
			item, _ := st.find("plan-shl-1")
			item.Pane, item.Spawning = "", "2026-12-26T00:00:00Z"
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := RemoveDead(ctx, h.env, "plan-shl-1"); err == nil || !h.has("plan-shl-1") {
			t.Fatalf("a spawn with no known window was dropped: %v", err)
		}
	})
	t.Run("finished", func(t *testing.T) {
		h, _ := queuedPlanItem(t)
		h.setDone("plan-shl-1")
		h.panes.panes = map[string]operator.PaneInfo{}
		if err := RemoveDead(ctx, h.env, "plan-shl-1"); err == nil || !h.has("plan-shl-1") {
			t.Fatalf("a finished item was dropped: %v", err)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		if err := RemoveDead(ctx, newHarness(t).env, "plan-shl-1"); err == nil {
			t.Fatal("want an error")
		}
	})
}

// A second item of one id must not fail on the names the first one took.
func TestRequeueReusesTheLeftover(t *testing.T) {
	tests := []struct {
		name  string
		leave func(t *testing.T, repo, path string)
		check func(t *testing.T, req SpawnRequest, path string)
	}{
		{
			name:  "worktree",
			leave: func(*testing.T, string, string) {},
			check: func(t *testing.T, req SpawnRequest, path string) {
				if resolved(t, req.ExistingWorktree) != resolved(t, path) || req.BaseRef != "" || req.Prepare != nil {
					t.Fatalf("req = %+v, want the worktree %s", req, path)
				}
			},
		},
		{
			name: "branch only",
			leave: func(t *testing.T, repo, path string) {
				runGit(t, repo, "worktree", "remove", "--force", path)
			},
			check: func(t *testing.T, req SpawnRequest, _ string) {
				if req.CheckoutBranch != "plan-shl-1" || req.ExistingWorktree != "" || req.BaseRef != "" || req.Prepare != nil {
					t.Fatalf("req = %+v, want the branch checked out", req)
				}
			},
		},
		{
			name: "nothing",
			leave: func(t *testing.T, repo, path string) {
				runGit(t, repo, "worktree", "remove", "--force", path)
				runGit(t, repo, "branch", "-D", "plan-shl-1")
			},
			check: func(t *testing.T, req SpawnRequest, _ string) {
				if req.CheckoutBranch != "" || req.ExistingWorktree != "" || req.BaseRef == "" {
					t.Fatalf("req = %+v, want a new worktree", req)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			repo := newRepo(t, "app").Dir
			path := filepath.Join(t.TempDir(), "plan-shl-1")
			runGit(t, repo, "worktree", "add", "-b", "plan-shl-1", path)
			tc.leave(t, repo, path)

			h.queue(operator.MergeModeCherryPickLadder, Entry{ID: "plan-shl-1", Repo: repo, Task: "do it", Plain: true, ReuseWorktree: true})
			h.step()

			if len(h.spawn.reqs) != 1 {
				t.Fatalf("spawns = %+v", h.spawn.reqs)
			}
			tc.check(t, h.spawn.reqs[0], path)
		})
	}
}

func resolved(t *testing.T, path string) string {
	t.Helper()
	out, err := filepath.EvalSymlinks(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return out
}
