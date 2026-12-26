package operatorloop

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"hexokit/internal/cron"
	"hexokit/internal/daemon"
	"hexokit/internal/operator"
	"hexokit/internal/settings"
	"hexokit/internal/tmux"
	"hexokit/internal/validate"
)

const (
	// DefaultDeterministicInterval bounds the periodic deterministic PlanTick
	// + unbound Autopilot Step cadence.
	DefaultDeterministicInterval = 30 * time.Second

	// DefaultWakePollInterval bounds lightweight os.Stat polling of host.wake.
	DefaultWakePollInterval = 2 * time.Second

	// DefaultMaxDeterministicWorkers caps concurrent per-workspace
	// deterministic passes inside HostLoop.
	DefaultMaxDeterministicWorkers = 4

	hostLoopEntryID = "host"
)

// HostLoopDeps configures a HostLoop instance. Nil fields select production
// defaults; tests inject fakes so suites run hermetically without real tmux.
type HostLoopDeps struct {
	HostServer        string
	StatePath         func() (string, error)
	LogPath           func() (string, error)
	WakePath          func() (string, error)
	CursorPath        func() (string, error)
	CronDir           func() (string, error)
	ListServers       func(ctx context.Context) ([]string, error)
	ListRunWindows    func(ctx context.Context, server string) ([]tmux.RunWindow, error)
	ListWindows       func(ctx context.Context, server string) ([]tmux.WindowInfo, error)
	PlanProject       func(ctx context.Context, server string) (string, error)
	PlanTick          func(ctx context.Context, server, reason string) (bool, error)
	AutopilotStep     func(ctx context.Context, server string) (*PassRecord, error)
	GCStaleWorkspaces func(path string, live []string, grace time.Duration) (operator.GCResult, error)
	CheckHost         func(ctx context.Context, path string, servers []string, opts operator.CheckOptions) (operator.HostCheckResult, error)
	LaunchWindow      func(ctx context.Context, hostServer, workspace, name, cwd, shellCmd, runID string) (tmux.WindowBirth, error)
	CronTicker        func() bool
	MaxConcurrentRuns func() int
	SweepCronLoop     func(dir, slug string) ([]string, error)
	Now               func() time.Time
	NewRunID          func(now time.Time) (string, error)

	DeterministicInterval time.Duration
	WakePollInterval      time.Duration
	CheckMin              time.Duration
	CheckMax              time.Duration
}

// HostLoop drives the decoupled host-level operator loop:
//  1. Transcribe finished runs from rk-daemon/_rk-operator into operator/loop.log.
//  2. Enumerate live workspace servers (excluding rk-daemon) and run fail-closed GC.
//  3. Run deterministic PlanTick (bound) / autopilot.Step (unbound) passes in parallel,
//     never blocked by in-flight LLM triage runs.
//  4. Drain durable Queued: true overflow triage runs oldest-first as host slots open.
//  5. Run one host-level CheckHost sweep across non-busy workspaces + host-wide watches,
//     compute judgment in Go, and launch bounded-parallel triage runs (or queue overflow).
type HostLoop struct {
	deps      HostLoopDeps
	createdAt time.Time

	wakeCh chan struct{}
	stepMu sync.Mutex

	wsMu         sync.Mutex
	wsLocks      map[string]*sync.Mutex
	sweptLegacy  map[string]bool
	pendingWakes map[string]operator.WakeEntry
	lastCheckAt  time.Time
	nextCheckAt  time.Time

	startOnce sync.Once
	doneCh    chan struct{}
}

// NewHostLoop constructs a HostLoop with production defaults for nil deps.
func NewHostLoop(deps HostLoopDeps) *HostLoop {
	if deps.HostServer == "" {
		deps.HostServer = daemon.ServerSocket
	}
	if deps.StatePath == nil {
		deps.StatePath = operator.HostStatePath
	}
	if deps.LogPath == nil {
		deps.LogPath = HostLogPath
	}
	if deps.WakePath == nil {
		deps.WakePath = operator.HostWakePath
	}
	if deps.CursorPath == nil {
		deps.CursorPath = HostCursorPath
	}
	if deps.CronDir == nil {
		deps.CronDir = cron.DefaultDir
	}
	if deps.ListServers == nil {
		deps.ListServers = tmux.ListServers
	}
	if deps.ListRunWindows == nil {
		deps.ListRunWindows = tmux.ListOperatorRunWindows
	}
	if deps.ListWindows == nil {
		deps.ListWindows = listAllServerWindows
	}
	if deps.PlanProject == nil {
		deps.PlanProject = tmux.GetPlanProject
	}
	if deps.GCStaleWorkspaces == nil {
		deps.GCStaleWorkspaces = operator.GCStaleWorkspaces
	}
	if deps.CheckHost == nil {
		deps.CheckHost = operator.CheckHost
	}
	if deps.LaunchWindow == nil {
		deps.LaunchWindow = launchHostWindowFn
	}
	if deps.CronTicker == nil {
		deps.CronTicker = func() bool { return settings.Load().CronTicker }
	}
	if deps.MaxConcurrentRuns == nil {
		deps.MaxConcurrentRuns = func() int { return settings.Load().EffectiveOperatorMaxConcurrentRuns() }
	}
	if deps.SweepCronLoop == nil {
		deps.SweepCronLoop = cron.SweepOperatorLoopEntries
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	if deps.NewRunID == nil {
		deps.NewRunID = NewRunID
	}
	if deps.DeterministicInterval <= 0 {
		deps.DeterministicInterval = DefaultDeterministicInterval
	}
	if deps.WakePollInterval <= 0 {
		deps.WakePollInterval = DefaultWakePollInterval
	}
	if deps.CheckMin <= 0 {
		deps.CheckMin = HostLoopMin
	}
	if deps.CheckMax <= 0 {
		deps.CheckMax = HostLoopMax
	}
	return &HostLoop{
		deps:         deps,
		createdAt:    deps.Now().UTC(),
		wakeCh:       make(chan struct{}, 1),
		wsLocks:      map[string]*sync.Mutex{},
		sweptLegacy:  map[string]bool{},
		pendingWakes: map[string]operator.WakeEntry{},
		doneCh:       make(chan struct{}),
	}
}

// NotifyWake signals the loop goroutine to wake immediately without blocking.
func (h *HostLoop) NotifyWake() {
	if h == nil {
		return
	}
	select {
	case h.wakeCh <- struct{}{}:
	default:
	}
}

// Start launches the HostLoop background goroutine until ctx is cancelled.
func (h *HostLoop) Start(ctx context.Context) {
	h.startOnce.Do(func() {
		go h.run(ctx)
	})
}

// Wait blocks until the background goroutine started by Start has exited.
func (h *HostLoop) Wait() {
	<-h.doneCh
}

func (h *HostLoop) run(ctx context.Context) {
	defer close(h.doneCh)
	detTicker := time.NewTicker(h.deps.DeterministicInterval)
	wakeTicker := time.NewTicker(h.deps.WakePollInterval)
	defer detTicker.Stop()
	defer wakeTicker.Stop()

	checkTimer := time.NewTimer(h.deps.CheckMin)
	defer checkTimer.Stop()

	resetCheckTimer := func() {
		h.stepMu.Lock()
		nextAt := h.nextCheckAt
		h.stepMu.Unlock()
		if !checkTimer.Stop() {
			select {
			case <-checkTimer.C:
			default:
			}
		}
		wait := h.deps.CheckMin
		if !nextAt.IsZero() {
			wait = time.Until(nextAt)
			if wait < 50*time.Millisecond {
				wait = 50 * time.Millisecond
			}
		}
		checkTimer.Reset(wait)
	}

	h.step(ctx, true, true)
	resetCheckTimer()

	for {
		select {
		case <-ctx.Done():
			return
		case <-h.wakeCh:
			h.step(ctx, true, true)
			resetCheckTimer()
		case <-wakeTicker.C:
			if h.hasWakeOnDisk() {
				h.step(ctx, true, true)
				resetCheckTimer()
			}
		case <-detTicker.C:
			h.step(ctx, true, false)
			resetCheckTimer()
		case <-checkTimer.C:
			h.step(ctx, false, false)
			resetCheckTimer()
		}
	}
}

// Step executes one synchronous host-loop pass (deterministic + check/triage).
func (h *HostLoop) Step(ctx context.Context) {
	h.step(ctx, true, true)
}

func (h *HostLoop) step(ctx context.Context, runDeterministic, wakeTriggered bool) {
	h.stepMu.Lock()
	defer h.stepMu.Unlock()

	if ctx.Err() != nil || !h.deps.CronTicker() {
		return
	}

	now := h.deps.Now().UTC()
	statePath, err := h.deps.StatePath()
	if err != nil {
		slog.Warn("host loop: state path unavailable", "err", err)
		return
	}
	logPath, err := h.deps.LogPath()
	if err != nil {
		slog.Warn("host loop: loop log path unavailable", "err", err)
		return
	}

	// Consume wake files into pendingWakes (preserved if host concurrency is
	// saturated so manual/PR triggers are not lost while CheckHost is skipped).
	if wakeTriggered || h.hasWakeOnDisk() {
		h.consumeWakesLocked()
	}

	// Transcribe finished runs from rk-daemon/_rk-operator before ladder/slot checks.
	h.transcribeAll(ctx, statePath, logPath, now)

	// Enumerate live workspaces (excluding rk-daemon). Fail-closed on error.
	liveWorkspaces, listErr := h.discoverLiveWorkspaces(ctx)
	if listErr != nil {
		slog.Warn("host loop: listing servers failed; skipping GC and workspace passes", "err", listErr)
		return
	}

	// One-time legacy per-workspace `run: operator-loop` cron sweep.
	h.sweepLegacyCronEntries(liveWorkspaces)

	// Fail-closed stale-workspace GC right after ListServers succeeds.
	if _, gcErr := h.deps.GCStaleWorkspaces(statePath, liveWorkspaces, operator.DefaultStaleWorkspaceGrace); gcErr != nil {
		slog.Warn("host loop: stale workspace GC failed", "err", gcErr)
	}

	// Phase 1: Deterministic PlanTick + unbound Autopilot Step (never blocked by LLM runs).
	var passByWorkspace map[string]*PassRecord
	if runDeterministic || len(h.pendingWakes) > 0 {
		passByWorkspace = h.runDeterministicPhase(ctx, statePath, liveWorkspaces)
	}

	// Phase 2: Query live run windows on rk-daemon once, drain Queued: true records.
	liveWins, winErr := h.deps.ListRunWindows(ctx, h.deps.HostServer)
	if winErr != nil {
		slog.Warn("host loop: listing run windows failed", "host", h.deps.HostServer, "err", winErr)
		return
	}
	activeScopes := map[string]string{}
	activeRunPanes := map[string]bool{}
	for _, w := range liveWins {
		scope := h.resolveWindowScope(statePath, w)
		if scope != "" && activeScopes[scope] == "" {
			activeScopes[scope] = w.RunID
		}
		for _, p := range w.PaneIDs {
			activeRunPanes[p] = true
		}
	}
	activeCount := len(liveWins)
	maxConcurrent := h.effectiveMaxConcurrentRuns()

	h.drainQueuedRuns(ctx, statePath, liveWorkspaces, activeScopes, &activeCount, maxConcurrent)

	// Skip CheckHost if host concurrency is already saturated so edges remain unconsumed.
	if activeCount >= maxConcurrent {
		h.nextCheckAt = now.Add(h.deps.WakePollInterval)
		return
	}

	// Phase 3: Evaluate check readiness & run one CheckHost sweep.
	h.runCheckAndTriagePhase(ctx, statePath, logPath, liveWorkspaces, activeScopes, activeRunPanes, &activeCount, maxConcurrent, passByWorkspace, now)
}

func (h *HostLoop) effectiveMaxConcurrentRuns() int {
	n := h.deps.MaxConcurrentRuns()
	if n < settings.MinOperatorMaxConcurrentRuns {
		return settings.DefaultOperatorMaxConcurrentRuns
	}
	if n > settings.MaxOperatorMaxConcurrentRuns {
		return settings.MaxOperatorMaxConcurrentRuns
	}
	return n
}

func (h *HostLoop) discoverLiveWorkspaces(ctx context.Context) ([]string, error) {
	servers, err := h.deps.ListServers(ctx)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range servers {
		if s == "" || s == h.deps.HostServer || s == daemon.ServerSocket || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out, nil
}

func (h *HostLoop) sweepLegacyCronEntries(liveWorkspaces []string) {
	if h.deps.SweepCronLoop == nil {
		return
	}
	cronDir, err := h.deps.CronDir()
	if err != nil {
		return
	}
	for _, ws := range liveWorkspaces {
		if h.sweptLegacy[ws] {
			continue
		}
		if _, err := h.deps.SweepCronLoop(cronDir, ws); err == nil {
			h.sweptLegacy[ws] = true
		}
	}
}

func (h *HostLoop) transcribeAll(ctx context.Context, statePath, logPath string, now time.Time) {
	runs := TranscribeAllAt(ctx, statePath, h.deps.HostServer, nil, h.deps.ListRunWindows)
	for _, tr := range runs {
		if err := AppendHostLog(logPath, HostLogLine{
			TS:      now.Unix(),
			Server:  tr.Scope,
			Reason:  tr.Line.Reason,
			Outcome: tr.Line.Outcome,
			Run:     tr.Line.Run,
		}); err != nil {
			slog.Warn("host loop: appending transcribed line failed", "scope", tr.Scope, "run", tr.Line.Run, "err", err)
			continue
		}
		MarkLoggedAt(statePath, tr.Scope, tr.Line.Run)
	}
}

func (h *HostLoop) hasWakeOnDisk() bool {
	if wakePath, err := h.deps.WakePath(); err == nil {
		if _, serr := os.Stat(wakePath); serr == nil {
			return true
		}
	}
	if cronDir, err := h.deps.CronDir(); err == nil {
		if entries, rerr := os.ReadDir(cronDir); rerr == nil {
			for _, e := range entries {
				if !e.IsDir() && strings.HasSuffix(e.Name(), ".wake") {
					return true
				}
			}
		}
	}
	return false
}

func (h *HostLoop) consumeWakesLocked() {
	if wakePath, err := h.deps.WakePath(); err == nil {
		if triggers, cerr := operator.ConsumeHostWake(wakePath); cerr != nil {
			slog.Warn("host loop: consuming host.wake failed", "err", cerr)
		} else {
			for scope, entry := range triggers {
				h.mergePendingWakeLocked(scope, entry)
			}
		}
	}
	if cronDir, err := h.deps.CronDir(); err == nil {
		if entries, rerr := os.ReadDir(cronDir); rerr == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(e.Name(), ".wake") {
					continue
				}
				slug := strings.TrimSuffix(e.Name(), ".wake")
				if !cron.ValidSlug(slug) || validate.ValidateServerName(slug) != "" {
					continue
				}
				m, ok, merr := cron.ReadWakeMarker(cronDir, slug)
				_ = cron.RemoveWakeMarker(cronDir, slug)
				if merr == nil && ok {
					h.mergePendingWakeLocked(slug, operator.WakeEntry{At: m.At, Reason: m.Reason})
				}
			}
		}
	}
}

func (h *HostLoop) mergePendingWakeLocked(scope string, entry operator.WakeEntry) {
	prev, exists := h.pendingWakes[scope]
	if !exists || entry.At >= prev.At {
		h.pendingWakes[scope] = entry
	}
}

func (h *HostLoop) workspaceMutex(ws string) *sync.Mutex {
	h.wsMu.Lock()
	defer h.wsMu.Unlock()
	mu := h.wsLocks[ws]
	if mu == nil {
		mu = &sync.Mutex{}
		h.wsLocks[ws] = mu
	}
	return mu
}

func (h *HostLoop) runDeterministicPhase(ctx context.Context, statePath string, liveWorkspaces []string) map[string]*PassRecord {
	st, err := operator.Load(statePath)
	if err != nil {
		slog.Warn("host loop: loading state for deterministic phase failed", "err", err)
		return nil
	}

	type detJob struct {
		ws     string
		bound  bool
		reason string
	}
	var jobs []detJob
	for _, ws := range liveWorkspaces {
		var project string
		if h.deps.PlanProject != nil {
			project, _ = h.deps.PlanProject(ctx, ws)
		}
		if strings.TrimSpace(project) != "" {
			if h.deps.PlanTick != nil {
				jobs = append(jobs, detJob{ws: ws, bound: true, reason: h.pendingWakes[ws].Reason})
			}
			continue
		}
		if h.deps.AutopilotStep != nil && needsAutopilotStep(st, ws) {
			jobs = append(jobs, detJob{ws: ws, bound: false})
		}
	}
	if len(jobs) == 0 {
		return nil
	}

	results := make(map[string]*PassRecord)
	var resMu sync.Mutex
	sem := make(chan struct{}, DefaultMaxDeterministicWorkers)
	var wg sync.WaitGroup

	for _, job := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func(j detJob) {
			defer wg.Done()
			defer func() { <-sem }()

			mu := h.workspaceMutex(j.ws)
			mu.Lock()
			defer mu.Unlock()

			if j.bound {
				if _, perr := h.deps.PlanTick(ctx, j.ws, j.reason); perr != nil {
					slog.Warn("host loop: deterministic plan tick failed", "server", j.ws, "err", perr)
				}
				return
			}
			pass, serr := h.deps.AutopilotStep(ctx, j.ws)
			if serr != nil {
				slog.Warn("host loop: deterministic autopilot step failed", "server", j.ws, "err", serr)
			}
			if pass != nil {
				resMu.Lock()
				results[j.ws] = pass
				resMu.Unlock()
			}
		}(job)
	}
	wg.Wait()
	return results
}

func needsAutopilotStep(st *operator.State, ws string) bool {
	if st == nil {
		return false
	}
	for _, a := range st.Attempts {
		if a.Workspace != ws {
			continue
		}
		if !a.IsDone() {
			return true
		}
		if a.EffectiveDeliverable() != operator.DeliverableResult && a.PR == nil {
			return true
		}
	}
	return false
}

func (h *HostLoop) resolveWindowScope(statePath string, w tmux.RunWindow) string {
	if w.Workspace != "" {
		return w.Workspace
	}
	// Legacy fallback if @rk_win_operator_workspace is missing.
	scopes, err := ListRunScopes(RunsRootDir(statePath))
	if err != nil {
		return ""
	}
	for _, scope := range scopes {
		dir, derr := DirForStatePath(statePath, scope)
		if derr != nil {
			continue
		}
		recPath, rerr := RecordPath(dir, w.RunID)
		if rerr != nil {
			continue
		}
		if _, serr := os.Stat(recPath); serr == nil {
			return scope
		}
	}
	return ""
}

func (h *HostLoop) listQueuedRecords(statePath string, liveWorkspaces []string) []Record {
	seen := map[string]bool{operator.HostScope: true}
	scopes := []string{operator.HostScope}
	if diskScopes, err := ListRunScopes(RunsRootDir(statePath)); err == nil {
		for _, s := range diskScopes {
			if !seen[s] {
				seen[s] = true
				scopes = append(scopes, s)
			}
		}
	}
	for _, s := range liveWorkspaces {
		if !seen[s] {
			seen[s] = true
			scopes = append(scopes, s)
		}
	}
	var queued []Record
	for _, scope := range scopes {
		dir, err := DirForStatePath(statePath, scope)
		if err != nil {
			continue
		}
		ids, err := listRunIDs(dir)
		if err != nil {
			continue
		}
		for _, id := range ids {
			recPath, _ := RecordPath(dir, id)
			rec, rerr := ReadRecord(recPath)
			if rerr != nil || !rec.Queued || rec.Ended() || rec.Logged {
				continue
			}
			if rec.Server == "" {
				rec.Server = scope
			}
			queued = append(queued, rec)
		}
	}
	sort.Slice(queued, func(i, j int) bool {
		ti, ei := time.Parse(time.RFC3339, queued[i].FiredAt)
		tj, ej := time.Parse(time.RFC3339, queued[j].FiredAt)
		if ei == nil && ej == nil && !ti.Equal(tj) {
			return ti.Before(tj)
		}
		if queued[i].ID != queued[j].ID {
			return queued[i].ID < queued[j].ID
		}
		return queued[i].Server < queued[j].Server
	})
	return queued
}

func (h *HostLoop) drainQueuedRuns(
	ctx context.Context,
	statePath string,
	liveWorkspaces []string,
	activeScopes map[string]string,
	activeCount *int,
	maxConcurrent int,
) {
	if *activeCount >= maxConcurrent {
		return
	}
	liveSet := make(map[string]bool, len(liveWorkspaces))
	for _, ws := range liveWorkspaces {
		liveSet[ws] = true
	}
	queued := h.listQueuedRecords(statePath, liveWorkspaces)
	for _, rec := range queued {
		if *activeCount >= maxConcurrent {
			break
		}
		scope := rec.Server
		if scope != operator.HostScope && !liveSet[scope] {
			continue
		}
		if activeScopes[scope] != "" {
			continue
		}
		dir, err := DirForStatePath(statePath, scope)
		if err != nil {
			continue
		}
		recPath, err := RecordPath(dir, rec.ID)
		if err != nil {
			continue
		}
		rec.Queued = false
		if err := WriteRecord(recPath, rec); err != nil {
			slog.Warn("host loop: clearing queued flag failed", "scope", scope, "run", rec.ID, "err", err)
			continue
		}
		if err := openHostRunWindow(ctx, h.deps.HostServer, scope, dir, rec, true, nil, h.deps.LaunchWindow); err != nil {
			markLost(recPath, rec, "launch: "+firstLine(err.Error()))
			NoteFailure(statePath, rec.Changed, "launch: "+firstLine(err.Error()))
			slog.Warn("host loop: launching queued run failed", "scope", scope, "run", rec.ID, "err", err)
			continue
		}
		activeScopes[scope] = rec.ID
		*activeCount++
	}
}

func (h *HostLoop) runCheckAndTriagePhase(
	ctx context.Context,
	statePath, logPath string,
	liveWorkspaces []string,
	activeScopes map[string]string,
	activeRunPanes map[string]bool,
	activeCount *int,
	maxConcurrent int,
	passByWorkspace map[string]*PassRecord,
	now time.Time,
) {
	queuedScopes := map[string]bool{}
	for _, q := range h.listQueuedRecords(statePath, liveWorkspaces) {
		queuedScopes[q.Server] = true
	}

	var eligibleServers []string
	for _, ws := range liveWorkspaces {
		if activeScopes[ws] == "" && !queuedScopes[ws] {
			eligibleServers = append(eligibleServers, ws)
		}
	}
	skipHostWide := activeScopes[operator.HostScope] != "" || queuedScopes[operator.HostScope]
	if len(eligibleServers) == 0 && skipHostWide {
		h.nextCheckAt = now.Add(h.deps.WakePollInterval)
		return
	}

	st, err := operator.Load(statePath)
	if err != nil {
		slog.Warn("host loop: loading state for check failed", "err", err)
		return
	}

	// Gather window/pane snapshots once across eligible servers for both
	// agent-state wake edge detection and idle-floor recheck calculation.
	windowsByServer := map[string][]tmux.WindowInfo{}
	statesByServer := map[string]map[string]string{}
	excludeByServer := map[string]map[string]bool{}
	lastCheckByServer := map[string]time.Time{}
	var earliestIdleRecheck time.Time

	for _, ws := range eligibleServers {
		wins, werr := h.deps.ListWindows(ctx, ws)
		if werr != nil {
			continue
		}
		windowsByServer[ws] = wins
		states := map[string]string{}
		for _, w := range wins {
			for _, p := range w.Panes {
				if p.AgentState != tmux.AgentStateUnknown {
					states[p.PaneID] = p.AgentState.String()
				}
			}
		}
		statesByServer[ws] = states
		excludeByServer[ws] = activeRunPanes
		if ts, terr := time.Parse(time.RFC3339, st.WorkspaceLastCheckAt[ws]); terr == nil {
			lastCheckByServer[ws] = ts
		}
		if recheck := operator.PendingIdleRecheck(st, ws, wins); !recheck.IsZero() {
			if earliestIdleRecheck.IsZero() || recheck.Before(earliestIdleRecheck) {
				earliestIdleRecheck = recheck
			}
		}
	}

	// Agent-state wake edge detection via single host-cursor.yaml.
	agentWoken := map[string]bool{}
	if cursorPath, cerr := h.deps.CursorPath(); cerr == nil {
		cursor, _ := ReadHostCursor(cursorPath)
		var nextCursor HostCursor
		agentWoken, nextCursor = EvaluateAgentWakeEdges(cursor, eligibleServers, statesByServer, excludeByServer, lastCheckByServer, DefaultWakeDebounce, now)
		if werr := WriteHostCursor(cursorPath, nextCursor); werr != nil {
			slog.Warn("host loop: writing host wake cursor failed", "err", werr)
		}
	}

	// Host backoff ladder from loop.log (anchored no earlier than lastCheckAt so
	// sweeps that launch runs without writing loop.log yet never busy-spin).
	logLines := ReadHostLog(logPath)
	ladder := HostLoopLadder(logLines, h.deps.CheckMin, h.deps.CheckMax, h.createdAt)
	gap := ladder.NextFire(h.deps.CheckMin, h.deps.CheckMax).Sub(ladder.Anchor)
	anchor := ladder.Anchor
	if h.lastCheckAt.After(anchor) {
		anchor = h.lastCheckAt
	}
	ladderDeadline := anchor.Add(gap)
	nextCheck := ladderDeadline
	if !earliestIdleRecheck.IsZero() && earliestIdleRecheck.Before(nextCheck) {
		nextCheck = earliestIdleRecheck
	}
	h.nextCheckAt = nextCheck

	// Check eligible wake triggers.
	hasWakeForEligible := false
	for _, ws := range eligibleServers {
		if _, ok := h.pendingWakes[ws]; ok {
			hasWakeForEligible = true
			break
		}
	}
	if !hasWakeForEligible && !skipHostWide {
		if _, ok := h.pendingWakes[operator.HostScope]; ok {
			hasWakeForEligible = true
		}
	}

	ladderDue := !now.Before(ladderDeadline)
	recheckDue := !earliestIdleRecheck.IsZero() && !now.Before(earliestIdleRecheck)
	if !hasWakeForEligible && len(agentWoken) == 0 && !ladderDue && !recheckDue {
		return
	}

	// Build CheckOptions and consume eligible pending wakes.
	ignoreIdleServers := map[string]bool{}
	consumedWakes := map[string]operator.WakeEntry{}
	for _, ws := range eligibleServers {
		if entry, ok := h.pendingWakes[ws]; ok {
			consumedWakes[ws] = entry
			if entry.Reason == operator.DefaultWakeReason {
				ignoreIdleServers[ws] = true
			}
			delete(h.pendingWakes, ws)
		}
	}
	if !skipHostWide {
		if entry, ok := h.pendingWakes[operator.HostScope]; ok {
			consumedWakes[operator.HostScope] = entry
			delete(h.pendingWakes, operator.HostScope)
		}
	}

	hostRes, err := h.deps.CheckHost(ctx, statePath, eligibleServers, operator.CheckOptions{
		SkipHostWide:           skipHostWide,
		IgnoreIdleFloorServers: ignoreIdleServers,
	})
	if err != nil {
		slog.Warn("host loop: CheckHost failed", "err", err)
		return
	}
	h.lastCheckAt = now

	// Reload post-check state once for judgmentSet across all scopes.
	postState, err := operator.Load(statePath)
	if err != nil {
		slog.Warn("host loop: loading post-check state failed", "err", err)
		return
	}

	checkedScopes := make([]string, 0, len(eligibleServers)+1)
	checkedScopes = append(checkedScopes, eligibleServers...)
	if !skipHostWide {
		checkedScopes = append(checkedScopes, operator.HostScope)
	}

	type pendingTriage struct {
		scope      string
		fireID     string
		reason     string
		woken      bool
		checkRes   operator.CheckResult
		changes    []ChangeRecord
		judgment   []operator.ChangedItem
		suppressed []Suppression
		pass       *PassRecord
	}
	var toLaunch []pendingTriage

	for _, scope := range checkedScopes {
		reason := string(cron.FireSchedule)
		woken := false
		if w, ok := consumedWakes[scope]; ok {
			reason = cron.TriggerReasonPrefix + w.Reason
			woken = true
		} else if agentWoken[scope] {
			reason = string(cron.FireWake)
			woken = true
		}

		if scope != operator.HostScope {
			if errMsg, failed := hostRes.ServerErrors[scope]; failed {
				_ = AppendHostLog(logPath, HostLogLine{
					TS:      now.Unix(),
					Server:  scope,
					Reason:  reason,
					Outcome: cron.OutcomeCheckFailed(firstLine(errMsg)),
				})
				continue
			}
		}

		checkRes := hostRes.HostWide
		if scope != operator.HostScope {
			checkRes = hostRes.ByServer[scope]
		}

		fireID, idErr := h.deps.NewRunID(now)
		dir, dirErr := DirForStatePath(statePath, scope)
		if !checkRes.Changed {
			if idErr == nil && dirErr == nil {
				_ = WriteCheckRecord(dir, fireID, newCheckRecord(FormatTime(now), reason, checkRes, ""))
			}
			_ = AppendHostLog(logPath, HostLogLine{
				TS:      now.Unix(),
				Server:  scope,
				Reason:  reason,
				Outcome: cron.OutcomeNoChange,
				Fire:    fireID,
			})
			continue
		}

		changes := changeRecords(checkRes.Changes)
		wsPass := passByWorkspace[scope]
		judgment, suppressed := judgmentSet(changes, wsPass, postState, scope)
		if len(judgment) == 0 {
			actions := 0
			if wsPass != nil {
				actions = wsPass.Actions
			}
			runRef := ""
			if len(suppressed) > 0 && idErr == nil && dirErr == nil {
				if err := EnsureDir(dir); err == nil {
					zero := 0
					mechOutcome := fmt.Sprintf("mechanical · %d actions", actions)
					rec := Record{
						ID:         fireID,
						Server:     scope,
						Entry:      hostLoopEntryID,
						FiredAt:    FormatTime(now),
						Reason:     reason,
						Changed:    changedIDs(changes),
						Changes:    changes,
						Pass:       wsPass,
						Suppressed: suppressed,
						EndedAt:    FormatTime(now),
						ExitCode:   &zero,
						Outcome:    mechOutcome,
						Logged:     true,
					}
					if recPath, rerr := RecordPath(dir, fireID); rerr == nil && WriteRecord(recPath, rec) == nil {
						runRef = fireID
					}
				}
			}
			if idErr == nil && dirErr == nil {
				_ = WriteCheckRecord(dir, fireID, newCheckRecord(FormatTime(now), reason, checkRes, runRef))
			}
			outcomeStr := cron.OutcomeNoChange
			if actions > 0 || len(suppressed) > 0 {
				outcomeStr = cron.OutcomeRan(fmt.Sprintf("mechanical · %d actions", actions), 0)
			}
			_ = AppendHostLog(logPath, HostLogLine{
				TS:      now.Unix(),
				Server:  scope,
				Reason:  reason,
				Outcome: outcomeStr,
				Fire:    fireID,
				Run:     runRef,
			})
			continue
		}

		if idErr != nil || dirErr != nil {
			NoteFailure(statePath, changedIDs(changes), "launch: unable to allocate run id")
			continue
		}
		toLaunch = append(toLaunch, pendingTriage{
			scope:      scope,
			fireID:     fireID,
			reason:     reason,
			woken:      woken,
			checkRes:   checkRes,
			changes:    changes,
			judgment:   judgment,
			suppressed: suppressed,
			pass:       wsPass,
		})
	}

	// Deterministic dispatch order: woken scopes first, then sorted scope name.
	sort.Slice(toLaunch, func(i, j int) bool {
		if toLaunch[i].woken != toLaunch[j].woken {
			return toLaunch[i].woken
		}
		return toLaunch[i].scope < toLaunch[j].scope
	})

	for _, item := range toLaunch {
		dir, err := DirForStatePath(statePath, item.scope)
		if err != nil {
			NoteFailure(statePath, changedIDs(item.changes), "launch: "+firstLine(err.Error()))
			continue
		}
		if err := EnsureDir(dir); err != nil {
			NoteFailure(statePath, changedIDs(item.changes), "launch: "+firstLine(err.Error()))
			continue
		}
		rec := Record{
			ID:         item.fireID,
			Server:     item.scope,
			Entry:      hostLoopEntryID,
			FiredAt:    FormatTime(now),
			Reason:     item.reason,
			Changed:    changedIDs(item.changes),
			Changes:    item.changes,
			Pass:       item.pass,
			Judgment:   judgmentRecords(item.judgment),
			Suppressed: item.suppressed,
			Window:     hostRunWindowName(item.scope, item.fireID),
		}
		recPath, err := RecordPath(dir, item.fireID)
		if err != nil {
			NoteFailure(statePath, rec.Changed, "launch: "+firstLine(err.Error()))
			continue
		}
		if *activeCount >= maxConcurrent {
			rec.Queued = true
			if err := WriteRecord(recPath, rec); err != nil {
				NoteFailure(statePath, rec.Changed, "launch: "+firstLine(err.Error()))
				continue
			}
			_ = WriteCheckRecord(dir, item.fireID, newCheckRecord(FormatTime(now), item.reason, item.checkRes, item.fireID))
			continue
		}

		if err := WriteRecord(recPath, rec); err != nil {
			NoteFailure(statePath, rec.Changed, "launch: "+firstLine(err.Error()))
			continue
		}
		_ = WriteCheckRecord(dir, item.fireID, newCheckRecord(FormatTime(now), item.reason, item.checkRes, item.fireID))
		if err := openHostRunWindow(ctx, h.deps.HostServer, item.scope, dir, rec, true, nil, h.deps.LaunchWindow); err != nil {
			markLost(recPath, rec, "launch: "+firstLine(err.Error()))
			NoteFailure(statePath, rec.Changed, "launch: "+firstLine(err.Error()))
			slog.Warn("host loop: launching triage run failed", "scope", item.scope, "run", item.fireID, "err", err)
			continue
		}
		activeScopes[item.scope] = item.fireID
		*activeCount++
	}

	// Recompute nextCheckAt from updated loop.log so CheckHost waits at least
	// CheckMin after a fresh sweep.
	updatedLines := ReadHostLog(logPath)
	updatedLadder := HostLoopLadder(updatedLines, h.deps.CheckMin, h.deps.CheckMax, now)
	updatedGap := updatedLadder.NextFire(h.deps.CheckMin, h.deps.CheckMax).Sub(updatedLadder.Anchor)
	updatedAnchor := updatedLadder.Anchor
	if h.lastCheckAt.After(updatedAnchor) {
		updatedAnchor = h.lastCheckAt
	}
	h.nextCheckAt = updatedAnchor.Add(updatedGap)
}

func hostRunWindowName(scope, runID string) string {
	short := ShortID(runID)
	if scope == operator.HostScope || scope == "" {
		return "run-host-" + short
	}
	return RunWindowPrefix + scope + "-" + short
}

func listAllServerWindows(ctx context.Context, server string) ([]tmux.WindowInfo, error) {
	sessions, err := tmux.ListSessions(ctx, server)
	if err != nil {
		return nil, err
	}
	var out []tmux.WindowInfo
	for _, s := range sessions {
		wins, err := tmux.ListWindows(ctx, s.Name, server)
		if err != nil {
			continue
		}
		out = append(out, wins...)
	}
	return out, nil
}
