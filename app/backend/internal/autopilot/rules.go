package autopilot

import (
	"encoding/json"
	"fmt"
	"strings"

	"hexokit/internal/operator"
)

// ActionKind is one typed action of the fixed Q1-Q5 vocabulary.
type ActionKind string

const (
	ActionWait       ActionKind = ""
	ActionRecordDone ActionKind = "record-done"
	ActionSpawn      ActionKind = "spawn"
	ActionRespawn    ActionKind = "respawn"
	ActionSkip       ActionKind = "skip"
	ActionEscalate   ActionKind = "escalate"
)

const rowUnmatched = "unmatched"

// Decision is what one attempt does this pass: Q1-Q5 action or Wait.
type Decision struct {
	Item   string
	Row    string
	Action ActionKind
	Status string
	Reason string
	Key    string
	fp     string
}

type ruleCtx struct {
	st *operator.State
	f  *facts
	a  operator.Attempt
}

type rule struct {
	id     string
	queue  QueueStatus
	guard  func(c *ruleCtx) bool
	action ActionKind
	text   func(c *ruleCtx) (key, reason string)
}

func (r rule) matches(c *ruleCtx, queue QueueStatus) bool {
	if r.queue != "" && r.queue != queue {
		return false
	}
	return r.guard == nil || r.guard(c)
}

func needsPRTrack(a operator.Attempt) bool {
	if a.EffectiveDeliverable() == DeliverableResult {
		return false
	}
	return a.PR == nil
}

func spawnInterruptedText(c *ruleCtx) (string, string) {
	reason := fmt.Sprintf("spawn interrupted: %s — check for an orphaned window before resuming or removing the queue item", c.a.ID)
	return escalationKey(reason), reason
}

// ruleTable is strictly Q1–Q5 (no projection-sync X0/X1 rows).
var ruleTable = []rule{
	{id: "Q1", queue: QueueDone, guard: func(c *ruleCtx) bool { return (!c.a.IsDone() && !c.a.DeferDoneUntilPRTerminal()) || needsPRTrack(c.a) }, action: ActionRecordDone},
	{id: "Q2", queue: QueuePending, action: ActionSpawn},
	{id: "Q3", queue: QueueSpawnUnknown, action: ActionEscalate, text: spawnInterruptedText,
		guard: func(c *ruleCtx) bool { key, _ := spawnInterruptedText(c); return !escalatedSeen(c.a, key) }},
	{id: "Q4", queue: QueueDead, guard: func(c *ruleCtx) bool { return !c.a.Respawned }, action: ActionRespawn},
	{id: "Q5", queue: QueueDead, guard: func(c *ruleCtx) bool { return c.a.Respawned }, action: ActionSkip},
}

type wait struct {
	queue  QueueStatus
	reason string
}

var waitTable = []wait{
	{queue: QueueDone, reason: "completion recorded and PR tracking handled"},
	{queue: QueuePaused, reason: "paused by the user or by stop"},
	{queue: QueueSkipped, reason: "skipped after its one respawn"},
	{queue: QueueSpawnUnknown, reason: "spawn interrupted, already escalated"},
	{queue: QueueSpawned, reason: "the agent is working"},
}

func waitDeclared(queue QueueStatus) bool {
	for _, w := range waitTable {
		if w.queue == queue {
			return true
		}
	}
	return false
}

func decide(st *operator.State, f *facts, workspace string) []Decision {
	c := &ruleCtx{st: st, f: f}
	var out []Decision
	for _, a := range st.Attempts {
		if workspace != "" && a.Workspace != workspace {
			continue
		}
		c.a = a
		out = append(out, decideAttempt(c, deriveQueue(f, a)))
	}
	return out
}

func decideAttempt(c *ruleCtx, queue QueueStatus) Decision {
	d := Decision{Item: c.a.ID, Status: string(queue), fp: fingerprint(c.a)}
	for _, r := range ruleTable {
		if !r.matches(c, queue) {
			continue
		}
		d.Row, d.Action = r.id, r.action
		if r.text != nil {
			d.Key, d.Reason = r.text(c)
		}
		return d
	}
	if !waitDeclared(queue) {
		d.Row = rowUnmatched
	}
	return d
}

// fingerprint serialises an Attempt's durable decision inputs, omitting volatile
// check-owned fields (Stage, Agent, PanePID, Escalated, Notes, Reported, Quiet,
// CheckedAt, Unchanged, Failures, UpdatedAt, and PR probe counters).
func fingerprint(a operator.Attempt) string {
	prNum := 0
	prTerminal := ""
	hasPR := a.PR != nil
	if a.PR != nil {
		prNum = a.PR.Number
		prTerminal = a.PR.Terminal
	}
	b, err := json.Marshal(struct {
		ID             string
		Workspace      string
		Repo           string
		Change         string
		Task           string
		Plain          bool
		Bare           bool
		Runner         RunnerKind
		Deliverable    DeliverableKind
		NeedsCodeFrom  []string
		StackStrategy  StackStrategy
		AutoMerge      *bool
		MergeMode      string
		Base           string
		StopStage      string
		Group          string
		Worktree       string
		Branch         string
		Pane           string
		Spawning       string
		Respawned      bool
		Skipped        bool
		ReuseWorktree  string
		ReuseBranch    string
		FailedWorktree string
		Paused         bool
		DoneAt         string
		HasPR          bool
		PRNum          int
		PRTerminal     string
	}{
		a.ID, a.Workspace, a.Repo, a.Change, a.Task, a.Plain, a.Bare,
		a.Runner, a.Deliverable, a.NeedsCodeFrom, a.StackStrategy, a.AutoMerge,
		a.MergeMode, a.Base, a.StopStage, a.Group, a.Worktree, a.Branch, a.Pane,
		a.Spawning, a.Respawned, a.Skipped, a.ReuseWorktree, a.ReuseBranch,
		a.FailedWorktree, a.Paused, strings.TrimSpace(derefString(a.DoneAt)),
		hasPR, prNum, prTerminal,
	})
	if err != nil {
		return a.ID
	}
	return string(b)
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
