import { act, renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { ToastProvider } from "@/components/toast";
import type { ReconciledHost, ReconciledWorkspace, WorkspaceDoc } from "@/types/grid";
import { GridWorkspaceProvider, useGridWorkspace } from "./grid-workspace-context";

const originalFetch = globalThis.fetch;

function makeWorkspaceDoc(rev: number, title = "Tab 1"): WorkspaceDoc {
  return {
    schema_version: 1,
    rev,
    updated_at: "2026-12-27T00:00:00Z",
    id: "ws_1",
    slug: "alpha",
    name: "Alpha",
    mux_id: "ws_1",
    tab_order: ["tab_1"],
    tabs: {
      tab_1: {
        id: "tab_1",
        title,
        focused_stack_id: "stk_1",
        layout: {
          type: "stack",
          id: "stk_1",
          active_surface_id: "sfc_1",
          surface_ids: ["sfc_1"],
        },
      },
    },
    surfaces: {
      sfc_1: { id: "sfc_1", kind: "webview", resource_id: "res_1", title: "Web" },
    },
    resources: {
      res_1: { id: "res_1", kind: "webview", webview: { url: "https://example.com" } },
    },
  };
}

const sampleHost: ReconciledHost = {
  store_state: "ok",
  host: {
    schema_version: 1,
    rev: 1,
    updated_at: "2026-12-27T00:00:00Z",
    workspace_order: ["ws_1"],
    workspaces: { ws_1: { id: "ws_1", slug: "alpha", name: "Alpha", mux_id: "ws_1" } },
  },
  workspaces: [
    {
      id: "ws_1",
      slug: "alpha",
      name: "Alpha",
      mux_id: "ws_1",
      store_state: "ok",
      rev: 1,
      tab_count: 1,
      mux_running: false,
    },
  ],
};

function makeReconciled(ws: WorkspaceDoc): ReconciledWorkspace {
  return {
    store_state: "ok",
    workspace: ws,
    surfaces: {
      sfc_1: { ...ws.surfaces.sfc_1, state: "ready" },
    },
    daemons: {},
  };
}

function jsonResp(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

afterEach(() => {
  globalThis.fetch = originalFetch;
  vi.restoreAllMocks();
});

describe("grid-workspace-context", () => {
  it("serializes queued mutations and adopts authoritative 409 rev_conflict workspace", async () => {
    let serverRev = 1;
    let serverTitle = "Tab 1";
    const expectedRevsSeen: number[] = [];

    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/grid/host") {
        return jsonResp(200, sampleHost);
      }
      if (url === "/api/grid/workspaces/alpha" || url === "/api/grid/workspaces/ws_1") {
        return jsonResp(200, makeReconciled(makeWorkspaceDoc(serverRev, serverTitle)));
      }
      if (url === "/api/grid/workspaces/ws_1/closed") {
        return jsonResp(200, { entries: [] });
      }
      if (url === "/api/grid/workspaces/ws_1/tabs/tab_1/update" && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as { expected_rev: number; title: string };
        expectedRevsSeen.push(body.expected_rev);
        if (body.title === "conflict") {
          serverRev = 9;
          serverTitle = "External Title";
          const authDoc = makeWorkspaceDoc(9, "External Title");
          return jsonResp(409, {
            error: "rev conflict",
            code: "rev_conflict",
            current_rev: 9,
            workspace: authDoc,
          });
        }
        serverRev += 1;
        serverTitle = body.title;
        return jsonResp(200, {
          workspace: makeWorkspaceDoc(serverRev, body.title),
          idempotent_replay: false,
        });
      }
      return jsonResp(404, { error: "not found" });
    });

    const wrapper = ({ children }: { children: ReactNode }) => (
      <ToastProvider>
        <GridWorkspaceProvider workspaceParam="alpha" tabParam="tab_1">
          {children}
        </GridWorkspaceProvider>
      </ToastProvider>
    );

    const { result } = renderHook(() => useGridWorkspace(), { wrapper });

    await waitFor(() => {
      expect(result.current.workspace?.rev).toBe(1);
    });

    // Fire two rapid mutations sequentially through the serialized queue -> rev 1 then rev 2.
    await act(async () => {
      await Promise.all([
        result.current.updateTab("tab_1", { title: "First" }),
        result.current.updateTab("tab_1", { title: "Second" }),
      ]);
    });
    expect(expectedRevsSeen).toEqual([1, 2]);
    expect(result.current.workspace?.rev).toBe(3);

    // Trigger 409 rev_conflict -> adopts authoritative rev 9 without overwriting external writer.
    await act(async () => {
      const ok = await result.current.updateTab("tab_1", { title: "conflict" });
      expect(ok).toBe(false);
    });
    await waitFor(() => {
      expect(result.current.workspace?.rev).toBe(9);
    });
    expect(result.current.workspace?.tabs.tab_1.title).toBe("External Title");
  });

  it("surfaces store_corrupt without mutating and keeps maximize ephemeral", async () => {
    globalThis.fetch = vi.fn().mockImplementation(async (url: string) => {
      if (url === "/api/grid/host") {
        return jsonResp(200, sampleHost);
      }
      if (url === "/api/grid/workspaces/alpha") {
        return jsonResp(200, {
          store_state: "corrupt",
          error: "invalid json at line 1",
          path: "/tmp/grid/workspaces/ws_1.json",
        });
      }
      return jsonResp(200, { entries: [] });
    });

    const wrapper = ({ children }: { children: ReactNode }) => (
      <ToastProvider>
        <GridWorkspaceProvider workspaceParam="alpha">{children}</GridWorkspaceProvider>
      </ToastProvider>
    );

    const { result } = renderHook(() => useGridWorkspace(), { wrapper });
    await waitFor(() => {
      expect(result.current.workspaceError?.corrupt).toBe(true);
    });
    expect(result.current.workspaceError?.path).toBe("/tmp/grid/workspaces/ws_1.json");

    act(() => {
      result.current.setMaximizedStackId("stk_1");
    });
    expect(result.current.maximizedStackId).toBe("stk_1");
    act(() => {
      result.current.setMaximizedStackId(null);
    });
    expect(result.current.maximizedStackId).toBeNull();
  });

  it("returns created Surface from attachResource and terminates detached resources on populated and 0-tab workspaces", async () => {
    const emptyWs: WorkspaceDoc = {
      schema_version: 1,
      rev: 4,
      updated_at: "2026-12-27T00:00:00Z",
      id: "ws_1",
      slug: "alpha",
      name: "Alpha",
      mux_id: "ws_1",
      tab_order: [],
      tabs: {},
      surfaces: {},
      resources: {
        res_detached: {
          id: "res_detached",
          kind: "terminal",
          terminal: { mux_id: "ws_1", terminal_id: 5, last_incarnation: 1 },
        },
      },
    };
    let doc = emptyWs;
    const postCalls: string[] = [];

    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/grid/host") return jsonResp(200, sampleHost);
      if (url === "/api/grid/workspaces/alpha" || url === "/api/grid/workspaces/ws_1") {
        return jsonResp(200, { store_state: "ok", workspace: doc, surfaces: {}, daemons: {} });
      }
      if (url === "/api/grid/workspaces/ws_1/closed") {
        return jsonResp(200, { entries: [] });
      }
      if (init?.method === "POST") {
        postCalls.push(url);
        doc = { ...doc, rev: doc.rev + 1 };
        if (url === "/api/grid/workspaces/ws_1/tabs") {
          return jsonResp(200, {
            workspace: doc,
            tab: { id: "tab_temp", title: "Cleanup", layout: null },
            idempotent_replay: false,
          });
        }
        if (url === "/api/grid/workspaces/ws_1/resources/res_detached/attach") {
          return jsonResp(200, {
            workspace: doc,
            surface: { id: "sfc_attached", kind: "terminal", resource_id: "res_detached" },
            idempotent_replay: false,
          });
        }
        return jsonResp(200, { workspace: doc, idempotent_replay: false });
      }
      return jsonResp(404, {});
    });

    const wrapper = ({ children }: { children: ReactNode }) => (
      <ToastProvider>
        <GridWorkspaceProvider workspaceParam="alpha">{children}</GridWorkspaceProvider>
      </ToastProvider>
    );

    const { result } = renderHook(() => useGridWorkspace(), { wrapper });
    await waitFor(() => {
      expect(result.current.workspace?.rev).toBe(4);
    });

    await act(async () => {
      const ok = await result.current.terminateDetachedResource("res_detached");
      expect(ok).toBe(true);
    });
    expect(postCalls).toEqual([
      "/api/grid/workspaces/ws_1/tabs",
      "/api/grid/workspaces/ws_1/resources/res_detached/attach",
      "/api/grid/workspaces/ws_1/surfaces/sfc_attached/close",
      "/api/grid/workspaces/ws_1/tabs/tab_temp/close",
    ]);

    // Also test attachResource returning Surface directly
    postCalls.length = 0;
    await act(async () => {
      const sfc = await result.current.attachResource("res_detached", { tab_id: "tab_1" });
      expect(sfc?.id).toBe("sfc_attached");
    });
  });
});
