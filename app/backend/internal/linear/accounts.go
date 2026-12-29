package linear

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"hexokit/internal/apphome"
	"hexokit/internal/filelock"
	"hexokit/internal/fsatomic"
	"hexokit/internal/validate"
)

const (
	// AccountsStoreVersion is the on-disk schema version for linear-accounts.json.
	AccountsStoreVersion = 1

	// EnvAccountSlug is the synthetic org_slug surfaced for a non-removable
	// LINEAR_API_KEY environment override.
	EnvAccountSlug = "env"

	// LegacyOAuthAccountSlug is the synthetic org_slug surfaced for a legacy
	// linear-oauth.json credential file when not superseded by linear-accounts.json.
	LegacyOAuthAccountSlug = "legacy-oauth"

	// LegacyKeyAccountSlug is the synthetic org_slug surfaced for a legacy
	// linear-key credential file when not superseded by linear-accounts.json.
	LegacyKeyAccountSlug = "legacy-key"
)

// AccountAuthKind is the closed set of credential types persisted inside an
// AccountEntry.
type AccountAuthKind string

const (
	AccountAuthKindOAuth  AccountAuthKind = "oauth"
	AccountAuthKindAPIKey AccountAuthKind = "api_key"
)

// ParseAccountAuthKind validates a closed-set AccountAuthKind value.
func ParseAccountAuthKind(raw string) (AccountAuthKind, error) {
	switch AccountAuthKind(strings.ToLower(strings.TrimSpace(raw))) {
	case AccountAuthKindOAuth:
		return AccountAuthKindOAuth, nil
	case AccountAuthKindAPIKey:
		return AccountAuthKindAPIKey, nil
	default:
		return "", fmt.Errorf("invalid linear account auth kind %q (valid: oauth, api_key)", raw)
	}
}

// AccountSource identifies where an active account entry originated.
type AccountSource string

const (
	AccountSourceAccounts    AccountSource = "accounts"
	AccountSourceEnv         AccountSource = "env"
	AccountSourceLegacyOAuth AccountSource = "legacy_oauth"
	AccountSourceLegacyKey   AccountSource = "legacy_key"
)

// ParseAccountSource validates a closed-set AccountSource value.
func ParseAccountSource(raw string) (AccountSource, error) {
	switch AccountSource(strings.ToLower(strings.TrimSpace(raw))) {
	case AccountSourceAccounts:
		return AccountSourceAccounts, nil
	case AccountSourceEnv:
		return AccountSourceEnv, nil
	case AccountSourceLegacyOAuth:
		return AccountSourceLegacyOAuth, nil
	case AccountSourceLegacyKey:
		return AccountSourceLegacyKey, nil
	default:
		return "", fmt.Errorf("invalid linear account source %q (valid: accounts, env, legacy_oauth, legacy_key)", raw)
	}
}

var (
	// ErrAccountNotFound reports that no connected Linear account matched the requested org_slug.
	ErrAccountNotFound = errors.New("linear account not found")
	// ErrAccountReadOnly reports an attempt to mutate or remove a read-only LINEAR_API_KEY env override.
	ErrAccountReadOnly = errors.New("linear account is read-only (configured via LINEAR_API_KEY env)")
)

// DefaultAccountsPath resolves the state-home multi-account store path
// ($XDG_STATE_HOME/<ActiveName()>/linear-accounts.json).
func DefaultAccountsPath() (string, error) {
	return apphome.LinearAccountsPath()
}

// AccountEntry is one organization-keyed credential record stored in
// linear-accounts.json (mode 0600).
type AccountEntry struct {
	OrgID       string            `json:"org_id,omitempty"`
	OrgSlug     string            `json:"org_slug"`
	OrgName     string            `json:"org_name,omitempty"`
	ViewerID    string            `json:"viewer_id,omitempty"`
	ViewerName  string            `json:"viewer_name,omitempty"`
	ViewerEmail string            `json:"viewer_email,omitempty"`
	AuthKind    AccountAuthKind   `json:"auth_kind"`
	APIKey      string            `json:"api_key,omitempty"`
	OAuth       *OAuthCredentials `json:"oauth,omitempty"`
	AddedAt     time.Time         `json:"added_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
}

// Metadata projects an AccountEntry to non-secret AccountMetadata.
func (e AccountEntry) Metadata(source AccountSource, removable bool, now time.Time) AccountMetadata {
	if now.IsZero() {
		now = time.Now()
	}
	meta := AccountMetadata{
		OrgID:       e.OrgID,
		OrgSlug:     e.OrgSlug,
		OrgName:     e.OrgName,
		ViewerID:    e.ViewerID,
		ViewerName:  e.ViewerName,
		ViewerEmail: e.ViewerEmail,
		AuthKind:    e.AuthKind,
		Source:      source,
		Removable:   removable,
	}
	if !e.AddedAt.IsZero() {
		t := e.AddedAt.UTC()
		meta.AddedAt = &t
	}
	if !e.UpdatedAt.IsZero() {
		t := e.UpdatedAt.UTC()
		meta.UpdatedAt = &t
	}
	if e.AuthKind == AccountAuthKindOAuth && e.OAuth != nil {
		meta.ClientID = e.OAuth.ClientID
		meta.HasRefreshToken = strings.TrimSpace(e.OAuth.RefreshToken) != ""
		if !e.OAuth.ExpiresAt.IsZero() {
			exp := e.OAuth.ExpiresAt.UTC()
			meta.ExpiresAt = &exp
			meta.Expired = e.OAuth.IsExpired(now)
		}
	}
	return meta
}

// AccountMetadata is the secret-free public view of a connected Linear account.
type AccountMetadata struct {
	OrgID           string          `json:"org_id,omitempty"`
	OrgSlug         string          `json:"org_slug"`
	OrgName         string          `json:"org_name,omitempty"`
	ViewerID        string          `json:"viewer_id,omitempty"`
	ViewerName      string          `json:"viewer_name,omitempty"`
	ViewerEmail     string          `json:"viewer_email,omitempty"`
	AuthKind        AccountAuthKind `json:"auth_kind"`
	Source          AccountSource   `json:"source"`
	Removable       bool            `json:"removable"`
	ClientID        string          `json:"client_id,omitempty"`
	ExpiresAt       *time.Time      `json:"expires_at,omitempty"`
	HasRefreshToken bool            `json:"has_refresh_token,omitempty"`
	Expired         bool            `json:"expired,omitempty"`
	AddedAt         *time.Time      `json:"added_at,omitempty"`
	UpdatedAt       *time.Time      `json:"updated_at,omitempty"`
	RateLimit       *RateLimitState `json:"rate_limit,omitempty"`
}

// ResolvedAccount pairs secret-free metadata with an authenticated client
// factory for that account.
type ResolvedAccount struct {
	Metadata AccountMetadata
	entry    AccountEntry
	store    *AccountStore
}

// NewClient constructs a Linear GraphQL Client authenticated for this account.
func (a ResolvedAccount) NewClient(opts ...ClientOption) (*Client, error) {
	//exhaustive:enforce
	switch a.Metadata.Source {
	case AccountSourceAccounts:
		//exhaustive:enforce
		switch a.entry.AuthKind {
		case AccountAuthKindOAuth:
			if a.store == nil {
				if a.entry.OAuth == nil {
					return nil, ErrNoAPIKey
				}
				return NewClientWithCredential(Credential{
					Token:  a.entry.OAuth.AccessToken,
					Kind:   AuthKindBearer,
					Source: AuthSourceOAuth,
					OAuth:  a.entry.OAuth,
				}, opts...)
			}
			src := a.store.NewAccountOAuthTokenSource(a.Metadata.OrgSlug)
			return NewClientWithTokenProvider(src, opts...)
		case AccountAuthKindAPIKey:
			return NewClientWithCredential(Credential{
				Token:  a.entry.APIKey,
				Kind:   AuthKindAPIKey,
				Source: AuthSourceFile,
			}, opts...)
		}
	case AccountSourceEnv:
		return NewClientWithCredential(Credential{
			Token:  a.entry.APIKey,
			Kind:   AuthKindAPIKey,
			Source: AuthSourceEnv,
		}, opts...)
	case AccountSourceLegacyOAuth:
		if a.store != nil && a.store.oauthPath != "" {
			var oauthOpts []OAuthOption
			if a.store.tokenURL != "" {
				oauthOpts = append(oauthOpts, WithOAuthTokenURL(a.store.tokenURL))
			}
			if a.store.httpClient != nil {
				oauthOpts = append(oauthOpts, WithOAuthHTTPClient(a.store.httpClient))
			}
			if a.store.nowFn != nil {
				oauthOpts = append(oauthOpts, WithOAuthClock(a.store.nowFn))
			}
			src := NewOAuthTokenSource(a.store.oauthPath, oauthOpts...)
			return NewClientWithTokenProvider(src, opts...)
		}
		if a.entry.OAuth == nil {
			return nil, ErrNoAPIKey
		}
		return NewClientWithCredential(Credential{
			Token:  a.entry.OAuth.AccessToken,
			Kind:   AuthKindBearer,
			Source: AuthSourceOAuth,
			OAuth:  a.entry.OAuth,
		}, opts...)
	case AccountSourceLegacyKey:
		return NewClientWithCredential(Credential{
			Token:  a.entry.APIKey,
			Kind:   AuthKindAPIKey,
			Source: AuthSourceFile,
		}, opts...)
	}
	return nil, ErrNoAPIKey
}

type accountsFile struct {
	Version  int                     `json:"version"`
	Accounts map[string]AccountEntry `json:"accounts"`
}

// AccountStoreOption configures an AccountStore.
type AccountStoreOption func(*AccountStore)

// WithLegacyPaths sets fallback paths for legacy linear-key and
// linear-oauth.json files.
func WithLegacyPaths(keyPath, oauthPath string) AccountStoreOption {
	return func(s *AccountStore) {
		s.keyPath = strings.TrimSpace(keyPath)
		s.oauthPath = strings.TrimSpace(oauthPath)
	}
}

// WithAccountTokenURL overrides the OAuth 2.0 token refresh URL.
func WithAccountTokenURL(tokenURL string) AccountStoreOption {
	return func(s *AccountStore) {
		if trimmed := strings.TrimSpace(tokenURL); trimmed != "" {
			s.tokenURL = trimmed
		}
	}
}

// WithAccountHTTPClient overrides the HTTP client used for OAuth token refresh.
func WithAccountHTTPClient(hc *http.Client) AccountStoreOption {
	return func(s *AccountStore) {
		if hc != nil {
			s.httpClient = hc
		}
	}
}

// WithAccountClock overrides time.Now for deterministic expiry/refresh tests.
func WithAccountClock(fn func() time.Time) AccountStoreOption {
	return func(s *AccountStore) {
		if fn != nil {
			s.nowFn = fn
		}
	}
}

// AccountStore manages linear-accounts.json (mode 0600) with atomic writes,
// cross-process file locking on refresh and mutations, and full backward
// compatibility with legacy single-account credentials.
type AccountStore struct {
	accountsPath string
	keyPath      string
	oauthPath    string
	tokenURL     string
	httpClient   *http.Client
	nowFn        func() time.Time
	mu           sync.Mutex
}

// NewAccountStore constructs an AccountStore rooted at accountsPath.
func NewAccountStore(accountsPath string, opts ...AccountStoreOption) *AccountStore {
	s := &AccountStore{
		accountsPath: strings.TrimSpace(accountsPath),
		tokenURL:     DefaultOAuthTokenURL,
		httpClient:   &http.Client{Timeout: defaultHTTPTimeout},
		nowFn:        time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// NewDefaultAccountStore constructs an AccountStore using apphome paths.
func NewDefaultAccountStore(opts ...AccountStoreOption) (*AccountStore, error) {
	accountsPath, err := DefaultAccountsPath()
	if err != nil {
		return nil, err
	}
	keyPath, err := DefaultKeyPath()
	if err != nil {
		return nil, err
	}
	oauthPath, err := DefaultOAuthPath()
	if err != nil {
		return nil, err
	}
	allOpts := append([]AccountStoreOption{WithLegacyPaths(keyPath, oauthPath)}, opts...)
	return NewAccountStore(accountsPath, allOpts...), nil
}

// AccountsPath returns the path to linear-accounts.json.
func (s *AccountStore) AccountsPath() string { return s.accountsPath }

// KeyPath returns the configured legacy linear-key path.
func (s *AccountStore) KeyPath() string { return s.keyPath }

// OAuthPath returns the configured legacy linear-oauth.json path.
func (s *AccountStore) OAuthPath() string { return s.oauthPath }

// UpsertAccount validates and atomically persists entry keyed by normalized
// org_slug under both an in-process mutex and cross-process filelock.Exclusive.
func (s *AccountStore) UpsertAccount(entry AccountEntry) (AccountMetadata, error) {
	if s.accountsPath == "" {
		return AccountMetadata{}, errors.New("linear accounts path is required")
	}
	normalized, err := normalizeAndValidateAccountEntry(entry)
	if err != nil {
		return AccountMetadata{}, err
	}

	var saved AccountEntry
	var now time.Time
	if err := s.withFileLock(context.Background(), func() error {
		f, err := s.readAccountsFileLocked()
		if err != nil {
			return err
		}
		now = s.nowFn().UTC()
		if existing, ok := f.Accounts[normalized.OrgSlug]; ok && !existing.AddedAt.IsZero() {
			normalized.AddedAt = existing.AddedAt.UTC()
		} else if normalized.AddedAt.IsZero() {
			normalized.AddedAt = now
		}
		normalized.UpdatedAt = now
		f.Accounts[normalized.OrgSlug] = normalized
		if err := s.writeAccountsFileLocked(f); err != nil {
			return err
		}
		saved = normalized
		return nil
	}); err != nil {
		return AccountMetadata{}, err
	}
	return saved.Metadata(AccountSourceAccounts, true, now), nil
}

// RemoveAccount removes orgSlug from linear-accounts.json (or legacy files if
// targeting legacy-oauth/legacy-key). Returns ErrAccountReadOnly if targeting the
// active LINEAR_API_KEY env override, or ErrAccountNotFound if absent.
func (s *AccountStore) RemoveAccount(orgSlug string) error {
	slug := strings.ToLower(strings.TrimSpace(orgSlug))
	if msg := validate.ValidateOrgSlug(slug); msg != "" {
		return errors.New(msg)
	}
	if slug == EnvAccountSlug && strings.TrimSpace(os.Getenv(EnvAPIKey)) != "" {
		return ErrAccountReadOnly
	}
	if slug == LegacyOAuthAccountSlug && s.oauthPath != "" {
		if _, err := os.Stat(s.oauthPath); err == nil {
			return ClearOAuthCredentials(s.oauthPath)
		}
	}
	if slug == LegacyKeyAccountSlug && s.keyPath != "" {
		if _, err := os.Stat(s.keyPath); err == nil {
			return ClearKey(s.keyPath)
		}
	}
	if s.accountsPath == "" {
		return ErrAccountNotFound
	}

	return s.withFileLock(context.Background(), func() error {
		f, err := s.readAccountsFileLocked()
		if err != nil {
			return err
		}
		if _, ok := f.Accounts[slug]; !ok {
			return fmt.Errorf("%w: %s", ErrAccountNotFound, slug)
		}
		delete(f.Accounts, slug)
		if len(f.Accounts) == 0 {
			if err := os.Remove(s.accountsPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("remove %s: %w", s.accountsPath, err)
			}
			return nil
		}
		return s.writeAccountsFileLocked(f)
	})
}

// ClearAccounts removes all entries from linear-accounts.json.
func (s *AccountStore) ClearAccounts() error {
	if s.accountsPath == "" {
		return nil
	}
	return s.withFileLock(context.Background(), func() error {
		if err := os.Remove(s.accountsPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", s.accountsPath, err)
		}
		return nil
	})
}

// ClearAll removes linear-accounts.json plus any legacy linear-oauth.json and
// linear-key files.
func (s *AccountStore) ClearAll() error {
	if err := s.ClearAccounts(); err != nil {
		return err
	}
	_ = os.Remove(s.accountsPath + ".lock")
	if err := ClearOAuthCredentials(s.oauthPath); err != nil {
		return err
	}
	if err := ClearKey(s.keyPath); err != nil {
		return err
	}
	return nil
}

// GetAccount loads a single persisted entry from linear-accounts.json.
func (s *AccountStore) GetAccount(orgSlug string) (AccountEntry, bool, error) {
	if s.accountsPath == "" {
		return AccountEntry{}, false, nil
	}
	slug := strings.ToLower(strings.TrimSpace(orgSlug))
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.readAccountsFileLocked()
	if err != nil {
		return AccountEntry{}, false, err
	}
	entry, ok := f.Accounts[slug]
	if !ok {
		return AccountEntry{}, false, nil
	}
	return cloneAccountEntry(entry), true, nil
}

// ListAccounts returns secret-free metadata for all active accounts (env
// override, persisted accounts, and non-superseded legacy fallback) plus
// whether LINEAR_API_KEY env override is active.
func (s *AccountStore) ListAccounts() ([]AccountMetadata, bool, error) {
	resolved, envOverride, err := s.ResolveAccounts()
	if err != nil {
		return nil, envOverride, err
	}
	out := make([]AccountMetadata, 0, len(resolved))
	for _, r := range resolved {
		out = append(out, r.Metadata)
	}
	return out, envOverride, nil
}

// ResolveAccounts returns all active accounts across LINEAR_API_KEY env,
// linear-accounts.json, and non-superseded legacy fallback files.
func (s *AccountStore) ResolveAccounts() ([]ResolvedAccount, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := s.readAccountsFileLocked()
	if err != nil {
		return nil, false, err
	}
	now := s.nowFn()
	envKey := strings.TrimSpace(os.Getenv(EnvAPIKey))
	envOverride := envKey != ""

	slugs := make([]string, 0, len(f.Accounts))
	for slug := range f.Accounts {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)

	var out []ResolvedAccount
	if envOverride {
		entry := AccountEntry{
			OrgSlug:  EnvAccountSlug,
			OrgName:  "Environment (LINEAR_API_KEY)",
			AuthKind: AccountAuthKindAPIKey,
			APIKey:   envKey,
		}
		out = append(out, ResolvedAccount{
			Metadata: entry.Metadata(AccountSourceEnv, false, now),
			entry:    entry,
			store:    s,
		})
	}

	for _, slug := range slugs {
		entry := cloneAccountEntry(f.Accounts[slug])
		out = append(out, ResolvedAccount{
			Metadata: entry.Metadata(AccountSourceAccounts, true, now),
			entry:    entry,
			store:    s,
		})
	}

	// Legacy fallback: surface linear-oauth.json (or linear-key when OAuth is
	// absent) unless an account entry already carries the exact same credential.
	if s.oauthPath != "" {
		if creds, oerr := ReadOAuthCredentials(s.oauthPath); oerr == nil {
			if !accountsContainOAuth(f.Accounts, creds) {
				cp := creds
				entry := AccountEntry{
					OrgSlug:  LegacyOAuthAccountSlug,
					OrgName:  "Legacy OAuth",
					AuthKind: AccountAuthKindOAuth,
					OAuth:    &cp,
				}
				out = append(out, ResolvedAccount{
					Metadata: entry.Metadata(AccountSourceLegacyOAuth, true, now),
					entry:    entry,
					store:    s,
				})
			}
			return out, envOverride, nil
		}
	}
	if s.keyPath != "" {
		if data, kerr := os.ReadFile(s.keyPath); kerr == nil {
			if key := strings.TrimSpace(string(data)); key != "" {
				if !accountsContainAPIKey(f.Accounts, key) {
					entry := AccountEntry{
						OrgSlug:  LegacyKeyAccountSlug,
						OrgName:  "Legacy API Key",
						AuthKind: AccountAuthKindAPIKey,
						APIKey:   key,
					}
					out = append(out, ResolvedAccount{
						Metadata: entry.Metadata(AccountSourceLegacyKey, true, now),
						entry:    entry,
						store:    s,
					})
				}
			}
		}
	}

	return out, envOverride, nil
}

// ResolveAccount finds a single active account by orgSlug.
func (s *AccountStore) ResolveAccount(orgSlug string) (ResolvedAccount, error) {
	want := strings.ToLower(strings.TrimSpace(orgSlug))
	if want == "" {
		return ResolvedAccount{}, ErrAccountNotFound
	}
	accounts, _, err := s.ResolveAccounts()
	if err != nil {
		return ResolvedAccount{}, err
	}
	for _, acc := range accounts {
		if acc.Metadata.OrgSlug == want {
			return acc, nil
		}
	}
	return ResolvedAccount{}, fmt.Errorf("%w: %s", ErrAccountNotFound, want)
}

// ClientFor constructs a Linear GraphQL Client for the named orgSlug.
func (s *AccountStore) ClientFor(orgSlug string, opts ...ClientOption) (*Client, error) {
	acc, err := s.ResolveAccount(orgSlug)
	if err != nil {
		return nil, err
	}
	return acc.NewClient(opts...)
}

// AuthSecrets returns all raw credential strings currently active in the store,
// env override, or legacy files so callers can redact them from errors/logs.
func (s *AccountStore) AuthSecrets() []string {
	var secrets []string
	if v := strings.TrimSpace(os.Getenv(EnvAPIKey)); v != "" {
		secrets = append(secrets, v)
	}
	s.mu.Lock()
	f, err := s.readAccountsFileLocked()
	s.mu.Unlock()
	if err == nil {
		for _, entry := range f.Accounts {
			if entry.APIKey != "" {
				secrets = append(secrets, entry.APIKey)
			}
			if entry.OAuth != nil {
				if entry.OAuth.AccessToken != "" {
					secrets = append(secrets, entry.OAuth.AccessToken)
				}
				if entry.OAuth.RefreshToken != "" {
					secrets = append(secrets, entry.OAuth.RefreshToken)
				}
			}
		}
	}
	if s.oauthPath != "" {
		if creds, oerr := ReadOAuthCredentials(s.oauthPath); oerr == nil {
			secrets = append(secrets, creds.AccessToken, creds.RefreshToken)
		}
	}
	if s.keyPath != "" {
		if data, kerr := os.ReadFile(s.keyPath); kerr == nil {
			if k := strings.TrimSpace(string(data)); k != "" {
				secrets = append(secrets, k)
			}
		}
	}
	return nonEmptySecrets(secrets...)
}

// NewAccountOAuthTokenSource constructs a TokenProvider bound to one
// organization's OAuth entry inside linear-accounts.json.
func (s *AccountStore) NewAccountOAuthTokenSource(orgSlug string) *AccountOAuthTokenSource {
	return &AccountOAuthTokenSource{
		store:   s,
		orgSlug: strings.ToLower(strings.TrimSpace(orgSlug)),
	}
}

// AccountOAuthTokenSource supplies an auto-refreshing Bearer header for one
// organization inside AccountStore, re-reading linear-accounts.json under
// cross-process filelock.Exclusive on refresh so concurrent daemon/CLI
// refreshes preserve rotated tokens and never clobber sibling accounts.
type AccountOAuthTokenSource struct {
	store   *AccountStore
	orgSlug string
}

// AuthHeader implements TokenProvider for one OAuth account in AccountStore.
func (src *AccountOAuthTokenSource) AuthHeader(ctx context.Context, forceRefresh bool) (string, []string, error) {
	if src == nil || src.store == nil {
		return "", nil, ErrNoAPIKey
	}
	entry, ok, err := src.store.GetAccount(src.orgSlug)
	if err != nil {
		return "", nil, err
	}
	if !ok || entry.AuthKind != AccountAuthKindOAuth || entry.OAuth == nil {
		return "", nil, fmt.Errorf("%w: %s", ErrAccountNotFound, src.orgSlug)
	}
	creds := *entry.OAuth
	now := src.store.nowFn()
	if !forceRefresh && !creds.NeedsRefresh(now) {
		return "Bearer " + creds.AccessToken, nonEmptySecrets(creds.AccessToken, creds.RefreshToken), nil
	}
	if creds.RefreshToken == "" {
		if creds.IsExpired(now) || forceRefresh {
			return "", nonEmptySecrets(creds.AccessToken), fmt.Errorf("linear OAuth token for %s expired and has no refresh_token (run `xk plan auth login`)", src.orgSlug)
		}
		return "Bearer " + creds.AccessToken, nonEmptySecrets(creds.AccessToken), nil
	}

	updated, prev, err := src.store.refreshAccountOAuth(ctx, src.orgSlug, creds, forceRefresh)
	secrets := nonEmptySecrets(
		updated.AccessToken, updated.RefreshToken,
		prev.AccessToken, prev.RefreshToken,
		creds.AccessToken, creds.RefreshToken,
	)
	if err != nil {
		return "", secrets, err
	}
	return "Bearer " + updated.AccessToken, secrets, nil
}

func (s *AccountStore) refreshAccountOAuth(ctx context.Context, orgSlug string, before OAuthCredentials, forceRefresh bool) (OAuthCredentials, OAuthCredentials, error) {
	var updated, diskBefore OAuthCredentials
	err := s.withFileLock(ctx, func() error {
		f, err := s.readAccountsFileLocked()
		if err != nil {
			return err
		}
		entry, ok := f.Accounts[orgSlug]
		if !ok || entry.AuthKind != AccountAuthKindOAuth || entry.OAuth == nil {
			return fmt.Errorf("%w: %s", ErrAccountNotFound, orgSlug)
		}
		fresh := *entry.OAuth
		diskBefore = fresh
		now := s.nowFn()
		if fresh.AccessToken != before.AccessToken && !fresh.NeedsRefresh(now) {
			updated = fresh
			return nil
		}
		if !forceRefresh && !fresh.NeedsRefresh(now) {
			updated = fresh
			return nil
		}
		if fresh.RefreshToken == "" {
			return fmt.Errorf("linear OAuth token for %s expired and has no refresh_token (run `xk plan auth login`)", orgSlug)
		}

		form := url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {fresh.RefreshToken},
		}
		if fresh.ClientID != "" {
			form.Set("client_id", fresh.ClientID)
		}
		tokenURL := s.tokenURL
		if tokenURL == "" {
			tokenURL = DefaultOAuthTokenURL
		}
		tokResp, err := postOAuthToken(ctx, s.httpClient, tokenURL, form, nonEmptySecrets(fresh.AccessToken, fresh.RefreshToken))
		if err != nil {
			return fmt.Errorf("refresh linear OAuth token for %s: %w", orgSlug, err)
		}

		next := OAuthCredentials{
			AccessToken:  tokResp.AccessToken,
			RefreshToken: tokResp.RefreshToken,
			TokenType:    tokResp.TokenType,
			Scope:        tokResp.Scope,
			ClientID:     fresh.ClientID,
		}
		if next.RefreshToken == "" {
			next.RefreshToken = fresh.RefreshToken
		}
		if next.TokenType == "" {
			next.TokenType = "Bearer"
		}
		if next.Scope == "" {
			next.Scope = fresh.Scope
		}
		if tokResp.ExpiresIn > 0 {
			next.ExpiresAt = s.nowFn().Add(time.Duration(tokResp.ExpiresIn) * time.Second).UTC()
		}
		entry.OAuth = &next
		entry.UpdatedAt = s.nowFn().UTC()
		f.Accounts[orgSlug] = entry
		if err := s.writeAccountsFileLocked(f); err != nil {
			return fmt.Errorf("persist refreshed linear OAuth token for %s: %w", orgSlug, err)
		}
		updated = next
		return nil
	})
	return updated, diskBefore, err
}

func (s *AccountStore) withFileLock(ctx context.Context, fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	lockPath := s.accountsPath + ".lock"
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return fmt.Errorf("create accounts lock dir: %w", err)
	}
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open accounts lock %s: %w", lockPath, err)
	}
	defer lockFile.Close()

	lockCtx, cancel := context.WithTimeout(ctx, oauthLockTimeout)
	defer cancel()
	if err := filelock.Exclusive(lockCtx, lockFile); err != nil {
		return fmt.Errorf("acquire accounts lock: %w", err)
	}
	return fn()
}

func (s *AccountStore) readAccountsFileLocked() (accountsFile, error) {
	if s.accountsPath == "" {
		return accountsFile{Version: AccountsStoreVersion, Accounts: map[string]AccountEntry{}}, nil
	}
	data, err := os.ReadFile(s.accountsPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return accountsFile{Version: AccountsStoreVersion, Accounts: map[string]AccountEntry{}}, nil
		}
		return accountsFile{}, fmt.Errorf("read linear accounts %s: %w", s.accountsPath, err)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return accountsFile{Version: AccountsStoreVersion, Accounts: map[string]AccountEntry{}}, nil
	}
	var parsed accountsFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return accountsFile{}, fmt.Errorf("decode linear accounts %s: %w", s.accountsPath, err)
	}
	if parsed.Accounts == nil {
		parsed.Accounts = map[string]AccountEntry{}
	}
	if parsed.Version == 0 {
		parsed.Version = AccountsStoreVersion
	}
	return parsed, nil
}

func (s *AccountStore) writeAccountsFileLocked(f accountsFile) error {
	if f.Version == 0 {
		f.Version = AccountsStoreVersion
	}
	if f.Accounts == nil {
		f.Accounts = map[string]AccountEntry{}
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("encode linear accounts: %w", err)
	}
	data = append(data, '\n')
	dir := filepath.Dir(s.accountsPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	return fsatomic.WriteFile(s.accountsPath, data, 0o600)
}

func normalizeAndValidateAccountEntry(entry AccountEntry) (AccountEntry, error) {
	entry.OrgSlug = strings.ToLower(strings.TrimSpace(entry.OrgSlug))
	if msg := validate.ValidateOrgSlug(entry.OrgSlug); msg != "" {
		return AccountEntry{}, errors.New(msg)
	}
	entry.OrgID = strings.TrimSpace(entry.OrgID)
	entry.OrgName = strings.TrimSpace(entry.OrgName)
	entry.ViewerID = strings.TrimSpace(entry.ViewerID)
	entry.ViewerName = strings.TrimSpace(entry.ViewerName)
	entry.ViewerEmail = strings.TrimSpace(entry.ViewerEmail)

	kind, err := ParseAccountAuthKind(string(entry.AuthKind))
	if err != nil {
		return AccountEntry{}, err
	}
	entry.AuthKind = kind

	//exhaustive:enforce
	switch kind {
	case AccountAuthKindAPIKey:
		entry.APIKey = strings.TrimSpace(entry.APIKey)
		if err := ValidateKey(entry.APIKey); err != nil {
			return AccountEntry{}, err
		}
		entry.OAuth = nil
	case AccountAuthKindOAuth:
		if entry.OAuth == nil {
			return AccountEntry{}, errors.New("linear OAuth credentials are required")
		}
		creds := *entry.OAuth
		creds.AccessToken = strings.TrimSpace(creds.AccessToken)
		creds.RefreshToken = strings.TrimSpace(creds.RefreshToken)
		creds.ClientID = strings.TrimSpace(creds.ClientID)
		if err := validateTokenString("linear OAuth access_token", creds.AccessToken); err != nil {
			return AccountEntry{}, err
		}
		if creds.RefreshToken != "" {
			if err := validateTokenString("linear OAuth refresh_token", creds.RefreshToken); err != nil {
				return AccountEntry{}, err
			}
		}
		if creds.TokenType == "" {
			creds.TokenType = "Bearer"
		}
		if !creds.ExpiresAt.IsZero() {
			creds.ExpiresAt = creds.ExpiresAt.UTC()
		}
		entry.OAuth = &creds
		entry.APIKey = ""
	}
	return entry, nil
}

func cloneAccountEntry(e AccountEntry) AccountEntry {
	cp := e
	if e.OAuth != nil {
		o := *e.OAuth
		cp.OAuth = &o
	}
	return cp
}

func accountsContainOAuth(accounts map[string]AccountEntry, creds OAuthCredentials) bool {
	for _, entry := range accounts {
		if entry.AuthKind != AccountAuthKindOAuth || entry.OAuth == nil {
			continue
		}
		if entry.OAuth.AccessToken == creds.AccessToken {
			return true
		}
		if creds.RefreshToken != "" && entry.OAuth.RefreshToken == creds.RefreshToken {
			return true
		}
	}
	return false
}

func accountsContainAPIKey(accounts map[string]AccountEntry, key string) bool {
	for _, entry := range accounts {
		if entry.AuthKind == AccountAuthKindAPIKey && entry.APIKey == key {
			return true
		}
	}
	return false
}
