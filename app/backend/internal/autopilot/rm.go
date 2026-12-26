package autopilot

import (
	"cmp"
	"context"
	"fmt"

	"hexokit/internal/operator"
)

// Remove drops an unspawned Attempt from state.yaml and runs one pass.
func Remove(ctx context.Context, env Env, id string) (*StepResult, error) {
	return passLocked(env, func() (*StepResult, error) {
		e := newEngine(env)
		ws := e.workspace()
		removed := false
		if err := operator.Mutate(env.StatePath, func(st *operator.State) error {
			idx := operator.IndexOfAttempt(st.Attempts, id)
			if idx < 0 || (env.Server != "" && st.Attempts[idx].Workspace != ws) {
				return operatorInvalid("unknown autopilot item %s", id)
			}
			if st.Attempts[idx].Pane != "" {
				return operatorInvalid("%s has spawned and cannot be removed", id)
			}
			st.Attempts = append(st.Attempts[:idx], st.Attempts[idx+1:]...)
			removed = true
			return nil
		}); err != nil {
			return e.res, err
		}
		if removed {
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
// human removes it.
type StuckError struct{ reason string }

func (e *StuckError) Error() string { return e.reason }

// CheckDead reports why RemoveDead would refuse id now, and changes nothing.
func CheckDead(ctx context.Context, env Env, id string) error {
	_, err := dropAttempt(ctx, env, id, true, false)
	return err
}

// RemoveDead drops an unfinished attempt whose agent is gone, returning its
// worktree/branch leftover for retry.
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
// unmerged or whose upstream drifted) so the same id can be queued again.
func RemoveRetryable(ctx context.Context, env Env, id string) (Leftover, error) {
	return dropAttempt(ctx, env, id, false, true)
}

func dropAttempt(ctx context.Context, env Env, id string, checkOnly, allowDone bool) (Leftover, error) {
	var left Leftover
	res, err := passLocked(env, func() (*StepResult, error) {
		e := newEngine(env)
		ws := e.workspace()
		panes, err := env.Panes.Snapshot(ctx)
		if err != nil {
			return e.res, operatorInvalid("cannot tell whether %s is alive: %v", id, err)
		}
		if err := operator.Mutate(env.StatePath, func(st *operator.State) error {
			idx := operator.IndexOfAttempt(st.Attempts, id)
			if idx < 0 || (env.Server != "" && st.Attempts[idx].Workspace != ws) {
				return operatorInvalid("unknown autopilot item %s", id)
			}
			a := st.Attempts[idx]
			if err := checkDead(env.Server, a, panes, allowDone); err != nil {
				return err
			}
			if checkOnly {
				return operator.ErrNoWrite
			}
			if !a.IsDone() {
				left = Leftover{
					Worktree: cmp.Or(a.Worktree, a.ReuseWorktree),
					Branch:   cmp.Or(a.Branch, a.ReuseBranch),
				}
				if samePath(left.Worktree, a.FailedWorktree) {
					left.Worktree = ""
				}
			}
			st.Attempts = append(st.Attempts[:idx], st.Attempts[idx+1:]...)
			return nil
		}); err != nil {
			return e.res, err
		}
		return e.res, nil
	})
	if err != nil {
		return Leftover{}, err
	}
	if res.Busy {
		return Leftover{}, ErrQueueBusy
	}
	return left, nil
}

func checkDead(server string, a operator.Attempt, panes map[string]operator.PaneInfo, allowDone bool) error {
	if !allowDone && a.IsDone() {
		return operatorInvalid("%s is done", a.ID)
	}
	if a.Pane == "" && a.Spawning != "" {
		rm := "xk operator autopilot rm " + a.ID
		if server != "" {
			rm += " -L " + server
		}
		wtName := operator.WorktreeNameFor(a)
		return &StuckError{fmt.Sprintf("%[1]s was interrupted while its tab opened, so a tab may be left over with work in it. Look for it first. To keep that work, commit it and rename the branch, because wt delete discards uncommitted changes and deletes the branch %[2]s, on origin too. Then close the tab, run `wt delete %[2]s` if that worktree exists, and run `%[3]s`", a.ID, wtName, rm)}
	}
	if _, alive := panes[a.Pane]; alive {
		return operatorInvalid("%s has a live pane %s", a.ID, a.Pane)
	}
	return nil
}

// Resume clears one attempt's skipped or paused state and runs one pass.
func Resume(ctx context.Context, env Env, id string) (*StepResult, error) {
	return passLocked(env, func() (*StepResult, error) {
		e := newEngine(env)
		ws := e.workspace()
		changed := false
		if err := operator.Mutate(env.StatePath, func(st *operator.State) error {
			idx := operator.IndexOfAttempt(st.Attempts, id)
			if idx < 0 || (env.Server != "" && st.Attempts[idx].Workspace != ws) {
				return operatorInvalid("unknown autopilot item %s", id)
			}
			a := &st.Attempts[idx]
			if a.Skipped {
				a.Skipped = false
				changed = true
			}
			if a.Paused {
				a.Paused = false
				a.Failures = 0
				if a.PR != nil {
					a.PR.Failures = 0
				}
				changed = true
			}
			if !changed {
				return operator.ErrNoWrite
			}
			a.UpdatedAt = operator.NowRFC3339()
			return nil
		}); err != nil {
			return e.res, err
		}
		if !changed {
			return e.res, operatorInvalid("%s is not skipped or paused", id)
		}
		e.act(ActResumed, id, "")
		_, err := e.pass(ctx)
		return e.res, err
	})
}

// Pause holds an unspawned attempt until Resume clears it.
func Pause(ctx context.Context, env Env, id string) (*StepResult, error) {
	return passLocked(env, func() (*StepResult, error) {
		e := newEngine(env)
		ws := e.workspace()
		changed := false
		if err := operator.Mutate(env.StatePath, func(st *operator.State) error {
			idx := operator.IndexOfAttempt(st.Attempts, id)
			if idx < 0 || (env.Server != "" && st.Attempts[idx].Workspace != ws) {
				return operatorInvalid("unknown queue item %s", id)
			}
			a := &st.Attempts[idx]
			if a.Pane != "" || a.Spawning != "" || a.IsDone() {
				return operatorInvalid("%s has spawned or is done; pause holds only unspawned queue entries", id)
			}
			if a.Paused {
				return operator.ErrNoWrite
			}
			a.Paused = true
			a.UpdatedAt = operator.NowRFC3339()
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
