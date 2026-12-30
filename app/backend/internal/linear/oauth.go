package linear

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"hexokit/internal/filelock"
)

const (
	// DefaultOAuthClientID is the public PKCE Linear OAuth 2.0 application
	// client_id shared by HexoKit and Grid. It carries no client_secret and
	// grants no access on its own; each user authorizes strictly their own
	// Linear workspace.
	DefaultOAuthClientID = "d589592c7c30a8d3e8712eee9bd6f70b"
	// DefaultOAuthRedirectURI is the static shll.ai copy-paste callback page
	// registered on DefaultOAuthClientID.
	DefaultOAuthRedirectURI = "https://shll.ai/oauth/linear/callback/"
	// MaxOAuthRedirectURILen bounds configured Linear OAuth redirect URIs.
	MaxOAuthRedirectURILen = 512

	// DefaultOAuthAuthorizeURL is Linear's production OAuth 2.0 authorization URL.
	DefaultOAuthAuthorizeURL = "https://linear.app/oauth/authorize"
	// DefaultOAuthTokenURL is Linear's production OAuth 2.0 token endpoint.
	DefaultOAuthTokenURL = "https://api.linear.app/oauth/token"
	// DefaultOAuthScope requests Linear read + write access for Plan Machine.
	DefaultOAuthScope = "read,write"

	// oauthRefreshMargin proactively refreshes an OAuth access token when
	// fewer than 5 minutes remain before ExpiresAt.
	oauthRefreshMargin = 5 * time.Minute

	oauthLockTimeout = 10 * time.Second
)

// TokenProvider supplies an Authorization header value plus the list of secret
// substrings that Client.redact must scrub from any error output.
type TokenProvider interface {
	AuthHeader(ctx context.Context, forceRefresh bool) (header string, secrets []string, err error)
}

// OAuthOption configures an OAuthTokenSource.
type OAuthOption func(*OAuthTokenSource)

// WithOAuthTokenURL overrides the OAuth 2.0 token endpoint (useful for tests).
func WithOAuthTokenURL(tokenURL string) OAuthOption {
	return func(s *OAuthTokenSource) {
		if strings.TrimSpace(tokenURL) != "" {
			s.tokenURL = strings.TrimSpace(tokenURL)
		}
	}
}

// WithOAuthHTTPClient overrides the HTTP client used for token refresh.
func WithOAuthHTTPClient(hc *http.Client) OAuthOption {
	return func(s *OAuthTokenSource) {
		if hc != nil {
			s.httpClient = hc
		}
	}
}

// WithOAuthClock overrides time.Now for deterministic expiry/refresh tests.
func WithOAuthClock(fn func() time.Time) OAuthOption {
	return func(s *OAuthTokenSource) {
		if fn != nil {
			s.nowFn = fn
		}
	}
}

// OAuthTokenSource reads Linear OAuth credentials from disk and automatically
// refreshes expiring tokens using an in-process mutex plus a cross-process
// filelock so concurrent daemon and CLI refreshes never race rotated tokens.
type OAuthTokenSource struct {
	oauthPath  string
	tokenURL   string
	httpClient *http.Client
	nowFn      func() time.Time
	mu         sync.Mutex
}

// NewOAuthTokenSource constructs an auto-refreshing OAuthTokenSource backed by
// oauthPath (mode 0600 JSON file).
func NewOAuthTokenSource(oauthPath string, opts ...OAuthOption) *OAuthTokenSource {
	s := &OAuthTokenSource{
		oauthPath: oauthPath,
		tokenURL:  DefaultOAuthTokenURL,
		httpClient: &http.Client{
			Timeout: defaultHTTPTimeout,
		},
		nowFn: time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// AuthHeader returns `"Bearer <access_token>"`, automatically refreshing the
// token on disk when within oauthRefreshMargin of expiry or when forceRefresh
// is requested (e.g. after HTTP 401).
func (s *OAuthTokenSource) AuthHeader(ctx context.Context, forceRefresh bool) (string, []string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	creds, err := ReadOAuthCredentials(s.oauthPath)
	if err != nil {
		return "", nil, err
	}
	now := s.nowFn()
	if !forceRefresh && !creds.NeedsRefresh(now) {
		return "Bearer " + creds.AccessToken, nonEmptySecrets(creds.AccessToken, creds.RefreshToken), nil
	}
	if creds.RefreshToken == "" {
		if creds.IsExpired(now) || forceRefresh {
			return "", nonEmptySecrets(creds.AccessToken), errors.New("linear OAuth token expired and has no refresh_token (run `xk plan auth login`)")
		}
		return "Bearer " + creds.AccessToken, nonEmptySecrets(creds.AccessToken), nil
	}

	updated, err := s.refreshLocked(ctx, creds, forceRefresh)
	if err != nil {
		return "", nonEmptySecrets(creds.AccessToken, creds.RefreshToken), err
	}
	return "Bearer " + updated.AccessToken, nonEmptySecrets(updated.AccessToken, updated.RefreshToken, creds.AccessToken, creds.RefreshToken), nil
}

func (s *OAuthTokenSource) refreshLocked(ctx context.Context, before OAuthCredentials, forceRefresh bool) (OAuthCredentials, error) {
	lockPath := s.oauthPath + ".lock"
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return OAuthCredentials{}, fmt.Errorf("create oauth lock dir: %w", err)
	}
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return OAuthCredentials{}, fmt.Errorf("open oauth lock %s: %w", lockPath, err)
	}
	defer lockFile.Close()

	lockCtx, cancel := context.WithTimeout(ctx, oauthLockTimeout)
	defer cancel()
	if err := filelock.Exclusive(lockCtx, lockFile); err != nil {
		return OAuthCredentials{}, fmt.Errorf("acquire oauth refresh lock: %w", err)
	}

	// Re-read disk under the lock: another process may have already rotated
	// the refresh token and written a fresh access token.
	fresh, err := ReadOAuthCredentials(s.oauthPath)
	if err != nil {
		return OAuthCredentials{}, err
	}
	now := s.nowFn()
	if fresh.AccessToken != before.AccessToken && !fresh.NeedsRefresh(now) {
		return fresh, nil
	}
	if !forceRefresh && !fresh.NeedsRefresh(now) {
		return fresh, nil
	}
	if fresh.RefreshToken == "" {
		return OAuthCredentials{}, errors.New("linear OAuth token expired and has no refresh_token (run `xk plan auth login`)")
	}

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {fresh.RefreshToken},
	}
	if fresh.ClientID != "" {
		form.Set("client_id", fresh.ClientID)
	}
	tokResp, err := postOAuthToken(ctx, s.httpClient, s.tokenURL, form, nonEmptySecrets(fresh.AccessToken, fresh.RefreshToken))
	if err != nil {
		return OAuthCredentials{}, fmt.Errorf("refresh linear OAuth token: %w", err)
	}

	updated := OAuthCredentials{
		AccessToken:  tokResp.AccessToken,
		RefreshToken: tokResp.RefreshToken,
		TokenType:    tokResp.TokenType,
		Scope:        tokResp.Scope,
		ClientID:     fresh.ClientID,
	}
	if updated.RefreshToken == "" {
		updated.RefreshToken = fresh.RefreshToken
	}
	if updated.TokenType == "" {
		updated.TokenType = "Bearer"
	}
	if updated.Scope == "" {
		updated.Scope = fresh.Scope
	}
	if tokResp.ExpiresIn > 0 {
		updated.ExpiresAt = s.nowFn().Add(time.Duration(tokResp.ExpiresIn) * time.Second).UTC()
	}
	if err := WriteOAuthCredentials(s.oauthPath, updated); err != nil {
		return OAuthCredentials{}, fmt.Errorf("persist refreshed linear OAuth token: %w", err)
	}
	return updated, nil
}

type oauthTokenResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int64  `json:"expires_in"`
	Scope            string `json:"scope"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func postOAuthToken(ctx context.Context, hc *http.Client, tokenURL string, form url.Values, secrets []string) (oauthTokenResponse, error) {
	if hc == nil {
		hc = &http.Client{Timeout: defaultHTTPTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthTokenResponse{}, fmt.Errorf("build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := hc.Do(req)
	if err != nil {
		return oauthTokenResponse{}, fmt.Errorf("token request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return oauthTokenResponse{}, fmt.Errorf("read token response: %w", err)
	}

	var parsed oauthTokenResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		text := redactSecrets(strings.TrimSpace(string(body)), secrets)
		if len(text) > maxErrorBodyBytes {
			text = strings.ToValidUTF8(text[:maxErrorBodyBytes], "") + "…"
		}
		if resp.StatusCode >= 400 {
			return oauthTokenResponse{}, fmt.Errorf("token HTTP %d: %s", resp.StatusCode, text)
		}
		return oauthTokenResponse{}, fmt.Errorf("decode token response: %w", err)
	}
	if parsed.Error != "" {
		msg := parsed.Error
		if parsed.ErrorDescription != "" {
			msg += ": " + parsed.ErrorDescription
		}
		return oauthTokenResponse{}, fmt.Errorf("oauth error: %s", redactSecrets(msg, secrets))
	}
	if resp.StatusCode >= 400 {
		return oauthTokenResponse{}, fmt.Errorf("token HTTP %d", resp.StatusCode)
	}
	parsed.AccessToken = strings.TrimSpace(parsed.AccessToken)
	parsed.RefreshToken = strings.TrimSpace(parsed.RefreshToken)
	if parsed.AccessToken == "" {
		return oauthTokenResponse{}, errors.New("oauth token response missing access_token")
	}
	return parsed, nil
}

// GeneratePKCE generates an RFC 7636 code_verifier (32 random bytes, base64url
// unpadded) and its S256 code_challenge.
func GeneratePKCE() (verifier, challenge string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", fmt.Errorf("generate PKCE verifier: %w", err)
	}
	verifier = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(verifier))
	challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	return verifier, challenge, nil
}

// GenerateOAuthState generates a 16-byte random CSRF state token.
func GenerateOAuthState() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate OAuth state: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// IsLoopbackRedirectURI reports whether raw parses as a loopback http://
// redirect URI (127.0.0.1, localhost, or ::1).
func IsLoopbackRedirectURI(raw string) bool {
	u, err := ValidateOAuthRedirectURI(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "http" && isLoopbackHost(u.Hostname())
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "127.0.0.1", "localhost", "::1":
		return true
	default:
		return false
	}
}

// ValidateOAuthRedirectURI verifies raw is an https:// URL or a loopback
// http:// URL (127.0.0.1, localhost, ::1) with no userinfo, query, fragment,
// whitespace, or control characters.
func ValidateOAuthRedirectURI(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("linear OAuth redirect_uri must not be empty")
	}
	if len(trimmed) > MaxOAuthRedirectURILen {
		return nil, fmt.Errorf("linear OAuth redirect_uri must be at most %d characters", MaxOAuthRedirectURILen)
	}
	for _, r := range trimmed {
		if r <= 0x20 || r == 0x7f {
			return nil, errors.New("linear OAuth redirect_uri must not contain whitespace or control characters")
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid redirect_uri %q: %w", trimmed, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("redirect_uri must be an http:// or https:// URL with a host")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("redirect_uri must not include userinfo, query, or fragment")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 0 || n > 65535 {
			return nil, fmt.Errorf("invalid redirect_uri port %q", port)
		}
	}
	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return nil, errors.New("non-loopback redirect_uri must use https://")
	}
	return u, nil
}

// ParseOAuthCallbackInput extracts the authorization code and optional CSRF
// state from either a pasted callback URL (e.g.
// https://shll.ai/oauth/linear/callback/?code=...&state=...) or a bare
// authorization code. When expectedState is non-empty and a URL/query string
// was pasted, the callback's state parameter MUST match expectedState.
func ParseOAuthCallbackInput(raw, expectedState string) (code, state string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", errors.New("callback URL or authorization code is required")
	}

	lower := strings.ToLower(trimmed)
	looksLikeCallback := strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.Contains(trimmed, "code=") ||
		strings.Contains(trimmed, "error=")

	if looksLikeCallback {
		var q url.Values
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			u, perr := url.Parse(trimmed)
			if perr != nil {
				return "", "", errors.New("invalid callback URL")
			}
			q = u.Query()
		} else {
			q, err = url.ParseQuery(strings.TrimPrefix(trimmed, "?"))
			if err != nil {
				return "", "", errors.New("invalid callback query parameters")
			}
		}
		if oauthErr := strings.TrimSpace(q.Get("error")); oauthErr != "" {
			desc := strings.TrimSpace(q.Get("error_description"))
			msg := oauthErr
			if desc != "" {
				msg += ": " + desc
			}
			return "", "", fmt.Errorf("linear OAuth authorization failed: %s", msg)
		}
		code = strings.TrimSpace(q.Get("code"))
		state = strings.TrimSpace(q.Get("state"))
		if code == "" {
			return "", "", errors.New("callback URL missing authorization code")
		}
		if expectedState != "" && state != expectedState {
			return "", "", errors.New("linear OAuth callback state mismatch")
		}
		return code, state, nil
	}

	if err := validateTokenString("authorization code", trimmed); err != nil {
		return "", "", err
	}
	return trimmed, expectedState, nil
}

// ValidateLoopbackRedirectURI verifies raw is a loopback HTTP callback URI
// (`127.0.0.1`, `localhost`, or `[::1]`) and returns the parsed URL and TCP
// listen address. Non-loopback URIs are rejected so OAuth codes never route to
// remote hosts.
func ValidateLoopbackRedirectURI(raw string) (*url.URL, string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, "", fmt.Errorf("invalid redirect URI %q: %w", raw, err)
	}
	if u.Scheme != "http" {
		return nil, "", fmt.Errorf("redirect URI %q must use http loopback scheme", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, "", fmt.Errorf("redirect URI %q must not include userinfo, query, or fragment", raw)
	}
	host := u.Hostname()
	switch host {
	case "127.0.0.1", "localhost", "::1":
	default:
		return nil, "", fmt.Errorf("redirect URI host %q must be loopback (127.0.0.1, localhost, or ::1)", host)
	}
	port := u.Port()
	if port == "" {
		port = "0"
	} else if n, err := strconv.Atoi(port); err != nil || n < 0 || n > 65535 {
		return nil, "", fmt.Errorf("invalid redirect URI port %q", port)
	}
	if u.Path == "" {
		u.Path = "/callback"
	}
	bindHost := host
	if bindHost == "localhost" {
		bindHost = "127.0.0.1"
	}
	return u, net.JoinHostPort(bindHost, port), nil
}

// OAuthLoginConfig configures one loopback OAuth 2.0 PKCE login session.
type OAuthLoginConfig struct {
	ClientID     string
	AuthorizeURL string
	TokenURL     string
	Scope        string
	Port         int
	RedirectURI  string
	HTTPClient   *http.Client
	Now          func() time.Time
	// OnAuthURL is called once the loopback listener is bound and the full
	// authorize URL is ready to open or display to the user.
	OnAuthURL func(authURL string) error
}

// RunOAuthPKCELogin executes an interactive OAuth 2.0 PKCE loopback login flow
// and returns the obtained OAuthCredentials.
func RunOAuthPKCELogin(ctx context.Context, cfg OAuthLoginConfig) (OAuthCredentials, error) {
	clientID := strings.TrimSpace(cfg.ClientID)
	if clientID == "" {
		return OAuthCredentials{}, errors.New("linear OAuth client_id is required (pass --client-id, set LINEAR_OAUTH_CLIENT_ID, or configure linear.oauth_client_id)")
	}
	if err := validateTokenString("linear OAuth client_id", clientID); err != nil {
		return OAuthCredentials{}, err
	}
	if cfg.Port < 0 || cfg.Port > 65535 {
		return OAuthCredentials{}, fmt.Errorf("invalid loopback port %d", cfg.Port)
	}

	authBase := strings.TrimSpace(cfg.AuthorizeURL)
	if authBase == "" {
		authBase = DefaultOAuthAuthorizeURL
	}
	tokenURL := strings.TrimSpace(cfg.TokenURL)
	if tokenURL == "" {
		tokenURL = DefaultOAuthTokenURL
	}
	scope := strings.TrimSpace(cfg.Scope)
	if scope == "" {
		scope = DefaultOAuthScope
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	bindAddr := fmt.Sprintf("127.0.0.1:%d", cfg.Port)
	callbackPath := "/callback"
	redirectHost := "127.0.0.1"
	if strings.TrimSpace(cfg.RedirectURI) != "" {
		u, addr, err := ValidateLoopbackRedirectURI(cfg.RedirectURI)
		if err != nil {
			return OAuthCredentials{}, err
		}
		bindAddr = addr
		callbackPath = u.Path
		redirectHost = u.Hostname()
	}

	ln, err := net.Listen("tcp", bindAddr)
	if err != nil {
		return OAuthCredentials{}, fmt.Errorf("listen on loopback %s: %w", bindAddr, err)
	}
	defer ln.Close()

	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return OAuthCredentials{}, errors.New("unexpected loopback listener address type")
	}
	redirectURI := (&url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort(redirectHost, strconv.Itoa(tcpAddr.Port)),
		Path:   callbackPath,
	}).String()

	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		return OAuthCredentials{}, err
	}
	state, err := GenerateOAuthState()
	if err != nil {
		return OAuthCredentials{}, err
	}

	authURL, err := buildAuthorizeURL(authBase, clientID, redirectURI, scope, state, challenge)
	if err != nil {
		return OAuthCredentials{}, err
	}

	type callbackResult struct {
		code string
		err  error
	}
	resCh := make(chan callbackResult, 1)
	var once sync.Once
	sendResult := func(r callbackResult) {
		once.Do(func() { resCh <- r })
	}

	mux := http.NewServeMux()
	mux.HandleFunc(callbackPath, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if oauthErr := strings.TrimSpace(q.Get("error")); oauthErr != "" {
			desc := strings.TrimSpace(q.Get("error_description"))
			msg := oauthErr
			if desc != "" {
				msg += ": " + desc
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, "<!doctype html><html><body><h2>Linear authentication failed</h2><p>%s</p></body></html>", html.EscapeString(msg))
			sendResult(callbackResult{err: fmt.Errorf("linear OAuth authorization failed: %s", msg)})
			return
		}
		if gotState := q.Get("state"); gotState != state {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<!doctype html><html><body><h2>Linear authentication failed</h2><p>Invalid OAuth state parameter.</p></body></html>")
			sendResult(callbackResult{err: errors.New("linear OAuth callback state mismatch")})
			return
		}
		code := strings.TrimSpace(q.Get("code"))
		if code == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<!doctype html><html><body><h2>Linear authentication failed</h2><p>Missing authorization code.</p></body></html>")
			sendResult(callbackResult{err: errors.New("linear OAuth callback missing code")})
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "<!doctype html><html><body><h2>HexoKit authenticated with Linear</h2><p>You may close this tab and return to your terminal.</p></body></html>")
		sendResult(callbackResult{code: code})
	})

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			sendResult(callbackResult{err: fmt.Errorf("oauth loopback server: %w", err)})
		}
	}()
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	if cfg.OnAuthURL != nil {
		if err := cfg.OnAuthURL(authURL); err != nil {
			return OAuthCredentials{}, err
		}
	}

	var cb callbackResult
	select {
	case cb = <-resCh:
	case <-ctx.Done():
		return OAuthCredentials{}, fmt.Errorf("waiting for Linear OAuth callback: %w", ctx.Err())
	}
	if cb.err != nil {
		return OAuthCredentials{}, cb.err
	}

	return ExchangeOAuthCode(ctx, cfg.HTTPClient, tokenURL, clientID, cb.code, redirectURI, verifier, nowFn)
}

// RunOAuthPKCEManualLogin executes an OAuth 2.0 PKCE login flow using a
// non-loopback copy-paste callback URI (default DefaultOAuthRedirectURI). It
// calls cfg.OnAuthURL with the authorization URL, reads one pasted callback URL
// or authorization code line from in, verifies CSRF state, and exchanges the
// code for OAuthCredentials.
func RunOAuthPKCEManualLogin(ctx context.Context, cfg OAuthLoginConfig, in io.Reader) (OAuthCredentials, error) {
	if in == nil {
		return OAuthCredentials{}, errors.New("linear manual OAuth login requires an input reader")
	}
	clientID := strings.TrimSpace(cfg.ClientID)
	if clientID == "" {
		clientID = DefaultOAuthClientID
	}
	if err := validateTokenString("linear OAuth client_id", clientID); err != nil {
		return OAuthCredentials{}, err
	}
	redirectURI := strings.TrimSpace(cfg.RedirectURI)
	if redirectURI == "" {
		redirectURI = DefaultOAuthRedirectURI
	}
	u, err := ValidateOAuthRedirectURI(redirectURI)
	if err != nil {
		return OAuthCredentials{}, err
	}
	redirectURI = u.String()

	authBase := strings.TrimSpace(cfg.AuthorizeURL)
	if authBase == "" {
		authBase = DefaultOAuthAuthorizeURL
	}
	tokenURL := strings.TrimSpace(cfg.TokenURL)
	if tokenURL == "" {
		tokenURL = DefaultOAuthTokenURL
	}
	scope := strings.TrimSpace(cfg.Scope)
	if scope == "" {
		scope = DefaultOAuthScope
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	verifier, challenge, err := GeneratePKCE()
	if err != nil {
		return OAuthCredentials{}, err
	}
	state, err := GenerateOAuthState()
	if err != nil {
		return OAuthCredentials{}, err
	}
	authURL, err := buildAuthorizeURL(authBase, clientID, redirectURI, scope, state, challenge)
	if err != nil {
		return OAuthCredentials{}, err
	}
	if cfg.OnAuthURL != nil {
		if err := cfg.OnAuthURL(authURL); err != nil {
			return OAuthCredentials{}, err
		}
	}

	type readResult struct {
		line string
		err  error
	}
	readCh := make(chan readResult, 1)
	go func() {
		r := bufio.NewReader(in)
		line, rerr := r.ReadString('\n')
		if rerr != nil && !errors.Is(rerr, io.EOF) {
			readCh <- readResult{err: rerr}
			return
		}
		if strings.TrimSpace(line) == "" && errors.Is(rerr, io.EOF) {
			readCh <- readResult{err: errors.New("no callback URL or authorization code received on stdin")}
			return
		}
		readCh <- readResult{line: line}
	}()

	var pasted string
	select {
	case res := <-readCh:
		if res.err != nil {
			return OAuthCredentials{}, fmt.Errorf("read Linear OAuth callback: %w", res.err)
		}
		pasted = res.line
	case <-ctx.Done():
		return OAuthCredentials{}, fmt.Errorf("waiting for Linear OAuth callback input: %w", ctx.Err())
	}

	code, _, err := ParseOAuthCallbackInput(pasted, state)
	if err != nil {
		return OAuthCredentials{}, errors.New(RedactSecrets(err.Error(), verifier, pasted))
	}
	creds, err := ExchangeOAuthCode(ctx, cfg.HTTPClient, tokenURL, clientID, code, redirectURI, verifier, nowFn)
	if err != nil {
		return OAuthCredentials{}, errors.New(RedactSecrets(err.Error(), verifier, code))
	}
	return creds, nil
}

// BuildAuthorizeURL constructs the Linear OAuth 2.0 PKCE authorization URL.
func BuildAuthorizeURL(base, clientID, redirectURI, scope, state, challenge string) (string, error) {
	return buildAuthorizeURL(base, clientID, redirectURI, scope, state, challenge)
}

// ExchangeOAuthCode exchanges an authorization code + PKCE verifier at
// tokenURL for OAuthCredentials.
func ExchangeOAuthCode(ctx context.Context, hc *http.Client, tokenURL, clientID, code, redirectURI, verifier string, nowFn func() time.Time) (OAuthCredentials, error) {
	if strings.TrimSpace(tokenURL) == "" {
		tokenURL = DefaultOAuthTokenURL
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {verifier},
	}
	tokResp, err := postOAuthToken(ctx, hc, tokenURL, form, nonEmptySecrets(verifier, code))
	if err != nil {
		return OAuthCredentials{}, fmt.Errorf("exchange linear OAuth code: %w", err)
	}
	creds := OAuthCredentials{
		AccessToken:  tokResp.AccessToken,
		RefreshToken: tokResp.RefreshToken,
		TokenType:    tokResp.TokenType,
		Scope:        tokResp.Scope,
		ClientID:     clientID,
	}
	if creds.TokenType == "" {
		creds.TokenType = "Bearer"
	}
	if tokResp.ExpiresIn > 0 {
		creds.ExpiresAt = nowFn().Add(time.Duration(tokResp.ExpiresIn) * time.Second).UTC()
	}
	return creds, nil
}

// RedactSecrets scrubs every non-empty secret substring from s.
func RedactSecrets(s string, secrets ...string) string {
	return redactSecrets(s, secrets)
}

func buildAuthorizeURL(base, clientID, redirectURI, scope, state, challenge string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("invalid OAuth authorize URL %q: %w", base, err)
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", scope)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func nonEmptySecrets(vals ...string) []string {
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func redactSecrets(s string, secrets []string) string {
	for _, sec := range secrets {
		if sec != "" {
			s = strings.ReplaceAll(s, sec, "[redacted]")
		}
	}
	return s
}
