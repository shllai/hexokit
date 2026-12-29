package linear

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGeneratePKCEAndLoopbackValidation(t *testing.T) {
	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		t.Fatalf("GeneratePKCE: %v", err)
	}
	if len(verifier) < 43 {
		t.Fatalf("verifier too short: %d", len(verifier))
	}
	sum := sha256.Sum256([]byte(verifier))
	wantChallenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if challenge != wantChallenge {
		t.Fatalf("challenge = %q, want %q", challenge, wantChallenge)
	}

	for _, okURI := range []string{
		"http://127.0.0.1:18492/callback",
		"http://localhost:8787/oauth/cb",
		"http://[::1]:0/callback",
	} {
		if _, _, err := ValidateLoopbackRedirectURI(okURI); err != nil {
			t.Errorf("ValidateLoopbackRedirectURI(%q) unexpected error: %v", okURI, err)
		}
	}
	for _, badURI := range []string{
		"https://127.0.0.1:8080/callback",
		"http://evil.example.com:8080/callback",
		"http://127.0.0.1:8080/callback?foo=bar",
		"http://user:pass@127.0.0.1:8080/callback",
	} {
		if _, _, err := ValidateLoopbackRedirectURI(badURI); err == nil {
			t.Errorf("ValidateLoopbackRedirectURI(%q) expected error", badURI)
		}
	}
}

func TestResolveCredential_PrecedenceEnvOAuthFile(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "linear-key")
	oauthPath := filepath.Join(dir, "linear-oauth.json")

	if err := WriteKey(keyPath, "lin_api_fallback_key_123456"); err != nil {
		t.Fatal(err)
	}
	exp := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	if err := WriteOAuthCredentials(oauthPath, OAuthCredentials{
		AccessToken:  "lin_oauth_access_token_abcdef",
		RefreshToken: "lin_oauth_refresh_token_xyz",
		ClientID:     "client-123",
		ExpiresAt:    exp,
	}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(oauthPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("oauth file perms = %04o, want 0600", perm)
	}

	// 1. LINEAR_API_KEY env wins over both OAuth and file.
	t.Setenv(EnvAPIKey, "lin_api_env_override_999999")
	cred, err := ResolveCredential(keyPath, oauthPath)
	if err != nil {
		t.Fatal(err)
	}
	if cred.Source != AuthSourceEnv || cred.Kind != AuthKindAPIKey || cred.HeaderValue() != "lin_api_env_override_999999" {
		t.Fatalf("env cred = %+v", cred)
	}

	// 2. Unset env -> OAuth wins over key file and uses Bearer header.
	t.Setenv(EnvAPIKey, "")
	cred, err = ResolveCredential(keyPath, oauthPath)
	if err != nil {
		t.Fatal(err)
	}
	if cred.Source != AuthSourceOAuth || cred.Kind != AuthKindBearer || cred.HeaderValue() != "Bearer lin_oauth_access_token_abcdef" {
		t.Fatalf("oauth cred = %+v", cred)
	}
	st := checkAuthAllAt(keyPath, oauthPath, exp.Add(-time.Hour))
	if !st.Configured || st.Source != AuthSourceOAuth || st.AuthKind != AuthKindBearer || !st.HasRefreshToken || st.Expired || st.ClientID != "client-123" {
		t.Fatalf("CheckAuthAll(oauth) = %+v", st)
	}

	// 3. Clear OAuth -> falls back to key file.
	if err := ClearOAuthCredentials(oauthPath); err != nil {
		t.Fatal(err)
	}
	cred, err = ResolveCredential(keyPath, oauthPath)
	if err != nil {
		t.Fatal(err)
	}
	if cred.Source != AuthSourceFile || cred.Kind != AuthKindAPIKey {
		t.Fatalf("file fallback cred = %+v", cred)
	}

	// 4. Clear key file -> none.
	if err := ClearKey(keyPath); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveCredential(keyPath, oauthPath); err == nil {
		t.Fatal("expected ErrNoAPIKey after clearing both")
	}
}

func TestRunOAuthPKCELogin_MockFlowAndCSRFRejection(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	t.Run("happy path PKCE exchange", func(t *testing.T) {
		var gotChallenge string
		var gotVerifier string
		tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("client_id") != "org-client-id" || r.Form.Get("code") != "auth-code-42" {
				http.Error(w, "unexpected form", http.StatusBadRequest)
				return
			}
			gotVerifier = r.Form.Get("code_verifier")
			sum := sha256.Sum256([]byte(gotVerifier))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != gotChallenge {
				http.Error(w, "PKCE verifier mismatch", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "lin_oauth_tok_fresh_12345",
				"refresh_token": "lin_oauth_ref_fresh_67890",
				"token_type":    "Bearer",
				"expires_in":    3600,
				"scope":         "read write",
			})
		}))
		defer tokenSrv.Close()

		creds, err := RunOAuthPKCELogin(context.Background(), OAuthLoginConfig{
			ClientID:     "org-client-id",
			AuthorizeURL: "https://linear.test/oauth/authorize",
			TokenURL:     tokenSrv.URL,
			Now:          func() time.Time { return now },
			OnAuthURL: func(authURL string) error {
				u, err := url.Parse(authURL)
				if err != nil {
					return err
				}
				q := u.Query()
				if q.Get("code_challenge_method") != "S256" || q.Get("response_type") != "code" || q.Get("client_id") != "org-client-id" {
					t.Errorf("unexpected authorize query: %s", u.RawQuery)
				}
				gotChallenge = q.Get("code_challenge")
				cbURL := q.Get("redirect_uri") + "?code=auth-code-42&state=" + url.QueryEscape(q.Get("state"))
				go func() {
					resp, err := http.Get(cbURL)
					if err == nil {
						_ = resp.Body.Close()
					}
				}()
				return nil
			},
		})
		if err != nil {
			t.Fatalf("RunOAuthPKCELogin: %v", err)
		}
		if creds.AccessToken != "lin_oauth_tok_fresh_12345" || creds.RefreshToken != "lin_oauth_ref_fresh_67890" || creds.ClientID != "org-client-id" {
			t.Fatalf("creds = %+v", creds)
		}
		if !creds.ExpiresAt.Equal(now.Add(time.Hour)) {
			t.Fatalf("ExpiresAt = %v, want +1h", creds.ExpiresAt)
		}
	})

	t.Run("rejects mismatched CSRF state", func(t *testing.T) {
		_, err := RunOAuthPKCELogin(context.Background(), OAuthLoginConfig{
			ClientID:     "org-client-id",
			AuthorizeURL: "https://linear.test/oauth/authorize",
			TokenURL:     "http://127.0.0.1:1/never-called",
			OnAuthURL: func(authURL string) error {
				u, _ := url.Parse(authURL)
				cbURL := u.Query().Get("redirect_uri") + "?code=abc&state=wrong-state"
				go func() {
					resp, err := http.Get(cbURL)
					if err == nil {
						_ = resp.Body.Close()
					}
				}()
				return nil
			},
		})
		if err == nil || !strings.Contains(err.Error(), "state mismatch") {
			t.Fatalf("expected state mismatch error, got %v", err)
		}
	})
}

func TestOAuthTokenSource_AutoRefresh401RetryAndRedaction(t *testing.T) {
	dir := t.TempDir()
	oauthPath := filepath.Join(dir, "linear-oauth.json")
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	// Seed an expiring token (2m remaining < 5m refresh margin).
	if err := WriteOAuthCredentials(oauthPath, OAuthCredentials{
		AccessToken:  "old_access_secret_111",
		RefreshToken: "old_refresh_secret_222",
		ClientID:     "org-client",
		ExpiresAt:    now.Add(2 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}

	var refreshCalls atomic.Int32
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := refreshCalls.Add(1)
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" {
			http.Error(w, "bad grant", http.StatusBadRequest)
			return
		}
		tok := "rotated_access_secret_333"
		ref := "rotated_refresh_secret_444"
		if n > 1 {
			tok = "second_access_secret_555"
			ref = "second_refresh_secret_666"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  tok,
			"refresh_token": ref,
			"token_type":    "Bearer",
			"expires_in":    7200,
		})
	}))
	defer tokenSrv.Close()

	var gotAuthHeaders []string
	var mu sync.Mutex
	var gqlCalls atomic.Int32
	gqlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		mu.Lock()
		gotAuthHeaders = append(gotAuthHeaders, auth)
		mu.Unlock()
		c := gqlCalls.Add(1)
		if c == 2 {
			// Simulate revoked/401 token on second call to test forced refresh + retry.
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("unauthorized " + auth))
			return
		}
		if c == 4 {
			// Simulate error body echoing token to verify redaction.
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("gateway error with second_access_secret_555"))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"viewer": map[string]any{"id": "u1", "name": "Ada", "email": "ada@example.com"}},
		})
	}))
	defer gqlSrv.Close()

	src := NewOAuthTokenSource(oauthPath,
		WithOAuthTokenURL(tokenSrv.URL),
		WithOAuthClock(func() time.Time { return now }),
	)
	client, err := NewClientWithTokenProvider(src, WithEndpoint(gqlSrv.URL))
	if err != nil {
		t.Fatal(err)
	}

	// First call: proactive refresh runs once before GraphQL request.
	v, err := client.Viewer(context.Background())
	if err != nil || v.Email != "ada@example.com" {
		t.Fatalf("Viewer #1 = (%+v, %v)", v, err)
	}
	if refreshCalls.Load() != 1 {
		t.Fatalf("refreshCalls = %d, want 1", refreshCalls.Load())
	}
	if gotAuthHeaders[0] != "Bearer rotated_access_secret_333" {
		t.Fatalf("Authorization #1 = %q", gotAuthHeaders[0])
	}
	persisted, err := ReadOAuthCredentials(oauthPath)
	if err != nil || persisted.AccessToken != "rotated_access_secret_333" || persisted.RefreshToken != "rotated_refresh_secret_444" {
		t.Fatalf("persisted = %+v, err=%v", persisted, err)
	}

	// Second call: GraphQL returns 401 -> forces refresh + single retry succeeds.
	v, err = client.Viewer(context.Background())
	if err != nil || v.Name != "Ada" {
		t.Fatalf("Viewer #2 after 401 retry = (%+v, %v)", v, err)
	}
	if refreshCalls.Load() != 2 {
		t.Fatalf("refreshCalls after 401 = %d, want 2", refreshCalls.Load())
	}
	if gotAuthHeaders[len(gotAuthHeaders)-1] != "Bearer second_access_secret_555" {
		t.Fatalf("Authorization after 401 retry = %q", gotAuthHeaders[len(gotAuthHeaders)-1])
	}

	// Third call: HTTP 502 echoing Bearer secret must redact the secret.
	_, err = client.Viewer(context.Background())
	if err == nil || strings.Contains(err.Error(), "second_access_secret_555") {
		t.Fatalf("expected redacted 502 error, got %v", err)
	}
}
