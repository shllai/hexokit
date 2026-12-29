package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"hexokit/internal/buildid"
	"hexokit/internal/gridstore"
	"hexokit/internal/riff"
	"hexokit/internal/tmux"
)

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-q", "-m", "init")
	return dir
}

func setupCmdGridRiffFixture(t *testing.T) (*gridstore.Store, *gridstore.MuxManager, string, string) {
	t.Helper()
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}
	t.Setenv("TMUX", "")
	origTMUX := tmux.OriginalTMUX
	tmux.OriginalTMUX = ""
	t.Cleanup(func() { tmux.OriginalTMUX = origTMUX })

	store := gridstore.NewStore(t.TempDir())
	t.Cleanup(func() { _ = store.Close() })
	muxDir, err := os.MkdirTemp("", "xk-rg-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(muxDir) })
	muxMgr := gridstore.NewMuxManager(muxDir, "")

	wsPrimary := gridstore.NewWorkspaceID()
	t.Cleanup(func() { muxMgr.StopForTest(wsPrimary) })
	host, _, _, err := store.CreateWorkspace(gridstore.WorkspaceDoc{
		SchemaVersion: gridstore.SchemaVersion1,
		Rev:           1,
		UpdatedAt:     time.Now().UTC(),
		ID:            wsPrimary,
		Slug:          "hexokit",
		Name:          "HexoKit",
		MuxID:         wsPrimary,
		Ephemeral:     true,
		TabOrder:      []string{},
		Tabs:          map[string]gridstore.Tab{},
		Surfaces:      map[string]gridstore.Surface{},
		Resources:     map[string]gridstore.Resource{},
	}, 0, gridstore.OpSpec{})
	if err != nil {
		t.Fatal(err)
	}

	wsDotted := gridstore.NewWorkspaceID()
	t.Cleanup(func() { muxMgr.StopForTest(wsDotted) })
	host, _, _, err = store.CreateWorkspace(gridstore.WorkspaceDoc{
		SchemaVersion: gridstore.SchemaVersion1,
		Rev:           1,
		UpdatedAt:     time.Now().UTC(),
		ID:            wsDotted,
		Slug:          "ws.dotted",
		Name:          "Dotted",
		MuxID:         wsDotted,
		Ephemeral:     true,
		TabOrder:      []string{},
		Tabs:          map[string]gridstore.Tab{},
		Surfaces:      map[string]gridstore.Surface{},
		Resources:     map[string]gridstore.Resource{},
	}, host.Rev, gridstore.OpSpec{})
	if err != nil {
		t.Fatal(err)
	}

	wsProt := gridstore.NewWorkspaceID()
	_, _, _, err = store.CreateWorkspace(gridstore.WorkspaceDoc{
		SchemaVersion: gridstore.SchemaVersion1,
		Rev:           1,
		UpdatedAt:     time.Now().UTC(),
		ID:            wsProt,
		Slug:          "operator-sys",
		Name:          "Operator",
		MuxID:         wsProt,
		Protected:     true,
		TabOrder:      []string{},
		Tabs:          map[string]gridstore.Tab{},
		Surfaces:      map[string]gridstore.Surface{},
		Resources:     map[string]gridstore.Resource{},
	}, host.Rev, gridstore.OpSpec{})
	if err != nil {
		t.Fatal(err)
	}

	origStoreFn := riffGridStoreFn
	origMuxFn := riffGridMuxFn
	origOriginFn := riffGridOriginFn
	origSpawnFn := riffSpawnGridFn
	t.Cleanup(func() {
		riffGridStoreFn = origStoreFn
		riffGridMuxFn = origMuxFn
		riffGridOriginFn = origOriginFn
		riffSpawnGridFn = origSpawnFn
	})

	riffGridStoreFn = func() (*gridstore.Store, error) {
		return gridstore.NewStore(store.Dir()), nil
	}
	riffGridMuxFn = func() *gridstore.MuxManager { return muxMgr }
	riffGridOriginFn = func(context.Context) string { return "https://hk.example.test" }

	return store, muxMgr, wsPrimary, wsDotted
}

func TestChannelGridRiffDefaultsWithoutTMUXAndEmitsCanonicalURL(t *testing.T) {
	t.Cleanup(buildid.OverrideForTest(buildid.ChannelGrid))
	store, _, wsPrimary, wsDotted := setupCmdGridRiffFixture(t)
	repo := initTestGitRepo(t)
	wtPath := t.TempDir()

	riffSpawnGridFn = func(ctx context.Context, opts riff.GridOptions) (riff.GridResult, error) {
		opts.WtCreateFn = func(context.Context, riff.GridOptions) (string, string, error) {
			return wtPath, "feat/cmd-grid", nil
		}
		return riff.SpawnGrid(ctx, opts)
	}

	// 1. Default workspace + --cmd + --json without $TMUX.
	var stdout, stderr bytes.Buffer
	root := newRootCmd()
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"riff", "--cmd", "sleep 30", "--repo", repo, "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("xk-grid riff failed: %v\nstderr=%s", err, stderr.String())
	}

	var env struct {
		OK     bool            `json:"ok"`
		Result riff.GridResult `json:"result"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env); err != nil {
		t.Fatalf("decode json receipt: %v\nstdout=%s", err, stdout.String())
	}
	if !env.OK || env.Result.WorkspaceID != wsPrimary || env.Result.WorkspaceSlug != "hexokit" {
		t.Fatalf("unexpected receipt: %+v", env)
	}
	urlPattern := regexp.MustCompile(`^https://hk\.example\.test/workspace/hexokit/tab_[0-9A-Z]{26}#sfc_[0-9A-Z]{26}$`)
	if !urlPattern.MatchString(env.Result.URL) {
		t.Fatalf("unexpected canonical Grid URL %q", env.Result.URL)
	}

	// 2. -L alias in Grid mode targeting dotted workspace slug + text output.
	stdout.Reset()
	stderr.Reset()
	root2 := newRootCmd()
	root2.SetOut(&stdout)
	root2.SetErr(&stderr)
	root2.SetArgs([]string{"riff", "-L", "ws.dotted", "--cmd", "sleep 30", "--repo", repo})
	if err := root2.Execute(); err != nil {
		t.Fatalf("xk-grid riff -L ws.dotted failed: %v\nstderr=%s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "https://hk.example.test/workspace/ws.dotted/tab_") {
		t.Fatalf("expected canonical URL in text output, got %q", stdout.String())
	}

	// 3. HEXOMUX_SOCKET selects matching workspace when --workspace/-L is omitted.
	t.Setenv("HEXOMUX_SOCKET", wsDotted)
	stdout.Reset()
	stderr.Reset()
	root3 := newRootCmd()
	root3.SetOut(&stdout)
	root3.SetErr(&stderr)
	root3.SetArgs([]string{"riff", "--cmd", "sleep 30", "--repo", repo, "--json"})
	if err := root3.Execute(); err != nil {
		t.Fatalf("xk-grid riff with HEXOMUX_SOCKET failed: %v", err)
	}
	var env3 struct {
		Result riff.GridResult `json:"result"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &env3); err != nil {
		t.Fatal(err)
	}
	if env3.Result.WorkspaceID != wsDotted {
		t.Fatalf("expected HEXOMUX_SOCKET to select wsDotted (%s), got %s", wsDotted, env3.Result.WorkspaceID)
	}

	// 4. Protected workspace is refused cleanly.
	stdout.Reset()
	stderr.Reset()
	root4 := newRootCmd()
	root4.SetOut(&stdout)
	root4.SetErr(&stderr)
	root4.SetArgs([]string{"riff", "--workspace", "operator-sys", "--cmd", "echo hi", "--repo", repo})
	if err := root4.Execute(); err == nil || !strings.Contains(err.Error(), "protected") {
		t.Fatalf("expected protected workspace refusal, got %v", err)
	}

	// Verify store recorded the created tabs.
	doc, err := store.ReadWorkspace(wsPrimary)
	if err != nil || len(doc.TabOrder) != 1 {
		t.Fatalf("expected 1 tab in wsPrimary, got %v (err=%v)", doc.TabOrder, err)
	}
}

func TestChannelStableRiffStillRequiresTMUXWithoutGridFlags(t *testing.T) {
	t.Cleanup(buildid.OverrideForTest(buildid.ChannelStable))
	t.Setenv("TMUX", "")
	t.Setenv("HEXOMUX_SOCKET", "")
	origTMUX := tmux.OriginalTMUX
	tmux.OriginalTMUX = ""
	t.Cleanup(func() { tmux.OriginalTMUX = origTMUX })

	repo := initTestGitRepo(t)
	var stdout, stderr bytes.Buffer
	root := newRootCmd()
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"riff", "--cmd", "echo hi", "--repo", repo})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "$TMUX unset") {
		t.Fatalf("expected ChannelStable $TMUX precondition error, got %v", err)
	}
}
