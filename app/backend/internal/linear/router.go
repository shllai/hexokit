package linear

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrAmbiguousAccount is returned when an unqualified issue key (or project
// ref) matches more than one connected Linear organization.
var ErrAmbiguousAccount = errors.New("ambiguous linear account")

// AmbiguousAccountError names the colliding organization slugs and instructs
// the caller to disambiguate with --account <org>.
type AmbiguousAccountError struct {
	Target string
	Orgs   []string
}

func (e *AmbiguousAccountError) Error() string {
	return fmt.Sprintf("target %q matches multiple connected Linear accounts (%s); pass --account <org> to disambiguate",
		e.Target, strings.Join(e.Orgs, ", "))
}

func (e *AmbiguousAccountError) Unwrap() error { return ErrAmbiguousAccount }

// RouterClient is the Linear API surface managed per account by MultiHostCache.
// *Client satisfies this interface directly.
type RouterClient interface {
	GraphFetcher
	LabeledProjectFetcher
	BatchRevisionFetcher
	WriteClient
	GetProject(ctx context.Context, idOrSlug string) (Project, error)
	ListTeams(ctx context.Context) ([]TeamRef, error)
	Viewer(ctx context.Context) (Viewer, error)
	CreateIssue(ctx context.Context, in CreateIssueInput) (Issue, error)
	CreateBlockRelation(ctx context.Context, issueID, relatedIssueID string) (string, error)
	DeleteRelation(ctx context.Context, relationID string) error
	UpdateProjectContent(ctx context.Context, projectID, content string) error
	EnsureTeamSchema(ctx context.Context, teamID string) (SchemaInitResult, error)
	EnsurePlanSchema(ctx context.Context, teamID string) (SchemaInitResult, error)
	AddProjectLabel(ctx context.Context, projectIDOrSlug, labelName, color string) (Project, bool, error)
	RemoveProjectLabel(ctx context.Context, projectIDOrSlug, labelName string) (Project, bool, error)
}

// AccountClientFactory builds a RouterClient for one connected account bound
// to that account's isolated RateLimitGovernor.
type AccountClientFactory func(acc ResolvedAccount, gov *RateLimitGovernor) (RouterClient, error)

// MultiHostCacheOption configures a MultiHostCache / AccountRouter.
type MultiHostCacheOption func(*MultiHostCache)

// WithRouterCacheOptions passes CacheOptions (such as WithClock or TTL
// overrides) to every per-account HostCache created by MultiHostCache.
func WithRouterCacheOptions(opts ...CacheOption) MultiHostCacheOption {
	return func(m *MultiHostCache) {
		m.cacheOpts = append(m.cacheOpts, opts...)
	}
}

// WithRouterClientOptions passes ClientOptions (such as WithEndpoint) when
// constructing default *Client instances per account.
func WithRouterClientOptions(opts ...ClientOption) MultiHostCacheOption {
	return func(m *MultiHostCache) {
		m.clientOpts = append(m.clientOpts, opts...)
	}
}

// WithRouterClientFactory overrides how per-account RouterClients are built
// (useful for testing with mock clients).
func WithRouterClientFactory(fn AccountClientFactory) MultiHostCacheOption {
	return func(m *MultiHostCache) {
		if fn != nil {
			m.clientFactory = fn
		}
	}
}

type accountPartition struct {
	accountKey string
	source     AccountSource
	authKind   AccountAuthKind
	keyDigest  [32]byte
	orgName    string
	governor   *RateLimitGovernor
	cache      *HostCache
	client     RouterClient
}

func accountKeyDigest(acc ResolvedAccount) [32]byte {
	if acc.Metadata.AuthKind != AccountAuthKindAPIKey {
		return [32]byte{}
	}
	return sha256.Sum256([]byte(acc.entry.APIKey))
}

// ListProjectsAllResult holds the merged fan-out project list and any
// per-account non-fatal errors.
type ListProjectsAllResult struct {
	Projects []ProjectSummary
	Errors   map[string]error
}

// MultiHostCache (also aliased as AccountRouter) coordinates per-account
// HostCache + RateLimitGovernor partitions and maintains a thread-safe,
// strictly in-memory routing index (Constitution II) across connected orgs.
type MultiHostCache struct {
	store           *AccountStore
	cacheOpts       []CacheOption
	clientOpts      []ClientOption
	clientFactory   AccountClientFactory
	resolveAccounts func() ([]ResolvedAccount, error)

	mu          sync.Mutex
	partitions  map[string]*accountPartition
	slugToOrg   map[string]string
	teamToOrgs  map[string][]string
	teamsProbed map[string]bool
}

// AccountRouter is an alias for MultiHostCache.
type AccountRouter = MultiHostCache

// NewMultiHostCache constructs a multi-account partitioned cache and router
// backed by store.
func NewMultiHostCache(store *AccountStore, opts ...MultiHostCacheOption) *MultiHostCache {
	m := &MultiHostCache{
		store:       store,
		partitions:  make(map[string]*accountPartition),
		slugToOrg:   make(map[string]string),
		teamToOrgs:  make(map[string][]string),
		teamsProbed: make(map[string]bool),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	if m.resolveAccounts == nil && store != nil {
		m.resolveAccounts = store.ResolveAccounts
	}
	if m.clientFactory == nil {
		m.clientFactory = func(acc ResolvedAccount, gov *RateLimitGovernor) (RouterClient, error) {
			cOpts := append([]ClientOption{}, m.clientOpts...)
			cOpts = append(cOpts, WithRateLimitGovernor(gov))
			return acc.NewClient(cOpts...)
		}
	}
	return m
}

func (m *MultiHostCache) activeAccounts() ([]ResolvedAccount, error) {
	if m.resolveAccounts == nil {
		return nil, ErrNoAPIKey
	}
	accounts, err := m.resolveAccounts()
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, ErrNoAPIKey
	}
	return accounts, nil
}

func (m *MultiHostCache) ensurePartition(acc ResolvedAccount) (*accountPartition, error) {
	key := acc.Metadata.OrgSlug
	digest := accountKeyDigest(acc)
	m.mu.Lock()
	if p, ok := m.partitions[key]; ok &&
		p.source == acc.Metadata.Source &&
		p.authKind == acc.Metadata.AuthKind &&
		p.keyDigest == digest {
		p.orgName = acc.Metadata.OrgName
		m.mu.Unlock()
		return p, nil
	}
	m.mu.Unlock()

	gov := NewRateLimitGovernor()
	rawClient, err := m.clientFactory(acc, gov)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.partitions[key]; ok &&
		p.source == acc.Metadata.Source &&
		p.authKind == acc.Metadata.AuthKind &&
		p.keyDigest == digest {
		return p, nil
	}
	cOpts := append([]CacheOption{}, m.cacheOpts...)
	cOpts = append(cOpts, WithCacheGovernor(gov))
	p := &accountPartition{
		accountKey: key,
		source:     acc.Metadata.Source,
		authKind:   acc.Metadata.AuthKind,
		keyDigest:  digest,
		orgName:    acc.Metadata.OrgName,
		governor:   gov,
	}
	fetcher := &partitionFetcher{router: m, accountKey: key, raw: rawClient}
	p.cache = NewHostCache(fetcher, cOpts...)
	p.client = &RoutedAccountClient{
		router:     m,
		accountKey: key,
		cache:      p.cache,
		raw:        rawClient,
	}
	m.partitions[key] = p
	return p, nil
}

// CacheFor returns the isolated *HostCache for accountKey.
func (m *MultiHostCache) CacheFor(accountKey string) (*HostCache, error) {
	p, err := m.partitionForKey(accountKey)
	if err != nil {
		return nil, err
	}
	return p.cache, nil
}

// GovernorFor returns the isolated *RateLimitGovernor for accountKey.
func (m *MultiHostCache) GovernorFor(accountKey string) (*RateLimitGovernor, error) {
	p, err := m.partitionForKey(accountKey)
	if err != nil {
		return nil, err
	}
	return p.governor, nil
}

// ClientForAccount returns a RoutedAccountClient using accountKey's isolated
// *HostCache and *RateLimitGovernor.
func (m *MultiHostCache) ClientForAccount(accountKey string) (RouterClient, error) {
	p, err := m.partitionForKey(accountKey)
	if err != nil {
		return nil, err
	}
	return p.client, nil
}

// ResolveViewer returns the viewer identity for accountKey, reusing persisted
// AccountMetadata.ViewerID with zero network calls when present and lazily
// caching Client.Viewer(ctx) once on the partition's HostCache otherwise.
func (m *MultiHostCache) ResolveViewer(ctx context.Context, accountKey string) (Viewer, error) {
	want := strings.ToLower(strings.TrimSpace(accountKey))
	if want == "" {
		return Viewer{}, ErrAccountNotFound
	}
	accounts, err := m.activeAccounts()
	if err != nil {
		return Viewer{}, err
	}
	for _, acc := range accounts {
		if acc.Metadata.OrgSlug != want {
			continue
		}
		if strings.TrimSpace(acc.Metadata.ViewerID) != "" {
			return Viewer{
				ID:    acc.Metadata.ViewerID,
				Name:  acc.Metadata.ViewerName,
				Email: acc.Metadata.ViewerEmail,
			}, nil
		}
		p, perr := m.ensurePartition(acc)
		if perr != nil {
			if acc.Metadata.ViewerEmail != "" {
				return Viewer{Name: acc.Metadata.ViewerName, Email: acc.Metadata.ViewerEmail}, nil
			}
			return Viewer{}, perr
		}
		v, verr := p.cache.ResolveViewer(ctx)
		if verr != nil {
			if acc.Metadata.ViewerEmail != "" {
				return Viewer{Name: acc.Metadata.ViewerName, Email: acc.Metadata.ViewerEmail}, nil
			}
			return Viewer{}, verr
		}
		return v, nil
	}
	return Viewer{}, fmt.Errorf("%w: %s", ErrAccountNotFound, want)
}

// ResolveViewerForProject resolves the viewer identity for a project given an
// optional accountKey, optional orgSlug, or single active account fallback.
func (m *MultiHostCache) ResolveViewerForProject(ctx context.Context, accountKey, orgSlug string) (Viewer, error) {
	accounts, err := m.activeAccounts()
	if err != nil {
		return Viewer{}, err
	}
	key := strings.ToLower(strings.TrimSpace(accountKey))
	if key == "" {
		key = strings.ToLower(strings.TrimSpace(orgSlug))
	}
	if key == "" {
		if len(accounts) == 1 {
			key = accounts[0].Metadata.OrgSlug
		} else {
			return Viewer{}, ErrAccountNotFound
		}
	}
	v, verr := m.ResolveViewer(ctx, key)
	if verr != nil && errors.Is(verr, ErrAccountNotFound) && len(accounts) == 1 {
		v, verr = m.ResolveViewer(ctx, accounts[0].Metadata.OrgSlug)
	}
	if verr != nil {
		return Viewer{}, verr
	}
	return v, nil
}

func (m *MultiHostCache) partitionForKey(accountKey string) (*accountPartition, error) {
	want := strings.ToLower(strings.TrimSpace(accountKey))
	if want == "" {
		return nil, ErrAccountNotFound
	}
	accounts, err := m.activeAccounts()
	if err != nil {
		return nil, err
	}
	for _, acc := range accounts {
		if acc.Metadata.OrgSlug == want {
			return m.ensurePartition(acc)
		}
	}
	return nil, fmt.Errorf("%w: %s", ErrAccountNotFound, want)
}

// InvalidateAccount drops cached reads and recreates the client partition for
// orgSlug (retaining any active RateLimitGovernor state if untouched, or
// rebuilding cleanly on credential update).
func (m *MultiHostCache) InvalidateAccount(orgSlug string) {
	key := strings.ToLower(strings.TrimSpace(orgSlug))
	m.mu.Lock()
	delete(m.partitions, key)
	delete(m.teamsProbed, key)
	m.mu.Unlock()
}

// DropAccount removes orgSlug's cache + governor partition and scrubs all
// routing index entries pointing to orgSlug.
func (m *MultiHostCache) DropAccount(orgSlug string) {
	key := strings.ToLower(strings.TrimSpace(orgSlug))
	m.mu.Lock()
	delete(m.partitions, key)
	delete(m.teamsProbed, key)
	for slug, owner := range m.slugToOrg {
		if owner == key {
			delete(m.slugToOrg, slug)
		}
	}
	for team, orgs := range m.teamToOrgs {
		filtered := make([]string, 0, len(orgs))
		for _, o := range orgs {
			if o != key {
				filtered = append(filtered, o)
			}
		}
		if len(filtered) == 0 {
			delete(m.teamToOrgs, team)
		} else {
			m.teamToOrgs[team] = filtered
		}
	}
	m.mu.Unlock()
}

// RateLimitStates returns a snapshot of every initialized partition's
// RateLimitState keyed by account org_slug.
func (m *MultiHostCache) RateLimitStates() map[string]RateLimitState {
	m.mu.Lock()
	parts := make(map[string]*accountPartition, len(m.partitions))
	for k, p := range m.partitions {
		parts[k] = p
	}
	m.mu.Unlock()

	out := make(map[string]RateLimitState, len(parts))
	for k, p := range parts {
		out[k] = p.governor.State()
	}
	return out
}

// InvalidateProject invalidates the cached graph and project list on the
// target account (or across all initialized partitions when org is unknown).
func (m *MultiHostCache) InvalidateProject(explicitOrg, rawRef string) {
	ref := ParseProjectRef(rawRef)
	targetOrg := strings.ToLower(strings.TrimSpace(explicitOrg))
	if targetOrg == "" {
		targetOrg = ref.OrgSlug
	}

	m.mu.Lock()
	var targetPart *accountPartition
	if targetOrg != "" {
		targetPart = m.partitions[targetOrg]
	}
	if targetPart == nil && ref.SlugID != "" {
		if indexed := m.slugToOrg[ref.SlugID]; indexed != "" {
			targetPart = m.partitions[indexed]
		}
	}
	if targetPart != nil {
		targetPart.cache.InvalidateGraph(ref.SlugID)
		targetPart.cache.InvalidateProjects()
		m.mu.Unlock()
		return
	}
	parts := make([]*accountPartition, 0, len(m.partitions))
	for _, p := range m.partitions {
		parts = append(parts, p)
	}
	m.mu.Unlock()

	for _, p := range parts {
		if ref.SlugID != "" {
			p.cache.InvalidateGraph(ref.SlugID)
		}
		p.cache.InvalidateProjects()
	}
}

// IndexProject records a project's slugId and UUID -> accountKey in the
// routing index.
func (m *MultiHostCache) IndexProject(accountKey, slugID, projectID string) {
	key := strings.ToLower(strings.TrimSpace(accountKey))
	if key == "" {
		return
	}
	m.mu.Lock()
	if slugID != "" {
		m.slugToOrg[slugID] = key
	}
	if projectID != "" {
		m.slugToOrg[projectID] = key
	}
	m.mu.Unlock()
}

// AccountKeyForSlug returns the indexed account key for slugID (or ""), if known.
func (m *MultiHostCache) AccountKeyForSlug(slugID string) string {
	trimmed := strings.TrimSpace(slugID)
	if trimmed == "" {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.slugToOrg[trimmed]
}

// IndexTeams records team keys owned by accountKey in the routing index.
func (m *MultiHostCache) IndexTeams(accountKey string, teams []TeamRef) {
	key := strings.ToLower(strings.TrimSpace(accountKey))
	if key == "" {
		return
	}
	m.mu.Lock()
	for _, t := range teams {
		tk := strings.ToUpper(strings.TrimSpace(t.Key))
		if tk == "" {
			continue
		}
		orgs := m.teamToOrgs[tk]
		if !slices.Contains(orgs, key) {
			orgs = append(orgs, key)
			sort.Strings(orgs)
			m.teamToOrgs[tk] = orgs
		}
	}
	m.mu.Unlock()
}

// IndexGraph updates project and team routing indexes from a fetched PlanGraph.
func (m *MultiHostCache) IndexGraph(accountKey string, g *PlanGraph) {
	if g == nil {
		return
	}
	m.IndexProject(accountKey, g.Project.SlugID, g.Project.ID)
	m.IndexTeams(accountKey, g.Project.Teams)
}

// ListProjectsAll fans out cached ListProjects calls concurrently across all
// connected accounts, stamps org_slug / org_name onto every returned
// ProjectSummary, updates the slugId -> org_slug index, and degrades
// gracefully if individual accounts fail.
func (m *MultiHostCache) ListProjectsAll(ctx context.Context) (ListProjectsAllResult, error) {
	return m.listProjectsAllWith(ctx, func(p *accountPartition, c context.Context) ([]ProjectSummary, error) {
		return p.cache.ListProjects(c)
	})
}

// ListProjectsByLabelAll fans out cached ListProjectsByLabel calls concurrently
// across all connected accounts, stamps org_slug / org_name, updates the
// slugId -> org_slug index, and degrades gracefully per account.
func (m *MultiHostCache) ListProjectsByLabelAll(ctx context.Context, label string) (ListProjectsAllResult, error) {
	trimmed := strings.TrimSpace(label)
	if trimmed == "" {
		return ListProjectsAllResult{}, errors.New("project label is required")
	}
	return m.listProjectsAllWith(ctx, func(p *accountPartition, c context.Context) ([]ProjectSummary, error) {
		return p.cache.ListProjectsByLabel(c, trimmed)
	})
}

func (m *MultiHostCache) listProjectsAllWith(ctx context.Context, fetch func(*accountPartition, context.Context) ([]ProjectSummary, error)) (ListProjectsAllResult, error) {
	accounts, err := m.activeAccounts()
	if err != nil {
		return ListProjectsAllResult{}, err
	}

	type accResult struct {
		accountKey string
		projects   []ProjectSummary
		err        error
	}
	results := make([]accResult, len(accounts))
	var wg sync.WaitGroup
	for i, acc := range accounts {
		wg.Add(1)
		go func(idx int, a ResolvedAccount) {
			defer wg.Done()
			p, perr := m.ensurePartition(a)
			if perr != nil {
				results[idx] = accResult{accountKey: a.Metadata.OrgSlug, err: perr}
				return
			}
			projs, lerr := fetch(p, ctx)
			if lerr != nil {
				results[idx] = accResult{accountKey: a.Metadata.OrgSlug, err: lerr}
				return
			}
			for j := range projs {
				if a.Metadata.Source == AccountSourceAccounts {
					projs[j].OrgSlug = a.Metadata.OrgSlug
					projs[j].OrgName = a.Metadata.OrgName
				} else if parsed := ParseProjectRef(projs[j].URL); parsed.OrgSlug != "" {
					projs[j].OrgSlug = parsed.OrgSlug
				}
				m.IndexProject(a.Metadata.OrgSlug, projs[j].SlugID, projs[j].ID)
			}
			results[idx] = accResult{accountKey: a.Metadata.OrgSlug, projects: projs}
		}(i, acc)
	}
	wg.Wait()

	out := ListProjectsAllResult{
		Projects: []ProjectSummary{},
		Errors:   map[string]error{},
	}
	successes := 0
	var firstErr error
	for _, r := range results {
		if r.err != nil {
			out.Errors[r.accountKey] = r.err
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		successes++
		out.Projects = append(out.Projects, r.projects...)
	}
	if successes == 0 && firstErr != nil {
		return out, firstErr
	}
	sort.Slice(out.Projects, func(i, j int) bool {
		return out.Projects[i].UpdatedAt.After(out.Projects[j].UpdatedAt)
	})
	return out, nil
}

// ResolveProjectAccount applies the automatic routing ladder for a project ref:
//  1. Explicit org (--account / ?account=)
//  2. Org embedded in URL or qualified `<org_slug>:<slug_id>`
//  3. In-memory slugId -> org_slug index
//  4. Single active account shortcut
//  5. Cold-start parallel probe across connected accounts (ListProjects, then GetProject)
func (m *MultiHostCache) ResolveProjectAccount(ctx context.Context, explicitOrg, rawRef string) (string, ProjectRef, error) {
	ref := ParseProjectRef(rawRef)
	accounts, err := m.activeAccounts()
	if err != nil {
		return "", ref, err
	}

	byKey := make(map[string]ResolvedAccount, len(accounts))
	for _, acc := range accounts {
		byKey[acc.Metadata.OrgSlug] = acc
	}

	// 1. Explicit account override.
	if explicit := strings.ToLower(strings.TrimSpace(explicitOrg)); explicit != "" {
		if _, ok := byKey[explicit]; !ok {
			return "", ref, fmt.Errorf("%w: %s", ErrAccountNotFound, explicit)
		}
		return explicit, ref, nil
	}

	// 2. Org embedded in URL or qualified `<org_slug>:<slug_id>`.
	if ref.OrgSlug != "" {
		if _, ok := byKey[ref.OrgSlug]; ok {
			return ref.OrgSlug, ref, nil
		}
		// Legacy/env credentials do not know their Linear org slug without
		// querying Viewer. If any non-accounts fallback exists and is unique,
		// allow it to serve URL-qualified refs cleanly.
		var unknownOrgAccounts []ResolvedAccount
		for _, acc := range accounts {
			if acc.Metadata.Source != AccountSourceAccounts {
				unknownOrgAccounts = append(unknownOrgAccounts, acc)
			}
		}
		if len(unknownOrgAccounts) == 1 && len(accounts) == 1 {
			return unknownOrgAccounts[0].Metadata.OrgSlug, ref, nil
		}
		if len(unknownOrgAccounts) == 0 {
			return "", ref, fmt.Errorf("%w: %s", ErrAccountNotFound, ref.OrgSlug)
		}
	}

	if ref.SlugID == "" {
		if len(accounts) == 1 {
			return accounts[0].Metadata.OrgSlug, ref, nil
		}
		return "", ref, errors.New("project id or slug is required")
	}

	// 3. Cached in-memory slugId -> org_slug index.
	m.mu.Lock()
	indexedOrg := m.slugToOrg[ref.SlugID]
	m.mu.Unlock()
	if indexedOrg != "" {
		if _, ok := byKey[indexedOrg]; ok {
			return indexedOrg, ref, nil
		}
	}

	// 4. Single connected account fast path.
	if len(accounts) == 1 {
		return accounts[0].Metadata.OrgSlug, ref, nil
	}

	// 5. Cold-start parallel probe across connected accounts.
	// Step 5a: fan out cached ListProjects (populating slugToOrg).
	_, _ = m.ListProjectsAll(ctx)
	m.mu.Lock()
	indexedOrg = m.slugToOrg[ref.SlugID]
	m.mu.Unlock()
	if indexedOrg != "" {
		if _, ok := byKey[indexedOrg]; ok {
			return indexedOrg, ref, nil
		}
	}

	// Step 5b: project not in top-50 ListProjects -> parallel GetProject probe once.
	type probeHit struct {
		accountKey string
		project    Project
		err        error
	}
	hits := make([]probeHit, len(accounts))
	var wg sync.WaitGroup
	for i, acc := range accounts {
		wg.Add(1)
		go func(idx int, a ResolvedAccount) {
			defer wg.Done()
			p, perr := m.ensurePartition(a)
			if perr != nil {
				hits[idx] = probeHit{accountKey: a.Metadata.OrgSlug, err: perr}
				return
			}
			proj, gerr := p.client.GetProject(ctx, ref.SlugID)
			hits[idx] = probeHit{accountKey: a.Metadata.OrgSlug, project: proj, err: gerr}
		}(i, acc)
	}
	wg.Wait()

	var matched []string
	var firstNonNotFoundErr error
	for _, h := range hits {
		if h.err == nil {
			m.IndexProject(h.accountKey, h.project.SlugID, h.project.ID)
			m.IndexTeams(h.accountKey, h.project.Teams)
			matched = append(matched, h.accountKey)
			continue
		}
		if !errors.Is(h.err, ErrProjectNotFound) && firstNonNotFoundErr == nil {
			firstNonNotFoundErr = h.err
		}
	}
	sort.Strings(matched)
	switch len(matched) {
	case 1:
		return matched[0], ref, nil
	case 0:
		if firstNonNotFoundErr != nil {
			return "", ref, firstNonNotFoundErr
		}
		return "", ref, fmt.Errorf("project %q: %w", rawRef, ErrProjectNotFound)
	default:
		return "", ref, &AmbiguousAccountError{Target: rawRef, Orgs: matched}
	}
}

// ResolveProjectClient resolves the target account for rawRef (or explicitOrg)
// and returns its partitioned RouterClient.
func (m *MultiHostCache) ResolveProjectClient(ctx context.Context, explicitOrg, rawRef string) (string, ProjectRef, RouterClient, error) {
	accountKey, ref, err := m.ResolveProjectAccount(ctx, explicitOrg, rawRef)
	if err != nil {
		return "", ref, nil, err
	}
	client, err := m.ClientForAccount(accountKey)
	if err != nil {
		return "", ref, nil, err
	}
	return accountKey, ref, client, nil
}

// ResolveIssueAccount resolves an issue key (e.g. "SHL-8") or UUID across
// connected accounts via explicitOrg, teamKey index, or a single cold-start
// parallel ListTeams/GetIssue probe, failing closed with ErrAmbiguousAccount
// on teamKey collisions.
func (m *MultiHostCache) ResolveIssueAccount(ctx context.Context, explicitOrg, issueKeyOrID string) (string, error) {
	accounts, err := m.activeAccounts()
	if err != nil {
		return "", err
	}
	byKey := make(map[string]ResolvedAccount, len(accounts))
	for _, acc := range accounts {
		byKey[acc.Metadata.OrgSlug] = acc
	}

	if explicit := strings.ToLower(strings.TrimSpace(explicitOrg)); explicit != "" {
		if _, ok := byKey[explicit]; !ok {
			return "", fmt.Errorf("%w: %s", ErrAccountNotFound, explicit)
		}
		return explicit, nil
	}

	if len(accounts) == 1 {
		return accounts[0].Metadata.OrgSlug, nil
	}

	teamKey := extractIssueTeamKey(issueKeyOrID)
	if teamKey != "" {
		if !m.allAccountsTeamProbed(accounts) {
			// Probe any unprobed active accounts before deciding whether a
			// partial teamToOrgs entry is unique or collides across orgs.
			_ = m.probeUnindexedTeams(ctx, accounts)
		}
		if orgs := m.indexedOrgsForTeam(teamKey, byKey); len(orgs) > 0 {
			if len(orgs) == 1 {
				return orgs[0], nil
			}
			return "", &AmbiguousAccountError{Target: issueKeyOrID, Orgs: orgs}
		}
	}

	// Fallback (UUID or team absent from ListTeams): probe GetIssue concurrently once.
	type issueHit struct {
		accountKey string
		issue      Issue
		err        error
	}
	hits := make([]issueHit, len(accounts))
	var wg sync.WaitGroup
	for i, acc := range accounts {
		wg.Add(1)
		go func(idx int, a ResolvedAccount) {
			defer wg.Done()
			p, perr := m.ensurePartition(a)
			if perr != nil {
				hits[idx] = issueHit{accountKey: a.Metadata.OrgSlug, err: perr}
				return
			}
			iss, gerr := p.client.GetIssue(ctx, issueKeyOrID)
			hits[idx] = issueHit{accountKey: a.Metadata.OrgSlug, issue: iss, err: gerr}
		}(i, acc)
	}
	wg.Wait()

	var matched []string
	var firstErr error
	for _, h := range hits {
		if h.err == nil {
			if h.issue.TeamKey != "" {
				m.IndexTeams(h.accountKey, []TeamRef{{Key: h.issue.TeamKey, ID: h.issue.TeamID}})
			}
			matched = append(matched, h.accountKey)
			continue
		}
		if firstErr == nil {
			firstErr = h.err
		}
	}
	sort.Strings(matched)
	switch len(matched) {
	case 1:
		return matched[0], nil
	case 0:
		if firstErr != nil {
			return "", firstErr
		}
		return "", fmt.Errorf("issue %q not found", issueKeyOrID)
	default:
		return "", &AmbiguousAccountError{Target: issueKeyOrID, Orgs: matched}
	}
}

// ResolveIssueClient resolves the target account for issueKeyOrID (or
// explicitOrg) and returns its partitioned RouterClient.
func (m *MultiHostCache) ResolveIssueClient(ctx context.Context, explicitOrg, issueKeyOrID string) (string, RouterClient, error) {
	accountKey, err := m.ResolveIssueAccount(ctx, explicitOrg, issueKeyOrID)
	if err != nil {
		return "", nil, err
	}
	client, err := m.ClientForAccount(accountKey)
	if err != nil {
		return "", nil, err
	}
	return accountKey, client, nil
}

func (m *MultiHostCache) indexedOrgsForTeam(teamKey string, active map[string]ResolvedAccount) []string {
	m.mu.Lock()
	raw := slices.Clone(m.teamToOrgs[teamKey])
	m.mu.Unlock()
	var out []string
	for _, org := range raw {
		if _, ok := active[org]; ok {
			out = append(out, org)
		}
	}
	sort.Strings(out)
	return out
}

func (m *MultiHostCache) allAccountsTeamProbed(accounts []ResolvedAccount) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, acc := range accounts {
		if !m.teamsProbed[acc.Metadata.OrgSlug] {
			return false
		}
	}
	return true
}

func (m *MultiHostCache) probeUnindexedTeams(ctx context.Context, accounts []ResolvedAccount) error {
	var toProbe []ResolvedAccount
	m.mu.Lock()
	for _, acc := range accounts {
		if !m.teamsProbed[acc.Metadata.OrgSlug] {
			toProbe = append(toProbe, acc)
		}
	}
	m.mu.Unlock()
	if len(toProbe) == 0 {
		return nil
	}

	var firstErr error
	var errMu sync.Mutex
	var wg sync.WaitGroup
	for _, acc := range toProbe {
		wg.Add(1)
		go func(a ResolvedAccount) {
			defer wg.Done()
			p, err := m.ensurePartition(a)
			if err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				errMu.Unlock()
				return
			}
			teams, err := p.client.ListTeams(ctx)
			if err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				errMu.Unlock()
				return
			}
			m.IndexTeams(a.Metadata.OrgSlug, teams)
			m.mu.Lock()
			m.teamsProbed[a.Metadata.OrgSlug] = true
			m.mu.Unlock()
		}(acc)
	}
	wg.Wait()
	return firstErr
}

// BindingTargetForAccount formats `<org_slug>:<slug_id>` for persistent
// workspace bindings when accountKey is a persisted org account (leaving
// legacy-* accounts as bare `<slug_id>`).
func (m *MultiHostCache) BindingTargetForAccount(accountKey, slugID string) string {
	slug := ExtractProjectSlug(slugID)
	if slug == "" {
		return ""
	}
	key := strings.ToLower(strings.TrimSpace(accountKey))
	if key == "" || key == LegacyOAuthAccountSlug || key == LegacyKeyAccountSlug {
		return slug
	}
	return FormatBindingRef(key, slug)
}

func extractIssueTeamKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	prefix, rest, ok := strings.Cut(trimmed, "-")
	if !ok || prefix == "" || rest == "" {
		return ""
	}
	// Avoid misclassifying UUIDs (which start with 8 hex chars and contain multiple hyphens).
	if strings.Contains(rest, "-") {
		return ""
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return ""
		}
	}
	for i := 0; i < len(prefix); i++ {
		c := prefix[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return ""
		}
	}
	return strings.ToUpper(prefix)
}

type partitionFetcher struct {
	router     *MultiHostCache
	accountKey string
	raw        RouterClient
}

func (f *partitionFetcher) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	projs, err := f.raw.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range projs {
		f.router.IndexProject(f.accountKey, p.SlugID, p.ID)
	}
	return projs, nil
}

func (f *partitionFetcher) ListProjectsByLabel(ctx context.Context, label string) ([]ProjectSummary, error) {
	projs, err := f.raw.ListProjectsByLabel(ctx, label)
	if err != nil {
		return nil, err
	}
	for _, p := range projs {
		f.router.IndexProject(f.accountKey, p.SlugID, p.ID)
	}
	return projs, nil
}

func (f *partitionFetcher) GetProjectGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error) {
	g, err := f.raw.GetProjectGraph(ctx, idOrSlug)
	if err != nil {
		return nil, err
	}
	f.router.IndexGraph(f.accountKey, g)
	return g, nil
}

func (f *partitionFetcher) GetProjectRevision(ctx context.Context, projectID string) (time.Time, error) {
	return f.raw.GetProjectRevision(ctx, projectID)
}

func (f *partitionFetcher) GetProjectRevisions(ctx context.Context, projectIDs []string) (map[string]time.Time, error) {
	return f.raw.GetProjectRevisions(ctx, projectIDs)
}

func (f *partitionFetcher) GetTeamSchema(ctx context.Context, teamID string) (TeamSchema, error) {
	return f.raw.GetTeamSchema(ctx, teamID)
}

func (f *partitionFetcher) Viewer(ctx context.Context) (Viewer, error) {
	return f.raw.Viewer(ctx)
}

// RoutedAccountClient wraps one account's partitioned *HostCache and raw
// RouterClient while automatically maintaining MultiHostCache's routing index.
type RoutedAccountClient struct {
	router     *MultiHostCache
	accountKey string
	cache      *HostCache
	raw        RouterClient
}

func (c *RoutedAccountClient) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	return c.cache.ListProjects(ctx)
}

func (c *RoutedAccountClient) ListProjectsByLabel(ctx context.Context, label string) ([]ProjectSummary, error) {
	return c.cache.ListProjectsByLabel(ctx, label)
}

func (c *RoutedAccountClient) GetProjectGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error) {
	g, err := c.cache.GetGraph(ctx, idOrSlug)
	if err == nil && g != nil {
		c.router.IndexGraph(c.accountKey, g)
	}
	return g, err
}

func (c *RoutedAccountClient) GetProjectRevision(ctx context.Context, projectID string) (time.Time, error) {
	return c.raw.GetProjectRevision(ctx, projectID)
}

func (c *RoutedAccountClient) GetProjectRevisions(ctx context.Context, projectIDs []string) (map[string]time.Time, error) {
	return c.raw.GetProjectRevisions(ctx, projectIDs)
}

func (c *RoutedAccountClient) GetTeamSchema(ctx context.Context, teamID string) (TeamSchema, error) {
	return c.cache.GetTeamSchema(ctx, teamID)
}

func (c *RoutedAccountClient) GetProject(ctx context.Context, idOrSlug string) (Project, error) {
	proj, err := c.raw.GetProject(ctx, idOrSlug)
	if err == nil {
		c.router.IndexProject(c.accountKey, proj.SlugID, proj.ID)
		c.router.IndexTeams(c.accountKey, proj.Teams)
	}
	return proj, err
}

func (c *RoutedAccountClient) ListTeams(ctx context.Context) ([]TeamRef, error) {
	teams, err := c.raw.ListTeams(ctx)
	if err == nil {
		c.router.IndexTeams(c.accountKey, teams)
	}
	return teams, err
}

func (c *RoutedAccountClient) Viewer(ctx context.Context) (Viewer, error) {
	return c.raw.Viewer(ctx)
}

func (c *RoutedAccountClient) GetIssue(ctx context.Context, keyOrID string) (Issue, error) {
	return c.raw.GetIssue(ctx, keyOrID)
}

func (c *RoutedAccountClient) UpdateIssueState(ctx context.Context, issueID, stateID string) (Issue, error) {
	return c.raw.UpdateIssueState(ctx, issueID, stateID)
}

func (c *RoutedAccountClient) CreateComment(ctx context.Context, issueID, body string) (Comment, error) {
	return c.raw.CreateComment(ctx, issueID, body)
}

func (c *RoutedAccountClient) UpdateProjectStatus(ctx context.Context, projectID string, statusType ProjectStatusType) error {
	return c.raw.UpdateProjectStatus(ctx, projectID, statusType)
}

func (c *RoutedAccountClient) CreateIssue(ctx context.Context, in CreateIssueInput) (Issue, error) {
	return c.raw.CreateIssue(ctx, in)
}

func (c *RoutedAccountClient) CreateBlockRelation(ctx context.Context, issueID, relatedIssueID string) (string, error) {
	return c.raw.CreateBlockRelation(ctx, issueID, relatedIssueID)
}

func (c *RoutedAccountClient) DeleteRelation(ctx context.Context, relationID string) error {
	return c.raw.DeleteRelation(ctx, relationID)
}

func (c *RoutedAccountClient) UpdateProjectContent(ctx context.Context, projectID, content string) error {
	return c.raw.UpdateProjectContent(ctx, projectID, content)
}

func (c *RoutedAccountClient) EnsureTeamSchema(ctx context.Context, teamID string) (SchemaInitResult, error) {
	return c.raw.EnsureTeamSchema(ctx, teamID)
}

func (c *RoutedAccountClient) EnsurePlanSchema(ctx context.Context, teamID string) (SchemaInitResult, error) {
	return c.raw.EnsurePlanSchema(ctx, teamID)
}

func (c *RoutedAccountClient) AddProjectLabel(ctx context.Context, projectIDOrSlug, labelName, color string) (Project, bool, error) {
	proj, changed, err := c.raw.AddProjectLabel(ctx, projectIDOrSlug, labelName, color)
	if err == nil {
		c.router.IndexProject(c.accountKey, proj.SlugID, proj.ID)
	}
	return proj, changed, err
}

func (c *RoutedAccountClient) RemoveProjectLabel(ctx context.Context, projectIDOrSlug, labelName string) (Project, bool, error) {
	proj, changed, err := c.raw.RemoveProjectLabel(ctx, projectIDOrSlug, labelName)
	if err == nil {
		c.router.IndexProject(c.accountKey, proj.SlugID, proj.ID)
	}
	return proj, changed, err
}
