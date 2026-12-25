package linear

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubFetcher struct {
	graphCalls   atomic.Int32
	updatedCalls atomic.Int32
	schemaCalls  atomic.Int32
	delay        time.Duration
	updatedAt    time.Time
}

func (s *stubFetcher) GetProjectGraph(_ context.Context, slug string) (*PlanGraph, error) {
	s.graphCalls.Add(1)
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	return &PlanGraph{
		Project: Project{ID: "proj-1", SlugID: slug, Name: "Test", UpdatedAt: s.updatedAt},
		Issues:  []Issue{{Identifier: "SHL-1", CanonicalState: StateReady}},
	}, nil
}

func (s *stubFetcher) GetProjectRevision(_ context.Context, _ string) (time.Time, error) {
	s.updatedCalls.Add(1)
	return s.updatedAt, nil
}

func (s *stubFetcher) GetTeamSchema(_ context.Context, teamID string) (TeamSchema, error) {
	s.schemaCalls.Add(1)
	return TeamSchema{TeamID: teamID, TeamKey: "SHL"}, nil
}

func TestHostCache_DedupAndTTLAndFetchIfChanged(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	f := &stubFetcher{delay: 25 * time.Millisecond, updatedAt: now}
	hc := NewHostCache(f,
		WithGraphTTL(30*time.Second),
		WithSchemaTTL(5*time.Minute),
		WithClock(func() time.Time { return now }),
	)

	// 5 concurrent callers -> exactly 1 upstream GraphQL fetch (singleflight).
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g, err := hc.GetGraph(context.Background(), "573761b6c268")
			if err != nil || g == nil {
				t.Errorf("GetGraph failed: %v", err)
			}
		}()
	}
	wg.Wait()
	if got := f.graphCalls.Load(); got != 1 {
		t.Fatalf("expected 1 deduplicated graph fetch, got %d", got)
	}

	// FetchIfChanged with unchanged remote updatedAt -> skips full graph fetch.
	_, changed, err := hc.FetchIfChanged(context.Background(), "573761b6c268")
	if err != nil || changed {
		t.Fatalf("expected changed=false, got changed=%v err=%v", changed, err)
	}
	if f.graphCalls.Load() != 1 || f.updatedCalls.Load() != 1 {
		t.Fatalf("expected 1 graph call and 1 revision probe, got %d/%d", f.graphCalls.Load(), f.updatedCalls.Load())
	}

	// Remote project advances -> FetchIfChanged refreshes full graph.
	f.updatedAt = now.Add(time.Minute)
	_, changed, err = hc.FetchIfChanged(context.Background(), "573761b6c268")
	if err != nil || !changed {
		t.Fatalf("expected changed=true, got changed=%v err=%v", changed, err)
	}
	if f.graphCalls.Load() != 2 {
		t.Fatalf("expected 2 graph calls after remote update, got %d", f.graphCalls.Load())
	}

	// Team schema cache hits until invalidated.
	_, _ = hc.GetTeamSchema(context.Background(), "t1")
	_, _ = hc.GetTeamSchema(context.Background(), "t1")
	if f.schemaCalls.Load() != 1 {
		t.Fatalf("expected 1 cached schema call, got %d", f.schemaCalls.Load())
	}
	hc.InvalidateTeamSchema("t1")
	_, _ = hc.GetTeamSchema(context.Background(), "t1")
	if f.schemaCalls.Load() != 2 {
		t.Fatalf("expected 2 schema calls after invalidation, got %d", f.schemaCalls.Load())
	}
}

type revisionFetcher struct {
	stubFetcher
	issueUpdated   time.Time
	commentUpdated time.Time
	remote         time.Time
}

func (f *revisionFetcher) GetProjectGraph(ctx context.Context, slug string) (*PlanGraph, error) {
	g, err := f.stubFetcher.GetProjectGraph(ctx, slug)
	g.Issues[0].UpdatedAt = f.issueUpdated
	g.Issues[0].Comments = []Comment{{ID: "c1", UpdatedAt: f.commentUpdated}}
	return g, err
}

func (f *revisionFetcher) GetProjectRevision(context.Context, string) (time.Time, error) {
	f.updatedCalls.Add(1)
	return f.remote, nil
}

func TestHostCache_FetchIfChangedSeesIssueAndCommentEdits(t *testing.T) {
	base := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	f := &revisionFetcher{
		stubFetcher:    stubFetcher{updatedAt: base},
		issueUpdated:   base.Add(time.Minute),
		commentUpdated: base.Add(2 * time.Minute),
		remote:         base.Add(2 * time.Minute),
	}
	hc := NewHostCache(f)
	ctx := context.Background()
	if _, err := hc.GetGraph(ctx, "573761b6c268"); err != nil {
		t.Fatalf("GetGraph: %v", err)
	}
	check := func(step string, wantChanged bool, wantGraphCalls int32) {
		t.Helper()
		_, changed, err := hc.FetchIfChanged(ctx, "573761b6c268")
		if err != nil || changed != wantChanged {
			t.Fatalf("%s: changed=%v err=%v, want changed=%v", step, changed, err, wantChanged)
		}
		if got := f.graphCalls.Load(); got != wantGraphCalls {
			t.Fatalf("%s: graph calls = %d, want %d", step, got, wantGraphCalls)
		}
	}
	check("nothing edited (newest is a comment)", false, 1)

	f.issueUpdated = base.Add(3 * time.Minute)
	f.remote = f.issueUpdated
	check("issue edited, project timestamp unchanged", true, 2)

	f.commentUpdated = base.Add(4 * time.Minute)
	f.remote = f.commentUpdated
	check("comment edited", true, 3)

	// A probe the graph can never reach must refetch once, not every time.
	f.remote = base.Add(time.Hour)
	check("unreachable revision", true, 4)
	check("unreachable revision again", false, 4)
}

type gatedFetcher struct {
	stubFetcher
	started chan struct{}
	release chan struct{}
	version atomic.Int32
}

func (f *gatedFetcher) GetProjectGraph(context.Context, string) (*PlanGraph, error) {
	name := "v1"
	if f.version.Load() > 0 {
		name = "v2"
	}
	if f.graphCalls.Add(1) == 1 {
		close(f.started)
		<-f.release
	}
	return &PlanGraph{Project: Project{ID: "proj-1", SlugID: "573761b6c268", Name: name}}, nil
}

// A fetch already running when the graph is invalidated read pre-write data:
// it must neither serve later callers nor repopulate the cache.
func TestHostCache_InvalidateDropsInFlightFetch(t *testing.T) {
	f := &gatedFetcher{started: make(chan struct{}), release: make(chan struct{})}
	hc := NewHostCache(f)
	ctx := context.Background()

	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := hc.GetGraph(ctx, "573761b6c268"); err != nil {
			t.Errorf("early GetGraph: %v", err)
		}
	}()
	<-f.started
	f.version.Store(1) // a write lands
	hc.InvalidateGraph("573761b6c268")

	g, err := hc.GetGraph(ctx, "573761b6c268")
	if err != nil || g.Project.Name != "v2" {
		t.Fatalf("GetGraph after invalidate = %+v, %v; want v2", g, err)
	}
	close(f.release)
	<-done

	g, err = hc.GetGraph(ctx, "573761b6c268")
	if err != nil || g.Project.Name != "v2" {
		t.Fatalf("cached graph = %+v, %v; want v2 to survive the late fetch", g, err)
	}
}
