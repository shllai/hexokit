package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"hexokit/internal/hop"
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
		{"missing file", planPath + "/artifacts/docs/missing.html", http.StatusNotFound},
		{"dotdot traversal", planPath + "/artifacts/../secret.html", http.StatusNotFound},
		{"encoded dotdot traversal", planPath + "/artifacts/%2e%2e/secret.html", http.StatusNotFound},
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
