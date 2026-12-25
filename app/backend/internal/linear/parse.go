package linear

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// DefaultPolicy returns Plan Machine's safe defaults when a Project.content
// omits fields.
func DefaultPolicy() ProjectPolicy {
	return ProjectPolicy{
		Authority: AuthorityBuild,
		MergeMode: MergeModeCherryPickLadder,
		ReviewCap: DefaultReviewCap,
	}
}

var (
	policyLineRe = regexp.MustCompile(`(?i)^\s*[-*]\s*\*{0,2}([a-z_]+)\s*:?\*{0,2}\s*:?\s*(.+)$`)
	backtickRe   = regexp.MustCompile("`([^`]+)`")
	projectURLRe = regexp.MustCompile(`/project/(?:[^/]+-)?([a-f0-9]{12})(?:/|$)`)
)

// ExtractProjectSlug resolves a Linear project URL, bare slugId, or UUID into
// the identifier string used to look up the project.
func ExtractProjectSlug(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		if u, err := url.Parse(s); err == nil {
			if m := projectURLRe.FindStringSubmatch(u.Path); len(m) == 2 {
				return m[1]
			}
		}
	}
	if m := projectURLRe.FindStringSubmatch(s); len(m) == 2 {
		return m[1]
	}
	return s
}

// ParseProjectPolicy extracts Policy (or legacy Defaults) keys from
// Project.content Markdown. Unknown or missing fields keep DefaultPolicy().
func ParseProjectPolicy(content string) ProjectPolicy {
	pol := DefaultPolicy()
	if strings.TrimSpace(content) == "" {
		return pol
	}

	inSection := false
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "## ") {
			heading := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "## ")))
			inSection = heading == "policy" || heading == "defaults"
			continue
		}
		if !inSection || line == "" {
			continue
		}
		m := policyLineRe.FindStringSubmatch(rawLine)
		if len(m) != 3 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(m[1]))
		val := extractFirstToken(m[2])
		switch key {
		case "authority":
			switch strings.ToLower(val) {
			case AuthorityExplore, AuthorityBuild, AuthorityDeliver:
				pol.Authority = strings.ToLower(val)
			}
		case "merge_mode":
			switch strings.ToLower(val) {
			case MergeModeCherryPickLadder, MergeModeStackedPRs, MergeModeMergeAuto, MergeModeIntegrationBranch, MergeModePlain:
				pol.MergeMode = strings.ToLower(val)
			}
		case "review_cap":
			if n, err := strconv.Atoi(val); err == nil && n >= 0 {
				pol.ReviewCap = n
			}
		case "default_repo":
			pol.DefaultRepo = val
		}
	}
	return pol
}

func extractFirstToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if m := backtickRe.FindStringSubmatch(trimmed); len(m) == 2 {
		return strings.TrimSpace(m[1])
	}
	// Strip parenthetical commentary and take first whitespace token.
	if idx := strings.Index(trimmed, "("); idx > 0 {
		trimmed = strings.TrimSpace(trimmed[:idx])
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return ""
	}
	return strings.Trim(fields[0], "`\"'")
}

// CanonicalState maps Linear workflow state names + types to Plan Machine's
// canonical state vocabulary. Standard Linear `Todo` maps to `Ready`.
func CanonicalState(stateName, stateType string) string {
	switch strings.ToLower(strings.TrimSpace(stateName)) {
	case "backlog":
		return StateBacklog
	case "todo", "ready":
		return StateReady
	case "needs input", "needs-input":
		return StateNeedsInput
	case "in progress":
		return StateInProgress
	case "in review":
		return StateInReview
	case "done":
		return StateDone
	case "canceled", "cancelled":
		return StateCanceled
	case "duplicate":
		return StateDuplicate
	}
	switch strings.ToLower(strings.TrimSpace(stateType)) {
	case "backlog":
		return StateBacklog
	case "unstarted":
		return StateReady
	case "started":
		return StateInProgress
	case "completed":
		return StateDone
	case "canceled", "duplicate":
		return StateCanceled
	}
	return strings.TrimSpace(stateName)
}

// ActorForKind returns the single owner ("ai" or "human") for a Plan Machine
// issue kind, or "" for an unknown/unset kind.
func ActorForKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case KindBuild, KindResearch, KindPrototype:
		return ActorAI
	case KindDecision, KindGate:
		return ActorHuman
	default:
		return ""
	}
}

// ExtractResult finds the most recent comment starting with `## Result`
// (case-insensitive) and computes a deterministic SHA-256 hash of its
// normalized body for downstream drift detection.
func ExtractResult(comments []Comment) *ResultRecord {
	var best *Comment
	for i := range comments {
		c := &comments[i]
		if !isResultComment(c.Body) {
			continue
		}
		if best == nil || c.UpdatedAt.After(best.UpdatedAt) || (c.UpdatedAt.Equal(best.UpdatedAt) && c.CreatedAt.After(best.CreatedAt)) {
			best = c
		}
	}
	if best == nil {
		return nil
	}
	normalized := normalizeResultBody(best.Body)
	sum := sha256.Sum256([]byte(normalized))
	ts := best.UpdatedAt
	if ts.IsZero() {
		ts = best.CreatedAt
	}
	return &ResultRecord{
		CommentID: best.ID,
		Body:      normalized,
		Hash:      hex.EncodeToString(sum[:]),
		UpdatedAt: ts,
	}
}

func isResultComment(body string) bool {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" {
		return false
	}
	firstLine, _, _ := strings.Cut(trimmed, "\n")
	firstLine = strings.TrimSpace(firstLine)
	return strings.EqualFold(firstLine, "## result") || strings.HasPrefix(strings.ToLower(firstLine), "## result ")
}

func normalizeResultBody(body string) string {
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(body), "\r\n", "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	return strings.Join(lines, "\n")
}

// FormatResultComment formats a summary as a canonical `## Result` comment
// without double-prefixing if the caller already included the heading.
func FormatResultComment(summary string) string {
	trimmed := strings.TrimSpace(summary)
	if isResultComment(trimmed) {
		return normalizeResultBody(trimmed)
	}
	return "## Result\n\n" + normalizeResultBody(trimmed)
}

// AppendDecisionToMap inserts or replaces a bullet for issueKey under
// `## Decisions So Far` in Project.content, creating the section if absent.
func AppendDecisionToMap(content, issueKey, title, issueURL, gist string) string {
	key := strings.TrimSpace(issueKey)
	gist = strings.TrimSpace(gist)
	label := key
	if strings.TrimSpace(title) != "" {
		label = fmt.Sprintf("%s: %s", key, strings.TrimSpace(title))
	}
	var bullet string
	if strings.TrimSpace(issueURL) != "" {
		bullet = fmt.Sprintf("* [%s](%s): %s", label, strings.TrimSpace(issueURL), gist)
	} else {
		bullet = fmt.Sprintf("* %s: %s", label, gist)
	}

	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	secStart := -1
	secEnd := len(lines)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "## ") {
			if secStart == -1 && strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(t, "## ")), "decisions so far") {
				secStart = i
				continue
			}
			if secStart != -1 {
				secEnd = i
				break
			}
		}
	}

	if secStart == -1 {
		base := strings.TrimRight(normalized, "\n")
		if base == "" {
			return "## Decisions So Far\n\n" + bullet + "\n"
		}
		return base + "\n\n## Decisions So Far\n\n" + bullet + "\n"
	}

	// Replace existing bullet for the same issueKey if present.
	keyToken := "[" + key + ":"
	keyAlt := "[" + key + "]"
	for i := secStart + 1; i < secEnd; i++ {
		t := strings.TrimSpace(lines[i])
		if (strings.HasPrefix(t, "* ") || strings.HasPrefix(t, "- ")) &&
			(strings.Contains(t, keyToken) || strings.Contains(t, keyAlt) || strings.HasPrefix(t, "* "+key+":") || strings.HasPrefix(t, "- "+key+":")) {
			lines[i] = bullet
			return strings.Join(lines, "\n")
		}
	}

	// Insert before trailing blank lines of the section.
	insertAt := secEnd
	for insertAt > secStart+1 && strings.TrimSpace(lines[insertAt-1]) == "" {
		insertAt--
	}
	out := make([]string, 0, len(lines)+1)
	out = append(out, lines[:insertAt]...)
	out = append(out, bullet)
	out = append(out, lines[insertAt:]...)
	return strings.Join(out, "\n")
}
