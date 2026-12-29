package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"hexokit/internal/linear"
	"hexokit/internal/settings"
	"hexokit/internal/validate"
)

const (
	pendingOAuthTTL = 10 * time.Minute
	maxPendingOAuth = 64
)

type pendingOAuthFlow struct {
	Verifier    string
	ClientID    string
	RedirectURI string
	Popup       bool
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

type linearAuthStatusResponse struct {
	Configured              bool                     `json:"configured"`
	EnvOverride             bool                     `json:"env_override"`
	OAuthClientIDConfigured bool                     `json:"oauth_client_id_configured"`
	Accounts                []linear.AccountMetadata `json:"accounts"`
}

// SetLinearAccountStore overrides the AccountStore used by /api/linear/auth/*
// and multi-account plan routing (primarily for tests).
func (s *Server) SetLinearAccountStore(store *linear.AccountStore) {
	s.plans.accountStoreMu.Lock()
	s.plans.accountStore = store
	s.plans.accountRouter = nil
	s.plans.accountStoreMu.Unlock()
}

// SetLinearEndpoints overrides Linear's GraphQL and OAuth endpoints (for tests).
func (s *Server) SetLinearEndpoints(graphqlURL, oauthAuthorizeURL, oauthTokenURL string) {
	s.plans.accountStoreMu.Lock()
	s.plans.linearEndpoint = strings.TrimSpace(graphqlURL)
	s.plans.linearOAuthAuthorizeURL = strings.TrimSpace(oauthAuthorizeURL)
	s.plans.linearOAuthTokenURL = strings.TrimSpace(oauthTokenURL)
	s.plans.accountRouter = nil
	s.plans.accountStoreMu.Unlock()
}

// SetLinearOAuthClientIDProvider overrides the settings lookup for
// linear.oauth_client_id (for tests).
func (s *Server) SetLinearOAuthClientIDProvider(fn func() string) {
	s.plans.accountStoreMu.Lock()
	s.plans.oauthClientIDFn = fn
	s.plans.accountStoreMu.Unlock()
}

func (s *Server) linearEndpointURL() string {
	s.plans.accountStoreMu.Lock()
	ep := s.plans.linearEndpoint
	s.plans.accountStoreMu.Unlock()
	if ep != "" {
		return ep
	}
	return linear.DefaultEndpoint
}

func (s *Server) linearOAuthAuthorizeBase() string {
	s.plans.accountStoreMu.Lock()
	u := s.plans.linearOAuthAuthorizeURL
	s.plans.accountStoreMu.Unlock()
	if u != "" {
		return u
	}
	return linear.DefaultOAuthAuthorizeURL
}

func (s *Server) linearOAuthTokenEndpoint() string {
	s.plans.accountStoreMu.Lock()
	u := s.plans.linearOAuthTokenURL
	s.plans.accountStoreMu.Unlock()
	if u != "" {
		return u
	}
	return linear.DefaultOAuthTokenURL
}

func (s *Server) linearClientOpts() []linear.ClientOption {
	var opts []linear.ClientOption
	if ep := s.linearEndpointURL(); ep != "" {
		opts = append(opts, linear.WithEndpoint(ep))
	}
	if s.plans.linearHTTPClient != nil {
		opts = append(opts, linear.WithHTTPClient(s.plans.linearHTTPClient))
	}
	if s.nowFn != nil {
		opts = append(opts, linear.WithClientClock(s.nowFn))
	}
	return opts
}

func (s *Server) linearAccountStore() (*linear.AccountStore, error) {
	s.plans.accountStoreMu.Lock()
	defer s.plans.accountStoreMu.Unlock()

	if s.plans.accountStore != nil {
		return s.plans.accountStore, nil
	}
	var storeOpts []linear.AccountStoreOption
	if tokURL := s.plans.linearOAuthTokenURL; tokURL != "" {
		storeOpts = append(storeOpts, linear.WithAccountTokenURL(tokURL))
	}
	if s.plans.linearHTTPClient != nil {
		storeOpts = append(storeOpts, linear.WithAccountHTTPClient(s.plans.linearHTTPClient))
	}
	if s.nowFn != nil {
		storeOpts = append(storeOpts, linear.WithAccountClock(s.nowFn))
	}
	if s.plans.accountStoreFn != nil {
		st, err := s.plans.accountStoreFn()
		if err != nil {
			return nil, err
		}
		s.plans.accountStore = st
		return st, nil
	}
	st, err := linear.NewDefaultAccountStore(storeOpts...)
	if err != nil {
		return nil, err
	}
	s.plans.accountStore = st
	return st, nil
}

func (s *Server) linearRouter() (*linear.MultiHostCache, error) {
	s.plans.accountStoreMu.Lock()
	if s.plans.accountRouter != nil {
		r := s.plans.accountRouter
		s.plans.accountStoreMu.Unlock()
		return r, nil
	}
	s.plans.accountStoreMu.Unlock()

	store, err := s.linearAccountStore()
	if err != nil {
		return nil, err
	}
	cOpts := s.linearClientOpts()
	var cacheOpts []linear.CacheOption
	if s.nowFn != nil {
		cacheOpts = append(cacheOpts, linear.WithClock(s.nowFn))
	}

	s.plans.accountStoreMu.Lock()
	defer s.plans.accountStoreMu.Unlock()
	if s.plans.accountRouter != nil {
		return s.plans.accountRouter, nil
	}
	s.plans.accountRouter = linear.NewMultiHostCache(
		store,
		linear.WithRouterClientOptions(cOpts...),
		linear.WithRouterCacheOptions(cacheOpts...),
	)
	return s.plans.accountRouter, nil
}

// PlanRouter returns the host's shared multi-account Linear coordinator.
func (s *Server) PlanRouter() (*linear.MultiHostCache, error) {
	return s.linearRouter()
}

func (s *Server) resolveLinearOAuthClientID(override string) string {
	if v := strings.TrimSpace(override); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv(linear.EnvOAuthClientID)); v != "" {
		return v
	}
	s.plans.accountStoreMu.Lock()
	fn := s.plans.oauthClientIDFn
	s.plans.accountStoreMu.Unlock()
	if fn != nil {
		return strings.TrimSpace(fn())
	}
	return strings.TrimSpace(settings.Load().LinearOAuthClientID)
}

func (s *Server) buildLinearAuthStatus(ctx context.Context) (linearAuthStatusResponse, error) {
	store, err := s.linearAccountStore()
	if err != nil {
		return linearAuthStatusResponse{}, err
	}
	accounts, envOverride, err := store.ListAccounts()
	if err != nil {
		return linearAuthStatusResponse{}, err
	}
	if accounts == nil {
		accounts = []linear.AccountMetadata{}
	}
	var rlStates map[string]linear.RateLimitState
	if router, rerr := s.linearRouter(); rerr == nil && router != nil {
		rlStates = router.RateLimitStates()
	}
	for i := range accounts {
		if st, ok := rlStates[accounts[i].OrgSlug]; ok {
			cp := st
			accounts[i].RateLimit = &cp
		}
	}
	return linearAuthStatusResponse{
		Configured:              len(accounts) > 0,
		EnvOverride:             envOverride,
		OAuthClientIDConfigured: s.resolveLinearOAuthClientID("") != "",
		Accounts:                accounts,
	}, nil
}

func (s *Server) notifyLinearAuthPlansChanged(ctx context.Context, orgSlug string) {
	var slugs []string
	if orgSlug != "" {
		slugs = append(slugs, orgSlug)
	}
	if bindings, _, err := s.planBindings(ctx); err == nil {
		for _, ref := range bindings {
			if slug := linear.ExtractProjectSlug(ref); slug != "" {
				slugs = append(slugs, slug)
			}
		}
	}
	if len(slugs) > 0 {
		s.NotifyPlansChanged(slugs...)
	}
}

func (s *Server) redactLinearError(store *linear.AccountStore, err error, extra ...string) string {
	if err == nil {
		return ""
	}
	var secrets []string
	if store != nil {
		secrets = append(secrets, store.AuthSecrets()...)
	}
	secrets = append(secrets, extra...)
	return linear.RedactSecrets(err.Error(), secrets...)
}

func classifyViewerErrorStatus(err error) int {
	if err == nil {
		return http.StatusOK
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "http 401"),
		strings.Contains(lower, "http 403"),
		strings.Contains(lower, "unauthorized"),
		strings.Contains(lower, "authentication"),
		strings.Contains(lower, "invalid token"),
		strings.Contains(lower, "invalid api key"),
		strings.Contains(lower, "linear graphql error:"):
		return http.StatusUnauthorized
	default:
		return http.StatusBadGateway
	}
}

// handleLinearAuthStatus serves GET /api/linear/auth/status.
func (s *Server) handleLinearAuthStatus(w http.ResponseWriter, r *http.Request) {
	res, err := s.buildLinearAuthStatus(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to read Linear auth status: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

type linearAuthKeyBody struct {
	APIKey string `json:"api_key"`
	Key    string `json:"key"`
}

// handleLinearAuthKey serves POST /api/linear/auth/key.
func (s *Server) handleLinearAuthKey(w http.ResponseWriter, r *http.Request) {
	var body linearAuthKeyBody
	if !decodePlanBody(w, r, &body, false) {
		return
	}
	key := strings.TrimSpace(cmp.Or(body.APIKey, body.Key))
	if err := linear.ValidateKey(key); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	store, err := s.linearAccountStore()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to open Linear accounts store")
		return
	}
	client, err := linear.NewClient(key, s.linearClientOpts()...)
	if err != nil {
		writeError(w, http.StatusBadRequest, linear.RedactSecrets(err.Error(), key))
		return
	}

	ctx, cancel := planContext(r, planReadTimeout)
	defer cancel()
	viewer, err := client.Viewer(ctx)
	if err != nil {
		status := classifyViewerErrorStatus(err)
		writeError(w, status, "Linear verification failed: "+s.redactLinearError(store, err, key))
		return
	}
	if viewer.Organization == nil || strings.TrimSpace(viewer.Organization.URLKey) == "" {
		writeError(w, http.StatusBadGateway, "Linear viewer response missing organization urlKey")
		return
	}

	meta, err := store.UpsertAccount(linear.AccountEntry{
		OrgID:       viewer.Organization.ID,
		OrgSlug:     viewer.Organization.URLKey,
		OrgName:     viewer.Organization.Name,
		ViewerID:    viewer.ID,
		ViewerName:  viewer.Name,
		ViewerEmail: viewer.Email,
		AuthKind:    linear.AccountAuthKindAPIKey,
		APIKey:      key,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, s.redactLinearError(store, err, key))
		return
	}
	if router, rerr := s.linearRouter(); rerr == nil && router != nil {
		router.InvalidateAccount(meta.OrgSlug)
	}
	s.notifyLinearAuthPlansChanged(ctx, meta.OrgSlug)
	writeJSON(w, http.StatusOK, meta)
}

type linearOAuthStartBody struct {
	ClientID    string `json:"client_id"`
	RedirectURI string `json:"redirect_uri"`
	Scope       string `json:"scope"`
	Popup       bool   `json:"popup"`
}

type linearOAuthStartResponse struct {
	AuthorizeURL string `json:"authorize_url"`
	State        string `json:"state"`
	RedirectURI  string `json:"redirect_uri"`
	ExpiresAt    string `json:"expires_at"`
}

// handleLinearOAuthStart serves POST /api/linear/auth/oauth/start.
func (s *Server) handleLinearOAuthStart(w http.ResponseWriter, r *http.Request) {
	var body linearOAuthStartBody
	if !decodePlanBody(w, r, &body, true) {
		return
	}
	clientID := s.resolveLinearOAuthClientID(body.ClientID)
	if clientID == "" {
		writeError(w, http.StatusBadRequest, "Linear OAuth client_id is not configured (set LINEAR_OAUTH_CLIENT_ID or linear.oauth_client_id)")
		return
	}
	if strings.ContainsAny(clientID, " \t\r\n") {
		writeError(w, http.StatusBadRequest, "Linear OAuth client_id must not contain whitespace")
		return
	}

	redirectURI, err := s.resolveOAuthRedirectURI(r, body.RedirectURI)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	scope := strings.TrimSpace(body.Scope)
	if scope == "" {
		scope = linear.DefaultOAuthScope
	}

	verifier, challenge, err := linear.GeneratePKCE()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to generate PKCE challenge")
		return
	}
	state, err := linear.GenerateOAuthState()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to generate OAuth state")
		return
	}

	authURL, err := linear.BuildAuthorizeURL(s.linearOAuthAuthorizeBase(), clientID, redirectURI, scope, state, challenge)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	now := s.now().UTC()
	expiresAt := now.Add(pendingOAuthTTL)
	s.storePendingOAuth(state, pendingOAuthFlow{
		Verifier:    verifier,
		ClientID:    clientID,
		RedirectURI: redirectURI,
		Popup:       body.Popup,
		CreatedAt:   now,
		ExpiresAt:   expiresAt,
	})

	writeJSON(w, http.StatusOK, linearOAuthStartResponse{
		AuthorizeURL: authURL,
		State:        state,
		RedirectURI:  redirectURI,
		ExpiresAt:    expiresAt.Format(time.RFC3339),
	})
}

func (s *Server) resolveOAuthRedirectURI(r *http.Request, explicit string) (string, error) {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", fmt.Errorf("invalid redirect_uri %q: %w", trimmed, err)
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "", errors.New("redirect_uri must be an http:// or https:// URL with a host")
		}
		if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", errors.New("redirect_uri must not include userinfo, query, or fragment")
		}
		return u.String(), nil
	}
	origin := s.deriveRequestOrigin(r)
	return origin + "/api/linear/auth/oauth/callback", nil
}

func (s *Server) deriveRequestOrigin(r *http.Request) string {
	scheme := "http"
	if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto != "" {
		first, _, _ := strings.Cut(proto, ",")
		first = strings.ToLower(strings.TrimSpace(first))
		if first == "https" || first == "http" {
			scheme = first
		}
	} else if r.TLS != nil {
		scheme = "https"
	}

	host := strings.TrimSpace(r.Host)
	if host != "" {
		if u, err := url.Parse(scheme + "://" + host); err == nil && u.Host != "" && u.User == nil && u.Path == "" {
			return u.Scheme + "://" + u.Host
		}
	}
	if canon := s.CanonicalOrigin(); canon != "" {
		return canon
	}
	return fmt.Sprintf("http://127.0.0.1:%d", cmp.Or(s.listenPort, 6123))
}

func (s *Server) storePendingOAuth(state string, flow pendingOAuthFlow) {
	now := s.now().UTC()
	s.plans.pendingOAuthMu.Lock()
	defer s.plans.pendingOAuthMu.Unlock()
	if s.plans.pendingOAuth == nil {
		s.plans.pendingOAuth = make(map[string]pendingOAuthFlow)
	}
	for k, v := range s.plans.pendingOAuth {
		if !now.Before(v.ExpiresAt) {
			delete(s.plans.pendingOAuth, k)
		}
	}
	for len(s.plans.pendingOAuth) >= maxPendingOAuth {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range s.plans.pendingOAuth {
			if oldestKey == "" || v.CreatedAt.Before(oldestTime) {
				oldestKey = k
				oldestTime = v.CreatedAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(s.plans.pendingOAuth, oldestKey)
	}
	s.plans.pendingOAuth[state] = flow
}

func (s *Server) consumePendingOAuth(state string) (pendingOAuthFlow, bool) {
	trimmed := strings.TrimSpace(state)
	if trimmed == "" {
		return pendingOAuthFlow{}, false
	}
	now := s.now().UTC()
	s.plans.pendingOAuthMu.Lock()
	defer s.plans.pendingOAuthMu.Unlock()
	flow, ok := s.plans.pendingOAuth[trimmed]
	if ok {
		delete(s.plans.pendingOAuth, trimmed)
	}
	if !ok || !now.Before(flow.ExpiresAt) {
		return pendingOAuthFlow{}, false
	}
	return flow, true
}

func (s *Server) completeOAuthFlow(ctx context.Context, flow pendingOAuthFlow, code string) (linear.AccountMetadata, int, error) {
	store, err := s.linearAccountStore()
	if err != nil {
		return linear.AccountMetadata{}, http.StatusInternalServerError, err
	}
	creds, err := linear.ExchangeOAuthCode(
		ctx,
		s.plans.linearHTTPClient,
		s.linearOAuthTokenEndpoint(),
		flow.ClientID,
		code,
		flow.RedirectURI,
		flow.Verifier,
		s.now,
	)
	if err != nil {
		msg := s.redactLinearError(store, err, flow.Verifier, code)
		return linear.AccountMetadata{}, http.StatusBadGateway, errors.New(msg)
	}

	client, err := linear.NewClientWithCredential(linear.Credential{
		Token:  creds.AccessToken,
		Kind:   linear.AuthKindBearer,
		Source: linear.AuthSourceOAuth,
		OAuth:  &creds,
	}, s.linearClientOpts()...)
	if err != nil {
		msg := s.redactLinearError(store, err, flow.Verifier, code, creds.AccessToken, creds.RefreshToken)
		return linear.AccountMetadata{}, http.StatusBadGateway, errors.New(msg)
	}

	viewer, err := client.Viewer(ctx)
	if err != nil {
		status := classifyViewerErrorStatus(err)
		msg := s.redactLinearError(store, err, flow.Verifier, code, creds.AccessToken, creds.RefreshToken)
		return linear.AccountMetadata{}, status, fmt.Errorf("Linear viewer lookup failed: %s", msg)
	}
	if viewer.Organization == nil || strings.TrimSpace(viewer.Organization.URLKey) == "" {
		return linear.AccountMetadata{}, http.StatusBadGateway, errors.New("Linear viewer response missing organization urlKey")
	}

	meta, err := store.UpsertAccount(linear.AccountEntry{
		OrgID:       viewer.Organization.ID,
		OrgSlug:     viewer.Organization.URLKey,
		OrgName:     viewer.Organization.Name,
		ViewerID:    viewer.ID,
		ViewerName:  viewer.Name,
		ViewerEmail: viewer.Email,
		AuthKind:    linear.AccountAuthKindOAuth,
		OAuth:       &creds,
	})
	if err != nil {
		msg := s.redactLinearError(store, err, flow.Verifier, code, creds.AccessToken, creds.RefreshToken)
		return linear.AccountMetadata{}, http.StatusBadRequest, errors.New(msg)
	}
	if router, rerr := s.linearRouter(); rerr == nil && router != nil {
		router.InvalidateAccount(meta.OrgSlug)
	}
	s.notifyLinearAuthPlansChanged(ctx, meta.OrgSlug)
	return meta, http.StatusOK, nil
}

// handleLinearOAuthCallback serves GET /api/linear/auth/oauth/callback.
func (s *Server) handleLinearOAuthCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := strings.TrimSpace(q.Get("state"))
	flow, ok := s.consumePendingOAuth(state)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid or expired Linear OAuth state")
		return
	}

	if oauthErr := strings.TrimSpace(q.Get("error")); oauthErr != "" {
		desc := strings.TrimSpace(q.Get("error_description"))
		msg := oauthErr
		if desc != "" {
			msg += ": " + desc
		}
		msg = linear.RedactSecrets(msg, flow.Verifier)
		s.writeOAuthCallbackResult(w, r, flow.Popup, nil, msg)
		return
	}

	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		s.writeOAuthCallbackResult(w, r, flow.Popup, nil, "Missing authorization code")
		return
	}

	ctx, cancel := planContext(r, planWriteTimeout)
	defer cancel()
	meta, _, err := s.completeOAuthFlow(ctx, flow, code)
	if err != nil {
		s.writeOAuthCallbackResult(w, r, flow.Popup, nil, err.Error())
		return
	}
	s.writeOAuthCallbackResult(w, r, flow.Popup, &meta, "")
}

func (s *Server) writeOAuthCallbackResult(w http.ResponseWriter, r *http.Request, popup bool, meta *linear.AccountMetadata, errMsg string) {
	if !popup {
		target := "/?settings=connections"
		if errMsg != "" {
			target += "&linear_error=" + url.QueryEscape(errMsg)
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}

	type popupPayload struct {
		Type    string `json:"type"`
		OK      bool   `json:"ok"`
		OrgSlug string `json:"org_slug,omitempty"`
		OrgName string `json:"org_name,omitempty"`
		Error   string `json:"error,omitempty"`
	}
	payload := popupPayload{
		Type:  "hexokit:linear-oauth",
		OK:    errMsg == "",
		Error: errMsg,
	}
	if meta != nil {
		payload.OrgSlug = meta.OrgSlug
		payload.OrgName = meta.OrgName
	}
	rawJSON, _ := json.Marshal(payload)

	status := http.StatusOK
	heading := "HexoKit connected to Linear"
	detail := "You may close this window and return to HexoKit."
	fallback := "/?settings=connections"
	if errMsg != "" {
		status = http.StatusBadRequest
		heading = "Linear authentication failed"
		detail = errMsg
		fallback += "&linear_error=" + url.QueryEscape(errMsg)
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html><html><body><h2>%s</h2><p>%s</p><p><a href="%s">Return to HexoKit</a></p><script>(function(){try{if(window.opener){window.opener.postMessage(%s,window.location.origin);}}catch(_){}try{window.close();}catch(_){}})();</script></body></html>`,
		html.EscapeString(heading),
		html.EscapeString(detail),
		html.EscapeString(fallback),
		string(rawJSON),
	)
}

type linearOAuthCompleteBody struct {
	State       string `json:"state"`
	Code        string `json:"code"`
	CallbackURL string `json:"callback_url"`
}

// handleLinearOAuthComplete serves POST /api/linear/auth/oauth/complete for
// manual-paste completion when Linear cannot redirect directly to the daemon.
func (s *Server) handleLinearOAuthComplete(w http.ResponseWriter, r *http.Request) {
	var body linearOAuthCompleteBody
	if !decodePlanBody(w, r, &body, false) {
		return
	}

	state := strings.TrimSpace(body.State)
	code := strings.TrimSpace(body.Code)
	if cb := strings.TrimSpace(body.CallbackURL); cb != "" {
		u, err := url.Parse(cb)
		if err != nil {
			writeError(w, http.StatusBadRequest, "Invalid callback_url")
			return
		}
		q := u.Query()
		if oauthErr := strings.TrimSpace(q.Get("error")); oauthErr != "" {
			desc := strings.TrimSpace(q.Get("error_description"))
			msg := oauthErr
			if desc != "" {
				msg += ": " + desc
			}
			writeError(w, http.StatusBadRequest, "Linear OAuth failed: "+msg)
			return
		}
		if state == "" {
			state = strings.TrimSpace(q.Get("state"))
		}
		if code == "" {
			code = strings.TrimSpace(q.Get("code"))
		}
	}
	if state == "" || code == "" {
		writeError(w, http.StatusBadRequest, "state and code (or callback_url containing them) are required")
		return
	}

	flow, ok := s.consumePendingOAuth(state)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid or expired Linear OAuth state")
		return
	}

	ctx, cancel := planContext(r, planWriteTimeout)
	defer cancel()
	meta, status, err := s.completeOAuthFlow(ctx, flow, code)
	if err != nil {
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, meta)
}

type linearAuthRemoveBody struct {
	OrgSlug string `json:"org_slug"`
}

// handleLinearAuthRemove serves POST /api/linear/auth/remove.
func (s *Server) handleLinearAuthRemove(w http.ResponseWriter, r *http.Request) {
	var body linearAuthRemoveBody
	if !decodePlanBody(w, r, &body, false) {
		return
	}
	orgSlug := strings.ToLower(strings.TrimSpace(body.OrgSlug))
	if msg := validate.ValidateOrgSlug(orgSlug); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	store, err := s.linearAccountStore()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Failed to open Linear accounts store")
		return
	}
	if err := store.RemoveAccount(orgSlug); err != nil {
		switch {
		case errors.Is(err, linear.ErrAccountReadOnly):
			writeError(w, http.StatusConflict, err.Error())
		case errors.Is(err, linear.ErrAccountNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "Failed to remove Linear account: "+err.Error())
		}
		return
	}

	if router, rerr := s.linearRouter(); rerr == nil && router != nil {
		router.DropAccount(orgSlug)
	}
	s.notifyLinearAuthPlansChanged(r.Context(), orgSlug)

	res, err := s.buildLinearAuthStatus(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Removed account but failed to read status: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}
