package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"hexokit/internal/hop"
	"hexokit/internal/operator"
)

type stubPlanHop struct {
	HopOps
	res hop.ListResult
	err error
}

func (s stubPlanHop) List(context.Context) (hop.ListResult, error) {
	return s.res, s.err
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPlanArtifactsServeHTMLAndMarkdown(t *testing.T) {
	rig := newPlanRig(t)
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "docs/wiki/host-operator-studies.html"), "<!doctype html><title>Study</title><h1>Option A</h1>")
	writeTestFile(t, filepath.Join(root, "docs/notes.md"), "# Design Notes\nHello")
	rig.srv.plans.operatorRoot = func(context.Context, string) (string, error) { return root, nil }

	// .html served directly
	req := httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/wiki/host-operator-studies.html", nil)
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("html status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("html Content-Type = %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "<h1>Option A</h1>") {
		t.Errorf("html body = %q", rec.Body.String())
	}

	// .md served via read-only viewer shell
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/notes.md", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("md status = %d", rec.Code)
	}
	if got := rec.Header().Get(presentFormatHeader); got != "markdown" {
		t.Errorf("X-Present-Format = %q, want markdown", got)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("md shell Content-Type = %q", ct)
	}

	// ?raw=1 escape hatch serves raw markdown bytes
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/notes.md?raw=1", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "# Design Notes") {
		t.Errorf("md raw = %d %q", rec.Code, rec.Body.String())
	}
}

func TestPlanArtifactsRepoQueryAndUnboundHop(t *testing.T) {
	rig := newPlanRig(t)
	// Unbound plan (no workspace bound to planSlug).
	delete(rig.tmux.bindings, "work")
	rig.srv.plans.operatorRoot = func(context.Context, string) (string, error) {
		t.Fatal("unbound plan must not query operatorRoot")
		return "", nil
	}

	defaultRepoRoot := t.TempDir()
	otherRepoRoot := t.TempDir()
	writeTestFile(t, filepath.Join(defaultRepoRoot, "docs/default.html"), "<p>default-repo</p>")
	writeTestFile(t, filepath.Join(otherRepoRoot, "docs/other.html"), "<p>other-repo</p>")

	rig.srv.hop = stubPlanHop{
		res: hop.ListResult{
			Status: hop.StatusReady,
			Repos: []hop.Repo{
				{Name: "hexokit", Path: defaultRepoRoot},
				{Name: "shll-cli", Path: otherRepoRoot},
			},
		},
	}

	// Falls back to policy.default_repo ("hexokit") even when unbound.
	req := httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/default.html", nil)
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "default-repo") {
		t.Fatalf("unbound default_repo: %d %q", rec.Code, rec.Body.String())
	}

	// ?repo= selects the named hop repo.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/other.html?repo=shll-cli", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "other-repo") {
		t.Fatalf("?repo=shll-cli: %d %q", rec.Code, rec.Body.String())
	}

	// Unbound plan with no matching hop repo returns 404.
	rig.srv.hop = planHop{}
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/default.html", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unresolved repo root = %d, want 404", rec.Code)
	}
}

func TestPlanArtifactsContainmentAndValidation(t *testing.T) {
	rig := newPlanRig(t)
	root := t.TempDir()
	outside := t.TempDir()
	secretPath := filepath.Join(outside, "secret.html")
	writeTestFile(t, secretPath, "<p>SECRET</p>")
	writeTestFile(t, filepath.Join(root, "docs/ok.html"), "<p>OK</p>")
	if err := os.Symlink(secretPath, filepath.Join(root, "docs/escape.html")); err != nil {
		t.Fatal(err)
	}
	rig.srv.plans.operatorRoot = func(context.Context, string) (string, error) { return root, nil }

	for _, tc := range []struct {
		name string
		path string
		want int
	}{
		{"invalid plan id", "/api/plans/a_b/artifacts/docs/ok.html", http.StatusBadRequest},
		{"repo slash", planPath + "/artifacts/docs/ok.html?repo=a/b", http.StatusBadRequest},
		{"repo backslash", planPath + "/artifacts/docs/ok.html?repo=a%5Cb", http.StatusBadRequest},
		{"repo dotdot", planPath + "/artifacts/docs/ok.html?repo=..", http.StatusBadRequest},
		{"repo dot", planPath + "/artifacts/docs/ok.html?repo=.", http.StatusBadRequest},
		{"repo control", planPath + "/artifacts/docs/ok.html?repo=a%00b", http.StatusBadRequest},
		{"source traversal", planPath + "/artifacts/docs/ok.html?source=../etc", http.StatusBadRequest},
		{"source slash", planPath + "/artifacts/docs/ok.html?source=SHL/82", http.StatusBadRequest},
		{"source backslash", planPath + "/artifacts/docs/ok.html?source=SHL%5C82", http.StatusBadRequest},
		{"source lowercase", planPath + "/artifacts/docs/ok.html?source=shl-82", http.StatusBadRequest},
		{"source control", planPath + "/artifacts/docs/ok.html?source=SHL-82%00", http.StatusBadRequest},
		{"source missing digits", planPath + "/artifacts/docs/ok.html?source=SHL-", http.StatusBadRequest},
		{"source leading digit", planPath + "/artifacts/docs/ok.html?source=1SHL-82", http.StatusBadRequest},
		{"missing file", planPath + "/artifacts/docs/missing.html", http.StatusNotFound},
		{"dotdot traversal", planPath + "/artifacts/../secret.html", http.StatusNotFound},
		{"encoded dotdot traversal", planPath + "/artifacts/%2e%2e/secret.html", http.StatusNotFound},
		{"control char in path", planPath + "/artifacts/docs/ok%0a.html", http.StatusNotFound},
		{"escaping symlink", planPath + "/artifacts/docs/escape.html", http.StatusNotFound},
		{"unknown plan", "/api/plans/ffffffffffff/artifacts/docs/ok.html", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			rig.router.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("%s: status = %d, want %d (body=%q)", tc.name, rec.Code, tc.want, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "SECRET") {
				t.Errorf("%s leaked outside file", tc.name)
			}
		})
	}
}

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func initTestGitRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, dir, "init", "-b", "main")
	writeTestFile(t, filepath.Join(dir, "docs/base.md"), "# Base\nfrom base checkout\n")
	runTestGit(t, dir, "add", ".")
	runTestGit(t, dir, "commit", "-m", "initial")
}

func TestPlanArtifactsSourceWorktreeResolution(t *testing.T) {
	rig := newPlanRig(t)
	rig.srv.plans.operatorAttempts = func() ([]operator.Attempt, error) { return nil, nil }

	parent := t.TempDir()
	root := filepath.Join(parent, "hexomux")
	initTestGitRepo(t, root)
	rig.srv.plans.operatorRoot = func(context.Context, string) (string, error) { return root, nil }

	wtDir := filepath.Join(parent, "hexomux.worktrees", "plan-shl-82")
	if err := os.MkdirAll(filepath.Dir(wtDir), 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, root, "worktree", "add", "-b", "plan-shl-82", wtDir)

	// Uncommitted research artifact only in the worktree, plus newer docs/base.md.
	writeTestFile(t, filepath.Join(wtDir, "bench/results/SUMMARY.md"), "# Bench Summary\nSHL-82 results\n")
	writeTestFile(t, filepath.Join(wtDir, "docs/base.md"), "# Base\nupdated in SHL-82 worktree\n")

	// Symlink inside the worktree escaping outside must still be rejected.
	outside := t.TempDir()
	secretPath := filepath.Join(outside, "secret.html")
	writeTestFile(t, secretPath, "<p>SECRET</p>")
	if err := os.Symlink(secretPath, filepath.Join(wtDir, "docs/escape.html")); err != nil {
		t.Fatal(err)
	}

	// Viewer shell for worktree-only markdown.
	req := httptest.NewRequest(http.MethodGet, planPath+"/artifacts/bench/results/SUMMARY.md?source=SHL-82", nil)
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("worktree md shell status = %d, body = %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get(presentFormatHeader); got != "markdown" {
		t.Errorf("X-Present-Format = %q, want markdown", got)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", ct)
	}

	// ?raw=1 serves raw markdown from worktree.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/bench/results/SUMMARY.md?source=SHL-82&raw=1", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "SHL-82 results") {
		t.Fatalf("worktree md raw = %d %q", rec.Code, rec.Body.String())
	}

	// Tier 1 (worktree) beats Tier 2 (base checkout) when ?source= matches.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/base.md?source=SHL-82&raw=1", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "updated in SHL-82 worktree") {
		t.Fatalf("worktree override = %d %q", rec.Code, rec.Body.String())
	}

	// Without ?source=, Tier 2 serves the base checkout.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/base.md?raw=1", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from base checkout") {
		t.Fatalf("base checkout = %d %q", rec.Code, rec.Body.String())
	}

	// Without ?source=, untracked worktree-only artifact is 404.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/bench/results/SUMMARY.md", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("worktree-only without source = %d, want 404", rec.Code)
	}

	// Escaping symlink inside the worktree must be rejected.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/escape.html?source=SHL-82", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "SECRET") {
		t.Fatalf("worktree escape = %d %q, want 404 without SECRET", rec.Code, rec.Body.String())
	}
}

func TestPlanArtifactsAttemptWorktreeAndCrossRepoRejection(t *testing.T) {
	rig := newPlanRig(t)
	parent := t.TempDir()

	repoA := filepath.Join(parent, "repo-a")
	initTestGitRepo(t, repoA)
	customWT := filepath.Join(parent, "custom-location", "wt-90")
	if err := os.MkdirAll(filepath.Dir(customWT), 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, repoA, "worktree", "add", "-b", "custom-branch-90", customWT)
	writeTestFile(t, filepath.Join(customWT, "docs/recorded.html"), "<p>from recorded attempt wt</p>")

	unrelatedDir := filepath.Join(parent, "unrelated")
	writeTestFile(t, filepath.Join(unrelatedDir, "docs/secret.html"), "<p>SECRET_UNRELATED</p>")

	repoB := filepath.Join(parent, "repo-b")
	initTestGitRepo(t, repoB)
	writeTestFile(t, filepath.Join(repoB, "docs/cross.html"), "<p>SECRET_CROSS_REPO</p>")

	rig.srv.plans.operatorRoot = func(context.Context, string) (string, error) { return repoA, nil }
	rig.srv.plans.operatorAttempts = func() ([]operator.Attempt, error) {
		return []operator.Attempt{
			{ID: operator.AttemptID("work", "SHL-90"), Workspace: "work", IssueKey: "SHL-90", Worktree: customWT},
			{ID: operator.AttemptID("work", "SHL-91"), Workspace: "work", IssueKey: "SHL-91", Worktree: unrelatedDir},
			{ID: operator.AttemptID("work", "SHL-92"), Workspace: "work", IssueKey: "SHL-92", Worktree: repoB},
		}, nil
	}

	// Real worktree of repoA recorded on Attempt is served.
	req := httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/recorded.html?source=SHL-90", nil)
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from recorded attempt wt") {
		t.Fatalf("recorded attempt wt = %d %q", rec.Code, rec.Body.String())
	}

	// Non-worktree directory recorded on Attempt is rejected.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/secret.html?source=SHL-91", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "SECRET_UNRELATED") {
		t.Fatalf("unrelated attempt dir = %d %q, want 404", rec.Code, rec.Body.String())
	}

	// Worktree belonging to a different repo is rejected.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/cross.html?source=SHL-92", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "SECRET_CROSS_REPO") {
		t.Fatalf("cross-repo attempt dir = %d %q, want 404", rec.Code, rec.Body.String())
	}
}

func TestPlanArtifactsGitRefFallbackAndMissOnlyFetch(t *testing.T) {
	rig := newPlanRig(t)
	rig.srv.plans.operatorAttempts = func() ([]operator.Attempt, error) { return nil, nil }

	parent := t.TempDir()
	bareOrigin := filepath.Join(parent, "origin.git")
	if err := os.MkdirAll(bareOrigin, 0o755); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, bareOrigin, "init", "--bare", "-b", "main")

	// Seed origin with v1 commit via a worker clone.
	worker := filepath.Join(parent, "worker")
	runTestGit(t, parent, "clone", bareOrigin, worker)
	writeTestFile(t, filepath.Join(worker, "docs/initial.md"), "# Initial\n")
	runTestGit(t, worker, "add", ".")
	runTestGit(t, worker, "commit", "-m", "v1")
	runTestGit(t, worker, "push", "-u", "origin", "main")

	// Base checkout stays frozen at v1 (never pulled).
	base := filepath.Join(parent, "base")
	runTestGit(t, parent, "clone", bareOrigin, base)
	runTestGit(t, base, "remote", "set-head", "origin", "main")
	rig.srv.plans.operatorRoot = func(context.Context, string) (string, error) { return base, nil }

	// Worker merges v2 to origin/main with md, excalidraw, html, pdf, and a git symlink.
	writeTestFile(t, filepath.Join(worker, "docs/protocol-v1.md"), "# Protocol v1\nMerged on origin/main\n")
	writeTestFile(t, filepath.Join(worker, "diagrams/arch.excalidraw"), `{"type":"excalidraw","elements":[]}`)
	writeTestFile(t, filepath.Join(worker, "docs/report.html"), "<!doctype html><h1>Merged HTML</h1>")
	writeTestFile(t, filepath.Join(worker, "docs/paper.pdf"), "%PDF-1.4\n%%EOF\n")
	if err := os.Symlink("../docs/initial.md", filepath.Join(worker, "docs/symlink.md")); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, worker, "add", ".")
	runTestGit(t, worker, "commit", "-m", "v2 merged artifacts")
	runTestGit(t, worker, "push", "origin", "main")

	// Fetch refs into base without pulling working tree — simulates stale base checkout with local origin/main.
	runTestGit(t, base, "fetch", "origin")

	// 1. .md renders viewer shell + X-Present-Format: markdown.
	req := httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/protocol-v1.md", nil)
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("git md shell = %d, body = %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get(presentFormatHeader); got != "markdown" {
		t.Errorf("X-Present-Format = %q, want markdown", got)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("git md shell Content-Type = %q, want text/html", ct)
	}

	// 2. .md?raw=1 serves raw bytes from origin/main.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/protocol-v1.md?raw=1", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Merged on origin/main") {
		t.Fatalf("git md raw = %d %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get(presentFormatHeader); got != "markdown" {
		t.Errorf("raw X-Present-Format = %q, want markdown", got)
	}

	// 3. .excalidraw renders viewer shell + X-Present-Format: excalidraw; ?raw=1 serves JSON.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/diagrams/arch.excalidraw", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get(presentFormatHeader) != "excalidraw" {
		t.Fatalf("git excalidraw shell = %d header=%q", rec.Code, rec.Header().Get(presentFormatHeader))
	}
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/diagrams/arch.excalidraw?raw=1", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"type":"excalidraw"`) {
		t.Fatalf("git excalidraw raw = %d %q", rec.Code, rec.Body.String())
	}

	// 4. Non-gated .html and .pdf serve raw bytes with proper Content-Type.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/report.html", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") || !strings.Contains(rec.Body.String(), "<h1>Merged HTML</h1>") {
		t.Fatalf("git html = %d ct=%q body=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if got := rec.Header().Get(presentFormatHeader); got != "" {
		t.Errorf("html X-Present-Format = %q, want empty", got)
	}

	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/paper.pdf", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/pdf") || !strings.HasPrefix(rec.Body.String(), "%PDF-1.4") {
		t.Fatalf("git pdf = %d ct=%q body=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	// 5. Git symlink (mode 120000) is rejected with 404.
	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/symlink.md?raw=1", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("git symlink = %d, want 404 (body=%q)", rec.Code, rec.Body.String())
	}

	// 6. Miss-only fetch heals freshly merged PRs when local origin/main is also stale.
	writeTestFile(t, filepath.Join(worker, "docs/fresh-merge.md"), "# Freshly Merged\nFetched on miss\n")
	runTestGit(t, worker, "add", "docs/fresh-merge.md")
	runTestGit(t, worker, "commit", "-m", "v3 fresh merge")
	runTestGit(t, worker, "push", "origin", "main")

	req = httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/fresh-merge.md?raw=1", nil)
	rec = httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Fetched on miss") {
		t.Fatalf("miss-only fetch = %d %q", rec.Code, rec.Body.String())
	}

	// Working tree of base checkout must remain untouched (v1).
	if _, err := os.Stat(filepath.Join(base, "docs/fresh-merge.md")); !os.IsNotExist(err) {
		t.Errorf("miss-only fetch mutated base working tree: stat err = %v", err)
	}
}

func TestPlanArtifactsGitHeadFallbackWithoutOrigin(t *testing.T) {
	rig := newPlanRig(t)
	rig.srv.plans.operatorAttempts = func() ([]operator.Attempt, error) { return nil, nil }

	root := filepath.Join(t.TempDir(), "local-repo")
	initTestGitRepo(t, root)
	writeTestFile(t, filepath.Join(root, "docs/head-only.md"), "# Committed in HEAD\n")
	runTestGit(t, root, "add", "docs/head-only.md")
	runTestGit(t, root, "commit", "-m", "add head-only")
	// Remove from working tree so Tier 2 misses and Tier 3 falls back to HEAD.
	if err := os.Remove(filepath.Join(root, "docs/head-only.md")); err != nil {
		t.Fatal(err)
	}
	rig.srv.plans.operatorRoot = func(context.Context, string) (string, error) { return root, nil }

	req := httptest.NewRequest(http.MethodGet, planPath+"/artifacts/docs/head-only.md?raw=1", nil)
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Committed in HEAD") {
		t.Fatalf("HEAD fallback = %d %q", rec.Code, rec.Body.String())
	}
}
