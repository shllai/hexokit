package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"hexokit/internal/linear"

	"github.com/spf13/cobra"
)

type planProposeResult struct {
	Issue       linear.Issue `json:"issue"`
	Parent      string       `json:"parent,omitempty"`
	Blocks      []string     `json:"blocks"`
	BlockedBy   []string     `json:"blocked_by"`
	RelationIDs []string     `json:"relation_ids"`
}

func newPlanProposeCmd() *cobra.Command {
	var title, kind, repo, parentKey, desc, serverFlag, workspaceFlag, accountFlag string
	var blocksRaw, blockedByRaw []string
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "propose [<project-id-or-url>]",
		Short: "Propose a new issue (strictly in Backlog) with optional parent and block edges",
		Long: `Propose a new issue or multi-PR sub-issue into a Linear Project.
Proposed issues are ALWAYS created in Backlog (never self-authorized to Ready)
so a human or Plan Machine promotes them intentionally.`,
		Args: usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			res, err := runPlanProposeWithAccount(cmd, args, title, kind, repo, parentKey, desc, serverFlag, workspaceFlag, accountFlag, blocksRaw, blockedByRaw)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if asJSON {
				return sink.Envelope(res, nil)
			}
			renderPlanPropose(sink, res)
			return nil
		},
	}
	cmd.Flags().StringVar(&title, "title", "", "Issue title (required)")
	cmd.Flags().StringVar(&kind, "kind", "", "Plan kind label (build|research|prototype|decision|gate)")
	cmd.Flags().StringVar(&repo, "repo", "", "Target hop repo label (e.g. hexokit)")
	cmd.Flags().StringVar(&parentKey, "parent", "", "Optional parent issue key (for multi-PR sub-issues)")
	cmd.Flags().StringVar(&desc, "desc", "", "Issue Markdown description (or '-' for stdin)")
	cmd.Flags().StringSliceVar(&blocksRaw, "blocks", nil, "Issue key(s) this proposed issue blocks (repeatable)")
	cmd.Flags().StringSliceVar(&blockedByRaw, "blocked-by", nil, "Issue key(s) blocking this proposed issue (repeatable)")
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server or Grid workspace for default bound plan")
	cmd.Flags().StringVar(&workspaceFlag, "workspace", "", "Target Grid workspace (slug or ws_id)")
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

func runPlanProposeWithAccount(
	cmd *cobra.Command,
	args []string,
	title, kind, repo, parentKey, desc, serverFlag, workspaceFlag, accountFlag string,
	blocksRaw, blockedByRaw []string,
) (planProposeResult, error) {
	if strings.TrimSpace(title) == "" {
		return planProposeResult{}, usageError(errors.New("--title is required"))
	}
	normKind := strings.ToLower(strings.TrimSpace(kind))
	if normKind != "" && linear.ActorForKind(normKind) == "" {
		return planProposeResult{}, usageError(fmt.Errorf("invalid --kind %q (valid: build, research, prototype, decision, gate)", kind))
	}
	normParent := ""
	if strings.TrimSpace(parentKey) != "" {
		k, err := planIssueKey(parentKey)
		if err != nil {
			return planProposeResult{}, err
		}
		normParent = k
	}
	blocks, err := normalizeEdgeKeys(blocksRaw)
	if err != nil {
		return planProposeResult{}, err
	}
	blockedBy, err := normalizeEdgeKeys(blockedByRaw)
	if err != nil {
		return planProposeResult{}, err
	}
	for _, k := range blocks {
		if slices.Contains(blockedBy, k) {
			return planProposeResult{}, usageError(fmt.Errorf("contradictory edges: %s cannot be in both --blocks and --blocked-by", k))
		}
	}

	descText, err := readTextOrStdin(cmd, desc)
	if err != nil {
		return planProposeResult{}, err
	}

	argRef := ""
	if len(args) == 1 {
		argRef = args[0]
	}
	ctx := cmd.Context()
	slug, _, _, err := resolvePlanTarget(ctx, argRef, serverFlag, workspaceFlag)
	if err != nil {
		return planProposeResult{}, err
	}
	_, ref, client, err := planClientForProject(ctx, accountFlag, slug)
	if err != nil {
		return planProposeResult{}, err
	}
	proj, err := client.GetProject(ctx, ref.SlugID)
	if err != nil {
		return planProposeResult{}, err
	}
	if len(proj.Teams) == 0 {
		return planProposeResult{}, fmt.Errorf("project %s has no associated team", proj.SlugID)
	}
	teamID := proj.Teams[0].ID
	schema, err := client.GetTeamSchema(ctx, teamID)
	if err != nil {
		return planProposeResult{}, err
	}

	// Strictly Backlog — never allow self-authorization into Ready.
	backlogID, ok := schema.FindStateID(linear.StateBacklog)
	if !ok {
		return planProposeResult{}, fmt.Errorf("workflow state %q not found on team %s", linear.StateBacklog, schema.TeamKey)
	}
	in := linear.CreateIssueInput{
		TeamID:      teamID,
		ProjectID:   proj.ID,
		Title:       strings.TrimSpace(title),
		Description: descText,
		StateID:     backlogID,
	}
	if normKind != "" {
		if lID, ok := schema.FindGroupedLabelID("kind", normKind); ok {
			in.LabelIDs = append(in.LabelIDs, lID)
		} else {
			return planProposeResult{}, fmt.Errorf("label kind:%s not found on team %s (run `xk plan init`)", normKind, schema.TeamKey)
		}
	}
	if strings.TrimSpace(repo) != "" {
		if lID, ok := schema.FindGroupedLabelID("repo", strings.TrimSpace(repo)); ok {
			in.LabelIDs = append(in.LabelIDs, lID)
		} else {
			return planProposeResult{}, fmt.Errorf("label repo:%s not found on team %s", strings.TrimSpace(repo), schema.TeamKey)
		}
	}

	// Pre-resolve parent and all edge targets before creating the issue so an
	// invalid key never leaves an orphan issue behind.
	resolved := map[string]linear.Issue{}
	resolveIssue := func(key, role string) (linear.Issue, error) {
		if iss, cached := resolved[key]; cached {
			return iss, nil
		}
		iss, err := client.GetIssue(ctx, key)
		if err != nil {
			return linear.Issue{}, fmt.Errorf("resolve %s %s: %w", role, key, err)
		}
		resolved[key] = iss
		return iss, nil
	}
	if normParent != "" {
		parent, err := resolveIssue(normParent, "parent")
		if err != nil {
			return planProposeResult{}, err
		}
		in.ParentID = parent.ID
	}
	for _, k := range blocks {
		if _, err := resolveIssue(k, "--blocks"); err != nil {
			return planProposeResult{}, err
		}
	}
	for _, k := range blockedBy {
		if _, err := resolveIssue(k, "--blocked-by"); err != nil {
			return planProposeResult{}, err
		}
	}

	created, err := client.CreateIssue(ctx, in)
	if err != nil {
		return planProposeResult{}, err
	}

	relationIDs := []string{}
	for _, k := range blocks {
		relID, err := client.CreateBlockRelation(ctx, created.ID, resolved[k].ID)
		if err != nil {
			return planProposeResult{}, fmt.Errorf("wire %s blocks %s: %w", created.Identifier, k, err)
		}
		relationIDs = append(relationIDs, relID)
	}
	for _, k := range blockedBy {
		relID, err := client.CreateBlockRelation(ctx, resolved[k].ID, created.ID)
		if err != nil {
			return planProposeResult{}, fmt.Errorf("wire %s blocks %s: %w", k, created.Identifier, err)
		}
		relationIDs = append(relationIDs, relID)
	}

	return planProposeResult{
		Issue:       created,
		Parent:      normParent,
		Blocks:      blocks,
		BlockedBy:   blockedBy,
		RelationIDs: relationIDs,
	}, nil
}

func normalizeEdgeKeys(raw []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, item := range raw {
		if strings.TrimSpace(item) == "" {
			continue
		}
		k, err := planIssueKey(item)
		if err != nil {
			return nil, err
		}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out, nil
}

func renderPlanPropose(sink outputSink, res planProposeResult) {
	sink.Dataf("proposed %s [%s] — %s (%s)\n", res.Issue.Identifier, res.Issue.StateName, res.Issue.Title, res.Issue.URL)
	if res.Parent != "" {
		sink.Dataf("  parent: %s\n", res.Parent)
	}
	if len(res.BlockedBy) > 0 {
		sink.Dataf("  blocked by: %s\n", strings.Join(res.BlockedBy, ", "))
	}
	if len(res.Blocks) > 0 {
		sink.Dataf("  blocks: %s\n", strings.Join(res.Blocks, ", "))
	}
}
