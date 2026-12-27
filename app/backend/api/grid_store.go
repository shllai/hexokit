package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"hexokit/internal/gridstore"
	"hexokit/internal/hexomux"
	"hexokit/internal/tabaddr"
)

type viewerLookupAdapter struct {
	reg *HexomuxViewerRegistry
}

func (a viewerLookupAdapter) ViewersFor(muxID string, terminalID uint64) []gridstore.ViewerSummary {
	if a.reg == nil {
		return nil
	}
	raw := a.reg.ViewersFor(muxID, terminalID)
	if len(raw) == 0 {
		return nil
	}
	out := make([]gridstore.ViewerSummary, 0, len(raw))
	for _, v := range raw {
		out = append(out, gridstore.ViewerSummary{
			ClientID:     v.ClientID,
			MuxID:        v.MuxID,
			TerminalID:   v.TerminalID,
			Incarnation:  v.Incarnation,
			IsOwner:      v.IsOwner,
			Priority:     v.Priority.String(),
			Device:       v.Device,
			Peer:         v.Peer,
			ConnectedAt:  v.ConnectedAt,
			LastActiveAt: v.LastActiveAt,
		})
	}
	return out
}

// SetGridService injects a custom gridstore.Service (used by tests and daemon startup).
func (s *Server) SetGridService(sv *gridstore.Service) {
	s.gridServiceMu.Lock()
	s.gridService = sv
	s.gridServiceMu.Unlock()
}

func (s *Server) getGridService() *gridstore.Service {
	s.gridServiceMu.Lock()
	defer s.gridServiceMu.Unlock()
	if s.gridService != nil {
		return s.gridService
	}
	store, err := gridstore.OpenDefaultStore()
	if err != nil {
		s.logger.Warn("gridstore default store unavailable", "error", err)
		return nil
	}
	muxMgr := gridstore.NewDefaultMuxManager()
	s.gridService = gridstore.NewService(store, muxMgr, gridstore.ServiceOptions{
		Viewers: viewerLookupAdapter{reg: s.HexomuxViewers()},
		Probes: gridstore.ServiceProbes{
			CodeServerAvailable: s.probeGridCodeServer,
			GUIAvailable:        s.probeGridGUI,
		},
	})
	return s.gridService
}

func (s *Server) probeGridCodeServer(ctx context.Context) bool {
	if s.codeServerPort <= 0 {
		return false
	}
	d := net.Dialer{Timeout: 200 * time.Millisecond}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.codeServerPort)))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (s *Server) probeGridGUI(ctx context.Context) bool {
	if s.guiDaemonUpFn != nil {
		return s.guiDaemonUpFn()
	}
	if s.guiSessionExistsFn != nil {
		return s.guiSessionExistsFn(ctx)
	}
	return false
}

func decodeGridBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid JSON body")
		return false
	}
	return true
}

func (s *Server) writeGridError(w http.ResponseWriter, err error) {
	var rc *gridstore.RevConflictError
	if errors.As(err, &rc) {
		body := map[string]any{
			"error":       rc.Error(),
			"code":        "rev_conflict",
			"current_rev": rc.CurrentRev,
		}
		if rc.CurrentWorkspace != nil {
			body["workspace"] = rc.CurrentWorkspace
		}
		if rc.CurrentHost != nil {
			body["host"] = rc.CurrentHost
		}
		writeJSON(w, http.StatusConflict, body)
		return
	}

	var ic *gridstore.IdempotencyConflictError
	if errors.As(err, &ic) {
		writeErrorCode(w, http.StatusConflict, "idempotency_conflict", ic.Error())
		return
	}

	var ce *gridstore.CorruptError
	if errors.As(err, &ce) {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": ce.Error(),
			"code":  "store_corrupt",
			"path":  ce.Path,
		})
		return
	}

	switch {
	case errors.Is(err, gridstore.ErrNotFound):
		writeErrorCode(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, gridstore.ErrProtected):
		writeErrorCode(w, http.StatusConflict, "protected", err.Error())
	case errors.Is(err, gridstore.ErrDuplicateSlug):
		writeErrorCode(w, http.StatusConflict, "duplicate_slug", err.Error())
	case errors.Is(err, gridstore.ErrInvalidID),
		errors.Is(err, gridstore.ErrInvalidSlug),
		errors.Is(err, gridstore.ErrInvalidTag),
		errors.Is(err, gridstore.ErrInvalidOpID),
		errors.Is(err, gridstore.ErrInvalidEnum),
		errors.Is(err, gridstore.ErrValidation),
		errors.Is(err, gridstore.ErrLayoutNotFound),
		errors.Is(err, gridstore.ErrLayoutInvalid),
		errors.Is(err, hexomux.ErrInvalidMuxID):
		writeErrorCode(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		s.logger.Error("grid store request failed", "error", err)
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) requireGridService(w http.ResponseWriter) *gridstore.Service {
	sv := s.getGridService()
	if sv == nil {
		writeError(w, http.StatusServiceUnavailable, "grid store unavailable")
		return nil
	}
	return sv
}

// GET /api/grid/host
func (s *Server) handleGridHost(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	res, err := sv.ReconcileHost(r.Context())
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// POST /api/grid/workspaces
func (s *Server) handleGridWorkspaceCreate(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	var req gridstore.CreateWorkspaceReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	host, ws, replay, err := sv.CreateWorkspace(r.Context(), req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host":              host,
		"workspace":         ws,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/order
func (s *Server) handleGridWorkspacesOrder(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	var req gridstore.ReorderWorkspacesReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	host, replay, err := sv.ReorderWorkspaces(r.Context(), req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host":              host,
		"idempotent_replay": replay,
	})
}

// GET /api/grid/workspaces/{wsId}
func (s *Server) handleGridWorkspaceGet(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	res, err := sv.ReconcileWorkspace(r.Context(), wsID)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// POST /api/grid/workspaces/{wsId}/update
func (s *Server) handleGridWorkspaceUpdate(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	var req gridstore.UpdateWorkspaceReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, replay, err := sv.UpdateWorkspace(r.Context(), wsID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/delete
func (s *Server) handleGridWorkspaceDelete(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	var req gridstore.DeleteWorkspaceReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	host, replay, err := sv.DeleteWorkspace(r.Context(), wsID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"host":              host,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/tabs
func (s *Server) handleGridTabCreate(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	var req gridstore.CreateTabReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, tab, replay, err := sv.CreateTab(r.Context(), wsID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"tab":               tab,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/tabs/order
func (s *Server) handleGridTabsOrder(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	var req gridstore.ReorderTabsReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, replay, err := sv.ReorderTabs(r.Context(), wsID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/tabs/{tabId}/update
func (s *Server) handleGridTabUpdate(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	tabID := chi.URLParam(r, "tabId")
	var req gridstore.UpdateTabReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, replay, err := sv.UpdateTab(r.Context(), wsID, tabID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/tabs/{tabId}/close
func (s *Server) handleGridTabClose(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	tabID := chi.URLParam(r, "tabId")
	var req gridstore.CloseReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, replay, err := sv.CloseTab(r.Context(), wsID, tabID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/surfaces/add
func (s *Server) handleGridSurfaceAdd(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	var req gridstore.AddSurfaceReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, sfc, replay, err := sv.AddSurface(r.Context(), wsID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"surface":           sfc,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/surfaces/move
func (s *Server) handleGridSurfaceMove(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	var req gridstore.MoveSurfaceReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, replay, err := sv.MoveSurface(r.Context(), wsID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/surfaces/{surfaceId}/update
func (s *Server) handleGridSurfaceUpdate(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	sfcID := chi.URLParam(r, "surfaceId")
	var req gridstore.UpdateSurfaceReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, replay, err := sv.UpdateSurface(r.Context(), wsID, sfcID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/surfaces/{surfaceId}/close
func (s *Server) handleGridSurfaceClose(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	sfcID := chi.URLParam(r, "surfaceId")
	var req gridstore.CloseReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, replay, err := sv.CloseSurface(r.Context(), wsID, sfcID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/layout
func (s *Server) handleGridLayout(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	var req gridstore.UpdateLayoutReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, replay, err := sv.UpdateLayout(r.Context(), wsID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/resources/{resId}/respawn
func (s *Server) handleGridResourceRespawn(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	resID := chi.URLParam(r, "resId")
	var req gridstore.RespawnResourceReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, term, replay, err := sv.RespawnResource(r.Context(), wsID, resID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"terminal":          term,
		"idempotent_replay": replay,
	})
}

// POST /api/grid/workspaces/{wsId}/resources/{resId}/attach
func (s *Server) handleGridResourceAttach(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	resID := chi.URLParam(r, "resId")
	var req gridstore.AttachResourceReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, sfc, replay, err := sv.AttachResource(r.Context(), wsID, resID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"surface":           sfc,
		"idempotent_replay": replay,
	})
}

// GET /api/grid/workspaces/{wsId}/closed
func (s *Server) handleGridClosedList(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	entries, err := sv.ListClosed(r.Context(), wsID)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

// POST /api/grid/workspaces/{wsId}/closed/{closedId}/reopen
func (s *Server) handleGridClosedReopen(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	wsID := chi.URLParam(r, "wsId")
	closedID := chi.URLParam(r, "closedId")
	var req gridstore.ReopenClosedReq
	if !decodeGridBody(w, r, &req) {
		return
	}
	ws, replay, err := sv.ReopenClosed(r.Context(), wsID, closedID, req)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"workspace":         ws,
		"idempotent_replay": replay,
	})
}

// GET /api/grid/resolve?ref=... | ?workspace=...&tab=...&fragment=...
func (s *Server) handleGridResolve(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	q := r.URL.Query()
	rawRef := strings.TrimSpace(q.Get("ref"))
	ws := strings.TrimSpace(q.Get("workspace"))
	tab := strings.TrimSpace(q.Get("tab"))
	frag := strings.TrimSpace(q.Get("fragment"))
	origin := ""

	if rawRef != "" {
		parsed, err := tabaddr.ParseRef(rawRef)
		if err != nil {
			writeErrorCode(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("invalid ref: %v", err))
			return
		}
		origin = parsed.Origin
		ws = parsed.Server
		if parsed.TabID != "" {
			tab = parsed.TabID
		} else {
			tab = parsed.WindowID
		}
		switch {
		case parsed.SurfaceID != "":
			frag = parsed.SurfaceID
		case parsed.PaneID != "":
			frag = parsed.PaneID
		case parsed.Surface != "" && parsed.Index > 0:
			frag = fmt.Sprintf("%s/%d", parsed.Surface, parsed.Index)
		case parsed.Surface != "":
			frag = parsed.Surface
		}
	}

	resolved, err := sv.Store().ResolveTargetWithOrigin(origin, ws, tab, frag)
	if err != nil {
		s.writeGridError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resolved)
}
