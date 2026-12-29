package operator

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"hexokit/internal/fabstatus"
	"hexokit/internal/proctree"
	"hexokit/internal/tmux"
)

// terminusStage is the pipeline stage at which an item with no stop_stage
// completes.
const terminusStage = "ship"

const (
	stageReview  = "review"
	stageApply   = "apply"
	stageIntake  = "intake"
	displayReady = "ready"
)

type paneRow struct {
	PaneID       string
	WindowID     string
	Cwd          string
	Command      string
	PanePID      int
	AgentPID     int
	AgentState   tmux.AgentState
	AgentEpoch   int64
	Change       string
	Stage        string
	DisplayState string
	PRURL        string
}

// defaultPaneSnapshot lists every pane of the server through internal/tmux.
// A dead server is an error, not an empty snapshot: reading it as "every pane
// is gone" would report a pane_death for every item.
func defaultPaneSnapshot(ctx context.Context, server string) (map[string]paneRow, error) {
	sessions, err := tmux.ListSessions(ctx, server)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	if len(sessions) == 0 {
		if err := tmux.ServerAlive(ctx, server); err != nil {
			return nil, fmt.Errorf("list sessions: %w", err)
		}
	}
	memo := fabstatus.NewMemo()
	rows := map[string]paneRow{}
	for _, s := range sessions {
		windows, err := tmux.ListWindowsStrict(ctx, s.Name, server)
		if err != nil {
			return nil, fmt.Errorf("list windows (%s): %w", s.Name, err)
		}
		for _, w := range windows {
			for _, p := range w.Panes {
				fab := memo.Derive(p.Cwd)
				rows[p.PaneID] = paneRow{
					PaneID: p.PaneID, WindowID: w.WindowID, Cwd: p.Cwd, Command: p.Command,
					PanePID: p.PanePID, AgentPID: p.AgentPID,
					AgentState: p.AgentState, AgentEpoch: p.AgentStateEpoch,
					Change: fab.Change, Stage: fab.Stage, DisplayState: fab.DisplayState, PRURL: fab.PRURL,
				}
			}
		}
	}
	return rows, nil
}

func defaultAgentAlive(ctx context.Context, panePID, agentPID int) bool {
	return agentAliveVia(ctx, proctree.Discover, panePID, agentPID)
}

func agentAliveVia(ctx context.Context, discover proctree.DiscoverFunc, panePID, agentPID int) bool {
	_, has, err := proctree.PaneHasAgentVia(ctx, discover, panePID, agentPID)
	return err != nil || has
}

func defaultGitBranch(ctx context.Context, cwd string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", cwd, "branch", "--show-current").Output()
	return strings.TrimSpace(string(out)), err
}

func livePaneAttempt(a Attempt) bool {
	if a.IsDone() || a.Pane == "" {
		return false
	}
	if a.PR != nil && a.Stage == terminusStage {
		return false
	}
	return true
}

func livePaneWatch(w Watch) bool {
	return w.Kind == WatchKindPane && scopeString(w.Scope, "pane") != "" && !hasWatchDoneAt(w)
}

func hasWatchDoneAt(w Watch) bool {
	return w.DoneAt != nil && *w.DoneAt != ""
}

func snapshotTargetsForServer(st *State, server string) (attemptTargets, watchTargets map[string]string) {
	attemptTargets = map[string]string{}
	for _, a := range st.Attempts {
		if a.Workspace == server && a.Pane != "" {
			attemptTargets[a.ID] = a.Pane
		}
	}
	watchTargets = map[string]string{}
	for _, w := range st.Watches {
		if w.Workspace == server && w.Kind == WatchKindPane {
			if id := scopeString(w.Scope, "pane"); id != "" {
				watchTargets[w.ID] = id
			}
		}
	}
	return attemptTargets, watchTargets
}

func anyPaneItemsForServer(st *State, server string) bool {
	for _, a := range st.Attempts {
		if a.Workspace == server && a.Pane != "" {
			return true
		}
	}
	for _, w := range st.Watches {
		if w.Workspace == server && w.Kind == WatchKindPane && scopeString(w.Scope, "pane") != "" {
			return true
		}
	}
	return false
}

func resolveExitedForServer(ctx context.Context, st *State, server string, panes map[string]paneRow) map[string]bool {
	exited := map[string]bool{}
	checkPane := func(id string) {
		row, ok := panes[id]
		if !ok || exited[id] || !tmux.IsShellCommand(row.Command) {
			return
		}
		if (row.AgentState == tmux.AgentStateUnknown || row.AgentPID == 0) && row.PanePID > 0 && !agentAliveFn(ctx, row.PanePID, row.AgentPID) {
			exited[id] = true
		}
	}
	for _, a := range st.Attempts {
		if a.Workspace == server && livePaneAttempt(a) {
			checkPane(a.Pane)
		}
	}
	for _, w := range st.Watches {
		if w.Workspace == server && livePaneWatch(w) {
			checkPane(scopeString(w.Scope, "pane"))
		}
	}
	return exited
}

func resolveBranchesForServer(ctx context.Context, st *State, server string, panes map[string]paneRow) map[string]string {
	branches := map[string]string{}
	check := func(paneID, repo string) {
		if repo == "" {
			return
		}
		row, ok := panes[paneID]
		if !ok || row.Change == "" || row.Cwd == "" {
			return
		}
		if _, done := branches[row.Cwd]; done {
			return
		}
		if b, err := gitBranchFn(ctx, row.Cwd); err == nil && b != "" {
			branches[row.Cwd] = b
		}
	}
	for _, a := range st.Attempts {
		if a.Workspace == server && livePaneAttempt(a) {
			check(a.Pane, a.Repo)
		}
	}
	for _, w := range st.Watches {
		if w.Workspace == server && livePaneWatch(w) {
			check(scopeString(w.Scope, "pane"), scopeString(w.Scope, "repo"))
		}
	}
	return branches
}

type paneVerdict struct {
	events     []CheckDelta
	conds      []condDelta
	unobserved bool
}

func diffAttemptPane(a *Attempt, st *State, obs serverObservation, now time.Time) paneVerdict {
	if !livePaneAttempt(*a) {
		return paneVerdict{}
	}
	if obs.panes == nil || obs.attemptPaneFor[a.ID] != a.Pane {
		return paneVerdict{unobserved: true}
	}
	row, present := obs.panes[a.Pane]
	switch {
	case !present:
		return paneVerdict{conds: []condDelta{{condPaneDeath, CheckDelta{Kind: DeltaPaneDeath, ID: a.ID, Pane: a.Pane}}}}
	case a.PanePID != 0 && row.PanePID > 0 && row.PanePID != a.PanePID:
		return paneVerdict{conds: []condDelta{{condPaneMismatch, CheckDelta{
			Kind: DeltaPaneMismatch, ID: a.ID, Pane: a.Pane, Found: nullable(row.Change),
		}}}}
	case obs.exited[a.Pane]:
		return paneVerdict{conds: []condDelta{{condAgentExited, CheckDelta{
			Kind: DeltaAgentExited, ID: a.ID, Pane: a.Pane, Command: nullable(row.Command),
		}}}}
	}

	var v paneVerdict
	nowStr := now.Format(time.RFC3339)
	if row.Change != "" && row.Change != a.Change {
		var from interface{}
		if a.Change != "" {
			from = a.Change
		}
		a.Change = row.Change
		a.UpdatedAt = nowStr
		v.events = append(v.events, CheckDelta{
			Kind: DeltaChanged, ID: a.ID,
			Fields: map[string]FieldChange{"change": {From: from, To: row.Change}},
		})
	}
	if row.Change != "" && a.Repo != "" {
		branch := obs.branches[row.Cwd]
		updateBranchMap(st, row.Change, branch, a.Repo, a.Workspace, row.PRURL)
		if branch != "" && branch != a.Branch {
			a.Branch = branch
			a.UpdatedAt = nowStr
		}
	}
	if row.Stage != "" {
		if a.Change != "" && !a.IsDone() && !a.DeferDoneUntilPRTerminal() && builtInCompleted(a.StopStage, row.Stage, row.DisplayState) {
			a.DoneAt = &nowStr
			a.UpdatedAt = nowStr
		}
		if d, ok := trackStageField(a.ID, a.Pane, &a.Stage, row.Stage, nowStr, &a.UpdatedAt); ok {
			v.events = append(v.events, d)
		}
	}
	prevAgent := a.Agent
	a.Agent = ""
	if row.AgentState != tmux.AgentStateUnknown {
		a.Agent = row.AgentState.String()
	}
	v.conds = append(v.conds, trackAgentConds(a.ID, prevAgent, row, obs.panes, now, obs.ignoreIdleFloor)...)
	return v
}

func diffWatchPane(w *Watch, st *State, obs serverObservation, now time.Time) paneVerdict {
	if !livePaneWatch(*w) {
		return paneVerdict{}
	}
	paneID := scopeString(w.Scope, "pane")
	if obs.panes == nil || obs.watchPaneFor[w.ID] != paneID {
		return paneVerdict{unobserved: true}
	}
	row, present := obs.panes[paneID]
	switch {
	case !present:
		return paneVerdict{conds: []condDelta{{condPaneDeath, CheckDelta{Kind: DeltaPaneDeath, ID: w.ID, Pane: paneID}}}}
	case paneWatchMismatch(*w, row):
		return paneVerdict{conds: []condDelta{{condPaneMismatch, CheckDelta{
			Kind: DeltaPaneMismatch, ID: w.ID, Pane: paneID, Found: nullable(row.Change),
		}}}}
	case obs.exited[paneID]:
		return paneVerdict{conds: []condDelta{{condAgentExited, CheckDelta{
			Kind: DeltaAgentExited, ID: w.ID, Pane: paneID, Command: nullable(row.Command),
		}}}}
	}
	return joinWatchPane(w, row, st, obs, now)
}

func paneWatchMismatch(w Watch, row paneRow) bool {
	rec, ok := scopeInt(w.Scope, "pane_pid")
	return ok && rec != 0 && row.PanePID > 0 && row.PanePID != rec
}

func joinWatchPane(w *Watch, row paneRow, st *State, obs serverObservation, now time.Time) paneVerdict {
	var v paneVerdict
	nowStr := now.Format(time.RFC3339)
	baseline := scopeString(w.Scope, "change")
	if row.Change != "" && row.Change != baseline {
		var from interface{}
		if baseline != "" {
			from = baseline
		}
		w.Scope["change"] = row.Change
		w.UpdatedAt = nowStr
		v.events = append(v.events, CheckDelta{
			Kind: DeltaChanged, ID: w.ID,
			Fields: map[string]FieldChange{"change": {From: from, To: row.Change}},
		})
	}
	if repo := scopeString(w.Scope, "repo"); row.Change != "" && repo != "" {
		branch := obs.branches[row.Cwd]
		updateBranchMap(st, row.Change, branch, repo, w.Workspace, row.PRURL)
		if branch != "" && branch != scopeString(w.Scope, "branch") {
			w.Scope["branch"] = branch
			w.UpdatedAt = nowStr
		}
	}
	if row.Stage != "" {
		if scopeString(w.Scope, "change") != "" && !hasWatchDoneAt(*w) && builtInCompleted(scopeString(w.Scope, "stop_stage"), row.Stage, row.DisplayState) {
			w.DoneAt = &nowStr
			w.UpdatedAt = nowStr
		}
		stage := scopeString(w.Scope, "stage")
		if d, ok := trackStageField(w.ID, scopeString(w.Scope, "pane"), &stage, row.Stage, nowStr, &w.UpdatedAt); ok {
			w.Scope["stage"] = stage
			v.events = append(v.events, d)
		} else {
			w.Scope["stage"] = stage
		}
	}
	prev := scopeString(w.Scope, "agent")
	w.Scope["agent"] = nil
	if row.AgentState != tmux.AgentStateUnknown {
		w.Scope["agent"] = row.AgentState.String()
	}
	v.conds = append(v.conds, trackAgentConds(w.ID, prev, row, obs.panes, now, obs.ignoreIdleFloor)...)
	return v
}

func updateBranchMap(st *State, change, branch, repo, workspace, prURL string) {
	if change == "" || repo == "" {
		return
	}
	if st.BranchMap == nil {
		st.BranchMap = map[string]BranchMapEntry{}
	}
	prev, have := st.BranchMap[change]
	if branch == "" {
		if !have || prURL == "" || prev.PRURL == prURL {
			return
		}
		prev.PRURL = prURL
		st.BranchMap[change] = prev
		return
	}
	next := BranchMapEntry{
		Branch:    branch,
		Repo:      repo,
		Workspace: workspace,
		PRURL:     prURL,
	}
	if next.PRURL == "" {
		next.PRURL = prev.PRURL
	}
	if !have || prev != next {
		st.BranchMap[change] = next
	}
}

func trackStageField(id, paneID string, baseline *string, observedStage, nowStr string, updatedAt *string) (CheckDelta, bool) {
	if *baseline == "" {
		*baseline = observedStage
		*updatedAt = nowStr
		return CheckDelta{}, false
	}
	if observedStage == *baseline {
		return CheckDelta{}, false
	}
	kind := DeltaStageAdvance
	if *baseline == stageReview && observedStage == stageApply {
		kind = DeltaReviewFail
	}
	from, to := *baseline, observedStage
	*baseline = to
	*updatedAt = nowStr
	return CheckDelta{Kind: kind, ID: id, Pane: paneID, From: &from, To: &to}, true
}

func trackAgentConds(id, prev string, row paneRow, panes map[string]paneRow, now time.Time, ignoreFloor bool) []condDelta {
	var key, agedKey string
	//exhaustive:enforce
	switch row.AgentState {
	case tmux.AgentStateWaiting:
		key, agedKey = condAgentWaiting, condAgentWaitingAged
	case tmux.AgentStateIdle:
		key, agedKey = condAgentIdle, condAgentIdleAged
	case tmux.AgentStateActive, tmux.AgentStateUnknown:
		// Active agents are working normally; unknown carries no signal.
		return nil
	}
	var duration string
	held := time.Duration(0)
	if row.AgentEpoch > 0 {
		held = now.Sub(time.Unix(row.AgentEpoch, 0))
		duration = tmux.FormatAgentDuration(now.Unix() - row.AgentEpoch)
	}
	to := row.AgentState.String()
	if prev == to {
		prev = ""
	}
	var conds []condDelta
	if row.AgentState != tmux.AgentStateIdle || idleStopped(row, panes, held, ignoreFloor) {
		conds = append(conds, condDelta{key, CheckDelta{
			Kind: DeltaAgentState, ID: id, Pane: row.PaneID,
			From: nullable(prev), To: &to, Duration: nullable(duration),
		}})
	}
	if held >= agentAgedAfter {
		if row.AgentState == tmux.AgentStateWaiting {
			agedKey = fmt.Sprintf("%s:%d", agedKey, waitingLadderIndex(held))
		}
		conds = append(conds, condDelta{agedKey, CheckDelta{
			Kind: DeltaAgentAged, ID: id, Pane: row.PaneID, To: &to, Duration: nullable(duration),
		}})
	}
	return conds
}

func stageIndex(stage string) int {
	for i, s := range stageNames {
		if s == stage {
			return i
		}
	}
	return -1
}

func stageFinished(displayState string) bool {
	return displayState == "done" || displayState == "skipped"
}

func builtInCompleted(stopStage, stage, displayState string) bool {
	if stopStage == "" {
		return stage == terminusStage && stageFinished(displayState)
	}
	if stopStage == stageIntake && stage == stageIntake && displayState == displayReady {
		return true
	}
	oi, oStop := stageIndex(stage), stageIndex(stopStage)
	if oi < 0 || oStop < 0 {
		return false
	}
	return oi > oStop || (oi == oStop && stageFinished(displayState))
}

func idleStopped(row paneRow, panes map[string]paneRow, held time.Duration, ignoreFloor bool) bool {
	if !ignoreFloor && row.AgentEpoch > 0 && held < idleFloor {
		return false
	}
	return !hasActiveSibling(row, panes)
}

func hasActiveSibling(row paneRow, panes map[string]paneRow) bool {
	if row.WindowID == "" {
		return false
	}
	for id, p := range panes {
		if id != row.PaneID && p.WindowID == row.WindowID && p.AgentState == tmux.AgentStateActive {
			return true
		}
	}
	return false
}

// PendingIdleRecheck returns the earliest idle-floor crossing for server
// across both Attempts and pane Watches that has yet to be checked.
func PendingIdleRecheck(st *State, server string, windows []tmux.WindowInfo) time.Time {
	if st == nil {
		return time.Time{}
	}
	baseCheck := st.WorkspaceLastCheckAt[server]
	if baseCheck == "" {
		baseCheck = st.LastCheckAt
	}
	lastCheck, _ := time.Parse(time.RFC3339, baseCheck)
	panes := make(map[string]paneRow)
	for _, w := range windows {
		for _, p := range w.Panes {
			panes[p.PaneID] = paneRow{
				PaneID: p.PaneID, WindowID: w.WindowID, PanePID: p.PanePID,
				AgentState: p.AgentState, AgentEpoch: p.AgentStateEpoch,
			}
		}
	}
	var earliest time.Time
	consider := func(paneID string, recordedPID int) {
		row, ok := panes[paneID]
		if !ok || row.AgentState != tmux.AgentStateIdle || row.AgentEpoch <= 0 {
			return
		}
		if recordedPID != 0 && row.PanePID > 0 && row.PanePID != recordedPID {
			return
		}
		crossing := time.Unix(row.AgentEpoch, 0).Add(idleFloor)
		if crossing.After(lastCheck) && (earliest.IsZero() || crossing.Before(earliest)) && !hasActiveSibling(row, panes) {
			earliest = crossing
		}
	}
	for _, a := range st.Attempts {
		if (server == "" || a.Workspace == server) && livePaneAttempt(a) && !a.Paused {
			consider(a.Pane, a.PanePID)
		}
	}
	for _, w := range st.Watches {
		if (server == "" || w.Workspace == server) && livePaneWatch(w) && !w.Paused && !watchDone(w) {
			pid, _ := scopeInt(w.Scope, "pane_pid")
			consider(scopeString(w.Scope, "pane"), pid)
		}
	}
	return earliest
}

func scopeInt(scope map[string]interface{}, key string) (int, bool) {
	switch v := scope[key].(type) {
	case int:
		return v, true
	case int64:
		return int(v), true
	case uint64:
		return int(v), true
	case float64:
		return int(v), true
	}
	return 0, false
}
