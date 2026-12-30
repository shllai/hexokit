package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"hexokit/api"
	"hexokit/internal/autopilot"
	"hexokit/internal/fabconfig"
	"hexokit/internal/hop"
	"hexokit/internal/linear"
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
	planTickFn     = planmachine.Tick
	planEnvFn      = defaultPlanMachineEnv
	hostWakePathFn = operator.HostWakePath
)

type planTickHint struct {
	Account string
	Ref     string
}

type planTickHintKey struct{}

func withPlanTickHint(ctx context.Context, hint planTickHint) context.Context {
	return context.WithValue(ctx, planTickHintKey{}, hint)
}

func planTickHintFromContext(ctx context.Context) planTickHint {
	if h, ok := ctx.Value(planTickHintKey{}).(planTickHint); ok {
		return h
	}
	return planTickHint{}
}

func newPlanTickCmd() *cobra.Command {
	var serverFlag string
	var accountFlag string
	var dryRun bool
	var maxWorkers int
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "tick [<project-id-or-url>]",
		Short: "Run one deterministic state-machine pass (reconcile -> promote -> dispatch)",
		Long: `Run one pure, zero-LLM Plan Machine state-machine pass over a Linear Project:
reconcile GitHub PRs and ## Result handoffs, promote unblocked human decisions
to Needs Input, fail closed on Canceled blockers, and dispatch unblocked AI
leaves to the host Autopilot engine in state.yaml.

With --dry-run, computes and prints every planned action without mutating
Linear or spawning any workspace tabs.`,
		Args: usageArgs(cobra.MaximumNArgs(1)),
		RunE: func(cmd *cobra.Command, args []string) error {
			sink := newSink(cmd)
			acct, err := validateAccountFlag(accountFlag)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			argRef := ""
			if len(args) == 1 {
				argRef = args[0]
			}
			slug, server, err := resolvePlanProjectRef(cmd.Context(), argRef, serverFlag)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			tickCtx := withPlanTickHint(cmd.Context(), planTickHint{Account: acct, Ref: slug})
			env, err := planEnvFn(tickCtx, server, dryRun)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			res, err := planTickFn(tickCtx, env, linear.ExtractProjectSlug(slug), planmachine.TickOptions{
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
	cmd.Flags().StringVar(&accountFlag, "account", "", "Target connected Linear org slug")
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
	if res.Skipped {
		sink.Dataf("%s %s (%s) on workspace %s — skipped: %s\n",
			prefix, res.ProjectName, res.ProjectSlug, optionalColumn(res.Workspace), res.SkipReason)
		return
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

func daemonAwarePlanLinearClientForRef(ctx context.Context, explicitOrg, projectRef string) (planmachine.LinearClient, error) {
	if daemonPlanRouterFn != nil {
		router, err := daemonPlanRouterFn()
		if err != nil {
			return nil, err
		}
		if router != nil {
			_, _, client, err := router.ResolveProjectClient(ctx, explicitOrg, projectRef)
			return client, err
		}
	}
	if daemonPlanCacheFn != nil {
		hc := daemonPlanCacheFn()
		if hc != nil {
			client, err := planClientWithOptions(linear.WithRateLimitGovernor(hc.Governor()))
			if err != nil {
				return nil, err
			}
			return linear.NewCachedClient(hc, client), nil
		}
	}
	_, _, client, err := planClientForProject(ctx, explicitOrg, projectRef)
	return client, err
}

func defaultPlanMachineEnv(ctx context.Context, server string, dryRun bool) (planmachine.Env, error) {
	hint := planTickHintFromContext(ctx)
	targetRef := hint.Ref
	if targetRef == "" {
		targetRef, _ = planGetBindingFn(ctx, server)
	}
	linearClient, err := daemonAwarePlanLinearClientForRef(ctx, hint.Account, targetRef)
	if err != nil {
		return planmachine.Env{}, err
	}
	statePath, err := operator.HostStatePath()
	if err != nil {
		return planmachine.Env{}, fmt.Errorf("resolve operator state path: %w", err)
	}
	run := autopilot.ExecRunner{}
	apEnv := autopilot.Env{
		Server:       server,
		StatePath:    statePath,
		Run:          run,
		Spawn:        autopilot.RiffSpawner{Server: server, Run: run},
		Panes:        autopilotPanes{server: server},
		HostPaneCwds: hostPaneCwds,
		Session: func(_ context.Context, repo string) (string, error) {
			if grp := planRepoGroup(repo); grp != "" {
				return grp, nil
			}
			return server, nil
		},
		DryRun: dryRun,
		Notify: func(nCtx context.Context, title, body string) { sendNotify(nCtx, title, body) },
	}

	selfID := resolveLocalHostIdentity(ctx)
	return planmachine.Env{
		Linear:     linearClient,
		Workspace:  server,
		SelfHost:   selfID.ownerHostName(),
		IsSelfHost: selfID.matchesOwnerHost,
		ResolveRepo: func(rCtx context.Context, repoLabel, defaultRepo string) (string, error) {
			return planmachine.ResolveRepoRoot(rCtx, planmachine.RepoSources{
				ListRepos:    hop.NewClient().List,
				OperatorRoot: tmux.GetOperatorRoot,
			}, server, repoLabel, defaultRepo)
		},
		HasFab: fabconfig.IsFabProject,
		QueueSnapshot: func(_ context.Context) ([]autopilot.QueueSnapshotItem, error) {
			return autopilot.SnapshotQueue(statePath, server)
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
		PlanTabs: func(tCtx context.Context) ([]tmux.PlanIssueWindow, error) {
			return tmux.ListPlanIssueWindows(tCtx, server)
		},
		StampTab: func(tCtx context.Context, paneID, issueKey string) error {
			return tmux.SetWindowPlanIssue(tCtx, server, paneID, issueKey)
		},
		TabURL: func(uCtx context.Context, paneID string) string {
			return ""
		},
		PR: planmachine.GHPRProbe{},
		CheckDead: func(dCtx context.Context, itemID string) error {
			return autopilot.CheckDead(dCtx, apEnv, itemID)
		},
		DropDead: func(dCtx context.Context, itemID string) (autopilot.Leftover, error) {
			return autopilot.RemoveDead(dCtx, apEnv, itemID)
		},
		CheckRetryable: func(dCtx context.Context, itemID string) error {
			return autopilot.CheckRetryable(dCtx, apEnv, itemID)
		},
		DropRetryable: func(dCtx context.Context, itemID string) (autopilot.Leftover, error) {
			return autopilot.RemoveRetryable(dCtx, apEnv, itemID)
		},
		Notify: func(nCtx context.Context, title, body, link string) { sendNotifyWithURL(nCtx, title, body, link) },
		Dedupe: hostPlanNotifyDedupe,
		Wake: func(_ context.Context, reason string) {
			wakeWorkspacePlanLoop(server, reason)
		},
	}, nil
}

// resolvePlanQueueGroup picks the tmux group session for a Plan Machine
// Autopilot enqueue directly from the target repo's basename (e.g. "hexokit").
// It deliberately does NOT call resolveLandingSession, which inspects the
// caller's own $TMUX session and would leak "rk-daemon" when invoked from
// inside `xk serve`'s operator loop. Passing a valid group enables
// RiffSpawner's EnsureSessionOnServer path on fresh workspaces.
func resolvePlanQueueGroup(_ context.Context, _ string, entries []autopilot.Entry) string {
	if len(entries) == 0 {
		return ""
	}
	return planRepoGroup(entries[0].Repo)
}

func planRepoGroup(repo string) string {
	base := filepath.Base(strings.TrimSpace(repo))
	if base != "" && base != "." && base != "/" && validate.ValidateNewName(base, "group") == "" {
		return base
	}
	return ""
}

// wakeWorkspacePlanLoop writes a trigger into operator/host.wake so the
// host operator loop runs the bound workspace's Plan Machine pass. Fail-silent
// on disk errors so CLI write commands never stall.
func wakeWorkspacePlanLoop(server, reason string) {
	if strings.TrimSpace(server) == "" {
		return
	}
	norm, err := operator.NormalizeWakeReason(reason)
	if err != nil {
		norm = "plan"
	}
	wakePath, err := hostWakePathFn()
	if err != nil {
		return
	}
	_ = operator.WriteHostWake(wakePath, server, norm, time.Now().UTC())
}

// daemonPlanRouterFn, set by `xk serve`, returns the daemon's shared
// *linear.MultiHostCache so PlanTick, HostLoop, and planWatcher share per-org
// PlanGraphs, TeamSchemas, batched probes, and RateLimitGovernors.
var daemonPlanRouterFn func() (*linear.MultiHostCache, error)

// daemonPlanCacheFn, set by `xk serve`, returns the daemon's shared
// *linear.HostCache for single-account legacy fallback paths.
var daemonPlanCacheFn func() *linear.HostCache

// planTickChangedFn, set by `xk serve`, drops the daemon's cached plan and
// tells clients to refetch after a tick wrote to Linear.
var planTickChangedFn = func(slug string) {}

// servePlanLinear builds the plan API's client from the currently stored
// credentials (env, OAuth, or key file) wired to the host's shared governor.
func servePlanLinear() (api.PlanLinear, error) {
	var opts []linear.ClientOption
	if daemonPlanCacheFn != nil {
		if hc := daemonPlanCacheFn(); hc != nil {
			opts = append(opts, linear.WithRateLimitGovernor(hc.Governor()))
		}
	}
	return planClientWithOptions(opts...)
}

// batchProbeBoundPlans runs one batched aliased revision probe per account
// across all due bound projects before HostLoop dispatches individual PlanTick
// passes, and decides which bound plans need a PlanTick on this pass.
func batchProbeBoundPlans(ctx context.Context, projectRefs []string, forcedRefs map[string]bool) map[string]bool {
	shouldTick := make(map[string]bool, len(projectRefs))
	normalizedForced := make(map[string]bool, len(forcedRefs))
	for ref, v := range forcedRefs {
		if v {
			normalizedForced[linear.ExtractProjectSlug(ref)] = true
		}
	}

	if daemonPlanRouterFn != nil {
		router, err := daemonPlanRouterFn()
		if err != nil || router == nil {
			for _, ref := range projectRefs {
				shouldTick[ref] = true
			}
			return shouldTick
		}
		store, serr := planAccountStore()
		if serr == nil {
			if accs, _, lerr := store.ListAccounts(); lerr == nil && len(accs) == 0 {
				return shouldTick
			}
		}

		byAcct := map[string][]string{}
		rawBySlug := map[string][]string{}
		forceByAcct := map[string]map[string]bool{}
		for _, rawRef := range projectRefs {
			acct, parsed, rerr := router.ResolveProjectAccount(ctx, "", rawRef)
			if rerr != nil {
				slog.Warn("plan machine batch probe account resolve failed", "project", rawRef, "err", rerr)
				if forcedRefs[rawRef] || normalizedForced[linear.ExtractProjectSlug(rawRef)] {
					shouldTick[rawRef] = true
				}
				continue
			}
			slug := parsed.SlugID
			byAcct[acct] = append(byAcct[acct], slug)
			rawBySlug[acct+":"+slug] = append(rawBySlug[acct+":"+slug], rawRef)
			if forcedRefs[rawRef] || normalizedForced[slug] {
				if forceByAcct[acct] == nil {
					forceByAcct[acct] = map[string]bool{}
				}
				forceByAcct[acct][slug] = true
			}
		}

		for acct, acctRefs := range byAcct {
			hc, cerr := router.CacheFor(acct)
			if cerr != nil {
				for _, slug := range acctRefs {
					for _, rawRef := range rawBySlug[acct+":"+slug] {
						shouldTick[rawRef] = true
					}
				}
				continue
			}
			outcomes := hc.ProbeBatch(ctx, acctRefs, linear.ProbeBatchOptions{
				ForceRefs: forceByAcct[acct],
			})
			for _, slug := range acctRefs {
				out := outcomes[slug]
				if out.Err != nil {
					slog.Warn("plan machine batch probe failed", "account", acct, "project", slug, "err", out.Err)
				}
				if out.Err == nil && out.Graph != nil {
					router.IndexGraph(acct, out.Graph)
				}
				for _, rawRef := range rawBySlug[acct+":"+slug] {
					if forcedRefs[rawRef] || normalizedForced[slug] || out.Changed || out.Tier == linear.PollTierActive {
						shouldTick[rawRef] = true
					}
				}
			}
		}
		return shouldTick
	}

	if daemonPlanCacheFn == nil {
		for _, ref := range projectRefs {
			shouldTick[ref] = true
		}
		return shouldTick
	}
	hc := daemonPlanCacheFn()
	if hc == nil {
		for _, ref := range projectRefs {
			shouldTick[ref] = true
		}
		return shouldTick
	}
	// Verify credentials exist before probing so an unconfigured host stays silent.
	if _, err := servePlanLinear(); err != nil {
		return shouldTick
	}

	outcomes := hc.ProbeBatch(ctx, projectRefs, linear.ProbeBatchOptions{
		ForceRefs: normalizedForced,
	})
	for _, ref := range projectRefs {
		key := linear.ExtractProjectSlug(ref)
		out := outcomes[key]
		if out.Err != nil {
			slog.Warn("plan machine batch probe failed", "project", ref, "err", out.Err)
		}
		if forcedRefs[ref] || normalizedForced[key] || out.Changed || out.Tier == linear.PollTierActive {
			shouldTick[ref] = true
		}
	}
	return shouldTick
}

// planTickGates holds one single-slot channel per workspace.
var planTickGates sync.Map

// lockPlanTick waits until no other tick of this workspace runs in the process.
// Two at once can claim one Ready issue: the second Enqueue fails on the
// duplicate id and its rollback moves a running issue back to Ready.
func lockPlanTick(ctx context.Context, server string) (unlock func(), err error) {
	v, _ := planTickGates.LoadOrStore(server, make(chan struct{}, 1))
	gate := v.(chan struct{})
	select {
	case gate <- struct{}{}:
		return func() { <-gate }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for the running plan tick: %w", ctx.Err())
	}
}

// kickBoundWorkspacePlanTick is the daemon's tick after a human write. The tick
// logs its own failures, and the wake marker covers a lost one.
func kickBoundWorkspacePlanTick(ctx context.Context, server string) {
	_, _ = runBoundWorkspacePlanTick(ctx, server, "")
}

// runBoundWorkspacePlanTick is wired into operatorloop.HostLoop on the
// daemon. Unbound workspaces (no @rk_srv_plan_project) return immediately with
// zero Linear API calls.
func runBoundWorkspacePlanTick(ctx context.Context, server, _ string) (bool, error) {
	slug, err := planGetBindingFn(ctx, server)
	if err != nil || slug == "" {
		return false, nil
	}
	unlock, err := lockPlanTick(ctx, server)
	if err != nil {
		slog.Warn("plan machine tick skipped", "server", server, "project", slug, "err", err)
		return false, err
	}
	defer unlock()
	tickCtx := withPlanTickHint(ctx, planTickHint{Ref: slug})
	env, err := planEnvFn(tickCtx, server, false)
	if err != nil {
		slog.Warn("plan machine tick skipped", "server", server, "project", slug, "err", err)
		return false, err
	}
	res, err := planTickFn(tickCtx, env, linear.ExtractProjectSlug(slug), planmachine.TickOptions{})
	if err != nil {
		slog.Warn("plan machine tick failed", "server", server, "project", slug, "err", err)
		return false, err
	}
	for _, warning := range res.Warnings {
		slog.Warn("plan machine tick warning", "server", server, "project", slug, "warning", warning)
	}
	if res.Skipped {
		slog.Info("plan machine tick skipped (owned by another host)", "server", server, "project", slug, "owner_host", res.OwnerHost, "reason", res.SkipReason)
		return false, nil
	}
	if res.Changed {
		planTickChangedFn(slug)
		slog.Info("plan machine tick applied actions", "server", server, "project", slug, "actions", len(res.Actions), "hitl_quiescent", res.HITLQuiescent)
	}
	return res.Changed, nil
}
