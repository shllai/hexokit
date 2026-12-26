package planmachine

import (
	"slices"
	"testing"

	"hexokit/internal/linear"
)

func TestBlockerQuestion(t *testing.T) {
	tests := []struct {
		name, description, want string
	}{
		{"section", "Context.\n\n## Question\nWhich model?\n\n## Options\n- A\n", "Which model?"},
		{"deeper heading", "### Question\nWhich?\n#### Note\nkept\n### Other\nno", "Which?\n#### Note\nkept"},
		{"whole description", "  Pick one.\n", "Pick one."},
		{"empty section", "## Question\n\n## Options\n- A", "## Question\n\n## Options\n- A"},
		{"title", "", "Title SHL-9"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			iss := planIssue("SHL-9", linear.KindDecision, linear.StateReady, func(i *linear.Issue) { i.Description = tc.description })
			if got := blockerQuestion(iss); got != tc.want {
				t.Fatalf("question = %q, want %q", got, tc.want)
			}
		})
	}
}

func upstreamText(key, result string) UpstreamResult {
	return UpstreamResult{Key: key, Result: result}
}

func TestBlockerOptions(t *testing.T) {
	own := "SHL-9"
	ship := BlockerOption{Label: "Ship both", Detail: "badges stay, Cmd+K jumps", Source: own}
	sidebar := BlockerOption{Label: "Sidebar only", Detail: "simpler to maintain", Source: own}
	recommended := func(o BlockerOption) BlockerOption { o.Recommended = true; return o }
	from := func(o BlockerOption, key string) BlockerOption { o.Source = key; return o }

	tests := []struct {
		name        string
		kind        string
		description string
		upstream    []UpstreamResult
		want        []BlockerOption
	}{
		{
			name:        "own list with a mark",
			description: "## Options\n- **Ship both** — badges stay, Cmd+K jumps (recommended)\n- Sidebar only — simpler to maintain\n",
			want:        []BlockerOption{recommended(ship), sidebar},
		},
		{
			name:        "linear list markers, nesting and continuation",
			description: "### Options\n\n* **Ship both**: badges stay,\n  Cmd+K jumps\n  * nested detail\n\n* Sidebar only — simpler to maintain\n\nTrailing prose.\n\n## Notes\n- not an option\n",
			want:        []BlockerOption{ship, sidebar},
		},
		{
			name:        "numbered list and fenced code",
			description: "```\n## Options\n- quoted\n```\n## Options\n1. Ship both — badges stay, Cmd+K jumps\n2) Sidebar only — simpler to maintain\n```\n- quoted\n```\n",
			want:        []BlockerOption{ship, sidebar},
		},
		{
			name:        "recommendation line names a label",
			description: "## Options\n- Sidebar — the old one\n- Sidebar only — simpler\n\n**Recommendation:** Sidebar only.\n",
			want: []BlockerOption{
				{Label: "Sidebar", Detail: "the old one", Source: own},
				{Label: "Sidebar only", Detail: "simpler", Recommended: true, Source: own},
			},
		},
		{
			name:        "recommendation that argues against a label marks none",
			description: "## Options\n- Sidebar only — simpler to maintain\n\nRecommendation: Sidebar only would be a mistake\n",
			want:        []BlockerOption{sidebar},
		},
		{
			name:        "two marks contradict",
			description: "## Options\n- Ship both — badges stay, Cmd+K jumps (recommended)\n- Sidebar only — simpler to maintain (recommended)\n",
			want:        []BlockerOption{ship, sidebar},
		},
		{
			name:        "upstream list when the description has none",
			description: "Which?",
			upstream: []UpstreamResult{
				upstreamText("SHL-1", "## Result\n\nNothing to choose."),
				upstreamText("SHL-2", "## Result\n\n## Options\n- Ship both — badges stay, Cmd+K jumps (recommended)\n- Sidebar only — simpler to maintain\n"),
			},
			want: []BlockerOption{recommended(from(ship, "SHL-2")), from(sidebar, "SHL-2")},
		},
		{
			name:        "own list recommended by an upstream line",
			description: "## Options\n- Ship both — badges stay, Cmd+K jumps\n- Sidebar only — simpler to maintain\n",
			upstream:    []UpstreamResult{upstreamText("SHL-2", "## Result\n\n- Recommended: Ship both, it is cheap.")},
			want:        []BlockerOption{recommended(ship), sidebar},
		},
		{
			name:        "recommendation line alone",
			description: "Which?",
			upstream:    []UpstreamResult{upstreamText("SHL-2", "## Result\n\n* **Recommendation**: **Ship both** — badges stay, Cmd+K jumps")},
			want:        []BlockerOption{recommended(from(ship, "SHL-2"))},
		},
		{
			name:        "gate with nothing",
			kind:        linear.KindGate,
			description: "Sign off the release.",
			want:        []BlockerOption{{Label: "Approve", Source: own}},
		},
		{name: "decision with nothing", description: "Which?", want: []BlockerOption{}},
		{name: "options heading without a list", description: "## Options\nWe have some ideas.\n", want: []BlockerOption{}},
		{name: "empty items and empty recommendation", description: "## Options\n- \n- ** **\n\nRecommendation:\n", want: []BlockerOption{}},
		{name: "unclosed fence", description: "```\n## Options\n- quoted\nRecommendation: quoted", want: []BlockerOption{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			kind := tc.kind
			if kind == "" {
				kind = linear.KindDecision
			}
			iss := planIssue(own, kind, linear.StateReady, func(i *linear.Issue) { i.Description = tc.description })
			got := blockerOptions(iss, tc.upstream)
			if got == nil || !slices.Equal(got, tc.want) {
				t.Fatalf("options = %+v, want %+v", got, tc.want)
			}
		})
	}
}
