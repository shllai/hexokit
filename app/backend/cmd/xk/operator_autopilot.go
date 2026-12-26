package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"hexokit/internal/autopilot"
	"hexokit/internal/cron"
	"hexokit/internal/operator"
	"hexokit/internal/settings"
	"hexokit/internal/tmux"

	"github.com/spf13/cobra"
)

// rk operator autopilot — the CLI door onto internal/autopilot, the
// deterministic queue engine. Runs and the operator chat call these verbs
// instead of executing git choreography from prose; the queue itself is the
// engine file's items, so there is no queue store to keep in sync.

const autopilotStdinCap = 1 << 20
const autopilotListCap = 20

var autopilotSettingsFn = func() string { return settings.Load().OperatorMergeMode }

// autopilotEnvFn builds a verb's engine environment; tests replace it so no
// tmux server, git remote or gh is reached.
var autopilotEnvFn = func(cmd *cobra.Command, by string, dry bool) (autopilot.Env, error) {
	server, path, err := operatorStateTarget(cmd)
	if err != nil {
		return autopilot.Env{}, err
	}
	run := autopilot.ExecRunner{}
	return autopilot.Env{
		Server: server, StatePath: path, Run: run,
		Spawn: autopilot.RiffSpawner{Server: server, Run: run},
		Panes: autopilotPanes{server: server}, HostPaneCwds: hostPaneCwds,
		Session: func(ctx context.Context, repo string) (string, error) {
			session, _, _, err := resolveLandingSession(ctx, "", server, repo)
			return strings.TrimPrefix(session, "="), err
		},
		DryRun: dry,
		Notify: func(ctx context.Context, title, body string) { sendNotify(ctx, title, body) },
		ReportPlanDone: func(_ context.Context, ev autopilot.PlanDone) error {
			dir, err := cronDirFn()
			if err != nil {
				return err
			}
			return cron.AppendEvent(dir, server, cron.Event{
				ID: ev.ID, Kind: cron.EventPlanDone, Group: ev.Group, Items: ev.Items, PRs: ev.PRs,
			})
		},
	}, nil
}

// hostPaneCwds lists the working directory of every pane of every tmux server.
// One unreadable server is an error: a pane there could be the one that matters.
func hostPaneCwds(ctx context.Context) ([]string, error) {
	servers, err := tmux.ListServersStrict(ctx)
	if err != nil {
		return nil, err
	}
	var cwds []string
	for _, server := range servers {
		panes, err := operator.SnapshotPanes(ctx, server)
		if err != nil {
			return nil, fmt.Errorf("panes of tmux server %s: %w", server, err)
		}
		for _, p := range panes {
			cwds = append(cwds, p.Cwd)
		}
	}
	return cwds, nil
}

// autopilotPanes is the production pane view: the operator's pane snapshot
// (with each pane's derived fab change) and a pane's process id.
type autopilotPanes struct{ server string }

func (p autopilotPanes) PID(ctx context.Context, pane string) (int, error) {
	return tmux.PanePIDCtx(ctx, pane, p.server)
}

func (p autopilotPanes) Snapshot(ctx context.Context) (map[string]operator.PaneInfo, error) {
	return operator.SnapshotPanes(ctx, p.server)
}

func newOperatorAutopilotCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "autopilot",
		Short: "Run operator queues: readiness, spawn, respawn, completion",
		Long: `Run operator attempts deterministically. Every verb re-reads the host-level
operator state.yaml, acts, and writes back under a lock, so nothing is held in
memory and a fresh run picks up exactly where the last one stopped.

Each pass observes the workspace's attempts, derives a status per attempt, picks
at most one rule row per attempt (Q1-Q5), and executes the chosen actions in
order. step --dry-run prints the chosen rows and runs nothing.

Verbs: queue, step, stop, status, rm, resume, pause. Attempt state and inline
PR tracking live directly in $XDG_STATE_HOME/hexokit/operator/state.yaml.
Escalations become by: run notes and xk notify calls. Only status is a pure read
(defaulting to all workspaces when -L is omitted). Mutating verbs require
-L/--server when run outside a workspace pane or inside rk-daemon.

Every writing verb takes a per-workspace pass lock (pass-<ws>.lock) for the
intent write and following pass. A second one that finds the lock held writes
nothing and reports busy. Step, stop, rm, resume and pause exit 0 on busy;
queue exits 1 without queueing and asks for a retry. status takes no lock.

Standalone multi-step depends_on queues are retired per decision D2: use Linear
Plan Machine blocks edges for multi-step DAGs, and needs_code_from +
stack_strategy for code inheritance.

Merge modes (--mode, or the operator.merge_mode setting) shape how an item is
spawned and tell the operator its merge authority:
  cherry-pick-ladder  PRs stand on base; needs_code_from cherry-picked in;
                      operator merges only on the user's word
  stacked-prs         stacked PRs; needs_code_from used as base;
                      operator merges only on the user's word
  merge-auto          independent PRs based on default branch; operator
                      merges green PRs without asking`,
		Example: `  echo '[{"id":"ab12","repo":"/src/app","change":"ab12"}]' | xk operator autopilot queue
  xk operator autopilot step --json
  xk operator autopilot status`,
		Args: usageArgs(cobra.NoArgs),
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}

	queueCmd := &cobra.Command{
		Use:   "queue [--mode <mode>] [--group <name>] [--dry-run] [--all] [--json] < entries.json",
		Short: "Persist pending attempts in state.yaml from JSON entries on stdin",
		Long: `Persist one or more pending attempts in state.yaml under the workspace pass
lock, then run one pass. If another pass holds the lock, nothing is written:
print "busy: another autopilot pass is running on this server; queue not
written, retry" and exit 1. A --dry-run takes no lock and writes nothing.
Entries arrive as a JSON array on stdin:

  [
    {"id": "ab12", "repo": "/src/app", "change": "ab12"},
    {"id": "fix-login", "repo": "/src/web", "task": "fix login after password reset"},
    {"id": "deps", "repo": "/src/loom", "task": "bump deps", "plain": true, "base": "eng-v2"}
  ]

Standalone depends_on queues are retired per decision D2: any non-empty
depends_on is rejected with exit 2 pointing to Linear Plan Machine blocks edges.
Code inheritance uses needs_code_from + stack_strategy.

The mode resolves as --mode, then the operator.merge_mode setting, then
cherry-pick-ladder, and is stamped on every item; the receipt prints it as
"mode: <name> (flag|setting|default)". An invalid setting value is an error,
never a silent fallback.

--group <name> puts every item of this call in one tmux session, a group: each
spawn and respawn opens its agent window there, and status shows it. The name
must be a valid new session name (no spaces, ':' or '.') and may not start
with _rk-; it is checked before anything is written, also under --dry-run.

Flags:
  --mode          merge mode: cherry-pick-ladder, stacked-prs, merge-auto
  --group         tmux session (group) every item spawns into
  --dry-run       validate and report without writing
  -L, --server    tmux server (default: the caller's own server from $TMUX)
  --all           show every entry (human lists default to 20 entries each)
  --json          complete machine-readable envelope on stdout

Examples:
  echo '[{"id":"ab12","repo":"/src/app","change":"ab12"}]' | xk operator autopilot queue
  xk operator autopilot queue --mode stacked-prs < queue.json
  xk operator autopilot queue --group operator-triggers < queue.json

Exit codes:
  0  queued
  1  operational failure (another pass holds the lock; queue not written,
     state file busy or unreadable, a state write failed)
  2  usage error (bad entries, id already tracked, non-empty depends_on,
                  invalid mode or setting, invalid group, relative or non-git
                  repo, plain with a change or stop_stage, invalid base)`,
		Args:         usageArgs(cobra.NoArgs),
		SilenceUsage: true,
		RunE:         runAutopilotQueue,
	}

	stepCmd := &cobra.Command{
		Use:   "step [--dry-run] [--all] [--json]",
		Short: "Advance workspace attempts one idempotent pass",
		Long: `Run one pass over the workspace's attempts in state.yaml: observe, derive each
attempt's status, pick at most one rule row per attempt (Q1-Q5), and execute
the chosen actions. An attempt whose completion is observed is recorded done; a
pending attempt is spawned; a dead pane is respawned once. No call waits for CI
or a merge; call step again later.

When an attempt is done, step records its branch's open PR inline on the
attempt's pr field in every mode. Merge-auto sets merge guidance;
cherry-pick-ladder and stacked-prs set watch guidance for routing conflicts and
red checks. The operator run handles PR actions.

step takes the per-workspace pass lock (a --dry-run does not). If another pass
holds it, step does nothing, prints "busy" and exits 0.

The output lists actions taken (spawned, respawned, cherry-picked, paused, done,
pr-tracked, removed, resumed) and escalations. The engine writes each escalation as a by: run note and sends xk notify once per dedupe key.
--dry-run reads but changes nothing: it lists each chosen row as
"dry-run: <action> <item> (<row>)", for example "dry-run: spawn ab12 (Q2)".

Flags:
  --dry-run       report the plan without side effects
  -L, --server    tmux server (default: the caller's own server from $TMUX)
  --all           show every entry (human lists default to 20 entries each)
  --json          complete machine-readable envelope on stdout

Examples:
  xk operator autopilot step
  xk operator autopilot step --dry-run --json

Exit codes:
  0  stepped (with or without actions or escalations), or busy
  1  operational failure (state file busy or unreadable, tmux pane snapshot
     failed, a state write failed)
  2  usage error`,
		Args:         usageArgs(cobra.NoArgs),
		SilenceUsage: true,
		RunE:         runAutopilotStep,
	}

	stopCmd := &cobra.Command{
		Use:   "stop [--all] [--json]",
		Short: "Pause every unspawned queue item",
		Long: `Global user stop: pause every unspawned, unfinished queue item so a later step
does not spawn it, then run one pass. Live panes are left untouched, and no PR is
read or changed. Use xk operator autopilot resume <id> to release an item.

stop takes the per-server pass lock. If another pass holds it, stop does
nothing, prints "busy" and exits 0.

Flags:
  -L, --server    tmux server (default: the caller's own server from $TMUX)
  --all           show every entry (human lists default to 20 entries each)
  --json          complete machine-readable envelope on stdout

Examples:
  xk operator autopilot stop

Exit codes:
  0  stopped, or busy
  1  operational failure (state file busy or unreadable, a state write failed)
  2  usage error`,
		Args:         usageArgs(cobra.NoArgs),
		SilenceUsage: true,
		RunE:         runAutopilotStop,
	}

	statusCmd := &cobra.Command{
		Use:   "status [--all] [--json]",
		Short: "Show workspace attempts with their derived status",
		Long: `Attempt view: per item the derived status (done, paused, skipped, pending,
spawn-unknown, spawned, dead), mode, repo and branch. Status writes nothing,
takes no pass lock and reports no escalations.

Statuses are derived by the same observe and derive stages as step, so status
makes read-only GitHub calls for plain-agent PR readiness and the Queue
Completion Summary (shown when every attempt is done). If a gh lookup fails,
the failures are printed as plain text, nothing else is listed in the human
view, and the command exits 1; with --json the envelope reports ok:false with
that error and still carries the items it derived.

Flags:
  -L, --server    tmux server (default: the caller's own server from $TMUX)
  --all           show every entry (human lists default to 20 entries each)
  --json          complete machine-readable envelope on stdout (items carry
                  state, mode, task, change, stop_stage and group)

Examples:
  xk operator autopilot status
  xk operator autopilot status --json

Exit codes:
  0  listed (an absent state file lists nothing)
  1  operational failure (state file unreadable, a gh lookup failed)
  2  usage error`,
		Args:         usageArgs(cobra.NoArgs),
		SilenceUsage: true,
		RunE:         runAutopilotStatus,
	}

	cmd.PersistentFlags().StringP("server", "L", "", "tmux workspace (required for mutations outside a workspace pane; status defaults to all workspaces)")

	f := queueCmd.Flags()
	f.String("mode", "", "merge mode: "+strings.Join(operator.MergeModes, ", ")+" (default: the operator.merge_mode setting, else cherry-pick-ladder)")
	f.String("group", "", "tmux session every item spawns into (created when absent, joined when present; a valid new session name not starting with _rk-)")
	f.Bool("dry-run", false, "validate and report without writing")
	f.Bool("json", false, "emit the machine-readable envelope (exactly one JSON document on stdout)")

	f = stepCmd.Flags()
	f.Bool("dry-run", false, "report the plan without side effects")
	f.Bool("json", false, "emit the machine-readable envelope (exactly one JSON document on stdout)")

	stopCmd.Flags().Bool("json", false, "emit the machine-readable envelope (exactly one JSON document on stdout)")
	statusCmd.Flags().Bool("json", false, "emit the machine-readable envelope (exactly one JSON document on stdout)")
	removeCmd := newOperatorAutopilotRemoveCmd()
	resumeCmd := newOperatorAutopilotResumeCmd()
	pauseCmd := newOperatorAutopilotPauseCmd()
	removeCmd.Flags().Bool("json", false, "emit the machine-readable envelope (exactly one JSON document on stdout)")
	resumeCmd.Flags().Bool("json", false, "emit the machine-readable envelope (exactly one JSON document on stdout)")
	pauseCmd.Flags().Bool("json", false, "emit the machine-readable envelope (exactly one JSON document on stdout)")

	for _, c := range []*cobra.Command{queueCmd, stepCmd, stopCmd, statusCmd, removeCmd, resumeCmd, pauseCmd} {
		c.Flags().Bool("all", false, "show every list entry (default: 20 per human list; JSON is always complete)")
	}

	cmd.AddCommand(queueCmd, stepCmd, stopCmd, removeCmd, resumeCmd, pauseCmd, statusCmd)
	return cmd
}

// autopilotError maps an engine error onto the exit classes: a caller mistake
// is usage (2), everything else operational (1).
func autopilotError(err error) error {
	var inv *autopilot.InvalidError
	if errors.As(err, &inv) {
		return usageError(err)
	}
	return operatorTrackError(err)
}

// autopilotFinish writes a verb's outcome: the envelope under --json, else the
// human rendering.
func autopilotFinish(cmd *cobra.Command, result any, render func(outputSink), err error) error {
	err = autopilotError(err)
	asJSON, _ := cmd.Flags().GetBool("json")
	sink := newSink(cmd)
	if asJSON {
		return sink.Envelope(result, err)
	}
	if err != nil {
		return err
	}
	render(sink)
	return nil
}

func runAutopilotQueue(cmd *cobra.Command, args []string) error {
	dry, _ := cmd.Flags().GetBool("dry-run")
	mode, _ := cmd.Flags().GetString("mode")
	group, _ := cmd.Flags().GetString("group")
	raw, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), autopilotStdinCap+1))
	if err != nil {
		return autopilotFinish(cmd, nil, nil, fmt.Errorf("read entries from stdin: %w", err))
	}
	if len(raw) > autopilotStdinCap {
		return autopilotFinish(cmd, nil, nil, usageError(fmt.Errorf("queue entries exceed the %d-byte stdin limit", autopilotStdinCap)))
	}
	entries, err := autopilot.ParseEntries(raw)
	if err != nil {
		return autopilotFinish(cmd, nil, nil, err)
	}
	env, err := autopilotEnvFn(cmd, operator.ByRun, dry)
	if err != nil {
		return autopilotFinish(cmd, nil, nil, err)
	}
	rec, err := autopilot.Enqueue(operatorTrackContext(cmd), env, entries, autopilot.QueueOptions{Mode: mode, ModeSet: cmd.Flags().Changed("mode"), Group: group, GroupSet: cmd.Flags().Changed("group")}, autopilotSettingsFn())
	return autopilotFinish(cmd, rec, func(s outputSink) {
		s.Dataf("mode: %s (%s)\n", rec.Mode, rec.Source)
		if rec.Group != "" {
			s.Dataf("group: %s\n", rec.Group)
		}
		verb := "queued"
		if rec.DryRun {
			verb = "would queue"
		}
		for _, id := range rec.Items[:autopilotShown(cmd, len(rec.Items))] {
			s.Dataf("%s %s\n", verb, id)
		}
		autopilotListTotal(s, "items", len(rec.Items), autopilotShown(cmd, len(rec.Items)))
		for _, m := range rec.Misfits[:autopilotShown(cmd, len(rec.Misfits))] {
			s.Dataf("%s\n", m)
		}
		autopilotListTotal(s, "misfits", len(rec.Misfits), autopilotShown(cmd, len(rec.Misfits)))
		if len(rec.Actions)+len(rec.Escalations) > 0 {
			renderStep(cmd, s, &autopilot.StepResult{Actions: rec.Actions, Escalations: rec.Escalations})
		}
	}, err)
}

func renderStep(cmd *cobra.Command, s outputSink, res *autopilot.StepResult) {
	if res.Busy {
		s.Dataf("busy: another autopilot pass is running on this server; retry later\n")
		return
	}
	prefix := ""
	if res.DryRun {
		prefix = "dry-run: "
	}
	for _, a := range res.Actions[:autopilotShown(cmd, len(res.Actions))] {
		line := prefix + a.Kind + " " + a.Item
		if a.Detail != "" {
			line += " " + a.Detail
		}
		s.Dataf("%s\n", line)
	}
	autopilotListTotal(s, "actions", len(res.Actions), autopilotShown(cmd, len(res.Actions)))
	for _, e := range res.Escalations[:autopilotShown(cmd, len(res.Escalations))] {
		s.Dataf("escalate %s: %s\n", e.Item, e.Reason)
	}
	autopilotListTotal(s, "escalations", len(res.Escalations), autopilotShown(cmd, len(res.Escalations)))
	if len(res.Actions)+len(res.Escalations) == 0 {
		s.Dataf("%snothing to do\n", prefix)
	}
}

func runAutopilotStep(cmd *cobra.Command, args []string) error {
	dry, _ := cmd.Flags().GetBool("dry-run")
	env, err := autopilotEnvFn(cmd, operator.ByRun, dry)
	if err != nil {
		return autopilotFinish(cmd, nil, nil, err)
	}
	res, err := autopilot.Step(operatorTrackContext(cmd), env)
	return autopilotFinish(cmd, res, func(s outputSink) { renderStep(cmd, s, res) }, err)
}

func runAutopilotStop(cmd *cobra.Command, args []string) error {
	env, err := autopilotEnvFn(cmd, operator.ByChat, false)
	if err != nil {
		return autopilotFinish(cmd, nil, nil, err)
	}
	res, err := autopilot.Stop(operatorTrackContext(cmd), env)
	return autopilotFinish(cmd, res, func(s outputSink) { renderStep(cmd, s, res) }, err)
}

func runAutopilotStatus(cmd *cobra.Command, args []string) error {
	ws, explicit, err := operatorOptionalWorkspace(cmd)
	if err != nil {
		return autopilotFinish(cmd, nil, nil, err)
	}
	ctx := operatorTrackContext(cmd)
	var res autopilot.StatusResult
	if explicit {
		if ws == "" {
			return autopilotFinish(cmd, nil, nil, usageError(errors.New("pass -L <workspace> to select a target workspace")))
		}
		env, envErr := autopilotEnvFn(cmd, operator.ByChat, false)
		if envErr != nil {
			return autopilotFinish(cmd, nil, nil, envErr)
		}
		res, err = autopilot.Status(ctx, env)
	} else {
		path, pathErr := operator.HostStatePath()
		if pathErr != nil {
			return autopilotFinish(cmd, nil, nil, pathErr)
		}
		res, err = autopilot.StatusHost(ctx, path, func(workspace string) (autopilot.Env, error) {
			wsCmd := &cobra.Command{}
			wsCmd.SetContext(ctx)
			wsCmd.Flags().StringP("server", "L", workspace, "")
			_ = wsCmd.Flags().Set("server", workspace)
			return autopilotEnvFn(wsCmd, operator.ByChat, false)
		})
	}
	return autopilotFinish(cmd, res, func(s outputSink) {
		for _, it := range res.Items[:autopilotShown(cmd, len(res.Items))] {
			line := fmt.Sprintf("%s · %s · %s · %s", it.ID, it.State, it.Mode, it.Repo)
			if !explicit && it.Workspace != "" {
				line = fmt.Sprintf("[%s] %s", it.Workspace, line)
			}
			if it.Branch != "" {
				line += " · " + it.Branch
			}
			if it.Plain {
				line += " · plain"
			}
			if it.Base != "" {
				line += " · base " + it.Base
			}
			if it.Group != "" {
				line += " · group " + it.Group
			}
			s.Dataf("%s\n", line)
		}
		autopilotListTotal(s, "items", len(res.Items), autopilotShown(cmd, len(res.Items)))
		if len(res.Items) == 0 {
			s.Dataf("no queue\n")
		}
		if res.Summary != "" {
			s.Dataf("\nQueue complete. %d PRs ready for review:\n", len(res.SummaryItems))
			for _, line := range res.SummaryItems[:autopilotShown(cmd, len(res.SummaryItems))] {
				s.Dataf("%s\n", line)
			}
			autopilotListTotal(s, "review PRs", len(res.SummaryItems), autopilotShown(cmd, len(res.SummaryItems)))
			s.Dataf("Merge per-repo: %s. Or ask me to merge all.\n", strings.Join(res.MergeOrder[:autopilotShown(cmd, len(res.MergeOrder))], ", "))
			autopilotListTotal(s, "repos", len(res.MergeOrder), autopilotShown(cmd, len(res.MergeOrder)))
		}
	}, err)
}

func autopilotShown(cmd *cobra.Command, total int) int {
	all, _ := cmd.Flags().GetBool("all")
	if all || total <= autopilotListCap {
		return total
	}
	return autopilotListCap
}

func autopilotListTotal(s outputSink, label string, total, shown int) {
	if total == 0 {
		return
	}
	if shown < total {
		s.Dataf("%s: %d total; showing %d (cap %d), %d omitted; use --all to show all\n", label, total, shown, autopilotListCap, total-shown)
	} else {
		s.Dataf("%s: %d total\n", label, total)
	}
}
