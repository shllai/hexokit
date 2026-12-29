package main

// plan_clear_daemon.go — the clearing verbs' writes. The daemon goes first: it
// holds the per-plan answer lock and the cache viewers read, and it starts the
// next tick at once. Without it, answers and state moves go straight to Linear.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"hexokit/internal/linear"
	"hexokit/internal/planmachine"
	"hexokit/internal/tabaddr"
	"hexokit/internal/validate"
)

// planDaemonTimeout outlasts the daemon's own write budget, so a slow write is
// reported by the daemon rather than raced by a fallback.
const planDaemonTimeout = 75 * time.Second

var planDaemonOriginFn = resolveOrigin

// errNoPlanDaemon means no daemon can take the write: none is listening, it
// predates the plan routes, or it holds no Linear key.
var errNoPlanDaemon = errors.New("no HexoKit daemon can take this")

type planWoke struct {
	Workspace string `json:"workspace"`
	// Loop is nil when nothing could say whether a loop will consume the wake.
	Loop *bool `json:"loop,omitempty"`
}

// planReceipt is the outcome of an answer or a state move.
type planReceipt struct {
	Issue      string     `json:"issue"`
	State      string     `json:"state"`
	Woke       []planWoke `json:"woke"`
	Unreadable []string   `json:"unreadable,omitempty"`
	// Direct says the write went to Linear without the daemon.
	Direct bool `json:"direct,omitempty"`
}

type planTabReceipt struct {
	Server    string `json:"server"`
	Session   string `json:"session"`
	WindowID  string `json:"window_id"`
	Workspace string `json:"workspace,omitempty"`
	TabID     string `json:"tab_id,omitempty"`
	SurfaceID string `json:"surface_id,omitempty"`
	Created   bool   `json:"created"`
	URL       string `json:"url"`
}

func planIssueKey(raw string) (string, error) {
	key := strings.ToUpper(strings.TrimSpace(raw))
	if msg := validate.ValidateIssueKey(key); msg != "" {
		return "", usageError(errors.New(msg))
	}
	return key, nil
}

func planIssuePath(slug, key, verb string) string {
	return "/api/plans/" + url.PathEscape(slug) + "/issues/" + url.PathEscape(key) + "/" + verb
}

func planDaemonPath(basePath, accountKey string) string {
	acct := strings.ToLower(strings.TrimSpace(accountKey))
	if acct != "" && validate.ValidateOrgSlug(acct) == "" {
		return basePath + "?account=" + url.QueryEscape(acct)
	}
	return basePath
}

// postPlanDaemon POSTs body to the daemon and decodes its answer into out.
func postPlanDaemon(ctx context.Context, path string, body, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, planDaemonTimeout)
	defer cancel()
	origin := planDaemonOriginFn(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		var opErr *net.OpError
		if errors.As(err, &opErr) && opErr.Op == "dial" {
			return fmt.Errorf("%w: nothing is listening at %s", errNoPlanDaemon, origin)
		}
		return fmt.Errorf("daemon request failed, the write may or may not have happened: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read daemon response: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		return json.Unmarshal(raw, out)
	}
	return planDaemonError(resp.StatusCode, raw, origin)
}

// planDaemonError tells a daemon that cannot take the write from one that
// refused it. The plan routes answer errors as JSON; a missing route does not.
func planDaemonError(status int, raw []byte, origin string) error {
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &body)
	noRoute := body.Error == "" && (status == http.StatusNotFound || status == http.StatusMethodNotAllowed)
	noKey := status == http.StatusServiceUnavailable && body.Error == linear.ErrNoAPIKey.Error()
	switch {
	case noRoute:
		return fmt.Errorf("%w: the daemon at %s has no plan routes", errNoPlanDaemon, origin)
	case noKey:
		return fmt.Errorf("%w: the daemon at %s has no Linear API key", errNoPlanDaemon, origin)
	case body.Error != "":
		return errors.New(body.Error)
	default:
		return fmt.Errorf("daemon at %s answered %d", origin, status)
	}
}

func answerPlanIssueWithAccount(ctx context.Context, accountFlag, slug, key string, answer planmachine.Answer) (planReceipt, error) {
	var receipt planReceipt
	err := postPlanDaemon(ctx, planDaemonPath(planIssuePath(slug, key, "answer"), accountFlag),
		map[string]string{"result": answer.Result, "gist": answer.Gist}, &receipt)
	if !errors.Is(err, errNoPlanDaemon) {
		return receipt, err
	}
	return writePlanDirectWithAccount(ctx, accountFlag, slug, key, linear.StateDone, "plan-answer:"+key,
		func(client linear.RouterClient, g *linear.PlanGraph, _ linear.Issue) error {
			_, err := planmachine.RecordAnswer(ctx, client, g.Project.SlugID, key, answer)
			return err
		})
}

func rejectPlanIssueWithAccount(ctx context.Context, accountFlag, slug, key, reason string) (planReceipt, error) {
	var receipt planReceipt
	err := postPlanDaemon(ctx, planDaemonPath(planIssuePath(slug, key, "reject"), accountFlag),
		map[string]string{"reason": reason}, &receipt)
	if !errors.Is(err, errNoPlanDaemon) {
		return receipt, err
	}
	return writePlanDirectWithAccount(ctx, accountFlag, slug, key, linear.StateCanceled, "plan-reject:"+key,
		func(client linear.RouterClient, g *linear.PlanGraph, _ linear.Issue) error {
			_, err := planmachine.RecordReject(ctx, client, g.Project.SlugID, key, reason)
			return err
		})
}

func movePlanIssueStateWithAccount(ctx context.Context, accountFlag, slug, key, state string) (planReceipt, error) {
	var receipt planReceipt
	err := postPlanDaemon(ctx, planDaemonPath(planIssuePath(slug, key, "state"), accountFlag), map[string]string{"state": state}, &receipt)
	if !errors.Is(err, errNoPlanDaemon) {
		return receipt, err
	}
	return writePlanDirectWithAccount(ctx, accountFlag, slug, key, state, "plan-state:"+key,
		func(client linear.RouterClient, _ *linear.PlanGraph, issue linear.Issue) error {
			return planmachine.MoveIssue(ctx, client, issue, state)
		})
}

// writePlanDirectWithAccount runs write against Linear for an issue of the
// plan, then leaves a wake marker for every bound workspace.
func writePlanDirectWithAccount(ctx context.Context, accountFlag, slug, key, state, reason string,
	write func(linear.RouterClient, *linear.PlanGraph, linear.Issue) error,
) (planReceipt, error) {
	_, ref, client, err := planClientForProject(ctx, accountFlag, slug)
	if err != nil {
		return planReceipt{}, err
	}
	g, err := client.GetProjectGraph(ctx, ref.SlugID)
	if err != nil {
		return planReceipt{}, err
	}
	for _, issue := range g.Issues {
		if issue.Identifier != key {
			continue
		}
		if err := write(client, g, issue); err != nil {
			return planReceipt{}, err
		}
		receipt := planReceipt{Issue: key, State: state, Woke: []planWoke{}, Direct: true}
		bindings := collectWorkspaceBindings(ctx)
		refs := []string{g.Project.SlugID}
		if g.Project.ID != g.Project.SlugID {
			refs = append(refs, g.Project.ID)
		}
		for _, ref := range refs {
			for _, workspace := range bindings[ref] {
				wakeWorkspacePlanLoop(workspace, reason)
				receipt.Woke = append(receipt.Woke, planWoke{Workspace: workspace})
			}
		}
		return receipt, nil
	}
	return planReceipt{}, fmt.Errorf("issue %s is not in this plan", key)
}

// chartPlanTabWithAccount needs the daemon: its per-issue lock keeps one tab
// per issue.
func chartPlanTabWithAccount(ctx context.Context, accountFlag, slug, key, server string, gridMode bool) (planTabReceipt, error) {
	var tab planTabReceipt
	body := map[string]string{"server": server}
	if gridMode && server != "" {
		body["workspace"] = server
	}
	err := postPlanDaemon(ctx, planDaemonPath(planIssuePath(slug, key, "chart"), accountFlag), body, &tab)
	if errors.Is(err, errNoPlanDaemon) {
		return tab, fmt.Errorf("chart needs a running HexoKit daemon (`xk serve`): %w", err)
	}
	if err != nil {
		return tab, err
	}
	origin := strings.TrimRight(planDaemonOriginFn(ctx), "/")
	if tab.TabID != "" {
		ws := tab.Workspace
		if ws == "" {
			ws = tab.Server
		}
		if full, ferr := tabaddr.FormatCanonicalGridURL(origin, ws, tab.TabID, tab.SurfaceID); ferr == nil {
			tab.URL = full
		} else if tab.URL == "" {
			u := "/workspace/" + ws + "/" + tab.TabID
			if tab.SurfaceID != "" {
				u += "#" + tab.SurfaceID
			}
			tab.URL = u
		}
		return tab, nil
	}
	if tab.URL != "" {
		if strings.HasPrefix(tab.URL, "/") && origin != "" {
			tab.URL = origin + tab.URL
		}
		return tab, nil
	}
	tab.URL = formatLocalTabURL(origin, tab.Server, tab.WindowID)
	return tab, nil
}

func printReceipt(sink outputSink, r planReceipt) {
	noun := "workspaces"
	if len(r.Woke) == 1 {
		noun = "workspace"
	}
	sink.Dataf("✓ %s %s · %d %s woken\n", r.Issue, r.State, len(r.Woke), noun)
	for _, w := range r.Woke {
		if w.Loop != nil && !*w.Loop {
			sink.Notef("%s has no running loop: later waves will not start by themselves\n", w.Workspace)
		}
	}
	if len(r.Unreadable) > 0 {
		sink.Notef("not woken, their binding is unreadable: %s\n", strings.Join(r.Unreadable, ", "))
	}
	if r.Direct {
		sink.Notef("written to Linear without the daemon; `xk serve` runs what this releases\n")
	}
}
