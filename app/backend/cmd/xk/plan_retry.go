package main

import (
	"errors"
	"fmt"
	"strings"

	"hexokit/internal/linear"

	"github.com/spf13/cobra"
)

type planRetryReceipt struct {
	planReceipt
	HintCommentID string `json:"hint_comment_id,omitempty"`
}

func newPlanRetryCmd() *cobra.Command {
	var flags planFlags
	var hint, project string

	cmd := &cobra.Command{
		Use:   "retry <issue-key>",
		Short: "Retry an escalated, drifted, or stuck AI issue by moving it back to Ready",
		Example: `  xk plan retry SHL-13
  xk plan retry SHL-13 --hint "Rebase onto origin/main first"
  xk plan retry SHL-13 --hint - < guidance.md`,
		Args: usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			receipt, err := runPlanRetry(cmd, args[0], flags, project, hint, cmd.Flags().Changed("hint"))
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			if flags.asJSON {
				return sink.Envelope(receipt, nil)
			}
			printReceipt(sink, receipt.planReceipt)
			if receipt.HintCommentID != "" {
				sink.Notef("posted retry hint (%s)\n", receipt.HintCommentID)
			}
			return nil
		},
	}
	flags.register(cmd)
	cmd.Flags().StringVar(&hint, "hint", "", "Optional retry guidance comment (or '-' for stdin)")
	cmd.Flags().StringVar(&project, "project", "", "Plan's Linear project id or URL (default: the workspace's bound plan)")
	return cmd
}

func runPlanRetry(cmd *cobra.Command, rawKey string, flags planFlags, project, hintRaw string, hintSet bool) (planRetryReceipt, error) {
	ctx := cmd.Context()
	key, err := planIssueKey(rawKey)
	if err != nil {
		return planRetryReceipt{}, err
	}
	var hintText string
	if hintSet {
		hintText, err = readTextOrStdin(cmd, hintRaw)
		if err != nil {
			return planRetryReceipt{}, err
		}
		hintText = strings.TrimSpace(hintText)
		if hintText == "" {
			return planRetryReceipt{}, usageError(errors.New("--hint must not be empty"))
		}
	}

	slug, _, _, err := resolvePlanTarget(ctx, project, flags.server, flags.workspace)
	if err != nil {
		return planRetryReceipt{}, err
	}
	_, ref, client, err := planClientForProject(ctx, flags.account, slug)
	if err != nil {
		return planRetryReceipt{}, err
	}
	g, err := client.GetProjectGraph(ctx, ref.SlugID)
	if err != nil {
		return planRetryReceipt{}, err
	}
	iss, found := findGraphIssue(g, key)
	if !found {
		return planRetryReceipt{}, fmt.Errorf("issue %s is not in this plan", key)
	}
	if linear.ActorForKind(iss.Kind) != linear.ActorAI {
		return planRetryReceipt{}, usageError(fmt.Errorf("%s is %q (not an AI-owned issue); only build, research, or prototype issues can be retried", key, iss.Kind))
	}
	switch iss.CanonicalState {
	case linear.StateDone, linear.StateCanceled, linear.StateDuplicate:
		return planRetryReceipt{}, fmt.Errorf("%s is %s (terminal); cannot retry a closed issue", key, iss.CanonicalState)
	}

	var hintCommentID string
	if hintSet {
		cm, err := client.CreateComment(ctx, iss.ID, "Retry hint: "+hintText)
		if err != nil {
			return planRetryReceipt{}, fmt.Errorf("post retry hint: %w", err)
		}
		hintCommentID = cm.ID
	}

	receipt, err := movePlanIssueStateWithAccount(ctx, flags.account, g.Project.SlugID, key, linear.StateReady)
	if err != nil {
		return planRetryReceipt{}, err
	}
	return planRetryReceipt{
		planReceipt:   receipt,
		HintCommentID: hintCommentID,
	}, nil
}

func findGraphIssue(g *linear.PlanGraph, key string) (linear.Issue, bool) {
	for _, iss := range g.Issues {
		if strings.EqualFold(iss.Identifier, key) {
			return iss, true
		}
	}
	return linear.Issue{}, false
}
