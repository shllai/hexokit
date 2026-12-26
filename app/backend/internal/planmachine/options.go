package planmachine

import (
	"regexp"
	"slices"
	"strings"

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
	taskBoxRe        = regexp.MustCompile(`^\[[ xX]?\]\s*`)
	// labelEndRe is what may follow a label for a line to name it. A question
	// mark asks about the option, so it does not.
	labelEndRe = regexp.MustCompile(`^(?:[.,;:!]+(?:\s|$)|\s*[—–(]|\s+-\s|\s*$)`)
	// labelReasonRe is a reason after a label that is already marked elsewhere.
	labelReasonRe = regexp.MustCompile(`^\s+(?:because|since|due to)\b`)
	labelCutRe    = regexp.MustCompile(`[.,;:!?](?:\s|$)|[—–(]|\s-\s`)
	// openPlaceholderRe stands for a missing answer whatever follows it.
	openPlaceholderRe = regexp.MustCompile(`^(?:tb[acd]|undecided|(?:yet )?(?:to be|not|not yet) (?:decided|determined|confirmed)|no (?:clear |strong )?(?:recommendation|winner|preference))\b`)
	// barePlaceholderRe does so only alone: its words can be a real answer.
	barePlaceholderRe = regexp.MustCompile(`^(?:todo|none|none yet|n/?a|not yet|not sure|pending|unknown|[?.…-]*)$`)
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

// plainLabel is a label without emphasis marks, for comparison.
func plainLabel(s string) string {
	return strings.ToLower(strings.TrimSpace(strings.NewReplacer("*", "", "`", "", "__", "").Replace(s)))
}

// placeholderLine reports a recommendation that stands for a missing one: it
// opens as a placeholder, or has a bare one before its first punctuation.
func placeholderLine(text string) bool {
	text = plainLabel(text)
	if openPlaceholderRe.MatchString(text) {
		return true
	}
	if cut := labelCutRe.FindStringIndex(text); cut != nil {
		text = text[:cut[0]]
	}
	return barePlaceholderRe.MatchString(strings.TrimSpace(text))
}

// placeholderOption is placeholderLine for a list item, where a detail makes a
// bare word a real answer.
func placeholderOption(opt BlockerOption) bool {
	label := plainLabel(opt.Label)
	return openPlaceholderRe.MatchString(label) ||
		opt.Detail == "" && barePlaceholderRe.MatchString(strings.TrimRight(label, ".,;:!"))
}

// parseOption splits one item into its label (the bold lead, else the text
// before " — ") and detail. ok is false when no label or only a placeholder is
// left.
func parseOption(item, source string) (opt BlockerOption, ok bool) {
	opt.Source = source
	opt.Recommended = recommendedTagRe.MatchString(item)
	item = strings.TrimSpace(recommendedTagRe.ReplaceAllString(item, ""))
	item = taskBoxRe.ReplaceAllString(item, "")
	if m := boldLeadRe.FindStringSubmatch(item); m != nil {
		opt.Label, opt.Detail = m[1]+m[2], m[3]
	} else {
		opt.Label, opt.Detail, _ = strings.Cut(item, " — ")
	}
	opt.Label = strings.TrimSpace(strings.TrimRight(strings.Trim(strings.TrimSpace(opt.Label), "*_"), ":"))
	opt.Detail = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(opt.Detail), "—–-:"))
	return opt, opt.Label != "" && !placeholderOption(opt)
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

// recommendationLines is the text of every `Recommendation:` line that names one
// of options or says more than a placeholder.
func recommendationLines(markdown string, options []BlockerOption) []string {
	var out []string
	for _, line := range markdownLines(markdown) {
		if line.code {
			continue
		}
		if m := recommendationRe.FindStringSubmatch(line.text); m != nil {
			if text := strings.TrimSpace(m[1]); namedOption(options, text) >= 0 || !placeholderLine(text) {
				out = append(out, text)
			}
		}
	}
	return out
}

// recommendations is everything markdown itself recommends: the items marked in
// its options list, then its recommendation lines. A line that opens with the
// one marked label and a reason ("Ship both because it is cheap") repeats the
// mark. offered is what the card lists, from this text or another.
func recommendations(markdown string, offered []BlockerOption) []string {
	options := optionList(markdown, "")
	var out []string
	marked := -1
	for i, opt := range options {
		if opt.Recommended {
			out = append(out, opt.Label)
			marked = i
		}
	}
	for _, line := range recommendationLines(markdown, slices.Concat(options, offered)) {
		repeats := len(out) > 0 && namedOption(options, line) < 0 && openedOption(options, line, labelReasonRe) == marked
		if !repeats {
			out = append(out, line)
		}
	}
	return out
}

// namedOption is the index of the option a recommendation text names, or -1.
// The whole label must open the text and end at sentence punctuation or the end,
// so neither "Sidebar would be a mistake" nor "C# instead" names "Sidebar" or
// "C".
func namedOption(options []BlockerOption, text string) int {
	return openedOption(options, text, labelEndRe)
}

// openedOption is the index of the longest label that opens text and is followed
// by end, or -1.
func openedOption(options []BlockerOption, text string, end *regexp.Regexp) int {
	text = plainLabel(text)
	best, bestLen := -1, 0
	for i, opt := range options {
		label := plainLabel(opt.Label)
		rest, ok := strings.CutPrefix(text, label)
		if ok && label != "" && len(label) > bestLen && end.MatchString(rest) {
			best, bestLen = i, len(label)
		}
	}
	return best
}

// agreedOption is the option every text names, or -1 when there is no text, one
// names none of the options, or two name different ones.
func agreedOption(options []BlockerOption, texts []string) int {
	agreed := -1
	for n, text := range texts {
		i := namedOption(options, text)
		if i < 0 || (n > 0 && i != agreed) {
			return -1
		}
		agreed = i
	}
	return agreed
}

// settleRecommendation leaves at most one option recommended. The issue's own
// description decides for the options it supplies; otherwise the description's
// and every upstream Result's recommendations must agree. source indexes the
// text the options came from, the description being texts[0].
func settleRecommendation(options []BlockerOption, texts []string, source int) {
	said := recommendations(texts[0], options)
	if source != 0 || len(said) == 0 {
		for _, text := range texts[1:] {
			said = append(said, recommendations(text, options)...)
		}
	}
	for i := range options {
		options[i].Recommended = false
	}
	if i := agreedOption(options, said); i >= 0 {
		options[i].Recommended = true
	}
}

// lineOption is the single option the recommendation lines offer when no text
// lists any: the description's lines, else the upstream ones, all agreeing. Its
// detail says where it was recommended, but it is not marked: free text can be a
// hedge or a remark, so a human has to pick it.
func lineOption(keys, texts []string) (BlockerOption, bool) {
	var lines, sources []string
	for i, text := range texts {
		for _, line := range recommendationLines(text, nil) {
			lines, sources = append(lines, line), append(sources, keys[i])
		}
		if i == 0 && len(lines) > 0 {
			break
		}
	}
	if len(lines) == 0 {
		return BlockerOption{}, false
	}
	opt, ok := parseOption(lines[0], sources[0])
	if !ok {
		return BlockerOption{}, false
	}
	opt.Label = strings.TrimRight(opt.Label, ".!")
	if agreedOption([]BlockerOption{opt}, lines) < 0 {
		return BlockerOption{}, false
	}
	opt.Recommended = false
	opt.Detail = strings.TrimSuffix("Recommendation in "+opt.Source+" — "+opt.Detail, " — ")
	return opt, true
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
			settleRecommendation(options, texts, i)
			return options
		}
	}
	if opt, ok := lineOption(keys, texts); ok {
		return []BlockerOption{opt}
	}
	if iss.Kind == linear.KindGate {
		return []BlockerOption{{Label: gateApproval, Source: iss.Identifier}}
	}
	return []BlockerOption{}
}
