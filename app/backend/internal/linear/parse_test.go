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
		{"acme:a1b2c3d4e5f6", "a1b2c3d4e5f6"},
		{"SHLLAI:573761b6c268", "573761b6c268"},
	}
	for _, tc := range cases {
		if got := ExtractProjectSlug(tc.in); got != tc.want {
			t.Errorf("ExtractProjectSlug(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseProjectRefAndFormatBindingRef(t *testing.T) {
	cases := []struct {
		in      string
		wantOrg string
		wantID  string
	}{
		{"", "", ""},
		{"573761b6c268", "", "573761b6c268"},
		{"acme:a1b2c3d4e5f6", "acme", "a1b2c3d4e5f6"},
		{"SHLLAI:573761b6c268", "shllai", "573761b6c268"},
		{"https://linear.app/ShllAI/project/plan-to-plan-573761b6c268/overview", "shllai", "573761b6c268"},
		{"https://linear.app/acme/project/573761b6c268", "acme", "573761b6c268"},
		{"baf8c826-ad91-41c7-80ed-d5758e812db8", "", "baf8c826-ad91-41c7-80ed-d5758e812db8"},
	}
	for _, tc := range cases {
		got := ParseProjectRef(tc.in)
		if got.OrgSlug != tc.wantOrg || got.SlugID != tc.wantID {
			t.Errorf("ParseProjectRef(%q) = %+v, want {OrgSlug:%q SlugID:%q}", tc.in, got, tc.wantOrg, tc.wantID)
		}
	}

	if got := FormatBindingRef("ShllAI", "573761b6c268"); got != "shllai:573761b6c268" {
		t.Errorf("FormatBindingRef(ShllAI, 573761b6c268) = %q", got)
	}
	if got := FormatBindingRef("acme", "acme:a1b2c3d4e5f6"); got != "acme:a1b2c3d4e5f6" {
		t.Errorf("FormatBindingRef(acme, acme:...) = %q", got)
	}
	if got := FormatBindingRef("", "573761b6c268"); got != "573761b6c268" {
		t.Errorf("FormatBindingRef('', 573761b6c268) = %q", got)
	}
	if got := FormatBindingRef("acme", ""); got != "" {
		t.Errorf("FormatBindingRef(acme, '') = %q", got)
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
* **owner_host:** ` + "`mac-mini`" + `
* **base_branch:** ` + "`feat/unified-operator`" + `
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
	if pol.OwnerHost != "mac-mini" {
		t.Errorf("owner_host = %q, want mac-mini", pol.OwnerHost)
	}
	if pol.BaseBranch != "feat/unified-operator" {
		t.Errorf("base_branch = %q, want feat/unified-operator", pol.BaseBranch)
	}

	// Unsafe hand-edited base_branch in Markdown is ignored fail-closed.
	badMD := "## Policy\n- **base_branch:** `../escape`\n"
	if badPol := ParseProjectPolicy(badMD); badPol.BaseBranch != "" {
		t.Errorf("invalid base_branch in Markdown parsed as %q, want empty", badPol.BaseBranch)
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

func TestParseAuthorityAndMergeMode(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Authority
	}{
		{"explore", AuthorityExplore},
		{" BUILD ", AuthorityBuild},
		{"Deliver", AuthorityDeliver},
	} {
		got, err := ParseAuthority(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseAuthority(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
	if _, err := ParseAuthority("yolo"); err == nil {
		t.Error("expected error for invalid authority")
	}

	for _, tc := range []struct {
		in   string
		want MergeMode
	}{
		{"cherry-pick-ladder", MergeModeCherryPickLadder},
		{" STACKED-PRS ", MergeModeStackedPRs},
		{"merge-auto", MergeModeMergeAuto},
		{"integration-branch", MergeModeIntegrationBranch},
		{"plain", MergeModePlain},
	} {
		got, err := ParseMergeMode(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("ParseMergeMode(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}
	if _, err := ParseMergeMode("fast-forward"); err == nil {
		t.Error("expected error for invalid merge_mode")
	}
}

func TestPolicyPatchValidate(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	intPtr := func(n int) *int { return &n }

	if err := (PolicyPatch{}).Validate(); err == nil {
		t.Error("expected error for empty patch")
	}
	if err := (PolicyPatch{Authority: strPtr("bogus")}).Validate(); err == nil {
		t.Error("expected error for invalid authority")
	}
	if err := (PolicyPatch{MergeMode: strPtr("bogus")}).Validate(); err == nil {
		t.Error("expected error for invalid merge_mode")
	}
	if err := (PolicyPatch{ReviewCap: intPtr(-1)}).Validate(); err == nil {
		t.Error("expected error for negative review_cap")
	}
	if err := (PolicyPatch{DefaultRepo: strPtr("bad`repo")}).Validate(); err == nil {
		t.Error("expected error for backtick in default_repo")
	}
	if err := (PolicyPatch{OwnerHost: strPtr("bad host")}).Validate(); err == nil {
		t.Error("expected error for whitespace in owner_host")
	}
	if err := (PolicyPatch{OwnerHost: strPtr("bad`host")}).Validate(); err == nil {
		t.Error("expected error for backtick in owner_host")
	}
	if err := (PolicyPatch{OwnerHost: strPtr("bad\nhost")}).Validate(); err == nil {
		t.Error("expected error for newline in owner_host")
	}
	if err := (PolicyPatch{OwnerHost: strPtr("   ")}).Validate(); err == nil {
		t.Error("expected error for whitespace-only owner_host")
	}
	if err := (PolicyPatch{OwnerHost: strPtr("mac-mini\n")}).Validate(); err == nil {
		t.Error("expected error for trailing newline in owner_host")
	}
	if err := (PolicyPatch{Authority: strPtr(" DELIVER "), ReviewCap: intPtr(0), DefaultRepo: strPtr(""), OwnerHost: strPtr("mac-mini")}).Validate(); err != nil {
		t.Errorf("valid patch rejected: %v", err)
	}
	if err := (PolicyPatch{OwnerHost: strPtr("")}).Validate(); err != nil {
		t.Errorf("clearing owner_host rejected: %v", err)
	}
	for _, valid := range []string{"", "main", "feat/unified-op", "release/v3.27.0", "plan_base-1"} {
		if err := (PolicyPatch{BaseBranch: strPtr(valid)}).Validate(); err != nil {
			t.Errorf("valid base_branch %q rejected: %v", valid, err)
		}
	}
	for _, bad := range []string{
		" ",
		"feat bad",
		"feat\tbranch",
		"feat\nbranch",
		"feat\x00branch",
		"-leading-dash",
		"a..b",
		"feat//double",
		"feat/.hidden",
		"feat.lock",
		"feat@{0}",
		"feat`tick",
		"/leading-slash",
		"trailing-slash/",
		".leading-dot",
		"trailing-dot.",
		"HEAD",
		"@",
		"a~1",
		"a^2",
		"a:b",
		"a?b",
		"a*b",
		"a[b",
		`a\b`,
		strings.Repeat("a", 257),
	} {
		if err := (PolicyPatch{BaseBranch: strPtr(bad)}).Validate(); err == nil {
			t.Errorf("expected error for invalid base_branch %q", bad)
		}
	}
}

func TestUpdateProjectPolicy(t *testing.T) {
	strPtr := func(s string) *string { return &s }
	intPtr := func(n int) *int { return &n }

	t.Run("partial merge preserves sections and unpatched bullets", func(t *testing.T) {
		in := "## Goal\nShip Plan Machine.\n\n## Policy\n* **authority:** `build`\n* **review_cap:** `3`\n* **default_repo:** `hexokit`\n\n## Decisions So Far\n* SHL-1: ok\n"
		out := UpdateProjectPolicy(in, PolicyPatch{
			MergeMode: strPtr("merge-auto"),
			ReviewCap: intPtr(5),
		})
		if !strings.Contains(out, "## Goal\nShip Plan Machine.") || !strings.Contains(out, "## Decisions So Far\n* SHL-1: ok") {
			t.Fatalf("other sections altered:\n%s", out)
		}
		pol := ParseProjectPolicy(out)
		if pol.Authority != AuthorityBuild || pol.MergeMode != MergeModeMergeAuto || pol.ReviewCap != 5 || pol.DefaultRepo != "hexokit" {
			t.Fatalf("round-trip policy = %+v", pol)
		}
	})

	t.Run("inserts Policy after Goal when absent", func(t *testing.T) {
		in := "## Goal\nShip it.\n\n## Fog\n* TBD\n"
		out := UpdateProjectPolicy(in, PolicyPatch{Authority: strPtr("deliver"), MergeMode: strPtr("stacked-prs")})
		goalIdx := strings.Index(out, "## Goal")
		polIdx := strings.Index(out, "## Policy")
		fogIdx := strings.Index(out, "## Fog")
		if !(goalIdx < polIdx && polIdx < fogIdx) {
			t.Fatalf("section order wrong:\n%s", out)
		}
		pol := ParseProjectPolicy(out)
		if pol.Authority != AuthorityDeliver || pol.MergeMode != MergeModeStackedPRs {
			t.Fatalf("round-trip policy = %+v", pol)
		}
	})

	t.Run("inserts Policy at top when Goal absent", func(t *testing.T) {
		in := "## Decisions So Far\n* SHL-1: ok\n"
		out := UpdateProjectPolicy(in, PolicyPatch{ReviewCap: intPtr(7)})
		if !strings.HasPrefix(out, "## Policy\n- **review_cap:** `7`\n\n## Decisions So Far") {
			t.Fatalf("unexpected top insertion:\n%s", out)
		}
		if pol := ParseProjectPolicy(out); pol.ReviewCap != 7 {
			t.Fatalf("round-trip policy = %+v", pol)
		}
	})

	t.Run("empty content", func(t *testing.T) {
		out := UpdateProjectPolicy("", PolicyPatch{Authority: strPtr("explore")})
		if pol := ParseProjectPolicy(out); pol.Authority != AuthorityExplore {
			t.Fatalf("round-trip policy = %+v", pol)
		}
	})

	t.Run("legacy Defaults and CRLF and clearing default_repo", func(t *testing.T) {
		in := "## Goal\r\nLegacy.\r\n\r\n## Defaults\r\n- **authority:** `build`\r\n- **default_repo:** `hexokit`\r\n\r\n## Out of Scope\r\n* None\r\n"
		out := UpdateProjectPolicy(in, PolicyPatch{
			Authority:   strPtr("deliver"),
			DefaultRepo: strPtr(""),
		})
		if strings.Contains(out, "\r\n") {
			t.Fatalf("CRLF left in output:\n%q", out)
		}
		if strings.Contains(out, "default_repo") {
			t.Fatalf("default_repo not removed:\n%s", out)
		}
		pol := ParseProjectPolicy(out)
		if pol.Authority != AuthorityDeliver || pol.DefaultRepo != "" {
			t.Fatalf("round-trip policy = %+v", pol)
		}
	})

	t.Run("upsert, transfer, and clear owner_host", func(t *testing.T) {
		in := "## Goal\nShip it.\n\n## Policy\n- **authority:** `build`\n- **merge_mode:** `merge-auto`\n\n## Decisions So Far\n* SHL-1: ok\n"
		stamped := UpdateProjectPolicy(in, PolicyPatch{OwnerHost: strPtr("mac-mini")})
		if pol := ParseProjectPolicy(stamped); pol.OwnerHost != "mac-mini" || pol.Authority != AuthorityBuild || pol.MergeMode != MergeModeMergeAuto {
			t.Fatalf("stamped policy = %+v", pol)
		}
		transferred := UpdateProjectPolicy(stamped, PolicyPatch{OwnerHost: strPtr("aws-01")})
		if strings.Count(transferred, "owner_host") != 1 {
			t.Fatalf("expected single owner_host line:\n%s", transferred)
		}
		if pol := ParseProjectPolicy(transferred); pol.OwnerHost != "aws-01" {
			t.Fatalf("transferred policy = %+v", pol)
		}
		cleared := UpdateProjectPolicy(transferred, PolicyPatch{OwnerHost: strPtr("")})
		if strings.Contains(cleared, "owner_host") {
			t.Fatalf("owner_host not removed:\n%s", cleared)
		}
		if pol := ParseProjectPolicy(cleared); pol.OwnerHost != "" || pol.Authority != AuthorityBuild {
			t.Fatalf("cleared policy = %+v", pol)
		}
		if !strings.Contains(cleared, "## Decisions So Far\n* SHL-1: ok") {
			t.Fatalf("Decisions So Far altered:\n%s", cleared)
		}
	})

	t.Run("upsert, update, and clear base_branch", func(t *testing.T) {
		in := "## Goal\nShip it.\n\n## Policy\n- **authority:** `deliver`\n- **merge_mode:** `integration-branch`\n\n## Decisions So Far\n* SHL-1: ok\n"
		set := UpdateProjectPolicy(in, PolicyPatch{BaseBranch: strPtr("feat/unified-op")})
		if pol := ParseProjectPolicy(set); pol.BaseBranch != "feat/unified-op" || pol.Authority != AuthorityDeliver || pol.MergeMode != MergeModeIntegrationBranch {
			t.Fatalf("set policy = %+v", pol)
		}
		updated := UpdateProjectPolicy(set, PolicyPatch{BaseBranch: strPtr("release/v3.27")})
		if strings.Count(updated, "base_branch") != 1 {
			t.Fatalf("expected single base_branch line:\n%s", updated)
		}
		if pol := ParseProjectPolicy(updated); pol.BaseBranch != "release/v3.27" {
			t.Fatalf("updated policy = %+v", pol)
		}
		cleared := UpdateProjectPolicy(updated, PolicyPatch{BaseBranch: strPtr("")})
		if strings.Contains(cleared, "base_branch") {
			t.Fatalf("base_branch not removed:\n%s", cleared)
		}
		if pol := ParseProjectPolicy(cleared); pol.BaseBranch != "" || pol.Authority != AuthorityDeliver {
			t.Fatalf("cleared policy = %+v", pol)
		}
		if !strings.Contains(cleared, "## Decisions So Far\n* SHL-1: ok") {
			t.Fatalf("Decisions So Far altered:\n%s", cleared)
		}
	})
}

func TestParseProjectStatusType(t *testing.T) {
	valid := []struct {
		in   string
		want ProjectStatusType
	}{
		{"backlog", ProjectStatusBacklog},
		{"  Backlog ", ProjectStatusBacklog},
		{"planned", ProjectStatusPlanned},
		{"started", ProjectStatusStarted},
		{"In Progress", ProjectStatusStarted},
		{"in_progress", ProjectStatusStarted},
		{"paused", ProjectStatusPaused},
		{"completed", ProjectStatusCompleted},
		{"Completed", ProjectStatusCompleted},
		{"canceled", ProjectStatusCanceled},
		{"Cancelled", ProjectStatusCanceled},
	}
	for _, tc := range valid {
		got, err := ParseProjectStatusType(tc.in)
		if err != nil {
			t.Errorf("ParseProjectStatusType(%q) error = %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseProjectStatusType(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	for _, bad := range []string{"", "   ", "unknown", "done", "todo"} {
		if got, err := ParseProjectStatusType(bad); err == nil {
			t.Errorf("ParseProjectStatusType(%q) = %q, want error", bad, got)
		}
	}
}
