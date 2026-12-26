package planmachine

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"hexokit/internal/hop"
)

// RepoSources are the two places a plan issue's repo can be resolved from.
type RepoSources struct {
	// ListRepos reads the hop registry.
	ListRepos func(ctx context.Context) (hop.ListResult, error)
	// OperatorRoot reads the workspace's @rk_srv_operator_root.
	OperatorRoot func(ctx context.Context, server string) (string, error)
}

// ResolveRepoRoot maps a Linear `repo:<name>` label (or project default_repo)
// through `internal/hop` (Constitution III — zero duplicate repo path config),
// falling back to the workspace's `@rk_srv_operator_root`.
func ResolveRepoRoot(ctx context.Context, src RepoSources, server, repoLabel, defaultRepo string) (string, error) {
	want := strings.TrimSpace(repoLabel)
	if want == "" {
		want = strings.TrimSpace(defaultRepo)
	}
	if want != "" {
		if filepath.IsAbs(want) {
			return want, nil
		}
		if res, err := src.ListRepos(ctx); err == nil && res.Status == hop.StatusReady {
			for _, r := range res.Repos {
				if strings.EqualFold(r.Name, want) && r.Path != "" {
					return r.Path, nil
				}
			}
		}
	}
	if root, err := src.OperatorRoot(ctx, server); err == nil && strings.TrimSpace(root) != "" {
		return strings.TrimSpace(root), nil
	}
	if want != "" {
		return "", fmt.Errorf("repo %q not found in hop registry and workspace %q has no @rk_srv_operator_root", want, server)
	}
	return "", fmt.Errorf("no repo label on issue and workspace %q has no @rk_srv_operator_root", server)
}
