package prstatus

import (
	"context"
	"testing"
)

func issuePRNode(number, state, title, headRef, updatedAt string) string {
	return `{"number":` + number + `,"url":"https://github.com/o/r/pull/` + number +
		`","state":"` + state + `","title":"` + title + `","headRefName":"` + headRef +
		`","updatedAt":"` + updatedAt + `","commits":{"nodes":[]}}`
}

func TestFindByIssueKey(t *testing.T) {
	c := newTestCollector(func(context.Context) ([]byte, error) {
		return ghJSON(
			issuePRNode("1", "OPEN", "feat: x (SHL-1)", "topic-a", "2026-12-01T00:00:00Z") + "," +
				issuePRNode("2", "OPEN", "feat: y (SHL-10)", "topic-b", "2026-12-02T00:00:00Z") + "," +
				issuePRNode("3", "CLOSED", "old attempt", "plan-shl-3", "2026-12-09T00:00:00Z") + "," +
				issuePRNode("4", "MERGED", "shl-3: landed", "topic-c", "2026-12-01T00:00:00Z") + "," +
				issuePRNode("5", "OPEN", "follow-up SHL-3", "topic-d", "2026-12-08T00:00:00Z") + "," +
				issuePRNode("6", "OPEN", "first SHL-7", "topic-e", "2026-12-01T00:00:00Z") + "," +
				issuePRNode("7", "OPEN", "second SHL-7", "topic-f", "2026-12-05T00:00:00Z") + "," +
				issuePRNode("8", "OPEN", "XSHL-20 and SHL-200", "plan-shl-21", "2026-12-05T00:00:00Z"),
		), nil
	})
	c.refresh(context.Background())

	for _, tc := range []struct {
		key  string
		want int // 0 = no match
	}{
		{"SHL-1", 1},
		{"SHL-10", 2},
		{"SHL-3", 4},  // merged beats open and closed
		{"SHL-7", 7},  // same state: most recently updated
		{"SHL-21", 8}, // head branch, case-insensitive
		{"SHL-20", 0},
		{"SHL-2", 0},
		{"", 0},
	} {
		got, ok := c.FindByIssueKey(tc.key)
		if ok != (tc.want != 0) || got.Number != tc.want {
			t.Errorf("FindByIssueKey(%q) = #%d ok=%v, want #%d", tc.key, got.Number, ok, tc.want)
		}
	}

	var nilCollector *Collector
	if _, ok := nilCollector.FindByIssueKey("SHL-1"); ok {
		t.Error("nil collector reported a match")
	}
}
