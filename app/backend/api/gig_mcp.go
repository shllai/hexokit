package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"hexokit/internal/gigfacts"
	"hexokit/internal/gigsettings"
)

// gig_mcp.go — the Settings > Agents > MCP Servers routes over `gig mcp`.
// Reads are GET; install and remove mutations are POST (Constitution IX) and
// validate non-secret env references and transports before invoking gig.

type gigMcpDocument struct {
	Installed bool                   `json:"installed"`
	CLIs      []gigfacts.MCPCLIRow   `json:"clis"`
	Status    []gigfacts.MCPStatusRow `json:"status"`
	Warnings  []string               `json:"warnings"`
}

// MarshalJSON writes the not-installed document as {"installed":false},
// matching GET /api/gig/presets, /api/gig/clis/status, and /api/gig/quota.
func (d gigMcpDocument) MarshalJSON() ([]byte, error) {
	if !d.Installed {
		return []byte(`{"installed":false}`), nil
	}
	type plain gigMcpDocument
	return json.Marshal(plain(d))
}

type gigMcpInstallResponse struct {
	gigfacts.MCPInstallResult
	Warnings []string `json:"warnings,omitempty"`
}

type gigMcpRemoveResponse struct {
	gigfacts.MCPRemoveResult
	Warnings []string `json:"warnings,omitempty"`
}

// handleGetGigMcp merges `gig mcp ls --json` and `gig mcp status --json`.
// GET /api/gig/mcp
func (s *Server) handleGetGigMcp(w http.ResponseWriter, r *http.Request) {
	clis, listWarnings, err := gigfacts.MCPList(r.Context())
	if err != nil {
		if errors.Is(err, gigsettings.ErrNotInstalled) {
			writeJSON(w, http.StatusOK, gigMcpDocument{Installed: false})
			return
		}
		s.writeGigError(w, err)
		return
	}

	status, statusWarnings, err := gigfacts.MCPStatus(r.Context())
	if err != nil {
		if errors.Is(err, gigsettings.ErrNotInstalled) {
			writeJSON(w, http.StatusOK, gigMcpDocument{Installed: false})
			return
		}
		s.writeGigError(w, err)
		return
	}

	if clis == nil {
		clis = []gigfacts.MCPCLIRow{}
	}
	if status == nil {
		status = []gigfacts.MCPStatusRow{}
	}
	warnings := mergeUniqueStrings(listWarnings, statusWarnings)

	writeJSON(w, http.StatusOK, gigMcpDocument{
		Installed: true,
		CLIs:      clis,
		Status:    status,
		Warnings:  warnings,
	})
}

// handleInstallGigMcp validates and runs `gig mcp install`.
// POST /api/gig/mcp/install
func (s *Server) handleInstallGigMcp(w http.ResponseWriter, r *http.Request) {
	var body struct {
		By     string            `json:"by"`
		Name   string            `json:"name"`
		CLIs   []string          `json:"clis"`
		DryRun bool              `json:"dry_run"`
		Argv   []string          `json:"argv"`
		URL    string            `json:"url"`
		Env    map[string]string `json:"env"`
	}
	if !decodeGigBody(w, r, &body) {
		return
	}

	res, warnings, err := gigfacts.MCPInstall(r.Context(), gigfacts.MCPInstallOptions{
		By:     body.By,
		Name:   body.Name,
		CLIs:   body.CLIs,
		DryRun: body.DryRun,
		Argv:   body.Argv,
		URL:    body.URL,
		Env:    body.Env,
	})
	if err != nil {
		s.writeGigError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, gigMcpInstallResponse{
		MCPInstallResult: res,
		Warnings:         warnings,
	})
}

// handleRemoveGigMcp validates and runs `gig mcp rm`.
// POST /api/gig/mcp/remove
func (s *Server) handleRemoveGigMcp(w http.ResponseWriter, r *http.Request) {
	var body struct {
		By     string   `json:"by"`
		Name   string   `json:"name"`
		CLIs   []string `json:"clis"`
		DryRun bool     `json:"dry_run"`
	}
	if !decodeGigBody(w, r, &body) {
		return
	}

	res, warnings, err := gigfacts.MCPRemove(r.Context(), gigfacts.MCPRemoveOptions{
		By:     body.By,
		Name:   body.Name,
		CLIs:   body.CLIs,
		DryRun: body.DryRun,
	})
	if err != nil {
		s.writeGigError(w, err)
		return
	}

	writeJSON(w, http.StatusOK, gigMcpRemoveResponse{
		MCPRemoveResult: res,
		Warnings:        warnings,
	})
}

func mergeUniqueStrings(groups ...[]string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, group := range groups {
		for _, item := range group {
			if item != "" && !seen[item] {
				seen[item] = true
				out = append(out, item)
			}
		}
	}
	return out
}
