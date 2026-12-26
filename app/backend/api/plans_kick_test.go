package api

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"hexokit/internal/cron"
)

const statePath = planPath + "/issues/SHL-4/state"

// kickRecorder is a tick that notes how many Linear writes existed when it
// started, and then waits for release.
type kickRecorder struct {
	rig     *planRig
	mu      sync.Mutex
	starts  []int
	marked  []bool
	started chan string
	release chan struct{}
}

func newKickRecorder(t *testing.T, rig *planRig) *kickRecorder {
	t.Helper()
	k := &kickRecorder{rig: rig, started: make(chan string, 16), release: make(chan struct{})}
	rig.srv.plans.cronTicker = func() bool { return true }
	rig.srv.SetPlanKick(context.Background(), k.tick)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		rig.srv.StopPlanKicks(ctx)
	})
	return k
}

func (k *kickRecorder) tick(ctx context.Context, server string) {
	_, writes, _ := k.rig.linear.snapshot()
	_, marked, _ := cron.ReadWakeMarker(k.rig.cronDir, server)
	k.mu.Lock()
	k.starts = append(k.starts, len(writes))
	k.marked = append(k.marked, marked)
	k.mu.Unlock()
	k.started <- server
	select {
	case <-k.release:
	case <-ctx.Done():
	}
}

func (k *kickRecorder) waitStart(t *testing.T) string {
	t.Helper()
	select {
	case server := <-k.started:
		return server
	case <-time.After(2 * time.Second):
		t.Fatal("no tick started")
		return ""
	}
}

// waitIdle releases every tick and waits for the kicker to drain.
func (k *kickRecorder) waitIdle(t *testing.T) []int {
	t.Helper()
	close(k.release)
	k.rig.srv.plans.kicker.wg.Wait()
	k.mu.Lock()
	defer k.mu.Unlock()
	return slices.Clone(k.starts)
}

func TestPlanKickCoalescesAndDoesNotBlockTheResponse(t *testing.T) {
	rig := newPlanRig(t)
	k := newKickRecorder(t, rig)

	// The tick stays blocked, so every response below proves no wait.
	if code, out := rig.do(t, http.MethodPost, answerPath, `{"result":"WebGL."}`); code != http.StatusOK {
		t.Fatalf("answer: %d %v", code, out)
	}
	k.waitStart(t)
	for _, state := range []string{"Backlog", "Ready", "Needs Input"} {
		if code, out := rig.do(t, http.MethodPost, statePath, `{"state":"`+state+`"}`); code != http.StatusOK {
			t.Fatalf("state %s: %d %v", state, code, out)
		}
	}
	_, writes, _ := rig.linear.snapshot()

	starts := k.waitIdle(t)
	if len(starts) != 2 {
		t.Fatalf("ticks = %d, want one running and one queued", len(starts))
	}
	if starts[1] != len(writes) {
		t.Errorf("the queued tick started after %d writes, want all %d", starts[1], len(writes))
	}
	if !k.marked[0] {
		t.Error("the wake marker must be on disk before the tick starts")
	}
}

func TestPlanKickHonorsTheLoopSwitches(t *testing.T) {
	tests := []struct {
		name         string
		ticker, seed bool
		mute         bool
		want         int
	}{
		{name: "no loop entry", ticker: true, want: 1},
		{name: "running loop", ticker: true, seed: true, want: 1},
		{name: "muted loop", ticker: true, seed: true, mute: true},
		{name: "cron ticker off", seed: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newPlanRig(t)
			k := newKickRecorder(t, rig)
			rig.srv.plans.cronTicker = func() bool { return tc.ticker }
			if tc.seed {
				if _, err := cron.SeedOperatorLoop(rig.cronDir, "work", rig.srv.now()); err != nil {
					t.Fatal(err)
				}
			}
			if tc.mute {
				muteLoop(t, rig, "work")
			}
			if code, out := rig.do(t, http.MethodPost, statePath, `{"state":"Ready"}`); code != http.StatusOK {
				t.Fatalf("%d %v", code, out)
			}
			if got := len(k.waitIdle(t)); got != tc.want {
				t.Fatalf("ticks = %d, want %d", got, tc.want)
			}
		})
	}
}

func muteLoop(t *testing.T, rig *planRig, server string) {
	t.Helper()
	path, err := cron.EntriesPath(rig.cronDir, server)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := cron.LoadEntries(path)
	i := slices.IndexFunc(entries, cron.Entry.IsLoop)
	if i < 0 {
		t.Fatal("no loop entry seeded")
	}
	if ok, err := cron.SetMuted(rig.cronDir, server, entries[i].ID, true); !ok || err != nil {
		t.Fatalf("mute: %v %v", ok, err)
	}
}

func TestPlanKickTicksEachBoundWorkspaceAndStops(t *testing.T) {
	rig := newPlanRig(t)
	rig.tmux.bindings["spare"] = planSlug
	k := newKickRecorder(t, rig)

	rig.do(t, http.MethodPost, statePath, `{"state":"Ready"}`)
	got := []string{k.waitStart(t), k.waitStart(t)}
	slices.Sort(got)
	if !slices.Equal(got, []string{"spare", "work"}) {
		t.Fatalf("ticked %v", got)
	}

	// Stopping cancels the blocked ticks and returns once they have.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rig.srv.StopPlanKicks(ctx)
	if ctx.Err() != nil {
		t.Fatal("kicks still running after the stop")
	}
	rig.do(t, http.MethodPost, statePath, `{"state":"Backlog"}`)
	select {
	case server := <-k.started:
		t.Fatalf("a tick started for %s after the stop", server)
	case <-time.After(50 * time.Millisecond):
	}
}
