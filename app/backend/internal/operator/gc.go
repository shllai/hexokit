package operator

import (
	"fmt"
	"os"
	"strings"
	"time"

	"hexokit/internal/validate"
)

// DefaultStaleWorkspaceGrace is how long a workspace must stay absent from
// live tmux servers (without a restorable snapshot or open PR) before
// background GC purges its state.yaml entries.
const DefaultStaleWorkspaceGrace = 30 * time.Minute

// GCStaleOptions configures background stale-workspace GC.
type GCStaleOptions struct {
	// Grace is how long an absent, non-preserved workspace must remain missing
	// before purging (<= 0 purges immediately unless preserved or DeferPurge).
	Grace time.Duration
	// PreserveWorkspace, when non-nil and returning true for a workspace
	// (e.g., snapshot.Store.HasRestorableSnapshot), holds the workspace out of
	// GC and clears any workspace_missing_since stamp so grace starts fresh
	// only after the workspace ceases to be restorable. Evaluated outside
	// state.yaml.lock so external I/O never runs under the lock.
	PreserveWorkspace func(workspace string) bool
	// DeferPurge prevents purging expired workspaces on this sweep (e.g.,
	// during a daemon's initial post-startup grace window) while still
	// clearing live/preserved stamps and stamping newly absent workspaces.
	DeferPurge bool
}

// GCResult counts the attempts and watches purged by a workspace GC pass.
type GCResult struct {
	RemovedAttempts int `json:"removed_attempts"`
	RemovedWatches  int `json:"removed_watches"`
}

// GCWorkspace immediately purges every Attempt, Watch, and workspace metadata
// entry belonging to workspace while leaving host-wide watches (workspace: "")
// and all other workspaces untouched.
func GCWorkspace(path, workspace string) (GCResult, error) {
	if msg := validate.ValidateServerName(workspace); msg != "" {
		return GCResult{}, invalidf("invalid workspace %q: %s", workspace, msg)
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return GCResult{}, nil
		}
		return GCResult{}, fmt.Errorf("cannot stat %s: %w", path, err)
	}
	var res GCResult
	err := Mutate(path, func(st *State) error {
		changed, r := purgeWorkspace(st, workspace)
		res = r
		if !changed {
			return errNoWrite
		}
		return nil
	})
	return res, err
}

// GCStaleWorkspaces reconciles state.yaml against the live tmux server list:
//   - Workspaces present in liveWorkspaces clear any workspace_missing_since stamp.
//   - Workspaces with an active/open PR (Attempt.PR with empty Terminal or
//     unfinished WatchKindGitHubPR) are preserved and clear workspace_missing_since.
//   - Other absent workspaces stamp now on first miss and purge once absent for
//     >= grace (or immediately when grace <= 0).
//
// Host-wide watches (workspace: "") are never purged. If state.yaml does not
// exist yet and nothing is dirty, no file is created.
func GCStaleWorkspaces(path string, liveWorkspaces []string, grace time.Duration) (GCResult, error) {
	return GCStaleWorkspacesWithOptions(path, liveWorkspaces, GCStaleOptions{Grace: grace})
}

// GCStaleWorkspacesWithOptions runs stale-workspace GC with optional
// restorability preservation (e.g. pending snapshot recovery) and post-startup
// purge deferral.
func GCStaleWorkspacesWithOptions(path string, liveWorkspaces []string, opts GCStaleOptions) (GCResult, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return GCResult{}, nil
		}
		return GCResult{}, fmt.Errorf("cannot stat %s: %w", path, err)
	}
	live := make(map[string]bool, len(liveWorkspaces))
	for _, ws := range liveWorkspaces {
		if ws != "" {
			live[ws] = true
		}
	}

	// Evaluate PreserveWorkspace outside state.yaml.lock so snapshot-store I/O
	// never runs while holding the state lock.
	preserved := map[string]bool{}
	if opts.PreserveWorkspace != nil {
		if pre, loadErr := Load(path); loadErr == nil {
			for _, ws := range referencedWorkspaces(pre) {
				if !live[ws] && opts.PreserveWorkspace(ws) {
					preserved[ws] = true
				}
			}
		}
	}

	var res GCResult
	err := Mutate(path, func(st *State) error {
		now := clock().UTC()
		nowStr := now.Format(time.RFC3339)
		changed := false

		for ws := range live {
			if _, ok := st.WorkspaceMissingSince[ws]; ok {
				delete(st.WorkspaceMissingSince, ws)
				changed = true
			}
		}

		for _, ws := range referencedWorkspaces(st) {
			if live[ws] {
				continue
			}
			if preserved[ws] || workspaceHasOpenPR(st, ws) {
				if _, ok := st.WorkspaceMissingSince[ws]; ok {
					delete(st.WorkspaceMissingSince, ws)
					changed = true
				}
				continue
			}
			if opts.Grace <= 0 && !opts.DeferPurge {
				purged, r := purgeWorkspace(st, ws)
				if purged {
					changed = true
					res.RemovedAttempts += r.RemovedAttempts
					res.RemovedWatches += r.RemovedWatches
				}
				continue
			}
			sinceStr, seen := st.WorkspaceMissingSince[ws]
			if !seen {
				st.WorkspaceMissingSince[ws] = nowStr
				changed = true
				continue
			}
			since, parseErr := time.Parse(time.RFC3339, sinceStr)
			if parseErr != nil {
				st.WorkspaceMissingSince[ws] = nowStr
				changed = true
				continue
			}
			if opts.DeferPurge {
				continue
			}
			if now.Sub(since) >= opts.Grace {
				purged, r := purgeWorkspace(st, ws)
				if purged {
					changed = true
					res.RemovedAttempts += r.RemovedAttempts
					res.RemovedWatches += r.RemovedWatches
				}
			}
		}

		if !changed {
			return errNoWrite
		}
		return nil
	})
	return res, err
}

// workspaceHasOpenPR reports whether workspace owns any Attempt carrying a
// non-terminal inline PR or any unfinished github-pr Watch. Open PRs live on
// GitHub independent of tmux server uptime, so background GC never drops them.
func workspaceHasOpenPR(st *State, workspace string) bool {
	for _, a := range st.Attempts {
		if a.Workspace == workspace && a.PR != nil && a.PR.Terminal == "" {
			return true
		}
	}
	for _, w := range st.Watches {
		if w.Workspace == workspace && w.Kind == WatchKindGitHubPR && !w.IsDone() {
			return true
		}
	}
	return false
}

func referencedWorkspaces(st *State) []string {
	seen := map[string]bool{}
	add := func(ws string) {
		if ws != "" {
			seen[ws] = true
		}
	}
	for _, a := range st.Attempts {
		add(a.Workspace)
	}
	for _, w := range st.Watches {
		add(w.Workspace)
	}
	for ws := range st.WorkspaceLastCheckAt {
		add(ws)
	}
	for ws := range st.WorkspaceMissingSince {
		add(ws)
	}
	for key := range st.PlanDone {
		if ws, _, ok := strings.Cut(key, ":"); ok {
			add(ws)
		}
	}
	for _, bm := range st.BranchMap {
		add(bm.Workspace)
	}
	out := make([]string, 0, len(seen))
	for ws := range seen {
		out = append(out, ws)
	}
	return out
}

func purgeWorkspace(st *State, workspace string) (bool, GCResult) {
	var res GCResult
	changed := false

	keptAttempts := make([]Attempt, 0, len(st.Attempts))
	for _, a := range st.Attempts {
		if a.Workspace == workspace {
			res.RemovedAttempts++
			changed = true
			continue
		}
		keptAttempts = append(keptAttempts, a)
	}
	st.Attempts = keptAttempts

	keptWatches := make([]Watch, 0, len(st.Watches))
	for _, w := range st.Watches {
		if w.Workspace == workspace {
			res.RemovedWatches++
			changed = true
			continue
		}
		keptWatches = append(keptWatches, w)
	}
	st.Watches = keptWatches

	if _, ok := st.WorkspaceLastCheckAt[workspace]; ok {
		delete(st.WorkspaceLastCheckAt, workspace)
		changed = true
	}
	if _, ok := st.WorkspaceMissingSince[workspace]; ok {
		delete(st.WorkspaceMissingSince, workspace)
		changed = true
	}
	prefix := workspace + ":"
	for k := range st.PlanDone {
		if strings.HasPrefix(k, prefix) {
			delete(st.PlanDone, k)
			changed = true
		}
	}
	for k, bm := range st.BranchMap {
		if bm.Workspace == workspace {
			delete(st.BranchMap, k)
			changed = true
		}
	}
	return changed, res
}
