package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"hexokit/internal/testutil"
)

func TestGigQuota_missingGigReturnsInstalledFalse(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	rec := gigRequest(t, &mockTmuxOps{}, http.MethodGet, "/api/gig/quota", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"installed":false}` {
		t.Fatalf("got %d %s, want 200 {\"installed\":false}", rec.Code, rec.Body.String())
	}
}

func TestGigQuota_returnsQuotasAndWarnings(t *testing.T) {
	testutil.GigOnPath(t, testutil.GigStub{
		QuotaRows: []testutil.GigQuotaRow{
			{
				CLI:       "codex",
				Available: true,
				Windows: []testutil.GigQuotaWindow{
					{
						Name:          "primary",
						UsedPercent:   12,
						WindowMinutes: 10080,
						ResetAt:       "2026-12-27T03:03:29Z",
					},
				},
				ResetAt: "2026-12-27T03:03:29Z",
				Note:    "plan: self_serve_business_prolite",
			},
			{
				CLI:       "claude",
				Available: false,
				Windows:   []testutil.GigQuotaWindow{},
				Note:      "no local non-secret quota source",
			},
		},
		QuotaWarnings: []string{"codex quota window aging"},
	})
	t.Setenv("HOME", t.TempDir())

	rec := gigRequest(t, &mockTmuxOps{}, http.MethodGet, "/api/gig/quota", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var doc gigQuotaDocument
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !doc.Installed || len(doc.Quotas) != 2 {
		t.Fatalf("doc = %+v", doc)
	}
	if doc.Quotas[0].CLI != "codex" || !doc.Quotas[0].Available || len(doc.Quotas[0].Windows) != 1 || doc.Quotas[0].Windows[0].UsedPercent != 12 {
		t.Errorf("codex quota = %+v", doc.Quotas[0])
	}
	if doc.Quotas[1].CLI != "claude" || doc.Quotas[1].Available || len(doc.Quotas[1].Windows) != 0 {
		t.Errorf("claude quota = %+v", doc.Quotas[1])
	}
	if !reflect.DeepEqual(doc.Warnings, []string{"codex quota window aging"}) {
		t.Errorf("warnings = %v", doc.Warnings)
	}
}

func TestGigQuota_errorMapsThroughWriteGigError(t *testing.T) {
	testutil.GigOnPath(t, testutil.GigStub{
		QuotaExit:   1,
		QuotaStderr: "quota reader failed",
	})
	t.Setenv("HOME", t.TempDir())

	rec := gigRequest(t, &mockTmuxOps{}, http.MethodGet, "/api/gig/quota", "")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (%s)", rec.Code, rec.Body.String())
	}
}
