package autopilot

import (
	"fmt"
	"strings"

	"hexokit/internal/operator"
)

// Closed-set execution contract types live in internal/operator so Attempt owns
// them directly without import cycles; autopilot re-exports them as aliases.
type (
	UpstreamResultSnapshot = operator.UpstreamResultSnapshot
	RunnerKind             = operator.RunnerKind
	DeliverableKind        = operator.DeliverableKind
	StackStrategy          = operator.StackStrategy
)

const (
	RunnerFab               = operator.RunnerFab
	RunnerPlain             = operator.RunnerPlain
	DeliverablePR           = operator.DeliverablePR
	DeliverableResult       = operator.DeliverableResult
	StackStrategyNone       = operator.StackStrategyNone
	StackStrategyStacked    = operator.StackStrategyStacked
	StackStrategyCherryPick = operator.StackStrategyCherryPick
)

var (
	ParseRunnerKind      = operator.ParseRunnerKind
	ParseDeliverableKind = operator.ParseDeliverableKind
	ParseStackStrategy   = operator.ParseStackStrategy
	cloneUpstreamResults = operator.CloneUpstreamResults
)

// QueueSnapshotItem is a read-only summary of one Attempt exposed to
// orchestrators such as internal/planmachine.
type QueueSnapshotItem struct {
	ID              string
	Workspace       string
	IssueKey        string
	Repo            string
	Branch          string
	Pane            string
	Session         string
	Stage           string
	Plain           bool
	Runner          RunnerKind
	Deliverable     DeliverableKind
	NeedsCodeFrom   []string
	StackStrategy   StackStrategy
	AutoMerge       *bool
	Respawned       bool
	Done            bool
	EscalatedKeys   []string
	PR              *operator.AttemptPR
	PRTracked       string
	UpstreamResults map[string]UpstreamResultSnapshot
}

// SnapshotQueue reads state.yaml read-only and returns Attempt summaries,
// optionally filtered to workspace[0] when non-empty.
func SnapshotQueue(statePath string, workspace ...string) ([]QueueSnapshotItem, error) {
	wsFilter := ""
	if len(workspace) > 0 {
		wsFilter = workspace[0]
	}
	st, err := operator.Load(statePath)
	if err != nil {
		return nil, err
	}
	out := make([]QueueSnapshotItem, 0, len(st.Attempts))
	for _, a := range st.Attempts {
		if wsFilter != "" && a.Workspace != wsFilter {
			continue
		}
		keys := make([]string, 0, len(a.Escalated))
		for k := range a.Escalated {
			keys = append(keys, k)
		}
		prTracked := ""
		if a.PR != nil {
			if a.PR.Terminal != "" {
				prTracked = a.PR.Terminal
			} else if a.PR.Number > 0 {
				prTracked = fmt.Sprintf("pr-%d", a.PR.Number)
			}
		}
		out = append(out, QueueSnapshotItem{
			ID:              a.ID,
			Workspace:       a.Workspace,
			IssueKey:        a.IssueKey,
			Repo:            a.Repo,
			Branch:          itemBranch(st, a),
			Pane:            a.Pane,
			Session:         a.Session,
			Stage:           a.Stage,
			Plain:           a.Plain,
			Runner:          a.Runner,
			Deliverable:     a.Deliverable,
			NeedsCodeFrom:   append([]string(nil), a.NeedsCodeFrom...),
			StackStrategy:   a.StackStrategy,
			AutoMerge:       boolPtrCopy(a.AutoMerge),
			Respawned:       a.Respawned,
			Done:            a.DoneAt != nil && strings.TrimSpace(*a.DoneAt) != "",
			EscalatedKeys:   keys,
			PR:              a.PR,
			PRTracked:       prTracked,
			UpstreamResults: cloneUpstreamResults(a.UpstreamResults),
		})
	}
	return out, nil
}
