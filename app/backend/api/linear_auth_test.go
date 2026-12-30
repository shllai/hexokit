package api

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"hexokit/internal/linear"
	"hexokit/internal/tmux"
)

type multiOrgMockLinear struct {
	mu             sync.Mutex
	tokenByOrg     map[string]string
	projects       map[string][]map[string]any // org -> projects
	rateLimited    map[string]bool
	failViewer     bool
	viewerCode     int
	oauthCodes     map[string]string // code -> orgSlug
	projectUpdates []string          // "<org>:<projectID>" recorded on projectUpdate mutations
}

func newMultiOrgMockLinear() *multiOrgMockLinear {
	return &multiOrgMockLinear{
		tokenByOrg: map[string]string{
			"lin_api_shllai_secret_111":     "shllai",
			"lin_oauth_shllai_access_secret": "shllai",
			"lin_api_acme_secret_222":       "acme",
			"lin_oauth_acme_access_secret":  "acme",
		},
		projects: map[string][]map[string]any{
			"shllai": {{
				"id": "p-shl-1", "name": "Shllai Roadmap", "slugId": "573761b6c268", "state": "started",
				"url": "https://linear.app/shllai/project/roadmap-573761b6c268", "content": "", "updatedAt": "2026-12-29T12:00:00Z",
				"teams":  map[string]any{"nodes": []any{map[string]any{"id": "t-shl", "key": "SHL", "name": "Shll"}}},
				"labels": map[string]any{"nodes": []any{map[string]any{"id": "pl-shl-plan", "name": "plan"}}},
			}},
			"acme": {{
				"id": "p-acm-1", "name": "Acme Launch", "slugId": "a1b2c3d4e5f6", "state": "started",
				"url": "https://linear.app/acme/project/launch-a1b2c3d4e5f6", "content": "", "updatedAt": "2026-12-29T13:00:00Z",
				"teams":  map[string]any{"nodes": []any{map[string]any{"id": "t-acm", "key": "ACM", "name": "Acme"}}},
				"labels": map[string]any{"nodes": []any{map[string]any{"id": "pl-acm-plan", "name": "plan"}}},
			}},
		},
		rateLimited: map[string]bool{},
		oauthCodes: map[string]string{
			"code-shllai": "shllai",
			"code-acme":   "acme",
		},
	}
}

func (m *multiOrgMockLinear) orgForHeader(auth string) string {
	tok := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.tokenByOrg[tok]
}

func (m *multiOrgMockLinear) ServeGraphQL(w http.ResponseWriter, r *http.Request) {
	auth := r.Header.Get("Authorization")
	m.mu.Lock()
	failViewer := m.failViewer
	viewerCode := m.viewerCode
	m.mu.Unlock()

	var req struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	if strings.Contains(req.Query, "viewer") && failViewer {
		code := viewerCode
		if code == 0 {
			code = http.StatusUnauthorized
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte("rejected credential " + auth))
		return
	}

	org := m.orgForHeader(auth)
	if org == "" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("invalid token " + auth))
		return
	}

	m.mu.Lock()
	rl := m.rateLimited[org]
	projs := m.projects[org]
	m.mu.Unlock()

	if rl {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"errors":[{"message":"rate limit exceeded","extensions":{"code":"RATELIMITED"}}]}`))
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-RateLimit-Requests-Limit", "1500")
	w.Header().Set("X-RateLimit-Requests-Remaining", "1450")

	switch {
	case strings.Contains(req.Query, "viewer"):
		orgName := "shll.ai"
		orgID := "org-shl-1"
		email := "sahil@shll.ai"
		if org == "acme" {
			orgName = "Acme Corp"
			orgID = "org-acm-1"
			email = "dev@acme.com"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"viewer": map[string]any{
					"id": "usr-" + org, "name": strings.ToUpper(org), "email": email,
					"organization": map[string]any{"id": orgID, "urlKey": org, "name": orgName},
				},
			},
		})
	case strings.Contains(req.Query, "eqIgnoreCase: $label"):
		want, _ := req.Variables["label"].(string)
		var matched []map[string]any
		for _, p := range projs {
			if lbls, ok := p["labels"].(map[string]any); ok {
				if nodes, ok := lbls["nodes"].([]any); ok {
					for _, raw := range nodes {
						if mLbl, ok := raw.(map[string]any); ok {
							if name, _ := mLbl["name"].(string); strings.EqualFold(name, want) {
								matched = append(matched, p)
								break
							}
						}
					}
				}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"projects": map[string]any{"nodes": matched}},
		})
	case strings.Contains(req.Query, "projects(first:"):
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"projects": map[string]any{"nodes": projs}},
		})
	case strings.Contains(req.Query, "bySlug:"):
		ref, _ := req.Variables["ref"].(string)
		var matched []any
		for _, p := range projs {
			if p["slugId"] == ref {
				matched = append(matched, p)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"bySlug": map[string]any{"nodes": matched}},
		})
	case strings.Contains(req.Query, "project(id:"):
		id, _ := req.Variables["id"].(string)
		var found any
		for _, p := range projs {
			if p["id"] == id {
				found = p
				break
			}
		}
		if found == nil {
			_ = json.NewEncoder(w).Encode(map[string]any{"errors": []any{map[string]any{"message": "Entity not found: Project"}}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"project": found}})
	case strings.Contains(req.Query, "issues(filter:"):
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"issues": map[string]any{"nodes": []any{}, "pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}}},
		})
	case strings.Contains(req.Query, "projectUpdate("):
		id, _ := req.Variables["id"].(string)
		m.mu.Lock()
		m.projectUpdates = append(m.projectUpdates, org+":"+id)
		if inp, ok := req.Variables["input"].(map[string]any); ok {
			if c, ok := inp["content"].(string); ok {
				for _, p := range m.projects[org] {
					if p["id"] == id {
						p["content"] = c
					}
				}
			}
		}
		m.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"projectUpdate": map[string]any{"success": true}}})
	default:
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{}})
	}
}

type authTestRig struct {
	router     chi.Router
	srv        *Server
	store      *linear.AccountStore
	mock       *multiOrgMockLinear
	gqlSrv     *httptest.Server
	tokenSrv   *httptest.Server
	now        time.Time
	mu         sync.Mutex
	oauthCheck func(challenge, verifier, redirectURI string)
	bindings   map[string]string
}

func newLinearAuthTestRig(t *testing.T) *authTestRig {
	t.Helper()
	t.Setenv(linear.EnvAPIKey, "")
	t.Setenv(linear.EnvOAuthClientID, "")
	t.Setenv(linear.EnvOAuthRedirectURI, "")
	t.Setenv("RK_CONFIG_DIR", t.TempDir())

	stateDir := t.TempDir()
	accPath := filepath.Join(stateDir, "linear-accounts.json")
	keyPath := filepath.Join(stateDir, "linear-key")
	oauthPath := filepath.Join(stateDir, "linear-oauth.json")

	rig := &authTestRig{
		mock:     newMultiOrgMockLinear(),
		now:      time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC),
		bindings: map[string]string{},
	}

	rig.gqlSrv = httptest.NewServer(http.HandlerFunc(rig.mock.ServeGraphQL))
	t.Cleanup(rig.gqlSrv.Close)

	rig.tokenSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		code := r.Form.Get("code")
		verifier := r.Form.Get("code_verifier")
		redirectURI := r.Form.Get("redirect_uri")
		if rig.oauthCheck != nil {
			rig.oauthCheck("", verifier, redirectURI)
		}
		rig.mock.mu.Lock()
		org := rig.mock.oauthCodes[code]
		rig.mock.mu.Unlock()
		if org == "" {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "invalid_grant", "error_description": "bad code " + code})
			return
		}
		tok := "lin_oauth_" + org + "_access_secret"
		ref := "lin_oauth_" + org + "_refresh_secret"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  tok,
			"refresh_token": ref,
			"token_type":    "Bearer",
			"expires_in":    3600,
			"scope":         "read,write",
		})
	}))
	t.Cleanup(rig.tokenSrv.Close)

	rig.store = linear.NewAccountStore(accPath,
		linear.WithLegacyPaths(keyPath, oauthPath),
		linear.WithAccountTokenURL(rig.tokenSrv.URL),
		linear.WithAccountClock(func() time.Time {
			rig.mu.Lock()
			defer rig.mu.Unlock()
			return rig.now
		}),
	)

	ops := &mockTmuxOps{listServersResult: []string{"ws-a", "ws-b"}}
	router, srv := NewTestRouterAndServer(slog.New(slog.NewTextHandler(io.Discard, nil)), &mockSessionFetcher{}, ops, "test-host")
	rig.router, rig.srv = router, srv
	srv.nowFn = func() time.Time {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		return rig.now
	}
	srv.SetLinearAccountStore(rig.store)
	srv.SetLinearEndpoints(rig.gqlSrv.URL, "https://linear.test/oauth/authorize", rig.tokenSrv.URL)
	srv.SetLinearOAuthClientIDProvider(func() string { return "cfg-client-id" })
	srv.plans.listServers = ops.ListServers
	srv.plans.boundProject = func(_ context.Context, server string) (string, error) {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		return rig.bindings[server], nil
	}
	srv.plans.bindProject = func(_ context.Context, server, slug string) error {
		rig.mu.Lock()
		defer rig.mu.Unlock()
		rig.bindings[server] = slug
		return nil
	}
	srv.plans.issueWindows = func(_ context.Context, _ string) ([]tmux.PlanIssueWindow, error) {
		return nil, nil
	}
	return rig
}

func assertNoSecrets(t *testing.T, body string, secrets ...string) {
	t.Helper()
	for _, sec := range secrets {
		if sec != "" && strings.Contains(body, sec) {
			t.Fatalf("response leaked secret %q: %s", sec, body)
		}
	}
}

func TestLinearAuth_StatusKeyAndRemoveRoutes(t *testing.T) {
	rig := newLinearAuthTestRig(t)
	rig.srv.initSSEHub()
	conn := newTestStateConn(rig.srv.sseHub, "auth-sse", 16)
	rig.srv.sseHub.replayGlobalSlots(conn)
	t.Cleanup(func() { rig.srv.sseHub.dropStateConn(conn) })

	// 1. Initial unconfigured status.
	req := httptest.NewRequest(http.MethodGet, "/api/linear/auth/status", nil)
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var st linearAuthStatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Configured || st.EnvOverride || !st.OAuthClientIDConfigured || len(st.Accounts) != 0 {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	// 2. Reject invalid / empty API keys (400).
	for _, badBody := range []string{`{}`, `{"api_key":""}`, `{"api_key":"short"}`, `{"api_key":"lin_api_bad space"}`} {
		req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/key", strings.NewReader(badBody))
		rec = httptest.NewRecorder()
		rig.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST /key %s -> %d (%s), want 400", badBody, rec.Code, rec.Body.String())
		}
	}

	// 3. Linear 401 rejection redacts the candidate key.
	const badSecret = "lin_api_unknown_secret_999"
	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/key", strings.NewReader(`{"api_key":"`+badSecret+`"}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on invalid Linear key, got %d: %s", rec.Code, rec.Body.String())
	}
	assertNoSecrets(t, rec.Body.String(), badSecret)

	// 4. Upstream 502 redacts the candidate key.
	rig.mock.mu.Lock()
	rig.mock.failViewer = true
	rig.mock.viewerCode = http.StatusBadGateway
	rig.mock.mu.Unlock()
	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/key", strings.NewReader(`{"api_key":"lin_api_acme_secret_222"}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on upstream failure, got %d: %s", rec.Code, rec.Body.String())
	}
	assertNoSecrets(t, rec.Body.String(), "lin_api_acme_secret_222")
	rig.mock.mu.Lock()
	rig.mock.failViewer = false
	rig.mock.mu.Unlock()

	// 5. Connect acme via POST /api/linear/auth/key -> 0600 file + SSE notification + zero secret echoed.
	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/key", strings.NewReader(`{"api_key":"lin_api_acme_secret_222"}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /key acme = %d: %s", rec.Code, rec.Body.String())
	}
	assertNoSecrets(t, rec.Body.String(), "lin_api_acme_secret_222")
	var saved linear.AccountMetadata
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.OrgSlug != "acme" || saved.OrgName != "Acme Corp" || saved.AuthKind != linear.AccountAuthKindAPIKey || saved.ViewerEmail != "dev@acme.com" {
		t.Fatalf("unexpected saved metadata: %+v", saved)
	}
	info, err := os.Stat(rig.store.AccountsPath())
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("accounts file stat: info=%v err=%v", info, err)
	}
	if frames := plansFrames(t, conn); len(frames) == 0 {
		t.Fatal("expected plans SSE frame after POST /api/linear/auth/key")
	}

	// 6. Status lists acme; LINEAR_API_KEY env override surfaces as non-removable and returns 409 on remove.
	t.Setenv(linear.EnvAPIKey, "lin_api_env_secret_777")
	req = httptest.NewRequest(http.MethodGet, "/api/linear/auth/status", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	assertNoSecrets(t, rec.Body.String(), "lin_api_env_secret_777", "lin_api_acme_secret_222")
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Configured || !st.EnvOverride || len(st.Accounts) != 2 {
		t.Fatalf("expected env + acme in status, got %+v", st)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/remove", strings.NewReader(`{"org_slug":"env"}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("removing env override = %d (%s), want 409", rec.Code, rec.Body.String())
	}
	t.Setenv(linear.EnvAPIKey, "")

	// 7. Invalid / unknown remove targets -> 400 / 404.
	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/remove", strings.NewReader(`{"org_slug":"../bad"}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid remove org_slug = %d, want 400", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/remove", strings.NewReader(`{"org_slug":"unknown"}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown remove org_slug = %d, want 404", rec.Code)
	}

	// 8. Remove acme -> 200 OK, drops partition, SSE notified.
	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/remove", strings.NewReader(`{"org_slug":"acme"}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("remove acme = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Configured || len(st.Accounts) != 0 {
		t.Fatalf("expected empty accounts after remove, got %+v", st)
	}
}

func TestLinearOAuth_StartCallbackCompleteAndOriginDerivation(t *testing.T) {
	rig := newLinearAuthTestRig(t)

	// 1. Empty setting falls back to built-in default public PKCE app + shll.ai callback.
	rig.srv.SetLinearOAuthClientIDProvider(func() string { return "" })
	req := httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/start", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("default oauth/start = %d: %s", rec.Code, rec.Body.String())
	}
	var defStart linearOAuthStartResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &defStart); err != nil {
		t.Fatal(err)
	}
	if defStart.RedirectURI != linear.DefaultOAuthRedirectURI {
		t.Fatalf("default redirect_uri = %q, want %q", defStart.RedirectURI, linear.DefaultOAuthRedirectURI)
	}
	defAuthURL, err := url.Parse(defStart.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	if defAuthURL.Query().Get("client_id") != linear.DefaultOAuthClientID {
		t.Fatalf("default client_id = %q, want %q", defAuthURL.Query().Get("client_id"), linear.DefaultOAuthClientID)
	}

	// Reject malformed client_id (whitespace) and non-loopback http redirect_uri.
	for _, badBody := range []string{
		`{"client_id":"bad id"}`,
		`{"redirect_uri":"http://evil.example.com/callback"}`,
		`{"redirect_uri":"https://shll.ai/oauth/linear/callback/?foo=bar"}`,
	} {
		req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/start", strings.NewReader(badBody))
		rec = httptest.NewRecorder()
		rig.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("bad oauth/start %s = %d, want 400", badBody, rec.Code)
		}
	}

	rig.srv.SetLinearOAuthClientIDProvider(func() string { return "cfg-client-id" })
	rig.srv.SetLinearOAuthRedirectURIProvider(func() string { return "https://box.ts.net/api/linear/auth/oauth/callback" })

	// 2. Configured redirect_uri + full redirect callback flow.
	var lastChallenge string
	var verifiedPKCE atomic.Bool
	rig.oauthCheck = func(_ string, verifier, redirectURI string) {
		sum := sha256.Sum256([]byte(verifier))
		if base64.RawURLEncoding.EncodeToString(sum[:]) == lastChallenge && redirectURI == "https://box.ts.net/api/linear/auth/oauth/callback" {
			verifiedPKCE.Store(true)
		}
	}

	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/start", strings.NewReader(`{}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("oauth/start = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "code_verifier") {
		t.Fatalf("oauth/start leaked code_verifier: %s", rec.Body.String())
	}
	var startRes linearOAuthStartResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &startRes); err != nil {
		t.Fatal(err)
	}
	if startRes.RedirectURI != "https://box.ts.net/api/linear/auth/oauth/callback" {
		t.Fatalf("redirect_uri = %q", startRes.RedirectURI)
	}
	authURL, err := url.Parse(startRes.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	if authURL.Query().Get("code_challenge_method") != "S256" || authURL.Query().Get("redirect_uri") != startRes.RedirectURI {
		t.Fatalf("unexpected authorize_url query: %s", authURL.RawQuery)
	}
	lastChallenge = authURL.Query().Get("code_challenge")

	// Callback exchanges code, persists shllai, and redirects 302 to /?settings=connections.
	cbReq := httptest.NewRequest(http.MethodGet, "/api/linear/auth/oauth/callback?code=code-shllai&state="+url.QueryEscape(startRes.State), nil)
	cbRec := httptest.NewRecorder()
	rig.router.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusFound || cbRec.Header().Get("Location") != "/?settings=connections" {
		t.Fatalf("callback redirect = %d location=%q body=%s", cbRec.Code, cbRec.Header().Get("Location"), cbRec.Body.String())
	}
	if !verifiedPKCE.Load() {
		t.Fatal("PKCE verifier did not match S256 challenge or redirect_uri")
	}

	// Replaying the consumed state must fail with 400.
	replayReq := httptest.NewRequest(http.MethodGet, "/api/linear/auth/oauth/callback?code=code-shllai&state="+url.QueryEscape(startRes.State), nil)
	replayRec := httptest.NewRecorder()
	rig.router.ServeHTTP(replayRec, replayReq)
	if replayRec.Code != http.StatusBadRequest {
		t.Fatalf("state replay = %d, want 400", replayRec.Code)
	}

	// 3. Popup mode with explicit loopback redirect_uri + Linear error handling.
	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/start", strings.NewReader(`{"popup":true,"redirect_uri":"http://127.0.0.1:6123/api/linear/auth/oauth/callback"}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("popup start = %d", rec.Code)
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &startRes)
	if startRes.RedirectURI != "http://127.0.0.1:6123/api/linear/auth/oauth/callback" {
		t.Fatalf("localhost redirect_uri = %q", startRes.RedirectURI)
	}
	errCb := httptest.NewRequest(http.MethodGet, "/api/linear/auth/oauth/callback?error=access_denied&error_description=User%20denied&state="+url.QueryEscape(startRes.State), nil)
	errRec := httptest.NewRecorder()
	rig.router.ServeHTTP(errRec, errCb)
	if errRec.Code != http.StatusBadRequest || !strings.Contains(errRec.Body.String(), "hexokit:linear-oauth") || !strings.Contains(errRec.Body.String(), "access_denied") {
		t.Fatalf("popup error callback = %d body=%s", errRec.Code, errRec.Body.String())
	}

	// 4. Popup success + manual completion via POST /api/linear/auth/oauth/complete (callback_url).
	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/start", strings.NewReader(`{"popup":true,"redirect_uri":"http://localhost:6123/api/linear/auth/oauth/callback"}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &startRes)
	popCb := httptest.NewRequest(http.MethodGet, "/api/linear/auth/oauth/callback?code=code-shllai&state="+url.QueryEscape(startRes.State), nil)
	popRec := httptest.NewRecorder()
	rig.router.ServeHTTP(popRec, popCb)
	if popRec.Code != http.StatusOK || !strings.Contains(popRec.Body.String(), "window.close()") || !strings.Contains(popRec.Body.String(), `"org_slug":"shllai"`) {
		t.Fatalf("popup success = %d body=%s", popRec.Code, popRec.Body.String())
	}

	// Manual completion for acme using callback_url.
	rig.oauthCheck = nil
	rig.srv.SetLinearOAuthRedirectURIProvider(nil)
	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/start", strings.NewReader(`{}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("manual start = %d: %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &startRes)
	if startRes.RedirectURI != linear.DefaultOAuthRedirectURI {
		t.Fatalf("manual start redirect_uri = %q, want %q", startRes.RedirectURI, linear.DefaultOAuthRedirectURI)
	}

	compReq := httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/complete", strings.NewReader(`{"callback_url":"`+linear.DefaultOAuthRedirectURI+`?code=code-acme&state=`+url.QueryEscape(startRes.State)+`"}`))
	compRec := httptest.NewRecorder()
	rig.router.ServeHTTP(compRec, compReq)
	if compRec.Code != http.StatusOK {
		t.Fatalf("oauth/complete = %d: %s", compRec.Code, compRec.Body.String())
	}
	assertNoSecrets(t, compRec.Body.String(), "lin_oauth_acme_access_secret", "lin_oauth_acme_refresh_secret")
	var meta linear.AccountMetadata
	if err := json.Unmarshal(compRec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.OrgSlug != "acme" || meta.AuthKind != linear.AccountAuthKindOAuth {
		t.Fatalf("unexpected oauth/complete metadata: %+v", meta)
	}

	// 5. Expired state is rejected cleanly.
	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/start", strings.NewReader(`{}`))
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &startRes)
	rig.mu.Lock()
	rig.now = rig.now.Add(15 * time.Minute)
	rig.mu.Unlock()
	expReq := httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/complete", strings.NewReader(`{"state":"`+startRes.State+`","code":"code-acme"}`))
	expRec := httptest.NewRecorder()
	rig.router.ServeHTTP(expRec, expReq)
	if expRec.Code != http.StatusBadRequest {
		t.Fatalf("expired state = %d, want 400", expRec.Code)
	}
}

func TestMultiOrgPlans_FanOutQualifiedBindingAndRateLimitIsolation(t *testing.T) {
	rig := newLinearAuthTestRig(t)

	// Connect shllai and acme via POST /api/linear/auth/key.
	for _, key := range []string{"lin_api_shllai_secret_111", "lin_api_acme_secret_222"} {
		req := httptest.NewRequest(http.MethodPost, "/api/linear/auth/key", strings.NewReader(`{"api_key":"`+key+`"}`))
		rec := httptest.NewRecorder()
		rig.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("connect %s = %d: %s", key, rec.Code, rec.Body.String())
		}
	}

	// 1. GET /api/plans?include_unbound=1 fans out across both orgs with org_slug/org_name.
	req := httptest.NewRequest(http.MethodGet, "/api/plans?include_unbound=1", nil)
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plans = %d: %s", rec.Code, rec.Body.String())
	}
	assertNoSecrets(t, rec.Body.String(), "lin_api_shllai_secret_111", "lin_api_acme_secret_222")
	var list struct {
		Configured bool `json:"configured"`
		Plans      []struct {
			SlugID     string   `json:"slug_id"`
			OrgSlug    string   `json:"org_slug"`
			OrgName    string   `json:"org_name"`
			Workspaces []string `json:"workspaces"`
			Name       string   `json:"name"`
			URL        string   `json:"url"`
			Stale      bool     `json:"stale"`
		} `json:"plans"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if !list.Configured || len(list.Plans) != 2 {
		t.Fatalf("expected 2 multi-org plans, got %+v", list)
	}
	orgs := []string{list.Plans[0].OrgSlug, list.Plans[1].OrgSlug}
	slices.Sort(orgs)
	if !slices.Equal(orgs, []string{"acme", "shllai"}) {
		t.Fatalf("unexpected org_slugs: %v", orgs)
	}

	// 2. Bind ws-a to acme project -> persists qualified "acme:a1b2c3d4e5f6".
	bindReq := httptest.NewRequest(http.MethodPost, "/api/plans/acme:a1b2c3d4e5f6/bind", strings.NewReader(`{"server":"ws-a"}`))
	bindRec := httptest.NewRecorder()
	rig.router.ServeHTTP(bindRec, bindReq)
	if bindRec.Code != http.StatusOK {
		t.Fatalf("bind = %d: %s", bindRec.Code, bindRec.Body.String())
	}
	rig.mu.Lock()
	storedBinding := rig.bindings["ws-a"]
	rig.mu.Unlock()
	if storedBinding != "acme:a1b2c3d4e5f6" {
		t.Fatalf("expected qualified binding acme:a1b2c3d4e5f6, got %q", storedBinding)
	}

	// GET /api/plans/acme:a1b2c3d4e5f6 includes org_slug and org_name.
	detReq := httptest.NewRequest(http.MethodGet, "/api/plans/acme:a1b2c3d4e5f6", nil)
	detRec := httptest.NewRecorder()
	rig.router.ServeHTTP(detRec, detReq)
	if detRec.Code != http.StatusOK {
		t.Fatalf("GET plan detail = %d: %s", detRec.Code, detRec.Body.String())
	}
	var detail planDetail
	if err := json.Unmarshal(detRec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Project.OrgSlug != "acme" || detail.Project.OrgName != "Acme Corp" {
		t.Fatalf("unexpected detail.Project org metadata: %+v", detail.Project)
	}

	// 3. Rate-limit acme -> acme refresh serves stale, shllai remains unpaused & fresh, status reports acme paused.
	rig.mock.mu.Lock()
	rig.mock.rateLimited["acme"] = true
	rig.mock.mu.Unlock()

	refAcm := httptest.NewRequest(http.MethodPost, "/api/plans/acme:a1b2c3d4e5f6/refresh", nil)
	refAcmRec := httptest.NewRecorder()
	rig.router.ServeHTTP(refAcmRec, refAcm)
	if refAcmRec.Code != http.StatusOK {
		t.Fatalf("acme refresh stale = %d: %s", refAcmRec.Code, refAcmRec.Body.String())
	}
	var acmDetail planDetail
	_ = json.Unmarshal(refAcmRec.Body.Bytes(), &acmDetail)
	if !acmDetail.Stale {
		t.Fatalf("expected acme detail Stale=true after 429")
	}

	refShl := httptest.NewRequest(http.MethodPost, "/api/plans/shllai:573761b6c268/refresh", nil)
	refShlRec := httptest.NewRecorder()
	rig.router.ServeHTTP(refShlRec, refShl)
	if refShlRec.Code != http.StatusOK {
		t.Fatalf("shllai refresh = %d: %s", refShlRec.Code, refShlRec.Body.String())
	}
	var shlDetail planDetail
	_ = json.Unmarshal(refShlRec.Body.Bytes(), &shlDetail)
	if shlDetail.Stale {
		t.Fatalf("shllai must NOT be paused/stale when acme is rate-limited")
	}

	// Status includes per-account RateLimit state (acme paused, shllai unpaused).
	stReq := httptest.NewRequest(http.MethodGet, "/api/linear/auth/status", nil)
	stRec := httptest.NewRecorder()
	rig.router.ServeHTTP(stRec, stReq)
	var st linearAuthStatusResponse
	_ = json.Unmarshal(stRec.Body.Bytes(), &st)
	var acmRL, shlRL *linear.RateLimitState
	for _, acc := range st.Accounts {
		if acc.OrgSlug == "acme" {
			acmRL = acc.RateLimit
		}
		if acc.OrgSlug == "shllai" {
			shlRL = acc.RateLimit
		}
	}
	if acmRL == nil || acmRL.PausedUntil.IsZero() {
		t.Fatalf("expected acme PausedUntil populated in status, got %+v", acmRL)
	}
	if shlRL == nil || !shlRL.PausedUntil.IsZero() {
		t.Fatalf("expected shllai unpaused in status, got %+v", shlRL)
	}

	// 4. ?account= filter restricts GET /api/plans to that org.
	filtReq := httptest.NewRequest(http.MethodGet, "/api/plans?include_unbound=1&account=shllai", nil)
	filtRec := httptest.NewRecorder()
	rig.router.ServeHTTP(filtRec, filtReq)
	if filtRec.Code != http.StatusOK {
		t.Fatalf("filtered list = %d: %s", filtRec.Code, filtRec.Body.String())
	}
	list.Plans = nil
	if err := json.Unmarshal(filtRec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Plans) != 1 || list.Plans[0].OrgSlug != "shllai" {
		t.Fatalf("expected only shllai plan with ?account=shllai, got %+v", list.Plans)
	}

	// 5. LINEAR_API_KEY env override works cleanly alongside multi-account code.
	_ = rig.store.ClearAll()
	rig.srv.SetLinearAccountStore(rig.store)
	rig.mu.Lock()
	rig.bindings = map[string]string{}
	rig.mu.Unlock()
	t.Setenv(linear.EnvAPIKey, "lin_api_shllai_secret_111")
	envReq := httptest.NewRequest(http.MethodGet, "/api/plans?include_unbound=1", nil)
	envRec := httptest.NewRecorder()
	rig.router.ServeHTTP(envRec, envReq)
	if envRec.Code != http.StatusOK {
		t.Fatalf("env override GET /api/plans = %d: %s", envRec.Code, envRec.Body.String())
	}
	assertNoSecrets(t, envRec.Body.String(), "lin_api_shllai_secret_111")
	list.Plans = nil
	if err := json.Unmarshal(envRec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if !list.Configured || len(list.Plans) != 1 || list.Plans[0].SlugID != "573761b6c268" {
		t.Fatalf("unexpected env override plans: %+v", list)
	}
}

func TestMultiOrgPlanWatcher_PartitionsProbesPerAccount(t *testing.T) {
	rig := newLinearAuthTestRig(t)
	for _, key := range []string{"lin_api_shllai_secret_111", "lin_api_acme_secret_222"} {
		req := httptest.NewRequest(http.MethodPost, "/api/linear/auth/key", strings.NewReader(`{"api_key":"`+key+`"}`))
		rec := httptest.NewRecorder()
		rig.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("connect %s = %d: %s", key, rec.Code, rec.Body.String())
		}
	}
	rig.mu.Lock()
	rig.bindings["ws-a"] = "shllai:573761b6c268"
	rig.bindings["ws-b"] = "acme:a1b2c3d4e5f6"
	rig.mu.Unlock()

	rig.srv.initSSEHub()
	conn := newTestStateConn(rig.srv.sseHub, "watch-multi", 16)
	rig.srv.sseHub.replayGlobalSlots(conn)
	t.Cleanup(func() { rig.srv.sseHub.dropStateConn(conn) })

	watch := newPlanWatcher(rig.srv)
	watch.probeWait = 2 * time.Second
	watch.pass(context.Background())

	frames := plansFrames(t, conn)
	if len(frames) == 0 {
		t.Fatal("expected plans SSE frame from multi-org watcher pass")
	}
	last := frames[len(frames)-1]
	if !slices.Contains(last.Projects, "573761b6c268") || !slices.Contains(last.Projects, "a1b2c3d4e5f6") {
		t.Fatalf("expected both org projects in watcher plans frame, got %+v", last.Projects)
	}
}

func TestEnvBindInvalidatesEnvPartitionCache(t *testing.T) {
	rig := newLinearAuthTestRig(t)
	t.Setenv(linear.EnvAPIKey, "lin_api_shllai_secret_111")

	// Warm the env partition cache before binding (content is initially "").
	preRec := httptest.NewRecorder()
	rig.router.ServeHTTP(preRec, httptest.NewRequest(http.MethodGet, "/api/plans/573761b6c268", nil))
	if preRec.Code != http.StatusOK {
		t.Fatalf("warm GET = %d: %s", preRec.Code, preRec.Body.String())
	}

	// Bind stamps owner_host onto project content; handlePlanBind must invalidate the "env" partition.
	bindRec := httptest.NewRecorder()
	rig.router.ServeHTTP(bindRec, httptest.NewRequest(http.MethodPost, "/api/plans/573761b6c268/bind", strings.NewReader(`{"server":"ws-a"}`)))
	if bindRec.Code != http.StatusOK {
		t.Fatalf("bind = %d: %s", bindRec.Code, bindRec.Body.String())
	}

	// Subsequent GET must observe the freshly stamped owner_host rather than stale pre-bind cache.
	postRec := httptest.NewRecorder()
	rig.router.ServeHTTP(postRec, httptest.NewRequest(http.MethodGet, "/api/plans/573761b6c268", nil))
	if postRec.Code != http.StatusOK {
		t.Fatalf("post-bind GET = %d: %s", postRec.Code, postRec.Body.String())
	}
	var detail planDetail
	if err := json.Unmarshal(postRec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Project.Policy.OwnerHost != "test-host" {
		t.Fatalf("expected invalidated env cache to return owner_host=test-host, got %+v", detail.Project.Policy)
	}
}

func TestUnconfiguredPlanList_MergesMixedBareAndQualifiedWorkspaces(t *testing.T) {
	rig := newLinearAuthTestRig(t)
	rig.mu.Lock()
	rig.bindings["ws-a"] = "573761b6c268"
	rig.bindings["ws-b"] = "shllai:573761b6c268"
	rig.mu.Unlock()

	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/plans", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plans unconfigured = %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Configured bool `json:"configured"`
		Plans      []struct {
			SlugID     string   `json:"slug_id"`
			OrgSlug    string   `json:"org_slug"`
			Workspaces []string `json:"workspaces"`
		} `json:"plans"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Configured || len(list.Plans) != 1 {
		t.Fatalf("expected 1 merged unconfigured plan row, got %+v", list)
	}
	if !slices.Equal(list.Plans[0].Workspaces, []string{"ws-a", "ws-b"}) || list.Plans[0].OrgSlug != "shllai" {
		t.Fatalf("expected merged workspaces [ws-a ws-b] and org_slug=shllai, got %+v", list.Plans[0])
	}
}

func TestLinearOAuth_TrustedRedirectOriginsAndReconnect(t *testing.T) {
	rig := newLinearAuthTestRig(t)
	rig.srv.SetLinearOAuthClientIDProvider(func() string { return "cfg-client-id" })

	// 1. Reject untrusted explicit redirect_uri values (non-loopback http, bad scheme, userinfo, query, fragment).
	for _, bad := range []string{
		"http://evil.example/cb",
		"javascript:alert(1)",
		"ftp://my.app/cb",
		"https://user:pass@my.app/cb",
		"https://my.app/cb?extra=1",
		"https://my.app/cb#frag",
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/start", strings.NewReader(`{"redirect_uri":"`+bad+`"}`))
		rec := httptest.NewRecorder()
		rig.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("explicit redirect_uri %q = %d, want 400 (body=%s)", bad, rec.Code, rec.Body.String())
		}
	}

	// Loopback HTTP explicit redirect_uri is allowed.
	req := httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/start", strings.NewReader(`{"redirect_uri":"http://127.0.0.1:18492/callback"}`))
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("loopback explicit redirect_uri = %d: %s", rec.Code, rec.Body.String())
	}

	// Spoofed plain-HTTP non-loopback Host header never influences redirect_uri — always resolves to DefaultOAuthRedirectURI.
	req = httptest.NewRequest(http.MethodPost, "/api/linear/auth/oauth/start", strings.NewReader(`{}`))
	req.Host = "evil.example"
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("fallback start = %d: %s", rec.Code, rec.Body.String())
	}
	var startRes linearOAuthStartResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &startRes)
	if startRes.RedirectURI != linear.DefaultOAuthRedirectURI {
		t.Fatalf("spoofed Host produced redirect_uri %q, want %q", startRes.RedirectURI, linear.DefaultOAuthRedirectURI)
	}

	// 2. Reconnect: connect shllai via API key, then upgrade to OAuth and verify added_at is preserved,
	// auth_kind switches to oauth, and file stays 0600 with zero secret leakage.
	keyRec := httptest.NewRecorder()
	rig.router.ServeHTTP(keyRec, httptest.NewRequest(http.MethodPost, "/api/linear/auth/key", strings.NewReader(`{"api_key":"lin_api_shllai_secret_111"}`)))
	if keyRec.Code != http.StatusOK {
		t.Fatalf("initial key save = %d: %s", keyRec.Code, keyRec.Body.String())
	}
	var firstMeta linear.AccountMetadata
	_ = json.Unmarshal(keyRec.Body.Bytes(), &firstMeta)

	rig.mu.Lock()
	rig.now = rig.now.Add(5 * time.Minute)
	rig.mu.Unlock()

	cbReq := httptest.NewRequest(http.MethodGet, "/api/linear/auth/oauth/callback?code=code-shllai&state="+url.QueryEscape(startRes.State), nil)
	cbRec := httptest.NewRecorder()
	rig.router.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusFound {
		t.Fatalf("reconnect callback = %d: %s", cbRec.Code, cbRec.Body.String())
	}

	stRec := httptest.NewRecorder()
	rig.router.ServeHTTP(stRec, httptest.NewRequest(http.MethodGet, "/api/linear/auth/status", nil))
	if stRec.Code != http.StatusOK {
		t.Fatalf("status after reconnect = %d", stRec.Code)
	}
	assertNoSecrets(t, stRec.Body.String(), "lin_api_shllai_secret_111", "lin_oauth_shllai_access_secret", "lin_oauth_shllai_refresh_secret")
	var st linearAuthStatusResponse
	_ = json.Unmarshal(stRec.Body.Bytes(), &st)
	if len(st.Accounts) != 1 || st.Accounts[0].OrgSlug != "shllai" || st.Accounts[0].AuthKind != linear.AccountAuthKindOAuth {
		t.Fatalf("expected shllai upgraded to oauth: %+v", st.Accounts)
	}
	if st.Accounts[0].AddedAt == nil || firstMeta.AddedAt == nil || !st.Accounts[0].AddedAt.Equal(*firstMeta.AddedAt) {
		t.Fatalf("reconnect did not preserve added_at: first=%v after=%v", firstMeta.AddedAt, st.Accounts[0].AddedAt)
	}
	if info, err := os.Stat(rig.store.AccountsPath()); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("accounts file mode after reconnect = %v (err=%v), want 0600", info.Mode().Perm(), err)
	}
}

func TestLinearAuthAndPlans_RealHTTPMultiOrgWorkflow(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	rig := newLinearAuthTestRig(t)
	rig.srv.SetLinearOAuthClientIDProvider(nil) // Use real settings.Load().LinearOAuthClientID via /api/settings.
	apiSrv := httptest.NewServer(rig.router)
	defer apiSrv.Close()
	httpClient := apiSrv.Client()

	doJSON := func(method, path, body string) (int, string) {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, apiSrv.URL+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := httpClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(raw)
	}

	// 1. Initial status has zero connected accounts, built-in default public OAuth app active.
	code, raw := doJSON(http.MethodGet, "/api/linear/auth/status", "")
	if code != http.StatusOK {
		t.Fatalf("initial status = %d: %s", code, raw)
	}
	var st linearAuthStatusResponse
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		t.Fatal(err)
	}
	if st.Configured || !st.OAuthClientIDConfigured || !st.UsingDefaultOAuthApp || st.OAuthRedirectURI != linear.DefaultOAuthRedirectURI || len(st.Accounts) != 0 {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	// 2. Persist custom linear.oauth_client_id + linear.oauth_redirect_uri through /api/settings.
	code, raw = doJSON(http.MethodPost, "/api/settings", `{"linear.oauth_client_id":"lin_client_real_http","linear.oauth_redirect_uri":"https://custom.example.com/linear/cb"}`)
	if code != http.StatusOK {
		t.Fatalf("POST /api/settings = %d: %s", code, raw)
	}
	code, raw = doJSON(http.MethodGet, "/api/linear/auth/status", "")
	if code != http.StatusOK {
		t.Fatalf("status after client_id = %d: %s", code, raw)
	}
	_ = json.Unmarshal([]byte(raw), &st)
	if !st.OAuthClientIDConfigured || st.UsingDefaultOAuthApp || st.OAuthRedirectURI != "https://custom.example.com/linear/cb" {
		t.Fatalf("expected custom oauth app after /api/settings write: %+v", st)
	}

	// 3. Start OAuth (popup=true) and complete via real callback -> hexokit:linear-oauth postMessage connects shllai.
	code, raw = doJSON(http.MethodPost, "/api/linear/auth/oauth/start", `{"popup":true}`)
	if code != http.StatusOK {
		t.Fatalf("oauth/start = %d: %s", code, raw)
	}
	var start1 linearOAuthStartResponse
	_ = json.Unmarshal([]byte(raw), &start1)
	cbCode, cbBody := doJSON(http.MethodGet, "/api/linear/auth/oauth/callback?code=code-shllai&state="+url.QueryEscape(start1.State), "")
	if cbCode != http.StatusOK || !strings.Contains(cbBody, `"type":"hexokit:linear-oauth"`) || !strings.Contains(cbBody, `"org_slug":"shllai"`) {
		t.Fatalf("popup callback = %d: %s", cbCode, cbBody)
	}
	assertNoSecrets(t, cbBody, "lin_oauth_shllai_access_secret", "lin_oauth_shllai_refresh_secret")

	// 4. Same-org reconnect via manual paste fallback updates shllai without duplicating it.
	code, raw = doJSON(http.MethodPost, "/api/linear/auth/oauth/start", `{"popup":true}`)
	if code != http.StatusOK {
		t.Fatalf("reconnect oauth/start = %d: %s", code, raw)
	}
	var start2 linearOAuthStartResponse
	_ = json.Unmarshal([]byte(raw), &start2)
	cbURL := start2.RedirectURI + "?code=code-shllai&state=" + url.QueryEscape(start2.State)
	code, raw = doJSON(http.MethodPost, "/api/linear/auth/oauth/complete", `{"callback_url":"`+cbURL+`"}`)
	if code != http.StatusOK {
		t.Fatalf("oauth/complete reconnect = %d: %s", code, raw)
	}

	// 5. Invalid API key fails with 401 and redacts the secret from the HTTP response.
	badSecret := "lin_api_bad_redacted_secret_99999"
	code, raw = doJSON(http.MethodPost, "/api/linear/auth/key", `{"api_key":"`+badSecret+`"}`)
	if code != http.StatusUnauthorized {
		t.Fatalf("invalid key = %d, want 401: %s", code, raw)
	}
	assertNoSecrets(t, raw, badSecret)

	// 6. Add second org (acme) via Personal API key without replacing shllai.
	acmeSecret := "lin_api_acme_secret_222"
	code, raw = doJSON(http.MethodPost, "/api/linear/auth/key", `{"api_key":"`+acmeSecret+`"}`)
	if code != http.StatusOK {
		t.Fatalf("acme key = %d: %s", code, raw)
	}
	assertNoSecrets(t, raw, acmeSecret)

	code, raw = doJSON(http.MethodGet, "/api/linear/auth/status", "")
	if code != http.StatusOK {
		t.Fatalf("multi-org status = %d: %s", code, raw)
	}
	assertNoSecrets(t, raw, acmeSecret, "lin_oauth_shllai_access_secret", "lin_oauth_shllai_refresh_secret")
	_ = json.Unmarshal([]byte(raw), &st)
	if len(st.Accounts) != 2 {
		t.Fatalf("expected 2 connected accounts (shllai + acme), got %+v", st.Accounts)
	}

	// 7. GET /api/plans?include_unbound=1 returns both orgs with org_slug & org_name.
	code, raw = doJSON(http.MethodGet, "/api/plans?include_unbound=1", "")
	if code != http.StatusOK {
		t.Fatalf("GET /api/plans = %d: %s", code, raw)
	}
	var list struct {
		Configured bool `json:"configured"`
		Plans      []struct {
			SlugID  string `json:"slug_id"`
			OrgSlug string `json:"org_slug"`
			OrgName string `json:"org_name"`
		} `json:"plans"`
	}
	_ = json.Unmarshal([]byte(raw), &list)
	if !list.Configured || len(list.Plans) != 2 {
		t.Fatalf("expected 2 plans across both orgs, got %+v", list)
	}

	// 8. Scoped reads and mutations for BOTH orgs using bare slug_id (as the UI sends).
	code, raw = doJSON(http.MethodGet, "/api/plans/573761b6c268", "")
	if code != http.StatusOK || !strings.Contains(raw, `"org_slug":"shllai"`) {
		t.Fatalf("GET shllai plan = %d: %s", code, raw)
	}
	code, raw = doJSON(http.MethodGet, "/api/plans/a1b2c3d4e5f6", "")
	if code != http.StatusOK || !strings.Contains(raw, `"org_slug":"acme"`) {
		t.Fatalf("GET acme plan = %d: %s", code, raw)
	}
	code, raw = doJSON(http.MethodPost, "/api/plans/573761b6c268/policy", `{"merge_mode":"stacked-prs"}`)
	if code != http.StatusOK {
		t.Fatalf("POST shllai policy = %d: %s", code, raw)
	}
	code, raw = doJSON(http.MethodPost, "/api/plans/a1b2c3d4e5f6/policy", `{"merge_mode":"plain"}`)
	if code != http.StatusOK {
		t.Fatalf("POST acme policy = %d: %s", code, raw)
	}
	code, raw = doJSON(http.MethodPost, "/api/plans/573761b6c268/bind", `{"server":"ws-a"}`)
	if code != http.StatusOK || !strings.Contains(raw, `"org_slug":"shllai"`) {
		t.Fatalf("POST shllai bind = %d: %s", code, raw)
	}

	rig.mock.mu.Lock()
	updates := slices.Clone(rig.mock.projectUpdates)
	rig.mock.mu.Unlock()
	if !slices.Equal(updates, []string{"shllai:p-shl-1", "acme:p-acm-1", "shllai:p-shl-1"}) {
		t.Fatalf("expected org-scoped mutations [shllai:p-shl-1 acme:p-acm-1 shllai:p-shl-1], got %v", updates)
	}

	// 9. Disconnect acme -> acme disappears from status & plans, shllai reads & mutations remain intact.
	code, raw = doJSON(http.MethodPost, "/api/linear/auth/remove", `{"org_slug":"acme"}`)
	if code != http.StatusOK {
		t.Fatalf("remove acme = %d: %s", code, raw)
	}
	_ = json.Unmarshal([]byte(raw), &st)
	if len(st.Accounts) != 1 || st.Accounts[0].OrgSlug != "shllai" {
		t.Fatalf("expected only shllai after removing acme, got %+v", st.Accounts)
	}

	code, raw = doJSON(http.MethodGet, "/api/plans?include_unbound=1", "")
	if code != http.StatusOK {
		t.Fatalf("GET /api/plans after remove = %d: %s", code, raw)
	}
	list.Plans = nil
	_ = json.Unmarshal([]byte(raw), &list)
	if len(list.Plans) != 1 || list.Plans[0].OrgSlug != "shllai" {
		t.Fatalf("expected only shllai plan after removing acme, got %+v", list.Plans)
	}

	// Disconnected acme plan read fails; shllai read + mutation keep working.
	code, _ = doJSON(http.MethodGet, "/api/plans/acme:a1b2c3d4e5f6", "")
	if code == http.StatusOK {
		t.Fatalf("expected disconnected acme plan read to fail, got 200")
	}
	code, raw = doJSON(http.MethodPost, "/api/plans/573761b6c268/policy", `{"merge_mode":"merge-auto"}`)
	if code != http.StatusOK {
		t.Fatalf("shllai policy mutation after acme disconnect = %d: %s", code, raw)
	}
}
