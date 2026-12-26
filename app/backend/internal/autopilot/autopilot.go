// Package autopilot is the operator's deterministic attempt engine: the git,
// gh and wt choreography behind `xk operator autopilot`. Durable state lives
// directly in the host-level operator state.yaml (`attempts` section) with zero
// projection sync. Every lock-holding verb runs under a per-workspace pass lock
// and mutates state.yaml atomically before returning.
//
// A pass is observe → derive → decide → execute. Observe reads attempts from
// state.yaml, pane snapshots, and external facts; derive computes a status per
// attempt; decide picks at most one rule-table action per attempt (Q1–Q5);
// executors apply those actions in order.
package autopilot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"hexokit/internal/operator"
	"hexokit/internal/stdioexec"
)

// Subprocess bounds by class (Constitution I).
const (
	gitTimeout     = 30 * time.Second
	ghTimeout      = 30 * time.Second
	wtTimeout      = 30 * time.Second
	fabTimeout     = 10 * time.Second
	defaultTimeout = 30 * time.Second
)

// Runner executes one argv in dir and returns stdout. A non-zero exit is an
// *ExecError, and stdout is still returned.
type Runner interface {
	Run(ctx context.Context, dir string, argv ...string) (string, error)
}

// ExecError is a failed subprocess: a start failure, a timeout or a non-zero
// exit. Stderr is the process's own message.
type ExecError struct {
	Argv   []string
	Dir    string
	Stderr string
	Err    error
}

func (e *ExecError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if msg == "" {
		msg = e.Err.Error()
	}
	return fmt.Sprintf("%s: %s", strings.Join(e.Argv, " "), msg)
}

func (e *ExecError) Unwrap() error { return e.Err }

// ExecRunner is the production Runner: argv-slice exec.CommandContext with a
// per-class timeout, never a shell string.
type ExecRunner struct{}

// Run implements Runner.
func (ExecRunner) Run(ctx context.Context, dir string, argv ...string) (string, error) {
	if len(argv) == 0 {
		return "", errors.New("autopilot: empty argv")
	}
	timeout := timeoutFor(argv)
	if argv[0] == "wt" || argv[0] == "fab" {
		res, err := stdioexec.DefaultPool.Run(ctx, stdioexec.Call{
			Binary:  argv[0],
			Args:    argv[1:],
			Dir:     dir,
			Timeout: timeout,
		})
		if err != nil {
			return string(res.Stdout), &ExecError{Argv: argv, Dir: dir, Stderr: string(res.Stderr), Err: err}
		}
		return string(res.Stdout), nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), &ExecError{Argv: argv, Dir: dir, Stderr: stderr.String(), Err: err}
	}
	return stdout.String(), nil
}

func timeoutFor(argv []string) time.Duration {
	switch argv[0] {
	case "git":
		return gitTimeout
	case "gh":
		return ghTimeout
	case "wt":
		return wtTimeout
	case "fab":
		return fabTimeout
	}
	return defaultTimeout
}

// Panes is the engine's view of the tmux server: the pane snapshot with each
// pane's derived fab change, and a pane's process id.
type Panes interface {
	Snapshot(ctx context.Context) (map[string]operator.PaneInfo, error)
	PID(ctx context.Context, paneID string) (int, error)
}

// SpawnRequest is one agent window: a worktree of Repo, prepared, then a tab.
type SpawnRequest struct {
	Repo             string
	Session          string
	EnsureSession    bool
	WorktreeName     string
	BaseRef          string
	NewBranch        string
	CheckoutBranch   string
	ExistingWorktree string
	Prompt           string
	Prepare          func(ctx context.Context, worktree string) error
	Note             string
	Opened           func(SpawnResult) error
}

// SpawnResult identifies the opened window.
type SpawnResult struct {
	PaneID       string
	Session      string
	WindowID     string
	WorktreePath string
	Branch       string
	BaseSHA      string
}

// Spawner opens agent windows. The production implementation is RiffSpawner
// over internal/riff.
type Spawner interface {
	Spawn(ctx context.Context, req SpawnRequest) (SpawnResult, error)
}

// Env is everything a verb needs.
type Env struct {
	Server    string
	StatePath string
	Run       Runner
	Spawn     Spawner
	Panes     Panes
	// HostPaneCwds lists the working directory of every pane on the host, which
	// guards a worktree against being entered under another workspace's agent.
	HostPaneCwds func(ctx context.Context) ([]string, error)
	// Session resolves the tmux session a repo's windows land in.
	Session func(ctx context.Context, repo string) (string, error)
	DryRun  bool
	Now     func() time.Time
	// Notify delivers an escalation best-effort. Nil disables push delivery.
	Notify func(ctx context.Context, title, body string)
	// ReportPlanDone publishes a completed group before its report is recorded.
	ReportPlanDone func(ctx context.Context, ev PlanDone) error
}

func (e Env) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e Env) workspace() string {
	return operator.ServerLabel(e.Server)
}

// Action kinds reported by the verbs.
const (
	ActSpawned      = "spawned"
	ActRespawned    = "respawned"
	ActCherryPicked = "cherry-picked"
	ActPaused       = "paused"
	ActDone         = "done"
	ActPlanDone     = "plan-done"
	ActPRTracked    = "pr-tracked"
	ActRemoved      = "removed"
	ActResumed      = "resumed"
)

// Action is one thing a verb did (or, under --dry-run, would do).
type Action struct {
	Kind   string `json:"kind"`
	Item   string `json:"item"`
	Detail string `json:"detail,omitempty"`
}

// Escalation is a structured line the caller turns into a notification.
type Escalation struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
}

// StepResult is what one verb pass did.
type StepResult struct {
	DryRun      bool         `json:"dry_run,omitempty"`
	Busy        bool         `json:"busy,omitempty"`
	Actions     []Action     `json:"actions"`
	Escalations []Escalation `json:"escalations"`
}

func newResult(dry bool) *StepResult {
	return &StepResult{DryRun: dry, Actions: []Action{}, Escalations: []Escalation{}}
}

type engine struct {
	env      Env
	res      *StepResult
	meta     map[string]*repoMeta
	readOnly bool
	warnings []string
}

func newEngine(env Env) *engine {
	return &engine{env: env, res: newResult(env.DryRun), meta: map[string]*repoMeta{}}
}

func (e *engine) workspace() string { return e.env.workspace() }

func (e *engine) act(kind, item, detail string) {
	e.res.Actions = append(e.res.Actions, Action{Kind: kind, Item: item, Detail: detail})
}

func (e *engine) escalate(id, reason string) { e.escalateAs(id, escalationKey(reason), reason) }

func (e *engine) escalateAs(id, key, reason string) {
	if e.readOnly {
		e.warnings = append(e.warnings, id+": "+reason)
		return
	}
	e.res.Escalations = append(e.res.Escalations, Escalation{Item: id, Reason: reason})
	if err := e.recordEscalation(id, key, reason, ""); err != nil {
		e.res.Escalations = append(e.res.Escalations, Escalation{Item: id, Reason: "escalation note not written: " + err.Error()})
	}
}

// load reads state.yaml, escalating on failure when associated with ids.
func (e *engine) load(ids ...string) (*operator.State, error) {
	st, err := operator.Load(e.env.StatePath)
	if err != nil {
		id := ""
		if len(ids) > 0 {
			id = ids[0]
		}
		e.escalate(id, "state load failed: "+err.Error())
		return nil, err
	}
	return st, nil
}

// patch applies fn directly to the Attempt with id inside state.yaml under
// state.yaml.lock.
func (e *engine) patch(id string, fn func(*operator.Attempt)) error {
	if e.env.DryRun {
		return nil
	}
	return operator.Mutate(e.env.StatePath, func(st *operator.State) error {
		idx := operator.IndexOfAttempt(st.Attempts, id)
		if idx < 0 {
			return fmt.Errorf("item %s is no longer tracked", id)
		}
		a := &st.Attempts[idx]
		fn(a)
		a.UpdatedAt = operator.NowRFC3339()
		return nil
	})
}

func escalatedSeen(a operator.Attempt, key string) bool {
	_, ok := a.Escalated[key]
	return ok
}

func escalationKey(reason string) string {
	if r := []rune(reason); len(r) > operator.NoteTextCap {
		return string(r[:operator.NoteTextCap])
	}
	return reason
}

// recordEscalation stores the dedupe key in attempt.Escalated and appends the
// by: run note into attempt.Notes in one atomic Mutate, then sends Env.Notify
// on first sighting.
func (e *engine) recordEscalation(id, key, reason, fp string) error {
	if id == "" {
		e.notifyEscalation(id, reason)
		return nil
	}
	if e.env.DryRun {
		return nil
	}
	first := false
	err := operator.Mutate(e.env.StatePath, func(st *operator.State) error {
		idx := operator.IndexOfAttempt(st.Attempts, id)
		if idx < 0 {
			return fmt.Errorf("item %s is no longer in state", id)
		}
		a := &st.Attempts[idx]
		if fp != "" && fingerprint(*a) != fp {
			return errItemChanged
		}
		if escalatedSeen(*a, key) {
			return operator.ErrNoWrite
		}
		if a.Escalated == nil {
			a.Escalated = map[string]interface{}{}
		}
		a.Escalated[key] = operator.NowRFC3339()
		if err := operator.AppendNoteSlice(&a.Notes, operator.ByRun, escalationKey("escalated: "+reason)); err != nil {
			return err
		}
		a.UpdatedAt = operator.NowRFC3339()
		first = true
		return nil
	})
	if err != nil {
		return err
	}
	if first {
		e.notifyEscalation(id, reason)
	}
	return nil
}

func (e *engine) notifyEscalation(id, reason string) {
	if e.env.Notify == nil || e.env.DryRun {
		return
	}
	title := id
	if title == "" {
		title = "autopilot"
	}
	e.env.Notify(context.Background(), title, reason)
}

func (e *engine) run(ctx context.Context, dir string, argv ...string) (string, error) {
	return e.env.Run.Run(ctx, dir, argv...)
}

func (e *engine) git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := e.run(ctx, dir, append([]string{"git"}, args...)...)
	return strings.TrimSpace(out), err
}

func (e *engine) gh(ctx context.Context, dir string, args ...string) (string, error) {
	return e.run(ctx, dir, append([]string{"gh"}, args...)...)
}

func stderrOf(err error) string {
	var ee *ExecError
	if errors.As(err, &ee) && strings.TrimSpace(ee.Stderr) != "" {
		return strings.TrimSpace(ee.Stderr)
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

var errItemChanged = errors.New("item changed externally")

func nowUnix() int64 { return time.Now().Unix() }
