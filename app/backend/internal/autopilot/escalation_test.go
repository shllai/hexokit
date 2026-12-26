package autopilot

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func assertEscalationNote(t *testing.T, h *harness, res *StepResult, id, reason string) {
	t.Helper()
	found := false
	for _, esc := range res.Escalations {
		if esc.Item == id && strings.Contains(esc.Reason, reason) {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing %s escalation %q: %+v", id, reason, res)
	}
	count := 0
	for _, note := range h.attempt(id).Notes {
		if strings.HasPrefix(note.Text, "escalated: ") && strings.Contains(note.Text, reason) {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("%s has %d notes for %q", id, count, reason)
	}
}

func TestCompletionQueryFailuresEscalate(t *testing.T) {
	h := newHarness(t)
	repo := newRepo(t, "repo")
	h.queue("", Entry{ID: "a", Repo: repo.Dir, Task: "work"})
	h.attachBranch("a", "a-branch")
	h.run.fail("gh pr view", "lookup unavailable")
	e := newEngine(h.env)
	if e.plainAgentDone(context.Background(), h.state(), h.attempt("a")) {
		t.Fatal("failed query marked done")
	}
	assertEscalationNote(t, h, e.res, "a", "lookup unavailable")

	h.run.reply("gh pr view", `{"state":"OPEN"}`)
	h.run.fail("gh pr checks", "checks unavailable")
	if e.plainAgentDone(context.Background(), h.state(), h.attempt("a")) {
		t.Fatal("failed checks marked done")
	}
	assertEscalationNote(t, h, e.res, "a", "checks unavailable")
}

func TestStatusLookupFailureIsVisibleAndReadOnly(t *testing.T) {
	h := newHarness(t)
	repo := newRepo(t, "repo")
	h.queue("", Entry{ID: "a", Repo: repo.Dir, Task: "work"})
	h.shipped(1, "a")
	before, err := os.ReadFile(h.env.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	h.run.fail("gh pr view", "summary unavailable")
	res, err := Status(context.Background(), h.env)
	if err == nil || !strings.Contains(err.Error(), "a: completion summary PR lookup failed") || !strings.Contains(err.Error(), "summary unavailable") {
		t.Fatalf("result=%+v error=%v", res, err)
	}
	after, err := os.ReadFile(h.env.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("status wrote notes")
	}
}

type failingGitRunner struct {
	Runner
	prefix string
}

func (r failingGitRunner) Run(ctx context.Context, dir string, argv ...string) (string, error) {
	if strings.HasPrefix(strings.Join(argv, " "), r.prefix) {
		return "", &ExecError{Argv: argv, Stderr: "injected git failure", Err: errors.New("unavailable")}
	}
	return r.Runner.Run(ctx, dir, argv...)
}

func TestGitLookupFailuresStopSpawnAndEscalate(t *testing.T) {
	for _, prefix := range []string{"git merge-base --is-ancestor", "git diff --cached --quiet"} {
		t.Run(prefix, func(t *testing.T) {
			h := newHarness(t)
			repo := newRepo(t, "repo")
			repo.branch("dep-branch", "main", "dep.txt", "dependency")
			repo.pushBranch("dep-branch")
			h.queue("", Entry{ID: "child", Repo: repo.Dir, Task: "work", Plain: true, StackStrategy: StackStrategyCherryPick, NeedsCodeFrom: []string{"dep-branch"}})
			h.env.Run = failingGitRunner{Runner: h.run, prefix: prefix}
			res := h.step()
			assertEscalationNote(t, h, res, "child", "injected git failure")
			if hasAction(res, ActSpawned, "child") || h.attempt("child").Pane != "" {
				t.Fatal("lookup failure spawned child")
			}
		})
	}
}

func TestDefaultBranchFallbackReportsGitHubFailure(t *testing.T) {
	h := newHarness(t)
	repo := newRepo(t, "repo")
	h.queue("", Entry{ID: "a", Repo: repo.Dir, Task: "work"})
	_, _ = gitTry(repo.Dir, "symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	h.run.fail("gh repo view --json defaultBranchRef", "not authenticated")
	e := newEngine(h.env)
	if got := e.defaultBranch(context.Background(), repo.Dir, "a"); got != "main" {
		t.Fatalf("fallback=%q", got)
	}
	assertEscalationNote(t, h, e.res, "a", "not authenticated")
}
