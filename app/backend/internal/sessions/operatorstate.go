package sessions

import (
	"context"
	"os"
	"sync"
	"time"

	"hexokit/internal/cron"
	"hexokit/internal/daemon"
	"hexokit/internal/operator"
	"hexokit/internal/operatorloop"
	"hexokit/internal/settings"
	"hexokit/internal/tmux"
)

// operatorstate.go — which operator state file the display reads use.
// Host-level state.yaml (operator.HostStatePath) is the source as soon as it
// exists on disk, even when empty or corrupt; fab's per-server file
// (cron.FabOperatorStatePath) is read only while state.yaml does not exist.
// Read-only — nothing here creates, locks, converts or writes either file.

func resolveOperatorStatePath(socketPath string) (path string, isHost, ok bool) {
	if hostPath, err := operator.HostStatePath(); err == nil {
		if _, statErr := os.Stat(hostPath); statErr == nil {
			return hostPath, true, true
		}
	}
	fabPath, err := cron.FabOperatorStatePath(cron.FabOperatorSlug(socketPath))
	if err != nil {
		return "", false, false
	}
	return fabPath, false, true
}

// ReadOperatorState is the socket-path tolerant read: absent or corrupt ⇒ (zero, false).
func ReadOperatorState(socketPath string) (cron.OperatorState, bool) {
	path, isHost, ok := resolveOperatorStatePath(socketPath)
	if !ok {
		return cron.OperatorState{}, false
	}
	if isHost {
		ws := operator.WorkspaceFromSlug(cron.FabOperatorSlug(socketPath))
		return cron.ReadOperatorStateForWorkspace(path, ws)
	}
	return cron.ReadOperatorState(path)
}

// ReadOperatorStateForServer reads the operator state of the named tmux
// server through the same source selection FetchSessions uses.
func ReadOperatorStateForServer(ctx context.Context, server string) (cron.OperatorState, bool) {
	if hostPath, err := operator.HostStatePath(); err == nil {
		if _, statErr := os.Stat(hostPath); statErr == nil {
			return cron.ReadOperatorStateForWorkspace(hostPath, operator.ServerLabel(server))
		}
	}
	sock, err := socketPathFn(ctx, server)
	if err != nil {
		sock = ""
	}
	fabPath, err := cron.FabOperatorStatePath(cron.FabOperatorSlug(sock))
	if err != nil {
		return cron.OperatorState{}, false
	}
	return cron.ReadOperatorState(fabPath)
}

// operatorLoopLivenessFn is the FetchSessions seam over operatorLoopLiveness.
var operatorLoopLivenessFn = operatorLoopLiveness

// runInFlightFn reports whether an operator-loop run window is alive for
// server on rk-daemon/_rk-operator (falling back to legacy per-server
// _rk-operator during rollout).
var runInFlightFn = func(ctx context.Context, server string) (bool, error) {
	runs, err := tmux.ListOperatorRunWindows(ctx, daemon.ActiveServerSocket())
	if err == nil {
		for _, r := range runs {
			if r.Workspace == server {
				return true, nil
			}
		}
	}
	legacy, lerr := tmux.ListOperatorRunWindows(ctx, server)
	if lerr == nil && len(legacy) > 0 {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, nil
}

var cronTickerEnabledFn = func() bool { return settings.Load().CronTicker }

func operatorLoopLiveness(ctx context.Context, server string, now time.Time) (lastFired int64, stale, ok bool) {
	if hostLogPath, err := operatorloop.HostLogPath(); err == nil {
		hostLines := operatorloop.HostLogForServer(operatorloop.ReadHostLog(hostLogPath), server)
		if len(hostLines) > 0 {
			return hostLoopLiveness(ctx, server, hostLines, now)
		}
	}
	loop, log, ok := readLoopFiles(server)
	if !ok {
		return 0, false, false
	}
	d := cron.DeriveEntry(loop, log, cron.TargetFacts{}, now)
	stale = !loop.EffectivelyMuted(now) && d.HasNextFire && now.Sub(d.NextFire) > cron.DefaultWatchlistStaleThreshold
	if stale {
		if inFlight, err := runInFlightFn(ctx, server); err == nil && inFlight {
			stale = false
		}
	}
	return d.LastFired, stale, true
}

func hostLoopLiveness(ctx context.Context, server string, hostLines []operatorloop.HostLogLine, now time.Time) (lastFired int64, stale, ok bool) {
	lastFired = hostLines[len(hostLines)-1].TS
	if hostPath, err := operator.HostStatePath(); err == nil {
		if st, lerr := operator.Load(hostPath); lerr == nil {
			if tsStr := st.WorkspaceLastCheckAt[server]; tsStr != "" {
				if ts, perr := time.Parse(time.RFC3339, tsStr); perr == nil && ts.Unix() > lastFired {
					lastFired = ts.Unix()
				}
			}
		}
	}
	ladder := operatorloop.HostLoopLadder(hostLines, operatorloop.HostLoopMin, operatorloop.HostLoopMax, time.Unix(lastFired, 0))
	nextFire := ladder.NextFire(operatorloop.HostLoopMin, operatorloop.HostLoopMax)
	stale = cronTickerEnabledFn() && now.Sub(nextFire) > cron.DefaultWatchlistStaleThreshold
	if stale {
		if inFlight, err := runInFlightFn(ctx, server); err == nil && inFlight {
			stale = false
		}
	}
	return lastFired, stale, true
}

type loopFilesStamp struct {
	entriesMod, logMod   time.Time
	entriesSize, logSize int64
}

type loopFilesCached struct {
	stamp loopFilesStamp
	loop  cron.Entry
	found bool
	log   []cron.LogLine
}

var (
	loopFilesMu    sync.Mutex
	loopFilesCache = map[string]loopFilesCached{}
)

func readLoopFiles(server string) (cron.Entry, []cron.LogLine, bool) {
	dir, err := cron.DefaultDir()
	if err != nil {
		return cron.Entry{}, nil, false
	}
	entriesPath, err := cron.EntriesPath(dir, server)
	if err != nil {
		return cron.Entry{}, nil, false
	}
	logPath, err := cron.LogPath(dir, server)
	if err != nil {
		return cron.Entry{}, nil, false
	}
	entriesInfo, err := os.Stat(entriesPath)
	if err != nil {
		return cron.Entry{}, nil, false
	}
	stamp := loopFilesStamp{entriesMod: entriesInfo.ModTime(), entriesSize: entriesInfo.Size()}
	if logInfo, err := os.Stat(logPath); err == nil {
		stamp.logMod, stamp.logSize = logInfo.ModTime(), logInfo.Size()
	}

	loopFilesMu.Lock()
	cached, hit := loopFilesCache[entriesPath]
	loopFilesMu.Unlock()
	if hit && cached.stamp == stamp {
		return cached.loop, cached.log, cached.found
	}

	fresh := loopFilesCached{stamp: stamp}
	entries, _ := cron.LoadEntries(entriesPath)
	for _, e := range entries {
		if e.IsLoop() {
			fresh.loop, fresh.found = e, true
			break
		}
	}
	if fresh.found {
		fresh.log = cron.ReadLog(logPath)
	}
	loopFilesMu.Lock()
	loopFilesCache[entriesPath] = fresh
	loopFilesMu.Unlock()
	return fresh.loop, fresh.log, fresh.found
}
