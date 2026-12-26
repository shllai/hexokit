package linear

import (
	"sort"
	"strconv"
	"strings"
)

// Bucket is the computed state-machine classification of a plan issue.
// Derived fresh on every pass; never stored in Linear.
type Bucket string

const (
	BucketAIReady         Bucket = "AI_READY"
	BucketAIRunning       Bucket = "AI_RUNNING"
	BucketInReview        Bucket = "IN_REVIEW"
	BucketHITLActionable  Bucket = "HITL_ACTIONABLE"
	BucketWaitingCapacity Bucket = "WAITING_CAPACITY"
	BucketBlocked         Bucket = "BLOCKED"
	BucketBacklog         Bucket = "BACKLOG"
	BucketContainer       Bucket = "CONTAINER"
	BucketDone            Bucket = "DONE"
	BucketCanceled        Bucket = "CANCELED"
)

// Explanation captures Principle #7 (Explainability): why an issue is in its
// current bucket and what concrete condition or action allows it to run next.
type Explanation struct {
	Why       string `json:"why"`
	NextToRun string `json:"next_to_run"`
}

// ClassifiedIssue pairs an Issue with its computed state-machine bucket and
// downstream impact metrics.
type ClassifiedIssue struct {
	Issue            Issue       `json:"issue"`
	Bucket           Bucket      `json:"bucket"`
	UnlockCount      int         `json:"unlock_count"`
	Reason           string      `json:"reason,omitempty"`
	Explanation      Explanation `json:"explanation"`
	UnmetBlockers    []string    `json:"unmet_blockers,omitempty"`
	CanceledBlockers []string    `json:"canceled_blockers,omitempty"`
}

// FrontierSummary partitions a PlanGraph into the deterministic Plan Machine
// buckets, with actionable frontiers ranked highest-impact first.
type FrontierSummary struct {
	Project        Project           `json:"project"`
	HumanFrontier  []ClassifiedIssue `json:"human_frontier"`
	AIFrontier     []ClassifiedIssue `json:"ai_frontier"`
	Running        []ClassifiedIssue `json:"running"`
	InReview       []ClassifiedIssue `json:"in_review"`
	Blocked        []ClassifiedIssue `json:"blocked"`
	Backlog        []ClassifiedIssue `json:"backlog"`
	Containers     []ClassifiedIssue `json:"containers,omitempty"`
	Done           []ClassifiedIssue `json:"done"`
	Canceled       []ClassifiedIssue `json:"canceled,omitempty"`
	HITLQuiescent  bool              `json:"hitl_quiescent"`
	PlanComplete   bool              `json:"plan_complete"`
}

// ComputeFrontier runs Plan Machine's pure deterministic classification over g.
func ComputeFrontier(g *PlanGraph) FrontierSummary {
	out := FrontierSummary{
		HumanFrontier: []ClassifiedIssue{},
		AIFrontier:    []ClassifiedIssue{},
		Running:       []ClassifiedIssue{},
		InReview:      []ClassifiedIssue{},
		Blocked:       []ClassifiedIssue{},
		Backlog:       []ClassifiedIssue{},
		Done:          []ClassifiedIssue{},
	}
	if g == nil {
		return out
	}
	out.Project = g.Project

	byKey := make(map[string]Issue, len(g.Issues))
	hasChildren := make(map[string]bool)
	for _, iss := range g.Issues {
		byKey[iss.Identifier] = iss
		if iss.HasSubIssues {
			hasChildren[iss.Identifier] = true
		}
		if iss.ParentKey != "" {
			hasChildren[iss.ParentKey] = true
		}
	}

	// Precompute transitive unlock_count for every issue.
	unlockCounts := make(map[string]int, len(g.Issues))
	for _, iss := range g.Issues {
		unlockCounts[iss.Identifier] = computeUnlockCount(iss.Identifier, byKey)
	}

	policy := g.Project.Policy
	if policy.Authority == "" {
		policy = DefaultPolicy()
	}

	for _, iss := range g.Issues {
		ci := ClassifiedIssue{
			Issue:       iss,
			UnlockCount: unlockCounts[iss.Identifier],
		}

		// Terminal states first.
		switch iss.CanonicalState {
		case StateDone:
			ci.Bucket = BucketDone
			ci.Explanation = Explanation{
				Why:       "completed",
				NextToRun: "none (terminal)",
			}
			out.Done = append(out.Done, ci)
			continue
		case StateCanceled, StateDuplicate:
			ci.Bucket = BucketCanceled
			ci.Explanation = Explanation{
				Why:       "canceled (fail-closed for dependents)",
				NextToRun: "none (terminal)",
			}
			out.Canceled = append(out.Canceled, ci)
			continue
		}

		// Parent issues with sub-issues are containers, never dispatched as AI leaves.
		if hasChildren[iss.Identifier] {
			ci.Bucket = BucketContainer
			ci.Reason = "parent container (tracked via sub-issues)"
			ci.Explanation = Explanation{
				Why:       ci.Reason,
				NextToRun: "all sub-issues complete",
			}
			out.Containers = append(out.Containers, ci)
			continue
		}

		switch iss.CanonicalState {
		case StateBacklog:
			ci.Bucket = BucketBacklog
			ci.Explanation = Explanation{
				Why:       "in Backlog (not scheduled)",
				NextToRun: "human promotes issue to Ready",
			}
			out.Backlog = append(out.Backlog, ci)
			continue
		case StateInProgress:
			ci.Bucket = BucketAIRunning
			next := "worker records ## Result and finishes"
			if iss.Kind == KindBuild {
				next = "worker opens PR and passes CI / merges"
			}
			ci.Explanation = Explanation{
				Why:       "In Progress — AI worker active",
				NextToRun: next,
			}
			out.Running = append(out.Running, ci)
			continue
		case StateInReview:
			ci.Bucket = BucketInReview
			next := "human reviews and merges PR"
			if policy.Authority == AuthorityDeliver {
				next = "required CI checks pass for auto-merge"
			}
			ci.Explanation = Explanation{
				Why:       "PR open and under review",
				NextToRun: next,
			}
			out.InReview = append(out.InReview, ci)
			continue
		}

		// Evaluate blockers for Ready / Needs Input issues.
		var unmet []string
		var canceled []string
		for _, bKey := range iss.BlockedBy {
			blocker, ok := byKey[bKey]
			if !ok {
				// External or missing blocker: conservatively treat as unmet.
				unmet = append(unmet, bKey)
				continue
			}
			if blocker.CanonicalState == StateCanceled || blocker.CanonicalState == StateDuplicate {
				canceled = append(canceled, bKey)
				continue
			}
			if !blockerSatisfied(blocker, iss, policy) {
				unmet = append(unmet, bKey)
			}
		}
		sort.Strings(unmet)
		sort.Strings(canceled)

		// Fail-closed Canceled blocker guard.
		if len(canceled) > 0 {
			ci.Bucket = BucketHITLActionable
			ci.CanceledBlockers = canceled
			ci.Reason = "fail-closed: blocker canceled (" + strings.Join(canceled, ", ") + ")"
			ci.Explanation = Explanation{
				Why:       "fail-closed: blocker " + strings.Join(canceled, ", ") + " canceled",
				NextToRun: "remove canceled dependency edge or cancel this issue",
			}
			out.HumanFrontier = append(out.HumanFrontier, ci)
			continue
		}

		// Explicit Needs Input always surfaces in Human Frontier.
		if iss.CanonicalState == StateNeedsInput {
			ci.Bucket = BucketHITLActionable
			if len(unmet) > 0 {
				ci.UnmetBlockers = unmet
			}
			ci.Reason = "needs human input"
			next := "human resolves blocker and moves to Ready (retry) or Canceled"
			if iss.Kind == KindDecision || iss.Kind == KindGate {
				next = "human answers (xk plan answer) or rejects (xk plan reject)"
			}
			ci.Explanation = Explanation{
				Why:       "needs human input",
				NextToRun: next,
			}
			out.HumanFrontier = append(out.HumanFrontier, ci)
			continue
		}

		// State is Ready (or alias Todo).
		if len(unmet) > 0 {
			ci.Bucket = BucketBlocked
			ci.UnmetBlockers = unmet
			ci.Reason = "blocked by " + strings.Join(unmet, ", ")
			next := "unmet blockers complete (" + strings.Join(unmet, ", ") + ")"
			if allSameRepoBuildStackable(iss, unmet, byKey, policy) {
				next = "unmet blockers reach In Review (" + strings.Join(unmet, ", ") + ")"
			}
			ci.Explanation = Explanation{
				Why:       ci.Reason,
				NextToRun: next,
			}
			out.Blocked = append(out.Blocked, ci)
			continue
		}

		// All blockers satisfied.
		if iss.Actor == ActorHuman {
			ci.Bucket = BucketHITLActionable
			ci.Reason = "unblocked " + iss.Kind + " (ready for human)"
			var why, next string
			switch iss.Kind {
			case KindDecision:
				why = "unblocked decision awaiting human choice"
				next = "human answers via Clear Queue or xk plan answer"
			case KindGate:
				why = "unblocked gate awaiting human authorization"
				next = "human approves (xk plan answer) or rejects (xk plan reject)"
			default:
				why = ci.Reason
				next = "human clears via Clear Queue or xk plan answer"
			}
			ci.Explanation = Explanation{
				Why:       why,
				NextToRun: next,
			}
			out.HumanFrontier = append(out.HumanFrontier, ci)
			continue
		}

		if iss.Kind == KindBuild && policy.Authority == AuthorityExplore {
			ci.Bucket = BucketHITLActionable
			ci.Reason = "authority=explore blocks build dispatch"
			ci.Explanation = Explanation{
				Why:       "authority=explore forbids build dispatch",
				NextToRun: "raise project authority to build/deliver or cancel",
			}
			out.HumanFrontier = append(out.HumanFrontier, ci)
			continue
		}

		ci.Bucket = BucketAIReady
		ci.Reason = "unblocked " + iss.Kind
		ci.Explanation = Explanation{
			Why:       "unblocked " + iss.Kind + " ready for dispatch",
			NextToRun: "next plan tick dispatches an AI worker",
		}
		out.AIFrontier = append(out.AIFrontier, ci)
	}

	sortByImpact(out.HumanFrontier)
	sortByImpact(out.AIFrontier)
	sortByIdentifier(out.Running)
	sortByIdentifier(out.InReview)
	sortByIdentifier(out.Blocked)
	sortByIdentifier(out.Backlog)
	sortByIdentifier(out.Containers)
	sortByIdentifier(out.Done)
	sortByIdentifier(out.Canceled)

	openLeaves := len(out.HumanFrontier) + len(out.AIFrontier) + len(out.Running) + len(out.InReview) + len(out.Blocked)
	out.PlanComplete = openLeaves == 0 && len(out.Backlog) == 0 && len(out.Done) > 0
	out.HITLQuiescent = len(out.Running) == 0 && len(out.AIFrontier) == 0 && len(out.HumanFrontier) > 0
	return out
}

func blockerSatisfied(blocker, dependent Issue, policy ProjectPolicy) bool {
	if blocker.CanonicalState == StateDone {
		return true
	}
	// Only same-repo build -> build under stacked-prs or cherry-pick-ladder
	// may satisfy at In Review.
	if blocker.Kind != KindBuild || dependent.Kind != KindBuild {
		return false
	}
	if blocker.CanonicalState != StateInReview {
		return false
	}
	bRepo := effectiveRepo(blocker, policy)
	dRepo := effectiveRepo(dependent, policy)
	if bRepo == "" || dRepo == "" || !strings.EqualFold(bRepo, dRepo) {
		return false
	}
	mode := effectiveMergeMode(dependent, policy)
	return mode == MergeModeStackedPRs || mode == MergeModeCherryPickLadder
}

func allSameRepoBuildStackable(dependent Issue, unmet []string, byKey map[string]Issue, policy ProjectPolicy) bool {
	if dependent.Kind != KindBuild || len(unmet) == 0 {
		return false
	}
	mode := effectiveMergeMode(dependent, policy)
	if mode != MergeModeStackedPRs && mode != MergeModeCherryPickLadder {
		return false
	}
	dRepo := effectiveRepo(dependent, policy)
	if dRepo == "" {
		return false
	}
	for _, bKey := range unmet {
		b, ok := byKey[bKey]
		if !ok || b.Kind != KindBuild {
			return false
		}
		bRepo := effectiveRepo(b, policy)
		if bRepo == "" || !strings.EqualFold(bRepo, dRepo) {
			return false
		}
	}
	return true
}

func effectiveRepo(iss Issue, policy ProjectPolicy) string {
	if iss.Repo != "" {
		return iss.Repo
	}
	return policy.DefaultRepo
}

func effectiveMergeMode(iss Issue, policy ProjectPolicy) string {
	if iss.Mode != "" {
		return iss.Mode
	}
	if policy.MergeMode != "" {
		return policy.MergeMode
	}
	return MergeModeCherryPickLadder
}

func computeUnlockCount(startKey string, byKey map[string]Issue) int {
	visited := make(map[string]bool)
	stack := append([]string(nil), byKey[startKey].Blocks...)
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visited[cur] {
			continue
		}
		iss, ok := byKey[cur]
		if !ok {
			continue
		}
		if iss.CanonicalState == StateDone || iss.CanonicalState == StateCanceled || iss.CanonicalState == StateDuplicate {
			continue
		}
		visited[cur] = true
		stack = append(stack, iss.Blocks...)
	}
	return len(visited)
}

func sortByImpact(items []ClassifiedIssue) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].UnlockCount != items[j].UnlockCount {
			return items[i].UnlockCount > items[j].UnlockCount
		}
		return compareIdentifier(items[i].Issue.Identifier, items[j].Issue.Identifier) < 0
	})
}

func sortByIdentifier(items []ClassifiedIssue) {
	sort.Slice(items, func(i, j int) bool {
		return compareIdentifier(items[i].Issue.Identifier, items[j].Issue.Identifier) < 0
	})
}

func compareIdentifier(a, b string) int {
	pa, na, oka := splitIdentifier(a)
	pb, nb, okb := splitIdentifier(b)
	if oka && okb && pa == pb {
		if na < nb {
			return -1
		}
		if na > nb {
			return 1
		}
		return 0
	}
	return strings.Compare(a, b)
}

func splitIdentifier(id string) (string, int, bool) {
	prefix, numStr, ok := strings.Cut(id, "-")
	if !ok {
		return "", 0, false
	}
	n, err := strconv.Atoi(numStr)
	if err != nil {
		return "", 0, false
	}
	return prefix, n, true
}
