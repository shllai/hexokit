package gridstore

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"hexokit/internal/hexomux"
)

const (
	reconcileDialTimeout = 2 * time.Second
	reconcileRPCTimeout  = 3 * time.Second
)

// ViewerSummary is an ephemeral view subscription summary injected from api.HexomuxViewerRegistry.
type ViewerSummary struct {
	ClientID     string    `json:"client_id"`
	MuxID        string    `json:"mux_id"`
	TerminalID   uint64    `json:"terminal_id"`
	Incarnation  uint64    `json:"incarnation"`
	IsOwner      bool      `json:"is_owner"`
	Priority     string    `json:"priority"`
	Device       string    `json:"device,omitempty"`
	Peer         string    `json:"peer,omitempty"`
	ConnectedAt  time.Time `json:"connected_at"`
	LastActiveAt time.Time `json:"last_active_at"`
}

// ViewerLookup provides active viewer summaries for (mux_id, terminal_id).
type ViewerLookup interface {
	ViewersFor(muxID string, terminalID uint64) []ViewerSummary
}

// ServiceProbes provides optional host availability probes for non-terminal surfaces.
type ServiceProbes struct {
	CodeServerAvailable func(ctx context.Context) bool
	GUIAvailable        func(ctx context.Context) bool
}

// DaemonHealth reports whether a workspace's hexomuxd socket was reachable during reconciliation.
type DaemonHealth struct {
	MuxID     string `json:"mux_id"`
	Reachable bool   `json:"reachable"`
	Error     string `json:"error,omitempty"`
}

// ReconciledHost is the response returned by ReconcileHost.
type ReconciledHost struct {
	StoreState StoreHealth               `json:"store_state"`
	Error      string                    `json:"error,omitempty"`
	Path       string                    `json:"path,omitempty"`
	Host       HostDoc                   `json:"host"`
	Workspaces []ReconciledHostWorkspace `json:"workspaces"`
}

// ReconciledHostWorkspace summarizes one workspace on the host without spawning hexomuxd.
type ReconciledHostWorkspace struct {
	ID         string      `json:"id"`
	Slug       string      `json:"slug"`
	Name       string      `json:"name"`
	MuxID      string      `json:"mux_id"`
	DefaultCwd string      `json:"default_cwd,omitempty"`
	Ephemeral  bool        `json:"ephemeral,omitempty"`
	Protected  bool        `json:"protected,omitempty"`
	StoreState StoreHealth `json:"store_state"`
	Error      string      `json:"error,omitempty"`
	Path       string      `json:"path,omitempty"`
	Rev        int64       `json:"rev,omitempty"`
	TabCount   int         `json:"tab_count"`
	MuxRunning bool        `json:"mux_running"`
	Protected  bool        `json:"protected,omitempty"`
}

// ReconciledTerminal carries the joined durable + live hexomuxd + agent-sidecar state.
type ReconciledTerminal struct {
	MuxID           string             `json:"mux_id"`
	TerminalID      uint64             `json:"terminal_id"`
	Incarnation     uint64             `json:"incarnation"`
	State           TerminalLiveState  `json:"state"`
	Cols            uint16             `json:"cols,omitempty"`
	Rows            uint16             `json:"rows,omitempty"`
	Title           string             `json:"title,omitempty"`
	ExitCode        *int32             `json:"exit_code,omitempty"`
	Signal          *uint32            `json:"signal,omitempty"`
	Cwd             string             `json:"cwd,omitempty"`
	Argv            []string           `json:"argv,omitempty"`
	ShellPID        *uint32            `json:"shell_pid,omitempty"`
	ForegroundPID   *uint32            `json:"foreground_pid,omitempty"`
	ForegroundComm  *string            `json:"foreground_comm,omitempty"`
	Labels          map[string]string  `json:"labels,omitempty"`
	OwnerConnected  bool               `json:"owner_connected,omitempty"`
	SubscriberCount uint32             `json:"subscriber_count,omitempty"`
	Viewers         []ViewerSummary    `json:"viewers,omitempty"`
	Agent           *AgentStateSidecar `json:"agent,omitempty"`
	ManifestCwd     string             `json:"manifest_cwd,omitempty"`
	ManifestArgv    []string           `json:"manifest_argv,omitempty"`
}

// ReconciledSurface carries reconciled runtime state for one Surface.
type ReconciledSurface struct {
	Surface
	State    SurfaceLiveState    `json:"state,omitempty"`
	Reason   string              `json:"reason,omitempty"`
	Terminal *ReconciledTerminal `json:"terminal,omitempty"`
}

// ReconciledResource describes a detached resource (0 referencing surfaces).
type ReconciledResource struct {
	Resource
	Terminal     *ReconciledTerminal `json:"terminal,omitempty"`
	SurfaceState SurfaceLiveState    `json:"surface_state,omitempty"`
}

// ReconciledWorkspace joins WorkspaceDoc with live hexomuxd, manifest.json, viewers, and agent sidecars.
type ReconciledWorkspace struct {
	StoreState          StoreHealth                  `json:"store_state"`
	Error               string                       `json:"error,omitempty"`
	Path                string                       `json:"path,omitempty"`
	Workspace           *WorkspaceDoc                `json:"workspace,omitempty"`
	Surfaces            map[string]ReconciledSurface `json:"surfaces,omitempty"`
	UnattachedTerminals []ReconciledTerminal         `json:"unattached_terminals,omitempty"`
	DetachedResources   []ReconciledResource         `json:"detached_resources,omitempty"`
	Daemons             map[string]DaemonHealth      `json:"daemons,omitempty"`
}

// hexomuxManifest mirrors hexomuxd's read-only manifest.json schema.
type hexomuxManifest struct {
	SchemaVersion int                    `json:"schema_version"`
	Terminals     []hexomuxManifestEntry `json:"terminals"`
}

type hexomuxManifestEntry struct {
	TerminalID  uint64            `json:"terminal_id"`
	Incarnation uint64            `json:"incarnation"`
	Cwd         string            `json:"cwd"`
	Argv        []string          `json:"argv"`
	Cols        uint16            `json:"cols"`
	Rows        uint16            `json:"rows"`
	Labels      map[string]string `json:"labels"`
}

type muxSnapshot struct {
	health    DaemonHealth
	terminals map[uint64]hexomux.TerminalInfo
	details   map[uint64]hexomux.TerminalDetails
	manifest  map[uint64]hexomuxManifestEntry
	agents    map[uint64]AgentStateSidecar
}

// ReconcileHost reads host.json and each workspace's disk metadata without ever spawning hexomuxd.
func (sv *Service) ReconcileHost(ctx context.Context) (ReconciledHost, error) {
	host, err := sv.store.ReadHost()
	if err != nil {
		var ce *CorruptError
		if errors.As(err, &ce) {
			return ReconciledHost{
				StoreState: StoreCorrupt,
				Error:      ce.Error(),
				Path:       ce.Path,
			}, nil
		}
		return ReconciledHost{}, err
	}

	out := ReconciledHost{
		StoreState: StoreOK,
		Host:       host,
		Workspaces: make([]ReconciledHostWorkspace, 0, len(host.WorkspaceOrder)),
	}
	for _, wsID := range host.WorkspaceOrder {
		summary := host.Workspaces[wsID]
		entry := ReconciledHostWorkspace{
			ID:         summary.ID,
			Slug:       summary.Slug,
			Name:       summary.Name,
			MuxID:      summary.MuxID,
			StoreState: StoreOK,
			MuxRunning: sv.isMuxReachable(ctx, summary.MuxID),
		}
		wsDoc, rerr := sv.store.ReadWorkspace(wsID)
		if rerr != nil {
			var ce *CorruptError
			if errors.As(rerr, &ce) {
				entry.StoreState = StoreCorrupt
				entry.Error = ce.Error()
				entry.Path = ce.Path
			} else {
				entry.StoreState = StoreCorrupt
				entry.Error = rerr.Error()
			}
		} else {
			entry.Rev = wsDoc.Rev
			entry.TabCount = len(wsDoc.TabOrder)
			entry.DefaultCwd = wsDoc.DefaultCwd
			entry.Ephemeral = wsDoc.Ephemeral
			entry.Protected = wsDoc.Protected
		}
		out.Workspaces = append(out.Workspaces, entry)
	}
	return out, nil
}

func (sv *Service) isMuxReachable(ctx context.Context, muxID string) bool {
	if sv.mux == nil || !sv.mux.IsSocketPresent(muxID) {
		return false
	}
	dctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	c, err := sv.mux.DialExisting(dctx, muxID)
	if err != nil {
		return false
	}
	defer c.Close()
	_, err = c.Ping(dctx)
	return err == nil
}

// ReconcileWorkspace reads <ws_id>.json fresh from disk and joins it with
// existing hexomuxd terminals (never spawning hexomuxd), manifest.json, viewer
// registry, and agent-state sidecars.
func (sv *Service) ReconcileWorkspace(ctx context.Context, wsIDOrSlug string) (ReconciledWorkspace, error) {
	wsID, err := sv.store.ResolveWorkspaceID(wsIDOrSlug)
	if err != nil {
		return ReconciledWorkspace{}, err
	}
	doc, err := sv.store.ReadWorkspace(wsID)
	if err != nil {
		var ce *CorruptError
		if errors.As(err, &ce) {
			return ReconciledWorkspace{
				StoreState: StoreCorrupt,
				Error:      ce.Error(),
				Path:       ce.Path,
			}, nil
		}
		return ReconciledWorkspace{}, err
	}

	muxIDs := collectReferencedMuxIDs(doc, sv.mux)
	snapshots := make(map[string]muxSnapshot, len(muxIDs))
	daemons := make(map[string]DaemonHealth, len(muxIDs))
	for _, muxID := range muxIDs {
		snap := sv.probeMux(ctx, muxID)
		snapshots[muxID] = snap
		daemons[muxID] = snap.health
	}

	// Track which resources are bound to a surface vs detached, and which mux
	// terminals are referenced by any workspace resource.
	boundResources := make(map[string]struct{}, len(doc.Surfaces))
	for _, sfc := range doc.Surfaces {
		boundResources[sfc.ResourceID] = struct{}{}
	}
	referencedMuxTerms := make(map[string]map[uint64]struct{})

	surfaces := make(map[string]ReconciledSurface, len(doc.Surfaces))
	for id, sfc := range doc.Surfaces {
		res := doc.Resources[sfc.ResourceID]
		if res.Kind == SurfaceTerminal && res.Terminal != nil {
			if referencedMuxTerms[res.Terminal.MuxID] == nil {
				referencedMuxTerms[res.Terminal.MuxID] = make(map[uint64]struct{})
			}
			referencedMuxTerms[res.Terminal.MuxID][res.Terminal.TerminalID] = struct{}{}
		}
		surfaces[id] = sv.reconcileSurface(ctx, sfc, res, snapshots)
	}

	// Detached resources (0 referencing surfaces).
	var detached []ReconciledResource
	resIDs := make([]string, 0, len(doc.Resources))
	for id := range doc.Resources {
		resIDs = append(resIDs, id)
	}
	sort.Strings(resIDs)
	for _, id := range resIDs {
		if _, bound := boundResources[id]; bound {
			continue
		}
		res := doc.Resources[id]
		rr := ReconciledResource{Resource: res}
		//exhaustive:enforce
		switch res.Kind {
		case SurfaceTerminal:
			if res.Terminal != nil {
				if referencedMuxTerms[res.Terminal.MuxID] == nil {
					referencedMuxTerms[res.Terminal.MuxID] = make(map[uint64]struct{})
				}
				referencedMuxTerms[res.Terminal.MuxID][res.Terminal.TerminalID] = struct{}{}
				term := sv.reconcileTerminal(res.Terminal, snapshots[res.Terminal.MuxID])
				rr.Terminal = &term
			}
		case SurfaceWebview, SurfaceVSCode, SurfaceGUI:
			st, _ := sv.reconcileNonTerminal(ctx, res)
			rr.SurfaceState = st
		}
		detached = append(detached, rr)
	}

	// Unattached terminals present on reachable hexomuxd daemons.
	var unattached []ReconciledTerminal
	for _, muxID := range muxIDs {
		snap := snapshots[muxID]
		if !snap.health.Reachable {
			continue
		}
		tids := make([]uint64, 0, len(snap.terminals))
		for tid := range snap.terminals {
			tids = append(tids, tid)
		}
		sort.Slice(tids, func(i, j int) bool { return tids[i] < tids[j] })
		for _, tid := range tids {
			if referencedMuxTerms[muxID] != nil {
				if _, ok := referencedMuxTerms[muxID][tid]; ok {
					continue
				}
			}
			rt := sv.buildLiveTerminal(muxID, snap.terminals[tid], snap)
			rt.State = TerminalUnattached
			unattached = append(unattached, rt)
		}
	}

	return ReconciledWorkspace{
		StoreState:          StoreOK,
		Workspace:           &doc,
		Surfaces:            surfaces,
		UnattachedTerminals: unattached,
		DetachedResources:   detached,
		Daemons:             daemons,
	}, nil
}

func collectReferencedMuxIDs(doc WorkspaceDoc, mux *MuxManager) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(id string) {
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, res := range doc.Resources {
		if res.Kind == SurfaceTerminal && res.Terminal != nil {
			add(res.Terminal.MuxID)
		}
	}
	if mux != nil && doc.MuxID != "" && mux.IsSocketPresent(doc.MuxID) {
		add(doc.MuxID)
	}
	sort.Strings(out)
	return out
}

func (sv *Service) probeMux(ctx context.Context, muxID string) muxSnapshot {
	snap := muxSnapshot{
		health:    DaemonHealth{MuxID: muxID},
		terminals: make(map[uint64]hexomux.TerminalInfo),
		details:   make(map[uint64]hexomux.TerminalDetails),
		manifest:  sv.readManifest(muxID),
		agents:    ReadAllAgentStates(sv.agentStateDir, muxID),
	}
	if sv.mux == nil {
		snap.health.Error = "mux manager not configured"
		return snap
	}
	dialCtx, cancel := context.WithTimeout(ctx, reconcileDialTimeout)
	defer cancel()
	client, err := sv.mux.DialExisting(dialCtx, muxID)
	if err != nil {
		snap.health.Error = err.Error()
		return snap
	}
	defer client.Close()

	rpcCtx, rpcCancel := context.WithTimeout(ctx, reconcileRPCTimeout)
	defer rpcCancel()
	terms, err := client.ListTerminals(rpcCtx)
	if err != nil {
		snap.health.Error = err.Error()
		return snap
	}
	snap.health.Reachable = true
	hasMeta := client.NegotiatedCapabilities().Contains(hexomux.CapTerminalMetadata)
	for _, t := range terms {
		snap.terminals[t.Ref.TerminalID] = t
		if hasMeta {
			if det, derr := client.DescribeTerminal(rpcCtx, t.Ref.TerminalID, nil); derr == nil {
				snap.details[t.Ref.TerminalID] = det
			}
		}
	}
	return snap
}

func (sv *Service) readManifest(muxID string) map[uint64]hexomuxManifestEntry {
	out := make(map[uint64]hexomuxManifestEntry)
	if sv.mux == nil {
		return out
	}
	stateDir, err := sv.mux.StateDir(muxID)
	if err != nil {
		return out
	}
	data, err := os.ReadFile(filepath.Join(stateDir, "manifest.json"))
	if err != nil {
		return out
	}
	var mf hexomuxManifest
	if err := json.Unmarshal(data, &mf); err != nil {
		return out
	}
	for _, entry := range mf.Terminals {
		out[entry.TerminalID] = entry
	}
	return out
}

func (sv *Service) reconcileSurface(
	ctx context.Context,
	sfc Surface,
	res Resource,
	snapshots map[string]muxSnapshot,
) ReconciledSurface {
	out := ReconciledSurface{Surface: sfc}
	//exhaustive:enforce
	switch sfc.Kind {
	case SurfaceTerminal:
		if res.Terminal == nil {
			out.State = SurfaceUnreachable
			out.Reason = "missing terminal resource payload"
			return out
		}
		term := sv.reconcileTerminal(res.Terminal, snapshots[res.Terminal.MuxID])
		out.Terminal = &term
	case SurfaceWebview, SurfaceVSCode, SurfaceGUI:
		st, reason := sv.reconcileNonTerminal(ctx, res)
		out.State = st
		out.Reason = reason
	}
	return out
}

func (sv *Service) reconcileNonTerminal(ctx context.Context, res Resource) (SurfaceLiveState, string) {
	//exhaustive:enforce
	switch res.Kind {
	case SurfaceTerminal:
		return SurfaceReady, ""
	case SurfaceWebview:
		if res.Webview == nil || strings.TrimSpace(res.Webview.URL) == "" {
			return SurfaceUnreachable, "empty webview url"
		}
		raw := strings.TrimSpace(res.Webview.URL)
		if strings.HasPrefix(raw, "/") {
			return SurfaceReady, ""
		}
		u, err := url.Parse(raw)
		if err != nil {
			return SurfaceUnreachable, err.Error()
		}
		switch strings.ToLower(u.Scheme) {
		case "http", "https":
			return SurfaceReady, ""
		default:
			return SurfaceBlocked, "blocked webview URL scheme: " + u.Scheme
		}
	case SurfaceVSCode:
		if sv.probes.CodeServerAvailable != nil && sv.probes.CodeServerAvailable(ctx) {
			return SurfaceReady, ""
		}
		return SurfaceCodeServerUnavailable, "code-server is not running"
	case SurfaceGUI:
		if sv.probes.GUIAvailable != nil && sv.probes.GUIAvailable(ctx) {
			return SurfaceReady, ""
		}
		return SurfaceGUIUnavailable, "gui runtime is not available"
	}
	return SurfaceUnreachable, "unknown surface kind"
}

func (sv *Service) reconcileTerminal(tr *TerminalResource, snap muxSnapshot) ReconciledTerminal {
	if !snap.health.Reachable {
		rt := ReconciledTerminal{
			MuxID:       tr.MuxID,
			TerminalID:  tr.TerminalID,
			Incarnation: tr.LastIncarnation,
			State:       TerminalDaemonUnavailable,
		}
		if tr.Spawn != nil {
			rt.Cols = tr.Spawn.Cols
			rt.Rows = tr.Spawn.Rows
			rt.Cwd = tr.Spawn.Cwd
			rt.Argv = append([]string(nil), tr.Spawn.Argv...)
		}
		if mf, ok := snap.manifest[tr.TerminalID]; ok {
			rt.ManifestCwd = mf.Cwd
			rt.ManifestArgv = append([]string(nil), mf.Argv...)
			if rt.Cwd == "" {
				rt.Cwd = mf.Cwd
			}
			if len(rt.Argv) == 0 {
				rt.Argv = append([]string(nil), mf.Argv...)
			}
			if mf.Incarnation > rt.Incarnation {
				rt.Incarnation = mf.Incarnation
			}
		}
		if sc, ok := snap.agents[tr.TerminalID]; ok {
			scCopy := sc
			rt.Agent = &scCopy
		}
		if sv.viewers != nil {
			rt.Viewers = sv.viewers.ViewersFor(tr.MuxID, tr.TerminalID)
		}
		return rt
	}

	info, found := snap.terminals[tr.TerminalID]
	if !found {
		rt := ReconciledTerminal{
			MuxID:       tr.MuxID,
			TerminalID:  tr.TerminalID,
			Incarnation: tr.LastIncarnation,
			State:       TerminalMissing,
		}
		if tr.Spawn != nil {
			rt.Cols = tr.Spawn.Cols
			rt.Rows = tr.Spawn.Rows
			rt.Cwd = tr.Spawn.Cwd
			rt.Argv = append([]string(nil), tr.Spawn.Argv...)
		}
		if sc, ok := snap.agents[tr.TerminalID]; ok {
			scCopy := sc
			rt.Agent = &scCopy
		}
		if sv.viewers != nil {
			rt.Viewers = sv.viewers.ViewersFor(tr.MuxID, tr.TerminalID)
		}
		return rt
	}

	return sv.buildLiveTerminal(tr.MuxID, info, snap)
}

func (sv *Service) buildLiveTerminal(muxID string, info hexomux.TerminalInfo, snap muxSnapshot) ReconciledTerminal {
	var state TerminalLiveState
	//exhaustive:enforce
	switch info.State.Kind {
	case hexomux.TerminalStateRunning:
		state = TerminalLive
	case hexomux.TerminalStateExited:
		state = TerminalExited
	case hexomux.TerminalStateRestorable:
		state = TerminalRestorable
	}

	rt := ReconciledTerminal{
		MuxID:       muxID,
		TerminalID:  info.Ref.TerminalID,
		Incarnation: info.Ref.Incarnation,
		State:       state,
		Cols:        info.Cols,
		Rows:        info.Rows,
		Title:       info.Title,
		ExitCode:    info.State.ExitCode,
		Signal:      info.State.Signal,
	}
	if det, ok := snap.details[info.Ref.TerminalID]; ok {
		rt.Cwd = det.Cwd
		rt.Argv = append([]string(nil), det.Argv...)
		rt.ShellPID = det.ShellPID
		rt.ForegroundPID = det.ForegroundPID
		rt.ForegroundComm = det.ForegroundComm
		rt.Labels = det.Labels
		rt.OwnerConnected = det.OwnerConnected
		rt.SubscriberCount = det.SubscriberCount
	}
	if mf, ok := snap.manifest[info.Ref.TerminalID]; ok {
		rt.ManifestCwd = mf.Cwd
		rt.ManifestArgv = append([]string(nil), mf.Argv...)
		if rt.Cwd == "" {
			rt.Cwd = mf.Cwd
		}
		if len(rt.Argv) == 0 {
			rt.Argv = append([]string(nil), mf.Argv...)
		}
	}
	if sc, ok := snap.agents[info.Ref.TerminalID]; ok {
		scCopy := sc
		rt.Agent = &scCopy
	}
	if sv.viewers != nil {
		rt.Viewers = sv.viewers.ViewersFor(muxID, info.Ref.TerminalID)
	}
	return rt
}
