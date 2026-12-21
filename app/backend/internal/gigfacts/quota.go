package gigfacts

import (
	"context"

	"hexokit/internal/gigsettings"
)

// QuotaTimeout bounds `gig quota --json`, matching AuthStatusTimeout.
const QuotaTimeout = gigsettings.RefreshTimeout

// QuotaWindow is one rate-limit window on a `gig quota --json` CLI row.
type QuotaWindow struct {
	Name          string  `json:"name"`
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes int     `json:"window_minutes,omitempty"`
	ResetAt       string  `json:"reset_at,omitempty"`
}

// QuotaRow is one CLI's local non-secret quota snapshot from `gig quota --json`.
type QuotaRow struct {
	CLI       string        `json:"cli"`
	Available bool          `json:"available"`
	Windows   []QuotaWindow `json:"windows"`
	ResetAt   string        `json:"reset_at,omitempty"`
	Note      string        `json:"note,omitempty"`
}

// Quota runs `gig quota --json` and returns per-CLI local non-secret quota
// rows plus deduplicated envelope warnings.
func Quota(ctx context.Context) ([]QuotaRow, []string, error) {
	var rows *[]QuotaRow
	warnings, err := gigsettings.ReadJSON(ctx, QuotaTimeout, &rows, "quota", "--json")
	if err != nil {
		return nil, nil, err
	}
	if rows == nil {
		return nil, nil, &gigsettings.UnavailableError{Msg: "gig quota --json: null result"}
	}
	out := make([]QuotaRow, len(*rows))
	for i, row := range *rows {
		if row.Windows == nil {
			row.Windows = []QuotaWindow{}
		}
		out[i] = row
	}
	return out, warnings, nil
}
