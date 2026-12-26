package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"hexokit/internal/gigfacts"
	"hexokit/internal/testutil"
)

func TestGigClisStatus_missingGigReturnsInstalledFalse(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	rec := gigRequest(t, &mockTmuxOps{}, http.MethodGet, "/api/gig/clis/status", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"installed":false}` {
		t.Fatalf("got %d %s, want 200 {\"installed\":false}", rec.Code, rec.Body.String())
	}
}

func TestGigClisStatus_mergesFactsAuthFallbacksAndACPProbe(t *testing.T) {
	clisFull := testutil.GigResult([]map[string]any{
		{
			"name":      "claude",
			"installed": true,
			"verified":  "2.1.352",
			"meta":      map[string]any{"display_name": "Claude Code", "homepage": "https://docs.anthropic.com", "icon": "claude"},
			"auth":      map[string]any{"login": []string{"claude", "auth", "login"}},
			"install": map[string]any{
				"methods": []map[string]any{
					{"manager": "brew", "install": []string{"brew", "install", "--cask", "claude-code"}},
				},
				"acp_adapter": map[string]any{
					"binary":  "claude-agent-acp",
					"methods": []map[string]any{{"manager": "npm", "install": []string{"npm", "install", "-g", "claude-agent-acp"}}},
				},
			},
			"can": map[string]any{"run": true, "approval": []string{"bypass", "ask", "plan"}, "acp": true},
		},
		{
			"name":      "codex",
			"installed": true,
			"auth":      map[string]any{"login": []string{"codex", "login"}},
			"install": map[string]any{
				"acp_adapter": map[string]any{
					"binary":  "codex-acp",
					"methods": []map[string]any{{"manager": "npm", "install": []string{"npm", "install", "-g", "codex-acp"}}},
				},
			},
			"can": map[string]any{"run": true, "acp": true},
		},
		{
			"name":      "pi",
			"installed": false,
			"can":       map[string]any{"run": true},
		},
	})
	authPayload := testutil.GigResult([]map[string]any{
		{"cli": "claude", "installed": true, "status": "ready", "method": "file", "login": []string{"claude", "auth", "login"}},
	}, "auth probe note")

	dir := t.TempDir()
	testutil.WriteGigScript(t, dir, []testutil.GigRule{
		{Match: "clis --json --full", Stdout: clisFull},
		{Match: "auth status --json", Stdout: authPayload},
		{Match: "who fast --json", Stdout: testutil.GigResult(map[string]any{"cli": "codex", "command": map[string]any{"start": []string{"codex"}, "run": []string{"codex", "exec"}}, "can": map[string]any{"run": true}})},
	})
	// Install fake claude-agent-acp on PATH; leave codex-acp absent.
	if err := os.WriteFile(filepath.Join(dir, "claude-agent-acp"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("HOME", t.TempDir())

	rec := gigRequest(t, &mockTmuxOps{}, http.MethodGet, "/api/gig/clis/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var doc gigClisStatusDocument
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !doc.Installed || len(doc.CLIs) != 3 {
		t.Fatalf("doc = %+v", doc)
	}
	if !reflect.DeepEqual(doc.Warnings, []string{"auth probe note"}) {
		t.Errorf("warnings = %v", doc.Warnings)
	}

	if doc.OperatorCLI != "codex" {
		t.Errorf("operator_cli = %q, want codex", doc.OperatorCLI)
	}

	claude := doc.CLIs[0]
	if claude.DisplayName != "Claude Code" || claude.Icon != "claude" || claude.Verified != "2.1.352" {
		t.Errorf("claude identity = %+v", claude)
	}
	if claude.Auth.Status != gigfacts.AuthReady || claude.Auth.Method != "file" {
		t.Errorf("claude auth = %+v", claude.Auth)
	}
	if claude.Install.ACPAdapter == nil || !claude.Install.ACPAdapter.Installed {
		t.Errorf("claude acp_adapter = %+v, want installed=true", claude.Install.ACPAdapter)
	}
	if !claude.Can.ACP || !reflect.DeepEqual(claude.Can.Approval, []string{"bypass", "ask", "plan"}) {
		t.Errorf("claude can = %+v", claude.Can)
	}

	// codex omitted from auth status → fallback unknown with cli.Auth.Login, fallback display_name/icon, acp_adapter.installed=false.
	codex := doc.CLIs[1]
	if codex.DisplayName != "codex" || codex.Icon != "codex" {
		t.Errorf("codex fallback identity = %+v", codex)
	}
	if codex.Auth.Status != gigfacts.AuthUnknown || !reflect.DeepEqual(codex.Auth.Login, []string{"codex", "login"}) {
		t.Errorf("codex fallback auth = %+v", codex.Auth)
	}
	if codex.Install.ACPAdapter == nil || codex.Install.ACPAdapter.Installed {
		t.Errorf("codex acp_adapter = %+v, want installed=false", codex.Install.ACPAdapter)
	}

	// pi uninstalled and omitted from auth status → not_installed.
	pi := doc.CLIs[2]
	if pi.Auth.Status != gigfacts.AuthNotInstalled {
		t.Errorf("pi fallback auth = %+v, want not_installed", pi.Auth)
	}
}

func newGigClisTestServer(refreshFn func(context.Context) error) http.Handler {
	s := &Server{
		logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		sessions: &mockSessionFetcher{},
		tmux:     &mockTmuxOps{},
		hostname: "test-host",
	}
	seedTestPorts(s)
	if refreshFn != nil {
		s.SetGigFactsRefresher(refreshFn)
	}
	return s.buildRouter()
}

func TestGigClisInstallAndUpgrade_refreshAndErrors(t *testing.T) {
	t.Run("bad JSON and bad identifier return 400 without exec", func(t *testing.T) {
		_, log := testutil.GigScriptOnPath(t, nil)
		for _, tc := range []struct{ path, body string }{
			{"/api/gig/clis/install", "not-json"},
			{"/api/gig/clis/install", `{"cli":"--flag"}`},
			{"/api/gig/clis/upgrade", `{"cli":"codex;id"}`},
			{"/api/gig/clis/install", `{"cli":"codex","method":"brew;id"}`},
		} {
			rec := gigRequest(t, &mockTmuxOps{}, http.MethodPost, tc.path, tc.body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("%s %s = %d, want 400 (%s)", tc.path, tc.body, rec.Code, rec.Body.String())
			}
		}
		if calls := testutil.ReadGigCalls(t, log); len(calls) != 0 {
			t.Errorf("expected 0 gig calls, got %+v", calls)
		}
	})

	t.Run("missing gig returns 503", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		for _, path := range []string{"/api/gig/clis/install", "/api/gig/clis/upgrade"} {
			rec := gigRequest(t, &mockTmuxOps{}, http.MethodPost, path, `{"cli":"codex"}`)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s = %d, want 503", path, rec.Code)
			}
		}
	})

	t.Run("gig refusal returns 400 with gig message", func(t *testing.T) {
		testutil.GigOnPath(t, testutil.GigStub{
			CLIActions: map[string]testutil.GigCLIAction{
				"install:bogus": {Exit: 1, Message: `unknown CLI "bogus"`},
			},
		})
		rec := gigRequest(t, &mockTmuxOps{}, http.MethodPost, "/api/gig/clis/install", `{"cli":"bogus"}`)
		if rec.Code != http.StatusBadRequest || !strings.Contains(errorOf(t, rec), `unknown CLI "bogus"`) {
			t.Fatalf("got %d %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("live success triggers gigFactsRefresh, dry-run and non-zero exit_code do not", func(t *testing.T) {
		failCode := 1
		testutil.GigOnPath(t, testutil.GigStub{
			CLIActions: map[string]testutil.GigCLIAction{
				"install:pi": {
					Manager:  "npm",
					Argv:     []string{"npm", "install", "-g", "pi"},
					ExitCode: &failCode,
					Error:    "npm EACCES",
					Exit:     1,
				},
			},
		})

		refreshes := 0
		router := newGigClisTestServer(func(context.Context) error {
			refreshes++
			return errors.New("best-effort refresh warning")
		})

		// 1. Dry-run skips refresh.
		req := httptest.NewRequest(http.MethodPost, "/api/gig/clis/install", strings.NewReader(`{"cli":"codex","dry_run":true}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || refreshes != 0 {
			t.Fatalf("dry-run: code=%d refreshes=%d body=%s", rec.Code, refreshes, rec.Body.String())
		}

		// 2. Live failed package manager skips refresh and returns structured 200.
		req = httptest.NewRequest(http.MethodPost, "/api/gig/clis/install", strings.NewReader(`{"cli":"pi","method":"npm"}`))
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || refreshes != 0 {
			t.Fatalf("live failure: code=%d refreshes=%d body=%s", rec.Code, refreshes, rec.Body.String())
		}
		var failRes gigCliActionResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &failRes); err != nil || failRes.ExitCode == nil || *failRes.ExitCode != 1 || failRes.Error != "npm EACCES" {
			t.Fatalf("failRes = %+v (%v)", failRes, err)
		}

		// 3. Live install success invokes refresh once.
		req = httptest.NewRequest(http.MethodPost, "/api/gig/clis/install", strings.NewReader(`{"cli":"codex","method":"brew"}`))
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || refreshes != 1 {
			t.Fatalf("live install: code=%d refreshes=%d body=%s", rec.Code, refreshes, rec.Body.String())
		}

		// 4. Live upgrade success invokes refresh again.
		req = httptest.NewRequest(http.MethodPost, "/api/gig/clis/upgrade", strings.NewReader(`{"cli":"claude","acp":true}`))
		req.Header.Set("Content-Type", "application/json")
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || refreshes != 2 {
			t.Fatalf("live upgrade: code=%d refreshes=%d body=%s", rec.Code, refreshes, rec.Body.String())
		}
	})
}
