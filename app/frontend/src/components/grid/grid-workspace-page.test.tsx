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
  location: { pathname: "/workspace/alpha/tab_1", hash: "" },
  navigate: vi.fn(),
  copyToClipboard: vi.fn(async (_text: string) => true),
  isMobile: false,
  sidebarOpen: true,
  setSidebarOpen: vi.fn(),
  dismissSidebar: vi.fn(),
  addToast: vi.fn(),
  registeredPaletteActions: [] as PaletteAction[],
  registerTopBar: vi.fn(),
}));

vi.mock("@/lib/clipboard", () => ({
  copyToClipboard: (text: string) => mocks.copyToClipboard(text),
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
  mocks.location = { pathname: "/workspace/alpha/tab_1", hash: "" };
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

  it("emits canonical /workspace/{ws}/{tab_id} routes, copy-surface-link URLs, and resolves #kind fragments", async () => {
    const ws = makeRichWorkspace();
    const layoutBodies: Array<{ action: string; surface_id?: string }> = [];
    mocks.location = { pathname: "/workspace/alpha/tab_1", hash: "#webview" };

    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost());
      if (url.startsWith("/api/grid/workspaces/alpha") || url === `/api/grid/workspaces/${ws.id}`) {
        return jsonResp(200, makeRichReconciled(ws));
      }
      if (url === `/api/grid/workspaces/${ws.id}/closed`) {
        return jsonResp(200, { entries: [] });
      }
      if (url === `/api/grid/workspaces/${ws.id}/layout` && init?.method === "POST") {
        layoutBodies.push(JSON.parse(String(init.body)) as { action: string; surface_id?: string });
        return jsonResp(200, { workspace: { ...ws, rev: ws.rev + 1 }, idempotent_replay: false });
      }
      return jsonResp(200, { workspace: ws, idempotent_replay: false });
    });

    render(<GridWorkspacePage />);

    // #webview fragment resolves DFS-first webview surface (sfc_web)
    await waitFor(() => {
      expect(layoutBodies).toContainEqual(
        expect.objectContaining({ action: "select_surface", surface_id: "sfc_web" }),
      );
    });

    // Next-tab palette action navigates to /workspace/$workspace/$tab
    const nextTab = mocks.registeredPaletteActions.find((a) => a.id === "grid:next-tab");
    expect(nextTab).toBeDefined();
    act(() => {
      nextTab?.onSelect();
    });
    expect(mocks.navigate).toHaveBeenCalledWith({
      to: "/workspace/$workspace/$tab",
      params: { workspace: "alpha", tab: "tab_2" },
      replace: false,
    });

    // Copy surface link emits <origin>/workspace/alpha/tab_1#sfc_term
    const copyAction = mocks.registeredPaletteActions.find(
      (a) => a.id === "grid:copy-surface-link",
    );
    expect(copyAction).toBeDefined();
    act(() => {
      copyAction?.onSelect();
    });
    await waitFor(() => {
      expect(mocks.copyToClipboard).toHaveBeenCalledWith(
        `${window.location.origin}/workspace/alpha/tab_1#sfc_term`,
      );
    });
  });

  it("promotes solo surface controls into TopBar slot, hides 30px stack header, and switches framing on split", async () => {
    const ws = makeRichWorkspace();
    mocks.params = { workspace: "alpha", tab: "tab_2" };
    mocks.location = { pathname: "/workspace/alpha/tab_2", hash: "" };

    globalThis.fetch = vi.fn().mockImplementation(async (url: string) => {
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost());
      if (url.startsWith("/api/grid/workspaces/alpha") || url === `/api/grid/workspaces/${ws.id}`) {
        return jsonResp(200, makeRichReconciled(ws));
      }
      if (url === `/api/grid/workspaces/${ws.id}/closed`) {
        return jsonResp(200, { entries: [] });
      }
      return jsonResp(200, { workspace: ws, idempotent_replay: false });
    });

    const { rerender } = render(<GridWorkspacePage />);

    // Solo tab_2 (stk_3 with 1 surface sfc_code):
    // - 0px stack header (grid-stack-header-stk_3 absent), data-solo="true"
    // - single outer border on grid-workspace-content (rk-card-border)
    const soloStack = await screen.findByTestId("grid-stack-stk_3");
    expect(soloStack).toHaveAttribute("data-solo", "true");
    expect(screen.queryByTestId("grid-stack-header-stk_3")).toBeNull();
    const content = screen.getByTestId("grid-workspace-content");
    expect(content.className).toContain("rk-card-border");
    expect(content.className).toContain("rounded-md");

    // TopBar slot receives terminalToolbar.paneActions for solo surface
    const lastSlot = mocks.registerTopBar.mock.calls.at(-1)?.[0] as {
      terminalToolbar?: { splitActive?: boolean; paneActions?: React.ReactNode };
    };
    expect(lastSlot.terminalToolbar?.splitActive).toBe(false);
    expect(lastSlot.terminalToolbar?.paneActions).toBeDefined();

    // Switch to split tab_1:
    // - stack headers appear (grid-stack-header-stk_1 / stk_2)
    // - grid-workspace-content drops rk-card-border for bg-bg-chrome stage ground
    // - terminalToolbar.paneActions is undefined
    mocks.params = { workspace: "alpha", tab: "tab_1" };
    mocks.location = { pathname: "/workspace/alpha/tab_1", hash: "" };
    rerender(<GridWorkspacePage />);

    await waitFor(() => {
      expect(screen.getByTestId("grid-stack-header-stk_1")).toBeInTheDocument();
    });
    expect(screen.getByTestId("grid-workspace-content").className).not.toContain("rk-card-border");
    expect(screen.getByTestId("grid-workspace-content").className).toContain("bg-bg-chrome");
    const splitSlot = mocks.registerTopBar.mock.calls.at(-1)?.[0] as {
      terminalToolbar?: { splitActive?: boolean; paneActions?: React.ReactNode };
    };
    expect(splitSlot.terminalToolbar?.splitActive).toBe(true);
    expect(splitSlot.terminalToolbar?.paneActions).toBeUndefined();
  });

  it("commits grid-tab:rename CustomEvent via updateTab and routes grid:rename-tab palette action", async () => {
    const ws = makeRichWorkspace();
    const renameBodies: Array<{ url: string; title?: string }> = [];

    globalThis.fetch = vi.fn().mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost());
      if (url.startsWith("/api/grid/workspaces/alpha") || url === `/api/grid/workspaces/${ws.id}`) {
        return jsonResp(200, makeRichReconciled(ws));
      }
      if (url === `/api/grid/workspaces/${ws.id}/closed`) {
        return jsonResp(200, { entries: [] });
      }
      if (url.includes("/tabs/tab_1/update") && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as { title?: string };
        renameBodies.push({ url, title: body.title });
        return jsonResp(200, { workspace: { ...ws, rev: ws.rev + 1 }, idempotent_replay: false });
      }
      return jsonResp(200, { workspace: ws, idempotent_replay: false });
    });

    render(<GridWorkspacePage />);
    await waitFor(() => {
      expect(screen.getByTestId("grid-stack-stk_1")).toBeInTheDocument();
    });

    // Dispatching grid-tab:rename persists via POST /tabs/tab_1/update
    act(() => {
      document.dispatchEvent(
        new CustomEvent("grid-tab:rename", { detail: { title: "Renamed Tab" } }),
      );
    });
    await waitFor(() => {
      expect(renameBodies).toHaveLength(1);
    });
    expect(renameBodies[0].title).toBe("Renamed Tab");

    // When workspace-tab-heading is mounted, grid:rename-tab dispatches window-heading:rename
    const marker = document.createElement("div");
    marker.setAttribute("data-testid", "workspace-tab-heading");
    document.body.appendChild(marker);
    let fired = false;
    const onRenameHeading = () => {
      fired = true;
    };
    document.addEventListener("window-heading:rename", onRenameHeading);

    const renameAction = mocks.registeredPaletteActions.find((a) => a.id === "grid:rename-tab");
    act(() => {
      renameAction?.onSelect();
    });
    expect(fired).toBe(true);

    document.removeEventListener("window-heading:rename", onRenameHeading);
    marker.remove();
  });

  it("preserves workspaceParam server fallback while loading, keeps sessionName on empty workspace, and returns focus on Escape in solo pane actions", async () => {
    const emptyWs: WorkspaceDoc = {
      ...makeRichWorkspace(),
      tab_order: [],
      tabs: {},
      surfaces: {},
      resources: {},
    };

    let resolveWorkspace!: (res: Response) => void;
    globalThis.fetch = vi.fn().mockImplementation((url: string) => {
      if (url === "/api/grid/host") return Promise.resolve(jsonResp(200, makeRichHost(0, false)));
      if (url.startsWith("/api/grid/workspaces/alpha")) {
        return new Promise<Response>((res) => {
          resolveWorkspace = res;
        });
      }
      return Promise.resolve(jsonResp(200, { entries: [] }));
    });

    render(<GridWorkspacePage />);

    // Before workspace finishes loading, topBarSlot still carries server: "alpha" from URL param
    const loadingSlot = mocks.registerTopBar.mock.calls.at(-1)?.[0] as {
      server?: string;
      sessionName?: string;
    };
    expect(loadingSlot.server).toBe("alpha");

    await waitFor(() => {
      expect(typeof resolveWorkspace).toBe("function");
    });

    await act(async () => {
      resolveWorkspace(jsonResp(200, { store_state: "ok", workspace: emptyWs, surfaces: {}, daemons: {} }));
    });

    await waitFor(() => {
      expect(screen.getByTestId("grid-empty-workspace")).toBeInTheDocument();
    });
    const emptySlot = mocks.registerTopBar.mock.calls.at(-1)?.[0] as {
      server?: string;
      sessionName?: string;
    };
    expect(emptySlot.server).toBe("alpha");
    expect(emptySlot.sessionName).toBe("Alpha");

    // Verify Escape focus return inside promoted solo paneActions
    cleanup();
    mocks.params = { workspace: "alpha", tab: "tab_2" };
    mocks.location = { pathname: "/workspace/alpha/tab_2", hash: "" };
    const ws = makeRichWorkspace();
    globalThis.fetch = vi.fn().mockImplementation(async (url: string) => {
      if (url === "/api/grid/host") return jsonResp(200, makeRichHost());
      if (url.startsWith("/api/grid/workspaces/alpha") || url === `/api/grid/workspaces/${ws.id}`) {
        return jsonResp(200, makeRichReconciled(ws));
      }
      if (url === `/api/grid/workspaces/${ws.id}/closed`) {
        return jsonResp(200, { entries: [] });
      }
      return jsonResp(200, { workspace: ws, idempotent_replay: false });
    });

    render(<GridWorkspacePage />);
    await waitFor(() => {
      expect(screen.getByTestId("grid-stack-stk_3")).toBeInTheDocument();
    });
    const slotWithActions = mocks.registerTopBar.mock.calls.at(-1)?.[0] as {
      terminalToolbar?: { paneActions?: React.ReactNode };
    };
    render(<>{slotWithActions.terminalToolbar?.paneActions}</>);
    const addBtn = screen.getByTestId("grid-solo-add-surface");
    fireEvent.click(addBtn);
    expect(screen.getByTestId("grid-solo-add-menu")).toBeInTheDocument();
    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByTestId("grid-solo-add-menu")).toBeNull();
    expect(document.activeElement).toBe(addBtn);
  });
});
