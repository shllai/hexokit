package api

// plans_watch.go — the watcher that turns outside changes (tmux bindings and
// tabs, PR status, edits made in Linear) into `plans` events. It keeps only
// in-memory fingerprints, reads nothing while no state socket is connected,
// and delegates Linear revision probing to the host's shared HostCache.ProbeBatch
// so HostLoop and SSE viewers share one adaptive, rate-limit-governed schedule.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"hexokit/internal/linear"
	"hexokit/internal/prstatus"
)

const (
	planWatchInterval = 10 * time.Second
	// planProbeInterval is the base retry/active interval aligned with
	// linear.PollIntervalActive; per-plan intervals adapt via HostCache.ProbeBatch.
	planProbeInterval = linear.PollIntervalActive
	planPassTimeout   = 30 * time.Second
	// planProbeWait is the longest a pass waits on Linear, which leaves the
	// rest of it to the tab reads. planProbeTimeout bounds the probe itself,
	// which may carry a fetch that requests have joined.
	planProbeWait    = 5 * time.Second
	planProbeTimeout = 30 * time.Second
)

// planBatchProbe tracks one in-flight batched Linear probe across due plans.
type planBatchProbe struct {
	started  time.Time
	done     chan struct{}
	outcomes map[string]linear.ProbeOutcome
}

func (p *planBatchProbe) finished() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// planMark is what one bound plan looked like at the last pass.
type planMark struct {
	slug       string
	workspaces string
	local      string
	// graph is empty until the plan has been read from Linear.
	graph string
	// kinds maps each issue of the last graph to its kind.
	kinds map[string]string
	// tabs holds each workspace's last complete read; a workspace is absent
	// until one succeeds.
	tabs     map[string]map[string][]planTab
	probedAt time.Time
}

type planWatcher struct {
	s             *Server
	interval      time.Duration
	probeInterval time.Duration
	passTimeout   time.Duration
	probeWait     time.Duration

	// mu serializes passes: the ticker and the PR change detector both run them.
	mu         sync.Mutex
	primed     bool
	bindings   map[string]string
	marks      map[string]planMark
	batchProbe *planBatchProbe
}

func newPlanWatcher(s *Server) *planWatcher {
	return &planWatcher{s: s, interval: planWatchInterval, probeInterval: planProbeInterval, passTimeout: planPassTimeout, probeWait: planProbeWait}
}

// run passes on every interval until ctx ends.
func (w *planWatcher) run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.pass(ctx)
		}
	}
}

// pass compares every bound plan with its last mark and broadcasts the ones
// that differ. State not yet observed since clients connected counts as
// different: a client may have fetched something older.
func (w *planWatcher) pass(parent context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.s.hasStateClients() {
		w.primed, w.bindings, w.marks, w.batchProbe = false, nil, nil, nil
		return
	}
	ctx, cancel := context.WithTimeout(parent, w.passTimeout)
	defer cancel()
	bindings, failed, err := w.s.planBindings(ctx)
	if err != nil {
		w.s.logger.Warn("plan watch skipped", "err", err)
		return
	}
	for _, server := range failed {
		if ref, ok := w.bindings[server]; ok {
			bindings[server] = ref
		}
	}

	byRef := map[string][]string{}
	for server, ref := range bindings {
		byRef[ref] = append(byRef[ref], server)
	}
	refs := slices.Sorted(maps.Keys(byRef))
	marks := make(map[string]planMark, len(byRef))
	differs := make(map[string]bool, len(byRef))
	// Plans are probed before any tabs are read, so a tab opened while Linear
	// answers is in the read this pass announces.
	outcomes, probeStarted := w.probePlans(parent, ctx, refs)
	for _, ref := range refs {
		slices.Sort(byRef[ref])
		marks[ref], differs[ref] = w.observeGraph(ref, byRef[ref], w.marks[ref], outcomes, probeStarted)
	}
	// All workspaces are read together: a hung one delays no other.
	workspaces := slices.Sorted(maps.Keys(bindings))
	reads := make(map[string]workspaceTabs, len(workspaces))
	for i, read := range w.s.readWorkspaceTabs(ctx, workspaces) {
		reads[workspaces[i]] = read
	}
	var changed []string
	for _, ref := range refs {
		mark := marks[ref]
		prev, known := w.marks[ref]
		tabsDiffer := w.observeTabs(&mark, prev, byRef[ref], reads)
		marks[ref] = mark
		if differs[ref] || tabsDiffer || (w.primed && !known) {
			changed = append(changed, mark.slug)
		}
	}
	for ref, prev := range w.marks {
		if _, still := marks[ref]; !still {
			changed = append(changed, prev.slug)
		}
	}
	w.primed, w.bindings, w.marks = true, bindings, marks
	if len(changed) > 0 {
		w.s.NotifyPlansChanged(changed...)
	}
}

// probePlans runs one batched HostCache.ProbeBatch for all eligible bound
// plans, waiting at most probeWait so a slow Linear response never delays tab
// reads. Plans already probed recently by HostLoop are skipped by HostCache
// with zero Linear HTTP calls while still surfacing their cached PlanGraph.
func (w *planWatcher) probePlans(parent, ctx context.Context, refs []string) (map[string]linear.ProbeOutcome, time.Time) {
	if len(refs) == 0 {
		return nil, time.Time{}
	}
	if w.batchProbe == nil {
		now := w.s.now()
		var toProbe []string
		force := map[string]bool{}
		for _, ref := range refs {
			prev := w.marks[ref]
			if prev.graph == "" && !prev.probedAt.IsZero() && now.Sub(prev.probedAt) < w.probeInterval {
				// Cold-cache failure backoff: wait probeInterval before retrying.
				continue
			}
			toProbe = append(toProbe, ref)
			// First observation after clients connect probes once so edits
			// made in Linear while cached are surfaced immediately.
			if prev.probedAt.IsZero() {
				force[ref] = true
			}
		}
		if len(toProbe) > 0 {
			w.batchProbe = w.startBatchProbe(parent, toProbe, force)
		}
	}
	p := w.batchProbe
	if p == nil {
		return nil, time.Time{}
	}

	if !p.finished() {
		wait := time.NewTimer(w.probeWait)
		defer wait.Stop()
		select {
		case <-p.done:
		case <-wait.C:
			return nil, p.started
		case <-ctx.Done():
			return nil, p.started
		}
	}
	w.batchProbe = nil
	return p.outcomes, p.started
}

func (w *planWatcher) startBatchProbe(parent context.Context, refs []string, force map[string]bool) *planBatchProbe {
	p := &planBatchProbe{started: w.s.now(), done: make(chan struct{})}
	go func() {
		defer close(p.done)
		ctx, cancel := context.WithTimeout(parent, planProbeTimeout)
		defer cancel()
		opts := linear.ProbeBatchOptions{ForceRefs: force}
		if w.probeInterval > 0 && w.probeInterval != planProbeInterval {
			opts.MinIntervalOverride = w.probeInterval
		}

		if !w.s.useMultiAccountLinear() {
			if _, err := w.s.planClient(); err != nil {
				return
			}
			out := w.s.planCache().ProbeBatch(ctx, refs, opts)
			for ref, res := range out {
				if res.Err != nil {
					w.s.logger.Warn("plan probe failed", "project", ref, "err", res.Err)
				}
			}
			p.outcomes = out
			return
		}

		router, err := w.s.linearRouter()
		if err != nil {
			return
		}
		if !w.s.planConfigured() {
			return
		}
		// Partition bound plan refs by resolved account so each org batches its
		// own ProbeBatch under its own RateLimitGovernor.
		byAcct := map[string][]string{}
		forceByAcct := map[string]map[string]bool{}
		out := make(map[string]linear.ProbeOutcome, len(refs))
		for _, rawRef := range refs {
			acct, parsed, rerr := router.ResolveProjectAccount(ctx, "", rawRef)
			if rerr != nil {
				w.s.logger.Warn("plan probe account resolve failed", "project", rawRef, "err", rerr)
				out[linear.ExtractProjectSlug(rawRef)] = linear.ProbeOutcome{Err: rerr}
				continue
			}
			slug := parsed.SlugID
			byAcct[acct] = append(byAcct[acct], slug)
			if force[rawRef] || force[slug] {
				if forceByAcct[acct] == nil {
					forceByAcct[acct] = map[string]bool{}
				}
				forceByAcct[acct][slug] = true
			}
		}

		var outMu sync.Mutex
		var wg sync.WaitGroup
		for acct, acctRefs := range byAcct {
			wg.Add(1)
			go func(accountKey string, groupRefs []string) {
				defer wg.Done()
				hc, cerr := router.CacheFor(accountKey)
				if cerr != nil {
					return
				}
				acctOpts := opts
				if f := forceByAcct[accountKey]; len(f) > 0 {
					acctOpts.ForceRefs = f
				} else {
					acctOpts.ForceRefs = nil
				}
				res := hc.ProbeBatch(ctx, groupRefs, acctOpts)
				outMu.Lock()
				for k, v := range res {
					if v.Err != nil {
						w.s.logger.Warn("plan probe failed", "account", accountKey, "project", k, "err", v.Err)
					}
					if v.Err == nil && v.Graph != nil {
						router.IndexGraph(accountKey, v.Graph)
					}
					out[k] = v
				}
				outMu.Unlock()
			}(acct, acctRefs)
		}
		wg.Wait()
		p.outcomes = out
	}()
	return p
}

// observeGraph starts a plan's mark from prev, reads its batched probe outcome
// (or cached graph when skipped by shared cadence), and says whether the graph
// or the set of workspaces differs.
func (w *planWatcher) observeGraph(ref string, workspaces []string, prev planMark, outcomes map[string]linear.ProbeOutcome, probeStarted time.Time) (planMark, bool) {
	mark := prev
	if mark.slug == "" {
		mark.slug = linear.ExtractProjectSlug(ref)
	}
	mark.workspaces = strings.Join(workspaces, ",")
	differs := prev.workspaces != "" && prev.workspaces != mark.workspaces

	if !probeStarted.IsZero() && prev.probedAt.IsZero() {
		mark.probedAt = probeStarted
	}
	slugKey := linear.ExtractProjectSlug(ref)
	out, ok := outcomes[slugKey]
	if !ok {
		out, ok = outcomes[ref]
	}
	if ok {
		if out.Probed {
			mark.probedAt = probeStarted
		}
		if out.Err == nil && out.Graph != nil {
			mark.slug, mark.graph, mark.kinds = out.Graph.Project.SlugID, graphFingerprint(out.Graph), issueKinds(out.Graph)
			differs = differs || prev.graph != mark.graph
		}
	}
	return mark, differs
}

// observeTabs adds this pass's tab reads to mark and says whether the tabs or PR
// overlay differ. The first complete read of a workspace is a difference. An
// unreadable workspace keeps its last one, so it never is, and hides no change
// in the others.
func (w *planWatcher) observeTabs(mark *planMark, prev planMark, workspaces []string, reads map[string]workspaceTabs) bool {
	differs := false
	mark.tabs = map[string]map[string][]planTab{}
	merged := map[string][]planTab{}
	for _, server := range workspaces {
		last, seen := prev.tabs[server]
		read := reads[server]
		tabs := read.tabs
		if !read.unlisted && !read.unread {
			differs = differs || !seen
		} else if seen {
			tabs = last
		} else {
			continue
		}
		mark.tabs[server] = tabs
		for key, found := range tabs {
			merged[key] = append(merged[key], found...)
		}
	}

	if local, ok := w.localFingerprint(merged, mark.kinds); ok {
		mark.local = local
		differs = differs || (prev.local != "" && prev.local != local)
	}
	return differs
}

// localFingerprint covers the plan tabs and the PR overlay of every issue.
func (w *planWatcher) localFingerprint(tabs map[string][]planTab, kinds map[string]string) (string, bool) {
	var snapshot map[string]prstatus.PRStatus
	prs := w.s.planPRs()
	if prs != nil {
		snapshot = prs.Snapshot()
	}
	type issueState struct {
		Tabs []planTabView `json:"tabs,omitempty"`
		PR   *planPRView   `json:"pr,omitempty"`
	}
	state := map[string]issueState{}
	// Tabs may name issues the last graph does not have.
	for _, key := range slices.AppendSeq(slices.Collect(maps.Keys(kinds)), maps.Keys(tabs)) {
		st := issueState{PR: planIssuePR(key, kinds[key], tabs[key], prs, snapshot)}
		for _, tab := range tabs[key] {
			st.Tabs = append(st.Tabs, tab.view)
		}
		if st.PR != nil || st.Tabs != nil {
			state[key] = st
		}
	}
	out, err := json.Marshal(state)
	if err != nil {
		return "", false
	}
	return string(out), true
}

// graphFingerprint covers everything a client can see of the Linear side.
func graphFingerprint(g *linear.PlanGraph) string {
	out, err := json.Marshal(struct {
		Project linear.Project
		Issues  []linear.Issue
		Stale   bool
	}{g.Project, g.Issues, g.Stale})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(out)
	return string(sum[:])
}

func issueKinds(g *linear.PlanGraph) map[string]string {
	kinds := make(map[string]string, len(g.Issues))
	for _, iss := range g.Issues {
		kinds[iss.Identifier] = iss.Kind
	}
	return kinds
}
