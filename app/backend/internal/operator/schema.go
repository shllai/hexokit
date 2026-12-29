// Package operator is the host-level operator state store: the unified
// version: 2 schema (attempts + watches), the plain-file state store under
// $XDG_STATE_HOME/hexokit/operator/state.yaml, and the library operations
// behind `xk operator track`, `xk operator check`, `xk operator brief`,
// `xk operator adopt`, and `internal/autopilot`.
//
// The library owns the schema, the timestamps, the caps, workspace GC,
// legacy migration, and locked atomic writes; callers state intent and never
// hand-write the YAML. Reads are tolerant (unknown top-level keys survive a
// mutation), writes are typed.
package operator

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"hexokit/internal/validate"
)

const (
	// StateVersion is the unified host-level state.yaml schema version.
	StateVersion = 2

	// probeTimeout bounds each subprocess the library runs on a caller's
	// behalf (the gh repo lookup).
	probeTimeout = 10 * time.Second
	// failurePauseCap is the consecutive-probe-failure count that trips an
	// item to paused: true.
	failurePauseCap = 3
	// seenCap caps a watch's seen list (oldest pruned first).
	seenCap = 200
	// checkEveryFloor is the minimum check_every cadence.
	checkEveryFloor = time.Minute
	// checkEveryDefaultText is the check_every filled at add time for
	// shell watches that omit it, in the terse stored form ("5m").
	checkEveryDefaultText = "5m"
	// NoteCap is the number of notes kept per item (oldest pruned first).
	NoteCap = 50
	// NoteTextCap is the longest note text, in runes; longer text is an
	// error, never truncated.
	NoteTextCap = 1000
)

// WatchKind is the closed set of ad-hoc watch kinds in state.yaml.
type WatchKind string

const (
	WatchKindPane     WatchKind = "pane"
	WatchKindGitHubPR WatchKind = "github-pr"
	WatchKindShell    WatchKind = "shell"
	WatchKindNote     WatchKind = "note"
)

// WatchKindNames is the valid-kind list for messages, in table order.
const WatchKindNames = "pane, github-pr, shell, note"

// KindNames aliases WatchKindNames for callers printing valid watch kinds.
const KindNames = WatchKindNames

// ParseWatchKind parses a WatchKind value from external input, rejecting
// retired kinds (linear, slack, task) and unknown strings with *InvalidError.
func ParseWatchKind(s string) (WatchKind, error) {
	switch WatchKind(s) {
	case WatchKindPane:
		return WatchKindPane, nil
	case WatchKindGitHubPR:
		return WatchKindGitHubPR, nil
	case WatchKindShell:
		return WatchKindShell, nil
	case WatchKindNote:
		return WatchKindNote, nil
	default:
		return "", invalidf("unknown kind %q (valid: %s)", s, WatchKindNames)
	}
}

// RunnerKind selects the agent workflow on an Attempt.
type RunnerKind string

const (
	RunnerFab   RunnerKind = "fab"
	RunnerPlain RunnerKind = "plain"
)

// ParseRunnerKind parses a RunnerKind value from external input.
func ParseRunnerKind(s string) (RunnerKind, error) {
	switch RunnerKind(s) {
	case RunnerFab:
		return RunnerFab, nil
	case RunnerPlain:
		return RunnerPlain, nil
	default:
		return "", invalidf("invalid runner %q (valid: fab, plain)", s)
	}
}

// DeliverableKind selects what an Attempt produces.
type DeliverableKind string

const (
	DeliverablePR     DeliverableKind = "pr"
	DeliverableResult DeliverableKind = "result"
)

// ParseDeliverableKind parses a DeliverableKind value from external input.
func ParseDeliverableKind(s string) (DeliverableKind, error) {
	switch DeliverableKind(s) {
	case DeliverablePR:
		return DeliverablePR, nil
	case DeliverableResult:
		return DeliverableResult, nil
	default:
		return "", invalidf("invalid deliverable %q (valid: pr, result)", s)
	}
}

// StackStrategy selects how an Attempt inherits unmerged predecessor code.
type StackStrategy string

const (
	StackStrategyNone       StackStrategy = "none"
	StackStrategyStacked    StackStrategy = "stacked"
	StackStrategyCherryPick StackStrategy = "cherry-pick"
)

// ParseStackStrategy parses a StackStrategy value from external input.
func ParseStackStrategy(s string) (StackStrategy, error) {
	switch StackStrategy(s) {
	case StackStrategyNone:
		return StackStrategyNone, nil
	case StackStrategyStacked:
		return StackStrategyStacked, nil
	case StackStrategyCherryPick:
		return StackStrategyCherryPick, nil
	default:
		return "", invalidf("invalid stack_strategy %q (valid: none, stacked, cherry-pick)", s)
	}
}

// Probe modes.
const (
	probePane  = "pane"
	probeShell = "shell"
	probeNone  = "none"
)

// Note authors.
const (
	ByUser = "user"
	ByRun  = "run"
	ByChat = "chat"
)

// FailureNotePrefix starts the `by: run` note the loop leaves when a run fails
// to launch or exits without an outcome. It is not an answer to an
// instruction, so PendingInstruction skips it: the instruction stays pending
// for the next run that actually starts.
const FailureNotePrefix = "run failed: "

// Merge modes an Attempt may carry in merge_mode.
const (
	MergeModeCherryPickLadder  = "cherry-pick-ladder"
	MergeModeStackedPRs        = "stacked-prs"
	MergeModeMergeAuto         = "merge-auto"
	MergeModeIntegrationBranch = "integration-branch"
)

// stageNames is the valid pipeline-stage list for the pane stage flags.
var stageNames = []string{"intake", "apply", "review", "hydrate", "ship", "review-pr"}

// MergeModes lists the valid --mode values.
var MergeModes = []string{MergeModeCherryPickLadder, MergeModeStackedPRs, MergeModeMergeAuto, MergeModeIntegrationBranch}

// NoteAuthors lists the valid note authors.
var NoteAuthors = []string{ByUser, ByRun, ByChat}

// kindSpec carries one WatchKind's defaults. Each kind allows exactly its
// default probe mode.
type kindSpec struct {
	defaultProbe string
	doneWhen     string // "" = null default
}

var watchKinds = map[WatchKind]kindSpec{
	WatchKindPane:     {defaultProbe: probePane},
	WatchKindGitHubPR: {defaultProbe: probeShell, doneWhen: `state == "MERGED"`},
	WatchKindShell:    {defaultProbe: probeShell},
	WatchKindNote:     {defaultProbe: probeNone},
}

// githubPRProbeFields is the github-pr kind's default declared-field set.
var githubPRProbeFields = []string{PRFieldState, PRFieldMergedAt, PRFieldMergeable}

// UpstreamResultSnapshot persists a direct upstream issue's ## Result SHA-256
// hash and clipped summary on a dispatched Plan Machine Attempt.
type UpstreamResultSnapshot struct {
	Hash    string `yaml:"hash" json:"hash"`
	Summary string `yaml:"summary,omitempty" json:"summary,omitempty"`
}

// CloneUpstreamResults returns a shallow copy of src (nil when empty).
func CloneUpstreamResults(src map[string]UpstreamResultSnapshot) map[string]UpstreamResultSnapshot {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]UpstreamResultSnapshot, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// ProbeSpec declares how a watch is probed. argv/fields belong to shell
// probes (argv is an argv list, never a shell string).
type ProbeSpec struct {
	Mode   string   `yaml:"mode" json:"mode"`
	Argv   []string `yaml:"argv,omitempty" json:"argv,omitempty"`
	Fields []string `yaml:"fields,omitempty" json:"fields,omitempty"`
}

// Note is one append-only memory entry on an attempt or watch. At is set by
// the library.
type Note struct {
	At   string `yaml:"at" json:"at"`
	By   string `yaml:"by" json:"by"`
	Text string `yaml:"text" json:"text"`
}

// PendingInstruction reports an unanswered instruction: the newest `by: user`
// or `by: chat` note is strictly newer than the newest `by: run` note (or no
// run note exists). at is that instruction note's own `at`. Notes whose `at`
// does not parse, and run failure notes (FailureNotePrefix), are ignored. It is
// the one owner of this rule — the check's note condition and the run's
// judgment set both read it.
func PendingInstruction(notes []Note) (at string, ok bool) {
	var latestInstruction, latestRun time.Time
	for _, note := range notes {
		t, err := time.Parse(time.RFC3339, note.At)
		if err != nil {
			continue
		}
		switch note.By {
		case ByUser, ByChat:
			if t.After(latestInstruction) {
				latestInstruction, at = t, note.At
			}
		case ByRun:
			if strings.HasPrefix(note.Text, FailureNotePrefix) {
				continue
			}
			if t.After(latestRun) {
				latestRun = t
			}
		}
	}
	if latestInstruction.IsZero() || (!latestRun.IsZero() && !latestInstruction.After(latestRun)) {
		return "", false
	}
	return at, true
}

// PendingFailure reports a run failure nothing has answered yet: the item's
// newest `by: run` note is a failure note (FailureNotePrefix) and no later
// `by: run` note exists. at is that failure note's own `at`, so each failure
// is its own condition. Notes whose `at` does not parse are ignored, and of
// equal timestamps the note appended last counts as newest. It is the one
// owner of this rule — the check's failed condition reads it.
func PendingFailure(notes []Note) (at string, ok bool) {
	var latest time.Time
	for _, note := range notes {
		if note.By != ByRun {
			continue
		}
		t, err := time.Parse(time.RFC3339, note.At)
		if err != nil || t.Before(latest) {
			continue
		}
		latest = t
		at, ok = note.At, strings.HasPrefix(note.Text, FailureNotePrefix)
	}
	if !ok {
		return "", false
	}
	return at, true
}

// QuietStreak counts, per reason kind, the consecutive clean runs that looked
// at the item and left no note, notify or autopilot action. Keys is the item's
// Reported condition keys at the last quiet run and At that run's started_at;
// together they tell the judgment set whether anything new has arrived since.
type QuietStreak struct {
	Kinds map[string]int `yaml:"kinds" json:"kinds"`
	Keys  []string       `yaml:"keys,omitempty" json:"keys,omitempty"`
	At    string         `yaml:"at" json:"at"`
}

// AttemptPR holds inline PR observation state on an Attempt, eliminating the
// legacy pr_tracked + synthetic pr-<n> watch projection split.
type AttemptPR struct {
	Number     int                    `yaml:"number,omitempty" json:"number,omitempty"`
	RepoNWO    string                 `yaml:"repo_nwo,omitempty" json:"repo_nwo,omitempty"`
	Terminal   string                 `yaml:"terminal,omitempty" json:"terminal,omitempty"`
	CheckEvery string                 `yaml:"check_every,omitempty" json:"check_every,omitempty"`
	DoneWhen   string                 `yaml:"done_when,omitempty" json:"done_when,omitempty"`
	Then       string                 `yaml:"then,omitempty" json:"then,omitempty"`
	Last       map[string]interface{} `yaml:"last,omitempty" json:"last,omitempty"`
	CheckedAt  *string                `yaml:"checked_at,omitempty" json:"checked_at,omitempty"`
	Unchanged  int                    `yaml:"unchanged,omitempty" json:"unchanged,omitempty"`
	Failures   int                    `yaml:"failures,omitempty" json:"failures,omitempty"`
}

// Attempt is one dispatched execution attempt in state.yaml. Plan Machine
// attempts carry canonical IDs `plan:<ws>:<KEY>` via AttemptID.
type Attempt struct {
	ID        string `yaml:"id" json:"id"`
	Workspace string `yaml:"workspace" json:"workspace"`
	IssueKey  string `yaml:"issue_key,omitempty" json:"issue_key,omitempty"`
	Group     string `yaml:"group,omitempty" json:"group,omitempty"`
	Queue     string `yaml:"queue,omitempty" json:"queue,omitempty"`

	// Orthogonal execution contract
	Repo          string          `yaml:"repo,omitempty" json:"repo,omitempty"`
	Change        string          `yaml:"change,omitempty" json:"change,omitempty"`
	Task          string          `yaml:"task,omitempty" json:"task,omitempty"`
	Plain         bool            `yaml:"plain,omitempty" json:"plain,omitempty"`
	Bare          bool            `yaml:"bare,omitempty" json:"bare,omitempty"`
	Runner        RunnerKind      `yaml:"runner,omitempty" json:"runner,omitempty"`
	Deliverable   DeliverableKind `yaml:"deliverable,omitempty" json:"deliverable,omitempty"`
	NeedsCodeFrom []string        `yaml:"needs_code_from,omitempty" json:"needs_code_from,omitempty"`
	StackStrategy StackStrategy   `yaml:"stack_strategy,omitempty" json:"stack_strategy,omitempty"`
	AutoMerge     *bool           `yaml:"auto_merge,omitempty" json:"auto_merge,omitempty"`
	MergeMode     string          `yaml:"merge_mode,omitempty" json:"merge_mode,omitempty"`
	Base          string          `yaml:"base,omitempty" json:"base,omitempty"`
	StopStage     string          `yaml:"stop_stage,omitempty" json:"stop_stage,omitempty"`
	SpawnedBy     string          `yaml:"spawned_by,omitempty" json:"spawned_by,omitempty"`

	// Local crash/retry guards & runtime bindings
	Spawning        string                            `yaml:"spawning,omitempty" json:"spawning,omitempty"`
	Respawned       bool                              `yaml:"respawned,omitempty" json:"respawned,omitempty"`
	Skipped         bool                              `yaml:"skipped,omitempty" json:"skipped,omitempty"`
	FailedWorktree  string                            `yaml:"failed_worktree,omitempty" json:"failed_worktree,omitempty"`
	ReuseWorktree   string                            `yaml:"reuse_worktree,omitempty" json:"reuse_worktree,omitempty"`
	ReuseBranch     string                            `yaml:"reuse_branch,omitempty" json:"reuse_branch,omitempty"`
	Worktree        string                            `yaml:"worktree,omitempty" json:"worktree,omitempty"`
	Branch          string                            `yaml:"branch,omitempty" json:"branch,omitempty"`
	BaseSHA         string                            `yaml:"base_sha,omitempty" json:"base_sha,omitempty"`
	Pane            string                            `yaml:"pane,omitempty" json:"pane,omitempty"`
	PanePID         int                               `yaml:"pane_pid,omitempty" json:"pane_pid,omitempty"`
	Session         string                            `yaml:"session,omitempty" json:"session,omitempty"`
	Stage           string                            `yaml:"stage,omitempty" json:"stage,omitempty"`
	Agent           string                            `yaml:"agent,omitempty" json:"agent,omitempty"`
	DoneAt          *string                           `yaml:"done_at" json:"done_at"`
	Paused          bool                              `yaml:"paused,omitempty" json:"paused,omitempty"`
	Escalated       map[string]interface{}            `yaml:"escalated" json:"escalated"`
	UpstreamResults map[string]UpstreamResultSnapshot `yaml:"upstream_results,omitempty" json:"upstream_results,omitempty"`

	// Inline PR observation
	PR *AttemptPR `yaml:"pr,omitempty" json:"pr,omitempty"`

	// Observation & triage state
	Reported       []string     `yaml:"reported,omitempty" json:"reported,omitempty"`
	Quiet          *QuietStreak `yaml:"quiet,omitempty" json:"quiet,omitempty"`
	AnsweredNoteAt string       `yaml:"answered_note_at,omitempty" json:"answered_note_at,omitempty"`
	Notes          []Note       `yaml:"notes,omitempty" json:"notes,omitempty"`
	CheckedAt      *string      `yaml:"checked_at" json:"checked_at"`
	Unchanged      int          `yaml:"unchanged" json:"unchanged"`
	Failures       int          `yaml:"failures" json:"failures"`
	AddedAt        string       `yaml:"added_at" json:"added_at"`
	UpdatedAt      string       `yaml:"updated_at" json:"updated_at"`
}

// IsDone reports whether the attempt's agent work has completed.
func (a Attempt) IsDone() bool {
	return a.DoneAt != nil && *a.DoneAt != ""
}

// EffectiveMergeMode returns the attempt's merge mode (defaulting to
// cherry-pick-ladder when unset).
func (a Attempt) EffectiveMergeMode() string {
	if a.MergeMode != "" {
		return a.MergeMode
	}
	return MergeModeCherryPickLadder
}

// EffectiveAutoMerge returns whether auto-merge is authorized on the attempt.
func (a Attempt) EffectiveAutoMerge() bool {
	if a.AutoMerge != nil {
		return *a.AutoMerge
	}
	return a.EffectiveMergeMode() == MergeModeMergeAuto
}

// EffectiveDeliverable returns the attempt's deliverable kind (defaulting to pr).
func (a Attempt) EffectiveDeliverable() DeliverableKind {
	if a.Deliverable != "" {
		return a.Deliverable
	}
	return DeliverablePR
}

// DeferDoneUntilPRTerminal reports whether completion of an attempt's agent
// work (e.g. fab ship: done) must leave DoneAt unset while its PR is still
// absent or open/draft/unmerged. Scoped strictly to deliverable: pr with
// auto_merge: true running to the PR terminus so non-auto-merge, result, and
// early stop_stage attempts keep their built-in completion semantics.
func (a Attempt) DeferDoneUntilPRTerminal() bool {
	if a.EffectiveDeliverable() != DeliverablePR || !a.EffectiveAutoMerge() {
		return false
	}
	if a.StopStage != "" && a.StopStage != terminusStage {
		return false
	}
	return a.PR == nil || a.PR.Terminal == ""
}

// EffectiveStackStrategy returns the attempt's stack strategy.
func (a Attempt) EffectiveStackStrategy() StackStrategy {
	if a.StackStrategy != "" {
		return a.StackStrategy
	}
	switch a.EffectiveMergeMode() {
	case MergeModeMergeAuto, MergeModeIntegrationBranch:
		return StackStrategyNone
	case MergeModeStackedPRs:
		return StackStrategyStacked
	default:
		return StackStrategyCherryPick
	}
}

// Watch is one ad-hoc single-item watch entry (`pane`, `github-pr`, `shell`,
// `note`) in state.yaml. Workspace is optional ("" = host-wide; required for
// kind: pane).
type Watch struct {
	ID             string                 `yaml:"id" json:"id"`
	Workspace      string                 `yaml:"workspace,omitempty" json:"workspace,omitempty"`
	Kind           WatchKind              `yaml:"kind" json:"kind"`
	Probe          ProbeSpec              `yaml:"probe" json:"probe"`
	CheckEvery     *string                `yaml:"check_every" json:"check_every"`
	DoneWhen       *string                `yaml:"done_when" json:"done_when"`
	Then           *string                `yaml:"then" json:"then"`
	Scope          map[string]interface{} `yaml:"scope" json:"scope"`
	Last           map[string]interface{} `yaml:"last" json:"last"`
	Seen           []string               `yaml:"seen,omitempty" json:"seen,omitempty"`
	Notes          []Note                 `yaml:"notes,omitempty" json:"notes,omitempty"`
	Reported       []string               `yaml:"reported,omitempty" json:"reported,omitempty"`
	AnsweredNoteAt string                 `yaml:"answered_note_at,omitempty" json:"answered_note_at,omitempty"`
	Quiet          *QuietStreak           `yaml:"quiet,omitempty" json:"quiet,omitempty"`
	CheckedAt      *string                `yaml:"checked_at" json:"checked_at"`
	Unchanged      int                    `yaml:"unchanged" json:"unchanged"`
	Failures       int                    `yaml:"failures" json:"failures"`
	Paused         bool                   `yaml:"paused" json:"paused"`
	DoneAt         *string                `yaml:"done_at" json:"done_at"`
	AddedAt        string                 `yaml:"added_at" json:"added_at"`
	UpdatedAt      string                 `yaml:"updated_at" json:"updated_at"`
}

// IsDone reports whether the watch is done: a persisted done_at, or its
// done_when holding against its last observed fields.
func (w Watch) IsDone() bool { return watchDone(w) }

// BranchMapEntry is one `branch_map` value, keyed by change id.
type BranchMapEntry struct {
	Branch    string `yaml:"branch" json:"branch"`
	Repo      string `yaml:"repo" json:"repo"`
	Workspace string `yaml:"workspace,omitempty" json:"workspace,omitempty"`
	PRURL     string `yaml:"pr_url,omitempty" json:"pr_url,omitempty"`
}

// State is the typed view of the host-level state.yaml file: the owned
// sections plus unknown top-level keys that survive a rewrite.
type State struct {
	Version               int
	MigratedLegacy        bool
	Attempts              []Attempt
	Watches               []Watch
	BranchMap             map[string]BranchMapEntry
	LastCheckAt           string
	WorkspaceLastCheckAt  map[string]string
	WorkspaceMissingSince map[string]string
	PlanDone              map[string]string
	extra                 map[string]interface{}
}

// HasID reports whether id is already in use by either an Attempt or a Watch.
func (s *State) HasID(id string) bool {
	return indexOfAttempt(s.Attempts, id) >= 0 || indexOfWatch(s.Watches, id) >= 0
}

// InvalidError marks a caller mistake (bad flag value, schema violation) as
// opposed to an operational failure (IO, lock, missing item); the CLI maps it
// to the usage exit class.
type InvalidError struct{ msg string }

func (e *InvalidError) Error() string { return e.msg }

func invalidf(format string, a ...interface{}) error {
	return &InvalidError{msg: fmt.Sprintf(format, a...)}
}

// NewInvalidError constructs an *InvalidError for downstream packages (such as
// internal/autopilot) that share operator's usage-error classification.
func NewInvalidError(format string, a ...interface{}) error {
	return invalidf(format, a...)
}

var nonWorktreeChars = regexp.MustCompile(`[^a-z0-9._-]+`)

// AttemptID builds the canonical host-level attempt key `plan:<ws>:<KEY>`.
func AttemptID(workspace, issueKey string) string {
	ws := strings.TrimSpace(workspace)
	key := strings.ToUpper(strings.TrimSpace(issueKey))
	return "plan:" + ws + ":" + key
}

// ParseAttemptID splits a canonical `plan:<ws>:<KEY>` attempt key.
func ParseAttemptID(id string) (workspace, issueKey string, ok bool) {
	rest, found := strings.CutPrefix(id, "plan:")
	if !found {
		return "", "", false
	}
	ws, key, sep := strings.Cut(rest, ":")
	if !sep || ws == "" || key == "" || strings.Contains(key, ":") {
		return "", "", false
	}
	if validate.ValidateServerName(ws) != "" {
		return "", "", false
	}
	return ws, key, true
}

// WorktreeNameFor derives a git-safe worktree and branch name from an Attempt.
// Canonical `plan:<ws>:<KEY>` attempts map to `plan-<lower(KEY)>` (matching
// planmachine PR branch probes while keeping `:` out of git refs and macOS
// paths). Non-plan attempt IDs sanitize `:` to `-`.
func WorktreeNameFor(attempt Attempt) string {
	if _, key, ok := ParseAttemptID(attempt.ID); ok {
		return "plan-" + sanitizeWorktreeSegment(key)
	}
	if attempt.IssueKey != "" && strings.HasPrefix(attempt.ID, "plan:") {
		return "plan-" + sanitizeWorktreeSegment(attempt.IssueKey)
	}
	return strings.ReplaceAll(attempt.ID, ":", "-")
}

func sanitizeWorktreeSegment(s string) string {
	clean := nonWorktreeChars.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
	clean = strings.Trim(clean, "-")
	if clean == "" {
		return "issue"
	}
	return clean
}

// normalizeCheckEvery forces null for pane/none watches, fills the 5m default
// for shell watches when omitted, and rejects a cadence below the floor.
func normalizeCheckEvery(mode, given string) (*string, error) {
	if mode == probePane || mode == probeNone {
		return nil, nil
	}
	if given == "" {
		def := checkEveryDefaultText
		return &def, nil
	}
	dur, err := time.ParseDuration(given)
	if err != nil {
		return nil, invalidf("invalid --check-every %q: %v", given, err)
	}
	if dur < checkEveryFloor {
		return nil, invalidf("--check-every %q is below the %s floor", given, checkEveryFloor)
	}
	return &given, nil
}

// validateWatch validates a Watch record against the closed-set kind rules.
func validateWatch(w Watch) error {
	if w.ID == "" {
		return invalidf("watch id must not be empty")
	}
	wk, err := ParseWatchKind(string(w.Kind))
	if err != nil {
		return err
	}
	if w.Workspace != "" {
		if msg := validate.ValidateServerName(w.Workspace); msg != "" {
			return invalidf("invalid workspace %q: %s", w.Workspace, msg)
		}
	}
	if wk == WatchKindPane && w.Workspace == "" {
		return invalidf("kind %s requires a workspace", WatchKindPane)
	}
	kd := watchKinds[wk]
	if w.Probe.Mode != kd.defaultProbe {
		return invalidf("kind %s does not allow probe mode %q", w.Kind, w.Probe.Mode)
	}
	if w.Probe.Mode == probeShell {
		if len(w.Probe.Argv) == 0 {
			return invalidf("shell probe requires --argv")
		}
		if len(w.Probe.Fields) == 0 {
			return invalidf("shell probe requires --fields")
		}
	}
	if w.DoneWhen != nil && *w.DoneWhen != "" {
		if _, err := Parse(*w.DoneWhen); err != nil {
			return invalidf("invalid --done-when: %v", err)
		}
	}
	return nil
}

// ValidateAttempt validates an Attempt record's identity and enum fields.
func ValidateAttempt(a Attempt) error {
	if a.ID == "" {
		return invalidf("attempt id must not be empty")
	}
	if msg := validate.ValidateServerName(a.Workspace); msg != "" {
		return invalidf("invalid workspace %q: %s", a.Workspace, msg)
	}
	if a.Runner != "" {
		if _, err := ParseRunnerKind(string(a.Runner)); err != nil {
			return err
		}
	}
	if a.Deliverable != "" {
		if _, err := ParseDeliverableKind(string(a.Deliverable)); err != nil {
			return err
		}
	}
	if a.StackStrategy != "" {
		if _, err := ParseStackStrategy(string(a.StackStrategy)); err != nil {
			return err
		}
	}
	return nil
}

func indexOfAttempt(attempts []Attempt, id string) int {
	for i := range attempts {
		if attempts[i].ID == id {
			return i
		}
	}
	return -1
}

func indexOfWatch(watches []Watch, id string) int {
	for i := range watches {
		if watches[i].ID == id {
			return i
		}
	}
	return -1
}

// IndexOfAttempt returns the position of the attempt with id, or -1.
func IndexOfAttempt(attempts []Attempt, id string) int { return indexOfAttempt(attempts, id) }

// watchDone reports whether the watch's done_when fires against its last
// observed fields. A persisted done_at is durable evidence and wins.
func watchDone(w Watch) bool {
	if w.DoneAt != nil && *w.DoneAt != "" {
		return true
	}
	if w.DoneWhen == nil || *w.DoneWhen == "" {
		return false
	}
	p, err := Parse(*w.DoneWhen)
	if err != nil {
		return false
	}
	return p.Eval(w.Last)
}

// scopeString reads a string scope value ("" for absent/null/non-string).
func scopeString(scope map[string]interface{}, key string) string {
	s, _ := scope[key].(string)
	return s
}

// paneScope seeds the pinned pane watch scope keys as null.
func paneScope() map[string]interface{} {
	return map[string]interface{}{
		"pane": nil, "pane_pid": nil, "change": nil, "repo": nil, "session": nil,
		"branch": nil, "stage": nil, "agent": nil, "stop_stage": nil,
		"spawned_by": nil,
	}
}

// parseCheckEvery parses a *string check_every duration; nil/unparseable reports false.
func parseCheckEvery(ce *string) (time.Duration, bool) {
	if ce == nil || *ce == "" {
		return 0, false
	}
	d, err := time.ParseDuration(*ce)
	return d, err == nil
}

// scopePRNumber renders scope.pr as the PR-number argv token (JSON numbers
// decode as float64; hand-written YAML may carry an int or string).
func scopePRNumber(scope map[string]interface{}) string {
	switch v := scope["pr"].(type) {
	case float64:
		if v != math.Trunc(v) {
			return ""
		}
		return fmt.Sprintf("%d", int64(v))
	case int:
		return fmt.Sprintf("%d", v)
	case int64:
		return fmt.Sprintf("%d", v)
	case string:
		return strings.TrimSpace(v)
	}
	return ""
}
