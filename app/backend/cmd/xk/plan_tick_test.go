package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"hexokit/internal/autopilot"
	"hexokit/internal/linear"
	"hexokit/internal/planmachine"
)

func TestPlanTickCLI_DryRunJSONAndHumanOutput(t *testing.T) {
	t.Setenv(linear.EnvAPIKey, "lin_api_test_token_123456")
	_, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	bindings["work-ws"] = "573761b6c268"

	origTick := planTickFn
	origEnv := planEnvFn
	t.Cleanup(func() {
		planTickFn = origTick
		planEnvFn = origEnv
	})

	var gotSlug string
	var gotOpts planmachine.TickOptions
	planEnvFn = func(_ context.Context, server string, _ bool) (planmachine.Env, error) {
		return planmachine.Env{Workspace: server}, nil
	}
	planTickFn = func(_ context.Context, env planmachine.Env, slug string, opts planmachine.TickOptions) (planmachine.TickResult, error) {
		gotSlug = slug
		gotOpts = opts
		return planmachine.TickResult{
			ProjectSlug:   slug,
			ProjectName:   "Plan to Plan",
			Workspace:     env.Workspace,
			DryRun:        opts.DryRun,
			Changed:       true,
			HITLQuiescent: true,
			Actions: []planmachine.Action{
				{Kind: planmachine.ActionPromoteHITL, IssueKey: "SHL-5", Detail: "unblocked decision (unlocks 2)", Applied: !opts.DryRun},
			},
			WaitingCapacity: []string{"SHL-9 (review_cap 3 reached)"},
			Frontier: linear.FrontierSummary{
				HumanFrontier: []linear.ClassifiedIssue{{Issue: linear.Issue{Identifier: "SHL-5"}}},
			},
		}, nil
	}

	// JSON dry-run resolving slug from bound workspace.
	out, err := runPlanCLI(t, "", "tick", "--dry-run", "--max-workers", "2", "--json")
	if err != nil {
		t.Fatalf("plan tick --dry-run --json failed: %v (%s)", err, out)
	}
	if gotSlug != "573761b6c268" || !gotOpts.DryRun || gotOpts.MaxWorkers != 2 {
		t.Fatalf("unexpected tick args: slug=%q opts=%+v", gotSlug, gotOpts)
	}
	var env struct {
		OK     bool                   `json:"ok"`
		Result planmachine.TickResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("unmarshal tick json: %v\n%s", err, out)
	}
	if !env.OK || !env.Result.DryRun || !env.Result.HITLQuiescent || len(env.Result.Actions) != 1 {
		t.Fatalf("unexpected tick result envelope: %+v", env)
	}

	// Human output check.
	human, err := runPlanCLI(t, "", "tick", "573761b6c268")
	if err != nil {
		t.Fatalf("plan tick human failed: %v (%s)", err, human)
	}
	if !strings.Contains(human, "promote_hitl") || !strings.Contains(human, "HITL QUIESCENT") || !strings.Contains(human, "review_cap 3 reached") {
		t.Fatalf("unexpected human output:\n%s", human)
	}
}

func TestRunBoundWorkspacePlanTick_SkipsUnboundWorkspace(t *testing.T) {
	_, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, _ *http.Request) {})
	origTick := planTickFn
	origEnv := planEnvFn
	t.Cleanup(func() {
		planTickFn = origTick
		planEnvFn = origEnv
	})

	tickCalls := 0
	planEnvFn = func(_ context.Context, server string, _ bool) (planmachine.Env, error) {
		return planmachine.Env{Workspace: server}, nil
	}
	planTickFn = func(_ context.Context, _ planmachine.Env, slug string, _ planmachine.TickOptions) (planmachine.TickResult, error) {
		tickCalls++
		return planmachine.TickResult{ProjectSlug: slug, Changed: true}, nil
	}

	// Unbound workspace -> zero Linear/tick calls.
	changed, err := runBoundWorkspacePlanTick(context.Background(), "unbound-ws", "clock")
	if err != nil || changed || tickCalls != 0 {
		t.Fatalf("unbound workspace should no-op: changed=%v err=%v calls=%d", changed, err, tickCalls)
	}

	// Bound workspace -> invokes planTickFn once.
	bindings["bound-ws"] = "573761b6c268"
	changed, err = runBoundWorkspacePlanTick(context.Background(), "bound-ws", "wake")
	if err != nil || !changed || tickCalls != 1 {
		t.Fatalf("bound workspace should run tick: changed=%v err=%v calls=%d", changed, err, tickCalls)
	}
}

func TestResolvePlanQueueGroup_FallsBackToRepoBasename(t *testing.T) {
	got := resolvePlanQueueGroup(context.Background(), "nonexistent-test-server-xyz", []autopilot.Entry{
		{ID: "plan:nonexistent-test-server-xyz:SHL-8", Repo: "/Users/sahil/code/shllai/hexokit"},
	})
	if got != "hexokit" {
		t.Fatalf("expected group \"hexokit\", got %q", got)
	}
	if empty := resolvePlanQueueGroup(context.Background(), "nonexistent-test-server-xyz", nil); empty != "" {
		t.Fatalf("expected empty group for nil entries, got %q", empty)
	}
}

func TestRunBoundWorkspacePlanTick_ReportsOnlyChanges(t *testing.T) {
	origGet, origEnv, origTick, origChanged := planGetBindingFn, planEnvFn, planTickFn, planTickChangedFn
	t.Cleanup(func() {
		planGetBindingFn, planEnvFn, planTickFn, planTickChangedFn = origGet, origEnv, origTick, origChanged
	})
	planGetBindingFn = func(context.Context, string) (string, error) { return "573761b6c268", nil }
	planEnvFn = func(context.Context, string, bool) (planmachine.Env, error) { return planmachine.Env{}, nil }
	var told []string
	planTickChangedFn = func(slug string) { told = append(told, slug) }

	for _, changed := range []bool{false, true} {
		planTickFn = func(context.Context, planmachine.Env, string, planmachine.TickOptions) (planmachine.TickResult, error) {
			return planmachine.TickResult{Changed: changed}, nil
		}
		if _, err := runBoundWorkspacePlanTick(context.Background(), "work", ""); err != nil {
			t.Fatal(err)
		}
	}
	if len(told) != 1 || told[0] != "573761b6c268" {
		t.Fatalf("plan changes reported = %v, want one", told)
	}
}

func TestRunBoundWorkspacePlanTick_LogsWarnings(t *testing.T) {
	origGet, origEnv, origTick, origLog := planGetBindingFn, planEnvFn, planTickFn, slog.Default()
	t.Cleanup(func() {
		planGetBindingFn, planEnvFn, planTickFn = origGet, origEnv, origTick
		slog.SetDefault(origLog)
	})
	planGetBindingFn = func(context.Context, string) (string, error) { return "573761b6c268", nil }
	planEnvFn = func(context.Context, string, bool) (planmachine.Env, error) { return planmachine.Env{}, nil }
	planTickFn = func(context.Context, planmachine.Env, string, planmachine.TickOptions) (planmachine.TickResult, error) {
		return planmachine.TickResult{Warnings: []string{"SHL-1 retry: queue busy", "SHL-2 enqueue: disk full"}}, nil
	}
	var logged bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))

	if _, err := runBoundWorkspacePlanTick(context.Background(), "work", ""); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"level=WARN", "server=work", "SHL-1 retry: queue busy", "SHL-2 enqueue: disk full"} {
		if !strings.Contains(logged.String(), want) {
			t.Fatalf("log = %q, want %q", logged.String(), want)
		}
	}
}

func TestRunBoundWorkspacePlanTick_SerializesPerWorkspace(t *testing.T) {
	origGet, origEnv, origTick := planGetBindingFn, planEnvFn, planTickFn
	t.Cleanup(func() { planGetBindingFn, planEnvFn, planTickFn = origGet, origEnv, origTick })
	planGetBindingFn = func(context.Context, string) (string, error) { return "573761b6c268", nil }
	planEnvFn = func(_ context.Context, server string, _ bool) (planmachine.Env, error) {
		return planmachine.Env{Workspace: server}, nil
	}
	started := make(chan string, 4)
	release := map[string]chan struct{}{"one": make(chan struct{}, 4), "two": make(chan struct{}, 4)}
	planTickFn = func(_ context.Context, env planmachine.Env, _ string, _ planmachine.TickOptions) (planmachine.TickResult, error) {
		started <- env.Workspace
		<-release[env.Workspace]
		return planmachine.TickResult{}, nil
	}

	var wg sync.WaitGroup
	run := func(server string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := runBoundWorkspacePlanTick(context.Background(), server, ""); err != nil {
				t.Error(err)
			}
		}()
	}
	next := func() string {
		select {
		case server := <-started:
			return server
		case <-time.After(time.Second):
			return ""
		}
	}

	run("one")
	if got := next(); got != "one" {
		t.Fatalf("started %q", got)
	}
	run("one")
	select {
	case <-started:
		t.Fatal("two ticks of one workspace overlapped")
	case <-time.After(50 * time.Millisecond):
	}
	// Another workspace is not held up.
	run("two")
	if got := next(); got != "two" {
		t.Fatalf("started %q, want two", got)
	}

	// A waiter gives up with its context.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := runBoundWorkspacePlanTick(ctx, "one", ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}

	release["one"] <- struct{}{}
	if got := next(); got != "one" {
		t.Fatalf("the waiting tick did not run: %q", got)
	}
	release["one"] <- struct{}{}
	release["two"] <- struct{}{}
	wg.Wait()
}

func TestDefaultPlanMachineEnvWiresRetryableHooks(t *testing.T) {
	t.Setenv(linear.EnvAPIKey, "lin_api_test_token_123456")
	origSock := operatorSocketPathFn
	t.Cleanup(func() { operatorSocketPathFn = origSock })
	operatorSocketPathFn = func(context.Context, string) string { return "/tmp/tmux-test/work" }

	env, err := defaultPlanMachineEnv(context.Background(), "work", false)
	if err != nil {
		t.Fatal(err)
	}
	if env.CheckDead == nil || env.DropDead == nil || env.CheckRetryable == nil || env.DropRetryable == nil {
		t.Fatalf("missing dead/retryable hooks in defaultPlanMachineEnv: %+v", env)
	}
	if env.SelfHost == "" || env.IsSelfHost == nil {
		t.Fatalf("missing host identity hooks in defaultPlanMachineEnv: SelfHost=%q IsSelfHostNil=%v", env.SelfHost, env.IsSelfHost == nil)
	}
}

func TestPlanTickCLI_SkippedForeignOwner(t *testing.T) {
	t.Setenv(linear.EnvAPIKey, "lin_api_test_token_123456")
	_, bindings := setupPlanTestSeams(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	bindings["work-ws"] = "573761b6c268"

	origTick := planTickFn
	origEnv := planEnvFn
	origLog := slog.Default()
	t.Cleanup(func() {
		planTickFn = origTick
		planEnvFn = origEnv
		slog.SetDefault(origLog)
	})

	planEnvFn = func(_ context.Context, server string, _ bool) (planmachine.Env, error) {
		return planmachine.Env{Workspace: server, SelfHost: "mac-mini"}, nil
	}
	planTickFn = func(_ context.Context, env planmachine.Env, slug string, opts planmachine.TickOptions) (planmachine.TickResult, error) {
		return planmachine.TickResult{
			ProjectSlug: slug,
			ProjectName: "Plan to Plan",
			Workspace:   env.Workspace,
			OwnerHost:   "aws-01",
			Skipped:     true,
			SkipReason:  `owned by host "aws-01" (this host: "mac-mini"); run ` + "`xk plan bind 573761b6c268 --takeover`" + ` to transfer ownership`,
			DryRun:      opts.DryRun,
			Actions:     []planmachine.Action{},
		}, nil
	}

	human, err := runPlanCLI(t, "", "tick", "573761b6c268")
	if err != nil {
		t.Fatalf("expected exit 0 on skipped foreign-owned tick, got err: %v", err)
	}
	if !strings.Contains(human, "skipped:") || !strings.Contains(human, "aws-01") || !strings.Contains(human, "--takeover") {
		t.Fatalf("unexpected skipped human output:\n%s", human)
	}

	jsonOut, err := runPlanCLI(t, "", "tick", "573761b6c268", "--json")
	if err != nil {
		t.Fatalf("expected exit 0 on skipped json tick, got err: %v", err)
	}
	var env struct {
		OK     bool                   `json:"ok"`
		Result planmachine.TickResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(jsonOut), &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !env.OK || !env.Result.Skipped || env.Result.OwnerHost != "aws-01" {
		t.Fatalf("unexpected skipped json envelope: %+v", env)
	}

	var logged bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	changed, err := runBoundWorkspacePlanTick(context.Background(), "work-ws", "clock")
	if err != nil || changed {
		t.Fatalf("daemon tick on foreign owner: changed=%v err=%v", changed, err)
	}
	if !strings.Contains(logged.String(), "owned by another host") || !strings.Contains(logged.String(), "owner_host=aws-01") {
		t.Fatalf("expected INFO skip log, got:\n%s", logged.String())
	}
}

func TestDaemonPlanTickSharesHostCacheAndBatchedProbes(t *testing.T) {
	t0 := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	now := t0

	var (
		mu          sync.Mutex
		graphCalls  int
		schemaCalls int
		probeCalls  int
	)
	gql := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		defer mu.Unlock()

		switch {
		case strings.Contains(body.Query, "comments(filter:"):
			probeCalls++
			if strings.Contains(body.Query, "p0_project:") {
				data := map[string]any{}
				for i := 0; ; i++ {
					if _, ok := body.Variables[fmt.Sprintf("id%d", i)]; !ok {
						break
					}
					data[fmt.Sprintf("p%d_project", i)] = map[string]any{"updatedAt": t0}
					data[fmt.Sprintf("p%d_issues", i)] = map[string]any{"nodes": []any{}}
					data[fmt.Sprintf("p%d_comments", i)] = map[string]any{"nodes": []any{}}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"project":  map[string]any{"updatedAt": t0},
					"issues":   map[string]any{"nodes": []any{}},
					"comments": map[string]any{"nodes": []any{}},
				},
			})
		case strings.Contains(body.Query, "bySlug: projects"):
			graphCalls++
			ref, _ := body.Variables["ref"].(string)
			state := "started"
			if ref == "plan-done" {
				state = "completed"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"bySlug": map[string]any{"nodes": []any{map[string]any{
						"id": "id-" + ref, "name": ref, "slugId": ref, "state": state,
						"url": "https://linear.app/x/" + ref, "content": "", "updatedAt": t0,
						"teams": map[string]any{"nodes": []any{map[string]any{"id": "team-1", "key": "SHL", "name": "Shell"}}},
					}}},
				},
			})
		case strings.Contains(body.Query, "issues(filter:"):
			pid, _ := body.Variables["pid"].(string)
			var nodes []any
			switch pid {
			case "id-plan-active":
				nodes = []any{map[string]any{
					"id": "i1", "identifier": "SHL-1", "title": "Active build", "url": "https://linear.app/i/1", "updatedAt": t0,
					"team":             map[string]any{"id": "team-1", "key": "SHL"},
					"state":            map[string]any{"id": "st-ip", "name": "In Progress", "type": "started"},
					"children":         map[string]any{"nodes": []any{}},
					"labels":           map[string]any{"nodes": []any{map[string]any{"name": "build", "parent": map[string]any{"name": "kind"}}}},
					"relations":        map[string]any{"nodes": []any{}},
					"inverseRelations": map[string]any{"nodes": []any{}},
					"comments":         map[string]any{"nodes": []any{}},
				}}
			case "id-plan-hitl":
				nodes = []any{map[string]any{
					"id": "i2", "identifier": "SHL-2", "title": "Decision", "url": "https://linear.app/i/2", "updatedAt": t0,
					"team":             map[string]any{"id": "team-1", "key": "SHL"},
					"state":            map[string]any{"id": "st-ni", "name": "Needs Input", "type": "unstarted"},
					"children":         map[string]any{"nodes": []any{}},
					"labels":           map[string]any{"nodes": []any{map[string]any{"name": "decision", "parent": map[string]any{"name": "kind"}}}},
					"relations":        map[string]any{"nodes": []any{}},
					"inverseRelations": map[string]any{"nodes": []any{}},
					"comments":         map[string]any{"nodes": []any{}},
				}}
			case "id-plan-done":
				nodes = []any{map[string]any{
					"id": "i3", "identifier": "SHL-3", "title": "Finished", "url": "https://linear.app/i/3", "updatedAt": t0,
					"team":             map[string]any{"id": "team-1", "key": "SHL"},
					"state":            map[string]any{"id": "st-done", "name": "Done", "type": "completed"},
					"children":         map[string]any{"nodes": []any{}},
					"labels":           map[string]any{"nodes": []any{map[string]any{"name": "build", "parent": map[string]any{"name": "kind"}}}},
					"relations":        map[string]any{"nodes": []any{}},
					"inverseRelations": map[string]any{"nodes": []any{}},
					"comments":         map[string]any{"nodes": []any{}},
				}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"issues": map[string]any{
						"nodes":    nodes,
						"pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""},
					},
				},
			})
		case strings.Contains(body.Query, "team(id: $id)"):
			schemaCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"team": map[string]any{
						"id": "team-1", "key": "SHL",
						"states": map[string]any{"nodes": []any{
							map[string]any{"id": "st-ip", "name": "In Progress", "type": "started"},
							map[string]any{"id": "st-ni", "name": "Needs Input", "type": "unstarted"},
							map[string]any{"id": "st-done", "name": "Done", "type": "completed"},
						}},
						"labels": map[string]any{"nodes": []any{}},
					},
				},
			})
		}
	}))
	defer gql.Close()

	origEndpoint := planEndpoint
	origKeyPath := planKeyPathFn
	origOAuthPath := planOAuthPathFn
	origDaemonCache := daemonPlanCacheFn
	t.Cleanup(func() {
		planEndpoint = origEndpoint
		planKeyPathFn = origKeyPath
		planOAuthPathFn = origOAuthPath
		daemonPlanCacheFn = origDaemonCache
	})

	dir := t.TempDir()
	planEndpoint = gql.URL
	planKeyPathFn = func() (string, error) { return filepath.Join(dir, "linear-key"), nil }
	planOAuthPathFn = func() (string, error) { return filepath.Join(dir, "linear-oauth.json"), nil }
	t.Setenv(linear.EnvAPIKey, "lin_api_test_cache_123456")

	// Build a shared HostCache backed by the mock Linear server.
	rawClient, err := linear.NewClient("lin_api_test_cache_123456", linear.WithEndpoint(gql.URL))
	if err != nil {
		t.Fatal(err)
	}
	sharedCache := linear.NewHostCache(rawClient, linear.WithClock(func() time.Time { return now }))
	daemonPlanCacheFn = func() *linear.HostCache { return sharedCache }

	// Warm-up batch probe loads all 3 plans once.
	refs := []string{"plan-active", "plan-hitl", "plan-done"}
	should := batchProbeBoundPlans(context.Background(), refs, nil)
	if !should["plan-active"] || !should["plan-hitl"] || !should["plan-done"] {
		t.Fatalf("cold warm-up should tick all 3: %v", should)
	}
	if graphCalls != 3 {
		t.Fatalf("warm-up graphCalls = %d, want 3", graphCalls)
	}

	// Build daemon PlanMachine env -> uses shared HostCache for Graph + 45m TeamSchema!
	env, err := defaultPlanMachineEnv(context.Background(), "ws-active", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.Linear.GetProjectGraph(context.Background(), "plan-active"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Linear.GetTeamSchema(context.Background(), "team-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Linear.GetTeamSchema(context.Background(), "team-1"); err != nil {
		t.Fatal(err)
	}
	if graphCalls != 3 || schemaCalls != 1 {
		t.Fatalf("cached daemon reads: graphCalls=%d schemaCalls=%d, want 3 and 1", graphCalls, schemaCalls)
	}

	// 30s later: 0 probes, only plan-active ticks (quiescent & completed skipped).
	now = now.Add(30 * time.Second)
	should = batchProbeBoundPlans(context.Background(), refs, nil)
	if !should["plan-active"] || should["plan-hitl"] || should["plan-done"] {
		t.Fatalf("30s adaptive gate = %v, want only plan-active", should)
	}
	if probeCalls != 0 || graphCalls != 3 {
		t.Fatalf("30s should issue 0 probes and 0 graph fetches: probe=%d graph=%d", probeCalls, graphCalls)
	}

	// 60s later: 1 probe for plan-active only; unchanged -> 0 graph refetches.
	now = now.Add(30 * time.Second)
	should = batchProbeBoundPlans(context.Background(), refs, nil)
	if !should["plan-active"] || should["plan-hitl"] || should["plan-done"] {
		t.Fatalf("60s adaptive gate = %v, want only plan-active", should)
	}
	if probeCalls != 1 || graphCalls != 3 {
		t.Fatalf("60s probe=%d graph=%d, want 1 and 3", probeCalls, graphCalls)
	}

	// Grid channel PlanMachine env also shares the daemon HostCache (zero extra graph/schema calls).
	gridEnv, err := defaultGridPlanMachineEnv(context.Background(), "ws-active", false)
	if err != nil {
		t.Fatalf("defaultGridPlanMachineEnv: %v", err)
	}
	if !gridEnv.GridMode {
		t.Fatal("defaultGridPlanMachineEnv GridMode = false, want true")
	}
	if _, err := gridEnv.Linear.GetProjectGraph(context.Background(), "plan-active"); err != nil {
		t.Fatal(err)
	}
	if _, err := gridEnv.Linear.GetTeamSchema(context.Background(), "team-1"); err != nil {
		t.Fatal(err)
	}
	if graphCalls != 3 || schemaCalls != 1 {
		t.Fatalf("grid daemon reads bypassed shared HostCache: graphCalls=%d schemaCalls=%d, want 3 and 1", graphCalls, schemaCalls)
	}
}

func TestBatchProbeBoundPlans_MultiAccountPartitions(t *testing.T) {
	now := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	t.Setenv(linear.EnvAPIKey, "")

	var acmeRateLimited atomic.Bool
	gql := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if auth == "lin_api_acme_tick_222" && acmeRateLimited.Load() {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"errors":[{"message":"rate limit","extensions":{"code":"RATELIMITED"}}]}`))
			return
		}
		var req struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(req.Query, "bySlug:"):
			ref, _ := req.Variables["ref"].(string)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"bySlug": map[string]any{"nodes": []any{
				map[string]any{"id": "id-" + ref, "name": ref, "slugId": ref, "state": "started", "url": "https://linear.app/x/project/" + ref, "updatedAt": now},
			}}}})
		case strings.Contains(req.Query, "issues(filter:"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"issues": map[string]any{"nodes": []any{
				map[string]any{"id": "i1", "identifier": "X-1", "title": "Active", "state": map[string]any{"id": "s1", "name": "Todo", "type": "unstarted"}, "labels": map[string]any{"nodes": []any{map[string]any{"name": "build", "parent": map[string]any{"name": "kind"}}}}},
			}, "pageInfo": map[string]any{"hasNextPage": false, "endCursor": ""}}}})
		case strings.Contains(req.Query, "comments(filter:"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"project":  map[string]any{"updatedAt": now},
				"issues":   map[string]any{"nodes": []any{}},
				"comments": map[string]any{"nodes": []any{}},
			}})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{}})
		}
	}))
	defer gql.Close()

	origEndpoint := planEndpoint
	origKeyPath := planKeyPathFn
	origOAuthPath := planOAuthPathFn
	origRouterFn := daemonPlanRouterFn
	origGetBinding := planGetBindingFn
	t.Cleanup(func() {
		planEndpoint = origEndpoint
		planKeyPathFn = origKeyPath
		planOAuthPathFn = origOAuthPath
		daemonPlanRouterFn = origRouterFn
		planGetBindingFn = origGetBinding
	})

	dir := t.TempDir()
	planEndpoint = gql.URL
	planKeyPathFn = func() (string, error) { return filepath.Join(dir, "linear-key"), nil }
	planOAuthPathFn = func() (string, error) { return filepath.Join(dir, "linear-oauth.json"), nil }
	planGetBindingFn = func(_ context.Context, server string) (string, error) {
		if server == "ws-shl" {
			return "shllai:plan-shl", nil
		}
		if server == "ws-acm" {
			return "acme:plan-acm", nil
		}
		return "", nil
	}

	store, err := planAccountStore()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertAccount(linear.AccountEntry{
		OrgSlug: "shllai", OrgName: "shll.ai", AuthKind: linear.AccountAuthKindAPIKey, APIKey: "lin_api_shllai_tick_111",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertAccount(linear.AccountEntry{
		OrgSlug: "acme", OrgName: "Acme", AuthKind: linear.AccountAuthKindAPIKey, APIKey: "lin_api_acme_tick_222",
	}); err != nil {
		t.Fatal(err)
	}

	router := linear.NewMultiHostCache(store,
		linear.WithRouterClientOptions(linear.WithEndpoint(gql.URL), linear.WithClientClock(func() time.Time { return now })),
		linear.WithRouterCacheOptions(linear.WithClock(func() time.Time { return now })),
	)
	daemonPlanRouterFn = func() (*linear.MultiHostCache, error) { return router, nil }

	// Warm both partitions via batchProbeBoundPlans.
	refs := []string{"shllai:plan-shl", "acme:plan-acm"}
	should := batchProbeBoundPlans(context.Background(), refs, nil)
	if !should["shllai:plan-shl"] || !should["acme:plan-acm"] {
		t.Fatalf("expected both plans warm-ticked: %+v", should)
	}

	// Rate-limit acme and force probe after advancing clock -> acme pauses, shllai stays unpaused!
	acmeRateLimited.Store(true)
	now = now.Add(2 * time.Minute)
	batchProbeBoundPlans(context.Background(), refs, map[string]bool{"acme:plan-acm": true, "shllai:plan-shl": true})

	acmGov, _ := router.GovernorFor("acme")
	shlGov, _ := router.GovernorFor("shllai")
	if paused, _ := acmGov.IsPaused(now); !paused {
		t.Fatal("expected acme governor paused after 429")
	}
	if paused, _ := shlGov.IsPaused(now); paused {
		t.Fatal("shllai governor must remain unpaused when acme hits 429")
	}

	// defaultPlanMachineEnv routes ws-shl to shllai's partition without error.
	env, err := defaultPlanMachineEnv(context.Background(), "ws-shl", true)
	if err != nil {
		t.Fatalf("defaultPlanMachineEnv(ws-shl): %v", err)
	}
	g, err := env.Linear.GetProjectGraph(context.Background(), "plan-shl")
	if err != nil || g.Stale {
		t.Fatalf("expected fresh shllai graph, got g=%+v err=%v", g, err)
	}
}
