package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"hexokit/internal/apphome"
	"hexokit/internal/config"
	"hexokit/internal/daemon"
	"hexokit/internal/filelock"
	"hexokit/internal/inject"
	"hexokit/internal/mcp"
	"hexokit/internal/riff"
	"hexokit/internal/tmux"
	"hexokit/internal/validate"

	"github.com/spf13/cobra"
)

// xk operator — start or locate the singleton Host Operator on
// rk-daemon/_rk-operator: one window named 'operator' carrying
// @rk_win_role=operator, surviving `xk daemon stop`/`restart` and coexisting
// with ephemeral triage run windows (@rk_win_role=operator-run) in the same
// _rk-operator session. The command has no $TMUX precondition and accepts
// optional -L <workspace> context without ever creating per-workspace chat
// windows or switching the caller's tmux client.

const (
	// operatorKickoffPrompt is the kickoff typed into the Host Operator agent
	// after it boots when the rk-placed /operator skill is present — slash form;
	// riff.RenderSkillRef translates it for the resolved provider before
	// delivery.
	operatorKickoffPrompt = "/" + operatorSkillName
	// operatorKickoffFallback is typed instead when that skill is absent or
	// not rk-owned: the instruction the placed skill itself carries.
	operatorKickoffFallback = "Run `xk skill operator` and follow its output as your operator skill for this session."
	// operatorRole is the gig role the chat launcher resolves.
	operatorRole = riff.RoleOrchestrator
	// operatorCmdTimeout is the time allowed for tmux delivery after readiness.
	operatorCmdTimeout = 10 * time.Second
)

var operatorDirLeaf = filepath.Join("operator", "chat")

// The 15 s setup budget fits inside the API's 30 s operatorStartReceiptTimeout.
// Setup plus 60 s for server-mode readiness and 10 s for delivery totals 85 s,
// below both operatorStartProcessTimeout and cron.DefaultRespawnTimeout (90 s).
var (
	operatorSetupTimeout  = 15 * time.Second
	operatorCreateReserve = 5 * time.Second
)

// operatorDeliverDeadline is the wall-clock budget for boot-readiness waits in
// sibling callers (such as cron session respawn).
var operatorDeliverDeadline = 25 * time.Second

// operatorServerDeliverDeadline is the Host Operator delivery budget, paired
// with WaitThroughWalls: with nobody watching the pane the wait rides out a
// wall the user clears from the drawer.
var operatorServerDeliverDeadline = 60 * time.Second

// operatorWorkersRe is the charset gate for --workers: the value enters the
// deliberately-unescaped launcher shell string (constitution §I), so only this
// alphabet may pass — anything else is a usage error before any subprocess.
var operatorWorkersRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

type operatorOpts struct {
	workers string
	server  string
	dir     string
	asJSON  bool
}

// dirRung* are the closed set of dir_rung tokens the --json created receipt
// reports — the reason the Host Operator window's directory was chosen.
const (
	dirRungExplicit = "explicit"
	dirRungState    = "state"
)

// operatorReceipt is the --json success document for the singleton Host
// Operator launcher. Dir and DirRung are populated only on creation and omitted
// on a singleton hit.
type operatorReceipt struct {
	Server  string `json:"server"`
	Window  string `json:"window"`
	Pane    string `json:"pane"`
	Created bool   `json:"created"`
	URL     string `json:"url"`
	Dir     string `json:"dir,omitempty"`
	DirRung string `json:"dir_rung,omitempty"`
}

func newOperatorCmd() *cobra.Command {
	var opts operatorOpts
	cmd := &cobra.Command{
		Use:   "operator [--workers <provider>] [-L <workspace>] [--dir <path>] [--json]",
		Short: "Start or locate the singleton Host Operator agent on rk-daemon",
		Long: `Start or locate the singleton Host Operator agent on rk-daemon/_rk-operator:
one window named 'operator' marked @rk_win_role=operator that orchestrates
workspaces, Plan Machine coordination, and ad-hoc triage across this host.

The command is idempotent and requires no $TMUX environment: running it inside
any workspace pane, inside rk-daemon, or outside tmux converges on the same
singleton window on rk-daemon without switching your tmux client or creating
per-workspace chat windows. The daemon must be running ('xk daemon start').
The Host Operator survives 'xk daemon stop' and 'xk daemon restart'.

The agent launcher is resolved via 'gig who orchestrator --json' (falling back
to 'session'). gig is required: when it is missing or its answer fails, the
command stops with the install hint or error before anything is created — there
is no default launcher.

Once the agent has booted, the kickoff is typed into it and submitted — never
passed as a positional argument, so any provider's CLI works. The kickoff is
/operator (re-prefixed for the resolved provider) when 'xk agent setup' has
placed the operator skill the agent's harness reads, else an instruction to run
'xk skill operator' and follow it.

Without --dir, the Host Operator opens in <state home>/operator/chat (mode
0700). --dir <path> pins the working directory outright (absolute path to an
existing directory) and uses its git root for agent resolution.

--workers <provider> sets FAB_AGENT_WORKERS for the launched agent (letters,
digits, '_' and '-' only).

-L/--server <workspace> is accepted as optional workspace context (for
compatibility); it still launches or locates the singleton on rk-daemon.

To hand the Host Operator a templated work item (fix-tab-name, brief-me,
spawn-task, …) from the shell, use 'xk operator request'.

Examples:
  xk operator                  # start or locate the singleton Host Operator
  xk operator --workers kimi   # run its stage workers on another provider
  xk operator --dir /src/app   # start in a specific repository directory

Exit codes:
  0  success (including a window opened with an undeliverable kickoff)
  1  daemon unavailable or local setup failure
  2  usage error (invalid --workers, --dir, or -L value)
  3  tmux or gig subprocess failure`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runOperatorWithExitCode(cmd, opts)
		},
	}

	cmd.Flags().StringVar(&opts.workers, "workers", "",
		"set FAB_AGENT_WORKERS for the launched operator agent (letters, digits, '_' and '-' only)")
	cmd.Flags().StringVarP(&opts.server, "server", "L", "",
		"optional workspace context (accepted and validated; always targets the singleton Host Operator on rk-daemon)")
	cmd.Flags().StringVar(&opts.dir, "dir", "",
		"pin the operator window's working directory (absolute path to an existing directory; also drives agent resolution)")
	cmd.Flags().BoolVar(&opts.asJSON, "json", false,
		"emit the machine-readable envelope (exactly one JSON document on stdout)")

	cmd.AddCommand(
		newOperatorRequestCmd(),
		newOperatorAdoptCmd(),
		newOperatorAutopilotCmd(),
		newOperatorBriefCmd(),
		newOperatorCheckCmd(),
		newOperatorFleetCmd(),
		newOperatorHooksCmd(),
		newOperatorRunExecCmd(),
		newOperatorTrackCmd(),
		newOperatorWakeCmd(),
	)
	return cmd
}

var (
	operatorHomeServer      string
	operatorDaemonSessionFn = daemon.ProbeRunningSession
	operatorFindHostFn      = tmux.FindHostOperatorWindow
	operatorLaunchHostFn    = tmux.LaunchHostOperatorWindow
	operatorOriginalTMUXFn  = func() string { return tmux.OriginalTMUX }
	operatorResolveAgentFn  = riff.ResolveAgentOr
	operatorResolvePresetFn = riff.ResolveAgentPreset
)

func activeOperatorHomeServer() string {
	if operatorHomeServer != "" {
		return operatorHomeServer
	}
	return daemon.ActiveServerSocket()
}

func operatorOriginalTMUXFor(ctx context.Context) string {
	if mcp.IsToolChild(ctx) {
		return ""
	}
	return operatorOriginalTMUXFn()
}

func runOperatorWithExitCode(cmd *cobra.Command, opts operatorOpts) error {
	return reportRiffExitCode(cmd, runOperator(cmd, opts), opts.asJSON)
}

// reportRiffExitCode writes the command's bare error (and --json envelope if
// requested) and returns a typed *exitCodeError with Cobra's SilenceErrors
// enabled so no duplicate "Error:" line is emitted and execute()/in-process
// callers map the exact exit code without calling os.Exit inside RunE.
func reportRiffExitCode(cmd *cobra.Command, err error, jsonOutput bool) error {
	var ece *riff.ExitCodeError
	if errors.As(err, &ece) {
		if jsonOutput {
			code := envelopeCodeOperational
			if ece.Code == riff.ExitValidation {
				code = envelopeCodeUsage
			}
			newSink(cmd).JSONError(envelopeError{Code: code, Message: ece.Msg})
		}
		fmt.Fprintln(cmd.ErrOrStderr(), ece.Msg)
		cmd.SilenceErrors = true
		ret := error(&exitCodeError{code: ece.Code, msg: ece.Msg, cause: ece})
		if jsonOutput {
			ret = envelopedError{err: ret}
		}
		return ret
	}
	return err
}

func runOperator(cmd *cobra.Command, opts operatorOpts) error {
	if opts.workers != "" && !operatorWorkersRe.MatchString(opts.workers) {
		return usageError(fmt.Errorf("invalid --workers value %q: must match %s", opts.workers, operatorWorkersRe))
	}
	if opts.dir != "" || cmd.Flags().Changed("dir") {
		if err := validateOperatorDir(opts.dir); err != nil {
			return usageError(err)
		}
	}
	if opts.server != "" || cmd.Flags().Changed("server") {
		if msg := validate.ValidateServerName(opts.server); msg != "" {
			return usageError(errors.New(msg))
		}
	}

	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	setupCtx, cancelSetup := context.WithTimeout(parent, operatorSetupTimeout)
	defer cancelSetup()

	homeServer := activeOperatorHomeServer()
	daemonSession, err := operatorDaemonSessionFn(setupCtx, homeServer)
	if err != nil {
		return &riff.ExitCodeError{Code: riff.ExitSubprocess, Msg: fmt.Sprintf("xk operator: probe daemon: %v", err)}
	}
	if daemonSession == "" {
		return &riff.ExitCodeError{Code: riff.ExitPrecondition, Msg: "xk operator: daemon is not running. Start it with 'xk daemon start'."}
	}

	if err := loadGigFacts(parent, "xk operator"); err != nil {
		return err
	}

	var windowDir, root, rung string
	if opts.dir != "" {
		windowDir = opts.dir
		rung = dirRungExplicit
		root = config.FindGitRoot(opts.dir)
		if root == "" {
			root = opts.dir
		}
	} else {
		stateDir, err := apphome.StateDir()
		if err != nil {
			return fmt.Errorf("xk operator: resolve state home: %w", err)
		}
		windowDir = filepath.Join(stateDir, operatorDirLeaf)
		rung = dirRungState
	}

	receipt, agent, err := ensureHostOperator(setupCtx, homeServer, daemonSession, windowDir, root, rung, opts.workers)
	if err != nil {
		return err
	}
	printOperatorReceipt(setupCtx, cmd, opts.asJSON, receipt)
	cancelSetup()

	if receipt.Created {
		deliverHostOperatorKickoff(parent, cmd, receipt, operatorKickoff(agent))
	}
	return nil
}

func ensureHostOperator(ctx context.Context, server, daemonSession, windowDir, root, rung, workers string) (operatorReceipt, riff.ResolvedAgent, error) {
	lock, err := os.Open(tmux.SocketDir())
	if err != nil {
		return operatorReceipt{}, riff.ResolvedAgent{}, fmt.Errorf("xk operator: open tmux socket directory: %w", err)
	}
	defer lock.Close()
	if err := filelock.Exclusive(ctx, lock); err != nil {
		return operatorReceipt{}, riff.ResolvedAgent{}, fmt.Errorf("xk operator: lock tmux socket directory: %w", err)
	}

	window, pane, err := operatorFindHostFn(ctx, server)
	if err != nil {
		return operatorReceipt{}, riff.ResolvedAgent{}, &riff.ExitCodeError{Code: riff.ExitSubprocess, Msg: fmt.Sprintf("xk operator: find window: %v", err)}
	}
	if window != "" {
		return operatorReceipt{Server: server, Window: window, Pane: pane}, riff.ResolvedAgent{}, nil
	}

	if rung == dirRungState {
		if err := os.MkdirAll(windowDir, 0o700); err != nil {
			return operatorReceipt{}, riff.ResolvedAgent{}, fmt.Errorf("xk operator: create working directory: %w", err)
		}
	}

	deadline, _ := ctx.Deadline()
	lookupCtx, cancelLookup := context.WithDeadline(ctx, deadline.Add(-operatorCreateReserve))
	agentPreset := operatorResolvePresetFn(lookupCtx, "", server, tmux.OperatorSessionName, "")
	agent, err := resolveOperatorAgent(lookupCtx, root, agentPreset)
	cancelLookup()
	if err != nil {
		return operatorReceipt{}, riff.ResolvedAgent{}, &riff.ExitCodeError{Code: riff.ExitSubprocess, Msg: "xk operator: " + err.Error()}
	}

	shellCmd := operatorShellCommand(agent.Launcher, workers)
	birth, err := operatorLaunchHostFn(ctx, server, windowDir, shellCmd, daemonSession)
	if err != nil {
		return operatorReceipt{}, riff.ResolvedAgent{}, &riff.ExitCodeError{Code: riff.ExitSubprocess, Msg: "xk operator: " + err.Error()}
	}
	return operatorReceipt{
		Server:  server,
		Window:  birth.WindowID,
		Pane:    birth.PaneID,
		Created: true,
		Dir:     windowDir,
		DirRung: rung,
	}, agent, nil
}

func printOperatorReceipt(ctx context.Context, cmd *cobra.Command, asJSON bool, receipt operatorReceipt) {
	receipt.URL = formatLocalTabURL(resolveCanonicalOrigin(ctx), receipt.Server, receipt.Window)
	sink := newSink(cmd)
	if asJSON {
		sink.JSONResult(receipt)
		return
	}
	message := "Host Operator already running"
	if receipt.Created {
		message = "Started Host Operator"
	}
	sink.Dataf("%s: window %s, pane %s on %s.\n", message, receipt.Window, receipt.Pane, receipt.Server)
	if receipt.URL != "" {
		sink.Dataf("Open it: %s\n", receipt.URL)
	}
}

func deliverHostOperatorKickoff(ctx context.Context, cmd *cobra.Command, receipt operatorReceipt, kickoff string) {
	opts := inject.ReadyOpts{Deadline: operatorServerDeliverDeadline, WaitThroughWalls: true, IsGone: isPaneGoneErr}
	if deliverErr := deliverAgentKickoff(ctx, operatorDeliverFn, receipt.Server, receipt.Pane, kickoff, opts, operatorCmdTimeout); deliverErr != nil {
		stderr := cmd.ErrOrStderr()
		fmt.Fprintf(stderr, "xk operator: could not deliver the kickoff prompt (%v) — paste this into the operator agent yourself:\n  %s\n", deliverErr, kickoff)
		fmt.Fprintf(stderr, "kickoff: undelivered reason=%s prompt=%q dir=%q\n", kickoffReason(deliverErr), kickoff, receipt.Dir)
	}
}

func resolveOperatorAgent(ctx context.Context, root, preset string) (riff.ResolvedAgent, error) {
	if ctx.Err() != nil {
		return riff.ResolvedAgent{}, fmt.Errorf("lookup deadline: %w", ctx.Err())
	}

	// gig can still be closing inherited pipes after the lookup deadline.
	// Buffer its result so cleanup can finish while the window is created.
	resolve := operatorResolveAgentFn
	resolved := make(chan riff.ResolvedAgent, 1)
	errs := make(chan error, 1)
	go func() {
		agent, err := resolve(ctx, root, operatorRole, riff.DefaultRole, preset)
		resolved <- agent
		errs <- err
	}()

	select {
	case <-ctx.Done():
		return riff.ResolvedAgent{}, fmt.Errorf("lookup deadline: %w", ctx.Err())
	case agent := <-resolved:
		err := <-errs
		if ctx.Err() == nil {
			return agent, err
		}
	}
	return riff.ResolvedAgent{}, fmt.Errorf("lookup deadline: %w", ctx.Err())
}

// operatorKickoff picks the text typed into the booted Host Operator agent.
func operatorKickoff(agent riff.ResolvedAgent) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return operatorKickoffFallback
	}
	path, ok := operatorSkillPlacement(home, agent.CLIName())
	if !ok || !operatorSkillOwned(path) {
		return operatorKickoffFallback
	}
	return riff.RenderSkillRef(agent.SkillPrefix, operatorKickoffPrompt)
}

// operatorDeliverFn is the delivery seam: production drives
// inject.DeliverWhenReady with the reconciled state reader merged into the
// caller's opts; tests substitute a recorder so the command path runs tmux-free.
var operatorDeliverFn = func(ctx context.Context, engine *inject.Engine, t inject.Tmux, server, paneID, text string, opts inject.ReadyOpts) (inject.Readiness, error) {
	opts.State = boundedPaneAgentState
	return inject.DeliverWhenReady(ctx, t, server, paneID, inject.Sanitize(text), inject.SendOpts{Submit: true, Unattended: true}, engine, opts)
}

// operatorShellCommand composes the pane's shell string: the bare launcher
// (the kickoff is typed after boot, never positional), with the
// charset-validated FAB_AGENT_WORKERS prefix scoped to the AGENT COMMAND ONLY
// when --workers is set — layer 1 of the composition, before the interactive
// wrap and the exec-shell tail.
func operatorShellCommand(launcher, workers string) string {
	if workers != "" {
		launcher = "FAB_AGENT_WORKERS=" + workers + " " + launcher
	}
	return riff.SkillPaneCommand(launcher, riff.StartPromptNone, "")
}

// validateOperatorDir gates --dir before any subprocess: the value must be an
// absolute path to an existing directory, and the error names the failed
// check.
func validateOperatorDir(dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("invalid --dir value %q: must be an absolute path", dir)
	}
	st, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("invalid --dir value %q: path does not exist: %v", dir, err)
	}
	if !st.IsDir() {
		return fmt.Errorf("invalid --dir value %q: not a directory", dir)
	}
	return nil
}

// kickoffReason maps a kickoff delivery failure to the closed reason token
// the kickoff: stderr line carries.
func kickoffReason(err error) string {
	switch {
	case errors.Is(err, inject.ErrParked):
		return "parked"
	case errors.Is(err, inject.ErrNarrow):
		return "narrow"
	case errors.Is(err, inject.ErrGone):
		return "gone"
	case errors.Is(err, inject.ErrNotReady), errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	default:
		return "send-error"
	}
}
