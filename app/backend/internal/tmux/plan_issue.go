package tmux

import (
	"context"
	"strings"
)

// PlanIssueWindow is one live window linked to a plan issue through
// PlanIssueOption.
type PlanIssueWindow struct {
	WindowID string
	Session  string
	Name     string
	IssueKey string
}

// The window name goes last so a delimiter inside it cannot shift the other
// fields.
var planIssueWindowsFormat = strings.Join([]string{
	"#{window_id}", "#{session_name}", "#{" + PlanIssueOption + "}", "#{window_name}",
}, listDelim)

const planIssueWindowsFields = 4

// parsePlanIssueWindows keeps the stamped windows of user-facing sessions,
// one entry per window id.
func parsePlanIssueWindows(lines []string) []PlanIssueWindow {
	out := []PlanIssueWindow{}
	seen := map[string]bool{}
	for _, line := range lines {
		parts := strings.SplitN(line, listDelim, planIssueWindowsFields)
		if len(parts) < planIssueWindowsFields {
			continue
		}
		id, session, key := parts[0], parts[1], strings.TrimSpace(parts[2])
		if key == "" || seen[id] || !IsUserSession(session) {
			continue
		}
		seen[id] = true
		out = append(out, PlanIssueWindow{WindowID: id, Session: session, Name: parts[3], IssueKey: key})
	}
	return out
}

// IsUserSession excludes rk's own link, anchor and operator sessions.
func IsUserSession(name string) bool {
	switch name {
	case ControlAnchorSessionName, OperatorSessionName, ConductorSessionName:
		return false
	}
	return !IsHiddenLinkSession(name)
}

// ListPlanIssueWindows returns the windows carrying PlanIssueOption on the
// server, in tmux order. A gone server has none.
func ListPlanIssueWindows(ctx context.Context, server string) ([]PlanIssueWindow, error) {
	ctx, cancel := context.WithTimeout(ctx, TmuxTimeout)
	defer cancel()
	lines, err := tmuxExecList(ctx, server, "list-windows", "-a", "-F", planIssueWindowsFormat)
	if err != nil {
		if IsServerGone(err) {
			return []PlanIssueWindow{}, nil
		}
		return nil, err
	}
	return parsePlanIssueWindows(lines), nil
}
