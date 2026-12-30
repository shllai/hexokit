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
	origRedirectURISetting := planOAuthRedirectURISettingFn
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
		planOAuthRedirectURISettingFn = origRedirectURISetting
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
	planOAuthRedirectURISettingFn = func() string { return "" }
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
	var lastComment string
	projectContent := "## Policy\n* **authority:** `build`\n* **default_repo:** `hexokit`"
	keyPath, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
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
				"teams":{"nodes":[{"id":"t1","key":"SHL","name":"Shll"}]},
				"labels":{"nodes":[{"id":"pl-plan","name":"plan"}]}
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
	if err := linear.WriteKey(keyPath, "lin_api_file_key_123456"); err != nil {
		t.Fatal(err)
	}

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
	projectContent := "## Policy\n- **authority:** `build`\n- **owner_host:** `aws-01`\n"
	updates := 0
	keyPath, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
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
				"teams":{"nodes":[{"id":"t1","key":"SHL","name":"Shll"}]},
				"labels":{"nodes":[{"id":"pl-plan","name":"plan"}]}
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
	if err := linear.WriteKey(keyPath, "lin_api_file_key_123456"); err != nil {
		t.Fatal(err)
	}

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
	_ = linear.ClearKey(keyPath)
	out, err = runPlanCLI(t, "", "bind", "573761b6c268")
	if err != nil {
		t.Fatalf("bind without linear auth failed: %v (%s)", err, out)
	}
	if bindings["work-ws"] != "573761b6c268" || !strings.Contains(out, "Linear auth not configured") {
		t.Fatalf("unexpected offline bind outcome: bindings=%+v out=%s", bindings, out)
	}
}

func TestLinearDoctorCheck_AlwaysOK(t *testing.T) {
	keyPath, _ := setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {})
	// Setting LINEAR_API_KEY env var alone is ignored and stays unconfigured.
	t.Setenv("LINEAR_API_KEY", "lin_api_env_ignored_123456")
	c := linearDoctorCheck()
	if !c.OK || !strings.Contains(c.Note, "not configured") {
		t.Fatalf("unexpected unconfigured doctor row: %+v", c)
	}

	if err := linear.WriteKey(keyPath, "lin_api_file_1234567890"); err != nil {
		t.Fatal(err)
	}
	c = linearDoctorCheck()
	if !c.OK || !strings.Contains(c.Note, "configured via file") {
		t.Fatalf("unexpected file doctor row: %+v", c)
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
	t.Setenv(linear.EnvOAuthClientID, "")
	t.Setenv(linear.EnvOAuthRedirectURI, "")
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_TTY", "")

	// 1. Default login uses built-in public PKCE app + shll.ai copy-paste callback; empty stdin fails cleanly without writing files.
	if _, err := runPlanCLI(t, "", "auth", "login", "--no-browser"); err == nil || !strings.Contains(err.Error(), "no callback URL") {
		t.Fatalf("expected empty stdin callback error, got %v", err)
	}
	// Invalid redirect_uri fails with usage error.
	if _, err := runPlanCLI(t, "", "auth", "login", "--redirect-uri", "http://evil.example/cb", "--no-browser"); err == nil || !strings.Contains(err.Error(), "https://") {
		t.Fatalf("expected non-loopback http redirect_uri rejection, got %v", err)
	}

	// 2. Default zero-config copy-paste flow (stdin callback URL with DefaultOAuthClientID + DefaultOAuthRedirectURI)
	// AND custom org loopback opt-in (`--redirect-uri http://127.0.0.1:0/callback`).
	const (
		accessSecret  = "lin_oauth_access_secret_abcdef"
		refreshSecret = "lin_oauth_refresh_secret_zyxwvu"
	)
	var seenClientID, seenRedirectURI string
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		seenClientID = r.Form.Get("client_id")
		seenRedirectURI = r.Form.Get("redirect_uri")
		if r.Form.Get("code") != "code-99" || r.Form.Get("code_verifier") == "" {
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

	planOAuthAuthorizeURL = "https://linear.test/oauth/authorize"
	planOAuthTokenURL = tokenSrv.URL

	// 2a. Default copy-paste login over SSH skips browser launch and uses DefaultOAuthClientID + DefaultOAuthRedirectURI.
	t.Setenv("SSH_CONNECTION", "10.0.0.1 50000 10.0.0.2 22")
	browserOpened := false
	planOpenBrowserFn = func(context.Context, string) error {
		browserOpened = true
		return nil
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = pr.Close()
		_ = pw.Close()
	})
	var manualOut bytes.Buffer
	manualCmd := newRootCmd()
	manualCmd.SetOut(&manualOut)
	manualCmd.SetErr(&manualOut)
	manualCmd.SetIn(pr)
	manualCmd.SetArgs([]string{"plan", "auth", "login"})
	go func() {
		_, _ = pw.WriteString("code-99\n")
	}()
	if err := manualCmd.Execute(); err != nil {
		t.Fatalf("default manual auth login failed: %v\n%s", err, manualOut.String())
	}
	if browserOpened {
		t.Fatalf("expected SSH_CONNECTION to suppress browser launch")
	}
	if seenClientID != linear.DefaultOAuthClientID || seenRedirectURI != linear.DefaultOAuthRedirectURI {
		t.Fatalf("default login used client_id=%q redirect_uri=%q, want (%q, %q)", seenClientID, seenRedirectURI, linear.DefaultOAuthClientID, linear.DefaultOAuthRedirectURI)
	}
	t.Setenv("SSH_CONNECTION", "")

	// 2b. Org-private custom client_id + explicit loopback redirect_uri keeps loopback listener working.
	planOAuthClientIDSettingFn = func() string { return "org-linear-app" }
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

	loginOut, err := runPlanCLI(t, "", "auth", "login", "--redirect-uri", "http://127.0.0.1:0/callback", "--json")
	if err != nil {
		t.Fatalf("auth login failed: %v\n%s", err, loginOut)
	}
	if seenClientID != "org-linear-app" {
		t.Fatalf("custom client_id = %q, want org-linear-app", seenClientID)
	}
	if _, err := runPlanCLI(t, "", "auth", "login", "--port", "0", "--redirect-uri", "http://127.0.0.1:0/callback", "--json"); err != nil {
		t.Fatalf("explicit loopback redirect_uri failed: %v", err)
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
}

func TestPlanMultiAccountCLI_AuthListRoutingAndQualifiedBindings(t *testing.T) {
	t.Setenv(linear.EnvOAuthClientID, "")
	t.Setenv(linear.EnvOAuthRedirectURI, "")

	const (
		shlAccess  = "lin_oauth_shllai_cli_access_111"
		shlRefresh = "lin_oauth_shllai_cli_refresh_222"
		acmKey     = "lin_api_acme_cli_secret_333"
		offlineKey = "lin_api_offline_cli_secret_444"
	)

	var commentCalls int
	_, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		var org string
		switch auth {
		case "Bearer " + shlAccess:
			org = "shllai"
		case acmKey:
			org = "acme"
		default:
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.Query, "viewer"):
			if org == "shllai" {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
					"viewer": map[string]any{"id": "u-s", "name": "Sahil", "email": "sahil@shll.ai",
						"organization": map[string]any{"id": "org-s", "urlKey": "shllai", "name": "shll.ai"}},
				}})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
					"viewer": map[string]any{"id": "u-a", "name": "Dev", "email": "dev@acme.com",
						"organization": map[string]any{"id": "org-a", "urlKey": "acme", "name": "Acme Corp"}},
				}})
			}
		case strings.Contains(req.Query, "bySlug:"):
			ref, _ := req.Variables["ref"].(string)
			if org == "acme" && ref == "a1b2c3d4e5f6" {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"bySlug": map[string]any{"nodes": []any{
					map[string]any{"id": "p-acm", "name": "Acme Plan", "slugId": "a1b2c3d4e5f6", "state": "started", "url": "https://linear.app/acme/project/launch-a1b2c3d4e5f6", "content": "", "updatedAt": "2026-12-29T12:00:00Z", "teams": map[string]any{"nodes": []any{}}, "labels": map[string]any{"nodes": []any{map[string]any{"id": "pl-a", "name": "plan"}}}},
				}}}})
			} else if org == "shllai" && ref == "573761b6c268" {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"bySlug": map[string]any{"nodes": []any{
					map[string]any{"id": "p-shl", "name": "Shll Plan", "slugId": "573761b6c268", "state": "started", "url": "https://linear.app/shllai/project/p-573761b6c268", "content": "", "updatedAt": "2026-12-29T10:00:00Z", "teams": map[string]any{"nodes": []any{}}, "labels": map[string]any{"nodes": []any{map[string]any{"id": "pl-s", "name": "plan"}}}},
				}}}})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"bySlug": map[string]any{"nodes": []any{}}}})
			}
		case strings.Contains(req.Query, "issues(filter:"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"issues": map[string]any{"nodes": []any{}, "pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}}}})
		case strings.Contains(req.Query, "projects(first:"):
			if org == "shllai" {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"projects": map[string]any{"nodes": []any{
					map[string]any{"id": "p-shl", "name": "Shll Plan", "slugId": "573761b6c268", "state": "started", "url": "https://linear.app/shllai/project/p-573761b6c268", "updatedAt": "2026-12-29T10:00:00Z", "labels": map[string]any{"nodes": []any{map[string]any{"name": "plan"}}}},
				}}}})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"projects": map[string]any{"nodes": []any{
					map[string]any{"id": "p-acm", "name": "Acme Plan", "slugId": "a1b2c3d4e5f6", "state": "started", "url": "https://linear.app/acme/project/p-a1b2c3d4e5f6", "updatedAt": "2026-12-29T12:00:00Z", "labels": map[string]any{"nodes": []any{map[string]any{"name": "plan"}}}},
				}}}})
			}
		case strings.Contains(req.Query, "teams(first:"):
			if org == "shllai" {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"teams": map[string]any{"nodes": []any{
					map[string]any{"id": "t-shl", "key": "SHL", "name": "Shll"},
					map[string]any{"id": "t-eng-s", "key": "ENG", "name": "Eng"},
				}}}})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"teams": map[string]any{"nodes": []any{
					map[string]any{"id": "t-acm", "key": "ACM", "name": "Acme"},
					map[string]any{"id": "t-eng-a", "key": "ENG", "name": "Eng"},
				}}}})
			}
		case strings.Contains(req.Query, "projectUpdate"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"projectUpdate": map[string]any{"success": true}}})
		case strings.Contains(req.Query, "commentCreate"):
			commentCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"commentCreate": map[string]any{
				"success": true,
				"comment": map[string]any{"id": "cm-1", "body": "ok", "createdAt": "2026-12-29T12:00:00Z"},
			}}})
		case strings.Contains(req.Query, "issue(id:"):
			id, _ := req.Variables["id"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"issue": map[string]any{
				"id": "iss-" + id, "identifier": id, "title": "Issue in " + org, "url": "https://linear.app/" + org + "/issue/" + id,
				"updatedAt": "2026-12-29T12:00:00Z", "team": map[string]any{"id": "t1", "key": strings.Split(id, "-")[0]},
				"state": map[string]any{"id": "s1", "name": "Todo", "type": "unstarted"},
			}}})
		default:
			t.Fatalf("unexpected query for %s: %s", org, req.Query)
		}
	})

	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  shlAccess,
			"refresh_token": shlRefresh,
			"token_type":    "Bearer",
			"expires_in":    3600,
		})
	}))
	defer tokenSrv.Close()
	planOAuthTokenURL = tokenSrv.URL
	planOAuthClientIDSettingFn = func() string { return "cli-client-id" }
	planOpenBrowserFn = func(_ context.Context, rawURL string) error {
		u, _ := url.Parse(rawURL)
		cb := u.Query().Get("redirect_uri") + "?code=c1&state=" + url.QueryEscape(u.Query().Get("state"))
		go func() {
			if resp, err := http.Get(cb); err == nil {
				_ = resp.Body.Close()
			}
		}()
		return nil
	}

	// 1. Login shllai via OAuth (default copy-paste stdin flow) -> stored in linear-accounts.json under shllai.
	loginOut, err := runPlanCLI(t, "c1\n", "auth", "login", "--no-browser", "--json")
	if err != nil {
		t.Fatalf("auth login shllai: %v\n%s", err, loginOut)
	}
	for _, sec := range []string{shlAccess, shlRefresh} {
		if strings.Contains(loginOut, sec) {
			t.Fatalf("auth login leaked secret %q", sec)
		}
	}

	// 2. Add acme via `auth set - --verify --json`.
	setOut, err := runPlanCLI(t, acmKey, "auth", "set", "-", "--verify", "--json")
	if err != nil {
		t.Fatalf("auth set --verify acme: %v\n%s", err, setOut)
	}
	if strings.Contains(setOut, acmKey) || !strings.Contains(setOut, `"org_slug": "acme"`) {
		t.Fatalf("unexpected auth set --verify output: %s", setOut)
	}

	// 3. `auth status` lists both orgs; `--account acme` filters to acme.
	stAll, err := runPlanCLI(t, "", "auth", "status", "--json")
	if err != nil {
		t.Fatalf("auth status: %v", err)
	}
	if !strings.Contains(stAll, `"shllai"`) || !strings.Contains(stAll, `"acme"`) {
		t.Fatalf("auth status missing orgs: %s", stAll)
	}
	stAcm, err := runPlanCLI(t, "", "auth", "status", "--account", "acme", "--json")
	if err != nil || strings.Contains(stAcm, `"shllai"`) || !strings.Contains(stAcm, `"acme"`) {
		t.Fatalf("auth status --account acme = (%q, %v)", stAcm, err)
	}

	// 4. `plan list` fans out across both orgs and renders ORG column.
	listTable, err := runPlanCLI(t, "", "list")
	if err != nil {
		t.Fatalf("plan list table: %v", err)
	}
	if !strings.Contains(listTable, "ORG") || !strings.Contains(listTable, "shllai") || !strings.Contains(listTable, "acme") {
		t.Fatalf("plan list table missing org column/rows:\n%s", listTable)
	}
	listJSON, err := runPlanCLI(t, "", "list", "--json")
	if err != nil || !strings.Contains(listJSON, `"org_slug": "shllai"`) || !strings.Contains(listJSON, `"org_slug": "acme"`) {
		t.Fatalf("plan list --json = (%s, %v)", listJSON, err)
	}

	// 5. `bind` via URL persists qualified `acme:a1b2c3d4e5f6`, and legacy bare binding on another workspace still resolves.
	bindOut, err := runPlanCLI(t, "", "bind", "https://linear.app/acme/project/launch-a1b2c3d4e5f6", "--json")
	if err != nil {
		t.Fatalf("plan bind: %v\n%s", err, bindOut)
	}
	if bindings["work-ws"] != "acme:a1b2c3d4e5f6" {
		t.Fatalf("expected qualified binding acme:a1b2c3d4e5f6, got %q", bindings["work-ws"])
	}
	bindings["legacy-ws"] = "573761b6c268"
	showLegacy, err := runPlanCLI(t, "", "show", "-L", "legacy-ws", "--json")
	if err != nil || !strings.Contains(showLegacy, `"Shll Plan"`) {
		t.Fatalf("legacy bare binding show = (%s, %v)", showLegacy, err)
	}

	// 6. Automatic issue routing: ACM-42 -> acme; ENG-7 collides (including mutations) until `--account shllai`.
	issOut, err := runPlanCLI(t, "", "issue", "show", "ACM-42", "--json")
	if err != nil || !strings.Contains(issOut, "Issue in acme") {
		t.Fatalf("issue show ACM-42 = (%s, %v)", issOut, err)
	}
	if _, err := runPlanCLI(t, "", "issue", "show", "ENG-7", "--json"); err == nil || !strings.Contains(err.Error(), "--account") {
		t.Fatalf("expected teamKey collision error for ENG-7, got %v", err)
	}
	if _, err := runPlanCLI(t, "", "issue", "comment", "ENG-7", "note", "--json"); err == nil || !strings.Contains(err.Error(), "--account") {
		t.Fatalf("expected mutation fail-closed on colliding ENG-7, got %v", err)
	}
	if commentCalls != 0 {
		t.Fatalf("ambiguous mutation sent %d commentCreate calls, want 0", commentCalls)
	}
	issDisambig, err := runPlanCLI(t, "", "issue", "show", "ENG-7", "--account", "shllai", "--json")
	if err != nil || !strings.Contains(issDisambig, "Issue in shllai") {
		t.Fatalf("issue show ENG-7 --account shllai = (%s, %v)", issDisambig, err)
	}
	if _, err := runPlanCLI(t, "", "issue", "comment", "ENG-7", "explicit org", "--account", "shllai", "--json"); err != nil || commentCalls != 1 {
		t.Fatalf("disambiguated mutation commentCalls=%d err=%v", commentCalls, err)
	}

	// 7. `auth clear --account acme` removes only acme, leaving shllai intact.
	if _, err := runPlanCLI(t, "", "auth", "clear", "--account", "acme", "--json"); err != nil {
		t.Fatalf("auth clear --account acme: %v", err)
	}
	stAfter, err := runPlanCLI(t, "", "auth", "status", "--json")
	if err != nil || !strings.Contains(stAfter, `"shllai"`) || strings.Contains(stAfter, `"acme"`) {
		t.Fatalf("expected only shllai after clearing acme: %s (err=%v)", stAfter, err)
	}

	// 8. Bare `auth set` (offline, no --account/--verify) writes legacy linear-key with zero network calls.
	if _, err := runPlanCLI(t, offlineKey, "auth", "set", "-", "--json"); err != nil {
		t.Fatalf("offline bare auth set: %v", err)
	}
	keyPath, _ := planKeyPathFn()
	rawKey, err := os.ReadFile(keyPath)
	if err != nil || strings.TrimSpace(string(rawKey)) != offlineKey {
		t.Fatalf("offline linear-key = (%q, %v)", string(rawKey), err)
	}
}

func TestPlanList_LabelFilteringAndAllFlag(t *testing.T) {
	keyPath, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		q, _ := body["query"].(string)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "eqIgnoreCase: $label"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"projects": map[string]any{"nodes": []any{
				map[string]any{
					"id": "p-labeled", "name": "Labeled Plan", "slugId": "aaaa1111aaaa", "state": "started",
					"url": "https://linear.app/shllai/project/labeled-aaaa1111aaaa", "updatedAt": "2026-12-30T12:00:00Z",
					"labels": map[string]any{"nodes": []any{map[string]any{"name": "plan"}}},
				},
			}}}})
		case strings.Contains(q, "projects(first: 50"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"projects": map[string]any{"nodes": []any{
				map[string]any{
					"id": "p-labeled", "name": "Labeled Plan", "slugId": "aaaa1111aaaa", "state": "started",
					"url": "https://linear.app/shllai/project/labeled-aaaa1111aaaa", "updatedAt": "2026-12-30T12:00:00Z",
					"labels": map[string]any{"nodes": []any{map[string]any{"name": "plan"}}},
				},
				map[string]any{
					"id": "p-bound-unlabeled", "name": "Bound Unlabeled", "slugId": "bbbb2222bbbb", "state": "started",
					"url": "https://linear.app/shllai/project/bound-bbbb2222bbbb", "updatedAt": "2026-12-30T11:00:00Z",
					"labels": map[string]any{"nodes": []any{}},
				},
				map[string]any{
					"id": "p-other-1", "name": "Company Ops", "slugId": "cccc3333cccc", "state": "started",
					"url": "https://linear.app/shllai/project/ops-cccc3333cccc", "updatedAt": "2026-12-30T10:00:00Z",
					"labels": map[string]any{"nodes": []any{map[string]any{"name": "ops"}}},
				},
				map[string]any{
					"id": "p-other-2", "name": "Marketing Launch", "slugId": "dddd4444dddd", "state": "planned",
					"url": "https://linear.app/shllai/project/mkt-dddd4444dddd", "updatedAt": "2026-12-30T09:00:00Z",
					"labels": map[string]any{"nodes": []any{}},
				},
			}}}})
		case strings.Contains(q, "bySlug:"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"bySlug": map[string]any{"nodes": []any{
				map[string]any{
					"id": "p-bound-unlabeled", "name": "Bound Unlabeled", "slugId": "bbbb2222bbbb", "state": "started",
					"url": "https://linear.app/shllai/project/bound-bbbb2222bbbb", "updatedAt": "2026-12-30T11:00:00Z",
					"teams":  map[string]any{"nodes": []any{}},
					"labels": map[string]any{"nodes": []any{}},
				},
			}}}})
		default:
			t.Fatalf("unexpected query: %s", q)
		}
	})
	if err := linear.WriteKey(keyPath, "lin_api_file_key_123456"); err != nil {
		t.Fatal(err)
	}
	bindings["work-ws"] = "bbbb2222bbbb"

	// Default `xk plan list --json`: returns only bound + `plan`-labeled projects (2 rows).
	out, err := runPlanCLI(t, "", "list", "--json")
	if err != nil {
		t.Fatalf("plan list --json: %v\n%s", err, out)
	}
	var env struct {
		OK     bool `json:"ok"`
		Result []struct {
			SlugID          string   `json:"slug_id"`
			Linked          bool     `json:"linked"`
			BoundWorkspaces []string `json:"bound_workspaces"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("unmarshal list: %v\n%s", err, out)
	}
	if !env.OK || len(env.Result) != 2 {
		t.Fatalf("expected 2 filtered projects, got %+v", env)
	}
	if env.Result[0].SlugID != "aaaa1111aaaa" || !env.Result[0].Linked {
		t.Fatalf("expected first row labeled aaaa1111aaaa (linked=true), got %+v", env.Result[0])
	}
	if env.Result[1].SlugID != "bbbb2222bbbb" || env.Result[1].Linked || len(env.Result[1].BoundWorkspaces) != 1 {
		t.Fatalf("expected second row bound unlabeled bbbb2222bbbb, got %+v", env.Result[1])
	}

	// `xk plan list --all --json`: returns all 4 projects with accurate `linked` flags.
	outAll, err := runPlanCLI(t, "", "list", "--all", "--json")
	if err != nil {
		t.Fatalf("plan list --all --json: %v\n%s", err, outAll)
	}
	env.Result = nil
	if err := json.Unmarshal([]byte(outAll), &env); err != nil {
		t.Fatalf("unmarshal list --all: %v\n%s", err, outAll)
	}
	if len(env.Result) != 4 || !env.Result[0].Linked || env.Result[1].Linked || env.Result[2].Linked || env.Result[3].Linked {
		t.Fatalf("expected 4 rows with linked=[true,false,false,false], got %+v", env.Result)
	}

	// `xk plan list --all` human table includes LINKED column.
	tableOut, err := runPlanCLI(t, "", "list", "--all")
	if err != nil {
		t.Fatalf("plan list --all: %v\n%s", err, tableOut)
	}
	if !strings.Contains(tableOut, "LINKED") || !strings.Contains(tableOut, "yes") || !strings.Contains(tableOut, "Company Ops") {
		t.Fatalf("expected LINKED column and unlabeled rows in --all table:\n%s", tableOut)
	}
}

func TestPlanLinkAndUnlink_DaemonFirstAndDirectFallback(t *testing.T) {
	projLabels := []linear.ProjectLabel{{ID: "pl-road", Name: "roadmap"}}
	wsLabels := []linear.ProjectLabel{{ID: "pl-road", Name: "roadmap"}}
	var linearMutCalls int

	keyPath, _ := setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		q, _ := body["query"].(string)
		vars, _ := body["variables"].(map[string]any)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "bySlug:"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"bySlug": map[string]any{"nodes": []any{
				map[string]any{
					"id": "p1", "name": "Alpha Plan", "slugId": "111122223333", "state": "started",
					"url": "https://linear.app/shllai/project/alpha-111122223333", "updatedAt": "2026-12-30T10:00:00Z",
					"teams":  map[string]any{"nodes": []any{}},
					"labels": map[string]any{"nodes": projLabels},
				},
			}}}})
		case strings.Contains(q, "projectLabels("):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"projectLabels": map[string]any{"nodes": wsLabels}}})
		case strings.Contains(q, "projectLabelCreate("):
			lbl := linear.ProjectLabel{ID: "pl-plan", Name: "plan", Color: "#22c55e"}
			wsLabels = append(wsLabels, lbl)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"projectLabelCreate": map[string]any{"success": true, "projectLabel": lbl}}})
		case strings.Contains(q, "projectUpdate("):
			linearMutCalls++
			inp := vars["input"].(map[string]any)
			rawIDs := inp["labelIds"].([]any)
			var next []linear.ProjectLabel
			for _, raw := range rawIDs {
				id := raw.(string)
				for _, wl := range wsLabels {
					if wl.ID == id {
						next = append(next, wl)
					}
				}
			}
			projLabels = next
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"projectUpdate": map[string]any{"success": true}}})
		default:
			t.Fatalf("unexpected query: %s", q)
		}
	})
	if err := linear.WriteKey(keyPath, "lin_api_file_key_123456"); err != nil {
		t.Fatal(err)
	}

	// 1. Direct fallback link + repeat + unlink.
	out, err := runPlanCLI(t, "", "link", "111122223333", "--json")
	if err != nil {
		t.Fatalf("link direct: %v\n%s", err, out)
	}
	if !strings.Contains(out, `"linked": true`) || !strings.Contains(out, `"changed": true`) || !strings.Contains(out, `"direct": true`) {
		t.Fatalf("unexpected direct link output:\n%s", out)
	}
	if len(projLabels) != 2 || projLabels[0].Name != "roadmap" || projLabels[1].Name != "plan" {
		t.Fatalf("expected roadmap preserved + plan added: %+v", projLabels)
	}

	out, err = runPlanCLI(t, "", "unlink", "111122223333", "--json")
	if err != nil {
		t.Fatalf("unlink direct: %v\n%s", err, out)
	}
	if !strings.Contains(out, `"linked": false`) || !strings.Contains(out, `"changed": true`) || len(projLabels) != 1 {
		t.Fatalf("unexpected direct unlink output: %s labels=%+v", out, projLabels)
	}

	// 2. Daemon-first path uses daemon HTTP route and makes 0 direct Linear calls.
	beforeCalls := linearMutCalls
	var daemonPaths []string
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		daemonPaths = append(daemonPaths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"slug_id": "111122223333",
			"name":    "Alpha Plan",
			"label":   "plan",
			"linked":  strings.HasSuffix(r.URL.Path, "/link"),
			"changed": true,
		})
	}))
	defer daemon.Close()
	planDaemonOriginFn = func(context.Context) string { return daemon.URL }

	out, err = runPlanCLI(t, "", "link", "111122223333", "--json")
	if err != nil || strings.Contains(out, `"direct": true`) {
		t.Fatalf("daemon-first link: err=%v out=%s", err, out)
	}
	out, err = runPlanCLI(t, "", "unlink", "111122223333", "--json")
	if err != nil || strings.Contains(out, `"direct": true`) {
		t.Fatalf("daemon-first unlink: err=%v out=%s", err, out)
	}
	if linearMutCalls != beforeCalls || len(daemonPaths) != 2 {
		t.Fatalf("expected daemon to handle both mutations: calls=%d->%d paths=%v", beforeCalls, linearMutCalls, daemonPaths)
	}
}

func TestPlanBind_BestEffortAutoLabelFailureIsNonFatal(t *testing.T) {
	keyPath, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		q, _ := body["query"].(string)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "bySlug:"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"bySlug": map[string]any{"nodes": []any{
				map[string]any{
					"id": "p1", "name": "Plan Machine", "slugId": "573761b6c268", "state": "started",
					"content": "## Policy\n- **owner_host:** `mac-mini`\n",
					"url":     "https://linear.app/shllai/project/p-573761b6c268", "updatedAt": "2026-12-30T10:00:00Z",
					"teams": map[string]any{"nodes": []any{}}, "labels": map[string]any{"nodes": []any{}},
				},
			}}}})
		case strings.Contains(q, "projectLabels("):
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("insufficient scope"))
		default:
			t.Fatalf("unexpected query: %s", q)
		}
	})
	if err := linear.WriteKey(keyPath, "lin_api_file_key_123456"); err != nil {
		t.Fatal(err)
	}

	out, err := runPlanCLI(t, "", "bind", "573761b6c268")
	if err != nil {
		t.Fatalf("bind should succeed even if auto-label fails: %v\n%s", err, out)
	}
	if bindings["work-ws"] != "573761b6c268" || !strings.Contains(out, `could not apply "plan" label`) {
		t.Fatalf("unexpected bind fallback output: bindings=%+v out=%s", bindings, out)
	}
}

func TestPlanOAuthRedirectURIPrecedence(t *testing.T) {
	origSetting := planOAuthRedirectURISettingFn
	t.Cleanup(func() { planOAuthRedirectURISettingFn = origSetting })
	t.Setenv(linear.EnvOAuthRedirectURI, "")
	planOAuthRedirectURISettingFn = func() string { return "" }

	// 1. Default -> DefaultOAuthRedirectURI (manual copy-paste).
	uri, loop, err := resolveLinearOAuthRedirectURI("", 0)
	if err != nil || uri != linear.DefaultOAuthRedirectURI || loop {
		t.Fatalf("default = (%q, %v, %v)", uri, loop, err)
	}

	// 2. linear.oauth_redirect_uri setting overrides default.
	planOAuthRedirectURISettingFn = func() string { return "https://cfg.example.com/linear/cb" }
	uri, loop, err = resolveLinearOAuthRedirectURI("", 0)
	if err != nil || uri != "https://cfg.example.com/linear/cb" || loop {
		t.Fatalf("setting = (%q, %v, %v)", uri, loop, err)
	}

	// 3. LINEAR_OAUTH_REDIRECT_URI env overrides setting.
	t.Setenv(linear.EnvOAuthRedirectURI, "https://env.example.com/linear/cb")
	uri, loop, err = resolveLinearOAuthRedirectURI("", 0)
	if err != nil || uri != "https://env.example.com/linear/cb" || loop {
		t.Fatalf("env = (%q, %v, %v)", uri, loop, err)
	}

	// 4. --port > 0 opts into loopback listener, overriding env/setting.
	uri, loop, err = resolveLinearOAuthRedirectURI("", 18765)
	if err != nil || uri != "" || !loop {
		t.Fatalf("port opt-in = (%q, %v, %v)", uri, loop, err)
	}

	// 5. Explicit --redirect-uri overrides --port (both https and loopback http).
	uri, loop, err = resolveLinearOAuthRedirectURI("https://flag.example.com/cb", 18765)
	if err != nil || uri != "https://flag.example.com/cb" || loop {
		t.Fatalf("https flag = (%q, %v, %v)", uri, loop, err)
	}
	uri, loop, err = resolveLinearOAuthRedirectURI("http://127.0.0.1:19999/cb", 0)
	if err != nil || uri != "http://127.0.0.1:19999/cb" || !loop {
		t.Fatalf("loopback flag = (%q, %v, %v)", uri, loop, err)
	}
}

func TestPlanList_MineLeadAndHostFilters(t *testing.T) {
	keyPath, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		q, _ := body["query"].(string)
		vars, _ := body["variables"].(map[string]any)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(q, "viewer {"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"viewer": map[string]any{
				"id": "u-me", "name": "Sahil", "email": "sahil@shll.ai",
				"organization": map[string]any{"id": "o1", "urlKey": "shllai", "name": "shll.ai"},
			}}})
		case strings.Contains(q, "eqIgnoreCase: $label"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"projects": map[string]any{"nodes": []any{
				map[string]any{
					"id": "p-me", "name": "My AWS Plan", "slugId": "111111111111", "state": "started",
					"url": "https://linear.app/shllai/project/me-111111111111", "updatedAt": "2026-12-30T12:00:00Z",
					"lead":   map[string]any{"id": "u-me", "name": "Sahil", "displayName": "sahil", "email": "sahil@shll.ai"},
					"labels": map[string]any{"nodes": []any{map[string]any{"name": "plan"}}},
				},
				map[string]any{
					"id": "p-priya", "name": "Priya Remote Plan", "slugId": "222222222222", "state": "started",
					"url": "https://linear.app/shllai/project/priya-222222222222", "updatedAt": "2026-12-30T11:00:00Z",
					"lead":   map[string]any{"id": "u-priya", "name": "Priya", "displayName": "priya", "email": "priya@shll.ai"},
					"labels": map[string]any{"nodes": []any{map[string]any{"name": "plan"}}},
				},
				map[string]any{
					"id": "p-none", "name": "Unassigned Local Plan", "slugId": "333333333333", "state": "started",
					"url": "https://linear.app/shllai/project/none-333333333333", "updatedAt": "2026-12-30T10:00:00Z",
					"lead":   nil,
					"labels": map[string]any{"nodes": []any{map[string]any{"name": "plan"}}},
				},
			}}}})
		case strings.Contains(q, "bySlug:"):
			ref, _ := vars["ref"].(string)
			ownerMap := map[string]string{
				"111111111111": "aws-01",
				"222222222222": "aws-02",
				"333333333333": "",
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"bySlug": map[string]any{"nodes": []any{
				map[string]any{
					"id": "p-" + ref, "name": "Proj " + ref, "slugId": ref, "state": "started",
					"content": "## Policy\n- **owner_host:** `" + ownerMap[ref] + "`\n",
					"url":     "https://linear.app/shllai/project/p-" + ref, "updatedAt": "2026-12-30T10:00:00Z",
					"teams": map[string]any{"nodes": []any{}}, "labels": map[string]any{"nodes": []any{}},
				},
			}}}})
		default:
			t.Fatalf("unexpected query: %s", q)
		}
	})
	if err := linear.WriteKey(keyPath, "lin_api_file_key_123456"); err != nil {
		t.Fatal(err)
	}
	bindings["work-ws"] = "333333333333"

	decodeSlugs := func(raw string) ([]string, []string) {
		var env struct {
			OK     bool `json:"ok"`
			Result []struct {
				SlugID    string              `json:"slug_id"`
				OwnerHost string              `json:"owner_host"`
				Lead      *linear.ProjectLead `json:"lead"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(raw), &env); err != nil {
			t.Fatalf("decode %s: %v", raw, err)
		}
		var slugs, hosts []string
		for _, r := range env.Result {
			slugs = append(slugs, r.SlugID)
			hosts = append(hosts, r.OwnerHost)
		}
		return slugs, hosts
	}

	// 1. --mine matches viewer u-me.
	out, err := runPlanCLI(t, "", "list", "--mine", "--json")
	if err != nil {
		t.Fatalf("list --mine: %v\n%s", err, out)
	}
	if slugs, _ := decodeSlugs(out); len(slugs) != 1 || slugs[0] != "111111111111" {
		t.Fatalf("list --mine = %v, want [111111111111]", slugs)
	}

	// 2. --lead priya matches Priya; --lead unassigned matches nil lead.
	out, err = runPlanCLI(t, "", "list", "--lead", "priya", "--json")
	if err != nil {
		t.Fatalf("list --lead priya: %v", err)
	}
	if slugs, _ := decodeSlugs(out); len(slugs) != 1 || slugs[0] != "222222222222" {
		t.Fatalf("list --lead priya = %v, want [222222222222]", slugs)
	}
	out, err = runPlanCLI(t, "", "list", "--lead", "unassigned", "--json")
	if err != nil {
		t.Fatalf("list --lead unassigned: %v", err)
	}
	if slugs, _ := decodeSlugs(out); len(slugs) != 1 || slugs[0] != "333333333333" {
		t.Fatalf("list --lead unassigned = %v, want [333333333333]", slugs)
	}

	// 3. --host filters via offline GetProject fallback and --host self matches local workspace binding.
	out, err = runPlanCLI(t, "", "list", "--host", "aws-02", "--json")
	if err != nil {
		t.Fatalf("list --host aws-02: %v", err)
	}
	if slugs, hosts := decodeSlugs(out); len(slugs) != 1 || slugs[0] != "222222222222" || hosts[0] != "aws-02" {
		t.Fatalf("list --host aws-02 = %v %v", slugs, hosts)
	}
	out, err = runPlanCLI(t, "", "list", "--host", "self", "--json")
	if err != nil {
		t.Fatalf("list --host self: %v", err)
	}
	if slugs, _ := decodeSlugs(out); len(slugs) != 1 || slugs[0] != "333333333333" {
		t.Fatalf("list --host self = %v, want [333333333333]", slugs)
	}

	// 4. Human table renders LEAD column when any listed project carries a lead.
	tableOut, err := runPlanCLI(t, "", "list")
	if err != nil {
		t.Fatalf("list table: %v", err)
	}
	if !strings.Contains(tableOut, "LEAD") || !strings.Contains(tableOut, "Sahil") || !strings.Contains(tableOut, "Priya") {
		t.Fatalf("expected LEAD column with Sahil & Priya in table:\n%s", tableOut)
	}
}
