package linear

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	defaultGraphTTL    = 60 * time.Second
	defaultSchemaTTL   = 45 * time.Minute
	defaultProjectsTTL = 30 * time.Second
)

// GraphFetcher is the minimal Linear read interface consumed by HostCache.
type GraphFetcher interface {
	ListProjects(ctx context.Context) ([]ProjectSummary, error)
	GetProjectGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error)
	GetProjectRevision(ctx context.Context, projectID string) (time.Time, error)
	GetTeamSchema(ctx context.Context, teamID string) (TeamSchema, error)
}

// LabeledProjectFetcher is an optional extension of GraphFetcher that queries
// Linear projects filtered server-side by a Project Label name.
type LabeledProjectFetcher interface {
	ListProjectsByLabel(ctx context.Context, label string) ([]ProjectSummary, error)
}

// ViewerFetcher is an optional extension of GraphFetcher that resolves the
// authenticated Linear viewer.
type ViewerFetcher interface {
	Viewer(ctx context.Context) (Viewer, error)
}

// BatchRevisionFetcher is an optional extension of GraphFetcher that probes
// multiple project revisions in one aliased GraphQL HTTP request.
type BatchRevisionFetcher interface {
	GetProjectRevisions(ctx context.Context, projectIDs []string) (map[string]time.Time, error)
}

// ProbeBatchOptions tunes one HostCache.ProbeBatch call.
type ProbeBatchOptions struct {
	// ForceRefs bypasses adaptive cadence intervals for the named project
	// refs (e.g. local wakes or explicit human mutations).
	ForceRefs map[string]bool
	// MinIntervalOverride, when > 0, overrides the adaptive cadence interval
	// (useful for deterministic tests).
	MinIntervalOverride time.Duration
}

// ProbeOutcome summarizes the result of probing one project in ProbeBatch.
type ProbeOutcome struct {
	Graph   *PlanGraph
	Tier    PollTier
	Probed  bool
	Changed bool
	Skipped bool
	Err     error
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

type inflightSchema struct {
	done   chan struct{}
	schema TeamSchema
	err    error
}

type inflightProjects struct {
	done     chan struct{}
	projects []ProjectSummary
	err      error
}

type inflightViewer struct {
	done   chan struct{}
	viewer Viewer
	err    error
}

type projectListBucket struct {
	current  *cachedProjects
	lastGood *cachedProjects
	inFlight *inflightProjects
}

// HostCache is a shared, strictly in-memory Linear cache inside `xk serve`
// (Constitution II — zero local plan database). It deduplicates concurrent
// fetches per project ID and team ID, batches revision probes across bound
// projects, shares adaptive probe timestamps between HostLoop and planWatcher,
// and serves stale-while-error graphs when Linear rate-limits the host.
type HostCache struct {
	fetcher     GraphFetcher
	governor    *RateLimitGovernor
	graphTTL    time.Duration
	schemaTTL   time.Duration
	projectsTTL time.Duration
	nowFn       func() time.Time

	mu               sync.Mutex
	graphs           map[string]cachedGraph
	lastGoodGraphs   map[string]cachedGraph
	schemas          map[string]cachedSchema
	lastGoodSchemas  map[string]cachedSchema
	inFlight         map[string]*inflightGraph
	schemaInFlight   map[string]*inflightSchema
	projects         projectListBucket
	labeledProjects  map[string]*projectListBucket
	viewer           *Viewer
	viewerInFlight   *inflightViewer
	// probed holds, per project ID, the newest probed revision a refetch has
	// already answered. It stops a probe that stays ahead of the graph (a
	// comment on an archived issue) from refetching on every check.
	probed map[string]time.Time
	// lastProbedAt holds, per project ID, when the host last probed Linear for
	// that project's revision (shared across HostLoop and planWatcher).
	lastProbedAt map[string]time.Time
}

// CacheOption tunes HostCache TTLs, governor, or clock (useful for tests).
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

// WithCacheGovernor attaches an existing RateLimitGovernor to HostCache.
func WithCacheGovernor(gov *RateLimitGovernor) CacheOption {
	return func(c *HostCache) {
		if gov != nil {
			c.governor = gov
		}
	}
}

// NewHostCache builds an in-memory HostCache over fetcher.
func NewHostCache(fetcher GraphFetcher, opts ...CacheOption) *HostCache {
	hc := &HostCache{
		fetcher:         fetcher,
		governor:        NewRateLimitGovernor(),
		graphTTL:        defaultGraphTTL,
		schemaTTL:       defaultSchemaTTL,
		projectsTTL:     defaultProjectsTTL,
		nowFn:           time.Now,
		graphs:          make(map[string]cachedGraph),
		lastGoodGraphs:  make(map[string]cachedGraph),
		schemas:         make(map[string]cachedSchema),
		lastGoodSchemas: make(map[string]cachedSchema),
		inFlight:        make(map[string]*inflightGraph),
		schemaInFlight:  make(map[string]*inflightSchema),
		labeledProjects: make(map[string]*projectListBucket),
		probed:          make(map[string]time.Time),
		lastProbedAt:    make(map[string]time.Time),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(hc)
		}
	}
	return hc
}

// Governor returns the host's shared RateLimitGovernor.
func (hc *HostCache) Governor() *RateLimitGovernor {
	return hc.governor
}

func staleGraphClone(g *PlanGraph, resetAt time.Time) *PlanGraph {
	cp := cloneGraph(g)
	if cp == nil {
		return nil
	}
	cp.Stale = true
	if !resetAt.IsZero() {
		t := resetAt.UTC()
		cp.RateLimitedUntil = &t
		cp.StaleReason = fmt.Sprintf("Linear API rate-limited until %s; showing cached data", t.Format(time.RFC3339))
	} else {
		cp.StaleReason = "Linear API rate-limited; showing cached data"
	}
	return cp
}

func cloneProjectSummaries(in []ProjectSummary) []ProjectSummary {
	if in == nil {
		return nil
	}
	out := make([]ProjectSummary, len(in))
	for i, p := range in {
		cp := p
		if p.Lead != nil {
			l := *p.Lead
			cp.Lead = &l
		}
		if p.Labels != nil {
			cp.Labels = slices.Clone(p.Labels)
		}
		out[i] = cp
	}
	return out
}

func cloneViewer(v Viewer) Viewer {
	cp := v
	if v.Organization != nil {
		o := *v.Organization
		cp.Organization = &o
	}
	return cp
}

// ResolveViewer returns the cached Linear viewer for this partition, querying
// ViewerFetcher.Viewer at most once on success and deduplicating concurrent
// callers. Rate-limit cooldowns fail open without issuing a network request.
func (hc *HostCache) ResolveViewer(ctx context.Context) (Viewer, error) {
	hc.mu.Lock()
	if hc.viewer != nil {
		out := cloneViewer(*hc.viewer)
		hc.mu.Unlock()
		return out, nil
	}
	if paused, resetAt := hc.governor.IsPaused(hc.nowFn()); paused {
		hc.mu.Unlock()
		return Viewer{}, &RateLimitError{ResetAt: resetAt, Message: "viewer lookup paused until rate-limit reset"}
	}
	vf, ok := hc.fetcher.(ViewerFetcher)
	if !ok {
		hc.mu.Unlock()
		return Viewer{}, nil
	}
	if call := hc.viewerInFlight; call != nil {
		hc.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return Viewer{}, call.err
			}
			return cloneViewer(call.viewer), nil
		case <-ctx.Done():
			return Viewer{}, ctx.Err()
		}
	}
	call := &inflightViewer{done: make(chan struct{})}
	hc.viewerInFlight = call
	hc.mu.Unlock()

	v, err := vf.Viewer(ctx)

	hc.mu.Lock()
	call.viewer = v
	call.err = err
	close(call.done)
	if hc.viewerInFlight == call {
		hc.viewerInFlight = nil
	}
	if err == nil {
		cp := cloneViewer(v)
		hc.viewer = &cp
	}
	hc.mu.Unlock()

	if err != nil {
		return Viewer{}, err
	}
	return cloneViewer(v), nil
}

// ListProjects returns the cached Linear project list if fresh, otherwise
// fetches once (deduplicating concurrent callers). On rate limits it serves
// the last good list stale-while-error when available.
func (hc *HostCache) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	return hc.getOrFetchProjectList(ctx, &hc.projects, hc.fetcher.ListProjects)
}

// ListProjectsByLabel returns cached Linear projects carrying label (matched
// case-insensitively), deduplicating concurrent callers and serving the last
// good snapshot stale-while-error on rate limits. When the underlying fetcher
// does not implement LabeledProjectFetcher, it falls back to filtering the
// cached unfiltered ListProjects result by HasLabel(label).
func (hc *HostCache) ListProjectsByLabel(ctx context.Context, label string) ([]ProjectSummary, error) {
	trimmed := strings.TrimSpace(label)
	key := strings.ToLower(trimmed)
	if key == "" {
		return nil, errors.New("project label is required")
	}

	lf, ok := hc.fetcher.(LabeledProjectFetcher)
	if !ok {
		all, err := hc.ListProjects(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]ProjectSummary, 0, len(all))
		for _, p := range all {
			if p.HasLabel(key) {
				out = append(out, p)
			}
		}
		return out, nil
	}

	hc.mu.Lock()
	bucket := hc.labeledProjects[key]
	if bucket == nil {
		bucket = &projectListBucket{}
		hc.labeledProjects[key] = bucket
	}
	hc.mu.Unlock()

	return hc.getOrFetchProjectList(ctx, bucket, func(c context.Context) ([]ProjectSummary, error) {
		return lf.ListProjectsByLabel(c, trimmed)
	})
}

func (hc *HostCache) getOrFetchProjectList(
	ctx context.Context,
	bucket *projectListBucket,
	fetch func(context.Context) ([]ProjectSummary, error),
) ([]ProjectSummary, error) {
	now := hc.nowFn()

	hc.mu.Lock()
	if bucket.current != nil && now.Sub(bucket.current.fetchedAt) < hc.projectsTTL {
		out := cloneProjectSummaries(bucket.current.projects)
		hc.mu.Unlock()
		return out, nil
	}
	if paused, _ := hc.governor.IsPaused(now); paused && bucket.lastGood != nil {
		out := cloneProjectSummaries(bucket.lastGood.projects)
		hc.mu.Unlock()
		return out, nil
	}
	if bucket.inFlight != nil {
		call := bucket.inFlight
		hc.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return hc.staleBucketOnRateLimit(bucket, call.err)
			}
			return cloneProjectSummaries(call.projects), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &inflightProjects{done: make(chan struct{})}
	bucket.inFlight = call
	hc.mu.Unlock()

	projects, err := fetch(ctx)

	hc.mu.Lock()
	call.projects = projects
	call.err = err
	close(call.done)
	current := bucket.inFlight == call
	if current {
		bucket.inFlight = nil
	}
	if current && err == nil {
		cp := &cachedProjects{
			projects:  cloneProjectSummaries(projects),
			fetchedAt: hc.nowFn(),
		}
		bucket.current = cp
		bucket.lastGood = cp
	}
	hc.mu.Unlock()

	if err != nil {
		return hc.staleBucketOnRateLimit(bucket, err)
	}
	return cloneProjectSummaries(projects), nil
}

func (hc *HostCache) staleBucketOnRateLimit(bucket *projectListBucket, err error) ([]ProjectSummary, error) {
	if !errors.Is(err, ErrRateLimited) {
		return nil, err
	}
	hc.mu.Lock()
	defer hc.mu.Unlock()
	if bucket.lastGood != nil {
		return cloneProjectSummaries(bucket.lastGood.projects), nil
	}
	return nil, err
}

// InvalidateProjects drops the cached project lists (unfiltered and labeled)
// and detaches any in-flight project list fetches so subsequent calls query
// Linear fresh.
func (hc *HostCache) InvalidateProjects() {
	hc.mu.Lock()
	hc.projects.current = nil
	hc.projects.inFlight = nil
	for _, b := range hc.labeledProjects {
		b.current = nil
		b.inFlight = nil
	}
	hc.mu.Unlock()
}

// GetGraph returns a cached PlanGraph if fresh, otherwise fetches once per
// project key (deduplicating concurrent callers). If Linear rate-limits the
// host (or the governor is in cooldown) and a prior snapshot exists, it serves
// that snapshot stale-while-error with Stale: true instead of failing.
func (hc *HostCache) GetGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error) {
	return hc.getGraph(ctx, idOrSlug, false)
}

func (hc *HostCache) getGraph(ctx context.Context, idOrSlug string, bypassPause bool) (*PlanGraph, error) {
	key := ExtractProjectSlug(idOrSlug)
	now := hc.nowFn()

	hc.mu.Lock()
	if entry, ok := hc.graphs[key]; ok && now.Sub(entry.fetchedAt) < hc.graphTTL {
		g := cloneGraph(entry.graph)
		hc.mu.Unlock()
		return g, nil
	}
	if !bypassPause {
		if paused, resetAt := hc.governor.IsPaused(now); paused {
			if entry, ok := hc.lastGoodGraphs[key]; ok && entry.graph != nil {
				g := staleGraphClone(entry.graph, resetAt)
				hc.mu.Unlock()
				return g, nil
			}
		}
	}
	if call, ok := hc.inFlight[key]; ok {
		hc.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return hc.staleGraphOnRateLimit(key, call.err)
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
		nowAfter := hc.nowFn()
		clean := cloneGraph(g)
		clean.Stale = false
		clean.StaleReason = ""
		clean.RateLimitedUntil = nil
		entry := cachedGraph{graph: clean, fetchedAt: nowAfter}
		hc.storeGraphLocked(key, entry)
		if clean.Project.ID != "" {
			hc.lastProbedAt[clean.Project.ID] = nowAfter
		}
	}
	hc.mu.Unlock()

	if err != nil {
		return hc.staleGraphOnRateLimit(key, err)
	}
	return cloneGraph(g), nil
}

func (hc *HostCache) storeGraphLocked(key string, entry cachedGraph) {
	hc.graphs[key] = entry
	hc.lastGoodGraphs[key] = entry
	if entry.graph.Project.SlugID != "" {
		hc.graphs[entry.graph.Project.SlugID] = entry
		hc.lastGoodGraphs[entry.graph.Project.SlugID] = entry
	}
	if entry.graph.Project.ID != "" {
		hc.graphs[entry.graph.Project.ID] = entry
		hc.lastGoodGraphs[entry.graph.Project.ID] = entry
	}
}

func (hc *HostCache) staleGraphOnRateLimit(key string, err error) (*PlanGraph, error) {
	var rlErr *RateLimitError
	if !errors.As(err, &rlErr) {
		return nil, err
	}
	hc.mu.Lock()
	entry, ok := hc.lastGoodGraphs[key]
	hc.mu.Unlock()
	if ok && entry.graph != nil {
		return staleGraphClone(entry.graph, rlErr.ResetAt), nil
	}
	return nil, err
}

// FetchIfChanged runs the revision probe and re-fetches the full PlanGraph
// only if the project, an issue or a comment changed (or it isn't cached yet).
// Returns (graph, changed, err). When rate-limited with a cached snapshot,
// returns the stale snapshot with changed=false and err=nil.
func (hc *HostCache) FetchIfChanged(ctx context.Context, idOrSlug string) (*PlanGraph, bool, error) {
	key := ExtractProjectSlug(idOrSlug)
	now := hc.nowFn()

	hc.mu.Lock()
	entry, ok := hc.graphs[key]
	lastGood, hasLastGood := hc.lastGoodGraphs[key]
	var probed time.Time
	if ok && entry.graph != nil {
		probed = hc.probed[entry.graph.Project.ID]
	}
	hc.mu.Unlock()

	if paused, resetAt := hc.governor.IsPaused(now); paused {
		if ok && entry.graph != nil {
			return staleGraphClone(entry.graph, resetAt), false, nil
		}
		if hasLastGood && lastGood.graph != nil {
			return staleGraphClone(lastGood.graph, resetAt), false, nil
		}
	}

	if !ok || entry.graph == nil || entry.graph.Project.ID == "" {
		g, err := hc.refreshGraph(ctx, key, false)
		return g, err == nil && g != nil && !g.Stale, err
	}

	projectID := entry.graph.Project.ID
	remote, err := hc.fetcher.GetProjectRevision(ctx, projectID)
	if err != nil {
		var rlErr *RateLimitError
		if errors.As(err, &rlErr) {
			return staleGraphClone(entry.graph, rlErr.ResetAt), false, nil
		}
		return nil, false, err
	}
	nowAfter := hc.nowFn()
	if !remote.After(GraphRevision(entry.graph)) || !remote.After(probed) {
		hc.mu.Lock()
		hc.lastProbedAt[projectID] = nowAfter
		// Keep the validated graph warm so immediate follow-up reads avoid an
		// extra GetProjectGraph call.
		hc.storeGraphLocked(key, cachedGraph{graph: entry.graph, fetchedAt: nowAfter})
		hc.mu.Unlock()
		return cloneGraph(entry.graph), false, nil
	}
	g, err := hc.refreshGraph(ctx, key, false)
	if err != nil {
		return g, false, err
	}
	hc.mu.Lock()
	hc.lastProbedAt[projectID] = hc.nowFn()
	if g != nil && !g.Stale {
		hc.probed[projectID] = remote
	}
	hc.mu.Unlock()
	return g, g != nil && !g.Stale, nil
}

// ProbeBatch checks all supplied project refs using shared adaptive cadence,
// rate-limit stretching/cooldown, and one batched aliased GraphQL revision
// probe for all due cached projects. Both HostLoop and planWatcher call this
// method so they share one probe schedule and never duplicate Linear polls.
func (hc *HostCache) ProbeBatch(ctx context.Context, refs []string, opts ProbeBatchOptions) map[string]ProbeOutcome {
	outcomes := make(map[string]ProbeOutcome, len(refs))
	seen := make(map[string]bool, len(refs))
	unique := make([]string, 0, len(refs))
	for _, raw := range refs {
		key := ExtractProjectSlug(raw)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, key)
	}
	if len(unique) == 0 {
		return outcomes
	}

	now := hc.nowFn()
	paused, pauseUntil := hc.governor.IsPaused(now)
	stretch := hc.governor.StretchFactor(now)

	type dueEntry struct {
		ref       string
		projectID string
		graph     *PlanGraph
		probed    time.Time
		tier      PollTier
	}
	var dueCached []dueEntry
	var coldRefs []string

	hc.mu.Lock()
	for _, ref := range unique {
		entry, hasFresh := hc.graphs[ref]
		lastGood, hasLastGood := hc.lastGoodGraphs[ref]
		var knownGraph *PlanGraph
		if hasFresh && entry.graph != nil {
			knownGraph = entry.graph
		} else if hasLastGood && lastGood.graph != nil {
			knownGraph = lastGood.graph
		}
		tier := ClassifyPollTier(knownGraph)

		if paused {
			if knownGraph != nil {
				outcomes[ref] = ProbeOutcome{
					Graph:   staleGraphClone(knownGraph, pauseUntil),
					Tier:    tier,
					Skipped: true,
				}
			} else {
				outcomes[ref] = ProbeOutcome{
					Tier:    tier,
					Skipped: true,
					Err:     &RateLimitError{ResetAt: pauseUntil, Message: "polling paused until rate-limit reset"},
				}
			}
			continue
		}

		if !hasFresh || entry.graph == nil || entry.graph.Project.ID == "" {
			coldRefs = append(coldRefs, ref)
			continue
		}

		projectID := entry.graph.Project.ID
		lastProbed := hc.lastProbedAt[projectID]
		forced := opts.ForceRefs[ref] || opts.ForceRefs[entry.graph.Project.SlugID] || opts.ForceRefs[projectID]

		interval := PollIntervalFor(tier)
		if opts.MinIntervalOverride > 0 {
			interval = opts.MinIntervalOverride
		}
		interval *= time.Duration(stretch)

		if !forced && !lastProbed.IsZero() && now.Sub(lastProbed) < interval {
			outcomes[ref] = ProbeOutcome{
				Graph:   cloneGraph(entry.graph),
				Tier:    tier,
				Skipped: true,
			}
			continue
		}

		dueCached = append(dueCached, dueEntry{
			ref:       ref,
			projectID: projectID,
			graph:     entry.graph,
			probed:    hc.probed[projectID],
			tier:      tier,
		})
	}
	hc.mu.Unlock()

	if len(dueCached) > 0 {
		ids := make([]string, 0, len(dueCached))
		for _, d := range dueCached {
			ids = append(ids, d.projectID)
		}
		revs, err := hc.fetchRevisions(ctx, ids)
		if err != nil {
			var rlErr *RateLimitError
			isRL := errors.As(err, &rlErr)
			for _, d := range dueCached {
				if isRL {
					outcomes[d.ref] = ProbeOutcome{
						Graph:  staleGraphClone(d.graph, rlErr.ResetAt),
						Tier:   d.tier,
						Probed: true,
					}
				} else {
					outcomes[d.ref] = ProbeOutcome{
						Graph:  cloneGraph(d.graph),
						Tier:   d.tier,
						Probed: true,
						Err:    err,
					}
				}
			}
		} else {
			nowAfter := hc.nowFn()
			for _, d := range dueCached {
				remote, hasRev := revs[d.projectID]
				if !hasRev || !remote.After(GraphRevision(d.graph)) || !remote.After(d.probed) {
					hc.mu.Lock()
					hc.lastProbedAt[d.projectID] = nowAfter
					hc.storeGraphLocked(d.ref, cachedGraph{graph: d.graph, fetchedAt: nowAfter})
					hc.mu.Unlock()
					outcomes[d.ref] = ProbeOutcome{
						Graph:   cloneGraph(d.graph),
						Tier:    d.tier,
						Probed:  true,
						Changed: false,
					}
					continue
				}
				g, rErr := hc.refreshGraph(ctx, d.ref, false)
				if rErr != nil {
					outcomes[d.ref] = ProbeOutcome{
						Graph:  cloneGraph(d.graph),
						Tier:   d.tier,
						Probed: true,
						Err:    rErr,
					}
					continue
				}
				hc.mu.Lock()
				hc.lastProbedAt[d.projectID] = hc.nowFn()
				if g != nil && !g.Stale {
					hc.probed[d.projectID] = remote
				}
				hc.mu.Unlock()
				outcomes[d.ref] = ProbeOutcome{
					Graph:   g,
					Tier:    ClassifyPollTier(g),
					Probed:  true,
					Changed: g != nil && !g.Stale,
				}
			}
		}
	}

	for _, ref := range coldRefs {
		g, err := hc.GetGraph(ctx, ref)
		if err != nil {
			outcomes[ref] = ProbeOutcome{Tier: PollTierActive, Probed: true, Err: err}
			continue
		}
		outcomes[ref] = ProbeOutcome{
			Graph:   g,
			Tier:    ClassifyPollTier(g),
			Probed:  true,
			Changed: g != nil && !g.Stale,
		}
	}

	return outcomes
}

func (hc *HostCache) fetchRevisions(ctx context.Context, projectIDs []string) (map[string]time.Time, error) {
	if bf, ok := hc.fetcher.(BatchRevisionFetcher); ok {
		return bf.GetProjectRevisions(ctx, projectIDs)
	}
	out := make(map[string]time.Time, len(projectIDs))
	for _, id := range projectIDs {
		rev, err := hc.fetcher.GetProjectRevision(ctx, id)
		if err != nil {
			return nil, err
		}
		out[id] = rev
	}
	return out, nil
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

// RefreshGraph invalidates the cached project graph and probes Linear directly,
// bypassing any active governor pause so manual refreshes can recover as soon
// as Linear's leaky bucket has refilled. On 429/RATELIMITED it refreshes the
// bounded cooldown and falls back to the lastGood snapshot stale-while-error.
func (hc *HostCache) RefreshGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error) {
	return hc.refreshGraph(ctx, idOrSlug, true)
}

func (hc *HostCache) refreshGraph(ctx context.Context, idOrSlug string, bypassPause bool) (*PlanGraph, error) {
	hc.InvalidateGraph(idOrSlug)
	return hc.getGraph(ctx, idOrSlug, bypassPause)
}

// InvalidateGraph drops any cached PlanGraph for idOrSlug and detaches any
// fetch in progress, so the next read starts a new one. It retains lastGood
// for stale-while-error fallback under rate limits.
func (hc *HostCache) InvalidateGraph(idOrSlug string) {
	key := ExtractProjectSlug(idOrSlug)
	hc.mu.Lock()
	if entry, ok := hc.graphs[key]; ok && entry.graph != nil {
		delete(hc.graphs, entry.graph.Project.SlugID)
		delete(hc.graphs, entry.graph.Project.ID)
		delete(hc.inFlight, entry.graph.Project.SlugID)
		delete(hc.inFlight, entry.graph.Project.ID)
		delete(hc.lastProbedAt, entry.graph.Project.ID)
	}
	delete(hc.graphs, key)
	delete(hc.inFlight, key)
	hc.mu.Unlock()
}

// GetTeamSchema returns a cached TeamSchema if fresh, else fetches it once
// (deduplicating concurrent callers). On rate limits it serves the last good
// schema stale-while-error when available.
func (hc *HostCache) GetTeamSchema(ctx context.Context, teamID string) (TeamSchema, error) {
	now := hc.nowFn()
	hc.mu.Lock()
	if entry, ok := hc.schemas[teamID]; ok && now.Sub(entry.fetchedAt) < hc.schemaTTL {
		s := entry.schema
		hc.mu.Unlock()
		return s, nil
	}
	if paused, _ := hc.governor.IsPaused(now); paused {
		if entry, ok := hc.lastGoodSchemas[teamID]; ok {
			s := entry.schema
			hc.mu.Unlock()
			return s, nil
		}
	}
	if call, ok := hc.schemaInFlight[teamID]; ok {
		hc.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return hc.staleSchemaOnRateLimit(teamID, call.err)
			}
			return call.schema, nil
		case <-ctx.Done():
			return TeamSchema{}, ctx.Err()
		}
	}
	call := &inflightSchema{done: make(chan struct{})}
	hc.schemaInFlight[teamID] = call
	hc.mu.Unlock()

	s, err := hc.fetcher.GetTeamSchema(ctx, teamID)

	hc.mu.Lock()
	call.schema = s
	call.err = err
	close(call.done)
	current := hc.schemaInFlight[teamID] == call
	if current {
		delete(hc.schemaInFlight, teamID)
	}
	if current && err == nil {
		entry := cachedSchema{schema: s, fetchedAt: hc.nowFn()}
		hc.schemas[teamID] = entry
		hc.lastGoodSchemas[teamID] = entry
	}
	hc.mu.Unlock()

	if err != nil {
		return hc.staleSchemaOnRateLimit(teamID, err)
	}
	return s, nil
}

func (hc *HostCache) staleSchemaOnRateLimit(teamID string, err error) (TeamSchema, error) {
	if !errors.Is(err, ErrRateLimited) {
		return TeamSchema{}, err
	}
	hc.mu.Lock()
	entry, ok := hc.lastGoodSchemas[teamID]
	hc.mu.Unlock()
	if ok {
		return entry.schema, nil
	}
	return TeamSchema{}, err
}

// InvalidateTeamSchema drops the cached schema for teamID (call after writes).
func (hc *HostCache) InvalidateTeamSchema(teamID string) {
	hc.mu.Lock()
	delete(hc.schemas, teamID)
	delete(hc.schemaInFlight, teamID)
	hc.mu.Unlock()
}

func cloneGraph(g *PlanGraph) *PlanGraph {
	if g == nil {
		return nil
	}
	cp := *g
	if g.RateLimitedUntil != nil {
		t := *g.RateLimitedUntil
		cp.RateLimitedUntil = &t
	}
	cp.Project.Teams = append([]TeamRef(nil), g.Project.Teams...)
	if g.Project.Lead != nil {
		l := *g.Project.Lead
		cp.Project.Lead = &l
	}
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
