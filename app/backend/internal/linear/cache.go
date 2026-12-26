package linear

import (
	"context"
	"slices"
	"sync"
	"time"
)

const (
	defaultGraphTTL    = 20 * time.Second
	defaultSchemaTTL   = 5 * time.Minute
	defaultProjectsTTL = 30 * time.Second
)

// GraphFetcher is the minimal Linear read interface consumed by HostCache.
type GraphFetcher interface {
	ListProjects(ctx context.Context) ([]ProjectSummary, error)
	GetProjectGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error)
	GetProjectRevision(ctx context.Context, projectID string) (time.Time, error)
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

type cachedProjects struct {
	projects  []ProjectSummary
	fetchedAt time.Time
}

type inflightGraph struct {
	done  chan struct{}
	graph *PlanGraph
	err   error
}

type inflightProjects struct {
	done     chan struct{}
	projects []ProjectSummary
	err      error
}

// HostCache is a shared, strictly in-memory Linear cache inside `xk serve`
// (Constitution II — zero local plan database). It deduplicates concurrent
// fetches per project ID and caches team schemas separately so multiple
// workspaces or SSE viewers on one host never multiply Linear API traffic.
type HostCache struct {
	fetcher     GraphFetcher
	graphTTL    time.Duration
	schemaTTL   time.Duration
	projectsTTL time.Duration
	nowFn       func() time.Time

	mu               sync.Mutex
	graphs           map[string]cachedGraph
	schemas          map[string]cachedSchema
	inFlight         map[string]*inflightGraph
	projects         *cachedProjects
	projectsInFlight *inflightProjects
	// probed holds, per project ID, the newest probed revision a refetch has
	// already answered. It stops a probe that stays ahead of the graph (a
	// comment on an archived issue) from refetching on every check.
	probed map[string]time.Time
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

// WithProjectsTTL overrides the project list cache TTL.
func WithProjectsTTL(d time.Duration) CacheOption {
	return func(c *HostCache) {
		if d > 0 {
			c.projectsTTL = d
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
		fetcher:     fetcher,
		graphTTL:    defaultGraphTTL,
		schemaTTL:   defaultSchemaTTL,
		projectsTTL: defaultProjectsTTL,
		nowFn:       time.Now,
		graphs:      make(map[string]cachedGraph),
		schemas:     make(map[string]cachedSchema),
		inFlight:    make(map[string]*inflightGraph),
		probed:      make(map[string]time.Time),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(hc)
		}
	}
	return hc
}

// ListProjects returns the cached Linear project list if fresh, otherwise
// fetches once (deduplicating concurrent callers).
func (hc *HostCache) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	now := hc.nowFn()

	hc.mu.Lock()
	if hc.projects != nil && now.Sub(hc.projects.fetchedAt) < hc.projectsTTL {
		out := slices.Clone(hc.projects.projects)
		hc.mu.Unlock()
		return out, nil
	}
	if hc.projectsInFlight != nil {
		call := hc.projectsInFlight
		hc.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return nil, call.err
			}
			return slices.Clone(call.projects), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &inflightProjects{done: make(chan struct{})}
	hc.projectsInFlight = call
	hc.mu.Unlock()

	projects, err := hc.fetcher.ListProjects(ctx)

	hc.mu.Lock()
	call.projects = projects
	call.err = err
	close(call.done)
	current := hc.projectsInFlight == call
	if current {
		hc.projectsInFlight = nil
	}
	if current && err == nil {
		hc.projects = &cachedProjects{
			projects:  slices.Clone(projects),
			fetchedAt: hc.nowFn(),
		}
	}
	hc.mu.Unlock()

	if err != nil {
		return nil, err
	}
	return slices.Clone(projects), nil
}

// InvalidateProjects drops the cached project list and detaches any in-flight
// project list fetch so the next ListProjects call queries Linear fresh.
func (hc *HostCache) InvalidateProjects() {
	hc.mu.Lock()
	hc.projects = nil
	hc.projectsInFlight = nil
	hc.mu.Unlock()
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
	// A fetch that was invalidated while running may predate the write that
	// invalidated it, so it answers only the callers already waiting on it.
	current := hc.inFlight[key] == call
	if current {
		delete(hc.inFlight, key)
	}
	if current && err == nil && g != nil {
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

// FetchIfChanged runs the revision probe and re-fetches the full PlanGraph
// only if the project, an issue or a comment changed (or it isn't cached yet).
// Returns (graph, changed, err).
func (hc *HostCache) FetchIfChanged(ctx context.Context, idOrSlug string) (*PlanGraph, bool, error) {
	key := ExtractProjectSlug(idOrSlug)
	hc.mu.Lock()
	entry, ok := hc.graphs[key]
	var probed time.Time
	if ok && entry.graph != nil {
		probed = hc.probed[entry.graph.Project.ID]
	}
	hc.mu.Unlock()

	if !ok || entry.graph == nil || entry.graph.Project.ID == "" {
		g, err := hc.RefreshGraph(ctx, key)
		return g, err == nil, err
	}

	projectID := entry.graph.Project.ID
	remote, err := hc.fetcher.GetProjectRevision(ctx, projectID)
	if err != nil {
		return nil, false, err
	}
	if !remote.After(GraphRevision(entry.graph)) || !remote.After(probed) {
		return cloneGraph(entry.graph), false, nil
	}
	g, err := hc.RefreshGraph(ctx, key)
	if err != nil {
		return g, false, err
	}
	hc.mu.Lock()
	hc.probed[projectID] = remote
	hc.mu.Unlock()
	return g, true, nil
}

// GraphRevision is the latest updatedAt across the graph's project, issues and
// comments.
func GraphRevision(g *PlanGraph) time.Time {
	if g == nil {
		return time.Time{}
	}
	rev := g.Project.UpdatedAt
	for _, iss := range g.Issues {
		if iss.UpdatedAt.After(rev) {
			rev = iss.UpdatedAt
		}
		for _, c := range iss.Comments {
			if c.UpdatedAt.After(rev) {
				rev = c.UpdatedAt
			}
		}
	}
	return rev
}

// RefreshGraph invalidates the cached project graph and fetches a fresh copy.
func (hc *HostCache) RefreshGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error) {
	hc.InvalidateGraph(idOrSlug)
	return hc.GetGraph(ctx, idOrSlug)
}

// InvalidateGraph drops any cached PlanGraph for idOrSlug and detaches any
// fetch in progress, so the next read starts a new one.
func (hc *HostCache) InvalidateGraph(idOrSlug string) {
	key := ExtractProjectSlug(idOrSlug)
	hc.mu.Lock()
	if entry, ok := hc.graphs[key]; ok && entry.graph != nil {
		delete(hc.graphs, entry.graph.Project.SlugID)
		delete(hc.graphs, entry.graph.Project.ID)
		delete(hc.inFlight, entry.graph.Project.SlugID)
		delete(hc.inFlight, entry.graph.Project.ID)
	}
	delete(hc.graphs, key)
	delete(hc.inFlight, key)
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
