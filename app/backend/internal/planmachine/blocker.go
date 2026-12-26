package planmachine

import (
	"fmt"
	"slices"
	"strings"

	"hexokit/internal/linear"
)

// BlockerType is what a human is being asked for on one card.
type BlockerType string

const (
	BlockerDecision       BlockerType = "decision"
	BlockerGate           BlockerType = "gate"
	BlockerStuckAgent     BlockerType = "stuck_agent"
	BlockerUpstreamDrift  BlockerType = "upstream_drift"
	BlockerCanceledEdge   BlockerType = "canceled_edge"
	BlockerScopeException BlockerType = "scope_exception"
)

// ParseBlockerType accepts exactly the wire values.
func ParseBlockerType(raw string) (BlockerType, error) {
	switch t := BlockerType(raw); t {
	case BlockerDecision, BlockerGate, BlockerStuckAgent, BlockerUpstreamDrift, BlockerCanceledEdge, BlockerScopeException:
		return t, nil
	}
	return "", fmt.Errorf("unknown blocker type %q", raw)
}

// BlockerAction is one write or navigation a card allows. Skipping is always
// allowed and writes nothing, so it is not an action.
type BlockerAction string

const (
	BlockerAnswer BlockerAction = "answer"
	BlockerReject BlockerAction = "reject"
	BlockerRetry  BlockerAction = "retry"
	BlockerCancel BlockerAction = "cancel"
	BlockerChart  BlockerAction = "chart"
)

// ParseBlockerAction accepts exactly the wire values.
func ParseBlockerAction(raw string) (BlockerAction, error) {
	switch a := BlockerAction(raw); a {
	case BlockerAnswer, BlockerReject, BlockerRetry, BlockerCancel, BlockerChart:
		return a, nil
	}
	return "", fmt.Errorf("unknown blocker action %q", raw)
}

// BlockerCard is one human blocker with everything needed to clear it. The CLI
// and the plan API serve the same value.
type BlockerCard struct {
	Key         string             `json:"key"`
	Title       string             `json:"title"`
	URL         string             `json:"url"`
	Kind        string             `json:"kind"`
	Type        BlockerType        `json:"type"`
	UnlockCount int                `json:"unlock_count"`
	Reason      string             `json:"reason"`
	Explanation linear.Explanation `json:"explanation"`
	Question    string             `json:"question"`
	Options     []BlockerOption    `json:"options"`
	Upstream    []UpstreamResult   `json:"upstream"`
	Actions     []BlockerAction    `json:"actions"`
}

// Allows reports whether the card offers action.
func (c BlockerCard) Allows(action BlockerAction) bool {
	return slices.Contains(c.Actions, action)
}

// BlockerOption is one pre-packaged answer. Source is the key of the issue
// whose text it was read from.
type BlockerOption struct {
	Label       string `json:"label"`
	Detail      string `json:"detail"`
	Recommended bool   `json:"recommended"`
	Source      string `json:"source"`
}

// UpstreamResult is the `## Result` of a direct blocker.
type UpstreamResult struct {
	Key    string `json:"key"`
	Title  string `json:"title"`
	URL    string `json:"url"`
	Result string `json:"result"`
}

// ClearQueue returns one card per human blocker, in the frontier's own rank
// order.
func ClearQueue(g *linear.PlanGraph) []BlockerCard {
	cards := []BlockerCard{}
	if g == nil {
		return cards
	}
	f := linear.ComputeFrontier(g)
	for _, ci := range f.HumanFrontier {
		cards = append(cards, blockerCard(g, ci))
	}
	return cards
}

func blockerCard(g *linear.PlanGraph, ci linear.ClassifiedIssue) BlockerCard {
	iss := ci.Issue
	upstream := upstreamResults(directUpstream(g, iss))
	card := BlockerCard{
		Key:         iss.Identifier,
		Title:       iss.Title,
		URL:         iss.URL,
		Kind:        iss.Kind,
		Type:        blockerType(g.Project.Policy, ci),
		UnlockCount: ci.UnlockCount,
		Reason:      ci.Reason,
		Explanation: ci.Explanation,
		Question:    blockerQuestion(iss),
		Options:     []BlockerOption{},
		Upstream:    upstream,
	}
	card.Actions = blockerActions(card.Type, iss)
	if card.Allows(BlockerAnswer) {
		card.Options = blockerOptions(iss, upstream)
	}
	return card
}

func blockerType(policy linear.ProjectPolicy, ci linear.ClassifiedIssue) BlockerType {
	iss := ci.Issue
	switch {
	case len(ci.CanceledBlockers) > 0:
		return BlockerCanceledEdge
	case iss.Kind == linear.KindDecision:
		return BlockerDecision
	case iss.Kind == linear.KindGate:
		return BlockerGate
	// A retry would only return here while the authority forbids builds.
	case iss.Kind == linear.KindBuild && policy.Authority == linear.AuthorityExplore:
		return BlockerScopeException
	case iss.CanonicalState == linear.StateNeedsInput && linear.ActorForKind(iss.Kind) == linear.ActorAI && hasLatestDriftComment(iss.Comments):
		return BlockerUpstreamDrift
	default:
		return BlockerStuckAgent
	}
}

func hasLatestDriftComment(comments []linear.Comment) bool {
	var latest *linear.Comment
	for i := range comments {
		c := &comments[i]
		body := strings.TrimSpace(c.Body)
		if !strings.HasPrefix(body, DriftCommentPrefix) &&
			!strings.HasPrefix(body, "Escalated by Plan Machine:") &&
			!strings.HasPrefix(body, "Fail-closed by Plan Machine:") {
			continue
		}
		if latest == nil || (!c.UpdatedAt.Before(latest.UpdatedAt) && (!c.UpdatedAt.Equal(latest.UpdatedAt) || !c.CreatedAt.Before(latest.CreatedAt))) {
			latest = c
		}
	}
	return latest != nil && strings.HasPrefix(strings.TrimSpace(latest.Body), DriftCommentPrefix)
}

func blockerActions(t BlockerType, iss linear.Issue) []BlockerAction {
	//exhaustive:enforce
	switch t {
	case BlockerDecision:
		return []BlockerAction{BlockerAnswer, BlockerChart}
	case BlockerGate:
		return []BlockerAction{BlockerAnswer, BlockerReject, BlockerChart}
	case BlockerStuckAgent, BlockerUpstreamDrift:
		// Nothing dispatches an issue without a kind, so a retry would not run.
		if linear.ActorForKind(iss.Kind) != linear.ActorAI {
			return []BlockerAction{BlockerCancel, BlockerChart}
		}
		return []BlockerAction{BlockerRetry, BlockerCancel, BlockerChart}
	case BlockerCanceledEdge:
		if linear.ActorForKind(iss.Kind) == linear.ActorHuman {
			return []BlockerAction{BlockerAnswer, BlockerCancel, BlockerChart}
		}
		return []BlockerAction{BlockerCancel, BlockerChart}
	case BlockerScopeException:
		return []BlockerAction{BlockerCancel, BlockerChart}
	}
	return []BlockerAction{BlockerChart}
}

func upstreamResults(deps []linear.Issue) []UpstreamResult {
	out := []UpstreamResult{}
	for _, dep := range deps {
		if dep.Result == nil || strings.TrimSpace(dep.Result.Body) == "" {
			continue
		}
		out = append(out, UpstreamResult{
			Key:    dep.Identifier,
			Title:  dep.Title,
			URL:    dep.URL,
			Result: strings.TrimSpace(dep.Result.Body),
		})
	}
	return out
}

// blockerQuestion is the description's `## Question` section, else the whole
// description, else the title.
func blockerQuestion(iss linear.Issue) string {
	if body := markdownSection(iss.Description, "question"); body != "" {
		return body
	}
	if desc := strings.TrimSpace(iss.Description); desc != "" {
		return desc
	}
	return iss.Title
}
