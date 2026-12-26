package autopilot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"hexokit/internal/operator"
)

func fabPresent(repo string) (bool, error) {
	fi, err := os.Stat(filepath.Join(repo, "fab"))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cannot inspect fab directory: %w", err)
	}
	return fi.IsDir(), nil
}

// isPlainAgent reports whether the attempt is a change-less plain-agent PR
// attempt: a task queued plain (or runner=plain), or any task in a repo with no
// fab/. Result-deliverable attempts never look for a PR.
func isPlainAgent(a operator.Attempt) (bool, error) {
	if a.Task == "" || a.Change != "" {
		return false, nil
	}
	if a.EffectiveDeliverable() == DeliverableResult {
		return false, nil
	}
	switch a.Runner {
	case RunnerPlain:
		return true, nil
	case RunnerFab:
		return false, nil
	}
	if a.Plain {
		return true, nil
	}
	fab, err := fabPresent(a.Repo)
	return !fab, err
}

type prView struct {
	Number      int    `json:"number"`
	URL         string `json:"url"`
	State       string `json:"state"`
	HeadRefName string `json:"headRefName"`
}

func (e *engine) viewPR(ctx context.Context, repo, ref, fields string) (prView, error) {
	out, err := e.gh(ctx, repo, "pr", "view", ref, "--json", fields)
	if err != nil {
		return prView{}, err
	}
	var v prView
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return prView{}, fmt.Errorf("gh pr view %s: %w", ref, err)
	}
	return v, nil
}

func (e *engine) plainAgentDone(ctx context.Context, st *operator.State, a operator.Attempt) bool {
	branch := itemBranch(st, a)
	if branch == "" {
		e.escalate(a.ID, "cannot observe completion: no branch recorded")
		return false
	}
	v, err := e.viewPR(ctx, a.Repo, branch, "url,state")
	if err != nil {
		if !e.readOnly || !noPRFound(err) {
			e.escalate(a.ID, "completion PR lookup failed: "+stderrOf(err))
		}
		return false
	}
	switch strings.ToUpper(v.State) {
	case "MERGED":
		return true
	case "OPEN":
		runs, err := e.requiredChecks(ctx, a.Repo, branch)
		if err != nil {
			e.escalate(a.ID, "completion checks lookup failed: "+stderrOf(err))
			return false
		}
		return !checksPending(runs)
	}
	return false
}

func noPRFound(err error) bool {
	return strings.Contains(strings.ToLower(stderrOf(err)), "no pull requests found")
}
