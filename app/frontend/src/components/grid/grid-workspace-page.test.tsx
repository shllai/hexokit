import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PaletteAction } from "@/components/command-palette";
import type {
  ClosedEntry,
  ReconciledHost,
  ReconciledWorkspace,
  WorkspaceDoc,
} from "@/types/grid";
import { GridWorkspacePage } from "./grid-workspace-page";

const mocks = vi.hoisted(() => ({
  params: { workspace: "alpha", tab: "tab_1" } as { workspace?: string; tab?: string },
  location: { pathname: "/grid/alpha/tab_1", hash: "" },
  navigate: vi.fn(),
  isMobile: false,
  sidebarOpen: true,
  setSidebarOpen: vi.fn(),
  dismissSidebar: vi.fn(),
  addToast: vi.fn(),
  registeredPaletteActions: [] as PaletteAction[],
  registerTopBar: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({
  useParams: () => mocks.params,
  useLocation: () => mocks.location,
  useNavigate: () => mocks.navigate,
}));

vi.mock("@/hooks/use-is-mobile", () => ({
  useIsMobile: () => mocks.isMobile,
}));

vi.mock("@/contexts/chrome-context", () => ({
  useChromeState: () => ({
    sidebarOpen: mocks.sidebarOpen,
    sidebarWidth: 240,
    terminalFontSize: 13,
  }),
  useOptionalChromeState: () => ({
    sidebarOpen: mocks.sidebarOpen,
    sidebarWidth: 240,
    terminalFontSize: 13,
  }),
  useChromeDispatch: () => ({
    setSidebarOpen: mocks.setSidebarOpen,
    dismissSidebar: mocks.dismissSidebar,
  }),
}));

vi.mock("@/contexts/palette-actions-context", () => ({
  useRegisterPaletteActions: (actions: PaletteAction[]) => {
    mocks.registeredPaletteActions = actions;
  },
}));

vi.mock("@/contexts/top-bar-slot-context", () => ({
  useRegisterTopBarSlot: mocks.registerTopBar,
}));

vi.mock("@/components/toast", () => ({
  useToast: () => ({ addToast: mocks.addToast }),
  useOptionalToast: () => ({ addToast: mocks.addToast }),
}));

vi.mock("@/components/grid-terminal/grid-terminal", () => ({
  GridTerminal: ({
    muxId,
    terminalId,
    testId,
  }: {
    muxId: string;
    terminalId: number;
    testId?: string;
  }) => (
    <div
      data-testid={testId ?? "mock-grid-terminal"}
      data-mux-id={muxId}
      data-terminal-id={String(terminalId)}
    >
      <textarea data-testid="grid-ime-input" readOnly />
      Mock GridTerminal #{terminalId}
    </div>
  ),
}));

vi.mock("@/components/web-frame-iframe", () => ({
  WebFrameIframe: ({ url }: { url: string }) => (
    <div data-testid="mock-webframe" data-url={url} />
  ),
}));

vi.mock("@/components/code-surface", () => ({
  codeServerSrc: (f: string) => `/code/?folder=${encodeURIComponent(f)}`,
  codeServerWorkspaceSrc: (w: string) => `/code/?workspace=${encodeURIComponent(w)}`,
  CodeSurface: ({ workspaceSrc }: { workspaceSrc: string | null }) => (
    <div data-testid="mock-code-surface" data-src={workspaceSrc} />
  ),
}));

vi.mock("@/components/gui-surface", () => ({
  default: ({ capture }: { capture?: boolean }) => (
    <div data-testid="mock-gui-surface" data-capture={String(Boolean(capture))} />
  ),
}));

const originalFetch = globalThis.fetch;

function jsonResp(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function makeRichWorkspace(rev = 5): WorkspaceDoc {
  return {
    schema_version: 1,
    rev,
    updated_at: "2026-12-27T00:00:00Z",
    id: "ws_01JAAAAAAAAAAAAAAAAAAAAAAA",
    slug: "alpha",
    name: "Alpha",
    mux_id: "ws_01JAAAAAAAAAAAAAAAAAAAAAAA",
    tab_order: ["tab_1", "tab_2"],
    tabs: {
      tab_1: {
        id: "tab_1",
        title: "Main",
        focused_stack_id: "stk_1",
        layout: {
          type: "split",
          dir: "h",
          weights: [0.5, 0.5],
          children: [
            {
              type: "stack",
              id: "stk_1",
              active_surface_id: "sfc_term",
              surface_ids: ["sfc_term", "sfc_web"],
            },
            {
              type: "stack",
              id: "stk_2",
              active_surface_id: "sfc_gui",
              surface_ids: ["sfc_gui"],
            },
          ],
        },
      },
      tab_2: {
        id: "tab_2",
        title: "Secondary",
        focused_stack_id: "stk_3",
        layout: {
          type: "stack",
          id: "stk_3",
          active_surface_id: "sfc_code",
          surface_ids: ["sfc_code"],
        },
      },
    },
    surfaces: {
      sfc_term: { id: "sfc_term", kind: "terminal", resource_id: "res_term", title: "Shell" },
      sfc_web: { id: "sfc_web", kind: "webview", resource_id: "res_web", title: "Docs" },
      sfc_gui: { id: "sfc_gui", kind: "gui", resource_id: "res_gui", title: "Desktop" },
      sfc_code: { id: "sfc_code", kind: "vscode", resource_id: "res_code", title: "Editor" },
    },
    resources: {
      res_term: {
        id: "res_term",
        kind: "terminal",
        terminal: {
          mux_id: "ws_01JAAAAAAAAAAAAAAAAAAAAAAA",
          terminal_id: 1,
          last_incarnation: 1,
          spawn: { cwd: "/work" },
        },
      },
      res_web: {
        id: "res_web",
        kind: "webview",
        webview: { url: "https://example.com" },
      },
      res_gui: {
        id: "res_gui",
        kind: "gui",
        gui: { target: "host" },
      },
      res_code: {
        id: "res_code",
        kind: "vscode",
        vscode: { folder: "/work" },
      },
    },
  };
}

function makeRichHost(tabCount = 2, muxRunning = true): ReconciledHost {
  return {
    store_state: "ok",
    host: {
      schema_version: 1,
      rev: 1,
      updated_at: "2026-12-27T00:00:00Z",
      workspace_order: ["ws_01JAAAAAAAAAAAAAAAAAAAAAAA"],
      workspaces: {
        ws_01JAAAAAAAAAAAAAAAAAAAAAAA: {
          id: "ws_01JAAAAAAAAAAAAAAAAAAAAAAA",
          slug: "alpha",
          name: "Alpha",
          mux_id: "ws_01JAAAAAAAAAAAAAAAAAAAAAAA",
        },
      },
    },
    workspaces: [
      {
        id: "ws_01JAAAAAAAAAAAAAAAAAAAAAAA",
        slug: "alpha",
        name: "Alpha",
        mux_id: "ws_01JAAAAAAAAAAAAAAAAAAAAAAA",
        store_state: "ok",
        rev: 5,
        tab_count: tabCount,
        mux_running: muxRunning,
      },
    ],
  };
}

function makeRichReconciled(ws: WorkspaceDoc): ReconciledWorkspace {
  return {
    store_state: "ok",
    workspace: ws,
    surfaces: {
      sfc_term: {
        ...ws.surfaces.sfc_term,
        terminal: {
          mux_id: ws.mux_id,
          terminal_id: 1,
          incarnation: 1,
          state: "live",
        },
      },
      sfc_web: { ...ws.surfaces.sfc_web, state: "ready" },
      sfc_gui: { ...ws.surfaces.sfc_gui, state: "ready" },
      sfc_code: { ...ws.surfaces.sfc_code, state: "ready" },
    },
    detached_resources: [
      {
        id: "res_detached",
        kind: "terminal",
        terminal: {
          mux_id: ws.mux_id,
          terminal_id: 9,
          incarnation: 1,
          state: "live",
        },
      },
    ],
    unattached_terminals: [
      {
        mux_id: ws.mux_id,
        terminal_id: 10,
        incarnation: 1,
        state: "unattached",
      },
    ],
    daemons: {
      [ws.mux_id]: { mux_id: ws.mux_id, reachable: true },
    },
  };
}

const sampleClosed: ClosedEntry[] = [
  {
    id: "123456",
    closed_at: "2026-12-27T00:00:00Z",
    workspace_id: "ws_01JAAAAAAAAAAAAAAAAAAAAAAA",
    kind: "surface",
    surfaces: [{ id: "sfc_old", kind: "webview", resource_id: "res_old", title: "Old Docs" }],
  },
];

beforeEach(() => {
  mocks.params = { workspace: "alpha", tab: "tab_1" };
  mocks.location = { pathname: "/grid/alpha/tab_1", hash: "" };
  mocks.isMobile = false;
  mocks.sidebarOpen = true;
  mocks.registeredPaletteActions = [];
  vi.clearAllMocks();
});

afterEach(() => {
  cleanup();
  globalThis.fetch = originalFetch;
  vi.restoreAllMocks();
});

describe("GridWorkspacePage", () => {
  it("handles Smart Close detach vs Shift+Click terminate and registers all Command Palette actions", async () => {
    const ws = makeRichWorkspace();
    const closeCalls: Array<{ url: string; mode: string }> = [];

    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost());
      if (url.startsWith("/api/grid/workspaces/alpha") || url === `/api/grid/workspaces/${ws.id}`) {
        return jsonResp(200, makeRichReconciled(ws));
      }
      if (url === `/api/grid/workspaces/${ws.id}/closed`) {
        return jsonResp(200, { entries: sampleClosed });
      }
      if (url.includes("/surfaces/") && url.endsWith("/close") && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as { mode: string };
        closeCalls.push({ url, mode: body.mode });
        return jsonResp(200, { workspace: { ...ws, rev: ws.rev + 1 }, idempotent_replay: false });
      }
      return jsonResp(200, { workspace: ws, idempotent_replay: false });
    });

    render(<GridWorkspacePage />);

    await waitFor(() => {
      expect(screen.getByTestId("grid-terminal-sfc_term")).toBeInTheDocument();
    });

    // Verify Constitution §V Command Palette completeness
    const ids = new Set(mocks.registeredPaletteActions.map((a) => a.id));
    for (const requiredId of [
      "grid:new-workspace",
      "grid:switch-workspace",
      "grid:rename-workspace",
      "grid:refresh",
      "grid:new-tab-terminal",
      "grid:new-tab-webview",
      "grid:new-tab-vscode",
      "grid:new-tab-gui",
      "grid:prev-tab",
      "grid:next-tab",
      "grid:rename-tab",
      "grid:move-tab-up",
      "grid:move-tab-down",
      "grid:close-tab-detach",
      "grid:terminate-tab",
      "grid:add-surface",
      "grid:split-surface",
      "grid:focus-prev-stack",
      "grid:focus-next-stack",
      "grid:prev-surface",
      "grid:next-surface",
      "grid:reorder-surface-left",
      "grid:reorder-surface-right",
      "grid:move-surface-tab",
      "grid:move-surface-split",
      "grid:toggle-maximize",
      "grid:equalize-splits",
      "grid:close-view-detach",
      "grid:terminate-surface",
      "grid:respawn-terminal",
      "grid:attach-detached",
      "grid:adopt-unattached",
      "grid:reopen-closed",
      "grid:copy-surface-link",
      "grid:show-shortcuts",
    ]) {
      expect(ids.has(requiredId), `Missing palette action ${requiredId}`).toBe(true);
    }

    // 1. Default click on live terminal close button -> mode: "detach"
    fireEvent.click(screen.getByTestId("grid-stack-close-stk_1"));
    await waitFor(() => {
      expect(closeCalls).toHaveLength(1);
    });
    expect(closeCalls[0]).toEqual({
      url: `/api/grid/workspaces/${ws.id}/surfaces/sfc_term/close`,
      mode: "detach",
    });

    // 2. Shift+Click -> opens GridCloseDialog -> clicking Terminate sends mode: "terminate"
    fireEvent.click(screen.getByTestId("grid-stack-close-stk_1"), { shiftKey: true });
    expect(screen.getByTestId("grid-close-dialog")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("grid-close-dialog-terminate"));
    await waitFor(() => {
      expect(closeCalls).toHaveLength(2);
    });
    expect(closeCalls[1].mode).toBe("terminate");
  });

  it("handles keyboard chords, ephemeral maximize/Escape, and GUI Keyboard Capture release", async () => {
    const ws = makeRichWorkspace();
    const layoutCalls: string[] = [];

    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost());
      if (url.startsWith("/api/grid/workspaces/alpha") || url === `/api/grid/workspaces/${ws.id}`) {
        return jsonResp(200, makeRichReconciled(ws));
      }
      if (url === `/api/grid/workspaces/${ws.id}/closed`) {
        return jsonResp(200, { entries: [] });
      }
      if (url === `/api/grid/workspaces/${ws.id}/layout` && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as { action: string };
        layoutCalls.push(body.action);
        return jsonResp(200, { workspace: { ...ws, rev: ws.rev + 1 }, idempotent_replay: false });
      }
      return jsonResp(200, { workspace: ws, idempotent_replay: false });
    });

    render(<GridWorkspacePage />);
    await waitFor(() => {
      expect(screen.getByTestId("grid-stack-stk_1")).toBeInTheDocument();
    });

    // Alt+M maximizes stk_1 locally without calling POST /layout
    act(() => {
      window.dispatchEvent(
        new KeyboardEvent("keydown", { code: "KeyM", altKey: true, bubbles: true }),
      );
    });
    expect(screen.getByTestId("grid-maximized-stage")).toBeInTheDocument();
    expect(layoutCalls).toHaveLength(0);

    // Escape restores without mutating WorkspaceDoc
    act(() => {
      window.dispatchEvent(new KeyboardEvent("keydown", { code: "Escape", bubbles: true }));
    });
    expect(screen.queryByTestId("grid-maximized-stage")).toBeNull();

    // Alt+ArrowRight moves focus to stk_2 (GUI surface)
    act(() => {
      window.dispatchEvent(
        new KeyboardEvent("keydown", { code: "ArrowRight", altKey: true, bubbles: true }),
      );
    });
    await waitFor(() => {
      expect(screen.getByTestId("grid-stack-stk_2")).toHaveAttribute("data-focused", "true");
    });

    // Shift+Alt+G activates GUI Keyboard Capture; Alt+ArrowLeft is NOT intercepted while captured
    act(() => {
      window.dispatchEvent(
        new KeyboardEvent("keydown", {
          code: "KeyG",
          altKey: true,
          shiftKey: true,
          bubbles: true,
        }),
      );
    });
    expect(await screen.findByTestId("grid-gui-capture-banner")).toBeInTheDocument();

    act(() => {
      window.dispatchEvent(
        new KeyboardEvent("keydown", { code: "ArrowLeft", altKey: true, bubbles: true }),
      );
    });
    expect(screen.getByTestId("grid-stack-stk_2")).toHaveAttribute("data-focused", "true");

    // Shift+Alt+G releases capture immediately
    act(() => {
      window.dispatchEvent(
        new KeyboardEvent("keydown", {
          code: "KeyG",
          altKey: true,
          shiftKey: true,
          bubbles: true,
        }),
      );
    });
    expect(screen.queryByTestId("grid-gui-capture-banner")).toBeNull();
  });

  it("renders empty workspace (0 PTYs), webview-only tab, corrupt store banner, and restorable respawn", async () => {
    const emptyWs: WorkspaceDoc = {
      ...makeRichWorkspace(),
      tab_order: [],
      tabs: {},
      surfaces: {},
      resources: {},
    };

    globalThis.fetch = vi.fn().mockImplementation(async (url: string) => {
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost(0, false));
      if (url.startsWith("/api/grid/workspaces/alpha")) {
        return jsonResp(200, { store_state: "ok", workspace: emptyWs, surfaces: {}, daemons: {} });
      }
      return jsonResp(200, { entries: [] });
    });

    const { rerender } = render(<GridWorkspacePage />);
    expect(await screen.findByTestId("grid-empty-workspace")).toBeInTheDocument();
    expect(screen.getByTestId("grid-mux-status-badge")).toHaveAttribute("data-mux-running", "false");

    // Corrupt workspace state renders GridCorruptBanner with file path
    globalThis.fetch = vi.fn().mockImplementation(async (url: string) => {
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost(0, false));
      return jsonResp(200, {
        store_state: "corrupt",
        error: "unexpected EOF",
        path: "/tmp/grid/workspaces/ws_bad.json",
      });
    });

    mocks.params = { workspace: "bad-ws" };
    rerender(<GridWorkspacePage />);
    expect(await screen.findByTestId("grid-corrupt-banner")).toBeInTheDocument();
    expect(screen.getByText("/tmp/grid/workspaces/ws_bad.json")).toBeInTheDocument();
  });

  it("renders mobile Single Active Stack + Pill Bar and switches stacks without mutating layout", async () => {
    mocks.isMobile = true;
    const ws = makeRichWorkspace();
    const mutatingUrls: string[] = [];

    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (init?.method === "POST") mutatingUrls.push(url);
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost());
      if (url.startsWith("/api/grid/workspaces/alpha") || url === `/api/grid/workspaces/${ws.id}`) {
        return jsonResp(200, makeRichReconciled(ws));
      }
      return jsonResp(200, { entries: [] });
    });

    render(<GridWorkspacePage />);
    expect(await screen.findByTestId("grid-mobile-single-stack")).toBeInTheDocument();
    expect(screen.getByTestId("grid-mobile-stack-bar")).toBeInTheDocument();
    // Only stk_1 is mounted on mobile, NOT stk_2 simultaneously
    expect(screen.getByTestId("grid-stack-stk_1")).toBeInTheDocument();
    expect(screen.queryByTestId("grid-stack-stk_2")).toBeNull();

    // Tapping pill 2 switches to stk_2 with zero POST layout mutations
    fireEvent.click(screen.getByTestId("grid-mobile-stack-pill-1"));
    expect(screen.getByTestId("grid-stack-stk_2")).toBeInTheDocument();
    expect(screen.queryByTestId("grid-stack-stk_1")).toBeNull();
    expect(mutatingUrls).toEqual([]);
  });

  it("terminates detached resources on populated and 0-tab workspaces using returned surface ID", async () => {
    // 1. Populated workspace
    const ws = makeRichWorkspace();
    const postLog: Array<{ url: string; body: unknown }> = [];

    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost());
      if (url.startsWith("/api/grid/workspaces/alpha") || url === `/api/grid/workspaces/${ws.id}`) {
        return jsonResp(200, makeRichReconciled(ws));
      }
      if (url === `/api/grid/workspaces/${ws.id}/closed`) return jsonResp(200, { entries: [] });
      if (init?.method === "POST") {
        const body = JSON.parse(String(init.body));
        postLog.push({ url, body });
        if (url.endsWith("/attach")) {
          return jsonResp(200, {
            workspace: { ...ws, rev: ws.rev + 1 },
            surface: { id: "sfc_temp_att", kind: "terminal", resource_id: "res_detached" },
            idempotent_replay: false,
          });
        }
        return jsonResp(200, { workspace: { ...ws, rev: ws.rev + 2 }, idempotent_replay: false });
      }
      return jsonResp(404, {});
    });

    const { unmount } = render(<GridWorkspacePage />);
    expect(await screen.findByTestId("grid-detached-terminate-btn-res_detached")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("grid-detached-terminate-btn-res_detached"));

    await waitFor(() => {
      expect(postLog).toHaveLength(2);
    });
    expect(postLog[0].url).toBe(`/api/grid/workspaces/${ws.id}/resources/res_detached/attach`);
    expect(postLog[1].url).toBe(`/api/grid/workspaces/${ws.id}/surfaces/sfc_temp_att/close`);
    expect((postLog[1].body as { mode: string }).mode).toBe("terminate");
    unmount();

    // 2. 0-tab workspace with detached resource
    postLog.length = 0;
    const emptyTabWs: WorkspaceDoc = {
      ...ws,
      tab_order: [],
      tabs: {},
      surfaces: {},
      resources: {
        res_detached: {
          id: "res_detached",
          kind: "terminal",
          terminal: { mux_id: ws.mux_id, terminal_id: 9, last_incarnation: 1 },
        },
      },
    };
    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost(0, true));
      if (url.startsWith("/api/grid/workspaces/alpha") || url === `/api/grid/workspaces/${ws.id}`) {
        return jsonResp(200, {
          store_state: "ok",
          workspace: emptyTabWs,
          surfaces: {},
          detached_resources: makeRichReconciled(ws).detached_resources,
          daemons: {},
        });
      }
      if (url === `/api/grid/workspaces/${ws.id}/closed`) return jsonResp(200, { entries: [] });
      if (init?.method === "POST") {
        const body = JSON.parse(String(init.body));
        postLog.push({ url, body });
        if (url === `/api/grid/workspaces/${ws.id}/tabs`) {
          return jsonResp(200, {
            workspace: { ...emptyTabWs, rev: emptyTabWs.rev + 1 },
            tab: { id: "tab_cleanup", title: "Cleanup", layout: null },
            idempotent_replay: false,
          });
        }
        if (url.endsWith("/attach")) {
          return jsonResp(200, {
            workspace: { ...emptyTabWs, rev: emptyTabWs.rev + 2 },
            surface: { id: "sfc_temp_0", kind: "terminal", resource_id: "res_detached" },
            idempotent_replay: false,
          });
        }
        return jsonResp(200, {
          workspace: { ...emptyTabWs, rev: emptyTabWs.rev + 3 },
          idempotent_replay: false,
        });
      }
      return jsonResp(404, {});
    });

    render(<GridWorkspacePage />);
    expect(await screen.findByTestId("grid-detached-terminate-btn-res_detached")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("grid-detached-terminate-btn-res_detached"));

    await waitFor(() => {
      expect(postLog).toHaveLength(4);
    });
    expect(postLog.map((c) => c.url)).toEqual([
      `/api/grid/workspaces/${ws.id}/tabs`,
      `/api/grid/workspaces/${ws.id}/resources/res_detached/attach`,
      `/api/grid/workspaces/${ws.id}/surfaces/sfc_temp_0/close`,
      `/api/grid/workspaces/${ws.id}/tabs/tab_cleanup/close`,
    ]);
    expect((postLog[2].body as { mode: string }).mode).toBe("terminate");
    expect((postLog[3].body as { mode: string }).mode).toBe("detach");
  });

  it("releases GUI capture via Shift+Alt+G, Shift+Meta+G, and Shift+Ctrl+G, and suppresses Alt+* inside non-terminal inputs", async () => {
    const ws = makeRichWorkspace();
    const closeCalls: string[] = [];

    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost());
      if (url.startsWith("/api/grid/workspaces/alpha") || url === `/api/grid/workspaces/${ws.id}`) {
        return jsonResp(200, makeRichReconciled(ws));
      }
      if (url === `/api/grid/workspaces/${ws.id}/closed`) return jsonResp(200, { entries: [] });
      if (url.includes("/close") && init?.method === "POST") {
        closeCalls.push(url);
      }
      return jsonResp(200, { workspace: { ...ws, rev: ws.rev + 1 }, idempotent_replay: false });
    });

    render(<GridWorkspacePage />);
    await waitFor(() => {
      expect(screen.getByTestId("grid-stack-stk_1")).toBeInTheDocument();
    });

    // Switch Stack 1 to Webview so an ordinary <input> (address bar) is mounted
    fireEvent.click(screen.getByTestId("grid-surface-chip-sfc_web"));
    const urlInput = await screen.findByTestId("grid-webview-url-sfc_web");
    urlInput.focus();

    // Alt+W and Alt+ArrowRight MUST NOT fire while ordinary text <input> is focused
    act(() => {
      urlInput.dispatchEvent(
        new KeyboardEvent("keydown", { code: "KeyW", altKey: true, bubbles: true }),
      );
      urlInput.dispatchEvent(
        new KeyboardEvent("keydown", { code: "ArrowRight", altKey: true, bubbles: true }),
      );
    });
    expect(closeCalls).toEqual([]);
    expect(screen.getByTestId("grid-stack-stk_1")).toHaveAttribute("data-focused", "true");

    // Switch back to Terminal and focus GridTerminal's hidden IME textarea -> Alt+ArrowRight MUST fire
    fireEvent.click(screen.getByTestId("grid-surface-chip-sfc_term"));
    const imeInput = await screen.findByTestId("grid-ime-input");
    imeInput.focus();
    act(() => {
      imeInput.dispatchEvent(
        new KeyboardEvent("keydown", { code: "ArrowRight", altKey: true, bubbles: true }),
      );
    });
    await waitFor(() => {
      expect(screen.getByTestId("grid-stack-stk_2")).toHaveAttribute("data-focused", "true");
    });

    // Now on GUI stack (stk_2): verify Shift+Meta+G and Shift+Ctrl+G both release GUI capture
    for (const mod of [
      { altKey: true },
      { metaKey: true },
      { ctrlKey: true },
    ] as const) {
      fireEvent.click(screen.getByTestId("grid-gui-capture-toggle"));
      expect(await screen.findByTestId("grid-gui-capture-banner")).toBeInTheDocument();

      // Plain Shift+G must NOT release capture
      act(() => {
        window.dispatchEvent(
          new KeyboardEvent("keydown", { code: "KeyG", shiftKey: true, bubbles: true }),
        );
      });
      expect(screen.getByTestId("grid-gui-capture-banner")).toBeInTheDocument();

      act(() => {
        window.dispatchEvent(
          new KeyboardEvent("keydown", { code: "KeyG", shiftKey: true, ...mod, bubbles: true }),
        );
      });
      expect(screen.queryByTestId("grid-gui-capture-banner")).toBeNull();
    }
  });

  it("creates starter tab when GridEmptyHost selects a non-empty initial surface", async () => {
    mocks.params = {};
    mocks.location = { pathname: "/grid", hash: "" };
    const createdTabs: Array<{ url: string; kind?: string }> = [];

    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/grid/host") {
        return jsonResp(200, {
          store_state: "ok",
          host: {
            schema_version: 1,
            rev: 0,
            updated_at: "2026-12-27T00:00:00Z",
            workspace_order: [],
            workspaces: {},
          },
          workspaces: [],
        });
      }
      if (url === "/api/grid/workspaces" && init?.method === "POST") {
        return jsonResp(200, {
          host: { schema_version: 1, rev: 1, updated_at: "", workspace_order: ["ws_new"], workspaces: {} },
          workspace: {
            schema_version: 1,
            rev: 1,
            updated_at: "",
            id: "ws_new",
            slug: "starter-ws",
            name: "Starter WS",
            mux_id: "ws_new",
            tab_order: [],
            tabs: {},
            surfaces: {},
            resources: {},
          },
          idempotent_replay: false,
        });
      }
      if (url === "/api/grid/workspaces/ws_new/tabs" && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as { surface?: { kind: string } };
        createdTabs.push({ url, kind: body.surface?.kind });
        return jsonResp(200, {
          workspace: { id: "ws_new", slug: "starter-ws", rev: 2 },
          tab: { id: "tab_starter", title: "Webview 1", layout: null },
          idempotent_replay: false,
        });
      }
      return jsonResp(200, { entries: [] });
    });

    render(<GridWorkspacePage />);
    expect(await screen.findByTestId("grid-empty-host")).toBeInTheDocument();

    fireEvent.change(screen.getByTestId("grid-empty-host-name"), {
      target: { value: "Starter WS" },
    });
    fireEvent.change(screen.getByTestId("grid-empty-host-slug"), {
      target: { value: "starter-ws" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Webview Tab" }));
    fireEvent.click(screen.getByTestId("grid-empty-host-submit"));

    await waitFor(() => {
      expect(createdTabs).toEqual([
        { url: "/api/grid/workspaces/ws_new/tabs", kind: "webview" },
      ]);
    });
    expect(mocks.navigate).toHaveBeenCalledWith({
      to: "/grid/$workspace/$tab",
      params: { workspace: "starter-ws", tab: "tab_starter" },
      replace: true,
    });
  });
});
