package autopilot

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"hexokit/internal/operator"
)

// Remove drops a queue item that has no pane, removes its projection, and runs
// one pass. Any other id is a usage error. Under the pass lock a spawning marker
// is that of an interrupted spawn, which only a human can clear, here.
func Remove(ctx context.Context, env Env, id string) (*StepResult, error) {
	return passLocked(env, func() (*StepResult, error) {
		e := newEngine(env)
		removed := false
		if err := e.mutateEngine(func(st *engineState) error {
			for _, item := range st.Queue {
				if item.ID != id {
					continue
				}
				if item.Pane != "" {
					return operatorInvalid("%s has spawned and cannot be removed", id)
				}
				if err := checkNoDependents(st, id); err != nil {
					return err
				}
				st.remove(id)
				removed = true
				return nil
			}
			return operatorInvalid("unknown autopilot item %s", id)
		}); err != nil {
			return e.res, err
		}
		if removed {
			if err := removeProjection(env.StatePath, id); err != nil {
				return e.res, err
			}
			e.act(ActRemoved, id, "")
		}
		_, err := e.pass(ctx)
		return e.res, err
	})
}

// Leftover is what a dropped attempt recorded of its worktree, for the next
// attempt of the same id.
type Leftover struct {
	Worktree, Branch string
}

// StuckError refuses to drop a dead attempt for a reason that stays until a
// human removes it. Its text says how.
type StuckError struct{ reason string }

func (e *StuckError) Error() string { return e.reason }

// CheckDead reports why RemoveDead would refuse id now, and changes nothing.
func CheckDead(ctx context.Context, env Env, id string) error {
	_, err := dropAttempt(ctx, env, id, true, false)
	return err
}

// RemoveDead drops an unfinished item whose agent is gone, so the same id can
// be queued again, and returns what it left. It refuses a finished item, one
// with unfinished dependents, one whose pane is alive, and one whose liveness
// cannot be known: the pane snapshot failed, or a spawn left no pane to look
// for. It runs no pass, and a held pass lock is ErrQueueBusy.
func RemoveDead(ctx context.Context, env Env, id string) (Leftover, error) {
	return dropAttempt(ctx, env, id, false, false)
}

// CheckRetryable reports why RemoveRetryable would refuse id now, and changes
// nothing. Unlike CheckDead, it permits dead finished attempts (DoneAt != nil).
func CheckRetryable(ctx context.Context, env Env, id string) error {
	_, err := dropAttempt(ctx, env, id, true, true)
	return err
}

// RemoveRetryable drops a dead attempt (including a finished one whose PR closed
// unmerged or whose upstream drifted) so the same id can be queued again. For
// finished items it returns an empty Leftover so retries start in a fresh
// worktree. Safety guards (live pane, interrupted spawn, unfinished dependents,
// unreadable panes) still apply.
func RemoveRetryable(ctx context.Context, env Env, id string) (Leftover, error) {
	return dropAttempt(ctx, env, id, false, true)
}

func dropAttempt(ctx context.Context, env Env, id string, checkOnly, allowDone bool) (Leftover, error) {
	var left Leftover
	res, err := passLocked(env, func() (*StepResult, error) {
		e := newEngine(env)
		panes, err := env.Panes.Snapshot(ctx)
		if err != nil {
			return e.res, operatorInvalid("cannot tell whether %s is alive: %v", id, err)
		}
		if err := e.mutateEngine(func(st *engineState) error {
			item, ok := st.find(id)
			if !ok {
				return operatorInvalid("unknown autopilot item %s", id)
			}
			if err := checkDead(env.Server, st, *item, panes, allowDone); err != nil {
				return err
			}
			if checkOnly {
				return operator.ErrNoWrite
			}
			if item.DoneAt == nil {
				// An attempt that never opened a window still holds what it was given.
				left = Leftover{
					Worktree: cmp.Or(item.Worktree, item.ReuseWorktree),
					Branch:   cmp.Or(item.Branch, item.ReuseBranch),
				}
				if samePath(left.Worktree, item.FailedWorktree) {
					left.Worktree = ""
				}
			}
			st.remove(id)
			return nil
		}); err != nil {
			return e.res, err
		}
		if env.DryRun || checkOnly {
			return e.res, nil
		}
		return e.res, removeProjection(env.StatePath, id)
	})
	if err != nil {
		return Leftover{}, err
	}
	if res.Busy {
		return Leftover{}, ErrQueueBusy
	}
	return left, nil
}

// checkDead reports why item is not a dead attempt that may be dropped.
func checkDead(server string, st *engineState, item engineItem, panes map[string]operator.PaneInfo, allowDone bool) error {
	if !allowDone && item.DoneAt != nil {
		return operatorInvalid("%s is done", item.ID)
	}
	if item.Pane == "" && item.Spawning != "" {
		rm := "xk operator autopilot rm " + item.ID
		if server != "" {
			rm += " -L " + server
		}
		return &StuckError{fmt.Sprintf("%[1]s was interrupted while its tab opened, so a tab may be left over with work in it. Look for it first. To keep that work, commit it and rename the branch, because wt delete discards uncommitted changes and deletes the branch %[1]s, on origin too. Then close the tab, run `wt delete %[1]s` if that worktree exists, and run `%[2]s`", item.ID, rm)}
	}
	if _, alive := panes[item.Pane]; alive {
		return operatorInvalid("%s has a live pane %s", item.ID, item.Pane)
	}
	if dependents := unfinishedDependents(st, item.ID); len(dependents) > 0 {
		return &StuckError{fmt.Sprintf("other queue items wait for %s: %s. Finish or remove them first", item.ID, strings.Join(dependents, ", "))}
	}
	return nil
}

func checkNoDependents(st *engineState, id string) error {
	if dependents := unfinishedDependents(st, id); len(dependents) > 0 {
		return operatorInvalid("%s has unfinished dependents: %s", id, strings.Join(dependents, ", "))
	}
	return nil
}

func unfinishedDependents(st *engineState, id string) []string {
	var dependents []string
	for _, candidate := range st.Queue {
		if candidate.DoneAt == nil && containsID(candidate.DependsOn, id) {
			dependents = append(dependents, candidate.ID)
		}
	}
	return dependents
}

// Resume clears one queue item's skipped or paused intent, including a
// projection pause, and runs one pass.
func Resume(ctx context.Context, env Env, id string) (*StepResult, error) {
	return passLocked(env, func() (*StepResult, error) {
		e := newEngine(env)
		projection, present, err := e.projection(id)
		if err != nil {
			return e.res, err
		}
		changed := present && projection.Paused
		if err := e.mutateEngine(func(st *engineState) error {
			item, ok := st.find(id)
			if !ok {
				return operatorInvalid("unknown autopilot item %s", id)
			}
			if item.Skipped {
				item.Skipped = false
				changed = true
			}
			if item.Paused {
				item.Paused = false
				changed = true
			}
			if !changed {
				return operator.ErrNoWrite
			}
			return nil
		}); err != nil {
			return e.res, err
		}
		if present && projection.Paused {
			if err := operator.Resume(env.StatePath, id); err != nil {
				return e.res, err
			}
		}
		if !changed {
			return e.res, operatorInvalid("%s is not skipped or paused", id)
		}
		e.act(ActResumed, id, "")
		_, err = e.pass(ctx)
		return e.res, err
	})
}

func containsID(ids []string, id string) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

// Pause holds an unspawned queue item: the spawn gate skips a paused item
// until Resume clears it — the user gate of a plan step. A spawned, spawning,
// done, or non-queue id is a usage error: a live pane is not held by a flag.
// An already-paused item is a no-op.
func Pause(ctx context.Context, env Env, id string) (*StepResult, error) {
	return passLocked(env, func() (*StepResult, error) {
		e := newEngine(env)
		changed := false
		if err := e.mutateEngine(func(st *engineState) error {
			var item *engineItem
			for i := range st.Queue {
				if st.Queue[i].ID == id {
					item = &st.Queue[i]
				}
			}
			if item == nil {
				return operatorInvalid("unknown queue item %s", id)
			}
			if item.Pane != "" || item.Spawning != "" || item.DoneAt != nil {
				return operatorInvalid("%s has spawned or is done; pause holds only unspawned queue entries", id)
			}
			if item.Paused {
				return operator.ErrNoWrite
			}
			item.Paused = true
			changed = true
			return nil
		}); err != nil {
			return e.res, err
		}
		if changed {
			e.act(ActPaused, id, "")
		}
		return e.res, nil
	})
}
