package api

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"hexokit/internal/linear"
	"hexokit/internal/testutil"
	"hexokit/internal/tmux"
)

// planTmuxRig serves the chart route over the real riff engine and a real tmux
// server on an isolated socket. Linear is faked.
type planTmuxRig struct {
	*planRig
	server string
}

// newPlanTmuxRig starts the server. A non-empty brokenOption puts a tmux on
// PATH that renames that option to one tmux rejects.
func newPlanTmuxRig(t *testing.T, brokenOption string) *planTmuxRig {
	t.Helper()
	real, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux unavailable")
	}
	dir := t.TempDir()
	testutil.WriteGig(t, dir, testutil.GigStub{Who: testutil.GigWho{Start: []string{"true"}, StartPrompt: "positional"}})
	if brokenOption != "" {
		testutil.WriteStub(t, dir, "tmux", "#!/bin/sh\n"+
			"n=$#; i=0\n"+
			"while [ $i -lt $n ]; do a=$1; shift; [ \"$a\" = '"+brokenOption+"' ] && a=no-such-option; set -- \"$@\" \"$a\"; i=$((i+1)); done\n"+
			"exec '"+real+"' \"$@\"\n")
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	// Panes run through an interactive shell; keep the user's rc files out.
	t.Setenv("SHELL", "/bin/sh")

	rig := &planTmuxRig{planRig: &planRig{linear: newFakeLinearAPI(), logs: &syncBuffer{}, cronDir: t.TempDir(), key: planKey}, server: testSocketName("plan-chart")}
	t.Cleanup(func() { _ = tmux.KillServer(rig.server) })
	rig.tmuxRun(t, "-f", "/dev/null", "new-session", "-d", "-s", "home")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := tmux.SetPlanProject(ctx, rig.server, planSlug); err != nil {
		t.Fatalf("bind: %v", err)
	}

	gql := httptest.NewServer(rig.linear)
	t.Cleanup(gql.Close)
	router, srv := NewTestRouterWithRiffAndServer(slog.New(slog.NewTextHandler(io.Discard, nil)), &prodSessionFetcher{}, &prodTmuxOps{}, prodRiffEngine{}, "test-host")
	rig.router, rig.srv = router, srv
	srv.cronDirFn = func() (string, error) { return rig.cronDir, nil }
	srv.hop = planHop{}
	srv.SetPlanLinear(func() (PlanLinear, error) { return linear.NewClient(planKey, linear.WithEndpoint(gql.URL)) })
	root := t.TempDir()
	srv.plans.operatorRoot = func(context.Context, string) (string, error) { return root, nil }
	srv.plans.listServers = func(context.Context) ([]string, error) { return []string{rig.server}, nil }
	return rig
}

func (r *planTmuxRig) tmuxRun(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", append([]string{"-L", r.server}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// windows lists every window as "<id>=<plan issue>".
func (r *planTmuxRig) windows(t *testing.T) []string {
	t.Helper()
	return strings.Split(r.tmuxRun(t, "list-windows", "-a", "-F", "#{window_id}=#{@rk_win_plan_issue}"), "\n")
}

func (r *planTmuxRig) chart(t *testing.T) (int, map[string]any) {
	t.Helper()
	return r.do(t, http.MethodPost, planPath+"/issues/SHL-1/chart", `{"session":"home"}`)
}

func TestPlanChartLinksTheTabOnRealTmux(t *testing.T) {
	rig := newPlanTmuxRig(t, "")
	first := rig.windows(t)
	// A hook moving the current window must not move the link with it.
	rig.tmuxRun(t, "set-hook", "-g", "after-new-window", "select-window -t =home:^")

	code, out := rig.chart(t)
	if code != http.StatusOK || out["created"] != true {
		t.Fatalf("chart: %d %v", code, out)
	}
	id, _ := out["window_id"].(string)
	windows := rig.windows(t)
	if len(windows) != len(first)+1 || windows[0] != first[0] || windows[1] != id+"=SHL-1" {
		t.Fatalf("windows = %q, want the new %s alone linked", windows, id)
	}
	code, again := rig.chart(t)
	if code != http.StatusOK || again["created"] != false || again["window_id"] != id {
		t.Fatalf("second chart: %d %v", code, again)
	}
}

// new-window times out after tmux created the window: a blocking hook holds the
// command sequence until the client is killed, which drops the chained link.
func TestPlanChartTabSurvivingATimeoutIsLinked(t *testing.T) {
	rig := newPlanTmuxRig(t, "")
	rig.tmuxRun(t, "set-hook", "-g", "after-new-window", "run-shell 'sleep 12'")

	code, out := rig.chart(t)
	if code < http.StatusInternalServerError {
		t.Fatalf("chart over a stalled tmux: %d %v", code, out)
	}
	rig.tmuxRun(t, "set-hook", "-gu", "after-new-window")
	windows := rig.windows(t)
	if len(windows) != 2 || !strings.HasSuffix(windows[1], "=SHL-1") {
		t.Fatalf("windows = %q, want one surviving linked tab", windows)
	}
	code, out = rig.chart(t)
	id, _ := out["window_id"].(string)
	if code != http.StatusOK || out["created"] != false || windows[1] != id+"=SHL-1" {
		t.Fatalf("retry: %d %v, windows %q", code, out, windows)
	}
	if got := rig.windows(t); len(got) != 2 {
		t.Errorf("the retry opened a second tab: %q", got)
	}
}

func TestPlanChartFailedLinkLeavesNoTab(t *testing.T) {
	rig := newPlanTmuxRig(t, tmux.PlanIssueOption)
	before := rig.windows(t)
	code, out := rig.chart(t)
	if code != http.StatusInternalServerError {
		t.Fatalf("chart with a failing link: %d %v", code, out)
	}
	if after := rig.windows(t); len(after) != len(before) {
		t.Errorf("windows = %q, want the new one removed", after)
	}
}
