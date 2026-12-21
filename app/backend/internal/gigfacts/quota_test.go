package gigfacts

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"hexokit/internal/gigfacts/gigfactstest"
	"hexokit/internal/gigsettings"
	"hexokit/internal/testutil"
)

func TestQuota(t *testing.T) {
	t.Run("decodes available and unavailable rows, normalizes nil windows, and preserves warnings", func(t *testing.T) {
		_, log := testutil.GigOnPath(t, testutil.GigStub{
			QuotaRows: []testutil.GigQuotaRow{
				{
					CLI:       "codex",
					Available: true,
					Windows: []testutil.GigQuotaWindow{
						{
							Name:          "primary",
							UsedPercent:   12.5,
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
					Windows:   nil, // marshals as JSON null; Quota must normalize to non-nil []QuotaWindow{}
					Note:      "no local non-secret quota source",
				},
			},
			QuotaWarnings: []string{"codex quota file stale"},
		})

		rows, warnings, err := Quota(context.Background())
		if err != nil {
			t.Fatalf("Quota: %v", err)
		}
		if len(rows) != 2 {
			t.Fatalf("len(rows) = %d, want 2", len(rows))
		}
		if rows[0].CLI != "codex" || !rows[0].Available || len(rows[0].Windows) != 1 {
			t.Errorf("rows[0] = %+v", rows[0])
		}
		if rows[0].Windows[0].Name != "primary" || rows[0].Windows[0].UsedPercent != 12.5 || rows[0].Windows[0].WindowMinutes != 10080 {
			t.Errorf("rows[0].Windows[0] = %+v", rows[0].Windows[0])
		}
		if rows[0].Note != "plan: self_serve_business_prolite" {
			t.Errorf("rows[0].Note = %q", rows[0].Note)
		}
		if rows[1].CLI != "claude" || rows[1].Available || rows[1].Windows == nil || len(rows[1].Windows) != 0 {
			t.Errorf("rows[1] = %+v, want non-nil empty Windows", rows[1])
		}
		if !reflect.DeepEqual(warnings, []string{"codex quota file stale"}) {
			t.Errorf("warnings = %v", warnings)
		}
		calls := testutil.ReadGigCalls(t, log)
		if len(calls) != 1 || !reflect.DeepEqual(calls[0].Argv, []string{"quota", "--json"}) {
			t.Errorf("calls = %+v", calls)
		}
	})

	t.Run("rejects null result with UnavailableError", func(t *testing.T) {
		testutil.GigOnPath(t, testutil.GigStub{
			Quota: `{"schema":1,"result":null,"warnings":[]}`,
		})
		_, _, err := Quota(context.Background())
		var un *gigsettings.UnavailableError
		if !errors.As(err, &un) {
			t.Fatalf("err = %v, want *gigsettings.UnavailableError", err)
		}
	})

	t.Run("propagates non-zero exit error", func(t *testing.T) {
		testutil.GigOnPath(t, testutil.GigStub{
			QuotaExit:   1,
			QuotaStderr: "quota cache unreadable",
		})
		_, _, err := Quota(context.Background())
		if err == nil {
			t.Fatal("expected error on non-zero exit")
		}
	})

	t.Run("missing gig returns ErrNotInstalled", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, _, err := Quota(context.Background())
		if !errors.Is(err, gigsettings.ErrNotInstalled) {
			t.Fatalf("err = %v, want ErrNotInstalled", err)
		}
	})

	t.Run("testdata/gig script answers quota --json", func(t *testing.T) {
		t.Setenv("PATH", filepath.Dir(gigfactstest.Path()))
		rows, _, err := Quota(context.Background())
		if err != nil {
			t.Fatalf("testdata/gig Quota: %v", err)
		}
		if len(rows) != 2 || rows[0].CLI != "codex" || !rows[0].Available {
			t.Errorf("testdata/gig rows = %+v", rows)
		}
	})
}
