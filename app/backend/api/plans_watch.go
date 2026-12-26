package api

// plans_watch.go — the watcher that turns outside changes (tmux bindings and
// tabs, PR status, edits made in Linear) into `plans` events. It keeps only
// in-memory fingerprints and reads nothing while no state socket is connected.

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
	// planProbeInterval is the least time between Linear probes of one plan.
	planProbeInterval = 30 * time.Second
	planPassTimeout   = 30 * time.Second
	// planProbeWait is the longest a pass waits on Linear, which leaves the
	// rest of it to the tab reads. planProbeTimeout bounds the probe itself,
	// which may carry a fetch that requests have joined.
	planProbeWait    = 5 * time.Second
	planProbeTimeout = 30 * time.Second
)

// planProbe is one Linear probe of a plan. g is set before done closes and
// stays nil when the probe fails.
type planProbe struct {
	started time.Time
	done    chan struct{}
	g       *linear.PlanGraph
}

func (p *planProbe) finished() bool {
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
	mu       sync.Mutex
	primed   bool
	bindings map[string]string
	marks    map[string]planMark
	// probes holds, by project ref, each probe whose answer is not yet read.
	probes map[string]*planProbe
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
		w.primed, w.bindings, w.marks, w.probes = false, nil, nil, nil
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
	w.probePlans(parent, ctx, refs)
	for _, ref := range refs {
		slices.Sort(byRef[ref])
		marks[ref], differs[ref] = w.observeGraph(ref, byRef[ref], w.marks[ref])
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

// probePlans starts a probe of every plan due one, then waits at most
// probeWait for those it started. One still running is read by a later pass, so
// a slow Linear delays no tab read and loses no answer.
func (w *planWatcher) probePlans(parent, ctx context.Context, refs []string) {
	probes := make(map[string]*planProbe, len(refs))
	var started []*planProbe
	for _, ref := range refs {
		p, last := w.probes[ref], w.marks[ref].probedAt
		if p == nil && (last.IsZero() || w.s.now().Sub(last) >= w.probeInterval) {
			p = w.startProbe(parent, ref)
			started = append(started, p)
		}
		if p != nil {
			probes[ref] = p
		}
	}
	w.probes = probes

	wait := time.NewTimer(w.probeWait)
	defer wait.Stop()
	for _, p := range started {
		select {
		case <-p.done:
		case <-wait.C:
			return
		case <-ctx.Done():
			return
		}
	}
}

// startProbe probes under the daemon's context rather than the pass's, so an
// answer slower than the pass still arrives.
func (w *planWatcher) startProbe(parent context.Context, ref string) *planProbe {
	p := &planProbe{started: w.s.now(), done: make(chan struct{})}
	go func() {
		defer close(p.done)
		ctx, cancel := context.WithTimeout(parent, planProbeTimeout)
		defer cancel()
		p.g = w.probe(ctx, ref)
	}()
	return p
}

// observeGraph starts a plan's mark from prev, reads its probe if one has
// answered, and says whether the graph or the set of workspaces differs. The
// first successful read of the graph is a difference; a failed one keeps what
// was last read.
func (w *planWatcher) observeGraph(ref string, workspaces []string, prev planMark) (planMark, bool) {
	mark := prev
	if mark.slug == "" {
		mark.slug = ref
	}
	mark.workspaces = strings.Join(workspaces, ",")
	differs := prev.workspaces != "" && prev.workspaces != mark.workspaces

	if p := w.probes[ref]; p != nil {
		mark.probedAt = p.started
		if p.finished() {
			delete(w.probes, ref)
			if g := p.g; g != nil {
				mark.slug, mark.graph, mark.kinds = g.Project.SlugID, graphFingerprint(g), issueKinds(g)
				differs = differs || prev.graph != mark.graph
			}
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

func (w *planWatcher) probe(ctx context.Context, ref string) *linear.PlanGraph {
	if _, err := w.s.planClient(); err != nil {
		return nil
	}
	g, _, err := w.s.planCache().FetchIfChanged(ctx, ref)
	if err != nil {
		w.s.logger.Warn("plan probe failed", "project", ref, "err", err)
		return nil
	}
	return g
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
	}{g.Project, g.Issues})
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
