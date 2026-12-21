package gigfacts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"hexokit/internal/gigfacts/gigfactstest"
	"hexokit/internal/gigsettings"
	"hexokit/internal/testutil"
)

func TestParseCLIMetadataV07(t *testing.T) {
	facts := fixtureFacts(t)
	claude, ok := facts.CLI("claude")
	if !ok {
		t.Fatal("claude missing from fixture")
	}
	if claude.Verified != "2.1.352" {
		t.Errorf("claude.Verified = %q, want 2.1.352", claude.Verified)
	}
	if claude.Meta.DisplayName != "Claude Code" || claude.Meta.Icon != "claude" || !strings.HasPrefix(claude.Meta.Homepage, "https://") {
		t.Errorf("claude.Meta = %+v", claude.Meta)
	}
	if claude.Home.Env != "CLAUDE_CONFIG_DIR" || claude.Home.Default != "~/.claude" {
		t.Errorf("claude.Home = %+v", claude.Home)
	}
	if !reflect.DeepEqual(claude.Auth.Login, []string{"claude", "auth", "login"}) {
		t.Errorf("claude.Auth.Login = %v", claude.Auth.Login)
	}
	if len(claude.Auth.Check.Files) == 0 || len(claude.Auth.Check.Env) == 0 || len(claude.Auth.Check.Argv) == 0 {
		t.Errorf("claude.Auth.Check = %+v", claude.Auth.Check)
	}
	if len(claude.Install.Methods) != 2 || claude.Install.Methods[0].Manager != "brew" {
		t.Errorf("claude.Install.Methods = %+v", claude.Install.Methods)
	}
	if claude.Install.ACPAdapter == nil || claude.Install.ACPAdapter.Binary != "claude-agent-acp" || len(claude.Install.ACPAdapter.Methods) != 1 {
		t.Errorf("claude.Install.ACPAdapter = %+v", claude.Install.ACPAdapter)
	}
	if !claude.Can.ACP || !reflect.DeepEqual(claude.Can.Approval, []string{"bypass", "ask", "plan"}) {
		t.Errorf("claude.Can = %+v", claude.Can)
	}
}

func TestCacheVersion5RefusedAndVersion6RoundTrips(t *testing.T) {
	isolateState(t)
	testutil.GigOnPath(t, testutil.GigStub{})

	facts, err := Load(context.Background())
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(facts.CLIs) == 0 {
		t.Fatal("expected CLIs from Load")
	}

	path, err := CachePath()
	if err != nil {
		t.Fatalf("CachePath: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read cache: %v", err)
	}
	if !strings.Contains(string(raw), `"cache":`+strconv.Itoa(cacheVersion)) {
		t.Fatalf("cache missing version %d: %s", cacheVersion, raw)
	}

	// Version 5 lacks meta/home/auth/install/can.approval/can.acp and must be refused.
	v5 := strings.Replace(string(raw), `"cache":`+strconv.Itoa(cacheVersion), `"cache":5`, 1)
	if err := os.WriteFile(path, []byte(v5), 0o644); err != nil {
		t.Fatalf("write v5 cache: %v", err)
	}
	if _, err := ReadCache(); !errors.Is(err, ErrCacheUnusable) {
		t.Fatalf("ReadCache v5 err = %v, want ErrCacheUnusable", err)
	}
	if _, err := LoadCache(); !errors.Is(err, ErrCacheUnusable) {
		t.Fatalf("LoadCache v5 err = %v, want ErrCacheUnusable", err)
	}

	// Rewriting via Load restores v6 with full metadata intact.
	reloaded, err := Load(context.Background())
	if err != nil {
		t.Fatalf("reload after v5: %v", err)
	}
	cached, err := ReadCache()
	if err != nil {
		t.Fatalf("ReadCache v6: %v", err)
	}
	claudeCached, _ := cached.CLI("claude")
	claudeReloaded, _ := reloaded.CLI("claude")
	if claudeCached.Verified != claudeReloaded.Verified ||
		!reflect.DeepEqual(claudeCached.Meta, claudeReloaded.Meta) ||
		!reflect.DeepEqual(claudeCached.Home, claudeReloaded.Home) ||
		!reflect.DeepEqual(claudeCached.Auth, claudeReloaded.Auth) ||
		!reflect.DeepEqual(claudeCached.Install, claudeReloaded.Install) ||
		!reflect.DeepEqual(claudeCached.Can, claudeReloaded.Can) {
		t.Errorf("v6 cache round-trip mismatch:\ngot:  %+v\nwant: %+v", claudeCached, claudeReloaded)
	}
}

func TestParseClosedSetTypes(t *testing.T) {
	for _, s := range []AuthStatusValue{AuthReady, AuthUnauthenticated, AuthNotInstalled, AuthUnknown} {
		got, ok := ParseAuthStatus(string(s))
		if !ok || got != s {
			t.Errorf("ParseAuthStatus(%q) = (%q, %v)", s, got, ok)
		}
	}
	if _, ok := ParseAuthStatus("bogus"); ok {
		t.Error("ParseAuthStatus accepted bogus")
	}

	for _, a := range []CLIAction{CLIActionInstall, CLIActionUpgrade} {
		got, ok := ParseCLIAction(string(a))
		if !ok || got != a {
			t.Errorf("ParseCLIAction(%q) = (%q, %v)", a, got, ok)
		}
	}
	if _, ok := ParseCLIAction("rm"); ok {
		t.Error("ParseCLIAction accepted rm")
	}

	for _, tgt := range []CLITarget{CLITargetCLI, CLITargetACP} {
		got, ok := ParseCLITarget(string(tgt))
		if !ok || got != tgt {
			t.Errorf("ParseCLITarget(%q) = (%q, %v)", tgt, got, ok)
		}
	}
	if _, ok := ParseCLITarget("mcp"); ok {
		t.Error("ParseCLITarget accepted mcp")
	}
}

func TestAuthStatus(t *testing.T) {
	t.Run("decodes rows, normalizes unknown status, and preserves warnings", func(t *testing.T) {
		payload := testutil.GigResult([]map[string]any{
			{"cli": "claude", "installed": true, "status": "ready", "method": "file", "login": []string{"claude", "auth", "login"}},
			{"cli": "codex", "installed": true, "status": "unauthenticated", "login": []string{"codex", "login"}},
			{"cli": "pi", "installed": true, "status": "future_state"},
		}, "probe note")
		testutil.GigScriptOnPath(t, []testutil.GigRule{
			{Match: "auth status --json", Stdout: payload},
		})
		rows, warnings, err := AuthStatus(context.Background())
		if err != nil {
			t.Fatalf("AuthStatus: %v", err)
		}
		if len(rows) != 3 {
			t.Fatalf("len(rows) = %d, want 3", len(rows))
		}
		if rows[0].Status != AuthReady || rows[0].Method != "file" {
			t.Errorf("row[0] = %+v", rows[0])
		}
		if rows[1].Status != AuthUnauthenticated || !reflect.DeepEqual(rows[1].Login, []string{"codex", "login"}) {
			t.Errorf("row[1] = %+v", rows[1])
		}
		if rows[2].Status != AuthUnknown {
			t.Errorf("row[2].Status = %q, want AuthUnknown", rows[2].Status)
		}
		if !reflect.DeepEqual(warnings, []string{"probe note"}) {
			t.Errorf("warnings = %v", warnings)
		}
	})

	t.Run("rejects null result", func(t *testing.T) {
		testutil.GigScriptOnPath(t, []testutil.GigRule{
			{Match: "auth status --json", Stdout: `{"schema":1,"result":null}`},
		})
		_, _, err := AuthStatus(context.Background())
		var un *gigsettings.UnavailableError
		if !errors.As(err, &un) {
			t.Fatalf("err = %v, want *gigsettings.UnavailableError", err)
		}
	})

	t.Run("missing gig returns ErrNotInstalled", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, _, err := AuthStatus(context.Background())
		if !errors.Is(err, gigsettings.ErrNotInstalled) {
			t.Fatalf("err = %v, want ErrNotInstalled", err)
		}
	})
}

func TestCLIInstallAndUpgrade(t *testing.T) {
	t.Run("validation errors reject bad cli or method without exec", func(t *testing.T) {
		_, log := testutil.GigScriptOnPath(t, nil)
		for _, tc := range []struct{ cli, method string }{
			{"", ""},
			{"--flag", ""},
			{"codex; rm -rf", ""},
			{"codex", "--bad"},
			{"codex", "brew;id"},
		} {
			_, _, err := CLIInstall(context.Background(), tc.cli, tc.method, false, false)
			var ve *gigsettings.ValidationError
			if !errors.As(err, &ve) {
				t.Errorf("CLIInstall(%q, %q) err = %v, want *ValidationError", tc.cli, tc.method, err)
			}
			_, _, uerr := CLIUpgrade(context.Background(), tc.cli, tc.method, false, false)
			if !errors.As(uerr, &ve) {
				t.Errorf("CLIUpgrade(%q, %q) err = %v, want *ValidationError", tc.cli, tc.method, uerr)
			}
		}
		if calls := testutil.ReadGigCalls(t, log); len(calls) != 0 {
			t.Errorf("expected 0 gig calls, got %+v", calls)
		}
	})

	t.Run("dry-run install and live upgrade build expected argv and decode result", func(t *testing.T) {
		_, log := testutil.GigOnPath(t, testutil.GigStub{})
		res, _, err := CLIInstall(context.Background(), "claude", "npm", true, true)
		if err != nil {
			t.Fatalf("CLIInstall dry-run: %v", err)
		}
		if res.CLI != "claude" || res.Target != CLITargetACP || res.Action != CLIActionInstall || res.Manager != "npm" || !res.DryRun {
			t.Errorf("dry-run res = %+v", res)
		}

		res2, _, err := CLIUpgrade(context.Background(), "codex", "brew", false, false)
		if err != nil {
			t.Fatalf("CLIUpgrade live: %v", err)
		}
		if res2.CLI != "codex" || res2.Target != CLITargetCLI || res2.Action != CLIActionUpgrade || res2.Manager != "brew" || res2.DryRun {
			t.Errorf("live res = %+v", res2)
		}

		calls := testutil.ReadGigCalls(t, log)
		if len(calls) != 2 {
			t.Fatalf("calls = %d, want 2", len(calls))
		}
		if !reflect.DeepEqual(calls[0].Argv, []string{"clis", "install", "claude", "--method", "npm", "--acp", "--dry-run", "--json"}) {
			t.Errorf("call[0].Argv = %v", calls[0].Argv)
		}
		if !reflect.DeepEqual(calls[1].Argv, []string{"clis", "upgrade", "codex", "--method", "brew", "--json"}) {
			t.Errorf("call[1].Argv = %v", calls[1].Argv)
		}
	})

	t.Run("live non-zero package-manager exit with structured result returns result and nil error", func(t *testing.T) {
		exitCode := 1
		testutil.GigOnPath(t, testutil.GigStub{
			CLIActions: map[string]testutil.GigCLIAction{
				"install:codex": {
					Manager:  "brew",
					Argv:     []string{"brew", "install", "--cask", "codex"},
					ExitCode: &exitCode,
					Error:    "brew exited with status 1",
					Exit:     1,
				},
			},
		})
		res, _, err := CLIInstall(context.Background(), "codex", "brew", false, false)
		if err != nil {
			t.Fatalf("expected structured result with err == nil, got %v", err)
		}
		if res.ExitCode == nil || *res.ExitCode != 1 || res.Error != "brew exited with status 1" || res.Manager != "brew" {
			t.Errorf("res = %+v", res)
		}
	})

	t.Run("gig refusal envelope returns RefusedError", func(t *testing.T) {
		testutil.GigOnPath(t, testutil.GigStub{
			CLIActions: map[string]testutil.GigCLIAction{
				"install:agy:acp": {Exit: 1, Message: `agy has no separate ACP adapter`},
			},
		})
		_, _, err := CLIInstall(context.Background(), "agy", "", true, false)
		var re *gigsettings.RefusedError
		if !errors.As(err, &re) || !strings.Contains(re.Message, "no separate ACP adapter") {
			t.Fatalf("err = %v, want *RefusedError", err)
		}
	})

	t.Run("exit 2 returns UsageError", func(t *testing.T) {
		testutil.GigScriptOnPath(t, []testutil.GigRule{
			{Match: "clis install", Stdout: testutil.GigRefusal("usage", "bad flag"), Stderr: "bad flag", Exit: 2},
		})
		_, _, err := CLIInstall(context.Background(), "codex", "", false, false)
		var ue *gigsettings.UsageError
		if !errors.As(err, &ue) {
			t.Fatalf("err = %v, want *UsageError", err)
		}
	})

	t.Run("missing gig returns ErrNotInstalled", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, _, err := CLIInstall(context.Background(), "codex", "", false, false)
		if !errors.Is(err, gigsettings.ErrNotInstalled) {
			t.Fatalf("err = %v, want ErrNotInstalled", err)
		}
	})

	t.Run("context timeout returns UnavailableError", func(t *testing.T) {
		testutil.GigScriptOnPath(t, []testutil.GigRule{
			{Match: "clis install", Hang: true},
		})
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, _, err := CLIInstall(ctx, "codex", "", false, true)
		var un *gigsettings.UnavailableError
		if !errors.As(err, &un) || !strings.Contains(un.Msg, "timed out") {
			t.Fatalf("err = %v, want *UnavailableError with timed out", err)
		}
	})

	t.Run("testdata/gig script answers auth status and clis install/upgrade", func(t *testing.T) {
		t.Setenv("PATH", filepath.Dir(gigfactstest.Path()))
		rows, _, err := AuthStatus(context.Background())
		if err != nil || len(rows) != 7 {
			t.Fatalf("testdata/gig AuthStatus = (%d rows, %v)", len(rows), err)
		}
		res, _, err := CLIInstall(context.Background(), "claude", "npm", true, true)
		if err != nil || res.Binary != "claude-agent-acp" || res.Target != CLITargetACP {
			t.Fatalf("testdata/gig CLIInstall = (%+v, %v)", res, err)
		}
	})
}
