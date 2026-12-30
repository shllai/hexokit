package linear

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func setupTwoOrgMockStore(t *testing.T, shllaiEndpoint, acmeEndpoint string, clock func() time.Time) (*AccountStore, *MultiHostCache) {
	t.Helper()
	dir := t.TempDir()
	accPath := filepath.Join(dir, "linear-accounts.json")
	store := NewAccountStore(accPath, WithAccountClock(clock))
	if _, err := store.UpsertAccount(AccountEntry{
		OrgID:    "org-shl",
		OrgSlug:  "shllai",
		OrgName:  "shll.ai",
		AuthKind: AccountAuthKindAPIKey,
		APIKey:   "lin_api_shllai_123456",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertAccount(AccountEntry{
		OrgID:    "org-acm",
		OrgSlug:  "acme",
		OrgName:  "Acme Corp",
		AuthKind: AccountAuthKindAPIKey,
		APIKey:   "lin_api_acme_123456",
	}); err != nil {
		t.Fatal(err)
	}
	router := NewMultiHostCache(store,
		WithRouterCacheOptions(WithClock(clock)),
		WithRouterClientFactory(func(acc ResolvedAccount, gov *RateLimitGovernor) (RouterClient, error) {
			ep := shllaiEndpoint
			if acc.Metadata.OrgSlug == "acme" {
				ep = acmeEndpoint
			}
			return acc.NewClient(WithEndpoint(ep), WithRateLimitGovernor(gov), WithClientClock(clock))
		}),
	)
	return store, router
}

func TestMultiHostCache_RateLimitIsolationAndDropAccount(t *testing.T) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	var acmeRateLimit atomic.Bool
	var shllaiFetches atomic.Int32
	var acmeFetches atomic.Int32

	shllaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-RateLimit-Requests-Limit", "1500")
		w.Header().Set("X-RateLimit-Requests-Remaining", "1490")
		switch {
		case strings.Contains(req.Query, "bySlug:"):
			shllaiFetches.Add(1)
			_, _ = w.Write([]byte(`{"data":{"bySlug":{"nodes":[{
				"id":"p-shl","name":"Shll Plan","slugId":"573761b6c268","state":"started",
				"url":"https://linear.app/shllai/project/plan-573761b6c268",
				"updatedAt":"2026-12-29T13:00:00Z",
				"teams":{"nodes":[{"id":"t-shl","key":"SHL","name":"Shll"}]}
			}]}}}`))
		case strings.Contains(req.Query, "issues(filter:"):
			_, _ = w.Write([]byte(`{"data":{"issues":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}`))
		default:
			t.Fatalf("unexpected shllai query: %s", req.Query)
		}
	}))
	defer shllaiSrv.Close()

	acmeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if acmeRateLimit.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"errors":[{"message":"rate limit exceeded","extensions":{"code":"RATELIMITED"}}]}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-RateLimit-Requests-Limit", "1500")
		w.Header().Set("X-RateLimit-Requests-Remaining", "1480")
		switch {
		case strings.Contains(req.Query, "bySlug:"):
			acmeFetches.Add(1)
			_, _ = w.Write([]byte(`{"data":{"bySlug":{"nodes":[{
				"id":"p-acm","name":"Acme Plan","slugId":"a1b2c3d4e5f6","state":"started",
				"url":"https://linear.app/acme/project/plan-a1b2c3d4e5f6",
				"updatedAt":"2026-12-29T13:00:00Z",
				"teams":{"nodes":[{"id":"t-acm","key":"ACM","name":"Acme"}]}
			}]}}}`))
		case strings.Contains(req.Query, "issues(filter:"):
			_, _ = w.Write([]byte(`{"data":{"issues":{"nodes":[],"pageInfo":{"hasNextPage":false,"endCursor":""}}}}`))
		default:
			t.Fatalf("unexpected acme query: %s", req.Query)
		}
	}))
	defer acmeSrv.Close()

	_, router := setupTwoOrgMockStore(t, shllaiSrv.URL, acmeSrv.URL, func() time.Time { return now })
	ctx := context.Background()

	// Warm acme graph so lastGood exists.
	acmClient, err := router.ClientForAccount("acme")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := acmClient.GetProjectGraph(ctx, "a1b2c3d4e5f6"); err != nil {
		t.Fatalf("warm acme: %v", err)
	}

	// Trigger HTTP 429 on acme via RefreshGraph.
	acmeRateLimit.Store(true)
	acmCache, err := router.CacheFor("acme")
	if err != nil {
		t.Fatal(err)
	}
	staleGraph, err := acmCache.RefreshGraph(ctx, "a1b2c3d4e5f6")
	if err != nil || staleGraph == nil || !staleGraph.Stale {
		t.Fatalf("expected stale acme graph on 429, got graph=%+v err=%v", staleGraph, err)
	}

	// acme governor is paused; shllai governor is unpaused and serves fresh queries!
	states := router.RateLimitStates()
	if paused, _ := mustGovernor(t, router, "acme").IsPaused(now); !paused {
		t.Fatalf("expected acme governor paused, state=%+v", states["acme"])
	}
	if paused, _ := mustGovernor(t, router, "shllai").IsPaused(now); paused {
		t.Fatalf("expected shllai governor unpaused, state=%+v", states["shllai"])
	}

	shlClient, err := router.ClientForAccount("shllai")
	if err != nil {
		t.Fatal(err)
	}
	shlGraph, err := shlClient.GetProjectGraph(ctx, "573761b6c268")
	if err != nil || shlGraph.Stale || shlGraph.Project.Name != "Shll Plan" {
		t.Fatalf("shllai affected by acme rate limit: graph=%+v err=%v", shlGraph, err)
	}
	if shllaiFetches.Load() != 1 {
		t.Fatalf("expected shllai fresh fetch, got %d", shllaiFetches.Load())
	}

	// DropAccount scrubs acme partition and index entries without touching shllai.
	router.DropAccount("acme")
	if _, ok := router.RateLimitStates()["acme"]; ok {
		t.Fatal("expected acme partition dropped from RateLimitStates")
	}
	if _, ok := router.RateLimitStates()["shllai"]; !ok {
		t.Fatal("expected shllai partition preserved in RateLimitStates")
	}
}

func mustGovernor(t *testing.T, router *MultiHostCache, org string) *RateLimitGovernor {
	t.Helper()
	g, err := router.GovernorFor(org)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestMultiHostCache_ListProjectsAll_FanOutAndGracefulDegradation(t *testing.T) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	var acmeFail atomic.Bool

	shllaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"projects":{"nodes":[{
			"id":"p-shl","name":"Shll Plan","slugId":"573761b6c268","state":"started",
			"url":"https://linear.app/shllai/project/plan-573761b6c268","updatedAt":"2026-12-29T10:00:00Z"
		}]}}}`))
	}))
	defer shllaiSrv.Close()

	acmeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if acmeFail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream down"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"projects":{"nodes":[{
			"id":"p-acm","name":"Acme Plan","slugId":"a1b2c3d4e5f6","state":"started",
			"url":"https://linear.app/acme/project/plan-a1b2c3d4e5f6","updatedAt":"2026-12-29T12:00:00Z"
		}]}}}`))
	}))
	defer acmeSrv.Close()

	_, router := setupTwoOrgMockStore(t, shllaiSrv.URL, acmeSrv.URL, func() time.Time { return now })

	// Healthy fan-out merges and tags OrgSlug/OrgName, sorted newest first.
	res, err := router.ListProjectsAll(context.Background())
	if err != nil {
		t.Fatalf("ListProjectsAll: %v", err)
	}
	if len(res.Projects) != 2 || len(res.Errors) != 0 {
		t.Fatalf("unexpected ListProjectsAll: %+v", res)
	}
	if res.Projects[0].SlugID != "a1b2c3d4e5f6" || res.Projects[0].OrgSlug != "acme" || res.Projects[0].OrgName != "Acme Corp" {
		t.Fatalf("first project = %+v", res.Projects[0])
	}
	if res.Projects[1].SlugID != "573761b6c268" || res.Projects[1].OrgSlug != "shllai" || res.Projects[1].OrgName != "shll.ai" {
		t.Fatalf("second project = %+v", res.Projects[1])
	}

	// Invalidate acme projects and make acme fail: healthy shllai projects still return.
	acmeFail.Store(true)
	router.InvalidateAccount("acme")
	res2, err := router.ListProjectsAll(context.Background())
	if err != nil {
		t.Fatalf("expected graceful degradation, got err: %v", err)
	}
	if len(res2.Projects) != 1 || res2.Projects[0].OrgSlug != "shllai" || res2.Errors["acme"] == nil {
		t.Fatalf("expected 1 shllai project + acme error, got %+v", res2)
	}
}

func TestMultiHostCache_RoutingLadderAndTeamKeyCollision(t *testing.T) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	var shllaiListProjs atomic.Int32
	var acmeListProjs atomic.Int32
	var shllaiListTeams atomic.Int32
	var acmeListTeams atomic.Int32

	shllaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.Query, "projects(first:"):
			shllaiListProjs.Add(1)
			_, _ = w.Write([]byte(`{"data":{"projects":{"nodes":[{
				"id":"p-shl","name":"Shll Plan","slugId":"573761b6c268","state":"started",
				"url":"https://linear.app/shllai/project/plan-573761b6c268","updatedAt":"2026-12-29T10:00:00Z"
			}]}}}`))
		case strings.Contains(req.Query, "teams(first:"):
			shllaiListTeams.Add(1)
			_, _ = w.Write([]byte(`{"data":{"teams":{"nodes":[
				{"id":"t-shl","key":"SHL","name":"Shll"},
				{"id":"t-eng-s","key":"ENG","name":"Engineering"}
			]}}}`))
		case strings.Contains(req.Query, "bySlug:"):
			_, _ = w.Write([]byte(`{"data":{"bySlug":{"nodes":[]}}}`))
		case strings.Contains(req.Query, "project(id:"):
			_, _ = w.Write([]byte(`{"data":{"project":null}}`))
		default:
			t.Fatalf("unexpected shllai query: %s", req.Query)
		}
	}))
	defer shllaiSrv.Close()

	acmeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.Query, "projects(first:"):
			acmeListProjs.Add(1)
			_, _ = w.Write([]byte(`{"data":{"projects":{"nodes":[{
				"id":"p-acm","name":"Acme Plan","slugId":"a1b2c3d4e5f6","state":"started",
				"url":"https://linear.app/acme/project/plan-a1b2c3d4e5f6","updatedAt":"2026-12-29T12:00:00Z"
			}]}}}`))
		case strings.Contains(req.Query, "teams(first:"):
			acmeListTeams.Add(1)
			_, _ = w.Write([]byte(`{"data":{"teams":{"nodes":[
				{"id":"t-acm","key":"ACM","name":"Acme"},
				{"id":"t-eng-a","key":"ENG","name":"Engineering"}
			]}}}`))
		case strings.Contains(req.Query, "bySlug:"):
			_, _ = w.Write([]byte(`{"data":{"bySlug":{"nodes":[]}}}`))
		case strings.Contains(req.Query, "project(id:"):
			_, _ = w.Write([]byte(`{"data":{"project":null}}`))
		default:
			t.Fatalf("unexpected acme query: %s", req.Query)
		}
	}))
	defer acmeSrv.Close()

	_, router := setupTwoOrgMockStore(t, shllaiSrv.URL, acmeSrv.URL, func() time.Time { return now })
	ctx := context.Background()

	// 1. URL & qualified refs route directly with zero ListProjects probes.
	org, ref, err := router.ResolveProjectAccount(ctx, "", "https://linear.app/acme/project/roadmap-a1b2c3d4e5f6")
	if err != nil || org != "acme" || ref.SlugID != "a1b2c3d4e5f6" {
		t.Fatalf("URL route = (%q, %+v, %v)", org, ref, err)
	}
	org, ref, err = router.ResolveProjectAccount(ctx, "", "shllai:573761b6c268")
	if err != nil || org != "shllai" || ref.SlugID != "573761b6c268" {
		t.Fatalf("qualified route = (%q, %+v, %v)", org, ref, err)
	}
	if shllaiListProjs.Load() != 0 || acmeListProjs.Load() != 0 {
		t.Fatalf("expected 0 probes for URL/qualified refs, got shllai=%d acme=%d", shllaiListProjs.Load(), acmeListProjs.Load())
	}

	// 2. Cold-start bare slug runs one parallel probe and caches slugToOrg.
	org, _, err = router.ResolveProjectAccount(ctx, "", "a1b2c3d4e5f6")
	if err != nil || org != "acme" {
		t.Fatalf("cold bare slug route = (%q, %v)", org, err)
	}
	if shllaiListProjs.Load() != 1 || acmeListProjs.Load() != 1 {
		t.Fatalf("expected 1 probe per org, got shllai=%d acme=%d", shllaiListProjs.Load(), acmeListProjs.Load())
	}
	// Second bare lookup hits index with zero probes.
	org, _, err = router.ResolveProjectAccount(ctx, "", "573761b6c268")
	if err != nil || org != "shllai" {
		t.Fatalf("indexed bare slug route = (%q, %v)", org, err)
	}
	if shllaiListProjs.Load() != 1 || acmeListProjs.Load() != 1 {
		t.Fatalf("expected index hit without extra probes, got shllai=%d acme=%d", shllaiListProjs.Load(), acmeListProjs.Load())
	}

	// 3. Cold-start issue key probes ListTeams once across orgs.
	issOrg, err := router.ResolveIssueAccount(ctx, "", "ACM-42")
	if err != nil || issOrg != "acme" {
		t.Fatalf("ACM-42 route = (%q, %v)", issOrg, err)
	}
	if shllaiListTeams.Load() != 1 || acmeListTeams.Load() != 1 {
		t.Fatalf("expected 1 ListTeams probe per org, got shllai=%d acme=%d", shllaiListTeams.Load(), acmeListTeams.Load())
	}
	// Subsequent SHL-10 hits index with zero extra ListTeams calls.
	issOrg, err = router.ResolveIssueAccount(ctx, "", "SHL-10")
	if err != nil || issOrg != "shllai" || shllaiListTeams.Load() != 1 {
		t.Fatalf("SHL-10 indexed route = (%q, %v) teams=%d", issOrg, err, shllaiListTeams.Load())
	}

	// 4. Colliding teamKey ENG-7 fails closed with ErrAmbiguousAccount listing both orgs.
	_, err = router.ResolveIssueAccount(ctx, "", "ENG-7")
	if !errors.Is(err, ErrAmbiguousAccount) {
		t.Fatalf("expected ErrAmbiguousAccount for ENG-7, got %v", err)
	}
	if !strings.Contains(err.Error(), "acme") || !strings.Contains(err.Error(), "shllai") || !strings.Contains(err.Error(), "--account") {
		t.Fatalf("unexpected ambiguous error message: %v", err)
	}

	// Explicit --account resolves collision cleanly.
	issOrg, err = router.ResolveIssueAccount(ctx, "shllai", "ENG-7")
	if err != nil || issOrg != "shllai" {
		t.Fatalf("explicit account ENG-7 = (%q, %v)", issOrg, err)
	}
	// Unknown explicit account errors cleanly.
	if _, err := router.ResolveIssueAccount(ctx, "nonexistent", "ENG-7"); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("expected ErrAccountNotFound, got %v", err)
	}
}

func TestMultiHostCache_ConcurrentAccessRaceFree(t *testing.T) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.Query, "projects(first:"):
			_, _ = w.Write([]byte(`{"data":{"projects":{"nodes":[{
				"id":"p1","name":"Plan","slugId":"573761b6c268","state":"started",
				"url":"https://linear.app/shllai/project/plan-573761b6c268","updatedAt":"2026-12-29T10:00:00Z"
			}]}}}`))
		case strings.Contains(req.Query, "teams(first:"):
			_, _ = w.Write([]byte(`{"data":{"teams":{"nodes":[{"id":"t1","key":"SHL","name":"Shll"}]}}}`))
		default:
			_, _ = w.Write([]byte(`{"data":{}}`))
		}
	}))
	defer srv.Close()

	_, router := setupTwoOrgMockStore(t, srv.URL, srv.URL, func() time.Time { return now })
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ctx := context.Background()
			_, _ = router.ListProjectsAll(ctx)
			_, _, _ = router.ResolveProjectAccount(ctx, "", "573761b6c268")
			_, _ = router.ResolveIssueAccount(ctx, "", "SHL-1")
			_ = router.RateLimitStates()
			if idx%5 == 0 {
				router.InvalidateAccount("acme")
			}
		}(i)
	}
	wg.Wait()
}

func TestMultiHostCache_ResolveIssueAccount_PartialTeamIndexProbesUnprobedAccounts(t *testing.T) {
	now := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	var shllaiTeamsCalls, acmeTeamsCalls atomic.Int32

	shllaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(req.Query, "teams(first:") {
			shllaiTeamsCalls.Add(1)
			_, _ = w.Write([]byte(`{"data":{"teams":{"nodes":[{"id":"t-eng-s","key":"ENG","name":"Eng"}]}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer shllaiSrv.Close()

	acmeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(req.Query, "teams(first:") {
			acmeTeamsCalls.Add(1)
			_, _ = w.Write([]byte(`{"data":{"teams":{"nodes":[{"id":"t-eng-a","key":"ENG","name":"Eng"}]}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{}}`))
	}))
	defer acmeSrv.Close()

	_, router := setupTwoOrgMockStore(t, shllaiSrv.URL, acmeSrv.URL, func() time.Time { return now })

	// Simulate partial team indexing via IndexGraph on shllai only (acme is not yet team-probed).
	router.IndexGraph("shllai", &PlanGraph{
		Project: Project{
			ID:     "p-shl",
			SlugID: "573761b6c268",
			Teams:  []TeamRef{{ID: "t-eng-s", Key: "ENG", Name: "Eng"}},
		},
	})

	// Resolving ENG-7 must NOT short-circuit to shllai; it must probe unprobed acme and fail closed with ErrAmbiguousAccount.
	_, err := router.ResolveIssueAccount(context.Background(), "", "ENG-7")
	if !errors.Is(err, ErrAmbiguousAccount) {
		t.Fatalf("expected ErrAmbiguousAccount when acme also owns ENG, got %v", err)
	}
	if acmeTeamsCalls.Load() != 1 || shllaiTeamsCalls.Load() != 1 {
		t.Fatalf("expected 1 ListTeams probe per unprobed org, got shllai=%d acme=%d", shllaiTeamsCalls.Load(), acmeTeamsCalls.Load())
	}

	// Subsequent call hits the completed index with zero extra ListTeams calls.
	_, err = router.ResolveIssueAccount(context.Background(), "", "ENG-8")
	if !errors.Is(err, ErrAmbiguousAccount) || acmeTeamsCalls.Load() != 1 || shllaiTeamsCalls.Load() != 1 {
		t.Fatalf("second ENG-8 resolve = %v (shllai=%d acme=%d)", err, shllaiTeamsCalls.Load(), acmeTeamsCalls.Load())
	}
}

func TestMultiHostCache_RebuildsPartitionOnExternalCredentialUpdate(t *testing.T) {
	var lastAuth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"viewer":{"id":"u1","name":"Dev","email":"dev@shll.ai","organization":{"id":"o1","urlKey":"shllai","name":"shll.ai"}}}}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	store := NewAccountStore(filepath.Join(dir, "linear-accounts.json"))
	if _, err := store.UpsertAccount(AccountEntry{
		OrgSlug: "shllai", OrgName: "shll.ai", AuthKind: AccountAuthKindAPIKey, APIKey: "lin_api_key_v1_123456",
	}); err != nil {
		t.Fatal(err)
	}
	router := NewMultiHostCache(store, WithRouterClientOptions(WithEndpoint(srv.URL)))

	c1, err := router.ClientForAccount("shllai")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c1.Viewer(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := lastAuth.Load().(string); got != "lin_api_key_v1_123456" {
		t.Fatalf("first auth = %q, want v1 key", got)
	}

	// Simulate an external CLI update rotating shllai's key in linear-accounts.json without calling InvalidateAccount.
	if _, err := store.UpsertAccount(AccountEntry{
		OrgSlug: "shllai", OrgName: "shll.ai", AuthKind: AccountAuthKindAPIKey, APIKey: "lin_api_key_v2_987654",
	}); err != nil {
		t.Fatal(err)
	}
	c2, err := router.ClientForAccount("shllai")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c2.Viewer(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, _ := lastAuth.Load().(string); got != "lin_api_key_v2_987654" {
		t.Fatalf("second auth = %q, want rotated v2 key", got)
	}
}

func TestMultiHostCache_ListProjectsByLabelAll_FanOutAndDegradation(t *testing.T) {
	now := time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC)
	var acmeFail atomic.Bool
	var shllaiCalls, acmeCalls atomic.Int32

	shllaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(req.Query, "eqIgnoreCase: $label") {
			shllaiCalls.Add(1)
			_, _ = w.Write([]byte(`{"data":{"projects":{"nodes":[{
				"id":"p-shl","name":"Shll Labeled","slugId":"573761b6c268","state":"started",
				"url":"https://linear.app/shllai/project/plan-573761b6c268","updatedAt":"2026-12-30T10:00:00Z",
				"labels":{"nodes":[{"name":"plan"}]}
			}]}}}`))
			return
		}
		t.Fatalf("unexpected shllai query: %s", req.Query)
	}))
	defer shllaiSrv.Close()

	acmeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req gqlRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		if acmeFail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream down"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(req.Query, "eqIgnoreCase: $label") {
			acmeCalls.Add(1)
			_, _ = w.Write([]byte(`{"data":{"projects":{"nodes":[{
				"id":"p-acm","name":"Acme Labeled","slugId":"a1b2c3d4e5f6","state":"started",
				"url":"https://linear.app/acme/project/plan-a1b2c3d4e5f6","updatedAt":"2026-12-30T12:00:00Z",
				"labels":{"nodes":[{"name":"Plan"}]}
			}]}}}`))
			return
		}
		t.Fatalf("unexpected acme query: %s", req.Query)
	}))
	defer acmeSrv.Close()

	_, router := setupTwoOrgMockStore(t, shllaiSrv.URL, acmeSrv.URL, func() time.Time { return now })
	ctx := context.Background()

	res, err := router.ListProjectsByLabelAll(ctx, PlanProjectLabel)
	if err != nil {
		t.Fatalf("ListProjectsByLabelAll: %v", err)
	}
	if len(res.Projects) != 2 || len(res.Errors) != 0 {
		t.Fatalf("unexpected ListProjectsByLabelAll: %+v", res)
	}
	if res.Projects[0].SlugID != "a1b2c3d4e5f6" || res.Projects[0].OrgSlug != "acme" || res.Projects[0].OrgName != "Acme Corp" {
		t.Fatalf("first project = %+v", res.Projects[0])
	}
	if res.Projects[1].SlugID != "573761b6c268" || res.Projects[1].OrgSlug != "shllai" || res.Projects[1].OrgName != "shll.ai" {
		t.Fatalf("second project = %+v", res.Projects[1])
	}

	// Second call within 30s hits HostCache with 0 extra HTTP requests.
	resCached, err := router.ListProjectsByLabelAll(ctx, PlanProjectLabel)
	if err != nil || len(resCached.Projects) != 2 || shllaiCalls.Load() != 1 || acmeCalls.Load() != 1 {
		t.Fatalf("expected cached ListProjectsByLabelAll: shllai=%d acme=%d err=%v", shllaiCalls.Load(), acmeCalls.Load(), err)
	}

	// InvalidateProject clears acme's labeled project cache; acme failure degrades gracefully.
	acmeFail.Store(true)
	router.InvalidateProject("acme", "a1b2c3d4e5f6")
	resDegraded, err := router.ListProjectsByLabelAll(ctx, PlanProjectLabel)
	if err != nil {
		t.Fatalf("expected graceful degradation, got err: %v", err)
	}
	if len(resDegraded.Projects) != 1 || resDegraded.Projects[0].OrgSlug != "shllai" || resDegraded.Errors["acme"] == nil {
		t.Fatalf("expected 1 shllai project + acme error, got %+v", resDegraded)
	}
}

func TestMultiHostCache_ResolveViewer_StoredAndLegacyFallback(t *testing.T) {
	var shllaiViewerCalls, legacyViewerCalls atomic.Int32

	shllaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shllaiViewerCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"viewer":{"id":"u-net","name":"Net","email":"net@shll.ai"}}}`))
	}))
	defer shllaiSrv.Close()

	legacySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		legacyViewerCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"viewer":{"id":"u-legacy","name":"Legacy User","email":"legacy@shll.ai"}}}`))
	}))
	defer legacySrv.Close()

	dir := t.TempDir()
	legacyKeyPath := filepath.Join(dir, "linear-key")
	if err := WriteKey(legacyKeyPath, "lin_api_legacy_key_123456"); err != nil {
		t.Fatal(err)
	}
	store := NewAccountStore(
		filepath.Join(dir, "linear-accounts.json"),
		WithLegacyPaths(legacyKeyPath, ""),
	)
	if _, err := store.UpsertAccount(AccountEntry{
		OrgSlug:     "shllai",
		OrgName:     "shll.ai",
		ViewerID:    "u-stored",
		ViewerName:  "Sahil",
		ViewerEmail: "sahil@shll.ai",
		AuthKind:    AccountAuthKindAPIKey,
		APIKey:      "lin_api_shllai_123456",
	}); err != nil {
		t.Fatal(err)
	}

	router := NewMultiHostCache(store, WithRouterClientFactory(func(acc ResolvedAccount, gov *RateLimitGovernor) (RouterClient, error) {
		ep := shllaiSrv.URL
		if acc.Metadata.OrgSlug == LegacyKeyAccountSlug {
			ep = legacySrv.URL
		}
		return acc.NewClient(WithEndpoint(ep), WithRateLimitGovernor(gov))
	}))

	// 1. Account with stored viewer_id uses persisted metadata with ZERO Viewer GraphQL calls.
	vStored, err := router.ResolveViewer(context.Background(), "shllai")
	if err != nil || vStored.ID != "u-stored" || vStored.Email != "sahil@shll.ai" || shllaiViewerCalls.Load() != 0 {
		t.Fatalf("stored viewer = (%+v, %v) calls=%d", vStored, err, shllaiViewerCalls.Load())
	}

	// 2. Legacy key file account lazily calls Viewer once and caches it on the partition.
	vLeg1, err := router.ResolveViewer(context.Background(), LegacyKeyAccountSlug)
	if err != nil || vLeg1.ID != "u-legacy" || vLeg1.Email != "legacy@shll.ai" || legacyViewerCalls.Load() != 1 {
		t.Fatalf("first legacy viewer = (%+v, %v) calls=%d", vLeg1, err, legacyViewerCalls.Load())
	}
	vLeg2, err := router.ResolveViewer(context.Background(), LegacyKeyAccountSlug)
	if err != nil || vLeg2.ID != "u-legacy" || legacyViewerCalls.Load() != 1 {
		t.Fatalf("second legacy viewer = (%+v, %v) calls=%d", vLeg2, err, legacyViewerCalls.Load())
	}

	// 3. ResolveViewerForProject resolves stored org and unknown account returns ErrAccountNotFound.
	vProj, err := router.ResolveViewerForProject(context.Background(), "", "shllai")
	if err != nil || vProj.ID != "u-stored" {
		t.Fatalf("ResolveViewerForProject(shllai) = (%+v, %v)", vProj, err)
	}
	if _, err := router.ResolveViewer(context.Background(), "missing"); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("expected ErrAccountNotFound, got %v", err)
	}

	// 4. Single legacy-key store resolves via ResolveViewerForProject even when orgSlug is URL-derived.
	soloDir := t.TempDir()
	soloKeyPath := filepath.Join(soloDir, "linear-key")
	if err := WriteKey(soloKeyPath, "lin_api_solo_key_123456"); err != nil {
		t.Fatal(err)
	}
	soloStore := NewAccountStore(filepath.Join(soloDir, "linear-accounts.json"), WithLegacyPaths(soloKeyPath, ""))
	soloRouter := NewMultiHostCache(soloStore, WithRouterClientOptions(WithEndpoint(legacySrv.URL)))
	vSolo, err := soloRouter.ResolveViewerForProject(context.Background(), "", "url-derived-org")
	if err != nil || vSolo.ID != "u-legacy" {
		t.Fatalf("ResolveViewerForProject single legacy fallback = (%+v, %v)", vSolo, err)
	}
}
