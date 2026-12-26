package operatorloop

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"hexokit/internal/cron"
)

func TestHostLogPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	p, err := HostLogPath()
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, "hexokit", "operator", "loop.log")
	if p != want {
		t.Errorf("HostLogPath = %q, want %q", p, want)
	}
}

func TestAppendReadTrimAndDedupeHostLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operator", "loop.log")
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)

	// Dedupe by Run id.
	l := HostLogLine{TS: base.Unix(), Server: "work", Reason: "schedule", Outcome: "ran · ok · 2s", Run: runA}
	if err := AppendHostLog(path, l); err != nil {
		t.Fatal(err)
	}
	if err := AppendHostLog(path, l); err != nil {
		t.Fatal(err)
	}
	lines := ReadHostLog(path)
	if len(lines) != 1 {
		t.Fatalf("expected 1 line after run dedupe, got %d", len(lines))
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("loop.log perm = %o, want 0600", fi.Mode().Perm())
	}

	// Cap at MaxHostLogLines.
	for i := 0; i < MaxHostLogLines+15; i++ {
		err := AppendHostLog(path, HostLogLine{
			TS:      base.Add(time.Duration(i+1) * time.Second).Unix(),
			Server:  fmt.Sprintf("ws-%d", i%3),
			Reason:  "schedule",
			Outcome: cron.OutcomeNoChange,
			Fire:    runB,
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	lines = ReadHostLog(path)
	if len(lines) != MaxHostLogLines {
		t.Fatalf("len(lines) = %d, want %d", len(lines), MaxHostLogLines)
	}
	if len(HostLogForServer(lines, "ws-0")) == 0 {
		t.Error("expected ws-0 lines in filtered view")
	}
}

func TestHostLoopLadder(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	empty := HostLoopLadder(nil, HostLoopMin, HostLoopMax, base)
	if empty.Rung != 0 || !empty.Anchor.Equal(base) {
		t.Fatalf("empty ladder = %+v", empty)
	}

	// Multiple workspaces in one quiet sweep collapse into 1 rung.
	lines := []HostLogLine{
		{TS: base.Add(3 * time.Minute).Unix(), Server: "ws1", Outcome: cron.OutcomeNoChange},
		{TS: base.Add(3 * time.Minute).Unix(), Server: "ws2", Outcome: cron.OutcomeNoChange},
		{TS: base.Add(9 * time.Minute).Unix(), Server: "ws1", Outcome: cron.OutcomeNoChange},
		{TS: base.Add(9 * time.Minute).Unix(), Server: "ws2", Outcome: cron.OutcomeRunFailed(1, time.Second)},
	}
	l := HostLoopLadder(lines, HostLoopMin, HostLoopMax, base)
	if l.Rung != 2 {
		t.Fatalf("ladder rung = %d, want 2", l.Rung)
	}
	if got := l.NextFire(HostLoopMin, HostLoopMax); !got.Equal(base.Add(21 * time.Minute)) {
		t.Errorf("NextFire = %v, want +21m (9m + 12m)", got)
	}

	// Clean run or no-outcome-line resets ladder to 0.
	lines = append(lines, HostLogLine{TS: base.Add(10 * time.Minute).Unix(), Server: "ws1", Outcome: "ran · acted · 5s"})
	if reset := HostLoopLadder(lines, HostLoopMin, HostLoopMax, base); reset.Rung != 0 {
		t.Errorf("rung after clean run = %d, want 0", reset.Rung)
	}
	lines = append(lines, HostLogLine{TS: base.Add(13 * time.Minute).Unix(), Server: "ws1", Outcome: cron.OutcomeRunFailedNoOutcome(time.Second)})
	if reset := HostLoopLadder(lines, HostLoopMin, HostLoopMax, base); reset.Rung != 0 {
		t.Errorf("rung after no outcome line = %d, want 0", reset.Rung)
	}
}
