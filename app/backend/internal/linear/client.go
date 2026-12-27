package linear

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultEndpoint is Linear's production GraphQL endpoint.
const DefaultEndpoint = "https://api.linear.app/graphql"

const (
	defaultHTTPTimeout        = 20 * time.Second
	defaultProjectStatusesTTL = 5 * time.Minute
	issuePageSize             = 50
)

// Client talks to Linear's GraphQL API using bounded, complexity-safe queries.
type Client struct {
	apiKey     string
	endpoint   string
	httpClient *http.Client

	projectStatusesTTL time.Duration
	nowFn              func() time.Time

	statusesMu        sync.Mutex
	projectStatuses   []ProjectStatus
	projectStatusesAt time.Time
}

// ClientOption configures optional Client settings (primarily for testing).
type ClientOption func(*Client)

// WithEndpoint overrides the GraphQL endpoint URL.
func WithEndpoint(endpoint string) ClientOption {
	return func(c *Client) {
		if endpoint != "" {
			c.endpoint = endpoint
		}
	}
}

// WithHTTPClient overrides the underlying HTTP client.
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// WithProjectStatusesTTL overrides the in-memory cache TTL for workspace projectStatuses.
func WithProjectStatusesTTL(d time.Duration) ClientOption {
	return func(c *Client) {
		if d > 0 {
			c.projectStatusesTTL = d
		}
	}
}

// WithClientClock overrides time.Now for deterministic client cache tests.
func WithClientClock(fn func() time.Time) ClientOption {
	return func(c *Client) {
		if fn != nil {
			c.nowFn = fn
		}
	}
}

// NewClient constructs a Linear GraphQL client authenticated with apiKey.
func NewClient(apiKey string, opts ...ClientOption) (*Client, error) {
	trimmed := strings.TrimSpace(apiKey)
	if trimmed == "" {
		return nil, ErrNoAPIKey
	}
	c := &Client{
		apiKey:   trimmed,
		endpoint: DefaultEndpoint,
		httpClient: &http.Client{
			Timeout: defaultHTTPTimeout,
		},
		projectStatusesTTL: defaultProjectStatusesTTL,
		nowFn:              time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c, nil
}

// ErrProjectNotFound means Linear answered and has no such project.
var ErrProjectNotFound = errors.New("linear project not found")

// redact keeps the API key out of error text built from a response.
func (c *Client) redact(s string) string {
	return strings.ReplaceAll(s, c.apiKey, "[redacted]")
}

// maxErrorBodyBytes bounds how much of a non-JSON error body, such as a proxy's
// HTML page, is carried in an error.
const maxErrorBodyBytes = 300

type gqlRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type gqlError struct {
	Message string `json:"message"`
}

type gqlResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []gqlError      `json:"errors"`
}

func (c *Client) do(ctx context.Context, query string, vars map[string]any, out any) error {
	payload, err := json.Marshal(gqlRequest{Query: query, Variables: vars})
	if err != nil {
		return fmt.Errorf("encode linear request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build linear request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("linear request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("read linear response: %w", err)
	}

	var parsed gqlResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		if resp.StatusCode >= 400 {
			// Redacted before the cut, which could otherwise split the key.
			text := c.redact(strings.TrimSpace(string(body)))
			if len(text) > maxErrorBodyBytes {
				text = strings.ToValidUTF8(text[:maxErrorBodyBytes], "") + "…"
			}
			return fmt.Errorf("linear HTTP %d: %s", resp.StatusCode, text)
		}
		return fmt.Errorf("decode linear response: %w", err)
	}
	if len(parsed.Errors) > 0 {
		msgs := make([]string, 0, len(parsed.Errors))
		for _, e := range parsed.Errors {
			msgs = append(msgs, e.Message)
		}
		return fmt.Errorf("linear graphql error: %s", c.redact(strings.Join(msgs, "; ")))
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("linear HTTP %d", resp.StatusCode)
	}
	if out != nil && len(parsed.Data) > 0 {
		if err := json.Unmarshal(parsed.Data, out); err != nil {
			return fmt.Errorf("decode linear data: %w", err)
		}
	}
	return nil
}

// Viewer verifies the API key and returns the authenticated Linear user.
func (c *Client) Viewer(ctx context.Context) (Viewer, error) {
	var data struct {
		Viewer Viewer `json:"viewer"`
	}
	err := c.do(ctx, `query { viewer { id name email } }`, nil, &data)
	return data.Viewer, err
}

// ListProjects returns up to 50 accessible Linear projects.
func (c *Client) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	var data struct {
		Projects struct {
			Nodes []struct {
				ID        string            `json:"id"`
				Name      string            `json:"name"`
				SlugID    string            `json:"slugId"`
				State     string            `json:"state"`
				Status    *rawProjectStatus `json:"status"`
				URL       string            `json:"url"`
				UpdatedAt time.Time         `json:"updatedAt"`
			} `json:"nodes"`
		} `json:"projects"`
	}
	const q = `query {
		projects(first: 50) {
			nodes { id name slugId state status { id name type } url updatedAt }
		}
	}`
	if err := c.do(ctx, q, nil, &data); err != nil {
		return nil, err
	}
	out := make([]ProjectSummary, 0, len(data.Projects.Nodes))
	for _, p := range data.Projects.Nodes {
		out = append(out, ProjectSummary{
			ID:        p.ID,
			Name:      p.Name,
			SlugID:    p.SlugID,
			State:     effectiveProjectState(p.State, p.Status),
			URL:       p.URL,
			UpdatedAt: p.UpdatedAt,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}

// GetProject resolves a Linear Project by slugId, UUID, or Linear project URL.
func (c *Client) GetProject(ctx context.Context, idOrSlug string) (Project, error) {
	ref := ExtractProjectSlug(idOrSlug)
	if ref == "" {
		return Project{}, errors.New("project id or slug is required")
	}

	var data struct {
		BySlug struct {
			Nodes []rawProject `json:"nodes"`
		} `json:"bySlug"`
		ByID struct {
			Nodes []rawProject `json:"nodes"`
		} `json:"byId"`
	}
	const q = `query($ref: String!) {
		bySlug: projects(filter: { slugId: { eq: $ref } }, first: 1) {
			nodes {
				id name slugId state status { id name type } description content url updatedAt
				teams(first: 5) { nodes { id key name } }
			}
		}
	}`
	if err := c.do(ctx, q, map[string]any{"ref": ref}, &data); err != nil {
		return Project{}, err
	}
	if len(data.BySlug.Nodes) > 0 {
		return data.BySlug.Nodes[0].toProject(), nil
	}

	// Fallback: direct UUID lookup when ref is a project ID.
	var byID struct {
		Project *rawProject `json:"project"`
	}
	const qID = `query($id: String!) {
		project(id: $id) {
			id name slugId state status { id name type } description content url updatedAt
			teams(first: 5) { nodes { id key name } }
		}
	}`
	if err := c.do(ctx, qID, map[string]any{"id": ref}, &byID); err != nil {
		// Linear reports an unknown id as a GraphQL error naming it not found;
		// anything else is a failure to ask.
		if strings.Contains(strings.ToLower(err.Error()), "not found") {
			return Project{}, fmt.Errorf("project %q: %w: %v", idOrSlug, ErrProjectNotFound, err)
		}
		return Project{}, fmt.Errorf("look up project %q: %w", idOrSlug, err)
	}
	if byID.Project == nil || byID.Project.ID == "" {
		return Project{}, fmt.Errorf("project %q: %w", idOrSlug, ErrProjectNotFound)
	}
	return byID.Project.toProject(), nil
}

type rawProjectStatus struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

func effectiveProjectState(state string, status *rawProjectStatus) string {
	if status != nil && strings.TrimSpace(status.Type) != "" {
		return strings.TrimSpace(status.Type)
	}
	return state
}

type rawProject struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	SlugID      string            `json:"slugId"`
	State       string            `json:"state"`
	Status      *rawProjectStatus `json:"status"`
	Description string            `json:"description"`
	Content     string            `json:"content"`
	URL         string            `json:"url"`
	UpdatedAt   time.Time         `json:"updatedAt"`
	Teams       struct {
		Nodes []TeamRef `json:"nodes"`
	} `json:"teams"`
}

func (r rawProject) toProject() Project {
	return Project{
		ID:          r.ID,
		Name:        r.Name,
		SlugID:      r.SlugID,
		State:       effectiveProjectState(r.State, r.Status),
		Description: r.Description,
		Content:     r.Content,
		URL:         r.URL,
		UpdatedAt:   r.UpdatedAt,
		Teams:       r.Teams.Nodes,
		Policy:      ParseProjectPolicy(r.Content),
	}
}

// GetProjectRevision is the cheap change probe: the latest of the project's
// own updatedAt and the newest issue and comment updatedAt inside it. The
// project's timestamp alone does not move when an issue or comment is edited.
// GraphRevision is the matching computation over a fetched graph.
func (c *Client) GetProjectRevision(ctx context.Context, projectID string) (time.Time, error) {
	type stamped struct {
		UpdatedAt time.Time `json:"updatedAt"`
	}
	type newest struct {
		Nodes []stamped `json:"nodes"`
	}
	var data struct {
		Project  stamped `json:"project"`
		Issues   newest  `json:"issues"`
		Comments newest  `json:"comments"`
	}
	const q = `query($id: String!, $pid: ID!) {
		project(id: $id) { updatedAt }
		issues(filter: { project: { id: { eq: $pid } } }, first: 1, orderBy: updatedAt) { nodes { updatedAt } }
		comments(filter: { issue: { project: { id: { eq: $pid } } } }, first: 1, orderBy: updatedAt) { nodes { updatedAt } }
	}`
	if err := c.do(ctx, q, map[string]any{"id": projectID, "pid": projectID}, &data); err != nil {
		return time.Time{}, err
	}
	rev := data.Project.UpdatedAt
	for _, n := range [][]stamped{data.Issues.Nodes, data.Comments.Nodes} {
		if len(n) > 0 && n[0].UpdatedAt.After(rev) {
			rev = n[0].UpdatedAt
		}
	}
	return rev, nil
}

// ListTeams returns accessible Linear teams.
func (c *Client) ListTeams(ctx context.Context) ([]TeamRef, error) {
	var data struct {
		Teams struct {
			Nodes []TeamRef `json:"nodes"`
		} `json:"teams"`
	}
	if err := c.do(ctx, `query { teams(first: 25) { nodes { id key name } } }`, nil, &data); err != nil {
		return nil, err
	}
	return data.Teams.Nodes, nil
}

// GetTeamSchema fetches workflow states and labels for one team in a single
// bounded query (intended to be cached 5–10m by HostCache).
func (c *Client) GetTeamSchema(ctx context.Context, teamID string) (TeamSchema, error) {
	var data struct {
		Team struct {
			ID     string `json:"id"`
			Key    string `json:"key"`
			States struct {
				Nodes []WorkflowState `json:"nodes"`
			} `json:"states"`
			Labels struct {
				Nodes []struct {
					ID      string `json:"id"`
					Name    string `json:"name"`
					IsGroup bool   `json:"isGroup"`
					Parent  *struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					} `json:"parent"`
				} `json:"nodes"`
			} `json:"labels"`
		} `json:"team"`
	}
	const q = `query($id: String!) {
		team(id: $id) {
			id key
			states(first: 30) { nodes { id name type color } }
			labels(first: 100) { nodes { id name isGroup parent { id name } } }
		}
	}`
	if err := c.do(ctx, q, map[string]any{"id": teamID}, &data); err != nil {
		return TeamSchema{}, err
	}
	labels := make([]Label, 0, len(data.Team.Labels.Nodes))
	for _, l := range data.Team.Labels.Nodes {
		lbl := Label{
			ID:      l.ID,
			Name:    l.Name,
			IsGroup: l.IsGroup,
		}
		if l.Parent != nil {
			lbl.ParentID = l.Parent.ID
			lbl.ParentName = l.Parent.Name
		}
		labels = append(labels, lbl)
	}
	return TeamSchema{
		TeamID:    data.Team.ID,
		TeamKey:   data.Team.Key,
		States:    data.Team.States.Nodes,
		Labels:    labels,
		FetchedAt: time.Now().UTC(),
	}, nil
}

// GetProjectGraph fetches the full Linear Project + paginated top-level issues
// (never nesting issues under projects, staying well below Linear's 10,000
// query complexity limit).
func (c *Client) GetProjectGraph(ctx context.Context, idOrSlug string) (*PlanGraph, error) {
	proj, err := c.GetProject(ctx, idOrSlug)
	if err != nil {
		return nil, err
	}

	var all []Issue
	var after *string
	for {
		page, nextCursor, hasNext, err := c.fetchProjectIssuesPage(ctx, proj.ID, after)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if !hasNext || nextCursor == "" {
			break
		}
		cur := nextCursor
		after = &cur
	}

	sort.Slice(all, func(i, j int) bool {
		return compareIdentifier(all[i].Identifier, all[j].Identifier) < 0
	})

	return &PlanGraph{
		Project:   proj,
		Issues:    all,
		FetchedAt: time.Now().UTC(),
	}, nil
}

type rawIssue struct {
	ID          string    `json:"id"`
	Identifier  string    `json:"identifier"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	URL         string    `json:"url"`
	UpdatedAt   time.Time `json:"updatedAt"`
	Team        *struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	} `json:"team"`
	State *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"state"`
	Parent *struct {
		ID         string `json:"id"`
		Identifier string `json:"identifier"`
	} `json:"parent"`
	Children struct {
		Nodes []struct {
			ID string `json:"id"`
		} `json:"nodes"`
	} `json:"children"`
	Labels struct {
		Nodes []struct {
			Name   string `json:"name"`
			Parent *struct {
				Name string `json:"name"`
			} `json:"parent"`
		} `json:"nodes"`
	} `json:"labels"`
	Relations struct {
		Nodes []struct {
			ID           string `json:"id"`
			Type         string `json:"type"`
			RelatedIssue *struct {
				ID         string `json:"id"`
				Identifier string `json:"identifier"`
			} `json:"relatedIssue"`
		} `json:"nodes"`
	} `json:"relations"`
	InverseRelations struct {
		Nodes []struct {
			ID    string `json:"id"`
			Type  string `json:"type"`
			Issue *struct {
				ID         string `json:"id"`
				Identifier string `json:"identifier"`
			} `json:"issue"`
		} `json:"nodes"`
	} `json:"inverseRelations"`
	Comments struct {
		Nodes []struct {
			ID        string    `json:"id"`
			Body      string    `json:"body"`
			CreatedAt time.Time `json:"createdAt"`
			UpdatedAt time.Time `json:"updatedAt"`
			User      *struct {
				Name string `json:"name"`
			} `json:"user"`
		} `json:"nodes"`
	} `json:"comments"`
}

func (r rawIssue) toIssue() Issue {
	iss := Issue{
		ID:           r.ID,
		Identifier:   r.Identifier,
		Title:        r.Title,
		Description:  r.Description,
		URL:          r.URL,
		HasSubIssues: len(r.Children.Nodes) > 0,
		UpdatedAt:    r.UpdatedAt,
	}
	if r.Team != nil {
		iss.TeamID = r.Team.ID
		iss.TeamKey = r.Team.Key
	}
	if r.State != nil {
		iss.StateID = r.State.ID
		iss.StateName = r.State.Name
		iss.StateType = r.State.Type
		iss.CanonicalState = CanonicalState(r.State.Name, r.State.Type)
	}
	if r.Parent != nil {
		iss.ParentID = r.Parent.ID
		iss.ParentKey = r.Parent.Identifier
	}
	for _, l := range r.Labels.Nodes {
		if l.Parent != nil {
			group := strings.ToLower(strings.TrimSpace(l.Parent.Name))
			val := strings.ToLower(strings.TrimSpace(l.Name))
			iss.Labels = append(iss.Labels, group+":"+val)
			switch group {
			case "kind":
				iss.Kind = val
			case "repo":
				iss.Repo = strings.TrimSpace(l.Name)
			case "mode":
				iss.Mode = val
			}
		} else {
			iss.Labels = append(iss.Labels, l.Name)
		}
	}
	iss.Actor = ActorForKind(iss.Kind)

	blocksSeen := make(map[string]bool)
	for _, rel := range r.Relations.Nodes {
		if rel.Type == "blocks" && rel.RelatedIssue != nil {
			key := rel.RelatedIssue.Identifier
			if !blocksSeen[key] {
				blocksSeen[key] = true
				iss.Blocks = append(iss.Blocks, key)
			}
			iss.BlockRelationIDs = append(iss.BlockRelationIDs, RelationRef{
				ID:        rel.ID,
				Type:      rel.Type,
				TargetID:  rel.RelatedIssue.ID,
				TargetKey: key,
			})
		}
	}
	blockedBySeen := make(map[string]bool)
	for _, rel := range r.InverseRelations.Nodes {
		if rel.Type == "blocks" && rel.Issue != nil {
			key := rel.Issue.Identifier
			if !blockedBySeen[key] {
				blockedBySeen[key] = true
				iss.BlockedBy = append(iss.BlockedBy, key)
			}
		}
	}
	sort.Strings(iss.Blocks)
	sort.Strings(iss.BlockedBy)

	for _, cm := range r.Comments.Nodes {
		c := Comment{
			ID:        cm.ID,
			Body:      cm.Body,
			CreatedAt: cm.CreatedAt,
			UpdatedAt: cm.UpdatedAt,
		}
		if cm.User != nil {
			c.UserName = cm.User.Name
		}
		iss.Comments = append(iss.Comments, c)
	}
	iss.Result = ExtractResult(iss.Comments)
	return iss
}

func (c *Client) fetchProjectIssuesPage(ctx context.Context, projectID string, after *string) ([]Issue, string, bool, error) {
	var data struct {
		Issues struct {
			Nodes    []rawIssue `json:"nodes"`
			PageInfo struct {
				HasNextPage bool   `json:"hasNextPage"`
				EndCursor   string `json:"endCursor"`
			} `json:"pageInfo"`
		} `json:"issues"`
	}
	const q = `query($pid: ID!, $first: Int!, $after: String) {
		issues(filter: { project: { id: { eq: $pid } } }, first: $first, after: $after) {
			nodes {
				id identifier title description url updatedAt
				team { id key }
				state { id name type }
				parent { id identifier }
				children(first: 1) { nodes { id } }
				labels(first: 10) { nodes { name parent { name } } }
				relations(first: 15) { nodes { id type relatedIssue { id identifier } } }
				inverseRelations(first: 15) { nodes { id type issue { id identifier } } }
				comments(first: 15, orderBy: updatedAt) { nodes { id body createdAt updatedAt user { name } } }
			}
			pageInfo { hasNextPage endCursor }
		}
	}`
	vars := map[string]any{
		"pid":   projectID,
		"first": issuePageSize,
	}
	if after != nil {
		vars["after"] = *after
	}
	if err := c.do(ctx, q, vars, &data); err != nil {
		return nil, "", false, err
	}
	out := make([]Issue, 0, len(data.Issues.Nodes))
	for _, r := range data.Issues.Nodes {
		out = append(out, r.toIssue())
	}
	return out, data.Issues.PageInfo.EndCursor, data.Issues.PageInfo.HasNextPage, nil
}

// GetIssue fetches a single Linear issue by identifier (e.g. "SHL-6") or UUID.
func (c *Client) GetIssue(ctx context.Context, keyOrID string) (Issue, error) {
	keyOrID = strings.TrimSpace(keyOrID)
	if keyOrID == "" {
		return Issue{}, errors.New("issue key or id is required")
	}
	var data struct {
		Issue *rawIssue `json:"issue"`
	}
	const q = `query($id: String!) {
		issue(id: $id) {
			id identifier title description url updatedAt
			team { id key }
			state { id name type }
			parent { id identifier }
			children(first: 1) { nodes { id } }
			labels(first: 10) { nodes { name parent { name } } }
			relations(first: 15) { nodes { id type relatedIssue { id identifier } } }
			inverseRelations(first: 15) { nodes { id type issue { id identifier } } }
			comments(first: 20, orderBy: updatedAt) { nodes { id body createdAt updatedAt user { name } } }
		}
	}`
	if err := c.do(ctx, q, map[string]any{"id": keyOrID}, &data); err != nil {
		return Issue{}, err
	}
	if data.Issue == nil || data.Issue.ID == "" {
		return Issue{}, fmt.Errorf("issue %q not found", keyOrID)
	}
	return data.Issue.toIssue(), nil
}

// CreateIssue creates a new Linear issue and returns its hydrated Issue struct.
func (c *Client) CreateIssue(ctx context.Context, in CreateIssueInput) (Issue, error) {
	input := map[string]any{
		"teamId": in.TeamID,
		"title":  in.Title,
	}
	if in.ProjectID != "" {
		input["projectId"] = in.ProjectID
	}
	if in.Description != "" {
		input["description"] = in.Description
	}
	if in.StateID != "" {
		input["stateId"] = in.StateID
	}
	if len(in.LabelIDs) > 0 {
		input["labelIds"] = in.LabelIDs
	}
	if in.ParentID != "" {
		input["parentId"] = in.ParentID
	}

	var data struct {
		IssueCreate struct {
			Success bool      `json:"success"`
			Issue   *rawIssue `json:"issue"`
		} `json:"issueCreate"`
	}
	const q = `mutation($input: IssueCreateInput!) {
		issueCreate(input: $input) {
			success
			issue {
				id identifier title description url updatedAt
				team { id key }
				state { id name type }
				parent { id identifier }
				labels(first: 10) { nodes { name parent { name } } }
			}
		}
	}`
	if err := c.do(ctx, q, map[string]any{"input": input}, &data); err != nil {
		return Issue{}, err
	}
	if !data.IssueCreate.Success || data.IssueCreate.Issue == nil {
		return Issue{}, errors.New("linear issueCreate returned success=false")
	}
	return data.IssueCreate.Issue.toIssue(), nil
}

// UpdateIssueState transitions issueID to workflow state stateID.
func (c *Client) UpdateIssueState(ctx context.Context, issueID, stateID string) (Issue, error) {
	var data struct {
		IssueUpdate struct {
			Success bool      `json:"success"`
			Issue   *rawIssue `json:"issue"`
		} `json:"issueUpdate"`
	}
	const q = `mutation($id: String!, $input: IssueUpdateInput!) {
		issueUpdate(id: $id, input: $input) {
			success
			issue {
				id identifier title url updatedAt
				team { id key }
				state { id name type }
			}
		}
	}`
	if err := c.do(ctx, q, map[string]any{
		"id":    issueID,
		"input": map[string]any{"stateId": stateID},
	}, &data); err != nil {
		return Issue{}, err
	}
	if !data.IssueUpdate.Success || data.IssueUpdate.Issue == nil {
		return Issue{}, errors.New("linear issueUpdate returned success=false")
	}
	return data.IssueUpdate.Issue.toIssue(), nil
}

// CreateComment posts a Markdown comment on issueID.
func (c *Client) CreateComment(ctx context.Context, issueID, body string) (Comment, error) {
	var data struct {
		CommentCreate struct {
			Success bool `json:"success"`
			Comment *struct {
				ID        string    `json:"id"`
				Body      string    `json:"body"`
				CreatedAt time.Time `json:"createdAt"`
				UpdatedAt time.Time `json:"updatedAt"`
			} `json:"comment"`
		} `json:"commentCreate"`
	}
	const q = `mutation($input: CommentCreateInput!) {
		commentCreate(input: $input) {
			success
			comment { id body createdAt updatedAt }
		}
	}`
	if err := c.do(ctx, q, map[string]any{
		"input": map[string]any{"issueId": issueID, "body": body},
	}, &data); err != nil {
		return Comment{}, err
	}
	if !data.CommentCreate.Success || data.CommentCreate.Comment == nil {
		return Comment{}, errors.New("linear commentCreate returned success=false")
	}
	return Comment{
		ID:        data.CommentCreate.Comment.ID,
		Body:      data.CommentCreate.Comment.Body,
		CreatedAt: data.CommentCreate.Comment.CreatedAt,
		UpdatedAt: data.CommentCreate.Comment.UpdatedAt,
	}, nil
}

// CreateBlockRelation creates a directed `issueID blocks relatedIssueID` edge.
func (c *Client) CreateBlockRelation(ctx context.Context, issueID, relatedIssueID string) (string, error) {
	var data struct {
		IssueRelationCreate struct {
			Success       bool `json:"success"`
			IssueRelation *struct {
				ID string `json:"id"`
			} `json:"issueRelation"`
		} `json:"issueRelationCreate"`
	}
	const q = `mutation($input: IssueRelationCreateInput!) {
		issueRelationCreate(input: $input) {
			success
			issueRelation { id }
		}
	}`
	if err := c.do(ctx, q, map[string]any{
		"input": map[string]any{
			"issueId":        issueID,
			"relatedIssueId": relatedIssueID,
			"type":           "blocks",
		},
	}, &data); err != nil {
		return "", err
	}
	if !data.IssueRelationCreate.Success {
		return "", errors.New("linear issueRelationCreate returned success=false")
	}
	if data.IssueRelationCreate.IssueRelation != nil {
		return data.IssueRelationCreate.IssueRelation.ID, nil
	}
	return "", nil
}

// DeleteRelation removes a Linear issue relation by its relation ID.
func (c *Client) DeleteRelation(ctx context.Context, relationID string) error {
	var data struct {
		IssueRelationDelete struct {
			Success bool `json:"success"`
		} `json:"issueRelationDelete"`
	}
	const q = `mutation($id: String!) {
		issueRelationDelete(id: $id) { success }
	}`
	if err := c.do(ctx, q, map[string]any{"id": relationID}, &data); err != nil {
		return err
	}
	if !data.IssueRelationDelete.Success {
		return errors.New("linear issueRelationDelete returned success=false")
	}
	return nil
}

// UpdateProjectContent replaces the Markdown Overview Map on projectID.
func (c *Client) UpdateProjectContent(ctx context.Context, projectID, content string) error {
	var data struct {
		ProjectUpdate struct {
			Success bool `json:"success"`
		} `json:"projectUpdate"`
	}
	const q = `mutation($id: String!, $input: ProjectUpdateInput!) {
		projectUpdate(id: $id, input: $input) { success }
	}`
	if err := c.do(ctx, q, map[string]any{
		"id":    projectID,
		"input": map[string]any{"content": content},
	}, &data); err != nil {
		return err
	}
	if !data.ProjectUpdate.Success {
		return errors.New("linear projectUpdate returned success=false")
	}
	return nil
}

// ListProjectStatuses returns the workspace's configured Linear project
// statuses, cached in memory for projectStatusesTTL to avoid redundant queries.
func (c *Client) ListProjectStatuses(ctx context.Context) ([]ProjectStatus, error) {
	now := c.nowFn()
	c.statusesMu.Lock()
	if c.projectStatuses != nil && now.Sub(c.projectStatusesAt) < c.projectStatusesTTL {
		out := slices.Clone(c.projectStatuses)
		c.statusesMu.Unlock()
		return out, nil
	}
	c.statusesMu.Unlock()

	var data struct {
		ProjectStatuses struct {
			Nodes []rawProjectStatus `json:"nodes"`
		} `json:"projectStatuses"`
	}
	const q = `query {
		projectStatuses(first: 50) {
			nodes { id name type }
		}
	}`
	if err := c.do(ctx, q, nil, &data); err != nil {
		return nil, err
	}
	out := make([]ProjectStatus, 0, len(data.ProjectStatuses.Nodes))
	for _, n := range data.ProjectStatuses.Nodes {
		id := strings.TrimSpace(n.ID)
		if id == "" {
			continue
		}
		stType, err := ParseProjectStatusType(n.Type)
		if err != nil {
			continue
		}
		out = append(out, ProjectStatus{
			ID:   id,
			Name: strings.TrimSpace(n.Name),
			Type: stType,
		})
	}

	c.statusesMu.Lock()
	c.projectStatuses = slices.Clone(out)
	c.projectStatusesAt = c.nowFn()
	c.statusesMu.Unlock()
	return out, nil
}

func canonicalProjectStatusName(t ProjectStatusType) string {
	//exhaustive:enforce
	switch t {
	case ProjectStatusBacklog:
		return "Backlog"
	case ProjectStatusPlanned:
		return "Planned"
	case ProjectStatusStarted:
		return "In Progress"
	case ProjectStatusPaused:
		return "Paused"
	case ProjectStatusCompleted:
		return "Completed"
	case ProjectStatusCanceled:
		return "Canceled"
	}
	return ""
}

// UpdateProjectStatus transitions projectID to the workspace's project status
// matching statusType, preferring the canonical default status name when
// multiple statuses share a type.
func (c *Client) UpdateProjectStatus(ctx context.Context, projectID string, statusType ProjectStatusType) error {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return errors.New("project id is required")
	}
	normType, err := ParseProjectStatusType(string(statusType))
	if err != nil {
		return err
	}
	statuses, err := c.ListProjectStatuses(ctx)
	if err != nil {
		return fmt.Errorf("fetch linear projectStatuses: %w", err)
	}
	wantName := canonicalProjectStatusName(normType)
	var statusID string
	for _, st := range statuses {
		if st.Type != normType {
			continue
		}
		if statusID == "" {
			statusID = st.ID
		}
		if strings.EqualFold(st.Name, wantName) {
			statusID = st.ID
			break
		}
	}
	if statusID == "" {
		return fmt.Errorf("linear workspace has no project status of type %q", normType)
	}

	var data struct {
		ProjectUpdate struct {
			Success bool `json:"success"`
		} `json:"projectUpdate"`
	}
	const q = `mutation($id: String!, $input: ProjectUpdateInput!) {
		projectUpdate(id: $id, input: $input) { success }
	}`
	if err := c.do(ctx, q, map[string]any{
		"id":    projectID,
		"input": map[string]any{"statusId": statusID},
	}, &data); err != nil {
		return err
	}
	if !data.ProjectUpdate.Success {
		return errors.New("linear projectUpdate returned success=false")
	}
	return nil
}

// EnsureTeamSchema verifies and creates the minimal Plan Machine schema on a
// Linear team: the amber `Needs Input` workflow state plus the `kind` label
// group (`build`, `research`, `prototype`, `decision`, `gate`).
func (c *Client) EnsureTeamSchema(ctx context.Context, teamID string) (SchemaInitResult, error) {
	schema, err := c.GetTeamSchema(ctx, teamID)
	if err != nil {
		return SchemaInitResult{}, err
	}
	res := SchemaInitResult{
		TeamID:  schema.TeamID,
		TeamKey: schema.TeamKey,
	}

	// 1. Ensure `Needs Input` (unstarted, amber).
	hasNeedsInput := false
	for _, st := range schema.States {
		if strings.EqualFold(strings.TrimSpace(st.Name), StateNeedsInput) {
			hasNeedsInput = true
			break
		}
	}
	if hasNeedsInput {
		res.ExistedStates = append(res.ExistedStates, StateNeedsInput)
	} else {
		var out struct {
			WorkflowStateCreate struct {
				Success bool `json:"success"`
			} `json:"workflowStateCreate"`
		}
		const q = `mutation($input: WorkflowStateCreateInput!) {
			workflowStateCreate(input: $input) { success }
		}`
		if err := c.do(ctx, q, map[string]any{
			"input": map[string]any{
				"teamId": teamID,
				"name":   StateNeedsInput,
				"type":   "unstarted",
				"color":  "#f59e0b",
			},
		}, &out); err != nil {
			return res, fmt.Errorf("create Needs Input state: %w", err)
		}
		res.CreatedStates = append(res.CreatedStates, StateNeedsInput)
	}

	// 2. Ensure `kind` label group and its 5 child labels.
	var kindGroupID string
	existingKinds := make(map[string]bool)
	for _, l := range schema.Labels {
		if l.IsGroup && strings.EqualFold(l.Name, "kind") {
			kindGroupID = l.ID
		}
		if strings.EqualFold(l.ParentName, "kind") {
			existingKinds[strings.ToLower(l.Name)] = true
		}
	}
	if kindGroupID == "" {
		var out struct {
			IssueLabelCreate struct {
				Success    bool `json:"success"`
				IssueLabel *struct {
					ID string `json:"id"`
				} `json:"issueLabel"`
			} `json:"issueLabelCreate"`
		}
		const q = `mutation($input: IssueLabelCreateInput!) {
			issueLabelCreate(input: $input) { success issueLabel { id } }
		}`
		if err := c.do(ctx, q, map[string]any{
			"input": map[string]any{
				"teamId":  teamID,
				"name":    "kind",
				"isGroup": true,
			},
		}, &out); err != nil {
			return res, fmt.Errorf("create kind label group: %w", err)
		}
		if out.IssueLabelCreate.IssueLabel != nil {
			kindGroupID = out.IssueLabelCreate.IssueLabel.ID
		}
		res.CreatedLabels = append(res.CreatedLabels, "kind (group)")
	} else {
		res.ExistedLabels = append(res.ExistedLabels, "kind (group)")
	}

	kindSpecs := []struct {
		name  string
		color string
	}{
		{KindBuild, "#3b82f6"},
		{KindResearch, "#06b6d4"},
		{KindPrototype, "#8b5cf6"},
		{KindDecision, "#f59e0b"},
		{KindGate, "#ef4444"},
	}
	for _, ks := range kindSpecs {
		if existingKinds[ks.name] {
			res.ExistedLabels = append(res.ExistedLabels, "kind:"+ks.name)
			continue
		}
		var out struct {
			IssueLabelCreate struct {
				Success bool `json:"success"`
			} `json:"issueLabelCreate"`
		}
		const q = `mutation($input: IssueLabelCreateInput!) {
			issueLabelCreate(input: $input) { success }
		}`
		if err := c.do(ctx, q, map[string]any{
			"input": map[string]any{
				"teamId":   teamID,
				"name":     ks.name,
				"color":    ks.color,
				"parentId": kindGroupID,
			},
		}, &out); err != nil {
			return res, fmt.Errorf("create kind:%s label: %w", ks.name, err)
		}
		res.CreatedLabels = append(res.CreatedLabels, "kind:"+ks.name)
	}

	return res, nil
}

// FindStateID resolves a state name (case-insensitive, mapping `Ready` <-> `Todo`)
// against a TeamSchema.
func (s TeamSchema) FindStateID(name string) (string, bool) {
	want := strings.ToLower(strings.TrimSpace(name))
	for _, st := range s.States {
		if strings.EqualFold(strings.TrimSpace(st.Name), want) {
			return st.ID, true
		}
	}
	// Alias Ready <-> Todo transparently so any Linear team works out of the box.
	if want == "ready" || want == "todo" {
		alt := "todo"
		if want == "todo" {
			alt = "ready"
		}
		for _, st := range s.States {
			if strings.EqualFold(strings.TrimSpace(st.Name), alt) {
				return st.ID, true
			}
		}
	}
	return "", false
}

// FindGroupedLabelID resolves a label inside a mutually-exclusive label group
// (e.g. group="kind", name="build").
func (s TeamSchema) FindGroupedLabelID(group, name string) (string, bool) {
	for _, l := range s.Labels {
		if strings.EqualFold(l.ParentName, group) && strings.EqualFold(l.Name, name) {
			return l.ID, true
		}
	}
	return "", false
}
