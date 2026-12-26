package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"hexokit/internal/hosts"
	"hexokit/internal/mcp"
	"hexokit/internal/mcpclient"

	"github.com/spf13/cobra"
)

const (
	fleetDefaultTimeout = 5 * time.Second
	fleetMinTimeout     = 100 * time.Millisecond
	fleetMaxTimeout     = 45 * time.Second
	fleetMaxConcurrency = 8
	fleetPlansBodyCap   = 512 << 10
)

// fleetHostStatus is the closed set of per-host reachability outcomes reported
// by `xk operator fleet`.
type fleetHostStatus string

const (
	fleetHostOK          fleetHostStatus = "ok"
	fleetHostTimeout     fleetHostStatus = "timeout"
	fleetHostUnreachable fleetHostStatus = "unreachable"
	fleetHostError       fleetHostStatus = "error"
)

func parseFleetHostStatus(raw string) (fleetHostStatus, error) {
	switch fleetHostStatus(strings.TrimSpace(raw)) {
	case fleetHostOK:
		return fleetHostOK, nil
	case fleetHostTimeout:
		return fleetHostTimeout, nil
	case fleetHostUnreachable:
		return fleetHostUnreachable, nil
	case fleetHostError:
		return fleetHostError, nil
	default:
		return "", fmt.Errorf("invalid fleet host status %q", raw)
	}
}

type fleetTab struct {
	Server             string `json:"server"`
	Session            string `json:"session"`
	WindowID           string `json:"window_id"`
	WindowName         string `json:"window_name"`
	Pane               string `json:"pane"`
	AgentState         string `json:"agent_state"`
	AgentStateDuration string `json:"agent_state_duration,omitempty"`
	URL                string `json:"url"`
}

type fleetPlan struct {
	SlugID        string   `json:"slug_id"`
	Name          string   `json:"name,omitempty"`
	Workspaces    []string `json:"workspaces"`
	NeedsYou      int      `json:"needs_you"`
	Running       int      `json:"running"`
	AIReady       int      `json:"ai_ready"`
	InReview      int      `json:"in_review"`
	HITLQuiescent bool     `json:"hitl_quiescent,omitempty"`
	PlanComplete  bool     `json:"plan_complete,omitempty"`
	URL           string   `json:"url,omitempty"`
	Error         string   `json:"error,omitempty"`
}

type fleetHost struct {
	Name          string          `json:"name"`
	Self          bool            `json:"self"`
	URL           string          `json:"url,omitempty"`
	Status        fleetHostStatus `json:"status"`
	LatencyMS     int64           `json:"latency_ms,omitempty"`
	Workspaces    []string        `json:"workspaces"`
	ActiveAgents  int             `json:"active_agents"`
	WaitingAgents int             `json:"waiting_agents"`
	IdleAgents    int             `json:"idle_agents"`
	PlanNeedsYou  int             `json:"plan_needs_you"`
	NeedsYou      int             `json:"needs_you"`
	WaitingTabs   []fleetTab      `json:"waiting_tabs,omitempty"`
	Plans         []fleetPlan     `json:"plans,omitempty"`
	PlansError    string          `json:"plans_error,omitempty"`
	Error         string          `json:"error,omitempty"`
}

type fleetTotals struct {
	Hosts         int `json:"hosts"`
	Reachable     int `json:"reachable"`
	Unreachable   int `json:"unreachable"`
	Workspaces    int `json:"workspaces"`
	ActiveAgents  int `json:"active_agents"`
	WaitingAgents int `json:"waiting_agents"`
	PlanNeedsYou  int `json:"plan_needs_you"`
	NeedsYou      int `json:"needs_you"`
}

type fleetResult struct {
	ObservedAt string      `json:"observed_at"`
	Self       string      `json:"self"`
	Partial    bool        `json:"partial"`
	Totals     fleetTotals `json:"totals"`
	Hosts      []fleetHost `json:"hosts"`
}

// Wire structs matching GET /api/plans (api/plans_view.go) without coupling
// cmd/xk to unexported api response types.
type fleetAPIPlanCounts struct {
	NeedsYou int `json:"needs_you"`
	AIReady  int `json:"ai_ready"`
	Running  int `json:"running"`
	InReview int `json:"in_review"`
}

type fleetAPIPlanRow struct {
	SlugID        string             `json:"slug_id"`
	Workspaces    []string           `json:"workspaces"`
	Name          string             `json:"name"`
	Counts        fleetAPIPlanCounts `json:"counts"`
	HITLQuiescent bool               `json:"hitl_quiescent"`
	PlanComplete  bool               `json:"plan_complete"`
	Error         string             `json:"error"`
}

type fleetAPIPlanList struct {
	Configured bool              `json:"configured"`
	Plans      []fleetAPIPlanRow `json:"plans"`
}

// Package seams keep `xk operator fleet` unit tests offline and deterministic.
var (
	fleetLocalIdentityFn  = resolveLocalHostIdentity
	fleetLocalInventoryFn = collectLocalFleetInventory
	fleetMCPCallFn        = defaultFleetMCPCall
	fleetHTTPClientFn     = defaultFleetHTTPClient
	fleetNowFn            = time.Now
)

func defaultFleetHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func defaultFleetMCPCall(ctx context.Context, endpoint, tool string, input json.RawMessage, timeout time.Duration) (mcpclient.Result, error) {
	// Omit HTTPClient so mcpclient.Client owns Timeout, ConnectTimeout, and
	// redirect rejection, preserving errMethodDeadline -> *mcpclient.TimeoutError.
	client := mcpclient.Client{
		Endpoint: endpoint,
		Version:  displayVersion(),
		Timeout:  timeout,
	}
	return client.CallTool(ctx, tool, input)
}

func collectLocalFleetInventory(ctx context.Context, origin string) (muxInventoryResult, error) {
	if err := loadGigFacts(ctx, "xk operator fleet"); err != nil {
		return muxInventoryResult{}, err
	}
	names, err := muxInventoryServersFn(ctx)
	if err != nil {
		return muxInventoryResult{}, fmt.Errorf("discover live tmux servers: %w", err)
	}
	sort.Strings(names)
	return collectMuxInventoryServers(ctx, names, fleetNowFn(), origin, muxInventoryOpts{limit: 500}), nil
}

func newOperatorFleetCmd() *cobra.Command {
	var timeout time.Duration
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "fleet [--timeout 5s] [--json]",
		Short: "Sweep this host and hosts.yaml peers for live tabs and Needs You counts",
		Long: `Perform one bounded, on-demand federated sweep across this host and every
registered peer in hosts.yaml (over each peer's /mcp inventory tool and
best-effort /api/plans) without background WAN polling.

Each peer runs under --timeout (default 5s). Sleeping, unreachable, or slow
peers degrade gracefully to partial results (partial: true, exit 0) so healthy
hosts remain actionable with canonical HTTPS tab URLs and Needs You counts.

Enforces the 1-hop delegation rule: refuses with exit 2 inside an MCP tool
call (RK_MCP_TOOL_CHILD=1) and is not exposed as an MCP tool.`,
		Example: `  xk operator fleet
  xk operator fleet --json
  xk operator fleet --timeout 3s --json`,
		Args:         usageArgs(cobra.NoArgs),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runOperatorFleet(cmd, timeout, asJSON)
		},
	}

	cmd.Flags().DurationVar(&timeout, "timeout", fleetDefaultTimeout, "Per-peer timeout (100ms..45s)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Emit machine-readable envelope on stdout")
	return cmd
}

func runOperatorFleet(cmd *cobra.Command, timeout time.Duration, asJSON bool) error {
	sink := newSink(cmd)
	fail := func(err error) error {
		if asJSON {
			return sink.Envelope(nil, err)
		}
		return err
	}

	if startedAsMCPToolChild || mcp.IsToolChild(cmd.Context()) {
		return fail(usageError(errors.New("operator fleet is not available inside an MCP tool call (1-hop delegation forbids transitive peer sweeps)")))
	}
	if timeout < fleetMinTimeout || timeout > fleetMaxTimeout {
		return fail(usageError(fmt.Errorf("--timeout must be between %s and %s (got %s)", fleetMinTimeout, fleetMaxTimeout, timeout)))
	}

	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	selfID := fleetLocalIdentityFn(parent)
	selfName := cmp.Or(selfID.ownerHostName(), "self")
	selfDisplayOrigin := cmp.Or(selfID.canonicalURL, selfID.localOrigin)

	hPath, err := hostsPathFn()
	if err != nil {
		return fail(fmt.Errorf("resolve hosts.yaml path: %w", err))
	}
	hFile, err := hosts.Load(hPath)
	if err != nil {
		return fail(fmt.Errorf("load hosts.yaml: %w", err))
	}

	var peers []hosts.Host
	for _, h := range hFile.Hosts {
		if hosts.IsSelf(h.URL, h.CanonicalURL, selfID.canonicalURL, selfID.selfOrigins) {
			continue
		}
		peers = append(peers, h)
	}
	slices.SortFunc(peers, func(a, b hosts.Host) int {
		return strings.Compare(a.Name, b.Name)
	})

	results := make([]fleetHost, 1+len(peers))
	sem := make(chan struct{}, fleetMaxConcurrency)
	var wg sync.WaitGroup

	// Slot 0: self host (direct local inventory + local daemon /api/plans).
	wg.Add(1)
	go func() {
		defer wg.Done()
		sem <- struct{}{}
		defer func() { <-sem }()
		results[0] = sweepSelfHost(parent, selfName, selfID.localOrigin, selfDisplayOrigin, timeout)
	}()

	// Slots 1..N: hosts.yaml peers over /mcp + best-effort /api/plans.
	for i, peer := range peers {
		wg.Add(1)
		go func(slot int, p hosts.Host) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[slot] = sweepPeerHost(parent, p, timeout)
		}(i+1, peer)
	}
	wg.Wait()

	out := buildFleetResult(fleetNowFn(), selfName, results)
	if asJSON {
		return sink.Envelope(out, nil)
	}
	renderOperatorFleet(sink, out)
	return nil
}

func sweepSelfHost(ctx context.Context, name, localOrigin, displayOrigin string, timeout time.Duration) fleetHost {
	start := fleetNowFn()
	h := fleetHost{
		Name:       name,
		Self:       true,
		URL:        displayOrigin,
		Status:     fleetHostOK,
		Workspaces: []string{},
	}
	hostCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	inv, err := fleetLocalInventoryFn(hostCtx, displayOrigin)
	if err != nil {
		h.Status = fleetHostError
		h.Error = err.Error()
		h.LatencyMS = fleetNowFn().Sub(start).Milliseconds()
		return h
	}
	populateHostInventory(&h, inv, displayOrigin)

	if localOrigin != "" {
		plans, pErr := fetchHostPlans(hostCtx, localOrigin, displayOrigin, timeout)
		if pErr != nil {
			h.PlansError = pErr.Error()
		} else {
			applyHostPlans(&h, plans)
		}
	}
	h.LatencyMS = fleetNowFn().Sub(start).Milliseconds()
	return h
}

func sweepPeerHost(ctx context.Context, peer hosts.Host, timeout time.Duration) fleetHost {
	start := fleetNowFn()
	wallDeadline := time.Now().Add(timeout)
	displayOrigin := cmp.Or(peer.CanonicalURL, peer.URL)
	h := fleetHost{
		Name:       peer.Name,
		Self:       false,
		URL:        displayOrigin,
		Status:     fleetHostOK,
		Workspaces: []string{},
	}

	// Pass unwrapped ctx so mcpclient.Client.CallTool installs its own
	// errMethodDeadline cause and classifies connected stalls as TimeoutError.
	endpoint := peer.URL + mcp.HTTPRoutePath
	reply, err := fleetMCPCallFn(ctx, endpoint, "inventory", json.RawMessage(`{}`), timeout)
	if err != nil {
		h.Status, h.Error = classifyPeerError(err)
		h.LatencyMS = fleetNowFn().Sub(start).Milliseconds()
		return h
	}
	ok, val, doc := reply.Envelope()
	if !ok {
		h.Status = fleetHostError
		h.Error = doc.Message
		h.LatencyMS = fleetNowFn().Sub(start).Milliseconds()
		return h
	}
	raw, err := json.Marshal(val)
	if err != nil {
		h.Status = fleetHostError
		h.Error = fmt.Sprintf("encode inventory payload: %v", err)
		h.LatencyMS = fleetNowFn().Sub(start).Milliseconds()
		return h
	}
	var inv muxInventoryResult
	if err := json.Unmarshal(raw, &inv); err != nil {
		h.Status = fleetHostError
		h.Error = fmt.Sprintf("decode inventory payload: %v", err)
		h.LatencyMS = fleetNowFn().Sub(start).Milliseconds()
		return h
	}
	populateHostInventory(&h, inv, displayOrigin)

	if remaining := time.Until(wallDeadline); remaining > 0 {
		plansCtx, cancel := context.WithTimeout(ctx, remaining)
		plans, pErr := fetchHostPlans(plansCtx, peer.URL, displayOrigin, remaining)
		cancel()
		if pErr != nil {
			h.PlansError = pErr.Error()
		} else {
			applyHostPlans(&h, plans)
		}
	} else {
		h.PlansError = "per-peer timeout budget exhausted before /api/plans"
	}
	h.LatencyMS = fleetNowFn().Sub(start).Milliseconds()
	return h
}

func classifyPeerError(err error) (fleetHostStatus, string) {
	var timeoutErr *mcpclient.TimeoutError
	if errors.As(err, &timeoutErr) {
		return fleetHostTimeout, fmt.Sprintf("timed out after %s", timeoutErr.After)
	}
	var unreachableErr *mcpclient.UnreachableError
	if errors.As(err, &unreachableErr) {
		return fleetHostUnreachable, fmt.Sprintf("unreachable (%v)", unreachableErr.Err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fleetHostTimeout, "timed out"
	}
	return fleetHostError, err.Error()
}

func populateHostInventory(h *fleetHost, inv muxInventoryResult, displayOrigin string) {
	workspaces := make([]string, 0, len(inv.Servers))
	for _, srv := range inv.Servers {
		if srv.Server != "" {
			workspaces = append(workspaces, srv.Server)
		}
		for _, p := range srv.Panes {
			if p.AgentState == nil {
				continue
			}
			state := strings.TrimSpace(*p.AgentState)
			switch state {
			case "active":
				h.ActiveAgents++
			case "waiting":
				h.WaitingAgents++
				tabURL := p.URL
				if displayOrigin != "" && (tabURL == "" || (!h.Self && hosts.IsLoopbackOrigin(tabURL))) {
					tabURL = formatLocalTabURL(displayOrigin, srv.Server, p.WindowID)
				}
				dur := ""
				if p.AgentStateDuration != nil {
					dur = *p.AgentStateDuration
				}
				h.WaitingTabs = append(h.WaitingTabs, fleetTab{
					Server:             srv.Server,
					Session:            p.Session,
					WindowID:           p.WindowID,
					WindowName:         p.WindowName,
					Pane:               p.Pane,
					AgentState:         state,
					AgentStateDuration: dur,
					URL:                tabURL,
				})
			case "idle":
				h.IdleAgents++
			}
		}
	}
	sort.Strings(workspaces)
	h.Workspaces = workspaces
	h.NeedsYou = h.WaitingAgents + h.PlanNeedsYou
}

func fetchHostPlans(ctx context.Context, dialOrigin, displayOrigin string, timeout time.Duration) ([]fleetPlan, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(dialOrigin, "/")+"/api/plans", nil)
	if err != nil {
		return nil, err
	}
	resp, err := fleetHTTPClientFn(timeout).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET /api/plans returned %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, fleetPlansBodyCap+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > fleetPlansBodyCap {
		return nil, fmt.Errorf("GET /api/plans body exceeded %d bytes", fleetPlansBodyCap)
	}
	var doc fleetAPIPlanList
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("decode /api/plans: %w", err)
	}
	out := make([]fleetPlan, 0, len(doc.Plans))
	for _, p := range doc.Plans {
		ws := append([]string{}, p.Workspaces...)
		sort.Strings(ws)
		planURL := ""
		if displayOrigin != "" && p.SlugID != "" {
			planURL = strings.TrimRight(displayOrigin, "/") + "/plan/" + p.SlugID
		}
		out = append(out, fleetPlan{
			SlugID:        p.SlugID,
			Name:          p.Name,
			Workspaces:    ws,
			NeedsYou:      p.Counts.NeedsYou,
			Running:       p.Counts.Running,
			AIReady:       p.Counts.AIReady,
			InReview:      p.Counts.InReview,
			HITLQuiescent: p.HITLQuiescent,
			PlanComplete:  p.PlanComplete,
			URL:           planURL,
			Error:         p.Error,
		})
	}
	return out, nil
}

func applyHostPlans(h *fleetHost, plans []fleetPlan) {
	h.Plans = plans
	sum := 0
	for _, p := range plans {
		sum += p.NeedsYou
	}
	h.PlanNeedsYou = sum
	h.NeedsYou = h.WaitingAgents + h.PlanNeedsYou
}

func buildFleetResult(now time.Time, selfName string, hostsList []fleetHost) fleetResult {
	res := fleetResult{
		ObservedAt: now.UTC().Format(time.RFC3339),
		Self:       selfName,
		Hosts:      hostsList,
	}
	res.Totals.Hosts = len(hostsList)
	for _, h := range hostsList {
		//exhaustive:enforce
		switch h.Status {
		case fleetHostOK:
			res.Totals.Reachable++
			res.Totals.Workspaces += len(h.Workspaces)
			res.Totals.ActiveAgents += h.ActiveAgents
			res.Totals.WaitingAgents += h.WaitingAgents
			res.Totals.PlanNeedsYou += h.PlanNeedsYou
			res.Totals.NeedsYou += h.NeedsYou
		case fleetHostTimeout, fleetHostUnreachable, fleetHostError:
			res.Totals.Unreachable++
			res.Partial = true
		}
	}
	return res
}

func renderOperatorFleet(sink outputSink, res fleetResult) {
	tw := tabwriter.NewWriter(sink.data, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, "HOST\tSTATUS\tWORKSPACES\tAGENTS\tNEEDS YOU\tPLANS")
	for _, h := range res.Hosts {
		label := h.Name
		if h.Self {
			label += " (self)"
		}
		ws := "-"
		agents := "-"
		needs := "-"
		plans := "-"
		if h.Status == fleetHostOK {
			ws = fmt.Sprintf("%d", len(h.Workspaces))
			agents = fmt.Sprintf("%d active · %d wait · %d idle", h.ActiveAgents, h.WaitingAgents, h.IdleAgents)
			needs = fmt.Sprintf("%d (%d tab · %d plan)", h.NeedsYou, h.WaitingAgents, h.PlanNeedsYou)
			plans = fmt.Sprintf("%d", len(h.Plans))
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", label, h.Status, ws, agents, needs, plans)
	}
	_ = tw.Flush()

	if res.Totals.NeedsYou > 0 {
		sink.Dataf("\nNeeds You (%d):\n", res.Totals.NeedsYou)
		for _, h := range res.Hosts {
			for _, tab := range h.WaitingTabs {
				dur := ""
				if tab.AgentStateDuration != "" {
					dur = " (" + tab.AgentStateDuration + ")"
				}
				sink.Dataf("  [tab]  %-12s %s/%s %s%s — %s\n", h.Name, tab.Server, tab.WindowID, tab.WindowName, dur, tab.URL)
			}
			for _, p := range h.Plans {
				if p.NeedsYou <= 0 {
					continue
				}
				title := cmp.Or(p.Name, p.SlugID)
				sink.Dataf("  [plan] %-12s %s (%d waiting) — %s\n", h.Name, title, p.NeedsYou, p.URL)
			}
		}
	}

	for _, h := range res.Hosts {
		if h.Status != fleetHostOK && h.Error != "" {
			sink.Notef("%s: %s (%s)\n", h.Name, h.Status, h.Error)
		} else if h.PlansError != "" {
			sink.Notef("%s: /api/plans unavailable (%s)\n", h.Name, h.PlansError)
		}
	}
}
