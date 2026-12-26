package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"hexokit/internal/tmux"
)

// Every tmux server of the socket folder counts, not only the caller's. The
// folder is private to the test, so no other server is listed or touched.
func TestHostPaneCwdsCoversEveryServer(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not available")
	}
	// A socket path has a short length limit, which t.TempDir exceeds on macOS.
	sockets, err := os.MkdirTemp("/tmp", "xkp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockets) })
	t.Setenv("TMUX_TMPDIR", sockets)
	t.Setenv("TMUX", "")
	t.Setenv(tmux.ServerAllowlistEnv, "")
	t.Setenv("SHELL", "/bin/sh")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var want []string
	for _, server := range []string{"one", "two"} {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if out, err := exec.CommandContext(ctx, "tmux", "-L", server, "-f", "/dev/null", "new-session", "-d", "-s", "boot", "-c", dir).CombinedOutput(); err != nil {
			t.Skipf("could not start tmux: %v: %s", err, out)
		}
		t.Cleanup(func() { killTabTestServer(server) })
		want = append(want, dir)
	}

	got, err := hostPaneCwds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("cwds = %v, want %v", got, want)
	}
}
