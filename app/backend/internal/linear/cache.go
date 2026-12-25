package linear

import (
	"context"
	"sync"
	"time"
)

const (
	defaultGraphTTL  = 20 * time.Second
	defaultSchemaTTL = 5 * time.Minute
)

// GraphFetcher is the minimal Linear read interface consumed by HostCache.
type GraphFetcher interface {
	GetProjectGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error)
	GetProjectUpdatedAt(ctx context.Context, projectID string) (time.Time, error)
	GetTeamSchema(ctx context.Context, teamID string) (TeamSchema, error)
}

type cachedGraph struct {
	graph     *PlanGraph
	fetchedAt time.Time
}

type cachedSchema struct {
	schema    TeamSchema
	fetchedAt time.Time
}

type inflightGraph struct {
	done  chan struct{}
	graph *PlanGraph
	err   error
}

// HostCache is a shared, strictly in-memory Linear cache inside `xk serve`
// (Constitution II — zero local plan database). It deduplicates concurrent
// fetches per project ID and caches team schemas separately so multiple
// workspaces or SSE viewers on one host never multiply Linear API traffic.
type HostCache struct {
	fetcher   GraphFetcher
	graphTTL  time.Duration
	schemaTTL time.Duration
	nowFn     func() time.Time

	mu        sync.Mutex
	graphs    map[string]cachedGraph
	schemas   map[string]cachedSchema
	inFlight  map[string]*inflightGraph
}

// CacheOption tunes HostCache TTLs or clock (useful for tests).
type CacheOption func(*HostCache)

// WithGraphTTL overrides the project graph cache TTL.
func WithGraphTTL(d time.Duration) CacheOption {
	return func(c *HostCache) {
		if d > 0 {
			c.graphTTL = d
		}
	}
}

// WithSchemaTTL overrides the team schema cache TTL.
func WithSchemaTTL(d time.Duration) CacheOption {
	return func(c *HostCache) {
		if d > 0 {
			c.schemaTTL = d
		}
	}
}

// WithClock overrides time.Now for deterministic cache expiration tests.
func WithClock(fn func() time.Time) CacheOption {
	return func(c *HostCache) {
		if fn != nil {
			c.nowFn = fn
		}
	}
}

// NewHostCache builds an in-memory HostCache over fetcher.
func NewHostCache(fetcher GraphFetcher, opts ...CacheOption) *HostCache {
	hc := &HostCache{
		fetcher:   fetcher,
		graphTTL:  defaultGraphTTL,
		schemaTTL: defaultSchemaTTL,
		nowFn:     time.Now,
		graphs:    make(map[string]cachedGraph),
		schemas:   make(map[string]cachedSchema),
		inFlight:  make(map[string]*inflightGraph),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(hc)
		}
	}
	return hc
}

// GetGraph returns a cached PlanGraph if fresh, otherwise fetches once per
// project key (deduplicating concurrent callers).
func (hc *HostCache) GetGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error) {
	key := ExtractProjectSlug(idOrSlug)
	now := hc.nowFn()

	hc.mu.Lock()
	if entry, ok := hc.graphs[key]; ok && now.Sub(entry.fetchedAt) < hc.graphTTL {
		g := cloneGraph(entry.graph)
		hc.mu.Unlock()
		return g, nil
	}
	if call, ok := hc.inFlight[key]; ok {
		hc.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return nil, call.err
			}
			return cloneGraph(call.graph), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &inflightGraph{done: make(chan struct{})}
	hc.inFlight[key] = call
	hc.mu.Unlock()

	g, err := hc.fetcher.GetProjectGraph(ctx, key)

	hc.mu.Lock()
	call.graph = g
	call.err = err
	close(call.done)
	delete(hc.inFlight, key)
	if err == nil && g != nil {
		entry := cachedGraph{graph: cloneGraph(g), fetchedAt: hc.nowFn()}
		hc.graphs[key] = entry
		if g.Project.SlugID != "" {
			hc.graphs[g.Project.SlugID] = entry
		}
		if g.Project.ID != "" {
			hc.graphs[g.Project.ID] = entry
		}
	}
	hc.mu.Unlock()

	if err != nil {
		return nil, err
	}
	return cloneGraph(g), nil
}

// FetchIfChanged performs a cheap 1-field updatedAt probe and only re-fetches
// the full PlanGraph if the project changed (or isn't cached yet). Returns
// (graph, changed, err).
func (hc *HostCache) FetchIfChanged(ctx context.Context, idOrSlug string) (*PlanGraph, bool, error) {
	key := ExtractProjectSlug(idOrSlug)
	hc.mu.Lock()
	entry, ok := hc.graphs[key]
	hc.mu.Unlock()

	if !ok || entry.graph == nil || entry.graph.Project.ID == "" {
		g, err := hc.RefreshGraph(ctx, key)
		return g, err == nil, err
	}

	remoteUpdated, err := hc.fetcher.GetProjectUpdatedAt(ctx, entry.graph.Project.ID)
	if err != nil {
		return nil, false, err
	}
	if !remoteUpdated.After(entry.graph.Project.UpdatedAt) {
		return cloneGraph(entry.graph), false, nil
	}
	g, err := hc.RefreshGraph(ctx, key)
	return g, err == nil, err
}

// RefreshGraph invalidates the cached project graph and fetches a fresh copy.
func (hc *HostCache) RefreshGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error) {
	hc.InvalidateGraph(idOrSlug)
	return hc.GetGraph(ctx, idOrSlug)
}

// InvalidateGraph drops any cached PlanGraph for idOrSlug.
func (hc *HostCache) InvalidateGraph(idOrSlug string) {
	key := ExtractProjectSlug(idOrSlug)
	hc.mu.Lock()
	if entry, ok := hc.graphs[key]; ok && entry.graph != nil {
		delete(hc.graphs, entry.graph.Project.SlugID)
		delete(hc.graphs, entry.graph.Project.ID)
	}
	delete(hc.graphs, key)
	hc.mu.Unlock()
}

// GetTeamSchema returns a cached TeamSchema if fresh, else fetches it.
func (hc *HostCache) GetTeamSchema(ctx context.Context, teamID string) (TeamSchema, error) {
	now := hc.nowFn()
	hc.mu.Lock()
	if entry, ok := hc.schemas[teamID]; ok && now.Sub(entry.fetchedAt) < hc.schemaTTL {
		s := entry.schema
		hc.mu.Unlock()
		return s, nil
	}
	hc.mu.Unlock()

	s, err := hc.fetcher.GetTeamSchema(ctx, teamID)
	if err != nil {
		return TeamSchema{}, err
	}
	hc.mu.Lock()
	hc.schemas[teamID] = cachedSchema{schema: s, fetchedAt: hc.nowFn()}
	hc.mu.Unlock()
	return s, nil
}

// InvalidateTeamSchema drops the cached schema for teamID (call after writes).
func (hc *HostCache) InvalidateTeamSchema(teamID string) {
	hc.mu.Lock()
	delete(hc.schemas, teamID)
	hc.mu.Unlock()
}

func cloneGraph(g *PlanGraph) *PlanGraph {
	if g == nil {
		return nil
	}
	cp := *g
	cp.Project.Teams = append([]TeamRef(nil), g.Project.Teams...)
	cp.Issues = make([]Issue, len(g.Issues))
	for i, iss := range g.Issues {
		ic := iss
		ic.Labels = append([]string(nil), iss.Labels...)
		ic.Blocks = append([]string(nil), iss.Blocks...)
		ic.BlockedBy = append([]string(nil), iss.BlockedBy...)
		ic.BlockRelationIDs = append([]RelationRef(nil), iss.BlockRelationIDs...)
		ic.Comments = append([]Comment(nil), iss.Comments...)
		if iss.Result != nil {
			rc := *iss.Result
			ic.Result = &rc
		}
		cp.Issues[i] = ic
	}
	return &cp
}
