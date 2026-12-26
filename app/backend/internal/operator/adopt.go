package operator

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode/utf8"

	"hexokit/internal/validate"

	"gopkg.in/yaml.v3"
)

// Adopt imports fab's operator state file into HexoKit's host state.yaml as
// Watch entries for the target workspace. The source is opened read-only and
// never written, locked, renamed, or converted on disk.

// ErrNoSource is returned (wrapped with the path) when the fab state file does
// not exist; the caller reports it and exits cleanly.
var ErrNoSource = errors.New("no fab operator state")

// LegacyRunningRefusal is the refusal for a legacy file carrying a running
// autopilot queue: its current entry has in-flight side effects the
// conversion cannot reproduce.
const LegacyRunningRefusal = "operator state file has a running autopilot queue — finish or stop it before adopting"

const (
	kindLegacyFabChange = "fab-change"
	keyLegacyTracked    = "tracked"
)

// AdoptInvalid names one source item that was skipped and why.
type AdoptInvalid struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// AdoptResult is the outcome of an Adopt run. Warnings are chatter for the
// caller (trimmed legacy prose) and not part of the JSON document.
type AdoptResult struct {
	Source   string         `json:"source"`
	Target   string         `json:"target"`
	Adopted  []string       `json:"adopted"`
	Skipped  []string       `json:"skipped"`
	Invalid  []AdoptInvalid `json:"invalid"`
	DryRun   bool           `json:"dry_run"`
	Warnings []string       `json:"-"`
}

type fabItem struct {
	ID             string                 `yaml:"id"`
	Kind           string                 `yaml:"kind"`
	Probe          ProbeSpec              `yaml:"probe"`
	CheckEvery     *string                `yaml:"check_every"`
	DoneWhen       *string                `yaml:"done_when"`
	Then           *string                `yaml:"then"`
	Scope          map[string]interface{} `yaml:"scope"`
	Last           map[string]interface{} `yaml:"last"`
	Seen           []string               `yaml:"seen,omitempty"`
	Notes          []Note                 `yaml:"notes,omitempty"`
	Reported       []string               `yaml:"reported,omitempty"`
	AnsweredNoteAt string                 `yaml:"answered_note_at,omitempty"`
	Quiet          *QuietStreak           `yaml:"quiet,omitempty"`
	CheckedAt      *string                `yaml:"checked_at"`
	Unchanged      int                    `yaml:"unchanged"`
	Failures       int                    `yaml:"failures"`
	Paused         bool                   `yaml:"paused"`
	DoneAt         *string                `yaml:"done_at"`
	AddedAt        string                 `yaml:"added_at"`
	UpdatedAt      string                 `yaml:"updated_at"`
	Text           string                 `yaml:"text,omitempty"`
}

// Adopt merges the supported items (pane, github-pr, shell, note) and
// branch_map of the fab state file at source into target state.yaml for
// workspace, matching items by id across both attempts and watches and leaving
// ids already present untouched. Retired kinds (linear, slack, task) and
// depends_on edges are dropped per decision D2. dryRun writes nothing.
func Adopt(source, target, workspace string, dryRun bool) (AdoptResult, error) {
	if workspace != "" {
		if msg := validate.ValidateServerName(workspace); msg != "" {
			return AdoptResult{}, invalidf("invalid workspace %q: %s", workspace, msg)
		}
	}
	res := AdoptResult{
		Source: source, Target: target, DryRun: dryRun,
		Adopted: []string{}, Skipped: []string{}, Invalid: []AdoptInvalid{},
	}
	raw, err := os.ReadFile(source)
	if err != nil {
		if os.IsNotExist(err) {
			return res, fmt.Errorf("%w at %s", ErrNoSource, source)
		}
		return res, fmt.Errorf("cannot read %s: %w", source, err)
	}
	data := map[string]interface{}{}
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &data); err != nil {
			return res, fmt.Errorf("cannot parse %s: %w", source, err)
		}
	}

	src, bm, err := sourceItems(source, data, &res)
	if err != nil {
		return res, err
	}
	candidates := make([]Watch, 0, len(src))
	seenIDs := map[string]bool{}
	for _, fi := range src {
		w, reason := convertAdoptItem(fi, workspace, &res)
		if reason == "" && seenIDs[w.ID] {
			reason = "duplicate id in source"
		}
		if reason != "" {
			res.Invalid = append(res.Invalid, AdoptInvalid{ID: fi.ID, Reason: reason})
			continue
		}
		seenIDs[w.ID] = true
		candidates = append(candidates, w)
	}

	merge := func(st *State) error {
		res.Adopted, res.Skipped = []string{}, []string{}
		changed := false
		for _, w := range candidates {
			if st.HasID(w.ID) {
				res.Skipped = append(res.Skipped, w.ID)
				continue
			}
			st.Watches = append(st.Watches, w)
			res.Adopted = append(res.Adopted, w.ID)
			changed = true
		}
		for _, key := range sortedKeys(bm) {
			if _, present := st.BranchMap[key]; !present {
				entry := bm[key]
				if entry.Workspace == "" {
					entry.Workspace = workspace
				}
				st.BranchMap[key] = entry
				changed = true
			}
		}
		if !changed {
			return errNoWrite
		}
		return nil
	}

	if dryRun {
		st, err := Load(target)
		if err != nil {
			return res, err
		}
		_ = merge(st)
		return res, nil
	}
	if err := Mutate(target, merge); err != nil {
		return res, err
	}
	return res, nil
}

func sourceItems(source string, data map[string]interface{}, res *AdoptResult) ([]fabItem, map[string]BranchMapEntry, error) {
	bm := map[string]BranchMapEntry{}
	if err := decodeSection(data, keyBranchMap, &bm); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", source, err)
	}
	var items []fabItem
	if legacyShape(data) {
		var err error
		if items, err = convertLegacy(data, bm); err != nil {
			return nil, nil, err
		}
	} else if list, ok := data[keyLegacyTracked].([]interface{}); ok {
		for i, elem := range list {
			var fi fabItem
			b, err := yaml.Marshal(elem)
			if err == nil {
				err = yaml.Unmarshal(b, &fi)
			}
			if err != nil {
				id := fmt.Sprintf("#%d", i)
				if m, ok := elem.(map[string]interface{}); ok {
					if s, _ := m["id"].(string); s != "" {
						id = s
					}
				}
				res.Invalid = append(res.Invalid, AdoptInvalid{ID: id, Reason: "unreadable item: " + err.Error()})
				continue
			}
			items = append(items, fi)
		}
	}
	for i := range items {
		convertFabChange(&items[i])
	}
	return items, bm, nil
}

func convertFabChange(fi *fabItem) {
	if fi.Kind != kindLegacyFabChange {
		return
	}
	fi.Kind = string(WatchKindPane)
	if fi.Scope == nil {
		fi.Scope = map[string]interface{}{}
	}
	fi.Scope["change"] = fi.ID
	fi.Scope["pane_pid"] = nil
}

func convertAdoptItem(fi fabItem, workspace string, res *AdoptResult) (Watch, string) {
	if fi.ID == "" {
		return Watch{}, "missing id"
	}
	wk, err := ParseWatchKind(fi.Kind)
	if err != nil {
		return Watch{}, err.Error()
	}
	ws := workspace
	if ws == "" && wk == WatchKindPane {
		ws = DefaultServer
	}
	w := Watch{
		ID:             fi.ID,
		Workspace:      ws,
		Kind:           wk,
		Probe:          fi.Probe,
		CheckEvery:     fi.CheckEvery,
		DoneWhen:       fi.DoneWhen,
		Then:           fi.Then,
		Scope:          fi.Scope,
		Last:           fi.Last,
		Seen:           fi.Seen,
		Notes:          fi.Notes,
		Reported:       fi.Reported,
		AnsweredNoteAt: fi.AnsweredNoteAt,
		Quiet:          fi.Quiet,
		CheckedAt:      fi.CheckedAt,
		Unchanged:      fi.Unchanged,
		Failures:       fi.Failures,
		Paused:         fi.Paused,
		DoneAt:         fi.DoneAt,
		AddedAt:        fi.AddedAt,
		UpdatedAt:      fi.UpdatedAt,
	}
	normalizeWatch(&w)
	if w.Kind == WatchKindNote && strings.TrimSpace(fi.Text) != "" {
		at := w.UpdatedAt
		if at == "" {
			at = w.AddedAt
		}
		if at == "" {
			at = nowRFC3339()
		}
		w.Notes = append([]Note{{At: at, By: ByUser, Text: fi.Text}}, w.Notes...)
	}
	w.Notes = capNotes(w.ID, w.Notes, res)
	if w.Kind == WatchKindNote && len(w.Notes) == 0 {
		return w, "note item has no text"
	}
	if err := validateWatch(w); err != nil {
		return w, err.Error()
	}
	return w, ""
}

func capNotes(id string, notes []Note, res *AdoptResult) []Note {
	out := make([]Note, 0, len(notes))
	for _, n := range notes {
		n.Text = strings.TrimSpace(n.Text)
		if n.Text == "" {
			continue
		}
		if utf8.RuneCountInString(n.Text) > NoteTextCap {
			n.Text = string([]rune(n.Text)[:NoteTextCap])
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: note text trimmed to %d characters", id, NoteTextCap))
		}
		switch n.By {
		case ByUser, ByRun, ByChat:
		default:
			n.By = ByUser
		}
		out = append(out, n)
	}
	if len(out) > NoteCap {
		res.Warnings = append(res.Warnings, fmt.Sprintf("%s: kept the newest %d of %d notes", id, NoteCap, len(out)))
		out = out[len(out)-NoteCap:]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// --- legacy shapes (conversion only) ---

type monitoredEntry struct {
	Pane           string  `yaml:"pane"`
	Repo           string  `yaml:"repo"`
	Session        string  `yaml:"session"`
	Stage          string  `yaml:"stage,omitempty"`
	Agent          string  `yaml:"agent,omitempty"`
	StopStage      *string `yaml:"stop_stage"`
	SpawnedBy      *string `yaml:"spawned_by"`
	Branch         string  `yaml:"branch"`
	EnrolledAt     string  `yaml:"enrolled_at"`
	LastTransition string  `yaml:"last_transition"`
}

type autopilotState struct {
	Queue     []string `yaml:"queue"`
	Current   *string  `yaml:"current"`
	Completed []string `yaml:"completed"`
	State     *string  `yaml:"state"`
	Mode      string   `yaml:"mode"`
}

type legacyNote struct {
	ID        string   `yaml:"id"`
	Text      string   `yaml:"text"`
	Refs      []string `yaml:"refs,omitempty"`
	CreatedAt string   `yaml:"created_at"`
	UpdatedAt string   `yaml:"updated_at"`
	Resolved  bool     `yaml:"resolved"`
}

var legacyKeys = []string{"monitored", "watches", "autopilot", "notes"}

func legacyShape(data map[string]interface{}) bool {
	if t, ok := data[keyLegacyTracked]; ok && t != nil {
		return false
	}
	for _, k := range legacyKeys {
		if v, ok := data[k]; ok && v != nil {
			return true
		}
	}
	return false
}

func convertLegacy(data map[string]interface{}, bm map[string]BranchMapEntry) ([]fabItem, error) {
	ap := autopilotState{}
	if err := decodeSection(data, "autopilot", &ap); err != nil {
		return nil, err
	}
	if ap.State != nil && *ap.State == "running" {
		return nil, errors.New(LegacyRunningRefusal)
	}

	now := nowRFC3339()
	items := []fabItem{}

	monitored := map[string]monitoredEntry{}
	if err := decodeSection(data, "monitored", &monitored); err != nil {
		return nil, err
	}
	for _, id := range sortedKeys(monitored) {
		items = append(items, convertMonitored(id, monitored[id]))
	}

	items = convertAutopilotQueue(items, ap, bm, now)

	notes := []legacyNote{}
	if err := decodeSection(data, "notes", &notes); err != nil {
		return nil, err
	}
	for _, n := range notes {
		if n.Resolved {
			continue
		}
		scope := map[string]interface{}{}
		if len(n.Refs) > 0 {
			scope["refs"] = n.Refs
		}
		items = append(items, fabItem{
			ID:        n.ID,
			Kind:      string(WatchKindNote),
			Probe:     ProbeSpec{Mode: probeNone},
			Scope:     scope,
			Last:      map[string]interface{}{},
			AddedAt:   n.CreatedAt,
			UpdatedAt: n.UpdatedAt,
			Text:      n.Text,
		})
	}
	return items, nil
}

func setScopeString(scope map[string]interface{}, key, s string) {
	if s != "" {
		scope[key] = s
	}
}

func convertMonitored(id string, e monitoredEntry) fabItem {
	scope := paneScope()
	scope["change"] = id
	setScopeString(scope, "pane", e.Pane)
	setScopeString(scope, "repo", e.Repo)
	setScopeString(scope, "session", e.Session)
	setScopeString(scope, "branch", e.Branch)
	setScopeString(scope, "stage", e.Stage)
	setScopeString(scope, "agent", e.Agent)
	if e.StopStage != nil {
		scope["stop_stage"] = *e.StopStage
	}
	if e.SpawnedBy != nil {
		scope["spawned_by"] = *e.SpawnedBy
	}
	var checkedAt *string
	if e.LastTransition != "" {
		checkedAt = &e.LastTransition
	}
	return fabItem{
		ID:        id,
		Kind:      string(WatchKindPane),
		Probe:     ProbeSpec{Mode: probePane},
		Scope:     scope,
		Last:      map[string]interface{}{},
		CheckedAt: checkedAt,
		AddedAt:   e.EnrolledAt,
		UpdatedAt: e.LastTransition,
	}
}

func convertAutopilotQueue(items []fabItem, ap autopilotState, bm map[string]BranchMapEntry, now string) []fabItem {
	if len(ap.Queue) == 0 {
		return items
	}
	completed := map[string]bool{}
	for _, id := range ap.Completed {
		completed[id] = true
	}
	for _, id := range ap.Queue {
		if completed[id] {
			continue
		}
		idx := -1
		for i := range items {
			if items[i].ID == id {
				idx = i
				break
			}
		}
		if idx >= 0 {
			continue
		}
		scope := paneScope()
		scope["change"] = id
		setScopeString(scope, "repo", bm[id].Repo)
		setScopeString(scope, "branch", bm[id].Branch)
		items = append(items, fabItem{
			ID:        id,
			Kind:      string(WatchKindPane),
			Probe:     ProbeSpec{Mode: probePane},
			Scope:     scope,
			Last:      map[string]interface{}{},
			AddedAt:   now,
			UpdatedAt: now,
		})
	}
	return items
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
