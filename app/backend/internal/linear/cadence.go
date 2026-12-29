package linear

import (
	"fmt"
	"strings"
	"time"
)

// PollTier is the closed-set adaptive polling tier for a Linear plan.
type PollTier string

const (
	PollTierActive        PollTier = "active"
	PollTierHITLQuiescent PollTier = "hitl_quiescent"
	PollTierCompleted     PollTier = "completed"
)

// Adaptive background polling intervals per PollTier.
const (
	PollIntervalActive        = 60 * time.Second
	PollIntervalHITLQuiescent = 4 * time.Minute
	PollIntervalCompleted     = 20 * time.Minute
)

// ParsePollTier validates and normalizes a PollTier string.
func ParsePollTier(raw string) (PollTier, error) {
	switch PollTier(strings.ToLower(strings.TrimSpace(raw))) {
	case PollTierActive:
		return PollTierActive, nil
	case PollTierHITLQuiescent:
		return PollTierHITLQuiescent, nil
	case PollTierCompleted:
		return PollTierCompleted, nil
	default:
		return "", fmt.Errorf("invalid poll tier %q (valid: active, hitl_quiescent, completed)", raw)
	}
}

// PollIntervalFor returns the base background polling interval for tier.
func PollIntervalFor(tier PollTier) time.Duration {
	//exhaustive:enforce
	switch tier {
	case PollTierActive:
		return PollIntervalActive
	case PollTierHITLQuiescent:
		return PollIntervalHITLQuiescent
	case PollTierCompleted:
		return PollIntervalCompleted
	}
	return PollIntervalActive
}

// ClassifyPollTier derives a plan's adaptive polling tier from its cached
// PlanGraph. Uncached plans (g == nil) classify as PollTierActive.
func ClassifyPollTier(g *PlanGraph) PollTier {
	if g == nil {
		return PollTierActive
	}
	switch strings.ToLower(strings.TrimSpace(g.Project.State)) {
	case "completed", "canceled", "cancelled":
		return PollTierCompleted
	}

	f := ComputeFrontier(g)
	if f.PlanComplete {
		return PollTierCompleted
	}
	if len(f.Running) > 0 || len(f.InReview) > 0 || len(f.AIFrontier) > 0 {
		return PollTierActive
	}
	if len(f.HumanFrontier) == 0 && len(f.Blocked) == 0 && len(f.Backlog) == 0 &&
		(len(f.Done) > 0 || len(f.Canceled) > 0) {
		return PollTierCompleted
	}
	if f.HITLQuiescent || len(f.HumanFrontier) > 0 || len(f.Blocked) > 0 || len(f.Backlog) > 0 {
		return PollTierHITLQuiescent
	}
	return PollTierActive
}
