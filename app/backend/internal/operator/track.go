package operator

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"hexokit/internal/tmux"
)

// panePIDTimeout bounds the tmux pane_pid lookup at add/update.
const panePIDTimeout = 5 * time.Second

// paneSugarFlags are the pane scope shortcut flags; each maps to the scope key
// of the same name with '-' as '_'.
var paneSugarFlags = []string{"pane", "repo", "session", "branch", "stage", "agent", "stop-stage", "spawned-by", "change"}

// PaneSugarFlags lists the pane scope shortcut flag names.
func PaneSugarFlags() []string { return append([]string(nil), paneSugarFlags...) }

// ghNameWithOwnerFn resolves a local repo path's owner/repo via `gh repo
// view`. A failure is an add-time error: the argv is never silently left
// without --repo. Injectable seam; argv-only and bounded by probeTimeout.
var ghNameWithOwnerFn = func(ctx context.Context, repoDir string) (string, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "gh", "repo", "view", "--json", "nameWithOwner")
	cmd.Dir = repoDir
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	var v struct {
		NameWithOwner string `json:"nameWithOwner"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return "", err
	}
	if v.NameWithOwner == "" {
		return "", fmt.Errorf("gh repo view returned an empty nameWithOwner")
	}
	return v.NameWithOwner, nil
}

// panePIDFn is the tmux pane_pid lookup seam.
var panePIDFn = tmux.PanePIDCtx

// AddSpec is the input of Add. Unset fields are the zero value; DoneWhen and
// Then are pointers because an explicitly empty value clears to null while an
// unset one takes the kind default.
type AddSpec struct {
	ID         string
	Workspace  string
	Kind       WatchKind
	Server     string // tmux server for pane_pid lookup (and fallback workspace for pane watches)
	Probe      string
	Argv       []string
	Fields     []string
	CheckEvery string
	DoneWhen   *string
	Then       *string
	Scope      map[string]interface{}
	PaneSugar  map[string]string // changed pane sugar flags, by flag name
	Text       string            // first note (note kind only)
	TextSet    bool
	By         string // first note's author, default user
}

// Add appends a validated Watch (and, for a pane watch carrying branch and
// repo, a branch_map entry) into state.yaml. External lookups run before the
// lock is taken.
func Add(ctx context.Context, path string, spec AddSpec) error {
	wk, err := ParseWatchKind(string(spec.Kind))
	if err != nil {
		return err
	}
	kd := watchKinds[wk]
	mode, err := probeMode(wk, kd, spec.Probe)
	if err != nil {
		return err
	}

	if err := validateMemo(spec.Scope); err != nil {
		return err
	}
	scope := spec.Scope
	if _, hasMemo := scope[ScopeMemo]; hasMemo {
		scope = mergeScope(nil, scope)
	}
	workspace := spec.Workspace
	if wk == WatchKindPane {
		if workspace == "" {
			workspace = spec.Server
		}
		base := paneScope()
		for k, v := range scope {
			base[k] = v
		}
		scope = base
		if err := applyPaneSugar(spec.PaneSugar, scope); err != nil {
			return err
		}
		pidServer := spec.Server
		if pidServer == "" {
			pidServer = workspace
		}
		recordPanePID(ctx, pidServer, scope)
	} else if len(spec.PaneSugar) > 0 {
		for _, name := range paneSugarFlags {
			if _, set := spec.PaneSugar[name]; set {
				return invalidf("--%s applies only to kind pane", name)
			}
		}
	}
	if scope == nil {
		scope = map[string]interface{}{}
	}

	probe := ProbeSpec{Mode: mode}
	if mode == probeShell {
		probe.Argv, probe.Fields = spec.Argv, spec.Fields
		if wk == WatchKindGitHubPR {
			if len(probe.Argv) == 0 {
				probe.Argv, err = defaultGitHubPRArgv(ctx, scope)
				if err != nil {
					return err
				}
			}
			if len(probe.Fields) == 0 {
				probe.Fields = githubPRProbeFields
			}
		}
	}

	checkEvery, err := normalizeCheckEvery(mode, spec.CheckEvery)
	if err != nil {
		return err
	}
	doneWhen := doneWhenOrDefault(spec.DoneWhen, kd.doneWhen)
	if wk == WatchKindShell && doneWhen == nil {
		return invalidf("kind shell requires --done-when")
	}
	if spec.TextSet && wk != WatchKindNote {
		return invalidf("--text applies only to kind note")
	}
	var then *string
	if spec.Then != nil && *spec.Then != "" {
		then = spec.Then
	}

	now := nowRFC3339()
	w := Watch{
		ID:         spec.ID,
		Workspace:  workspace,
		Kind:       wk,
		Probe:      probe,
		CheckEvery: checkEvery,
		DoneWhen:   doneWhen,
		Then:       then,
		Scope:      scope,
		Last:       map[string]interface{}{},
		AddedAt:    now,
		UpdatedAt:  now,
	}
	if wk == WatchKindNote {
		by := spec.By
		if by == "" {
			by = ByUser
		}
		text, err := validateNote(by, spec.Text)
		if err != nil {
			return invalidf("kind note requires --text: %v", err)
		}
		w.Notes = []Note{{At: now, By: by, Text: text}}
	}
	if err := validateWatch(w); err != nil {
		return err
	}

	return Mutate(path, func(st *State) error {
		if st.HasID(w.ID) {
			return invalidf("tracked item %s already exists", w.ID)
		}
		st.Watches = append(st.Watches, w)
		if wk == WatchKindPane {
			branch, repo := scopeString(scope, "branch"), scopeString(scope, "repo")
			if branch != "" && repo != "" {
				key := scopeString(scope, "change")
				if key == "" {
					key = w.ID
				}
				st.BranchMap[key] = BranchMapEntry{Branch: branch, Repo: repo, Workspace: w.Workspace}
			}
		}
		return nil
	})
}

// probeMode resolves the watch's probe mode: the kind default, or the override
// when the kind allows it.
func probeMode(kind WatchKind, kd kindSpec, given string) (string, error) {
	if given == "" {
		return kd.defaultProbe, nil
	}
	switch given {
	case probePane, probeShell, probeNone:
	default:
		return "", invalidf("unknown --probe %q (valid: pane, shell, none)", given)
	}
	if given != kd.defaultProbe {
		return "", invalidf("kind %s does not allow probe mode %q", kind, given)
	}
	return given, nil
}

// doneWhenOrDefault applies the add-time rule: unset → the kind default,
// explicitly empty → null.
func doneWhenOrDefault(given *string, kindDefault string) *string {
	v := kindDefault
	if given != nil {
		v = *given
	}
	if v == "" {
		return nil
	}
	return &v
}

func validMergeMode(mode string) bool {
	for _, m := range MergeModes {
		if m == mode {
			return true
		}
	}
	return false
}

func validStage(s string) bool {
	for _, st := range stageNames {
		if st == s {
			return true
		}
	}
	return false
}

// applyPaneSugar writes the pane flag sugar into scope.
func applyPaneSugar(sugar map[string]string, scope map[string]interface{}) error {
	for _, name := range paneSugarFlags {
		v, set := sugar[name]
		if !set {
			continue
		}
		key := strings.ReplaceAll(name, "-", "_")
		if v == "" {
			if key == "change" {
				return invalidf("--change requires a non-empty change id")
			}
			scope[key] = nil
			continue
		}
		if (key == "stage" || key == "stop_stage") && !validStage(v) {
			return invalidf("invalid --%s %q (valid: %s)", name, v, strings.Join(stageNames, ", "))
		}
		scope[key] = v
	}
	return nil
}

// recordPanePID maintains the scope.pane_pid fingerprint beside scope.pane.
func recordPanePID(ctx context.Context, server string, scope map[string]interface{}) {
	paneID := scopeString(scope, "pane")
	if paneID == "" {
		scope["pane_pid"] = nil
		return
	}
	ctx, cancel := context.WithTimeout(ctx, panePIDTimeout)
	defer cancel()
	pid, err := panePIDFn(ctx, paneID, server)
	if err != nil {
		scope["pane_pid"] = nil
		return
	}
	scope["pane_pid"] = pid
}

// defaultGitHubPRArgv builds the github-pr kind's default probe argv:
// gh pr view <n> [--repo <owner/repo>] --json state,mergedAt,mergeable.
func defaultGitHubPRArgv(ctx context.Context, scope map[string]interface{}) ([]string, error) {
	pr := scopePRNumber(scope)
	if pr == "" {
		return nil, invalidf("kind github-pr requires scope.pr (or explicit --argv)")
	}
	argv := []string{"gh", "pr", "view", pr}
	fields := strings.Join(githubPRProbeFields, ",")
	if repoDir := scopeString(scope, "repo"); repoDir != "" {
		nwo, err := ghNameWithOwnerFn(ctx, repoDir)
		if err != nil {
			return nil, fmt.Errorf("cannot resolve the GitHub repo for scope.repo %s (%v) — pass --argv explicitly (gh pr view %s --repo <owner/repo> --json %s) or fix gh auth", repoDir, err, pr, fields)
		}
		argv = append(argv, "--repo", nwo)
	}
	return append(argv, "--json", fields), nil
}

// UpdateSpec is the input of Update; only set fields change. DoneWhen and
// Then clear to null when set to the empty string.
type UpdateSpec struct {
	ID         string
	Server     string
	CheckEvery *string
	DoneWhen   *string
	Then       *string
	Scope      map[string]interface{} // merged per key
}

// Update changes a watch's cadence, predicate, then, or scope. A scope.pane
// change resolves the pane_pid fingerprint before acquiring state.yaml.lock
// so no subprocess runs while holding the lock. scope.memo merges per key.
func Update(ctx context.Context, path string, spec UpdateSpec) error {
	if spec.DoneWhen != nil && *spec.DoneWhen != "" {
		if _, err := Parse(*spec.DoneWhen); err != nil {
			return invalidf("invalid --done-when: %v", err)
		}
	}
	var preResolvedPID interface{}
	hasPreResolvedPID := false
	if spec.Scope != nil {
		if err := validateMemo(spec.Scope); err != nil {
			return err
		}
		if _, touched := spec.Scope["pane"]; touched {
			pidServer := spec.Server
			if pidServer == "" {
				loaded, err := Load(path)
				if err != nil {
					return err
				}
				if idx := indexOfWatch(loaded.Watches, spec.ID); idx >= 0 {
					pidServer = loaded.Watches[idx].Workspace
				}
			}
			tmp := map[string]interface{}{"pane": spec.Scope["pane"]}
			recordPanePID(ctx, pidServer, tmp)
			preResolvedPID = tmp["pane_pid"]
			hasPreResolvedPID = true
		}
	}
	return Mutate(path, func(st *State) error {
		if indexOfAttempt(st.Attempts, spec.ID) >= 0 {
			return invalidf("cannot update autopilot attempt %s via track update", spec.ID)
		}
		idx := indexOfWatch(st.Watches, spec.ID)
		if idx < 0 {
			return fmt.Errorf("no tracked item %s", spec.ID)
		}
		w := st.Watches[idx]
		if spec.CheckEvery != nil {
			ce, err := normalizeCheckEvery(w.Probe.Mode, *spec.CheckEvery)
			if err != nil {
				return err
			}
			w.CheckEvery = ce
		}
		if spec.DoneWhen != nil {
			w.DoneWhen = nil
			if *spec.DoneWhen != "" {
				w.DoneWhen = spec.DoneWhen
			}
		}
		if spec.Then != nil {
			w.Then = nil
			if *spec.Then != "" {
				w.Then = spec.Then
			}
		}
		if spec.Scope != nil {
			scope := mergeScope(w.Scope, spec.Scope)
			if hasPreResolvedPID {
				scope["pane_pid"] = preResolvedPID
			}
			w.Scope = scope
		}
		w.UpdatedAt = nowRFC3339()
		st.Watches[idx] = w
		return nil
	})
}

// ObserveSpec is one probe outcome: Fields for a success (a decoded JSON
// object), Failed for a failure. Seen lists handled ids to append.
type ObserveSpec struct {
	ID     string
	Fields map[string]interface{}
	Failed bool
	Seen   []string
	Guard  func(Watch) error
}

// Observe stores a probe outcome on a Watch: last per probe.fields (dotted
// paths, absent → null), unchanged bumped or reset, failures counted (the
// third consecutive one pauses the watch), seen pruned to its cap.
func Observe(path string, spec ObserveSpec) error {
	return Mutate(path, func(st *State) error {
		idx := indexOfWatch(st.Watches, spec.ID)
		if idx < 0 {
			return fmt.Errorf("no tracked item %s", spec.ID)
		}
		w := st.Watches[idx]
		if spec.Guard != nil {
			if err := spec.Guard(w); err != nil {
				return err
			}
		}
		now := nowRFC3339()
		w.CheckedAt = &now
		if spec.Failed {
			w.UpdatedAt = now
			w.Failures++
			if w.Failures >= failurePauseCap {
				w.Paused = true
			}
		} else {
			observeSuccess(&w, spec, now)
		}
		st.Watches[idx] = w
		return nil
	})
}

func observeSuccess(w *Watch, spec ObserveSpec, now string) {
	var newLast map[string]interface{}
	if len(w.Probe.Fields) > 0 {
		newLast = extractProbeFields(spec.Fields, w.Probe.Fields)
	} else {
		newLast = maps.Clone(spec.Fields)
	}
	normalizeJSONNumbers(newLast)
	retained := retainUnknownMergeability(w.Last, newLast)
	unchanged := reflect.DeepEqual(newLast, w.Last)
	if unchanged {
		w.Unchanged++
	} else {
		w.Unchanged = 0
		w.Last = newLast
	}
	w.Failures = 0
	seenCount := len(w.Seen)
	for _, s := range spec.Seen {
		if !containsString(w.Seen, s) {
			w.Seen = append(w.Seen, s)
		}
	}
	if !retained || !unchanged || len(w.Seen) != seenCount {
		w.UpdatedAt = now
	}
	if len(w.Seen) > seenCap {
		w.Seen = w.Seen[len(w.Seen)-seenCap:]
	}
}

func extractProbeFields(obj map[string]interface{}, fields []string) map[string]interface{} {
	out := map[string]interface{}{}
	for _, f := range fields {
		segs := strings.Split(f, ".")
		setPathValue(out, segs, getPathValue(obj, segs))
	}
	return out
}

func getPathValue(obj map[string]interface{}, segs []string) interface{} {
	var cur interface{} = obj
	for _, s := range segs {
		m, ok := cur.(map[string]interface{})
		if !ok {
			return nil
		}
		cur = m[s]
	}
	return cur
}

func setPathValue(out map[string]interface{}, segs []string, v interface{}) {
	cur := out
	for _, s := range segs[:len(segs)-1] {
		next, ok := cur[s].(map[string]interface{})
		if !ok {
			next = map[string]interface{}{}
			cur[s] = next
		}
		cur = next
	}
	cur[segs[len(segs)-1]] = v
}

func normalizeJSONNumbers(v interface{}) {
	switch m := v.(type) {
	case map[string]interface{}:
		for k, val := range m {
			if f, ok := val.(float64); ok && f == float64(int(f)) {
				m[k] = int(f)
			} else {
				normalizeJSONNumbers(val)
			}
		}
	case []interface{}:
		for i, val := range m {
			if f, ok := val.(float64); ok && f == float64(int(f)) {
				m[i] = int(f)
			} else {
				normalizeJSONNumbers(val)
			}
		}
	}
}

func containsString(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// Remove deletes a watch and its notes. branch_map is untouched.
func Remove(path, id string) error {
	return Mutate(path, func(st *State) error {
		if indexOfAttempt(st.Attempts, id) >= 0 {
			return invalidf("%s is an autopilot attempt; use xk operator autopilot rm", id)
		}
		idx := indexOfWatch(st.Watches, id)
		if idx < 0 {
			return fmt.Errorf("no tracked item %s", id)
		}
		st.Watches = append(st.Watches[:idx], st.Watches[idx+1:]...)
		return nil
	})
}

// Pause sets paused on an attempt or watch.
func Pause(path, id string) error {
	return SetPaused(path, id, true)
}

// Resume clears paused on an attempt or watch and zeroes its failure count.
func Resume(path, id string) error {
	return SetPaused(path, id, false)
}

// SetPaused sets or clears paused uniformly on either an Attempt or a Watch.
func SetPaused(path, id string, paused bool) error {
	return Mutate(path, func(st *State) error {
		if idx := indexOfAttempt(st.Attempts, id); idx >= 0 {
			a := &st.Attempts[idx]
			a.Paused = paused
			if !paused {
				a.Failures = 0
				if a.PR != nil {
					a.PR.Failures = 0
				}
			}
			a.UpdatedAt = nowRFC3339()
			return nil
		}
		if idx := indexOfWatch(st.Watches, id); idx >= 0 {
			w := &st.Watches[idx]
			w.Paused = paused
			if !paused {
				w.Failures = 0
			}
			w.UpdatedAt = nowRFC3339()
			return nil
		}
		return fmt.Errorf("no tracked item %s", id)
	})
}

func validateNote(by, text string) (string, error) {
	switch by {
	case ByUser, ByRun, ByChat:
	default:
		return "", invalidf("invalid --by %q (valid: %s)", by, strings.Join(NoteAuthors, ", "))
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return "", invalidf("note text must not be empty")
	}
	if n := utf8.RuneCountInString(text); n > NoteTextCap {
		return "", invalidf("note text is %d characters, over the %d-character cap", n, NoteTextCap)
	}
	return text, nil
}

// AddNote appends a note to either an Attempt or a Watch, pruning oldest past
// NoteCap and touching updated_at.
func AddNote(path, id, by, text string) error {
	trimmed, err := validateNote(by, text)
	if err != nil {
		return err
	}
	return Mutate(path, func(st *State) error {
		now := nowRFC3339()
		if idx := indexOfAttempt(st.Attempts, id); idx >= 0 {
			a := &st.Attempts[idx]
			a.Notes = append(a.Notes, Note{At: now, By: by, Text: trimmed})
			if len(a.Notes) > NoteCap {
				a.Notes = append([]Note(nil), a.Notes[len(a.Notes)-NoteCap:]...)
			}
			a.UpdatedAt = now
			return nil
		}
		if idx := indexOfWatch(st.Watches, id); idx >= 0 {
			w := &st.Watches[idx]
			w.Notes = append(w.Notes, Note{At: now, By: by, Text: trimmed})
			if len(w.Notes) > NoteCap {
				w.Notes = append([]Note(nil), w.Notes[len(w.Notes)-NoteCap:]...)
			}
			w.UpdatedAt = now
			return nil
		}
		return fmt.Errorf("no tracked item %s", id)
	})
}

// List is a pure read: it never locks, writes, or converts. workspace filters
// attempts to Workspace == workspace and watches to Workspace == workspace or
// host-wide (Workspace == ""). kind filters to one WatchKind when non-empty.
func List(path, workspace string, kind WatchKind) (st *State, attempts []Attempt, watches []Watch, err error) {
	if kind != "" {
		if _, err := ParseWatchKind(string(kind)); err != nil {
			return nil, nil, nil, err
		}
	}
	st, err = Load(path)
	if err != nil {
		return nil, nil, nil, err
	}
	attempts = []Attempt{}
	if kind == "" || kind == WatchKindPane {
		for _, a := range st.Attempts {
			if workspace == "" || a.Workspace == workspace {
				attempts = append(attempts, a)
			}
		}
	}
	watches = []Watch{}
	for _, w := range st.Watches {
		if workspace != "" && w.Workspace != "" && w.Workspace != workspace {
			continue
		}
		if kind != "" && w.Kind != kind {
			continue
		}
		watches = append(watches, w)
	}
	return st, attempts, watches, nil
}

// Show is a pure read of one Attempt or Watch by id: it never locks, writes, or
// converts.
func Show(path, id string) (*State, *Attempt, *Watch, error) {
	st, err := Load(path)
	if err != nil {
		return nil, nil, nil, err
	}
	if i := indexOfAttempt(st.Attempts, id); i >= 0 {
		a := st.Attempts[i]
		return st, &a, nil, nil
	}
	if i := indexOfWatch(st.Watches, id); i >= 0 {
		w := st.Watches[i]
		return st, nil, &w, nil
	}
	return nil, nil, nil, fmt.Errorf("no tracked item %s", id)
}

// ListLines renders one line per shown attempt and watch: id · kind · state ·
// checked-age · next.
func ListLines(attempts []Attempt, watches []Watch) []string {
	now := clock().UTC()
	lines := make([]string, 0, len(attempts)+len(watches))
	for _, a := range attempts {
		lines = append(lines, fmt.Sprintf("%s · %s · %s · %s · %s",
			a.ID, "attempt", attemptListState(a), attemptCheckedAge(a, now), attemptListNext(a)))
	}
	for _, w := range watches {
		lines = append(lines, fmt.Sprintf("%s · %s · %s · %s · %s",
			w.ID, w.Kind, watchListState(w), watchCheckedAge(w, now), watchListNext(w)))
	}
	return lines
}

func attemptListState(a Attempt) string {
	switch {
	case a.IsDone():
		if a.PR != nil && a.PR.Terminal == "" && a.PR.Number > 0 {
			if a.Paused {
				return "paused"
			}
			return "watching-pr"
		}
		return "done"
	case a.Paused:
		return "paused"
	case a.Skipped:
		return "skipped"
	case a.Pane == "":
		return "pending"
	default:
		return "live"
	}
}

func attemptCheckedAge(a Attempt, now time.Time) string {
	if a.PR != nil && a.PR.Terminal == "" && a.PR.CheckedAt != nil && *a.PR.CheckedAt != "" {
		if t, err := time.Parse(time.RFC3339, *a.PR.CheckedAt); err == nil {
			return formatAge(now.Sub(t))
		}
	}
	if a.Pane != "" && !a.IsDone() {
		return "live"
	}
	return "—"
}

func attemptListNext(a Attempt) string {
	if a.PR != nil && a.PR.Terminal == "" && a.PR.Then != "" {
		return a.PR.Then
	}
	if a.Pane == "" && !a.IsDone() && !a.Paused && !a.Skipped {
		return "spawn"
	}
	return "—"
}

func watchListState(w Watch) string {
	switch {
	case watchDone(w):
		return "done"
	case w.Paused:
		return "paused"
	case w.Kind == WatchKindPane && scopeString(w.Scope, "pane") == "":
		return "pending"
	case w.Probe.Mode == probePane:
		return "live"
	default:
		return "watching"
	}
}

func watchCheckedAge(w Watch, now time.Time) string {
	if w.Probe.Mode == probePane {
		return "live"
	}
	base := w.CheckedAt
	if w.Kind == WatchKindNote {
		base = &w.UpdatedAt
	}
	if base == nil || *base == "" {
		return "—"
	}
	t, err := time.Parse(time.RFC3339, *base)
	if err != nil {
		return "—"
	}
	return formatAge(now.Sub(t))
}

func watchListNext(w Watch) string {
	if w.Then != nil && *w.Then != "" {
		return *w.Then
	}
	if w.Kind == WatchKindPane && scopeString(w.Scope, "pane") == "" && !watchDone(w) && !w.Paused {
		return "spawn"
	}
	return "—"
}

func formatAge(d time.Duration) string {
	secs := int64(d.Seconds())
	if secs < 0 {
		secs = 0
	}
	switch {
	case secs < 60:
		return fmt.Sprintf("%ds", secs)
	case secs < 3600:
		return fmt.Sprintf("%dm", secs/60)
	case secs < 86400:
		return fmt.Sprintf("%dh", secs/3600)
	default:
		return fmt.Sprintf("%dd", secs/86400)
	}
}
