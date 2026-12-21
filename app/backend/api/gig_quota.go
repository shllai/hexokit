package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"hexokit/internal/gigfacts"
	"hexokit/internal/gigsettings"
)

type gigQuotaDocument struct {
	Installed bool                `json:"installed"`
	Quotas    []gigfacts.QuotaRow `json:"quotas"`
	Warnings  []string            `json:"warnings"`
}

// MarshalJSON writes the not-installed document as {"installed":false},
// matching GET /api/gig/presets and GET /api/gig/clis/status.
func (d gigQuotaDocument) MarshalJSON() ([]byte, error) {
	if !d.Installed {
		return []byte(`{"installed":false}`), nil
	}
	type plain gigQuotaDocument
	return json.Marshal(plain(d))
}

// handleGetGigQuota runs `gig quota --json` on demand to surface local
// non-secret rate-limit windows without touching credentials or provider APIs.
// GET /api/gig/quota
func (s *Server) handleGetGigQuota(w http.ResponseWriter, r *http.Request) {
	rows, warnings, err := gigfacts.Quota(r.Context())
	if err != nil {
		if errors.Is(err, gigsettings.ErrNotInstalled) {
			writeJSON(w, http.StatusOK, gigQuotaDocument{Installed: false})
			return
		}
		s.writeGigError(w, err)
		return
	}
	if rows == nil {
		rows = []gigfacts.QuotaRow{}
	}
	if warnings == nil {
		warnings = []string{}
	}
	writeJSON(w, http.StatusOK, gigQuotaDocument{
		Installed: true,
		Quotas:    rows,
		Warnings:  warnings,
	})
}
