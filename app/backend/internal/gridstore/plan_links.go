package gridstore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hexokit/internal/hexomux"
	"hexokit/internal/validate"
)

const (
	planMutationCASRetries = 5
	defaultTailLines       = 20
	tailCaptureWait        = 1500 * time.Millisecond
)

// PlanIssueTab describes a Grid tab or surface linked to a Linear Plan Machine issue.
type PlanIssueTab struct {
	WorkspaceID   string `json:"workspace_id"`
	WorkspaceSlug string `json:"workspace_slug"`
	MuxID         string `json:"mux_id"`
	TabID         string `json:"tab_id"`
	TabTitle      string `json:"tab_title"`
	SurfaceID     string `json:"surface_id"`
	ResourceID    string `json:"resource_id,omitempty"`
	IssueKey      string `json:"issue_key"`
	Cwd           string `json:"cwd,omitempty"`
	TerminalID    uint64 `json:"terminal_id,omitempty"`
}

// WorkspacePane summarizes a Grid terminal surface for Plan Machine and Autopilot snapshots.
type WorkspacePane struct {
	SurfaceID  string
	TabID      string
	ResourceID string
	MuxID      string
	TerminalID uint64
	Cwd        string
	Command    string
	AgentState string
	StateAt    int64
	PID        int
	Dead       bool
}

// GetPlanProject reads the Linear project slug bound to wsIDOrSlug from state.db.
func (s *Store) GetPlanProject(wsIDOrSlug string) (string, error) {
	wsID, err := s.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return "", err
	}
	var slug string
	err = s.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		qerr := tx.QueryRowContext(ctx,
			`SELECT plan_project_slug FROM workspaces WHERE id = ?`,
			wsID,
		).Scan(&slug)
		if errors.Is(qerr, sql.ErrNoRows) {
			return ErrNotFound
		}
		return qerr
	})
	if err != nil {
		return "", err
	}
	return slug, nil
}

// SetPlanProject atomically binds wsIDOrSlug to projectSlug (either bare
// `<slug_id>` or qualified `<org_slug>:<slug_id>`) in state.db.
// Protected workspaces (e.g. _operator) are refused with ErrProtected.
func (s *Store) SetPlanProject(wsIDOrSlug, projectSlug string) error {
	trimmed := strings.TrimSpace(projectSlug)
	if msg := validate.ValidatePlanBindingRef(trimmed); msg != "" {
		return fmt.Errorf("%w: %s", ErrValidation, msg)
	}
	return s.mutateWorkspacePlanProject(wsIDOrSlug, trimmed, true)
}

// ClearPlanProject atomically removes any Plan Machine project binding from wsIDOrSlug.
func (s *Store) ClearPlanProject(wsIDOrSlug string) error {
	return s.mutateWorkspacePlanProject(wsIDOrSlug, "", false)
}

func (s *Store) mutateWorkspacePlanProject(wsIDOrSlug, projectSlug string, rejectProtected bool) error {
	wsID, err := s.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return err
	}
	for attempt := 0; attempt < planMutationCASRetries; attempt++ {
		cur, err := s.ReadWorkspace(wsID)
		if err != nil {
			return err
		}
		if rejectProtected && cur.Protected {
			return ErrProtected
		}
		if cur.PlanProject == projectSlug {
			return nil
		}
		_, _, _, merr := s.MutateWorkspace(wsID, cur.Rev, OpSpec{}, func(d *WorkspaceDoc) ([]byte, error) {
			if rejectProtected && d.Protected {
				return nil, ErrProtected
			}
			d.PlanProject = projectSlug
			return nil, nil
		})
		if merr == nil {
			return nil
		}
		var rc *RevConflictError
		if !errors.As(merr, &rc) {
			return merr
		}
	}
	return fmt.Errorf("gridstore: plan project update conflict on %s", wsID)
}

// ListPlanBindings returns workspace_slug -> plan_project_slug for all bound workspaces.
func (s *Store) ListPlanBindings() (map[string]string, error) {
	out := make(map[string]string)
	err := s.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			`SELECT slug, plan_project_slug FROM workspaces WHERE plan_project_slug != '' ORDER BY slug`,
		)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var wsSlug, projSlug string
			if err := rows.Scan(&wsSlug, &projSlug); err != nil {
				return err
			}
			out[wsSlug] = projSlug
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ListWorkspaceSlugs returns all workspace slugs in HostDoc.WorkspaceOrder order.
func (s *Store) ListWorkspaceSlugs() ([]string, error) {
	return s.listWorkspaceSlugs(false)
}

// ListUserWorkspaceSlugs returns non-protected workspace slugs in HostDoc.WorkspaceOrder order.
func (s *Store) ListUserWorkspaceSlugs() ([]string, error) {
	return s.listWorkspaceSlugs(true)
}

func (s *Store) listWorkspaceSlugs(excludeProtected bool) ([]string, error) {
	var slugs []string
	err := s.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		host, _, err := readHostStateTx(ctx, tx, s.DBPath())
		if err != nil {
			return err
		}
		slugs = make([]string, 0, len(host.WorkspaceOrder))
		for _, wsID := range host.WorkspaceOrder {
			summary, ok := host.Workspaces[wsID]
			if !ok {
				continue
			}
			if excludeProtected {
				doc, rerr := readWorkspaceTx(ctx, tx, s.DBPath(), wsID)
				if rerr == nil && doc.Protected {
					continue
				}
			}
			slugs = append(slugs, summary.Slug)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return slugs, nil
}

// GetOperatorRoot returns WorkspaceDoc.OperatorRoot, falling back to WorkspaceDoc.DefaultCwd.
func (s *Store) GetOperatorRoot(wsIDOrSlug string) (string, error) {
	wsID, err := s.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return "", err
	}
	doc, err := s.ReadWorkspace(wsID)
	if err != nil {
		return "", err
	}
	if root := strings.TrimSpace(doc.OperatorRoot); root != "" {
		return root, nil
	}
	return strings.TrimSpace(doc.DefaultCwd), nil
}

// ListPlanIssueTabs returns all tabs and surfaces linked to Plan Machine issues in wsIDOrSlug.
func (s *Store) ListPlanIssueTabs(wsIDOrSlug string) ([]PlanIssueTab, error) {
	wsID, err := s.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return nil, err
	}
	type linkRow struct {
		tabID     string
		surfaceID string
		issueKey  string
	}
	var (
		doc   WorkspaceDoc
		links []linkRow
	)
	err = s.withReadTx(func(ctx context.Context, tx *sql.Tx) error {
		var rerr error
		doc, rerr = readWorkspaceTx(ctx, tx, s.DBPath(), wsID)
		if rerr != nil {
			return rerr
		}
		rows, qerr := tx.QueryContext(ctx,
			`SELECT tab_id, surface_id, plan_issue_key
			 FROM plan_issue_links
			 WHERE workspace_id = ?
			 ORDER BY tab_id, surface_id DESC`,
			wsID,
		)
		if qerr != nil {
			return qerr
		}
		defer rows.Close()
		for rows.Next() {
			var r linkRow
			if serr := rows.Scan(&r.tabID, &r.surfaceID, &r.issueKey); serr != nil {
				return serr
			}
			links = append(links, r)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	if len(links) == 0 {
		return []PlanIssueTab{}, nil
	}

	// Order results deterministically following doc.TabOrder, preferring explicit
	// surface-level rows and deduplicating tab+surface+issue tuples.
	tabRank := make(map[string]int, len(doc.TabOrder))
	for idx, id := range doc.TabOrder {
		tabRank[id] = idx
	}
	sort.SliceStable(links, func(i, j int) bool {
		ri, okI := tabRank[links[i].tabID]
		rj, okJ := tabRank[links[j].tabID]
		if okI && okJ && ri != rj {
			return ri < rj
		}
		if links[i].tabID != links[j].tabID {
			return links[i].tabID < links[j].tabID
		}
		// Surface-specific rows sort before tab-level ('') rows so dedupe keeps them first.
		return links[i].surfaceID > links[j].surfaceID
	})

	type dedupeKey struct {
		tabID     string
		surfaceID string
		issueKey  string
	}
	seen := make(map[dedupeKey]bool, len(links))
	out := make([]PlanIssueTab, 0, len(links))
	for _, r := range links {
		tab, ok := doc.Tabs[r.tabID]
		if !ok {
			continue
		}
		sfcID := r.surfaceID
		if sfcID == "" {
			sfcID = primaryTabSurfaceID(doc, tab)
		}
		dk := dedupeKey{tabID: tab.ID, surfaceID: sfcID, issueKey: r.issueKey}
		if seen[dk] {
			continue
		}
		seen[dk] = true

		item := PlanIssueTab{
			WorkspaceID:   doc.ID,
			WorkspaceSlug: doc.Slug,
			MuxID:         doc.MuxID,
			TabID:         tab.ID,
			TabTitle:      tab.Title,
			SurfaceID:     sfcID,
			IssueKey:      r.issueKey,
			Cwd:           doc.DefaultCwd,
		}
		if sfc, sok := doc.Surfaces[sfcID]; sok {
			item.ResourceID = sfc.ResourceID
			if res, rok := doc.Resources[sfc.ResourceID]; rok && res.Kind == SurfaceTerminal && res.Terminal != nil {
				item.TerminalID = res.Terminal.TerminalID
				if res.Terminal.MuxID != "" {
					item.MuxID = res.Terminal.MuxID
				}
				if res.Terminal.Spawn != nil && res.Terminal.Spawn.Cwd != "" {
					item.Cwd = res.Terminal.Spawn.Cwd
				}
			}
		}
		out = append(out, item)
	}
	return out, nil
}

func primaryTabSurfaceID(doc WorkspaceDoc, tab Tab) string {
	dfs := DFSSurfaces(tab.Layout)
	for _, id := range dfs {
		if sfc, ok := doc.Surfaces[id]; ok && sfc.Kind == SurfaceTerminal {
			return id
		}
	}
	if len(dfs) > 0 {
		return dfs[0]
	}
	return ""
}

// SetTabPlanIssue validates issueKey and stamps it onto tabOrSurfaceID atomically in state.db.
func (s *Store) SetTabPlanIssue(wsIDOrSlug, tabOrSurfaceID, issueKey string) error {
	trimmedKey := strings.TrimSpace(issueKey)
	if msg := validate.ValidateIssueKey(trimmedKey); msg != "" {
		return fmt.Errorf("%w: %s", ErrValidation, msg)
	}
	return s.mutateTabOrSurfacePlanIssue(wsIDOrSlug, tabOrSurfaceID, trimmedKey, false)
}

// ClearTabPlanIssue clears the Plan Machine issue link from tabOrSurfaceID atomically in state.db.
func (s *Store) ClearTabPlanIssue(wsIDOrSlug, tabOrSurfaceID string) error {
	return s.mutateTabOrSurfacePlanIssue(wsIDOrSlug, tabOrSurfaceID, "", true)
}

func (s *Store) mutateTabOrSurfacePlanIssue(wsIDOrSlug, tabOrSurfaceID, issueKey string, clearing bool) error {
	isSurface := ValidateSurfaceID(tabOrSurfaceID) == nil
	isTab := ValidateTabID(tabOrSurfaceID) == nil
	if !isSurface && !isTab {
		return fmt.Errorf("%w: %q must be a tab_<ulid> or sfc_<ulid>", ErrInvalidID, tabOrSurfaceID)
	}
	wsID, err := s.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return err
	}

	for attempt := 0; attempt < planMutationCASRetries; attempt++ {
		cur, err := s.ReadWorkspace(wsID)
		if err != nil {
			return err
		}
		_, _, _, merr := s.MutateWorkspace(wsID, cur.Rev, OpSpec{}, func(d *WorkspaceDoc) ([]byte, error) {
			if isTab {
				tab, ok := d.Tabs[tabOrSurfaceID]
				if !ok {
					return nil, ErrNotFound
				}
				prev := tab.PlanIssue
				tab.PlanIssue = issueKey
				d.Tabs[tabOrSurfaceID] = tab
				if clearing && prev != "" {
					for _, sfcID := range DFSSurfaces(tab.Layout) {
						if sfc, sok := d.Surfaces[sfcID]; sok && sfc.PlanIssue == prev {
							sfc.PlanIssue = ""
							d.Surfaces[sfcID] = sfc
						}
					}
				}
				return nil, nil
			}
			sfc, ok := d.Surfaces[tabOrSurfaceID]
			if !ok {
				return nil, ErrNotFound
			}
			prev := sfc.PlanIssue
			sfc.PlanIssue = issueKey
			d.Surfaces[tabOrSurfaceID] = sfc
			if clearing && prev != "" {
				for _, tabID := range d.TabOrder {
					tab, tok := d.Tabs[tabID]
					if !tok || tab.PlanIssue != prev {
						continue
					}
					if FindSurfaceStack(tab.Layout, tabOrSurfaceID) != nil {
						tab.PlanIssue = ""
						d.Tabs[tabID] = tab
						break
					}
				}
			}
			return nil, nil
		})
		if merr == nil {
			return nil
		}
		var rc *RevConflictError
		if !errors.As(merr, &rc) {
			return merr
		}
	}
	return fmt.Errorf("gridstore: plan issue update conflict on %s/%s", wsID, tabOrSurfaceID)
}

// SnapshotWorkspacePanes snapshots every terminal surface in wsIDOrSlug using
// ReconcileWorkspace (zero tmux calls). Keyed by surface ID (sfc_<ulid>).
func (sv *Service) SnapshotWorkspacePanes(ctx context.Context, wsIDOrSlug string) (map[string]WorkspacePane, error) {
	if sv == nil || sv.store == nil {
		return nil, errors.New("gridstore: service not configured")
	}
	rec, err := sv.ReconcileWorkspace(ctx, wsIDOrSlug)
	if err != nil {
		return nil, err
	}
	if rec.StoreState != StoreOK || rec.Workspace == nil {
		if rec.Error != "" {
			return nil, &CorruptError{Path: rec.Path, Err: errors.New(rec.Error)}
		}
		return nil, ErrNotFound
	}
	doc := *rec.Workspace
	out := make(map[string]WorkspacePane, len(doc.Surfaces))
	for _, tabID := range doc.TabOrder {
		tab, ok := doc.Tabs[tabID]
		if !ok {
			continue
		}
		for _, sfcID := range DFSSurfaces(tab.Layout) {
			rs, ok := rec.Surfaces[sfcID]
			if !ok || rs.Kind != SurfaceTerminal || rs.Terminal == nil {
				continue
			}
			rt := rs.Terminal
			cwd := rt.Cwd
			if cwd == "" {
				cwd = doc.DefaultCwd
			}
			cmd := ""
			if rt.ForegroundComm != nil && *rt.ForegroundComm != "" {
				cmd = *rt.ForegroundComm
			} else if len(rt.Argv) > 0 {
				cmd = filepath.Base(rt.Argv[0])
			}
			agentState := ""
			var stateAt int64
			var pid int
			if rt.Agent != nil {
				agentState = rt.Agent.State
				stateAt = rt.Agent.StateAt
				pid = rt.Agent.PID
			}
			if pid == 0 && rt.ShellPID != nil {
				pid = int(*rt.ShellPID)
			}
			out[sfcID] = WorkspacePane{
				SurfaceID:  sfcID,
				TabID:      tabID,
				ResourceID: rs.ResourceID,
				MuxID:      rt.MuxID,
				TerminalID: rt.TerminalID,
				Cwd:        cwd,
				Command:    cmd,
				AgentState: agentState,
				StateAt:    stateAt,
				PID:        pid,
				Dead:       rt.State != TerminalLive,
			}
		}
	}
	return out, nil
}

// SnapshotHostPaneCwds returns live terminal CWDs across every Grid workspace on
// the host (zero tmux calls).
func (sv *Service) SnapshotHostPaneCwds(ctx context.Context) ([]string, error) {
	if sv == nil || sv.store == nil {
		return nil, errors.New("gridstore: service not configured")
	}
	wsIDs, err := sv.store.ListWorkspaceIDs()
	if err != nil {
		return nil, err
	}
	var cwds []string
	for _, wsID := range wsIDs {
		panes, err := sv.SnapshotWorkspacePanes(ctx, wsID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				continue
			}
			return nil, fmt.Errorf("panes of Grid workspace %s: %w", wsID, err)
		}
		for _, p := range panes {
			if !p.Dead && p.Cwd != "" {
				cwds = append(cwds, p.Cwd)
			}
		}
	}
	return cwds, nil
}

// CaptureTerminalTail captures up to lines trailing plain-text lines from a
// hexomuxd terminal via initial screen snapshot + scrollback. Degrades
// gracefully (returns "", nil) when hexomuxd is offline or the terminal is gone.
func (sv *Service) CaptureTerminalTail(ctx context.Context, muxID string, terminalID uint64, lines int) (string, error) {
	if err := hexomux.ValidateMuxID(muxID); err != nil {
		return "", err
	}
	if terminalID == 0 {
		return "", fmt.Errorf("%w: terminal_id must be non-zero", ErrValidation)
	}
	if lines <= 0 {
		lines = defaultTailLines
	}
	if lines > int(hexomux.MaxScrollbackPageRows) {
		lines = int(hexomux.MaxScrollbackPageRows)
	}
	if sv == nil || sv.mux == nil {
		return "", nil
	}
	sockPath, err := sv.mux.SocketPath(muxID)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(sockPath); err != nil {
		return "", nil
	}

	cctx, cancel := context.WithTimeout(ctx, reconcileRPCTimeout)
	defer cancel()

	snapCh := make(chan hexomux.GridSnapshotMsg, 1)
	client, err := hexomux.Dial(cctx, sockPath, hexomux.DialOptions{
		Capabilities: hexomux.CapAllV1,
		ClientName:   "hexokit-plan-tail",
		OnGridSnapshot: func(msg hexomux.GridSnapshotMsg, _ []byte) {
			if msg.Ref.TerminalID != terminalID {
				return
			}
			select {
			case snapCh <- msg:
			default:
			}
		},
	})
	if err != nil {
		return "", nil
	}
	defer client.Close()

	terms, err := client.ListTerminals(cctx)
	if err != nil {
		return "", nil
	}
	var targetRef *hexomux.TerminalRef
	for i := range terms {
		if terms[i].Ref.TerminalID == terminalID {
			ref := terms[i].Ref
			targetRef = &ref
			break
		}
	}
	if targetRef == nil {
		return "", nil
	}

	var screenRows []hexomux.GridRow
	if _, serr := client.Subscribe(cctx, hexomux.SubscribeMsg{
		TerminalID:  targetRef.TerminalID,
		Incarnation: &targetRef.Incarnation,
		Priority:    hexomux.PriorityLow,
		Flags:       hexomux.SubscribeReadOnly | hexomux.SubscribeRequestInitialSnapshot,
	}); serr == nil {
		waitTimer := time.NewTimer(tailCaptureWait)
		select {
		case snap := <-snapCh:
			screenRows = snap.RowsData
		case <-cctx.Done():
		case <-waitTimer.C:
		}
		waitTimer.Stop()
		_ = client.Unsubscribe(cctx, targetRef.TerminalID)
	}

	var scrollRows []hexomux.GridRow
	if sb, _, berr := client.GetScrollback(cctx, *targetRef, hexomux.ScrollbackAnchor{
		Kind:   hexomux.ScrollbackAnchorOffsetFromBottom,
		Offset: 0,
	}, uint16(lines)); berr == nil {
		scrollRows = sb.Rows
	}

	allRows := make([]hexomux.GridRow, 0, len(scrollRows)+len(screenRows))
	allRows = append(allRows, scrollRows...)
	allRows = append(allRows, screenRows...)
	return formatGridTailLines(allRows, lines), nil
}

func formatGridTailLines(rows []hexomux.GridRow, maxLines int) string {
	if len(rows) == 0 || maxLines <= 0 {
		return ""
	}
	out := make([]string, 0, len(rows))
	var cur strings.Builder
	for _, row := range rows {
		line := gridRowPlainText(row)
		if (row.Flags & hexomux.RowFlagWrapped) != 0 {
			cur.WriteString(line)
			continue
		}
		if cur.Len() > 0 {
			cur.WriteString(line)
			out = append(out, strings.TrimRight(cur.String(), " \t"))
			cur.Reset()
		} else {
			out = append(out, strings.TrimRight(line, " \t"))
		}
	}
	if cur.Len() > 0 {
		out = append(out, strings.TrimRight(cur.String(), " \t"))
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	if len(out) > maxLines {
		out = out[len(out)-maxLines:]
	}
	return strings.Join(out, "\n")
}

func gridRowPlainText(row hexomux.GridRow) string {
	var sb strings.Builder
	for _, cell := range row.Cells {
		//exhaustive:enforce
		switch cell.Content.Kind {
		case hexomux.CellContentEmpty:
			sb.WriteByte(' ')
		case hexomux.CellContentASCII, hexomux.CellContentRune:
			sb.WriteRune(cell.Content.Char)
		case hexomux.CellContentGrapheme:
			sb.WriteString(cell.Content.Grapheme)
		}
	}
	return sb.String()
}
