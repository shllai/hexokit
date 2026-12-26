package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hexokit/internal/hosts"
	"hexokit/internal/mcp"
	"hexokit/internal/mcpclient"
)

func runOperatorFleetCLI(t *testing.T, ctx context.Context, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	root := newRootCmd()
	var outBuf, errBuf bytes.Buffer
	root.SetOut(&outBuf)
	root.SetErr(&errBuf)
	root.SetArgs(append([]string{"operator", "fleet"}, args...))
	if ctx == nil {
		ctx = context.Background()
	}
	err = root.ExecuteContext(ctx)
	return outBuf.String(), errBuf.String(), err
}

func setupFleetTestSeams(t *testing.T) (hostsPath string) {
	t.Helper()
	dir := t.TempDir()
	hostsPath = filepath.Join(dir, "hosts.yaml")

	origHostsPath := hostsPathFn
	origIdentity := fleetLocalIdentityFn
	origLocalInv := fleetLocalInventoryFn
	origMCPCall := fleetMCPCallFn
	origHTTP := fleetHTTPClientFn
	origNow := fleetNowFn
	origChild := startedAsMCPToolChild

	t.Cleanup(func() {
		hostsPathFn = origHostsPath
		fleetLocalIdentityFn = origIdentity
		fleetLocalInventoryFn = origLocalInv
		fleetMCPCallFn = origMCPCall
		fleetHTTPClientFn = origHTTP
		fleetNowFn = origNow
		startedAsMCPToolChild = origChild
	})

	hostsPathFn = func() (string, error) { return hostsPath, nil }
	fleetNowFn = func() time.Time { return time.Date(2026, 12, 26, 21, 0, 0, 0, time.UTC) }
	startedAsMCPToolChild = false
	return hostsPath
}

func strPtrFleet(s string) *string { return &s }

func TestParseFleetHostStatus(t *testing.T) {
	for _, raw := range []string{"ok", "timeout", "unreachable", "error"} {
		got, err := parseFleetHostStatus(raw)
		if err != nil || string(got) != raw {
			t.Fatalf("parseFleetHostStatus(%q) = (%q, %v)", raw, got, err)
		}
	}
	if _, err := parseFleetHostStatus("sleeping"); err == nil {
		t.Fatal("expected error for unknown fleetHostStatus")
	}
}

func TestOperatorFleetNotExposedInMCPTable(t *testing.T) {
	for _, row := range mcp.Table {
		if strings.Contains(row.Tool, "fleet") || strings.Contains(row.Path, "fleet") {
			t.Fatalf("operator fleet must not be exposed in mcp.Table: %+v", row)
		}
	}
}

func TestOperatorFleet_HealthySleepingAndTimedOutPeers(t *testing.T) {
	hostsPath := setupFleetTestSeams(t)

	// Local daemon serving /api/plans for self.
	localSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/plans" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"configured":true,"plans":[{"slug_id":"7ecdbd410aff","name":"Unified Operator","workspaces":["plan-shl"],"counts":{"needs_you":2,"running":1,"ai_ready":0,"in_review":1}}]}`))
	}))
	defer localSrv.Close()

	// Reachable peer serving /api/plans.
	peerHealthySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/plans" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"configured":true,"plans":[{"slug_id":"aaaaaaaaaaaa","name":"Remote Plan","workspaces":["work"],"counts":{"needs_you":1,"running":2,"ai_ready":1,"in_review":0}}]}`))
	}))
	defer peerHealthySrv.Close()

	// Reachable peer whose /api/plans returns 503 (fail-soft).
	peerNoPlansSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer peerNoPlansSrv.Close()

	// Save hosts.yaml including a duplicate self entry (must be deduped).
	hf := hosts.File{
		Version: hosts.StoreVersion,
		Hosts: []hosts.Host{
			{Name: "self-dup", URL: "https://hk-mac-mini.tail1234.ts.net", CanonicalURL: "https://hk-mac-mini.tail1234.ts.net"},
			{Name: "aws-01", URL: peerHealthySrv.URL, CanonicalURL: "https://hk-aws-01.tail1234.ts.net"},
			{Name: "aws-02", URL: peerNoPlansSrv.URL, CanonicalURL: "https://hk-aws-02.tail1234.ts.net"},
			{Name: "laptop-sleep", URL: "https://hk-laptop.tail1234.ts.net", CanonicalURL: "https://hk-laptop.tail1234.ts.net"},
			{Name: "slow-box", URL: "https://hk-slow.tail1234.ts.net", CanonicalURL: "https://hk-slow.tail1234.ts.net"},
		},
	}
	if err := hosts.Save(hostsPath, hf); err != nil {
		t.Fatal(err)
	}

	fleetLocalIdentityFn = func(context.Context) localHostIdentity {
		return localHostIdentity{
			localOrigin:  localSrv.URL,
			selfOrigins:  []string{localSrv.URL},
			canonicalURL: "https://hk-mac-mini.tail1234.ts.net",
			displayName:  "mac-mini",
			selfNames:    []string{"mac-mini"},
		}
	}
	fleetLocalInventoryFn = func(_ context.Context, origin string) (muxInventoryResult, error) {
		return muxInventoryResult{
			Servers: []muxInventoryServer{
				{
					Server: "plan-shl",
					Panes: []muxPanesRow{
						{Session: "hexokit", WindowID: "@3", WindowName: "shl-26", Pane: "%5", AgentState: strPtrFleet("active")},
						{Session: "hexokit", WindowID: "@4", WindowName: "review", Pane: "%6", AgentState: strPtrFleet("waiting"), AgentStateDuration: strPtrFleet("4m"), URL: origin + "/plan-shl/4"},
					},
				},
			},
		}, nil
	}

	fleetMCPCallFn = func(_ context.Context, endpoint, tool string, _ json.RawMessage, timeout time.Duration) (mcpclient.Result, error) {
		if tool != "inventory" {
			t.Fatalf("unexpected MCP tool %q", tool)
		}
		switch endpoint {
		case peerHealthySrv.URL + "/mcp":
			// Include both an empty URL and a loopback URL on a remote peer to
			// verify canonical URL fallback and loopback rewriting.
			inv := muxInventoryResult{
				Servers: []muxInventoryServer{
					{
						Server: "work",
						Panes: []muxPanesRow{
							{Session: "app", WindowID: "@7", WindowName: "build", Pane: "%11", AgentState: strPtrFleet("waiting"), AgentStateDuration: strPtrFleet("2m")},
							{Session: "app", WindowID: "@9", WindowName: "loopback", Pane: "%13", AgentState: strPtrFleet("waiting"), URL: "http://127.0.0.1:6123/work/9"},
							{Session: "app", WindowID: "@8", WindowName: "idle", Pane: "%12", AgentState: strPtrFleet("idle")},
						},
					},
				},
			}
			b, _ := json.Marshal(inv)
			return mcpclient.Result{Text: string(b)}, nil
		case peerNoPlansSrv.URL + "/mcp":
			inv := muxInventoryResult{
				Servers: []muxInventoryServer{{Server: "dev"}},
			}
			b, _ := json.Marshal(inv)
			return mcpclient.Result{Text: string(b)}, nil
		case "https://hk-laptop.tail1234.ts.net/mcp":
			return mcpclient.Result{}, &mcpclient.UnreachableError{Endpoint: endpoint, Err: errors.New("connection refused")}
		case "https://hk-slow.tail1234.ts.net/mcp":
			return mcpclient.Result{}, &mcpclient.TimeoutError{Endpoint: endpoint, Tool: tool, After: timeout, Err: context.DeadlineExceeded}
		default:
			t.Fatalf("unexpected MCP endpoint %q", endpoint)
			return mcpclient.Result{}, nil
		}
	}

	stdout, stderr, err := runOperatorFleetCLI(t, context.Background(), "--timeout", "2s", "--json")
	if err != nil {
		t.Fatalf("fleet --json returned error on partial peers: %v (stderr=%s)", err, stderr)
	}
	var env struct {
		OK     bool        `json:"ok"`
		Result fleetResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(stdout), &env); err != nil {
		t.Fatalf("unmarshal fleet json: %v\n%s", err, stdout)
	}
	res := env.Result
	if !env.OK || !res.Partial || res.Self != "mac-mini" {
		t.Fatalf("unexpected top-level fleet result: %+v", res)
	}
	if len(res.Hosts) != 5 {
		t.Fatalf("expected 5 hosts (self + 4 non-self peers), got %d: %+v", len(res.Hosts), res.Hosts)
	}
	if res.Totals.Reachable != 3 || res.Totals.Unreachable != 2 {
		t.Fatalf("unexpected reachability totals: %+v", res.Totals)
	}
	if res.Totals.WaitingAgents != 3 || res.Totals.PlanNeedsYou != 3 || res.Totals.NeedsYou != 6 {
		t.Fatalf("unexpected needs_you totals: %+v", res.Totals)
	}

	// Verify deterministic ordering: self first, then alphabetical peers.
	gotNames := []string{res.Hosts[0].Name, res.Hosts[1].Name, res.Hosts[2].Name, res.Hosts[3].Name, res.Hosts[4].Name}
	wantNames := []string{"mac-mini", "aws-01", "aws-02", "laptop-sleep", "slow-box"}
	for i := range wantNames {
		if gotNames[i] != wantNames[i] {
			t.Fatalf("host order = %v, want %v", gotNames, wantNames)
		}
	}

	// Verify canonical HTTPS tab URL fallback and loopback rewriting on aws-01, plus plan URL.
	aws01 := res.Hosts[1]
	if aws01.Status != fleetHostOK || len(aws01.WaitingTabs) != 2 ||
		aws01.WaitingTabs[0].URL != "https://hk-aws-01.tail1234.ts.net/work/7" ||
		aws01.WaitingTabs[1].URL != "https://hk-aws-01.tail1234.ts.net/work/9" {
		t.Fatalf("aws-01 waiting tab URL wrong: %+v", aws01)
	}
	if len(aws01.Plans) != 1 || aws01.Plans[0].URL != "https://hk-aws-01.tail1234.ts.net/plan/aaaaaaaaaaaa" || aws01.PlanNeedsYou != 1 {
		t.Fatalf("aws-01 plans wrong: %+v", aws01.Plans)
	}

	// Verify aws-02 fail-soft /api/plans degradation keeps status=ok.
	aws02 := res.Hosts[2]
	if aws02.Status != fleetHostOK || aws02.PlansError == "" {
		t.Fatalf("aws-02 should stay ok with PlansError: %+v", aws02)
	}

	// Verify sleeping and timed-out peer statuses.
	if res.Hosts[3].Status != fleetHostUnreachable || res.Hosts[4].Status != fleetHostTimeout {
		t.Fatalf("expected unreachable + timeout, got %s + %s", res.Hosts[3].Status, res.Hosts[4].Status)
	}

	// Verify human output renders table, canonical URLs, Needs You, and stderr notes.
	humanOut, humanErr, err := runOperatorFleetCLI(t, context.Background(), "--timeout", "2s")
	if err != nil {
		t.Fatalf("fleet human failed: %v", err)
	}
	for _, want := range []string{
		"mac-mini (self)",
		"aws-01",
		"laptop-sleep",
		"slow-box",
		"Needs You (6):",
		"https://hk-mac-mini.tail1234.ts.net/plan-shl/4",
		"https://hk-aws-01.tail1234.ts.net/work/7",
		"https://hk-aws-01.tail1234.ts.net/work/9",
		"https://hk-mac-mini.tail1234.ts.net/plan/7ecdbd410aff",
	} {
		if !strings.Contains(humanOut, want) {
			t.Fatalf("human output missing %q:\n%s", want, humanOut)
		}
	}
	if !strings.Contains(humanErr, "laptop-sleep: unreachable") || !strings.Contains(humanErr, "slow-box: timeout") {
		t.Fatalf("stderr missing peer diagnostics:\n%s", humanErr)
	}
}

func TestOperatorFleet_MissingAndCorruptHostsYAML(t *testing.T) {
	hostsPath := setupFleetTestSeams(t)
	fleetLocalIdentityFn = func(context.Context) localHostIdentity {
		return localHostIdentity{displayName: "solo-box", selfNames: []string{"solo-box"}}
	}
	fleetLocalInventoryFn = func(context.Context, string) (muxInventoryResult, error) {
		return muxInventoryResult{Servers: []muxInventoryServer{}}, nil
	}

	// Missing hosts.yaml -> succeeds with self only.
	out, _, err := runOperatorFleetCLI(t, context.Background(), "--json")
	if err != nil {
		t.Fatalf("missing hosts.yaml failed: %v (%s)", err, out)
	}
	var env struct {
		OK     bool        `json:"ok"`
		Result fleetResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || !env.OK || env.Result.Partial || len(env.Result.Hosts) != 1 {
		t.Fatalf("unexpected solo fleet result: %s (%v)", out, err)
	}

	// Corrupt hosts.yaml -> operational error exit 1.
	if err := os.WriteFile(hostsPath, []byte("version: 99\nhosts: [broken\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err = runOperatorFleetCLI(t, context.Background())
	if err == nil {
		t.Fatal("expected error for corrupt hosts.yaml")
	}
}

func TestOperatorFleet_ValidationAndMCPToolChildGuard(t *testing.T) {
	setupFleetTestSeams(t)
	mcpCalled := false
	fleetMCPCallFn = func(context.Context, string, string, json.RawMessage, time.Duration) (mcpclient.Result, error) {
		mcpCalled = true
		return mcpclient.Result{}, nil
	}

	// Invalid timeouts exit 2.
	for _, raw := range []string{"0s", "50ms", "60s"} {
		_, _, err := runOperatorFleetCLI(t, context.Background(), "--timeout", raw)
		var ec *exitCodeError
		if !errors.As(err, &ec) || ec.code != exitUsage {
			t.Fatalf("--timeout %s: err = %v, want exit 2", raw, err)
		}
	}

	// Context-propagated MCP tool child exits 2.
	_, _, err := runOperatorFleetCLI(t, mcp.WithToolChild(context.Background()))
	var ec *exitCodeError
	if !errors.As(err, &ec) || ec.code != exitUsage || !strings.Contains(err.Error(), "1-hop") {
		t.Fatalf("WithToolChild: err = %v, want exit 2 1-hop refusal", err)
	}

	// Process-env RK_MCP_TOOL_CHILD=1 exits 2 and emits JSON error envelope under --json.
	startedAsMCPToolChild = true
	out, _, err := runOperatorFleetCLI(t, context.Background(), "--json")
	if err == nil || !strings.Contains(out, `"ok": false`) || !strings.Contains(out, `"code": "usage"`) {
		t.Fatalf("startedAsMCPToolChild --json: err=%v out=%s", err, out)
	}
	if mcpCalled {
		t.Fatal("MCP call ran despite validation/1-hop refusal")
	}
}

func TestOperatorFleet_RealSlowPeerClassifiesAsTimeout(t *testing.T) {
	hostsPath := setupFleetTestSeams(t)
	release := make(chan struct{})

	// Accept TCP connection immediately and stall on POST /mcp past --timeout,
	// exercising defaultFleetMCPCall + mcpclient.Client.CallTool end-to-end.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(release)
		slowSrv.Close()
	})

	hf := hosts.File{
		Version: hosts.StoreVersion,
		Hosts: []hosts.Host{
			{Name: "slow-real", URL: slowSrv.URL, CanonicalURL: "https://hk-slow-real.tail1234.ts.net"},
		},
	}
	if err := hosts.Save(hostsPath, hf); err != nil {
		t.Fatal(err)
	}

	fleetLocalIdentityFn = func(context.Context) localHostIdentity {
		return localHostIdentity{displayName: "mac-mini", selfNames: []string{"mac-mini"}}
	}
	fleetLocalInventoryFn = func(context.Context, string) (muxInventoryResult, error) {
		return muxInventoryResult{Servers: []muxInventoryServer{}}, nil
	}

	out, _, err := runOperatorFleetCLI(t, context.Background(), "--timeout", "150ms", "--json")
	if err != nil {
		t.Fatalf("fleet --json returned error: %v (%s)", err, out)
	}
	var env struct {
		OK     bool        `json:"ok"`
		Result fleetResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil {
		t.Fatalf("unmarshal: %v\n%s", err, out)
	}
	if !env.OK || !env.Result.Partial || len(env.Result.Hosts) != 2 {
		t.Fatalf("unexpected fleet result: %+v", env.Result)
	}
	peer := env.Result.Hosts[1]
	if peer.Status != fleetHostTimeout {
		t.Fatalf("slow peer status = %q (err=%q), want %q", peer.Status, peer.Error, fleetHostTimeout)
	}
}
