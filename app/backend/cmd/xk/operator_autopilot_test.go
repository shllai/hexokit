package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"

	"hexokit/internal/autopilot"
	"hexokit/internal/cron"
	"hexokit/internal/operator"

	"github.com/spf13/cobra"
)

type cliRunner struct {
	calls []string
}

func (r *cliRunner) Run(_ context.Context, dir string, argv ...string) (string, error) {
	r.calls = append(r.calls, strings.Join(argv, " "))
	if len(argv) >= 3 && argv[0] == "git" && argv[1] == "rev-parse" && argv[2] == "--show-toplevel" {
		return dir + "\n", nil
	}
	if len(argv) >= 2 && argv[0] == "git" && argv[1] == "ls-remote" {
		return "deadbeef\trefs/heads/eng-v2\n", nil
	}
	return "", &autopilot.ExecError{Argv: argv, Stderr: "unscripted in CLI test", Err: fmt.Errorf("exit status 1")}
}

type cliSpawner struct{}

func (cliSpawner) Spawn(context.Context, autopilot.SpawnRequest) (autopilot.SpawnResult, error) {
	return autopilot.SpawnResult{}, fmt.Errorf("no spawner in CLI test")
}

type cliPanes struct{}

func (*cliPanes) Snapshot(context.Context) (map[string]operator.PaneInfo, error) {
	return map[string]operator.PaneInfo{}, nil
}
func (*cliPanes) PID(context.Context, string) (int, error) { return 123, nil }

func autopilotSandbox(t *testing.T, setting string) (statePath string, runner *cliRunner) {
	t.Helper()
	statePath = operatorSandbox(t)
	operatorOriginalTMUXFn = func() string { return "/tmp/tmux-1000/default,123,0" }
	runner = &cliRunner{}
	panes := &cliPanes{}
	prevEnv, prevSetting := autopilotEnvFn, autopilotSettingsFn
	autopilotEnvFn = func(cmd *cobra.Command, by string, dry bool) (autopilot.Env, error) {
		server, path, err := operatorStateTarget(cmd)
		if err != nil {
			return autopilot.Env{}, err
		}
		return autopilot.Env{
			Server: server, StatePath: path, Run: runner, Panes: panes, Spawn: cliSpawner{},
			Session: func(context.Context, string) (string, error) { return "work", nil },
			DryRun:  dry,
		}, nil
	}
	autopilotSettingsFn = func() string { return setting }
	t.Cleanup(func() { autopilotEnvFn, autopilotSettingsFn = prevEnv, prevSetting })
	return statePath, runner
}

func autopilotCLI(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	out, _, err := runOperatorCLI(t, stdin, append([]string{"autopilot"}, args...)...)
	return out, err
}

func queueJSON(repos ...string) string {
	entries := make([]string, 0, len(repos))
	for i, r := range repos {
		entries = append(entries, fmt.Sprintf(`{"id":"q%d","repo":%q,"task":"work %d"}`, i+1, r, i+1))
	}
	return "[" + strings.Join(entries, ",") + "]"
}

func TestAutopilotQueueHumanOutputAndModeSource(t *testing.T) {
	cases := []struct {
		name, setting string
		args          []string
		want          string
	}{
		{"default", "", nil, "mode: cherry-pick-ladder (default)"},
		{"setting", "stacked-prs", nil, "mode: stacked-prs (setting)"},
		{"flag over setting", "stacked-prs", []string{"--mode", "merge-auto"}, "mode: merge-auto (flag)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path, _ := autopilotSandbox(t, c.setting)
			repo := t.TempDir()
			out, err := autopilotCLI(t, queueJSON(repo), append([]string{"queue"}, c.args...)...)
			if err != nil {
				t.Fatalf("queue: %v", err)
			}
			if !strings.Contains(out, c.want) || !strings.Contains(out, "queued q1") {
				t.Fatalf("output = %q", out)
			}
			st, err := operator.Load(path)
			if err != nil || len(st.Attempts) != 1 {
				t.Fatalf("state = %+v, %v", st, err)
			}
			if _, err := os.Stat(strings.TrimSuffix(path, ".yaml") + ".autopilot.yaml"); !os.IsNotExist(err) {
				t.Fatal("unexpected .autopilot.yaml created")
			}
		})
	}
}

func TestAutopilotQueueRejectsDependsOnPerD2(t *testing.T) {
	path, _ := autopilotSandbox(t, "")
	repo := t.TempDir()
	in := fmt.Sprintf(`[{"id":"a","repo":%q,"task":"a"},{"id":"b","repo":%q,"task":"b","depends_on":["a"]}]`, repo, repo)
	_, err := autopilotCLI(t, in, "queue")
	wantExit(t, err, 2, "Linear Plan Machine")
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatal("rejected depends_on wrote state.yaml")
	}
}

func TestAutopilotQueueUsageErrors(t *testing.T) {
	repo := t.TempDir()
	cases := []struct {
		name, setting, stdin string
		args                 []string
		want                 string
	}{
		{"invalid setting", "bogus", queueJSON(repo), nil, "cherry-pick-ladder, stacked-prs, merge-auto"},
		{"invalid flag", "", queueJSON(repo), []string{"--mode", "bogus"}, "invalid --mode"},
		{"not json", "", "not json", nil, "invalid queue entries"},
		{"empty queue", "", "[]", nil, "queue is empty"},
		{"relative repo", "", `[{"id":"a","repo":"rel","task":"a"}]`, nil, "absolute"},
		{"removed author flag", "", queueJSON(repo), []string{"--by", "robot"}, "unknown flag: --by"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path, _ := autopilotSandbox(t, c.setting)
			_, err := autopilotCLI(t, c.stdin, append([]string{"queue"}, c.args...)...)
			wantExit(t, err, 2, c.want)
			if _, statErr := os.Stat(path); statErr == nil {
				t.Fatal("a rejected queue wrote state.yaml")
			}
		})
	}
}

func TestAutopilotStepAndStopOnAnEmptyLedger(t *testing.T) {
	autopilotSandbox(t, "")
	out, err := autopilotCLI(t, "", "step")
	if err != nil || strings.TrimSpace(out) != "nothing to do" {
		t.Fatalf("step out = %q err %v", out, err)
	}
	out, err = autopilotCLI(t, "", "step", "--dry-run")
	if err != nil || strings.TrimSpace(out) != "dry-run: nothing to do" {
		t.Fatalf("dry-run out = %q err %v", out, err)
	}
	out, err = autopilotCLI(t, "", "stop", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		OK     bool                 `json:"ok"`
		Result autopilot.StepResult `json:"result"`
	}
	if err := json.Unmarshal([]byte(out), &env); err != nil || !env.OK || env.Result.Actions == nil || env.Result.Escalations == nil {
		t.Fatalf("stop envelope = %s (%v)", out, err)
	}
}

func TestAutopilotStatusAndPauseResumeRmStop(t *testing.T) {
	path, _ := autopilotSandbox(t, "")
	repo := t.TempDir()
	entries := fmt.Sprintf(`[{"id":"p1","repo":%q,"task":"bump deps","plain":true,"base":"eng-v2","paused":true},{"id":"p2","repo":%q,"task":"other","depends_on":[]}]`, repo, repo)
	if _, err := autopilotCLI(t, entries, "queue", "--mode", "merge-auto"); err != nil {
		t.Fatal(err)
	}
	out, err := autopilotCLI(t, "", "status")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "p1 · paused · merge-auto") || !strings.Contains(out, " · plain · base eng-v2") {
		t.Fatalf("status = %q", out)
	}
	if out, err := autopilotCLI(t, "", "stop"); err != nil || !strings.Contains(out, "paused p2") {
		t.Fatalf("stop = %q err %v", out, err)
	}
	if out, err := autopilotCLI(t, "", "rm", "p1"); err != nil || !strings.Contains(out, "removed p1") {
		t.Fatalf("rm = %q err %v", out, err)
	}
	st, err := operator.Load(path)
	if err != nil || len(st.Attempts) != 1 || st.Attempts[0].ID != "p2" {
		t.Fatalf("attempts = %+v, %v", st.Attempts, err)
	}
}

func TestAutopilotBusyPassExitsZeroAndDoesNothing(t *testing.T) {
	path, runner := autopilotSandbox(t, "")
	if _, err := autopilotCLI(t, queueJSON(t.TempDir()), "queue"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)

	lockPath := filepath.Join(filepath.Dir(path), "pass-default.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	runner.calls = nil
	for _, verb := range []string{"step", "stop"} {
		out, err := autopilotCLI(t, "", verb)
		if err != nil || !strings.Contains(out, "busy:") {
			t.Fatalf("%s out = %q err %v", verb, out, err)
		}
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) || len(runner.calls) != 0 {
		t.Fatalf("busy pass mutated state or ran subprocesses: %q", runner.calls)
	}
	_, err = autopilotCLI(t, `[{"id":"later","repo":"`+t.TempDir()+`","task":"x"}]`, "queue")
	wantExit(t, err, 1, "queue not written, retry")
}

func TestAutopilotHasSevenVerbsAndNoMerge(t *testing.T) {
	var names []string
	for _, c := range newOperatorAutopilotCmd().Commands() {
		names = append(names, c.Name())
	}
	sort.Strings(names)
	if got, want := strings.Join(names, ","), "pause,queue,resume,rm,status,step,stop"; got != want {
		t.Fatalf("autopilot verbs = %s, want %s", got, want)
	}
}

func TestAutopilotReportPlanDoneWritesCronEvent(t *testing.T) {
	operatorSandbox(t)
	operatorOriginalTMUXFn = func() string { return "/tmp/tmux-1000/default,123,0" }
	cmd := &cobra.Command{}
	env, err := autopilotEnvFn(cmd, operator.ByRun, false)
	if err != nil {
		t.Fatal(err)
	}
	ev := autopilot.PlanDone{ID: "plan-done:auth:42", Group: "auth", Items: 2, PRs: []string{"https://github.com/example/repo/pull/1"}}
	if err := env.ReportPlanDone(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	dir, err := cron.DefaultDir()
	if err != nil {
		t.Fatal(err)
	}
	path, err := cron.EventsPath(dir, env.Server)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cron.ReadEvents(path)
	if err != nil || len(got) != 1 || got[0].ID != ev.ID || got[0].Kind != cron.EventPlanDone {
		t.Fatalf("events = %+v, %v", got, err)
	}
}

func TestAutopilotHostStatusAndMutationWorkspaceGuards(t *testing.T) {
	t.Run("status without -L aggregates all workspaces even from rk-daemon or outside tmux", func(t *testing.T) {
		_, _ = autopilotSandbox(t, "")
		repo := t.TempDir()
		if _, err := autopilotCLI(t, fmt.Sprintf(`[{"id":"b1","repo":%q,"task":"beta"}]`, repo), "queue", "-L", "beta"); err != nil {
			t.Fatal(err)
		}
		if _, err := autopilotCLI(t, fmt.Sprintf(`[{"id":"a1","repo":%q,"task":"alpha"}]`, repo), "queue", "-L", "alpha"); err != nil {
			t.Fatal(err)
		}

		for _, tmuxVal := range []string{"", "/tmp/tmux-1000/rk-daemon,123,0"} {
			operatorOriginalTMUXFn = func() string { return tmuxVal }
			out, err := autopilotCLI(t, "", "status", "--json")
			if err != nil {
				t.Fatalf("status --json err = %v", err)
			}
			var doc struct {
				OK     bool                   `json:"ok"`
				Result autopilot.StatusResult `json:"result"`
			}
			if err := json.Unmarshal([]byte(out), &doc); err != nil || !doc.OK {
				t.Fatalf("envelope = %s (%v)", out, err)
			}
			if len(doc.Result.Items) != 2 || doc.Result.Items[0].Workspace != "alpha" || doc.Result.Items[1].Workspace != "beta" {
				t.Fatalf("items = %+v, want [alpha, beta]", doc.Result.Items)
			}
			human, err := autopilotCLI(t, "", "status")
			if err != nil || !strings.Contains(human, "[alpha]") || !strings.Contains(human, "[beta]") {
				t.Fatalf("human status = %q err=%v", human, err)
			}
		}
	})

	t.Run("mutating verbs refuse outside workspace, inside rk-daemon, and -L rk-daemon", func(t *testing.T) {
		path, _ := autopilotSandbox(t, "")
		if _, err := autopilotCLI(t, queueJSON(t.TempDir()), "queue", "-L", "work"); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(path)

		for _, tc := range []struct {
			name string
			tmux string
			args []string
		}{
			{"outside tmux step", "", []string{"step"}},
			{"inside rk-daemon step", "/tmp/tmux-1000/rk-daemon,123,0", []string{"step"}},
			{"inside rk-daemon stop", "/tmp/tmux-1000/rk-daemon,123,0", []string{"stop"}},
			{"inside rk-daemon pause", "/tmp/tmux-1000/rk-daemon,123,0", []string{"pause", "q1"}},
			{"inside rk-daemon resume", "/tmp/tmux-1000/rk-daemon,123,0", []string{"resume", "q1"}},
			{"inside rk-daemon rm", "/tmp/tmux-1000/rk-daemon,123,0", []string{"rm", "q1"}},
			{"explicit -L rk-daemon step", "", []string{"step", "-L", "rk-daemon"}},
			{"explicit -L rk-daemon queue", "", []string{"queue", "-L", "rk-daemon"}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				operatorOriginalTMUXFn = func() string { return tc.tmux }
				_, err := autopilotCLI(t, queueJSON(t.TempDir()), tc.args...)
				wantExit(t, err, 2, "workspace")
			})
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("refused mutating autopilot verb modified state.yaml")
		}
	})
}
