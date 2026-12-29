package main

// plan_clear_sweep.go — `xk plan clear`, one blocker card at a time.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"hexokit/internal/linear"
	"hexokit/internal/planmachine"

	"github.com/spf13/cobra"
)

// maxCardResultLines bounds how much of an upstream result a card prints.
const maxCardResultLines = 12

// sweepOutcome is what one card ended as.
type sweepOutcome string

const (
	sweepAnswered  sweepOutcome = "answered"
	sweepRejected  sweepOutcome = "rejected"
	sweepRetried   sweepOutcome = "retried"
	sweepCancelled sweepOutcome = "cancelled"
	sweepCharted   sweepOutcome = "charted"
	sweepSkipped   sweepOutcome = "skipped"
	sweepFailed    sweepOutcome = "failed"
)

// sweepOrder is the order the summary counts outcomes in.
var sweepOrder = []sweepOutcome{sweepAnswered, sweepRejected, sweepRetried, sweepCancelled, sweepCharted, sweepSkipped, sweepFailed}

type sweep struct {
	slug     string
	server   string
	account  string
	gridMode bool
	in       *bufio.Reader
	out      outputSink
	seen     map[string]sweepOutcome
}

var errSweepQuit = errors.New("quit")

func newPlanClearCmd() *cobra.Command {
	var serverFlag string
	var workspaceFlag string
	var accountFlag string
	cmd := &cobra.Command{
		Use:     "clear [<project>]",
		Short:   "Step through what the plan is waiting on you for, one card at a time",
		Example: `  xk plan clear`,
		Args:    usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !isTerminal(cmd.InOrStdin()) {
				return usageError(errors.New("`xk plan clear` is interactive and needs a terminal; use `xk plan inbox --json` and `xk plan answer`"))
			}
			ref := ""
			if len(args) == 1 {
				ref = args[0]
			}
			slug, server, gridMode, err := resolvePlanTarget(cmd.Context(), ref, serverFlag, workspaceFlag)
			if err != nil {
				return err
			}
			s := newSweep(slug, server, cmd.InOrStdin(), newSink(cmd))
			s.account = accountFlag
			s.gridMode = gridMode
			return s.run(cmd.Context())
		},
	}
	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server or Grid workspace (default: current workspace)")
	cmd.Flags().StringVar(&workspaceFlag, "workspace", "", "Target Grid workspace (slug or ws_id)")
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
	return cmd
}

func newSweep(slug, server string, in io.Reader, out outputSink) *sweep {
	return &sweep{slug: slug, server: server, in: bufio.NewReader(in), out: out, seen: map[string]sweepOutcome{}}
}

// run reads the queue again before every card, so one cleared elsewhere drops
// out and a new one joins.
func (s *sweep) run(ctx context.Context) error {
	for {
		_, cards, err := planQueueWithAccount(ctx, s.account, s.slug)
		if err != nil {
			s.summary()
			return err
		}
		pending := slices.DeleteFunc(cards, func(c planmachine.BlockerCard) bool {
			_, done := s.seen[c.Key]
			return done
		})
		if len(pending) == 0 {
			break
		}
		s.print(pending[0], len(s.seen)+1, len(s.seen)+len(pending))
		err = s.decide(ctx, pending[0])
		if errors.Is(err, errSweepQuit) {
			break
		}
		if err != nil {
			s.summary()
			return err
		}
	}
	s.summary()
	return nil
}

func (s *sweep) print(c planmachine.BlockerCard, n, total int) {
	kind := strings.ToUpper(strings.ReplaceAll(string(c.Type), "_", " "))
	s.out.Dataf("\n[%d/%d] %s · %s · unlocks %d\n", n, total, c.Key, kind, c.UnlockCount)
	title, question := oneLine(c.Title), strings.TrimSpace(terminalText(c.Question))
	s.out.Dataf("%s\n", title)
	if question != "" && question != title {
		s.out.Dataf("%s\n", question)
	}
	if c.Type != planmachine.BlockerDecision && c.Type != planmachine.BlockerGate && c.Reason != "" {
		s.out.Dataf("Why: %s\n", oneLine(c.Reason))
	}
	s.out.Dataf("%s\n", oneLine(c.URL))
	for _, u := range c.Upstream {
		lines := strings.Split(strings.TrimSpace(terminalText(u.Result)), "\n")
		if len(lines) > maxCardResultLines {
			lines = append(lines[:maxCardResultLines], "…")
		}
		s.out.Dataf("  %s result: %s\n", u.Key, strings.Join(lines, "\n    "))
	}
	tw := tabwriter.NewWriter(s.out.data, 0, 2, 3, ' ', 0)
	for i, o := range c.Options {
		label := oneLine(o.Label)
		if o.Recommended {
			label += " (recommended)"
		}
		fmt.Fprintf(tw, "  %d) %s\t%s\n", i+1, label, oneLine(o.Detail))
	}
	_ = tw.Flush()
}

func recommendedOption(c planmachine.BlockerCard) int {
	return slices.IndexFunc(c.Options, func(o planmachine.BlockerOption) bool { return o.Recommended }) + 1
}

// sweepPrompt lists only what the card allows.
func sweepPrompt(c planmachine.BlockerCard) string {
	var keys []string
	if c.Allows(planmachine.BlockerAnswer) {
		if n := recommendedOption(c); n > 0 {
			keys = append(keys, fmt.Sprintf("[a] accept %d", n))
		}
		switch len(c.Options) {
		case 0:
		case 1:
			keys = append(keys, "[1] pick")
		default:
			keys = append(keys, fmt.Sprintf("[1-%d] pick", len(c.Options)))
		}
		keys = append(keys, "[e] custom")
	}
	if c.Allows(planmachine.BlockerReject) {
		keys = append(keys, "[d] reject")
	}
	if c.Allows(planmachine.BlockerRetry) {
		keys = append(keys, "[r] retry")
	}
	if c.Allows(planmachine.BlockerCancel) {
		keys = append(keys, "[x] cancel")
	}
	if c.Allows(planmachine.BlockerChart) {
		keys = append(keys, "[c] chart")
	}
	return strings.Join(append(keys, "[s] skip", "[q] quit"), "  ") + " > "
}

// ask prints prompt and reads one line. End of input quits.
func (s *sweep) ask(prompt string) (string, error) {
	s.out.Dataf("%s", prompt)
	line, err := s.in.ReadString('\n')
	if errors.Is(err, io.EOF) && line != "" {
		err = nil
	}
	if errors.Is(err, io.EOF) {
		s.out.Dataf("\n")
		return "", errSweepQuit
	}
	return strings.TrimSpace(line), err
}

// decide prompts until the card has an outcome.
func (s *sweep) decide(ctx context.Context, c planmachine.BlockerCard) error {
	for {
		choice, err := s.ask(sweepPrompt(c))
		if err != nil {
			return err
		}
		done, err := s.apply(ctx, c, strings.ToLower(choice))
		if err != nil || done {
			return err
		}
	}
}

// apply carries out one choice and reports whether the card is finished with.
// A choice the card does not offer asks again.
func (s *sweep) apply(ctx context.Context, c planmachine.BlockerCard, choice string) (bool, error) {
	switch {
	case choice == "q":
		return false, errSweepQuit
	case choice == "s":
		s.seen[c.Key] = sweepSkipped
		return true, nil
	case choice == "c" && c.Allows(planmachine.BlockerChart):
		return s.chart(ctx, c), nil
	case choice == "r" && c.Allows(planmachine.BlockerRetry):
		s.write(c.Key, sweepRetried, func() (planReceipt, error) {
			return movePlanIssueStateWithAccount(ctx, s.account, s.slug, c.Key, linear.StateReady)
		})
		return true, nil
	case choice == "d" && c.Allows(planmachine.BlockerReject):
		return s.reject(ctx, c)
	case choice == "x" && c.Allows(planmachine.BlockerCancel):
		return s.cancel(ctx, c)
	case c.Allows(planmachine.BlockerAnswer):
		return s.answer(ctx, c, choice)
	}
	return false, nil
}

func (s *sweep) answer(ctx context.Context, c planmachine.BlockerCard, choice string) (bool, error) {
	var answer planmachine.Answer
	switch {
	case choice == "e":
		text, err := s.ask("answer > ")
		if err != nil || text == "" {
			return false, err
		}
		answer = textAnswer(text, "")
	default:
		n, err := strconv.Atoi(choice)
		if choice == "a" {
			n, err = recommendedOption(c), nil
		}
		if err != nil {
			return false, nil
		}
		option, err := cardOption(c, n)
		if err != nil {
			return false, nil
		}
		answer = optionAnswer(option, "")
	}
	s.write(c.Key, sweepAnswered, func() (planReceipt, error) {
		return answerPlanIssueWithAccount(ctx, s.account, s.slug, c.Key, answer)
	})
	return true, nil
}

func (s *sweep) reject(ctx context.Context, c planmachine.BlockerCard) (bool, error) {
	reason, err := s.ask("reject reason > ")
	if err != nil {
		return false, err
	}
	if planmachine.ValidateRejectReason(reason) != nil {
		return false, nil
	}
	s.write(c.Key, sweepRejected, func() (planReceipt, error) {
		return rejectPlanIssueWithAccount(ctx, s.account, s.slug, c.Key, reason)
	})
	return true, nil
}

func (s *sweep) cancel(ctx context.Context, c planmachine.BlockerCard) (bool, error) {
	yes, err := s.ask(fmt.Sprintf("Cancel %s in Linear? [y/N] > ", c.Key))
	if err != nil || (!strings.EqualFold(yes, "y") && !strings.EqualFold(yes, "yes")) {
		return false, err
	}
	s.write(c.Key, sweepCancelled, func() (planReceipt, error) {
		return movePlanIssueStateWithAccount(ctx, s.account, s.slug, c.Key, linear.StateCanceled)
	})
	return true, nil
}

// write runs one write. A failure is reported and the sweep goes on.
func (s *sweep) write(key string, outcome sweepOutcome, do func() (planReceipt, error)) {
	receipt, err := do()
	if err != nil {
		s.seen[key] = sweepFailed
		s.out.Dataf("✗ %s: %s\n", key, oneLine(err.Error()))
		return
	}
	s.seen[key] = outcome
	printReceipt(s.out, receipt)
}

// chart opens the issue's tab. A failure asks again: nothing was written.
func (s *sweep) chart(ctx context.Context, c planmachine.BlockerCard) bool {
	tab, err := chartPlanTabWithAccount(ctx, s.account, s.slug, c.Key, s.server, s.gridMode)
	if err != nil {
		s.out.Dataf("✗ %s\n", oneLine(err.Error()))
		return false
	}
	s.seen[c.Key] = sweepCharted
	s.out.Dataf("✓ %s in a tab: %s\n", c.Key, tab.URL)
	return true
}

func (s *sweep) summary() {
	if len(s.seen) == 0 {
		s.out.Dataf("\nnothing cleared\n")
		return
	}
	keys := map[sweepOutcome][]string{}
	for key, outcome := range s.seen {
		keys[outcome] = append(keys[outcome], key)
	}
	var parts []string
	for _, outcome := range sweepOrder {
		if found := keys[outcome]; len(found) > 0 {
			slices.Sort(found)
			parts = append(parts, fmt.Sprintf("%d %s (%s)", len(found), outcome, strings.Join(found, ", ")))
		}
	}
	s.out.Dataf("\n%s\n", strings.Join(parts, " · "))
}
