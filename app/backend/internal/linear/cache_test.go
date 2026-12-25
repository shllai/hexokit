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

func (s *stubFetcher) GetProjectUpdatedAt(_ context.Context, _ string) (time.Time, error) {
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
		t.Fatalf("expected 1 graph call and 1 updatedAt check, got %d/%d", f.graphCalls.Load(), f.updatedCalls.Load())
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
