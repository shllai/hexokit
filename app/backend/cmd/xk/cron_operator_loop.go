package main

import (
	"context"
	"log/slog"

	"hexokit/internal/cron"
	"hexokit/internal/operator"
	"hexokit/internal/operatorloop"
)

func wireOperatorLoop(deps *cron.Deps, resolveSelf func() (string, error)) {
	if _, err := resolveSelf(); err != nil {
		slog.Warn("operator loop disabled: rk binary path unresolvable", "err", err)
		return
	}
	deps.LoopRunner = operatorloop.Run
	deps.LoopTranscribe = operatorloop.Transcribe
	deps.LoopLogged = operatorloop.MarkLogged
	deps.LoopSeed = operatorloop.StateFileExists
	deps.LoopIdleRecheck = operatorloop.IdleRecheck
	deps.LoopGC = func(_ context.Context, liveServers []string) {
		path, err := operator.HostStatePath()
		if err != nil {
			return
		}
		if _, err := operator.GCStaleWorkspaces(path, liveServers, operator.DefaultStaleWorkspaceGrace); err != nil {
			slog.Warn("operator stale workspace GC failed", "err", err)
		}
	}
	operatorloop.PlanTickHook = runBoundWorkspacePlanTick
}
