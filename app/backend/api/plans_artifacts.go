package api

// plans_artifacts.go — GET /api/plans/{id}/artifacts/*: serves repo-relative
// HTML and doc artifacts referenced by upstream ## Result comments from:
//  1. the source issue's verified live git worktree (when ?source=<KEY> is set),
//  2. the resolved base repository checkout on disk, or
//  3. git object fallback (origin/<default-branch>, source branch, HEAD, with a
//     bounded miss-only fetch),
// enforcing symlink-resolved containment and argument-slice exec.CommandContext
// subprocess execution (Constitution I) while preserving servePresentFile's
// viewer-shell and ?raw=1 contract.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"hexokit/internal/gitinfo"
	"hexokit/internal/operator"
	"hexokit/internal/planmachine"
	"hexokit/internal/validate"
)

const (
	// planArtifactGitTimeout bounds each local git query and miss-only fetch
	// inside handlePlanArtifact (Constitution § Process Execution).
	planArtifactGitTimeout = 5 * time.Second

	// planArtifactFetchCooldown throttles miss-only git fetches per repo root
	// so repeated 404s never hammer origin.
	planArtifactFetchCooldown = 30 * time.Second

	// maxGitArtifactBytes caps git-fallback blob reads to protect daemon memory.
	maxGitArtifactBytes = 32 << 20
)

func validatePlanArtifactRepo(repo string) string {
	if repo == "" {
		return ""
	}
	if repo == "." || strings.Contains(repo, "..") || strings.ContainsAny(repo, `/\`) {
		return "invalid repo parameter"
	}
	for _, r := range repo {
		if r < 0x20 || r == 0x7f {
			return "invalid repo parameter"
		}
	}
	return ""
}

func validatePlanArtifactSource(source string) string {
	if source == "" {
		return ""
	}
	if validate.ValidateIssueKey(source) != "" {
		return "invalid source parameter"
	}
	return ""
}

// cleanGitArtifactPath validates and normalizes a URL wildcard path into a
// safe repo-relative slash path before any git subprocess sees it.
func cleanGitArtifactPath(rel string) (string, bool) {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, `\`) {
		return "", false
	}
	for _, r := range rel {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return "", false
		}
	}
	cleaned := path.Clean(rel)
	if cleaned == "" || cleaned == "." || cleaned == ".." ||
		strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "../") ||
		strings.HasPrefix(cleaned, "-") || strings.HasPrefix(cleaned, ":") {
		return "", false
	}
	return cleaned, true
}

func planWorktreeName(sourceKey string) string {
	return operator.WorktreeNameFor(operator.Attempt{
		ID:       operator.AttemptID("ws", sourceKey),
		IssueKey: sourceKey,
	})
}

func (s *Server) planOperatorAttempts() ([]operator.Attempt, error) {
	if s.plans.operatorAttempts != nil {
		return s.plans.operatorAttempts()
	}
	statePath, err := operator.HostStatePath()
	if err != nil {
		return nil, err
	}
	st, err := operator.Load(statePath)
	if err != nil {
		return nil, err
	}
	return st.Attempts, nil
}

// resolveSourceWorktrees returns verified live worktree directories of root
// matching sourceKey, ordered by priority: recorded Autopilot attempt worktree
// (preferring boundServer), conventional sibling <repo>.worktrees/<wtName>,
// then any live worktree matching wtName by branch or directory name.
func (s *Server) resolveSourceWorktrees(ctx context.Context, root, boundServer, sourceKey string) []string {
	wtList := gitinfo.ListWorktrees(ctx, root)
	if len(wtList.Worktrees) == 0 {
		return nil
	}

	resolvedRoot, _ := filepath.EvalSymlinks(root)
	validSet := make(map[string]struct{}, len(wtList.Worktrees))
	for _, wt := range wtList.Worktrees {
		if resolved, err := filepath.EvalSymlinks(wt.Path); err == nil {
			validSet[resolved] = struct{}{}
		}
	}
	if len(validSet) == 0 {
		return nil
	}

	seen := make(map[string]struct{})
	var out []string
	addCandidate := func(p string) {
		if p == "" || !filepath.IsAbs(p) {
			return
		}
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil || resolved == resolvedRoot {
			return
		}
		if _, ok := validSet[resolved]; !ok {
			return
		}
		if _, dup := seen[resolved]; dup {
			return
		}
		seen[resolved] = struct{}{}
		out = append(out, resolved)
	}

	wtName := planWorktreeName(sourceKey)

	if attempts, err := s.planOperatorAttempts(); err == nil {
		if boundServer != "" {
			for _, a := range attempts {
				if strings.EqualFold(a.IssueKey, sourceKey) && a.Workspace == boundServer {
					addCandidate(a.Worktree)
				}
			}
		}
		for _, a := range attempts {
			if strings.EqualFold(a.IssueKey, sourceKey) {
				addCandidate(a.Worktree)
			}
		}
	}

	addCandidate(filepath.Join(filepath.Dir(root), filepath.Base(root)+".worktrees", wtName))
	if resolvedRoot != "" && resolvedRoot != root {
		addCandidate(filepath.Join(filepath.Dir(resolvedRoot), filepath.Base(resolvedRoot)+".worktrees", wtName))
	}

	for _, wt := range wtList.Worktrees {
		if wt.Branch == wtName || filepath.Base(wt.Path) == wtName {
			addCandidate(wt.Path)
		}
	}

	return out
}

// handlePlanArtifact serves GET /api/plans/{id}/artifacts/*.
func (s *Server) handlePlanArtifact(w http.ResponseWriter, r *http.Request) {
	slug, ok := planIDParam(w, r)
	if !ok {
		return
	}
	explicitOrg, ok := planAccountParam(w, r)
	if !ok {
		return
	}
	repoParam := r.URL.Query().Get("repo")
	if msg := validatePlanArtifactRepo(repoParam); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	sourceParam := r.URL.Query().Get("source")
	if msg := validatePlanArtifactSource(sourceParam); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	rel := chi.URLParam(r, "*")
	if rel == "" {
		http.NotFound(w, r)
		return
	}

	ctx, cancel := planContext(r, planReadTimeout)
	defer cancel()
	_, _, g, err := s.loadPlanAccount(ctx, explicitOrg, slug)
	if err != nil {
		s.writePlanError(w, err)
		return
	}

	boundServer := ""
	if workspaces, _, berr := s.boundWorkspaces(ctx, g.Project); berr == nil && len(workspaces) > 0 {
		boundServer = workspaces[0]
	}
	root, err := planmachine.ResolveRepoRoot(ctx, planmachine.RepoSources{
		ListRepos: s.hopOps().List,
		OperatorRoot: func(ctx context.Context, srv string) (string, error) {
			if srv == "" {
				return "", errors.New("no bound workspace")
			}
			return s.planOperatorRoot(ctx, srv)
		},
	}, boundServer, repoParam, g.Project.Policy.DefaultRepo)
	if err != nil || root == "" || !filepath.IsAbs(root) {
		http.NotFound(w, r)
		return
	}

	// Tier 1: verified live source worktree.
	if sourceParam != "" {
		for _, wtDir := range s.resolveSourceWorktrees(ctx, root, boundServer, sourceParam) {
			if file, ferr := resolvePresentFile(wtDir, rel); ferr == nil {
				servePresentOpenedFile(w, r, file)
				return
			}
		}
	}

	// Tier 2: base repository checkout on disk.
	if file, ferr := resolvePresentFile(root, rel); ferr == nil {
		servePresentOpenedFile(w, r, file)
		return
	}

	// Tier 3: git-ref blob fallback (origin/<default-branch>, source branch, HEAD).
	if s.serveGitArtifact(ctx, w, r, root, rel, sourceParam) {
		return
	}

	http.NotFound(w, r)
}

func runGitArtifact(ctx context.Context, root string, args ...string) ([]byte, error) {
	gitCtx, cancel := context.WithTimeout(ctx, planArtifactGitTimeout)
	defer cancel()
	fullArgs := append([]string{"-C", root}, args...)
	return exec.CommandContext(gitCtx, "git", fullArgs...).Output()
}

func gitDefaultOriginRef(ctx context.Context, root string) (branch, fullRef string) {
	if out, err := runGitArtifact(ctx, root, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		short := strings.TrimSpace(string(out))
		if b, ok := strings.CutPrefix(short, "origin/"); ok && b != "" && b != "HEAD" {
			return b, "refs/remotes/origin/" + b
		}
	}
	for _, b := range []string{"main", "master"} {
		ref := "refs/remotes/origin/" + b
		if _, err := runGitArtifact(ctx, root, "rev-parse", "--verify", "--quiet", ref); err == nil {
			return b, ref
		}
	}
	return "", ""
}

func gitArtifactCandidateRefs(defaultRef, sourceParam string) []string {
	var refs []string
	seen := make(map[string]struct{})
	add := func(ref string) {
		if ref == "" {
			return
		}
		if _, ok := seen[ref]; ok {
			return
		}
		seen[ref] = struct{}{}
		refs = append(refs, ref)
	}
	add(defaultRef)
	if sourceParam != "" {
		wtName := planWorktreeName(sourceParam)
		add("refs/heads/" + wtName)
		add("refs/remotes/origin/" + wtName)
	}
	add("HEAD")
	return refs
}

type gitBlobStatus int

const (
	gitBlobMissing gitBlobStatus = iota
	gitBlobFound
	gitBlobRejected
)

// lookupGitBlob inspects ref for cleanRel via `git --literal-pathspecs ls-tree`
// and accepts only regular file blobs (100644/100755), rejecting symlinks
// (120000) and submodules (160000). A directory tree (040000) checks
// `<cleanRel>/index.html` once to match resolvePresentFile.
func lookupGitBlob(ctx context.Context, root, ref, cleanRel string, depth int) (oid, resolvedRel string, status gitBlobStatus) {
	gitCtx, cancel := context.WithTimeout(ctx, planArtifactGitTimeout)
	defer cancel()
	out, err := exec.CommandContext(gitCtx, "git", "--literal-pathspecs", "-C", root, "ls-tree", "-z", ref, "--", cleanRel).Output()
	if err != nil || len(out) == 0 {
		return "", "", gitBlobMissing
	}
	record, _, _ := bytes.Cut(out, []byte{0})
	meta, entryPath, found := bytes.Cut(record, []byte{'\t'})
	if !found || string(entryPath) != cleanRel {
		return "", "", gitBlobMissing
	}
	fields := strings.Fields(string(meta))
	if len(fields) != 3 {
		return "", "", gitBlobMissing
	}
	mode, objType, sha := fields[0], fields[1], fields[2]
	if !isHexOID(sha) {
		return "", "", gitBlobMissing
	}
	if objType == "tree" && mode == "040000" {
		if depth == 0 {
			return lookupGitBlob(ctx, root, ref, path.Join(cleanRel, "index.html"), depth+1)
		}
		return "", "", gitBlobRejected
	}
	if objType != "blob" || (mode != "100644" && mode != "100755") {
		return "", "", gitBlobRejected
	}
	return sha, cleanRel, gitBlobFound
}

func isHexOID(s string) bool {
	if len(s) < 40 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (s *Server) claimArtifactFetchSlot(root string) bool {
	key := root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		key = resolved
	}
	now := time.Now()
	s.plans.artifactFetchMu.Lock()
	defer s.plans.artifactFetchMu.Unlock()
	if s.plans.artifactFetchAt == nil {
		s.plans.artifactFetchAt = make(map[string]time.Time)
	}
	if last, ok := s.plans.artifactFetchAt[key]; ok && now.Sub(last) < planArtifactFetchCooldown {
		return false
	}
	s.plans.artifactFetchAt[key] = now
	return true
}

func (s *Server) tryMissOnlyFetch(ctx context.Context, root, defaultBranch string) bool {
	if _, err := runGitArtifact(ctx, root, "remote", "get-url", "origin"); err != nil {
		return false
	}
	if !s.claimArtifactFetchSlot(root) {
		return false
	}
	args := []string{"fetch", "--quiet", "--no-tags", "origin"}
	if defaultBranch != "" {
		args = append(args, defaultBranch)
	}
	_, err := runGitArtifact(ctx, root, args...)
	return err == nil
}

func (s *Server) serveGitArtifact(ctx context.Context, w http.ResponseWriter, r *http.Request, root, rel, sourceParam string) bool {
	cleanRel, ok := cleanGitArtifactPath(rel)
	if !ok {
		return false
	}
	if gitinfo.MainWorktreeRoot(ctx, root) == "" {
		return false
	}

	defaultBranch, defaultRef := gitDefaultOriginRef(ctx, root)
	for _, ref := range gitArtifactCandidateRefs(defaultRef, sourceParam) {
		oid, resolvedRel, status := lookupGitBlob(ctx, root, ref, cleanRel, 0)
		switch status {
		case gitBlobFound:
			return serveGitBlob(ctx, w, r, root, oid, resolvedRel)
		case gitBlobRejected:
			return false
		case gitBlobMissing:
			// Try the next candidate ref.
		}
	}

	if s.tryMissOnlyFetch(ctx, root, defaultBranch) {
		_, refreshedRef := gitDefaultOriginRef(ctx, root)
		for _, ref := range gitArtifactCandidateRefs(refreshedRef, sourceParam) {
			oid, resolvedRel, status := lookupGitBlob(ctx, root, ref, cleanRel, 0)
			switch status {
			case gitBlobFound:
				return serveGitBlob(ctx, w, r, root, oid, resolvedRel)
			case gitBlobRejected:
				return false
			case gitBlobMissing:
				// Try the next refreshed ref.
			}
		}
	}

	return false
}

func readGitBlob(ctx context.Context, root, oid string) ([]byte, bool) {
	sizeOut, err := runGitArtifact(ctx, root, "cat-file", "-s", oid)
	if err != nil {
		return nil, false
	}
	size, err := strconv.ParseInt(strings.TrimSpace(string(sizeOut)), 10, 64)
	if err != nil || size < 0 || size > maxGitArtifactBytes {
		return nil, false
	}

	gitCtx, cancel := context.WithTimeout(ctx, planArtifactGitTimeout)
	defer cancel()
	cmd := exec.CommandContext(gitCtx, "git", "-C", root, "cat-file", "blob", oid)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false
	}
	if err := cmd.Start(); err != nil {
		return nil, false
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, maxGitArtifactBytes+1))
	waitErr := cmd.Wait()
	if readErr != nil || waitErr != nil || int64(len(data)) > maxGitArtifactBytes {
		return nil, false
	}
	return data, true
}

func serveGitBlob(ctx context.Context, w http.ResponseWriter, r *http.Request, root, oid, resolvedRel string) bool {
	format := presentResolvedFormat(resolvedRel)
	if wantsPresentViewerShell(r, resolvedRel) {
		if shell, shellErr := presentShellForRequest(r); shellErr == nil {
			if format != "" {
				w.Header().Set(presentFormatHeader, format)
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", spaHTMLCacheControl)
			_, _ = w.Write(shell)
			return true
		}
	}
	data, ok := readGitBlob(ctx, root, oid)
	if !ok {
		return false
	}
	if format != "" {
		w.Header().Set(presentFormatHeader, format)
	}
	http.ServeContent(w, r, path.Base(resolvedRel), time.Time{}, bytes.NewReader(data))
	return true
}
