package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"hexokit/internal/gridstore"
	"hexokit/internal/snapshot"
)

func newTestGridImportAPI(
	t *testing.T,
	captureFn func(ctx context.Context, server string) (*snapshot.Snapshot, error),
) http.Handler {
	t.Helper()
	muxDir, err := os.MkdirTemp("", "api-gmux-import-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(muxDir) })

	store := gridstore.NewStore(t.TempDir())
	muxMgr := gridstore.NewMuxManager(muxDir, "")
	router, srv := NewTestRouterWithRiffAndServer(
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		&mockSessionFetcher{},
		&mockTmuxOps{},
		nil,
		"test-host",
	)
	svc := gridstore.NewService(store, muxMgr, gridstore.ServiceOptions{
		Viewers: viewerLookupAdapter{reg: srv.HexomuxViewers()},
	})
	srv.SetGridService(svc)
	srv.gridImportCaptureFn = captureFn
	return router
}

func TestGridImportTmux_HappyPathAndAutoUnique(t *testing.T) {
	captured := 0
	router := newTestGridImportAPI(t, func(_ context.Context, server string) (*snapshot.Snapshot, error) {
		captured++
		return &snapshot.Snapshot{
			Server:            server,
			TakenAt:           time.Now().UTC(),
			ServerAgentPreset: "claude",
			SessionOrder:      []string{"dev"},
			Sessions: []snapshot.Session{
				{
					Name:  "dev",
					Color: "blue",
					Windows: []snapshot.Window{
						{
							ID:    "@1",
							Name:  "shell",
							Panes: []snapshot.Pane{{ID: "%1", Cwd: "/tmp/proj"}},
						},
					},
				},
			},
		}, nil
	})

	// First import without explicit slug -> normalized slug "legacy_dev"
	rec1 := doGridJSON(t, router, http.MethodPost, "/api/grid/import-tmux", map[string]any{
		"server": "Legacy_Dev",
	})
	if rec1.Code != http.StatusOK {
		t.Fatalf("first import = %d: %s", rec1.Code, rec1.Body.String())
	}
	var resp1 struct {
		Workspace gridstore.WorkspaceDoc `json:"workspace"`
		Host      gridstore.HostDoc      `json:"host"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &resp1); err != nil {
		t.Fatal(err)
	}
	if resp1.Workspace.Slug != "legacy_dev" || resp1.Workspace.Name != "Legacy_Dev" {
		t.Fatalf("unexpected workspace 1: %+v", resp1.Workspace)
	}
	if len(resp1.Workspace.TabOrder) != 1 || len(resp1.Host.WorkspaceOrder) != 1 {
		t.Fatalf("expected 1 tab and 1 workspace on host, got tabs=%d host_ws=%d",
			len(resp1.Workspace.TabOrder), len(resp1.Host.WorkspaceOrder))
	}

	// Second import omitting slug -> auto-uniqued to "legacy_dev-2"
	rec2 := doGridJSON(t, router, http.MethodPost, "/api/grid/import-tmux", map[string]any{
		"server": "Legacy_Dev",
	})
	if rec2.Code != http.StatusOK {
		t.Fatalf("second import = %d: %s", rec2.Code, rec2.Body.String())
	}
	var resp2 struct {
		Workspace gridstore.WorkspaceDoc `json:"workspace"`
		Host      gridstore.HostDoc      `json:"host"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if resp2.Workspace.Slug != "legacy_dev-2" {
		t.Fatalf("expected auto-uniqued slug legacy_dev-2, got %q", resp2.Workspace.Slug)
	}
	if len(resp2.Host.WorkspaceOrder) != 2 {
		t.Fatalf("expected 2 workspaces on host, got %d", len(resp2.Host.WorkspaceOrder))
	}
	if captured != 2 {
		t.Fatalf("expected 2 capture calls, got %d", captured)
	}
}

func TestGridImportTmux_ExplicitSlugConflict409(t *testing.T) {
	router := newTestGridImportAPI(t, func(_ context.Context, server string) (*snapshot.Snapshot, error) {
		return &snapshot.Snapshot{
			Server:  server,
			TakenAt: time.Now().UTC(),
			Sessions: []snapshot.Session{
				{
					Name:    "main",
					Windows: []snapshot.Window{{ID: "@1", Name: "sh", Panes: []snapshot.Pane{{ID: "%1", Cwd: "/tmp"}}}},
				},
			},
		}, nil
	})

	rec1 := doGridJSON(t, router, http.MethodPost, "/api/grid/import-tmux", map[string]any{
		"server": "alpha",
		"slug":   "custom-ws",
		"name":   "Custom WS",
	})
	if rec1.Code != http.StatusOK {
		t.Fatalf("initial import = %d: %s", rec1.Code, rec1.Body.String())
	}

	recDup := doGridJSON(t, router, http.MethodPost, "/api/grid/import-tmux", map[string]any{
		"server": "beta",
		"slug":   "custom-ws",
	})
	if recDup.Code != http.StatusConflict {
		t.Fatalf("expected 409 duplicate_slug, got %d: %s", recDup.Code, recDup.Body.String())
	}
	var errBody struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(recDup.Body.Bytes(), &errBody)
	if errBody.Code != "duplicate_slug" {
		t.Fatalf("expected code duplicate_slug, got %q", errBody.Code)
	}
}

func TestGridImportTmux_ValidationAndMissingServer(t *testing.T) {
	captureCalled := false
	router := newTestGridImportAPI(t, func(_ context.Context, server string) (*snapshot.Snapshot, error) {
		captureCalled = true
		return nil, fmt.Errorf("capture %s: no server running on /tmp/tmux-1000/%s", server, server)
	})

	// Invalid server name -> 400 before capture runs
	recBadServer := doGridJSON(t, router, http.MethodPost, "/api/grid/import-tmux", map[string]any{
		"server": "bad/server;name",
	})
	if recBadServer.Code != http.StatusBadRequest {
		t.Fatalf("invalid server = %d: %s", recBadServer.Code, recBadServer.Body.String())
	}
	if captureCalled {
		t.Fatal("capture should not be called on invalid server name")
	}

	// Invalid explicit slug -> 400 before capture runs
	recBadSlug := doGridJSON(t, router, http.MethodPost, "/api/grid/import-tmux", map[string]any{
		"server": "valid-srv",
		"slug":   "../evil",
	})
	if recBadSlug.Code != http.StatusBadRequest {
		t.Fatalf("invalid slug = %d: %s", recBadSlug.Code, recBadSlug.Body.String())
	}
	if captureCalled {
		t.Fatal("capture should not be called on invalid slug")
	}

	// Missing / dead tmux server -> 404
	recMissing := doGridJSON(t, router, http.MethodPost, "/api/grid/import-tmux", map[string]any{
		"server": "ghost-srv",
	})
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("missing server = %d: %s", recMissing.Code, recMissing.Body.String())
	}

	// Non-IsServerGone capture failure -> 502
	routerErr := newTestGridImportAPI(t, func(_ context.Context, _ string) (*snapshot.Snapshot, error) {
		return nil, errors.New("unexpected permission error")
	})
	recErr := doGridJSON(t, routerErr, http.MethodPost, "/api/grid/import-tmux", map[string]any{
		"server": "srv",
	})
	if recErr.Code != http.StatusBadGateway {
		t.Fatalf("capture error = %d: %s", recErr.Code, recErr.Body.String())
	}
}
