package api

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"

	"hexokit/internal/config"
	"hexokit/internal/prstatus"
	"hexokit/internal/settings"
)

// Proves callers cannot construct a production router without an explicit
// PR-nudge actuation decision.
func TestNewRouterRequiresPRNudgeGate(t *testing.T) {
	var _ func(context.Context, *slog.Logger, config.Config, bool) chi.Router = NewRouter
}

// TestNewRouterAndServer_UsesInjectedConfigSnapshot proves the constructor
// seeds its startup ports from the cfg the CALLER resolved, never from a
// second config.Load(): the serve process binds its listener from the cfg it
// loaded at startup, so a config.yaml that disagrees with the injected
// snapshot must not move listenPort/codeServerPort — the advertised tunnel
// port and the /code/ target have to match the bound listener.
func TestNewRouterAndServer_UsesInjectedConfigSnapshot(t *testing.T) {
	// On-disk config says 6001; the caller's snapshot (e.g. its RK_PORT rung
	// won) says 6123. The constructor must honor the snapshot.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("port: 6001\n"), 0o644); err != nil {
		t.Fatalf("writing config.yaml: %v", err)
	}
	t.Setenv(settings.ConfigDirEnv, dir)
	t.Setenv(config.PortEnvVar, "")
	t.Setenv(config.CodeServerPortEnvVar, "")

	cfg := config.Load()
	cfg.Port = 6123
	cfg.CodeServerPort = 0 // convention: resolved port + 2

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	_, s := NewRouterAndServer(ctx, logger, cfg, false)
	if s.listenPort != 6123 {
		t.Errorf("listenPort = %d, want 6123 (the caller's snapshot, not the on-disk 6001)", s.listenPort)
	}
	if s.codeServerPort != 6125 {
		t.Errorf("codeServerPort = %d, want 6125 (snapshot port + 2)", s.codeServerPort)
	}
}

func TestPRDetectorSourceMergesObservedURLEntries(t *testing.T) {
	const a = "https://github.com/o/r/pull/1"
	const b = "https://github.com/o/r/pull/2"
	const c = "https://github.com/o/r/pull/3"
	const closed = "https://github.com/o/r/pull/4"
	branchEntries := []prstatus.SeedBranchPR{
		{PR: prstatus.BranchPR{URL: a, State: "MERGED"}},
		{PR: prstatus.BranchPR{URL: b, State: "OPEN"}},
	}
	urlEntries := []prstatus.BranchPR{
		{URL: a, State: "OPEN"},
		{URL: c, State: "OPEN"},
		{URL: closed, State: "CLOSED"},
	}
	snapshot := map[string]prstatus.PRStatus{
		a: {URL: a, State: "open"},
		c: {URL: c, State: "merged"},
	}
	got := prDetectorSource(branchEntries, urlEntries, snapshot)
	if len(got) != 2 || got[0] != a || got[1] != b {
		t.Fatalf("prDetectorSource = %v, want [%s %s]", got, a, b)
	}
}
