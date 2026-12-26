package autopilot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hexokit/internal/operator"
	"hexokit/internal/riff"

	"gopkg.in/yaml.v3"
)

const confidenceGate = 3.0

var resolveAgentFn = riff.ResolveAgent
var resolvePresetFn = riff.ResolveAgentPreset

type conflictError struct {
	dep string
	err error
}

func (c *conflictError) Error() string {
	return fmt.Sprintf("cherry-pick of the %s dependency conflicted: %v", c.dep, c.err)
}

func (e *engine) spawn(ctx context.Context, d Decision) error {
	st, a, ok := e.reread(d)
	if !ok {
		return nil
	}
	e.spawnAttempt(ctx, st, a, d.fp)
	return nil
}

func (e *engine) spawnAttempt(ctx context.Context, st *operator.State, a operator.Attempt, fp string) {
	id := a.ID
	repo := cleanRepo(a.Repo)
	if !e.validateSpawnBranches(st, a) {
		return
	}
	if err := e.validateRepo(ctx, repo); err != nil {
		e.escalate(id, err.Error())
		return
	}

	def := e.defaultBranch(ctx, repo, id)
	base := def
	if a.Base != "" {
		base = a.Base
	}
	baseRef := "origin/" + base
	strategy := a.EffectiveStackStrategy()
	needsCodeFrom := a.NeedsCodeFrom

	var ladder []depRef
	stackedBranch := ""
	switch strategy {
	case StackStrategyNone:
		if len(needsCodeFrom) > 0 {
			e.escalate(id, fmt.Sprintf("stack_strategy %q cannot be combined with needs_code_from: nothing was spawned", strategy))
			return
		}
	case StackStrategyCherryPick:
		if len(needsCodeFrom) > 0 {
			surviving, err := e.filterUnmergedRefs(ctx, repo, base, needsCodeFrom)
			if err != nil {
				e.escalate(id, err.Error())
				return
			}
			for _, ref := range surviving {
				ladder = append(ladder, depRef{id: ref, branch: ref, ref: "origin/" + ref})
			}
		}
	case StackStrategyStacked:
		if len(needsCodeFrom) > 1 {
			e.escalate(id, fmt.Sprintf("stack_strategy %q accepts at most 1 needs_code_from ref, got %d: nothing was spawned", strategy, len(needsCodeFrom)))
			return
		}
		if len(needsCodeFrom) == 1 {
			if a.Base != "" {
				e.escalate(id, fmt.Sprintf("base %s conflicts with needs_code_from %s: nothing was spawned", a.Base, needsCodeFrom[0]))
				return
			}
			surviving, err := e.filterUnmergedRefs(ctx, repo, base, needsCodeFrom)
			if err != nil {
				e.escalate(id, err.Error())
				return
			}
			if len(surviving) == 1 {
				stackedBranch = surviving[0]
				baseRef = "origin/" + stackedBranch
			}
		}
	}

	change := a.Change
	if change != "" && !changeIDRe.MatchString(change) {
		e.escalate(id, fmt.Sprintf("invalid change reference %q", change))
		return
	}
	newBranch := ""
	hasFab, err := fabPresent(repo)
	if err != nil {
		e.escalate(id, err.Error())
		return
	}
	if change != "" && hasFab {
		folder, err := e.run(ctx, repo, "fab", "resolve", "--folder", change)
		folder = strings.TrimSpace(folder)
		if err != nil || folder == "" {
			e.escalate(id, fmt.Sprintf("change %s not found in %s", change, repo))
			return
		}
		newBranch = folder
		if reason := e.belowConfidenceGate(repo, folder); reason != "" {
			e.escalate(id, reason)
			return
		}
	}

	session, ensure, err := e.landingSession(ctx, a, repo)
	if err != nil {
		e.escalate(id, "no landing session: "+err.Error())
		return
	}

	prompt, err := e.buildPrompt(ctx, a, repo, session, def, stackedBranch)
	if err != nil {
		e.escalate(id, err.Error())
		return
	}
	recordBase := stackedBranch
	if recordBase == "" {
		recordBase = a.Base
	}
	wtName := operator.WorktreeNameFor(a)
	req := SpawnRequest{
		Repo: repo, Session: session, EnsureSession: ensure, WorktreeName: wtName, BaseRef: baseRef, NewBranch: newBranch,
		Prompt: prompt,
		Note:   id + " · spawned",
		Prepare: func(ctx context.Context, wt string) error {
			return e.prepareWorktree(ctx, wt, id, change, base, strategy, ladder, recordBase)
		},
	}
	left := Leftover{Worktree: a.ReuseWorktree, Branch: a.ReuseBranch}
	if left != (Leftover{}) {
		if err := e.reuseLeftover(ctx, &req, left); err != nil {
			e.escalate(id, err.Error())
			return
		}
	}
	e.launch(ctx, a, fp, req, ActSpawned, false)
}

func (e *engine) landingSession(ctx context.Context, a operator.Attempt, repo string) (session string, ensure bool, err error) {
	if a.Group != "" {
		return a.Group, true, nil
	}
	session, err = e.env.Session(ctx, repo)
	return session, false, err
}

func (e *engine) launch(ctx context.Context, a operator.Attempt, fp string, req SpawnRequest, action string, respawn bool) {
	e.launchWithPolicy(ctx, a, fp, req, action, respawn, true)
}

func (e *engine) launchWithPolicy(ctx context.Context, a operator.Attempt, fp string, req SpawnRequest, action string, respawn, clearUnopened bool) {
	id := a.ID
	stamp := e.env.now().UTC().Format(time.RFC3339)
	if err := e.guarded(id, fp, func(t *operator.Attempt) {
		t.Spawning = stamp
		if respawn {
			t.Respawned = true
		}
	}); err != nil {
		if errors.Is(err, errItemChanged) {
			e.writeFailed(id, "", err)
		} else {
			e.escalate(id, "spawn marker not written, nothing launched: "+err.Error())
		}
		return
	}
	opened, pane := false, ""
	var attachErr error
	req.Opened = func(res SpawnResult) error {
		opened, pane = true, res.PaneID
		attachErr = e.attach(ctx, a, req.Repo, res, req.Session)
		return attachErr
	}
	res, err := e.env.Spawn.Spawn(ctx, req)
	if err == nil && !opened {
		opened, pane = true, res.PaneID
		attachErr = e.attach(ctx, a, req.Repo, res, req.Session)
	}
	switch {
	case errors.Is(attachErr, errItemRemoved):
		e.escalate(id, fmt.Sprintf("window %s opened but %s was removed from tracking meanwhile — nothing was recorded; close the orphaned window", pane, id))
	case attachErr != nil:
		e.escalate(id, fmt.Sprintf("window %s opened but recording its binding failed (spawning left set): %v", pane, attachErr))
	case err != nil && !opened:
		if clearUnopened {
			e.clearSpawning(id, respawn)
		}
		e.recordFailedWorktree(id, err)
		e.escalate(id, spawnFailure(req, err))
	case err != nil:
		e.escalate(id, "spawn: "+err.Error())
	default:
		e.act(action, id, fmt.Sprintf("%s in %s", res.PaneID, req.Session))
	}
}

const wtInitFailed = 7

func spawnFailure(req SpawnRequest, err error) string {
	var wtErr *riff.WtCreateError
	if !errors.As(err, &wtErr) {
		return "spawn failed: " + err.Error()
	}
	switch {
	case wtErr.Code == 3:
		return "wt create --fetch failed, spawn stopped and the item stays pending: " + wtErr.Message
	case wtErr.Code == 2 && req.BaseRef != "":
		return fmt.Sprintf("%s could not be resolved after the fetch (is the branch on origin? push it before stacking): %s", req.BaseRef, wtErr.Message)
	case wtErr.Code == wtInitFailed && wtErr.KeptPath() != "":
		return fmt.Sprintf("wt init failed; worktree %s was kept and the item stays pending — remove it (%s) before the retry: %s", wtErr.KeptPath(), removeWorktreeCmd(wtErr.KeptPath(), req.CheckoutBranch != ""), wtErr.Message)
	}
	return "spawn failed: " + err.Error()
}

func removeWorktreeCmd(path string, keepBranch bool) string {
	cmd := "wt delete " + filepath.Base(path)
	if keepBranch {
		cmd += " --branch false"
	}
	return cmd
}

func (e *engine) recordFailedWorktree(id string, err error) {
	var wtErr *riff.WtCreateError
	if !errors.As(err, &wtErr) || wtErr.Code != wtInitFailed {
		return
	}
	if err := e.patch(id, func(a *operator.Attempt) {
		a.ReuseWorktree = ""
		a.FailedWorktree = wtErr.KeptPath()
	}); err != nil {
		e.escalate(id, "failed worktree not recorded: "+err.Error())
	}
}

func (e *engine) clearSpawning(id string, respawn bool) {
	if err := e.patch(id, func(a *operator.Attempt) {
		a.Spawning = ""
		if respawn {
			a.Respawned = false
		}
	}); err != nil {
		e.escalate(id, "spawn marker not cleared: "+err.Error())
	}
}

type depRef struct {
	id, branch, ref string
}

func (e *engine) belowConfidenceGate(repo, folder string) string {
	data, err := os.ReadFile(filepath.Join(repo, "fab", "changes", folder, ".status.yaml"))
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		return "cannot read confidence gate: " + err.Error()
	}
	var s struct {
		Confidence struct {
			Score *float64 `yaml:"score"`
		} `yaml:"confidence"`
	}
	if err := yaml.Unmarshal(data, &s); err != nil {
		return "cannot parse confidence gate: " + err.Error()
	}
	if s.Confidence.Score == nil {
		return ""
	}
	if *s.Confidence.Score < confidenceGate {
		return fmt.Sprintf("below confidence gate (%.1f < %.1f)", *s.Confidence.Score, confidenceGate)
	}
	return ""
}

func (e *engine) buildPrompt(ctx context.Context, a operator.Attempt, repo, session, def, stackedBase string) (string, error) {
	if a.EffectiveDeliverable() == DeliverableResult {
		return a.Task, nil
	}
	hasFab, err := fabPresent(repo)
	if err != nil {
		return "", err
	}
	isPlain := a.Plain || a.Runner == RunnerPlain
	if hasFab && !isPlain {
		switch {
		case a.Change != "":
			return "/fab-fff " + a.Change, nil
		case a.Task != "":
			p := "/fab-new " + a.Task
			recorded := stackedBase
			if recorded == "" {
				recorded = a.Base
			}
			if recorded != "" {
				preset := resolvePresetFn(ctx, "", e.env.Server, session, "")
				agent, err := resolveAgentFn(ctx, repo, riff.DefaultRole, preset)
				if err != nil {
					return "", err
				}
				p += fmt.Sprintf("\n\nAfter %s creates the change, run `fab status set-base-branch <new-change> %s`.",
					riff.RenderSkillRef(agent.SkillPrefix, "/fab-new"), recorded)
			}
			return p, nil
		}
		return "", nil
	}
	if a.Task == "" {
		return "", nil
	}
	prBase := def
	switch {
	case stackedBase != "":
		prBase = stackedBase
	case a.Base != "":
		prBase = a.Base
	}
	return a.Task + "\n\nCommit on this branch, push, and open a draft PR against " + prBase + ".", nil
}

func (e *engine) prepareWorktree(ctx context.Context, wt, id, change, base string, strategy StackStrategy, ladder []depRef, recordBase string) error {
	if strategy == StackStrategyCherryPick {
		for _, d := range ladder {
			inBase, err := e.isAncestor(ctx, wt, d.ref, "origin/"+base)
			if err != nil {
				return err
			}
			if inBase {
				continue
			}
			ancestor, err := e.isAncestor(ctx, wt, d.ref, "HEAD")
			if err != nil {
				return err
			}
			if ancestor {
				continue
			}
			if _, err := e.git(ctx, wt, "cherry-pick", "--no-commit", "origin/"+base+".."+d.ref); err != nil {
				if _, abortErr := e.git(ctx, wt, "cherry-pick", "--abort"); !noCherryPickInProgress(abortErr) {
					e.escalate(id, "git cherry-pick --abort failed: "+stderrOf(abortErr))
				}
				return &conflictError{dep: d.id, err: err}
			}
			if _, err := e.git(ctx, wt, "diff", "--cached", "--quiet"); err != nil {
				if !exitCode(err, 1) {
					return fmt.Errorf("git staged diff failed: %w", err)
				}
				if _, cerr := e.git(ctx, wt, "commit", "-m", "operator: cherry-pick "+d.id+" dependency"); cerr != nil {
					return fmt.Errorf("committing the %s dependency: %w", d.id, cerr)
				}
			}
			e.act(ActCherryPicked, id, d.branch)
		}
	}
	if change == "" {
		return nil
	}
	hasFab, err := fabPresent(wt)
	if err != nil {
		return err
	}
	if !hasFab {
		return nil
	}
	if recordBase != "" {
		if _, err := e.run(ctx, wt, "fab", "status", "set-base-branch", change, recordBase); err != nil {
			return fmt.Errorf("recording the base branch: %s", stderrOf(err))
		}
	}
	if _, err := e.run(ctx, wt, "fab", "resolve", "--folder", change); err == nil {
		if _, err := e.run(ctx, wt, "fab", "change", "switch", change); err != nil {
			e.escalate(id, "fab change switch failed: "+stderrOf(err))
		}
	} else {
		e.escalate(id, "fab change lookup failed: "+stderrOf(err))
	}
	return nil
}

var errItemRemoved = errors.New("item removed from tracking")

// attach records the spawn directly on the Attempt in state.yaml in one locked
// write: pane, pane_pid, session, worktree, branch, base_sha, cleared spawning,
// and branch_map.
func (e *engine) attach(ctx context.Context, a operator.Attempt, repo string, res SpawnResult, session string) error {
	panePID := 0
	if pid, err := e.env.Panes.PID(ctx, res.PaneID); err != nil {
		e.escalate(a.ID, "pane fingerprint lookup failed: "+err.Error())
	} else {
		panePID = pid
	}
	if res.Branch != "" && safeBranch(res.Branch) == "" {
		return fmt.Errorf("spawn returned invalid branch %q", res.Branch)
	}
	if e.env.DryRun {
		return nil
	}
	return operator.Mutate(e.env.StatePath, func(st *operator.State) error {
		idx := operator.IndexOfAttempt(st.Attempts, a.ID)
		if idx < 0 {
			return errItemRemoved
		}
		cur := &st.Attempts[idx]
		cur.Pane = res.PaneID
		cur.PanePID = panePID
		cur.Session = session
		cur.Worktree = res.WorktreePath
		cur.Spawning = ""
		cur.FailedWorktree = ""
		if res.Branch != "" {
			cur.Branch = res.Branch
		}
		if res.BaseSHA != "" {
			cur.BaseSHA = res.BaseSHA
		}
		cur.UpdatedAt = operator.NowRFC3339()
		if cur.Branch != "" && repo != "" {
			key := cur.Change
			if key == "" {
				key = cur.ID
			}
			st.BranchMap[key] = operator.BranchMapEntry{
				Branch:    cur.Branch,
				Repo:      repo,
				Workspace: cur.Workspace,
			}
		}
		return nil
	})
}

func (e *engine) respawnItem(ctx context.Context, d Decision) error {
	st, a, ok := e.reread(d)
	if !ok {
		return nil
	}
	e.respawn(ctx, st, a, d.fp)
	return nil
}

func (e *engine) respawn(ctx context.Context, st *operator.State, a operator.Attempt, fp string) {
	id := a.ID
	repo := cleanRepo(a.Repo)
	branch := itemBranch(st, a)
	if _, ok := e.checkedBranch(id, branch, "respawn"); !ok {
		return
	}
	stackedBase := ""
	if a.EffectiveStackStrategy() == StackStrategyStacked && len(a.NeedsCodeFrom) > 0 {
		def := e.defaultBranch(ctx, repo, id)
		base := def
		if a.Base != "" {
			base = a.Base
		}
		surviving, err := e.filterUnmergedRefs(ctx, repo, base, a.NeedsCodeFrom)
		if err != nil {
			e.escalate(id, "cannot rebuild the stacked base for the respawn: "+err.Error())
			return
		}
		if len(surviving) > 0 {
			stackedBase = surviving[0]
		}
	}
	session, ensure, err := e.landingSession(ctx, a, repo)
	if err != nil {
		e.escalate(id, "no landing session: "+err.Error())
		return
	}
	wt, err := e.worktreeForBranch(ctx, repo, branch)
	if err != nil {
		e.escalate(id, err.Error())
		return
	}
	if wt != "" && samePath(wt, a.FailedWorktree) {
		e.escalate(id, fmt.Sprintf("the setup of worktree %s failed, so no agent is opened in it — remove it (%s)", wt, removeWorktreeCmd(wt, true)))
		return
	}
	prompt, err := e.buildPrompt(ctx, a, repo, session, e.defaultBranch(ctx, repo, id), stackedBase)
	if err != nil {
		e.escalate(id, err.Error())
		return
	}
	req := SpawnRequest{
		Repo: repo, Session: session, EnsureSession: ensure,
		WorktreeName: operator.WorktreeNameFor(a), CheckoutBranch: branch,
		ExistingWorktree: wt,
		Prompt:           prompt,
		Note:             id + " · respawned",
	}
	e.launch(ctx, a, fp, req, ActRespawned, true)
}
