package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"hexokit/internal/linear"
)

func setupPlanTestSeams(t *testing.T, handler http.HandlerFunc) (keyPath string, bindings map[string]string) {
	t.Helper()
	dir := t.TempDir()
	keyPath = filepath.Join(dir, "linear-key")
	bindings = map[string]string{}

	origKeyPath := planKeyPathFn
	origEndpoint := planEndpoint
	origTMUX := planOriginalTMUXFn
	origGet := planGetBindingFn
	origSet := planSetBindingFn
	origClear := planClearBindingFn
	origList := planListServersFn

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.Close()
		planKeyPathFn = origKeyPath
		planEndpoint = origEndpoint
		planOriginalTMUXFn = origTMUX
		planGetBindingFn = origGet
		planSetBindingFn = origSet
		planClearBindingFn = origClear
		planListServersFn = origList
	})

	planKeyPathFn = func() (string, error) { return keyPath, nil }
	planEndpoint = srv.URL
	planOriginalTMUXFn = func() string { return "/tmp/tmux-501/work-ws,123,0" }
	planGetBindingFn = func(_ context.Context, server string) (string, error) {
		return bindings[server], nil
	}
	planSetBindingFn = func(_ context.Context, server, slug string) error {
		bindings[server] = slug
		return nil
	}
	planClearBindingFn = func(_ context.Context, server string) error {
		delete(bindings, server)
		return nil
	}
	planListServersFn = func(_ context.Context) ([]string, error) {
		var out []string
		for k := range bindings {
			out = append(out, k)
		}
		return out, nil
	}
	return keyPath, bindings
}

func runPlanCLI(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	if stdin != "" {
		root.SetIn(strings.NewReader(stdin))
	}
	root.SetArgs(append([]string{"plan"}, args...))
	err := root.Execute()
	return out.String(), err
}

func TestPlanAuth_SetStatusClearAndNeverLeaksKey(t *testing.T) {
	t.Setenv(linear.EnvAPIKey, "")
	setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"viewer":{"id":"u1","name":"Sahil","email":"sahil@shll.ai"}}}`))
	})

	secret := "lin_api_super_secret_token_999"
	out, err := runPlanCLI(t, secret+"\n", "auth", "set", "-", "--json")
	if err != nil {
		t.Fatalf("auth set failed: %v (%s)", err, out)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("auth set leaked secret into stdout: %s", out)
	}

	out, err = runPlanCLI(t, "", "auth", "status", "--verify", "--json")
	if err != nil {
		t.Fatalf("auth status --verify failed: %v (%s)", err, out)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("auth status leaked secret into stdout: %s", out)
	}
	var env struct {
		OK     bool `json:"ok"`
		Result struct {
			Configured bool   `json:"configured"`
			Source     string `json:"source"`
			Viewer     struct {
				Name string `json:"name"`
			} `json:"viewer"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, out)
	}
	if !env.OK || !env.Result.Configured || env.Result.Source != "file" || env.Result.Viewer.Name != "Sahil" {
		t.Fatalf("unexpected auth status: %+v", env)
	}

	out, err = runPlanCLI(t, "", "auth", "clear", "--json")
	if err != nil {
		t.Fatalf("auth clear failed: %v (%s)", err, out)
	}
}

func TestPlanBindShowFrontierAndResult(t *testing.T) {
	t.Setenv(linear.EnvAPIKey, "lin_api_env_key_123456")
	var lastComment string
	_, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		q, _ := body["query"].(string)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "bySlug:"):
			_, _ = w.Write([]byte(`{"data":{"bySlug":{"nodes":[{
				"id":"p1","name":"Plan Machine","slugId":"573761b6c268","state":"started",
				"content":"## Policy\n* **authority:** ` + "`build`" + `\n* **default_repo:** ` + "`hexokit`" + `",
				"url":"https://linear.app/shllai/project/plan-to-plan-573761b6c268",
				"updatedAt":"2026-12-25T20:00:00Z",
				"teams":{"nodes":[{"id":"t1","key":"SHL","name":"Shll"}]}
			}]}}}`))
		case strings.Contains(q, "issues(filter:"):
			_, _ = w.Write([]byte(`{"data":{"issues":{"nodes":[
				{
					"id":"i1","identifier":"SHL-6","title":"Client + CLI","url":"https://linear.app/shllai/issue/SHL-6",
					"updatedAt":"2026-12-25T20:00:00Z","team":{"id":"t1","key":"SHL"},
					"state":{"id":"s-ready","name":"Ready","type":"unstarted"},
					"children":{"nodes":[]},
					"labels":{"nodes":[{"name":"build","parent":{"name":"kind"}},{"name":"hexokit","parent":{"name":"repo"}}]},
					"relations":{"nodes":[{"id":"r1","type":"blocks","relatedIssue":{"id":"i2","identifier":"SHL-10"}}]},
					"inverseRelations":{"nodes":[]},"comments":{"nodes":[]}
				},
				{
					"id":"i2","identifier":"SHL-10","title":"Tick loop","url":"https://linear.app/shllai/issue/SHL-10",
					"updatedAt":"2026-12-25T20:00:00Z","team":{"id":"t1","key":"SHL"},
					"state":{"id":"s-ready","name":"Ready","type":"unstarted"},
					"children":{"nodes":[]},
					"labels":{"nodes":[{"name":"build","parent":{"name":"kind"}},{"name":"hexokit","parent":{"name":"repo"}}]},
					"relations":{"nodes":[]},
					"inverseRelations":{"nodes":[{"id":"r1","type":"blocks","issue":{"id":"i1","identifier":"SHL-6"}}]},
					"comments":{"nodes":[]}
				}
			],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}`))
		case strings.Contains(q, "issue(id:"):
			_, _ = w.Write([]byte(`{"data":{"issue":{
				"id":"i1","identifier":"SHL-6","title":"Client + CLI","url":"https://linear.app/shllai/issue/SHL-6",
				"updatedAt":"2026-12-25T20:00:00Z","team":{"id":"t1","key":"SHL"},
				"state":{"id":"s-ready","name":"Ready","type":"unstarted"},
				"children":{"nodes":[]},
				"labels":{"nodes":[{"name":"build","parent":{"name":"kind"}}]},
				"relations":{"nodes":[]},"inverseRelations":{"nodes":[]},"comments":{"nodes":[]}
			}}}`))
		case strings.Contains(q, "commentCreate"):
			vars, _ := body["variables"].(map[string]any)
			in, _ := vars["input"].(map[string]any)
			lastComment, _ = in["body"].(string)
			_, _ = w.Write([]byte(`{"data":{"commentCreate":{"success":true,"comment":{"id":"cm-9","body":"## Result\n\nShipped.","createdAt":"2026-12-25T21:00:00Z","updatedAt":"2026-12-25T21:00:00Z"}}}}`))
		default:
			t.Fatalf("unexpected query: %s", q)
		}
	})

	// Bind using full Linear project URL -> resolves to slugId on current tmux server work-ws.
	if out, err := runPlanCLI(t, "", "bind", "https://linear.app/shllai/project/plan-to-plan-573761b6c268/overview"); err != nil {
		t.Fatalf("bind failed: %v (%s)", err, out)
	}
	if bindings["work-ws"] != "573761b6c268" {
		t.Fatalf("expected work-ws bound to 573761b6c268, got %+v", bindings)
	}

	// `xk plan frontier --json` with no positional arg resolves from bound workspace.
	out, err := runPlanCLI(t, "", "frontier", "--json")
	if err != nil {
		t.Fatalf("frontier failed: %v (%s)", err, out)
	}
	var fEnv struct {
		OK     bool `json:"ok"`
		Result struct {
			ProjectSlug string `json:"project_slug"`
			AIFrontier  []struct {
				UnlockCount int                `json:"unlock_count"`
				Explanation linear.Explanation `json:"explanation"`
				Issue       struct {
					Identifier string `json:"identifier"`
				} `json:"issue"`
			} `json:"ai_frontier"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &fEnv); err != nil {
		t.Fatalf("unmarshal frontier: %v\n%s", err, out)
	}
	if !fEnv.OK || fEnv.Result.ProjectSlug != "573761b6c268" || len(fEnv.Result.AIFrontier) != 1 || fEnv.Result.AIFrontier[0].Issue.Identifier != "SHL-6" || fEnv.Result.AIFrontier[0].UnlockCount != 1 {
		t.Fatalf("unexpected frontier result: %+v", fEnv)
	}
	if fEnv.Result.AIFrontier[0].Explanation.Why == "" || fEnv.Result.AIFrontier[0].Explanation.NextToRun == "" {
		t.Fatalf("frontier --json missing explanation: %+v", fEnv.Result.AIFrontier[0])
	}

	showOut, err := runPlanCLI(t, "", "show")
	if err != nil {
		t.Fatalf("show failed: %v (%s)", err, showOut)
	}
	if !strings.Contains(showOut, "(next:") || !strings.Contains(showOut, "unblocked build ready for dispatch") {
		t.Fatalf("show output missing explanation:\n%s", showOut)
	}

	frontierOut, err := runPlanCLI(t, "", "frontier")
	if err != nil {
		t.Fatalf("frontier human failed: %v (%s)", err, frontierOut)
	}
	if !strings.Contains(frontierOut, "(next:") || !strings.Contains(frontierOut, "unblocked build ready for dispatch") {
		t.Fatalf("frontier output missing explanation:\n%s", frontierOut)
	}

	// `xk plan result SHL-6 -` reads stdin and prefixes ## Result.
	if out, err := runPlanCLI(t, "Shipped client + CLI.\n", "result", "SHL-6", "-"); err != nil {
		t.Fatalf("result failed: %v (%s)", err, out)
	}
	if !strings.HasPrefix(lastComment, "## Result\n") || !strings.Contains(lastComment, "Shipped client + CLI.") {
		t.Fatalf("unexpected comment body: %q", lastComment)
	}

	// Unbind clears binding.
	if out, err := runPlanCLI(t, "", "unbind"); err != nil {
		t.Fatalf("unbind failed: %v (%s)", err, out)
	}
	if _, exists := bindings["work-ws"]; exists {
		t.Fatalf("expected work-ws unbound, still present: %+v", bindings)
	}
}

func TestLinearDoctorCheck_AlwaysOK(t *testing.T) {
	setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {})
	t.Setenv(linear.EnvAPIKey, "")
	c := linearDoctorCheck()
	if !c.OK || !strings.Contains(c.Note, "not configured") {
		t.Fatalf("unexpected unconfigured doctor row: %+v", c)
	}

	t.Setenv(linear.EnvAPIKey, "lin_api_env_1234567890")
	c = linearDoctorCheck()
	if !c.OK || !strings.Contains(c.Note, "configured via env") {
		t.Fatalf("unexpected env doctor row: %+v", c)
	}
}
