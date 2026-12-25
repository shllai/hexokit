package linear

import (
	"strings"
	"testing"
	"time"
)

func TestExtractProjectSlug(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"573761b6c268", "573761b6c268"},
		{"https://linear.app/shllai/project/plan-to-plan-573761b6c268/overview", "573761b6c268"},
		{"https://linear.app/shllai/project/plan-to-plan-573761b6c268", "573761b6c268"},
		{"baf8c826-ad91-41c7-80ed-d5758e812db8", "baf8c826-ad91-41c7-80ed-d5758e812db8"},
		{"  573761b6c268  ", "573761b6c268"},
	}
	for _, tc := range cases {
		if got := ExtractProjectSlug(tc.in); got != tc.want {
			t.Errorf("ExtractProjectSlug(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseProjectPolicy(t *testing.T) {
	md := `## Goal
Ship Plan Machine.

## Policy
* **authority:** ` + "`deliver`" + `
* **merge_mode:** ` + "`stacked-prs`" + ` (override per node)
* **review_cap:** ` + "`5`" + ` unreviewed PRs
* **default_repo:** ` + "`hexokit`" + `
`
	pol := ParseProjectPolicy(md)
	if pol.Authority != AuthorityDeliver {
		t.Errorf("authority = %q, want deliver", pol.Authority)
	}
	if pol.MergeMode != MergeModeStackedPRs {
		t.Errorf("merge_mode = %q, want stacked-prs", pol.MergeMode)
	}
	if pol.ReviewCap != 5 {
		t.Errorf("review_cap = %d, want 5", pol.ReviewCap)
	}
	if pol.DefaultRepo != "hexokit" {
		t.Errorf("default_repo = %q, want hexokit", pol.DefaultRepo)
	}

	// Defaults when empty.
	def := ParseProjectPolicy("")
	if def.Authority != AuthorityBuild || def.MergeMode != MergeModeCherryPickLadder || def.ReviewCap != 3 {
		t.Errorf("unexpected defaults: %+v", def)
	}
}

func TestCanonicalState(t *testing.T) {
	if got := CanonicalState("Todo", "unstarted"); got != StateReady {
		t.Errorf("Todo -> %q, want Ready", got)
	}
	if got := CanonicalState("Needs Input", "unstarted"); got != StateNeedsInput {
		t.Errorf("Needs Input -> %q, want Needs Input", got)
	}
	if got := CanonicalState("Done", "completed"); got != StateDone {
		t.Errorf("Done -> %q, want Done", got)
	}
	if got := CanonicalState("Custom Started", "started"); got != StateInProgress {
		t.Errorf("Custom Started -> %q, want In Progress", got)
	}
}

func TestExtractResult_PicksLatestAndHashes(t *testing.T) {
	t1 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	comments := []Comment{
		{ID: "c1", Body: "Just a chatter note", UpdatedAt: t2},
		{ID: "c2", Body: "## Result\nFirst answer", UpdatedAt: t1},
		{ID: "c3", Body: "## Result\nRevised answer   \r\n", UpdatedAt: t2},
	}
	rec := ExtractResult(comments)
	if rec == nil {
		t.Fatal("expected ResultRecord, got nil")
	}
	if rec.CommentID != "c3" {
		t.Errorf("CommentID = %q, want c3", rec.CommentID)
	}
	if rec.Body != "## Result\nRevised answer" {
		t.Errorf("Body = %q", rec.Body)
	}
	if len(rec.Hash) != 64 {
		t.Errorf("Hash len = %d, want 64 hex chars", len(rec.Hash))
	}
}

func TestFormatResultComment_NoDoubleHeading(t *testing.T) {
	if got := FormatResultComment("Shipped PR #12"); got != "## Result\n\nShipped PR #12" {
		t.Errorf("got %q", got)
	}
	if got := FormatResultComment("## Result\nAlready headed"); got != "## Result\nAlready headed" {
		t.Errorf("got %q", got)
	}
}

func TestAppendDecisionToMap_InsertAndReplace(t *testing.T) {
	base := "## Goal\nBuild it.\n\n## Decisions So Far\n\n* [SHL-2: Schema](https://linear.app/shllai/issue/SHL-2): Native blocks.\n\n## Fog\n* Later\n"
	updated := AppendDecisionToMap(base, "SHL-10", "Loop", "https://linear.app/shllai/issue/SHL-10", "Deterministic tick.")
	if !strings.Contains(updated, "* [SHL-10: Loop](https://linear.app/shllai/issue/SHL-10): Deterministic tick.") {
		t.Fatalf("missing inserted bullet:\n%s", updated)
	}
	// Replace same key idempotently.
	replaced := AppendDecisionToMap(updated, "SHL-10", "Loop", "https://linear.app/shllai/issue/SHL-10", "Updated gist.")
	if strings.Count(replaced, "SHL-10:") != 1 || !strings.Contains(replaced, "Updated gist.") {
		t.Fatalf("expected single updated SHL-10 bullet:\n%s", replaced)
	}
}
