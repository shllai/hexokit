package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync"
	"testing"

	"hexokit/internal/gridstore"
)

func newTestGridAPI(t *testing.T) (http.Handler, *gridstore.Service, *gridstore.MuxManager) {
	t.Helper()
	muxDir, err := os.MkdirTemp("", "api-gmux-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(muxDir) })

	store := gridstore.NewStore(t.TempDir())
	muxMgr := gridstore.NewMuxManager(muxDir, "")
	router, srv := NewTestRouterWithRiffAndServer(slog.New(slog.NewTextHandler(io.Discard, nil)), &mockSessionFetcher{}, &mockTmuxOps{}, nil, "test-host")
	svc := gridstore.NewService(store, muxMgr, gridstore.ServiceOptions{
		Viewers: viewerLookupAdapter{reg: srv.HexomuxViewers()},
	})
	srv.SetGridService(svc)
	return router, svc, muxMgr
}

func doGridJSON(t *testing.T, router http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestGridAPI_CRUDConflictsIdempotencyMoveAndResolve(t *testing.T) {
	if _, err := exec.LookPath("hexomuxd"); err != nil {
		t.Skip("hexomuxd not on PATH (run via just test-backend)")
	}

	router, svc, muxMgr := newTestGridAPI(t)

	// 1. GET /api/grid/host starts empty
	rec := doGridJSON(t, router, http.MethodGet, "/api/grid/host", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/grid/host = %d: %s", rec.Code, rec.Body.String())
	}

	// 2. POST /api/grid/workspaces creates empty workspace (no hexomuxd started)
	rec = doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces", map[string]any{
		"expected_rev": 0,
		"op_id":        "ws-create-1",
		"slug":         "hexokit",
		"name":         "HexoKit",
		"ephemeral":    true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create ws = %d: %s", rec.Code, rec.Body.String())
	}
	var createWSResp struct {
		Host      gridstore.HostDoc      `json:"host"`
		Workspace gridstore.WorkspaceDoc `json:"workspace"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createWSResp); err != nil {
		t.Fatal(err)
	}
	wsID := createWSResp.Workspace.ID
	t.Cleanup(func() {
		muxMgr.StopForTest(wsID)
		_ = svc
	})

	// 3. Create Tab A (webview-only, zero hexomuxd) and Tab B (terminal)
	rec = doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/tabs", map[string]any{
		"expected_rev": 1,
		"op_id":        "tab-a-1",
		"title":        "web-tab",
		"surface": map[string]any{
			"kind":    "webview",
			"webview": map[string]any{"url": "https://example.com"},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create tab A = %d: %s", rec.Code, rec.Body.String())
	}
	var tabAResp struct {
		Workspace gridstore.WorkspaceDoc `json:"workspace"`
		Tab       gridstore.Tab          `json:"tab"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &tabAResp)
	tabAID := tabAResp.Tab.ID

	// Idempotent retry of tab A with expected_rev=1 replays cleanly (200)
	recReplay := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/tabs", map[string]any{
		"expected_rev": 1,
		"op_id":        "tab-a-1",
		"title":        "web-tab",
		"surface": map[string]any{
			"kind":    "webview",
			"webview": map[string]any{"url": "https://example.com"},
		},
	})
	if recReplay.Code != http.StatusOK {
		t.Fatalf("idempotent retry = %d: %s", recReplay.Code, recReplay.Body.String())
	}

	// Digest mismatch with same op_id -> 409 idempotency_conflict
	recMismatch := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/tabs", map[string]any{
		"expected_rev": 1,
		"op_id":        "tab-a-1",
		"title":        "different-title",
	})
	if recMismatch.Code != http.StatusConflict {
		t.Fatalf("expected 409 on digest mismatch, got %d: %s", recMismatch.Code, recMismatch.Body.String())
	}

	// Stale expected_rev -> 409 rev_conflict with current_rev & workspace
	recStale := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/tabs", map[string]any{
		"expected_rev": 1,
		"title":        "stale",
	})
	if recStale.Code != http.StatusConflict {
		t.Fatalf("expected 409 on stale rev, got %d: %s", recStale.Code, recStale.Body.String())
	}
	var conflictBody struct {
		Code       string                  `json:"code"`
		CurrentRev int64                   `json:"current_rev"`
		Workspace  *gridstore.WorkspaceDoc `json:"workspace"`
	}
	_ = json.Unmarshal(recStale.Body.Bytes(), &conflictBody)
	if conflictBody.Code != "rev_conflict" || conflictBody.CurrentRev != 2 || conflictBody.Workspace == nil {
		t.Fatalf("unexpected rev_conflict body: %+v", conflictBody)
	}

	// Create Tab B with terminal
	recB := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/hexokit/tabs", map[string]any{
		"expected_rev": 2,
		"title":        "term-tab",
		"surface": map[string]any{
			"kind": "terminal",
			"terminal": map[string]any{
				"cwd":  t.TempDir(),
				"argv": []string{"/bin/sh", "-c", "sleep 30"},
			},
		},
	})
	if recB.Code != http.StatusOK {
		t.Fatalf("create tab B = %d: %s", recB.Code, recB.Body.String())
	}
	var tabBResp struct {
		Workspace gridstore.WorkspaceDoc `json:"workspace"`
		Tab       gridstore.Tab          `json:"tab"`
	}
	_ = json.Unmarshal(recB.Body.Bytes(), &tabBResp)
	tabBID := tabBResp.Tab.ID
	termSfcID := gridstore.DFSSurfaces(tabBResp.Tab.Layout)[0]

	// Move terminal surface from Tab B -> Tab A via POST /surfaces/move
	recMove := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/surfaces/move", map[string]any{
		"expected_rev":  3,
		"surface_id":    termSfcID,
		"target_tab_id": tabAID,
	})
	if recMove.Code != http.StatusOK {
		t.Fatalf("move surface = %d: %s", recMove.Code, recMove.Body.String())
	}

	// GET /api/grid/workspaces/{wsId} reconciles moved terminal as live
	recGet := doGridJSON(t, router, http.MethodGet, "/api/grid/workspaces/hexokit", nil)
	if recGet.Code != http.StatusOK {
		t.Fatalf("GET workspace = %d: %s", recGet.Code, recGet.Body.String())
	}
	var reconciled gridstore.ReconciledWorkspace
	_ = json.Unmarshal(recGet.Body.Bytes(), &reconciled)
	if reconciled.Surfaces[termSfcID].Terminal == nil || reconciled.Surfaces[termSfcID].Terminal.State != gridstore.TerminalLive {
		t.Fatalf("expected live terminal after move, got %+v", reconciled.Surfaces[termSfcID])
	}

	// GET /api/grid/resolve?workspace=hexokit&tab=<tabAID>&fragment=tty
	recResolve := doGridJSON(t, router, http.MethodGet, "/api/grid/resolve?workspace=hexokit&tab="+tabAID+"&fragment=tty", nil)
	if recResolve.Code != http.StatusOK {
		t.Fatalf("GET /api/grid/resolve = %d: %s", recResolve.Code, recResolve.Body.String())
	}
	var resolved gridstore.ResolvedTarget
	_ = json.Unmarshal(recResolve.Body.Bytes(), &resolved)
	if resolved.SurfaceID != termSfcID {
		t.Fatalf("resolve returned surface %s, want %s", resolved.SurfaceID, termSfcID)
	}
	wantCanonPath := "/workspace/hexokit/" + tabAID + "#" + termSfcID
	if resolved.CanonicalPath != wantCanonPath {
		t.Fatalf("resolve CanonicalPath = %q, want %q", resolved.CanonicalPath, wantCanonPath)
	}

	// Close terminal with mode=terminate -> appears in GET /closed -> reopen
	recClose := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/surfaces/"+termSfcID+"/close", map[string]any{
		"expected_rev": 4,
		"mode":         "terminate",
	})
	if recClose.Code != http.StatusOK {
		t.Fatalf("close surface = %d: %s", recClose.Code, recClose.Body.String())
	}

	recClosed := doGridJSON(t, router, http.MethodGet, "/api/grid/workspaces/"+wsID+"/closed", nil)
	if recClosed.Code != http.StatusOK {
		t.Fatalf("GET closed = %d: %s", recClosed.Code, recClosed.Body.String())
	}
	var closedBody struct {
		Entries []gridstore.ClosedEntry `json:"entries"`
	}
	_ = json.Unmarshal(recClosed.Body.Bytes(), &closedBody)
	if len(closedBody.Entries) != 1 {
		t.Fatalf("expected 1 closed entry, got %+v", closedBody.Entries)
	}

	// Delete workspace (cleaning up any remaining daemon processes)
	recDel := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/delete", map[string]any{
		"expected_rev": 1,
		"force":        true,
	})
	if recDel.Code != http.StatusOK {
		t.Fatalf("delete workspace = %d: %s", recDel.Code, recDel.Body.String())
	}
	_ = tabBID
}

func TestGridAPI_ConcurrentLazyInitAndSlugCollision(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	router, srv := NewTestRouterWithRiffAndServer(slog.New(slog.NewTextHandler(io.Discard, nil)), &mockSessionFetcher{}, &mockTmuxOps{}, nil, "test-host")

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				rec := doGridJSON(t, router, http.MethodGet, "/api/grid/host", nil)
				if rec.Code != http.StatusOK {
					t.Errorf("concurrent GET /api/grid/host = %d", rec.Code)
				}
			} else {
				_ = srv.presetBindings()
			}
		}(i)
	}
	wg.Wait()

	// Create two workspaces and verify slug collision on POST /update returns 409.
	rec1 := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces", map[string]any{
		"expected_rev": 0, "slug": "alpha", "name": "Alpha",
	})
	if rec1.Code != http.StatusOK {
		t.Fatalf("create alpha = %d: %s", rec1.Code, rec1.Body.String())
	}
	rec2 := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces", map[string]any{
		"expected_rev": 1, "slug": "beta", "name": "Beta",
	})
	if rec2.Code != http.StatusOK {
		t.Fatalf("create beta = %d: %s", rec2.Code, rec2.Body.String())
	}
	var ws2Resp struct {
		Workspace gridstore.WorkspaceDoc `json:"workspace"`
	}
	_ = json.Unmarshal(rec2.Body.Bytes(), &ws2Resp)

	recCol := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+ws2Resp.Workspace.ID+"/update", map[string]any{
		"expected_rev": ws2Resp.Workspace.Rev,
		"slug":         "alpha",
	})
	if recCol.Code != http.StatusConflict {
		t.Fatalf("expected 409 on slug collision update, got %d: %s", recCol.Code, recCol.Body.String())
	}
}

func TestGridAPI_SurfaceUpdateAndSplitMove(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	router, _, _ := newTestGridAPI(t)

	// Create workspace
	recWS := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces", map[string]any{
		"expected_rev": 0,
		"slug":         "docs",
		"name":         "Docs",
	})
	if recWS.Code != http.StatusOK {
		t.Fatalf("create ws = %d: %s", recWS.Code, recWS.Body.String())
	}
	var wsResp struct {
		Workspace gridstore.WorkspaceDoc `json:"workspace"`
	}
	_ = json.Unmarshal(recWS.Body.Bytes(), &wsResp)
	wsID := wsResp.Workspace.ID

	// Create webview tab
	recTab := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/tabs", map[string]any{
		"expected_rev": wsResp.Workspace.Rev,
		"title":        "web",
		"surface": map[string]any{
			"kind":    "webview",
			"title":   "Home",
			"webview": map[string]any{"url": "https://example.com"},
		},
	})
	if recTab.Code != http.StatusOK {
		t.Fatalf("create tab = %d: %s", recTab.Code, recTab.Body.String())
	}
	var tabResp struct {
		Workspace gridstore.WorkspaceDoc `json:"workspace"`
		Tab       gridstore.Tab          `json:"tab"`
	}
	_ = json.Unmarshal(recTab.Body.Bytes(), &tabResp)
	tabID := tabResp.Tab.ID
	sfcWeb := gridstore.DFSSurfaces(tabResp.Tab.Layout)[0]

	// Add VS Code surface into same stack
	recCode := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/surfaces/add", map[string]any{
		"expected_rev": tabResp.Workspace.Rev,
		"tab_id":       tabID,
		"surface": map[string]any{
			"kind":   "vscode",
			"title":  "IDE",
			"vscode": map[string]any{"folder": "/tmp/a"},
		},
	})
	if recCode.Code != http.StatusOK {
		t.Fatalf("add vscode = %d: %s", recCode.Code, recCode.Body.String())
	}
	var codeResp struct {
		Workspace gridstore.WorkspaceDoc `json:"workspace"`
		Surface   gridstore.Surface      `json:"surface"`
	}
	_ = json.Unmarshal(recCode.Body.Bytes(), &codeResp)
	sfcCode := codeResp.Surface.ID

	// 1. Update webview title & URL
	recUpd := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/surfaces/"+sfcWeb+"/update", map[string]any{
		"expected_rev": codeResp.Workspace.Rev,
		"op_id":        "upd-web-1",
		"title":        "Docs Home",
		"webview_url":  "https://example.com/docs",
	})
	if recUpd.Code != http.StatusOK {
		t.Fatalf("update surface = %d: %s", recUpd.Code, recUpd.Body.String())
	}
	var updResp struct {
		Workspace        gridstore.WorkspaceDoc `json:"workspace"`
		IdempotentReplay bool                   `json:"idempotent_replay"`
	}
	_ = json.Unmarshal(recUpd.Body.Bytes(), &updResp)
	if updResp.IdempotentReplay {
		t.Fatal("first update should not be idempotent replay")
	}
	if updResp.Workspace.Surfaces[sfcWeb].Title != "Docs Home" {
		t.Fatalf("title = %q, want Docs Home", updResp.Workspace.Surfaces[sfcWeb].Title)
	}
	resID := updResp.Workspace.Surfaces[sfcWeb].ResourceID
	if updResp.Workspace.Resources[resID].Webview.URL != "https://example.com/docs" {
		t.Fatalf("webview url = %q", updResp.Workspace.Resources[resID].Webview.URL)
	}

	// Idempotent replay with same expected_rev & op_id -> 200 idempotent_replay: true
	recUpdReplay := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/surfaces/"+sfcWeb+"/update", map[string]any{
		"expected_rev": codeResp.Workspace.Rev,
		"op_id":        "upd-web-1",
		"title":        "Docs Home",
		"webview_url":  "https://example.com/docs",
	})
	if recUpdReplay.Code != http.StatusOK {
		t.Fatalf("idempotent replay = %d: %s", recUpdReplay.Code, recUpdReplay.Body.String())
	}
	var replayResp struct {
		IdempotentReplay bool `json:"idempotent_replay"`
	}
	_ = json.Unmarshal(recUpdReplay.Body.Bytes(), &replayResp)
	if !replayResp.IdempotentReplay {
		t.Fatal("expected idempotent_replay=true")
	}

	// Stale rev -> 409 rev_conflict
	recStale := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/surfaces/"+sfcWeb+"/update", map[string]any{
		"expected_rev": codeResp.Workspace.Rev,
		"title":        "Stale",
	})
	if recStale.Code != http.StatusConflict {
		t.Fatalf("expected 409 rev_conflict, got %d: %s", recStale.Code, recStale.Body.String())
	}

	// Invalid URL scheme -> 400
	recBadURL := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/surfaces/"+sfcWeb+"/update", map[string]any{
		"expected_rev": updResp.Workspace.Rev,
		"webview_url":  "javascript:alert(1)",
	})
	if recBadURL.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on javascript URL, got %d: %s", recBadURL.Code, recBadURL.Body.String())
	}

	// Wrong kind (webview_url on vscode surface) -> 400
	recWrongKind := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/surfaces/"+sfcCode+"/update", map[string]any{
		"expected_rev": updResp.Workspace.Rev,
		"webview_url":  "https://example.com",
	})
	if recWrongKind.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on kind mismatch, got %d: %s", recWrongKind.Code, recWrongKind.Body.String())
	}

	// Update vscode folder -> 200
	recVS := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/surfaces/"+sfcCode+"/update", map[string]any{
		"expected_rev":  updResp.Workspace.Rev,
		"vscode_folder": "/tmp/b",
	})
	if recVS.Code != http.StatusOK {
		t.Fatalf("update vscode = %d: %s", recVS.Code, recVS.Body.String())
	}
	var vsResp struct {
		Workspace gridstore.WorkspaceDoc `json:"workspace"`
	}
	_ = json.Unmarshal(recVS.Body.Bytes(), &vsResp)

	// Split-on-move HTTP endpoint splits sfcCode out of the shared stack horizontally
	recMoveSplit := doGridJSON(t, router, http.MethodPost, "/api/grid/workspaces/"+wsID+"/surfaces/move", map[string]any{
		"expected_rev":    vsResp.Workspace.Rev,
		"surface_id":      sfcCode,
		"target_tab_id":   tabID,
		"target_stack_id": tabResp.Tab.FocusedStackID,
		"split_dir":       "h",
		"split_after":     true,
		"split_ratio":     0.5,
	})
	if recMoveSplit.Code != http.StatusOK {
		t.Fatalf("split-on-move HTTP = %d: %s", recMoveSplit.Code, recMoveSplit.Body.String())
	}
	var moveResp struct {
		Workspace gridstore.WorkspaceDoc `json:"workspace"`
	}
	_ = json.Unmarshal(recMoveSplit.Body.Bytes(), &moveResp)
	if moveResp.Workspace.Tabs[tabID].Layout.Type != gridstore.LayoutSplit {
		t.Fatalf("expected split layout after move, got %+v", moveResp.Workspace.Tabs[tabID].Layout)
	}
}
