package linear

import (
	"strings"
	"testing"
)

func TestComputeFrontier_FullClassificationAndRanking(t *testing.T) {
	g := &PlanGraph{
		Project: Project{
			ID:     "p1",
			SlugID: "abc123",
			Policy: ProjectPolicy{
				Authority:   AuthorityBuild,
				MergeMode:   MergeModeMergeAuto,
				ReviewCap:   3,
				DefaultRepo: "hexokit",
			},
		},
		Issues: []Issue{
			// Parent container (must not be dispatched as AI leaf).
			{Identifier: "SHL-1", Title: "Epic", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI, HasSubIssues: true},
			// Unblocked research with unlock_count = 2 (SHL-3 -> SHL-4).
			{Identifier: "SHL-2", Title: "Research", CanonicalState: StateReady, Kind: KindResearch, Actor: ActorAI, ParentKey: "SHL-1", Blocks: []string{"SHL-3"}},
			// Blocked build waiting on SHL-2.
			{Identifier: "SHL-3", Title: "Build A", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI, Repo: "hexokit", BlockedBy: []string{"SHL-2"}, Blocks: []string{"SHL-4"}},
			// Downstream build waiting on SHL-3.
			{Identifier: "SHL-4", Title: "Build B", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI, Repo: "hexokit", BlockedBy: []string{"SHL-3"}},
			// Unblocked human decision -> Human Frontier.
			{Identifier: "SHL-5", Title: "Pick nav", CanonicalState: StateReady, Kind: KindDecision, Actor: ActorHuman, Blocks: []string{"SHL-6"}},
			// Blocked on SHL-5.
			{Identifier: "SHL-6", Title: "Implement nav", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI, BlockedBy: []string{"SHL-5"}},
			// Canceled issue -> fail-closed dependent SHL-8 goes to Human Frontier.
			{Identifier: "SHL-7", Title: "Dropped", CanonicalState: StateCanceled, Kind: KindResearch, Actor: ActorAI, Blocks: []string{"SHL-8"}},
			{Identifier: "SHL-8", Title: "Depends on dropped", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI, BlockedBy: []string{"SHL-7"}},
			// Done issue.
			{Identifier: "SHL-9", Title: "Already done", CanonicalState: StateDone, Kind: KindBuild, Actor: ActorAI},
		},
	}

	f := ComputeFrontier(g)

	if len(f.Containers) != 1 || f.Containers[0].Issue.Identifier != "SHL-1" {
		t.Fatalf("expected SHL-1 container, got %+v", f.Containers)
	}
	if len(f.AIFrontier) != 1 || f.AIFrontier[0].Issue.Identifier != "SHL-2" || f.AIFrontier[0].UnlockCount != 2 {
		t.Fatalf("expected SHL-2 (unlock=2) in AIFrontier, got %+v", f.AIFrontier)
	}
	if len(f.HumanFrontier) != 2 {
		t.Fatalf("expected 2 HITL items (SHL-5, SHL-8), got %+v", f.HumanFrontier)
	}
	// SHL-5 unlocks 1 downstream, SHL-8 unlocks 0 -> SHL-5 ranks first.
	if f.HumanFrontier[0].Issue.Identifier != "SHL-5" || f.HumanFrontier[0].UnlockCount != 1 {
		t.Fatalf("expected SHL-5 first in HumanFrontier, got %+v", f.HumanFrontier[0])
	}
	if f.HumanFrontier[1].Issue.Identifier != "SHL-8" || len(f.HumanFrontier[1].CanceledBlockers) != 1 {
		t.Fatalf("expected SHL-8 fail-closed in HumanFrontier, got %+v", f.HumanFrontier[1])
	}
	if f.HITLQuiescent {
		t.Fatalf("should not be HITLQuiescent while AIFrontier has SHL-2")
	}
}

func TestComputeFrontier_StackedPRsSameRepoInReviewUnblocks(t *testing.T) {
	base := []Issue{
		{Identifier: "SHL-10", CanonicalState: StateInReview, Kind: KindBuild, Actor: ActorAI, Repo: "hexokit", Blocks: []string{"SHL-11", "SHL-12"}},
		{Identifier: "SHL-11", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI, Repo: "hexokit", BlockedBy: []string{"SHL-10"}},
		{Identifier: "SHL-12", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI, Repo: "fab-kit", BlockedBy: []string{"SHL-10"}},
	}

	// Under stacked-prs: same-repo SHL-11 unblocks, cross-repo SHL-12 stays blocked.
	fStacked := ComputeFrontier(&PlanGraph{
		Project: Project{Policy: ProjectPolicy{Authority: AuthorityBuild, MergeMode: MergeModeStackedPRs}},
		Issues:  base,
	})
	if len(fStacked.AIFrontier) != 1 || fStacked.AIFrontier[0].Issue.Identifier != "SHL-11" {
		t.Fatalf("stacked-prs: expected SHL-11 ready, got %+v", fStacked.AIFrontier)
	}
	if len(fStacked.Blocked) != 1 || fStacked.Blocked[0].Issue.Identifier != "SHL-12" {
		t.Fatalf("stacked-prs: expected cross-repo SHL-12 blocked, got %+v", fStacked.Blocked)
	}

	// Under merge-auto: both stay blocked until SHL-10 is Done.
	fMerge := ComputeFrontier(&PlanGraph{
		Project: Project{Policy: ProjectPolicy{Authority: AuthorityBuild, MergeMode: MergeModeMergeAuto}},
		Issues:  base,
	})
	if len(fMerge.AIFrontier) != 0 || len(fMerge.Blocked) != 2 {
		t.Fatalf("merge-auto: expected 0 ready and 2 blocked, got ready=%d blocked=%d", len(fMerge.AIFrontier), len(fMerge.Blocked))
	}
}

func TestComputeFrontier_ExploreAuthorityBlocksBuilds(t *testing.T) {
	f := ComputeFrontier(&PlanGraph{
		Project: Project{Policy: ProjectPolicy{Authority: AuthorityExplore, MergeMode: MergeModeMergeAuto}},
		Issues: []Issue{
			{Identifier: "SHL-1", CanonicalState: StateReady, Kind: KindResearch, Actor: ActorAI},
			{Identifier: "SHL-2", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI},
		},
	})
	if len(f.AIFrontier) != 1 || f.AIFrontier[0].Issue.Identifier != "SHL-1" {
		t.Fatalf("expected only research in AIFrontier under explore, got %+v", f.AIFrontier)
	}
	if len(f.HumanFrontier) != 1 || f.HumanFrontier[0].Issue.Identifier != "SHL-2" {
		t.Fatalf("expected build escalated to HumanFrontier under explore, got %+v", f.HumanFrontier)
	}
}

func TestComputeFrontier_HITLQuiescentAndPlanComplete(t *testing.T) {
	fQ := ComputeFrontier(&PlanGraph{
		Project: Project{Policy: DefaultPolicy()},
		Issues: []Issue{
			{Identifier: "SHL-1", CanonicalState: StateDone, Kind: KindResearch, Actor: ActorAI},
			{Identifier: "SHL-2", CanonicalState: StateNeedsInput, Kind: KindDecision, Actor: ActorHuman},
		},
	})
	if !fQ.HITLQuiescent || fQ.PlanComplete {
		t.Fatalf("expected HITLQuiescent=true PlanComplete=false, got %+v", fQ)
	}

	fDone := ComputeFrontier(&PlanGraph{
		Project: Project{Policy: DefaultPolicy()},
		Issues: []Issue{
			{Identifier: "SHL-1", CanonicalState: StateDone, Kind: KindBuild, Actor: ActorAI},
			{Identifier: "SHL-2", CanonicalState: StateCanceled, Kind: KindBuild, Actor: ActorAI},
		},
	})
	if !fDone.PlanComplete || fDone.HITLQuiescent {
		t.Fatalf("expected PlanComplete=true HITLQuiescent=false, got %+v", fDone)
	}
}

func TestComputeFrontier_EveryBucketHasExplanation(t *testing.T) {
	f := ComputeFrontier(&PlanGraph{
		Project: Project{Policy: ProjectPolicy{Authority: AuthorityBuild, MergeMode: MergeModeStackedPRs, DefaultRepo: "hexokit"}},
		Issues: []Issue{
			{Identifier: "SHL-1", Title: "Epic", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI, HasSubIssues: true},
			{Identifier: "SHL-2", Title: "Ready research", CanonicalState: StateReady, Kind: KindResearch, Actor: ActorAI},
			{Identifier: "SHL-3", Title: "Running build", CanonicalState: StateInProgress, Kind: KindBuild, Actor: ActorAI},
			{Identifier: "SHL-4", Title: "Running research", CanonicalState: StateInProgress, Kind: KindResearch, Actor: ActorAI},
			{Identifier: "SHL-5", Title: "Review PR", CanonicalState: StateInReview, Kind: KindBuild, Actor: ActorAI, Repo: "hexokit"},
			{Identifier: "SHL-6", Title: "Pick nav", CanonicalState: StateReady, Kind: KindDecision, Actor: ActorHuman},
			{Identifier: "SHL-7", Title: "Approve deploy", CanonicalState: StateReady, Kind: KindGate, Actor: ActorHuman},
			{Identifier: "SHL-8", Title: "Needs input build", CanonicalState: StateNeedsInput, Kind: KindBuild, Actor: ActorAI},
			{Identifier: "SHL-9", Title: "Blocked on decision", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI, BlockedBy: []string{"SHL-6"}},
			{Identifier: "SHL-10", Title: "Blocked on running build", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI, Repo: "hexokit", BlockedBy: []string{"SHL-3"}},
			{Identifier: "SHL-11", Title: "Canceled", CanonicalState: StateCanceled, Kind: KindResearch, Actor: ActorAI},
			{Identifier: "SHL-12", Title: "Fail closed", CanonicalState: StateReady, Kind: KindBuild, Actor: ActorAI, BlockedBy: []string{"SHL-11"}},
			{Identifier: "SHL-13", Title: "Backlog", CanonicalState: StateBacklog, Kind: KindBuild, Actor: ActorAI},
			{Identifier: "SHL-14", Title: "Done", CanonicalState: StateDone, Kind: KindBuild, Actor: ActorAI},
		},
	})

	all := [][]ClassifiedIssue{
		f.HumanFrontier, f.AIFrontier, f.Running, f.InReview,
		f.Blocked, f.Backlog, f.Containers, f.Done, f.Canceled,
	}
	seen := map[string]ClassifiedIssue{}
	for _, list := range all {
		for _, ci := range list {
			if ci.Explanation.Why == "" || ci.Explanation.NextToRun == "" {
				t.Fatalf("issue %s (%s) missing explanation: %+v", ci.Issue.Identifier, ci.Bucket, ci.Explanation)
			}
			seen[ci.Issue.Identifier] = ci
		}
	}
	if len(seen) != 14 {
		t.Fatalf("classified %d issues, want 14", len(seen))
	}
	if !strings.Contains(seen["SHL-7"].Explanation.NextToRun, "reject") {
		t.Errorf("gate NextToRun = %q", seen["SHL-7"].Explanation.NextToRun)
	}
	if !strings.Contains(seen["SHL-10"].Explanation.NextToRun, "In Review") {
		t.Errorf("stackable blocked build NextToRun = %q", seen["SHL-10"].Explanation.NextToRun)
	}
	if !strings.Contains(seen["SHL-12"].Explanation.Why, "canceled") {
		t.Errorf("fail-closed Why = %q", seen["SHL-12"].Explanation.Why)
	}
}
