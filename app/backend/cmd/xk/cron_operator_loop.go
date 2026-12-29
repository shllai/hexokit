package main

import (
	"context"
	"log/slog"
	"strings"

	"hexokit/internal/autopilot"
	"hexokit/internal/cron"
	"hexokit/internal/operator"
	"hexokit/internal/operatorloop"
	"hexokit/internal/snapshot"
)

func buildHostOperatorLoop(resolveSelf func() (string, error), snapStore *snapshot.Store) (*operatorloop.HostLoop, bool) {
	if _, err := resolveSelf(); err != nil {
		slog.Warn("operator loop disabled: rk binary path unresolvable", "err", err)
		return nil, false
	}
	deps := operatorloop.HostLoopDeps{
		PlanBatchProbe: batchProbeBoundPlans,
		PlanTick:       runBoundWorkspacePlanTick,
		AutopilotStep:  runUnboundWorkspaceAutopilotStep,
		SweepCronLoop:  cron.SweepOperatorLoopEntries,
	}
	if snapStore != nil {
		deps.HasRestorableSnapshot = snapStore.HasRestorableSnapshot
	}
	return operatorloop.NewHostLoop(deps), true
}

func runUnboundWorkspaceAutopilotStep(ctx context.Context, server string) (*operatorloop.PassRecord, error) {
	statePath, err := operator.HostStatePath()
	if err != nil {
		return nil, err
	}
	run := autopilot.ExecRunner{}
	apEnv := autopilot.Env{
		Server:       server,
		StatePath:    statePath,
		Run:          run,
		Spawn:        autopilot.RiffSpawner{Server: server, Run: run},
		Panes:        autopilotPanes{server: server},
		HostPaneCwds: hostPaneCwds,
		Session: func(sCtx context.Context, repo string) (string, error) {
			session, _, _, err := resolveLandingSession(sCtx, "", server, repo)
			return strings.TrimPrefix(session, "="), err
		},
		Notify: func(nCtx context.Context, title, body string) { sendNotify(nCtx, title, body) },
		ReportPlanDone: func(_ context.Context, ev autopilot.PlanDone) error {
			dir, err := cronDirFn()
			if err != nil {
				return err
			}
			return cron.AppendEvent(dir, server, cron.Event{
				ID: ev.ID, Kind: cron.EventPlanDone, Group: ev.Group, Items: ev.Items, PRs: ev.PRs,
			})
		},
	}
	step, err := autopilot.Step(ctx, apEnv)
	pass := &operatorloop.PassRecord{Escalations: []string{}}
	if step != nil {
		pass.Busy = step.Busy
		pass.Actions = len(step.Actions)
		for _, esc := range step.Escalations {
			pass.Escalations = append(pass.Escalations, esc.Item)
		}
	}
	return pass, err
}
