package planmachine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const ghProbeTimeout = 15 * time.Second

// PRProbe queries, readies, and merges GitHub PRs directly so Plan Machine
// never trusts Linear's GitHub webhook alone to prove code integration.
type PRProbe interface {
	FindIssuePR(ctx context.Context, repoDir, branch, issueKey string) (PRInfo, error)
	ReadyPR(ctx context.Context, repoDir string, prNumber int) error
	MergePR(ctx context.Context, repoDir string, prNumber int) error
}

// GHPRProbe is the production PRProbe backed by the `gh` CLI (explicit argv
// slice with bounded timeout — Constitution I).
type GHPRProbe struct{}

type ghPRPayload struct {
	Number            int              `json:"number"`
	URL               string           `json:"url"`
	Title             string           `json:"title"`
	State             string           `json:"state"`
	HeadRefName       string           `json:"headRefName"`
	BaseRefName       string           `json:"baseRefName"`
	IsDraft           bool             `json:"isDraft"`
	StatusCheckRollup []ghCheckContext `json:"statusCheckRollup"`
}

type ghCheckContext struct {
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	State      string `json:"state"`
}

// FindIssuePR checks GitHub directly: first by recorded worktree branch, then
// by searching PR titles for the Linear issue identifier (e.g. SHL-6) and
// verifying a whole-token match in the PR title or head branch. It deliberately
// never searches PR bodies so casual references (e.g. "align SHL-7") in
// another PR's description cannot falsely complete an unrelated issue.
func (GHPRProbe) FindIssuePR(ctx context.Context, repoDir, branch, issueKey string) (PRInfo, error) {
	if strings.TrimSpace(repoDir) == "" {
		return PRInfo{State: PRNone}, nil
	}
	const fields = "number,url,title,state,headRefName,baseRefName,isDraft,statusCheckRollup"

	if b := strings.TrimSpace(branch); b != "" {
		out, err := runGH(ctx, repoDir, "pr", "view", b, "--json", fields)
		if err == nil {
			var p ghPRPayload
			if jErr := json.Unmarshal([]byte(out), &p); jErr == nil && p.Number > 0 && p.HeadRefName == b {
				return p.toPRInfo(), nil
			}
		}
	}

	key := strings.TrimSpace(issueKey)
	if key == "" {
		return PRInfo{State: PRNone}, nil
	}
	search := fmt.Sprintf("%s in:title", key)
	out, err := runGH(ctx, repoDir, "pr", "list", "--state", "all", "--search", search, "--limit", "10", "--json", fields)
	if err != nil {
		return PRInfo{State: PRNone}, err
	}
	var list []ghPRPayload
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return PRInfo{State: PRNone}, fmt.Errorf("parse gh pr list: %w", err)
	}
	return selectMatchingPR(list, key), nil
}

func selectMatchingPR(list []ghPRPayload, issueKey string) PRInfo {
	var best *ghPRPayload
	for i := range list {
		cand := &list[i]
		if !matchesIssueKey(cand.Title, cand.HeadRefName, issueKey) {
			continue
		}
		if best == nil || prStateRank(cand.State) > prStateRank(best.State) {
			best = cand
		}
	}
	if best == nil {
		return PRInfo{State: PRNone}
	}
	return best.toPRInfo()
}

// matchesIssueKey reports whether issueKey appears as a whole token
// (bounded on both sides by non-alphanumeric characters or string edges,
// case-insensitive) in either the PR title or head branch name.
func matchesIssueKey(title, headRef, issueKey string) bool {
	key := strings.ToUpper(strings.TrimSpace(issueKey))
	if key == "" {
		return false
	}
	return containsWholeToken(strings.ToUpper(title), key) || containsWholeToken(strings.ToUpper(headRef), key)
}

func containsWholeToken(haystack, needle string) bool {
	if haystack == "" || needle == "" {
		return false
	}
	start := 0
	for {
		idx := strings.Index(haystack[start:], needle)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(needle)
		leftOK := pos == 0 || !isASCIIAlphaNum(haystack[pos-1])
		rightOK := end == len(haystack) || !isASCIIAlphaNum(haystack[end])
		if leftOK && rightOK {
			return true
		}
		start = pos + 1
	}
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// ReadyPR marks a draft PR ready for review (used only under authority=deliver
// before auto-merging a completed, checks-green PR whose base branch matches
// policy).
func (GHPRProbe) ReadyPR(ctx context.Context, repoDir string, prNumber int) error {
	_, err := runGH(ctx, repoDir, "pr", "ready", strconv.Itoa(prNumber))
	return err
}

// MergePR squash-merges an approved, checks-green PR (used only under
// authority=deliver + merge_mode=merge-auto).
func (GHPRProbe) MergePR(ctx context.Context, repoDir string, prNumber int) error {
	_, err := runGH(ctx, repoDir, "pr", "merge", strconv.Itoa(prNumber), "--squash", "--delete-branch")
	return err
}

func runGH(ctx context.Context, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, ghProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), fmt.Errorf("gh %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

func prStateRank(s string) int {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "MERGED":
		return 3
	case "OPEN":
		return 2
	case "CLOSED":
		return 1
	default:
		return 0
	}
}

func (p ghPRPayload) toPRInfo() PRInfo {
	st := PRNone
	switch strings.ToUpper(strings.TrimSpace(p.State)) {
	case "OPEN":
		st = PROpen
	case "MERGED":
		st = PRMerged
	case "CLOSED":
		st = PRClosed
	}
	return PRInfo{
		Number:      p.Number,
		URL:         p.URL,
		Title:       p.Title,
		State:       st,
		HeadRef:     p.HeadRefName,
		BaseRefName: p.BaseRefName,
		IsDraft:     p.IsDraft,
		ChecksGreen: checksAreGreen(p.StatusCheckRollup),
	}
}

func checksAreGreen(rollup []ghCheckContext) bool {
	if len(rollup) == 0 {
		return false
	}
	for _, c := range rollup {
		// StatusContext uses State (SUCCESS/PENDING/FAILURE/ERROR).
		if s := strings.ToUpper(strings.TrimSpace(c.State)); s != "" {
			if s != "SUCCESS" {
				return false
			}
			continue
		}
		// CheckRun uses Status + Conclusion.
		status := strings.ToUpper(strings.TrimSpace(c.Status))
		conclusion := strings.ToUpper(strings.TrimSpace(c.Conclusion))
		if status != "COMPLETED" {
			return false
		}
		switch conclusion {
		case "SUCCESS", "NEUTRAL", "SKIPPED":
		default:
			return false
		}
	}
	return true
}
