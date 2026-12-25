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
)

// planMark is what one bound plan looked like at the last pass. An empty
// fingerprint means never read, which is a baseline rather than a change.
type planMark struct {
	slug       string
	workspaces string
	local      string
	graph      string
	keys       []string
	probedAt   time.Time
}

type planWatcher struct {
	s             *Server
	interval      time.Duration
	probeInterval time.Duration

	// mu serializes passes: the ticker and the PR change detector both run them.
	mu       sync.Mutex
	primed   bool
	bindings map[string]string
	marks    map[string]planMark
}

func newPlanWatcher(s *Server) *planWatcher {
	return &planWatcher{s: s, interval: planWatchInterval, probeInterval: planProbeInterval}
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
// that differ. The first pass after clients connect only takes the baseline.
func (w *planWatcher) pass(parent context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.s.hasStateClients() {
		w.primed, w.bindings, w.marks = false, nil, nil
		return
	}
	ctx, cancel := context.WithTimeout(parent, planPassTimeout)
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
	var changed []string
	marks := make(map[string]planMark, len(byRef))
	for ref, workspaces := range byRef {
		slices.Sort(workspaces)
		prev, known := w.marks[ref]
		mark, differs := w.observe(ctx, ref, workspaces, prev)
		marks[ref] = mark
		if differs || (w.primed && !known) {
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

// observe reads one plan and says whether it differs from prev. A read that
// fails keeps the previous fingerprint.
func (w *planWatcher) observe(ctx context.Context, ref string, workspaces []string, prev planMark) (planMark, bool) {
	mark := prev
	if mark.slug == "" {
		mark.slug = ref
	}
	mark.workspaces = strings.Join(workspaces, ",")
	differs := prev.workspaces != "" && prev.workspaces != mark.workspaces

	if now := w.s.now(); prev.probedAt.IsZero() || now.Sub(prev.probedAt) >= w.probeInterval {
		mark.probedAt = now
		if g := w.probe(ctx, ref); g != nil {
			mark.slug, mark.graph, mark.keys = g.Project.SlugID, graphFingerprint(g), issueKeys(g)
			differs = differs || (prev.graph != "" && prev.graph != mark.graph)
		}
	}

	if local, ok := w.localFingerprint(ctx, workspaces, mark.keys); ok {
		mark.local = local
		// A different key set reshapes the fingerprint; the graph comparison
		// above already covers it.
		differs = differs || (prev.local != "" && slices.Equal(prev.keys, mark.keys) && prev.local != local)
	}
	return mark, differs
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
// ok is false when a workspace could not be read.
func (w *planWatcher) localFingerprint(ctx context.Context, workspaces, keys []string) (string, bool) {
	tabs, unlisted, unread := w.s.planTabs(ctx, workspaces)
	if len(unlisted) > 0 || len(unread) > 0 {
		return "", false
	}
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
	for _, key := range slices.AppendSeq(slices.Clone(keys), maps.Keys(tabs)) {
		st := issueState{PR: planIssuePR(key, tabs[key], prs, snapshot)}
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

func issueKeys(g *linear.PlanGraph) []string {
	keys := make([]string, 0, len(g.Issues))
	for _, iss := range g.Issues {
		keys = append(keys, iss.Identifier)
	}
	return keys
}
