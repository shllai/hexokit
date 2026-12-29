package api

// plans_view.go — the read side of the plan routes: the live join of a Linear
// plan graph with workspace bindings, plan tabs and PR status.

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"hexokit/internal/config"
	"hexokit/internal/fabstatus"
	"hexokit/internal/gitinfo"
	"hexokit/internal/gridstore"
	"hexokit/internal/linear"
	"hexokit/internal/planmachine"
	"hexokit/internal/prstatus"
	"hexokit/internal/tmux"
)

type planCounts struct {
	NeedsYou        int `json:"needs_you"`
	AIReady         int `json:"ai_ready"`
	Running         int `json:"running"`
	InReview        int `json:"in_review"`
	WaitingCapacity int `json:"waiting_capacity"`
	Blocked         int `json:"blocked"`
	Backlog         int `json:"backlog"`
	Done            int `json:"done"`
}

// planRowSummary is the part of a list row that needs the plan from Linear.
type planRowSummary struct {
	Counts           planCounts `json:"counts"`
	HITLQuiescent    bool       `json:"hitl_quiescent"`
	PlanComplete     bool       `json:"plan_complete"`
	FetchedAt        time.Time  `json:"fetched_at"`
	Stale            bool       `json:"stale,omitempty"`
	StaleReason      string     `json:"stale_reason,omitempty"`
	RateLimitedUntil *time.Time `json:"rate_limited_until,omitempty"`
}

type planRow struct {
	SlugID     string   `json:"slug_id"`
	OrgSlug    string   `json:"org_slug,omitempty"`
	OrgName    string   `json:"org_name,omitempty"`
	Workspaces []string `json:"workspaces"`
	Name       string   `json:"name,omitempty"`
	URL        string   `json:"url,omitempty"`
	*planRowSummary
	Error string `json:"error,omitempty"`
}

type planList struct {
	Configured bool      `json:"configured"`
	Plans      []planRow `json:"plans"`
}

type planProjectView struct {
	SlugID  string               `json:"slug_id"`
	OrgSlug string               `json:"org_slug,omitempty"`
	OrgName string               `json:"org_name,omitempty"`
	Name    string               `json:"name"`
	URL     string               `json:"url"`
	Content string               `json:"content"`
	Policy  linear.ProjectPolicy `json:"policy"`
}

const (
	// stuckPaneTailLines bounds the plain-text pane capture attached to
	// stuck_agent blocker tabs on GET /api/plans/{id}.
	stuckPaneTailLines      = 16
	stuckPaneCaptureTimeout = 2 * time.Second
)

type planTabView struct {
	Server       string          `json:"server"`
	Session      string          `json:"session"`
	WindowID     string          `json:"window_id"`
	Workspace    string          `json:"workspace,omitempty"`
	TabID        string          `json:"tab_id,omitempty"`
	SurfaceID    string          `json:"surface_id,omitempty"`
	URL          string          `json:"url,omitempty"`
	Name         string          `json:"name"`
	AgentState   tmux.AgentState `json:"agent_state"`
	IdleDuration string          `json:"idle_duration,omitempty"`
	PaneTail     string          `json:"pane_tail,omitempty"`
}

type planPRView struct {
	Number  int    `json:"number"`
	URL     string `json:"url"`
	State   string `json:"state"`
	IsDraft bool   `json:"is_draft"`
	Checks  string `json:"checks"`
	Review  string `json:"review"`
}

type planIssueView struct {
	Identifier       string               `json:"identifier"`
	Title            string               `json:"title"`
	URL              string               `json:"url"`
	Description      string               `json:"description"`
	Kind             string               `json:"kind"`
	Actor            string               `json:"actor"`
	Repo             string               `json:"repo"`
	Mode             string               `json:"mode,omitempty"`
	ParentKey        string               `json:"parent_key,omitempty"`
	HasSubIssues     bool                 `json:"has_sub_issues,omitempty"`
	CanonicalState   string               `json:"canonical_state"`
	Bucket           linear.Bucket        `json:"bucket"`
	UnlockCount      int                  `json:"unlock_count"`
	Reason           string               `json:"reason"`
	Explanation      linear.Explanation   `json:"explanation"`
	Blocks           []string             `json:"blocks"`
	BlockedBy        []string             `json:"blocked_by"`
	UnmetBlockers    []string             `json:"unmet_blockers"`
	CanceledBlockers []string             `json:"canceled_blockers"`
	Result           *linear.ResultRecord `json:"result"`
	Tabs             []planTabView        `json:"tabs"`
	PR               *planPRView          `json:"pr"`
}

type planDetail struct {
	Project    planProjectView `json:"project"`
	Workspaces []string        `json:"workspaces"`
	Issues     []planIssueView `json:"issues"`
	HumanQueue []string        `json:"human_queue"`
	// ClearQueue is HumanQueue as cards, in the same order.
	ClearQueue       []planmachine.BlockerCard `json:"clear_queue"`
	HITLQuiescent    bool                      `json:"hitl_quiescent"`
	PlanComplete     bool                      `json:"plan_complete"`
	FetchedAt        time.Time                 `json:"fetched_at"`
	Stale            bool                      `json:"stale,omitempty"`
	StaleReason      string                    `json:"stale_reason,omitempty"`
	RateLimitedUntil *time.Time                `json:"rate_limited_until,omitempty"`
}

// planBoard is a plan's frontier with capacity holds applied, indexed by issue.
type planBoard struct {
	frontier linear.FrontierSummary
	byKey    map[string]linear.ClassifiedIssue
	held     int
}

func classifyPlan(g *linear.PlanGraph) planBoard {
	f := linear.ComputeFrontier(g)
	board := planBoard{frontier: f, byKey: map[string]linear.ClassifiedIssue{}}
	for _, bucket := range [][]linear.ClassifiedIssue{
		f.HumanFrontier, f.AIFrontier, f.Running, f.InReview, f.Blocked, f.Backlog, f.Containers, f.Done, f.Canceled,
	} {
		for _, ci := range bucket {
			board.byKey[ci.Issue.Identifier] = ci
		}
	}
	for key, reason := range planmachine.WaitingCapacity(f, 0) {
		ci := board.byKey[key]
		ci.Bucket = linear.BucketWaitingCapacity
		ci.Reason = reason
		ci.Explanation = planmachine.CapacityExplanation(reason)
		board.byKey[key] = ci
		board.held++
	}
	return board
}

func (b planBoard) counts() planCounts {
	f := b.frontier
	return planCounts{
		NeedsYou:        len(f.HumanFrontier),
		AIReady:         len(f.AIFrontier) - b.held,
		Running:         len(f.Running),
		InReview:        len(f.InReview),
		WaitingCapacity: b.held,
		Blocked:         len(f.Blocked),
		Backlog:         len(f.Backlog),
		Done:            len(f.Done),
	}
}

// handlePlanList serves GET /api/plans: the plans bound to a live workspace,
// plus non-terminal unbound Linear projects when ?include_unbound=1 (or true).
func (s *Server) handlePlanList(w http.ResponseWriter, r *http.Request) {
	inc := strings.TrimSpace(r.URL.Query().Get("include_unbound"))
	includeUnbound := inc == "1" || strings.EqualFold(inc, "true")
	explicitOrg, ok := planAccountParam(w, r)
	if !ok {
		return
	}

	ctx, cancel := planContext(r, planReadTimeout)
	defer cancel()
	bindings, _, err := s.planBindings(ctx)
	if err != nil {
		s.writePlanError(w, planErrorf(http.StatusInternalServerError, "%v", err))
		return
	}
	byRef := map[string][]string{}
	for server, ref := range bindings {
		byRef[ref] = append(byRef[ref], server)
	}
	configured := s.planConfigured()
	out := planList{Configured: configured, Plans: []planRow{}}
	refs := make([]string, 0, len(byRef))
	for ref := range byRef {
		refs = append(refs, ref)
	}
	slices.Sort(refs)
	seenBound := make(map[string]bool, len(refs)*2)
	for _, ref := range refs {
		parsed := linear.ParseProjectRef(ref)
		if explicitOrg != "" && parsed.OrgSlug != "" && parsed.OrgSlug != explicitOrg {
			continue
		}
		seenBound[ref] = true
		if parsed.SlugID != "" {
			seenBound[parsed.SlugID] = true
		}
		row := planRow{
			SlugID:     cmp.Or(parsed.SlugID, ref),
			OrgSlug:    parsed.OrgSlug,
			Workspaces: byRef[ref],
		}
		slices.Sort(row.Workspaces)
		if out.Configured {
			if projID := s.fillPlanRow(ctx, &row, ref, bindings); projID != "" {
				seenBound[projID] = true
			}
			seenBound[row.SlugID] = true
		}
		if explicitOrg != "" && row.OrgSlug != "" && row.OrgSlug != explicitOrg {
			continue
		}
		// A slugId and a UUID bound by different workspaces (or mixed bare and
		// qualified refs when unconfigured) name one plan.
		if idx := slices.IndexFunc(out.Plans, func(p planRow) bool {
			return p.SlugID == row.SlugID && (p.OrgSlug == "" || row.OrgSlug == "" || p.OrgSlug == row.OrgSlug)
		}); idx >= 0 {
			for _, ws := range row.Workspaces {
				if !slices.Contains(out.Plans[idx].Workspaces, ws) {
					out.Plans[idx].Workspaces = append(out.Plans[idx].Workspaces, ws)
				}
			}
			slices.Sort(out.Plans[idx].Workspaces)
			if out.Plans[idx].OrgSlug == "" && row.OrgSlug != "" {
				out.Plans[idx].OrgSlug = row.OrgSlug
			}
		} else {
			out.Plans = append(out.Plans, row)
		}
	}
	if includeUnbound && out.Configured {
		s.appendUnboundPlanRows(ctx, &out, seenBound, explicitOrg)
	}
	writeJSON(w, http.StatusOK, out)
}

func isTerminalProjectState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "completed", "canceled", "cancelled":
		return true
	default:
		return false
	}
}

func (s *Server) appendUnboundPlanRows(ctx context.Context, out *planList, seenBound map[string]bool, explicitOrg string) {
	var projects []linear.ProjectSummary
	if s.useMultiAccountLinear() {
		router, err := s.linearRouter()
		if err != nil {
			s.logger.Warn("unbound plans unavailable", "err", err)
			return
		}
		res, err := router.ListProjectsAll(ctx)
		for acct, aerr := range res.Errors {
			s.logger.Warn("unbound plans account failed", "account", acct, "err", aerr)
		}
		if err != nil {
			s.logger.Warn("unbound plans unavailable", "err", err)
			return
		}
		projects = res.Projects
	} else {
		var err error
		projects, err = s.planCache().ListProjects(ctx)
		if err != nil {
			s.logger.Warn("unbound plans unavailable", "err", err)
			return
		}
	}
	var candidates []linear.ProjectSummary
	for _, p := range projects {
		if explicitOrg != "" && p.OrgSlug != "" && p.OrgSlug != explicitOrg {
			continue
		}
		if seenBound[p.SlugID] || seenBound[p.ID] || isTerminalProjectState(p.State) {
			continue
		}
		slug := cmp.Or(p.SlugID, p.ID)
		if slug == "" {
			continue
		}
		seenBound[slug] = true
		if p.ID != "" {
			seenBound[p.ID] = true
		}
		candidates = append(candidates, p)
	}
	if len(candidates) == 0 {
		return
	}
	unboundRows := make([]planRow, len(candidates))
	slots := make(chan struct{}, planWorkspaceReads)
	var wg sync.WaitGroup
	for i, proj := range candidates {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			unboundRows[i] = s.buildUnboundPlanRow(ctx, proj)
		}()
	}
	wg.Wait()
	for _, row := range unboundRows {
		if !slices.ContainsFunc(out.Plans, func(p planRow) bool {
			return p.SlugID == row.SlugID && (p.OrgSlug == "" || row.OrgSlug == "" || p.OrgSlug == row.OrgSlug)
		}) {
			out.Plans = append(out.Plans, row)
		}
	}
}

func (s *Server) buildUnboundPlanRow(ctx context.Context, proj linear.ProjectSummary) planRow {
	slug := cmp.Or(proj.SlugID, proj.ID)
	row := planRow{
		SlugID:     slug,
		OrgSlug:    proj.OrgSlug,
		OrgName:    proj.OrgName,
		Workspaces: []string{},
		Name:       cmp.Or(proj.Name, slug),
		URL:        proj.URL,
	}
	accountKey, _, g, err := s.loadPlanAccount(ctx, proj.OrgSlug, slug)
	if err != nil {
		s.logger.Warn("unbound plan unavailable", "project", slug, "err", err)
		_, row.Error = planErrorStatus(err)
		return row
	}
	board := classifyPlan(g)
	row.SlugID = cmp.Or(g.Project.SlugID, slug)
	row.Name = cmp.Or(g.Project.Name, row.Name)
	row.URL = cmp.Or(g.Project.URL, row.URL)
	if row.OrgSlug == "" || row.OrgName == "" {
		oSlug, oName := s.planOrgInfo(accountKey, g.Project.URL)
		if row.OrgSlug == "" {
			row.OrgSlug = oSlug
		}
		if row.OrgName == "" {
			row.OrgName = oName
		}
	}
	row.planRowSummary = &planRowSummary{
		Counts:           board.counts(),
		HITLQuiescent:    board.frontier.HITLQuiescent,
		PlanComplete:     board.frontier.PlanComplete,
		FetchedAt:        g.FetchedAt,
		Stale:            g.Stale,
		StaleReason:      g.StaleReason,
		RateLimitedUntil: g.RateLimitedUntil,
	}
	return row
}

func (s *Server) fillPlanRow(ctx context.Context, row *planRow, rawRef string, bindings map[string]string) string {
	accountKey, _, g, err := s.loadPlanAccount(ctx, row.OrgSlug, rawRef)
	if err != nil {
		s.logger.Warn("plan unavailable", "project", rawRef, "err", err)
		_, row.Error = planErrorStatus(err)
		return ""
	}
	board := classifyPlan(g)
	row.SlugID = g.Project.SlugID
	row.OrgSlug, row.OrgName = s.planOrgInfo(accountKey, g.Project.URL)
	row.Workspaces = planWorkspaces(bindings, g.Project)
	row.Name = g.Project.Name
	row.URL = g.Project.URL
	row.planRowSummary = &planRowSummary{
		Counts:           board.counts(),
		HITLQuiescent:    board.frontier.HITLQuiescent,
		PlanComplete:     board.frontier.PlanComplete,
		FetchedAt:        g.FetchedAt,
		Stale:            g.Stale,
		StaleReason:      g.StaleReason,
		RateLimitedUntil: g.RateLimitedUntil,
	}
	return g.Project.ID
}

// handlePlanGet serves GET /api/plans/{id}.
func (s *Server) handlePlanGet(w http.ResponseWriter, r *http.Request) {
	slug, ok := planIDParam(w, r)
	if !ok {
		return
	}
	explicitOrg, ok := planAccountParam(w, r)
	if !ok {
		return
	}
	ctx, cancel := planContext(r, planReadTimeout)
	defer cancel()
	accountKey, _, g, err := s.loadPlanAccount(ctx, explicitOrg, slug)
	if err != nil {
		s.writePlanError(w, err)
		return
	}
	detail, err := s.planDetailWithAccount(ctx, accountKey, g)
	if err != nil {
		s.writePlanError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) planDetailWithAccount(ctx context.Context, accountKey string, g *linear.PlanGraph) (planDetail, error) {
	workspaces, _, err := s.boundWorkspaces(ctx, g.Project)
	if err != nil {
		return planDetail{}, planErrorf(http.StatusInternalServerError, "%v", err)
	}
	tabs, _, _ := s.planTabs(ctx, workspaces)
	var snapshot map[string]prstatus.PRStatus
	prs := s.planPRs()
	if prs != nil {
		snapshot = prs.Snapshot()
	}
	board := classifyPlan(g)
	p := g.Project
	orgSlug, orgName := s.planOrgInfo(accountKey, p.URL)
	detail := planDetail{
		Project:          planProjectView{SlugID: p.SlugID, OrgSlug: orgSlug, OrgName: orgName, Name: p.Name, URL: p.URL, Content: p.Content, Policy: p.Policy},
		Workspaces:       workspaces,
		Issues:           make([]planIssueView, 0, len(g.Issues)),
		HumanQueue:       []string{},
		ClearQueue:       planmachine.ClearQueue(g),
		HITLQuiescent:    board.frontier.HITLQuiescent,
		PlanComplete:     board.frontier.PlanComplete,
		FetchedAt:        g.FetchedAt,
		Stale:            g.Stale,
		StaleReason:      g.StaleReason,
		RateLimitedUntil: g.RateLimitedUntil,
	}
	for _, ci := range board.frontier.HumanFrontier {
		detail.HumanQueue = append(detail.HumanQueue, ci.Issue.Identifier)
	}
	for _, iss := range g.Issues {
		view := planIssue(iss, board.byKey[iss.Identifier])
		issueTabs := tabs[iss.Identifier]
		for _, tab := range issueTabs {
			view.Tabs = append(view.Tabs, tab.view)
		}
		view.PR = planIssuePR(iss.Identifier, iss.Kind, issueTabs, prs, snapshot)
		detail.Issues = append(detail.Issues, view)
	}
	s.populateStuckPaneTails(ctx, &detail, tabs)
	return detail, nil
}

// populateStuckPaneTails captures the trailing pane lines concurrently for live
// tabs belonging to stuck_agent blocker cards. Capture failures or timeouts
// leave PaneTail empty and never fail GET /api/plans/{id}.
func (s *Server) populateStuckPaneTails(ctx context.Context, detail *planDetail, tabs map[string][]planTab) {
	stuckKeys := make(map[string]bool)
	for _, card := range detail.ClearQueue {
		if card.Type == planmachine.BlockerStuckAgent {
			stuckKeys[card.Key] = true
		}
	}
	if len(stuckKeys) == 0 {
		return
	}

	type captureTarget struct {
		issueIdx   int
		tabIdx     int
		server     string
		paneID     string
		gridMuxID  string
		gridTermID uint64
	}
	var targets []captureTarget
	for i, iss := range detail.Issues {
		if !stuckKeys[iss.Identifier] {
			continue
		}
		issueTabs := tabs[iss.Identifier]
		for j, tab := range issueTabs {
			if tab.gridMuxID != "" && tab.gridTermID != 0 {
				targets = append(targets, captureTarget{
					issueIdx:   i,
					tabIdx:     j,
					server:     tab.view.Server,
					paneID:     tab.view.SurfaceID,
					gridMuxID:  tab.gridMuxID,
					gridTermID: tab.gridTermID,
				})
				continue
			}
			if tab.window == nil {
				continue
			}
			paneID, ok := activePaneID(*tab.window)
			if !ok {
				continue
			}
			targets = append(targets, captureTarget{
				issueIdx: i,
				tabIdx:   j,
				server:   tab.view.Server,
				paneID:   paneID,
			})
		}
	}
	if len(targets) == 0 {
		return
	}

	results := make([]string, len(targets))
	slots := make(chan struct{}, planWorkspaceReads)
	var wg sync.WaitGroup
	for idx, target := range targets {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			cctx, cancel := context.WithTimeout(ctx, stuckPaneCaptureTimeout)
			defer cancel()
			var (
				raw string
				err error
			)
			if target.gridMuxID != "" && target.gridTermID != 0 && s.plans.capturePane == nil {
				if sv := s.getGridService(); sv != nil {
					raw, err = sv.CaptureTerminalTail(cctx, target.gridMuxID, target.gridTermID, stuckPaneTailLines)
				}
			} else {
				raw, err = s.planCapturePane(cctx, target.paneID, stuckPaneTailLines, target.server)
			}
			if err != nil {
				s.logger.Warn("stuck_agent pane tail capture failed",
					"server", target.server, "pane", target.paneID, "err", err)
				return
			}
			if trimmed := tailLines(raw, stuckPaneTailLines); trimmed != "" {
				results[idx] = trimmed
			}
		}()
	}
	wg.Wait()

	for idx, target := range targets {
		if results[idx] != "" {
			detail.Issues[target.issueIdx].Tabs[target.tabIdx].PaneTail = results[idx]
		}
	}
}

func planIssue(iss linear.Issue, ci linear.ClassifiedIssue) planIssueView {
	return planIssueView{
		Identifier:       iss.Identifier,
		Title:            iss.Title,
		URL:              iss.URL,
		Description:      iss.Description,
		Kind:             iss.Kind,
		Actor:            iss.Actor,
		Repo:             iss.Repo,
		Mode:             iss.Mode,
		ParentKey:        iss.ParentKey,
		HasSubIssues:     iss.HasSubIssues,
		CanonicalState:   iss.CanonicalState,
		Bucket:           ci.Bucket,
		UnlockCount:      ci.UnlockCount,
		Reason:           ci.Reason,
		Explanation:      ci.Explanation,
		Blocks:           append([]string{}, iss.Blocks...),
		BlockedBy:        append([]string{}, iss.BlockedBy...),
		UnmetBlockers:    append([]string{}, ci.UnmetBlockers...),
		CanceledBlockers: append([]string{}, ci.CanceledBlockers...),
		Result:           iss.Result,
		Tabs:             []planTabView{},
	}
}

// planTab is a live tab linked to an issue, with the joined window state.
type planTab struct {
	view       planTabView
	window     *tmux.WindowInfo
	gridMuxID  string
	gridTermID uint64
	gridCwd    string
}

// workspaceTabs is one read of a workspace's plan tabs by issue key. A
// workspace that cannot be listed is unlisted and has none; one whose window
// state cannot be read in full is unread and keeps its tabs, with whatever
// state was read.
type workspaceTabs struct {
	tabs             map[string][]planTab
	unlisted, unread bool
}

// readWorkspaceTabs reads the workspaces concurrently; result i is workspace i.
func (s *Server) readWorkspaceTabs(ctx context.Context, workspaces []string) []workspaceTabs {
	reads := make([]workspaceTabs, len(workspaces))
	s.eachWorkspace(ctx, workspaces, func(ctx context.Context, i int, server string) {
		reads[i] = s.readPlanTabs(ctx, server)
	})
	return reads
}

func (s *Server) readPlanTabs(ctx context.Context, server string) workspaceTabs {
	if s.useGridPlans() && s.plans.issueWindows == nil {
		return s.readGridPlanTabs(ctx, server)
	}
	read := workspaceTabs{tabs: map[string][]planTab{}}
	stamped, err := s.planIssueWindows(ctx, server)
	if err != nil {
		s.logger.Warn("plan tabs unreadable", "server", server, "err", err)
		read.unlisted = true
		return read
	}
	if len(stamped) == 0 {
		return read
	}
	windows, err := s.windowsByID(ctx, server)
	if err == nil {
		err = tabStateGap(stamped, windows)
	}
	if err != nil {
		s.logger.Warn("plan tab state unreadable", "server", server, "err", err)
		read.unread = true
	}
	for _, w := range stamped {
		tab := planTab{
			view:   planTabView{Server: server, Session: w.Session, WindowID: w.WindowID, Name: w.Name},
			window: windows[w.WindowID],
		}
		if tab.window != nil {
			tab.view.AgentState = tab.window.AgentState
			tab.view.IdleDuration = tab.window.AgentIdleDuration
		}
		read.tabs[w.IssueKey] = append(read.tabs[w.IssueKey], tab)
	}
	return read
}

func (s *Server) readGridPlanTabs(ctx context.Context, workspace string) workspaceTabs {
	read := workspaceTabs{tabs: map[string][]planTab{}}
	sv := s.getGridService()
	if sv == nil {
		read.unlisted = true
		return read
	}
	stamped, err := sv.Store().ListPlanIssueTabs(workspace)
	if err != nil {
		s.logger.Warn("grid plan tabs unreadable", "workspace", workspace, "err", err)
		read.unlisted = true
		return read
	}
	if len(stamped) == 0 {
		return read
	}
	rec, rerr := sv.ReconcileWorkspace(ctx, workspace)
	if rerr != nil || rec.StoreState != gridstore.StoreOK {
		s.logger.Warn("grid plan tab reconcile incomplete", "workspace", workspace, "err", rerr)
		read.unread = true
	}
	nowUnix := s.now().Unix()
	for _, t := range stamped {
		tabURL := "/workspace/" + t.WorkspaceSlug + "/" + t.TabID
		if t.SurfaceID != "" {
			tabURL += "#" + t.SurfaceID
		}
		view := planTabView{
			Server:    t.WorkspaceSlug,
			Session:   t.WorkspaceSlug,
			WindowID:  t.TabID,
			Workspace: t.WorkspaceSlug,
			TabID:     t.TabID,
			SurfaceID: t.SurfaceID,
			URL:       tabURL,
			Name:      t.TabTitle,
		}
		cwd := t.Cwd
		muxID := t.MuxID
		termID := t.TerminalID
		if rerr == nil && rec.Surfaces != nil {
			if rs, ok := rec.Surfaces[t.SurfaceID]; ok && rs.Terminal != nil {
				if rs.Terminal.Cwd != "" {
					cwd = rs.Terminal.Cwd
				}
				if rs.Terminal.MuxID != "" {
					muxID = rs.Terminal.MuxID
				}
				if rs.Terminal.TerminalID != 0 {
					termID = rs.Terminal.TerminalID
				}
				if rs.Terminal.Agent != nil {
					view.AgentState = mapGridAgentState(rs.Terminal.Agent.State)
					if rs.Terminal.Agent.StateAt > 0 && nowUnix >= rs.Terminal.Agent.StateAt {
						view.IdleDuration = tmux.FormatAgentDuration(nowUnix - rs.Terminal.Agent.StateAt)
					}
				}
			}
		}
		read.tabs[t.IssueKey] = append(read.tabs[t.IssueKey], planTab{
			view:       view,
			gridMuxID:  muxID,
			gridTermID: termID,
			gridCwd:    cwd,
		})
	}
	return read
}

func mapGridAgentState(raw string) tmux.AgentState {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "working", "busy", "running":
		return tmux.AgentStateActive
	default:
		return tmux.ParseAgentState(strings.ToLower(strings.TrimSpace(raw)))
	}
}

// planTabs merges the plan tabs of the workspaces, in their order, and names
// those that were unlisted or unread.
func (s *Server) planTabs(ctx context.Context, workspaces []string) (tabs map[string][]planTab, unlisted, unread []string) {
	tabs = map[string][]planTab{}
	for i, read := range s.readWorkspaceTabs(ctx, workspaces) {
		if read.unlisted {
			unlisted = append(unlisted, workspaces[i])
		}
		if read.unread {
			unread = append(unread, workspaces[i])
		}
		for key, found := range read.tabs {
			tabs[key] = append(tabs[key], found...)
		}
	}
	return tabs, unlisted, unread
}

// tabStateGap reports a listed tab whose window state is missing. tmux helpers
// return most failed reads as an empty result rather than an error, so an
// absent window or one with no pane was not read. A window that closed between
// the two reads looks the same until the next listing drops it.
func tabStateGap(stamped []tmux.PlanIssueWindow, windows map[string]*tmux.WindowInfo) error {
	for _, w := range stamped {
		if state := windows[w.WindowID]; state == nil || len(state.Panes) == 0 {
			return fmt.Errorf("no window state for tab %s", w.WindowID)
		}
	}
	return nil
}

func (s *Server) windowsByID(ctx context.Context, server string) (map[string]*tmux.WindowInfo, error) {
	sessions, err := s.sessions.FetchSessions(ctx, server)
	if err != nil {
		return nil, err
	}
	out := map[string]*tmux.WindowInfo{}
	for si := range sessions {
		for wi := range sessions[si].Windows {
			w := &sessions[si].Windows[wi]
			out[w.WindowID] = w
		}
	}
	return out, nil
}

// planIssuePR resolves an issue's PR without running gh: the PR already derived
// for a live tab, else a cached PR naming the issue key. snapshot supplies the
// freshest status for the URL.
//
// A tab's PR counts only for a build in a linked worktree: a tab in the repo
// checkout, such as a chart tab, carries whatever PR that checkout's branch has.
func planIssuePR(key, kind string, tabs []planTab, prs planPRSource, snapshot map[string]prstatus.PRStatus) *planPRView {
	var view *planPRView
	for _, tab := range tabs {
		if kind != linear.KindBuild {
			continue
		}
		if tab.window != nil {
			if !gitinfo.IsLinkedWorktree(tab.window.GitRoot) {
				continue
			}
			if view = windowPR(tab.window); view != nil {
				break
			}
			continue
		}
		if tab.gridCwd != "" {
			if view = gridTabPR(tab.gridCwd); view != nil {
				break
			}
		}
	}
	if view == nil {
		if prs == nil {
			return nil
		}
		st, ok := prs.FindByIssueKey(key)
		if !ok {
			return nil
		}
		view = &planPRView{Number: st.Number, URL: st.URL, State: st.State, IsDraft: st.IsDraft, Checks: st.Checks, Review: st.ReviewDecision}
	}
	if st, ok := snapshot[view.URL]; ok {
		view.State, view.IsDraft, view.Checks, view.Review = st.State, st.IsDraft, st.Checks, st.ReviewDecision
	}
	return view
}

func gridTabPR(cwd string) *planPRView {
	gitRoot := config.FindGitRoot(cwd)
	if !gitinfo.IsLinkedWorktree(gitRoot) {
		return nil
	}
	fabSt := fabstatus.NewMemo().Derive(cwd)
	for i := len(fabSt.PRURLs) - 1; i >= 0; i-- {
		rawURL := fabSt.PRURLs[i]
		_, number, ok := prstatus.PRRepoAndNumberFromURL(rawURL)
		if !ok {
			continue
		}
		prstatus.RegisterURL(rawURL)
		view := &planPRView{Number: number, URL: rawURL}
		if br, resolved := prstatus.SnapshotURLPR(rawURL); resolved && br != nil {
			if br.URL != "" {
				view.URL = br.URL
			}
			if br.Number > 0 {
				view.Number = br.Number
			}
			view.State = prstatus.MapBranchState(br.State)
			view.IsDraft = br.IsDraft
		}
		return view
	}
	bctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	if branch := gitinfo.ResolveBranches(bctx, []string{gitRoot})[gitRoot]; branch != "" {
		prstatus.Register(gitRoot, branch)
		if br, ok := prstatus.SnapshotBranchPR(gitRoot, branch); ok && br != nil && br.URL != "" && br.Number > 0 {
			return &planPRView{
				Number:  br.Number,
				URL:     br.URL,
				State:   prstatus.MapBranchState(br.State),
				IsDraft: br.IsDraft,
			}
		}
	}
	return nil
}

func windowPR(w *tmux.WindowInfo) *planPRView {
	if w == nil || w.PrURL == nil || *w.PrURL == "" {
		return nil
	}
	view := &planPRView{URL: *w.PrURL, State: w.PrState, IsDraft: w.PrIsDraft}
	if w.PrNumber != nil {
		view.Number = *w.PrNumber
	}
	return view
}
