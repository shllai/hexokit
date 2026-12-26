package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hexokit/internal/apphome"
	"hexokit/internal/daemon"
	"hexokit/internal/filelock"
	"hexokit/internal/gigfacts"
	"hexokit/internal/gigfacts/gigfactstest"
	"hexokit/internal/hosts"
	"hexokit/internal/inject"
	"hexokit/internal/promptscan"
	"hexokit/internal/riff"
	"hexokit/internal/tmux"

	"github.com/spf13/cobra"
)

const hostOperatorTestServer = "rk-test-op-host"

type operatorHostStub struct {
	dir          string
	findCalls    int
	launchCalls  int
	deliverCalls []operatorDelivery
	lastServer   string
	lastCWD      string
	lastShell    string
	lastPreset   string
	lastRoot     string
	deliverErr   error
}

type operatorDelivery struct {
	server, paneID, text string
	opts                 inject.ReadyOpts
}

func placeOperatorSkill(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func stubHostOperatorSeams(t *testing.T) *operatorHostStub {
	t.Helper()
	stubLocalSelfIdentity(t, "http://127.0.0.1:6123", hosts.HealthInfo{}, false, "loom2", "")
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("TMUX_TMPDIR", t.TempDir())
	if err := os.Mkdir(tmux.SocketDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RK_HOST", "127.0.0.1")
	t.Setenv("RK_PORT", "6123")
	home := t.TempDir()
	t.Setenv("HOME", home)
	placeOperatorSkill(t, perCLIPath(home, filepath.Join(home, ".claude", "skills")), operatorSkillContent(true))

	s := &operatorHostStub{
		dir: filepath.Join(stateHome, apphome.Name, "operator", "chat"),
	}

	origServer, origDaemon := operatorHomeServer, operatorDaemonSessionFn
	origFind, origLaunch := operatorFindHostFn, operatorLaunchHostFn
	origPreset, origAgent := operatorResolvePresetFn, operatorResolveAgentFn
	origDeliver, origTMUX := operatorDeliverFn, operatorOriginalTMUXFn

	t.Cleanup(func() {
		operatorHomeServer, operatorDaemonSessionFn = origServer, origDaemon
		operatorFindHostFn, operatorLaunchHostFn = origFind, origLaunch
		operatorResolvePresetFn, operatorResolveAgentFn = origPreset, origAgent
		operatorDeliverFn, operatorOriginalTMUXFn = origDeliver, origTMUX
	})

	operatorHomeServer = hostOperatorTestServer
	operatorOriginalTMUXFn = func() string { return "" }
	operatorDaemonSessionFn = func(context.Context, string) (string, error) { return daemon.SessionName, nil }
	operatorFindHostFn = func(_ context.Context, server string) (string, string, error) {
		s.findCalls++
		s.lastServer = server
		return "", "", nil
	}
	operatorResolvePresetFn = func(_ context.Context, explicit, server, session, callerTMUX string) string {
		if explicit != "" || server != operatorHomeServer || session != tmux.OperatorSessionName || callerTMUX != "" {
			t.Errorf("preset lookup got (%q, %q, %q, %q)", explicit, server, session, callerTMUX)
		}
		return "demo-preset"
	}
	operatorResolveAgentFn = func(_ context.Context, root, role, fallback, preset string) (riff.ResolvedAgent, error) {
		s.lastRoot = root
		s.lastPreset = preset
		if role != riff.RoleOrchestrator || fallback != riff.DefaultRole {
			t.Errorf("agent roles = (%q, %q), want (%q, %q)", role, fallback, riff.RoleOrchestrator, riff.DefaultRole)
		}
		return riff.ResolvedAgent{Launcher: "test-agent", SkillPrefix: "/", Provider: "claude"}, nil
	}
	operatorLaunchHostFn = func(_ context.Context, server, cwd, shellCmd, daemonSession string) (tmux.WindowBirth, error) {
		s.launchCalls++
		s.lastServer = server
		s.lastCWD = cwd
		s.lastShell = shellCmd
		if daemonSession != daemon.SessionName {
			t.Errorf("daemonSession = %q, want %q", daemonSession, daemon.SessionName)
		}
		return tmux.WindowBirth{Session: tmux.OperatorSessionName, WindowID: "@5", PaneID: "%7"}, nil
	}
	operatorDeliverFn = func(_ context.Context, _ *inject.Engine, _ inject.Tmux, server, paneID, text string, opts inject.ReadyOpts) (inject.Readiness, error) {
		s.deliverCalls = append(s.deliverCalls, operatorDelivery{server: server, paneID: paneID, text: text, opts: opts})
		return inject.ReadyByEcho, s.deliverErr
	}
	return s
}

func operatorTestCmd() (*cobra.Command, *bytes.Buffer, *bytes.Buffer) {
	outBuf, errBuf := &bytes.Buffer{}, &bytes.Buffer{}
	cmd := newOperatorCmd()
	cmd.SetContext(context.Background())
	cmd.SetOut(outBuf)
	cmd.SetErr(errBuf)
	return cmd, outBuf, errBuf
}

func TestOperatorValidationUsageErrors(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "not-a-dir")
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()

	for _, tc := range []struct {
		name    string
		flag    string
		val     string
		wantMsg string
	}{
		{"bad workers", "workers", "kimi; rm -rf /", "invalid --workers"},
		{"relative dir", "dir", "rel/path", "absolute"},
		{"missing dir", "dir", "/nonexistent/rk-operator-dir-test", "does not exist"},
		{"file dir", "dir", file.Name(), "not a directory"},
		{"empty explicit dir", "dir", "", "absolute"},
		{"bad server", "server", "bad name!", "Server name"},
		{"empty explicit server", "server", "", "Server name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := stubHostOperatorSeams(t)
			operatorDaemonSessionFn = func(context.Context, string) (string, error) {
				t.Fatal("daemon probed before validation")
				return "", nil
			}
			var outBuf, errBuf bytes.Buffer
			root := newRootCmd()
			root.SetOut(&outBuf)
			root.SetErr(&errBuf)
			root.SetArgs([]string{"operator", "--" + tc.flag + "=" + tc.val})
			err := root.Execute()
			if err == nil || exitCode(err) != exitUsage {
				t.Fatalf("err = %v (exit %d), want exit 2", err, exitCode(err))
			}
			if !strings.Contains(err.Error(), tc.wantMsg) {
				t.Errorf("err = %q, want %q", err, tc.wantMsg)
			}
			if s.findCalls != 0 || s.launchCalls != 0 {
				t.Errorf("tmux calls ran before validation")
			}
		})
	}
}

func TestOperatorDaemonDownPrecondition(t *testing.T) {
	s := stubHostOperatorSeams(t)
	operatorDaemonSessionFn = func(context.Context, string) (string, error) { return "", nil }
	cmd, outBuf, errBuf := operatorTestCmd()
	err := runOperatorWithExitCode(cmd, operatorOpts{asJSON: true})
	if err == nil || exitCode(err) != 1 {
		t.Fatalf("err = %v (exit %d), want exit 1", err, exitCode(err))
	}
	if !strings.Contains(errBuf.String(), "daemon is not running") || !strings.Contains(errBuf.String(), "xk daemon start") {
		t.Errorf("stderr = %q, want daemon hint", errBuf.String())
	}
	if !strings.Contains(outBuf.String(), `"ok": false`) {
		t.Errorf("stdout = %q, want JSON error envelope", outBuf.String())
	}
	if _, statErr := os.Stat(s.dir); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("state chat dir created while daemon down: %v", statErr)
	}
}

func TestOperatorStopsWithoutGig(t *testing.T) {
	s := stubHostOperatorSeams(t)
	stubNoGig(t)
	cmd, _, _ := operatorTestCmd()
	err := runOperator(cmd, operatorOpts{})
	if err == nil || !strings.Contains(err.Error(), "gig is required for xk operator") {
		t.Fatalf("err = %v, want gig install hint", err)
	}
	if _, statErr := os.Stat(s.dir); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("chat dir created without gig: %v", statErr)
	}
}

func TestOperatorSingletonHitOmitsDirAndDoesNotSwitchClient(t *testing.T) {
	s := stubHostOperatorSeams(t)
	operatorFindHostFn = func(_ context.Context, server string) (string, string, error) {
		s.findCalls++
		return "@5", "%7", nil
	}

	// Works outside tmux, inside workspace tmux, and with -L rk-daemon.
	for _, tc := range []struct {
		name   string
		tmux   string
		server string
		asJSON bool
	}{
		{"outside tmux json", "", "", true},
		{"outside tmux human", "", "", false},
		{"with -L work", "/tmp/tmux-1000/work,123,0", "work", true},
		{"with -L rk-daemon", "/tmp/tmux-1000/rk-daemon,123,0", "rk-daemon", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			operatorOriginalTMUXFn = func() string { return tc.tmux }
			cmd, outBuf, errBuf := operatorTestCmd()
			if err := runOperatorWithExitCode(cmd, operatorOpts{server: tc.server, asJSON: tc.asJSON}); err != nil {
				t.Fatalf("err = %v", err)
			}
			if errBuf.Len() != 0 {
				t.Errorf("unexpected stderr: %q", errBuf.String())
			}
			if tc.asJSON {
				assertEnvelopeResult(t, outBuf.String(), map[string]any{
					"server":  hostOperatorTestServer,
					"window":  "@5",
					"pane":    "%7",
					"created": false,
					"url":     fmt.Sprintf("http://127.0.0.1:6123/%s/5", hostOperatorTestServer),
				})
			} else {
				want := fmt.Sprintf("Host Operator already running: window @5, pane %%7 on %s.\nOpen it: http://127.0.0.1:6123/%s/5\n", hostOperatorTestServer, hostOperatorTestServer)
				if outBuf.String() != want {
					t.Errorf("stdout = %q, want %q", outBuf.String(), want)
				}
			}
			if s.launchCalls != 0 || len(s.deliverCalls) != 0 {
				t.Errorf("singleton hit launched=%d delivered=%d", s.launchCalls, len(s.deliverCalls))
			}
			if _, statErr := os.Stat(s.dir); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("singleton hit created chat dir %q: %v", s.dir, statErr)
			}
		})
	}
}

func TestOperatorCreateDefaultStateDirAndExplicitDir(t *testing.T) {
	t.Run("default state/operator/chat cwd", func(t *testing.T) {
		s := stubHostOperatorSeams(t)
		cmd, outBuf, errBuf := operatorTestCmd()
		if err := runOperatorWithExitCode(cmd, operatorOpts{server: "work", workers: "kimi", asJSON: true}); err != nil {
			t.Fatalf("err = %v", err)
		}
		if errBuf.Len() != 0 {
			t.Errorf("unexpected stderr: %q", errBuf.String())
		}
		info, err := os.Stat(s.dir)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("chat dir stat = %v, err = %v, want 0700 dir", info, err)
		}
		if s.lastCWD != s.dir || s.lastServer != hostOperatorTestServer {
			t.Errorf("launch = (server=%q, cwd=%q), want (%q, %q)", s.lastServer, s.lastCWD, hostOperatorTestServer, s.dir)
		}
		if !strings.Contains(s.lastShell, "FAB_AGENT_WORKERS=kimi test-agent") {
			t.Errorf("shell = %q, want FAB_AGENT_WORKERS=kimi prefix", s.lastShell)
		}
		assertEnvelopeResult(t, outBuf.String(), map[string]any{
			"server":   hostOperatorTestServer,
			"window":   "@5",
			"pane":     "%7",
			"created":  true,
			"url":      fmt.Sprintf("http://127.0.0.1:6123/%s/5", hostOperatorTestServer),
			"dir":      s.dir,
			"dir_rung": "state",
		})
		if len(s.deliverCalls) != 1 {
			t.Fatalf("deliveries = %d, want 1", len(s.deliverCalls))
		}
		d := s.deliverCalls[0]
		if d.server != hostOperatorTestServer || d.paneID != "%7" || d.text != "/operator" ||
			!d.opts.WaitThroughWalls || d.opts.Deadline != operatorServerDeliverDeadline || d.opts.IsGone == nil {
			t.Errorf("delivery = %+v", d)
		}
	})

	t.Run("explicit --dir with git root", func(t *testing.T) {
		s := stubHostOperatorSeams(t)
		repo := t.TempDir()
		if out, err := exec.CommandContext(t.Context(), "git", "init", repo).CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, out)
		}
		sub := filepath.Join(repo, "sub")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		subReal, _ := filepath.EvalSymlinks(sub)
		repoReal, _ := filepath.EvalSymlinks(repo)

		cmd, outBuf, _ := operatorTestCmd()
		if err := runOperatorWithExitCode(cmd, operatorOpts{dir: subReal, asJSON: true}); err != nil {
			t.Fatalf("err = %v", err)
		}
		if s.lastCWD != subReal || s.lastRoot != repoReal {
			t.Errorf("cwd=%q root=%q, want (%q, %q)", s.lastCWD, s.lastRoot, subReal, repoReal)
		}
		assertEnvelopeResult(t, outBuf.String(), map[string]any{
			"server":   hostOperatorTestServer,
			"window":   "@5",
			"pane":     "%7",
			"created":  true,
			"url":      fmt.Sprintf("http://127.0.0.1:6123/%s/5", hostOperatorTestServer),
			"dir":      subReal,
			"dir_rung": "explicit",
		})
	})
}

func TestOperatorKickoffSelectionAndUndeliveredLine(t *testing.T) {
	t.Run("kickoff provider prefix and fallback", func(t *testing.T) {
		h := t.TempDir()
		t.Setenv("HOME", h)
		claude := riff.ResolvedAgent{Provider: "claude", SkillPrefix: "/"}
		if got := operatorKickoff(claude); got != operatorKickoffFallback {
			t.Errorf("no skill placed = %q, want fallback", got)
		}
		placeOperatorSkill(t, perCLIPath(h, filepath.Join(h, ".claude", "skills")), operatorSkillContent(true))
		if got := operatorKickoff(claude); got != "/operator" {
			t.Errorf("owned claude skill = %q, want /operator", got)
		}
		codex := riff.ResolvedAgent{Provider: "codex", SkillPrefix: "$"}
		placeOperatorSkill(t, operatorSkillNeutralPath(h), operatorSkillContent(false))
		if got := operatorKickoff(codex); got != "$operator" {
			t.Errorf("owned codex skill = %q, want $operator", got)
		}
		placeOperatorSkill(t, perCLIPath(h, filepath.Join(h, ".claude", "skills")), "---\nname: operator\n---\nuser owned\n")
		if got := operatorKickoff(claude); got != operatorKickoffFallback {
			t.Errorf("unowned skill = %q, want fallback", got)
		}
	})

	t.Run("undelivered kickoff prints stderr marker and exits 0", func(t *testing.T) {
		s := stubHostOperatorSeams(t)
		s.deliverErr = inject.ErrNotReady
		cmd, outBuf, errBuf := operatorTestCmd()
		if err := runOperatorWithExitCode(cmd, operatorOpts{asJSON: true}); err != nil {
			t.Fatalf("err = %v, want 0", err)
		}
		line := fmt.Sprintf("kickoff: undelivered reason=timeout prompt=%q dir=%q\n", "/operator", s.dir)
		if !strings.HasSuffix(errBuf.String(), line) {
			t.Errorf("stderr = %q, want suffix %q", errBuf.String(), line)
		}
		var doc struct {
			OK bool `json:"ok"`
		}
		if err := json.Unmarshal(outBuf.Bytes(), &doc); err != nil || !doc.OK {
			t.Errorf("stdout = %q, want single JSON receipt", outBuf.String())
		}
	})
}

func TestOperatorKickoffLoadsScreenFacts(t *testing.T) {
	stubHostOperatorSeams(t)
	promptscan.ClearComposerGlyphs()
	t.Cleanup(func() {
		facts, err := gigfacts.Parse(gigfactstest.ClisFullT(t))
		if err != nil {
			t.Fatal(err)
		}
		applyGigFacts(facts)
	})
	deliver := operatorDeliverFn
	operatorDeliverFn = func(ctx context.Context, e *inject.Engine, tm inject.Tmux, server, pane, prompt string, opts inject.ReadyOpts) (inject.Readiness, error) {
		if !promptscan.ScanComposerAtCursor("❯ \n", 0, 0).Found {
			t.Error("kickoff delivered without gig's composer facts applied")
		}
		return deliver(ctx, e, tm, server, pane, prompt, opts)
	}
	cmd, _, _ := operatorTestCmd()
	if err := runOperatorWithExitCode(cmd, operatorOpts{asJSON: true}); err != nil {
		t.Fatalf("err = %v", err)
	}
}

func TestOperatorConcurrentSingletonConvergence(t *testing.T) {
	s := stubHostOperatorSeams(t)
	var present atomic.Bool
	var launches atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})

	operatorFindHostFn = func(context.Context, string) (string, string, error) {
		if present.Load() {
			return "@5", "%7", nil
		}
		return "", "", nil
	}
	operatorLaunchHostFn = func(context.Context, string, string, string, string) (tmux.WindowBirth, error) {
		if launches.Add(1) == 1 {
			close(entered)
			<-release
		}
		present.Store(true)
		return tmux.WindowBirth{Session: tmux.OperatorSessionName, WindowID: "@5", PaneID: "%7"}, nil
	}

	type res struct {
		created bool
		window  string
		pane    string
		server  string
		err     error
	}
	results := make(chan res, 2)
	var wg sync.WaitGroup
	for _, ws := range []string{"", "work"} {
		wg.Add(1)
		go func(workspace string) {
			defer wg.Done()
			cmd, outBuf, _ := operatorTestCmd()
			err := runOperatorWithExitCode(cmd, operatorOpts{server: workspace, asJSON: true})
			var env struct {
				Result operatorReceipt `json:"result"`
			}
			if err == nil {
				_ = json.Unmarshal(outBuf.Bytes(), &env)
			}
			results <- res{
				created: env.Result.Created,
				window:  env.Result.Window,
				pane:    env.Result.Pane,
				server:  env.Result.Server,
				err:     err,
			}
		}(ws)
	}
	<-entered
	close(release)
	wg.Wait()
	close(results)

	createdCount := 0
	for r := range results {
		if r.err != nil {
			t.Fatalf("concurrent run err = %v", r.err)
		}
		if r.server != hostOperatorTestServer || r.window != "@5" || r.pane != "%7" {
			t.Errorf("unexpected receipt: %+v", r)
		}
		if r.created {
			createdCount++
		}
	}
	if launches.Load() != 1 || createdCount != 1 || len(s.deliverCalls) != 1 {
		t.Errorf("launches=%d created=%d deliveries=%d, want 1/1/1", launches.Load(), createdCount, len(s.deliverCalls))
	}
}

func TestOperatorTmuxFailuresExit3(t *testing.T) {
	t.Run("find failure", func(t *testing.T) {
		stubHostOperatorSeams(t)
		operatorFindHostFn = func(context.Context, string) (string, string, error) {
			return "", "", errors.New("tmux failed")
		}
		cmd, _, errBuf := operatorTestCmd()
		err := runOperatorWithExitCode(cmd, operatorOpts{asJSON: true})
		if exitCode(err) != 3 || !strings.Contains(errBuf.String(), "tmux failed") {
			t.Fatalf("err=%v exit=%d stderr=%q", err, exitCode(err), errBuf.String())
		}
	})

	t.Run("daemon probe failure", func(t *testing.T) {
		stubHostOperatorSeams(t)
		bin := t.TempDir()
		script := "#!/bin/sh\nprintf '%s\\n' \"protocol version mismatch\" >&2\nexit 1\n"
		if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		operatorDaemonSessionFn = daemon.ProbeRunningSession
		cmd, _, errBuf := operatorTestCmd()
		err := runOperatorWithExitCode(cmd, operatorOpts{asJSON: true})
		if exitCode(err) != 3 || !strings.Contains(errBuf.String(), "protocol version mismatch") {
			t.Fatalf("err=%v exit=%d stderr=%q", err, exitCode(err), errBuf.String())
		}
	})
}

func TestOperatorDaemonStopsDuringLaunchAndRoleMisdirect(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux unavailable")
	}

	startTestDaemon := func(t *testing.T) (string, string) {
		t.Helper()
		root, err := os.MkdirTemp("/tmp", "rk-op-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(root) })
		t.Setenv("TMUX_TMPDIR", root)
		if err := os.Mkdir(tmux.SocketDir(), 0o700); err != nil {
			t.Fatal(err)
		}
		srv := fmt.Sprintf("rk-op-%d-%d", os.Getpid(), time.Now().UnixNano())
		if err := tmux.Run(t.Context(), []string{"-L", srv, "new-session", "-d", "-s", daemon.SessionName}, tmux.RunOpts{}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			t.Setenv("TMUX_TMPDIR", root)
			_ = tmux.Run(context.Background(), []string{"-N", "-L", srv, "kill-server"}, tmux.RunOpts{})
		})
		return srv, root
	}

	t.Run("rejects launch when role lands on another window", func(t *testing.T) {
		stubHostOperatorSeams(t)
		srv, root := startTestDaemon(t)
		t.Setenv("TMUX_TMPDIR", root)
		operatorHomeServer, operatorDaemonSessionFn = srv, daemon.ProbeRunningSession
		operatorFindHostFn, operatorLaunchHostFn = tmux.FindHostOperatorWindow, tmux.LaunchHostOperatorWindow
		operatorResolveAgentFn = func(context.Context, string, string, string, string) (riff.ResolvedAgent, error) {
			return riff.ResolvedAgent{Launcher: "sleep 30"}, nil
		}
		hook := "new-window -t =_rk-operator: -n notes 'sleep 30'"
		if err := tmux.Run(t.Context(), []string{"-N", "-L", srv, "set-hook", "-g", "after-new-session", hook}, tmux.RunOpts{}); err != nil {
			t.Fatal(err)
		}
		cmd, _, errBuf := operatorTestCmd()
		err := runOperatorWithExitCode(cmd, operatorOpts{asJSON: true})
		if exitCode(err) != 3 || !strings.Contains(errBuf.String(), "operator role missing from window") {
			t.Fatalf("err=%v exit=%d stderr=%q", err, exitCode(err), errBuf.String())
		}
		if w, _, err := tmux.FindHostOperatorWindow(t.Context(), srv); err != nil || w != "" {
			t.Fatalf("failed launch left window %q: %v", w, err)
		}
	})

	t.Run("distinct XDG_STATE_HOME processes converge on singleton", func(t *testing.T) {
		srv, root := startTestDaemon(t)
		var receipts [2]operatorReceipt
		for i := range receipts {
			stubHostOperatorSeams(t)
			t.Setenv("TMUX_TMPDIR", root)
			operatorHomeServer, operatorDaemonSessionFn = srv, daemon.ProbeRunningSession
			operatorFindHostFn, operatorLaunchHostFn = tmux.FindHostOperatorWindow, tmux.LaunchHostOperatorWindow
			operatorResolveAgentFn = func(context.Context, string, string, string, string) (riff.ResolvedAgent, error) {
				return riff.ResolvedAgent{Launcher: "sleep 30"}, nil
			}
			cmd, outBuf, _ := operatorTestCmd()
			if err := runOperatorWithExitCode(cmd, operatorOpts{asJSON: true}); err != nil {
				t.Fatalf("run %d err = %v", i, err)
			}
			var env struct {
				Result operatorReceipt `json:"result"`
			}
			if err := json.Unmarshal(outBuf.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
			receipts[i] = env.Result
		}
		if !receipts[0].Created || receipts[1].Created || receipts[0].Window != receipts[1].Window || receipts[0].Pane != receipts[1].Pane {
			t.Fatalf("receipts = %+v, want create then hit on same window/pane", receipts)
		}
	})

	_ = filelock.Exclusive
}

func TestOperatorJSONPreconditionEnvelope(t *testing.T) {
	if os.Getenv("RK_OPERATOR_SUBPROC") == "1" {
		executeWithArgs([]string{"operator", "--json"})
		os.Exit(0)
	}
	sockDir, err := os.MkdirTemp("/tmp", "rk-op-env-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	cmd := exec.Command(os.Args[0], "-test.run", "^TestOperatorJSONPreconditionEnvelope$")
	env := []string{"RK_OPERATOR_SUBPROC=1", "TMUX_TMPDIR=" + sockDir}
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "TMUX_PANE=") || strings.HasPrefix(kv, "TMUX_TMPDIR=") {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Fatalf("exit = %v, want exit 1 (stdout=%q stderr=%q)", err, stdout.String(), stderr.String())
	}
	var doc struct {
		OK    bool `json:"ok"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if jsonErr := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &doc); jsonErr != nil {
		t.Fatalf("stdout not valid JSON: %v (%q)", jsonErr, stdout.String())
	}
	if doc.OK || doc.Error.Code != "operational" || !strings.Contains(doc.Error.Message, "daemon is not running") {
		t.Errorf("envelope = %q, want operational daemon-not-running error", stdout.String())
	}
}
