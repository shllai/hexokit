package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hexokit/internal/linear"
)

func setupPlanTestSeams(t *testing.T, handler http.HandlerFunc) (keyPath string, bindings map[string]string) {
	t.Helper()
	dir := t.TempDir()
	keyPath = filepath.Join(dir, "linear-key")
	bindings = map[string]string{}

	origKeyPath := planKeyPathFn
	origOAuthPath := planOAuthPathFn
	origEndpoint := planEndpoint
	origAuthURL := planOAuthAuthorizeURL
	origTokenURL := planOAuthTokenURL
	origOpenBrowser := planOpenBrowserFn
	origClientIDSetting := planOAuthClientIDSettingFn
	origTMUX := planOriginalTMUXFn
	origGet := planGetBindingFn
	origSet := planSetBindingFn
	origClear := planClearBindingFn
	origList := planListServersFn
	origIdentity := planLocalIdentityFn
	origDaemonOrigin := planDaemonOriginFn

	srv := httptest.NewServer(handler)
	t.Cleanup(func() {
		srv.Close()
		planKeyPathFn = origKeyPath
		planOAuthPathFn = origOAuthPath
		planEndpoint = origEndpoint
		planOAuthAuthorizeURL = origAuthURL
		planOAuthTokenURL = origTokenURL
		planOpenBrowserFn = origOpenBrowser
		planOAuthClientIDSettingFn = origClientIDSetting
		planOriginalTMUXFn = origTMUX
		planGetBindingFn = origGet
		planSetBindingFn = origSet
		planClearBindingFn = origClear
		planListServersFn = origList
		planLocalIdentityFn = origIdentity
		planDaemonOriginFn = origDaemonOrigin
	})

	planKeyPathFn = func() (string, error) { return keyPath, nil }
	planOAuthPathFn = func() (string, error) { return filepath.Join(dir, "linear-oauth.json"), nil }
	planOAuthClientIDSettingFn = func() string { return "" }
	planOpenBrowserFn = func(context.Context, string) error { return nil }
	planEndpoint = srv.URL
	planOriginalTMUXFn = func() string { return "/tmp/tmux-501/work-ws,123,0" }
	planLocalIdentityFn = func(context.Context) localHostIdentity {
		return localHostIdentity{
			displayName: "mac-mini",
			selfNames:   []string{"mac-mini"},
		}
	}
	// Default plan CLI tests to no running daemon so owner_host writes exercise
	// direct Linear fallback cleanly unless a test installs useDaemon.
	planDaemonOriginFn = func(context.Context) string { return "http://127.0.0.1:1" }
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
	projectContent := "## Policy\n* **authority:** `build`\n* **default_repo:** `hexokit`"
	_, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		q, _ := body["query"].(string)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "bySlug:"):
			contentJSON, _ := json.Marshal(projectContent)
			_, _ = w.Write([]byte(`{"data":{"bySlug":{"nodes":[{
				"id":"p1","name":"Plan Machine","slugId":"573761b6c268","state":"started",
				"content":` + string(contentJSON) + `,
				"url":"https://linear.app/shllai/project/plan-to-plan-573761b6c268",
				"updatedAt":"2026-12-25T20:00:00Z",
				"teams":{"nodes":[{"id":"t1","key":"SHL","name":"Shll"}]}
			}]}}}`))
		case strings.Contains(q, "projectUpdate"):
			vars, _ := body["variables"].(map[string]any)
			in, _ := vars["input"].(map[string]any)
			if c, ok := in["content"].(string); ok {
				projectContent = c
			}
			_, _ = w.Write([]byte(`{"data":{"projectUpdate":{"success":true}}}`))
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
	if !strings.Contains(showOut, "(next:") || !strings.Contains(showOut, "unblocked build ready for dispatch") || !strings.Contains(showOut, "owner_host=mac-mini") {
		t.Fatalf("show output missing explanation or owner_host:\n%s", showOut)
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

	// Unbind clears binding and owner_host.
	if out, err := runPlanCLI(t, "", "unbind"); err != nil {
		t.Fatalf("unbind failed: %v (%s)", err, out)
	}
	if _, exists := bindings["work-ws"]; exists {
		t.Fatalf("expected work-ws unbound, still present: %+v", bindings)
	}
	if pol := linear.ParseProjectPolicy(projectContent); pol.OwnerHost != "" {
		t.Fatalf("expected owner_host cleared on unbind, got %q", pol.OwnerHost)
	}
}

func TestPlanBindUnbindOwnerHostFencing(t *testing.T) {
	t.Setenv(linear.EnvAPIKey, "lin_api_env_key_123456")
	projectContent := "## Policy\n- **authority:** `build`\n- **owner_host:** `aws-01`\n"
	updates := 0
	_, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		q, _ := body["query"].(string)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "bySlug:"):
			contentJSON, _ := json.Marshal(projectContent)
			_, _ = w.Write([]byte(`{"data":{"bySlug":{"nodes":[{
				"id":"p1","name":"Plan Machine","slugId":"573761b6c268","state":"started",
				"content":` + string(contentJSON) + `,
				"url":"https://linear.app/shllai/project/plan-to-plan-573761b6c268",
				"updatedAt":"2026-12-25T20:00:00Z",
				"teams":{"nodes":[{"id":"t1","key":"SHL","name":"Shll"}]}
			}]}}}`))
		case strings.Contains(q, "projectUpdate"):
			updates++
			vars, _ := body["variables"].(map[string]any)
			in, _ := vars["input"].(map[string]any)
			if c, ok := in["content"].(string); ok {
				projectContent = c
			}
			_, _ = w.Write([]byte(`{"data":{"projectUpdate":{"success":true}}}`))
		default:
			t.Fatalf("unexpected query: %s", q)
		}
	})

	// 1. Foreign owner without --takeover -> refused, zero writes, no tmux bind.
	if _, err := runPlanCLI(t, "", "bind", "573761b6c268"); err == nil || !strings.Contains(err.Error(), "aws-01") || !strings.Contains(err.Error(), "--takeover") {
		t.Fatalf("expected foreign-owner refusal, got err=%v", err)
	}
	if updates != 0 || bindings["work-ws"] != "" {
		t.Fatalf("foreign refusal mutated state: updates=%d bindings=%+v", updates, bindings)
	}

	// 2. Foreign owner with --takeover -> transfers ownership and binds workspace.
	out, err := runPlanCLI(t, "", "bind", "573761b6c268", "--takeover", "--json")
	if err != nil {
		t.Fatalf("bind --takeover failed: %v (%s)", err, out)
	}
	if updates != 1 || linear.ParseProjectPolicy(projectContent).OwnerHost != "mac-mini" || bindings["work-ws"] != "573761b6c268" {
		t.Fatalf("takeover state mismatch: updates=%d owner=%q bindings=%+v", updates, linear.ParseProjectPolicy(projectContent).OwnerHost, bindings)
	}
	if !strings.Contains(out, `"previous_owner": "aws-01"`) || !strings.Contains(out, `"takeover": true`) {
		t.Fatalf("unexpected takeover receipt:\n%s", out)
	}

	// 3. Second local workspace bound to same plan via CLI (already-self idempotent bind: zero extra Linear writes): unbinding one keeps owner_host.
	if out, err := runPlanCLI(t, "", "bind", "573761b6c268", "-L", "second-ws", "--json"); err != nil {
		t.Fatalf("already-self bind second-ws failed: %v (%s)", err, out)
	}
	if updates != 1 {
		t.Fatalf("already-self bind should not issue a redundant projectUpdate: updates=%d", updates)
	}
	if out, err := runPlanCLI(t, "", "unbind", "-L", "second-ws", "--json"); err != nil {
		t.Fatalf("unbind second-ws failed: %v (%s)", err, out)
	} else if !strings.Contains(out, `"owner_host_cleared": false`) {
		t.Fatalf("expected owner_host_cleared=false while sibling bound:\n%s", out)
	}
	if linear.ParseProjectPolicy(projectContent).OwnerHost != "mac-mini" {
		t.Fatalf("owner_host dropped while sibling workspace still bound")
	}

	// 4. Unbinding a stale local workspace when another host took over never clobbers foreign owner_host.
	projectContent = linear.UpdateProjectPolicy(projectContent, linear.PolicyPatch{OwnerHost: strPtr("aws-02")})
	if out, err := runPlanCLI(t, "", "unbind", "-L", "work-ws", "--json"); err != nil {
		t.Fatalf("unbind work-ws failed: %v (%s)", err, out)
	} else if !strings.Contains(out, `"owner_host_cleared": false`) {
		t.Fatalf("expected owner_host_cleared=false for foreign owner:\n%s", out)
	}
	if linear.ParseProjectPolicy(projectContent).OwnerHost != "aws-02" {
		t.Fatalf("foreign owner_host was clobbered: %q", linear.ParseProjectPolicy(projectContent).OwnerHost)
	}

	// 5. Bind without Linear auth succeeds locally with a non-fatal note.
	t.Setenv(linear.EnvAPIKey, "")
	out, err = runPlanCLI(t, "", "bind", "573761b6c268")
	if err != nil {
		t.Fatalf("bind without linear auth failed: %v (%s)", err, out)
	}
	if bindings["work-ws"] != "573761b6c268" || !strings.Contains(out, "Linear auth not configured") {
		t.Fatalf("unexpected offline bind outcome: bindings=%+v out=%s", bindings, out)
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

func TestPlanAuthCLI_OAuthPKCELoginStatusVerifyAndClear(t *testing.T) {
	var seenAuthHeader string
	setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
		seenAuthHeader = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"viewer": map[string]any{"id": "u1", "name": "Enterprise User", "email": "ent@example.com"},
			},
		})
	})
	t.Setenv(linear.EnvAPIKey, "")
	t.Setenv(linear.EnvOAuthClientID, "")

	// 1. Missing client_id returns usage error without writing files.
	if _, err := runPlanCLI(t, "", "auth", "login", "--no-browser"); err == nil || !strings.Contains(err.Error(), "client_id") {
		t.Fatalf("expected missing client_id error, got %v", err)
	}

	// 2. Configure linear.oauth_client_id setting + mock OAuth token server.
	const (
		accessSecret  = "lin_oauth_access_secret_abcdef"
		refreshSecret = "lin_oauth_refresh_secret_zyxwvu"
	)
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("client_id") != "org-linear-app" || r.Form.Get("code") != "code-99" || r.Form.Get("code_verifier") == "" {
			http.Error(w, "bad token exchange", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  accessSecret,
			"refresh_token": refreshSecret,
			"token_type":    "Bearer",
			"expires_in":    3600,
			"scope":         "read write",
		})
	}))
	defer tokenSrv.Close()

	planOAuthClientIDSettingFn = func() string { return "org-linear-app" }
	planOAuthAuthorizeURL = "https://linear.test/oauth/authorize"
	planOAuthTokenURL = tokenSrv.URL
	planOpenBrowserFn = func(_ context.Context, rawURL string) error {
		u, err := url.Parse(rawURL)
		if err != nil {
			return err
		}
		cb := u.Query().Get("redirect_uri") + "?code=code-99&state=" + url.QueryEscape(u.Query().Get("state"))
		go func() {
			resp, err := http.Get(cb)
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
		return nil
	}

	loginOut, err := runPlanCLI(t, "", "auth", "login", "--json")
	if err != nil {
		t.Fatalf("auth login failed: %v\n%s", err, loginOut)
	}
	if strings.Contains(loginOut, accessSecret) || strings.Contains(loginOut, refreshSecret) {
		t.Fatalf("auth login leaked secret: %s", loginOut)
	}
	if !strings.Contains(loginOut, `"source": "oauth"`) || !strings.Contains(loginOut, `"auth_kind": "bearer"`) {
		t.Fatalf("unexpected auth login json: %s", loginOut)
	}

	oauthPath, _ := planOAuthPathFn()
	info, err := os.Stat(oauthPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("oauth file stat = (%v, %v), want mode 0600", info, err)
	}

	// 3. `xk plan auth status --verify --json` sends Authorization: Bearer <token> and never prints secrets.
	statusOut, err := runPlanCLI(t, "", "auth", "status", "--verify", "--json")
	if err != nil {
		t.Fatalf("auth status --verify failed: %v\n%s", err, statusOut)
	}
	if seenAuthHeader != "Bearer "+accessSecret {
		t.Fatalf("GraphQL Authorization = %q, want Bearer token", seenAuthHeader)
	}
	if strings.Contains(statusOut, accessSecret) || strings.Contains(statusOut, refreshSecret) {
		t.Fatalf("auth status leaked secret: %s", statusOut)
	}
	if !strings.Contains(statusOut, `"ent@example.com"`) || !strings.Contains(statusOut, `"has_refresh_token": true`) {
		t.Fatalf("unexpected auth status json: %s", statusOut)
	}

	// Doctor recognizes OAuth credentials cleanly.
	doc := linearDoctorCheck()
	if !doc.OK || !strings.Contains(doc.Note, "configured via oauth") {
		t.Fatalf("doctor row for oauth = %+v", doc)
	}

	// 4. `xk plan auth clear --json` removes both linear-oauth.json and linear-key.
	keyPath, _ := planKeyPathFn()
	_ = linear.WriteKey(keyPath, "lin_api_old_key_1234567890")
	clearOut, err := runPlanCLI(t, "", "auth", "clear", "--json")
	if err != nil {
		t.Fatalf("auth clear failed: %v\n%s", err, clearOut)
	}
	if !strings.Contains(clearOut, `"configured": false`) || !strings.Contains(clearOut, `"source": "none"`) {
		t.Fatalf("unexpected clear output: %s", clearOut)
	}
	if _, err := os.Stat(oauthPath); !os.IsNotExist(err) {
		t.Errorf("oauth file still exists after clear")
	}
	if _, err := os.Stat(keyPath); !os.IsNotExist(err) {
		t.Errorf("key file still exists after clear")
	}
	_ = time.Second
}
