package autopilot

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"hexokit/internal/operator"
	"hexokit/internal/riff"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func gitTry(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitFile(t *testing.T, dir, file, content, msg string) string {
	t.Helper()
	write(t, filepath.Join(dir, file), content)
	runGit(t, dir, "add", file)
	runGit(t, dir, "commit", "-m", msg)
	return runGit(t, dir, "rev-parse", "HEAD")
}

type testRepo struct {
	Dir    string
	Origin string
	t      *testing.T
}

func newRepo(t *testing.T, name string) *testRepo {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	origin := filepath.Join(root, name+"-origin.git")
	dir := filepath.Join(root, name)
	runGit(t, root, "init", "--bare", "-b", "main", origin)
	runGit(t, root, "clone", origin, dir)
	runGit(t, dir, "checkout", "-b", "main")
	commitFile(t, dir, "shared.txt", "base\n", "initial")
	runGit(t, dir, "push", "-u", "origin", "main")
	return &testRepo{Dir: dir, Origin: origin, t: t}
}

func (r *testRepo) branch(name, from, file, content string) string {
	r.t.Helper()
	runGit(r.t, r.Dir, "branch", name, from)
	wt := filepath.Join(r.t.TempDir(), "bw")
	runGit(r.t, r.Dir, "worktree", "add", wt, name)
	sha := commitFile(r.t, wt, file, content, "work on "+name)
	runGit(r.t, r.Dir, "worktree", "remove", "--force", wt)
	return sha
}

func (r *testRepo) pushBranch(name string) { runGit(r.t, r.Dir, "push", "origin", name) }

type scriptRunner struct {
	mu       sync.Mutex
	calls    []string
	handlers []handler
	onRun    func(argv []string)
}

type handler struct {
	prefix string
	fn     func(dir string, argv []string) (string, error)
}

func (s *scriptRunner) on(prefix string, fn func(dir string, argv []string) (string, error)) {
	s.handlers = append([]handler{{prefix, fn}}, s.handlers...)
}

func (s *scriptRunner) reply(prefix, out string) {
	s.on(prefix, func(string, []string) (string, error) { return out, nil })
}

func (s *scriptRunner) fail(prefix, stderr string) {
	s.on(prefix, func(_ string, argv []string) (string, error) {
		return "", &ExecError{Argv: argv, Stderr: stderr, Err: fmt.Errorf("exit status 1")}
	})
}

func (s *scriptRunner) Run(ctx context.Context, dir string, argv ...string) (string, error) {
	line := strings.Join(argv, " ")
	s.mu.Lock()
	s.calls = append(s.calls, line)
	hook := s.onRun
	s.mu.Unlock()
	if hook != nil {
		hook(argv)
	}
	if argv[0] == "git" {
		return ExecRunner{}.Run(ctx, dir, argv...)
	}
	for _, h := range s.handlers {
		if strings.HasPrefix(line, h.prefix) {
			return h.fn(dir, argv)
		}
	}
	return "", &ExecError{Argv: argv, Stderr: "no scripted handler for " + line, Err: fmt.Errorf("exit status 127")}
}

func (s *scriptRunner) called(prefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (s *scriptRunner) reset() {
	s.mu.Lock()
	s.calls = nil
	s.mu.Unlock()
}

type simPR struct {
	Number int
	Branch string
	URL    string
	State  string
	Checks []checkRun
}

type ghSim struct {
	t   *testing.T
	prs map[int]*simPR
	run *scriptRunner
	nwo string
}

func newGHSim(t *testing.T, run *scriptRunner) *ghSim {
	g := &ghSim{t: t, prs: map[int]*simPR{}, run: run, nwo: "owner/name"}
	run.on("gh ", g.handle)
	return g
}

func (g *ghSim) add(number int, branch string) *simPR {
	pr := &simPR{Number: number, Branch: branch, URL: fmt.Sprintf("https://example.test/pull/%d", number), State: "OPEN"}
	g.prs[number] = pr
	return pr
}

func (g *ghSim) find(ref string) *simPR {
	if number, err := strconv.ParseUint(ref, 10, strconv.IntSize-1); err == nil {
		return g.prs[int(number)]
	}
	for _, p := range g.prs {
		if p.Branch == ref || p.URL == ref {
			return p
		}
	}
	return nil
}

func ghErr(argv []string, msg string) error {
	return &ExecError{Argv: argv, Stderr: msg, Err: fmt.Errorf("exit status 1")}
}

func (g *ghSim) handle(_ string, argv []string) (string, error) {
	args := argv[1:]
	switch {
	case len(args) >= 2 && args[0] == "repo" && args[1] == "view":
		for _, a := range args {
			if a == "nameWithOwner" {
				return g.nwo + "\n", nil
			}
		}
		return "main\n", nil
	case len(args) >= 3 && args[0] == "pr" && args[1] == "view":
		p := g.find(args[2])
		if p == nil {
			return "", ghErr(argv, "no pull requests found for "+args[2])
		}
		b, _ := json.Marshal(map[string]interface{}{"number": p.Number, "url": p.URL, "state": p.State, "headRefName": p.Branch})
		return string(b), nil
	case len(args) >= 3 && args[0] == "pr" && args[1] == "checks":
		p := g.find(args[2])
		if p == nil {
			return "", ghErr(argv, "no pull requests found")
		}
		if len(p.Checks) == 0 {
			return "", ghErr(argv, "no required checks reported on the 'x' branch")
		}
		b, _ := json.Marshal(p.Checks)
		for _, c := range p.Checks {
			if c.State != "SUCCESS" {
				return string(b), ghErr(argv, "")
			}
		}
		return string(b), nil
	}
	return "", ghErr(argv, "unscripted gh call")
}

type fakePanes struct {
	mu    sync.Mutex
	panes map[string]operator.PaneInfo
}

func (f *fakePanes) Snapshot(context.Context) (map[string]operator.PaneInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]operator.PaneInfo{}
	for k, v := range f.panes {
		out[k] = v
	}
	return out, nil
}

func (f *fakePanes) PID(context.Context, string) (int, error) { return 123, nil }

type fakeSpawner struct {
	t         *testing.T
	root      string
	reqs      []SpawnRequest
	n         int
	failWith  error
	initFails bool
	during    func()
}

func initFailure(path string) error {
	return &riff.WtCreateError{
		Code: 7, Message: "init script exited with status 1",
		Kept: &riff.KeptWorktree{Path: path, Name: filepath.Base(path), Init: "failed"},
	}
}

func newFakeSpawner(t *testing.T) *fakeSpawner {
	return &fakeSpawner{t: t, root: t.TempDir()}
}

func (f *fakeSpawner) Spawn(ctx context.Context, req SpawnRequest) (SpawnResult, error) {
	f.reqs = append(f.reqs, req)
	f.n++
	if f.failWith != nil {
		return SpawnResult{}, f.failWith
	}
	if f.during != nil {
		f.during()
	}
	path := req.ExistingWorktree
	branch, baseSHA := req.CheckoutBranch, ""
	if path == "" {
		path = filepath.Join(f.root, fmt.Sprintf("%s-%d", req.WorktreeName, f.n))
		switch {
		case req.CheckoutBranch != "":
			runGit(f.t, req.Repo, "worktree", "add", path, req.CheckoutBranch)
			if f.initFails {
				return SpawnResult{}, initFailure(path)
			}
		default:
			if req.BaseRef == "" {
				f.t.Fatalf("a new worktree needs a BaseRef: %+v", req)
			}
			if out, err := gitTry(req.Repo, "fetch", "origin"); err != nil {
				return SpawnResult{}, &riff.WtCreateError{Code: 3, Message: "Failed to fetch remote 'origin': " + out}
			}
			sha, err := gitTry(req.Repo, "rev-parse", "--verify", "-q", req.BaseRef+"^{commit}")
			if err != nil {
				return SpawnResult{}, &riff.WtCreateError{Code: 2, Message: "Invalid --base ref: " + req.BaseRef}
			}
			baseSHA = sha
			branch = req.WorktreeName
			if req.NewBranch != "" {
				branch = req.NewBranch
			}
			runGit(f.t, req.Repo, "-c", "branch.autoSetupMerge=false", "worktree", "add", "-b", branch, path, req.BaseRef)
			if f.initFails {
				return SpawnResult{}, initFailure(path)
			}
		}
		if req.Prepare != nil {
			if err := req.Prepare(ctx, path); err != nil {
				runGit(f.t, req.Repo, "worktree", "remove", "--force", path)
				return SpawnResult{}, err
			}
		}
	}
	branch, err := openedBranch(ctx, ExecRunner{}, req, riff.OpenedWindow{WorktreePath: path, Branch: branch})
	if err != nil {
		f.t.Fatalf("branch of %s: %v", path, err)
	}
	res := SpawnResult{PaneID: fmt.Sprintf("%%%d", 100+f.n), Session: req.Session, WorktreePath: path, Branch: branch, BaseSHA: baseSHA}
	if req.Opened != nil {
		if err := req.Opened(res); err != nil {
			return res, err
		}
	}
	return res, nil
}

type harness struct {
	t     *testing.T
	env   Env
	run   *scriptRunner
	gh    *ghSim
	panes *fakePanes
	spawn *fakeSpawner
	clock time.Time
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	prev, prevPreset := resolveAgentFn, resolvePresetFn
	resolveAgentFn = func(context.Context, string, string, string) (riff.ResolvedAgent, error) {
		return riff.ResolvedAgent{Launcher: "claude", SkillPrefix: "/"}, nil
	}
	resolvePresetFn = func(context.Context, string, string, string, string) string { return "" }
	t.Cleanup(func() { resolveAgentFn, resolvePresetFn = prev, prevPreset })

	run := &scriptRunner{}
	h := &harness{t: t, run: run, panes: &fakePanes{panes: map[string]operator.PaneInfo{}}, spawn: newFakeSpawner(t), clock: time.Now()}
	h.gh = newGHSim(t, run)
	run.on("fab resolve --folder", func(_ string, argv []string) (string, error) {
		return "260101-" + argv[3] + "-folder\n", nil
	})
	run.reply("fab status set-base-branch", "")
	run.reply("fab change switch", "")
	h.env = Env{
		Server:    "autopilot-test-none",
		StatePath: filepath.Join(t.TempDir(), "operator", "state.yaml"),
		Run:       run, Spawn: h.spawn, Panes: h.panes,
		Session: func(context.Context, string) (string, error) { return "work", nil },
		Now:     func() time.Time { return h.clock },
	}
	return h
}

func (h *harness) state() *operator.State {
	h.t.Helper()
	st, err := operator.Load(h.env.StatePath)
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

func (h *harness) attempt(id string) operator.Attempt {
	h.t.Helper()
	st := h.state()
	i := operator.IndexOfAttempt(st.Attempts, id)
	if i < 0 {
		h.t.Fatalf("no attempt %s in %v", id, attemptIDs(st.Attempts))
	}
	return st.Attempts[i]
}

func (h *harness) has(id string) bool {
	return operator.IndexOfAttempt(h.state().Attempts, id) >= 0
}

func attemptIDs(items []operator.Attempt) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

func (h *harness) queue(mode string, entries ...Entry) QueueReceipt {
	h.t.Helper()
	rec, err := enqueue(context.Background(), h.env, entries, QueueOptions{Mode: mode}, "", false)
	if err != nil {
		h.t.Fatalf("Enqueue: %v", err)
	}
	return rec
}

func (h *harness) step() *StepResult {
	h.t.Helper()
	res, err := Step(context.Background(), h.env)
	if err != nil {
		h.t.Fatalf("Step: %v", err)
	}
	return res
}

func (h *harness) livePanes() {
	h.t.Helper()
	for _, a := range h.state().Attempts {
		if a.Pane != "" {
			h.panes.panes[a.Pane] = operator.PaneInfo{PaneID: a.Pane}
		}
	}
}

func (h *harness) setDone(id string) {
	h.t.Helper()
	e := newEngine(h.env)
	now := time.Now().UTC().Format(time.RFC3339)
	if err := e.patch(id, func(a *operator.Attempt) { a.DoneAt = &now }); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) attachBranch(id, branch string) {
	h.t.Helper()
	h.panes.panes["%900"] = operator.PaneInfo{PaneID: "%900"}
	if err := operator.Mutate(h.env.StatePath, func(st *operator.State) error {
		idx := operator.IndexOfAttempt(st.Attempts, id)
		if idx < 0 {
			return operator.ErrNoWrite
		}
		a := &st.Attempts[idx]
		a.Branch = branch
		a.Pane = "%900"
		if a.Change != "" {
			st.BranchMap[a.Change] = operator.BranchMapEntry{
				Branch: branch, Repo: a.Repo, Workspace: a.Workspace,
			}
		}
		return nil
	}); err != nil {
		h.t.Fatal(err)
	}
}

func hasEscalation(res *StepResult, substr string) bool {
	for _, e := range res.Escalations {
		if strings.Contains(e.Reason, substr) {
			return true
		}
	}
	return false
}

func hasAction(res *StepResult, kind, item string) bool {
	for _, a := range res.Actions {
		if a.Kind == kind && (item == "" || a.Item == item) {
			return true
		}
	}
	return false
}

func (h *harness) shipped(first int, names ...string) []*simPR {
	h.t.Helper()
	var prs []*simPR
	for i, n := range names {
		h.setDone(n)
		h.attachBranch(n, n+"-branch")
		prs = append(prs, h.gh.add(first+i, n+"-branch"))
	}
	return prs
}

func (h *harness) stateOf(a operator.Attempt) QueueStatus {
	h.t.Helper()
	e := newEngine(h.env)
	e.readOnly = true
	st, f, err := e.observe(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return deriveQueue(f, st.Attempts[operator.IndexOfAttempt(st.Attempts, a.ID)])
}

func (h *harness) decideFor(id string) (*engine, Decision) {
	h.t.Helper()
	e := newEngine(h.env)
	st, f, err := e.observe(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	for _, d := range decide(st, f, h.env.workspace()) {
		if d.Item == id {
			return e, d
		}
	}
	h.t.Fatalf("no decision for %s", id)
	return nil, Decision{}
}
