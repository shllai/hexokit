package planmachine

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"hexokit/internal/inject"
	"hexokit/internal/linear"
)

// MaxChartPacketBytes bounds a chart packet as riff puts it on the tmux command
// line (quoted twice, see quotedSize). The pinned tmux rejects a new-window
// command payload above 16309 bytes; the rest is left for the launcher, its
// flags and the window arguments.
const MaxChartPacketBytes = 12 * 1024

// quotedQuoteOverhead is the extra bytes one apostrophe costs after two rounds
// of POSIX single-quoting.
const quotedQuoteOverhead = 12

func quotedSize(s string) int {
	return len(s) + quotedQuoteOverhead*strings.Count(s, "'")
}

// cutQuoted returns the longest prefix of whole runes whose quotedSize fits
// budget.
func cutQuoted(s string, budget int) string {
	used := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		used += size
		if r == '\'' {
			used += quotedQuoteOverhead
		}
		if used > budget {
			return s[:i]
		}
		i += size
	}
	return s
}

// chartBlock is one shortenable body of the packet and the note that says
// where to read the rest.
type chartBlock struct {
	text *string
	note string
}

func shortenedNote(command string) string {
	return "\n_(Shortened; read the rest with `" + command + "`.)_"
}

// shortenBlocks cuts the largest blocks until their quotedSize sum fits budget.
// A block smaller than an even share keeps everything and leaves the rest of
// its share to the larger ones.
func shortenBlocks(blocks []chartBlock, budget int) {
	for _, blk := range blocks {
		budget -= quotedSize(blk.note)
	}
	order := slices.Clone(blocks)
	slices.SortStableFunc(order, func(a, b chartBlock) int { return quotedSize(*a.text) - quotedSize(*b.text) })
	for i, blk := range order {
		share := max(budget, 0) / (len(order) - i)
		if size := quotedSize(*blk.text); size <= share {
			budget -= size
			continue
		}
		*blk.text = cutQuoted(*blk.text, share) + blk.note
		budget -= share
	}
}

// BuildChartPacket assembles the prompt for a tab that works a plan issue out
// with the human: the Project Map, the issue brief, the direct upstream
// `## Result`s, and the rule that nothing is recorded before the human
// confirms. Long bodies are shortened to fit MaxChartPacketBytes; the rule is
// never cut.
func BuildChartPacket(g *linear.PlanGraph, iss linear.Issue) string {
	content := strings.TrimSpace(g.Project.Content)
	deps := directUpstream(g, iss)
	for i := range deps {
		if deps[i].Result != nil {
			result := *deps[i].Result
			deps[i].Result = &result
		}
	}
	render := func() string {
		var b strings.Builder
		fmt.Fprintf(&b, "# Chart: %s — %s (%s)\n", iss.Identifier, g.Project.Name, g.Project.SlugID)
		if content != "" {
			fmt.Fprintf(&b, "\n## Project Map\n%s\n", content)
		}
		writeIssueBrief(&b, iss)
		writeUpstreamResults(&b, iss, deps)
		return inject.Sanitize(b.String())
	}
	rule := chartRule(iss)

	head := render()
	if quotedSize(head)+quotedSize(rule) > MaxChartPacketBytes {
		readIssue := func(key string) string { return shortenedNote("xk plan issue show " + key + " --json") }
		blocks := []chartBlock{
			{text: &content, note: shortenedNote("xk plan show " + g.Project.SlugID + " --json")},
			{text: &iss.Description, note: readIssue(iss.Identifier)},
		}
		for i := range deps {
			if deps[i].Result != nil {
				blocks = append(blocks, chartBlock{text: &deps[i].Result.Body, note: readIssue(deps[i].Identifier)})
			}
		}
		fixed := quotedSize(head) + quotedSize(rule)
		for _, blk := range blocks {
			fixed -= quotedSize(*blk.text)
		}
		shortenBlocks(blocks, MaxChartPacketBytes-fixed)
		head = render()
	}
	// Headings alone can overflow on a plan with very many blockers.
	if over := quotedSize(head) + quotedSize(rule) - MaxChartPacketBytes; over > 0 {
		note := shortenedNote("xk plan issue show " + iss.Identifier + " --json")
		head = cutQuoted(head, MaxChartPacketBytes-quotedSize(rule)-quotedSize(note)) + note + "\n"
	}
	return strings.TrimSpace(head + rule)
}

// chartRule is the closing instruction. Only a human-owned issue may be moved
// to Done from the tab: AI-owned kinds complete on their own evidence.
func chartRule(iss linear.Issue) string {
	var b strings.Builder
	key := iss.Identifier
	fmt.Fprintf(&b, "\n## Chart Rule\n")
	fmt.Fprintf(&b, "- Run `xk skill plan` for the full Plan Machine workflow (options format, fog graduation via `xk plan propose`, and CLI reference).\n")
	fmt.Fprintf(&b, "- Explore the options with the human, recommend one, and draft the `## Result`.\n")
	fmt.Fprintf(&b, "- Record nothing until the human explicitly confirms: no `xk plan` write and no Linear edit.\n")
	fmt.Fprintf(&b, "- After confirmation run:\n")
	fmt.Fprintf(&b, "  - `xk plan result %s \"<result>\"`\n", key)
	if iss.Kind == linear.KindDecision {
		fmt.Fprintf(&b, "  - `xk plan map update --decision %s --gist \"<one line>\"`\n", key)
	}
	if linear.ActorForKind(iss.Kind) == linear.ActorAI {
		fmt.Fprintf(&b, "- Do not move %s to Done: a `%s` issue completes only on its own evidence.\n", key, iss.Kind)
	} else {
		fmt.Fprintf(&b, "  - `xk plan issue state %s Done`\n", key)
	}
	return b.String()
}
