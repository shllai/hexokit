package linear

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveKey_EnvTakesPrecedenceOverFile(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "linear-key")
	if err := WriteKey(keyPath, "lin_api_file_secret_123456"); err != nil {
		t.Fatalf("WriteKey: %v", err)
	}

	// Verify 0600 permissions on key file.
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 permissions, got %04o", perm)
	}

	t.Setenv(EnvAPIKey, "lin_api_env_secret_987654")
	got, src, err := ResolveKey(keyPath)
	if err != nil {
		t.Fatalf("ResolveKey: %v", err)
	}
	if got != "lin_api_env_secret_987654" || src != AuthSourceEnv {
		t.Fatalf("got (%q, %q), want env key", got, src)
	}

	// Clear env -> falls back to file.
	t.Setenv(EnvAPIKey, "")
	got, src, err = ResolveKey(keyPath)
	if err != nil {
		t.Fatalf("ResolveKey file fallback: %v", err)
	}
	if got != "lin_api_file_secret_123456" || src != AuthSourceFile {
		t.Fatalf("got (%q, %q), want file key", got, src)
	}

	// Clear key -> none.
	if err := ClearKey(keyPath); err != nil {
		t.Fatalf("ClearKey: %v", err)
	}
	if err := ClearKey(keyPath); err != nil {
		t.Fatalf("ClearKey idempotent: %v", err)
	}
	st := CheckAuth(keyPath)
	if st.Configured || st.Source != AuthSourceNone {
		t.Fatalf("expected unconfigured status, got %+v", st)
	}
}

func TestValidateKey_RejectsBadInput(t *testing.T) {
	bad := []string{
		"",
		"   ",
		"short",
		"lin_api_has space_12345",
		"lin_api_has\nnewline_12345",
	}
	for _, k := range bad {
		if err := ValidateKey(k); err == nil {
			t.Errorf("expected ValidateKey(%q) to fail", k)
		}
	}
	if err := ValidateKey("lin_api_valid_token_0123456789"); err != nil {
		t.Errorf("unexpected error for valid key: %v", err)
	}
}

func TestParseAuthSourceAndKind(t *testing.T) {
	for _, raw := range []string{"env", "oauth", "file", "none"} {
		if got, err := ParseAuthSource(raw); err != nil || string(got) != raw {
			t.Errorf("ParseAuthSource(%q) = (%q, %v)", raw, got, err)
		}
	}
	if _, err := ParseAuthSource("bogus"); err == nil {
		t.Error("expected ParseAuthSource(bogus) error")
	}
	for _, raw := range []string{"api_key", "bearer"} {
		if got, err := ParseAuthKind(raw); err != nil || string(got) != raw {
			t.Errorf("ParseAuthKind(%q) = (%q, %v)", raw, got, err)
		}
	}
	if _, err := ParseAuthKind("bogus"); err == nil {
		t.Error("expected ParseAuthKind(bogus) error")
	}
}
