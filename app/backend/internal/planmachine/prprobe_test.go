package planmachine

import "testing"

func TestMatchesIssueKey_WholeTokenOnly(t *testing.T) {
	cases := []struct {
		title   string
		headRef string
		key     string
		want    bool
	}{
		{"feat(plan): orthogonal contract (SHL-15)", "feat-x", "SHL-15", true},
		{"feat: implement contract", "plan-shl-15", "SHL-15", true},
		{"feat: implement contract", "261226-abcd-shl-15-contract", "SHL-15", true},
		// Must NOT match prefix/substring of another key!
		{"feat(plan): orthogonal contract (SHL-15)", "plan-shl-15", "SHL-1", false},
		// Must NOT match unrelated PR title (e.g. SHL-5 PR whose body mentioned SHL-7/SHL-15).
		{"docs(plan): refresh /plan/$id DAG UI design mock (SHL-5)", "plan-shl-5", "SHL-7", false},
		{"docs(plan): refresh /plan/$id DAG UI design mock (SHL-5)", "plan-shl-5", "SHL-15", false},
	}
	for _, tc := range cases {
		if got := matchesIssueKey(tc.title, tc.headRef, tc.key); got != tc.want {
			t.Errorf("matchesIssueKey(%q, %q, %q) = %v, want %v", tc.title, tc.headRef, tc.key, got, tc.want)
		}
	}
}

func TestSelectMatchingPR_IgnoresUnrelatedAndRanksMatches(t *testing.T) {
	prs := []ghPRPayload{
		{Number: 1523, Title: "docs(plan): refresh /plan/$id DAG UI design mock (SHL-5)", HeadRefName: "plan-shl-5", BaseRefName: "main", State: "MERGED"},
		{Number: 1526, Title: "feat: SHL-15 orthogonal contract", HeadRefName: "plan-shl-15", BaseRefName: "feat/unified-op", State: "OPEN"},
		{Number: 1520, Title: "feat: SHL-15 old attempt", HeadRefName: "old-shl-15", BaseRefName: "main", State: "CLOSED"},
	}

	// SHL-7 must match none -> PRNone (never falsely matched to merged PR #1523).
	if got := selectMatchingPR(prs, "SHL-7"); got.State != PRNone {
		t.Fatalf("expected PRNone for SHL-7, got %+v", got)
	}
	// SHL-15 must pick OPEN #1526 over CLOSED #1520 (and ignore MERGED #1523), preserving BaseRefName.
	got := selectMatchingPR(prs, "SHL-15")
	if got.Number != 1526 || got.State != PROpen || got.BaseRefName != "feat/unified-op" {
		t.Fatalf("expected OPEN #1526 with baseRefName=feat/unified-op for SHL-15, got %+v", got)
	}
}
