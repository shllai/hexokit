package tmux

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"hexokit/internal/testutil"
)

// stoppedServer starts an isolated server and returns its name and a func that
// stops it, so that it accepts connections and answers nothing. Cleanup resumes
// it before anything else, then kills it.
func stoppedServer(t *testing.T) (server string, stop func()) {
	t.Helper()
	server = withBoardTmux(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := tmuxExecRawServer(ctx, server, "display-message", "-p", "#{pid}")
	if err != nil {
		t.Fatalf("server pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		t.Fatalf("server pid %q: %v", out, err)
	}
	return server, func() {
		if err := syscall.Kill(pid, syscall.SIGSTOP); err != nil {
			t.Fatalf("stop server: %v", err)
		}
		// Registered last, so no later cleanup waits on a stopped server.
		t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGCONT) })
	}
}

// A child that inherits the client's pipes must not turn success into failure.
func TestSuccessWithPipesStillHeld(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteStub(t, dir, "tmux", "#!/bin/sh\necho done\nsleep 3 &\n")
	env := []string{"PATH=" + dir + ":/bin:/usr/bin"}
	if got := ResolveBinary(env); filepath.Dir(got) != dir {
		t.Skipf("tmux resolves to %s whatever PATH says", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	if err := Run(ctx, []string{"new-session"}, RunOpts{Env: env}); err != nil {
		t.Errorf("Run: %v", err)
	}
	out, err := RunOutput(ctx, []string{"new-session"}, RunOpts{Env: env})
	if err != nil || string(out) != "done\n" {
		t.Errorf("RunOutput = %q, %v", out, err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("waited %s for a held pipe", took)
	}
}

// mustReturn fails when call is still blocked after limit.
func mustReturn(t *testing.T, name string, limit time.Duration, call func(ctx context.Context) error) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- call(ctx) }()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("%s still blocked %s after its 500ms deadline", name, limit)
		return nil
	}
}

func TestCallsToAHungServerReturn(t *testing.T) {
	for _, pipe := range []bool{false, true} {
		name := "subprocess"
		if pipe {
			name = "command pipe"
		}
		t.Run(name, func(t *testing.T) {
			server, stop := stoppedServer(t)
			if pipe {
				EnableCommandPipe()
				t.Cleanup(DisableCommandPipe)
				// Open the pipe while the server still answers.
				if _, err := ListPlanIssueWindows(context.Background(), server); err != nil {
					t.Fatalf("warm up: %v", err)
				}
				if defaultCmdPipePool.getOrCreateSlot(server).getPipe() == nil {
					t.Fatal("no command pipe was opened")
				}
			}
			stop()
			// The second call covers a pipe that has to be opened anew.
			for i := range 2 {
				err := mustReturn(t, "ListPlanIssueWindows", 3*time.Second, func(ctx context.Context) error {
					_, err := ListPlanIssueWindows(ctx, server)
					return err
				})
				if err == nil {
					t.Fatalf("call %d to a hung server succeeded", i)
				}
			}
		})
	}
}
