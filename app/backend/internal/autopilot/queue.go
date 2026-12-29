package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"hexokit/internal/operator"
	"hexokit/internal/settings"
	"hexokit/internal/tmux"
)

// Mode sources reported with the resolved merge mode.
const (
	SourceFlag    = "flag"
	SourceSetting = "setting"
	SourceDefault = "default"
)

var itemIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// InvalidError shares operator's usage-error classification so CLI doors and
// callers matching *operator.InvalidError or *autopilot.InvalidError both match.
type InvalidError = operator.InvalidError

func operatorInvalid(format string, a ...interface{}) error {
	return operator.NewInvalidError(format, a...)
}

// Entry is one attempt entry as it arrives on stdin (or from Plan Machine).
type Entry struct {
	ID            string          `json:"id"`
	Repo          string          `json:"repo"`
	Change        string          `json:"change,omitempty"`
	Task          string          `json:"task,omitempty"`
	Plain         bool            `json:"plain,omitempty"`
	Runner        RunnerKind      `json:"runner,omitempty"`
	Deliverable   DeliverableKind `json:"deliverable,omitempty"`
	Base          string          `json:"base,omitempty"`
	DependsOn     *[]string       `json:"depends_on,omitempty"`
	NeedsCodeFrom []string        `json:"needs_code_from,omitempty"`
	StackStrategy StackStrategy   `json:"stack_strategy,omitempty"`
	AutoMerge     *bool           `json:"auto_merge,omitempty"`
	StopStage     *string         `json:"stop_stage,omitempty"`
	Paused        bool            `json:"paused,omitempty"`
	Leftover      Leftover        `json:"-"`
	// UpstreamResults stores direct upstream ## Result SHA-256 snapshots at
	// dispatch for Plan Machine drift detection.
	UpstreamResults map[string]UpstreamResultSnapshot `json:"-"`
}

// ParseEntries decodes the stdin document: a JSON array of entries, strictly.
func ParseEntries(data []byte) ([]Entry, error) {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var entries []Entry
	if err := dec.Decode(&entries); err != nil {
		return nil, operatorInvalid("invalid queue entries (want a JSON array of {id, repo, change|task, plain?, base?, depends_on?, stop_stage?, paused?}): %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, operatorInvalid("invalid queue entries: unexpected input after the JSON array")
	}
	if len(entries) == 0 {
		return nil, operatorInvalid("queue is empty")
	}
	return entries, nil
}

// QueueOptions are the queue verb's inputs.
type QueueOptions struct {
	Mode     string
	ModeSet  bool
	Group    string
	GroupSet bool
}

// QueueReceipt reports what Enqueue stored.
type QueueReceipt struct {
	Mode        string       `json:"mode"`
	Source      string       `json:"source"`
	Group       string       `json:"group,omitempty"`
	Items       []string     `json:"items"`
	Misfits     []string     `json:"misfits"`
	Actions     []Action     `json:"actions"`
	Escalations []Escalation `json:"escalations"`
	DryRun      bool         `json:"dry_run,omitempty"`
}

// ResolveMode applies the ladder --mode flag > operator.merge_mode setting >
// cherry-pick-ladder.
func ResolveMode(flag, setting string) (mode, source string, err error) {
	valid := strings.Join(operator.MergeModes, ", ")
	switch {
	case flag != "":
		if !operator.ValidMergeMode(flag) {
			return "", "", operatorInvalid("invalid --mode %q (valid: %s)", flag, valid)
		}
		return flag, SourceFlag, nil
	case setting != "" && setting != settings.DefaultOperatorMergeMode:
		if !operator.ValidMergeMode(setting) {
			return "", "", operatorInvalid("invalid operator.merge_mode setting %q (valid: %s)", setting, valid)
		}
		return setting, SourceSetting, nil
	}
	return operator.MergeModeCherryPickLadder, SourceDefault, nil
}

func boolPtrCopy(p *bool) *bool {
	if p == nil {
		return nil
	}
	b := *p
	return &b
}

func defaultStackStrategyForMode(mode string) StackStrategy {
	switch mode {
	case operator.MergeModeMergeAuto, operator.MergeModeIntegrationBranch:
		return StackStrategyNone
	case operator.MergeModeStackedPRs:
		return StackStrategyStacked
	default:
		return StackStrategyCherryPick
	}
}

func defaultAutoMergeForMode(mode string) bool {
	return mode == operator.MergeModeMergeAuto
}

// ErrQueueBusy reports that no queue was written because another pass holds the lock.
var ErrQueueBusy = errors.New("busy: another autopilot pass is running on this server; queue not written, retry")

// Enqueue validates and writes Attempt records directly into state.yaml under
// the workspace pass lock, then runs one pass.
func Enqueue(ctx context.Context, env Env, entries []Entry, opts QueueOptions, settingValue string) (QueueReceipt, error) {
	return enqueue(ctx, env, entries, opts, settingValue, true)
}

func enqueue(ctx context.Context, env Env, entries []Entry, opts QueueOptions, settingValue string, runPass bool) (QueueReceipt, error) {
	rec := QueueReceipt{Items: []string{}, Misfits: []string{}, Actions: []Action{}, Escalations: []Escalation{}, DryRun: env.DryRun}
	result, err := passLocked(env, func() (*StepResult, error) {
		e := newEngine(env)
		if opts.ModeSet && opts.Mode == "" {
			return nil, operatorInvalid("--mode must not be empty")
		}
		if err := validateGroup(opts); err != nil {
			return nil, err
		}
		mode, source, err := ResolveMode(opts.Mode, settingValue)
		if err != nil {
			return nil, err
		}
		rec.Mode, rec.Source, rec.Group = mode, source, opts.Group
		st, err := e.load()
		if err != nil {
			return nil, err
		}
		attempts, err := e.buildAttempts(ctx, st, entries, mode, opts.Group)
		if err != nil {
			return nil, err
		}
		for _, a := range attempts {
			rec.Items = append(rec.Items, a.ID)
		}
		if env.DryRun {
			return newResult(true), nil
		}
		if err := operator.Mutate(env.StatePath, func(fresh *operator.State) error {
			for _, a := range attempts {
				if fresh.HasID(a.ID) {
					return operatorInvalid("tracked item %s already exists", a.ID)
				}
			}
			fresh.Attempts = append(fresh.Attempts, attempts...)
			return nil
		}); err != nil {
			return nil, err
		}
		if !runPass {
			return newResult(false), nil
		}
		stepResult, passErr := e.pass(ctx)
		rec.Actions, rec.Escalations = stepResult.Actions, stepResult.Escalations
		if passErr != nil {
			rec.Escalations = append(rec.Escalations, Escalation{Reason: "pass failed: " + passErr.Error()})
		}
		return stepResult, nil
	})
	if err != nil {
		return rec, err
	}
	if result.Busy {
		return rec, ErrQueueBusy
	}
	return rec, nil
}

func validateGroup(opts QueueOptions) error {
	if opts.GroupSet && opts.Group == "" {
		return operatorInvalid("--group must not be empty")
	}
	if opts.Group == "" {
		return nil
	}
	if msg := tmux.ValidateGroupName(opts.Group); msg != "" {
		return operatorInvalid("invalid --group %q: %s", opts.Group, msg)
	}
	return nil
}

func (e *engine) buildAttempts(ctx context.Context, st *operator.State, entries []Entry, mode, group string) ([]operator.Attempt, error) {
	ws := e.workspace()
	byID := map[string]bool{}
	attempts := make([]operator.Attempt, 0, len(entries))
	queueID := e.queueID(entries[0].ID)
	now := operator.NowRFC3339()

	for _, en := range entries {
		if en.DependsOn != nil && len(*en.DependsOn) > 0 {
			return nil, operatorInvalid("entry %s: standalone autopilot depends_on queues are retired; use Linear Plan Machine blocks edges for multi-step DAGs", en.ID)
		}
		entryWS := ws
		issueKey := ""
		if pws, pkey, ok := operator.ParseAttemptID(en.ID); ok {
			if e.env.Server != "" && pws != ws {
				return nil, operatorInvalid("entry %s belongs to workspace %q, not %q", en.ID, pws, ws)
			}
			entryWS = pws
			issueKey = pkey
		} else if !itemIDRe.MatchString(en.ID) {
			return nil, operatorInvalid("invalid id %q (letters, digits, '.', '_', '-', or plan:<ws>:<KEY>; at most 64)", en.ID)
		}
		if byID[en.ID] {
			return nil, operatorInvalid("duplicate id %q in the queue", en.ID)
		}
		if st.HasID(en.ID) {
			return nil, operatorInvalid("tracked item %s already exists", en.ID)
		}
		if en.Change != "" && !changeIDRe.MatchString(en.Change) {
			return nil, operatorInvalid("entry %s: invalid change %q", en.ID, en.Change)
		}
		if en.Change != "" && en.Task != "" {
			return nil, operatorInvalid("entry %s names both a change and a task", en.ID)
		}
		en.Repo = cleanRepo(en.Repo)
		if err := e.validateRepo(ctx, en.Repo); err != nil {
			return nil, operatorInvalid("entry %s: %v", en.ID, err)
		}
		if en.StopStage != nil && *en.StopStage != "" && !validStage(*en.StopStage) {
			return nil, operatorInvalid("entry %s: invalid stop_stage %q", en.ID, *en.StopStage)
		}
		r, d, ss, am, err := e.resolveAndValidateEntry(ctx, en, mode)
		if err != nil {
			return nil, err
		}
		if err := e.validatePlainBase(ctx, en, r, d); err != nil {
			return nil, err
		}
		stopStage := ""
		if en.StopStage != nil {
			stopStage = *en.StopStage
		}
		a := operator.Attempt{
			ID:              en.ID,
			Workspace:       entryWS,
			IssueKey:        issueKey,
			Group:           group,
			Queue:           queueID,
			Repo:            en.Repo,
			Change:          en.Change,
			Task:            en.Task,
			Plain:           en.Plain && en.Task != "",
			Bare:            en.Change == "" && en.Task == "",
			Runner:          r,
			Deliverable:     d,
			NeedsCodeFrom:   append([]string(nil), en.NeedsCodeFrom...),
			StackStrategy:   ss,
			AutoMerge:       &am,
			MergeMode:       mode,
			Base:            en.Base,
			StopStage:       stopStage,
			ReuseWorktree:   en.Leftover.Worktree,
			ReuseBranch:     en.Leftover.Branch,
			Paused:          en.Paused,
			Escalated:       map[string]interface{}{},
			UpstreamResults: cloneUpstreamResults(en.UpstreamResults),
			AddedAt:         now,
			UpdatedAt:       now,
		}
		if err := operator.ValidateAttempt(a); err != nil {
			return nil, err
		}
		byID[en.ID] = true
		attempts = append(attempts, a)
	}
	return attempts, nil
}

func (e *engine) resolveAndValidateEntry(_ context.Context, en Entry, mode string) (RunnerKind, DeliverableKind, StackStrategy, bool, error) {
	var r RunnerKind
	if en.Runner != "" {
		parsed, err := ParseRunnerKind(string(en.Runner))
		if err != nil {
			return "", "", "", false, operatorInvalid("entry %s: %v", en.ID, err)
		}
		if en.Plain && parsed == RunnerFab {
			return "", "", "", false, operatorInvalid("entry %s: plain cannot be combined with runner %q", en.ID, RunnerFab)
		}
		r = parsed
	} else {
		switch {
		case en.Change != "":
			r = RunnerFab
		case en.Plain && en.Task != "":
			r = RunnerPlain
		case en.Task != "":
			hasFab, err := fabPresent(en.Repo)
			if err != nil {
				return "", "", "", false, operatorInvalid("entry %s: %v", en.ID, err)
			}
			if hasFab {
				r = RunnerFab
			} else {
				r = RunnerPlain
			}
		}
	}

	d := DeliverablePR
	if en.Deliverable != "" {
		parsed, err := ParseDeliverableKind(string(en.Deliverable))
		if err != nil {
			return "", "", "", false, operatorInvalid("entry %s: %v", en.ID, err)
		}
		d = parsed
	}

	ss := defaultStackStrategyForMode(mode)
	if en.StackStrategy != "" {
		parsed, err := ParseStackStrategy(string(en.StackStrategy))
		if err != nil {
			return "", "", "", false, operatorInvalid("entry %s: %v", en.ID, err)
		}
		ss = parsed
	}

	am := defaultAutoMergeForMode(mode)
	if en.AutoMerge != nil {
		am = *en.AutoMerge
	}

	for _, ref := range en.NeedsCodeFrom {
		if safeBranch(ref) == "" {
			return "", "", "", false, operatorInvalid("entry %s: invalid needs_code_from branch %q", en.ID, ref)
		}
	}
	switch ss {
	case StackStrategyNone:
		if len(en.NeedsCodeFrom) > 0 {
			return "", "", "", false, operatorInvalid("entry %s: stack_strategy %q cannot be combined with needs_code_from", en.ID, ss)
		}
	case StackStrategyStacked:
		if len(en.NeedsCodeFrom) > 1 {
			return "", "", "", false, operatorInvalid("entry %s: stack_strategy %q accepts at most 1 needs_code_from ref, got %d", en.ID, ss, len(en.NeedsCodeFrom))
		}
		if len(en.NeedsCodeFrom) == 1 && en.Base != "" {
			return "", "", "", false, operatorInvalid("entry %s: base %s conflicts with needs_code_from %s under stack_strategy %q", en.ID, en.Base, en.NeedsCodeFrom[0], ss)
		}
	case StackStrategyCherryPick:
		// 0..N refs permitted.
	}

	return r, d, ss, am, nil
}

func (e *engine) validatePlainBase(ctx context.Context, en Entry, _ RunnerKind, d DeliverableKind) error {
	if en.Plain {
		if en.Change != "" {
			return operatorInvalid("entry %s: plain cannot be combined with a change", en.ID)
		}
		if en.StopStage != nil && *en.StopStage != "" {
			return operatorInvalid("entry %s: plain cannot be combined with a stop_stage (a plain agent has no pipeline stages)", en.ID)
		}
	}
	if en.Runner == RunnerPlain {
		if en.Change != "" {
			return operatorInvalid("entry %s: runner %q cannot be combined with a change", en.ID, en.Runner)
		}
		if en.StopStage != nil && *en.StopStage != "" {
			return operatorInvalid("entry %s: runner %q cannot be combined with a stop_stage", en.ID, en.Runner)
		}
	}
	if d == DeliverableResult {
		if en.Change != "" {
			return operatorInvalid("entry %s: deliverable %q cannot be combined with a change", en.ID, d)
		}
		if en.StopStage != nil && *en.StopStage != "" {
			return operatorInvalid("entry %s: deliverable %q cannot be combined with a stop_stage", en.ID, d)
		}
	}
	if en.Base == "" {
		return nil
	}
	if safeBranch(en.Base) == "" {
		return operatorInvalid("entry %s: invalid base %q", en.ID, en.Base)
	}
	if _, err := e.git(ctx, en.Repo, "ls-remote", "--exit-code", "--heads", "origin", "refs/heads/"+en.Base); err != nil {
		if exitCode(err, 2) {
			return operatorInvalid("entry %s: base %s is not a branch on origin", en.ID, en.Base)
		}
		return operatorInvalid("entry %s: cannot verify base %s on origin: %s", en.ID, en.Base, stderrOf(err))
	}
	return nil
}

func (e *engine) queueID(first string) string {
	safeFirst := strings.ReplaceAll(first, ":", "-")
	return fmt.Sprintf("%s-%x", safeFirst, e.env.now().Unix())
}

func validStage(s string) bool {
	switch s {
	case "intake", "apply", "review", "hydrate", "ship", "review-pr":
		return true
	}
	return false
}
