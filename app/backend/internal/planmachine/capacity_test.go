package planmachine

import (
	"context"
	"maps"
	"strings"
	"testing"

	"hexokit/internal/linear"
)

func aiIssue(key, kind, state string) linear.Issue {
	return linear.Issue{ID: "id-" + key, Identifier: key, Kind: kind, Actor: linear.ActorAI, Repo: "hexokit", CanonicalState: state}
}

func TestWaitingCapacityMatchesTick(t *testing.T) {
	tests := []struct {
		name       string
		reviewCap  int
		maxWorkers int
		issues     []linear.Issue
		want       map[string]string
	}{
		{
			name:      "review cap holds builds only",
			reviewCap: 1,
			issues: []linear.Issue{
				aiIssue("SHL-1", linear.KindBuild, linear.StateInReview),
				aiIssue("SHL-2", linear.KindBuild, linear.StateReady),
				aiIssue("SHL-3", linear.KindResearch, linear.StateReady),
			},
			want: map[string]string{"SHL-2": "review_cap 1 reached"},
		},
		{
			name:       "worker cap fills in rank order",
			reviewCap:  3,
			maxWorkers: 2,
			issues: []linear.Issue{
				aiIssue("SHL-1", linear.KindBuild, linear.StateInProgress),
				aiIssue("SHL-2", linear.KindBuild, linear.StateReady),
				aiIssue("SHL-3", linear.KindBuild, linear.StateReady),
			},
			want: map[string]string{"SHL-3": "worker cap 2"},
		},
		{
			name:      "nothing held",
			reviewCap: 0,
			issues: []linear.Issue{
				aiIssue("SHL-1", linear.KindBuild, linear.StateInReview),
				aiIssue("SHL-2", linear.KindBuild, linear.StateReady),
			},
			want: map[string]string{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fl := newFakeLinear(linear.ProjectPolicy{Authority: linear.AuthorityBuild, ReviewCap: tc.reviewCap}, tc.issues...)
			g, err := fl.GetProjectGraph(context.Background(), "abc123def456")
			if err != nil {
				t.Fatal(err)
			}
			got := WaitingCapacity(linear.ComputeFrontier(g), tc.maxWorkers)
			if !maps.Equal(got, tc.want) {
				t.Fatalf("WaitingCapacity = %v, want %v", got, tc.want)
			}

			res, err := Tick(context.Background(), Env{Linear: fl}, "abc123def456", TickOptions{DryRun: true, MaxWorkers: tc.maxWorkers})
			if err != nil {
				t.Fatalf("Tick: %v", err)
			}
			fromTick := map[string]string{}
			for _, line := range res.WaitingCapacity {
				key, reason, _ := strings.Cut(line, " (")
				fromTick[key] = strings.TrimSuffix(reason, ")")
			}
			if !maps.Equal(fromTick, tc.want) {
				t.Fatalf("Tick.WaitingCapacity = %v, want %v", fromTick, tc.want)
			}
		})
	}
}
