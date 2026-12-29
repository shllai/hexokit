import { afterEach, describe, expect, it, vi } from "vitest";
import {
  GridApiError,
  addGridSurface,
  attachGridResource,
  closeGridSurface,
  closeGridTab,
  createGridTab,
  createGridWorkspace,
  deleteGridWorkspace,
  fetchGridClosed,
  fetchGridHost,
  fetchGridWorkspace,
  importTmuxToGrid,
  moveGridSurface,
  reorderGridTabs,
  reorderGridWorkspaces,
  reopenGridClosed,
  resolveGridTarget,
  respawnGridResource,
  updateGridLayout,
  updateGridSurface,
  updateGridTab,
  updateGridWorkspace,
} from "./grid-client";

const originalFetch = globalThis.fetch;

afterEach(() => {
  globalThis.fetch = originalFetch;
  vi.restoreAllMocks();
});

function mockJsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

describe("grid-client", () => {
  it("attaches a fresh op_id on mutations when omitted and preserves explicit op_id", async () => {
    const fetchMock = vi.fn().mockImplementation(async () =>
      mockJsonResponse(200, {
        host: { schema_version: 1, rev: 1, updated_at: "", workspace_order: [], workspaces: {} },
        workspace: {
          schema_version: 1,
          rev: 1,
          updated_at: "",
          id: "ws_1",
          slug: "alpha",
          name: "Alpha",
          mux_id: "ws_1",
          tab_order: [],
          tabs: {},
          surfaces: {},
          resources: {},
        },
        idempotent_replay: false,
      }),
    );
    globalThis.fetch = fetchMock;

    await createGridWorkspace({ expected_rev: 0, slug: "alpha", name: "Alpha" });
    const firstCallInit = fetchMock.mock.calls[0]?.[1] as RequestInit;
    const firstPayload = JSON.parse(String(firstCallInit.body)) as { op_id?: string };
    expect(typeof firstPayload.op_id).toBe("string");
    expect(firstPayload.op_id!.length).toBeGreaterThan(0);

    await updateGridSurface("ws_1", "sfc_1", {
      expected_rev: 1,
      op_id: "explicit-op-1",
      webview_url: "https://example.com",
    });
    const secondCallUrl = fetchMock.mock.calls[1]?.[0];
    const secondPayload = JSON.parse(String((fetchMock.mock.calls[1]?.[1] as RequestInit).body)) as {
      op_id?: string;
    };
    expect(secondCallUrl).toBe("/api/grid/workspaces/ws_1/surfaces/sfc_1/update");
    expect(secondPayload.op_id).toBe("explicit-op-1");
  });

  it("parses structured 409 rev_conflict and 500 store_corrupt responses into GridApiError", async () => {
    const authoritativeWorkspace = {
      schema_version: 1,
      rev: 7,
      updated_at: "2026-12-27T00:00:00Z",
      id: "ws_1",
      slug: "alpha",
      name: "Alpha",
      mux_id: "ws_1",
      tab_order: [],
      tabs: {},
      surfaces: {},
      resources: {},
    };
    globalThis.fetch = vi
      .fn()
      .mockResolvedValueOnce(
        mockJsonResponse(409, {
          error: "rev mismatch",
          code: "rev_conflict",
          current_rev: 7,
          workspace: authoritativeWorkspace,
        }),
      )
      .mockResolvedValueOnce(
        mockJsonResponse(500, {
          error: "corrupt json",
          code: "store_corrupt",
          path: "/tmp/grid/workspaces/ws_1.json",
        }),
      );

    try {
      await updateGridLayout("ws_1", {
        expected_rev: 5,
        tab_id: "tab_1",
        action: "focus_stack",
        stack_id: "stk_1",
      });
      expect.unreachable("should throw GridApiError");
    } catch (err) {
      expect(err).toBeInstanceOf(GridApiError);
      const ge = err as GridApiError;
      expect(ge.status).toBe(409);
      expect(ge.code).toBe("rev_conflict");
      expect(ge.currentRev).toBe(7);
      expect(ge.workspace?.rev).toBe(7);
    }

    try {
      await fetchGridHost();
      expect.unreachable("should throw GridApiError");
    } catch (err) {
      expect(err).toBeInstanceOf(GridApiError);
      const ge = err as GridApiError;
      expect(ge.status).toBe(500);
      expect(ge.code).toBe("store_corrupt");
      expect(ge.path).toBe("/tmp/grid/workspaces/ws_1.json");
    }
  });

  it("wires every /api/grid/* endpoint path and method", async () => {
    const calls: Array<{ url: string; method: string }> = [];
    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      calls.push({ url, method: init?.method ?? "GET" });
      return mockJsonResponse(200, { entries: [] });
    });

    await fetchGridHost();
    await fetchGridWorkspace("alpha");
    await reorderGridWorkspaces({ expected_rev: 1, workspace_order: ["ws_1"] });
    await updateGridWorkspace("ws_1", { expected_rev: 1, name: "New" });
    await deleteGridWorkspace("ws_1", { expected_rev: 2, force: true });
    await createGridTab("ws_1", { expected_rev: 1, title: "t1" });
    await reorderGridTabs("ws_1", { expected_rev: 2, tab_order: ["tab_1"] });
    await updateGridTab("ws_1", "tab_1", { expected_rev: 2, title: "t2" });
    await closeGridTab("ws_1", "tab_1", { expected_rev: 3, mode: "detach" });
    await addGridSurface("ws_1", {
      expected_rev: 3,
      tab_id: "tab_1",
      surface: { kind: "webview", webview: { url: "/a" } },
    });
    await moveGridSurface("ws_1", {
      expected_rev: 4,
      surface_id: "sfc_1",
      target_tab_id: "tab_1",
      split_dir: "h",
      split_after: true,
    });
    await closeGridSurface("ws_1", "sfc_1", { expected_rev: 5, mode: "terminate" });
    await respawnGridResource("ws_1", "res_1", { expected_rev: 5 });
    await attachGridResource("ws_1", "res_1", { expected_rev: 5, tab_id: "tab_1" });
    await fetchGridClosed("ws_1");
    await reopenGridClosed("ws_1", "123", { expected_rev: 6 });
    await resolveGridTarget({ ref: "/alpha/tab_1#sfc_1" });
    await importTmuxToGrid({ server: "legacy-dev", slug: "legacy-dev" });

    expect(calls).toEqual([
      { url: "/api/grid/host", method: "GET" },
      { url: "/api/grid/workspaces/alpha", method: "GET" },
      { url: "/api/grid/workspaces/order", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/update", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/delete", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/tabs", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/tabs/order", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/tabs/tab_1/update", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/tabs/tab_1/close", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/surfaces/add", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/surfaces/move", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/surfaces/sfc_1/close", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/resources/res_1/respawn", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/resources/res_1/attach", method: "POST" },
      { url: "/api/grid/workspaces/ws_1/closed", method: "GET" },
      { url: "/api/grid/workspaces/ws_1/closed/123/reopen", method: "POST" },
      { url: "/api/grid/resolve?ref=%2Falpha%2Ftab_1%23sfc_1", method: "GET" },
      { url: "/api/grid/import-tmux", method: "POST" },
    ]);
  });

  it("importTmuxToGrid posts server/slug/name and surfaces 409 duplicate_slug", async () => {
    globalThis.fetch = vi
      .fn()
      .mockResolvedValueOnce(
        mockJsonResponse(200, {
          host: { schema_version: 1, rev: 1, updated_at: "", workspace_order: ["ws_1"], workspaces: {} },
          workspace: {
            schema_version: 1,
            rev: 1,
            updated_at: "",
            id: "ws_1",
            slug: "legacy",
            name: "Legacy",
            mux_id: "ws_1",
            tab_order: [],
            tabs: {},
            surfaces: {},
            resources: {},
          },
        }),
      )
      .mockResolvedValueOnce(
        mockJsonResponse(409, {
          error: "duplicate workspace slug",
          code: "duplicate_slug",
        }),
      );

    const ok = await importTmuxToGrid({ server: "legacy", slug: "legacy", name: "Legacy" });
    expect(ok.workspace.slug).toBe("legacy");

    await expect(importTmuxToGrid({ server: "legacy", slug: "legacy" })).rejects.toMatchObject({
      status: 409,
      code: "duplicate_slug",
    });
  });
});
