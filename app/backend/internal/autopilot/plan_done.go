package autopilot

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"hexokit/internal/operator"
)

// PlanDone reports a durable queue group completion.
type PlanDone struct {
	ID    string
	Group string
	Items int
	PRs   []string
}

func (e *engine) reportCompletedPlans(ctx context.Context) error {
	if e.env.ReportPlanDone == nil {
		return nil
	}
	st, err := operator.Load(e.env.StatePath)
	if err != nil {
		return err
	}
	ws := e.workspace()
	groups := make(map[string][]operator.Attempt)
	var order []string
	for _, a := range st.Attempts {
		if a.Workspace != ws || a.Group == "" {
			continue
		}
		if _, exists := groups[a.Group]; !exists {
			order = append(order, a.Group)
		}
		groups[a.Group] = append(groups[a.Group], a)
	}

	prefix := ws + ":"
	reported := make(map[string]string, len(st.PlanDone))
	for k, at := range st.PlanDone {
		if group, ok := strings.CutPrefix(k, prefix); ok {
			if len(groups[group]) > 0 {
				reported[k] = at
			}
			continue
		}
		reported[k] = at
	}

	var reportErr error
	for _, group := range order {
		items := groups[group]
		at, newest := planCompletion(items)
		key := prefix + group
		if at == "" || at == reported[key] {
			continue
		}
		ev := PlanDone{
			ID:    fmt.Sprintf("plan-done:%s:%d", group, newest.Unix()),
			Group: group,
			Items: len(items),
			PRs:   e.planPRs(ctx, st, items),
		}
		if err := e.env.ReportPlanDone(ctx, ev); err != nil {
			reportErr = errors.Join(reportErr, fmt.Errorf("report plan-done for %q: %w", group, err))
			continue
		}
		e.act(ActPlanDone, group, fmt.Sprintf("%d items", len(items)))
		reported[key] = at
	}

	if maps.Equal(st.PlanDone, reported) {
		return reportErr
	}
	err = operator.Mutate(e.env.StatePath, func(current *operator.State) error {
		// Preserve other workspaces' entries while updating this workspace's keys.
		for k := range current.PlanDone {
			if strings.HasPrefix(k, prefix) {
				delete(current.PlanDone, k)
			}
		}
		for k, v := range reported {
			if strings.HasPrefix(k, prefix) {
				current.PlanDone[k] = v
			}
		}
		return nil
	})
	if err != nil {
		reportErr = errors.Join(reportErr, fmt.Errorf("record reported plans: %w", err))
	}
	return reportErr
}

func planCompletion(items []operator.Attempt) (string, time.Time) {
	var at string
	var newest time.Time
	for _, item := range items {
		if !item.IsDone() || item.Paused || item.Skipped {
			return "", time.Time{}
		}
		parsed, err := time.Parse(time.RFC3339, *item.DoneAt)
		if err != nil {
			return "", time.Time{}
		}
		if at == "" || newest.Before(parsed) {
			at, newest = *item.DoneAt, parsed
		}
	}
	return at, newest
}

func (e *engine) planPRs(ctx context.Context, st *operator.State, items []operator.Attempt) []string {
	urls := []string{}
	for _, a := range items {
		repo, branch := cleanRepo(a.Repo), itemBranch(st, a)
		if repo == "" || branch == "" {
			continue
		}
		pr, err := e.viewPR(ctx, repo, branch, "url,headRefName")
		if err == nil && pr.HeadRefName == branch && pr.URL != "" {
			urls = append(urls, pr.URL)
		}
	}
	return urls
}
