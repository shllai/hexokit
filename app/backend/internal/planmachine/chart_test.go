package planmachine

import (
	"strings"
	"testing"
	"unicode/utf8"

	"hexokit/internal/linear"
	"hexokit/internal/riff"
	"hexokit/internal/shellq"
)

func TestBuildChartPacketContent(t *testing.T) {
	g := packetGraph()
	g.Issues[1].Result = &linear.ResultRecord{Body: "## Result\n\nCanvas is too slow."}
	got := BuildChartPacket(g, g.Issues[2])

	last := -1
	for _, part := range []string{
		"## Project Map", "* SHL-0: yes",
		"## Issue Brief: SHL-3 — Pick renderer", "Which one?",
		"## Direct Upstream Results", "WebGL wins.", "Canvas is too slow.",
		"## Chart Rule", "Run `xk skill plan`", "Record nothing until the human explicitly confirms",
		"xk plan result SHL-3", "xk plan map update --decision SHL-3 --gist", "xk plan issue state SHL-3 Done",
	} {
		at := strings.Index(got, part)
		if at <= last {
			t.Fatalf("packet missing or out of order: %q\n%s", part, got)
		}
		last = at
	}
	if strings.Contains(got, "Shortened") || strings.Contains(got, "Completion & Handoff Rule") {
		t.Errorf("unexpected section in a small packet:\n%s", got)
	}

	gate := g.Issues[2]
	gate.Kind = linear.KindGate
	if p := BuildChartPacket(g, gate); strings.Contains(p, "map update") || !strings.Contains(p, "issue state SHL-3 Done") {
		t.Errorf("gate rule must record Done without a map update:\n%s", p)
	}
	build := g.Issues[2]
	build.Kind = linear.KindBuild
	if p := BuildChartPacket(g, build); strings.Contains(p, "issue state SHL-3 Done") || !strings.Contains(p, "Do not move SHL-3 to Done") {
		t.Errorf("a build must not be completed from a chart tab:\n%s", p)
	}
}

func TestBuildChartPacketCap(t *testing.T) {
	huge := func(unit string) string { return strings.Repeat(unit, 40_000/len(unit)) }
	tests := []struct {
		name string
		edit func(g *linear.PlanGraph)
		want []string
	}{
		{
			name: "oversized map",
			edit: func(g *linear.PlanGraph) { g.Project.Content = huge("map line\n") },
			want: []string{"xk plan show abc123def456 --json", "Which one?", "WebGL wins."},
		},
		{
			name: "every body oversized, apostrophes and multibyte runes",
			edit: func(g *linear.PlanGraph) {
				g.Project.Content = huge("it's ünïcode 🚀\n")
				g.Issues[2].Description = huge("don't\n")
				g.Issues[0].Result = &linear.ResultRecord{Body: huge("'")}
			},
			want: []string{"xk plan issue show SHL-1 --json", "xk plan issue show SHL-3 --json"},
		},
		{
			name: "headings alone overflow",
			edit: func(g *linear.PlanGraph) {
				for range 3 {
					g.Issues[0].Title += huge("long title ")
				}
			},
			want: []string{"Shortened"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := packetGraph()
			tc.edit(g)
			original := g.Issues[0].Result.Body
			got := BuildChartPacket(g, g.Issues[2])
			if g.Issues[0].Result.Body != original {
				t.Fatal("BuildChartPacket modified the graph")
			}
			if size := quotedSize(got); size > MaxChartPacketBytes {
				t.Fatalf("quoted size = %d, cap %d", size, MaxChartPacketBytes)
			}
			if !utf8.ValidString(got) {
				t.Fatal("packet split a rune")
			}
			if !strings.HasSuffix(got, "`xk plan issue state SHL-3 Done`") {
				t.Fatalf("confirmation rule was cut: …%s", got[max(0, len(got)-300):])
			}
			for _, part := range tc.want {
				if !strings.Contains(got, part) {
					t.Errorf("packet lacks %q", part)
				}
			}
		})
	}
}

// The size model must match what riff actually puts on the command line.
func TestQuotedSizeMatchesRiffComposition(t *testing.T) {
	s := strings.Repeat("it's a 'test' ", 200)
	if got, want := quotedSize(s), len(shellq.Quote(shellq.Quote(s)))-len(shellq.Quote(shellq.Quote(""))); got != want {
		t.Fatalf("quotedSize = %d, double quoting adds %d", got, want)
	}
	cmd := riff.SkillPaneCommand("claude --", riff.StartPrompt(""), s)
	if overhead := len(cmd) - quotedSize(s); overhead < 0 || overhead > 256 {
		t.Fatalf("composed command = %d bytes, quotedSize = %d", len(cmd), quotedSize(s))
	}
}
