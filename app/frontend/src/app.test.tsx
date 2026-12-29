import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, screen, fireEvent, cleanup, waitFor, act } from "@testing-library/react";
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from "@tanstack/react-router";
import { AppLayout } from "@/app";
import { ThemeProvider } from "@/contexts/theme-context";
import { ToastProvider } from "@/components/toast";
import {
  InstanceAccentProvider,
  InstanceAccentValueProvider,
  type InstanceAccent,
} from "@/contexts/instance-accent-context";
import { InstanceNameProvider } from "@/contexts/instance-name-context";
import { ChromeProvider } from "@/contexts/chrome-context";
import { ZenProvider } from "@/contexts/zen-context";
import { FocusedTerminalProvider } from "@/contexts/focused-terminal-context";
import { OptimisticProvider } from "@/contexts/optimistic-context";
import { TopBarSlotProvider } from "@/contexts/top-bar-slot-context";
import { FocusedPaneProvider } from "@/contexts/focused-pane-context";
import {
  HostMetricsProvider,
  MetricsProvider,
  StandaloneSessionContextProvider,
} from "@/contexts/session-context";
import { validateAppLayoutSearch } from "@/lib/settings-address";
import { dispatchTerminalLink } from "@/lib/terminal-links";
import { stubMatchMedia } from "@/test-utils/match-media";

vi.mock("@xterm/addon-unicode-graphemes", () => ({
  UnicodeGraphemesAddon: vi.fn(),
}));

describe("top-bar wash wrapper — chrome paint + inline wash precedence", () => {
  stubMatchMedia(() => false);

  const noAccent: InstanceAccent = {
    color: null,
    isExplicit: false,
    stripeHex: null,
    washHex: null,
    titlebarHex: null,
    setColor: () => {},
  };

  function WrapperRouteRoot({ accent }: { accent: InstanceAccent }) {
    return (
      <ThemeProvider>
        <ToastProvider>
          <InstanceAccentValueProvider value={accent}>
            <InstanceNameProvider>
              <ChromeProvider>
                <ZenProvider>
                  <FocusedTerminalProvider>
                    <OptimisticProvider>
                      <TopBarSlotProvider>
                        <FocusedPaneProvider>
                          <MetricsProvider value={null}>
                            <HostMetricsProvider value={null}>
                              <StandaloneSessionContextProvider
                                value={{
                                  currentServer: null,
                                  servers: [],
                                  serversLoaded: true,
                                  sessionsByServer: new Map(),
                                  isConnectedByServer: new Map(),
                                }}
                              >
                                <Outlet />
                              </StandaloneSessionContextProvider>
                            </HostMetricsProvider>
                          </MetricsProvider>
                        </FocusedPaneProvider>
                      </TopBarSlotProvider>
                    </OptimisticProvider>
                  </FocusedTerminalProvider>
                </ZenProvider>
              </ChromeProvider>
            </InstanceNameProvider>
          </InstanceAccentValueProvider>
        </ToastProvider>
      </ThemeProvider>
    );
  }

  function renderLayout(accent: InstanceAccent) {
    const rootRoute = createRootRoute({
      component: () => <WrapperRouteRoot accent={accent} />,
    });
    const layoutRoute = createRoute({
      getParentRoute: () => rootRoute,
      id: "app",
      component: AppLayout,
    });
    const indexRoute = createRoute({
      getParentRoute: () => layoutRoute,
      path: "/",
      component: () => <div data-testid="leaf" />,
    });
    const router = createRouter({
      routeTree: rootRoute.addChildren([layoutRoute.addChildren([indexRoute])]),
      history: createMemoryHistory({ initialEntries: ["/"] }),
    });
    render(<RouterProvider router={router} />);
  }

  async function washWrapper(): Promise<HTMLElement> {
    const banner = await screen.findByRole("banner");
    return banner.classList.contains("bg-bg-chrome") ? banner : banner.parentElement!;
  }

  afterEach(() => {
    cleanup();
    localStorage.clear();
    delete window.runkitShell;
  });

  const accented: InstanceAccent = {
    ...noAccent,
    color: "4",
    isExplicit: true,
    washHex: "#112233",
    stripeHex: "#334455",
    titlebarHex: "#223344",
  };

  it("in a browser the accent stripe renders above the bar", async () => {
    renderLayout(accented);
    const wrapper = await washWrapper();
    const stripe = wrapper.querySelector<HTMLElement>('[style*="height: 2px"]');
    expect(stripe?.style.height).toBe("2px");
    expect(stripe?.style.backgroundColor).toBe("rgb(51, 68, 85)");
  });

  it("in the desktop shell neither the wash nor the stripe renders", async () => {
    window.runkitShell = { version: "1.0.0", platform: "darwin" };
    renderLayout(accented);
    const wrapper = await washWrapper();
    expect(wrapper.className).toContain("bg-bg-chrome");
    expect(wrapper.style.backgroundColor).toBe("");
    expect(wrapper.querySelector('[style*="height: 2px"]')).toBeNull();
  });

  it("paints bg-bg-chrome with no inline background when no instance accent is set", async () => {
    renderLayout(noAccent);
    const wrapper = await washWrapper();
    expect(wrapper.className).toContain("bg-bg-chrome");
    expect(wrapper.style.backgroundColor).toBe("");
  });

  it("the inline washHex overrides the chrome class when an accent is set", async () => {
    renderLayout(accented);
    const wrapper = await washWrapper();
    expect(wrapper.className).toContain("bg-bg-chrome");
    expect(wrapper.style.backgroundColor).toBe("rgb(17, 34, 51)");
  });
});

describe("TERMINAL_LINK_EVENT routing (AppLayout)", () => {
  function TerminalLinkHarness({ initialEntry = "/" }: { initialEntry?: string } = {}) {
    const rootRoute = createRootRoute({
      validateSearch: validateAppLayoutSearch,
      component: () => (
        <ThemeProvider>
          <ToastProvider>
            <InstanceAccentProvider>
              <InstanceNameProvider>
                <ChromeProvider>
                  <ZenProvider>
                    <FocusedTerminalProvider>
                      <OptimisticProvider>
                        <TopBarSlotProvider>
                          <FocusedPaneProvider>
                            <MetricsProvider value={null}>
                              <HostMetricsProvider value={null}>
                                <StandaloneSessionContextProvider
                                  value={{
                                    currentServer: null,
                                    servers: [],
                                    serversLoaded: true,
                                    sessionsByServer: new Map(),
                                    isConnectedByServer: new Map(),
                                  }}
                                >
                                  <Outlet />
                                </StandaloneSessionContextProvider>
                              </HostMetricsProvider>
                            </MetricsProvider>
                          </FocusedPaneProvider>
                        </TopBarSlotProvider>
                      </OptimisticProvider>
                    </FocusedTerminalProvider>
                  </ZenProvider>
                </ChromeProvider>
              </InstanceNameProvider>
            </InstanceAccentProvider>
          </ToastProvider>
        </ThemeProvider>
      ),
    });
    const appLayoutRoute = createRoute({
      getParentRoute: () => rootRoute,
      id: "app-layout",
      component: AppLayout,
    });
    const hostStubRoute = createRoute({
      getParentRoute: () => appLayoutRoute,
      path: "/",
      component: () => <div data-testid="host-stub" />,
    });
    const planStubRoute = createRoute({
      getParentRoute: () => appLayoutRoute,
      path: "/plan/$id",
      component: () => <div data-testid="plan-stub" />,
    });
    const workspaceIndexStubRoute = createRoute({
      getParentRoute: () => appLayoutRoute,
      path: "/workspace",
      component: () => <div data-testid="workspace-stub" />,
    });
    const workspaceStubRoute = createRoute({
      getParentRoute: () => appLayoutRoute,
      path: "/workspace/$workspace",
      component: () => <div data-testid="workspace-stub" />,
    });
    const workspaceTabStubRoute = createRoute({
      getParentRoute: () => appLayoutRoute,
      path: "/workspace/$workspace/$tab",
      component: () => <div data-testid="workspace-tab-stub" />,
    });
    const routeTree = rootRoute.addChildren([
      appLayoutRoute.addChildren([
        hostStubRoute,
        planStubRoute,
        workspaceIndexStubRoute,
        workspaceStubRoute,
        workspaceTabStubRoute,
      ]),
    ]);
    const router = createRouter({
      routeTree,
      history: createMemoryHistory({ initialEntries: [initialEntry] }),
    });
    return { router, rendered: render(<RouterProvider router={router} />) };
  }

  afterEach(() => {
    delete window.runkitShell;
    cleanup();
    vi.restoreAllMocks();
    localStorage.clear();
  });

  it("opens external terminal link via window.open synchronously", async () => {
    const openSpy = vi.spyOn(window, "open").mockReturnValue(null);
    TerminalLinkHarness();
    await waitFor(() => screen.getByTestId("host-stub"));

    act(() => {
      dispatchTerminalLink({
        uri: "https://github.com/sahil87/hexokit/pull/1394",
        mode: "external",
        server: "",
        windowId: "",
      });
    });

    expect(openSpy).toHaveBeenCalledWith(
      "https://github.com/sahil87/hexokit/pull/1394",
      "_blank",
      "noopener,noreferrer",
    );
  });

  it("navigates in-app via TanStack Router for same-origin /workspace, /grid, and /plan links", async () => {
    const tabId = "tab_01JH8888888888888888888888";
    const sfcId = "sfc_01JH9999999999999999999999";
    const openSpy = vi.spyOn(window, "open").mockReturnValue(null);
    const { router } = TerminalLinkHarness();
    await waitFor(() => screen.getByTestId("host-stub"));

    act(() => {
      dispatchTerminalLink({
        uri: `${window.location.origin}/workspace/alpha/${tabId}#${sfcId}`,
        mode: "internal",
        server: "",
        windowId: "",
      });
    });

    await waitFor(() => {
      expect(router.state.location.pathname).toBe(`/workspace/alpha/${tabId}`);
      expect(router.state.location.hash).toBe(sfcId);
    });

    act(() => {
      dispatchTerminalLink({
        uri: `${window.location.origin}/grid/beta/${tabId}#webview`,
        mode: "internal",
        server: "",
        windowId: "",
      });
    });

    await waitFor(() => {
      expect(router.state.location.pathname).toBe(`/workspace/beta/${tabId}`);
      expect(router.state.location.hash).toBe("webview");
    });

    act(() => {
      dispatchTerminalLink({
        uri: `${window.location.origin}/plan/a8be2eda5241?settings=general`,
        mode: "internal",
        server: "",
        windowId: "",
      });
    });

    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/plan/a8be2eda5241");
      expect(router.state.location.search).toMatchObject({ settings: "general" });
    });

    expect(openSpy).not.toHaveBeenCalled();
  });

  it("routes Desktop Shell remote-host Grid canonical URLs via openShellHostPath", async () => {
    const tabId = "tab_01JH8888888888888888888888";
    const sfcId = "sfc_01JH9999999999999999999999";
    const openSpy = vi.spyOn(window, "open").mockReturnValue(null);
    const openPath = vi.fn().mockResolvedValue({ ok: true });
    const list = vi.fn().mockResolvedValue({
      ok: true,
      hosts: [
        {
          id: "host-remote",
          name: "loom2",
          url: "http://127.0.0.1:6123",
          canonicalUrl: "https://hk-loom2.tail1234.ts.net",
          active: false,
        },
      ],
    });
    window.runkitShell = {
      version: "1.0.0",
      platform: "darwin",
      hosts: {
        list,
        add: vi.fn(),
        remove: vi.fn(),
        switch: vi.fn(),
        probe: vi.fn(),
        check: vi.fn(),
        openPath,
      },
    };

    TerminalLinkHarness();
    await waitFor(() => screen.getByTestId("host-stub"));
    await waitFor(() => expect(list).toHaveBeenCalled());
    await act(async () => {});

    act(() => {
      dispatchTerminalLink({
        uri: `https://hk-loom2.tail1234.ts.net/workspace/work/${tabId}#${sfcId}`,
        mode: "internal",
        server: "",
        windowId: "",
      });
    });

    await waitFor(() => {
      expect(openPath).toHaveBeenCalledWith("host-remote", `/workspace/work/${tabId}#${sfcId}`);
    });
    expect(openSpy).not.toHaveBeenCalled();
  });

  it("opens non-Grid internal links externally via window.open and shows Copy toast for file links", async () => {
    const openSpy = vi.spyOn(window, "open").mockReturnValue(null);
    TerminalLinkHarness();
    await waitFor(() => screen.getByTestId("host-stub"));

    act(() => {
      dispatchTerminalLink({
        uri: "https://example.com/docs",
        mode: "internal",
        server: "",
        windowId: "",
      });
    });
    expect(openSpy).toHaveBeenCalledWith(
      "https://example.com/docs",
      "_blank",
      "noopener,noreferrer",
    );

    act(() => {
      dispatchTerminalLink({
        kind: "file",
        uri: "src/app.tsx:42",
        path: "src/app.tsx",
        line: 42,
        server: "",
        windowId: "",
      });
    });

    expect(await screen.findByRole("button", { name: "Copy" })).toBeInTheDocument();
  });
});

describe("AppLayout WorkspaceLauncherOverlay wiring", () => {
  stubMatchMedia(() => false);
  afterEach(() => {
    cleanup();
  });

  function renderLauncherApp() {
    const noAccent: InstanceAccent = {
      color: null,
      isExplicit: false,
      stripeHex: null,
      washHex: null,
      titlebarHex: null,
      setColor: () => {},
    };
    const rootRoute = createRootRoute({
      component: () => (
        <ThemeProvider>
          <ToastProvider>
            <InstanceAccentValueProvider value={noAccent}>
              <InstanceNameProvider>
                <ChromeProvider>
                  <ZenProvider>
                    <FocusedTerminalProvider>
                      <OptimisticProvider>
                        <TopBarSlotProvider>
                          <FocusedPaneProvider>
                            <MetricsProvider value={null}>
                              <HostMetricsProvider value={null}>
                                <StandaloneSessionContextProvider
                                  value={{
                                    currentServer: null,
                                    servers: [],
                                    serversLoaded: true,
                                    sessionsByServer: new Map(),
                                    isConnectedByServer: new Map(),
                                  }}
                                >
                                  <Outlet />
                                </StandaloneSessionContextProvider>
                              </HostMetricsProvider>
                            </MetricsProvider>
                          </FocusedPaneProvider>
                        </TopBarSlotProvider>
                      </OptimisticProvider>
                    </FocusedTerminalProvider>
                  </ZenProvider>
                </ChromeProvider>
              </InstanceNameProvider>
            </InstanceAccentValueProvider>
          </ToastProvider>
        </ThemeProvider>
      ),
    });
    const layoutRoute = createRoute({
      getParentRoute: () => rootRoute,
      id: "app",
      component: AppLayout,
    });
    const indexRoute = createRoute({
      getParentRoute: () => layoutRoute,
      path: "/",
      component: () => <div data-testid="host-leaf" />,
    });
    const router = createRouter({
      routeTree: rootRoute.addChildren([layoutRoute.addChildren([indexRoute])]),
      history: createMemoryHistory({ initialEntries: ["/"] }),
    });
    return render(<RouterProvider router={router} />);
  }

  it("opens WorkspaceLauncherOverlay via requestWorkspaceLauncher", async () => {
    const { requestWorkspaceLauncher } = await import("@/lib/workspace-launcher");
    const { unmount } = renderLauncherApp();
    await waitFor(() => screen.getByTestId("host-leaf"));

    act(() => {
      requestWorkspaceLauncher();
    });
    await waitFor(() =>
      expect(screen.getByRole("dialog", { name: "New Workspace and Containers" })).toBeInTheDocument(),
    );
    unmount();
    await act(async () => {
      await new Promise((r) => setTimeout(r, 30));
    });
  });

  it("restores H2 hold-dial on create-server: quick tap opens NewSheet, hold + ArrowDown blooms WorkspaceLauncherOverlay", async () => {
    window.runkitShell = { version: "1.0.0", platform: "linux" };
    try {
      const { unmount } = renderLauncherApp();
      await waitFor(() => screen.getByTestId("host-leaf"));

      fireEvent.keyDown(window, { code: "KeyN", key: "N", ctrlKey: true, shiftKey: true });
      fireEvent.keyUp(window, { code: "KeyN", key: "N", ctrlKey: true, shiftKey: true });
      await waitFor(() =>
        expect(screen.getByRole("dialog", { name: "New" })).toBeInTheDocument(),
      );
      fireEvent.keyDown(document, { key: "Escape", code: "Escape" });
      await waitFor(() =>
        expect(screen.queryByRole("dialog", { name: "New" })).toBeNull(),
      );

      fireEvent.keyDown(window, { code: "KeyN", key: "N", ctrlKey: true, shiftKey: true });
      await act(async () => {
        await new Promise((r) => setTimeout(r, 240));
      });
      expect(screen.getByTestId("workspace-launcher-overlay")).toHaveAttribute("data-phase", "holding");
      fireEvent.keyDown(window, { key: "ArrowDown" });
      await waitFor(() =>
        expect(screen.getByRole("dialog", { name: "New Workspace and Containers" })).toBeInTheDocument(),
      );
      fireEvent.keyUp(window, { code: "KeyN", key: "N", ctrlKey: true, shiftKey: true });

      unmount();
      await act(async () => {
        await new Promise((r) => setTimeout(r, 30));
      });
    } finally {
      delete window.runkitShell;
    }
  });
});
