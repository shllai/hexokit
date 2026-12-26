package api

// plans_kick.go — the background plan tick that follows a human write, so the
// released work starts without waiting for the cron ticker. The wake marker is
// already on disk when a kick starts, so a kick that dies loses nothing.

import (
	"context"
	"sync"
	"time"

	"hexokit/internal/settings"
)

// planKickTimeout bounds one kicked tick, which may open several worker tabs.
const planKickTimeout = 5 * time.Minute

// planKicker runs at most one tick per workspace at a time, with at most one
// more queued behind it: a tick reads the plan when it starts, so one queued
// tick covers every write made while another runs.
type planKicker struct {
	ctx    context.Context
	cancel context.CancelFunc
	tick   func(ctx context.Context, server string)

	mu sync.Mutex
	// queued has an entry per workspace with a running tick; true asks for one
	// more after it.
	queued map[string]bool
	wg     sync.WaitGroup
}

// SetPlanKick wires the tick that follows an answer or a state change. Kicked
// ticks end with ctx or with StopPlanKicks.
func (s *Server) SetPlanKick(ctx context.Context, tick func(ctx context.Context, server string)) {
	ctx, cancel := context.WithCancel(ctx)
	s.plans.kicker = &planKicker{ctx: ctx, cancel: cancel, tick: tick, queued: map[string]bool{}}
}

// StopPlanKicks cancels the kicked ticks and waits for them until ctx ends.
func (s *Server) StopPlanKicks(ctx context.Context) {
	k := s.plans.kicker
	if k == nil {
		return
	}
	k.mu.Lock()
	k.cancel()
	k.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		k.wg.Wait()
	}()
	select {
	case <-done:
	case <-ctx.Done():
		s.logger.Warn("plan tick still running at shutdown", "err", ctx.Err())
	}
}

// kickPlanTick starts a tick for a woken workspace. A muted loop or a disabled
// cron ticker means the user stopped the loop, so nothing starts.
func (s *Server) kickPlanTick(server string, loopMuted bool) {
	if s.plans.kicker == nil || loopMuted || !s.planCronTicker() {
		return
	}
	s.plans.kicker.kick(server)
}

func (s *Server) planCronTicker() bool {
	if s.plans.cronTicker != nil {
		return s.plans.cronTicker()
	}
	return settings.Load().CronTicker
}

func (k *planKicker) kick(server string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.ctx.Err() != nil {
		return
	}
	if _, running := k.queued[server]; running {
		k.queued[server] = true
		return
	}
	k.queued[server] = false
	k.wg.Add(1)
	go k.run(server)
}

func (k *planKicker) run(server string) {
	defer k.wg.Done()
	for {
		ctx, cancel := context.WithTimeout(k.ctx, planKickTimeout)
		k.tick(ctx, server)
		cancel()
		if !k.again(server) {
			return
		}
	}
}

// again takes the queued tick of a workspace, or marks it idle.
func (k *planKicker) again(server string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.queued[server] && k.ctx.Err() == nil {
		k.queued[server] = false
		return true
	}
	delete(k.queued, server)
	return false
}
