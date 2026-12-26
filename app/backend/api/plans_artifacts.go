package api

// plans_artifacts.go — GET /api/plans/{id}/artifacts/*: serves repo-relative
// HTML and doc artifacts referenced by upstream ## Result comments from the
// plan's resolved repository root (bound workspace or hop registry), enforcing
// symlink-resolved containment via servePresentFile (Constitution I).

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"

	"hexokit/internal/planmachine"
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

// handlePlanArtifact serves GET /api/plans/{id}/artifacts/*.
func (s *Server) handlePlanArtifact(w http.ResponseWriter, r *http.Request) {
	slug, ok := planIDParam(w, r)
	if !ok {
		return
	}
	repoParam := r.URL.Query().Get("repo")
	if msg := validatePlanArtifactRepo(repoParam); msg != "" {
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
	_, g, err := s.loadPlan(ctx, slug)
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

	servePresentFile(w, r, root, rel)
}
