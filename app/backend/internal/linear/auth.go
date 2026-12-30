// Package linear implements HexoKit's Linear GraphQL client, credential
// resolution (Personal API Key and OAuth 2.0 PKCE Bearer tokens), rate-limit
// governance, complexity-safe project graph fetching, in-memory host caching,
// and deterministic Plan Machine frontier classification.
//
// Zero local plan database (Constitution II): every cache in this package lives
// strictly in memory and rebuilds cleanly from Linear on restart.
package linear

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hexokit/internal/apphome"
	"hexokit/internal/fsatomic"
)

const (
	// EnvAPIKey is the Personal API Key environment variable.
	EnvAPIKey = "LINEAR_API_KEY"
	// EnvOAuthClientID overrides the configured Linear OAuth 2.0 client_id.
	EnvOAuthClientID = "LINEAR_OAUTH_CLIENT_ID"
	// EnvOAuthRedirectURI overrides the configured Linear OAuth 2.0 redirect_uri.
	EnvOAuthRedirectURI = "LINEAR_OAUTH_REDIRECT_URI"
)

// AuthSource names where a resolved Linear credential came from.
type AuthSource string

const (
	AuthSourceEnv   AuthSource = "env"
	AuthSourceOAuth AuthSource = "oauth"
	AuthSourceFile  AuthSource = "file"
	AuthSourceNone  AuthSource = "none"
)

// ParseAuthSource validates a closed-set AuthSource value.
func ParseAuthSource(raw string) (AuthSource, error) {
	switch AuthSource(strings.ToLower(strings.TrimSpace(raw))) {
	case AuthSourceEnv:
		return AuthSourceEnv, nil
	case AuthSourceOAuth:
		return AuthSourceOAuth, nil
	case AuthSourceFile:
		return AuthSourceFile, nil
	case AuthSourceNone:
		return AuthSourceNone, nil
	default:
		return "", fmt.Errorf("invalid linear auth source %q (valid: env, oauth, file, none)", raw)
	}
}

// AuthKind distinguishes Personal API keys from OAuth 2.0 Bearer tokens.
type AuthKind string

const (
	AuthKindAPIKey AuthKind = "api_key"
	AuthKindBearer AuthKind = "bearer"
)

// ParseAuthKind validates a closed-set AuthKind value.
func ParseAuthKind(raw string) (AuthKind, error) {
	switch AuthKind(strings.ToLower(strings.TrimSpace(raw))) {
	case AuthKindAPIKey:
		return AuthKindAPIKey, nil
	case AuthKindBearer:
		return AuthKindBearer, nil
	default:
		return "", fmt.Errorf("invalid linear auth kind %q (valid: api_key, bearer)", raw)
	}
}

// OAuthCredentials holds persisted Linear OAuth 2.0 PKCE tokens (mode 0600).
type OAuthCredentials struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Scope        string    `json:"scope,omitempty"`
	ClientID     string    `json:"client_id"`
	ExpiresAt    time.Time `json:"expires_at,omitempty"`
}

// IsExpired reports whether the access token has reached its expiry timestamp.
func (c OAuthCredentials) IsExpired(now time.Time) bool {
	if c.ExpiresAt.IsZero() {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	return !now.Before(c.ExpiresAt)
}

// NeedsRefresh reports whether the access token is expired or within the
// proactive refresh margin before expiry.
func (c OAuthCredentials) NeedsRefresh(now time.Time) bool {
	if c.ExpiresAt.IsZero() {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	return !now.Add(oauthRefreshMargin).Before(c.ExpiresAt)
}

// Credential is a resolved Linear authentication secret with its wire format.
type Credential struct {
	Token        string
	Kind         AuthKind
	Source       AuthSource
	OAuth        *OAuthCredentials
	OrgSlug      string
	AccountsPath string
}

// HeaderValue formats the HTTP Authorization header value for this credential.
func (c Credential) HeaderValue() string {
	//exhaustive:enforce
	switch c.Kind {
	case AuthKindBearer:
		return "Bearer " + c.Token
	case AuthKindAPIKey:
		return c.Token
	}
	return c.Token
}

// AuthStatus describes the current credential state without ever exposing any
// secret value.
type AuthStatus struct {
	Configured      bool       `json:"configured"`
	Source          AuthSource `json:"source"`
	AuthKind        AuthKind   `json:"auth_kind,omitempty"`
	KeyPath         string     `json:"key_path,omitempty"`
	OAuthPath       string     `json:"oauth_path,omitempty"`
	ClientID        string     `json:"client_id,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	HasRefreshToken bool       `json:"has_refresh_token,omitempty"`
	Expired         bool       `json:"expired,omitempty"`
}

// ErrNoAPIKey indicates neither LINEAR_API_KEY, OAuth credentials, nor the
// state-home fallback key file is configured.
var ErrNoAPIKey = errors.New("linear credentials not configured (set LINEAR_API_KEY, run `xk plan auth login`, or run `xk plan auth set`)")

// DefaultKeyPath resolves the state-home fallback key path
// ($XDG_STATE_HOME/hexokit/linear-key).
func DefaultKeyPath() (string, error) {
	return apphome.LinearKeyPath()
}

// DefaultOAuthPath resolves the state-home OAuth credentials path
// ($XDG_STATE_HOME/hexokit/linear-oauth.json).
func DefaultOAuthPath() (string, error) {
	return apphome.LinearOAuthPath()
}

// ResolveKey resolves a Linear Personal API key: LINEAR_API_KEY wins when
// non-empty, otherwise falls back to reading keyPath (when non-empty).
func ResolveKey(keyPath string) (string, AuthSource, error) {
	if v := strings.TrimSpace(os.Getenv(EnvAPIKey)); v != "" {
		return v, AuthSourceEnv, nil
	}
	if keyPath == "" {
		return "", AuthSourceNone, ErrNoAPIKey
	}
	data, err := os.ReadFile(keyPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", AuthSourceNone, ErrNoAPIKey
		}
		return "", AuthSourceNone, fmt.Errorf("read linear key %s: %w", keyPath, err)
	}
	if v := strings.TrimSpace(string(data)); v != "" {
		return v, AuthSourceFile, nil
	}
	return "", AuthSourceNone, ErrNoAPIKey
}

// ResolveCredential resolves Linear credentials with precedence:
// LINEAR_API_KEY env > OAuth credentials file > fallback API key file >
// linear-accounts.json (sorted first account).
func ResolveCredential(keyPath, oauthPath string) (Credential, error) {
	if v := strings.TrimSpace(os.Getenv(EnvAPIKey)); v != "" {
		return Credential{Token: v, Kind: AuthKindAPIKey, Source: AuthSourceEnv}, nil
	}
	if oauthPath != "" {
		creds, err := ReadOAuthCredentials(oauthPath)
		if err == nil {
			cp := creds
			return Credential{
				Token:  creds.AccessToken,
				Kind:   AuthKindBearer,
				Source: AuthSourceOAuth,
				OAuth:  &cp,
			}, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return Credential{}, err
		}
	}
	if keyPath != "" {
		data, err := os.ReadFile(keyPath)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return Credential{}, fmt.Errorf("read linear key %s: %w", keyPath, err)
			}
		} else if v := strings.TrimSpace(string(data)); v != "" {
			return Credential{Token: v, Kind: AuthKindAPIKey, Source: AuthSourceFile}, nil
		}
	}
	if accountsPath := siblingAccountsPath(keyPath, oauthPath); accountsPath != "" {
		if resolved, _, err := NewAccountStore(accountsPath).ResolveAccounts(); err == nil && len(resolved) > 0 {
			acc := resolved[0]
			if acc.entry.AuthKind == AccountAuthKindOAuth && acc.entry.OAuth != nil {
				cp := *acc.entry.OAuth
				return Credential{
					Token:        cp.AccessToken,
					Kind:         AuthKindBearer,
					Source:       AuthSourceOAuth,
					OAuth:        &cp,
					OrgSlug:      acc.Metadata.OrgSlug,
					AccountsPath: accountsPath,
				}, nil
			}
			if acc.entry.AuthKind == AccountAuthKindAPIKey && acc.entry.APIKey != "" {
				return Credential{
					Token:        acc.entry.APIKey,
					Kind:         AuthKindAPIKey,
					Source:       AuthSourceFile,
					OrgSlug:      acc.Metadata.OrgSlug,
					AccountsPath: accountsPath,
				}, nil
			}
		}
	}
	return Credential{}, ErrNoAPIKey
}

func siblingAccountsPath(keyPath, oauthPath string) string {
	dir := ""
	if oauthPath != "" {
		dir = filepath.Dir(oauthPath)
	} else if keyPath != "" {
		dir = filepath.Dir(keyPath)
	}
	if dir == "" || dir == "." {
		return ""
	}
	return filepath.Join(dir, "linear-accounts.json")
}

// CheckAuth returns the Personal API Key status for keyPath without exposing
// the secret. Callers supporting OAuth should use CheckAuthAll.
func CheckAuth(keyPath string) AuthStatus {
	_, src, err := ResolveKey(keyPath)
	st := AuthStatus{
		Configured: err == nil && src != AuthSourceNone,
		Source:     src,
		KeyPath:    keyPath,
	}
	if st.Configured {
		st.AuthKind = AuthKindAPIKey
	}
	return st
}

// CheckAuthAll returns credential status across env, OAuth, and key file
// without exposing any secret.
func CheckAuthAll(keyPath, oauthPath string) AuthStatus {
	return checkAuthAllAt(keyPath, oauthPath, time.Now())
}

func checkAuthAllAt(keyPath, oauthPath string, now time.Time) AuthStatus {
	cred, err := ResolveCredential(keyPath, oauthPath)
	if err != nil {
		return AuthStatus{
			Configured: false,
			Source:     AuthSourceNone,
			KeyPath:    keyPath,
			OAuthPath:  oauthPath,
		}
	}
	st := AuthStatus{
		Configured: true,
		Source:     cred.Source,
		AuthKind:   cred.Kind,
		KeyPath:    keyPath,
		OAuthPath:  oauthPath,
	}
	if cred.OAuth != nil {
		st.ClientID = cred.OAuth.ClientID
		st.HasRefreshToken = strings.TrimSpace(cred.OAuth.RefreshToken) != ""
		if !cred.OAuth.ExpiresAt.IsZero() {
			exp := cred.OAuth.ExpiresAt.UTC()
			st.ExpiresAt = &exp
			st.Expired = cred.OAuth.IsExpired(now)
		}
	}
	return st
}

// ValidateKey checks that key is non-empty and free of whitespace or control
// characters so it can never corrupt the 0600 key file or HTTP header.
func ValidateKey(key string) error {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return errors.New("linear API key must not be empty")
	}
	if len(trimmed) < 12 {
		return errors.New("linear API key looks too short")
	}
	for _, r := range trimmed {
		if r <= 0x20 || r == 0x7f {
			return errors.New("linear API key must not contain whitespace or control characters")
		}
	}
	return nil
}

func validateTokenString(name, val string) error {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return fmt.Errorf("%s must not be empty", name)
	}
	for _, r := range trimmed {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("%s must not contain whitespace or control characters", name)
		}
	}
	return nil
}

// WriteKey validates and atomically writes the Linear API key to keyPath with
// mode 0600 (creating parent directories with mode 0700).
func WriteKey(keyPath, key string) error {
	trimmed := strings.TrimSpace(key)
	if err := ValidateKey(trimmed); err != nil {
		return err
	}
	dir := filepath.Dir(keyPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	return fsatomic.WriteFile(keyPath, []byte(trimmed+"\n"), 0o600)
}

// ClearKey removes the fallback key file; a missing file is not an error.
func ClearKey(keyPath string) error {
	if err := os.Remove(keyPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", keyPath, err)
	}
	return nil
}

// ReadOAuthCredentials loads OAuth credentials from path.
func ReadOAuthCredentials(path string) (OAuthCredentials, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return OAuthCredentials{}, err
	}
	var creds OAuthCredentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return OAuthCredentials{}, fmt.Errorf("decode linear oauth credentials %s: %w", path, err)
	}
	creds.AccessToken = strings.TrimSpace(creds.AccessToken)
	creds.RefreshToken = strings.TrimSpace(creds.RefreshToken)
	creds.ClientID = strings.TrimSpace(creds.ClientID)
	if creds.AccessToken == "" {
		return OAuthCredentials{}, fmt.Errorf("linear oauth credentials %s missing access_token", path)
	}
	return creds, nil
}

// WriteOAuthCredentials validates and atomically persists OAuth credentials to
// path with mode 0600 (parent dir 0700).
func WriteOAuthCredentials(path string, creds OAuthCredentials) error {
	creds.AccessToken = strings.TrimSpace(creds.AccessToken)
	creds.RefreshToken = strings.TrimSpace(creds.RefreshToken)
	creds.ClientID = strings.TrimSpace(creds.ClientID)
	if err := validateTokenString("linear OAuth access_token", creds.AccessToken); err != nil {
		return err
	}
	if creds.RefreshToken != "" {
		if err := validateTokenString("linear OAuth refresh_token", creds.RefreshToken); err != nil {
			return err
		}
	}
	if creds.TokenType == "" {
		creds.TokenType = "Bearer"
	}
	if !creds.ExpiresAt.IsZero() {
		creds.ExpiresAt = creds.ExpiresAt.UTC()
	}
	data, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return fmt.Errorf("encode linear oauth credentials: %w", err)
	}
	data = append(data, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	return fsatomic.WriteFile(path, data, 0o600)
}

// ClearOAuthCredentials removes the OAuth credential file (and any sibling
// refresh lock file); missing files are not errors.
func ClearOAuthCredentials(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	_ = os.Remove(path + ".lock")
	return nil
}
