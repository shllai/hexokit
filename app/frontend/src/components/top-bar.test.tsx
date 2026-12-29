import { describe, it, expect, vi, afterEach, beforeEach } from "vitest";
import { render, screen, cleanup, fireEvent, act, waitFor, within } from "@testing-library/react";
import { TopBar } from "./top-bar";
import { STAGE_COLUMN_GAP_PX, STAGE_PADDING_PX } from "@/components/shell/shell";
import { TopBarOverflowMenu } from "./top-bar-overflow-menu";
import { TIP_OPEN_DELAY_MS } from "@/components/tip";
import { ChromeProvider } from "@/contexts/chrome-context";
import { InstanceNameValueProvider } from "@/contexts/instance-name-context";
import { InstanceAccentValueProvider } from "@/contexts/instance-accent-context";
import { HostMetricsProvider, MetricsProvider, StandaloneSessionContextProvider } from "@/contexts/session-context";
import { ThemeProvider } from "@/contexts/theme-context";
import { ShellHostsProvider } from "@/components/desktop-shell/shell-hosts-context";
import { ShellTitlebarStrip } from "@/components/desktop-shell/titlebar-strip";
import { useSettingsDialog } from "@/contexts/settings-dialog-context";
import { ToastProvider } from "@/components/toast";
import { FocusedTerminalProvider } from "@/contexts/focused-terminal-context";
import { PaletteActionsProvider } from "@/contexts/palette-actions-context";
import { PlanQueueContext, type PlanQueueState } from "@/contexts/plan-context";
import { stubMatchMedia } from "@/test-utils/match-media";
import { TestSettingsDialogProvider } from "@/test-utils/settings-dialog";
import { getQuakeMachineState, setQuakeMachineState } from "@/lib/quake-terminal";

const mockNavigate = vi.fn();
const mockHistoryBack = vi.fn();
const mockHistoryForward = vi.fn();
vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => mockNavigate,
  useRouter: () => ({ history: { back: mockHistoryBack, forward: mockHistoryForward } }),
}));

vi.mock("@/components/new-split-button", () => ({
  NewSplitButton: ({ mode, iconOnly }: { mode: string; iconOnly?: boolean }) => (
    <div data-testid="new-split" data-mode={mode} data-icon-only={String(Boolean(iconOnly))} />
  ),
}));

function renderTopBar(overrides: Partial<React.ComponentProps<typeof TopBar>> = {}) {
  return render(
    <ToastProvider>
      <FocusedTerminalProvider>
        <ThemeProvider>
          <TestSettingsDialogProvider>
            <ChromeProvider>
              <PaletteActionsProvider globalActions={[]}>
                <TopBar
                  mode="host"
                  sessions={[]}
                  currentSession={null}
                  currentWindow={null}
                  sessionName=""
                  windowName=""
                  sidebarOpen={false}
                  server=""
                  onNavigate={vi.fn()}
                  onToggleSidebar={vi.fn()}
                  {...overrides}
                />
              </PaletteActionsProvider>
            </ChromeProvider>
          </TestSettingsDialogProvider>
        </ThemeProvider>
      </FocusedTerminalProvider>
    </ToastProvider>,
  );
}

describe("TopBar", () => {
  beforeEach(() => {
    stubMatchMedia((query) => !query.includes("pointer: coarse"));
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  describe("universal center heading", () => {
    it("renders the solo `Host` word (no prefix, no name) in host mode", () => {
      renderTopBar({ mode: "host" });
      expect(screen.getByLabelText("Host")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: /Rename/ })).not.toBeInTheDocument();
      expect(screen.queryByText(/^(Plan|Workspace):$/)).not.toBeInTheDocument();
    });

    it("renders `Plan: <name>` display heading in plan mode", () => {
      renderTopBar({ mode: "plan", planId: "p1", planName: "Grid Migration" });
      expect(screen.getByLabelText("Plan Grid Migration")).toBeInTheDocument();
      expect(screen.getByText("Plan:", { exact: true })).toBeInTheDocument();
    });

    it("renders `Workspace: <name>` display heading in workspace mode without active tab", () => {
      renderTopBar({ mode: "workspace", server: "alpha", sessionName: "Alpha", windowName: "" });
      expect(screen.getByLabelText("Workspace Alpha")).toBeInTheDocument();
      expect(screen.getByText("Workspace:", { exact: true })).toBeInTheDocument();
    });
  });

  describe("history nav arrows", () => {
    it("renders ◀ ▶ browser-history arrows on host and workspace modes and wires them to router.history", () => {
      renderTopBar({ mode: "host" });
      fireEvent.click(screen.getByRole("button", { name: "Go back" }));
      fireEvent.click(screen.getByRole("button", { name: "Go forward" }));
      expect(mockHistoryBack).toHaveBeenCalledTimes(1);
      expect(mockHistoryForward).toHaveBeenCalledTimes(1);
      cleanup();

      renderTopBar({ mode: "workspace", server: "alpha", sessionName: "Alpha", windowName: "" });
      expect(screen.getByRole("button", { name: "Go back" })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Go forward" })).toBeInTheDocument();
    });
  });

  it("renders the brand as the left-most root crumb linking to /", () => {
    renderTopBar({ mode: "host" });
    const homeLink = screen.getByRole("link", { name: "HexoKit home" });
    expect(homeLink).toHaveAttribute("href", "/");
    expect(screen.getByText("HexoKit")).toBeInTheDocument();
  });

  it("renders the hamburger as the first left-cluster element, before and OUTSIDE the breadcrumb nav", () => {
    renderTopBar({ mode: "host" });
    const nav = screen.getByRole("navigation", { name: "Breadcrumb" });
    const hamburger = screen.getByRole("button", { name: "Toggle navigation" });
    expect(nav).not.toContainElement(hamburger);
    expect(Boolean(hamburger.compareDocumentPosition(nav) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);
  });

  describe("sidebar head (full-height sidebar)", () => {
    const stubDesktop = () => stubMatchMedia((q) => q.includes("min-width"));

    beforeEach(() => {
      stubDesktop();
    });

    it("paints the head over the bar's left end: brand link + toggle inside it, each once", () => {
      renderTopBar({ sidebarOpen: true });
      const header = screen.getByRole("banner");
      expect(screen.getAllByRole("link", { name: "HexoKit home" })).toHaveLength(1);
      expect(screen.getAllByRole("button", { name: "Toggle navigation" })).toHaveLength(1);
      expect(header.style.paddingLeft).toBe(`${220 + STAGE_PADDING_PX + STAGE_COLUMN_GAP_PX + 12}px`);
    });

    it("renders no head with the sidebar closed", () => {
      renderTopBar({ sidebarOpen: false });
      const header = screen.getByRole("banner");
      expect(header.style.paddingLeft).toBe("");
    });

    it("renders no head on a mobile viewport even with the sidebar open", () => {
      stubMatchMedia((q) => q.includes("pointer: coarse") || q.includes("max-width"));
      renderTopBar({ sidebarOpen: true });
      const header = screen.getByRole("banner");
      expect(header.style.paddingLeft).toBe("");
    });
  });

  it("renders NO connection dot in ANY mode", () => {
    for (const mode of ["host", "plan", "workspace"] as const) {
      cleanup();
      renderTopBar({
        mode,
        ...(mode === "plan" ? { planId: "p1", planName: "Grid" } : {}),
        ...(mode === "workspace" ? { server: "alpha", sessionName: "Alpha" } : {}),
      });
      expect(screen.queryByTestId("top-bar-connection-dot")).not.toBeInTheDocument();
    }
  });

  describe("terminal-font — MENU-ONLY stepper row in workspace mode", () => {
    it("renders the stepper row in workspace mode and omits it in host mode", () => {
      renderTopBar({ mode: "workspace", server: "alpha", sessionName: "Alpha" });
      act(() => fireEvent.click(screen.getByLabelText("More controls")));
      const menu = within(screen.getByRole("menu", { name: "More controls" }));
      expect(menu.getByRole("group", { name: "Terminal font size" })).toBeInTheDocument();
      expect(menu.getByRole("button", { name: "Increase terminal font" })).toBeInTheDocument();
      expect(menu.getByRole("button", { name: "Decrease terminal font" })).toBeInTheDocument();
      cleanup();

      renderTopBar({ mode: "host" });
      act(() => fireEvent.click(screen.getByLabelText("More controls")));
      const hostMenu = within(screen.getByRole("menu", { name: "More controls" }));
      expect(hostMenu.queryByRole("group", { name: "Terminal font size" })).not.toBeInTheDocument();
    });
  });

  describe("RefreshButton", () => {
    const reloadSpy = vi.fn();
    let savedLocation: Location;

    beforeEach(() => {
      reloadSpy.mockReset();
      savedLocation = window.location;
      Object.defineProperty(window, "location", {
        configurable: true,
        value: { ...savedLocation, href: "http://localhost:3000/", reload: reloadSpy },
      });
    });

    afterEach(() => {
      Object.defineProperty(window, "location", { configurable: true, value: savedLocation });
    });

    it("calls window.location.reload() when clicked, or onRefresh in plan mode", () => {
      renderTopBar({ mode: "host" });
      fireEvent.click(screen.getByLabelText("Refresh page"));
      expect(reloadSpy).toHaveBeenCalledTimes(1);
      cleanup();

      const onRefreshPlan = vi.fn();
      renderTopBar({ mode: "plan", planId: "p1", planName: "Grid", onRefreshPlan });
      fireEvent.click(screen.getByLabelText("Refresh plan"));
      expect(onRefreshPlan).toHaveBeenCalledTimes(1);
      expect(reloadSpy).toHaveBeenCalledTimes(1);
    });

    it("Shift+click force-reloads", async () => {
      const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(null, { status: 200 }));
      renderTopBar({ mode: "host" });
      fireEvent.click(screen.getByLabelText("Refresh page"), { shiftKey: true });
      await waitFor(() => expect(reloadSpy).toHaveBeenCalledTimes(1));
      expect(fetchSpy).toHaveBeenCalledWith("http://localhost:3000/", { cache: "reload" });
    });
  });

  describe("overflow chevron + menu", () => {
    it("renders the always-visible chevron in all page modes", () => {
      for (const mode of ["host", "plan", "workspace"] as const) {
        cleanup();
        renderTopBar({ mode, ...(mode === "plan" ? { planId: "p1" } : {}) });
        expect(screen.getByLabelText("More controls")).toBeInTheDocument();
      }
    });

    it("renders NO section labels when the menu holds only the version row", () => {
      render(
        <ToastProvider>
          <ThemeProvider>
            <TestSettingsDialogProvider>
              <TopBarOverflowMenu rows={[]} updateOverflowed={false} />
            </TestSettingsDialogProvider>
          </ThemeProvider>
        </ToastProvider>,
      );
      fireEvent.click(screen.getByLabelText("More controls"));
      const menu = screen.getByRole("menu", { name: "More controls" });
      expect(within(menu).queryByText("View")).not.toBeInTheDocument();
      expect(within(menu).queryByText("App")).not.toBeInTheDocument();
    });

    it("closes on Escape and returns focus to the chevron", () => {
      renderTopBar({ mode: "host" });
      const chevron = screen.getByLabelText("More controls");
      fireEvent.click(chevron);
      expect(screen.getByRole("menu", { name: "More controls" })).toBeInTheDocument();
      fireEvent.keyDown(document, { key: "Escape" });
      expect(screen.queryByRole("menu", { name: "More controls" })).not.toBeInTheDocument();
      expect(chevron).toHaveFocus();
    });
  });

  describe("safe-area top padding gated on isShell()", () => {
    afterEach(() => {
      delete window.runkitShell;
    });

    it("keeps pt-[env(safe-area-inset-top)] on the header in browsers/PWA", () => {
      renderTopBar();
      expect(screen.getByRole("banner").className).toContain("pt-[env(safe-area-inset-top)]");
    });

    it("drops pt-[env(safe-area-inset-top)] inside the desktop shell", () => {
      window.runkitShell = { version: "1.0.0", platform: "darwin" };
      renderTopBar();
      expect(screen.getByRole("banner").className).not.toContain("pt-[env(safe-area-inset-top)]");
    });
  });

  describe("settings gear + App-section chrome rows", () => {
    function SettingsState() {
      const { isOpen, activeTab } = useSettingsDialog();
      return (
        <span data-testid="settings-open-state">
          {isOpen ? `open:${activeTab}` : "closed"}
        </span>
      );
    }

    function renderTopBarWithSettingsProbe(
      overrides: Partial<React.ComponentProps<typeof TopBar>> = {},
    ) {
      return render(
        <ToastProvider>
          <FocusedTerminalProvider>
            <ThemeProvider>
              <TestSettingsDialogProvider>
                <ChromeProvider>
                  <SettingsState />
                  <TopBar
                    mode="workspace"
                    sessions={[]}
                    currentSession={null}
                    currentWindow={null}
                    sessionName="Alpha"
                    windowName=""
                    sidebarOpen={false}
                    server="alpha"
                    onNavigate={vi.fn()}
                    onToggleSidebar={vi.fn()}
                    {...overrides}
                  />
                </ChromeProvider>
              </TestSettingsDialogProvider>
            </ThemeProvider>
          </FocusedTerminalProvider>
        </ToastProvider>,
      );
    }

    it("renders the Settings gear on ALL three modes", () => {
      for (const mode of ["host", "plan", "workspace"] as const) {
        cleanup();
        renderTopBar({ mode, ...(mode === "plan" ? { planId: "p1" } : {}) });
        expect(screen.getByLabelText("Open settings")).toBeInTheDocument();
      }
    });

    it("toggles Settings open/closed from the gear button", () => {
      renderTopBarWithSettingsProbe();
      const gear = () => screen.getByLabelText("Open settings");
      expect(screen.getByTestId("settings-open-state")).toHaveTextContent("closed");
      fireEvent.click(gear());
      expect(screen.getByTestId("settings-open-state")).toHaveTextContent("open");
      expect(gear()).toHaveAttribute("aria-pressed", "true");
      fireEvent.click(gear());
      expect(screen.getByTestId("settings-open-state")).toHaveTextContent("closed");
      expect(gear()).toHaveAttribute("aria-pressed", "false");
    });

    it("swaps the L3 slot to What's new while the desktop sidebar head is shown, moving Settings to the menu", () => {
      stubMatchMedia((q) => q.includes("min-width"));
      renderTopBar({ mode: "workspace", sidebarOpen: true, server: "alpha" });
      expect(screen.getByLabelText("What's new")).toBeInTheDocument();
      expect(screen.queryByLabelText("Open settings")).not.toBeInTheDocument();

      act(() => fireEvent.click(screen.getByLabelText("More controls")));
      const menu = within(screen.getByRole("menu", { name: "More controls" }));
      expect(menu.getByRole("menuitem", { name: "Settings" })).toBeInTheDocument();
    });

    describe("View-section zoom rows in workspace mode", () => {
      afterEach(() => {
        delete window.runkitShell;
      });

      function installZoomShell(change?: (step: string) => Promise<unknown>) {
        window.runkitShell = {
          version: "test",
          platform: "linux",
          prefs: {
            get: async () => ({ ok: true, prefs: { viewer: {}, view: { zoomLevel: 0.5 } } }),
            set: vi.fn(),
          },
          view: { onZoomChanged: () => () => {}, ...(change ? { change } : {}) },
        };
      }

      function openViewMenu() {
        act(() => fireEvent.click(screen.getByLabelText("More controls")));
        return within(screen.getByRole("menu", { name: "More controls" }));
      }

      it("orders Terminal · App zoom with a one-line Terminal label", () => {
        renderTopBar({ mode: "workspace", server: "alpha" });
        const menu = openViewMenu();
        const terminal = menu.getByRole("group", { name: "Terminal font size" });
        const appZoom = menu.getByRole("group", { name: "App zoom" });
        expect(Boolean(terminal.compareDocumentPosition(appZoom) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);
        expect(within(terminal).getByText("Terminal")).toHaveClass("whitespace-nowrap");
      });

      it("steps the shell zoom live from the menu and keeps the menu open", async () => {
        const change = vi.fn((_step: string) => Promise.resolve({ ok: true }));
        installZoomShell(change);
        renderTopBar({ mode: "workspace", server: "alpha" });
        const menu = openViewMenu();
        const appZoom = within(menu.getByRole("group", { name: "App zoom" }));
        expect(await appZoom.findByText("110%")).toBeInTheDocument();
        fireEvent.click(appZoom.getByRole("button", { name: "Zoom in" }));
        fireEvent.click(appZoom.getByRole("button", { name: "Zoom out" }));
        expect(change.mock.calls.map(([step]) => step)).toEqual(["in", "out"]);
        expect(screen.getByRole("menu", { name: "More controls" })).toBeInTheDocument();
      });

      it("opens Settings at the Zoom group from the cog and closes the menu", () => {
        renderTopBarWithSettingsProbe();
        const menu = openViewMenu();
        const cogs = menu.getAllByRole("button", { name: "Zoom settings" });
        expect(cogs).toHaveLength(1);
        fireEvent.click(cogs[0]);
        expect(screen.getByTestId("settings-open-state")).toHaveTextContent("open:appearance");
        expect(screen.queryByRole("menu", { name: "More controls" })).not.toBeInTheDocument();
      });
    });

    it("the Help row's first entry links externally to HELP_URL and Keyboard shortcuts opens Shortcuts tab", () => {
      renderTopBarWithSettingsProbe();
      act(() => fireEvent.click(screen.getByLabelText("More controls")));
      const menu = screen.getByRole("menu", { name: "More controls" });
      fireEvent.click(within(menu).getByRole("menuitem", { name: "Help" }));
      const help = within(menu).getByRole("menuitem", { name: /HexoKit docs/ });
      expect(help).toHaveAttribute("href", "https://hexokit.com/docs/");
      expect(help).toHaveAttribute("target", "_blank");

      const row = within(menu).getByRole("menuitem", { name: "Keyboard shortcuts" });
      act(() => fireEvent.click(row));
      expect(screen.getByTestId("settings-open-state")).toHaveTextContent("open:shortcuts");
    });
  });
});

describe("TopBar operator launcher", () => {
  const stubDesktop = () =>
    stubMatchMedia(
      (q) =>
        q.includes("prefers-color-scheme: dark") ||
        q.includes("prefers-reduced-motion") ||
        q.includes("min-width"),
    );

  const proto = HTMLElement.prototype;
  const savedOffset = Object.getOwnPropertyDescriptor(proto, "offsetWidth");
  const savedClient = Object.getOwnPropertyDescriptor(proto, "clientWidth");
  const FULL_PX = 100;
  const LABEL_PX = 70;
  const COMPACT_PX = 30;
  const stubWidths = (cellClientWidth: number) => {
    Object.defineProperty(proto, "offsetWidth", {
      configurable: true,
      get(this: HTMLElement) {
        const launcher = this.matches("[data-quake-terminal]") ? this : this.querySelector("[data-quake-terminal]");
        if (launcher) {
          if (!launcher.textContent?.includes("Operator")) return COMPACT_PX;
          return launcher.querySelector("kbd") ? FULL_PX : LABEL_PX;
        }
        return COMPACT_PX;
      },
    });
    Object.defineProperty(proto, "clientWidth", { configurable: true, get: () => cellClientWidth });
  };

  beforeEach(() => {
    stubDesktop();
    setQuakeMachineState("rest");
  });
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    if (savedOffset) Object.defineProperty(proto, "offsetWidth", savedOffset);
    else delete (proto as unknown as Record<string, unknown>).offsetWidth;
    if (savedClient) Object.defineProperty(proto, "clientWidth", savedClient);
    else delete (proto as unknown as Record<string, unknown>).clientWidth;
  });

  const ROOMY = 226;
  const LABEL_ROW = ROOMY - (FULL_PX - LABEL_PX);

  it("mounts in the right cluster across host, plan, and workspace modes", () => {
    stubWidths(2000);
    for (const overrides of [
      { mode: "host" as const },
      { mode: "plan" as const, planId: "p1", planName: "Grid" },
      { mode: "workspace" as const, server: "alpha", sessionName: "Alpha" },
    ]) {
      renderTopBar(overrides);
      const launcher = screen.getByTestId("quake-launcher");
      expect(screen.getByTestId("top-bar-right")).toContainElement(launcher);
      expect(launcher).toHaveTextContent("Operator");
      cleanup();
    }
  });

  it("folds full → label → glyph before overflowing", () => {
    stubWidths(ROOMY);
    renderTopBar({ mode: "host" });
    expect(screen.getByTestId("quake-launcher").querySelector("kbd")).not.toBeNull();
    cleanup();

    stubWidths(LABEL_ROW);
    renderTopBar({ mode: "host" });
    const labelOnly = screen.getByTestId("quake-launcher");
    expect(labelOnly).toHaveTextContent("Operator");
    expect(labelOnly.querySelector("kbd")).toBeNull();
    cleanup();

    stubWidths(LABEL_ROW - 1);
    renderTopBar({ mode: "host" });
    expect(screen.getByTestId("quake-launcher")).toHaveAttribute("aria-label", "Operator");
  });

  it("opens the operator drawer from the overflowed menu row", () => {
    stubWidths(COMPACT_PX + 42 - 1);
    renderTopBar({ mode: "host" });
    act(() => fireEvent.click(screen.getByLabelText("More controls")));
    const row = within(screen.getByRole("menu", { name: "More controls" })).getByRole("menuitem", { name: /Operator/ });
    act(() => fireEvent.click(row));
    expect(getQuakeMachineState()).toBe("open");
  });
});

describe("TopBar two-row desktop chrome portals", () => {
  beforeEach(() => {
    stubMatchMedia((q) => q.includes("min-width"));
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
    delete window.runkitShell;
    localStorage.clear();
  });

  function renderTwoRow(opts: {
    mode?: "workspace" | "plan" | "host";
    sidebarOpen?: boolean;
  } = {}) {
    const mode = opts.mode ?? "workspace";
    const sidebarOpen = opts.sidebarOpen ?? true;
    const leftDiv = document.createElement("div");
    const toolDiv = document.createElement("div");
    document.body.append(leftDiv, toolDiv);

    const utils = render(
      <ToastProvider>
        <FocusedTerminalProvider>
          <ThemeProvider>
            <TestSettingsDialogProvider>
              <ChromeProvider>
                <StandaloneSessionContextProvider value={{}}>
                  <PaletteActionsProvider globalActions={[]}>
                    <ShellHostsProvider>
                      <TopBar
                        mode={mode}
                        leftSlot={leftDiv}
                        toolSlot={toolDiv}
                        sessions={[]}
                        currentSession={null}
                        currentWindow={null}
                        sessionName={mode === "workspace" ? "Alpha" : ""}
                        windowName=""
                        planId={mode === "plan" ? "p1" : undefined}
                        planName={mode === "plan" ? "Grid" : undefined}
                        sidebarOpen={sidebarOpen}
                        server={mode === "host" ? "" : "alpha"}
                        onNavigate={vi.fn()}
                        onToggleSidebar={vi.fn()}
                      />
                    </ShellHostsProvider>
                  </PaletteActionsProvider>
                </StandaloneSessionContextProvider>
              </ChromeProvider>
            </TestSettingsDialogProvider>
          </ThemeProvider>
        </FocusedTerminalProvider>
      </ToastProvider>,
    );
    return {
      ...utils,
      leftDiv,
      toolDiv,
      cleanupPortals: () => {
        utils.unmount();
        leftDiv.remove();
        toolDiv.remove();
      },
    };
  }

  it("portals SidebarToggle + HistoryNav to leftSlot and creation button + vertical ⋮ to toolSlot across all desktop modes", () => {
    for (const mode of ["workspace", "plan", "host"] as const) {
      const { leftDiv, toolDiv, cleanupPortals } = renderTwoRow({ mode, sidebarOpen: true });
      expect(within(leftDiv).getByRole("button", { name: "Toggle navigation" })).toBeInTheDocument();
      expect(within(leftDiv).getByRole("button", { name: "Go back" })).toBeInTheDocument();
      expect(within(leftDiv).getByRole("button", { name: "Go forward" })).toBeInTheDocument();

      if (mode === "workspace") {
        expect(within(toolDiv).getByTestId("workspace-new-split")).toBeInTheDocument();
      } else {
        expect(within(toolDiv).getByTestId("new-split")).toHaveAttribute("data-mode", mode);
      }
      const moreBtn = within(toolDiv).getByRole("button", { name: "More controls" });
      expect(moreBtn.querySelector('[data-icon="more-vertical"]')).not.toBeNull();
      cleanupPortals();
    }
  });

  it("renders folded HostSquares in SidebarHead when inside Electron shell and [⬡] fallback when sidebar closed", async () => {
    window.runkitShell = {
      version: "1.2.3",
      platform: "darwin",
      servers: {
        list: vi.fn().mockResolvedValue({
          ok: true,
          servers: [
            { id: "a", name: "ws-01", url: "http://a:3000", active: true, accentColor: "#27b364" },
            { id: "b", name: "ws-02", url: "http://b:3000", active: false, accentColor: "#b78bfa" },
          ],
        }),
        switch: vi.fn().mockResolvedValue({ ok: true }),
      },
    };

    const open = renderTwoRow({ mode: "workspace", sidebarOpen: true });
    await waitFor(() => {
      expect(within(open.getByTestId("sidebar-head")).getAllByTestId("shell-host-square")).toHaveLength(2);
    });
    open.cleanupPortals();

    const closed = renderTwoRow({ mode: "workspace", sidebarOpen: false });
    expect(closed.queryByTestId("sidebar-head")).toBeNull();
    expect(closed.getByRole("link", { name: "HexoKit home" })).toBeInTheDocument();
    closed.cleanupPortals();
  });

  it("re-folds SidebarHead host squares when sidebar width changes and peeks hovered square in Row 1 Nameplate", async () => {
    const sixHosts = [
      { id: "h1", name: "alpha", url: "http://h1:3000", active: false },
      { id: "h2", name: "bravo", url: "http://h2:3000", active: false },
      { id: "h3", name: "charlie", url: "http://h3:3000", active: false },
      { id: "h4", name: "delta", url: "http://h4:3000", active: true },
      { id: "h5", name: "echo", url: "http://h5:3000", active: false },
      { id: "h6", name: "foxtrot", url: "http://h6:3000", active: false },
    ];
    window.runkitShell = {
      version: "1.2.3",
      platform: "darwin",
      servers: {
        list: vi.fn().mockResolvedValue({ ok: true, servers: sixHosts }),
        switch: vi.fn().mockResolvedValue({ ok: true }),
      },
    };

    const observerCbs = new Set<ResizeObserverCallback>();
    const roStub = class {
      constructor(cb: ResizeObserverCallback) {
        observerCbs.add(cb);
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    };
    vi.stubGlobal("ResizeObserver", roStub);

    let headWidth = 170;
    const origClientWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "clientWidth");
    const origOffsetWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "offsetWidth");
    Object.defineProperty(HTMLElement.prototype, "clientWidth", {
      configurable: true,
      get() {
        if (this.getAttribute("data-testid") === "sidebar-head") return headWidth;
        return origClientWidth?.get ? origClientWidth.get.call(this) : 0;
      },
    });
    Object.defineProperty(HTMLElement.prototype, "offsetWidth", {
      configurable: true,
      get() {
        if (this.getAttribute("aria-label") === "HexoKit home") return 76;
        return origOffsetWidth?.get ? origOffsetWidth.get.call(this) : 0;
      },
    });

    const leftDiv = document.createElement("div");
    const toolDiv = document.createElement("div");
    document.body.append(leftDiv, toolDiv);

    try {
      render(
        <ToastProvider>
          <FocusedTerminalProvider>
            <ThemeProvider>
              <TestSettingsDialogProvider>
                <ChromeProvider>
                  <StandaloneSessionContextProvider value={{}}>
                    <MetricsProvider value={null}>
                      <HostMetricsProvider value={null}>
                        <InstanceAccentValueProvider value={{ color: null, isExplicit: false, stripeHex: null, washHex: null, titlebarHex: null, setColor: vi.fn() }}>
                          <PaletteActionsProvider globalActions={[]}>
                            <ShellHostsProvider>
                              <ShellTitlebarStrip connected leftRef={() => {}} toolRef={() => {}} />
                              <TopBar
                                mode="workspace"
                                leftSlot={leftDiv}
                                toolSlot={toolDiv}
                                sessions={[]}
                                currentSession={null}
                                currentWindow={null}
                                sessionName="Alpha"
                                windowName=""
                                sidebarOpen
                                server="alpha"
                                onNavigate={vi.fn()}
                                onToggleSidebar={vi.fn()}
                              />
                            </ShellHostsProvider>
                          </PaletteActionsProvider>
                        </InstanceAccentValueProvider>
                      </HostMetricsProvider>
                    </MetricsProvider>
                  </StandaloneSessionContextProvider>
                </ChromeProvider>
              </TestSettingsDialogProvider>
            </ThemeProvider>
          </FocusedTerminalProvider>
        </ToastProvider>,
      );

      const head = screen.getByTestId("sidebar-head");
      await waitFor(() => {
        expect(within(head).getByTestId("shell-host-more")).toBeInTheDocument();
      });

      headWidth = 340;
      act(() => {
        for (const cb of observerCbs) cb([], {} as ResizeObserver);
      });
      await waitFor(() => {
        expect(within(head).getAllByTestId("shell-host-square")).toHaveLength(6);
      });

      const inactive = within(head)
        .getAllByTestId("shell-host-square")
        .find((el) => el.getAttribute("data-host-id") === "h1")!;
      fireEvent.pointerEnter(inactive);
      expect(screen.getByTestId("shell-nameplate-name")).toHaveTextContent("→ alpha");
    } finally {
      if (origClientWidth) Object.defineProperty(HTMLElement.prototype, "clientWidth", origClientWidth);
      if (origOffsetWidth) Object.defineProperty(HTMLElement.prototype, "offsetWidth", origOffsetWidth);
      leftDiv.remove();
      toolDiv.remove();
    }
  });
});

describe("TopBar workspace mode", () => {
  beforeEach(() => {
    stubMatchMedia((q) => q.includes("min-width"));
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  function renderWorkspaceTopBar(opts: {
    server?: string;
    sessionName?: string;
    windowName?: string;
    sidebarOpen?: boolean;
    paneActions?: React.ReactNode;
    isMobile?: boolean;
    planBound?: boolean;
    paletteActions?: Array<{ id: string; label: string; onSelect: () => void }>;
  } = {}) {
    if (opts.isMobile) {
      stubMatchMedia((query) => query.includes("max-width") || query.includes("pointer: coarse"));
    }
    const leftDiv = document.createElement("div");
    const toolDiv = document.createElement("div");
    document.body.append(leftDiv, toolDiv);

    const planValue: PlanQueueState | null = opts.planBound
      ? ({
          row: {
            slug_id: "plan-1",
            name: "Grid UI Polish",
            workspaces: [opts.server ?? "alpha"],
            counts: { needs_you: 2 },
          },
          unknownReason: null,
          detail: null,
          detailError: null,
          server: opts.server ?? "alpha",
          isOpen: false,
          openQueue: vi.fn(),
          closeQueue: vi.fn(),
          sweep: {} as PlanQueueState["sweep"],
        } as unknown as PlanQueueState)
      : null;

    const utils = render(
      <ToastProvider>
        <FocusedTerminalProvider>
          <ThemeProvider>
            <TestSettingsDialogProvider>
              <ChromeProvider>
                <StandaloneSessionContextProvider value={{}}>
                  <PaletteActionsProvider globalActions={opts.paletteActions ?? []}>
                    <PlanQueueContext.Provider value={planValue}>
                      <TopBar
                        mode="workspace"
                        leftSlot={opts.isMobile ? undefined : leftDiv}
                        toolSlot={opts.isMobile ? undefined : toolDiv}
                        terminalToolbar={
                          opts.windowName !== ""
                            ? {
                                connected: true,
                                showTelemetry: false,
                                paneActions: opts.paneActions,
                              }
                            : undefined
                        }
                        sessions={[]}
                        currentSession={null}
                        currentWindow={null}
                        sessionName={opts.sessionName ?? "Alpha"}
                        windowName={opts.windowName ?? "Build"}
                        sidebarOpen={opts.sidebarOpen ?? true}
                        server={opts.server ?? "alpha"}
                        onNavigate={vi.fn()}
                        onToggleSidebar={vi.fn()}
                      />
                    </PlanQueueContext.Provider>
                  </PaletteActionsProvider>
                </StandaloneSessionContextProvider>
              </ChromeProvider>
            </TestSettingsDialogProvider>
          </ThemeProvider>
        </FocusedTerminalProvider>
      </ToastProvider>,
    );

    return {
      ...utils,
      leftDiv,
      toolDiv,
      cleanupPortals: () => {
        utils.unmount();
        leftDiv.remove();
        toolDiv.remove();
      },
    };
  }

  it("renders two-row desktop chrome, + Tab, PlanPill, promoted paneActions, and clean overflow menu", () => {
    const origClientWidth = Object.getOwnPropertyDescriptor(HTMLElement.prototype, "clientWidth");
    Object.defineProperty(HTMLElement.prototype, "clientWidth", {
      configurable: true,
      get() {
        if (this.getAttribute("data-testid") === "top-bar-right") return 600;
        return origClientWidth?.get ? origClientWidth.get.call(this) : 0;
      },
    });
    const newTabSpy = vi.fn();
    const newWebviewSpy = vi.fn();
    const newWsSpy = vi.fn();
    const res = renderWorkspaceTopBar({
      planBound: true,
      paneActions: <button type="button" data-testid="promoted-solo-btn">Solo</button>,
      paletteActions: [
        { id: "grid:new-tab-terminal", label: "Grid: New Terminal Tab", onSelect: newTabSpy },
        { id: "grid:new-tab-webview", label: "Grid: New Webview Tab", onSelect: newWebviewSpy },
        { id: "grid:new-workspace", label: "Grid: New Workspace", onSelect: newWsSpy },
      ],
    });

    try {
      const plusTab = within(res.toolDiv).getByTestId("workspace-new-tab");
      expect(plusTab).toHaveTextContent("+ Tab");
      fireEvent.click(plusTab);
      expect(newTabSpy).toHaveBeenCalledTimes(1);

      fireEvent.click(within(res.toolDiv).getByTestId("workspace-new-caret"));
      const newMenu = screen.getByTestId("workspace-new-menu");
      fireEvent.click(within(newMenu).getByRole("menuitem", { name: "New Webview Tab" }));
      expect(newWebviewSpy).toHaveBeenCalledTimes(1);

      expect(within(res.toolDiv).getByTestId("plan-pill")).toHaveTextContent("Plan · Needs You (2)");
      expect(screen.getByTestId("workspace-tab-heading")).toBeInTheDocument();
      expect(screen.getByTestId("promoted-solo-btn")).toBeInTheDocument();

      fireEvent.click(within(res.toolDiv).getByRole("button", { name: "More controls" }));
      const menu = screen.getByRole("menu", { name: "More controls" });
      expect(within(menu).getByRole("menuitem", { name: /Operator/ })).toBeInTheDocument();
      expect(within(menu).getByRole("menuitem", { name: /Settings/ })).toBeInTheDocument();
      expect(within(menu).getByLabelText("App zoom")).toBeInTheDocument();
      expect(within(menu).queryByRole("menuitem", { name: /Split horizontal/ })).toBeNull();
      expect(within(menu).queryByRole("menuitem", { name: /Close pane/ })).toBeNull();
      expect(within(menu).queryByRole("menuitem", { name: /Copy tab link/ })).toBeNull();
      expect(within(menu).queryByRole("menuitemcheckbox", { name: /Fixed width/ })).toBeNull();
    } finally {
      if (origClientWidth) {
        Object.defineProperty(HTMLElement.prototype, "clientWidth", origClientWidth);
      } else {
        delete (HTMLElement.prototype as { clientWidth?: unknown }).clientWidth;
      }
      res.cleanupPortals();
    }
  });

  it("renders + Workspace and Workspace display heading on bare /workspace", () => {
    const newWsSpy = vi.fn();
    const res = renderWorkspaceTopBar({
      server: "",
      sessionName: "",
      windowName: "",
      paletteActions: [
        { id: "grid:new-workspace", label: "Grid: New Workspace", onSelect: newWsSpy },
      ],
    });

    const newWsBtn = within(res.toolDiv).getByTestId("workspace-new-workspace");
    expect(newWsBtn).toHaveTextContent("+ Workspace");
    fireEvent.click(newWsBtn);
    expect(newWsSpy).toHaveBeenCalledTimes(1);

    expect(screen.getByRole("group", { name: "Workspace" })).toHaveTextContent("Workspace");
    expect(screen.queryByRole("group", { name: "Host" })).toBeNull();
    res.cleanupPortals();
  });

  it("supports zero-shift inline tab rename via click and window-heading:rename", () => {
    const renameEvents: string[] = [];
    const onRename = (e: Event) => {
      renameEvents.push((e as CustomEvent<{ title: string }>).detail.title);
    };
    document.addEventListener("grid-tab:rename", onRename);

    const res = renderWorkspaceTopBar({ windowName: "Build" });
    const dotBefore = screen.getByTestId("workspace-tab-status-dot");

    fireEvent.click(screen.getByRole("button", { name: "Rename tab Build" }));
    const input = screen.getByRole("textbox", { name: "Tab name" });
    expect(input).toHaveValue("Build");
    expect(screen.getByTestId("workspace-tab-status-dot")).toBe(dotBefore);

    fireEvent.change(input, { target: { value: "Nope" } });
    fireEvent.keyDown(input, { key: "Escape" });
    fireEvent.blur(input);
    expect(renameEvents).toEqual([]);
    expect(screen.getByRole("button", { name: "Rename tab Build" })).toBeInTheDocument();

    act(() => {
      document.dispatchEvent(new CustomEvent("window-heading:rename"));
    });
    const input2 = screen.getByRole("textbox", { name: "Tab name" });
    fireEvent.change(input2, { target: { value: "  Deploy  " } });
    fireEvent.keyDown(input2, { key: "Enter" });
    expect(renameEvents).toEqual(["Deploy"]);

    document.removeEventListener("grid-tab:rename", onRename);
    res.cleanupPortals();
  });

  it("supports mobile inline tab rename with coarse touch target", () => {
    const renameEvents: string[] = [];
    const onRename = (e: Event) => {
      renameEvents.push((e as CustomEvent<{ title: string }>).detail.title);
    };
    document.addEventListener("grid-tab:rename", onRename);

    const res = renderWorkspaceTopBar({ windowName: "Build", isMobile: true });
    const btn = screen.getByRole("button", { name: "Rename tab Build" });
    expect(btn.className).toContain("coarse:min-h-[30px]");
    fireEvent.click(btn);
    const input = screen.getByRole("textbox", { name: "Tab name" });
    fireEvent.change(input, { target: { value: "Ship" } });
    fireEvent.blur(input);
    expect(renameEvents).toEqual(["Ship"]);

    document.removeEventListener("grid-tab:rename", onRename);
    res.cleanupPortals();
  });

  it("renders the Grid logo variant and GRID brand badge on channel=grid while preserving HexoKit home aria-label", () => {
    const leftDiv = document.createElement("div");
    const toolDiv = document.createElement("div");
    document.body.appendChild(leftDiv);
    document.body.appendChild(toolDiv);

    const gridWrapper = (ui: React.ReactElement) => (
      <InstanceNameValueProvider
        value={{
          hostname: "grid-box",
          instanceName: null,
          displayName: "grid-box",
          channel: "grid",
          setInstanceName: () => {},
        }}
      >
        <ToastProvider>
          <ThemeProvider>
            <TestSettingsDialogProvider>
              <ChromeProvider>
                <StandaloneSessionContextProvider value={{}}>
                  <PaletteActionsProvider globalActions={[]}>{ui}</PaletteActionsProvider>
                </StandaloneSessionContextProvider>
              </ChromeProvider>
            </TestSettingsDialogProvider>
          </ThemeProvider>
        </ToastProvider>
      </InstanceNameValueProvider>
    );

    try {
      const { unmount } = render(
        gridWrapper(
          <TopBar
            mode="workspace"
            leftSlot={leftDiv}
            toolSlot={toolDiv}
            sessions={[]}
            currentSession={null}
            currentWindow={null}
            sessionName="Alpha"
            windowName="Build"
            sidebarOpen
            server="alpha"
            onNavigate={vi.fn()}
            onToggleSidebar={vi.fn()}
          />,
        ),
      );

      const brand = screen.getByRole("link", { name: "HexoKit home" });
      expect(within(brand).getByTestId("grid-brand-badge")).toHaveTextContent("GRID");
      const svg = brand.querySelector("svg")!;
      expect(svg.getAttribute("data-logo-variant")).toBe("grid");
      expect(svg.querySelectorAll("polygon")).toHaveLength(18);
      unmount();

      // Collapsed non-host mode hides the wordmark (icon-only rung): badge hides
      // alongside the wordmark while the Grid logo icon remains active.
      render(
        gridWrapper(
          <TopBar
            mode="workspace"
            leftSlot={leftDiv}
            toolSlot={toolDiv}
            sessions={[]}
            currentSession={null}
            currentWindow={null}
            sessionName="Alpha"
            windowName="Build"
            sidebarOpen={false}
            server="alpha"
            onNavigate={vi.fn()}
            onToggleSidebar={vi.fn()}
          />,
        ),
      );
      const iconOnlyBrand = screen.getByRole("link", { name: "HexoKit home" });
      expect(within(iconOnlyBrand).queryByTestId("grid-brand-badge")).toBeNull();
      expect(iconOnlyBrand.querySelector("svg")?.getAttribute("data-logo-variant")).toBe("grid");
    } finally {
      leftDiv.remove();
      toolDiv.remove();
    }
  });
});
