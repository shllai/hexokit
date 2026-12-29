package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"text/tabwriter"
	"unicode"

	"hexokit/internal/linear"
	"hexokit/internal/planmachine"

	"github.com/spf13/cobra"
)

// planFlags are the flags the clearing verbs share.
type planFlags struct {
	server    string
	workspace string
	account   string
	asJSON    bool
}

func (f *planFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&f.server, "server", "L", "", "Target tmux workspace server or Grid workspace (default: current workspace)")
	cmd.Flags().StringVar(&f.workspace, "workspace", "", "Target Grid workspace (slug or ws_id)")
	cmd.Flags().StringVar(&f.account, "account", "", "Target connected Linear org slug")
	cmd.Flags().BoolVar(&f.asJSON, "json", false, "Emit JSON envelope")
}

// --- reads ---

// planQueueWithAccount reads the plan from Linear and returns its blocker cards.
func planQueueWithAccount(ctx context.Context, accountFlag, ref string) (*linear.PlanGraph, []planmachine.BlockerCard, error) {
	_, parsed, client, err := planClientForProject(ctx, accountFlag, ref)
	if err != nil {
		return nil, nil, err
	}
	g, err := client.GetProjectGraph(ctx, parsed.SlugID)
	if err != nil {
		return nil, nil, err
	}
	return g, planmachine.ClearQueue(g), nil
}

func findCard(cards []planmachine.BlockerCard, key string) (planmachine.BlockerCard, bool) {
	i := slices.IndexFunc(cards, func(c planmachine.BlockerCard) bool { return strings.EqualFold(c.Key, key) })
	if i < 0 {
		return planmachine.BlockerCard{}, false
	}
	return cards[i], true
}

// terminalText strips control characters from Linear text, which could
// otherwise drive the terminal with escape sequences.
func terminalText(s string) string {
	return strings.Map(func(r rune) rune {
		// A bidi override or isolate reorders what is shown after it.
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return ' '
		}
		return r
	}, s)
}

// oneLine is terminalText collapsed to a single line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(terminalText(s)), " ")
}

// --- answers ---

// textAnswer records a one-line text as the outcome bullet and longer
// Markdown as written. An empty gist takes the text's first line.
func textAnswer(text, gist string) planmachine.Answer {
	text = strings.TrimSpace(text)
	first, _, multiline := strings.Cut(text, "\n")
	result := text
	if !multiline && text != "" {
		result = "- **Outcome:** " + text
	}
	if strings.TrimSpace(gist) == "" {
		gist = strings.TrimSpace(strings.TrimLeft(first, "#-*+ "))
	}
	return planmachine.Answer{Result: result, Gist: gist}
}

func optionAnswer(option planmachine.BlockerOption, gist string) planmachine.Answer {
	if strings.TrimSpace(gist) == "" {
		gist = option.Label
	}
	return planmachine.Answer{Result: "- **Outcome:** " + option.Label, Gist: gist}
}

func cardOption(card planmachine.BlockerCard, n int) (planmachine.BlockerOption, error) {
	if n < 1 || n > len(card.Options) {
		return planmachine.BlockerOption{}, usageError(fmt.Errorf("%s has %d option(s); %d is not one of them", card.Key, len(card.Options), n))
	}
	return card.Options[n-1], nil
}

// --- commands ---

func newPlanInboxCmd() *cobra.Command {
	var flags planFlags
	cmd := &cobra.Command{
		Use:   "inbox [<project>]",
		Short: "List what the plan is waiting on a human for, ranked by what it unlocks",
		Example: `  xk plan inbox
  xk plan inbox --json`,
		Args: usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			ref := ""
			if len(args) == 1 {
				ref = args[0]
			}
			slug, _, _, err := resolvePlanTarget(cmd.Context(), ref, flags.server, flags.workspace)
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			_, cards, err := planQueueWithAccount(cmd.Context(), flags.account, slug)
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			if flags.asJSON {
				return sink.Envelope(cards, nil)
			}
			printInbox(sink, cards)
			return nil
		},
	}
	flags.register(cmd)
	return cmd
}

func printInbox(sink outputSink, cards []planmachine.BlockerCard) {
	if len(cards) == 0 {
		sink.Dataf("nothing needs you\n")
		return
	}
	tw := tabwriter.NewWriter(sink.data, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "KEY\tTYPE\tUNLOCKS\tTITLE\tRECOMMENDED")
	for _, c := range cards {
		recommended := "-"
		for _, o := range c.Options {
			if o.Recommended {
				recommended = oneLine(o.Label)
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\n", c.Key, c.Type, c.UnlockCount, oneLine(c.Title), recommended)
	}
	_ = tw.Flush()
}

func newPlanAnswerCmd() *cobra.Command {
	var flags planFlags
	var project, gist string
	var option int
	cmd := &cobra.Command{
		Use:   "answer <issue-key> [<text | ->]",
		Short: "Answer a decision or gate and release what waits on it",
		Example: `  xk plan answer SHL-105 "Ship both"
  xk plan answer SHL-105 --option 1
  xk plan answer SHL-105 - < answer.md`,
		Args: usageArgs(cobra.RangeArgs(1, 2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			picked := cmd.Flags().Changed("option")
			if picked == (len(args) == 2) {
				return finishPlanResult(sink, flags.asJSON, nil, usageError(errors.New("pass the answer as text or with --option <n>, one of the two")))
			}
			receipt, err := runPlanAnswer(cmd, args, flags, project, gist, option, picked)
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			if flags.asJSON {
				return sink.Envelope(receipt, nil)
			}
			printReceipt(sink, receipt)
			return nil
		},
	}
	flags.register(cmd)
	cmd.Flags().StringVar(&project, "project", "", "Plan's Linear project id or URL (default: the workspace's bound plan)")
	cmd.Flags().StringVar(&gist, "gist", "", "One line recorded in the plan's Decisions map")
	cmd.Flags().IntVar(&option, "option", 0, "Answer with the card's nth option")
	return cmd
}

func newPlanRejectCmd() *cobra.Command {
	var flags planFlags
	var project string
	cmd := &cobra.Command{
		Use:   "reject <issue-key> <reason | ->",
		Short: "Reject a gate or drop a decision with a canonical ## Result reason",
		Example: `  xk plan reject SHL-20 "Scope exceeds Q1 budget"
  xk plan reject SHL-20 - < reason.md`,
		Args: usageArgs(cobra.ExactArgs(2)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			key, err := planIssueKey(args[0])
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			reason, err := readTextOrStdin(cmd, args[1])
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			if err := planmachine.ValidateRejectReason(reason); err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, usageError(err))
			}
			slug, _, _, err := resolvePlanTarget(cmd.Context(), project, flags.server, flags.workspace)
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			receipt, err := rejectPlanIssueWithAccount(cmd.Context(), flags.account, slug, key, reason)
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			if flags.asJSON {
				return sink.Envelope(receipt, nil)
			}
			printReceipt(sink, receipt)
			return nil
		},
	}
	flags.register(cmd)
	cmd.Flags().StringVar(&project, "project", "", "Plan's Linear project id or URL (default: the workspace's bound plan)")
	return cmd
}

func runPlanAnswer(cmd *cobra.Command, args []string, flags planFlags, project, gist string, option int, picked bool) (planReceipt, error) {
	ctx := cmd.Context()
	key, err := planIssueKey(args[0])
	if err != nil {
		return planReceipt{}, err
	}
	slug, _, _, err := resolvePlanTarget(ctx, project, flags.server, flags.workspace)
	if err != nil {
		return planReceipt{}, err
	}
	var answer planmachine.Answer
	if picked {
		_, cards, err := planQueueWithAccount(ctx, flags.account, slug)
		if err != nil {
			return planReceipt{}, err
		}
		card, ok := findCard(cards, key)
		if !ok {
			return planReceipt{}, fmt.Errorf("%s is not waiting on a human in this plan", key)
		}
		chosen, err := cardOption(card, option)
		if err != nil {
			return planReceipt{}, err
		}
		answer = optionAnswer(chosen, gist)
	} else {
		text, err := readTextOrStdin(cmd, args[1])
		if err != nil {
			return planReceipt{}, err
		}
		answer = textAnswer(text, gist)
	}
	if err := answer.Validate(); err != nil {
		return planReceipt{}, usageError(err)
	}
	return answerPlanIssueWithAccount(ctx, flags.account, slug, key, answer)
}

func newPlanChartCmd() *cobra.Command {
	var flags planFlags
	var project string
	cmd := &cobra.Command{
		Use:     "chart <issue-key>",
		Short:   "Open the agent tab that works an issue through with you, or focus it",
		Example: `  xk plan chart SHL-105`,
		Args:    usageArgs(cobra.ExactArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			key, err := planIssueKey(args[0])
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			slug, server, gridMode, err := resolvePlanTarget(cmd.Context(), project, flags.server, flags.workspace)
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			tab, err := chartPlanTabWithAccount(cmd.Context(), flags.account, slug, key, server, gridMode)
			if err != nil {
				return finishPlanResult(sink, flags.asJSON, nil, err)
			}
			if flags.asJSON {
				return sink.Envelope(tab, nil)
			}
			sink.Dataf("%s\n", tab.URL)
			return nil
		},
	}
	flags.register(cmd)
	cmd.Flags().StringVar(&project, "project", "", "Plan's Linear project id or URL (default: the workspace's bound plan)")
	return cmd
}
