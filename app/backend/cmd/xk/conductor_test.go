package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"hexokit/internal/tmux"
)

func TestConductorHiddenDeprecatedAlias(t *testing.T) {
	root := newRootCmd()
	cmd := findSubcmd(t, root, "conductor")
	if !cmd.Hidden {
		t.Error("conductor command must be Hidden")
	}
	if !strings.Contains(cmd.Deprecated, "xk operator") {
		t.Errorf("conductor Deprecated = %q, want pointer to xk operator", cmd.Deprecated)
	}
	// Hidden command must be excluded from help-dump.
	doc := buildDump(root, "test")
	if _, ok := childByName(doc.Root, "conductor"); ok {
		t.Error("hidden deprecated conductor command leaked into help-dump")
	}
}

func TestConductorDelegatesToHostOperatorWithStderrWarning(t *testing.T) {
	s := stubHostOperatorSeams(t)

	var stdout, stderr bytes.Buffer
	root := newRootCmd()
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"conductor", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("xk conductor --json err = %v", err)
	}

	// Stderr must carry Cobra's deprecation warning pointing to xk operator.
	if !strings.Contains(stderr.String(), `Command "conductor" is deprecated`) ||
		!strings.Contains(stderr.String(), "xk operator") {
		t.Errorf("stderr = %q, want deprecation warning naming xk operator", stderr.String())
	}

	// Stdout must be strictly a single clean JSON receipt targeting rk-daemon/_rk-operator.
	var doc struct {
		OK     bool            `json:"ok"`
		Result operatorReceipt `json:"result"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &doc); err != nil {
		t.Fatalf("stdout not single JSON document: %v\nstdout=%q", err, stdout.String())
	}
	if !doc.OK || doc.Result.Server != hostOperatorTestServer || doc.Result.Window != "@5" || doc.Result.Pane != "%7" || !doc.Result.Created {
		t.Errorf("receipt = %+v", doc.Result)
	}
	if s.launchCalls != 1 || s.lastServer != hostOperatorTestServer {
		t.Errorf("launchCalls=%d server=%q, want Host Operator launch on %q", s.launchCalls, s.lastServer, hostOperatorTestServer)
	}
	// Must never touch _rk-conductor or stamp RoleConductor.
	if strings.Contains(stdout.String(), tmux.ConductorSessionName) {
		t.Errorf("stdout unexpectedly mentions %s: %q", tmux.ConductorSessionName, stdout.String())
	}

	// Human output also routes warning to stderr and Host Operator receipt to stdout.
	operatorFindHostFn = func(context.Context, string) (string, string, error) {
		return "@5", "%7", nil
	}
	stdout.Reset()
	stderr.Reset()
	root = newRootCmd()
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"conductor"})
	if err := root.Execute(); err != nil {
		t.Fatalf("xk conductor err = %v", err)
	}
	if !strings.Contains(stderr.String(), "deprecated") {
		t.Errorf("human stderr missing deprecation warning: %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "Host Operator already running: window @5, pane %7") {
		t.Errorf("human stdout = %q, want Host Operator receipt", stdout.String())
	}
}

func TestConductorStrayArgsExit2(t *testing.T) {
	stubHostOperatorSeams(t)
	var stdout, stderr bytes.Buffer
	root := newRootCmd()
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"conductor", "extra"})
	err := root.Execute()
	if err == nil || exitCode(err) != exitUsage {
		t.Fatalf("err = %v (exit %d), want exit 2", err, exitCode(err))
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty on usage error", stdout.String())
	}
}
