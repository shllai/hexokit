package autopilot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hexokit/internal/operator"
)

func queuedPlanItem(t *testing.T) (*harness, string) {
	t.Helper()
	h := newHarness(t)
	repo := newRepo(t, "app").Dir
	h.queue(operator.MergeModeCherryPickLadder, Entry{ID: "plan-shl-1", Repo: repo, Task: "do it", Plain: true})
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
		engine, err := loadEngineFile(h.env.StatePath)
		if err != nil {
			t.Fatal(err)
		}
		recorded, ok := engine.find("plan-shl-1")
		if !ok || recorded.Worktree == "" {
			t.Fatalf("no worktree recorded: %+v", recorded)
		}
		if err := CheckDead(ctx, h.env, "plan-shl-1"); err != nil || !h.has("plan-shl-1") {
			t.Fatalf("check changed the queue or refused: %v", err)
		}
		want := Leftover{Worktree: recorded.Worktree, Branch: "plan-shl-1"}
		left, err := RemoveDead(ctx, h.env, "plan-shl-1")
		if err != nil {
			t.Fatal(err)
		}
		if left != want {
			t.Fatalf("leftover = %+v, want %+v", left, want)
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
		if _, err := RemoveDead(ctx, h.env, "plan-shl-1"); err == nil || !h.has("plan-shl-1") {
			t.Fatalf("a live item was dropped: %v", err)
		}
		if _, err := Remove(ctx, h.env, "plan-shl-1"); err == nil {
			t.Fatal("rm must keep refusing a spawned item")
		}
	})
	t.Run("unreadable panes", func(t *testing.T) {
		h, _ := queuedPlanItem(t)
		h.env.Panes = faultPanes{Panes: h.panes, snapshotErr: errors.New("tmux hung")}
		if _, err := RemoveDead(ctx, h.env, "plan-shl-1"); err == nil || !h.has("plan-shl-1") {
			t.Fatalf("an unreadable item was dropped: %v", err)
		}
	})
	t.Run("unspawned", func(t *testing.T) {
		h := newHarness(t)
		h.spawn.failWith = errors.New("no window")
		repo := newRepo(t, "app").Dir
		h.queue(operator.MergeModeCherryPickLadder, Entry{ID: "plan-shl-1", Repo: repo, Task: "do it", Plain: true})
		h.step()
		if _, err := RemoveDead(ctx, h.env, "plan-shl-1"); err != nil || h.has("plan-shl-1") {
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
		var stuck *StuckError
		if err := CheckDead(ctx, h.env, "plan-shl-1"); !errors.As(err, &stuck) {
			t.Fatalf("check = %v, want a StuckError", err)
		}
		if _, err := RemoveDead(ctx, h.env, "plan-shl-1"); !errors.As(err, &stuck) || !h.has("plan-shl-1") {
			t.Fatalf("a spawn with no known window was dropped: %v", err)
		}
		if _, err := Remove(ctx, h.env, "plan-shl-1"); err != nil || h.has("plan-shl-1") {
			t.Fatalf("a human could not remove it: %v", err)
		}
	})
	t.Run("finished", func(t *testing.T) {
		h, _ := queuedPlanItem(t)
		h.setDone("plan-shl-1")
		h.panes.panes = map[string]operator.PaneInfo{}
		if _, err := RemoveDead(ctx, h.env, "plan-shl-1"); err == nil || !h.has("plan-shl-1") {
			t.Fatalf("a finished item was dropped: %v", err)
		}
	})
	t.Run("unfinished dependents", func(t *testing.T) {
		h, repo := queuedPlanItem(t)
		deps := []string{"plan-shl-1"}
		h.queue(operator.MergeModeCherryPickLadder, Entry{ID: "after", Repo: repo, Task: "next", Plain: true, DependsOn: &deps})
		h.panes.panes = map[string]operator.PaneInfo{}
		var stuck *StuckError
		if err := CheckDead(ctx, h.env, "plan-shl-1"); !errors.As(err, &stuck) || !strings.Contains(err.Error(), "after") {
			t.Fatalf("check = %v, want a StuckError naming the dependent", err)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		if _, err := RemoveDead(ctx, newHarness(t).env, "plan-shl-1"); err == nil {
			t.Fatal("want an error")
		}
	})
}

func TestRemoveRetryable(t *testing.T) {
	ctx := context.Background()
	t.Run("dead finished item is dropped with empty leftover while RemoveDead refuses", func(t *testing.T) {
		h, _ := queuedPlanItem(t)
		h.setDone("plan-shl-1")
		h.panes.panes = map[string]operator.PaneInfo{}

		if _, err := RemoveDead(ctx, h.env, "plan-shl-1"); err == nil || !h.has("plan-shl-1") {
			t.Fatalf("RemoveDead must continue refusing finished item: %v", err)
		}
		if err := CheckRetryable(ctx, h.env, "plan-shl-1"); err != nil || !h.has("plan-shl-1") {
			t.Fatalf("CheckRetryable mutated or refused finished dead item: %v", err)
		}
		left, err := RemoveRetryable(ctx, h.env, "plan-shl-1")
		if err != nil {
			t.Fatal(err)
		}
		if left != (Leftover{}) {
			t.Fatalf("leftover = %+v, want empty Leftover for finished item", left)
		}
		if h.has("plan-shl-1") {
			t.Fatal("item kept after RemoveRetryable")
		}
		st, err := operator.Load(h.env.StatePath)
		if err != nil || operator.IndexOf(st.Tracked, "plan-shl-1") >= 0 {
			t.Fatalf("projection kept: %v %v", st.Tracked, err)
		}
	})
	t.Run("live finished pane is refused", func(t *testing.T) {
		h, _ := queuedPlanItem(t)
		h.setDone("plan-shl-1")
		h.livePanes()
		if _, err := RemoveRetryable(ctx, h.env, "plan-shl-1"); err == nil || !h.has("plan-shl-1") {
			t.Fatalf("live finished item was dropped: %v", err)
		}
	})
	t.Run("unreadable panes is refused", func(t *testing.T) {
		h, _ := queuedPlanItem(t)
		h.setDone("plan-shl-1")
		h.env.Panes = faultPanes{Panes: h.panes, snapshotErr: errors.New("tmux hung")}
		if _, err := RemoveRetryable(ctx, h.env, "plan-shl-1"); err == nil || !h.has("plan-shl-1") {
			t.Fatalf("unreadable item was dropped: %v", err)
		}
	})
	t.Run("interrupted spawn returns StuckError", func(t *testing.T) {
		h, _ := queuedPlanItem(t)
		e := newEngine(h.env)
		if err := e.mutateEngine(func(st *engineState) error {
			item, _ := st.find("plan-shl-1")
			item.Pane, item.Spawning = "", "2026-12-26T00:00:00Z"
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var stuck *StuckError
		if err := CheckRetryable(ctx, h.env, "plan-shl-1"); !errors.As(err, &stuck) {
			t.Fatalf("CheckRetryable = %v, want StuckError", err)
		}
	})
	t.Run("unfinished dependents returns StuckError", func(t *testing.T) {
		h, repo := queuedPlanItem(t)
		deps := []string{"plan-shl-1"}
		h.queue(operator.MergeModeCherryPickLadder, Entry{ID: "after", Repo: repo, Task: "next", Plain: true, DependsOn: &deps})
		h.setDone("plan-shl-1")
		h.panes.panes = map[string]operator.PaneInfo{}
		var stuck *StuckError
		if err := CheckRetryable(ctx, h.env, "plan-shl-1"); !errors.As(err, &stuck) || !strings.Contains(err.Error(), "after") {
			t.Fatalf("CheckRetryable = %v, want StuckError naming dependent", err)
		}
	})
}

// leftoverWorktree is a repo with an earlier attempt's worktree and branch.
func leftoverWorktree(t *testing.T) (repo, path string) {
	t.Helper()
	repo = newRepo(t, "app").Dir
	path = filepath.Join(t.TempDir(), "plan-shl-1")
	runGit(t, repo, "worktree", "add", "-b", "plan-shl-1", path)
	return repo, path
}

func requeue(h *harness, repo string, left Leftover) {
	h.t.Helper()
	h.queue(operator.MergeModeCherryPickLadder, Entry{ID: "plan-shl-1", Repo: repo, Task: "do it", Plain: true, Leftover: left})
	h.step()
}

func TestRequeueReusesOnlyTheRecordedLeftover(t *testing.T) {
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
			repo, path := leftoverWorktree(t)
			tc.leave(t, repo, path)

			requeue(h, repo, Leftover{Worktree: path, Branch: "plan-shl-1"})

			if len(h.spawn.reqs) != 1 {
				t.Fatalf("spawns = %+v", h.spawn.reqs)
			}
			tc.check(t, h.spawn.reqs[0], path)
		})
	}
}

// Two workspaces bound to one plan share the repo. The second one has no record
// of the first one's worktree, so it asks for a new one, which wt refuses on the
// taken name.
func TestSecondEngineNeverEntersAnotherWorktree(t *testing.T) {
	first, repo := queuedPlanItem(t)
	first.livePanes()

	second := newHarness(t)
	second.spawn.failWith = errors.New("worktree plan-shl-1 exists")
	requeue(second, repo, Leftover{})

	if len(second.spawn.reqs) != 1 {
		t.Fatalf("spawns = %+v", second.spawn.reqs)
	}
	req := second.spawn.reqs[0]
	if req.ExistingWorktree != "" || req.CheckoutBranch != "" || req.BaseRef == "" {
		t.Fatalf("req = %+v, want a new worktree", req)
	}
}

func TestReuseRefusesAnOccupiedWorktree(t *testing.T) {
	tests := []struct {
		name   string
		occupy func(h *harness, path string)
	}{
		{"pane of this workspace", func(h *harness, path string) {
			h.panes.panes["%9"] = operator.PaneInfo{PaneID: "%9", Cwd: path}
		}},
		{"pane of another tmux server, in a subfolder", func(h *harness, path string) {
			sub := filepath.Join(path, "app")
			if err := os.Mkdir(sub, 0o755); err != nil {
				h.t.Fatal(err)
			}
			h.env.HostPaneCwds = func(context.Context) ([]string, error) { return []string{sub}, nil }
		}},
		{"unreadable panes", func(h *harness, _ string) {
			h.env.HostPaneCwds = func(context.Context) ([]string, error) { return nil, errors.New("tmux hung") }
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			repo, path := leftoverWorktree(t)
			tc.occupy(h, path)

			requeue(h, repo, Leftover{Worktree: path, Branch: "plan-shl-1"})

			if len(h.spawn.reqs) != 0 {
				t.Fatalf("an agent opened: %+v", h.spawn.reqs)
			}
		})
	}
}

func TestFailedInitForgetsTheRecordedWorktree(t *testing.T) {
	h := newHarness(t)
	repo := newRepo(t, "app").Dir
	h.spawn.initFails = true

	requeue(h, repo, Leftover{Worktree: filepath.Join(t.TempDir(), "gone")})

	if len(h.spawn.reqs) == 0 {
		t.Fatal("nothing was attempted")
	}
	if got := operator.ScopeString(h.item("plan-shl-1").Scope, scopeReuseWorktree); got != "" {
		t.Fatalf("the item still reuses %s", got)
	}
}

// The agent died, its worktree was removed, and the respawn's new one failed its
// setup. Neither the next respawn nor a retry may enter it.
func TestFailedRespawnSetupIsNeverEntered(t *testing.T) {
	setup := func(t *testing.T) (h *harness, repo, half string) {
		t.Helper()
		h, repo = queuedPlanItem(t)
		h.panes.panes = map[string]operator.PaneInfo{}
		first := operator.ScopeString(h.item("plan-shl-1").Scope, "worktree")
		if first == "" {
			engine, err := loadEngineFile(h.env.StatePath)
			if err != nil {
				t.Fatal(err)
			}
			item, _ := engine.find("plan-shl-1")
			first = item.Worktree
		}
		runGit(t, repo, "worktree", "remove", "--force", first)
		// The real worktree path is the item's name, so it comes back unchanged.
		h.spawn.n = 0
		h.spawn.initFails = true
		h.step()
		h.spawn.initFails = false
		if len(h.spawn.reqs) != 2 {
			t.Fatalf("the engine did not respawn: %+v", h.spawn.reqs)
		}
		return h, repo, first
	}

	t.Run("respawn", func(t *testing.T) {
		h, repo, half := setup(t)
		res := h.step()
		if len(h.spawn.reqs) != 2 {
			t.Fatalf("an agent was opened: %+v", h.spawn.reqs[2])
		}
		if !hasEscalation(res, "the setup of worktree") {
			t.Fatalf("escalations = %+v", res)
		}
		runGit(t, repo, "worktree", "remove", "--force", half)
		h.step()
		if len(h.spawn.reqs) != 3 || h.spawn.reqs[2].ExistingWorktree != "" {
			t.Fatalf("spawns = %+v, want a fresh worktree after the removal", h.spawn.reqs)
		}
		if got := operator.ScopeString(h.item("plan-shl-1").Scope, scopeFailedWorktree); got != "" {
			t.Fatalf("the failure outlived the new worktree: %s", got)
		}
	})
	t.Run("retry", func(t *testing.T) {
		h, repo, half := setup(t)
		left, err := RemoveDead(context.Background(), h.env, "plan-shl-1")
		if err != nil || left != (Leftover{Branch: "plan-shl-1"}) {
			t.Fatalf("leftover = %+v err = %v, want the branch alone", left, err)
		}
		requeue(h, repo, left)
		if len(h.spawn.reqs) != 2 {
			t.Fatalf("an agent was opened: %+v", h.spawn.reqs[2])
		}
		runGit(t, repo, "worktree", "remove", "--force", half)
		h.step()
		if len(h.spawn.reqs) != 3 || h.spawn.reqs[2].CheckoutBranch != "plan-shl-1" {
			t.Fatalf("spawns = %+v, want the branch in a fresh worktree", h.spawn.reqs)
		}
	})
}

func TestFailedSetupAdviceKeepsTheAgentsBranch(t *testing.T) {
	if got := spawnFailure(SpawnRequest{CheckoutBranch: "plan-shl-1"}, initFailure("/w/plan-shl-1")); !strings.Contains(got, "wt delete plan-shl-1 --branch false") {
		t.Fatalf("advice = %q", got)
	}
	if got := spawnFailure(SpawnRequest{}, initFailure("/w/plan-shl-1")); strings.Contains(got, "--branch") {
		t.Fatalf("advice = %q, want the new branch deleted too", got)
	}
}

func TestRetryNamesTheCheckoutThatHoldsItsBranch(t *testing.T) {
	h := newHarness(t)
	repo := newRepo(t, "app").Dir
	runGit(t, repo, "checkout", "-q", "-b", "plan-shl-1")

	h.queue(operator.MergeModeCherryPickLadder, Entry{ID: "plan-shl-1", Repo: repo, Task: "do it", Plain: true, Leftover: Leftover{Branch: "plan-shl-1"}})
	res := h.step()

	if len(h.spawn.reqs) != 0 || !hasEscalation(res, "branch plan-shl-1 is checked out in") || hasEscalation(res, "wt delete") {
		t.Fatalf("spawns = %+v escalations = %+v", h.spawn.reqs, res)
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
