package autopilot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"hexokit/internal/gitinfo"
	"hexokit/internal/operator"
)

type repoMeta struct {
	defaultBranch string
	nwo           string
}

func cleanRepo(p string) string {
	if p == "" {
		return ""
	}
	return filepath.Clean(p)
}

func (e *engine) validateRepo(ctx context.Context, repo string) error {
	if repo == "" {
		return fmt.Errorf("repo is empty")
	}
	if !filepath.IsAbs(repo) {
		return fmt.Errorf("repo %q must be an absolute path", repo)
	}
	if strings.ContainsRune(repo, 0) || strings.HasPrefix(filepath.Base(repo), "-") {
		return fmt.Errorf("repo %q is not a valid path", repo)
	}
	if fi, err := os.Stat(repo); err != nil || !fi.IsDir() {
		return fmt.Errorf("repo %q is not a directory", repo)
	}
	top, err := e.git(ctx, repo, "rev-parse", "--show-toplevel")
	if err != nil {
		return fmt.Errorf("repo %q is not a git repository", repo)
	}
	if !samePath(top, repo) {
		return fmt.Errorf("repo %q is not a git root (top level is %s)", repo, top)
	}
	return nil
}

func samePath(a, b string) bool { return realPath(a) == realPath(b) }

func (e *engine) defaultBranch(ctx context.Context, repo, id string) string {
	if m := e.meta[repo]; m != nil && m.defaultBranch != "" {
		return m.defaultBranch
	}
	branch := ""
	if out, err := e.git(ctx, repo, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		cand := strings.TrimPrefix(out, "origin/")
		if _, verr := e.git(ctx, repo, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+cand); verr == nil && cand != "" {
			branch = cand
		} else if verr != nil && !exitCode(verr, 1) {
			e.escalate(id, "default branch verification failed: "+stderrOf(verr))
		}
	} else if !exitCode(err, 1) {
		e.escalate(id, "origin/HEAD lookup failed: "+stderrOf(err))
	}
	if branch == "" {
		if out, err := e.gh(ctx, repo, "repo", "view", "--json", "defaultBranchRef", "-q", ".defaultBranchRef.name"); err == nil {
			branch = strings.TrimSpace(out)
		} else {
			e.escalate(id, "GitHub default branch lookup failed: "+stderrOf(err))
		}
	}
	if branch == "" {
		branch = "master"
		if _, err := e.git(ctx, repo, "rev-parse", "--verify", "-q", "origin/main"); err == nil {
			branch = "main"
		} else if !exitCode(err, 1) {
			e.escalate(id, "origin/main lookup failed: "+stderrOf(err))
		} else if _, masterErr := e.git(ctx, repo, "rev-parse", "--verify", "-q", "origin/master"); masterErr != nil && !exitCode(masterErr, 1) {
			e.escalate(id, "origin/master lookup failed: "+stderrOf(masterErr))
		}
	}
	e.metaFor(repo).defaultBranch = branch
	return branch
}

func (e *engine) metaFor(repo string) *repoMeta {
	m := e.meta[repo]
	if m == nil {
		m = &repoMeta{}
		e.meta[repo] = m
	}
	return m
}

func safeBranch(name string) string {
	if !validBranchName(name) {
		return ""
	}
	return name
}

func validBranchName(name string) bool {
	if name == "" || name == "@" || name == "HEAD" || strings.HasPrefix(name, "-") ||
		strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".") ||
		strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.Contains(name, "//") {
		return false
	}
	for _, r := range name {
		if r < ' ' || r == 0x7f || strings.ContainsRune(" ~^:?*[\\", r) {
			return false
		}
	}
	for _, comp := range strings.Split(name, "/") {
		if strings.HasPrefix(comp, ".") || strings.HasSuffix(comp, ".lock") {
			return false
		}
	}
	return true
}

var changeIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// itemBranch resolves an attempt's live git branch: branch_map[change] (updated
// by Check after /fab-new renames the branch), else attempt.Branch, else
// branch_map[id].
func itemBranch(st *operator.State, a operator.Attempt) string {
	if a.Change != "" {
		if be, ok := st.BranchMap[a.Change]; ok && be.Branch != "" {
			return safeBranch(be.Branch)
		}
	}
	if a.Branch != "" {
		return safeBranch(a.Branch)
	}
	if be, ok := st.BranchMap[a.ID]; ok && be.Branch != "" {
		return safeBranch(be.Branch)
	}
	return ""
}

func itemPRURL(st *operator.State, a operator.Attempt) string {
	if a.Change != "" {
		if be, ok := st.BranchMap[a.Change]; ok && be.PRURL != "" {
			return be.PRURL
		}
	}
	if be, ok := st.BranchMap[a.ID]; ok && be.PRURL != "" {
		return be.PRURL
	}
	return ""
}

func (e *engine) worktreeForBranch(ctx context.Context, repo, branch string) (string, error) {
	if safeBranch(branch) == "" {
		return "", fmt.Errorf("invalid or empty worktree branch %q", branch)
	}
	out, err := e.run(ctx, repo, "git", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", fmt.Errorf("git worktree list failed: %w", err)
	}
	for _, wt := range gitinfo.ParseWorktrees(out, "\x00").Worktrees {
		if wt.Branch == branch {
			return wt.Path, nil
		}
	}
	return "", nil
}

func (e *engine) reuseLeftover(ctx context.Context, req *SpawnRequest, left Leftover) error {
	if left.Worktree != "" {
		path, err := e.listedWorktree(ctx, req.Repo, left.Worktree)
		if err != nil {
			return err
		}
		if path != "" {
			if err := e.checkUnoccupied(ctx, path); err != nil {
				return err
			}
			req.ExistingWorktree = path
			req.BaseRef, req.NewBranch, req.Prepare = "", "", nil
			return nil
		}
	}
	if safeBranch(left.Branch) == "" {
		return nil
	}
	held, err := e.worktreeForBranch(ctx, req.Repo, left.Branch)
	if err != nil {
		return err
	}
	if samePath(held, req.Repo) {
		return fmt.Errorf("branch %s is checked out in %s itself — switch that checkout to another branch", left.Branch, held)
	}
	if held != "" {
		return fmt.Errorf("branch %s is checked out in %s, which a retry may not enter — remove that worktree (%s)", left.Branch, held, removeWorktreeCmd(held, true))
	}
	_, err = e.git(ctx, req.Repo, "rev-parse", "--verify", "-q", "refs/heads/"+left.Branch)
	switch {
	case err == nil:
		req.CheckoutBranch = left.Branch
		req.BaseRef, req.NewBranch, req.Prepare = "", "", nil
	case !exitCode(err, 1):
		return fmt.Errorf("git ref lookup for %s failed: %w", left.Branch, err)
	}
	return nil
}

func (e *engine) listedWorktree(ctx context.Context, repo, path string) (string, error) {
	out, err := e.run(ctx, repo, "git", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", fmt.Errorf("git worktree list failed: %w", err)
	}
	want := realPath(path)
	for _, wt := range gitinfo.ParseWorktrees(out, "\x00").Worktrees {
		if realPath(wt.Path) != want || safeBranch(wt.Branch) == "" {
			continue
		}
		if info, err := os.Stat(wt.Path); err == nil && info.IsDir() {
			return wt.Path, nil
		}
	}
	return "", nil
}

func realPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

func (e *engine) checkUnoccupied(ctx context.Context, path string) error {
	cwds, err := e.paneCwds(ctx)
	if err != nil {
		return fmt.Errorf("cannot tell whether a pane is working in %s: %w", path, err)
	}
	root := realPath(path)
	for _, cwd := range cwds {
		if cwd == "" {
			continue
		}
		rel, err := filepath.Rel(root, realPath(cwd))
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("a pane is working in %s: close it, then move the issue to Ready again", path)
		}
	}
	return nil
}

func (e *engine) paneCwds(ctx context.Context) ([]string, error) {
	if e.env.HostPaneCwds != nil {
		return e.env.HostPaneCwds(ctx)
	}
	panes, err := e.env.Panes.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	cwds := make([]string, 0, len(panes))
	for _, p := range panes {
		cwds = append(cwds, p.Cwd)
	}
	return cwds, nil
}

func (e *engine) isAncestor(ctx context.Context, dir, a, b string) (bool, error) {
	_, err := e.git(ctx, dir, "merge-base", "--is-ancestor", a, b)
	if err != nil && !exitCode(err, 1) {
		return false, fmt.Errorf("git ancestry lookup failed: %w", err)
	}
	return err == nil, nil
}

func exitCode(err error, code int) bool {
	var ex *exec.ExitError
	return errors.As(err, &ex) && ex.ExitCode() == code
}

func (e *engine) checkedBranch(id, branch, role string) (string, bool) {
	if safeBranch(branch) == "" {
		e.escalate(id, fmt.Sprintf("invalid or empty %s branch %q", role, branch))
		return "", false
	}
	return branch, true
}

func (e *engine) validateSpawnBranches(st *operator.State, a operator.Attempt) bool {
	if a.Branch != "" {
		if _, ok := e.checkedBranch(a.ID, a.Branch, "item"); !ok {
			return false
		}
	}
	for _, key := range []string{a.ID, a.Change} {
		if entry, ok := st.BranchMap[key]; key != "" && ok {
			if _, ok := e.checkedBranch(a.ID, entry.Branch, "branch_map"); !ok {
				return false
			}
		}
	}
	for _, ref := range a.NeedsCodeFrom {
		if _, ok := e.checkedBranch(a.ID, ref, "needs_code_from"); !ok {
			return false
		}
	}
	return true
}

func (e *engine) filterUnmergedRefs(ctx context.Context, repo, base string, refs []string) ([]string, error) {
	if _, err := e.git(ctx, repo, "fetch", "origin"); err != nil {
		return nil, fmt.Errorf("git fetch origin failed: %s", stderrOf(err))
	}
	surviving := make([]string, 0, len(refs))
	for _, ref := range refs {
		if safeBranch(ref) == "" {
			return nil, fmt.Errorf("invalid needs_code_from branch %q", ref)
		}
		ancestor, err := e.isAncestor(ctx, repo, "origin/"+ref, "origin/"+base)
		if err != nil {
			return nil, fmt.Errorf("checking needs_code_from %s against origin/%s: %w", ref, base, err)
		}
		if !ancestor {
			surviving = append(surviving, ref)
		}
	}
	return surviving, nil
}
