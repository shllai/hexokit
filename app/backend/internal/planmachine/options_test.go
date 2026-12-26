package planmachine

import (
	"fmt"
	"slices"
	"strings"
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
			want:        []BlockerOption{{Label: "Ship both", Detail: "Recommendation in SHL-2 — badges stay, Cmd+K jumps", Source: "SHL-2"}},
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

func TestBlockerRecommendationStaysSilentWhenUnsure(t *testing.T) {
	const listed = "## Options\n- Ship both\n- Sidebar only\n"
	const marked = "## Options\n- Ship both (recommended)\n- Sidebar only\n"
	both := []string{"Ship both", "Sidebar only"}
	const none = "## Options\n- **None** — keep it\n- **Redis** — fast\n\nRecommendation: None"
	noneLabels := []string{"None", "Redis"}
	tests := []struct {
		name        string
		description string
		upstream    []string
		labels      []string
		recommended string
	}{
		{name: "placeholder line", description: "Recommendation: TBD"},
		{name: "none line", description: "Recommendation: none."},
		{name: "n/a line with a reason", description: "**Recommendation:** N/A — waiting on data"},
		{name: "placeholder items", description: "## Options\n- TBD\n- none\n- n/a\n"},
		{name: "label followed by a symbol", description: "## Options\n- C\n- Go\n\nRecommendation: C# instead", labels: []string{"C", "Go"}},
		{name: "label asked as a question", description: listed + "\nRecommendation: Sidebar only? No. Ship both.", labels: both},
		{name: "mark against a line", description: marked + "\nRecommendation: Sidebar only", labels: both},
		{name: "mark against an unknown line", description: marked + "\nRecommendation: drop the feature", labels: both},
		{name: "two lines", description: listed + "\nRecommendation: Ship both\nRecommendation: Sidebar only", labels: both},
		{name: "two upstream lines", description: listed, upstream: []string{"Recommendation: Ship both", "Recommendation: Sidebar only"}, labels: both},
		{name: "two upstream lists", upstream: []string{marked, "## Options\n- Sidebar only (recommended)\n"}, labels: both},
		{name: "two upstream lines without a list", upstream: []string{"Recommendation: Redis", "Recommendation: SQLite"}},
		{name: "two own lines without a list", description: "Recommendation: Redis\nRecommendation: SQLite"},
		{name: "upstream lines that agree", description: listed, upstream: []string{"Recommendation: Ship both.", "Recommendation: ship both, it is cheap"}, labels: both, recommended: "Ship both"},
		{name: "mark and line that agree", description: marked + "\nRecommendation: Ship both — cheap", labels: both, recommended: "Ship both"},
		{name: "own mark over upstream", description: marked, upstream: []string{"Recommendation: Sidebar only"}, labels: both, recommended: "Ship both"},
		{name: "own line without a list", description: "Recommendation: Redis.", upstream: []string{"Recommendation: SQLite"}, labels: []string{"Redis"}},
		{name: "placeholder with a reason", description: "Recommendation: TBD after the spike"},
		{name: "pending placeholder", description: "Recommendation: TBD pending benchmarks"},
		{name: "none yet", description: "Recommendation: no recommendation yet"},
		{name: "not decided", description: "Recommendation: not decided"},
		{name: "to be decided", description: "Recommendation: to be decided after the spike"},
		{name: "no winner", description: "Recommendation: No clear winner"},
		{name: "placeholder item with a reason", description: "## Options\n- TBD after the spike\n- Ship both\n", labels: []string{"Ship both"}},
		{name: "ambiguous words with a detail", description: "## Options\n- **None** — keep it as is\n- Not yet — wait for Q2\n- Pending\n", labels: []string{"None", "Not yet"}},
		{name: "mark and a line with a reason", description: marked + "\nRecommendation: Ship both because it is cheap", labels: both, recommended: "Ship both"},
		{name: "mark against a line that starts alike", description: marked + "\nRecommendation: Ship both would be a mistake", labels: both},
		{name: "mark against an either-or line", description: marked + "\nRecommendation: Ship both or Sidebar only", labels: both},
		{name: "line naming an option called None", description: none, labels: noneLabels, recommended: "None"},
		{name: "mark against an option called None", description: strings.Replace(none, "fast", "fast (recommended)", 1), labels: noneLabels},
		{name: "upstream lines, one naming None", description: "## Options\n- **None** — keep it\n- **Redis** — fast\n", upstream: []string{"Recommendation: None", "Recommendation: Redis"}, labels: noneLabels},
		{name: "none yet beside an option called None", description: none + " yet", labels: noneLabels},
		{name: "mark and a longer label", description: "## Options\n- Sidebar (recommended)\n- Sidebar only\n\nRecommendation: Sidebar only because it is cheap", labels: []string{"Sidebar", "Sidebar only"}},
		{name: "two marks and a line with a reason", description: "## Options\n- Ship both (recommended)\n- Sidebar only (recommended)\n\nRecommendation: Ship both because it is cheap", labels: both},
		{name: "task list", description: "## Options\n- [ ] Ship both\n- [x] Sidebar only\n\nRecommendation: Ship both", labels: both, recommended: "Ship both"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			iss := planIssue("SHL-9", linear.KindDecision, linear.StateReady, func(i *linear.Issue) { i.Description = tc.description })
			var upstream []UpstreamResult
			for n, text := range tc.upstream {
				upstream = append(upstream, upstreamText(fmt.Sprintf("SHL-%d", n+1), text))
			}
			var labels []string
			recommended := ""
			for _, opt := range blockerOptions(iss, upstream) {
				labels = append(labels, opt.Label)
				if opt.Recommended {
					recommended += opt.Label
				}
			}
			if !slices.Equal(labels, tc.labels) || recommended != tc.recommended {
				t.Fatalf("labels = %q recommended = %q, want %q and %q", labels, recommended, tc.labels, tc.recommended)
			}
		})
	}
}
