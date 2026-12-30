package linear

import "context"

// WriteClient is the non-cached mutation and single-issue read surface needed
// by Plan Machine's deterministic Tick alongside HostCache reads.
type WriteClient interface {
	GetIssue(ctx context.Context, keyOrID string) (Issue, error)
	UpdateIssueState(ctx context.Context, issueID, stateID string) (Issue, error)
	CreateComment(ctx context.Context, issueID, body string) (Comment, error)
	UpdateProjectStatus(ctx context.Context, projectID string, statusType ProjectStatusType) error
}

// CachedClient routes Plan Machine's GetProjectGraph and GetTeamSchema reads
// through the host's shared HostCache while delegating mutations and
// single-issue reads to an authenticated WriteClient.
type CachedClient struct {
	cache  *HostCache
	writer WriteClient
}

// NewCachedClient builds a CachedClient backed by cache and writer.
func NewCachedClient(cache *HostCache, writer WriteClient) *CachedClient {
	return &CachedClient{cache: cache, writer: writer}
}

// GetProjectGraph returns the cached PlanGraph when fresh (or already probed
// by HostLoop's batched probe), avoiding uncached GraphQL fetches on every
// background tick.
func (c *CachedClient) GetProjectGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error) {
	return c.cache.GetGraph(ctx, idOrSlug)
}

// GetTeamSchema serves team workflow states and labels from HostCache's
// long-lived schema cache (45m default TTL, singleflight deduplicated).
func (c *CachedClient) GetTeamSchema(ctx context.Context, teamID string) (TeamSchema, error) {
	return c.cache.GetTeamSchema(ctx, teamID)
}

// ListProjects serves the cached Linear project list.
func (c *CachedClient) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	return c.cache.ListProjects(ctx)
}

// ListProjectsByLabel serves the cached label-filtered Linear project list.
func (c *CachedClient) ListProjectsByLabel(ctx context.Context, label string) ([]ProjectSummary, error) {
	return c.cache.ListProjectsByLabel(ctx, label)
}

func (c *CachedClient) GetIssue(ctx context.Context, keyOrID string) (Issue, error) {
	return c.writer.GetIssue(ctx, keyOrID)
}

func (c *CachedClient) UpdateIssueState(ctx context.Context, issueID, stateID string) (Issue, error) {
	return c.writer.UpdateIssueState(ctx, issueID, stateID)
}

func (c *CachedClient) CreateComment(ctx context.Context, issueID, body string) (Comment, error) {
	return c.writer.CreateComment(ctx, issueID, body)
}

func (c *CachedClient) UpdateProjectStatus(ctx context.Context, projectID string, statusType ProjectStatusType) error {
	return c.writer.UpdateProjectStatus(ctx, projectID, statusType)
}
