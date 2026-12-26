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

// Engine-file field names. Ledger projections never carry these keys.
const (
	scopeTask      = "task"
	scopePlain     = "plain"
	scopeBase      = "base"
	scopeGroup     = "group"
	scopeBare      = "bare"
	scopeRespawned = "respawned"
	scopeSkipped   = "skipped"
	scopeSpawning  = "spawning"
	scopeQueue     = "queue"
	scopeEscalated = "escalated"
	scopeMergeMode = "merge_mode"
	scopeProjected = "projected"
	// Orthogonal execution contract keys.
	scopeRunner        = "runner"
	scopeDeliverable   = "deliverable"
	scopeNeedsCodeFrom = "needs_code_from"
	scopeStackStrategy = "stack_strategy"
	scopeAutoMerge     = "auto_merge"
	// scopeReuseWorktree and scopeReuseBranch are Entry.Leftover.
	scopeReuseWorktree = "reuse_worktree"
	scopeReuseBranch   = "reuse_branch"
	// scopeFailedWorktree is a worktree whose init failed. No agent may enter it.
	scopeFailedWorktree = "failed_worktree"
	// scopePRTracked records that a queue item's PR was handled: the id of
	// the ledger item that tracks it, or the PR's terminal state.
	scopePRTracked = "pr_tracked"
	// scopeEngineDone distinguishes the engine file's own done_at from an
	// overlaid projection timestamp in the decision snapshot.
	scopeEngineDone = "engine_done_at"
	// scopeUpstreamResults carries direct upstream ## Result snapshots recorded
	// when a Plan Machine issue is dispatched.
	scopeUpstreamResults = "upstream_results"
)

var itemIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// RunnerKind selects the agent workflow on a queue item.
type RunnerKind string

const (
	RunnerFab   RunnerKind = "fab"
	RunnerPlain RunnerKind = "plain"
)

// ParseRunnerKind parses a RunnerKind value from external input.
func ParseRunnerKind(s string) (RunnerKind, error) {
	switch s {
	case string(RunnerFab):
		return RunnerFab, nil
	case string(RunnerPlain):
		return RunnerPlain, nil
	default:
		return "", operatorInvalid("invalid runner %q (valid: fab, plain)", s)
	}
}

// DeliverableKind selects what a queue item produces.
type DeliverableKind string

const (
	DeliverablePR     DeliverableKind = "pr"
	DeliverableResult DeliverableKind = "result"
)

// ParseDeliverableKind parses a DeliverableKind value from external input.
func ParseDeliverableKind(s string) (DeliverableKind, error) {
	switch s {
	case string(DeliverablePR):
		return DeliverablePR, nil
	case string(DeliverableResult):
		return DeliverableResult, nil
	default:
		return "", operatorInvalid("invalid deliverable %q (valid: pr, result)", s)
	}
}

// StackStrategy selects how a queue item inherits unmerged predecessor code.
type StackStrategy string

const (
	StackStrategyNone       StackStrategy = "none"
	StackStrategyStacked    StackStrategy = "stacked"
	StackStrategyCherryPick StackStrategy = "cherry-pick"
)

// ParseStackStrategy parses a StackStrategy value from external input.
func ParseStackStrategy(s string) (StackStrategy, error) {
	switch s {
	case string(StackStrategyNone):
		return StackStrategyNone, nil
	case string(StackStrategyStacked):
		return StackStrategyStacked, nil
	case string(StackStrategyCherryPick):
		return StackStrategyCherryPick, nil
	default:
		return "", operatorInvalid("invalid stack_strategy %q (valid: none, stacked, cherry-pick)", s)
	}
}

// Entry is one queue entry as it arrives on stdin. Exactly one of Change (an
// existing fab change) and Task (raw text) names the work; neither is a bare
// agent, which nothing may depend on. Plain makes a Task run as a plain agent
// even in a fab repo; Base is the branch the worktree starts from and the PR
// targets (the default branch when empty).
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
	// Paused queues the entry held: the spawn gate skips it until
	// `autopilot resume` — a plan step behind a user gate.
	Paused bool `json:"paused,omitempty"`
	// Leftover starts the item in the worktree or on the branch of the dropped
	// attempt it replaces (RemoveDead). Only that record makes a worktree safe to
	// enter, so it is not part of the stdin form.
	Leftover Leftover `json:"-"`
	// UpstreamResults stores direct upstream ## Result SHA-256 snapshots at
	// dispatch for Plan Machine drift detection. Programmatic-only like Leftover.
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

// InvalidError marks a caller mistake; the CLI maps it to the usage class.
type InvalidError struct{ msg string }

func (e *InvalidError) Error() string { return e.msg }

func operatorInvalid(format string, a ...interface{}) error {
	return &InvalidError{msg: fmt.Sprintf(format, a...)}
}

// QueueOptions are the queue verb's inputs.
type QueueOptions struct {
	// Mode is the --mode flag ("" = not given).
	Mode    string
	ModeSet bool
	// Group is the --group flag: the tmux session every item of the call
	// spawns into ("" = not given). GroupSet distinguishes an explicit empty
	// value, which is refused.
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
// cherry-pick-ladder. An invalid value from either source is an error naming
// the valid set: the destructive tier never falls back silently.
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

// modeOf reads an item's stored mode; null reads as cherry-pick-ladder for
// items created before queues stamped one.
func modeOf(it operator.TrackedItem) string {
	if m := operator.ScopeString(it.Scope, scopeMergeMode); m != "" {
		return m
	}
	return operator.MergeModeCherryPickLadder
}

func scopeBool(it operator.TrackedItem, key string) bool {
	b, _ := it.Scope[key].(bool)
	return b
}

func scopeBoolPtr(scope map[string]interface{}, key string) *bool {
	switch v := scope[key].(type) {
	case bool:
		b := v
		return &b
	case *bool:
		if v == nil {
			return nil
		}
		b := *v
		return &b
	}
	return nil
}

func scopeStringSlice(scope map[string]interface{}, key string) []string {
	switch v := scope[key].(type) {
	case []string:
		if len(v) == 0 {
			return nil
		}
		return append([]string(nil), v...)
	case []interface{}:
		if len(v) == 0 {
			return nil
		}
		out := make([]string, 0, len(v))
		for _, elem := range v {
			if s, ok := elem.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	return nil
}

func boolPtrCopy(p *bool) *bool {
	if p == nil {
		return nil
	}
	b := *p
	return &b
}

func runnerOf(it operator.TrackedItem) RunnerKind {
	if s := operator.ScopeString(it.Scope, scopeRunner); s != "" {
		if r, err := ParseRunnerKind(s); err == nil {
			return r
		}
	}
	if scopeBool(it, scopePlain) {
		return RunnerPlain
	}
	return ""
}

func deliverableOf(it operator.TrackedItem) DeliverableKind {
	if s := operator.ScopeString(it.Scope, scopeDeliverable); s != "" {
		if d, err := ParseDeliverableKind(s); err == nil {
			return d
		}
	}
	return DeliverablePR
}

func stackStrategyOf(it operator.TrackedItem) StackStrategy {
	if s := operator.ScopeString(it.Scope, scopeStackStrategy); s != "" {
		if ss, err := ParseStackStrategy(s); err == nil {
			return ss
		}
	}
	return defaultStackStrategyForMode(modeOf(it))
}

func defaultStackStrategyForMode(mode string) StackStrategy {
	switch mode {
	case operator.MergeModeMergeAuto:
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

func effectiveAutoMerge(it operator.TrackedItem) bool {
	if p := scopeBoolPtr(it.Scope, scopeAutoMerge); p != nil {
		return *p
	}
	return modeOf(it) == operator.MergeModeMergeAuto
}

func isBare(it operator.TrackedItem) bool {
	b, _ := it.Scope[scopeBare].(bool)
	return b
}

// ErrQueueBusy reports that no queue was written because another pass holds the lock.
var ErrQueueBusy = errors.New("busy: another autopilot pass is running on this server; queue not written, retry")

// Enqueue validates and writes the engine file under the pass lock, then runs
// one pass. Dry runs resolve and validate only; they take no lock and write nothing.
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
		items, misfits, err := e.buildQueue(ctx, st, entries, mode, opts.Group)
		if err != nil {
			return nil, err
		}
		if len(misfits) > 0 {
			rec.Misfits = misfits
		}
		for _, it := range items {
			rec.Items = append(rec.Items, it.ID)
		}
		if env.DryRun {
			return newResult(true), nil
		}
		if err := e.mutateEngine(func(fresh *engineState) error {
			view, _, err := engineView(env.StatePath)
			if err != nil {
				return err
			}
			for _, it := range items {
				if fresh.has(it.ID) || operator.IndexOf(view.Tracked, it.ID) >= 0 {
					return operatorInvalid("tracked item %s already exists", it.ID)
				}
			}
			for _, it := range items {
				if err := operator.ValidateDeps(it, append(append([]operator.TrackedItem(nil), view.Tracked...), items...)); err != nil {
					return err
				}
				fresh.upsert(engineItemFromTracked(it, false))
			}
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

// validateGroup refuses a --group that is not a usable new session name or
// that sits in the reserved session namespace. Group names reach tmux argv, so
// this runs before anything is written.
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

// buildQueue validates the entries against the loaded state and returns the
// items with implicit chaining applied.
func (e *engine) buildQueue(ctx context.Context, st *operator.State, entries []Entry, mode, group string) ([]operator.TrackedItem, []string, error) {
	byID := map[string]Entry{}
	pos := map[string]int{}
	resolvedRunner := map[string]RunnerKind{}
	resolvedDeliverable := map[string]DeliverableKind{}
	resolvedStack := map[string]StackStrategy{}
	resolvedAutoMerge := map[string]bool{}
	for i, en := range entries {
		if !itemIDRe.MatchString(en.ID) {
			return nil, nil, operatorInvalid("invalid id %q (letters, digits, '.', '_', '-'; at most 64)", en.ID)
		}
		if _, dup := byID[en.ID]; dup {
			return nil, nil, operatorInvalid("duplicate id %q in the queue", en.ID)
		}
		if operator.IndexOf(st.Tracked, en.ID) >= 0 {
			return nil, nil, operatorInvalid("tracked item %s already exists", en.ID)
		}
		if en.Change != "" && !changeIDRe.MatchString(en.Change) {
			return nil, nil, operatorInvalid("entry %s: invalid change %q", en.ID, en.Change)
		}
		if en.Change != "" && en.Task != "" {
			return nil, nil, operatorInvalid("entry %s names both a change and a task", en.ID)
		}
		en.Repo = cleanRepo(en.Repo)
		if err := e.validateRepo(ctx, en.Repo); err != nil {
			return nil, nil, operatorInvalid("entry %s: %v", en.ID, err)
		}
		if en.StopStage != nil && *en.StopStage != "" && !validStage(*en.StopStage) {
			return nil, nil, operatorInvalid("entry %s: invalid stop_stage %q", en.ID, *en.StopStage)
		}
		r, d, ss, am, err := e.resolveAndValidateEntry(ctx, en, mode)
		if err != nil {
			return nil, nil, err
		}
		if err := e.validatePlainBase(ctx, en, r, d); err != nil {
			return nil, nil, err
		}
		resolvedRunner[en.ID] = r
		resolvedDeliverable[en.ID] = d
		resolvedStack[en.ID] = ss
		resolvedAutoMerge[en.ID] = am
		byID[en.ID] = en
		pos[en.ID] = i
	}

	queueID := e.queueID(entries[0].ID)
	var misfits []string
	items := make([]operator.TrackedItem, 0, len(entries))
	for i, en := range entries {
		en.Repo = cleanRepo(en.Repo)
		deps, _ := e.depsFor(entries, i, mode)
		if en.DependsOn != nil {
			deps = append([]string{}, *en.DependsOn...)
		}
		ss := resolvedStack[en.ID]
		for _, d := range deps {
			if err := checkDep(st, byID, en, d); err != nil {
				return nil, nil, err
			}
			if j, inQueue := pos[d]; inQueue && j >= i {
				return nil, nil, operatorInvalid("entry %s depends on %s, which is not an earlier entry in the queue: a dependency must come before its dependent", en.ID, d)
			}
			if err := checkDepBase(st, byID, en, d, ss); err != nil {
				return nil, nil, err
			}
		}
		scope := map[string]interface{}{
			"repo": en.Repo, scopeMergeMode: mode, scopeBare: en.Change == "" && en.Task == "", scopeQueue: queueID,
			scopeDeliverable: string(resolvedDeliverable[en.ID]),
			scopeStackStrategy: string(ss),
			scopeAutoMerge: resolvedAutoMerge[en.ID],
		}
		if r := resolvedRunner[en.ID]; r != "" {
			scope[scopeRunner] = string(r)
		}
		if len(en.NeedsCodeFrom) > 0 {
			scope[scopeNeedsCodeFrom] = append([]string(nil), en.NeedsCodeFrom...)
		}
		if en.Change != "" {
			scope["change"] = en.Change
		}
		if en.Task != "" {
			scope[scopeTask] = en.Task
		}
		if en.Plain && en.Task != "" {
			scope[scopePlain] = true
		}
		if en.Base != "" {
			scope[scopeBase] = en.Base
		}
		if group != "" {
			scope[scopeGroup] = group
		}
		if en.Leftover.Worktree != "" {
			scope[scopeReuseWorktree] = en.Leftover.Worktree
		}
		if en.Leftover.Branch != "" {
			scope[scopeReuseBranch] = en.Leftover.Branch
		}
		if en.StopStage != nil && *en.StopStage != "" {
			scope["stop_stage"] = *en.StopStage
		}
		if len(en.UpstreamResults) > 0 {
			scope[scopeUpstreamResults] = cloneUpstreamResults(en.UpstreamResults)
		}
		it, err := operator.NewPaneItem(en.ID, deps, scope)
		if err != nil {
			return nil, nil, err
		}
		it.Paused = en.Paused
		items = append(items, it)
	}
	return items, misfits, nil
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

// validatePlainBase checks an entry's plain, runner, deliverable and base
// fields. A plain/result entry has no change and no pipeline stages to stop
// at; a base must be a valid branch name that exists on the repo's origin,
// probed authoritatively with ls-remote rather than a possibly stale
// remote-tracking ref.
func (e *engine) validatePlainBase(ctx context.Context, en Entry, r RunnerKind, d DeliverableKind) error {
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

// queueID names one `queue` call: the first entry's id plus the call time, so
// the items of a queue can be told apart from user-tracked panes and from other
// queues.
func (e *engine) queueID(first string) string {
	return fmt.Sprintf("%s-%x", first, e.env.now().Unix())
}

// depsFor is the implicit chaining for entry i: the nearest earlier entry in
// the same repo, else the immediately previous entry (a cross-repo,
// ordering-only barrier). merge-auto chains every entry to its predecessor as
// a barrier only.
func (e *engine) depsFor(entries []Entry, i int, mode string) ([]string, bool) {
	if i == 0 {
		return []string{}, false
	}
	if mode == operator.MergeModeMergeAuto {
		return []string{entries[i-1].ID}, false
	}
	repo := cleanRepo(entries[i].Repo)
	for j := i - 1; j >= 0; j-- {
		if cleanRepo(entries[j].Repo) == repo {
			return []string{entries[j].ID}, false
		}
	}
	return []string{entries[i-1].ID}, false
}

// checkDep rejects a dependency that is unknown or names a bare agent.
func checkDep(st *operator.State, byID map[string]Entry, en Entry, dep string) error {
	if dep == en.ID {
		return operatorInvalid("entry %s depends on itself", en.ID)
	}
	if d, ok := byID[dep]; ok {
		if d.Change == "" && d.Task == "" {
			return operatorInvalid("entry %s depends on %s, a bare agent with no task: nothing can depend on it", en.ID, dep)
		}
		return nil
	}
	i := operator.IndexOf(st.Tracked, dep)
	if i < 0 {
		return operatorInvalid("entry %s depends on %q, which is neither in this queue nor tracked", en.ID, dep)
	}
	if isBare(st.Tracked[i]) {
		return operatorInvalid("entry %s depends on %s, a bare agent with no task: nothing can depend on it", en.ID, dep)
	}
	return nil
}

// checkDepBase refuses a base that cannot sit with a same-repo dependency: a
// stacked-prs entry bases on its dependency's branch, and a cherry-pick-ladder
// entry cherry-picks origin/<base>..<dep>, which carries the dependency's whole
// history unless both start from the same base ("" is the default branch). A
// merge-auto barrier only orders the two, so any bases are fine.
func checkDepBase(st *operator.State, byID map[string]Entry, en Entry, dep string, ss StackStrategy) error {
	if !sameRepoDep(st, byID, en, dep) {
		return nil
	}
	switch ss {
	case StackStrategyNone:
		// Ordering-only barrier; any bases are fine.
	case StackStrategyStacked:
		if en.Base != "" {
			return operatorInvalid("entry %s: base %s conflicts with its stacked-prs dependency %s: a stacked entry bases on its dependency's branch", en.ID, en.Base, dep)
		}
	case StackStrategyCherryPick:
		if db := depBaseOf(st, byID, dep); db != en.Base {
			return operatorInvalid("entry %s: base %q differs from its dependency %s's base %q: a cherry-pick-ladder entry and its same-repo dependencies must start from the same base", en.ID, en.Base, dep, db)
		}
	}
	return nil
}

// depBaseOf is a dependency's base: its queue entry's, else its tracked scope's.
func depBaseOf(st *operator.State, byID map[string]Entry, dep string) string {
	if d, ok := byID[dep]; ok {
		return d.Base
	}
	if i := operator.IndexOf(st.Tracked, dep); i >= 0 {
		return operator.ScopeString(st.Tracked[i].Scope, scopeBase)
	}
	return ""
}

func sameRepoDep(st *operator.State, byID map[string]Entry, en Entry, dep string) bool {
	repo := cleanRepo(en.Repo)
	if d, ok := byID[dep]; ok {
		return cleanRepo(d.Repo) == repo
	}
	if i := operator.IndexOf(st.Tracked, dep); i >= 0 {
		return cleanRepo(depRepo(st, st.Tracked[i])) == repo
	}
	return false
}

// depRepo is the repo of a dependency: its scope.repo, else its branch_map
// entry's.
func depRepo(st *operator.State, dep operator.TrackedItem) string {
	if r := operator.ScopeString(dep.Scope, "repo"); r != "" {
		return r
	}
	for _, key := range []string{operator.ScopeString(dep.Scope, "change"), dep.ID} {
		if be, ok := st.BranchMap[key]; ok && be.Repo != "" {
			return be.Repo
		}
	}
	return ""
}

func validStage(s string) bool {
	switch s {
	case "intake", "apply", "review", "hydrate", "ship", "review-pr":
		return true
	}
	return false
}
