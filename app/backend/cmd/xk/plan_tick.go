package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"hexokit/internal/autopilot"
	"hexokit/internal/cron"
	"hexokit/internal/fabconfig"
	"hexokit/internal/hop"
	"hexokit/internal/operator"
	"hexokit/internal/planmachine"
	"hexokit/internal/tmux"
	"hexokit/internal/validate"

	"github.com/spf13/cobra"
)

// Shared host-level notification dedupe tracker for the daemon's operator loop.
var hostPlanNotifyDedupe = planmachine.NewNotifyDedupe()

// Test seams for `xk plan tick`.
var (
	planTickFn = planmachine.Tick
	planEnvFn  = defaultPlanMachineEnv
)

func newPlanTickCmd() *cobra.Command {
	var serverFlag string
	var dryRun bool
	var maxWorkers int
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "tick [<project-id-or-url>]",
		Short: "Run one deterministic state-machine pass (reconcile -> promote -> dispatch)",
		Long: `Run one pure, zero-LLM Plan Machine state-machine pass over a Linear Project:
reconcile GitHub PRs and ## Result handoffs, promote unblocked human decisions
to Needs Input, fail closed on Canceled blockers, and dispatch unblocked AI
leaves to the workspace Autopilot engine with depends_on: [].

With --dry-run, computes and prints every planned action without mutating
Linear or spawning any workspace tabs.`,
		Args: usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			argRef := ""
			if len(args) == 1 {
				argRef = args[0]
			}
			slug, server, err := resolvePlanProjectRef(cmd.Context(), argRef, serverFlag)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			env, err := planEnvFn(cmd.Context(), server, dryRun)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			res, err := planTickFn(cmd.Context(), env, slug, planmachine.TickOptions{
				DryRun:     dryRun,
				MaxWorkers: maxWorkers,
			})
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			if asJSON {
				return sink.Envelope(res, nil)
			}
			renderPlanTick(sink, res)
			return nil
		},
	}

	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server (default: current workspace)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview state transitions and dispatches without mutating Linear or spawning tabs")
	cmd.Flags().IntVar(&maxWorkers, "max-workers", planmachine.DefaultMaxWorkers, "Maximum concurrent AI tabs in this workspace")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit JSON envelope")
	return cmd
}

func renderPlanTick(sink outputSink, res planmachine.TickResult) {
	prefix := "tick"
	if res.DryRun {
		prefix = "tick (dry-run)"
	}
	sink.Dataf("%s %s (%s) on workspace %s — %d action(s)\n",
		prefix, res.ProjectName, res.ProjectSlug, optionalColumn(res.Workspace), len(res.Actions))
	for _, a := range res.Actions {
		key := a.IssueKey
		if key == "" {
			key = "-"
		}
		sink.Dataf("  %-14s %-8s %s\n", a.Kind, key, a.Detail)
	}
	if len(res.WaitingCapacity) > 0 {
		sink.Dataf("Waiting capacity: %s\n", strings.Join(res.WaitingCapacity, ", "))
	}
	if res.PlanComplete {
		sink.Dataf("State: PLAN COMPLETE (%d done)\n", len(res.Frontier.Done))
	} else if res.HITLQuiescent {
		sink.Dataf("State: HITL QUIESCENT (%d waiting on human · 0 AI running)\n", len(res.Frontier.HumanFrontier))
	}
	for _, w := range res.Warnings {
		sink.Notef("warning: %s\n", w)
	}
}

func defaultPlanMachineEnv(ctx context.Context, server string, dryRun bool) (planmachine.Env, error) {
	client, err := planClient()
	if err != nil {
		return planmachine.Env{}, err
	}
	statePath, err := operator.StatePathFor(server, operatorSocketPathFn(ctx, server))
	if err != nil {
		return planmachine.Env{}, fmt.Errorf("resolve operator state path: %w", err)
	}
	run := autopilot.ExecRunner{}
	apEnv := autopilot.Env{
		Server:    server,
		StatePath: statePath,
		Run:       run,
		Spawn:     autopilot.RiffSpawner{Server: server, Run: run},
		Panes:     autopilotPanes{server: server},
		Session: func(sCtx context.Context, repo string) (string, error) {
			session, _, _, err := resolveLandingSession(sCtx, "", server, repo)
			return strings.TrimPrefix(session, "="), err
		},
		DryRun: dryRun,
		Notify: func(nCtx context.Context, title, body string) { sendNotify(nCtx, title, body) },
	}

	return planmachine.Env{
		Linear:      client,
		Workspace:   server,
		ResolveRepo: func(rCtx context.Context, repoLabel, defaultRepo string) (string, error) {
			return resolvePlanRepoRoot(rCtx, server, repoLabel, defaultRepo)
		},
		HasFab: fabconfig.IsFabProject,
		QueueSnapshot: func(_ context.Context) ([]autopilot.QueueSnapshotItem, error) {
			return autopilot.SnapshotQueue(statePath)
		},
		Enqueue: func(eCtx context.Context, entries []autopilot.Entry, mode string) error {
			qOpts := autopilot.QueueOptions{
				Mode:    mode,
				ModeSet: mode != "",
			}
			if grp := resolvePlanQueueGroup(eCtx, server, entries); grp != "" {
				qOpts.Group = grp
				qOpts.GroupSet = true
			}
			_, err := autopilot.Enqueue(eCtx, apEnv, entries, qOpts, autopilotSettingsFn())
			return err
		},
		StepAutopilot: func(sCtx context.Context) error {
			_, err := autopilot.Step(sCtx, apEnv)
			return err
		},
		LivePanes: func(pCtx context.Context) (map[string]operator.PaneInfo, error) {
			return operator.SnapshotPanes(pCtx, server)
		},
		StampTab: func(tCtx context.Context, paneID, issueKey string) error {
			return tmux.SetWindowPlanIssue(tCtx, server, paneID, issueKey)
		},
		TabURL: func(uCtx context.Context, paneID string) string {
			return ""
		},
		PR:     planmachine.GHPRProbe{},
		Notify: func(nCtx context.Context, title, body string) { sendNotify(nCtx, title, body) },
		Dedupe: hostPlanNotifyDedupe,
		Wake: func(_ context.Context, reason string) {
			wakeWorkspacePlanLoop(server, reason)
		},
	}, nil
}

// resolvePlanQueueGroup picks the tmux group session for a Plan Machine
// Autopilot enqueue so fresh workspaces (like `xk mux new p2p`) auto-create
// the repo's landing session via RiffSpawner's EnsureSession path instead of
// failing when the session does not yet exist.
func resolvePlanQueueGroup(ctx context.Context, server string, entries []autopilot.Entry) string {
	if len(entries) == 0 || strings.TrimSpace(entries[0].Repo) == "" {
		return ""
	}
	session, _, _, err := resolveLandingSession(ctx, "", server, entries[0].Repo)
	if err == nil {
		if cleaned := strings.TrimPrefix(strings.TrimSpace(session), "="); cleaned != "" && validate.ValidateNewName(cleaned, "group") == "" {
			return cleaned
		}
	}
	base := filepath.Base(strings.TrimSpace(entries[0].Repo))
	if base != "" && base != "." && base != "/" && validate.ValidateNewName(base, "group") == "" {
		return base
	}
	return ""
}

// resolvePlanRepoRoot maps a Linear `repo:<name>` label (or project
// default_repo) through `internal/hop` (Constitution III — zero duplicate repo
// path config), falling back to the workspace's `@rk_srv_operator_root`.
func resolvePlanRepoRoot(ctx context.Context, server, repoLabel, defaultRepo string) (string, error) {
	want := strings.TrimSpace(repoLabel)
	if want == "" {
		want = strings.TrimSpace(defaultRepo)
	}
	if want != "" {
		if filepath.IsAbs(want) {
			return want, nil
		}
		if res, err := hop.NewClient().List(ctx); err == nil && res.Status == hop.StatusReady {
			for _, r := range res.Repos {
				if strings.EqualFold(r.Name, want) && r.Path != "" {
					return r.Path, nil
				}
			}
		}
	}
	if root, err := tmux.GetOperatorRoot(ctx, server); err == nil && strings.TrimSpace(root) != "" {
		return strings.TrimSpace(root), nil
	}
	if want != "" {
		return "", fmt.Errorf("repo %q not found in hop registry and workspace %q has no @rk_srv_operator_root", want, server)
	}
	return "", fmt.Errorf("no repo label on issue and workspace %q has no @rk_srv_operator_root", server)
}

// wakeWorkspacePlanLoop writes an operator wake marker so the daemon's next
// cron tick runs the bound workspace's Plan Machine pass. Fail-silent on disk
// errors so CLI write commands never stall.
func wakeWorkspacePlanLoop(server, reason string) {
	if strings.TrimSpace(server) == "" {
		return
	}
	norm, err := cron.NormalizeWakeReason(reason)
	if err != nil {
		norm = "plan"
	}
	dir, err := cronDirFn()
	if err != nil {
		return
	}
	if err := cron.EnsureDir(dir); err != nil {
		return
	}
	_ = cron.WriteWakeMarker(dir, server, norm, time.Now().UTC())
}

// runBoundWorkspacePlanTick is wired as operatorloop.PlanTickHook on the
// daemon. Unbound workspaces (no @rk_srv_plan_project) return immediately with
// zero Linear API calls.
func runBoundWorkspacePlanTick(ctx context.Context, server, _ string) (bool, error) {
	slug, err := planGetBindingFn(ctx, server)
	if err != nil || slug == "" {
		return false, nil
	}
	env, err := planEnvFn(ctx, server, false)
	if err != nil {
		slog.Warn("plan machine tick skipped", "server", server, "project", slug, "err", err)
		return false, err
	}
	res, err := planTickFn(ctx, env, slug, planmachine.TickOptions{})
	if err != nil {
		slog.Warn("plan machine tick failed", "server", server, "project", slug, "err", err)
		return false, err
	}
	if res.Changed {
		slog.Info("plan machine tick applied actions", "server", server, "project", slug, "actions", len(res.Actions), "hitl_quiescent", res.HITLQuiescent)
	}
	return res.Changed, nil
}
