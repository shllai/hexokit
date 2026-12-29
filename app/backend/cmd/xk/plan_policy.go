package main

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"hexokit/internal/linear"

	"github.com/spf13/cobra"
)

type planPolicyCLIReceipt struct {
	ProjectSlug string               `json:"project_slug"`
	ProjectName string               `json:"project_name,omitempty"`
	Policy      linear.ProjectPolicy `json:"policy"`
	Woke        []planWoke           `json:"woke,omitempty"`
	Unreadable  []string             `json:"unreadable,omitempty"`
	Direct      bool                 `json:"direct,omitempty"`
}

func newPlanPolicyCmd() *cobra.Command {
	var flags planFlags
	var authority, mergeMode, defaultRepo, ownerHost, baseBranch string
	var reviewCap int

	cmd := &cobra.Command{
		Use:   "policy [<project-id-or-url>]",
		Short: "Inspect or update a Linear Project's ## Policy",
		Example: `  xk plan policy
  xk plan policy --authority deliver --merge-mode merge-auto --review-cap 5
  xk plan policy --merge-mode integration-branch --base-branch feat/unified-op
  xk plan policy 573761b6c268 --default-repo "" --owner-host "" --base-branch ""`,
		Args: usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			argRef := ""
			if len(args) == 1 {
				argRef = args[0]
			}
			var patch linear.PolicyPatch
			mutating := false
			if cmd.Flags().Changed("authority") {
				patch.Authority = &authority
				mutating = true
			}
			if cmd.Flags().Changed("merge-mode") {
				patch.MergeMode = &mergeMode
				mutating = true
			}
			if cmd.Flags().Changed("review-cap") {
				patch.ReviewCap = &reviewCap
				mutating = true
			}
			if cmd.Flags().Changed("default-repo") {
				patch.DefaultRepo = &defaultRepo
				mutating = true
			}
			if cmd.Flags().Changed("owner-host") {
				patch.OwnerHost = &ownerHost
				mutating = true
			}
			if cmd.Flags().Changed("base-branch") {
				patch.BaseBranch = &baseBranch
				mutating = true
			}

			if !mutating {
				rec, err := readPlanPolicyWithAccount(cmd.Context(), argRef, flags.server, flags.workspace, flags.account)
				if err != nil {
					return finishPlanResult(sink, flags.asJSON, nil, err)
				}
				if flags.asJSON {
					return sink.Envelope(rec, nil)
				}
				renderPlanPolicyRead(sink, rec)
				return nil
			}

			if err := patch.Validate(); err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, usageError(err))
			}
			rec, err := writePlanPolicyWithAccount(cmd.Context(), argRef, flags.server, flags.workspace, flags.account, patch)
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			if flags.asJSON {
				return sink.Envelope(rec, nil)
			}
			renderPlanPolicyWrite(sink, rec)
			return nil
		},
	}
	flags.register(cmd)
	cmd.Flags().StringVar(&authority, "authority", "", "Set authority preset (explore|build|deliver)")
	cmd.Flags().StringVar(&mergeMode, "merge-mode", "", "Set merge_mode preset (cherry-pick-ladder|stacked-prs|merge-auto|integration-branch|plain)")
	cmd.Flags().IntVar(&reviewCap, "review-cap", 0, "Set review_cap (maximum open unreviewed PRs; >= 0)")
	cmd.Flags().StringVar(&defaultRepo, "default-repo", "", "Set default_repo label (empty string clears it)")
	cmd.Flags().StringVar(&ownerHost, "owner-host", "", "Set owner_host for single-owner tick fencing (empty string clears it)")
	cmd.Flags().StringVar(&baseBranch, "base-branch", "", "Set base_branch target for build worktrees and PRs (empty string clears it)")
	return cmd
}

func readPlanPolicyWithAccount(ctx context.Context, argRef, serverFlag, workspaceFlag, accountFlag string) (planPolicyCLIReceipt, error) {
	slug, _, _, err := resolvePlanTarget(ctx, argRef, serverFlag, workspaceFlag)
	if err != nil {
		return planPolicyCLIReceipt{}, err
	}
	_, ref, client, err := planClientForProject(ctx, accountFlag, slug)
	if err != nil {
		return planPolicyCLIReceipt{}, err
	}
	proj, err := client.GetProject(ctx, ref.SlugID)
	if err != nil {
		return planPolicyCLIReceipt{}, err
	}
	return planPolicyCLIReceipt{
		ProjectSlug: proj.SlugID,
		ProjectName: proj.Name,
		Policy:      proj.Policy,
	}, nil
}

func writePlanPolicy(ctx context.Context, argRef, serverFlag string, patch linear.PolicyPatch) (planPolicyCLIReceipt, error) {
	return writePlanPolicyWithWorkspace(ctx, argRef, serverFlag, "", patch)
}

func writePlanPolicyWithWorkspace(ctx context.Context, argRef, serverFlag, workspaceFlag string, patch linear.PolicyPatch) (planPolicyCLIReceipt, error) {
	return writePlanPolicyWithAccount(ctx, argRef, serverFlag, workspaceFlag, "", patch)
}

func writePlanPolicyWithAccount(ctx context.Context, argRef, serverFlag, workspaceFlag, accountFlag string, patch linear.PolicyPatch) (planPolicyCLIReceipt, error) {
	slug, _, _, err := resolvePlanTarget(ctx, argRef, serverFlag, workspaceFlag)
	if err != nil {
		return planPolicyCLIReceipt{}, err
	}
	var rec planPolicyCLIReceipt
	err = postPlanDaemon(ctx, planDaemonPath("/api/plans/"+url.PathEscape(slug)+"/policy", accountFlag), patch, &rec)
	if !errors.Is(err, errNoPlanDaemon) {
		return rec, err
	}
	_, ref, client, err := planClientForProject(ctx, accountFlag, slug)
	if err != nil {
		return planPolicyCLIReceipt{}, err
	}
	proj, err := client.GetProject(ctx, ref.SlugID)
	if err != nil {
		return planPolicyCLIReceipt{}, err
	}
	updated := linear.UpdateProjectPolicy(proj.Content, patch)
	if err := client.UpdateProjectContent(ctx, proj.ID, updated); err != nil {
		return planPolicyCLIReceipt{}, err
	}
	rec = planPolicyCLIReceipt{
		ProjectSlug: proj.SlugID,
		ProjectName: proj.Name,
		Policy:      linear.ParseProjectPolicy(updated),
		Woke:        []planWoke{},
		Direct:      true,
	}
	bindings := collectWorkspaceBindings(ctx)
	refs := []string{proj.SlugID}
	if proj.ID != proj.SlugID {
		refs = append(refs, proj.ID)
	}
	reason := "plan-policy:" + proj.SlugID
	for _, ref := range refs {
		for _, ws := range bindings[ref] {
			wakeWorkspacePlanLoop(ws, reason)
			rec.Woke = append(rec.Woke, planWoke{Workspace: ws})
		}
	}
	return rec, nil
}

func renderPlanPolicyRead(sink outputSink, rec planPolicyCLIReceipt) {
	sink.Dataf("%s (%s)\n", rec.ProjectName, rec.ProjectSlug)
	sink.Dataf("  authority:    %s\n", rec.Policy.Authority)
	sink.Dataf("  merge_mode:   %s\n", rec.Policy.MergeMode)
	sink.Dataf("  review_cap:   %d\n", rec.Policy.ReviewCap)
	repo := rec.Policy.DefaultRepo
	if repo == "" {
		repo = "-"
	}
	sink.Dataf("  default_repo: %s\n", repo)
	owner := rec.Policy.OwnerHost
	if owner == "" {
		owner = "-"
	}
	sink.Dataf("  owner_host:   %s\n", owner)
	base := rec.Policy.BaseBranch
	if base == "" {
		base = "-"
	}
	sink.Dataf("  base_branch:  %s\n", base)
}

func renderPlanPolicyWrite(sink outputSink, rec planPolicyCLIReceipt) {
	noun := "workspaces"
	if len(rec.Woke) == 1 {
		noun = "workspace"
	}
	sink.Dataf("✓ %s policy updated (authority=%s · merge_mode=%s · review_cap=%d",
		rec.ProjectSlug, rec.Policy.Authority, rec.Policy.MergeMode, rec.Policy.ReviewCap)
	if rec.Policy.DefaultRepo != "" {
		sink.Dataf(" · default_repo=%s", rec.Policy.DefaultRepo)
	}
	if rec.Policy.OwnerHost != "" {
		sink.Dataf(" · owner_host=%s", rec.Policy.OwnerHost)
	}
	if rec.Policy.BaseBranch != "" {
		sink.Dataf(" · base_branch=%s", rec.Policy.BaseBranch)
	}
	sink.Dataf(") · %d %s woken\n", len(rec.Woke), noun)
	for _, w := range rec.Woke {
		if w.Loop != nil && !*w.Loop {
			sink.Notef("%s has no running loop: later waves will not start by themselves\n", w.Workspace)
		}
	}
	if len(rec.Unreadable) > 0 {
		sink.Notef("not woken, their binding is unreadable: %s\n", strings.Join(rec.Unreadable, ", "))
	}
	if rec.Direct {
		sink.Notef("written to Linear without the daemon; `xk serve` runs what this releases\n")
	}
}
