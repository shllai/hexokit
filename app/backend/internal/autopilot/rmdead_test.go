package autopilot

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"hexokit/internal/operator"
)

func queuedPlanAttempt(t *testing.T) (*harness, string, string) {
	t.Helper()
	h := newHarness(t)
	repo := newRepo(t, "app").Dir
	id := operator.AttemptID(h.env.Server, "SHL-1")
	h.queue(operator.MergeModeCherryPickLadder, Entry{ID: id, Repo: repo, Task: "do it", Plain: true})
	h.step()
	if len(h.spawn.reqs) != 1 {
		t.Fatalf("item not spawned: %+v", h.spawn.reqs)
	}
	return h, repo, id
}

func TestRemoveDead(t *testing.T) {
	ctx := context.Background()
	t.Run("dead pane", func(t *testing.T) {
		h, _, id := queuedPlanAttempt(t)
		h.panes.panes = map[string]operator.PaneInfo{}
		recorded := h.attempt(id)
		if recorded.Worktree == "" {
			t.Fatalf("no worktree recorded: %+v", recorded)
		}
		if err := CheckDead(ctx, h.env, id); err != nil || !h.has(id) {
			t.Fatalf("check changed state or refused: %v", err)
		}
		want := Leftover{Worktree: recorded.Worktree, Branch: "plan-shl-1"}
		left, err := RemoveDead(ctx, h.env, id)
		if err != nil {
			t.Fatal(err)
		}
		if left != want {
			t.Fatalf("leftover = %+v, want %+v", left, want)
		}
		if h.has(id) {
			t.Fatal("attempt kept")
		}
	})
	t.Run("live pane", func(t *testing.T) {
		h, _, id := queuedPlanAttempt(t)
		h.livePanes()
		if _, err := RemoveDead(ctx, h.env, id); err == nil || !h.has(id) {
			t.Fatalf("live attempt was dropped: %v", err)
		}
		if _, err := Remove(ctx, h.env, id); err == nil {
			t.Fatal("rm must keep refusing a spawned attempt")
		}
	})
	t.Run("unreadable panes", func(t *testing.T) {
		h, _, id := queuedPlanAttempt(t)
		h.env.Panes = faultPanes{Panes: h.panes, snapshotErr: errors.New("tmux hung")}
		if _, err := RemoveDead(ctx, h.env, id); err == nil || !h.has(id) {
			t.Fatalf("unreadable attempt was dropped: %v", err)
		}
	})
	t.Run("interrupted spawn returns StuckError naming safe worktree name", func(t *testing.T) {
		h, _, id := queuedPlanAttempt(t)
		if err := newEngine(h.env).patch(id, func(a *operator.Attempt) {
			a.Pane = ""
			a.Spawning = "2026-12-26T00:00:00Z"
		}); err != nil {
			t.Fatal(err)
		}
		var stuck *StuckError
		if err := CheckDead(ctx, h.env, id); !errors.As(err, &stuck) || !strings.Contains(err.Error(), "wt delete plan-shl-1") {
			t.Fatalf("check = %v, want StuckError naming plan-shl-1", err)
		}
		if _, err := RemoveDead(ctx, h.env, id); !errors.As(err, &stuck) || !h.has(id) {
			t.Fatalf("interrupted spawn dropped: %v", err)
		}
		if _, err := Remove(ctx, h.env, id); err != nil || h.has(id) {
			t.Fatalf("human could not remove it: %v", err)
		}
	})
	t.Run("finished", func(t *testing.T) {
		h, _, id := queuedPlanAttempt(t)
		h.setDone(id)
		h.panes.panes = map[string]operator.PaneInfo{}
		if _, err := RemoveDead(ctx, h.env, id); err == nil || !h.has(id) {
			t.Fatalf("finished attempt dropped: %v", err)
		}
	})
}

func TestRemoveRetryable(t *testing.T) {
	ctx := context.Background()
	h, _, id := queuedPlanAttempt(t)
	h.setDone(id)
	h.panes.panes = map[string]operator.PaneInfo{}

	if _, err := RemoveDead(ctx, h.env, id); err == nil || !h.has(id) {
		t.Fatalf("RemoveDead must refuse finished attempt: %v", err)
	}
	if err := CheckRetryable(ctx, h.env, id); err != nil || !h.has(id) {
		t.Fatalf("CheckRetryable = %v", err)
	}
	left, err := RemoveRetryable(ctx, h.env, id)
	if err != nil {
		t.Fatal(err)
	}
	if left != (Leftover{}) || h.has(id) {
		t.Fatalf("leftover=%+v has=%v", left, h.has(id))
	}
}

func TestRequeueReusesOnlyTheRecordedLeftover(t *testing.T) {
	repo := newRepo(t, "app").Dir
	wtPath := filepath.Join(t.TempDir(), "plan-shl-1")
	runGit(t, repo, "worktree", "add", "-b", "plan-shl-1", wtPath)

	h := newHarness(t)
	id := operator.AttemptID(h.env.Server, "SHL-1")
	h.queue(operator.MergeModeCherryPickLadder, Entry{
		ID: id, Repo: repo, Task: "do it", Plain: true,
		Leftover: Leftover{Worktree: wtPath, Branch: "plan-shl-1"},
	})
	h.step()
	if len(h.spawn.reqs) != 1 || realPath(h.spawn.reqs[0].ExistingWorktree) != realPath(wtPath) || h.spawn.reqs[0].Prepare != nil {
		t.Fatalf("req = %+v, want reused worktree %s", h.spawn.reqs, wtPath)
	}
}
