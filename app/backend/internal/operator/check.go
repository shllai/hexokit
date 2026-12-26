package operator

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// Check implements the operator's deterministic gate against the host-level
// state.yaml for the named workspace server ("" = host-wide watches only).
// It runs in two phases so state.yaml.lock is never held across a subprocess:
//
//  1. observe, lock-free: load state.yaml, take one pane snapshot per live
//     server that has pane items, and run due shell probes sequentially.
//  2. apply, under one Mutate: re-read state.yaml (external writes win), apply
//     observations to items still present, derive conditions and edge verdicts,
//     record WorkspaceLastCheckAt, and write atomically.
func Check(ctx context.Context, server string, opts CheckOptions) (CheckResult, error) {
	path, err := HostStatePath()
	if err != nil {
		return CheckResult{}, err
	}
	return CheckAt(ctx, path, server, opts)
}

// CheckAt runs Check against an explicit state.yaml path (used by hermetic tests).
func CheckAt(ctx context.Context, path, server string, opts CheckOptions) (CheckResult, error) {
	loaded, err := Load(path)
	if err != nil {
		return CheckResult{}, err
	}
	obs, err := observeServer(ctx, server, loaded, opts)
	if err != nil {
		return CheckResult{}, err
	}
	var res CheckResult
	err = Mutate(path, func(st *State) error {
		res = applyCheckServer(st, server, obs)
		return nil
	})
	if err != nil {
		return CheckResult{}, err
	}
	return res, nil
}

// HostCheckResult summarizes one CheckHost sweep across all live workspaces
// plus host-wide watches.
type HostCheckResult struct {
	CheckedAt    string                 `json:"checked_at"`
	Changed      bool                   `json:"changed"`
	ByServer     map[string]CheckResult `json:"by_server"`
	HostWide     CheckResult            `json:"host_wide"`
	ServerErrors map[string]string      `json:"server_errors,omitempty"`
}

// CheckHost sweeps all supplied live workspace servers plus host-wide watches
// (workspace: "") in a single two-phase pass over state.yaml.
func CheckHost(ctx context.Context, path string, servers []string, opts CheckOptions) (HostCheckResult, error) {
	loaded, err := Load(path)
	if err != nil {
		return HostCheckResult{}, err
	}
	obs := observeHost(ctx, servers, loaded, opts)
	var out HostCheckResult
	err = Mutate(path, func(st *State) error {
		out = applyCheckHost(st, servers, obs, opts)
		return nil
	})
	if err != nil {
		return HostCheckResult{}, err
	}
	return out, nil
}

// CheckOptions tunes one Check / CheckAt / CheckHost call.
type CheckOptions struct {
	// Budget bounds the wall clock spent starting shell probes; zero means
	// defaultCheckBudget.
	Budget time.Duration
	// IgnoreIdleFloor reports an idle agent regardless of how long it has
	// been idle (manual trigger). The active-sibling rule still holds.
	IgnoreIdleFloor bool
	// SkipHostWide omits host-wide watches (workspace == "") from CheckHost
	// sweeps so their edges stay unconsumed while a host-wide run is active.
	SkipHostWide bool
	// IgnoreIdleFloorServers waives the 3-minute idle floor strictly for the
	// named workspaces during a host-wide CheckHost sweep.
	IgnoreIdleFloorServers map[string]bool
}

const defaultCheckBudget = 60 * time.Second

// Delta kinds.
const (
	DeltaChanged        = "changed"
	DeltaDone           = "done"
	DeltaPaneDeath      = "pane_death"
	DeltaPaneMismatch   = "pane_mismatch"
	DeltaAgentExited    = "agent_exited"
	DeltaStageAdvance   = "stage_advance"
	DeltaReviewFail     = "review_fail"
	DeltaAgentState     = "agent_state"
	DeltaAgentAged      = "agent_aged"
	DeltaPaused         = "paused"
	DeltaStale          = "stale"
	DeltaDue            = "due"
	DeltaNote           = "note"
	DeltaFailed         = "failed"
	NoticeProbeError    = "probe_error"
	NoticeSkipped       = "skipped"
	NoticeGHUnavailable = "gh_unavailable"
)

// Notice texts for the two skip causes.
const (
	skipBudgetText = "skipped (check budget)"
	skipGHText     = "gh unavailable"
)

// FieldChange is one differing declared field of a `changed` delta; either
// side may be null.
type FieldChange struct {
	From interface{} `json:"from"`
	To   interface{} `json:"to"`
}

// CheckDelta is one reported condition or event, keyed by item id.
type CheckDelta struct {
	Kind   string
	ID     string
	Pane   string
	Fields map[string]FieldChange
	// First marks a changed probe delta when last was empty at apply time.
	First       bool
	Then        *string
	Age         string
	Instruction string
	Error       string
	Failures    int
	Paused      bool
	Found       *string
	Command     *string
	From        *string
	To          *string
	Duration    *string
	// At is a note delta's instruction note time, or a failed delta's failure
	// note time.
	At string
}

// CheckNotice is a non-gating observation: it never sets Changed.
type CheckNotice struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Error    string `json:"error"`
	Failures int    `json:"failures"`
}

// CheckResult is what one Check found. Changes is the gate: conditions new
// since the last check plus event deltas. Open lists standing conditions the
// last check already reported.
type CheckResult struct {
	CheckedAt string        `json:"checked_at"`
	Changed   bool          `json:"changed"`
	Changes   []CheckDelta  `json:"changes"`
	Open      []CheckDelta  `json:"open"`
	Notices   []CheckNotice `json:"notices"`
}

type jsonField struct {
	key string
	val interface{}
}

// MarshalJSON emits the kind's field set in a pinned key order.
func (d CheckDelta) MarshalJSON() ([]byte, error) {
	fields := []jsonField{{"kind", d.Kind}, {"id", d.ID}}
	add := func(k string, v interface{}) { fields = append(fields, jsonField{k, v}) }
	switch d.Kind {
	case DeltaChanged:
		add("fields", d.Fields)
		if d.First {
			add("first", true)
		}
	case DeltaDone:
		add("then", d.Then)
	case DeltaStale:
		add("age", d.Age)
	case DeltaDue:
		add("age", d.Age)
		add("instruction", d.Instruction)
	case DeltaPaused:
		add("error", d.Error)
		add("failures", d.Failures)
		add("paused", d.Paused)
	case DeltaPaneDeath:
		add("pane", d.Pane)
	case DeltaPaneMismatch:
		add("pane", d.Pane)
		add("found", d.Found)
	case DeltaAgentExited:
		add("pane", d.Pane)
		add("command", d.Command)
	case DeltaStageAdvance, DeltaReviewFail:
		add("pane", d.Pane)
		add("from", d.From)
		add("to", d.To)
	case DeltaAgentState:
		add("pane", d.Pane)
		add("from", d.From)
		add("to", d.To)
		add("duration", d.Duration)
	case DeltaAgentAged:
		add("pane", d.Pane)
		add("to", d.To)
		add("duration", d.Duration)
	case DeltaNote, DeltaFailed:
		add("at", d.At)
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, _ := json.Marshal(f.key)
		v, err := json.Marshal(f.val)
		if err != nil {
			return nil, err
		}
		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(v)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// Test seams; the defaults do the real work.
var (
	paneSnapshotFn = defaultPaneSnapshot
	agentAliveFn   = defaultAgentAlive
	probeRunnerFn  = defaultProbeRunner
	ghAvailableFn  = defaultGHAvailable
	gitBranchFn    = defaultGitBranch
)

type serverObservation struct {
	panes           map[string]paneRow
	attemptPaneFor  map[string]string
	watchPaneFor    map[string]string
	exited          map[string]bool
	branches        map[string]string
	ignoreIdleFloor bool
}

type observation struct {
	now          time.Time
	byServer     map[string]serverObservation
	serverErrors map[string]string
	probes       map[string]probeOutcome
	skips        map[string]CheckNotice
}

func observeServer(ctx context.Context, server string, st *State, opts CheckOptions) (observation, error) {
	obs := observation{
		now:          clock().UTC(),
		byServer:     map[string]serverObservation{},
		serverErrors: map[string]string{},
		probes:       map[string]probeOutcome{},
		skips:        map[string]CheckNotice{},
	}
	if server != "" && anyPaneItemsForServer(st, server) {
		so, err := observeServerPanes(ctx, server, st, opts.IgnoreIdleFloor)
		if err != nil {
			return obs, err
		}
		obs.byServer[server] = so
	}
	budget := opts.Budget
	if budget <= 0 {
		budget = defaultCheckBudget
	}
	targetServers := map[string]bool{}
	if server != "" {
		targetServers[server] = true
	}
	runDueProbes(ctx, st, targetServers, server == "", &obs, budget)
	return obs, nil
}

func observeHost(ctx context.Context, servers []string, st *State, opts CheckOptions) observation {
	obs := observation{
		now:          clock().UTC(),
		byServer:     map[string]serverObservation{},
		serverErrors: map[string]string{},
		probes:       map[string]probeOutcome{},
		skips:        map[string]CheckNotice{},
	}
	targetServers := make(map[string]bool, len(servers))
	for _, srv := range servers {
		if srv == "" {
			continue
		}
		targetServers[srv] = true
		if anyPaneItemsForServer(st, srv) {
			ignoreIdle := opts.IgnoreIdleFloor || opts.IgnoreIdleFloorServers[srv]
			so, err := observeServerPanes(ctx, srv, st, ignoreIdle)
			if err != nil {
				obs.serverErrors[srv] = err.Error()
				continue
			}
			obs.byServer[srv] = so
		}
	}
	budget := opts.Budget
	if budget <= 0 {
		budget = defaultCheckBudget
	}
	runDueProbes(ctx, st, targetServers, !opts.SkipHostWide, &obs, budget)
	return obs
}

func observeServerPanes(ctx context.Context, server string, st *State, ignoreIdleFloor bool) (serverObservation, error) {
	panes, err := paneSnapshotFn(ctx, server)
	if err != nil {
		return serverObservation{}, err
	}
	aTargets, wTargets := snapshotTargetsForServer(st, server)
	return serverObservation{
		panes:           panes,
		attemptPaneFor:  aTargets,
		watchPaneFor:    wTargets,
		exited:          resolveExitedForServer(ctx, st, server, panes),
		branches:        resolveBranchesForServer(ctx, st, server, panes),
		ignoreIdleFloor: ignoreIdleFloor,
	}, nil
}

func applyCheckServer(st *State, server string, obs observation) CheckResult {
	now := clock().UTC()
	nowStr := now.Format(time.RFC3339)
	res := applyForWorkspace(st, server, obs, now, nowStr)
	st.LastCheckAt = nowStr
	if server != "" {
		if st.WorkspaceLastCheckAt == nil {
			st.WorkspaceLastCheckAt = map[string]string{}
		}
		st.WorkspaceLastCheckAt[server] = nowStr
	}
	return res
}

func applyCheckHost(st *State, servers []string, obs observation, opts CheckOptions) HostCheckResult {
	now := clock().UTC()
	nowStr := now.Format(time.RFC3339)
	out := HostCheckResult{
		CheckedAt:    nowStr,
		ByServer:     make(map[string]CheckResult, len(servers)),
		ServerErrors: obs.serverErrors,
		HostWide: CheckResult{
			CheckedAt: nowStr,
			Changes:   []CheckDelta{},
			Open:      []CheckDelta{},
			Notices:   []CheckNotice{},
		},
	}
	if st.WorkspaceLastCheckAt == nil {
		st.WorkspaceLastCheckAt = map[string]string{}
	}
	for _, srv := range servers {
		if srv == "" {
			continue
		}
		r := applyForWorkspace(st, srv, obs, now, nowStr)
		out.ByServer[srv] = r
		if r.Changed {
			out.Changed = true
		}
		if _, failed := obs.serverErrors[srv]; !failed {
			st.WorkspaceLastCheckAt[srv] = nowStr
		}
	}
	if !opts.SkipHostWide {
		out.HostWide = applyForWorkspace(st, "", obs, now, nowStr)
		if out.HostWide.Changed {
			out.Changed = true
		}
	}
	st.LastCheckAt = nowStr
	return out
}

func applyForWorkspace(st *State, workspace string, obs observation, now time.Time, nowStr string) CheckResult {
	res := CheckResult{
		CheckedAt: nowStr,
		Changes:   []CheckDelta{},
		Open:      []CheckDelta{},
		Notices:   []CheckNotice{},
	}
	so := obs.byServer[workspace]

	if workspace != "" {
		for i := range st.Attempts {
			a := &st.Attempts[i]
			if a.Workspace != workspace {
				continue
			}
			if n, ok := obs.skips[a.ID]; ok {
				res.Notices = append(res.Notices, n)
			}
			events, notice := applyAttemptPRProbe(a, obs)
			if notice != nil {
				res.Notices = append(res.Notices, *notice)
			}
			pane := diffAttemptPane(a, st, so, now)
			events = append(events, pane.events...)
			conds := attemptConditions(*a, pane.conds)
			recordReported(a.ID, &a.Reported, conds, events, pane.unobserved && !a.IsDone(), &res)
		}
	}

	for i := range st.Watches {
		w := &st.Watches[i]
		if w.Workspace != workspace {
			continue
		}
		if n, ok := obs.skips[w.ID]; ok {
			res.Notices = append(res.Notices, n)
		}
		events, notice := applyWatchProbeOutcome(w, obs)
		if notice != nil {
			res.Notices = append(res.Notices, *notice)
		}
		pane := diffWatchPane(w, st, so, now)
		events = append(events, pane.events...)
		conds := watchConditions(*w, pane.conds)
		recordReported(w.ID, &w.Reported, conds, events, pane.unobserved && !watchDone(*w), &res)
	}

	res.Changed = len(res.Changes) > 0
	return res
}

func recordReported(_ string, reportedSlice *[]string, conds []condDelta, events []CheckDelta, preserveUnobservedPane bool, res *CheckResult) {
	res.Changes = append(res.Changes, events...)
	reported := map[string]bool{}
	for _, k := range *reportedSlice {
		reported[k] = true
	}
	keys := make([]string, 0, len(conds))
	for _, c := range conds {
		keys = append(keys, c.key)
		if reported[c.key] {
			res.Open = append(res.Open, c.openDelta())
		} else {
			res.Changes = append(res.Changes, c.delta)
		}
	}
	if preserveUnobservedPane {
		keys = append(keys, paneConditionKeys(*reportedSlice)...)
	}
	sort.Strings(keys)
	*reportedSlice = nil
	if len(keys) > 0 {
		*reportedSlice = keys
	}
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func equalStrPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func pausedErrorText(failures int) string {
	return fmt.Sprintf("paused after %d consecutive probe failures", failures)
}
