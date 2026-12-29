package planmachine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"hexokit/internal/autopilot"
	"hexokit/internal/linear"
	"hexokit/internal/operator"
	"hexokit/internal/textclip"
	"hexokit/internal/tmux"
)

// LinearClient is the minimal Linear API surface required by Tick.
// *linear.Client satisfies it directly.
type LinearClient interface {
	GetProjectGraph(ctx context.Context, idOrSlug string) (*linear.PlanGraph, error)
	GetTeamSchema(ctx context.Context, teamID string) (linear.TeamSchema, error)
	GetIssue(ctx context.Context, keyOrID string) (linear.Issue, error)
	UpdateIssueState(ctx context.Context, issueID, stateID string) (linear.Issue, error)
	CreateComment(ctx context.Context, issueID, body string) (linear.Comment, error)
	UpdateProjectStatus(ctx context.Context, projectID string, statusType linear.ProjectStatusType) error
}

// Env holds all external dependencies for one deterministic Tick pass.
// Every field except Linear is optional or injectable so tests run fast and
// offline with zero real tmux, GitHub, or Linear calls.
type Env struct {
	Linear    LinearClient
	Workspace string
	GridMode  bool

	// SelfHost names this host for single-owner fencing diagnostics. When
	// IsSelfHost is nil and SelfHost is non-empty, ownership compares
	// case-insensitively against SelfHost.
	SelfHost   string
	IsSelfHost func(ownerHost string) bool

	// ResolveRepo resolves an issue's repo label (or project default_repo) to
	// a local git repository root path (production: internal/hop -> fallback
	// workspace @rk_srv_operator_root).
	ResolveRepo func(ctx context.Context, repoLabel, defaultRepo string) (string, error)
	// HasFab reports whether repoPath contains a fab/ project directory.
	HasFab func(repoPath string) bool

	// Autopilot engine seams.
	QueueSnapshot func(ctx context.Context) ([]autopilot.QueueSnapshotItem, error)
	Enqueue       func(ctx context.Context, entries []autopilot.Entry, mode string) error
	StepAutopilot func(ctx context.Context) error
	// CheckDead reports why DropDead would refuse an item, a StuckError when
	// only a human can change that. DropDead removes a queue item whose agent is
	// gone, so its id can be queued again, and returns the worktree and branch it
	// left. Both are set, or neither.
	CheckDead      func(ctx context.Context, itemID string) error
	DropDead       func(ctx context.Context, itemID string) (autopilot.Leftover, error)
	CheckRetryable func(ctx context.Context, itemID string) error
	DropRetryable  func(ctx context.Context, itemID string) (autopilot.Leftover, error)

	// Live tmux pane view and tab binding helpers.
	LivePanes func(ctx context.Context) (map[string]operator.PaneInfo, error)
	PlanTabs  func(ctx context.Context) ([]tmux.PlanIssueWindow, error)
	StampTab  func(ctx context.Context, paneID, issueKey string) error
	TabURL    func(ctx context.Context, paneID string) string

	// GitHub PR/CI evidence probe.
	PR PRProbe

	// Out-of-band notification and operator wake hooks. link is a path into
	// the dashboard.
	Notify func(ctx context.Context, title, body, link string)
	Dedupe *NotifyDedupe
	Wake   func(ctx context.Context, reason string)
}

// Tick executes one pure deterministic state-machine pass (zero LLM calls):
//
//  1. SNAPSHOT   — read Linear graph, Autopilot queue, live panes
//  2. RECONCILE  — verify GitHub PRs & ## Result comments, repair crashes,
//     catch escalations & fail-closed Canceled blockers
//  3. PROMOTE    — move unblocked Human decision/gate issues to Needs Input
//  4. CLASSIFY   — partition into AI_READY / HITL_ACTIONABLE / BLOCKED / ...
//  5. DISPATCH   — claim-before-spawn & enqueue AI_READY leaves (depends_on: [])
//  6. QUIESCE    — deduped HITL and quiescence notify, plan-complete signal,
//     wake if chained
func Tick(ctx context.Context, env Env, projectSlug string, opts TickOptions) (TickResult, error) {
	if env.Linear == nil {
		return TickResult{}, errors.New("planmachine: Linear client is required")
	}
	if opts.MaxWorkers <= 0 {
		opts.MaxWorkers = DefaultMaxWorkers
	}

	// ── 1. SNAPSHOT ──────────────────────────────────────────────────────────
	g, err := env.Linear.GetProjectGraph(ctx, projectSlug)
	if err != nil {
		return TickResult{}, fmt.Errorf("fetch Linear project graph: %w", err)
	}
	res := TickResult{
		ProjectSlug: g.Project.SlugID,
		ProjectName: g.Project.Name,
		Workspace:   env.Workspace,
		OwnerHost:   strings.TrimSpace(g.Project.Policy.OwnerHost),
		DryRun:      opts.DryRun,
		Actions:     []Action{},
	}

	// Single-owner fencing: when ## Policy stamps an owner_host that does not
	// match this host, skip all mutations, dispatches, PR probes, and pushes
	// while keeping read-only Frontier computation available.
	if res.OwnerHost != "" && env.hasHostIdentity() && !env.ownsHost(res.OwnerHost) {
		f := linear.ComputeFrontier(g)
		res.Frontier = f
		res.HITLQuiescent = f.HITLQuiescent
		res.PlanComplete = f.PlanComplete
		res.Skipped = true
		res.SkipReason = fmt.Sprintf(
			"owned by host %q (this host: %q); run `xk plan bind %s --takeover` to transfer ownership",
			res.OwnerHost, strings.TrimSpace(env.SelfHost), g.Project.SlugID,
		)
		return res, nil
	}

	teamID := resolvePrimaryTeamID(g)
	if teamID == "" {
		return res, fmt.Errorf("project %s has no associated Linear team", g.Project.SlugID)
	}
	schema, err := env.Linear.GetTeamSchema(ctx, teamID)
	if err != nil {
		return res, fmt.Errorf("fetch team schema: %w", err)
	}

	queueByID := map[string]autopilot.QueueSnapshotItem{}
	queueSnapshotKnown := false
	if env.QueueSnapshot != nil {
		items, qErr := env.QueueSnapshot(ctx)
		if qErr != nil {
			res.Warnings = append(res.Warnings, "autopilot snapshot: "+qErr.Error())
		} else {
			queueSnapshotKnown = true
			for _, it := range items {
				queueByID[it.ID] = it
			}
		}
	}

	// An unreadable snapshot leaves panes empty, which looks like every agent
	// is gone: panesKnown keeps that from dropping an attempt.
	panes := map[string]operator.PaneInfo{}
	panesKnown := false
	if env.LivePanes != nil {
		p, pErr := env.LivePanes(ctx)
		if pErr != nil {
			res.Warnings = append(res.Warnings, "live panes: "+pErr.Error())
		} else {
			panesKnown = true
			if p != nil {
				panes = p
			}
		}
	}

	tabsByKey := map[string][]tmux.PlanIssueWindow{}
	tabsKnown := false
	if env.PlanTabs != nil {
		tw, tErr := env.PlanTabs(ctx)
		if tErr != nil {
			res.Warnings = append(res.Warnings, "plan tabs: "+tErr.Error())
		} else {
			tabsKnown = true
			for _, w := range tw {
				tabsByKey[w.IssueKey] = append(tabsByKey[w.IssueKey], w)
			}
		}
	}

	policy := g.Project.Policy
	if policy.Authority == "" {
		policy = linear.DefaultPolicy()
	}

	// Helper to transition an issue in Linear AND update our in-memory graph so
	// subsequent stages in the same pass see the fresh state immediately.
	transitionIssue := func(idx int, targetState, comment string, kind ActionKind, detail, prURL, tabURL string) bool {
		iss := &g.Issues[idx]
		stID, ok := schema.FindStateID(targetState)
		if !ok {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: team %s missing workflow state %q", iss.Identifier, schema.TeamKey, targetState))
			return false
		}
		act := Action{
			Kind:     kind,
			IssueKey: iss.Identifier,
			Detail:   detail,
			Applied:  !opts.DryRun,
			PRURL:    prURL,
			TabURL:   tabURL,
		}
		if !opts.DryRun {
			if comment != "" {
				if _, cErr := env.Linear.CreateComment(ctx, iss.ID, comment); cErr != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("%s comment: %v", iss.Identifier, cErr))
				}
			}
			if _, uErr := env.Linear.UpdateIssueState(ctx, iss.ID, stID); uErr != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s -> %s: %v", iss.Identifier, targetState, uErr))
				return false
			}
		}
		iss.StateName = targetState
		iss.CanonicalState = linear.CanonicalState(targetState, "")
		res.Actions = append(res.Actions, act)
		res.Changed = true
		return true
	}

	// ── 2. RECONCILE & VERIFY EVIDENCE ───────────────────────────────────────
	// retries holds the issues whose dead attempt dispatch is to replace.
	retries := map[string]retryKind{}
	for i := range g.Issues {
		iss := &g.Issues[i]
		if iss.CanonicalState == linear.StateDone || iss.CanonicalState == linear.StateCanceled || iss.CanonicalState == linear.StateDuplicate {
			continue
		}

		apItem, hasAP := queueByID[AutopilotItemID(env.Workspace, iss.Identifier)]

		// Crash recovery: if a Ready AI issue already has an active or unspawned
		// Autopilot entry (daemon died between Enqueue and Linear UpdateIssueState),
		// repair Linear to In Progress without spawning a duplicate tab.
		// When live panes are known and the spawned pane is gone, fall through
		// to retry instead of repairing a dead attempt.
		if iss.CanonicalState == linear.StateReady && iss.Actor == linear.ActorAI && hasAP && !apItem.Done &&
			(paneAlive(apItem, panes) ||
				(apItem.Pane == "" && len(apItem.EscalatedKeys) == 0) ||
				(env.LivePanes == nil && len(apItem.EscalatedKeys) == 0)) {
			tabURL := stampAndResolveTab(ctx, env, apItem.Pane, iss.Identifier, opts.DryRun)
			transitionIssue(i, linear.StateInProgress, "", ActionRepairClaim, "repaired Linear state to In Progress (existing autopilot attempt)", "", tabURL)
			continue
		}

		if rk := retryKindFor(*iss, apItem, hasAP, panes); rk != retryNone {
			// The attempt is dropped only at dispatch: until then its record of
			// the worktree must survive.
			switch {
			case !panesKnown:
				res.Warnings = append(res.Warnings, iss.Identifier+" retry: live panes are unreadable, the earlier attempt is kept")
			case opts.DryRun:
				retries[iss.Identifier] = rk
			case rk == retryDead && env.DropDead != nil:
				retries[iss.Identifier] = rk
			case rk == retryFinished && env.DropRetryable != nil:
				retries[iss.Identifier] = rk
			}
			continue
		}

		if iss.CanonicalState != linear.StateInProgress && iss.CanonicalState != linear.StateInReview {
			continue
		}

		// Keep @rk_win_plan_issue stamped on live worker tabs.
		if hasAP && apItem.Pane != "" {
			if _, alive := panes[apItem.Pane]; alive {
				_ = stampAndResolveTab(ctx, env, apItem.Pane, iss.Identifier, opts.DryRun)
			}
		}

		// Probe GitHub PR truth first so an already-merged PR still completes
		// as Done (immutable history), while open/unmerged work pauses on drift.
		var (
			pr           PRInfo
			prErr        error
			hasPR        bool
			prCheckKnown bool
			prState      = PRNone
		)
		if iss.Kind == linear.KindBuild && env.PR != nil {
			repoDir := ""
			if hasAP && apItem.Repo != "" {
				repoDir = apItem.Repo
			} else if env.ResolveRepo != nil {
				if r, rErr := env.ResolveRepo(ctx, iss.Repo, policy.DefaultRepo); rErr == nil {
					repoDir = r
				}
			}
			branch := ""
			if hasAP {
				branch = apItem.Branch
			}
			pr, prErr = env.PR.FindIssuePR(ctx, repoDir, branch, iss.Identifier)
			hasPR = true
			if prErr != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s PR probe: %v", iss.Identifier, prErr))
			} else {
				prCheckKnown = true
				prState = pr.State
				if pr.State == PRMerged {
					var fallbackComment string
					if iss.Result == nil {
						fallbackComment = linear.FormatResultComment(fmt.Sprintf("PR #%d merged: %s (%s)\n_(No agent ## Result was written before merge.)_", pr.Number, pr.Title, pr.URL))
					}
					transitionIssue(i, linear.StateDone, fallbackComment, ActionMarkDone, fmt.Sprintf("PR #%d verified merged on GitHub", pr.Number), pr.URL, "")
					continue
				}
			}
		}

		// Detect direct upstream ## Result drift BEFORE auto-merging an open PR
		// or marking research/prototype Done, pausing only this dependent.
		if hasAP && len(apItem.UpstreamResults) > 0 {
			if drifts := detectUpstreamDrift(g, apItem.UpstreamResults); len(drifts) > 0 {
				note := formatDriftComment(iss.Identifier, drifts)
				detail := formatDriftDetail(drifts)
				transitionIssue(i, linear.StateNeedsInput, note, ActionDriftPause, detail, pr.URL, "")
				continue
			}
		}

		// Reconcile remaining GitHub PR states (PROpen / PRClosed).
		if hasPR && prErr == nil {
			repoDir := ""
			if hasAP && apItem.Repo != "" {
				repoDir = apItem.Repo
			} else if env.ResolveRepo != nil {
				if r, rErr := env.ResolveRepo(ctx, iss.Repo, policy.DefaultRepo); rErr == nil {
					repoDir = r
				}
			}
			switch pr.State {
			case PROpen:
				effMode := effectiveIssueMode(*iss, policy)
				if policy.BaseBranch != "" && pr.BaseRefName != "" && pr.BaseRefName != policy.BaseBranch {
					note := fmt.Sprintf(
						"Escalated by Plan Machine: PR #%d (%s) targets `%s`, expected base_branch `%s`. Retarget the PR base branch on GitHub and move this issue to Ready.",
						pr.Number, pr.URL, pr.BaseRefName, policy.BaseBranch,
					)
					detail := fmt.Sprintf("PR #%d targets %s, expected base_branch %s", pr.Number, pr.BaseRefName, policy.BaseBranch)
					transitionIssue(i, linear.StateNeedsInput, note, ActionEscalate, detail, pr.URL, "")
					continue
				}
				shouldReady := canAutoReadyDraftPR(policy, effMode, pr, *iss, apItem, hasAP, panes, panesKnown, env.LivePanes != nil)
				if shouldReady || canAutoMergePR(policy, effMode, pr) {
					if !opts.DryRun {
						readyOK := true
						if shouldReady {
							if rErr := env.PR.ReadyPR(ctx, repoDir, pr.Number); rErr != nil {
								res.Warnings = append(res.Warnings, fmt.Sprintf("%s auto-ready PR #%d: %v", iss.Identifier, pr.Number, rErr))
								readyOK = false
							} else {
								pr.IsDraft = false
							}
						}
						if readyOK {
							if mErr := env.PR.MergePR(ctx, repoDir, pr.Number); mErr != nil {
								res.Warnings = append(res.Warnings, fmt.Sprintf("%s auto-merge PR #%d: %v", iss.Identifier, pr.Number, mErr))
							} else {
								var fallbackComment string
								if iss.Result == nil {
									fallbackComment = linear.FormatResultComment(fmt.Sprintf("Auto-merged green PR #%d: %s (%s)", pr.Number, pr.Title, pr.URL))
								}
								detail := fmt.Sprintf("auto-merged green PR #%d", pr.Number)
								if shouldReady {
									detail = fmt.Sprintf("readied and auto-merged green draft PR #%d", pr.Number)
								}
								res.Actions = append(res.Actions, Action{Kind: ActionAutoMerge, IssueKey: iss.Identifier, Detail: detail, Applied: true, PRURL: pr.URL})
								transitionIssue(i, linear.StateDone, fallbackComment, ActionMarkDone, fmt.Sprintf("PR #%d merged (deliver + %s)", pr.Number, effMode), pr.URL, "")
								continue
							}
						}
					} else {
						detail := fmt.Sprintf("would auto-merge green PR #%d", pr.Number)
						if shouldReady {
							detail = fmt.Sprintf("would ready and auto-merge green draft PR #%d", pr.Number)
						}
						res.Actions = append(res.Actions, Action{Kind: ActionAutoMerge, IssueKey: iss.Identifier, Detail: detail, Applied: false, PRURL: pr.URL})
						res.Changed = true
					}
				}
				if iss.CanonicalState != linear.StateInReview {
					if _, hasInReview := schema.FindStateID(linear.StateInReview); hasInReview {
						transitionIssue(i, linear.StateInReview, "", ActionMarkInReview, fmt.Sprintf("PR #%d open on GitHub", pr.Number), pr.URL, "")
					}
				}
				continue

			case PRClosed:
				note := fmt.Sprintf("Escalated by Plan Machine: PR #%d (%s) closed without merging.", pr.Number, pr.URL)
				transitionIssue(i, linear.StateNeedsInput, note, ActionEscalate, fmt.Sprintf("PR #%d closed unmerged", pr.Number), pr.URL, "")
				continue

			case PRNone, PRMerged:
				// PRNone: no PR opened yet; PRMerged already handled above.
			}
		}

		// Reconcile AI `research` / `prototype` issues by ## Result comment + finished worker.
		if iss.Kind == linear.KindResearch || iss.Kind == linear.KindPrototype {
			workerFinished := !hasAP || apItem.Done || workerIdleOrGone(apItem, panes)
			if iss.Result != nil && workerFinished {
				transitionIssue(i, linear.StateDone, "", ActionMarkDone, "verified ## Result handoff comment", "", "")
				continue
			}
			resultWorkerDone := hasAP && (apItem.Done || (panesKnown && apItem.Pane != "" && !paneAlive(apItem, panes)))
			if iss.Result == nil && resultWorkerDone {
				note := "Escalated by Plan Machine: worker finished without posting a ## Result comment. Post ## Result or move to Ready to retry."
				transitionIssue(i, linear.StateNeedsInput, note, ActionEscalate, "worker finished without ## Result", "", "")
				continue
			}
		}

		// Escalate stuck/failed Autopilot workers only when no live pane is
		// currently running the attempt (Autopilot retains historical
		// escalation keys even after a subsequent step recovers and spawns a
		// live worker pane).
		if hasAP && len(apItem.EscalatedKeys) > 0 && !paneAlive(apItem, panes) {
			reason := strings.Join(apItem.EscalatedKeys, "; ")
			note := fmt.Sprintf("Escalated by Plan Machine: worker failed/escalated (%s).", reason)
			transitionIssue(i, linear.StateNeedsInput, note, ActionEscalate, "autopilot escalated: "+reason, "", "")
			continue
		}

		// Orphan In Progress safeguard: an AI issue stuck in In Progress with no
		// autopilot item, no live @rk_win_plan_issue tab, and no open/merged PR
		// (verified with all required probes healthy) is escalated to Needs Input.
		if iss.Actor == linear.ActorAI && iss.CanonicalState == linear.StateInProgress &&
			queueSnapshotKnown && !hasAP &&
			tabsKnown && len(tabsByKey[iss.Identifier]) == 0 &&
			(iss.Kind != linear.KindBuild || (prCheckKnown && prState == PRNone)) {
			note := fmt.Sprintf("Escalated by Plan Machine: issue is In Progress with no autopilot item %s, no live workspace tab, and no open PR. Move to Ready to dispatch or Canceled to drop.", AutopilotItemID(env.Workspace, iss.Identifier))
			transitionIssue(i, linear.StateNeedsInput, note, ActionEscalate, "orphaned In Progress (no autopilot item, tab, or PR)", "", "")
			continue
		}
	}

	// Fail-closed Canceled blocker check across open Ready / In Progress leaves.
	initialFrontier := linear.ComputeFrontier(g)
	idxByKey := make(map[string]int, len(g.Issues))
	for i := range g.Issues {
		idxByKey[g.Issues[i].Identifier] = i
	}
	for _, ci := range initialFrontier.HumanFrontier {
		if len(ci.CanceledBlockers) > 0 && ci.Issue.CanonicalState != linear.StateNeedsInput {
			idx := idxByKey[ci.Issue.Identifier]
			note := fmt.Sprintf("Fail-closed by Plan Machine: blocker %s was Canceled. Remove the dependency edge or cancel this issue.", strings.Join(ci.CanceledBlockers, ", "))
			transitionIssue(idx, linear.StateNeedsInput, note, ActionFailClosed, ci.Reason, "", "")
		}
	}

	// ── 3. PROMOTE UNBLOCKED HITLs ───────────────────────────────────────────
	midFrontier := linear.ComputeFrontier(g)
	for _, ci := range midFrontier.HumanFrontier {
		if ci.Issue.Actor == linear.ActorHuman && ci.Issue.CanonicalState == linear.StateReady {
			idx := idxByKey[ci.Issue.Identifier]
			transitionIssue(idx, linear.StateNeedsInput, "", ActionPromoteHITL, fmt.Sprintf("unblocked %s (unlocks %d)", ci.Issue.Kind, ci.UnlockCount), "", "")
		}
	}

	// ── 4 & 5. CLASSIFY, RANK & DISPATCH AI_READY WORK ───────────────────────
	preDispatch := linear.ComputeFrontier(g)
	capacity := NewCapacity(preDispatch, opts.MaxWorkers)

	var newlyDispatched bool
	var dispatchedAny bool
	for _, ci := range preDispatch.AIFrontier {
		iss := ci.Issue
		itemID := AutopilotItemID(env.Workspace, iss.Identifier)
		rk := retries[iss.Identifier]
		if _, exists := queueByID[itemID]; exists && rk == retryNone {
			continue
		}
		if reason := capacity.Hold(iss.Kind); reason != "" {
			res.WaitingCapacity = append(res.WaitingCapacity, fmt.Sprintf("%s (%s)", iss.Identifier, reason))
			continue
		}

		// Resolve target repo path via hop / workspace operator root.
		repoPath := ""
		if env.ResolveRepo != nil {
			r, rErr := env.ResolveRepo(ctx, iss.Repo, policy.DefaultRepo)
			if rErr != nil || strings.TrimSpace(r) == "" {
				idx := idxByKey[iss.Identifier]
				msg := fmt.Sprintf("Escalated by Plan Machine: cannot resolve target repo %q (%v).", iss.Repo, rErr)
				transitionIssue(idx, linear.StateNeedsInput, msg, ActionEscalate, "unresolvable repo: "+iss.Repo, "", "")
				continue
			}
			repoPath = r
		}

		// Claim-before-spawn guard: re-read issue from Linear before spawning
		// to prevent duplicate spawns across hosts or concurrent ticks.
		if !opts.DryRun {
			fresh, fErr := env.Linear.GetIssue(ctx, iss.ID)
			if fErr != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s claim check: %v", iss.Identifier, fErr))
				continue
			}
			if fresh.CanonicalState != linear.StateReady {
				continue
			}
		}

		// Enqueue into Autopilot with orthogonal execution fields (Plan Machine owns DAG readiness).
		packet := BuildContextPacket(g, iss)
		plain := IsPlainIssue(iss, repoPath, env.HasFab)
		effMode := effectiveIssueMode(iss, policy)
		runner := autopilot.RunnerFab
		if plain {
			runner = autopilot.RunnerPlain
		}
		deliverable := autopilot.DeliverableResult
		if iss.Kind == linear.KindBuild {
			deliverable = autopilot.DeliverablePR
		}
		stackStrategy := autopilot.StackStrategyNone
		if iss.Kind == linear.KindBuild {
			switch effMode {
			case linear.MergeModeStackedPRs:
				stackStrategy = autopilot.StackStrategyStacked
			case linear.MergeModeCherryPickLadder:
				stackStrategy = autopilot.StackStrategyCherryPick
			}
		}
		autoMerge := dispatchAutoMerge(policy, iss.Kind, effMode)
		var needsCodeFrom []string
		if stackStrategy == autopilot.StackStrategyStacked || stackStrategy == autopilot.StackStrategyCherryPick {
			needsCodeFrom = resolveNeedsCodeFrom(ctx, env, g, iss, policy, repoPath, queueByID)
			if stackStrategy == autopilot.StackStrategyStacked && len(needsCodeFrom) > 1 {
				stackStrategy = autopilot.StackStrategyCherryPick
			}
		}
		entryBase := dispatchBaseBranch(policy, iss.Kind, stackStrategy, needsCodeFrom)
		entry := autopilot.Entry{
			ID:              itemID,
			Repo:            repoPath,
			Base:            entryBase,
			Task:            packet,
			Plain:           plain,
			Runner:          runner,
			Deliverable:     deliverable,
			NeedsCodeFrom:   needsCodeFrom,
			StackStrategy:   stackStrategy,
			AutoMerge:       &autoMerge,
			UpstreamResults: captureUpstreamResults(g, iss),
		}

		idx := idxByKey[iss.Identifier]
		if opts.DryRun {
			baseDetail := ""
			if entryBase != "" {
				baseDetail = ", base=" + entryBase
			}
			res.Actions = append(res.Actions, Action{
				Kind:     ActionDispatch,
				IssueKey: iss.Identifier,
				Detail:   fmt.Sprintf("would dispatch %s (runner=%s, deliverable=%s, stack=%s, auto_merge=%v%s, repo=%s, unlocks=%d)", iss.Kind, runner, deliverable, stackStrategy, autoMerge, baseDetail, repoPath, ci.UnlockCount),
				Applied:  false,
			})
			res.Changed = true
			dispatchedAny = true
			capacity.Take()
			continue
		}

		stID, ok := schema.FindStateID(linear.StateInProgress)
		if !ok {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: missing In Progress state", iss.Identifier))
			continue
		}

		// A retry that cannot start must not touch local or Linear state.
		if rk != retryNone {
			var err error
			if rk == retryFinished && env.CheckRetryable != nil {
				err = env.CheckRetryable(ctx, itemID)
			} else if rk == retryDead && env.CheckDead != nil {
				err = env.CheckDead(ctx, itemID)
			}
			var stuck *autopilot.StuckError
			if errors.As(err, &stuck) {
				note := fmt.Sprintf("Escalated by Plan Machine: the retry cannot start in workspace `%s`. %s. Then retry.", env.Workspace, stuck)
				transitionIssue(idx, linear.StateNeedsInput, note, ActionEscalate, "retry refused: "+stuck.Error(), "", "")
				continue
			}
			if err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s retry: %v", iss.Identifier, err))
				continue
			}
			if rk == retryFinished {
				if _, dErr := env.DropRetryable(ctx, itemID); dErr != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("%s retry: %v", iss.Identifier, dErr))
					continue
				}
			} else if rk == retryDead {
				left, dErr := env.DropDead(ctx, itemID)
				if dErr != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("%s retry: %v", iss.Identifier, dErr))
					continue
				}
				entry.Leftover = left
			}
		}

		// Crash-safe Autopilot-first dispatch: persist locally into
		// state.yaml BEFORE moving Linear to In Progress. If Enqueue
		// fails (including ErrQueueBusy), Linear is untouched; if Linear fails
		// after Enqueue succeeds, the next tick's ActionRepairClaim heals it
		// with zero duplicate spawns.
		if env.Enqueue != nil {
			if qErr := env.Enqueue(ctx, []autopilot.Entry{entry}, effMode); qErr != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s enqueue: %v", iss.Identifier, qErr))
				if entry.Leftover.Worktree != "" {
					res.Warnings = append(res.Warnings, fmt.Sprintf("%s retry: remove the earlier worktree %s before the next attempt", iss.Identifier, entry.Leftover.Worktree))
				}
				continue
			}
		}

		if _, uErr := env.Linear.UpdateIssueState(ctx, iss.ID, stID); uErr != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s mirror In Progress: %v", iss.Identifier, uErr))
			continue
		}

		// Refresh queue snapshot briefly to stamp @rk_win_plan_issue on the newly opened tab.
		var tabURL string
		if env.QueueSnapshot != nil {
			if freshQ, err := env.QueueSnapshot(ctx); err == nil {
				for _, qit := range freshQ {
					if qit.ID == itemID && qit.Pane != "" {
						tabURL = stampAndResolveTab(ctx, env, qit.Pane, iss.Identifier, false)
						break
					}
				}
			}
		}
		if tabURL != "" {
			_, _ = env.Linear.CreateComment(ctx, iss.ID, fmt.Sprintf("Dispatched in HexoKit workspace `%s`: %s", env.Workspace, tabURL))
		}

		g.Issues[idx].StateName = linear.StateInProgress
		g.Issues[idx].CanonicalState = linear.StateInProgress
		res.Actions = append(res.Actions, Action{
			Kind:     ActionDispatch,
			IssueKey: iss.Identifier,
			Detail:   fmt.Sprintf("dispatched %s (runner=%s, deliverable=%s, unlocks=%d)", iss.Kind, runner, deliverable, ci.UnlockCount),
			Applied:  true,
			TabURL:   tabURL,
		})
		res.Changed = true
		newlyDispatched = true
		dispatchedAny = true
		capacity.Take()
	}

	// ── 6. QUIESCENCE & NOTIFICATIONS ────────────────────────────────────────
	finalFrontier := linear.ComputeFrontier(g)
	res.Frontier = finalFrontier
	res.HITLQuiescent = finalFrontier.HITLQuiescent
	res.PlanComplete = finalFrontier.PlanComplete

	syncProjectStatus(ctx, env, g, finalFrontier, dispatchedAny, &res, opts.DryRun)
	notifyHuman(ctx, env, g, &res, opts.DryRun)

	// If any issue moved to Done and newly unblocked work may need a follow-up
	// pass (e.g. after auto-merge or dispatch), wake the operator loop cleanly.
	if !opts.DryRun && res.Changed && env.Wake != nil && (newlyDispatched || len(finalFrontier.AIFrontier) > 0) {
		env.Wake(ctx, "plan-tick:"+g.Project.SlugID)
	}

	return res, nil
}

type retryKind int

const (
	retryNone retryKind = iota
	retryDead
	retryFinished
)

// retryKindFor classifies a Ready AI issue whose existing Autopilot attempt has
// no live pane so Tick can reset the stale entry and re-dispatch it.
func retryKindFor(iss linear.Issue, ap autopilot.QueueSnapshotItem, hasAP bool, panes map[string]operator.PaneInfo) retryKind {
	if iss.CanonicalState != linear.StateReady || iss.Actor != linear.ActorAI || !hasAP {
		return retryNone
	}
	if paneAlive(ap, panes) {
		return retryNone
	}
	if ap.Done {
		return retryFinished
	}
	if len(ap.EscalatedKeys) > 0 || ap.Pane != "" {
		return retryDead
	}
	return retryNone
}

type driftDiff struct {
	upKey      string
	oldHash    string
	newHash    string
	oldSummary string
	newSummary string
}

func captureUpstreamResults(g *linear.PlanGraph, iss linear.Issue) map[string]autopilot.UpstreamResultSnapshot {
	deps := directUpstream(g, iss)
	if len(deps) == 0 {
		return nil
	}
	var out map[string]autopilot.UpstreamResultSnapshot
	for _, dep := range deps {
		if dep.Result == nil || dep.Result.Hash == "" {
			continue
		}
		if out == nil {
			out = make(map[string]autopilot.UpstreamResultSnapshot)
		}
		out[dep.Identifier] = autopilot.UpstreamResultSnapshot{
			Hash:    dep.Result.Hash,
			Summary: clipDriftSummary(dep.Result.Body),
		}
	}
	return out
}

func clipDriftSummary(body string) string {
	trimmed := strings.TrimSpace(body)
	if first, rest, ok := strings.Cut(trimmed, "\n"); ok && strings.EqualFold(strings.TrimSpace(first), "## result") {
		if r := strings.TrimSpace(rest); r != "" {
			trimmed = r
		}
	}
	return textclip.Truncate(trimmed, MaxGistBytes)
}

func detectUpstreamDrift(g *linear.PlanGraph, recorded map[string]autopilot.UpstreamResultSnapshot) []driftDiff {
	byKey := make(map[string]linear.Issue, len(g.Issues))
	for _, it := range g.Issues {
		byKey[it.Identifier] = it
	}
	keys := make([]string, 0, len(recorded))
	for k := range recorded {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var diffs []driftDiff
	for _, upKey := range keys {
		snap := recorded[upKey]
		up, ok := byKey[upKey]
		if !ok || up.Result == nil {
			diffs = append(diffs, driftDiff{
				upKey:      upKey,
				oldHash:    shortDriftHash(snap.Hash),
				newHash:    "(removed)",
				oldSummary: fallbackSummary(snap.Summary),
				newSummary: "(no ## Result present)",
			})
			continue
		}
		if up.Result.Hash != snap.Hash {
			diffs = append(diffs, driftDiff{
				upKey:      upKey,
				oldHash:    shortDriftHash(snap.Hash),
				newHash:    shortDriftHash(up.Result.Hash),
				oldSummary: fallbackSummary(snap.Summary),
				newSummary: fallbackSummary(clipDriftSummary(up.Result.Body)),
			})
		}
	}
	return diffs
}

func shortDriftHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

func fallbackSummary(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(empty)"
	}
	return s
}

func formatDriftComment(issueKey string, diffs []driftDiff) string {
	var b strings.Builder
	b.WriteString(DriftCommentPrefix)
	b.WriteString("\n\n")
	for _, d := range diffs {
		fmt.Fprintf(&b, "- **%s**: `%s` -> `%s`\n  - Before: %s\n  - Now: %s\n",
			d.upKey, d.oldHash, d.newHash, d.oldSummary, d.newSummary)
	}
	fmt.Fprintf(&b, "\nRun `xk plan retry %s` to restart with the updated upstream `## Result`, or cancel this issue.", issueKey)
	return b.String()
}

func formatDriftDetail(diffs []driftDiff) string {
	keys := make([]string, 0, len(diffs))
	for _, d := range diffs {
		keys = append(keys, fmt.Sprintf("%s (%s -> %s)", d.upKey, d.oldHash, d.newHash))
	}
	return "upstream ## Result drifted: " + strings.Join(keys, ", ")
}

func resolveNeedsCodeFrom(
	ctx context.Context,
	env Env,
	g *linear.PlanGraph,
	iss linear.Issue,
	policy linear.ProjectPolicy,
	repoPath string,
	queueByID map[string]autopilot.QueueSnapshotItem,
) []string {
	byKey := make(map[string]linear.Issue, len(g.Issues))
	for _, item := range g.Issues {
		byKey[item.Identifier] = item
	}
	issRepo := iss.Repo
	if issRepo == "" {
		issRepo = policy.DefaultRepo
	}
	var refs []string
	seen := map[string]bool{}
	for _, bKey := range iss.BlockedBy {
		blocker, ok := byKey[bKey]
		if !ok || blocker.Kind != linear.KindBuild || blocker.CanonicalState != linear.StateInReview {
			continue
		}
		bRepo := blocker.Repo
		if bRepo == "" {
			bRepo = policy.DefaultRepo
		}
		if issRepo == "" || bRepo == "" || !strings.EqualFold(issRepo, bRepo) {
			continue
		}
		branch := ""
		if ap, hasAP := queueByID[AutopilotItemID(env.Workspace, bKey)]; hasAP && strings.TrimSpace(ap.Branch) != "" {
			branch = strings.TrimSpace(ap.Branch)
		} else if env.PR != nil {
			if pr, err := env.PR.FindIssuePR(ctx, repoPath, "", bKey); err == nil && strings.TrimSpace(pr.HeadRef) != "" {
				branch = strings.TrimSpace(pr.HeadRef)
			}
		}
		if branch != "" && !seen[branch] {
			seen[branch] = true
			refs = append(refs, branch)
		}
	}
	return refs
}

func (e Env) hasHostIdentity() bool {
	return e.IsSelfHost != nil || strings.TrimSpace(e.SelfHost) != ""
}

func (e Env) ownsHost(owner string) bool {
	if e.IsSelfHost != nil {
		return e.IsSelfHost(owner)
	}
	return strings.EqualFold(strings.TrimSpace(owner), strings.TrimSpace(e.SelfHost))
}

func resolvePrimaryTeamID(g *linear.PlanGraph) string {
	if len(g.Project.Teams) > 0 && g.Project.Teams[0].ID != "" {
		return g.Project.Teams[0].ID
	}
	for _, iss := range g.Issues {
		if iss.TeamID != "" {
			return iss.TeamID
		}
	}
	return ""
}

func effectiveIssueMode(iss linear.Issue, pol linear.ProjectPolicy) string {
	if iss.Mode != "" && iss.Mode != linear.MergeModePlain {
		return iss.Mode
	}
	if pol.MergeMode != "" && pol.MergeMode != linear.MergeModePlain {
		return pol.MergeMode
	}
	return linear.MergeModeCherryPickLadder
}

func canAutoMergePolicy(policy linear.ProjectPolicy, effMode string, pr PRInfo) bool {
	if policy.Authority != linear.AuthorityDeliver || !pr.ChecksGreen {
		return false
	}
	switch effMode {
	case linear.MergeModeMergeAuto:
		return policy.BaseBranch == "" || pr.BaseRefName == policy.BaseBranch
	case linear.MergeModeIntegrationBranch:
		return policy.BaseBranch != "" && pr.BaseRefName == policy.BaseBranch
	default:
		return false
	}
}

func canAutoMergePR(policy linear.ProjectPolicy, effMode string, pr PRInfo) bool {
	return !pr.IsDraft && canAutoMergePolicy(policy, effMode, pr)
}

// canAutoReadyDraftPR reports whether a still-Draft PR under deliver +
// merge-auto/integration-branch is safe to un-draft (`gh pr ready`) before
// auto-merging. It requires policy/mode/checks/base_branch eligibility
// (fail-closed on base_branch), a posted ## Result on Linear, and verified
// worker completion (fab ship done/skipped or finished non-fab worker) so
// in-flight apply/review/hydrate draft PRs are never un-drafted.
func canAutoReadyDraftPR(
	policy linear.ProjectPolicy,
	effMode string,
	pr PRInfo,
	iss linear.Issue,
	apItem autopilot.QueueSnapshotItem,
	hasAP bool,
	panes map[string]operator.PaneInfo,
	panesKnown bool,
	hasLivePanes bool,
) bool {
	if !pr.IsDraft || iss.Result == nil || !canAutoMergePolicy(policy, effMode, pr) {
		return false
	}
	if hasAP && apItem.Pane != "" {
		if hasLivePanes && !panesKnown {
			return false
		}
		if p, alive := panes[apItem.Pane]; alive {
			if p.Stage != "" {
				return operator.BuiltInCompleted("ship", p.Stage, p.DisplayState)
			}
			return apItem.Done || workerIdleOrGone(apItem, panes)
		}
	}
	if hasAP && !apItem.Done && apItem.Runner == autopilot.RunnerFab && apItem.Stage != "" {
		return apItem.Stage == "ship" || apItem.Stage == "review-pr"
	}
	return true
}

func dispatchBaseBranch(policy linear.ProjectPolicy, kind string, stackStrategy autopilot.StackStrategy, needsCodeFrom []string) string {
	if kind != linear.KindBuild || policy.BaseBranch == "" {
		return ""
	}
	if stackStrategy == autopilot.StackStrategyStacked && len(needsCodeFrom) > 0 {
		return ""
	}
	return policy.BaseBranch
}

func dispatchAutoMerge(policy linear.ProjectPolicy, kind, effMode string) bool {
	if policy.Authority != linear.AuthorityDeliver || kind != linear.KindBuild {
		return false
	}
	return effMode == linear.MergeModeMergeAuto ||
		(effMode == linear.MergeModeIntegrationBranch && policy.BaseBranch != "")
}

func paneAlive(ap autopilot.QueueSnapshotItem, panes map[string]operator.PaneInfo) bool {
	if ap.Pane == "" {
		return false
	}
	_, ok := panes[ap.Pane]
	return ok
}

func workerIdleOrGone(ap autopilot.QueueSnapshotItem, panes map[string]operator.PaneInfo) bool {
	if ap.Pane == "" {
		return true
	}
	p, ok := panes[ap.Pane]
	if !ok {
		return true
	}
	st := strings.ToLower(strings.TrimSpace(p.AgentState))
	return st == "idle" || st == "stopped" || st == "exited"
}

func stampAndResolveTab(ctx context.Context, env Env, paneID, issueKey string, dryRun bool) string {
	if paneID == "" {
		return ""
	}
	if !dryRun && env.StampTab != nil {
		_ = env.StampTab(ctx, paneID, issueKey)
	}
	if env.TabURL != nil {
		return env.TabURL(ctx, paneID)
	}
	return ""
}

func desiredProjectStatus(rawState string, f linear.FrontierSummary, dispatchedAny bool) (linear.ProjectStatusType, linear.ProjectStatusType, bool) {
	cur, err := linear.ParseProjectStatusType(rawState)
	if err != nil {
		return "", "", false
	}
	hasActive := dispatchedAny || len(f.Running) > 0 || len(f.InReview) > 0
	//exhaustive:enforce
	switch cur {
	case linear.ProjectStatusCanceled:
		// Human override: never automatically overwrite a canceled project.
		return cur, "", false
	case linear.ProjectStatusPaused:
		// Human override: respect a manually paused project.
		return cur, "", false
	case linear.ProjectStatusBacklog, linear.ProjectStatusPlanned:
		if f.PlanComplete {
			return cur, linear.ProjectStatusCompleted, true
		}
		if hasActive || len(f.Done) > 0 {
			return cur, linear.ProjectStatusStarted, true
		}
		return cur, "", false
	case linear.ProjectStatusStarted:
		if f.PlanComplete {
			return cur, linear.ProjectStatusCompleted, true
		}
		return cur, "", false
	case linear.ProjectStatusCompleted:
		if hasActive {
			return cur, linear.ProjectStatusStarted, true
		}
		return cur, "", false
	}
	return cur, "", false
}

func syncProjectStatus(
	ctx context.Context,
	env Env,
	g *linear.PlanGraph,
	f linear.FrontierSummary,
	dispatchedAny bool,
	res *TickResult,
	dryRun bool,
) {
	cur, target, ok := desiredProjectStatus(g.Project.State, f, dispatchedAny)
	if !ok {
		return
	}
	if dryRun {
		res.Actions = append(res.Actions, Action{
			Kind:    ActionProjectStatus,
			Detail:  fmt.Sprintf("would update project status: %s -> %s", cur, target),
			Applied: false,
		})
		res.Changed = true
		return
	}
	if err := env.Linear.UpdateProjectStatus(ctx, g.Project.ID, target); err != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("project status %s -> %s: %v", cur, target, err))
		return
	}
	g.Project.State = string(target)
	res.Frontier.Project.State = string(target)
	res.Actions = append(res.Actions, Action{
		Kind:    ActionProjectStatus,
		Detail:  fmt.Sprintf("updated project status: %s -> %s", cur, target),
		Applied: true,
	})
	res.Changed = true
}
