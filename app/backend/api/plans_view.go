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

	"hexokit/internal/gitinfo"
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

type planLeadView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Email       string `json:"email,omitempty"`
	IsMe        bool   `json:"is_me,omitempty"`
}

func toPlanLeadView(lead *linear.ProjectLead, viewer *linear.Viewer) *planLeadView {
	if lead == nil {
		return nil
	}
	isMe := false
	if viewer != nil {
		if lead.ID != "" && viewer.ID != "" {
			isMe = lead.ID == viewer.ID
		} else if viewer.ID == "" && lead.Email != "" && viewer.Email != "" {
			isMe = strings.EqualFold(lead.Email, viewer.Email)
		}
	}
	return &planLeadView{
		ID:          lead.ID,
		Name:        lead.Name,
		DisplayName: lead.DisplayName,
		Email:       lead.Email,
		IsMe:        isMe,
	}
}

type planRow struct {
	SlugID     string        `json:"slug_id"`
	OrgSlug    string        `json:"org_slug,omitempty"`
	OrgName    string        `json:"org_name,omitempty"`
	Workspaces []string      `json:"workspaces"`
	Name       string        `json:"name,omitempty"`
	URL        string        `json:"url,omitempty"`
	Lead       *planLeadView `json:"lead,omitempty"`
	OwnerHost  string        `json:"owner_host,omitempty"`
	*planRowSummary
	Error string `json:"error,omitempty"`
}

type planList struct {
	Configured bool      `json:"configured"`
	LocalHost  string    `json:"local_host,omitempty"`
	KnownHosts []string  `json:"known_hosts,omitempty"`
	Plans      []planRow `json:"plans"`
}

type planProjectView struct {
	SlugID  string               `json:"slug_id"`
	OrgSlug string               `json:"org_slug,omitempty"`
	OrgName string               `json:"org_name,omitempty"`
	Name    string               `json:"name"`
	URL     string               `json:"url"`
	Lead    *planLeadView        `json:"lead,omitempty"`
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
	Project       planProjectView        `json:"project"`
	Workspaces    []string               `json:"workspaces"`
	ExecutionHost *planExecutionHostView `json:"execution_host,omitempty"`
	Issues        []planIssueView        `json:"issues"`
	HumanQueue    []string               `json:"human_queue"`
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
	localHost, knownHosts := s.knownPlanHosts()
	out := planList{
		Configured: configured,
		LocalHost:  localHost,
		KnownHosts: knownHosts,
		Plans:      []planRow{},
	}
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

func (s *Server) knownPlanHosts() (string, []string) {
	selfHost, _ := s.selfOwnerIdentity()
	localHost := cmp.Or(selfHost, "local")
	seen := map[string]bool{localHost: true}
	known := []string{localHost}
	for _, h := range s.loadRemoteHosts() {
		name := strings.TrimSpace(h.Name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		known = append(known, name)
	}
	slices.Sort(known)
	return localHost, known
}

func isTerminalProjectState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "completed", "canceled", "cancelled":
		return true
	default:
		return false
	}
}

func (s *Server) listCachedProjects(ctx context.Context, explicitOrg, label string) ([]linear.ProjectSummary, error) {
	if !s.useMultiAccountLinear() {
		if label != "" {
			return s.planCache().ListProjectsByLabel(ctx, label)
		}
		return s.planCache().ListProjects(ctx)
	}
	router, err := s.linearRouter()
	if err != nil {
		return nil, err
	}
	if explicitOrg != "" {
		hc, cerr := router.CacheFor(explicitOrg)
		if cerr != nil {
			return nil, cerr
		}
		var projects []linear.ProjectSummary
		if label != "" {
			projects, err = hc.ListProjectsByLabel(ctx, label)
		} else {
			projects, err = hc.ListProjects(ctx)
		}
		if err != nil {
			return nil, err
		}
		for i := range projects {
			oSlug, oName := s.planOrgInfo(explicitOrg, projects[i].URL)
			projects[i].OrgSlug = cmp.Or(projects[i].OrgSlug, oSlug)
			projects[i].OrgName = cmp.Or(projects[i].OrgName, oName)
		}
		return projects, nil
	}
	var res linear.ListProjectsAllResult
	if label != "" {
		res, err = router.ListProjectsByLabelAll(ctx, label)
	} else {
		res, err = router.ListProjectsAll(ctx)
	}
	for acct, aerr := range res.Errors {
		s.logger.Warn("plan list account failed", "account", acct, "err", aerr)
	}
	if err != nil {
		return nil, err
	}
	return res.Projects, nil
}

func (s *Server) appendUnboundPlanRows(ctx context.Context, out *planList, seenBound map[string]bool, explicitOrg string) {
	projects, err := s.listCachedProjects(ctx, explicitOrg, linear.PlanProjectLabel)
	if err != nil {
		s.logger.Warn("unbound plans unavailable", "err", err)
		return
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
	if proj.Lead != nil {
		viewer := s.planViewer(ctx, "", proj.OrgSlug, slug)
		row.Lead = toPlanLeadView(proj.Lead, viewer)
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
	lead := g.Project.Lead
	if lead == nil {
		lead = proj.Lead
	}
	if lead != nil {
		viewer := s.planViewer(ctx, accountKey, row.OrgSlug, row.SlugID)
		row.Lead = toPlanLeadView(lead, viewer)
	}
	row.OwnerHost = strings.TrimSpace(g.Project.Policy.OwnerHost)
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
	if g.Project.Lead != nil {
		viewer := s.planViewer(ctx, accountKey, row.OrgSlug, row.SlugID)
		row.Lead = toPlanLeadView(g.Project.Lead, viewer)
	}
	row.OwnerHost = strings.TrimSpace(g.Project.Policy.OwnerHost)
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

type planDiscoverRow struct {
	SlugID          string        `json:"slug_id"`
	Name            string        `json:"name"`
	State           string        `json:"state"`
	URL             string        `json:"url"`
	OrgSlug         string        `json:"org_slug,omitempty"`
	OrgName         string        `json:"org_name,omitempty"`
	Lead            *planLeadView `json:"lead,omitempty"`
	UpdatedAt       time.Time     `json:"updated_at"`
	Linked          bool          `json:"linked"`
	BoundWorkspaces []string      `json:"bound_workspaces,omitempty"`
}

type planDiscoverResponse struct {
	Configured bool              `json:"configured"`
	Projects   []planDiscoverRow `json:"projects"`
}

func matchesDiscoverQuery(tokens []string, p linear.ProjectSummary, slug string) bool {
	if len(tokens) == 0 {
		return true
	}
	fields := []string{
		strings.ToLower(p.Name),
		strings.ToLower(slug),
		strings.ToLower(p.OrgSlug),
		strings.ToLower(p.OrgName),
	}
	if p.Lead != nil {
		fields = append(fields,
			strings.ToLower(p.Lead.Name),
			strings.ToLower(p.Lead.DisplayName),
			strings.ToLower(p.Lead.Email),
		)
	}
	for _, tok := range tokens {
		matched := false
		for _, f := range fields {
			if f != "" && strings.Contains(f, tok) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// handlePlanDiscover serves GET /api/plans/discover: lightweight cached list of
// active Linear projects across connected orgs with linked status and live
// workspace bindings, without hydrating any project graphs.
func (s *Server) handlePlanDiscover(w http.ResponseWriter, r *http.Request) {
	explicitOrg, ok := planAccountParam(w, r)
	if !ok {
		return
	}
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))))

	if !s.planConfigured() {
		writeJSON(w, http.StatusOK, planDiscoverResponse{
			Configured: false,
			Projects:   []planDiscoverRow{},
		})
		return
	}

	ctx, cancel := planContext(r, planReadTimeout)
	defer cancel()

	bindings, _, err := s.planBindings(ctx)
	if err != nil {
		s.writePlanError(w, planErrorf(http.StatusInternalServerError, "%v", err))
		return
	}

	projects, err := s.listCachedProjects(ctx, explicitOrg, "")
	if err != nil {
		s.writePlanError(w, err)
		return
	}

	rows := []planDiscoverRow{}
	for _, p := range projects {
		if isTerminalProjectState(p.State) {
			continue
		}
		if explicitOrg != "" && p.OrgSlug != "" && p.OrgSlug != explicitOrg {
			continue
		}
		slug := cmp.Or(p.SlugID, p.ID)
		if slug == "" {
			continue
		}
		if !matchesDiscoverQuery(tokens, p, slug) {
			continue
		}
		var leadView *planLeadView
		if p.Lead != nil {
			viewer := s.planViewer(ctx, explicitOrg, p.OrgSlug, slug)
			leadView = toPlanLeadView(p.Lead, viewer)
		}
		bound := planWorkspacesForSummary(bindings, p)
		rows = append(rows, planDiscoverRow{
			SlugID:          slug,
			Name:            cmp.Or(p.Name, slug),
			State:           p.State,
			URL:             p.URL,
			OrgSlug:         p.OrgSlug,
			OrgName:         p.OrgName,
			Lead:            leadView,
			UpdatedAt:       p.UpdatedAt,
			Linked:          p.HasLabel(linear.PlanProjectLabel),
			BoundWorkspaces: bound,
		})
	}
	writeJSON(w, http.StatusOK, planDiscoverResponse{
		Configured: true,
		Projects:   rows,
	})
}

func planWorkspacesForSummary(bindings map[string]string, p linear.ProjectSummary) []string {
	var out []string
	pOrg := cmp.Or(p.OrgSlug, linear.ParseProjectRef(p.URL).OrgSlug)
	for server, raw := range bindings {
		parsed := linear.ParseProjectRef(raw)
		if parsed.OrgSlug != "" && pOrg != "" && parsed.OrgSlug != pOrg {
			continue
		}
		if parsed.SlugID == p.SlugID || (p.ID != "" && parsed.SlugID == p.ID) {
			out = append(out, server)
		}
	}
	slices.Sort(out)
	return out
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
	var leadView *planLeadView
	if p.Lead != nil {
		viewer := s.planViewer(ctx, accountKey, orgSlug, p.SlugID)
		leadView = toPlanLeadView(p.Lead, viewer)
	}
	detail := planDetail{
		Project:          planProjectView{SlugID: p.SlugID, OrgSlug: orgSlug, OrgName: orgName, Name: p.Name, URL: p.URL, Lead: leadView, Content: p.Content, Policy: p.Policy},
		Workspaces:       workspaces,
		ExecutionHost:    s.buildPlanExecutionHostView(g, board, workspaces),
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
		issueIdx int
		tabIdx   int
		server   string
		paneID   string
	}
	var targets []captureTarget
	for i, iss := range detail.Issues {
		if !stuckKeys[iss.Identifier] {
			continue
		}
		issueTabs := tabs[iss.Identifier]
		for j, tab := range issueTabs {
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
			raw, err := s.planCapturePane(cctx, target.paneID, stuckPaneTailLines, target.server)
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
	view   planTabView
	window *tmux.WindowInfo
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
		if kind != linear.KindBuild || tab.window == nil || !gitinfo.IsLinkedWorktree(tab.window.GitRoot) {
			continue
		}
		if view = windowPR(tab.window); view != nil {
			break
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
