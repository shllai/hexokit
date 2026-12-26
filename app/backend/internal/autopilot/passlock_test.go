package autopilot

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	lockHelperEnv     = "AUTOPILOT_PASS_LOCK_HELPER"
	lockHelperTimeout = 30 * time.Second
)

func TestPassLockHolderProcess(t *testing.T) {
	path := os.Getenv(lockHelperEnv)
	if path == "" {
		t.Skip("helper process only")
	}
	if _, busy, err := acquirePassLock(path, "ws"); err != nil || busy {
		os.Exit(3)
	}
	os.Stdout.WriteString("locked\n")
	select {}
}

func holdPassLock(t *testing.T, h *harness) {
	t.Helper()
	release, busy, err := acquirePassLock(h.env.StatePath, h.env.Server)
	if err != nil || busy {
		t.Fatalf("fixture lock: busy=%v err=%v", busy, err)
	}
	t.Cleanup(release)
}

func TestPassLockPathIsPerWorkspaceBesideStateYAML(t *testing.T) {
	got, err := passLockPath("/state/operator/state.yaml", "work")
	if err != nil {
		t.Fatal(err)
	}
	if got != "/state/operator/pass-work.lock" {
		t.Fatalf("lock path = %q", got)
	}
	gotDef, err := passLockPath("/state/operator/state.yaml", "")
	if err != nil || gotDef != "/state/operator/pass-default.lock" {
		t.Fatalf("default lock path = %q, %v", gotDef, err)
	}
}

func TestBusyPassDoesNothing(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	h.shipped(1, "a")
	before, err := os.ReadFile(h.env.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	holdPassLock(t, h)
	h.run.reset()
	h.panes.panes = nil

	for name, verb := range map[string]func() (*StepResult, error){
		"step": func() (*StepResult, error) { return Step(context.Background(), h.env) },
		"stop": func() (*StepResult, error) { return Stop(context.Background(), h.env) },
	} {
		res, err := verb()
		if err != nil || res == nil || !res.Busy || len(res.Actions) != 0 || len(res.Escalations) != 0 {
			t.Fatalf("%s: res=%+v err=%v", name, res, err)
		}
	}
	after, err := os.ReadFile(h.env.StatePath)
	if err != nil || string(after) != string(before) {
		t.Fatalf("busy pass wrote state file (err %v)", err)
	}
	if len(h.run.calls) != 0 || len(h.spawn.reqs) != 0 {
		t.Fatalf("busy pass ran subprocesses: %q %+v", h.run.calls, h.spawn.reqs)
	}
}

func TestPassLockIsReleasedWhenThePassReturns(t *testing.T) {
	h := newHarness(t)
	if res := h.step(); res.Busy {
		t.Fatal("first pass busy")
	}
	if res := h.step(); res.Busy {
		t.Fatal("lock outlived pass")
	}
	write(t, h.env.StatePath, "attempts: [broken")
	if _, err := Step(context.Background(), h.env); err == nil {
		t.Fatal("expected pass to fail")
	}
	release, busy, err := acquirePassLock(h.env.StatePath, h.env.Server)
	if err != nil || busy {
		t.Fatalf("lock held after failed pass: busy=%v err=%v", busy, err)
	}
	release()
}

func TestPassLockIsPerWorkspaceOnSameStateYAML(t *testing.T) {
	h := newHarness(t)
	holdPassLock(t, h)
	other := h.env
	other.Server = "other-ws"
	res, err := Step(context.Background(), other)
	if err != nil || res.Busy {
		t.Fatalf("distinct workspace on same state.yaml was blocked: res=%+v err=%v", res, err)
	}
}

func TestDryRunAndReadsTakeNoPassLockQueueReportsBusy(t *testing.T) {
	h := newHarness(t)
	foo := newRepo(t, "foo")
	h.queue("", Entry{ID: "a", Repo: foo.Dir, Task: "a"})
	holdPassLock(t, h)
	dry := h.env
	dry.DryRun = true
	if res, err := Step(context.Background(), dry); err != nil || res.Busy {
		t.Fatalf("dry-run step: res=%+v err=%v", res, err)
	}
	if _, err := Status(context.Background(), h.env); err != nil {
		t.Fatalf("status: %v", err)
	}
	if _, err := Enqueue(context.Background(), h.env, []Entry{{ID: "b", Repo: foo.Dir, Task: "b"}}, QueueOptions{}, ""); !errors.Is(err, ErrQueueBusy) {
		t.Fatalf("queue error = %v, want busy", err)
	}
	if h.has("b") {
		t.Fatal("queue wrote while pass lock held")
	}
}

func TestPassLockIsReleasedOnProcessDeath(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "operator", "state.yaml")
	ctx, cancel := context.WithTimeout(context.Background(), lockHelperTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPassLockHolderProcess$")
	cmd.Env = append(os.Environ(), lockHelperEnv+"="+statePath)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "locked") {
		t.Fatalf("helper did not take lock: %q %v", line, err)
	}
	if _, busy, err := acquirePassLock(statePath, "ws"); err != nil || !busy {
		t.Fatalf("held lock was acquirable: busy=%v err=%v", busy, err)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	release, busy, err := acquirePassLock(statePath, "ws")
	if err != nil || busy {
		t.Fatalf("OS did not release lock of dead process: busy=%v err=%v", busy, err)
	}
	release()
}
