package ghhooks

import (
	"context"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"hexokit/internal/cron"
	"hexokit/internal/operator"
)

// Hit is one live server that tracks the event's PR.
type Hit struct {
	Server string
	PR     int
	Branch string
}

// Source is everything the mapping reads, injected so tests need no tmux
// server, state home or git checkout.
type Source struct {
	Servers   func(ctx context.Context) ([]string, error)
	HostState func(ctx context.Context) (*operator.State, error)
	State     func(ctx context.Context, server string) (*operator.State, error)
	OriginNWO func(ctx context.Context, dir string) (string, error)
}

const argvRepoFlag = "--repo"

// Match returns the live servers (plus at most one Hit{Server: operator.HostScope}
// for host-wide watches) whose operator state tracks the event's PR. When
// Source.HostState is provided, state.yaml is loaded once per delivery.
func Match(ctx context.Context, src Source, ev Event, onErr func(server string, err error)) []Hit {
	servers, err := src.Servers(ctx)
	if err != nil {
		if onErr != nil {
			onErr("", err)
		}
		return nil
	}
	origins := map[string]string{}
	resolve := func(dir string) string {
		if nwo, seen := origins[dir]; seen {
			return nwo
		}
		nwo, err := src.OriginNWO(ctx, dir)
		if err != nil {
			nwo = ""
		}
		origins[dir] = nwo
		return nwo
	}

	var hits []Hit
	if src.HostState != nil {
		st, err := src.HostState(ctx)
		if err != nil {
			if onErr != nil {
				onErr("", err)
			}
			return nil
		}
		for _, server := range servers {
			if server == "" || server == operator.HostScope {
				continue
			}
			if hit, ok := matchWorkspace(server, st, ev, resolve); ok {
				hit.Server = server
				hits = append(hits, hit)
			}
		}
		if hit, ok := matchHostWideWatches(st, ev, resolve); ok {
			hit.Server = operator.HostScope
			hits = append(hits, hit)
		}
		return hits
	}

	if src.State == nil {
		return nil
	}
	hostMatched := false
	for _, server := range servers {
		st, err := src.State(ctx, server)
		if err != nil {
			if onErr != nil {
				onErr(server, err)
			}
			continue
		}
		if hit, ok := matchWorkspace(server, st, ev, resolve); ok {
			hit.Server = server
			hits = append(hits, hit)
		}
		if !hostMatched {
			if hit, ok := matchHostWideWatches(st, ev, resolve); ok {
				hit.Server = operator.HostScope
				hits = append(hits, hit)
				hostMatched = true
			}
		}
	}
	return hits
}

func matchWorkspace(server string, st *operator.State, ev Event, resolve func(dir string) string) (Hit, bool) {
	if st == nil {
		return Hit{}, false
	}
	var byBranch *Hit
	for i := range st.Attempts {
		a := &st.Attempts[i]
		if a.Workspace != server {
			continue
		}
		if a.PR != nil && a.PR.Number > 0 && strings.EqualFold(a.PR.RepoNWO, ev.NWO) && slices.Contains(ev.PRs, a.PR.Number) {
			return Hit{PR: a.PR.Number, Branch: ev.Branch}, true
		}
		if byBranch != nil || ev.Branch == "" || !filepath.IsAbs(a.Repo) {
			continue
		}
		if attemptBranch(st, a) == ev.Branch && strings.EqualFold(resolve(a.Repo), ev.NWO) {
			byBranch = &Hit{Branch: ev.Branch}
		}
	}
	for i := range st.Watches {
		w := &st.Watches[i]
		if w.Workspace != server {
			continue
		}
		if hit, branchHit, ok := matchWatch(st, w, ev, resolve); ok {
			return hit, true
		} else if byBranch == nil && branchHit != nil {
			byBranch = branchHit
		}
	}
	if byBranch != nil {
		return *byBranch, true
	}
	return Hit{}, false
}

func matchHostWideWatches(st *operator.State, ev Event, resolve func(dir string) string) (Hit, bool) {
	if st == nil {
		return Hit{}, false
	}
	var byBranch *Hit
	for i := range st.Watches {
		w := &st.Watches[i]
		if w.Workspace != "" {
			continue
		}
		if hit, branchHit, ok := matchWatch(st, w, ev, resolve); ok {
			return hit, true
		} else if byBranch == nil && branchHit != nil {
			byBranch = branchHit
		}
	}
	if byBranch != nil {
		return *byBranch, true
	}
	return Hit{}, false
}

func matchWatch(st *operator.State, w *operator.Watch, ev Event, resolve func(dir string) string) (hit Hit, byBranch *Hit, matched bool) {
	if w.Kind == operator.WatchKindGitHubPR {
		if !strings.EqualFold(pinnedRepo(w.Probe.Argv), ev.NWO) {
			return Hit{}, nil, false
		}
		if pr, err := strconv.Atoi(operator.ScopePRNumber(w.Scope)); err == nil && slices.Contains(ev.PRs, pr) {
			return Hit{PR: pr, Branch: ev.Branch}, nil, true
		}
		if ev.Branch != "" && operator.ScopeString(w.Scope, "branch") == ev.Branch {
			return Hit{}, &Hit{Branch: ev.Branch}, false
		}
		return Hit{}, nil, false
	}
	if ev.Branch == "" {
		return Hit{}, nil, false
	}
	dir := operator.ScopeString(w.Scope, "repo")
	if !filepath.IsAbs(dir) || watchBranch(st, w) != ev.Branch {
		return Hit{}, nil, false
	}
	if strings.EqualFold(resolve(dir), ev.NWO) {
		return Hit{}, &Hit{Branch: ev.Branch}, false
	}
	return Hit{}, nil, false
}

func attemptBranch(st *operator.State, a *operator.Attempt) string {
	if a.Change != "" {
		if entry, ok := st.BranchMap[a.Change]; ok && entry.Branch != "" {
			return entry.Branch
		}
	}
	return a.Branch
}

func watchBranch(st *operator.State, w *operator.Watch) string {
	if change := operator.ScopeString(w.Scope, "change"); change != "" {
		if entry, ok := st.BranchMap[change]; ok && entry.Branch != "" {
			return entry.Branch
		}
	}
	return operator.ScopeString(w.Scope, "branch")
}

func pinnedRepo(argv []string) string {
	for i, a := range argv {
		if a == argvRepoFlag && i+1 < len(argv) {
			return argv[i+1]
		}
		if v, ok := strings.CutPrefix(a, argvRepoFlag+"="); ok {
			return v
		}
	}
	return ""
}

// Reason is the wake reason for a hit: pr:<nwo>#<n>:<event>, the branch
// standing in for <n> when no PR number matched.
func Reason(ev Event, hit Hit) string {
	ref := strconv.Itoa(hit.PR)
	if hit.PR == 0 {
		ref = hit.Branch
	}
	r := []rune("pr:" + ev.NWO + "#" + ref + ":" + ev.Name)
	if len(r) > cron.MaxWakeReasonRunes {
		r = r[:cron.MaxWakeReasonRunes]
	}
	return string(r)
}
