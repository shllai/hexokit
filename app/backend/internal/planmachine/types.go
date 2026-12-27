// Package planmachine implements Plan Machine's deterministic, zero-LLM
// state-machine loop (`xk plan tick`): reconciling Linear project truth,
// GitHub PR/CI evidence, and HexoKit's workspace Autopilot engine until the
// plan reaches HITL Quiescence or Plan Completion.
package planmachine

import "hexokit/internal/linear"

// DefaultMaxWorkers bounds concurrent AI tabs per bound workspace when
// TickOptions.MaxWorkers is unset.
const DefaultMaxWorkers = 4

// PRState is the GitHub pull-request lifecycle state verified directly via gh.
type PRState string

const (
	PRNone   PRState = "none"
	PROpen   PRState = "open"
	PRMerged PRState = "merged"
	PRClosed PRState = "closed"
)

// PRInfo summarizes the GitHub PR associated with a `build` plan issue.
type PRInfo struct {
	Number      int     `json:"number,omitempty"`
	URL         string  `json:"url,omitempty"`
	Title       string  `json:"title,omitempty"`
	State       PRState `json:"state"`
	HeadRef     string  `json:"head_ref,omitempty"`
	BaseRefName string  `json:"base_ref_name,omitempty"`
	IsDraft     bool    `json:"is_draft,omitempty"`
	ChecksGreen bool    `json:"checks_green,omitempty"`
}

// ActionKind names one deterministic state-machine action taken (or planned
// under --dry-run) during a Tick pass.
type ActionKind string

const (
	ActionRepairClaim  ActionKind = "repair_claim"
	ActionMarkInReview ActionKind = "mark_in_review"
	ActionAutoMerge    ActionKind = "auto_merge"
	ActionMarkDone     ActionKind = "mark_done"
	ActionPromoteHITL  ActionKind = "promote_hitl"
	ActionFailClosed   ActionKind = "fail_closed"
	ActionEscalate     ActionKind = "escalate"
	ActionDriftPause   ActionKind = "drift_pause"
	ActionDispatch      ActionKind = "dispatch"
	ActionNotifyHITL    ActionKind = "notify_hitl"
	ActionPlanComplete  ActionKind = "plan_complete"
	ActionProjectStatus ActionKind = "project_status"
)

// DriftCommentPrefix begins every Plan Machine upstream-drift pause comment so
// ClearQueue can distinguish drift pauses from generic stuck-agent escalations.
const DriftCommentPrefix = "Upstream ## Result drift detected by Plan Machine:"

// Action records a single transition or dispatch chosen by Tick.
type Action struct {
	Kind     ActionKind `json:"kind"`
	IssueKey string     `json:"issue_key,omitempty"`
	Detail   string     `json:"detail"`
	Applied  bool       `json:"applied"`
	PRURL    string     `json:"pr_url,omitempty"`
	TabURL   string     `json:"tab_url,omitempty"`
}

// TickOptions configures one deterministic state-machine pass.
type TickOptions struct {
	DryRun     bool
	MaxWorkers int
}

// TickResult is the structured receipt of one `xk plan tick` pass.
type TickResult struct {
	ProjectSlug     string                 `json:"project_slug"`
	ProjectName     string                 `json:"project_name"`
	Workspace       string                 `json:"workspace,omitempty"`
	OwnerHost       string                 `json:"owner_host,omitempty"`
	Skipped         bool                   `json:"skipped,omitempty"`
	SkipReason      string                 `json:"skip_reason,omitempty"`
	DryRun          bool                   `json:"dry_run,omitempty"`
	Changed         bool                   `json:"changed"`
	Actions         []Action               `json:"actions"`
	WaitingCapacity []string               `json:"waiting_capacity,omitempty"`
	Warnings        []string               `json:"warnings,omitempty"`
	HITLQuiescent   bool                   `json:"hitl_quiescent"`
	PlanComplete    bool                   `json:"plan_complete"`
	Frontier        linear.FrontierSummary `json:"frontier"`
}
