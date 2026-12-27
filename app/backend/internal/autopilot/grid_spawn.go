package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"hexokit/internal/gridstore"
)

// GridSpawner implements Spawner targeting a Grid workspace via gridstore.Service.
// Attempt.Group maps to Tab.Tags=[Group] and Tab.OriginGroup=Group with zero
// dummy tmux session created, while Attempt.Group in operator/state.yaml and
// PlanDone completion tracking remain untouched.
type GridSpawner struct {
	Service   *gridstore.Service
	Workspace string // Grid ws_id or slug
	Run       Runner
	Argv      []string // optional command argv (defaults to interactive shell)
	PlanIssue string
}

// Spawn creates or reuses a worktree, runs Prepare, spawns a Grid terminal tab
// stamped with Attempt.Group, and runs Opened with rollback on persistence failure.
func (s GridSpawner) Spawn(ctx context.Context, req SpawnRequest) (SpawnResult, error) {
	if s.Service == nil {
		return SpawnResult{}, errors.New("autopilot: GridSpawner requires non-nil Service")
	}

	worktreePath := req.ExistingWorktree
	branch := ""
	if worktreePath == "" {
		if s.Run == nil {
			return SpawnResult{}, errors.New("autopilot: GridSpawner requires Runner for wt create")
		}
		argv := []string{"wt", "create"}
		if req.WorktreeName != "" {
			argv = append(argv, "--name", req.WorktreeName)
		}
		switch {
		case req.CheckoutBranch != "":
			argv = append(argv, "--checkout", req.CheckoutBranch)
		case req.BaseRef != "":
			argv = append(argv, "--base", req.BaseRef)
		}
		argv = append(argv, "--json", "--non-interactive", "--open", "skip")
		if req.NewBranch != "" && req.CheckoutBranch == "" {
			argv = append(argv, req.NewBranch)
		}
		out, err := s.Run.Run(ctx, req.Repo, argv...)
		if err != nil {
			return SpawnResult{}, fmt.Errorf("wt create: %w", err)
		}
		var receipt struct {
			Path   string `json:"path"`
			Branch string `json:"branch"`
		}
		if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt.Path == "" {
			return SpawnResult{}, fmt.Errorf("parse wt create receipt: %w (out=%q)", err, out)
		}
		worktreePath = receipt.Path
		branch = safeBranch(receipt.Branch)
		if req.Prepare != nil {
			if err := req.Prepare(ctx, worktreePath); err != nil {
				return SpawnResult{}, fmt.Errorf("prepare worktree: %w", err)
			}
		}
	} else {
		for _, b := range []string{req.NewBranch, req.CheckoutBranch} {
			if b != "" {
				branch = b
				break
			}
		}
		if branch == "" && s.Run != nil {
			if out, err := s.Run.Run(ctx, worktreePath, "git", "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
				branch = safeBranch(strings.TrimSpace(out))
			}
		}
	}

	if branch == "" {
		return SpawnResult{}, fmt.Errorf("could not determine branch for worktree %s", worktreePath)
	}

	tabRes, err := s.Service.SpawnOperatorTab(ctx, gridstore.OperatorTabSpec{
		Workspace: s.Workspace,
		Group:     req.Session,
		Title:     req.WorktreeName,
		Cwd:       worktreePath,
		Argv:      s.Argv,
		PlanIssue: s.PlanIssue,
		Note:      req.Note,
	})
	if err != nil {
		return SpawnResult{}, err
	}

	spawnRes := SpawnResult{
		PaneID:       tabRes.SurfaceID,
		Session:      req.Session,
		WindowID:     tabRes.TabID,
		WorktreePath: worktreePath,
		Branch:       branch,
	}

	if req.Opened != nil {
		closeTab := func() error {
			wsDoc, rerr := s.Service.Store().ReadWorkspace(tabRes.WorkspaceID)
			if rerr != nil {
				return rerr
			}
			_, _, cerr := s.Service.CloseTab(ctx, tabRes.WorkspaceID, tabRes.TabID, gridstore.CloseReq{
				ExpectedRev: wsDoc.Rev,
				Mode:        string(gridstore.CloseTerminate),
			})
			return cerr
		}
		if err := persistOpened(req, spawnRes, closeTab); err != nil {
			return SpawnResult{}, err
		}
	}
	return spawnRes, nil
}
