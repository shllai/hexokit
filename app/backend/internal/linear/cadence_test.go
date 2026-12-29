package linear

import (
	"testing"
	"time"
)

func TestParsePollTierAndIntervals(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want PollTier
		dur  time.Duration
	}{
		{"active", PollTierActive, 60 * time.Second},
		{"HITL_QUIESCENT", PollTierHITLQuiescent, 4 * time.Minute},
		{"completed", PollTierCompleted, 20 * time.Minute},
	} {
		got, err := ParsePollTier(tc.raw)
		if err != nil || got != tc.want {
			t.Fatalf("ParsePollTier(%q) = (%q, %v), want %q", tc.raw, got, err, tc.want)
		}
		if d := PollIntervalFor(got); d != tc.dur {
			t.Errorf("PollIntervalFor(%q) = %s, want %s", got, d, tc.dur)
		}
	}
	if _, err := ParsePollTier("bogus"); err == nil {
		t.Fatal("expected error for invalid poll tier")
	}
}

func TestClassifyPollTier(t *testing.T) {
	pol := DefaultPolicy()

	tests := []struct {
		name  string
		graph *PlanGraph
		want  PollTier
	}{
		{
			name:  "nil uncached graph is active",
			graph: nil,
			want:  PollTierActive,
		},
		{
			name: "AI running issue is active",
			graph: &PlanGraph{
				Project: Project{ID: "p1", State: "started", Policy: pol},
				Issues: []Issue{
					{Identifier: "SHL-1", Kind: KindBuild, Actor: ActorAI, CanonicalState: StateInProgress},
				},
			},
			want: PollTierActive,
		},
		{
			name: "In Review issue is active",
			graph: &PlanGraph{
				Project: Project{ID: "p1", State: "started", Policy: pol},
				Issues: []Issue{
					{Identifier: "SHL-1", Kind: KindBuild, Actor: ActorAI, CanonicalState: StateInReview},
				},
			},
			want: PollTierActive,
		},
		{
			name: "AI Ready issue is active",
			graph: &PlanGraph{
				Project: Project{ID: "p1", State: "started", Policy: pol},
				Issues: []Issue{
					{Identifier: "SHL-1", Kind: KindBuild, Actor: ActorAI, CanonicalState: StateReady},
				},
			},
			want: PollTierActive,
		},
		{
			name: "HITL-quiescent plan waiting on decision",
			graph: &PlanGraph{
				Project: Project{ID: "p1", State: "started", Policy: pol},
				Issues: []Issue{
					{Identifier: "SHL-1", Kind: KindDecision, Actor: ActorHuman, CanonicalState: StateNeedsInput},
					{Identifier: "SHL-2", Kind: KindBuild, Actor: ActorAI, CanonicalState: StateReady, BlockedBy: []string{"SHL-1"}},
				},
			},
			want: PollTierHITLQuiescent,
		},
		{
			name: "Backlog-only plan is HITL quiescent",
			graph: &PlanGraph{
				Project: Project{ID: "p1", State: "planned", Policy: pol},
				Issues: []Issue{
					{Identifier: "SHL-1", Kind: KindBuild, Actor: ActorAI, CanonicalState: StateBacklog},
				},
			},
			want: PollTierHITLQuiescent,
		},
		{
			name: "all issues Done is completed",
			graph: &PlanGraph{
				Project: Project{ID: "p1", State: "started", Policy: pol},
				Issues: []Issue{
					{Identifier: "SHL-1", Kind: KindBuild, Actor: ActorAI, CanonicalState: StateDone},
				},
			},
			want: PollTierCompleted,
		},
		{
			name: "completed project state is completed",
			graph: &PlanGraph{
				Project: Project{ID: "p1", State: "completed", Policy: pol},
				Issues: []Issue{
					{Identifier: "SHL-1", Kind: KindBuild, Actor: ActorAI, CanonicalState: StateReady},
				},
			},
			want: PollTierCompleted,
		},
		{
			name: "canceled project state is completed",
			graph: &PlanGraph{
				Project: Project{ID: "p1", State: "canceled", Policy: pol},
			},
			want: PollTierCompleted,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyPollTier(tc.graph); got != tc.want {
				t.Errorf("ClassifyPollTier() = %q, want %q", got, tc.want)
			}
		})
	}
}
