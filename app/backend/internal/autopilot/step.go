package autopilot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"hexokit/internal/operator"
)

// Step runs one idempotent pass over the workspace's attempts in state.yaml.
func Step(ctx context.Context, env Env) (*StepResult, error) {
	return passLocked(env, func() (*StepResult, error) { return step(ctx, env) })
}

func step(ctx context.Context, env Env) (result *StepResult, resultErr error) {
	e := newEngine(env)
	defer func() {
		if resultErr != nil {
			e.escalate("", "step failed: "+resultErr.Error())
		}
	}()
	return e.pass(ctx)
}

func (e *engine) pass(ctx context.Context) (*StepResult, error) {
	st, f, err := e.observe(ctx)
	if err != nil {
		return e.res, err
	}
	ds := decide(st, f, e.workspace())
	if e.env.DryRun {
		e.renderDecisions(ds)
		return e.res, nil
	}
	executeErr := e.execute(ctx, ds)
	return e.res, errors.Join(executeErr, e.reportCompletedPlans(ctx))
}

// Stop pauses every unspawned, unfinished attempt for the workspace, then runs one pass.
func Stop(ctx context.Context, env Env) (*StepResult, error) {
	return passLocked(env, func() (*StepResult, error) { return stop(ctx, env) })
}

func stop(ctx context.Context, env Env) (*StepResult, error) {
	e := newEngine(env)
	ws := e.workspace()
	var paused []string
	if err := operator.Mutate(env.StatePath, func(st *operator.State) error {
		for i := range st.Attempts {
			a := &st.Attempts[i]
			if a.Workspace != ws {
				continue
			}
			if a.Pane == "" && !a.IsDone() && !a.Paused {
				a.Paused = true
				a.UpdatedAt = operator.NowRFC3339()
				paused = append(paused, a.ID)
			}
		}
		if len(paused) == 0 {
			return operator.ErrNoWrite
		}
		return nil
	}); err != nil {
		e.escalate("", "stop intent not written: "+err.Error())
		return e.res, fmt.Errorf("stop intent not written: %w", err)
	}
	for _, id := range paused {
		e.act(ActPaused, id, "")
	}
	_, err := e.pass(ctx)
	return e.res, err
}

// StatusItem is one Attempt in the status view.
type StatusItem struct {
	ID            string          `json:"id"`
	Workspace     string          `json:"workspace,omitempty"`
	IssueKey      string          `json:"issue_key,omitempty"`
	State         QueueStatus     `json:"state"`
	Mode          string          `json:"mode"`
	Repo          string          `json:"repo"`
	Branch        string          `json:"branch"`
	Queue         string          `json:"queue"`
	Task          string          `json:"task,omitempty"`
	Change        string          `json:"change,omitempty"`
	StopStage     string          `json:"stop_stage,omitempty"`
	Plain         bool            `json:"plain,omitempty"`
	Runner        RunnerKind      `json:"runner,omitempty"`
	Deliverable   DeliverableKind `json:"deliverable,omitempty"`
	NeedsCodeFrom []string        `json:"needs_code_from,omitempty"`
	StackStrategy StackStrategy   `json:"stack_strategy,omitempty"`
	AutoMerge     *bool           `json:"auto_merge,omitempty"`
	Base          string          `json:"base,omitempty"`
	Group         string          `json:"group,omitempty"`
}

// StatusResult is the read-only attempt status view.
type StatusResult struct {
	Items        []StatusItem `json:"items"`
	Complete     bool         `json:"complete"`
	Summary      string       `json:"summary"`
	SummaryItems []string     `json:"-"`
	MergeOrder   []string     `json:"-"`
}

// Status derives the attempt view read-only for the workspace.
func Status(ctx context.Context, env Env) (StatusResult, error) {
	env.DryRun = true
	e := newEngine(env)
	e.readOnly = true
	st, f, err := e.observe(ctx)
	if err != nil {
		return StatusResult{Items: []StatusItem{}}, err
	}
	ws := e.workspace()
	res := StatusResult{Items: []StatusItem{}}
	var attempts []operator.Attempt
	for _, a := range st.Attempts {
		if a.Workspace == ws {
			attempts = append(attempts, a)
		}
	}
	allDone := len(attempts) > 0
	for _, a := range attempts {
		state := deriveQueue(f, a)
		if state != QueueDone {
			allDone = false
		}
		am := a.EffectiveAutoMerge()
		row := StatusItem{
			ID:            a.ID,
			Workspace:     a.Workspace,
			IssueKey:      a.IssueKey,
			State:         state,
			Mode:          a.EffectiveMergeMode(),
			Repo:          a.Repo,
			Branch:        itemBranch(st, a),
			Queue:         a.Queue,
			Task:          a.Task,
			Change:        a.Change,
			StopStage:     a.StopStage,
			Plain:         a.Plain,
			Runner:        a.Runner,
			Deliverable:   a.EffectiveDeliverable(),
			NeedsCodeFrom: append([]string(nil), a.NeedsCodeFrom...),
			StackStrategy: a.EffectiveStackStrategy(),
			AutoMerge:     &am,
			Base:          a.Base,
			Group:         a.Group,
		}
		res.Items = append(res.Items, row)
	}
	res.Complete = allDone
	if allDone {
		res.SummaryItems, res.MergeOrder = e.completionSummary(ctx, st, attempts)
		res.Summary = fmt.Sprintf("Queue complete. %d PRs ready for review:\n%s\nMerge per-repo: %s. Or ask me to merge all.", len(attempts), strings.Join(res.SummaryItems, "\n"), strings.Join(res.MergeOrder, ", "))
	}
	var lookupErr error
	for _, w := range e.warnings {
		lookupErr = errors.Join(lookupErr, errors.New(w))
	}
	return res, lookupErr
}

// StatusHost derives the read-only attempt status view across all workspaces
// present in state.yaml, sorted by workspace name.
func StatusHost(ctx context.Context, statePath string, envForWorkspace func(workspace string) (Env, error)) (StatusResult, error) {
	st, err := operator.Load(statePath)
	if err != nil {
		return StatusResult{Items: []StatusItem{}}, err
	}
	seen := make(map[string]bool)
	var workspaces []string
	for _, a := range st.Attempts {
		if a.Workspace == "" || seen[a.Workspace] {
			continue
		}
		seen[a.Workspace] = true
		workspaces = append(workspaces, a.Workspace)
	}
	sort.Strings(workspaces)

	out := StatusResult{Items: []StatusItem{}}
	if len(workspaces) == 0 {
		return out, nil
	}

	allComplete := true
	var totalErr error
	seenMerge := make(map[string]bool)
	for _, ws := range workspaces {
		env, envErr := envForWorkspace(ws)
		if envErr != nil {
			return StatusResult{Items: []StatusItem{}}, envErr
		}
		env.StatePath = statePath
		env.Server = ws
		wsRes, lookupErr := Status(ctx, env)
		out.Items = append(out.Items, wsRes.Items...)
		if !wsRes.Complete {
			allComplete = false
		}
		out.SummaryItems = append(out.SummaryItems, wsRes.SummaryItems...)
		for _, m := range wsRes.MergeOrder {
			if !seenMerge[m] {
				seenMerge[m] = true
				out.MergeOrder = append(out.MergeOrder, m)
			}
		}
		if lookupErr != nil {
			totalErr = errors.Join(totalErr, lookupErr)
		}
	}
	if len(out.Items) > 0 && allComplete {
		out.Complete = true
		out.Summary = fmt.Sprintf("Queue complete. %d PRs ready for review:\n%s\nMerge per-repo: %s. Or ask me to merge all.",
			len(out.Items), strings.Join(out.SummaryItems, "\n"), strings.Join(out.MergeOrder, ", "))
	}
	return out, totalErr
}

func (e *engine) completionSummary(ctx context.Context, st *operator.State, attempts []operator.Attempt) ([]string, []string) {
	var rows []string
	var repoOrder []string
	repoPos := map[string][]int{}
	for i, a := range attempts {
		repo := cleanRepo(a.Repo)
		url := "(no PR found)"
		if br := itemBranch(st, a); br != "" {
			if v, err := e.viewPR(ctx, repo, br, "url"); err != nil {
				e.escalate(a.ID, "completion summary PR lookup failed: "+stderrOf(err))
			} else if v.URL != "" {
				url = v.URL
			}
		}
		rows = append(rows, fmt.Sprintf("%d. %s: %s (%s, base)", i+1, a.ID, url, tildePath(repo)))
		if _, seen := repoPos[repo]; !seen {
			repoOrder = append(repoOrder, repo)
		}
		repoPos[repo] = append(repoPos[repo], i+1)
	}
	parts := make([]string, 0, len(repoOrder))
	for _, repo := range repoOrder {
		ps := repoPos[repo]
		seg := fmt.Sprintf("%s %d", filepath.Base(repo), ps[0])
		if len(ps) > 1 {
			seg = fmt.Sprintf("%s %d→%d", filepath.Base(repo), ps[0], ps[len(ps)-1])
		}
		parts = append(parts, seg)
	}
	return rows, parts
}

func tildePath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(p, home+string(filepath.Separator)) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}
