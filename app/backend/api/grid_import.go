package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"hexokit/internal/gridstore"
	"hexokit/internal/snapshot"
	"hexokit/internal/tmux"
	"hexokit/internal/validate"
)

const gridImportTmuxTimeout = 10 * time.Second

type gridImportTmuxRequest struct {
	Server string `json:"server"`
	Slug   string `json:"slug,omitempty"`
	Name   string `json:"name,omitempty"`
}

// POST /api/grid/import-tmux
func (s *Server) handleGridImportTmux(w http.ResponseWriter, r *http.Request) {
	sv := s.requireGridService(w)
	if sv == nil {
		return
	}
	var req gridImportTmuxRequest
	if !decodeGridBody(w, r, &req) {
		return
	}
	req.Server = strings.TrimSpace(req.Server)
	if req.Server == "" {
		writeErrorCode(w, http.StatusBadRequest, "invalid_request", "server is required")
		return
	}
	if errMsg := validate.ValidateServerName(req.Server); errMsg != "" {
		writeErrorCode(w, http.StatusBadRequest, "invalid_request", errMsg)
		return
	}
	req.Slug = strings.TrimSpace(req.Slug)
	if req.Slug != "" {
		if err := gridstore.ValidateWorkspaceSlug(req.Slug); err != nil {
			s.writeGridError(w, err)
			return
		}
	}

	captureFn := s.gridImportCaptureFn
	if captureFn == nil {
		captureFn = snapshot.CaptureServer
	}

	ctx, cancel := context.WithTimeout(r.Context(), gridImportTmuxTimeout)
	defer cancel()

	snap, err := captureFn(ctx, req.Server)
	if err != nil {
		if tmux.IsServerGone(err) {
			writeErrorCode(w, http.StatusNotFound, "not_found", fmt.Sprintf("tmux server %q not found: %v", req.Server, err))
			return
		}
		writeError(w, http.StatusBadGateway, fmt.Sprintf("capture tmux server %q: %v", req.Server, err))
		return
	}

	doc, err := gridstore.ImportTmuxSnapshot(sv.Store(), snap, gridstore.ImportTmuxOptions{
		Slug: req.Slug,
		Name: req.Name,
	})
	if err != nil {
		s.writeGridError(w, err)
		return
	}

	host, err := sv.Store().ReadHost()
	if err != nil {
		s.writeGridError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"workspace": doc,
		"host":      host,
	})
}
