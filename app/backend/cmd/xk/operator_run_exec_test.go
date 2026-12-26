package main

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"hexokit/internal/autopilot"
	"hexokit/internal/mcp"
	"hexokit/internal/operator"
	"hexokit/internal/operatorloop"
	"hexokit/internal/riff"

	"github.com/spf13/cobra"
)

// runExecCmd drives `rk operator run-exec` with operatorloop.Exec stubbed.
func runExecCmd(t *testing.T, stub func(context.Context, operatorloop.ExecOptions) (operatorloop.ExecResult, error), args ...string) (string, string, error) {
	t.Helper()
	saved := operatorRunExecFn
	operatorRunExecFn = stub
	t.Cleanup(func() { operatorRunExecFn = saved })
	prevTmux := operatorOriginalTMUXFn
	operatorOriginalTMUXFn = func() string { return "" }
	t.Cleanup(func() { operatorOriginalTMUXFn = prevTmux })
	prevEnv := autopilotEnvFn
	autopilotEnvFn = func(cmd *cobra.Command, by string, dry bool) (autopilot.Env, error) {
		return autopilot.Env{StatePath: "test.yaml", DryRun: dry}, nil
	}
	t.Cleanup(func() { autopilotEnvFn = prevEnv })
	return runOperatorCLI(t, "", append([]string{"run-exec"}, args...)...)
}

const execTestRun = "20261112T101500-ab12"

func TestOperatorRunExecIsHidden(t *testing.T) {
	if !newOperatorRunExecCmd().Hidden {
		t.Fatal("run-exec must be hidden")
	}
	op, ok := childByName(buildDump(newRootCmd(), displayVersion()).Root, "operator")
	if !ok {
		t.Fatal("help-dump has no operator command")
	}
	if _, leaked := childByName(op, "run-exec"); leaked {
		t.Error("run-exec leaked into help-dump")
	}
	for _, row := range mcp.Table {
		if strings.HasPrefix(row.Path, "operator run-exec") {
			t.Errorf("run-exec must not be in the MCP table: %+v", row)
		}
	}
}

func TestOperatorRunExecPassesArgvAndMirrorsExit(t *testing.T) {
	var got operatorloop.ExecOptions
	stub := func(_ context.Context, o operatorloop.ExecOptions) (operatorloop.ExecResult, error) {
		got = o
		return operatorloop.ExecResult{ExitCode: 0, Outcome: "ok"}, nil
	}
	if _, _, err := runExecCmd(t, stub, "--server", "dev", "--run", execTestRun, "--", "sh", "-c", "claude -p"); err != nil {
		t.Fatal(err)
	}
	if got.Server != "dev" || got.RunID != execTestRun || len(got.Argv) != 3 || got.Argv[0] != "sh" || got.Argv[2] != "claude -p" {
		t.Fatalf("options = %+v", got)
	}
	if got.CanonicalOrigin == nil || got.PaneWindows == nil {
		t.Fatalf("expected CanonicalOrigin and PaneWindows callbacks wired, got %+v", got)
	}

	failing := func(context.Context, operatorloop.ExecOptions) (operatorloop.ExecResult, error) {
		return operatorloop.ExecResult{ExitCode: 7, Failed: true}, nil
	}
	_, _, err := runExecCmd(t, failing, "--server", "dev", "--run", execTestRun, "--", "false")
	if code := exitCode(err); code != 7 {
		t.Fatalf("exit code = %d (err %v), want the child's 7", code, err)
	}
}

func TestOperatorRunExecUsageErrors(t *testing.T) {
	stub := func(context.Context, operatorloop.ExecOptions) (operatorloop.ExecResult, error) {
		t.Fatal("exec must not run on a usage error")
		return operatorloop.ExecResult{}, nil
	}
	cases := map[string][]string{
		"no server":          {"--run", execTestRun, "--", "true"},
		"bad server":         {"--server", "a/b", "--run", execTestRun, "--", "true"},
		"bad run id":         {"--server", "dev", "--run", "../x", "--", "true"},
		"no launcher":        {"--server", "dev", "--run", execTestRun},
		"stream with argv":   {"--server", "dev", "--run", execTestRun, "--stream", "--", "true"},
		"stream bad role":    {"--server", "dev", "--run", execTestRun, "--stream", "--role", "-bad"},
		"stream bad preset":  {"--server", "dev", "--run", execTestRun, "--stream", "--preset", "a/b"},
		"stream bad approval": {"--server", "dev", "--run", execTestRun, "--stream", "--approval", "yolo"},
	}
	for name, args := range cases {
		_, _, err := runExecCmd(t, stub, args...)
		if exitCode(err) != 2 {
			t.Errorf("%s: exit code = %d (err %v), want 2", name, exitCode(err), err)
		}
	}
}

func TestOperatorRunExecStreamModePassesOptions(t *testing.T) {
	var got operatorloop.ExecOptions
	stub := func(_ context.Context, o operatorloop.ExecOptions) (operatorloop.ExecResult, error) {
		got = o
		return operatorloop.ExecResult{ExitCode: 0, Outcome: "ok"}, nil
	}
	_, _, err := runExecCmd(t, stub,
		"--server", "dev", "--run", execTestRun,
		"--stream", "--role", "fast", "--preset", "claude-default",
		"--cli", "claude", "--model", "claude-sonnet-4-6", "--effort", "low", "--approval", "plan",
	)
	if err != nil {
		t.Fatal(err)
	}
	if got.Stream == nil || len(got.Argv) != 0 {
		t.Fatalf("expected Stream options and empty Argv, got %+v", got)
	}
	want := riff.StreamOptions{
		Role:     "fast",
		Preset:   "claude-default",
		CLI:      "claude",
		Model:    "claude-sonnet-4-6",
		Effort:   "low",
		Approval: riff.ApprovalPlan,
	}
	if !reflect.DeepEqual(*got.Stream, want) {
		t.Fatalf("Stream = %+v, want %+v", *got.Stream, want)
	}
}

func TestOperatorRunExecOperationalError(t *testing.T) {
	stub := func(context.Context, operatorloop.ExecOptions) (operatorloop.ExecResult, error) {
		return operatorloop.ExecResult{}, errors.New("run record missing")
	}
	_, _, err := runExecCmd(t, stub, "--server", "dev", "--run", execTestRun, "--", "true")
	if exitCode(err) != 1 {
		t.Fatalf("exit code = %d (err %v), want 1", exitCode(err), err)
	}
}

func TestOperatorRunExecEnvironmentErrorReachesWrapper(t *testing.T) {
	previous := autopilotEnvFn
	autopilotEnvFn = func(*cobra.Command, string, bool) (autopilot.Env, error) {
		return autopilot.Env{}, errors.New("environment failed")
	}
	t.Cleanup(func() { autopilotEnvFn = previous })
	var got operatorloop.ExecOptions
	previousExec := operatorRunExecFn
	operatorRunExecFn = func(_ context.Context, opts operatorloop.ExecOptions) (operatorloop.ExecResult, error) {
		got = opts
		return operatorloop.ExecResult{}, nil
	}
	t.Cleanup(func() { operatorRunExecFn = previousExec })
	_, _, err := runOperatorCLI(t, "", "run-exec", "--server", "dev", "--run", execTestRun, "--", "true")
	if err != nil {
		t.Fatal(err)
	}
	if got.SetupError == nil || got.SetupError.Error() != "environment failed" || got.Pass != nil {
		t.Fatalf("options = %+v", got)
	}
}

func TestOperatorRunExecTriageOnlyAndHostScope(t *testing.T) {
	var got operatorloop.ExecOptions
	stub := func(_ context.Context, o operatorloop.ExecOptions) (operatorloop.ExecResult, error) {
		got = o
		return operatorloop.ExecResult{ExitCode: 0, Outcome: "ok"}, nil
	}
	if _, _, err := runExecCmd(t, stub, "--server", operator.HostScope, "--run", execTestRun, "--triage-only", "--stream", "--role", "fast"); err != nil {
		t.Fatal(err)
	}
	if !got.TriageOnly || got.Server != operator.HostScope {
		t.Fatalf("options = %+v, want TriageOnly=true Server=_rk-host", got)
	}
	if got.Pass != nil {
		t.Error("TriageOnly must leave opts.Pass nil")
	}
	if got.PaneWindows != nil {
		t.Error("_rk-host must leave opts.PaneWindows nil")
	}
}
