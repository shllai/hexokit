package planmachine

import (
	"slices"
	"testing"
	"time"

	"hexokit/internal/linear"
)

func planGraph(authority string, issues ...linear.Issue) *linear.PlanGraph {
	policy := linear.DefaultPolicy()
	if authority != "" {
		policy.Authority = authority
	}
	return &linear.PlanGraph{Project: linear.Project{Name: "Plan", SlugID: "abc123def456", Policy: policy}, Issues: issues}
}

func planIssue(key, kind, state string, edit ...func(*linear.Issue)) linear.Issue {
	iss := linear.Issue{
		ID: "id-" + key, Identifier: key, Title: "Title " + key, URL: "https://linear.app/issue/" + key,
		Kind: kind, Actor: linear.ActorForKind(kind), CanonicalState: state,
	}
	for _, f := range edit {
		f(&iss)
	}
	return iss
}

func blocks(keys ...string) func(*linear.Issue) {
	return func(i *linear.Issue) { i.Blocks = keys }
}

func blockedBy(keys ...string) func(*linear.Issue) {
	return func(i *linear.Issue) { i.BlockedBy = keys }
}

func TestClearQueueFollowsHumanFrontierOrder(t *testing.T) {
	g := planGraph("",
		planIssue("SHL-1", linear.KindGate, linear.StateReady, blocks("SHL-10")),
		planIssue("SHL-2", linear.KindDecision, linear.StateReady, blocks("SHL-11", "SHL-12", "SHL-13")),
		planIssue("SHL-3", linear.KindBuild, linear.StateNeedsInput),
		planIssue("SHL-10", linear.KindBuild, linear.StateReady, blockedBy("SHL-1")),
		planIssue("SHL-11", linear.KindBuild, linear.StateReady, blockedBy("SHL-2")),
		planIssue("SHL-12", linear.KindBuild, linear.StateReady, blockedBy("SHL-2")),
		planIssue("SHL-13", linear.KindBuild, linear.StateReady, blockedBy("SHL-2")),
	)

	cards := ClearQueue(g)

	var keys []string
	var types []BlockerType
	for _, c := range cards {
		keys = append(keys, c.Key)
		types = append(types, c.Type)
	}
	if want := []string{"SHL-2", "SHL-1", "SHL-3"}; !slices.Equal(keys, want) {
		t.Fatalf("keys = %v, want %v", keys, want)
	}
	if want := []BlockerType{BlockerDecision, BlockerGate, BlockerStuckAgent}; !slices.Equal(types, want) {
		t.Fatalf("types = %v, want %v", types, want)
	}
	if cards[0].UnlockCount != 3 || cards[0].Reason == "" || cards[0].URL == "" {
		t.Fatalf("card = %+v", cards[0])
	}
}

func TestClearQueueTypesAndActions(t *testing.T) {
	canceledBlocker := planIssue("SHL-1", linear.KindResearch, linear.StateCanceled)
	tests := []struct {
		name      string
		authority string
		issue     linear.Issue
		wantType  BlockerType
		actions   []BlockerAction
	}{
		{"decision", "", planIssue("SHL-2", linear.KindDecision, linear.StateReady), BlockerDecision, []BlockerAction{BlockerAnswer, BlockerChart}},
		{"gate", "", planIssue("SHL-2", linear.KindGate, linear.StateNeedsInput), BlockerGate, []BlockerAction{BlockerAnswer, BlockerReject, BlockerChart}},
		{"stuck build", "", planIssue("SHL-2", linear.KindBuild, linear.StateNeedsInput), BlockerStuckAgent, []BlockerAction{BlockerRetry, BlockerCancel, BlockerChart}},
		{"stuck research", "", planIssue("SHL-2", linear.KindResearch, linear.StateNeedsInput), BlockerStuckAgent, []BlockerAction{BlockerRetry, BlockerCancel, BlockerChart}},
		{"no kind", "", planIssue("SHL-2", "", linear.StateNeedsInput), BlockerStuckAgent, []BlockerAction{BlockerCancel, BlockerChart}},
		{"canceled edge on a decision", "", planIssue("SHL-2", linear.KindDecision, linear.StateReady, blockedBy("SHL-1")), BlockerCanceledEdge, []BlockerAction{BlockerAnswer, BlockerCancel, BlockerChart}},
		{"canceled edge on a build", "", planIssue("SHL-2", linear.KindBuild, linear.StateNeedsInput, blockedBy("SHL-1")), BlockerCanceledEdge, []BlockerAction{BlockerCancel, BlockerChart}},
		{"build under explore", linear.AuthorityExplore, planIssue("SHL-2", linear.KindBuild, linear.StateReady), BlockerScopeException, []BlockerAction{BlockerCancel, BlockerChart}},
		{"stuck build under explore", linear.AuthorityExplore, planIssue("SHL-2", linear.KindBuild, linear.StateNeedsInput), BlockerScopeException, []BlockerAction{BlockerCancel, BlockerChart}},
		{"upstream drift on build", "", planIssue("SHL-2", linear.KindBuild, linear.StateNeedsInput, func(i *linear.Issue) {
			i.Comments = []linear.Comment{{Body: DriftCommentPrefix + "\n- SHL-1 changed"}}
		}), BlockerUpstreamDrift, []BlockerAction{BlockerRetry, BlockerCancel, BlockerChart}},
		{"older drift superseded by escalation", "", planIssue("SHL-2", linear.KindBuild, linear.StateNeedsInput, func(i *linear.Issue) {
			t1 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
			t2 := t1.Add(time.Minute)
			i.Comments = []linear.Comment{
				{Body: DriftCommentPrefix + "\n- SHL-1 changed", CreatedAt: t1, UpdatedAt: t1},
				{Body: "Escalated by Plan Machine: PR closed.", CreatedAt: t2, UpdatedAt: t2},
			}
		}), BlockerStuckAgent, []BlockerAction{BlockerRetry, BlockerCancel, BlockerChart}},
		{"drift under explore still reports scope exception", linear.AuthorityExplore, planIssue("SHL-2", linear.KindBuild, linear.StateNeedsInput, func(i *linear.Issue) {
			i.Comments = []linear.Comment{{Body: DriftCommentPrefix + "\n- SHL-1 changed"}}
		}), BlockerScopeException, []BlockerAction{BlockerCancel, BlockerChart}},
		{"drift on canceled edge still reports canceled edge", "", planIssue("SHL-2", linear.KindBuild, linear.StateNeedsInput, blockedBy("SHL-1"), func(i *linear.Issue) {
			i.Comments = []linear.Comment{{Body: DriftCommentPrefix + "\n- SHL-1 changed"}}
		}), BlockerCanceledEdge, []BlockerAction{BlockerCancel, BlockerChart}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cards := ClearQueue(planGraph(tc.authority, canceledBlocker, tc.issue))
			if len(cards) != 1 {
				t.Fatalf("cards = %+v, want one", cards)
			}
			c := cards[0]
			if c.Type != tc.wantType || !slices.Equal(c.Actions, tc.actions) {
				t.Fatalf("type %q actions %v, want %q %v", c.Type, c.Actions, tc.wantType, tc.actions)
			}
			if c.Options == nil || c.Upstream == nil {
				t.Fatalf("options and upstream must be non-nil: %+v", c)
			}
			if !c.Allows(BlockerAnswer) && len(c.Options) != 0 {
				t.Fatalf("a card that takes no answer has options: %+v", c.Options)
			}
		})
	}
}

func TestClearQueueEmptyAndUpstream(t *testing.T) {
	if got := ClearQueue(planGraph("")); got == nil || len(got) != 0 {
		t.Fatalf("empty plan queue = %#v, want empty non-nil", got)
	}
	g := planGraph("",
		planIssue("SHL-1", linear.KindResearch, linear.StateDone, func(i *linear.Issue) {
			i.Result = &linear.ResultRecord{Body: "## Result\n\nBuilt two prototypes.\n"}
		}),
		planIssue("SHL-2", linear.KindResearch, linear.StateDone),
		planIssue("SHL-3", linear.KindDecision, linear.StateReady, blockedBy("SHL-1", "SHL-2")),
	)
	cards := ClearQueue(g)
	if len(cards) != 1 || len(cards[0].Upstream) != 1 {
		t.Fatalf("cards = %+v", cards)
	}
	up := cards[0].Upstream[0]
	if up.Key != "SHL-1" || up.Result != "## Result\n\nBuilt two prototypes." || up.URL == "" {
		t.Fatalf("upstream = %+v", up)
	}
}

func TestBlockerParsers(t *testing.T) {
	if got, err := ParseBlockerType("canceled_edge"); err != nil || got != BlockerCanceledEdge {
		t.Fatalf("ParseBlockerType = %q, %v", got, err)
	}
	if got, err := ParseBlockerType("upstream_drift"); err != nil || got != BlockerUpstreamDrift {
		t.Fatalf("ParseBlockerType(upstream_drift) = %q, %v", got, err)
	}
	if _, err := ParseBlockerType("review"); err == nil {
		t.Fatal("unknown type accepted")
	}
	if got, err := ParseBlockerAction("retry"); err != nil || got != BlockerRetry {
		t.Fatalf("ParseBlockerAction = %q, %v", got, err)
	}
	if got, err := ParseBlockerAction("reject"); err != nil || got != BlockerReject {
		t.Fatalf("ParseBlockerAction(reject) = %q, %v", got, err)
	}
	if _, err := ParseBlockerAction("skip"); err == nil {
		t.Fatal("skip is not a server action")
	}
}
