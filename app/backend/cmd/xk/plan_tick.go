package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"hexokit/api"
	"hexokit/internal/autopilot"
	"hexokit/internal/buildid"
	"hexokit/internal/fabconfig"
	"hexokit/internal/fabstatus"
	"hexokit/internal/gridstore"
	"hexokit/internal/hop"
	"hexokit/internal/linear"
	"hexokit/internal/operator"
	"hexokit/internal/planmachine"
	"hexokit/internal/riff"
	"hexokit/internal/stdioexec"
	"hexokit/internal/tabaddr"
	"hexokit/internal/tmux"
	"hexokit/internal/validate"

	"github.com/spf13/cobra"
)

// Shared host-level notification dedupe tracker for the daemon's operator loop.
var hostPlanNotifyDedupe = planmachine.NewNotifyDedupe()

// Test seams for `xk plan tick`.
var (
	planTickFn       = planmachine.Tick
	planEnvFn        = defaultPlanMachineEnv
	planGridEnvFn    = defaultGridPlanMachineEnv
	planGridOriginFn = resolveCanonicalOrigin
	hostWakePathFn   = operator.HostWakePath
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
	var workspaceFlag string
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
			slug, server, gridMode, err := resolvePlanTarget(cmd.Context(), argRef, serverFlag, workspaceFlag)
			if err != nil {
				return finishPlanResult(sink, asJSON, nil, err)
			}
			tickCtx := withPlanTickHint(cmd.Context(), planTickHint{Account: acct, Ref: slug})
			var env planmachine.Env
			if gridMode && buildid.Current().Channel != buildid.ChannelGrid {
				env, err = planGridEnvFn(tickCtx, server, dryRun)
			} else {
				env, err = planEnvFn(tickCtx, server, dryRun)
			}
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

	cmd.Flags().StringVarP(&serverFlag, "server", "L", "", "Target tmux workspace server or Grid workspace (default: current workspace)")
	cmd.Flags().StringVar(&workspaceFlag, "workspace", "", "Target Grid workspace (slug or ws_id)")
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
	if buildid.Current().Channel == buildid.ChannelGrid {
		return planGridEnvFn(ctx, server, dryRun)
	}
	hint := planTickHintFromContext(ctx)
	targetRef := hint.Ref
	if targetRef == "" {
		targetRef, _ = planReadBinding(ctx, server, false)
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

type gridPlanEnvOptions struct {
	Workspace   string
	StatePath   string
	DryRun      bool
	Origin      string
	Linear      planmachine.LinearClient
	Run         autopilot.Runner
	StoreFn     func() (*gridstore.Store, error)
	MuxMgr      *gridstore.MuxManager
	ResolveArgv func(ctx context.Context, pane riff.PaneSpec, preset string, worktree string) ([]string, error)
}

func defaultGridPlanMachineEnv(ctx context.Context, workspace string, dryRun bool) (planmachine.Env, error) {
	hint := planTickHintFromContext(ctx)
	targetRef := hint.Ref
	if targetRef == "" {
		targetRef, _ = planReadBinding(ctx, workspace, true)
	}
	linearClient, err := daemonAwarePlanLinearClientForRef(ctx, hint.Account, targetRef)
	if err != nil {
		return planmachine.Env{}, err
	}
	statePath, err := operator.HostStatePath()
	if err != nil {
		return planmachine.Env{}, fmt.Errorf("resolve operator state path: %w", err)
	}
	return buildGridPlanMachineEnv(ctx, gridPlanEnvOptions{
		Workspace: workspace,
		StatePath: statePath,
		DryRun:    dryRun,
		Origin:    planGridOriginFn(ctx),
		Linear:    linearClient,
		Run:       autopilot.ExecRunner{},
		StoreFn:   planGridStoreFn,
		MuxMgr:    planGridMuxManagerFn(),
	})
}

func withGridPlanService[T any](storeFn func() (*gridstore.Store, error), muxMgr *gridstore.MuxManager, fn func(svc *gridstore.Service) (T, error)) (T, error) {
	var zero T
	store, err := storeFn()
	if err != nil {
		return zero, err
	}
	defer func() { _ = store.Close() }()
	svc := gridstore.NewService(store, muxMgr, gridstore.ServiceOptions{})
	return fn(svc)
}

func buildGridPlanMachineEnv(ctx context.Context, opts gridPlanEnvOptions) (planmachine.Env, error) {
	wsSlug := strings.TrimSpace(opts.Workspace)
	if wsSlug == "" {
		return planmachine.Env{}, errors.New("grid plan machine requires a workspace")
	}
	if opts.StoreFn == nil {
		opts.StoreFn = planGridStoreFn
	}
	if opts.MuxMgr == nil {
		opts.MuxMgr = planGridMuxManagerFn()
	}
	if opts.Run == nil {
		opts.Run = autopilot.ExecRunner{}
	}

	apEnv := autopilot.Env{
		Server:    wsSlug,
		StatePath: opts.StatePath,
		Run:       opts.Run,
		Spawn: gridPlanSpawner{
			workspace:   wsSlug,
			storeFn:     opts.StoreFn,
			muxMgr:      opts.MuxMgr,
			run:         opts.Run,
			origin:      opts.Origin,
			resolveArgv: opts.ResolveArgv,
		},
		Panes: gridAutopilotPanes{
			workspace: wsSlug,
			storeFn:   opts.StoreFn,
			muxMgr:    opts.MuxMgr,
		},
		HostPaneCwds: func(hCtx context.Context) ([]string, error) {
			return withGridPlanService(opts.StoreFn, opts.MuxMgr, func(svc *gridstore.Service) ([]string, error) {
				return svc.SnapshotHostPaneCwds(hCtx)
			})
		},
		Session: func(_ context.Context, repo string) (string, error) {
			if grp := planRepoGroup(repo); grp != "" {
				return grp, nil
			}
			return wsSlug, nil
		},
		DryRun: opts.DryRun,
		Notify: func(nCtx context.Context, title, body string) { sendNotify(nCtx, title, body) },
	}

	selfID := resolveLocalHostIdentity(ctx)
	return planmachine.Env{
		Linear:     opts.Linear,
		Workspace:  wsSlug,
		GridMode:   true,
		SelfHost:   selfID.ownerHostName(),
		IsSelfHost: selfID.matchesOwnerHost,
		ResolveRepo: func(rCtx context.Context, repoLabel, defaultRepo string) (string, error) {
			return planmachine.ResolveRepoRoot(rCtx, planmachine.RepoSources{
				ListRepos: hop.NewClient().List,
				OperatorRoot: func(_ context.Context, ws string) (string, error) {
					return withGridPlanService(opts.StoreFn, opts.MuxMgr, func(svc *gridstore.Service) (string, error) {
						return svc.Store().GetOperatorRoot(ws)
					})
				},
			}, wsSlug, repoLabel, defaultRepo)
		},
		HasFab: fabconfig.IsFabProject,
		QueueSnapshot: func(_ context.Context) ([]autopilot.QueueSnapshotItem, error) {
			return autopilot.SnapshotQueue(opts.StatePath, wsSlug)
		},
		Enqueue: func(eCtx context.Context, entries []autopilot.Entry, mode string) error {
			qOpts := autopilot.QueueOptions{
				Mode:    mode,
				ModeSet: mode != "",
			}
			if grp := resolvePlanQueueGroup(eCtx, wsSlug, entries); grp != "" {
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
			return gridSnapshotPanes(pCtx, opts.StoreFn, opts.MuxMgr, wsSlug)
		},
		PlanTabs: func(_ context.Context) ([]tmux.PlanIssueWindow, error) {
			return withGridPlanService(opts.StoreFn, opts.MuxMgr, func(svc *gridstore.Service) ([]tmux.PlanIssueWindow, error) {
				tabs, err := svc.Store().ListPlanIssueTabs(wsSlug)
				if err != nil {
					return nil, err
				}
				out := make([]tmux.PlanIssueWindow, 0, len(tabs))
				for _, t := range tabs {
					out = append(out, tmux.PlanIssueWindow{
						WindowID: t.TabID,
						Session:  t.WorkspaceSlug,
						Name:     t.TabTitle,
						IssueKey: t.IssueKey,
					})
				}
				return out, nil
			})
		},
		StampTab: func(_ context.Context, surfaceOrTabID, issueKey string) error {
			_, err := withGridPlanService(opts.StoreFn, opts.MuxMgr, func(svc *gridstore.Service) (struct{}, error) {
				return struct{}{}, svc.Store().SetTabPlanIssue(wsSlug, surfaceOrTabID, issueKey)
			})
			return err
		},
		TabURL: func(_ context.Context, surfaceID string) string {
			u, err := withGridPlanService(opts.StoreFn, opts.MuxMgr, func(svc *gridstore.Service) (string, error) {
				wsID, err := svc.Store().ResolveWorkspaceID(wsSlug)
				if err != nil {
					return "", err
				}
				doc, err := svc.Store().ReadWorkspace(wsID)
				if err != nil {
					return "", err
				}
				var tabID string
				for _, tid := range doc.TabOrder {
					tab := doc.Tabs[tid]
					if gridstore.FindSurfaceStack(tab.Layout, surfaceID) != nil {
						tabID = tid
						break
					}
				}
				if tabID == "" {
					if gridstore.ValidateTabID(surfaceID) == nil {
						tabID = surfaceID
						surfaceID = ""
					} else {
						return "", nil
					}
				}
				if strings.TrimSpace(opts.Origin) != "" {
					if full, ferr := tabaddr.FormatCanonicalGridURL(opts.Origin, doc.Slug, tabID, surfaceID); ferr == nil {
						return full, nil
					}
				}
				rel := "/workspace/" + doc.Slug + "/" + tabID
				if surfaceID != "" {
					rel += "#" + surfaceID
				}
				return rel, nil
			})
			if err != nil {
				return ""
			}
			return u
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
			wakeWorkspacePlanLoop(wsSlug, reason)
		},
	}, nil
}

func gridSnapshotPanes(ctx context.Context, storeFn func() (*gridstore.Store, error), muxMgr *gridstore.MuxManager, wsSlug string) (map[string]operator.PaneInfo, error) {
	return withGridPlanService(storeFn, muxMgr, func(svc *gridstore.Service) (map[string]operator.PaneInfo, error) {
		raw, err := svc.SnapshotWorkspacePanes(ctx, wsSlug)
		if err != nil {
			return nil, err
		}
		memo := fabstatus.NewMemo()
		out := make(map[string]operator.PaneInfo, len(raw))
		for sfcID, wp := range raw {
			if wp.Dead {
				continue
			}
			fab := memo.Derive(wp.Cwd)
			out[sfcID] = operator.PaneInfo{
				PaneID:       sfcID,
				Cwd:          wp.Cwd,
				Command:      wp.Command,
				AgentState:   wp.AgentState,
				Change:       fab.Change,
				Stage:        fab.Stage,
				DisplayState: fab.DisplayState,
			}
		}
		return out, nil
	})
}

type gridAutopilotPanes struct {
	workspace string
	storeFn   func() (*gridstore.Store, error)
	muxMgr    *gridstore.MuxManager
}

func (p gridAutopilotPanes) Snapshot(ctx context.Context) (map[string]operator.PaneInfo, error) {
	return gridSnapshotPanes(ctx, p.storeFn, p.muxMgr, p.workspace)
}

func (p gridAutopilotPanes) PID(ctx context.Context, paneID string) (int, error) {
	return withGridPlanService(p.storeFn, p.muxMgr, func(svc *gridstore.Service) (int, error) {
		raw, err := svc.SnapshotWorkspacePanes(ctx, p.workspace)
		if err != nil {
			return 0, err
		}
		wp, ok := raw[paneID]
		if !ok || wp.Dead {
			return 0, fmt.Errorf("grid surface %s not live", paneID)
		}
		if wp.PID <= 0 {
			return 0, fmt.Errorf("grid surface %s has no pid", paneID)
		}
		return wp.PID, nil
	})
}

type gridPlanSpawner struct {
	workspace   string
	storeFn     func() (*gridstore.Store, error)
	muxMgr      *gridstore.MuxManager
	run         autopilot.Runner
	origin      string
	resolveArgv func(ctx context.Context, pane riff.PaneSpec, preset string, worktree string) ([]string, error)
}

func (s gridPlanSpawner) Spawn(ctx context.Context, req autopilot.SpawnRequest) (autopilot.SpawnResult, error) {
	worktreePath := req.ExistingWorktree
	branch := ""
	baseSHA := ""
	createdNewWorktree := false

	cleanupNewWorktree := func() {
		if !createdNewWorktree || worktreePath == "" {
			return
		}
		if s.run != nil {
			_, _ = s.run.Run(context.Background(), req.Repo, "wt", "delete", worktreePath)
		}
	}

	if worktreePath == "" {
		argv := []string{"wt", "create"}
		if req.WorktreeName != "" {
			argv = append(argv, "--name", req.WorktreeName)
		}
		switch {
		case req.CheckoutBranch != "":
			argv = append(argv, "--checkout", req.CheckoutBranch)
		case req.BaseRef != "":
			argv = append(argv, "--base", req.BaseRef, "--fetch")
		}
		argv = append(argv, "--json", "--non-interactive", "--open", "skip")
		if req.NewBranch != "" && req.CheckoutBranch == "" {
			argv = append(argv, req.NewBranch)
		}
		var out string
		var err error
		if _, isExec := s.run.(autopilot.ExecRunner); isExec {
			res, rerr := stdioexec.DefaultPool.Run(ctx, stdioexec.Call{
				Binary:  "wt",
				Args:    argv[1:],
				Dir:     req.Repo,
				Timeout: riff.WtTimeout,
				Env: append(os.Environ(),
					"GIT_CONFIG_COUNT=1",
					"GIT_CONFIG_KEY_0=branch.autoSetupMerge",
					"GIT_CONFIG_VALUE_0=false",
				),
			})
			out = string(res.Stdout)
			if rerr != nil {
				err = fmt.Errorf("%s: %w", strings.TrimSpace(string(res.Stderr)), rerr)
			}
		} else {
			out, err = s.run.Run(ctx, req.Repo, argv...)
		}
		if err != nil {
			return autopilot.SpawnResult{}, fmt.Errorf("wt create: %w", err)
		}
		var envReceipt struct {
			OK     bool `json:"ok"`
			Result *struct {
				Path    string `json:"path"`
				Branch  string `json:"branch"`
				BaseSHA string `json:"base_sha"`
			} `json:"result"`
			Path    string `json:"path"`
			Branch  string `json:"branch"`
			BaseSHA string `json:"base_sha"`
		}
		if uerr := json.Unmarshal([]byte(strings.TrimSpace(out)), &envReceipt); uerr != nil {
			return autopilot.SpawnResult{}, fmt.Errorf("parse wt create receipt: %w (out=%q)", uerr, out)
		}
		if envReceipt.Result != nil && envReceipt.Result.Path != "" {
			worktreePath = envReceipt.Result.Path
			branch = envReceipt.Result.Branch
			baseSHA = envReceipt.Result.BaseSHA
		} else if envReceipt.Path != "" {
			worktreePath = envReceipt.Path
			branch = envReceipt.Branch
			baseSHA = envReceipt.BaseSHA
		}
		if worktreePath == "" {
			return autopilot.SpawnResult{}, fmt.Errorf("wt create receipt missing path (out=%q)", out)
		}
		createdNewWorktree = true
		if req.Prepare != nil {
			if perr := req.Prepare(ctx, worktreePath); perr != nil {
				cleanupNewWorktree()
				return autopilot.SpawnResult{}, fmt.Errorf("prepare worktree: %w", perr)
			}
		}
	}

	for _, b := range []string{branch, req.NewBranch, req.CheckoutBranch} {
		if b != "" && b != "HEAD" {
			branch = b
			break
		}
	}
	if branch == "" && s.run != nil {
		if out, err := s.run.Run(ctx, worktreePath, "git", "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
			b := strings.TrimSpace(out)
			if b != "" && b != "HEAD" {
				branch = b
			}
		}
	}
	if branch == "" {
		cleanupNewWorktree()
		return autopilot.SpawnResult{}, fmt.Errorf("could not determine branch for worktree %s", worktreePath)
	}

	store, err := s.storeFn()
	if err != nil {
		cleanupNewWorktree()
		return autopilot.SpawnResult{}, err
	}
	defer func() { _ = store.Close() }()

	res, err := riff.SpawnGrid(ctx, riff.GridOptions{
		Store:            store,
		Mux:              s.muxMgr,
		Workspace:        s.workspace,
		Group:            req.Session,
		RepoRoot:         req.Repo,
		ExistingWorktree: worktreePath,
		TabTitle:         req.WorktreeName,
		Task:             req.Prompt,
		Owner:            "operator",
		Marker:           "auto",
		Note:             req.Note,
		Origin:           s.origin,
		ResolveArgvFn:    s.resolveArgv,
		EffectiveSpec: riff.EffectiveSpec{
			Panes: []riff.PaneSpec{{Kind: riff.PaneKindSkill, Value: req.Prompt}},
		},
	})
	if err != nil {
		cleanupNewWorktree()
		return autopilot.SpawnResult{}, err
	}
	var sfcID string
	if len(res.SurfaceIDs) > 0 {
		sfcID = res.SurfaceIDs[0]
	}
	spawnRes := autopilot.SpawnResult{
		PaneID:       sfcID,
		Session:      req.Session,
		WindowID:     res.TabID,
		WorktreePath: worktreePath,
		Branch:       branch,
		BaseSHA:      baseSHA,
	}
	if req.Opened != nil {
		if oerr := req.Opened(spawnRes); oerr != nil {
			svc := gridstore.NewService(store, s.muxMgr, gridstore.ServiceOptions{})
			if wsDoc, rerr := store.ReadWorkspace(res.WorkspaceID); rerr == nil {
				_, _, cerr := svc.CloseTab(context.Background(), res.WorkspaceID, res.TabID, gridstore.CloseReq{
					ExpectedRev: wsDoc.Rev,
					Mode:        string(gridstore.CloseTerminate),
				})
				if cerr != nil {
					cleanupNewWorktree()
					return autopilot.SpawnResult{}, errors.Join(oerr, cerr)
				}
			}
			cleanupNewWorktree()
			return autopilot.SpawnResult{}, oerr
		}
	}
	return spawnRes, nil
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

// daemonPlanCacheFn, set by `xk serve`, returns the daemon's shared
// *linear.HostCache so PlanTick, HostLoop, and planWatcher share cached
// PlanGraphs, 45m TeamSchemas, batched probes, and RateLimitGovernor.
// Nil in standalone CLI invocations (`xk plan tick`).
var daemonPlanCacheFn func() *linear.HostCache

// daemonPlanRouterFn, set by `xk serve`, returns the daemon's multi-account
// *linear.MultiHostCache coordinator so PlanTick and HostLoop partition probes
// and governors per Linear organization.
var daemonPlanRouterFn func() (*linear.MultiHostCache, error)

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
// daemon. Unbound workspaces return immediately with zero Linear API calls.
func runBoundWorkspacePlanTick(ctx context.Context, server, _ string) (bool, error) {
	gridMode := buildid.Current().Channel == buildid.ChannelGrid
	slug, err := planReadBinding(ctx, server, gridMode)
	if err != nil || slug == "" {
		return false, nil
	}
	unlock, err := lockPlanTick(ctx, server)
	if err != nil {
		slog.Warn("plan machine tick skipped", "server", server, "project", slug, "err", err)
		return false, err
	}
	defer unlock()
	env, err := planEnvFn(ctx, server, false)
	if err != nil {
		slog.Warn("plan machine tick skipped", "server", server, "project", slug, "err", err)
		return false, err
	}
	res, err := planTickFn(ctx, env, linear.ExtractProjectSlug(slug), planmachine.TickOptions{})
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
