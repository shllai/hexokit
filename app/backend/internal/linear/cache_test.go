package linear

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubFetcher struct {
	projectsCalls atomic.Int32
	graphCalls    atomic.Int32
	updatedCalls  atomic.Int32
	schemaCalls   atomic.Int32
	delay         time.Duration
	updatedAt     time.Time
	projects      []ProjectSummary
}

func (s *stubFetcher) ListProjects(_ context.Context) ([]ProjectSummary, error) {
	s.projectsCalls.Add(1)
	if s.delay > 0 {
		time.Sleep(s.delay)
	}
	if s.projects != nil {
		return s.projects, nil
	}
	return []ProjectSummary{{ID: "proj-1", SlugID: "573761b6c268", Name: "Test", State: "started"}}, nil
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

func TestHostCache_ListProjectsDedupTTLAndInvalidate(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	f := &stubFetcher{
		delay: 25 * time.Millisecond,
		projects: []ProjectSummary{
			{ID: "p1", SlugID: "aaaa1111aaaa", Name: "Plan A", State: "started"},
		},
	}
	hc := NewHostCache(f,
		WithProjectsTTL(30*time.Second),
		WithClock(func() time.Time { return now }),
	)

	// 5 concurrent callers -> 1 singleflight fetch.
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			list, err := hc.ListProjects(context.Background())
			if err != nil || len(list) != 1 || list[0].SlugID != "aaaa1111aaaa" {
				t.Errorf("ListProjects failed: %v %v", list, err)
			}
		}()
	}
	wg.Wait()
	if got := f.projectsCalls.Load(); got != 1 {
		t.Fatalf("expected 1 deduplicated ListProjects call, got %d", got)
	}

	// Returned slice is cloned so caller mutations cannot corrupt cache.
	gotList, err := hc.ListProjects(context.Background())
	if err != nil {
		t.Fatalf("cached ListProjects: %v", err)
	}
	gotList[0].Name = "Mutated"
	gotAgain, _ := hc.ListProjects(context.Background())
	if gotAgain[0].Name != "Plan A" {
		t.Fatalf("cache was mutated via returned slice: %+v", gotAgain)
	}
	if f.projectsCalls.Load() != 1 {
		t.Fatalf("expected cache hit within TTL, got %d calls", f.projectsCalls.Load())
	}

	// InvalidateProjects forces next call to hit upstream.
	hc.InvalidateProjects()
	f.projects = append(f.projects, ProjectSummary{ID: "p2", SlugID: "bbbb2222bbbb", Name: "Plan B", State: "planned"})
	gotAfterInv, err := hc.ListProjects(context.Background())
	if err != nil || len(gotAfterInv) != 2 {
		t.Fatalf("ListProjects after invalidate: %+v, %v", gotAfterInv, err)
	}
	if f.projectsCalls.Load() != 2 {
		t.Fatalf("expected 2 calls after invalidate, got %d", f.projectsCalls.Load())
	}

	// Advancing past TTL expires the cache.
	now = now.Add(31 * time.Second)
	if _, err := hc.ListProjects(context.Background()); err != nil {
		t.Fatalf("ListProjects after TTL: %v", err)
	}
	if f.projectsCalls.Load() != 3 {
		t.Fatalf("expected 3 calls after TTL expiry, got %d", f.projectsCalls.Load())
	}
}

type gatedProjectsFetcher struct {
	stubFetcher
	started chan struct{}
	release chan struct{}
	version atomic.Int32
}

func (f *gatedProjectsFetcher) ListProjects(context.Context) ([]ProjectSummary, error) {
	name := "v1"
	if f.version.Load() > 0 {
		name = "v2"
	}
	if f.projectsCalls.Add(1) == 1 {
		close(f.started)
		<-f.release
	}
	return []ProjectSummary{{ID: "p1", SlugID: "aaaa1111aaaa", Name: name}}, nil
}

func TestHostCache_InvalidateProjectsDropsInFlightFetch(t *testing.T) {
	f := &gatedProjectsFetcher{started: make(chan struct{}), release: make(chan struct{})}
	hc := NewHostCache(f)
	ctx := context.Background()

	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, err := hc.ListProjects(ctx); err != nil {
			t.Errorf("early ListProjects: %v", err)
		}
	}()
	<-f.started
	f.version.Store(1)
	hc.InvalidateProjects()

	got, err := hc.ListProjects(ctx)
	if err != nil || len(got) != 1 || got[0].Name != "v2" {
		t.Fatalf("ListProjects after invalidate = %+v, %v; want v2", got, err)
	}
	close(f.release)
	<-done

	got, err = hc.ListProjects(ctx)
	if err != nil || len(got) != 1 || got[0].Name != "v2" {
		t.Fatalf("cached projects = %+v, %v; want v2 to survive the late fetch", got, err)
	}
}

type batchStubFetcher struct {
	mu           sync.Mutex
	graphs       map[string]*PlanGraph
	revisions    map[string]time.Time
	graphCalls   map[string]int
	batchCalls   int
	batchIDs     [][]string
	schemaCalls  int
	rateLimitErr *RateLimitError
}

func (b *batchStubFetcher) ListProjects(context.Context) ([]ProjectSummary, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rateLimitErr != nil {
		return nil, b.rateLimitErr
	}
	var out []ProjectSummary
	for _, g := range b.graphs {
		out = append(out, ProjectSummary{ID: g.Project.ID, SlugID: g.Project.SlugID, Name: g.Project.Name})
	}
	return out, nil
}

func (b *batchStubFetcher) GetProjectGraph(_ context.Context, slug string) (*PlanGraph, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rateLimitErr != nil {
		return nil, b.rateLimitErr
	}
	b.graphCalls[slug]++
	return cloneGraph(b.graphs[slug]), nil
}

func (b *batchStubFetcher) GetProjectRevision(_ context.Context, projectID string) (time.Time, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rateLimitErr != nil {
		return time.Time{}, b.rateLimitErr
	}
	return b.revisions[projectID], nil
}

func (b *batchStubFetcher) GetProjectRevisions(_ context.Context, projectIDs []string) (map[string]time.Time, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.batchCalls++
	b.batchIDs = append(b.batchIDs, append([]string(nil), projectIDs...))
	if b.rateLimitErr != nil {
		return nil, b.rateLimitErr
	}
	out := make(map[string]time.Time, len(projectIDs))
	for _, id := range projectIDs {
		out[id] = b.revisions[id]
	}
	return out, nil
}

func (b *batchStubFetcher) GetTeamSchema(_ context.Context, teamID string) (TeamSchema, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.schemaCalls++
	if b.rateLimitErr != nil {
		return TeamSchema{}, b.rateLimitErr
	}
	return TeamSchema{TeamID: teamID, TeamKey: "SHL"}, nil
}

func TestHostCache_ProbeBatchAdaptiveCadenceStretchAndStaleWhileError(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	pol := DefaultPolicy()
	f := &batchStubFetcher{
		graphs: map[string]*PlanGraph{
			"plan-active": {
				Project: Project{ID: "id-active", SlugID: "plan-active", Name: "Active", State: "started", UpdatedAt: now, Policy: pol},
				Issues:  []Issue{{Identifier: "SHL-1", Kind: KindBuild, Actor: ActorAI, CanonicalState: StateInProgress, UpdatedAt: now}},
			},
			"plan-hitl": {
				Project: Project{ID: "id-hitl", SlugID: "plan-hitl", Name: "HITL", State: "started", UpdatedAt: now, Policy: pol},
				Issues:  []Issue{{Identifier: "SHL-2", Kind: KindDecision, Actor: ActorHuman, CanonicalState: StateNeedsInput, UpdatedAt: now}},
			},
			"plan-done": {
				Project: Project{ID: "id-done", SlugID: "plan-done", Name: "Done", State: "completed", UpdatedAt: now, Policy: pol},
				Issues:  []Issue{{Identifier: "SHL-3", Kind: KindBuild, Actor: ActorAI, CanonicalState: StateDone, UpdatedAt: now}},
			},
		},
		revisions: map[string]time.Time{
			"id-active": now,
			"id-hitl":   now,
			"id-done":   now,
		},
		graphCalls: map[string]int{},
	}

	hc := NewHostCache(f, WithClock(func() time.Time { return now }))
	ctx := context.Background()
	refs := []string{"plan-active", "plan-hitl", "plan-done"}

	// Cold warm-up fetches each graph once.
	out := hc.ProbeBatch(ctx, refs, ProbeBatchOptions{})
	if len(out) != 3 || f.graphCalls["plan-active"] != 1 || f.graphCalls["plan-hitl"] != 1 || f.graphCalls["plan-done"] != 1 {
		t.Fatalf("warm-up calls=%v out=%+v", f.graphCalls, out)
	}
	if out["plan-active"].Tier != PollTierActive || out["plan-hitl"].Tier != PollTierHITLQuiescent || out["plan-done"].Tier != PollTierCompleted {
		t.Fatalf("tiers = (%s, %s, %s)", out["plan-active"].Tier, out["plan-hitl"].Tier, out["plan-done"].Tier)
	}

	// 30s later: none are due (active is 60s, HITL 4m, completed 20m) -> 0 batch calls!
	now = now.Add(30 * time.Second)
	out = hc.ProbeBatch(ctx, refs, ProbeBatchOptions{})
	if f.batchCalls != 0 || !out["plan-active"].Skipped || !out["plan-hitl"].Skipped || !out["plan-done"].Skipped {
		t.Fatalf("30s probe should skip all: batchCalls=%d out=%+v", f.batchCalls, out)
	}

	// At +60s: only plan-active is due -> 1 probe covering id-active only; unchanged -> 0 graph refetches.
	now = now.Add(30 * time.Second)
	out = hc.ProbeBatch(ctx, refs, ProbeBatchOptions{})
	if f.batchCalls != 1 || len(f.batchIDs[0]) != 1 || f.batchIDs[0][0] != "id-active" {
		t.Fatalf("60s batch = %d %v, want 1 call with [id-active]", f.batchCalls, f.batchIDs)
	}
	if out["plan-active"].Changed || f.graphCalls["plan-active"] != 1 {
		t.Fatalf("unchanged active plan unexpectedly refetched")
	}

	// Force wake on HITL plan at +70s -> bypasses 4m cadence; remote changed -> refetches plan-hitl only.
	now = now.Add(10 * time.Second)
	f.revisions["id-hitl"] = now
	f.graphs["plan-hitl"].Project.UpdatedAt = now
	out = hc.ProbeBatch(ctx, refs, ProbeBatchOptions{ForceRefs: map[string]bool{"plan-hitl": true}})
	if !out["plan-hitl"].Changed || f.graphCalls["plan-hitl"] != 2 || f.graphCalls["plan-active"] != 1 {
		t.Fatalf("forced HITL wake: out=%+v graphCalls=%v", out["plan-hitl"], f.graphCalls)
	}

	// Low budget (< 20%) stretches active cadence 2x (60s -> 120s) until reset.
	hLow := http.Header{}
	hLow.Set("X-RateLimit-Requests-Limit", "2500")
	hLow.Set("X-RateLimit-Requests-Remaining", "250")
	hLow.Set("X-RateLimit-Requests-Reset", strconv.FormatInt(now.Add(10*time.Minute).UnixMilli(), 10))
	hc.Governor().ObserveResponse(hLow, http.StatusOK, false, now)
	now = now.Add(80 * time.Second) // 90s since id-active was probed (< 120s stretched)
	prevBatches := f.batchCalls
	out = hc.ProbeBatch(ctx, refs, ProbeBatchOptions{})
	if f.batchCalls != prevBatches || !out["plan-active"].Skipped {
		t.Fatalf("expected active plan stretched to 120s under low budget: batches %d -> %d", prevBatches, f.batchCalls)
	}

	// Advance past 20m -> all 3 plans due together -> ONE batched aliased call for all 3!
	now = now.Add(25 * time.Minute)
	out = hc.ProbeBatch(ctx, refs, ProbeBatchOptions{})
	if f.batchCalls != prevBatches+1 || len(f.batchIDs[len(f.batchIDs)-1]) != 3 || !out["plan-done"].Probed {
		t.Fatalf("expected 1 batched call for all 3 due plans, got %v out=%+v", f.batchIDs, out["plan-done"])
	}

	// Rate limit 429: stale-while-error returns cached graphs marked Stale=true instead of failing.
	resetAt := now.Add(5 * time.Minute)
	h429 := http.Header{}
	h429.Set("X-RateLimit-Requests-Reset", strconv.FormatInt(resetAt.UnixMilli(), 10))
	hc.Governor().ObserveResponse(h429, http.StatusTooManyRequests, false, now)
	f.rateLimitErr = &RateLimitError{ResetAt: resetAt, Message: "quota exhausted"}

	hc.InvalidateGraph("plan-active") // Even after invalidation, lastGood survives for stale-while-error!
	gStale, err := hc.GetGraph(ctx, "plan-active")
	if err != nil {
		t.Fatalf("GetGraph during 429 should serve stale-while-error, got err=%v", err)
	}
	if !gStale.Stale || gStale.RateLimitedUntil == nil || !gStale.RateLimitedUntil.Equal(resetAt) {
		t.Fatalf("stale graph metadata = %+v", gStale)
	}

	// Cold cache with no prior lastGood returns ErrRateLimited cleanly.
	if _, err := hc.GetGraph(ctx, "never-seen-plan"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("cold cache GetGraph during 429 = %v, want ErrRateLimited", err)
	}

	// Background ProbeBatch while paused makes 0 HTTP calls and returns stale graphs.
	prevBatches = f.batchCalls
	out = hc.ProbeBatch(ctx, refs, ProbeBatchOptions{ForceRefs: map[string]bool{"plan-active": true}})
	if f.batchCalls != prevBatches || !out["plan-active"].Skipped || !out["plan-active"].Graph.Stale {
		t.Fatalf("paused ProbeBatch should make 0 calls and serve stale: batches=%d out=%+v", f.batchCalls, out["plan-active"])
	}
}

func TestHostCache_Schema45mTTLAndCachedClient(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	f := &batchStubFetcher{
		graphs: map[string]*PlanGraph{
			"p1": {Project: Project{ID: "id-1", SlugID: "p1", Name: "P1", UpdatedAt: now}},
		},
		revisions:  map[string]time.Time{"id-1": now},
		graphCalls: map[string]int{},
	}
	hc := NewHostCache(f, WithClock(func() time.Time { return now }))
	cc := NewCachedClient(hc, nil)

	if _, err := cc.GetTeamSchema(context.Background(), "team-1"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(40 * time.Minute) // Within 45m default TTL
	if _, err := cc.GetTeamSchema(context.Background(), "team-1"); err != nil {
		t.Fatal(err)
	}
	if f.schemaCalls != 1 {
		t.Fatalf("schemaCalls within 45m = %d, want 1", f.schemaCalls)
	}
	now = now.Add(6 * time.Minute) // Past 45m TTL
	if _, err := cc.GetTeamSchema(context.Background(), "team-1"); err != nil {
		t.Fatal(err)
	}
	if f.schemaCalls != 2 {
		t.Fatalf("schemaCalls after 45m = %d, want 2", f.schemaCalls)
	}
}
