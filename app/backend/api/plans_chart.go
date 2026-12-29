package api

// plans_chart.go — POST /api/plans/{id}/issues/{key}/chart: focus the issue's
// tab, or spawn one that works the issue out with the human.
//
// Like POST /api/riff, a spawn's aggregate time may exceed the 5s tmux rule;
// each subprocess keeps its own bound.

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"hexokit/internal/gridstore"
	"hexokit/internal/linear"
	"hexokit/internal/planmachine"
	"hexokit/internal/riff"
	"hexokit/internal/tmux"
	"hexokit/internal/validate"
)

type planChartBody struct {
	Server      string `json:"server"`
	Workspace   string `json:"workspace"`
	Session     string `json:"session"`
	AgentPreset string `json:"agent_preset"`
}

func (b planChartBody) targetWorkspace() string {
	return cmp.Or(strings.TrimSpace(b.Workspace), strings.TrimSpace(b.Server))
}

func (b planChartBody) validate(useGrid bool) string {
	if useGrid {
		ws := strings.TrimSpace(b.Workspace)
		srv := strings.TrimSpace(b.Server)
		if ws != "" && srv != "" && ws != srv {
			return "workspace and server disagree"
		}
		target := b.targetWorkspace()
		if target != "" && gridstore.ValidateWorkspaceID(target) != nil && gridstore.ValidateWorkspaceSlug(target) != nil {
			return "invalid workspace slug or id"
		}
	} else {
		if b.Workspace != "" {
			if gridstore.ValidateWorkspaceID(b.Workspace) != nil && gridstore.ValidateWorkspaceSlug(b.Workspace) != nil {
				return "invalid workspace slug or id"
			}
		}
		if b.Server != "" {
			if msg := validate.ValidateServerName(b.Server); msg != "" {
				return msg
			}
		}
	}
	if b.Session != "" {
		if msg := validate.ValidateName(b.Session, "Session name"); msg != "" {
			return msg
		}
	}
	if b.AgentPreset != "" {
		return validate.ValidateAgentPresetName(b.AgentPreset)
	}
	return ""
}

type planChartResponse struct {
	Server    string `json:"server"`
	Session   string `json:"session"`
	WindowID  string `json:"window_id"`
	Workspace string `json:"workspace,omitempty"`
	TabID     string `json:"tab_id,omitempty"`
	SurfaceID string `json:"surface_id,omitempty"`
	URL       string `json:"url,omitempty"`
	Created   bool   `json:"created"`
}

func (s *Server) handlePlanChart(w http.ResponseWriter, r *http.Request) {
	slug, key, ok := planIssueParams(w, r)
	if !ok {
		return
	}
	explicitOrg, ok := planAccountParam(w, r)
	if !ok {
		return
	}
	var body planChartBody
	if !decodePlanBody(w, r, &body, true) {
		return
	}
	if msg := body.validate(s.useGridPlans()); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	ctx, cancel := planContext(r, riffSpawnTimeout)
	defer cancel()
	res, err := s.chartPlanIssueWithAccount(ctx, explicitOrg, slug, key, body)
	if err != nil {
		s.writePlanError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// chartPlanIssueWithAccount holds the issue's lock across the lookup and the
// spawn, so a double click yields one tab.
func (s *Server) chartPlanIssueWithAccount(ctx context.Context, explicitOrg, slug, key string, body planChartBody) (planChartResponse, error) {
	_, _, g, err := s.loadPlanAccount(ctx, explicitOrg, slug)
	if err != nil {
		return planChartResponse{}, err
	}
	issue, err := findPlanIssue(g, key)
	if err != nil {
		return planChartResponse{}, err
	}
	unlock := s.plans.locks.lock("chart:" + g.Project.SlugID + ":" + key)
	defer unlock()
	bound, unreadable, err := s.boundWorkspaces(ctx, g.Project)
	if err != nil {
		return planChartResponse{}, planErrorf(http.StatusInternalServerError, "%v", err)
	}
	tabs, unlisted, _ := s.planTabs(ctx, bound)
	if existing := tabs[key]; len(existing) > 0 {
		return s.focusPlanTab(ctx, existing[0].view)
	}
	// A workspace that cannot be read may already hold the tab.
	if blind := slices.Concat(unreadable, unlisted); len(blind) > 0 {
		slices.Sort(blind)
		return planChartResponse{}, planErrorf(http.StatusInternalServerError,
			"cannot read workspace %s, which may already hold a tab for %s, so none was opened; retry once its tmux server responds, or stop that server",
			`"`+strings.Join(blind, `", "`)+`"`, key)
	}
	target := body.targetWorkspace()
	if s.useGridPlans() && target != "" {
		if sv := s.getGridService(); sv != nil {
			if wsID, rerr := sv.Store().ResolveWorkspaceID(target); rerr == nil {
				if doc, derr := sv.Store().ReadWorkspace(wsID); derr == nil {
					if doc.Protected {
						return planChartResponse{}, planErrorf(http.StatusForbidden, "workspace %q is protected", doc.Slug)
					}
					target = doc.Slug
				}
			}
		}
	}
	server, err := chartWorkspace(bound, target)
	if err != nil {
		return planChartResponse{}, err
	}
	return s.spawnPlanTab(ctx, server, g, issue, body)
}

func (s *Server) focusPlanTab(ctx context.Context, tab planTabView) (planChartResponse, error) {
	if tab.TabID != "" || s.useGridPlans() {
		ws := cmp.Or(tab.Workspace, tab.Server)
		tabID := cmp.Or(tab.TabID, tab.WindowID)
		u := tab.URL
		if u == "" && ws != "" && tabID != "" {
			u = "/workspace/" + ws + "/" + tabID
			if tab.SurfaceID != "" {
				u += "#" + tab.SurfaceID
			}
		}
		return planChartResponse{
			Server:    ws,
			Session:   cmp.Or(tab.Session, ws),
			WindowID:  tabID,
			Workspace: ws,
			TabID:     tabID,
			SurfaceID: tab.SurfaceID,
			URL:       u,
			Created:   false,
		}, nil
	}
	session, err := s.tmux.ResolveWindowSession(ctx, tab.Server, tab.WindowID)
	if err == nil {
		err = s.tmux.SelectWindowInSession(session, tab.WindowID, tab.Server)
	}
	if err != nil {
		return planChartResponse{}, planErrorf(http.StatusInternalServerError, "focus the issue's tab: %v", err)
	}
	return planChartResponse{Server: tab.Server, Session: session, WindowID: tab.WindowID}, nil
}

// chartWorkspace picks where to spawn among the bound workspaces.
func chartWorkspace(bound []string, named string) (string, error) {
	switch {
	case named != "":
		for _, server := range bound {
			if server == named {
				return named, nil
			}
		}
		return "", planErrorf(http.StatusConflict, "workspace %q is not bound to this plan", named)
	case len(bound) == 1:
		return bound[0], nil
	case len(bound) == 0:
		return "", planErrorf(http.StatusConflict, "no workspace is bound to this plan")
	default:
		return "", planErrorf(http.StatusBadRequest, "server is required: several workspaces are bound to this plan")
	}
}

func (s *Server) chartSession(ctx context.Context, server, named string) (string, error) {
	if named != "" {
		return named, nil
	}
	sessions, err := s.tmux.ListSessions(ctx, server)
	if err != nil {
		return "", planErrorf(http.StatusInternalServerError, "list sessions: %v", err)
	}
	for _, session := range sessions {
		if tmux.SessionRole(session.Name) == tmux.SessionRoleUser {
			return session.Name, nil
		}
	}
	return "", planErrorf(http.StatusConflict, "workspace %q has no session to open a tab in", server)
}

func (s *Server) chartRepoRoot(ctx context.Context, server string, project linear.Project, issue linear.Issue) (string, error) {
	root, err := planmachine.ResolveRepoRoot(ctx, planmachine.RepoSources{
		ListRepos:    s.hopOps().List,
		OperatorRoot: s.planOperatorRoot,
	}, server, issue.Repo, project.Policy.DefaultRepo)
	if err != nil {
		return "", planErrorf(http.StatusConflict, "%v", err)
	}
	return root, nil
}

// spawnPlanTab opens the tab in the repo checkout (charting writes no code, so
// it gets no worktree). The engine links it to the issue as it creates it, so a
// tab outliving a spawn that returned no ids is found and focused by the next
// request. A failed spawn or link, or a tab that cannot be identified, is
// killed.
func (s *Server) spawnPlanTab(ctx context.Context, server string, g *linear.PlanGraph, issue linear.Issue, body planChartBody) (planChartResponse, error) {
	var none planChartResponse
	if s.useGridPlans() {
		return s.spawnGridPlanTab(ctx, server, g, issue, body)
	}
	if server == activeDaemonServerName() {
		return none, planErrorf(http.StatusForbidden, "%s", daemonCreateForbiddenMessage(server))
	}
	session, err := s.chartSession(ctx, server, body.Session)
	if err != nil {
		return none, err
	}
	repoRoot, err := s.chartRepoRoot(ctx, server, g.Project, issue)
	if err != nil {
		return none, err
	}
	if body.AgentPreset != "" {
		if status, msg := s.checkPresetMembership(ctx, body.AgentPreset, repoRoot); msg != "" {
			return none, planErrorf(status, "%s", msg)
		}
	}
	if s.riff == nil {
		return none, planErrorf(http.StatusInternalServerError, "Riff engine not configured")
	}
	res, err := s.riff.Spawn(ctx, riff.Options{
		Server:      server,
		Session:     session,
		RepoRoot:    repoRoot,
		Task:        planmachine.BuildChartPacket(g, issue),
		Where:       "checkout",
		AgentPreset: body.AgentPreset,
		PlanIssue:   issue.Identifier,
	})
	if err != nil {
		s.removeChartTab(server, res)
		return none, planErrorf(riffStatusForError(err), "%v", err)
	}
	// The window id lookup is best-effort in the engine, and a client needs the
	// id to open the tab.
	if res.WindowID == "" {
		res.WindowID, err = s.planPaneWindow(ctx, server, res.PaneID)
		if err != nil {
			s.removeChartTab(server, res)
			return none, planErrorf(http.StatusInternalServerError, "find the new tab: %v", err)
		}
	}
	s.NotifyPlansChanged(g.Project.SlugID)
	return planChartResponse{Server: res.Server, Session: res.Session, WindowID: res.WindowID, Created: true}, nil
}

func (s *Server) spawnGridPlanTab(ctx context.Context, workspace string, g *linear.PlanGraph, issue linear.Issue, body planChartBody) (planChartResponse, error) {
	var none planChartResponse
	sv := s.getGridService()
	if sv == nil {
		return none, planErrorf(http.StatusInternalServerError, "grid service unavailable")
	}
	wsID, err := sv.Store().ResolveWorkspaceID(workspace)
	if err != nil {
		if errors.Is(err, gridstore.ErrNotFound) {
			return none, planErrorf(http.StatusNotFound, "no workspace %q", workspace)
		}
		return none, planErrorf(http.StatusBadRequest, "invalid workspace %q: %v", workspace, err)
	}
	wsDoc, err := sv.Store().ReadWorkspace(wsID)
	if err != nil {
		return none, planErrorf(http.StatusInternalServerError, "read workspace %q: %v", workspace, err)
	}
	if wsDoc.Protected {
		return none, planErrorf(http.StatusForbidden, "workspace %q is protected", wsDoc.Slug)
	}
	repoRoot, err := s.chartRepoRoot(ctx, wsDoc.Slug, g.Project, issue)
	if err != nil {
		return none, err
	}
	if body.AgentPreset != "" {
		if status, msg := s.checkPresetMembership(ctx, body.AgentPreset, repoRoot); msg != "" {
			return none, planErrorf(status, "%s", msg)
		}
	}
	spawnFn := s.plans.spawnGrid
	if spawnFn == nil {
		spawnFn = riff.SpawnGrid
	}
	res, err := spawnFn(ctx, riff.GridOptions{
		Store:       sv.Store(),
		Mux:         sv.Mux(),
		Workspace:   wsDoc.Slug,
		RepoRoot:    repoRoot,
		Where:       "checkout",
		Task:        planmachine.BuildChartPacket(g, issue),
		TabTitle:    issue.Identifier,
		AgentPreset: body.AgentPreset,
		PlanIssue:   issue.Identifier,
	})
	if err != nil {
		return none, planErrorf(riffStatusForError(err), "%v", err)
	}
	var sfcID string
	if len(res.SurfaceIDs) > 0 {
		sfcID = res.SurfaceIDs[0]
	}
	s.NotifyPlansChanged(g.Project.SlugID)
	return planChartResponse{
		Server:    res.WorkspaceSlug,
		Session:   res.WorkspaceSlug,
		WindowID:  res.TabID,
		Workspace: res.WorkspaceSlug,
		TabID:     res.TabID,
		SurfaceID: sfcID,
		URL:       res.URL,
		Created:   true,
	}, nil
}

// removeChartTab kills the window a failed spawn opened. A result naming
// neither a window nor a pane has none: an empty target would hit the current
// window.
func (s *Server) removeChartTab(server string, res riff.Result) {
	target := res.WindowID
	if target == "" {
		target = res.PaneID
	}
	if target == "" {
		return
	}
	if err := s.tmux.KillWindow(target, server); err != nil {
		s.logger.Error("unlinked chart tab left behind", "server", server, "window", target, "err", err)
	}
}
