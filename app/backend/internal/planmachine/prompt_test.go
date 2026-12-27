package planmachine

import (
	"strings"
	"testing"

	"hexokit/internal/linear"
)

func packetGraph() *linear.PlanGraph {
	return &linear.PlanGraph{
		Project: linear.Project{
			Name:    "Test Plan",
			SlugID:  "abc123def456",
			URL:     "https://linear.app/p/abc123def456",
			Content: "## Goal\nShip it.\n\n## Decisions So Far\n* SHL-0: yes",
			Policy:  linear.ProjectPolicy{Authority: linear.AuthorityBuild, MergeMode: linear.MergeModeMergeAuto},
		},
		Issues: []linear.Issue{
			{Identifier: "SHL-1", Title: "Bench", URL: "https://linear.app/i/SHL-1", Result: &linear.ResultRecord{Body: "## Result\n\nWebGL wins."}},
			{Identifier: "SHL-2", Title: "Probe", URL: "https://linear.app/i/SHL-2"},
			{Identifier: "SHL-3", Title: "Pick renderer", URL: "https://linear.app/i/SHL-3", Kind: linear.KindDecision, Repo: "hexokit", Description: "Which one?", BlockedBy: []string{"SHL-1", "SHL-2"}},
		},
	}
}

func TestBuildContextPacketOutput(t *testing.T) {
	g := packetGraph()
	want := "# Plan: Test Plan (abc123def456)\n" +
		"\n## Plan Goal\nShip it.\n" +
		"\n## Policy\n- Authority: `build`\n- Merge mode: `merge-auto`\n- Plan URL: https://linear.app/p/abc123def456\n" +
		"\n## Issue Brief: SHL-3 — Pick renderer\n- Kind: `decision`\n- Repo: `hexokit`\n- Issue URL: https://linear.app/i/SHL-3\n" +
		"\nWhich one?\n" +
		"\n## Direct Upstream Results\n" +
		"\n### SHL-1 — Bench\n## Result\n\nWebGL wins.\n" +
		"\n### SHL-2 — Probe\n_(No ## Result recorded; see https://linear.app/i/SHL-2)_\n" +
		"\n## Completion & Handoff Rule\n" +
		"- Investigate and synthesize concrete findings, sources, and remaining uncertainties. Do NOT open a code PR.\n" +
		"- Record your concise (<10 lines) findings via `xk plan result SHL-3 -`, then exit cleanly."
	if got := BuildContextPacket(g, g.Issues[2]); got != want {
		t.Fatalf("BuildContextPacket =\n%q\nwant\n%q", got, want)
	}
}

func TestBuildContextPacketAsksForOptionsWhenADecisionWaits(t *testing.T) {
	const ask = "Recommendation: <Label>"
	tests := []struct {
		kind, dependent string
		want            bool
	}{
		{linear.KindResearch, linear.KindDecision, true},
		{linear.KindPrototype, linear.KindDecision, true},
		{linear.KindBuild, linear.KindDecision, false},
		{linear.KindResearch, linear.KindGate, false},
		{linear.KindResearch, linear.KindBuild, false},
	}
	for _, tc := range tests {
		g := packetGraph()
		g.Issues = []linear.Issue{
			{Identifier: "SHL-1", Kind: tc.kind, Blocks: []string{"SHL-2"}},
			{Identifier: "SHL-2", Kind: tc.dependent, BlockedBy: []string{"SHL-1"}},
		}
		if got := strings.Contains(BuildContextPacket(g, g.Issues[0]), ask); got != tc.want {
			t.Errorf("%s blocking %s: asks = %v, want %v", tc.kind, tc.dependent, got, tc.want)
		}
	}
}

func TestBuildContextPacketBuildUsesPlanPropose(t *testing.T) {
	g := packetGraph()
	build := linear.Issue{
		Identifier: "SHL-4",
		Title:      "Implement parser",
		Kind:       linear.KindBuild,
		Repo:       "hexokit",
		URL:        "https://linear.app/i/SHL-4",
	}
	pkt := BuildContextPacket(g, build)
	if !strings.Contains(pkt, "xk plan propose abc123def456 --parent SHL-4") {
		t.Fatalf("expected xk plan propose guidance in build packet:\n%s", pkt)
	}
	if strings.Contains(pkt, "xk plan issue create") {
		t.Fatalf("stale xk plan issue create reference in build packet:\n%s", pkt)
	}
	if strings.Contains(pkt, "Base branch:") {
		t.Fatalf("unexpected Base branch line when unset:\n%s", pkt)
	}

	g.Project.Policy.BaseBranch = "feat/unified-op"
	pktWithBase := BuildContextPacket(g, build)
	for _, want := range []string{
		"- Base branch: `feat/unified-op`",
		"gh pr create --base feat/unified-op",
		"fab status set-base-branch <change> feat/unified-op",
	} {
		if !strings.Contains(pktWithBase, want) {
			t.Fatalf("build packet missing %q:\n%s", want, pktWithBase)
		}
	}

	// Non-build issue includes Policy line but does not emit build PR base instructions.
	research := linear.Issue{Identifier: "SHL-5", Title: "Research", Kind: linear.KindResearch}
	resPkt := BuildContextPacket(g, research)
	if !strings.Contains(resPkt, "- Base branch: `feat/unified-op`") {
		t.Fatalf("research packet missing policy Base branch:\n%s", resPkt)
	}
	if strings.Contains(resPkt, "gh pr create --base") {
		t.Fatalf("research packet should not include PR base instructions:\n%s", resPkt)
	}
}
