package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"hexokit/internal/gigfacts"
	"hexokit/internal/testutil"
)

func TestGigMcpGet(t *testing.T) {
	t.Run("missing gig returns 200 installed false", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		t.Setenv("HOME", t.TempDir())

		rec := gigRequest(t, &mockTmuxOps{}, http.MethodGet, "/api/gig/mcp", "")
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"installed":false}` {
			t.Fatalf("got %d %s, want 200 {\"installed\":false}", rec.Code, rec.Body.String())
		}
	})

	t.Run("merges ls and exit-1 stale status rows with deduplicated warnings", func(t *testing.T) {
		lsPayload := testutil.GigResult([]map[string]any{
			{
				"cli":       "claude",
				"installed": true,
				"installer": "json-map",
				"path":      "~/.claude.json",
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
					{
						"name":      "personal",
						"transport": "http",
						"owner":     "user",
						"url":       "https://user.example.com/mcp",
					},
				},
			},
		}, "shared warning", "ls warning")
		statusPayload := testutil.GigResult([]map[string]any{
			{
				"cli":      "claude",
				"tool":     "hexokit",
				"server":   "linear",
				"path":     "~/.claude.json",
				"present":  true,
				"current":  false,
				"runnable": true,
				"state":    "stale",
				"detail":   "differs from mcp.d/hexokit.yaml",
			},
		}, "shared warning", "status warning")

		testutil.GigOnPath(t, testutil.GigStub{
			MCPList:       lsPayload,
			MCPStatus:     statusPayload,
			MCPStatusExit: 1,
		})

		rec := gigRequest(t, &mockTmuxOps{}, http.MethodGet, "/api/gig/mcp", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
		}

		var doc gigMcpDocument
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !doc.Installed || len(doc.CLIs) != 1 || len(doc.CLIs[0].Servers) != 2 {
			t.Fatalf("doc.CLIs = %+v", doc.CLIs)
		}
		if len(doc.Status) != 1 || doc.Status[0].State != gigfacts.MCPStateStale || doc.Status[0].Server != "linear" {
			t.Fatalf("doc.Status = %+v", doc.Status)
		}
		wantWarnings := []string{"shared warning", "ls warning", "status warning"}
		if !reflect.DeepEqual(doc.Warnings, wantWarnings) {
			t.Errorf("warnings = %v, want %v", doc.Warnings, wantWarnings)
		}
	})
}

func TestGigMcpInstall(t *testing.T) {
	t.Run("validation errors return 400 without executing gig", func(t *testing.T) {
		_, log := testutil.GigOnPath(t, testutil.GigStub{})
		for _, tc := range []struct{ name, body string }{
			{"bad json", "not-json"},
			{"raw secret literal", `{"name":"linear","argv":["npx","-y","linear-mcp"],"env":{"LINEAR_API_KEY":"sk-live-secret"}}`},
			{"env with url", `{"name":"remote","url":"https://mcp.example.com/sse","env":{"FOO":"$FOO"}}`},
			{"both argv and url", `{"name":"both","argv":["npx"],"url":"https://mcp.example.com/sse"}`},
			{"neither argv nor url", `{"name":"none"}`},
			{"malformed url", `{"name":"remote","url":"javascript:alert(1)"}`},
			{"user tool reserved", `{"by":"user","name":"linear","argv":["npx","linear"]}`},
			{"invalid server name", `{"name":"-evil","argv":["npx","linear"]}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rec := gigRequest(t, &mockTmuxOps{}, http.MethodPost, "/api/gig/mcp/install", tc.body)
				if rec.Code != http.StatusBadRequest {
					t.Errorf("got %d %s, want 400", rec.Code, rec.Body.String())
				}
			})
		}
		if calls := testutil.ReadGigCalls(t, log); len(calls) != 0 {
			t.Errorf("gig was called on 400s: %+v", calls)
		}
	})

	t.Run("valid stdio and url installs return 200", func(t *testing.T) {
		_, log := testutil.GigOnPath(t, testutil.GigStub{})

		rec := gigRequest(t, &mockTmuxOps{}, http.MethodPost, "/api/gig/mcp/install",
			`{"name":"linear","clis":["claude","codex"],"argv":["npx","-y","linear-mcp"],"env":{"LINEAR_API_KEY":"$LINEAR_API_KEY","DEBUG":"1"}}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("stdio install: code=%d body=%s", rec.Code, rec.Body.String())
		}
		var stdioRes gigMcpInstallResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &stdioRes); err != nil {
			t.Fatalf("decode stdio: %v", err)
		}
		if stdioRes.By != "hexokit" || stdioRes.Name != "linear" || stdioRes.Spec.Transport != "stdio" || len(stdioRes.CLIs) != 2 {
			t.Fatalf("stdioRes = %+v", stdioRes)
		}

		recURL := gigRequest(t, &mockTmuxOps{}, http.MethodPost, "/api/gig/mcp/install",
			`{"name":"remote","url":"https://mcp.example.com/sse"}`)
		if recURL.Code != http.StatusOK {
			t.Fatalf("url install: code=%d body=%s", recURL.Code, recURL.Body.String())
		}
		var urlRes gigMcpInstallResponse
		if err := json.Unmarshal(recURL.Body.Bytes(), &urlRes); err != nil {
			t.Fatalf("decode url: %v", err)
		}
		if urlRes.Spec.Transport != "http" || urlRes.Spec.URL != "https://mcp.example.com/sse" {
			t.Fatalf("urlRes = %+v", urlRes)
		}

		if calls := testutil.ReadGigCalls(t, log); len(calls) != 2 {
			t.Fatalf("gig calls = %d, want 2", len(calls))
		}
	})

	t.Run("gig refusal maps to 400", func(t *testing.T) {
		testutil.GigOnPath(t, testutil.GigStub{
			MCPInstall:     testutil.GigRefusal("operational", `refused: "linear" is user-owned`),
			MCPInstallExit: 1,
		})
		rec := gigRequest(t, &mockTmuxOps{}, http.MethodPost, "/api/gig/mcp/install",
			`{"name":"linear","argv":["npx","-y","linear-mcp"]}`)
		if rec.Code != http.StatusBadRequest || !strings.Contains(errorOf(t, rec), "user-owned") {
			t.Fatalf("got %d %s, want 400 with user-owned", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing gig maps to 503", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		rec := gigRequest(t, &mockTmuxOps{}, http.MethodPost, "/api/gig/mcp/install",
			`{"name":"linear","argv":["npx","linear"]}`)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d, want 503", rec.Code)
		}
	})
}

func TestGigMcpRemove(t *testing.T) {
	t.Run("validates tool and removes tool-owned server", func(t *testing.T) {
		_, log := testutil.GigOnPath(t, testutil.GigStub{})

		badRec := gigRequest(t, &mockTmuxOps{}, http.MethodPost, "/api/gig/mcp/remove", `{"by":"user","name":"personal"}`)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("user remove = %d, want 400", badRec.Code)
		}

		rec := gigRequest(t, &mockTmuxOps{}, http.MethodPost, "/api/gig/mcp/remove", `{"name":"linear","clis":["claude"]}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("remove = %d %s, want 200", rec.Code, rec.Body.String())
		}
		var res gigMcpRemoveResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if res.By != "hexokit" || res.Name != "linear" || len(res.CLIs) != 1 || res.CLIs[0].Action != "removed" {
			t.Fatalf("res = %+v", res)
		}

		if calls := testutil.ReadGigCalls(t, log); len(calls) != 1 {
			t.Fatalf("calls = %d, want 1 (rejected user before exec)", len(calls))
		}
	})
}
