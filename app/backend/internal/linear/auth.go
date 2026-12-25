// Package linear implements HexoKit's Linear GraphQL client, credential
// resolution, complexity-safe project graph fetching, in-memory host caching,
// and deterministic Plan Machine frontier classification.
//
// Zero local plan database (Constitution II): every cache in this package lives
// strictly in memory and rebuilds cleanly from Linear on restart.
package linear

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"hexokit/internal/apphome"
	"hexokit/internal/fsatomic"
)

// EnvAPIKey is the primary credential environment variable.
const EnvAPIKey = "LINEAR_API_KEY"

// AuthSource names where a resolved Linear API key came from.
type AuthSource string

const (
	AuthSourceEnv  AuthSource = "env"
	AuthSourceFile AuthSource = "file"
	AuthSourceNone AuthSource = "none"
)

// AuthStatus describes the current credential state without ever exposing the
// secret itself.
type AuthStatus struct {
	Configured bool       `json:"configured"`
	Source     AuthSource `json:"source"`
	KeyPath    string     `json:"key_path,omitempty"`
}

// ErrNoAPIKey indicates neither LINEAR_API_KEY nor the state-home fallback
// key file is configured.
var ErrNoAPIKey = errors.New("linear API key not configured (set LINEAR_API_KEY or run `xk plan auth set`)")

// DefaultKeyPath resolves the state-home fallback key path
// ($XDG_STATE_HOME/hexokit/linear-key).
func DefaultKeyPath() (string, error) {
	return apphome.LinearKeyPath()
}

// ResolveKey resolves the Linear API key: LINEAR_API_KEY wins when non-empty,
// otherwise falls back to reading keyPath (when non-empty).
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

// CheckAuth returns the credential status without exposing the secret.
func CheckAuth(keyPath string) AuthStatus {
	_, src, err := ResolveKey(keyPath)
	return AuthStatus{
		Configured: err == nil && src != AuthSourceNone,
		Source:     src,
		KeyPath:    keyPath,
	}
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
