package main

import (
	"context"
	"errors"
	"fmt"

	"hexokit/internal/autopilot"
	"hexokit/internal/operator"
	"hexokit/internal/operatorloop"
	"hexokit/internal/riff"

	"github.com/spf13/cobra"
)

// rk operator run-exec — the hidden wrapper that runs inside an operator-loop
// run window (internal/operatorloop). The daemon composes its argv; nobody
// types it. It runs the launcher with the run's brief on stdin, tees the
// output to the run log, and records the outcome in the run record. It never
// writes the cron log: the daemon's tick transcribes the record.

// operatorRunExecFn is the operatorloop.Exec seam; tests stub it.
var operatorRunExecFn = operatorloop.Exec

func newOperatorRunExecCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run-exec --server <server> --run <run-id> (--stream [--role <role>] [--preset <preset>] | -- <launcher argv...>)",
		Short: "Run one operator-loop run (internal wrapper inside a run window)",
		Long: `Run the launcher of one operator-loop run: its brief file feeds the
launcher's stdin, its output is tee'd to the run log, and the run record gets
the start time, exit code and the last 'outcome: <text>' line it printed. A run
that exits non-zero or prints no outcome line also leaves a 'run failed' note on
each changed item and sends a push notification.

In --stream mode (the daemon default), the wrapper executes 'gig run <role>
--stream' directly via internal/riff, rendering structured progress, tool, and
usage lines and persisting stream telemetry on the run record. Legacy raw argv
mode (-- <launcher argv...>) remains supported.

This verb is started by the daemon inside a run window and is not meant to be
typed. It exits with the launcher's exit status.

Flags:
  -L, --server    tmux server of the run (required)
  --run           run id, YYYYMMDDTHHMMSS-xxxx (required)
  --stream        run via 'gig run --stream' NDJSON (mutually exclusive with -- <argv...>)
  --triage-only   skip mechanical pass; render brief from precomputed judgment
  --role          gig role for --stream mode (default: fast)
  --preset        gig preset override for --stream mode
  --cli           agent CLI override for --stream mode
  --model         model override for --stream mode
  --effort        effort override for --stream mode
  --approval      approval mode for --stream mode (bypass, ask, plan)

Examples:
  xk operator run-exec --server work --run 20261112T101500-ab12 --stream --role fast
  xk operator run-exec --server work --run 20261112T101500-ab12 -- sh -c 'claude -p'

Exit codes:
  the launcher's exit status
  1  operational failure (run record missing, state unreadable)
  2  usage error`,
		Hidden:       true,
		Args:         cobra.ArbitraryArgs,
		SilenceUsage: true,
		RunE:         runOperatorRunExec,
	}
	f := cmd.Flags()
	f.StringP("server", "L", "", "tmux server of the run")
	f.String("run", "", "run id")
	f.Bool("stream", false, "run headless agent via gig run --stream NDJSON")
	f.Bool("triage-only", false, "skip mechanical pass; render brief from precomputed judgment")
	f.String("role", riff.RoleFast, "gig role for --stream mode")
	f.String("preset", "", "gig preset override for --stream mode")
	f.String("cli", "", "agent CLI override for --stream mode")
	f.String("model", "", "model override for --stream mode")
	f.String("effort", "", "effort override for --stream mode")
	f.String("approval", "", "approval mode for --stream mode (bypass, ask, plan)")
	return cmd
}

func runOperatorRunExec(cmd *cobra.Command, args []string) error {
	server, _ := cmd.Flags().GetString("server")
	if server == "" {
		return usageError(errors.New("--server is required"))
	}
	server, err := operatorServer(cmd)
	if err != nil {
		return err
	}
	runID, _ := cmd.Flags().GetString("run")
	if !operatorloop.ValidRunID(runID) {
		return usageError(fmt.Errorf("invalid --run %q", runID))
	}
	streamMode, _ := cmd.Flags().GetBool("stream")
	if streamMode && len(args) > 0 {
		return usageError(errors.New("--stream and launcher arguments after -- are mutually exclusive"))
	}
	if !streamMode && len(args) == 0 {
		return usageError(errors.New("requires --stream or a launcher command after --"))
	}

	var streamOpts *riff.StreamOptions
	if streamMode {
		role, _ := cmd.Flags().GetString("role")
		preset, _ := cmd.Flags().GetString("preset")
		cliName, _ := cmd.Flags().GetString("cli")
		model, _ := cmd.Flags().GetString("model")
		effort, _ := cmd.Flags().GetString("effort")
		approvalRaw, _ := cmd.Flags().GetString("approval")
		approval, aerr := riff.ParseApprovalMode(approvalRaw)
		if aerr != nil {
			return usageError(aerr)
		}
		so := riff.StreamOptions{
			Role:     role,
			Preset:   preset,
			CLI:      cliName,
			Model:    model,
			Effort:   effort,
			Approval: approval,
		}
		if verr := riff.ValidateStreamOptions(so); verr != nil {
			return usageError(verr)
		}
		streamOpts = &so
	}

	triageOnly, _ := cmd.Flags().GetBool("triage-only")
	opts := operatorloop.ExecOptions{
		Server: server, RunID: runID, Argv: args, Stream: streamOpts,
		TriageOnly: triageOnly,
		Stdout:     cmd.OutOrStdout(), Stderr: cmd.ErrOrStderr(),
		Notify:          func(ctx context.Context, title, body string) { sendNotify(ctx, title, body) },
		CanonicalOrigin: resolveCanonicalOrigin,
	}
	if server != operator.HostScope {
		opts.PaneWindows = func(ctx context.Context) map[string]string { return bestEffortPaneWindows(ctx, server) }
	}
	if !triageOnly && server != operator.HostScope {
		env, setupErr := autopilotEnvFn(cmd, operator.ByRun, false)
		opts.SetupError = setupErr
		if setupErr == nil {
			opts.Pass = func(ctx context.Context) (*operatorloop.PassRecord, error) {
				step, stepErr := autopilot.Step(ctx, env)
				pass := &operatorloop.PassRecord{Escalations: []string{}}
				if step != nil {
					pass.Busy = step.Busy
					pass.Actions = len(step.Actions)
					for _, escalation := range step.Escalations {
						pass.Escalations = append(pass.Escalations, escalation.Item)
					}
				}
				return pass, stepErr
			}
		}
	}
	res, err := operatorRunExecFn(operatorTrackContext(cmd), opts)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return &exitCodeError{code: res.ExitCode, msg: fmt.Sprintf("run %s: launcher exited %d", runID, res.ExitCode)}
	}
	return nil
}
