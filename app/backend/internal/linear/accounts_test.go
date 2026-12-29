package linear

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseAccountEnums(t *testing.T) {
	for _, raw := range []string{"oauth", "api_key"} {
		if got, err := ParseAccountAuthKind(raw); err != nil || string(got) != raw {
			t.Errorf("ParseAccountAuthKind(%q) = (%q, %v)", raw, got, err)
		}
	}
	if _, err := ParseAccountAuthKind("bearer"); err == nil {
		t.Error("expected ParseAccountAuthKind(bearer) error")
	}

	for _, raw := range []string{"accounts", "env", "legacy_oauth", "legacy_key"} {
		if got, err := ParseAccountSource(raw); err != nil || string(got) != raw {
			t.Errorf("ParseAccountSource(%q) = (%q, %v)", raw, got, err)
		}
	}
	if _, err := ParseAccountSource("bogus"); err == nil {
		t.Error("expected ParseAccountSource(bogus) error")
	}
}

func TestAccountStore_UpsertListRemoveAndPermissions(t *testing.T) {
	t.Setenv(EnvAPIKey, "")
	xdg := t.TempDir()
	t.Setenv("XDG_STATE_HOME", xdg)

	defPath, err := DefaultAccountsPath()
	if err != nil {
		t.Fatalf("DefaultAccountsPath: %v", err)
	}
	if !strings.HasSuffix(defPath, "linear-accounts.json") {
		t.Fatalf("unexpected DefaultAccountsPath: %q", defPath)
	}

	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	store := NewAccountStore(defPath, WithAccountClock(clock))

	exp := now.Add(2 * time.Hour)
	meta1, err := store.UpsertAccount(AccountEntry{
		OrgID:       "org-1",
		OrgSlug:     "ShllAI",
		OrgName:     "shll.ai",
		ViewerID:    "u-1",
		ViewerName:  "Sahil",
		ViewerEmail: "sahil@shll.ai",
		AuthKind:    AccountAuthKindOAuth,
		OAuth: &OAuthCredentials{
			AccessToken:  "lin_oauth_shllai_access_secret",
			RefreshToken: "lin_oauth_shllai_refresh_secret",
			ClientID:     "client-1",
			ExpiresAt:    exp,
		},
	})
	if err != nil {
		t.Fatalf("UpsertAccount shllai: %v", err)
	}
	if meta1.OrgSlug != "shllai" || meta1.Source != AccountSourceAccounts || !meta1.Removable || !meta1.HasRefreshToken || meta1.Expired {
		t.Fatalf("unexpected meta1: %+v", meta1)
	}

	now = now.Add(5 * time.Minute)
	meta2, err := store.UpsertAccount(AccountEntry{
		OrgID:       "org-2",
		OrgSlug:     "acme",
		OrgName:     "Acme Corp",
		ViewerEmail: "dev@acme.com",
		AuthKind:    AccountAuthKindAPIKey,
		APIKey:      "lin_api_acme_secret_key_12345",
	})
	if err != nil {
		t.Fatalf("UpsertAccount acme: %v", err)
	}
	if meta2.OrgSlug != "acme" || meta2.AuthKind != AccountAuthKindAPIKey {
		t.Fatalf("unexpected meta2: %+v", meta2)
	}

	// Verify 0600 file permissions and zero secrets in metadata JSON.
	info, err := os.Stat(defPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("linear-accounts.json perms = %04o, want 0600", perm)
	}

	list, envOverride, err := store.ListAccounts()
	if err != nil {
		t.Fatal(err)
	}
	if envOverride || len(list) != 2 || list[0].OrgSlug != "acme" || list[1].OrgSlug != "shllai" {
		t.Fatalf("unexpected list: env=%v list=%+v", envOverride, list)
	}
	rawMeta, _ := json.Marshal(list)
	for _, sec := range []string{"lin_oauth_shllai_access_secret", "lin_oauth_shllai_refresh_secret", "lin_api_acme_secret_key_12345"} {
		if strings.Contains(string(rawMeta), sec) {
			t.Fatalf("secret %q leaked into AccountMetadata JSON: %s", sec, rawMeta)
		}
	}

	// Re-upserting shllai preserves original AddedAt and upgrades auth cleanly.
	now = now.Add(10 * time.Minute)
	reup, err := store.UpsertAccount(AccountEntry{
		OrgID:       "org-1",
		OrgSlug:     "shllai",
		OrgName:     "shll.ai",
		ViewerEmail: "sahil@shll.ai",
		AuthKind:    AccountAuthKindAPIKey,
		APIKey:      "lin_api_shllai_upgraded_98765",
	})
	if err != nil {
		t.Fatalf("re-upsert shllai: %v", err)
	}
	if reup.AddedAt == nil || !reup.AddedAt.Equal(meta1.AddedAt.UTC()) {
		t.Fatalf("expected AddedAt preserved (%v), got %v", meta1.AddedAt, reup.AddedAt)
	}
	if reup.AuthKind != AccountAuthKindAPIKey {
		t.Fatalf("expected upgraded auth kind api_key, got %q", reup.AuthKind)
	}

	// Removing acme leaves shllai intact; removing unknown fails with ErrAccountNotFound.
	if err := store.RemoveAccount("acme"); err != nil {
		t.Fatalf("RemoveAccount(acme): %v", err)
	}
	if err := store.RemoveAccount("acme"); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("expected ErrAccountNotFound, got %v", err)
	}
	list, _, err = store.ListAccounts()
	if err != nil || len(list) != 1 || list[0].OrgSlug != "shllai" {
		t.Fatalf("after remove acme: list=%+v err=%v", list, err)
	}

	// Validation errors.
	if _, err := store.UpsertAccount(AccountEntry{OrgSlug: "../bad", AuthKind: AccountAuthKindAPIKey, APIKey: "lin_api_valid_123456"}); err == nil {
		t.Error("expected org_slug validation error")
	}
	if _, err := store.UpsertAccount(AccountEntry{OrgSlug: "acme", AuthKind: AccountAuthKindAPIKey, APIKey: "short"}); err == nil {
		t.Error("expected APIKey validation error")
	}
	if _, err := store.UpsertAccount(AccountEntry{OrgSlug: "acme", AuthKind: AccountAuthKindOAuth, OAuth: &OAuthCredentials{AccessToken: "bad token"}}); err == nil {
		t.Error("expected OAuth whitespace token validation error")
	}
}

func TestAccountOAuthTokenSource_ConcurrentRefreshAndSiblingPreservation(t *testing.T) {
	t.Setenv(EnvAPIKey, "")
	dir := t.TempDir()
	accPath := filepath.Join(dir, "linear-accounts.json")

	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	var refreshCalls atomic.Int32
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := refreshCalls.Add(1)
		_ = r.ParseForm()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "rotated_shllai_access_" + string(rune('0'+n)),
			"refresh_token": "rotated_shllai_refresh_" + string(rune('0'+n)),
			"token_type":    "Bearer",
			"expires_in":    7200,
		})
	}))
	defer tokenSrv.Close()

	storeA := NewAccountStore(accPath, WithAccountTokenURL(tokenSrv.URL), WithAccountClock(func() time.Time { return now }))
	storeB := NewAccountStore(accPath, WithAccountTokenURL(tokenSrv.URL), WithAccountClock(func() time.Time { return now }))

	// Seed expiring shllai OAuth + sibling acme API key.
	if _, err := storeA.UpsertAccount(AccountEntry{
		OrgID:    "org-1",
		OrgSlug:  "shllai",
		OrgName:  "shll.ai",
		AuthKind: AccountAuthKindOAuth,
		OAuth: &OAuthCredentials{
			AccessToken:  "old_shllai_access_secret",
			RefreshToken: "old_shllai_refresh_secret",
			ClientID:     "cid-1",
			ExpiresAt:    now.Add(1 * time.Minute),
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := storeA.UpsertAccount(AccountEntry{
		OrgID:    "org-2",
		OrgSlug:  "acme",
		OrgName:  "Acme",
		AuthKind: AccountAuthKindAPIKey,
		APIKey:   "lin_api_acme_sibling_secret",
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate concurrent daemon + CLI refreshes on separate AccountStore instances.
	var wg sync.WaitGroup
	headers := make([]string, 8)
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			st := storeA
			if idx%2 == 1 {
				st = storeB
			}
			h, _, err := st.NewAccountOAuthTokenSource("shllai").AuthHeader(context.Background(), false)
			headers[idx] = h
			errs[idx] = err
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d failed: %v", i, err)
		}
		if headers[i] != "Bearer rotated_shllai_access_1" {
			t.Fatalf("goroutine %d header = %q, want Bearer rotated_shllai_access_1", i, headers[i])
		}
	}
	// Disk re-read under filelock.Exclusive ensures only ONE refresh HTTP call happened!
	if got := refreshCalls.Load(); got != 1 {
		t.Fatalf("refreshCalls = %d, want 1 (deduplicated via disk re-read under lock)", got)
	}

	// Sibling acme must remain untouched on disk.
	acme, ok, err := storeA.GetAccount("acme")
	if err != nil || !ok || acme.APIKey != "lin_api_acme_sibling_secret" {
		t.Fatalf("sibling acme clobbered: ok=%v err=%v acme=%+v", ok, err, acme)
	}

	// Test 401 forced refresh + error secret redaction via Client.
	var gqlCalls atomic.Int32
	gqlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := gqlCalls.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if n == 3 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream failed with rotated_shllai_access_2"))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"viewer": map[string]any{"id": "u1", "name": "Sahil", "email": "sahil@shll.ai", "organization": map[string]any{"id": "org-1", "urlKey": "shllai", "name": "shll.ai"}}},
		})
	}))
	defer gqlSrv.Close()

	client, err := storeA.ClientFor("shllai", WithEndpoint(gqlSrv.URL))
	if err != nil {
		t.Fatal(err)
	}
	v, err := client.Viewer(context.Background())
	if err != nil || v.Organization == nil || v.Organization.URLKey != "shllai" {
		t.Fatalf("Viewer after 401 forced refresh = (%+v, %v)", v, err)
	}
	if _, err := client.Viewer(context.Background()); err == nil || strings.Contains(err.Error(), "rotated_shllai_access_2") {
		t.Fatalf("expected secret-redacted 502 error, got %v", err)
	}
}

func TestAccountStore_LegacyCompatibilityAndEnvOverride(t *testing.T) {
	dir := t.TempDir()
	accPath := filepath.Join(dir, "linear-accounts.json")
	keyPath := filepath.Join(dir, "linear-key")
	oauthPath := filepath.Join(dir, "linear-oauth.json")

	if err := WriteKey(keyPath, "lin_api_legacy_file_123456"); err != nil {
		t.Fatal(err)
	}

	store := NewAccountStore(accPath, WithLegacyPaths(keyPath, oauthPath))

	// 1. Only legacy linear-key exists.
	t.Setenv(EnvAPIKey, "")
	accs, envOverride, err := store.ListAccounts()
	if err != nil || envOverride || len(accs) != 1 {
		t.Fatalf("legacy key list: accs=%+v env=%v err=%v", accs, envOverride, err)
	}
	if accs[0].OrgSlug != LegacyKeyAccountSlug || accs[0].Source != AccountSourceLegacyKey {
		t.Fatalf("unexpected legacy key metadata: %+v", accs[0])
	}

	// 2. LINEAR_API_KEY env surfaces as read-only env override AND keeps persisted accounts visible.
	if _, err := store.UpsertAccount(AccountEntry{
		OrgSlug:  "shllai",
		OrgName:  "shll.ai",
		AuthKind: AccountAuthKindAPIKey,
		APIKey:   "lin_api_shllai_123456",
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvAPIKey, "lin_api_env_override_999999")
	accs, envOverride, err = store.ListAccounts()
	if err != nil || !envOverride || len(accs) != 3 {
		t.Fatalf("expected env + shllai + legacy-key, got accs=%+v env=%v err=%v", accs, envOverride, err)
	}
	if accs[0].Source != AccountSourceEnv || accs[0].Removable {
		t.Fatalf("expected non-removable env override first, got %+v", accs[0])
	}
	if err := store.RemoveAccount(EnvAccountSlug); !errors.Is(err, ErrAccountReadOnly) {
		t.Fatalf("expected ErrAccountReadOnly removing env override, got %v", err)
	}

	// 3. ResolveCredential & CheckAuthAll fall back to linear-accounts.json when env and legacy files are absent.
	t.Setenv(EnvAPIKey, "")
	_ = ClearKey(keyPath)
	cred, err := ResolveCredential(keyPath, oauthPath)
	if err != nil {
		t.Fatalf("ResolveCredential accounts fallback: %v", err)
	}
	if cred.Token != "lin_api_shllai_123456" || cred.OrgSlug != "shllai" {
		t.Fatalf("unexpected fallback cred: %+v", cred)
	}
	st := CheckAuthAll(keyPath, oauthPath)
	if !st.Configured || st.AuthKind != AuthKindAPIKey {
		t.Fatalf("unexpected CheckAuthAll fallback status: %+v", st)
	}
}
