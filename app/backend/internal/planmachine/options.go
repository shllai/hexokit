package planmachine

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"hexokit/internal/linear"
)

// gateApproval is the only option of a gate that names none. It is not marked
// recommended: nobody recommended it, and a preselected approval is one key
// away from releasing gated work.
const gateApproval = "Approve"

var (
	headingRe        = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.*?)[\s#]*$`)
	fenceRe          = regexp.MustCompile("^ {0,3}(```|~~~)")
	listItemRe       = regexp.MustCompile(`^(\s*)(?:[-*+]|\d{1,9}[.)])\s+(.*)$`)
	recommendationRe = regexp.MustCompile(`(?i)^\s*(?:(?:[-*+]|\d{1,9}[.)])\s+)?(?:\*\*|__)?\s*(?:recommendation|recommended)\s*(?:\*\*|__)?\s*:\s*(?:(?:\*\*|__)\s+)?(.+)$`)
	recommendedTagRe = regexp.MustCompile(`(?i)\s*[*_]{0,2}\(\s*recommended\s*\)[*_]{0,2}`)
	boldLeadRe       = regexp.MustCompile(`^(?:\*\*(.+?)\*\*|__(.+?)__)(.*)$`)
)

type markdownLine struct {
	text string
	// code marks a line of a fenced block, its fences included. Such a line is
	// quoted text: no heading, list item or recommendation is read from it.
	code bool
}

func markdownLines(markdown string) []markdownLine {
	raw := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	out := make([]markdownLine, len(raw))
	fence := ""
	for i, text := range raw {
		m := fenceRe.FindStringSubmatch(text)
		out[i] = markdownLine{text: text, code: fence != "" || m != nil}
		switch {
		case m == nil:
		case fence == "":
			fence = m[1]
		case fence == m[1]:
			fence = ""
		}
	}
	return out
}

// sectionLines returns the lines under the first heading named name, at any
// level, up to the next heading of that level or higher.
func sectionLines(markdown, name string) []markdownLine {
	var out []markdownLine
	level := 0
	for _, line := range markdownLines(markdown) {
		var heading []string
		if !line.code {
			heading = headingRe.FindStringSubmatch(line.text)
		}
		switch {
		case level == 0:
			if heading != nil && strings.EqualFold(strings.TrimSuffix(heading[2], ":"), name) {
				level = len(heading[1])
			}
		case heading != nil && len(heading[1]) <= level:
			return out
		default:
			out = append(out, line)
		}
	}
	return out
}

// markdownSection is the trimmed body of the section named name, or "".
func markdownSection(markdown, name string) string {
	var b strings.Builder
	for _, line := range sectionLines(markdown, name) {
		b.WriteString(line.text)
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

// topLevelItems returns the text of each outermost list item, with its indented
// continuation lines joined on. Nested items are left out.
func topLevelItems(lines []markdownLine) []string {
	var items []string
	indent, open := -1, false
	for _, line := range lines {
		if line.code {
			open = false
			continue
		}
		if m := listItemRe.FindStringSubmatch(line.text); m != nil {
			if indent < 0 {
				indent = len(m[1])
			}
			open = len(m[1]) <= indent
			if open {
				items = append(items, strings.TrimSpace(m[2]))
			}
			continue
		}
		continuation := strings.TrimLeft(line.text, " \t")
		switch {
		case continuation == "":
		case open && len(continuation) < len(line.text):
			items[len(items)-1] += " " + strings.TrimSpace(continuation)
		default:
			open = false
		}
	}
	return items
}

// parseOption splits one item into its label (the bold lead, else the text
// before " — ") and detail. ok is false when no label is left.
func parseOption(item, source string) (opt BlockerOption, ok bool) {
	opt.Source = source
	opt.Recommended = recommendedTagRe.MatchString(item)
	item = strings.TrimSpace(recommendedTagRe.ReplaceAllString(item, ""))
	if m := boldLeadRe.FindStringSubmatch(item); m != nil {
		opt.Label, opt.Detail = m[1]+m[2], m[3]
	} else {
		opt.Label, opt.Detail, _ = strings.Cut(item, " — ")
	}
	opt.Label = strings.TrimSpace(strings.TrimRight(strings.Trim(strings.TrimSpace(opt.Label), "*_"), ":"))
	opt.Detail = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(opt.Detail), "—–-:"))
	return opt, opt.Label != ""
}

// optionList reads the `## Options` section of markdown.
func optionList(markdown, source string) []BlockerOption {
	out := []BlockerOption{}
	seen := map[string]bool{}
	for _, item := range topLevelItems(sectionLines(markdown, "options")) {
		opt, ok := parseOption(item, source)
		if !ok || seen[strings.ToLower(opt.Label)] {
			continue
		}
		seen[strings.ToLower(opt.Label)] = true
		out = append(out, opt)
	}
	return out
}

// recommendationLine is the text of the first `Recommendation:` line, or "".
func recommendationLine(markdown string) string {
	for _, line := range markdownLines(markdown) {
		if line.code {
			continue
		}
		if m := recommendationRe.FindStringSubmatch(line.text); m != nil {
			return strings.TrimSpace(m[1])
		}
	}
	return ""
}

// namedOption is the index of the option a recommendation text names, or -1.
// The label must open the text and end at punctuation, so "Sidebar would be a
// mistake" names nothing. The longest such label wins.
func namedOption(options []BlockerOption, text string) int {
	plain := func(s string) string {
		return strings.ToLower(strings.TrimSpace(strings.NewReplacer("*", "", "`", "", "__", "").Replace(s)))
	}
	text = plain(text)
	best, bestLen := -1, 0
	for i, opt := range options {
		label := plain(opt.Label)
		rest, ok := strings.CutPrefix(text, label)
		if !ok || label == "" || len(label) <= bestLen {
			continue
		}
		rest = strings.TrimSpace(rest)
		if r, _ := utf8.DecodeRuneInString(rest); rest == "" || unicode.IsPunct(r) {
			best, bestLen = i, len(label)
		}
	}
	return best
}

// settleRecommendation leaves at most one option recommended. Items marked
// "(recommended)" win; two marks contradict each other and mark none. Without a
// mark, the first recommendation line that names an option decides.
func settleRecommendation(options []BlockerOption, texts []string) {
	marked := 0
	for _, opt := range options {
		if opt.Recommended {
			marked++
		}
	}
	if marked == 1 {
		return
	}
	for i := range options {
		options[i].Recommended = false
	}
	if marked > 1 {
		return
	}
	for _, text := range texts {
		if i := namedOption(options, recommendationLine(text)); i >= 0 {
			options[i].Recommended = true
			return
		}
	}
}

// blockerOptions reads the answers an issue already offers, first match wins:
// its own `## Options`, an upstream Result's, a recommendation line, then the
// approval of a gate.
func blockerOptions(iss linear.Issue, upstream []UpstreamResult) []BlockerOption {
	keys := []string{iss.Identifier}
	texts := []string{iss.Description}
	for _, up := range upstream {
		keys = append(keys, up.Key)
		texts = append(texts, up.Result)
	}
	for i, text := range texts {
		if options := optionList(text, keys[i]); len(options) > 0 {
			settleRecommendation(options, texts)
			return options
		}
	}
	for i, text := range texts {
		if opt, ok := parseOption(recommendationLine(text), keys[i]); ok {
			opt.Recommended = true
			return []BlockerOption{opt}
		}
	}
	if iss.Kind == linear.KindGate {
		return []BlockerOption{{Label: gateApproval, Source: iss.Identifier}}
	}
	return []BlockerOption{}
}
