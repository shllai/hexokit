package riff

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"hexokit/internal/gridstore"
	"hexokit/internal/hexomux"
	"hexokit/internal/shellq"
)

// GridOptions configures a Grid-backed `xk riff` multi-terminal split-tab spawn.
type GridOptions struct {
	Store            *gridstore.Store
	Mux              *gridstore.MuxManager
	Workspace        string // ws_id or slug (empty -> first host workspace)
	Group            string // --session/--group -> Tab.Tags + Tab.OriginGroup
	RepoRoot         string
	ExistingWorktree string
	WorktreeName     string
	WorktreeBase     string
	WorktreeBranch   string
	CheckoutBranch   string
	TabTitle         string
	AgentPreset      string
	Approval         ApprovalMode
	EffectiveSpec    EffectiveSpec
	CommandArgv      [][]string // optional per-pane argv overrides (tests / direct callers)
	WtCreateFn       func(ctx context.Context, opts GridOptions) (worktreePath, branch string, err error)
	ResolveArgvFn    func(ctx context.Context, pane PaneSpec, preset string, worktree string) ([]string, error)
}

// GridResult reports the created Grid workspace/tab/surfaces/terminals.
type GridResult struct {
	WorkspaceID   string   `json:"workspace_id"`
	WorkspaceSlug string   `json:"workspace_slug"`
	MuxID         string   `json:"mux_id"`
	TabID         string   `json:"tab_id"`
	WorktreePath  string   `json:"worktree"`
	Branch        string   `json:"branch"`
	SurfaceIDs    []string `json:"surfaces"`
	TerminalIDs   []uint64 `json:"terminals"`
}

// SpawnGrid creates a worktree via wt create (Constitution §III), lazily starts
// the workspace hexomuxd, spawns N terminals via TERMINAL_CREATE, and commits
// ONE Grid Tab with a SplitNode matching autoLayout(N) and one Stack per terminal.
func SpawnGrid(ctx context.Context, opts GridOptions) (GridResult, error) {
	store := opts.Store
	if store == nil {
		var err error
		store, err = gridstore.OpenDefaultStore()
		if err != nil {
			return GridResult{}, err
		}
	}
	muxMgr := opts.Mux
	if muxMgr == nil {
		muxMgr = gridstore.NewDefaultMuxManager()
	}

	wsTarget := strings.TrimSpace(opts.Workspace)
	if wsTarget == "" {
		host, err := store.ReadHost()
		if err != nil {
			return GridResult{}, err
		}
		if len(host.WorkspaceOrder) == 0 {
			return GridResult{}, fmt.Errorf("xk riff: no Grid workspace found (create one or pass --workspace)")
		}
		wsTarget = host.WorkspaceOrder[0]
	}
	wsID, err := store.ResolveWorkspaceID(wsTarget)
	if err != nil {
		return GridResult{}, fmt.Errorf("xk riff: resolve workspace %q: %w", wsTarget, err)
	}
	wsDoc, err := store.ReadWorkspace(wsID)
	if err != nil {
		return GridResult{}, err
	}

	panes := opts.EffectiveSpec.Panes
	if len(panes) == 0 {
		panes = []PaneSpec{{Kind: PaneKindCmd}}
	}

	worktreePath := opts.ExistingWorktree
	branch := ""
	if worktreePath != "" {
		branch = readGitBranch(ctx, worktreePath)
	} else {
		wtFn := opts.WtCreateFn
		if wtFn == nil {
			wtFn = defaultGridWtCreate
		}
		worktreePath, branch, err = wtFn(ctx, opts)
		if err != nil {
			return GridResult{}, err
		}
	}

	effectivePreset, _ := gridstore.ResolveGridPreset(opts.AgentPreset, wsDoc.AgentPreset, "", wsDoc.Slug)

	argvs := make([][]string, len(panes))
	for i, p := range panes {
		if i < len(opts.CommandArgv) && len(opts.CommandArgv[i]) > 0 {
			argvs[i] = append([]string(nil), opts.CommandArgv[i]...)
			continue
		}
		if opts.ResolveArgvFn != nil {
			argv, rerr := opts.ResolveArgvFn(ctx, p, effectivePreset, worktreePath)
			if rerr != nil {
				return GridResult{}, rerr
			}
			argvs[i] = argv
			continue
		}
		argv, rerr := defaultGridPaneArgv(ctx, p, effectivePreset, opts.Approval, worktreePath)
		if rerr != nil {
			return GridResult{}, rerr
		}
		argvs[i] = argv
	}

	client, err := muxMgr.EnsureRunning(ctx, wsDoc.MuxID, wsDoc.Ephemeral)
	if err != nil {
		return GridResult{}, err
	}
	defer client.Close()

	var created []hexomux.TerminalInfo
	cleanupTerminals := func() {
		for _, info := range created {
			_ = client.CloseTerminal(context.Background(), info.Ref, true)
		}
	}

	cwdPtr := &worktreePath
	for _, argv := range argvs {
		info, cerr := client.CreateTerminal(ctx, hexomux.TerminalCreateMsg{
			Cols: 120,
			Rows: 36,
			Argv: argv,
			Cwd:  cwdPtr,
		})
		if cerr != nil {
			cleanupTerminals()
			return GridResult{}, cerr
		}
		created = append(created, info)
	}

	tabID := gridstore.NewTabID()
	tabTitle := strings.TrimSpace(opts.TabTitle)
	if tabTitle == "" {
		tabTitle = filepath.Base(worktreePath)
	}
	if tabTitle == "" {
		tabTitle = "riff"
	}

	var tags []string
	group := strings.TrimSpace(opts.Group)
	if group != "" {
		if err := gridstore.ValidateTag(group); err != nil {
			cleanupTerminals()
			return GridResult{}, err
		}
		tags = []string{group}
	}

	resources := make([]gridstore.Resource, len(created))
	surfaces := make([]gridstore.Surface, len(created))
	stacks := make([]*gridstore.LayoutNode, len(created))
	sfcIDs := make([]string, len(created))
	termIDs := make([]uint64, len(created))

	for i, info := range created {
		resID := gridstore.NewResourceID()
		sfcID := gridstore.NewSurfaceID()
		stkID := gridstore.NewStackID()
		resources[i] = gridstore.Resource{
			ID:   resID,
			Kind: gridstore.SurfaceTerminal,
			Terminal: &gridstore.TerminalResource{
				MuxID:           wsDoc.MuxID,
				TerminalID:      info.Ref.TerminalID,
				LastIncarnation: info.Ref.Incarnation,
				Spawn: &gridstore.TerminalSpawnSpec{
					Cwd:  worktreePath,
					Argv: append([]string(nil), argvs[i]...),
					Cols: info.Cols,
					Rows: info.Rows,
				},
			},
		}
		surfaces[i] = gridstore.Surface{
			ID:         sfcID,
			Kind:       gridstore.SurfaceTerminal,
			ResourceID: resID,
		}
		stacks[i] = &gridstore.LayoutNode{
			Type:            gridstore.LayoutStack,
			ID:              stkID,
			ActiveSurfaceID: sfcID,
			SurfaceIDs:      []string{sfcID},
		}
		sfcIDs[i] = sfcID
		termIDs[i] = info.Ref.TerminalID
		_ = client.SetLabels(ctx, hexomux.TerminalSetLabelsMsg{
			TerminalID: info.Ref.TerminalID,
			Set: map[string]string{
				"workspace": wsDoc.ID,
				"resource":  resID,
			},
		})
	}

	layoutName := opts.EffectiveSpec.Layout
	if layoutName == "" {
		layoutName = autoLayout(len(stacks))
	}
	rootLayout := buildGridLayoutForStacks(layoutName, stacks)

	tab := gridstore.Tab{
		ID:             tabID,
		Title:          tabTitle,
		Tags:           tags,
		OriginGroup:    group,
		AgentPreset:    opts.AgentPreset,
		FocusedStackID: stacks[0].ID,
		Layout:         rootLayout,
	}

	_, _, _, err = store.MutateWorkspace(wsID, wsDoc.Rev, gridstore.OpSpec{}, func(d *gridstore.WorkspaceDoc) ([]byte, error) {
		for _, r := range resources {
			d.Resources[r.ID] = r
		}
		for _, s := range surfaces {
			d.Surfaces[s.ID] = s
		}
		d.Tabs[tab.ID] = tab
		d.TabOrder = append(d.TabOrder, tab.ID)
		return nil, nil
	})
	if err != nil {
		cleanupTerminals()
		return GridResult{}, err
	}

	return GridResult{
		WorkspaceID:   wsDoc.ID,
		WorkspaceSlug: wsDoc.Slug,
		MuxID:         wsDoc.MuxID,
		TabID:         tabID,
		WorktreePath:  worktreePath,
		Branch:        branch,
		SurfaceIDs:    sfcIDs,
		TerminalIDs:   termIDs,
	}, nil
}

func buildGridLayoutForStacks(layoutName string, stacks []*gridstore.LayoutNode) *gridstore.LayoutNode {
	if len(stacks) == 0 {
		return nil
	}
	if len(stacks) == 1 {
		return stacks[0]
	}

	equalWeights := func(n int) []float64 {
		raw := make([]float64, n)
		for i := range raw {
			raw[i] = 1.0
		}
		norm, _ := gridstore.NormalizeWeights(raw)
		return norm
	}

	switch layoutName {
	case "even-vertical":
		return &gridstore.LayoutNode{
			Type:     gridstore.LayoutSplit,
			Dir:      gridstore.SplitVertical,
			Weights:  equalWeights(len(stacks)),
			Children: stacks,
		}
	case "even-horizontal":
		return &gridstore.LayoutNode{
			Type:     gridstore.LayoutSplit,
			Dir:      gridstore.SplitHorizontal,
			Weights:  equalWeights(len(stacks)),
			Children: stacks,
		}
	case "main-horizontal":
		if len(stacks) == 2 {
			return &gridstore.LayoutNode{
				Type:     gridstore.LayoutSplit,
				Dir:      gridstore.SplitVertical,
				Weights:  []float64{0.6, 0.4},
				Children: stacks,
			}
		}
		bottom := &gridstore.LayoutNode{
			Type:     gridstore.LayoutSplit,
			Dir:      gridstore.SplitHorizontal,
			Weights:  equalWeights(len(stacks) - 1),
			Children: stacks[1:],
		}
		return &gridstore.LayoutNode{
			Type:     gridstore.LayoutSplit,
			Dir:      gridstore.SplitVertical,
			Weights:  []float64{0.6, 0.4},
			Children: []*gridstore.LayoutNode{stacks[0], bottom},
		}
	case "main-vertical":
		if len(stacks) == 2 {
			return &gridstore.LayoutNode{
				Type:     gridstore.LayoutSplit,
				Dir:      gridstore.SplitHorizontal,
				Weights:  []float64{0.6, 0.4},
				Children: stacks,
			}
		}
		right := &gridstore.LayoutNode{
			Type:     gridstore.LayoutSplit,
			Dir:      gridstore.SplitVertical,
			Weights:  equalWeights(len(stacks) - 1),
			Children: stacks[1:],
		}
		return &gridstore.LayoutNode{
			Type:     gridstore.LayoutSplit,
			Dir:      gridstore.SplitHorizontal,
			Weights:  []float64{0.6, 0.4},
			Children: []*gridstore.LayoutNode{stacks[0], right},
		}
	default: // "tiled"
		if len(stacks) == 2 {
			return &gridstore.LayoutNode{
				Type:     gridstore.LayoutSplit,
				Dir:      gridstore.SplitHorizontal,
				Weights:  []float64{0.5, 0.5},
				Children: stacks,
			}
		}
		cols := int(math.Ceil(math.Sqrt(float64(len(stacks)))))
		var rows []*gridstore.LayoutNode
		for i := 0; i < len(stacks); i += cols {
			end := i + cols
			if end > len(stacks) {
				end = len(stacks)
			}
			chunk := stacks[i:end]
			if len(chunk) == 1 {
				rows = append(rows, chunk[0])
			} else {
				rows = append(rows, &gridstore.LayoutNode{
					Type:     gridstore.LayoutSplit,
					Dir:      gridstore.SplitHorizontal,
					Weights:  equalWeights(len(chunk)),
					Children: chunk,
				})
			}
		}
		if len(rows) == 1 {
			return rows[0]
		}
		return &gridstore.LayoutNode{
			Type:     gridstore.LayoutSplit,
			Dir:      gridstore.SplitVertical,
			Weights:  equalWeights(len(rows)),
			Children: rows,
		}
	}
}

func defaultGridWtCreate(ctx context.Context, opts GridOptions) (string, string, error) {
	spec := opts.EffectiveSpec
	spec.Where = whereWorktree
	spec.WorktreeName = opts.WorktreeName
	spec.WorktreeBase = opts.WorktreeBase
	spec.WorktreeBranch = opts.WorktreeBranch
	spec.CheckoutBranch = opts.CheckoutBranch
	args := buildWtCreateArgs(spec, spec.Passthrough)

	wctx, cancel := context.WithTimeout(ctx, WtTimeout)
	defer cancel()
	cmd := exec.CommandContext(wctx, "wt", args...)
	cmd.Dir = opts.RepoRoot
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", "", fmt.Errorf("wt create: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	var receipt struct {
		Path   string `json:"path"`
		Branch string `json:"branch"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &receipt); err != nil || receipt.Path == "" {
		return "", "", fmt.Errorf("parse wt create output: %w (%s)", err, stdout.String())
	}
	return receipt.Path, receipt.Branch, nil
}

func defaultGridPaneArgv(ctx context.Context, pane PaneSpec, preset string, approval ApprovalMode, worktree string) ([]string, error) {
	if pane.Kind == PaneKindCmd {
		if strings.TrimSpace(pane.Value) == "" {
			sh := os.Getenv("SHELL")
			if sh == "" {
				sh = "/bin/sh"
			}
			return []string{sh}, nil
		}
		return []string{"/bin/sh", "-c", pane.Value}, nil
	}
	agent, err := ResolveAgentWithApproval(ctx, worktree, DefaultRole, preset, approval)
	if err != nil {
		return nil, err
	}
	cmdLine := agent.Launcher
	if pane.Value != "" {
		rendered := RenderSkillRef(agent.SkillPrefix, pane.Value)
		if agent.StartPrompt != "" {
			cmdLine = fmt.Sprintf("%s %s %s", agent.Launcher, agent.StartPrompt, shellq.Quote(rendered))
		} else {
			cmdLine = fmt.Sprintf("%s %s", agent.Launcher, shellq.Quote(rendered))
		}
	}
	return []string{"/bin/sh", "-c", cmdLine}, nil
}

func readGitBranch(ctx context.Context, dir string) string {
	gctx, cancel := context.WithTimeout(ctx, TmuxTimeout)
	defer cancel()
	out, err := exec.CommandContext(gctx, "git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return ""
	}
	b := strings.TrimSpace(string(out))
	if errors.Is(err, context.DeadlineExceeded) || b == "HEAD" {
		return ""
	}
	return b
}
