package gigfacts

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"hexokit/internal/gigsettings"
	"hexokit/internal/testutil"
)

func TestParseMCPStatusState(t *testing.T) {
	for _, s := range []MCPStatusState{
		MCPStateCurrent,
		MCPStateStale,
		MCPStateDangling,
		MCPStateMissing,
		MCPStateUnreadable,
		MCPStateUnknown,
	} {
		got, ok := ParseMCPStatusState(string(s))
		if !ok || got != s {
			t.Errorf("ParseMCPStatusState(%q) = (%q, %v)", s, got, ok)
		}
	}
	if _, ok := ParseMCPStatusState("bogus"); ok {
		t.Error("ParseMCPStatusState accepted bogus")
	}
}

func TestMCPList(t *testing.T) {
	t.Run("decodes rows and normalizes nil servers", func(t *testing.T) {
		payload := testutil.GigResult([]map[string]any{
			{
				"cli":       "claude",
				"installed": true,
				"installer": "json-map",
				"path":      "~/.claude.json",
				"project":   ".mcp.json",
				"key":       "mcpServers",
				"found":     true,
				"servers": []map[string]any{
					{
						"name":      "linear",
						"transport": "stdio",
						"owner":     "hexokit",
						"command":   []string{"npx", "-y", "linear-mcp"},
						"env_keys":  []string{"LINEAR_API_KEY"},
					},
				},
			},
			{
				"cli":       "codex",
				"installed": false,
				"installer": "toml-table",
				"path":      "~/.codex/config.toml",
				"key":       "mcp_servers",
				"found":     false,
				"servers":   nil,
			},
		}, "mcp ls note")
		testutil.GigOnPath(t, testutil.GigStub{MCPList: payload})

		rows, warnings, err := MCPList(context.Background())
		if err != nil {
			t.Fatalf("MCPList: %v", err)
		}
		if len(rows) != 2 {
			t.Fatalf("len(rows) = %d, want 2", len(rows))
		}
		if rows[0].Servers[0].Owner != "hexokit" || !reflect.DeepEqual(rows[0].Servers[0].EnvKeys, []string{"LINEAR_API_KEY"}) {
			t.Errorf("row[0].Servers[0] = %+v", rows[0].Servers[0])
		}
		if rows[1].Servers == nil || len(rows[1].Servers) != 0 {
			t.Errorf("row[1].Servers = %#v, want empty non-nil slice", rows[1].Servers)
		}
		if !reflect.DeepEqual(warnings, []string{"mcp ls note"}) {
			t.Errorf("warnings = %v", warnings)
		}
	})

	t.Run("missing gig returns ErrNotInstalled", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, _, err := MCPList(context.Background())
		if !errors.Is(err, gigsettings.ErrNotInstalled) {
			t.Fatalf("err = %v, want ErrNotInstalled", err)
		}
	})
}

func TestMCPStatus(t *testing.T) {
	t.Run("decodes exit-0 and exit-1 stale/dangling envelopes with nullable runnable", func(t *testing.T) {
		payload := testutil.GigResult([]map[string]any{
			{
				"cli":      "claude",
				"tool":     "hexokit",
				"server":   "linear",
				"path":     "~/.claude.json",
				"present":  true,
				"current":  false,
				"runnable": false,
				"state":    "stale",
				"detail":   "spec differs from mcp.d/hexokit.yaml",
			},
			{
				"cli":      "codex",
				"tool":     "hexokit",
				"server":   "remote",
				"path":     "~/.codex/config.toml",
				"present":  true,
				"current":  true,
				"runnable": nil,
				"state":    "future_state",
			},
		}, "stale entry detected")
		testutil.GigOnPath(t, testutil.GigStub{MCPStatus: payload, MCPStatusExit: 1})

		rows, warnings, err := MCPStatus(context.Background())
		if err != nil {
			t.Fatalf("MCPStatus(exit 1 with valid result): %v", err)
		}
		if len(rows) != 2 {
			t.Fatalf("len(rows) = %d, want 2", len(rows))
		}
		if rows[0].State != MCPStateStale || rows[0].Runnable == nil || *rows[0].Runnable != false {
			t.Errorf("row[0] = %+v", rows[0])
		}
		if rows[1].State != MCPStateUnknown || rows[1].Runnable != nil {
			t.Errorf("row[1] = %+v", rows[1])
		}
		if !reflect.DeepEqual(warnings, []string{"stale entry detected"}) {
			t.Errorf("warnings = %v", warnings)
		}
	})

	t.Run("exit 1 without JSON envelope returns UnavailableError", func(t *testing.T) {
		testutil.GigOnPath(t, testutil.GigStub{MCPStatusExit: 1})
		_, _, err := MCPStatus(context.Background())
		var un *gigsettings.UnavailableError
		if !errors.As(err, &un) {
			t.Fatalf("err = %v, want *UnavailableError", err)
		}
	})
}

func TestMCPInstall_ValidationAndArgv(t *testing.T) {
	t.Run("rejects invalid inputs before invoking gig", func(t *testing.T) {
		_, log := testutil.GigOnPath(t, testutil.GigStub{})
		cases := []struct {
			name string
			opts MCPInstallOptions
		}{
			{"reserved tool user", MCPInstallOptions{By: "user", Name: "linear", Argv: []string{"npx", "linear"}}},
			{"bad tool id", MCPInstallOptions{By: "--flag", Name: "linear", Argv: []string{"npx"}}},
			{"empty server name", MCPInstallOptions{Name: "", Argv: []string{"npx"}}},
			{"leading hyphen server name", MCPInstallOptions{Name: "-linear", Argv: []string{"npx"}}},
			{"bad cli name", MCPInstallOptions{Name: "linear", CLIs: []string{"claude;rm"}, Argv: []string{"npx"}}},
			{"neither argv nor url", MCPInstallOptions{Name: "linear"}},
			{"both argv and url", MCPInstallOptions{Name: "linear", Argv: []string{"npx"}, URL: "https://mcp.example.com"}},
			{"empty argv[0]", MCPInstallOptions{Name: "linear", Argv: []string{"   "}}},
			{"control char in argv", MCPInstallOptions{Name: "linear", Argv: []string{"npx", "bad\narg"}}},
			{"env with url", MCPInstallOptions{Name: "remote", URL: "https://mcp.example.com", Env: map[string]string{"FOO": "$FOO"}}},
			{"non-http url", MCPInstallOptions{Name: "remote", URL: "file:///etc/passwd"}},
			{"missing url host", MCPInstallOptions{Name: "remote", URL: "https://"}},
			{"whitespace in url", MCPInstallOptions{Name: "remote", URL: "https://mcp.example.com/a b"}},
			{"bad env key", MCPInstallOptions{Name: "linear", Argv: []string{"npx"}, Env: map[string]string{"BAD-KEY": "$FOO"}}},
			{"literal secret env value", MCPInstallOptions{Name: "linear", Argv: []string{"npx"}, Env: map[string]string{"LINEAR_API_KEY": "sk-live-secret"}}},
			{"braced env ref rejected", MCPInstallOptions{Name: "linear", Argv: []string{"npx"}, Env: map[string]string{"FOO": "${FOO}"}}},
			{"empty env value rejected", MCPInstallOptions{Name: "linear", Argv: []string{"npx"}, Env: map[string]string{"FOO": ""}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				_, _, err := MCPInstall(context.Background(), tc.opts)
				var ve *gigsettings.ValidationError
				if !errors.As(err, &ve) {
					t.Errorf("err = %v, want *ValidationError", err)
				}
			})
		}
		if calls := testutil.ReadGigCalls(t, log); len(calls) != 0 {
			t.Errorf("gig was called on validation failures: %+v", calls)
		}
	})

	t.Run("stdio install sorts env keys and places --json before --", func(t *testing.T) {
		_, log := testutil.GigOnPath(t, testutil.GigStub{})
		res, _, err := MCPInstall(context.Background(), MCPInstallOptions{
			Name:   "linear",
			CLIs:   []string{"claude", "codex"},
			DryRun: true,
			Env: map[string]string{
				"Z_KEY": "$Z_KEY",
				"DEBUG": "1",
				"FLAG":  "true",
				"OFF":   "0",
				"FALSE": "false",
			},
			Argv: []string{"npx", "-y", "linear-mcp"},
		})
		if err != nil {
			t.Fatalf("MCPInstall: %v", err)
		}
		if res.By != "hexokit" || res.Name != "linear" || !res.DryRun || res.Spec.Transport != "stdio" {
			t.Errorf("res = %+v", res)
		}
		calls := testutil.ReadGigCalls(t, log)
		wantArgv := []string{
			"mcp", "install", "--by", "hexokit", "linear",
			"--cli", "claude", "--cli", "codex",
			"--dry-run",
			"--env", "DEBUG=1",
			"--env", "FALSE=false",
			"--env", "FLAG=true",
			"--env", "OFF=0",
			"--env", "Z_KEY=$Z_KEY",
			"--json", "--", "npx", "-y", "linear-mcp",
		}
		if len(calls) != 1 || !reflect.DeepEqual(calls[0].Argv, wantArgv) {
			t.Fatalf("argv = %v\nwant   %v", calls[0].Argv, wantArgv)
		}
	})

	t.Run("http url install builds expected argv", func(t *testing.T) {
		_, log := testutil.GigOnPath(t, testutil.GigStub{})
		res, _, err := MCPInstall(context.Background(), MCPInstallOptions{
			Name: "remote",
			URL:  "https://mcp.example.com/sse",
		})
		if err != nil {
			t.Fatalf("MCPInstall(url): %v", err)
		}
		if res.Spec.Transport != "http" || res.Spec.URL != "https://mcp.example.com/sse" {
			t.Errorf("res.Spec = %+v", res.Spec)
		}
		calls := testutil.ReadGigCalls(t, log)
		wantArgv := []string{"mcp", "install", "--by", "hexokit", "remote", "--json", "--url", "https://mcp.example.com/sse"}
		if len(calls) != 1 || !reflect.DeepEqual(calls[0].Argv, wantArgv) {
			t.Fatalf("argv = %v, want %v", calls[0].Argv, wantArgv)
		}
	})

	t.Run("gig refusal envelope returns RefusedError", func(t *testing.T) {
		testutil.GigOnPath(t, testutil.GigStub{
			MCPInstall:     testutil.GigRefusal("operational", `server "linear" is user-owned`),
			MCPInstallExit: 1,
		})
		_, _, err := MCPInstall(context.Background(), MCPInstallOptions{Name: "linear", Argv: []string{"npx", "linear"}})
		var re *gigsettings.RefusedError
		if !errors.As(err, &re) || !strings.Contains(re.Message, "user-owned") {
			t.Fatalf("err = %v, want *RefusedError", err)
		}
	})

	t.Run("timeout returns UnavailableError", func(t *testing.T) {
		testutil.GigScriptOnPath(t, []testutil.GigRule{{Match: "mcp install", Hang: true}})
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, _, err := MCPInstall(ctx, MCPInstallOptions{Name: "linear", Argv: []string{"npx", "linear"}})
		var un *gigsettings.UnavailableError
		if !errors.As(err, &un) || !strings.Contains(un.Msg, "timed out") {
			t.Fatalf("err = %v, want *UnavailableError with timed out", err)
		}
	})
}

func TestMCPRemove(t *testing.T) {
	t.Run("rejects user tool or invalid server/cli before exec", func(t *testing.T) {
		_, log := testutil.GigOnPath(t, testutil.GigStub{})
		for _, opts := range []MCPRemoveOptions{
			{By: "user", Name: "linear"},
			{Name: "-bad"},
			{Name: "linear", CLIs: []string{"--bad"}},
		} {
			_, _, err := MCPRemove(context.Background(), opts)
			var ve *gigsettings.ValidationError
			if !errors.As(err, &ve) {
				t.Errorf("MCPRemove(%+v) err = %v, want *ValidationError", opts, err)
			}
		}
		if calls := testutil.ReadGigCalls(t, log); len(calls) != 0 {
			t.Errorf("gig called on validation errors: %+v", calls)
		}
	})

	t.Run("removes named server or all servers for tool", func(t *testing.T) {
		_, log := testutil.GigOnPath(t, testutil.GigStub{})
		res, _, err := MCPRemove(context.Background(), MCPRemoveOptions{
			Name:   "linear",
			CLIs:   []string{"claude"},
			DryRun: true,
		})
		if err != nil {
			t.Fatalf("MCPRemove: %v", err)
		}
		if res.By != "hexokit" || res.Name != "linear" || !res.DryRun || res.RecordRemoved {
			t.Errorf("res = %+v", res)
		}

		resAll, _, err := MCPRemove(context.Background(), MCPRemoveOptions{})
		if err != nil {
			t.Fatalf("MCPRemove(all): %v", err)
		}
		if !resAll.RecordRemoved {
			t.Errorf("expected RecordRemoved=true, got %+v", resAll)
		}

		calls := testutil.ReadGigCalls(t, log)
		if len(calls) != 2 {
			t.Fatalf("calls = %d, want 2", len(calls))
		}
		if !reflect.DeepEqual(calls[0].Argv, []string{"mcp", "rm", "--by", "hexokit", "linear", "--cli", "claude", "--dry-run", "--json"}) {
			t.Errorf("call[0] = %v", calls[0].Argv)
		}
		if !reflect.DeepEqual(calls[1].Argv, []string{"mcp", "rm", "--by", "hexokit", "--json"}) {
			t.Errorf("call[1] = %v", calls[1].Argv)
		}
	})
}
