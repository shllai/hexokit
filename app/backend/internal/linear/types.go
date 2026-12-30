package linear

import (
	"strings"
	"time"
)

// Authority is a closed-set Plan Machine project authority preset.
type Authority string

// Authority presets set at the Linear Project level (Project.content ## Policy).
const (
	AuthorityExplore = "explore"
	AuthorityBuild   = "build"
	AuthorityDeliver = "deliver"
)

// MergeMode is a closed-set Plan Machine merge strategy preset.
type MergeMode string

// ProjectStatusType is the closed-set Linear workspace project status category.
type ProjectStatusType string

const (
	ProjectStatusBacklog   ProjectStatusType = "backlog"
	ProjectStatusPlanned   ProjectStatusType = "planned"
	ProjectStatusStarted   ProjectStatusType = "started"
	ProjectStatusPaused    ProjectStatusType = "paused"
	ProjectStatusCompleted ProjectStatusType = "completed"
	ProjectStatusCanceled  ProjectStatusType = "canceled"
)

// ProjectStatus is one workspace-level Linear project status row.
type ProjectStatus struct {
	ID   string            `json:"id"`
	Name string            `json:"name"`
	Type ProjectStatusType `json:"type"`
}

// Merge modes controlling same-repo build blocker satisfaction.
const (
	MergeModeCherryPickLadder  = "cherry-pick-ladder"
	MergeModeStackedPRs        = "stacked-prs"
	MergeModeMergeAuto         = "merge-auto"
	MergeModeIntegrationBranch = "integration-branch"
	MergeModePlain             = "plain"
)

// Plan issue kinds (mutually-exclusive `kind` label group).
const (
	KindBuild     = "build"
	KindResearch  = "research"
	KindPrototype = "prototype"
	KindDecision  = "decision"
	KindGate      = "gate"
)

// Canonical workflow state names used by Plan Machine.
// Standard Linear `Todo` is normalized to StateReady transparently.
const (
	StateBacklog    = "Backlog"
	StateReady      = "Ready"
	StateNeedsInput = "Needs Input"
	StateInProgress = "In Progress"
	StateInReview   = "In Review"
	StateDone       = "Done"
	StateCanceled   = "Canceled"
	StateDuplicate  = "Duplicate"
)

// Actors owning an issue kind.
const (
	ActorAI    = "ai"
	ActorHuman = "human"
)

// DefaultReviewCap is the default per-plan cap on open unreviewed PRs.
const DefaultReviewCap = 3

// PlanProjectLabel is the workspace-scoped Linear Project Label marking
// Linear projects that are tracked as HexoKit plans.
const PlanProjectLabel = "plan"

// PlanProjectLabelColor is the default color used when provisioning the `plan`
// workspace project label in Linear.
const PlanProjectLabelColor = "#22c55e"

// ProjectLabel is a workspace-scoped Linear Project Label.
type ProjectLabel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}

// Organization represents a Linear workspace organization.
type Organization struct {
	ID     string `json:"id"`
	URLKey string `json:"url_key"`
	Name   string `json:"name"`
}

// ProjectLead identifies the Linear user leading a Project.
type ProjectLead struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Email       string `json:"email,omitempty"`
}

// MatchesViewer reports whether this project lead matches the authenticated
// Linear viewer by ID, falling back to case-insensitive email when viewerID is empty.
func (l *ProjectLead) MatchesViewer(viewerID, viewerEmail string) bool {
	if l == nil {
		return false
	}
	if l.ID != "" && viewerID != "" {
		return l.ID == viewerID
	}
	if viewerID == "" && l.Email != "" && viewerEmail != "" {
		return strings.EqualFold(l.Email, viewerEmail)
	}
	return false
}

// Viewer represents the authenticated Linear user and their organization.
type Viewer struct {
	ID           string        `json:"id"`
	Name         string        `json:"name"`
	Email        string        `json:"email"`
	Organization *Organization `json:"organization,omitempty"`
}

// TeamRef is a lightweight Linear team identifier.
type TeamRef struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

// WorkflowState is one team workflow state in Linear.
type WorkflowState struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Color string `json:"color,omitempty"`
}

// Label is one team label or label group in Linear.
type Label struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsGroup    bool   `json:"is_group,omitempty"`
	ParentID   string `json:"parent_id,omitempty"`
	ParentName string `json:"parent_name,omitempty"`
}

// TeamSchema holds the cached workflow states and label groups for a team.
type TeamSchema struct {
	TeamID    string          `json:"team_id"`
	TeamKey   string          `json:"team_key"`
	States    []WorkflowState `json:"states"`
	Labels    []Label         `json:"labels"`
	FetchedAt time.Time       `json:"fetched_at"`
}

// ProjectPolicy is parsed from Project.content's `## Policy` (or legacy
// `## Defaults`) section.
type ProjectPolicy struct {
	Authority   string `json:"authority"`
	MergeMode   string `json:"merge_mode"`
	ReviewCap   int    `json:"review_cap"`
	DefaultRepo string `json:"default_repo,omitempty"`
	OwnerHost   string `json:"owner_host,omitempty"`
	BaseBranch  string `json:"base_branch,omitempty"`
}

// PolicyPatch carries partial-merge updates to Project.content `## Policy`.
// Nil fields leave the corresponding policy key untouched; setting DefaultRepo,
// OwnerHost, or BaseBranch to "" clears that key.
type PolicyPatch struct {
	Authority   *string `json:"authority,omitempty"`
	MergeMode   *string `json:"merge_mode,omitempty"`
	ReviewCap   *int    `json:"review_cap,omitempty"`
	DefaultRepo *string `json:"default_repo,omitempty"`
	OwnerHost   *string `json:"owner_host,omitempty"`
	BaseBranch  *string `json:"base_branch,omitempty"`
}

// ProjectSummary is one row returned by ListProjects or ListProjectsByLabel.
type ProjectSummary struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	SlugID    string       `json:"slug_id"`
	State     string       `json:"state"`
	URL       string       `json:"url"`
	OrgSlug   string       `json:"org_slug,omitempty"`
	OrgName   string       `json:"org_name,omitempty"`
	Lead      *ProjectLead `json:"lead,omitempty"`
	Labels    []string     `json:"labels,omitempty"`
	UpdatedAt time.Time    `json:"updated_at"`
}

// HasLabel reports whether the project carries label name (case-insensitive trimmed match).
func (p ProjectSummary) HasLabel(name string) bool {
	want := strings.TrimSpace(name)
	if want == "" {
		return false
	}
	for _, l := range p.Labels {
		if strings.EqualFold(strings.TrimSpace(l), want) {
			return true
		}
	}
	return false
}

// Project is the full Linear Project metadata and Overview Map.
type Project struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	SlugID      string        `json:"slug_id"`
	State       string        `json:"state"`
	URL         string        `json:"url"`
	Description string        `json:"description,omitempty"`
	Content     string        `json:"content,omitempty"`
	UpdatedAt   time.Time     `json:"updated_at"`
	Lead        *ProjectLead  `json:"lead,omitempty"`
	Teams       []TeamRef     `json:"teams,omitempty"`
	Policy      ProjectPolicy `json:"policy"`
}

// Comment is one Linear issue comment.
type Comment struct {
	ID        string    `json:"id"`
	Body      string    `json:"body"`
	UserName  string    `json:"user_name,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ResultRecord is the latest `## Result` handoff comment on an issue.
type ResultRecord struct {
	CommentID string    `json:"comment_id"`
	Body      string    `json:"body"`
	Hash      string    `json:"hash"`
	UpdatedAt time.Time `json:"updated_at"`
}

// RelationRef describes one directed Linear issue relation.
type RelationRef struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	TargetID  string `json:"target_id"`
	TargetKey string `json:"target_key"`
}

// Issue is one piece in a Linear Project plan graph.
type Issue struct {
	ID               string        `json:"id"`
	Identifier       string        `json:"identifier"`
	Title            string        `json:"title"`
	Description      string        `json:"description,omitempty"`
	URL              string        `json:"url"`
	TeamID           string        `json:"team_id,omitempty"`
	TeamKey          string        `json:"team_key,omitempty"`
	StateID          string        `json:"state_id,omitempty"`
	StateName        string        `json:"state_name"`
	StateType        string        `json:"state_type"`
	CanonicalState   string        `json:"canonical_state"`
	Kind             string        `json:"kind,omitempty"`
	Actor            string        `json:"actor,omitempty"`
	Repo             string        `json:"repo,omitempty"`
	Mode             string        `json:"mode,omitempty"`
	Labels           []string      `json:"labels,omitempty"`
	ParentID         string        `json:"parent_id,omitempty"`
	ParentKey        string        `json:"parent_key,omitempty"`
	HasSubIssues     bool          `json:"has_sub_issues,omitempty"`
	Blocks           []string      `json:"blocks,omitempty"`
	BlockedBy        []string      `json:"blocked_by,omitempty"`
	BlockRelationIDs []RelationRef `json:"block_relations,omitempty"`
	Result           *ResultRecord `json:"result,omitempty"`
	Comments         []Comment     `json:"comments,omitempty"`
	UpdatedAt        time.Time     `json:"updated_at"`
}

// PlanGraph is the complete in-memory snapshot of one Linear Project.
type PlanGraph struct {
	Project          Project    `json:"project"`
	Issues           []Issue    `json:"issues"`
	FetchedAt        time.Time  `json:"fetched_at"`
	Stale            bool       `json:"stale,omitempty"`
	StaleReason      string     `json:"stale_reason,omitempty"`
	RateLimitedUntil *time.Time `json:"rate_limited_until,omitempty"`
}

// CreateIssueInput carries fields for creating a new Linear issue in a project.
type CreateIssueInput struct {
	TeamID      string
	ProjectID   string
	Title       string
	Description string
	StateID     string
	LabelIDs    []string
	ParentID    string
}

// SchemaInitResult summarizes what EnsureTeamSchema found vs. created.
type SchemaInitResult struct {
	TeamID        string   `json:"team_id"`
	TeamKey       string   `json:"team_key"`
	CreatedStates []string `json:"created_states,omitempty"`
	ExistedStates []string `json:"existed_states,omitempty"`
	CreatedLabels []string `json:"created_labels,omitempty"`
	ExistedLabels []string `json:"existed_labels,omitempty"`
}
