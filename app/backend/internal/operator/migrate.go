package operator

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"hexokit/internal/fsatomic"
	"hexokit/internal/validate"

	"gopkg.in/yaml.v3"
)

const (
	legacyEngineSuffix = ".autopilot.yaml"
	migratedSuffix     = ".migrated"
	notifyDedupeSuffix = ".notify.json"
)

// MigrationResult summarizes one MigrateLegacy execution.
type MigrationResult struct {
	StatePath        string   `json:"state_path"`
	MigratedFiles    []string `json:"migrated_files"`
	MigratedAttempts int      `json:"migrated_attempts"`
	MigratedWatches  int      `json:"migrated_watches"`
	SkippedAlready   bool     `json:"skipped_already,omitempty"`
	Warnings         []string `json:"warnings,omitempty"`
}

// WorkspaceFromSlug bijectively inverts cron.FabOperatorSlug to recover the
// tmux workspace server name from a legacy `<slug>.yaml` file stem.
func WorkspaceFromSlug(slug string) string {
	if slug == "" || slug == DefaultServer {
		return DefaultServer
	}
	var b strings.Builder
	b.Grow(len(slug) + 1)
	b.WriteByte('/')
	for i := 0; i < len(slug); i++ {
		if slug[i] == '-' {
			if i+1 < len(slug) && slug[i+1] == '-' {
				b.WriteByte('-')
				i++
			} else {
				b.WriteByte('/')
			}
			continue
		}
		b.WriteByte(slug[i])
	}
	base := filepath.Base(b.String())
	if base == "" || base == "/" || base == "." {
		return DefaultServer
	}
	return base
}

type legacyTrackedItem struct {
	ID             string                 `yaml:"id"`
	Kind           string                 `yaml:"kind"`
	Probe          ProbeSpec              `yaml:"probe"`
	CheckEvery     *string                `yaml:"check_every"`
	DoneWhen       *string                `yaml:"done_when"`
	Then           *string                `yaml:"then"`
	DependsOn      []string               `yaml:"depends_on"`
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
}

type legacyLedgerFile struct {
	Tracked     []legacyTrackedItem       `yaml:"tracked"`
	BranchMap   map[string]BranchMapEntry `yaml:"branch_map"`
	LastCheckAt string                    `yaml:"last_check_at"`
}

type legacyEngineItem struct {
	ID              string                            `yaml:"id"`
	Queue           string                            `yaml:"queue,omitempty"`
	Repo            string                            `yaml:"repo,omitempty"`
	Change          string                            `yaml:"change,omitempty"`
	Task            string                            `yaml:"task,omitempty"`
	Plain           bool                              `yaml:"plain,omitempty"`
	Runner          RunnerKind                        `yaml:"runner,omitempty"`
	Deliverable     DeliverableKind                   `yaml:"deliverable,omitempty"`
	NeedsCodeFrom   []string                          `yaml:"needs_code_from,omitempty"`
	StackStrategy   StackStrategy                     `yaml:"stack_strategy,omitempty"`
	AutoMerge       *bool                             `yaml:"auto_merge,omitempty"`
	Base            string                            `yaml:"base,omitempty"`
	Group           string                            `yaml:"group,omitempty"`
	Bare            bool                              `yaml:"bare,omitempty"`
	Branch          string                            `yaml:"branch,omitempty"`
	Worktree        string                            `yaml:"worktree,omitempty"`
	ReuseWorktree   string                            `yaml:"reuse_worktree,omitempty"`
	ReuseBranch     string                            `yaml:"reuse_branch,omitempty"`
	FailedWorktree  string                            `yaml:"failed_worktree,omitempty"`
	BaseSHA         string                            `yaml:"base_sha,omitempty"`
	MergeMode       string                            `yaml:"merge_mode,omitempty"`
	StopStage       string                            `yaml:"stop_stage,omitempty"`
	DependsOn       []string                          `yaml:"depends_on"`
	Paused          bool                              `yaml:"paused,omitempty"`
	Spawning        string                            `yaml:"spawning,omitempty"`
	Respawned       bool                              `yaml:"respawned,omitempty"`
	Skipped         bool                              `yaml:"skipped,omitempty"`
	Pane            string                            `yaml:"pane,omitempty"`
	Session         string                            `yaml:"session,omitempty"`
	Projected       bool                              `yaml:"projected,omitempty"`
	PRTracked       string                            `yaml:"pr_tracked,omitempty"`
	DoneAt          *string                           `yaml:"done_at"`
	Escalated       map[string]interface{}            `yaml:"escalated"`
	UpstreamResults map[string]UpstreamResultSnapshot `yaml:"upstream_results,omitempty"`
	AddedAt         string                            `yaml:"added_at,omitempty"`
	UpdatedAt       string                            `yaml:"updated_at,omitempty"`
	SpawnedBy       string                            `yaml:"spawned_by,omitempty"`
}

type legacyEngineFile struct {
	Version  int                `yaml:"version"`
	Migrated bool               `yaml:"migrated,omitempty"`
	Queue    []legacyEngineItem `yaml:"queue"`
	PlanDone map[string]string  `yaml:"plan_done,omitempty"`
}

type legacySlugFiles struct {
	ledgerPath string
	enginePath string
}

// MigrateLegacy performs a crash-safe, idempotent, one-time migration of
// legacy `<slug>.yaml` and `<slug>.autopilot.yaml` files in statePath's
// directory into state.yaml, guarded by `migrated_legacy: true`. When no
// legacy files exist and state.yaml is absent, it returns immediately without
// creating the operator directory, lock file, or state.yaml.
func MigrateLegacy(statePath string) (MigrationResult, error) {
	_, stateErr := os.Stat(statePath)
	if stateErr != nil && !os.IsNotExist(stateErr) {
		return MigrationResult{}, fmt.Errorf("cannot stat %s: %w", statePath, stateErr)
	}
	_, preSlugs, err := discoverLegacyFiles(filepath.Dir(statePath))
	if err != nil {
		return MigrationResult{}, err
	}
	if len(preSlugs) == 0 && os.IsNotExist(stateErr) {
		return MigrationResult{StatePath: statePath, MigratedFiles: []string{}}, nil
	}

	if err := os.MkdirAll(filepath.Dir(statePath), dirMode); err != nil {
		return MigrationResult{}, fmt.Errorf("cannot create %s: %w", filepath.Dir(statePath), err)
	}
	release, err := acquireLock(statePath + lockSuffix)
	if err != nil {
		return MigrationResult{}, err
	}
	defer release()

	st, err := Load(statePath)
	if err != nil {
		return MigrationResult{}, err
	}
	if st.MigratedLegacy {
		return MigrationResult{StatePath: statePath, SkippedAlready: true, MigratedFiles: []string{}}, nil
	}
	discovered, slugs, err := discoverLegacyFiles(filepath.Dir(statePath))
	if err != nil {
		return MigrationResult{StatePath: statePath, MigratedFiles: []string{}}, err
	}
	if len(slugs) == 0 {
		if _, statErr := os.Stat(statePath); os.IsNotExist(statErr) {
			return MigrationResult{StatePath: statePath, MigratedFiles: []string{}}, nil
		}
	}
	res, filesToRename, err := migrateDiscoveredLocked(statePath, st, discovered, slugs)
	if err != nil {
		return res, err
	}
	st.MigratedLegacy = true
	out, err := st.marshal()
	if err != nil {
		return res, fmt.Errorf("cannot marshal %s: %w", statePath, err)
	}
	if err := fsatomic.WriteFile(statePath, out, fileMode); err != nil {
		return res, fmt.Errorf("cannot write %s: %w", statePath, err)
	}
	res.MigratedFiles = finalizeMigratedFiles(filesToRename)
	return res, nil
}

// migrateLegacyIfPresentLocked is called inside Mutate when targeting
// state.yaml and !st.MigratedLegacy. When legacy files exist, it migrates,
// persists state.yaml atomically, and renames the legacy files before returning
// so the caller's mutation sees the migrated state. When none exist, it does
// no disk write of its own.
func migrateLegacyIfPresentLocked(statePath string, st *State) (MigrationResult, bool, error) {
	discovered, slugs, err := discoverLegacyFiles(filepath.Dir(statePath))
	if err != nil || len(slugs) == 0 {
		return MigrationResult{StatePath: statePath, MigratedFiles: []string{}}, false, err
	}
	res, filesToRename, err := migrateDiscoveredLocked(statePath, st, discovered, slugs)
	if err != nil {
		return res, false, err
	}
	st.MigratedLegacy = true
	out, err := st.marshal()
	if err != nil {
		return res, false, fmt.Errorf("cannot marshal %s: %w", statePath, err)
	}
	if err := fsatomic.WriteFile(statePath, out, fileMode); err != nil {
		return res, false, fmt.Errorf("cannot write %s: %w", statePath, err)
	}
	res.MigratedFiles = finalizeMigratedFiles(filesToRename)
	return res, true, nil
}

func discoverLegacyFiles(dir string) (map[string]legacySlugFiles, []string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("cannot scan %s: %w", dir, err)
	}
	discovered := map[string]legacySlugFiles{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || name == HostStateFileName ||
			strings.HasSuffix(name, lockSuffix) ||
			strings.HasSuffix(name, migratedSuffix) ||
			strings.HasSuffix(name, notifyDedupeSuffix) ||
			!strings.HasSuffix(name, ".yaml") {
			continue
		}
		path := filepath.Join(dir, name)
		if strings.HasSuffix(name, legacyEngineSuffix) {
			slug := strings.TrimSuffix(name, legacyEngineSuffix)
			f := discovered[slug]
			f.enginePath = path
			discovered[slug] = f
			continue
		}
		slug := strings.TrimSuffix(name, ".yaml")
		f := discovered[slug]
		f.ledgerPath = path
		discovered[slug] = f
	}
	slugs := make([]string, 0, len(discovered))
	for slug := range discovered {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	return discovered, slugs, nil
}

func migrateDiscoveredLocked(statePath string, st *State, discovered map[string]legacySlugFiles, slugs []string) (MigrationResult, []string, error) {
	res := MigrationResult{StatePath: statePath, MigratedFiles: []string{}}
	preExisting := map[string]bool{}
	for _, a := range st.Attempts {
		preExisting[a.ID] = true
	}
	for _, w := range st.Watches {
		preExisting[w.ID] = true
	}

	var filesToRename []string
	for _, slug := range slugs {
		files := discovered[slug]
		ws := WorkspaceFromSlug(slug)
		if validate.ValidateServerName(ws) != "" {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: derived workspace %q is invalid, using %q", slug, ws, DefaultServer))
			ws = DefaultServer
		}

		var ledger legacyLedgerFile
		ledgerOK := false
		if files.ledgerPath != "" {
			raw, err := os.ReadFile(files.ledgerPath)
			if err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %v", files.ledgerPath, err))
			} else if err := yaml.Unmarshal(raw, &ledger); err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s: cannot parse YAML: %v", files.ledgerPath, err))
			} else {
				ledgerOK = true
				filesToRename = append(filesToRename, files.ledgerPath)
			}
		}

		var engine legacyEngineFile
		engineOK := false
		if files.enginePath != "" {
			raw, err := os.ReadFile(files.enginePath)
			if err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s: %v", files.enginePath, err))
			} else if err := yaml.Unmarshal(raw, &engine); err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("%s: cannot parse YAML: %v", files.enginePath, err))
			} else {
				engineOK = true
				filesToRename = append(filesToRename, files.enginePath)
			}
		}

		if !ledgerOK && !engineOK {
			continue
		}

		ledgerByID := make(map[string]legacyTrackedItem, len(ledger.Tracked))
		for _, li := range ledger.Tracked {
			if li.ID != "" {
				ledgerByID[li.ID] = li
			}
		}
		consumed := map[string]bool{}

		if engineOK {
			for _, ei := range engine.Queue {
				attempt, ok := convertLegacyAttempt(ei, ws, ledgerByID, consumed, st, preExisting)
				if !ok {
					continue
				}
				st.Attempts = append(st.Attempts, attempt)
				res.MigratedAttempts++
			}
			for group, at := range engine.PlanDone {
				key := ws + ":" + group
				if _, exists := st.PlanDone[key]; !exists {
					st.PlanDone[key] = at
				}
			}
		}

		if ledgerOK {
			for _, li := range ledger.Tracked {
				if li.ID == "" || consumed[li.ID] {
					continue
				}
				wk, err := ParseWatchKind(li.Kind)
				if err != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("%s/%s: skipped unsupported kind %q", slug, li.ID, li.Kind))
					continue
				}
				if preExisting[li.ID] {
					continue
				}
				id := uniqueMigratedID(st, ws, li.ID)
				w := Watch{
					ID:             id,
					Workspace:      ws,
					Kind:           wk,
					Probe:          li.Probe,
					CheckEvery:     li.CheckEvery,
					DoneWhen:       li.DoneWhen,
					Then:           li.Then,
					Scope:          li.Scope,
					Last:           li.Last,
					Seen:           li.Seen,
					Notes:          li.Notes,
					Reported:       li.Reported,
					AnsweredNoteAt: li.AnsweredNoteAt,
					Quiet:          li.Quiet,
					CheckedAt:      li.CheckedAt,
					Unchanged:      li.Unchanged,
					Failures:       li.Failures,
					Paused:         li.Paused,
					DoneAt:         li.DoneAt,
					AddedAt:        li.AddedAt,
					UpdatedAt:      li.UpdatedAt,
				}
				normalizeWatch(&w)
				if err := validateWatch(w); err != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("%s/%s: skipped invalid watch: %v", slug, li.ID, err))
					continue
				}
				st.Watches = append(st.Watches, w)
				res.MigratedWatches++
			}
			for k, bm := range ledger.BranchMap {
				if _, exists := st.BranchMap[k]; !exists {
					bm.Workspace = ws
					st.BranchMap[k] = bm
				}
			}
			if ledger.LastCheckAt != "" {
				if _, exists := st.WorkspaceLastCheckAt[ws]; !exists {
					st.WorkspaceLastCheckAt[ws] = ledger.LastCheckAt
				}
				st.LastCheckAt = maxRFC3339(st.LastCheckAt, ledger.LastCheckAt)
			}
		}
	}
	return res, filesToRename, nil
}

func convertLegacyAttempt(
	ei legacyEngineItem,
	ws string,
	ledgerByID map[string]legacyTrackedItem,
	consumed map[string]bool,
	st *State,
	preExisting map[string]bool,
) (Attempt, bool) {
	if ei.ID == "" {
		return Attempt{}, false
	}
	targetID := ei.ID
	issueKey := ""
	if pws, pkey, ok := ParseAttemptID(ei.ID); ok {
		issueKey = pkey
		if pws == ws {
			targetID = ei.ID
		}
	} else if strings.HasPrefix(ei.ID, "plan-") {
		issueKey = strings.ToUpper(strings.TrimPrefix(ei.ID, "plan-"))
		targetID = AttemptID(ws, issueKey)
	}

	if preExisting[targetID] || preExisting[ei.ID] {
		consumed[ei.ID] = true
		if ei.PRTracked != "" && ei.PRTracked != "merged" && ei.PRTracked != "closed" {
			consumed[ei.PRTracked] = true
		}
		return Attempt{}, false
	}
	targetID = uniqueMigratedID(st, ws, targetID)

	a := Attempt{
		ID:              targetID,
		Workspace:       ws,
		IssueKey:        issueKey,
		Group:           ei.Group,
		Queue:           ei.Queue,
		Repo:            ei.Repo,
		Change:          ei.Change,
		Task:            ei.Task,
		Plain:           ei.Plain,
		Bare:            ei.Bare,
		Runner:          ei.Runner,
		Deliverable:     ei.Deliverable,
		NeedsCodeFrom:   append([]string(nil), ei.NeedsCodeFrom...),
		StackStrategy:   ei.StackStrategy,
		AutoMerge:       ei.AutoMerge,
		MergeMode:       ei.MergeMode,
		Base:            ei.Base,
		StopStage:       ei.StopStage,
		SpawnedBy:       ei.SpawnedBy,
		Spawning:        ei.Spawning,
		Respawned:       ei.Respawned,
		Skipped:         ei.Skipped,
		FailedWorktree:  ei.FailedWorktree,
		ReuseWorktree:   ei.ReuseWorktree,
		ReuseBranch:     ei.ReuseBranch,
		Worktree:        ei.Worktree,
		Branch:          ei.Branch,
		BaseSHA:         ei.BaseSHA,
		Pane:            ei.Pane,
		Session:         ei.Session,
		DoneAt:          ei.DoneAt,
		Paused:          ei.Paused,
		Escalated:       ei.Escalated,
		UpstreamResults: CloneUpstreamResults(ei.UpstreamResults),
		AddedAt:         ei.AddedAt,
		UpdatedAt:       ei.UpdatedAt,
	}

	if proj, ok := ledgerByID[ei.ID]; ok {
		consumed[ei.ID] = true
		a.Notes = append([]Note(nil), proj.Notes...)
		a.Reported = append([]string(nil), proj.Reported...)
		a.Quiet = proj.Quiet
		a.AnsweredNoteAt = proj.AnsweredNoteAt
		a.Stage = scopeString(proj.Scope, "stage")
		a.Agent = scopeString(proj.Scope, "agent")
		if pid, ok := scopeInt(proj.Scope, "pane_pid"); ok {
			a.PanePID = pid
		}
		if a.Change == "" {
			a.Change = scopeString(proj.Scope, "change")
		}
		if a.Branch == "" {
			a.Branch = scopeString(proj.Scope, "branch")
		}
		a.Paused = a.Paused || proj.Paused
		if a.DoneAt == nil {
			a.DoneAt = proj.DoneAt
		}
		a.CheckedAt = proj.CheckedAt
		a.Unchanged = proj.Unchanged
		a.Failures = proj.Failures
		if a.AddedAt == "" {
			a.AddedAt = proj.AddedAt
		}
		if a.UpdatedAt == "" {
			a.UpdatedAt = proj.UpdatedAt
		}
	}

	switch ei.PRTracked {
	case "":
	case "merged", "closed":
		a.PR = &AttemptPR{Terminal: ei.PRTracked}
	default:
		if prItem, ok := ledgerByID[ei.PRTracked]; ok {
			consumed[ei.PRTracked] = true
			a.PR = foldPRItem(prItem)
		}
	}

	normalizeAttempt(&a)
	return a, true
}

func foldPRItem(pr legacyTrackedItem) *AttemptPR {
	num, _ := strconv.Atoi(scopePRNumber(pr.Scope))
	out := &AttemptPR{
		Number:    num,
		RepoNWO:   repoFlagFromArgv(pr.Probe.Argv),
		Last:      pr.Last,
		CheckedAt: pr.CheckedAt,
		Unchanged: pr.Unchanged,
		Failures:  pr.Failures,
	}
	if pr.CheckEvery != nil {
		out.CheckEvery = *pr.CheckEvery
	}
	if pr.DoneWhen != nil {
		out.DoneWhen = *pr.DoneWhen
	}
	if pr.Then != nil {
		out.Then = *pr.Then
	}
	if (pr.DoneAt != nil && *pr.DoneAt != "") || (out.DoneWhen != "" && evalDoneWhen(out.DoneWhen, out.Last)) {
		if s, _ := out.Last[PRFieldState].(string); strings.EqualFold(s, "CLOSED") {
			out.Terminal = "closed"
		} else {
			out.Terminal = "merged"
		}
	}
	if out.Last == nil {
		out.Last = map[string]interface{}{}
	}
	return out
}

func evalDoneWhen(src string, last map[string]interface{}) bool {
	p, err := Parse(src)
	if err != nil {
		return false
	}
	return p.Eval(last)
}

func repoFlagFromArgv(argv []string) string {
	for i, arg := range argv {
		if arg == "--repo" && i+1 < len(argv) {
			return argv[i+1]
		}
		if v, ok := strings.CutPrefix(arg, "--repo="); ok {
			return v
		}
	}
	return ""
}

func uniqueMigratedID(st *State, ws, candidate string) string {
	if !st.HasID(candidate) {
		return candidate
	}
	base := ws + ":" + candidate
	id := base
	for n := 2; st.HasID(id); n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	return id
}

func maxRFC3339(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	ta, errA := time.Parse(time.RFC3339, a)
	tb, errB := time.Parse(time.RFC3339, b)
	if errA != nil {
		return b
	}
	if errB != nil || !tb.After(ta) {
		return a
	}
	return b
}

func finalizeMigratedFiles(paths []string) []string {
	renamed := make([]string, 0, len(paths))
	for _, p := range paths {
		if err := os.Rename(p, p+migratedSuffix); err == nil {
			renamed = append(renamed, p+migratedSuffix)
		}
		if strings.HasSuffix(p, legacyEngineSuffix) {
			_ = os.Remove(strings.TrimSuffix(p, legacyEngineSuffix) + legacyEngineSuffix[:len(".autopilot")] + lockSuffix)
		} else {
			_ = os.Remove(p + lockSuffix)
		}
	}
	return renamed
}
