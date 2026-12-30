package linear

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"hexokit/internal/validate"
)

const maxBaseBranchLength = 256

// ParseAuthority validates and normalizes a Plan Machine authority preset.
func ParseAuthority(raw string) (Authority, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case AuthorityExplore:
		return AuthorityExplore, nil
	case AuthorityBuild:
		return AuthorityBuild, nil
	case AuthorityDeliver:
		return AuthorityDeliver, nil
	default:
		return "", fmt.Errorf("invalid authority %q (valid: explore, build, deliver)", raw)
	}
}

// ParseMergeMode validates and normalizes a Plan Machine merge_mode preset.
func ParseMergeMode(raw string) (MergeMode, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case MergeModeCherryPickLadder:
		return MergeModeCherryPickLadder, nil
	case MergeModeStackedPRs:
		return MergeModeStackedPRs, nil
	case MergeModeMergeAuto:
		return MergeModeMergeAuto, nil
	case MergeModeIntegrationBranch:
		return MergeModeIntegrationBranch, nil
	case MergeModePlain:
		return MergeModePlain, nil
	default:
		return "", fmt.Errorf("invalid merge_mode %q (valid: cherry-pick-ladder, stacked-prs, merge-auto, integration-branch, plain)", raw)
	}
}

// ParseProjectStatusType validates and normalizes a Linear project status type
// or common human-facing alias (such as "In Progress" or "cancelled").
func ParseProjectStatusType(raw string) (ProjectStatusType, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(ProjectStatusBacklog):
		return ProjectStatusBacklog, nil
	case string(ProjectStatusPlanned):
		return ProjectStatusPlanned, nil
	case string(ProjectStatusStarted), "in progress", "in_progress":
		return ProjectStatusStarted, nil
	case string(ProjectStatusPaused):
		return ProjectStatusPaused, nil
	case string(ProjectStatusCompleted):
		return ProjectStatusCompleted, nil
	case string(ProjectStatusCanceled), "cancelled":
		return ProjectStatusCanceled, nil
	default:
		return "", fmt.Errorf("invalid project status type %q (valid: backlog, planned, started, paused, completed, canceled)", raw)
	}
}

// ValidateBaseBranch validates a git branch name for ## Policy base_branch.
// An empty string is permitted to clear the policy key.
func ValidateBaseBranch(raw string) error {
	if raw == "" {
		return nil
	}
	if len(raw) > maxBaseBranchLength {
		return fmt.Errorf("base_branch exceeds maximum length of %d characters", maxBaseBranchLength)
	}
	if raw == "@" || raw == "HEAD" {
		return fmt.Errorf("base_branch %q is not a valid branch name", raw)
	}
	if strings.HasPrefix(raw, "-") {
		return errors.New("base_branch must not start with '-'")
	}
	if strings.HasPrefix(raw, "/") || strings.HasSuffix(raw, "/") || strings.HasPrefix(raw, ".") || strings.HasSuffix(raw, ".") {
		return errors.New("base_branch has an invalid leading or trailing '/' or '.'")
	}
	if strings.Contains(raw, "..") || strings.Contains(raw, "@{") || strings.Contains(raw, "//") || strings.Contains(raw, "/.") {
		return errors.New("base_branch contains an invalid git ref sequence")
	}
	for _, r := range raw {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return errors.New("base_branch must not contain whitespace or control characters")
		}
		if strings.ContainsRune("`~^:?*[\\", r) {
			return errors.New("base_branch contains forbidden git ref or markdown characters")
		}
	}
	for _, comp := range strings.Split(raw, "/") {
		if strings.HasPrefix(comp, ".") || strings.HasSuffix(comp, ".lock") {
			return errors.New("base_branch contains an invalid path component")
		}
	}
	return nil
}

// Validate checks that at least one policy field is set and all provided
// values are valid.
func (p PolicyPatch) Validate() error {
	if p.Authority == nil && p.MergeMode == nil && p.ReviewCap == nil && p.DefaultRepo == nil && p.OwnerHost == nil && p.BaseBranch == nil {
		return errors.New("at least one policy field (authority, merge_mode, review_cap, default_repo, owner_host, base_branch) is required")
	}
	if p.Authority != nil {
		if _, err := ParseAuthority(*p.Authority); err != nil {
			return err
		}
	}
	if p.MergeMode != nil {
		if _, err := ParseMergeMode(*p.MergeMode); err != nil {
			return err
		}
	}
	if p.ReviewCap != nil && *p.ReviewCap < 0 {
		return fmt.Errorf("review_cap must be >= 0 (got %d)", *p.ReviewCap)
	}
	if p.DefaultRepo != nil && strings.ContainsAny(*p.DefaultRepo, "\r\n`") {
		return errors.New("default_repo must be a single-line repository name without backticks")
	}
	if p.OwnerHost != nil && strings.ContainsAny(*p.OwnerHost, " \t\r\n`") {
		return errors.New("owner_host must be a single token without whitespace or backticks")
	}
	if p.BaseBranch != nil {
		if err := ValidateBaseBranch(*p.BaseBranch); err != nil {
			return err
		}
	}
	return nil
}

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
	policyLineRe    = regexp.MustCompile(`(?i)^\s*[-*]\s*\*{0,2}([a-z_]+)\s*:?\*{0,2}\s*:?\s*(.+)$`)
	backtickRe      = regexp.MustCompile("`([^`]+)`")
	projectURLRe    = regexp.MustCompile(`/project/(?:[^/]+-)?([a-f0-9]{12})(?:/|$)`)
	projectOrgURLRe = regexp.MustCompile(`^/([^/]+)/project/(?:[^/]+-)?([a-f0-9]{12})(?:/|$)`)
)

// ProjectRef holds the parsed organization slug (if known) and bare project
// slug/ID extracted from a URL, qualified `<org_slug>:<slug_id>`, or bare ref.
type ProjectRef struct {
	OrgSlug string
	SlugID  string
}

// ParseProjectRef parses a Linear project URL, qualified `<org_slug>:<slug_id>`
// binding ref, bare slugId, or UUID into its normalized components.
func ParseProjectRef(raw string) ProjectRef {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ProjectRef{}
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		if u, err := url.Parse(s); err == nil {
			if m := projectOrgURLRe.FindStringSubmatch(u.Path); len(m) == 3 {
				org := strings.ToLower(strings.TrimSpace(m[1]))
				if validate.ValidateOrgSlug(org) != "" {
					org = ""
				}
				return ProjectRef{OrgSlug: org, SlugID: m[2]}
			}
			if m := projectURLRe.FindStringSubmatch(u.Path); len(m) == 2 {
				return ProjectRef{SlugID: m[1]}
			}
		}
	}
	if m := projectOrgURLRe.FindStringSubmatch(s); len(m) == 3 {
		org := strings.ToLower(strings.TrimSpace(m[1]))
		if validate.ValidateOrgSlug(org) != "" {
			org = ""
		}
		return ProjectRef{OrgSlug: org, SlugID: m[2]}
	}
	if m := projectURLRe.FindStringSubmatch(s); len(m) == 2 {
		return ProjectRef{SlugID: m[1]}
	}
	if !strings.Contains(s, "://") {
		if org, slug, ok := strings.Cut(s, ":"); ok {
			orgNorm := strings.ToLower(strings.TrimSpace(org))
			slugTrim := strings.TrimSpace(slug)
			if slugTrim != "" && !strings.Contains(slugTrim, ":") && validate.ValidateOrgSlug(orgNorm) == "" {
				return ProjectRef{OrgSlug: orgNorm, SlugID: slugTrim}
			}
		}
	}
	return ProjectRef{SlugID: s}
}

// ExtractProjectSlug resolves a Linear project URL, qualified
// `<org_slug>:<slug_id>`, bare slugId, or UUID into the bare project
// identifier string used to look up the project in Linear.
func ExtractProjectSlug(raw string) string {
	return ParseProjectRef(raw).SlugID
}

// FormatBindingRef formats a workspace plan binding as `<org_slug>:<slug_id>`
// when orgSlug is a valid non-empty organization slug, or bare `<slug_id>`
// otherwise.
func FormatBindingRef(orgSlug, slugID string) string {
	slug := ExtractProjectSlug(slugID)
	if slug == "" {
		return ""
	}
	org := strings.ToLower(strings.TrimSpace(orgSlug))
	if org != "" && validate.ValidateOrgSlug(org) == "" {
		return org + ":" + slug
	}
	return slug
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
			if a, err := ParseAuthority(val); err == nil {
				pol.Authority = string(a)
			}
		case "merge_mode":
			if m, err := ParseMergeMode(val); err == nil {
				pol.MergeMode = string(m)
			}
		case "review_cap":
			if n, err := strconv.Atoi(val); err == nil && n >= 0 {
				pol.ReviewCap = n
			}
		case "default_repo":
			pol.DefaultRepo = val
		case "owner_host":
			pol.OwnerHost = val
		case "base_branch":
			if val != "" && ValidateBaseBranch(val) == nil {
				pol.BaseBranch = val
			}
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

// UpdateProjectPolicy partial-merges patch into `## Policy` (or legacy
// `## Defaults`) inside Project.content Markdown, creating `## Policy` after
// `## Goal` (or at the top) when absent. Other sections and unpatched bullets
// remain untouched.
func UpdateProjectPolicy(content string, patch PolicyPatch) string {
	desired := policyPatchEntries(patch)
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	secStart, secEnd := findMarkdownSection(lines, "policy", "defaults")
	if secStart != -1 {
		return applyPolicyInSection(lines, secStart, secEnd, desired)
	}

	var added []string
	for _, kv := range desired {
		if kv.present {
			added = append(added, formatPolicyBullet(kv.key, kv.value))
		}
	}
	if len(added) == 0 {
		return normalized
	}
	block := append([]string{"## Policy"}, added...)

	goalStart, goalEnd := findMarkdownSection(lines, "goal", "destination")
	if goalStart != -1 {
		insertAt := goalEnd
		for insertAt > goalStart+1 && strings.TrimSpace(lines[insertAt-1]) == "" {
			insertAt--
		}
		out := make([]string, 0, len(lines)+len(block)+2)
		out = append(out, lines[:insertAt]...)
		out = append(out, "")
		out = append(out, block...)
		trailing := lines[insertAt:]
		if len(trailing) == 0 || strings.TrimSpace(trailing[0]) != "" {
			out = append(out, "")
		}
		out = append(out, trailing...)
		return strings.Join(out, "\n")
	}

	trimmed := strings.TrimLeft(normalized, "\n")
	if strings.TrimSpace(trimmed) == "" {
		return strings.Join(block, "\n") + "\n"
	}
	return strings.Join(block, "\n") + "\n\n" + trimmed
}

type policyPatchEntry struct {
	key     string
	value   string
	present bool
}

func policyPatchEntries(patch PolicyPatch) []policyPatchEntry {
	var out []policyPatchEntry
	if patch.Authority != nil {
		v := strings.ToLower(strings.TrimSpace(*patch.Authority))
		if a, err := ParseAuthority(v); err == nil {
			v = string(a)
		}
		out = append(out, policyPatchEntry{key: "authority", value: v, present: true})
	}
	if patch.MergeMode != nil {
		v := strings.ToLower(strings.TrimSpace(*patch.MergeMode))
		if m, err := ParseMergeMode(v); err == nil {
			v = string(m)
		}
		out = append(out, policyPatchEntry{key: "merge_mode", value: v, present: true})
	}
	if patch.ReviewCap != nil {
		out = append(out, policyPatchEntry{key: "review_cap", value: strconv.Itoa(*patch.ReviewCap), present: true})
	}
	if patch.DefaultRepo != nil {
		v := strings.TrimSpace(*patch.DefaultRepo)
		out = append(out, policyPatchEntry{key: "default_repo", value: v, present: v != ""})
	}
	if patch.OwnerHost != nil {
		v := strings.TrimSpace(*patch.OwnerHost)
		out = append(out, policyPatchEntry{key: "owner_host", value: v, present: v != ""})
	}
	if patch.BaseBranch != nil {
		v := strings.TrimSpace(*patch.BaseBranch)
		out = append(out, policyPatchEntry{key: "base_branch", value: v, present: v != ""})
	}
	return out
}

func formatPolicyBullet(key, value string) string {
	return fmt.Sprintf("- **%s:** `%s`", key, value)
}

func findMarkdownSection(lines []string, names ...string) (start, end int) {
	start = -1
	end = len(lines)
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(t, "## ") {
			continue
		}
		h := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(t, "## ")))
		if start == -1 {
			for _, name := range names {
				if h == name {
					start = i
					break
				}
			}
			continue
		}
		end = i
		break
	}
	return start, end
}

func applyPolicyInSection(lines []string, secStart, secEnd int, desired []policyPatchEntry) string {
	byKey := make(map[string]policyPatchEntry, len(desired))
	for _, d := range desired {
		byKey[d.key] = d
	}
	handled := make(map[string]bool, len(desired))

	var sectionBody []string
	for i := secStart + 1; i < secEnd; i++ {
		raw := lines[i]
		if m := policyLineRe.FindStringSubmatch(raw); len(m) == 3 {
			key := strings.ToLower(strings.TrimSpace(m[1]))
			if d, ok := byKey[key]; ok {
				if handled[key] {
					continue
				}
				handled[key] = true
				if d.present {
					sectionBody = append(sectionBody, formatPolicyBullet(key, d.value))
				}
				continue
			}
		}
		sectionBody = append(sectionBody, raw)
	}

	// Insert missing patched bullets before trailing blank lines of the section.
	insertAt := len(sectionBody)
	for insertAt > 0 && strings.TrimSpace(sectionBody[insertAt-1]) == "" {
		insertAt--
	}
	var additions []string
	for _, d := range desired {
		if !handled[d.key] && d.present {
			additions = append(additions, formatPolicyBullet(d.key, d.value))
		}
	}

	out := make([]string, 0, len(lines)+len(additions))
	out = append(out, lines[:secStart+1]...)
	out = append(out, sectionBody[:insertAt]...)
	out = append(out, additions...)
	out = append(out, sectionBody[insertAt:]...)
	out = append(out, lines[secEnd:]...)
	return strings.Join(out, "\n")
}
