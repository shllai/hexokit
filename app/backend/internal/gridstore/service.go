package gridstore

import (
	"context"
	"encoding/json"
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

func expandSpawnCwd(raw string) string {
	if raw == "~" || strings.HasPrefix(raw, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if raw == "~" {
				return home
			}
			return filepath.Join(home, raw[2:])
		}
	}
	return raw
}

const (
	defaultTermCols uint16 = 120
	defaultTermRows uint16 = 36
	serviceTimeout         = 8 * time.Second
)

// Service orchestrates durable Store mutations, lazy hexomuxd
// spawning/control, and live reconciliation.
type Service struct {
	store         *Store
	mux           *MuxManager
	agentStateDir string
	viewers       ViewerLookup
	probes        ServiceProbes
}

// ServiceOptions configures optional collaborators on Service.
type ServiceOptions struct {
	AgentStateDir string
	Viewers       ViewerLookup
	Probes        ServiceProbes
}

// NewService constructs a Grid lifecycle Service.
func NewService(store *Store, mux *MuxManager, opts ServiceOptions) *Service {
	return &Service{
		store:         store,
		mux:           mux,
		agentStateDir: opts.AgentStateDir,
		viewers:       opts.Viewers,
		probes:        opts.Probes,
	}
}

// Store returns the underlying Store.
func (sv *Service) Store() *Store { return sv.store }

// Mux returns the underlying MuxManager.
func (sv *Service) Mux() *MuxManager { return sv.mux }

// Close checkpoints and closes the underlying Store.
func (sv *Service) Close() error {
	if sv == nil || sv.store == nil {
		return nil
	}
	return sv.store.Close()
}

// CreateWorkspaceReq creates a new workspace (empty by default, zero hexomuxd spawned).
type CreateWorkspaceReq struct {
	ExpectedRev  int64               `json:"expected_rev"`
	OpID         string              `json:"op_id,omitempty"`
	Slug         string              `json:"slug"`
	Name         string              `json:"name"`
	DefaultCwd   string              `json:"default_cwd,omitempty"`
	AgentPreset  string              `json:"agent_preset,omitempty"`
	OperatorRoot string              `json:"operator_root,omitempty"`
	PlanProject  string              `json:"plan_project,omitempty"`
	Ephemeral    bool                `json:"ephemeral,omitempty"`
	Protected    bool                `json:"protected,omitempty"`
	TagStyles    map[string]TagStyle `json:"tag_styles,omitempty"`
}

// CreateWorkspace creates an empty workspace on disk with zero hexomuxd daemons started.
func (sv *Service) CreateWorkspace(_ context.Context, req CreateWorkspaceReq) (HostDoc, WorkspaceDoc, bool, error) {
	digest, err := DigestPayload(req)
	if err != nil {
		return HostDoc{}, WorkspaceDoc{}, false, err
	}
	wsID := NewWorkspaceID()
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = req.Slug
	}
	doc := WorkspaceDoc{
		SchemaVersion: SchemaVersion1,
		Rev:           1,
		ID:            wsID,
		Slug:          req.Slug,
		Name:          name,
		MuxID:         wsID,
		DefaultCwd:    req.DefaultCwd,
		AgentPreset:   req.AgentPreset,
		OperatorRoot:  req.OperatorRoot,
		PlanProject:   req.PlanProject,
		Ephemeral:     req.Ephemeral,
		Protected:     req.Protected,
		TagStyles:     req.TagStyles,
		TabOrder:      []string{},
		Tabs:          map[string]Tab{},
		Surfaces:      map[string]Surface{},
		Resources:     map[string]Resource{},
	}
	return sv.store.CreateWorkspace(doc, req.ExpectedRev, OpSpec{OpID: req.OpID, Digest: digest})
}

// ReorderWorkspacesReq reorders HostDoc.WorkspaceOrder.
type ReorderWorkspacesReq struct {
	ExpectedRev    int64    `json:"expected_rev"`
	OpID           string   `json:"op_id,omitempty"`
	WorkspaceOrder []string `json:"workspace_order"`
}

// ReorderWorkspaces updates HostDoc.WorkspaceOrder atomically.
func (sv *Service) ReorderWorkspaces(_ context.Context, req ReorderWorkspacesReq) (HostDoc, bool, error) {
	digest, err := DigestPayload(req)
	if err != nil {
		return HostDoc{}, false, err
	}
	host, _, replay, err := sv.store.MutateHost(req.ExpectedRev, OpSpec{OpID: req.OpID, Digest: digest}, func(h *HostDoc) ([]byte, error) {
		h.WorkspaceOrder = append([]string(nil), req.WorkspaceOrder...)
		return nil, nil
	})
	return host, replay, err
}

// UpdateWorkspaceReq performs a partial-merge update on workspace metadata.
// Present non-nil fields overwrite; nil fields are preserved.
type UpdateWorkspaceReq struct {
	ExpectedRev  int64                `json:"expected_rev"`
	OpID         string               `json:"op_id,omitempty"`
	Slug         *string              `json:"slug,omitempty"`
	Name         *string              `json:"name,omitempty"`
	DefaultCwd   *string              `json:"default_cwd,omitempty"`
	AgentPreset  *string              `json:"agent_preset,omitempty"`
	OperatorRoot *string              `json:"operator_root,omitempty"`
	PlanProject  *string              `json:"plan_project,omitempty"`
	Ephemeral    *bool                `json:"ephemeral,omitempty"`
	Protected    *bool                `json:"protected,omitempty"`
	TagStyles    *map[string]TagStyle `json:"tag_styles,omitempty"`
}

// UpdateWorkspace updates workspace metadata atomically (coordinating host.json
// slug uniqueness before mutating <ws_id>.json).
func (sv *Service) UpdateWorkspace(_ context.Context, wsIDOrSlug string, req UpdateWorkspaceReq) (WorkspaceDoc, bool, error) {
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	digest, err := DigestPayload(req)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	doc, _, replay, err := sv.store.MutateWorkspaceWithHost(wsID, req.ExpectedRev, OpSpec{OpID: req.OpID, Digest: digest}, func(d *WorkspaceDoc) ([]byte, error) {
		if req.Slug != nil {
			d.Slug = *req.Slug
		}
		if req.Name != nil {
			d.Name = *req.Name
		}
		if req.DefaultCwd != nil {
			d.DefaultCwd = *req.DefaultCwd
		}
		if req.AgentPreset != nil {
			d.AgentPreset = *req.AgentPreset
		}
		if req.OperatorRoot != nil {
			d.OperatorRoot = *req.OperatorRoot
		}
		if req.PlanProject != nil {
			d.PlanProject = *req.PlanProject
		}
		if req.Ephemeral != nil {
			d.Ephemeral = *req.Ephemeral
		}
		if req.Protected != nil {
			d.Protected = *req.Protected
		}
		if req.TagStyles != nil {
			d.TagStyles = *req.TagStyles
		}
		return nil, nil
	})
	return doc, replay, err
}

// DeleteWorkspaceReq deletes a workspace from the host.
type DeleteWorkspaceReq struct {
	ExpectedRev int64  `json:"expected_rev"`
	OpID        string `json:"op_id,omitempty"`
	Force       bool   `json:"force,omitempty"`
}

// DeleteWorkspace deletes the workspace, best-effort closes any live terminals,
// and stops the workspace's hexomuxd daemon when no remaining workspace references it.
func (sv *Service) DeleteWorkspace(ctx context.Context, wsIDOrSlug string, req DeleteWorkspaceReq) (HostDoc, bool, error) {
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return HostDoc{}, false, err
	}
	digest, err := DigestPayload(req)
	if err != nil {
		return HostDoc{}, false, err
	}

	// Capture workspace mux_id and terminal resources prior to delete so we can
	// close PTYs and terminate any unreferenced hexomuxd daemons if delete succeeds.
	var candidateMuxIDs []string
	seenMuxID := map[string]struct{}{}
	addMuxCandidate := func(id string) {
		if id == "" {
			return
		}
		if _, ok := seenMuxID[id]; ok {
			return
		}
		seenMuxID[id] = struct{}{}
		candidateMuxIDs = append(candidateMuxIDs, id)
	}
	var terms []TerminalResource
	if doc, rerr := sv.store.ReadWorkspace(wsID); rerr == nil {
		addMuxCandidate(doc.MuxID)
		for _, res := range doc.Resources {
			if res.Kind == SurfaceTerminal && res.Terminal != nil {
				terms = append(terms, *res.Terminal)
				addMuxCandidate(res.Terminal.MuxID)
			}
		}
	}

	host, replay, err := sv.store.DeleteWorkspace(wsID, req.ExpectedRev, req.Force, OpSpec{OpID: req.OpID, Digest: digest})
	if err != nil {
		return HostDoc{}, false, err
	}
	if !replay && sv.mux != nil {
		for _, tr := range terms {
			sv.bestEffortCloseTerminal(ctx, tr)
		}
		for _, muxID := range candidateMuxIDs {
			if !sv.isMuxIDReferenced(muxID) {
				_ = sv.mux.Stop(muxID)
			}
		}
	}
	return host, replay, nil
}

func (sv *Service) isMuxIDReferenced(muxID string) bool {
	if muxID == "" || sv.store == nil {
		return false
	}
	ids, err := sv.store.ListWorkspaceIDs()
	if err != nil {
		return true
	}
	for _, id := range ids {
		doc, err := sv.store.ReadWorkspace(id)
		if err != nil {
			return true
		}
		if doc.MuxID == muxID {
			return true
		}
		for _, res := range doc.Resources {
			if res.Kind == SurfaceTerminal && res.Terminal != nil && res.Terminal.MuxID == muxID {
				return true
			}
		}
	}
	return false
}

// SurfaceSpec defines a surface + resource to create inside a tab.
type SurfaceSpec struct {
	Kind     SurfaceKind        `json:"kind"`
	Title    string             `json:"title,omitempty"`
	Terminal *TerminalSpawnSpec `json:"terminal,omitempty"`
	Webview  *WebviewResource   `json:"webview,omitempty"`
	VSCode   *VSCodeResource    `json:"vscode,omitempty"`
	GUI      *GuiResource       `json:"gui,omitempty"`
}

// CreateTabReq creates a tab (empty, non-terminal-only, or with an initial terminal).
type CreateTabReq struct {
	ExpectedRev       int64        `json:"expected_rev"`
	OpID              string       `json:"op_id,omitempty"`
	Title             string       `json:"title"`
	Tags              []string     `json:"tags,omitempty"`
	Color             string       `json:"color,omitempty"`
	Marker            string       `json:"marker,omitempty"`
	Flair             string       `json:"flair,omitempty"`
	Note              *TabNote     `json:"note,omitempty"`
	Role              string       `json:"role,omitempty"`
	Owner             string       `json:"owner,omitempty"`
	OriginGroup       string       `json:"origin_group,omitempty"`
	AgentPreset       string       `json:"agent_preset,omitempty"`
	PlanIssue         string       `json:"plan_issue,omitempty"`
	OperatorRun       string       `json:"operator_run,omitempty"`
	OperatorWorkspace string       `json:"operator_workspace,omitempty"`
	LegacyWindowID    string       `json:"legacy_window_id,omitempty"`
	Index             int          `json:"index,omitempty"` // -1 appends; 0 appends unless InsertAtStart set
	InsertAtStart     bool         `json:"insert_at_start,omitempty"`
	Surface           *SurfaceSpec `json:"surface,omitempty"`
}

// CreateTab creates a new tab in wsIDOrSlug. When req.Surface is nil or non-terminal,
// zero hexomuxd processes are started.
func (sv *Service) CreateTab(ctx context.Context, wsIDOrSlug string, req CreateTabReq) (WorkspaceDoc, Tab, bool, error) {
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, Tab{}, false, err
	}
	digest, err := DigestPayload(req)
	if err != nil {
		return WorkspaceDoc{}, Tab{}, false, err
	}
	op := OpSpec{OpID: req.OpID, Digest: digest}

	if replayedDoc, replayedTab, ok, rerr := sv.checkCreateTabReplay(wsID, op); rerr != nil {
		return WorkspaceDoc{}, Tab{}, false, rerr
	} else if ok {
		return replayedDoc, replayedTab, true, nil
	}

	wsSnap, err := sv.store.ReadWorkspace(wsID)
	if err != nil {
		return WorkspaceDoc{}, Tab{}, false, err
	}

	tabID := NewTabID()
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "Tab"
	}
	tab := Tab{
		ID:                tabID,
		Title:             title,
		Tags:              append([]string(nil), req.Tags...),
		Color:             req.Color,
		Marker:            req.Marker,
		Flair:             req.Flair,
		Note:              req.Note,
		Role:              req.Role,
		Owner:             req.Owner,
		OriginGroup:       req.OriginGroup,
		AgentPreset:       req.AgentPreset,
		PlanIssue:         req.PlanIssue,
		OperatorRun:       req.OperatorRun,
		OperatorWorkspace: req.OperatorWorkspace,
		LegacyWindowID:    req.LegacyWindowID,
	}

	var sfc *Surface
	var res *Resource
	var spawnedTerm *TerminalResource
	if req.Surface != nil {
		createdSfc, createdRes, err := sv.prepareSurfaceResource(ctx, wsSnap, *req.Surface)
		if err != nil {
			return WorkspaceDoc{}, Tab{}, false, err
		}
		sfc = &createdSfc
		res = &createdRes
		if res.Kind == SurfaceTerminal && res.Terminal != nil {
			spawnedTerm = res.Terminal
		}
		if err := InsertIntoStack(&tab, "", sfc.ID, -1); err != nil {
			if spawnedTerm != nil {
				sv.bestEffortCloseTerminal(ctx, *spawnedTerm)
			}
			return WorkspaceDoc{}, Tab{}, false, err
		}
	}

	type createTabResult struct {
		Workspace WorkspaceDoc `json:"workspace"`
		Tab       Tab          `json:"tab"`
	}

	updated, resBytes, wasReplay, err := sv.store.MutateWorkspace(wsID, req.ExpectedRev, op, func(d *WorkspaceDoc) ([]byte, error) {
		if sfc != nil && res != nil {
			d.Resources[res.ID] = *res
			d.Surfaces[sfc.ID] = *sfc
		}
		d.Tabs[tab.ID] = tab
		if req.InsertAtStart {
			d.TabOrder = append([]string{tab.ID}, d.TabOrder...)
		} else if req.Index > 0 && req.Index < len(d.TabOrder) {
			next := make([]string, 0, len(d.TabOrder)+1)
			next = append(next, d.TabOrder[:req.Index]...)
			next = append(next, tab.ID)
			next = append(next, d.TabOrder[req.Index:]...)
			d.TabOrder = next
		} else {
			d.TabOrder = append(d.TabOrder, tab.ID)
		}
		out := createTabResult{Workspace: *d, Tab: tab}
		out.Workspace.Rev = d.Rev + 1
		return json.Marshal(out)
	})
	if err != nil {
		if spawnedTerm != nil {
			sv.bestEffortCloseTerminal(ctx, *spawnedTerm)
		}
		return WorkspaceDoc{}, Tab{}, false, err
	}
	if wasReplay {
		if spawnedTerm != nil {
			sv.bestEffortCloseTerminal(ctx, *spawnedTerm)
		}
		var decoded createTabResult
		if uerr := json.Unmarshal(resBytes, &decoded); uerr == nil && decoded.Tab.ID != "" {
			return decoded.Workspace, decoded.Tab, true, nil
		}
	}
	return updated, updated.Tabs[tabID], wasReplay, nil
}

func (sv *Service) checkCreateTabReplay(wsID string, op OpSpec) (WorkspaceDoc, Tab, bool, error) {
	resBytes, found, err := sv.store.CheckOpReplay(wsID, op)
	if err != nil || !found {
		return WorkspaceDoc{}, Tab{}, false, err
	}
	var decoded struct {
		Workspace WorkspaceDoc `json:"workspace"`
		Tab       Tab          `json:"tab"`
	}
	if uerr := json.Unmarshal(resBytes, &decoded); uerr == nil && decoded.Tab.ID != "" {
		return decoded.Workspace, decoded.Tab, true, nil
	}
	return WorkspaceDoc{}, Tab{}, false, nil
}

// ReorderTabsReq reorders WorkspaceDoc.TabOrder.
type ReorderTabsReq struct {
	ExpectedRev int64    `json:"expected_rev"`
	OpID        string   `json:"op_id,omitempty"`
	TabOrder    []string `json:"tab_order"`
}

// ReorderTabs atomically updates WorkspaceDoc.TabOrder.
func (sv *Service) ReorderTabs(_ context.Context, wsIDOrSlug string, req ReorderTabsReq) (WorkspaceDoc, bool, error) {
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	digest, err := DigestPayload(req)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	doc, _, replay, err := sv.store.MutateWorkspace(wsID, req.ExpectedRev, OpSpec{OpID: req.OpID, Digest: digest}, func(d *WorkspaceDoc) ([]byte, error) {
		d.TabOrder = append([]string(nil), req.TabOrder...)
		return nil, nil
	})
	return doc, replay, err
}

// UpdateTabReq partially updates tab metadata.
type UpdateTabReq struct {
	ExpectedRev *int64   `json:"expected_rev"`
	OpID        string   `json:"op_id,omitempty"`
	Title       *string  `json:"title,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	ClearTags   bool     `json:"clear_tags,omitempty"`
	Color       *string  `json:"color,omitempty"`
	Marker      *string  `json:"marker,omitempty"`
	Flair       *string  `json:"flair,omitempty"`
	Note        *TabNote `json:"note,omitempty"`
	ClearNote   bool     `json:"clear_note,omitempty"`
	Role        *string  `json:"role,omitempty"`
	Owner       *string  `json:"owner,omitempty"`
	OriginGroup *string  `json:"origin_group,omitempty"`
	AgentPreset *string  `json:"agent_preset,omitempty"`
	PlanIssue   *string  `json:"plan_issue,omitempty"`
}

// UpdateTab updates metadata on tabID atomically.
func (sv *Service) UpdateTab(_ context.Context, wsIDOrSlug, tabID string, req UpdateTabReq) (WorkspaceDoc, bool, error) {
	if req.ExpectedRev == nil {
		return WorkspaceDoc{}, false, fmt.Errorf("%w: expected_rev is required", ErrValidation)
	}
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	digest, err := DigestPayload(req)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	doc, _, replay, err := sv.store.MutateWorkspace(wsID, *req.ExpectedRev, OpSpec{OpID: req.OpID, Digest: digest}, func(d *WorkspaceDoc) ([]byte, error) {
		tab, ok := d.Tabs[tabID]
		if !ok {
			return nil, ErrNotFound
		}
		if req.Title != nil {
			tab.Title = *req.Title
		}
		if req.ClearTags {
			tab.Tags = nil
		} else if req.Tags != nil {
			tab.Tags = append([]string(nil), req.Tags...)
		}
		if req.Color != nil {
			tab.Color = *req.Color
		}
		if req.Marker != nil {
			tab.Marker = *req.Marker
		}
		if req.Flair != nil {
			tab.Flair = *req.Flair
		}
		if req.ClearNote {
			tab.Note = nil
		} else if req.Note != nil {
			n := *req.Note
			tab.Note = &n
		}
		if req.Role != nil {
			tab.Role = *req.Role
		}
		if req.Owner != nil {
			tab.Owner = *req.Owner
		}
		if req.OriginGroup != nil {
			tab.OriginGroup = *req.OriginGroup
		}
		if req.AgentPreset != nil {
			tab.AgentPreset = *req.AgentPreset
		}
		if req.PlanIssue != nil {
			tab.PlanIssue = *req.PlanIssue
		}
		d.Tabs[tabID] = tab
		return nil, nil
	})
	return doc, replay, err
}

// AddSurfaceReq inserts a new surface into an existing tab (stacked or split).
type AddSurfaceReq struct {
	ExpectedRev   int64       `json:"expected_rev"`
	OpID          string      `json:"op_id,omitempty"`
	TabID         string      `json:"tab_id"`
	TargetStackID string      `json:"target_stack_id,omitempty"`
	Index         *int        `json:"index,omitempty"` // nil appends; non-nil inserts at index (0 = front)
	SplitDir      string      `json:"split_dir,omitempty"` // "" -> stack; "h"|"v" -> split
	SplitAfter    bool        `json:"split_after,omitempty"`
	SplitRatio    float64     `json:"split_ratio,omitempty"`
	Surface       SurfaceSpec `json:"surface"`
}

// AddSurface adds a typed surface to tab_id, lazily starting hexomuxd only for terminal surfaces.
func (sv *Service) AddSurface(ctx context.Context, wsIDOrSlug string, req AddSurfaceReq) (WorkspaceDoc, Surface, bool, error) {
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, Surface{}, false, err
	}
	if err := ValidateTabID(req.TabID); err != nil {
		return WorkspaceDoc{}, Surface{}, false, err
	}
	digest, err := DigestPayload(req)
	if err != nil {
		return WorkspaceDoc{}, Surface{}, false, err
	}
	op := OpSpec{OpID: req.OpID, Digest: digest}

	if resBytes, found, rerr := sv.store.CheckOpReplay(wsID, op); rerr != nil {
		return WorkspaceDoc{}, Surface{}, false, rerr
	} else if found {
		var decoded struct {
			Workspace WorkspaceDoc `json:"workspace"`
			Surface   Surface      `json:"surface"`
		}
		if uerr := json.Unmarshal(resBytes, &decoded); uerr == nil && decoded.Surface.ID != "" {
			return decoded.Workspace, decoded.Surface, true, nil
		}
	}

	wsSnap, err := sv.store.ReadWorkspace(wsID)
	if err != nil {
		return WorkspaceDoc{}, Surface{}, false, err
	}
	if _, ok := wsSnap.Tabs[req.TabID]; !ok {
		return WorkspaceDoc{}, Surface{}, false, ErrNotFound
	}
	var splitDir SplitDir
	if req.SplitDir != "" {
		splitDir, err = ParseSplitDir(req.SplitDir)
		if err != nil {
			return WorkspaceDoc{}, Surface{}, false, err
		}
	}

	sfc, res, err := sv.prepareSurfaceResource(ctx, wsSnap, req.Surface)
	if err != nil {
		return WorkspaceDoc{}, Surface{}, false, err
	}

	type addResult struct {
		Workspace WorkspaceDoc `json:"workspace"`
		Surface   Surface      `json:"surface"`
	}

	updated, resBytes, wasReplay, err := sv.store.MutateWorkspace(wsID, req.ExpectedRev, op, func(d *WorkspaceDoc) ([]byte, error) {
		tab, ok := d.Tabs[req.TabID]
		if !ok {
			return nil, ErrNotFound
		}
		d.Resources[res.ID] = res
		d.Surfaces[sfc.ID] = sfc
		if req.SplitDir != "" {
			if _, serr := SplitStack(&tab, req.TargetStackID, splitDir, req.SplitAfter, req.SplitRatio, sfc.ID); serr != nil {
				return nil, serr
			}
		} else {
			idx := -1
			if req.Index != nil {
				idx = *req.Index
			}
			if ierr := InsertIntoStack(&tab, req.TargetStackID, sfc.ID, idx); ierr != nil {
				return nil, ierr
			}
		}
		d.Tabs[req.TabID] = tab
		out := addResult{Workspace: *d, Surface: sfc}
		out.Workspace.Rev = d.Rev + 1
		return json.Marshal(out)
	})
	if err != nil {
		if res.Kind == SurfaceTerminal && res.Terminal != nil {
			sv.bestEffortCloseTerminal(ctx, *res.Terminal)
		}
		return WorkspaceDoc{}, Surface{}, false, err
	}
	if wasReplay {
		if res.Kind == SurfaceTerminal && res.Terminal != nil {
			sv.bestEffortCloseTerminal(ctx, *res.Terminal)
		}
		var decoded addResult
		if uerr := json.Unmarshal(resBytes, &decoded); uerr == nil && decoded.Surface.ID != "" {
			return decoded.Workspace, decoded.Surface, true, nil
		}
	}
	return updated, sfc, wasReplay, nil
}

// MoveSurfaceReq moves a surface across stacks or tabs (or into a new split)
// atomically in one file write.
type MoveSurfaceReq struct {
	ExpectedRev   int64   `json:"expected_rev"`
	OpID          string  `json:"op_id,omitempty"`
	SurfaceID     string  `json:"surface_id"`
	TargetTabID   string  `json:"target_tab_id"`
	TargetStackID string  `json:"target_stack_id,omitempty"`
	Index         *int    `json:"index,omitempty"` // nil appends; non-nil inserts at index (0 = front)
	SplitDir      string  `json:"split_dir,omitempty"`
	SplitAfter    bool    `json:"split_after,omitempty"`
	SplitRatio    float64 `json:"split_ratio,omitempty"`
	SplitRoot     bool    `json:"split_root,omitempty"`
}

// MoveSurface executes an atomic intra-tab or cross-tab move (including
// split-on-move) with zero PTY restarts.
func (sv *Service) MoveSurface(_ context.Context, wsIDOrSlug string, req MoveSurfaceReq) (WorkspaceDoc, bool, error) {
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	digest, err := DigestPayload(req)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	idx := -1
	if req.Index != nil {
		idx = *req.Index
	}
	doc, _, replay, err := sv.store.MutateWorkspace(wsID, req.ExpectedRev, OpSpec{OpID: req.OpID, Digest: digest}, func(d *WorkspaceDoc) ([]byte, error) {
		return nil, MoveSurfaceWithOptions(d, MoveSurfaceOptions{
			SurfaceID:     req.SurfaceID,
			TargetTabID:   req.TargetTabID,
			TargetStackID: req.TargetStackID,
			Index:         idx,
			SplitDir:      req.SplitDir,
			SplitAfter:    req.SplitAfter,
			SplitRatio:    req.SplitRatio,
			SplitRoot:     req.SplitRoot,
		})
	})
	return doc, replay, err
}

// UpdateSurfaceReq partially updates surface title and/or backing webview/vscode
// target fields under CAS expected_rev and op_id idempotency.
type UpdateSurfaceReq struct {
	ExpectedRev         *int64  `json:"expected_rev"`
	OpID                string  `json:"op_id,omitempty"`
	Title               *string `json:"title,omitempty"`
	WebviewURL          *string `json:"webview_url,omitempty"`
	VSCodeFolder        *string `json:"vscode_folder,omitempty"`
	VSCodeWorkspaceFile *string `json:"vscode_workspace_file,omitempty"`
}

// UpdateSurface atomically updates surface metadata and/or backing target fields.
func (sv *Service) UpdateSurface(_ context.Context, wsIDOrSlug, surfaceID string, req UpdateSurfaceReq) (WorkspaceDoc, bool, error) {
	if req.ExpectedRev == nil {
		return WorkspaceDoc{}, false, fmt.Errorf("%w: expected_rev is required", ErrValidation)
	}
	if err := ValidateSurfaceID(surfaceID); err != nil {
		return WorkspaceDoc{}, false, err
	}
	if req.Title != nil && hasUnsafeControlOnly(*req.Title) {
		return WorkspaceDoc{}, false, fmt.Errorf("%w: invalid surface title", ErrValidation)
	}
	if req.WebviewURL != nil {
		trimmed := strings.TrimSpace(*req.WebviewURL)
		if trimmed == "" {
			return WorkspaceDoc{}, false, fmt.Errorf("%w: webview_url cannot be empty", ErrValidation)
		}
		if msg := validate.ValidateWebTabURL(trimmed); msg != "" {
			return WorkspaceDoc{}, false, fmt.Errorf("%w: %s", ErrValidation, msg)
		}
	}
	if req.VSCodeFolder != nil && strings.TrimSpace(*req.VSCodeFolder) != "" {
		if msg := validate.ValidatePath(*req.VSCodeFolder, "vscode_folder"); msg != "" {
			return WorkspaceDoc{}, false, fmt.Errorf("%w: %s", ErrValidation, msg)
		}
	}
	if req.VSCodeWorkspaceFile != nil && strings.TrimSpace(*req.VSCodeWorkspaceFile) != "" {
		if msg := validate.ValidatePath(*req.VSCodeWorkspaceFile, "vscode_workspace_file"); msg != "" {
			return WorkspaceDoc{}, false, fmt.Errorf("%w: %s", ErrValidation, msg)
		}
	}

	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	digest, err := DigestPayload(struct {
		SurfaceID string           `json:"surface_id"`
		Req       UpdateSurfaceReq `json:"req"`
	}{SurfaceID: surfaceID, Req: req})
	if err != nil {
		return WorkspaceDoc{}, false, err
	}

	doc, _, replay, err := sv.store.MutateWorkspace(wsID, *req.ExpectedRev, OpSpec{OpID: req.OpID, Digest: digest}, func(d *WorkspaceDoc) ([]byte, error) {
		sfc, ok := d.Surfaces[surfaceID]
		if !ok {
			return nil, ErrNotFound
		}
		res, rok := d.Resources[sfc.ResourceID]
		if !rok {
			return nil, ErrNotFound
		}
		if req.WebviewURL != nil && (sfc.Kind != SurfaceWebview || res.Webview == nil) {
			return nil, fmt.Errorf("%w: surface %s is not a webview", ErrValidation, surfaceID)
		}
		if (req.VSCodeFolder != nil || req.VSCodeWorkspaceFile != nil) && (sfc.Kind != SurfaceVSCode || res.VSCode == nil) {
			return nil, fmt.Errorf("%w: surface %s is not a vscode surface", ErrValidation, surfaceID)
		}
		if req.Title != nil {
			sfc.Title = strings.TrimSpace(*req.Title)
			d.Surfaces[surfaceID] = sfc
		}
		if req.WebviewURL != nil {
			res.Webview.URL = strings.TrimSpace(*req.WebviewURL)
			d.Resources[sfc.ResourceID] = res
		}
		if req.VSCodeFolder != nil {
			res.VSCode.Folder = strings.TrimSpace(*req.VSCodeFolder)
			d.Resources[sfc.ResourceID] = res
		}
		if req.VSCodeWorkspaceFile != nil {
			res.VSCode.WorkspaceFile = strings.TrimSpace(*req.VSCodeWorkspaceFile)
			d.Resources[sfc.ResourceID] = res
		}
		return nil, nil
	})
	return doc, replay, err
}

// CloseReq selects view-detach vs resource-terminate semantics.
type CloseReq struct {
	ExpectedRev int64  `json:"expected_rev"`
	OpID        string `json:"op_id,omitempty"`
	Mode        string `json:"mode,omitempty"` // "detach" | "terminate" (default "terminate")
}

func parseCloseModeOrDefault(raw string) (CloseMode, error) {
	if raw == "" {
		return CloseTerminate, nil
	}
	return ParseCloseMode(raw)
}

// CloseSurface detaches or terminates a single surface.
func (sv *Service) CloseSurface(ctx context.Context, wsIDOrSlug, surfaceID string, req CloseReq) (WorkspaceDoc, bool, error) {
	mode, err := parseCloseModeOrDefault(req.Mode)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	if err := ValidateSurfaceID(surfaceID); err != nil {
		return WorkspaceDoc{}, false, err
	}
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	digest, err := DigestPayload(struct {
		SurfaceID string   `json:"surface_id"`
		Req       CloseReq `json:"req"`
	}{SurfaceID: surfaceID, Req: req})
	if err != nil {
		return WorkspaceDoc{}, false, err
	}

	var termToClose *TerminalResource

	doc, _, _, replay, err := sv.store.MutateWorkspaceWithClosed(
		wsID,
		req.ExpectedRev,
		OpSpec{OpID: req.OpID, Digest: digest},
		"",
		func(d *WorkspaceDoc) ([]byte, *ClosedEntry, error) {
			termToClose = nil
			sfc, ok := d.Surfaces[surfaceID]
			if !ok {
				return nil, nil, ErrNotFound
			}
			res := d.Resources[sfc.ResourceID]

			for _, tabID := range d.TabOrder {
				tab := d.Tabs[tabID]
				removed, derr := DetachSurface(&tab, surfaceID)
				if derr != nil {
					return nil, nil, derr
				}
				if removed {
					d.Tabs[tabID] = tab
					break
				}
			}
			delete(d.Surfaces, surfaceID)

			var closedEntry *ClosedEntry
			//exhaustive:enforce
			switch mode {
			case CloseDetach:
				// Keep Resource in d.Resources and keep PTY running.
			case CloseTerminate:
				delete(d.Resources, sfc.ResourceID)
				if res.Kind == SurfaceTerminal && res.Terminal != nil {
					tr := *res.Terminal
					termToClose = &tr
				}
				closedEntry = &ClosedEntry{
					Kind:      ClosedSurface,
					Surfaces:  []Surface{sfc},
					Resources: []Resource{res},
				}
			}
			return nil, closedEntry, nil
		},
	)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}

	if !replay && mode == CloseTerminate && termToClose != nil {
		sv.bestEffortCloseTerminal(ctx, *termToClose)
	}
	return doc, replay, nil
}

// CloseTab detaches or terminates an entire tab and all its surfaces.
func (sv *Service) CloseTab(ctx context.Context, wsIDOrSlug, tabID string, req CloseReq) (WorkspaceDoc, bool, error) {
	mode, err := parseCloseModeOrDefault(req.Mode)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	if err := ValidateTabID(tabID); err != nil {
		return WorkspaceDoc{}, false, err
	}
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	digest, err := DigestPayload(struct {
		TabID string   `json:"tab_id"`
		Req   CloseReq `json:"req"`
	}{TabID: tabID, Req: req})
	if err != nil {
		return WorkspaceDoc{}, false, err
	}

	var termsToClose []TerminalResource

	doc, _, _, replay, err := sv.store.MutateWorkspaceWithClosed(
		wsID,
		req.ExpectedRev,
		OpSpec{OpID: req.OpID, Digest: digest},
		"",
		func(d *WorkspaceDoc) ([]byte, *ClosedEntry, error) {
			tab, ok := d.Tabs[tabID]
			if !ok {
				return nil, nil, ErrNotFound
			}
			var closedSurfaces []Surface
			var closedResources []Resource
			termsToClose = nil

			for _, sfcID := range DFSSurfaces(tab.Layout) {
				sfc, ok := d.Surfaces[sfcID]
				if !ok {
					continue
				}
				closedSurfaces = append(closedSurfaces, sfc)
				if res, rok := d.Resources[sfc.ResourceID]; rok {
					closedResources = append(closedResources, res)
					//exhaustive:enforce
					switch mode {
					case CloseDetach:
						// Keep Resource unattached and PTY alive.
					case CloseTerminate:
						delete(d.Resources, sfc.ResourceID)
						if res.Kind == SurfaceTerminal && res.Terminal != nil {
							termsToClose = append(termsToClose, *res.Terminal)
						}
					}
				}
				delete(d.Surfaces, sfcID)
			}

			delete(d.Tabs, tabID)
			filtered := make([]string, 0, len(d.TabOrder))
			for _, id := range d.TabOrder {
				if id != tabID {
					filtered = append(filtered, id)
				}
			}
			d.TabOrder = filtered

			var closedEntry *ClosedEntry
			if mode == CloseTerminate {
				tabCopy := tab
				closedEntry = &ClosedEntry{
					Kind:      ClosedTab,
					TabID:     tabID,
					Tab:       &tabCopy,
					Surfaces:  closedSurfaces,
					Resources: closedResources,
				}
			}
			return nil, closedEntry, nil
		},
	)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}

	if !replay && mode == CloseTerminate {
		for _, tr := range termsToClose {
			sv.bestEffortCloseTerminal(ctx, tr)
		}
	}
	return doc, replay, nil
}

// UpdateLayoutReq mutates focus, active surface, stack ordering, or split weights.
type UpdateLayoutReq struct {
	ExpectedRev int64        `json:"expected_rev"`
	OpID        string       `json:"op_id,omitempty"`
	TabID       string       `json:"tab_id"`
	Action      LayoutAction `json:"action"`
	StackID     string       `json:"stack_id,omitempty"`
	SurfaceID   string       `json:"surface_id,omitempty"`
	SurfaceIDs  []string     `json:"surface_ids,omitempty"`
	Path        []int        `json:"path,omitempty"`
	Weights     []float64    `json:"weights,omitempty"`
}

// UpdateLayout executes a layout mutation on tab_id atomically.
func (sv *Service) UpdateLayout(_ context.Context, wsIDOrSlug string, req UpdateLayoutReq) (WorkspaceDoc, bool, error) {
	action, err := ParseLayoutAction(string(req.Action))
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	digest, err := DigestPayload(req)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	doc, _, replay, err := sv.store.MutateWorkspace(wsID, req.ExpectedRev, OpSpec{OpID: req.OpID, Digest: digest}, func(d *WorkspaceDoc) ([]byte, error) {
		tab, ok := d.Tabs[req.TabID]
		if !ok {
			return nil, ErrNotFound
		}
		//exhaustive:enforce
		switch action {
		case LayoutActionFocusStack:
			if err := FocusStack(&tab, req.StackID); err != nil {
				return nil, err
			}
		case LayoutActionSelectSurface:
			if err := SelectSurface(&tab, req.SurfaceID); err != nil {
				return nil, err
			}
		case LayoutActionReorderStack:
			if err := ReorderStackSurfaces(&tab, req.StackID, req.SurfaceIDs); err != nil {
				return nil, err
			}
		case LayoutActionSetSplitWeights:
			if err := SetSplitWeights(&tab, req.Path, req.Weights); err != nil {
				return nil, err
			}
		}
		d.Tabs[req.TabID] = tab
		return nil, nil
	})
	return doc, replay, err
}

// RespawnResourceReq respawns a restorable/exited terminal or recreates a missing one.
type RespawnResourceReq struct {
	ExpectedRev int64    `json:"expected_rev"`
	OpID        string   `json:"op_id,omitempty"`
	Cwd         string   `json:"cwd,omitempty"`
	Argv        []string `json:"argv,omitempty"`
}

// RespawnResource respawns a restorable/exited terminal (preserving terminal_id and
// incrementing incarnation) or recreates a missing terminal from saved spawn spec,
// committing the updated LastIncarnation / TerminalID atomically to WorkspaceDoc.
func (sv *Service) RespawnResource(ctx context.Context, wsIDOrSlug, resID string, req RespawnResourceReq) (WorkspaceDoc, ReconciledTerminal, bool, error) {
	if err := ValidateResourceID(resID); err != nil {
		return WorkspaceDoc{}, ReconciledTerminal{}, false, err
	}
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, ReconciledTerminal{}, false, err
	}
	digest, err := DigestPayload(struct {
		ResID string             `json:"res_id"`
		Req   RespawnResourceReq `json:"req"`
	}{ResID: resID, Req: req})
	if err != nil {
		return WorkspaceDoc{}, ReconciledTerminal{}, false, err
	}
	op := OpSpec{OpID: req.OpID, Digest: digest}

	if resBytes, found, rerr := sv.store.CheckOpReplay(wsID, op); rerr != nil {
		return WorkspaceDoc{}, ReconciledTerminal{}, false, rerr
	} else if found {
		var decoded struct {
			Workspace WorkspaceDoc       `json:"workspace"`
			Terminal  ReconciledTerminal `json:"terminal"`
		}
		if uerr := json.Unmarshal(resBytes, &decoded); uerr == nil && decoded.Terminal.TerminalID != 0 {
			return decoded.Workspace, decoded.Terminal, true, nil
		}
	}

	wsDoc, err := sv.store.ReadWorkspace(wsID)
	if err != nil {
		return WorkspaceDoc{}, ReconciledTerminal{}, false, err
	}
	res, ok := wsDoc.Resources[resID]
	if !ok {
		return WorkspaceDoc{}, ReconciledTerminal{}, false, ErrNotFound
	}
	if res.Kind != SurfaceTerminal || res.Terminal == nil {
		return WorkspaceDoc{}, ReconciledTerminal{}, false, fmt.Errorf("%w: resource %s is not a terminal", ErrValidation, resID)
	}
	tr := *res.Terminal

	if sv.mux == nil {
		return WorkspaceDoc{}, ReconciledTerminal{}, false, errors.New("gridstore: mux manager not configured")
	}
	tctx, cancel := context.WithTimeout(ctx, serviceTimeout)
	defer cancel()
	client, err := sv.mux.EnsureRunning(tctx, tr.MuxID, wsDoc.Ephemeral)
	if err != nil {
		return WorkspaceDoc{}, ReconciledTerminal{}, false, err
	}
	defer client.Close()

	list, err := client.ListTerminals(tctx)
	if err != nil {
		return WorkspaceDoc{}, ReconciledTerminal{}, false, err
	}

	var existing *hexomux.TerminalInfo
	for i := range list {
		if list[i].Ref.TerminalID == tr.TerminalID {
			existing = &list[i]
			break
		}
	}

	cwd := req.Cwd
	argv := req.Argv
	if tr.Spawn != nil {
		if cwd == "" {
			cwd = tr.Spawn.Cwd
		}
		if len(argv) == 0 {
			argv = tr.Spawn.Argv
		}
	}
	if cwd == "" {
		cwd = wsDoc.DefaultCwd
	}

	var info hexomux.TerminalInfo
	createdNew := false
	if existing != nil {
		var cwdPtr *string
		if cwd != "" {
			cwdPtr = &cwd
		}
		info, err = client.RespawnTerminal(tctx, hexomux.TerminalRespawnMsg{
			Ref:  existing.Ref,
			Argv: argv,
			Cwd:  cwdPtr,
		})
		if err != nil {
			return WorkspaceDoc{}, ReconciledTerminal{}, false, err
		}
	} else {
		cols := defaultTermCols
		rows := defaultTermRows
		var env []hexomux.EnvVar
		if tr.Spawn != nil {
			if tr.Spawn.Cols > 0 {
				cols = tr.Spawn.Cols
			}
			if tr.Spawn.Rows > 0 {
				rows = tr.Spawn.Rows
			}
			env = envMapToSlice(tr.Spawn.Env)
		}
		var cwdPtr *string
		if cwd != "" {
			expanded := expandSpawnCwd(cwd)
			cwdPtr = &expanded
		}
		info, err = client.CreateTerminal(tctx, hexomux.TerminalCreateMsg{
			Cols: cols,
			Rows: rows,
			Argv: argv,
			Cwd:  cwdPtr,
			Env:  env,
		})
		if err != nil {
			return WorkspaceDoc{}, ReconciledTerminal{}, false, err
		}
		createdNew = true
	}

	_ = client.SetLabels(tctx, hexomux.TerminalSetLabelsMsg{
		TerminalID: info.Ref.TerminalID,
		Set: map[string]string{
			"workspace": wsDoc.ID,
			"resource":  resID,
		},
	})

	rt := ReconciledTerminal{
		MuxID:       tr.MuxID,
		TerminalID:  info.Ref.TerminalID,
		Incarnation: info.Ref.Incarnation,
		State:       TerminalLive,
		Cols:        info.Cols,
		Rows:        info.Rows,
		Title:       info.Title,
		Cwd:         cwd,
		Argv:        append([]string(nil), argv...),
	}

	type respawnResult struct {
		Workspace WorkspaceDoc       `json:"workspace"`
		Terminal  ReconciledTerminal `json:"terminal"`
	}

	updated, resBytes, wasReplay, err := sv.store.MutateWorkspace(wsID, req.ExpectedRev, op, func(d *WorkspaceDoc) ([]byte, error) {
		r, ok := d.Resources[resID]
		if !ok || r.Terminal == nil {
			return nil, ErrNotFound
		}
		r.Terminal.TerminalID = info.Ref.TerminalID
		r.Terminal.LastIncarnation = info.Ref.Incarnation
		if r.Terminal.Spawn == nil {
			r.Terminal.Spawn = &TerminalSpawnSpec{}
		}
		if cwd != "" {
			r.Terminal.Spawn.Cwd = cwd
		}
		if len(argv) > 0 {
			r.Terminal.Spawn.Argv = append([]string(nil), argv...)
		}
		d.Resources[resID] = r
		out := respawnResult{Workspace: *d, Terminal: rt}
		out.Workspace.Rev = d.Rev + 1
		return json.Marshal(out)
	})
	if err != nil {
		if createdNew {
			_ = client.CloseTerminal(context.Background(), info.Ref, true)
		}
		return WorkspaceDoc{}, ReconciledTerminal{}, false, err
	}
	if wasReplay {
		if createdNew {
			_ = client.CloseTerminal(context.Background(), info.Ref, true)
		}
		var decoded respawnResult
		if uerr := json.Unmarshal(resBytes, &decoded); uerr == nil && decoded.Terminal.TerminalID != 0 {
			return decoded.Workspace, decoded.Terminal, true, nil
		}
	}
	return updated, rt, wasReplay, nil
}

// AttachResourceReq re-attaches a detached resource OR adopts an unattached hexomuxd terminal.
type AttachResourceReq struct {
	ExpectedRev   int64   `json:"expected_rev"`
	OpID          string  `json:"op_id,omitempty"`
	TabID         string  `json:"tab_id"`
	TargetStackID string  `json:"target_stack_id,omitempty"`
	Index         *int    `json:"index,omitempty"` // nil appends; non-nil inserts at index (0 = front)
	SplitDir      string  `json:"split_dir,omitempty"`
	SplitAfter    bool    `json:"split_after,omitempty"`
	SplitRatio    float64 `json:"split_ratio,omitempty"`
	Title         string  `json:"title,omitempty"`

	// For adopting an unattached hexomuxd terminal when resource_id == "adopt":
	MuxID       string `json:"mux_id,omitempty"`
	TerminalID  uint64 `json:"terminal_id,omitempty"`
	Incarnation uint64 `json:"incarnation,omitempty"`
}

// AttachResource attaches an unattached Resource (from CloseDetach) or adopts
// an unattached hexomuxd terminal into tab_id.
func (sv *Service) AttachResource(_ context.Context, wsIDOrSlug, resID string, req AttachResourceReq) (WorkspaceDoc, Surface, bool, error) {
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, Surface{}, false, err
	}
	if err := ValidateTabID(req.TabID); err != nil {
		return WorkspaceDoc{}, Surface{}, false, err
	}
	var splitDir SplitDir
	if req.SplitDir != "" {
		splitDir, err = ParseSplitDir(req.SplitDir)
		if err != nil {
			return WorkspaceDoc{}, Surface{}, false, err
		}
	}
	digest, err := DigestPayload(struct {
		ResID string            `json:"res_id"`
		Req   AttachResourceReq `json:"req"`
	}{ResID: resID, Req: req})
	if err != nil {
		return WorkspaceDoc{}, Surface{}, false, err
	}

	type attachResult struct {
		Workspace WorkspaceDoc `json:"workspace"`
		Surface   Surface      `json:"surface"`
	}

	var attachedSurface Surface
	updated, resBytes, wasReplay, err := sv.store.MutateWorkspace(wsID, req.ExpectedRev, OpSpec{OpID: req.OpID, Digest: digest}, func(d *WorkspaceDoc) ([]byte, error) {
		tab, ok := d.Tabs[req.TabID]
		if !ok {
			return nil, ErrNotFound
		}

		var targetResID string
		var kind SurfaceKind
		if resID == "adopt" {
			if err := hexomux.ValidateMuxID(req.MuxID); err != nil {
				return nil, err
			}
			if req.TerminalID == 0 {
				return nil, fmt.Errorf("%w: terminal_id required to adopt", ErrValidation)
			}
			newResID := NewResourceID()
			d.Resources[newResID] = Resource{
				ID:   newResID,
				Kind: SurfaceTerminal,
				Terminal: &TerminalResource{
					MuxID:           req.MuxID,
					TerminalID:      req.TerminalID,
					LastIncarnation: req.Incarnation,
				},
			}
			targetResID = newResID
			kind = SurfaceTerminal
		} else {
			if err := ValidateResourceID(resID); err != nil {
				return nil, err
			}
			res, ok := d.Resources[resID]
			if !ok {
				return nil, ErrNotFound
			}
			for _, existing := range d.Surfaces {
				if existing.ResourceID == resID {
					return nil, fmt.Errorf("%w: resource %s is already attached to surface %s", ErrValidation, resID, existing.ID)
				}
			}
			targetResID = resID
			kind = res.Kind
		}

		sfc := Surface{
			ID:         NewSurfaceID(),
			Kind:       kind,
			ResourceID: targetResID,
			Title:      req.Title,
		}
		attachedSurface = sfc
		d.Surfaces[sfc.ID] = sfc
		if req.SplitDir != "" {
			if _, serr := SplitStack(&tab, req.TargetStackID, splitDir, req.SplitAfter, req.SplitRatio, sfc.ID); serr != nil {
				return nil, serr
			}
		} else {
			idx := -1
			if req.Index != nil {
				idx = *req.Index
			}
			if ierr := InsertIntoStack(&tab, req.TargetStackID, sfc.ID, idx); ierr != nil {
				return nil, ierr
			}
		}
		d.Tabs[req.TabID] = tab
		out := attachResult{Workspace: *d, Surface: sfc}
		out.Workspace.Rev = d.Rev + 1
		return json.Marshal(out)
	})
	if err != nil {
		return WorkspaceDoc{}, Surface{}, false, err
	}
	if wasReplay {
		var decoded attachResult
		if uerr := json.Unmarshal(resBytes, &decoded); uerr == nil && decoded.Surface.ID != "" {
			return decoded.Workspace, decoded.Surface, true, nil
		}
	}
	return updated, attachedSurface, wasReplay, nil
}

// ListClosed returns the workspace's recently-closed undo ring newest-first.
func (sv *Service) ListClosed(_ context.Context, wsIDOrSlug string) ([]ClosedEntry, error) {
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return nil, err
	}
	return sv.store.ListClosed(wsID)
}

// ReopenClosedReq reopens a recently-closed tab or surface.
type ReopenClosedReq struct {
	ExpectedRev int64  `json:"expected_rev"`
	OpID        string `json:"op_id,omitempty"`
	TargetTabID string `json:"target_tab_id,omitempty"`
}

// ReopenClosed restores a ClosedEntry from state.db into the workspace.
func (sv *Service) ReopenClosed(ctx context.Context, wsIDOrSlug, closedID string, req ReopenClosedReq) (WorkspaceDoc, bool, error) {
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}

	digest, err := DigestPayload(struct {
		ClosedID string          `json:"closed_id"`
		Req      ReopenClosedReq `json:"req"`
	}{ClosedID: closedID, Req: req})
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	op := OpSpec{OpID: req.OpID, Digest: digest}

	// Check idempotency BEFORE LoadClosed so retries after closed-row delete replay cleanly
	// without failing with ErrNotFound or spawning duplicate hexomuxd terminals.
	if resBytes, found, rerr := sv.store.CheckOpReplay(wsID, op); rerr != nil {
		return WorkspaceDoc{}, false, rerr
	} else if found {
		var decoded WorkspaceDoc
		if uerr := json.Unmarshal(resBytes, &decoded); uerr == nil && decoded.ID != "" {
			return decoded, true, nil
		}
	}

	entry, err := sv.store.LoadClosed(wsID, closedID)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}
	if entry == nil {
		return WorkspaceDoc{}, false, ErrNotFound
	}
	wsSnap, err := sv.store.ReadWorkspace(wsID)
	if err != nil {
		return WorkspaceDoc{}, false, err
	}

	// Recreate terminal resources via hexomuxd (best-effort rollback on store failure).
	newResources := make(map[string]Resource, len(entry.Resources))
	var spawned []TerminalResource
	for _, oldRes := range entry.Resources {
		newResID := NewResourceID()
		resCopy := oldRes
		resCopy.ID = newResID
		if resCopy.Kind == SurfaceTerminal && resCopy.Terminal != nil {
			spec := TerminalSpawnSpec{}
			if resCopy.Terminal.Spawn != nil {
				spec = *resCopy.Terminal.Spawn
			}
			_, createdRes, serr := sv.prepareSurfaceResourceWithID(ctx, wsSnap, SurfaceSpec{
				Kind:     SurfaceTerminal,
				Terminal: &spec,
			}, NewSurfaceID(), newResID)
			if serr != nil {
				for _, tr := range spawned {
					sv.bestEffortCloseTerminal(ctx, tr)
				}
				return WorkspaceDoc{}, false, serr
			}
			resCopy = createdRes
			if resCopy.Terminal != nil {
				spawned = append(spawned, *resCopy.Terminal)
			}
		}
		newResources[oldRes.ID] = resCopy
	}

	doc, resBytes, _, replay, err := sv.store.MutateWorkspaceWithClosed(
		wsID,
		req.ExpectedRev,
		op,
		closedID,
		func(d *WorkspaceDoc) ([]byte, *ClosedEntry, error) {
			sfcIDMap := make(map[string]string, len(entry.Surfaces))
			for _, oldSfc := range entry.Surfaces {
				newRes := newResources[oldSfc.ResourceID]
				newSfcID := NewSurfaceID()
				sfcIDMap[oldSfc.ID] = newSfcID
				d.Resources[newRes.ID] = newRes
				d.Surfaces[newSfcID] = Surface{
					ID:         newSfcID,
					Kind:       oldSfc.Kind,
					ResourceID: newRes.ID,
					Title:      oldSfc.Title,
				}
			}

			if entry.Kind == ClosedTab && entry.Tab != nil {
				newTab := *entry.Tab
				newTab.ID = NewTabID()
				if newTab.Layout != nil {
					newTab.Layout = remapLayoutIDs(newTab.Layout, sfcIDMap, &newTab.FocusedStackID, entry.Tab.FocusedStackID)
				}
				d.Tabs[newTab.ID] = newTab
				d.TabOrder = append(d.TabOrder, newTab.ID)
			} else if len(entry.Surfaces) > 0 {
				targetTabID := req.TargetTabID
				if targetTabID == "" && len(d.TabOrder) > 0 {
					targetTabID = d.TabOrder[0]
				}
				tab, ok := d.Tabs[targetTabID]
				if !ok {
					newTabID := NewTabID()
					tab = Tab{ID: newTabID, Title: "Reopened"}
					d.TabOrder = append(d.TabOrder, newTabID)
					targetTabID = newTabID
				}
				for _, oldSfc := range entry.Surfaces {
					if err := InsertIntoStack(&tab, "", sfcIDMap[oldSfc.ID], -1); err != nil {
						return nil, nil, err
					}
				}
				d.Tabs[targetTabID] = tab
			}
			return nil, nil, nil
		},
	)
	if err != nil {
		for _, tr := range spawned {
			sv.bestEffortCloseTerminal(ctx, tr)
		}
		return WorkspaceDoc{}, false, err
	}
	if replay {
		for _, tr := range spawned {
			sv.bestEffortCloseTerminal(ctx, tr)
		}
		var decoded WorkspaceDoc
		if uerr := json.Unmarshal(resBytes, &decoded); uerr == nil && decoded.ID != "" {
			return decoded, true, nil
		}
		return doc, true, nil
	}
	return doc, false, nil
}

func remapLayoutIDs(node *LayoutNode, sfcMap map[string]string, newFocused *string, oldFocused string) *LayoutNode {
	if node == nil {
		return nil
	}
	cp := *node
	//exhaustive:enforce
	switch node.Type {
	case LayoutStack:
		cp.ID = NewStackID()
		if node.ID == oldFocused {
			*newFocused = cp.ID
		}
		cp.SurfaceIDs = make([]string, 0, len(node.SurfaceIDs))
		for _, oldID := range node.SurfaceIDs {
			if newID, ok := sfcMap[oldID]; ok {
				cp.SurfaceIDs = append(cp.SurfaceIDs, newID)
			}
		}
		if newAct, ok := sfcMap[node.ActiveSurfaceID]; ok {
			cp.ActiveSurfaceID = newAct
		} else if len(cp.SurfaceIDs) > 0 {
			cp.ActiveSurfaceID = cp.SurfaceIDs[0]
		}
	case LayoutSplit:
		cp.Weights = append([]float64(nil), node.Weights...)
		cp.Children = make([]*LayoutNode, 0, len(node.Children))
		for _, ch := range node.Children {
			cp.Children = append(cp.Children, remapLayoutIDs(ch, sfcMap, newFocused, oldFocused))
		}
	}
	return &cp
}

func (sv *Service) prepareSurfaceResource(ctx context.Context, ws WorkspaceDoc, spec SurfaceSpec) (Surface, Resource, error) {
	return sv.prepareSurfaceResourceWithID(ctx, ws, spec, NewSurfaceID(), NewResourceID())
}

func (sv *Service) prepareSurfaceResourceWithID(ctx context.Context, ws WorkspaceDoc, spec SurfaceSpec, sfcID, resID string) (Surface, Resource, error) {
	kind, err := ParseSurfaceKind(string(spec.Kind))
	if err != nil {
		return Surface{}, Resource{}, err
	}
	sfc := Surface{
		ID:         sfcID,
		Kind:       kind,
		ResourceID: resID,
		Title:      spec.Title,
	}

	//exhaustive:enforce
	switch kind {
	case SurfaceTerminal:
		if sv.mux == nil {
			return Surface{}, Resource{}, errors.New("gridstore: mux manager not configured")
		}
		var spawnSpec TerminalSpawnSpec
		if spec.Terminal != nil {
			spawnSpec = *spec.Terminal
		}
		if spawnSpec.Cwd == "" {
			spawnSpec.Cwd = ws.DefaultCwd
		}
		if spawnSpec.Cols == 0 {
			spawnSpec.Cols = defaultTermCols
		}
		if spawnSpec.Rows == 0 {
			spawnSpec.Rows = defaultTermRows
		}

		tctx, cancel := context.WithTimeout(ctx, serviceTimeout)
		defer cancel()
		client, err := sv.mux.EnsureRunning(tctx, ws.MuxID, ws.Ephemeral)
		if err != nil {
			return Surface{}, Resource{}, err
		}
		defer client.Close()

		var cwdPtr *string
		if spawnSpec.Cwd != "" {
			expanded := expandSpawnCwd(spawnSpec.Cwd)
			cwdPtr = &expanded
		}
		info, err := client.CreateTerminal(tctx, hexomux.TerminalCreateMsg{
			Cols: spawnSpec.Cols,
			Rows: spawnSpec.Rows,
			Argv: spawnSpec.Argv,
			Cwd:  cwdPtr,
			Env:  envMapToSlice(spawnSpec.Env),
		})
		if err != nil {
			return Surface{}, Resource{}, err
		}
		_ = client.SetLabels(tctx, hexomux.TerminalSetLabelsMsg{
			TerminalID: info.Ref.TerminalID,
			Set: map[string]string{
				"workspace": ws.ID,
				"resource":  resID,
			},
		})
		res := Resource{
			ID:   resID,
			Kind: SurfaceTerminal,
			Terminal: &TerminalResource{
				MuxID:           ws.MuxID,
				TerminalID:      info.Ref.TerminalID,
				LastIncarnation: info.Ref.Incarnation,
				Spawn:           &spawnSpec,
			},
		}
		return sfc, res, nil

	case SurfaceWebview:
		wv := spec.Webview
		if wv == nil {
			wv = &WebviewResource{}
		}
		res := Resource{ID: resID, Kind: SurfaceWebview, Webview: wv}
		return sfc, res, nil

	case SurfaceVSCode:
		vs := spec.VSCode
		if vs == nil {
			vs = &VSCodeResource{Folder: ws.DefaultCwd}
		}
		res := Resource{ID: resID, Kind: SurfaceVSCode, VSCode: vs}
		return sfc, res, nil

	case SurfaceGUI:
		gr := spec.GUI
		if gr == nil {
			gr = &GuiResource{}
		}
		res := Resource{ID: resID, Kind: SurfaceGUI, GUI: gr}
		return sfc, res, nil
	}
	return Surface{}, Resource{}, fmt.Errorf("%w: unsupported surface kind %q", ErrValidation, kind)
}

func (sv *Service) bestEffortCloseTerminal(ctx context.Context, tr TerminalResource) {
	if sv.mux == nil || tr.TerminalID == 0 {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	client, err := sv.mux.DialExisting(cctx, tr.MuxID)
	if err != nil {
		return
	}
	defer client.Close()
	_ = client.CloseTerminal(cctx, hexomux.TerminalRef{
		TerminalID:  tr.TerminalID,
		Incarnation: tr.LastIncarnation,
	}, true)
}

func envMapToSlice(m map[string]string) []hexomux.EnvVar {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]hexomux.EnvVar, 0, len(keys))
	for _, k := range keys {
		out = append(out, hexomux.EnvVar{Key: k, Val: m[k]})
	}
	return out
}
