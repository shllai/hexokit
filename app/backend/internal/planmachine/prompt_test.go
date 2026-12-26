package planmachine

import (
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
