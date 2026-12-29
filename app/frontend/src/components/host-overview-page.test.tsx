import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { createContext } from "react";
import { render, screen, cleanup, fireEvent, waitFor, within } from "@testing-library/react";
import type { Service, ProjectSession, MetricsSnapshot } from "@/types";
import type { ServerInfo } from "@/api/client";
import type { ReconciledHost } from "@/types/grid";
import { ThemeProvider } from "@/contexts/theme-context";
import { ChromeProvider } from "@/contexts/chrome-context";
import { TopBarSlotProvider } from "@/contexts/top-bar-slot-context";
import { PaletteActionsProvider } from "@/contexts/palette-actions-context";
import { OptimisticProvider } from "@/contexts/optimistic-context";
import { NewSheetProvider } from "@/contexts/new-sheet-context";
import { FocusedPaneProvider } from "@/contexts/focused-pane-context";
import { STATUS_BAR_EXPANDED_STORAGE_KEY } from "@/hooks/use-status-bar-expanded";
import { TestSettingsDialogProvider } from "@/test-utils/settings-dialog";
import { stubMatchMedia } from "@/test-utils/match-media";

const navigateMock = vi.fn();
vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => navigateMock,
  useRouterState: ({ select }: { select: (s: { location: { pathname: string } }) => unknown }) =>
    select({ location: { pathname: "/" } }),
}));

vi.mock("@/api/client", async () => {
  const actual = await vi.importActual<typeof import("@/api/client")>("@/api/client");
  return {
    ...actual,
    listServers: vi.fn().mockResolvedValue([]),
    getDaemonAutostart: vi.fn().mockRejectedValue(new Error("not stubbed")),
    getHealth: vi.fn().mockResolvedValue({
      status: "ok",
      hostname: "test-host",
      channel: "grid",
      hexomux: { available: true, version: "hexomuxd version v0.1.3", running: 1 },
      tmux: { available: false, optional: true },
    }),
    getHopRepos: vi.fn().mockResolvedValue({ status: "missing", repos: [] }),
    scanHopRepos: vi.fn().mockResolvedValue({ status: "ready", repos: [] }),
    listPlans: vi.fn().mockResolvedValue({ configured: true, plans: [] }),
  };
});

vi.mock("@/api/grid-client", async () => {
  const actual = await vi.importActual<typeof import("@/api/grid-client")>("@/api/grid-client");
  return {
    ...actual,
    fetchGridHost: vi.fn(),
    fetchGridWorkspace: vi.fn(),
    createGridWorkspace: vi.fn(),
    createGridTab: vi.fn(),
    reorderGridWorkspaces: vi.fn(),
    updateGridWorkspace: vi.fn(),
    deleteGridWorkspace: vi.fn(),
    importTmuxToGrid: vi.fn(),
  };
});

const addToastMock = vi.fn();
vi.mock("@/components/toast", () => ({
  useToast: () => ({ addToast: addToastMock }),
  useOptionalToast: () => ({ addToast: addToastMock }),
}));

let mockServices: Service[] = [];
let mockServers: ServerInfo[] = [];
let mockSessionsByServer: Map<string, ProjectSession[]> = new Map();
let mockHostMetrics: MetricsSnapshot | null = null;
const attachServerMock = vi.fn();
const restartNowMock = vi.fn().mockResolvedValue({ status: "ok" });

vi.mock("@/contexts/session-context", () => ({
  SessionContext: createContext(null),
  useHostMetrics: () => mockHostMetrics,
  useHostServices: () => mockServices,
  useTailscale: () => null,
  usePlansGen: () => 0,
  useMetrics: () => null,
  useUpdateNotification: () => ({ daemonVersion: null }),
  useSessionContext: () => ({
    servers: mockServers,
    serversLoaded: true,
    refreshServers: vi.fn(),
    markServerPending: vi.fn(),
    sessionsByServer: mockSessionsByServer,
    sessionOrderByServer: new Map<string, string[]>(),
    isConnectedByServer: new Map(mockServers.map((s) => [s.name, true])),
    attachServer: attachServerMock,
    subscribeStatusRefresh: () => () => {},
    subscribeNotify: () => () => {},
    subscribeOpenURL: () => () => {},
    daemonVersion: "4.0.0",
    daemonStarted: null,
    daemonPort: null,
    restartNow: restartNowMock,
  }),
}));

vi.mock("@/components/host-metrics", () => ({
  HostMetrics: () => null,
  formatUptime: (s: number) => `${Math.floor(s / 60)}m`,
}));

import { HostOverviewPage } from "./host-overview-page";
import { getHopRepos, listPlans, listServers, scanHopRepos } from "@/api/client";
import {
  createGridTab,
  createGridWorkspace,
  fetchGridHost,
  fetchGridWorkspace,
  importTmuxToGrid,
  reorderGridWorkspaces,
} from "@/api/grid-client";
import { InstanceNameValueProvider, type InstanceName } from "@/contexts/instance-name-context";

function emptyGridHost(): ReconciledHost {
  return {
    store_state: "ok",
    host: {
      schema_version: 1,
      rev: 1,
      updated_at: "2026-12-29T00:00:00Z",
      workspace_order: [],
      workspaces: {},
    },
    workspaces: [],
  };
}

function makeWorkspaceSummary(overrides: Partial<ReconciledHost["workspaces"][number]> = {}) {
  const id = overrides.id ?? "ws_1";
  return {
    id,
    slug: overrides.slug ?? "alpha",
    name: overrides.name ?? "Alpha",
    mux_id: id,
    store_state: "ok" as const,
    tab_count: overrides.tab_count ?? 1,
    mux_running: overrides.mux_running ?? false,
    ...overrides,
  };
}

function nameValue(overrides: Partial<InstanceName> = {}): InstanceName {
  return {
    hostname: "",
    instanceName: null,
    displayName: "",
    setInstanceName: vi.fn(),
    ...overrides,
  };
}

function renderPage(instanceNameValue: InstanceName = nameValue()) {
  return render(
    <ThemeProvider>
      <TestSettingsDialogProvider>
        <ChromeProvider>
          <FocusedPaneProvider>
            <OptimisticProvider>
              <NewSheetProvider>
                <InstanceNameValueProvider value={instanceNameValue}>
                  <TopBarSlotProvider>
                    <PaletteActionsProvider globalActions={[]}>
                      <HostOverviewPage />
                    </PaletteActionsProvider>
                  </TopBarSlotProvider>
                </InstanceNameValueProvider>
              </NewSheetProvider>
            </OptimisticProvider>
          </FocusedPaneProvider>
        </ChromeProvider>
      </TestSettingsDialogProvider>
    </ThemeProvider>,
  );
}

beforeEach(() => {
  localStorage.clear();
  vi.clearAllMocks();
  mockServices = [];
  mockServers = [];
  mockSessionsByServer = new Map();
  mockHostMetrics = null;
  vi.mocked(listServers).mockResolvedValue([]);
  vi.mocked(getHopRepos).mockResolvedValue({ status: "missing", repos: [] });
  vi.mocked(listPlans).mockResolvedValue({ configured: true, plans: [] });
  vi.mocked(fetchGridHost).mockResolvedValue(emptyGridHost());
  vi.mocked(createGridWorkspace).mockResolvedValue({
    host: { schema_version: 1, rev: 2, updated_at: "", workspace_order: ["ws_new"], workspaces: {} },
    workspace: {
      schema_version: 1,
      rev: 1,
      updated_at: "",
      id: "ws_new",
      slug: "new-ws",
      name: "New WS",
      mux_id: "ws_new",
      tab_order: [],
      tabs: {},
      surfaces: {},
      resources: {},
    },
    idempotent_replay: false,
  });
  vi.mocked(createGridTab).mockResolvedValue({
    workspace: {
      schema_version: 1,
      rev: 2,
      updated_at: "",
      id: "ws_new",
      slug: "new-ws",
      name: "New WS",
      mux_id: "ws_new",
      tab_order: ["tab_1"],
      tabs: {},
      surfaces: {},
      resources: {},
    },
    tab: { id: "tab_1", title: "Terminal", layout: null },
    idempotent_replay: false,
  });
  stubMatchMedia((query) => !query.includes("pointer: coarse"));
});

afterEach(() => {
  cleanup();
});

describe("HostOverviewPage — pure Grid Workspaces zone", () => {
  it("renders Grid workspaces from fetchGridHost() in workspace_order and navigates to /workspace/$slug", async () => {
    vi.mocked(fetchGridHost).mockResolvedValue({
      store_state: "ok",
      host: {
        schema_version: 1,
        rev: 3,
        updated_at: "",
        workspace_order: ["ws_2", "ws_1"],
        workspaces: {},
      },
      workspaces: [
        makeWorkspaceSummary({
          id: "ws_1",
          slug: "alpha",
          name: "Alpha",
          tab_count: 2,
          mux_running: true,
          protected: true,
          default_cwd: "/home/u/code/alpha",
        }),
        makeWorkspaceSummary({
          id: "ws_2",
          slug: "scratch",
          name: "Scratch",
          tab_count: 1,
          mux_running: false,
          ephemeral: true,
        }),
      ],
    });
    // Live tmux server must NEVER appear in primary Workspaces grid.
    vi.mocked(listServers).mockResolvedValue([{ name: "tmux-only", sessionCount: 1 }]);

    renderPage();

    const wsSection = screen.getByRole("region", { name: "Workspaces" });
    await waitFor(() => expect(within(wsSection).getByTestId("grid-workspace-card-alpha")).toBeInTheDocument());

    expect(within(wsSection).queryByText("tmux-only")).not.toBeInTheDocument();
    expect(within(wsSection).getByTestId("shield-alpha")).toBeInTheDocument();
    expect(within(wsSection).getByText("scratch")).toBeInTheDocument();
    expect(within(wsSection).getByText("2 tabs")).toBeInTheDocument();
    expect(within(wsSection).getByTestId("grid-workspace-mux-alpha").className).toContain("bg-accent-green");

    const cards = within(wsSection).getAllByTestId(/^grid-workspace-card-/);
    expect(cards.map((c) => c.getAttribute("data-testid"))).toEqual([
      "grid-workspace-card-scratch",
      "grid-workspace-card-alpha",
    ]);

    fireEvent.click(within(wsSection).getByTestId("grid-workspace-card-alpha"));
    expect(navigateMock).toHaveBeenCalledWith({
      to: "/workspace/$workspace",
      params: { workspace: "alpha" },
    });
  });

  it("reorders Grid workspaces on drag-and-drop via reorderGridWorkspaces", async () => {
    vi.mocked(fetchGridHost).mockResolvedValue({
      store_state: "ok",
      host: {
        schema_version: 1,
        rev: 5,
        updated_at: "",
        workspace_order: ["ws_1", "ws_2"],
        workspaces: {},
      },
      workspaces: [
        makeWorkspaceSummary({ id: "ws_1", slug: "alpha", name: "Alpha" }),
        makeWorkspaceSummary({ id: "ws_2", slug: "beta", name: "Beta" }),
      ],
    });
    vi.mocked(reorderGridWorkspaces).mockResolvedValue({
      host: {
        schema_version: 1,
        rev: 6,
        updated_at: "",
        workspace_order: ["ws_2", "ws_1"],
        workspaces: {},
      },
      idempotent_replay: false,
    });

    renderPage();
    const alphaCard = await screen.findByTestId("grid-workspace-card-alpha");
    const betaCard = await screen.findByTestId("grid-workspace-card-beta");

    const dt = {
      effectAllowed: "",
      dropEffect: "",
      setData: vi.fn(),
    };
    fireEvent.dragStart(alphaCard, { dataTransfer: dt });
    fireEvent.dragOver(betaCard, { dataTransfer: dt });
    fireEvent.drop(betaCard, { dataTransfer: dt });

    await waitFor(() =>
      expect(reorderGridWorkspaces).toHaveBeenCalledWith({
        expected_rev: 5,
        workspace_order: ["ws_2", "ws_1"],
      }),
    );
  });

  it("creates a Grid workspace + terminal tab from + New workspace and navigates to /workspace/$slug/$tab", async () => {
    renderPage();
    fireEvent.click(screen.getByRole("button", { name: "+ New workspace" }));

    fireEvent.change(screen.getByPlaceholderText("~/code/..."), {
      target: { value: "~/code/my-api" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Create" }));

    await waitFor(() =>
      expect(createGridWorkspace).toHaveBeenCalledWith({
        expected_rev: 1,
        slug: "my_api",
        name: "my_api",
        default_cwd: "~/code/my-api",
      }),
    );
    await waitFor(() =>
      expect(navigateMock).toHaveBeenCalledWith({
        to: "/workspace/$workspace/$tab",
        params: { workspace: "new-ws", tab: "tab_1" },
      }),
    );
  });
});

describe("HostOverviewPage — Import from tmux (conditional bridge)", () => {
  it("omits Import from tmux completely when zero non-infra tmux servers exist", async () => {
    vi.mocked(listServers).mockResolvedValue([{ name: "rk-daemon", sessionCount: 2 }]);
    renderPage();

    await waitFor(() => expect(listServers).toHaveBeenCalled());
    expect(screen.queryByTestId("host-import-tmux-section")).not.toBeInTheDocument();
  });

  it("renders Import from tmux for non-infra tmux servers and navigates to imported Grid workspace", async () => {
    vi.mocked(listServers).mockResolvedValue([
      { name: "rk-daemon", sessionCount: 2 },
      { name: "legacy-dev", sessionCount: 2, windowCount: 4 },
    ]);
    vi.mocked(importTmuxToGrid).mockResolvedValue({
      host: {
        schema_version: 1,
        rev: 2,
        updated_at: "",
        workspace_order: ["ws_imp"],
        workspaces: {},
      },
      workspace: {
        schema_version: 1,
        rev: 1,
        updated_at: "",
        id: "ws_imp",
        slug: "legacy-dev",
        name: "legacy-dev",
        mux_id: "ws_imp",
        tab_order: ["t1", "t2"],
        tabs: {},
        surfaces: {},
        resources: {},
      },
    });

    renderPage();

    const section = await screen.findByTestId("host-import-tmux-section");
    expect(within(section).getByText("legacy-dev")).toBeInTheDocument();
    expect(within(section).getByText("2 groups · 4 tabs")).toBeInTheDocument();

    fireEvent.click(within(section).getByTestId("import-tmux-btn-legacy-dev"));

    await waitFor(() => expect(importTmuxToGrid).toHaveBeenCalledWith({ server: "legacy-dev" }));
    await waitFor(() =>
      expect(navigateMock).toHaveBeenCalledWith({
        to: "/workspace/$workspace",
        params: { workspace: "legacy-dev" },
      }),
    );
  });
});

describe("HostOverviewPage — Services zone", () => {
  it("renders a 'No services' fallback when the services list is empty", () => {
    renderPage();
    expect(screen.getByText(/No services/i)).toBeInTheDocument();
  });

  it("adds a /proxy/<port>/ webview tab to the first non-protected Grid workspace", async () => {
    vi.mocked(fetchGridHost).mockResolvedValue({
      store_state: "ok",
      host: { schema_version: 1, rev: 2, updated_at: "", workspace_order: ["ws_p", "ws_1"], workspaces: {} },
      workspaces: [
        makeWorkspaceSummary({ id: "ws_p", slug: "daemon", name: "Daemon", protected: true }),
        makeWorkspaceSummary({ id: "ws_1", slug: "app", name: "App", protected: false }),
      ],
    });
    vi.mocked(fetchGridWorkspace).mockResolvedValue({
      store_state: "ok",
      workspace: {
        schema_version: 1,
        rev: 4,
        updated_at: "",
        id: "ws_1",
        slug: "app",
        name: "App",
        mux_id: "ws_1",
        tab_order: [],
        tabs: {},
        surfaces: {},
        resources: {},
      },
    });
    mockServices = [{ port: 8080, process: "node" }];

    renderPage();
    await screen.findByTestId("grid-workspace-card-app");
    fireEvent.click(screen.getByRole("button", { name: "Open in tab" }));

    await waitFor(() =>
      expect(createGridTab).toHaveBeenCalledWith("ws_1", {
        expected_rev: 4,
        title: "port-8080",
        surface: {
          kind: "webview",
          title: "port-8080",
          webview: { url: "/proxy/8080/" },
        },
      }),
    );
    await waitFor(() =>
      expect(navigateMock).toHaveBeenCalledWith({
        to: "/workspace/$workspace/$tab",
        params: { workspace: "app", tab: "tab_1" },
      }),
    );
  });

  it("creates a services Grid workspace when zero non-protected workspaces exist", async () => {
    mockServices = [{ port: 5173, process: "vite" }];
    renderPage();

    await waitFor(() => expect(fetchGridHost).toHaveBeenCalled());
    fireEvent.click(screen.getByRole("button", { name: "Open in tab" }));

    await waitFor(() =>
      expect(createGridWorkspace).toHaveBeenCalledWith({
        expected_rev: 1,
        slug: "services",
        name: "Services",
      }),
    );
    await waitFor(() =>
      expect(createGridTab).toHaveBeenCalledWith("ws_new", {
        expected_rev: 1,
        title: "port-5173",
        surface: {
          kind: "webview",
          title: "port-5173",
          webview: { url: "/proxy/5173/" },
        },
      }),
    );
  });

  it("de-emphasizes well-known ports (< 1024) and sorts them last", () => {
    mockServices = [
      { port: 22, process: "sshd" },
      { port: 5173, process: "vite" },
    ];
    renderPage();

    const regular = screen.getByText(":5173");
    const wellKnown = screen.getByText(":22");
    expect(regular.className).toContain("text-text-primary");
    expect(wellKnown.className).toContain("text-text-secondary");
    expect(regular.compareDocumentPosition(wellKnown) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});

describe("HostOverviewPage — system card, chrome, Plans & Repos (hop)", () => {
  it("renders SystemCard with hexomuxd primary, tmux optional, no View buttons, and attaches rk-daemon", async () => {
    const sessions: ProjectSession[] = [
      {
        name: "rk-jobs",
        windows: [{ windowId: "@7", index: 0, name: "job-a", worktreePath: "/tmp", activity: "idle", isActiveWindow: true, activityTimestamp: 0 }],
      },
    ];
    mockSessionsByServer = new Map([["rk-daemon", sessions]]);
    renderPage();

    expect(attachServerMock).toHaveBeenCalledWith("rk-daemon");
    const card = screen.getByLabelText("HexoKit system");
    expect(within(card).getByText("1 job")).toBeInTheDocument();
    expect(within(card).queryByRole("button", { name: "View" })).not.toBeInTheDocument();
    const hx = within(card).getByTestId("system-card-hexomux");
    await waitFor(() => expect(hx).toHaveTextContent("v0.1.3 · 1 active · store ok"));
    expect(within(card).getByTestId("system-card-tmux")).toHaveTextContent("not installed · optional");
  });

  it("mounts GridSidebar on desktop and gates GridStatusBar on coarse/narrow viewports", () => {
    localStorage.setItem(STATUS_BAR_EXPANDED_STORAGE_KEY, "true");
    stubMatchMedia((q) => !q.includes("max-width") && !q.includes("pointer: coarse"));
    renderPage();
    expect(screen.getByTestId("grid-sidebar")).toBeInTheDocument();
    expect(screen.getByTestId("status-bar")).toBeInTheDocument();

    cleanup();
    stubMatchMedia((q) => q.includes("pointer: coarse"));
    renderPage();
    expect(screen.queryByTestId("status-bar")).not.toBeInTheDocument();
  });

  it("prefers instanceName over metrics hostname in HOST HEALTH", () => {
    mockHostMetrics = {
      hostname: "dev-box.local",
      cpu: { samples: [10], current: 10, cores: 4 },
      memory: { used: 1, total: 2 },
      load: { avg1: 0.2, avg5: 0.2, avg15: 0.2, cpus: 4 },
      disk: { used: 1, total: 2 },
      uptime: 100,
    };
    renderPage(nameValue({ instanceName: "loom", displayName: "loom" }));
    expect(screen.getByText("loom")).toBeInTheDocument();
    expect(screen.queryByText("dev-box.local")).not.toBeInTheDocument();
  });

  it("renders repos with N open matched against Grid default_cwd and launches Grid workspaces", async () => {
    vi.mocked(fetchGridHost).mockResolvedValue({
      store_state: "ok",
      host: { schema_version: 1, rev: 1, updated_at: "", workspace_order: ["ws_hk"], workspaces: {} },
      workspaces: [
        makeWorkspaceSummary({
          id: "ws_hk",
          slug: "hexokit",
          name: "HexoKit",
          default_cwd: "/home/u/code/hexokit",
        }),
      ],
    });
    vi.mocked(getHopRepos).mockResolvedValue({
      status: "ready",
      repos: [
        { name: "hexokit", path: "/home/u/code/hexokit", url: "", group: "sahil87", cloned: true },
        { name: "planner", path: "/home/u/code/planner", url: "", group: "sahil87", cloned: false },
      ],
    });

    renderPage();
    const hop = await screen.findByTestId("host-hop-section");
    expect(within(hop).getByText("1 open")).toBeInTheDocument();
    expect(within(hop).getByText("not cloned")).toBeInTheDocument();

    fireEvent.click(within(hop).getByRole("button", { name: "+ New" }));
    await waitFor(() =>
      expect(createGridWorkspace).toHaveBeenCalledWith({
        expected_rev: 1,
        slug: "hexokit-2",
        name: "hexokit-2",
        default_cwd: "/home/u/code/hexokit",
      }),
    );

    fireEvent.click(within(hop).getByRole("button", { name: "Clone & new" }));
    await waitFor(() =>
      expect(createGridTab).toHaveBeenCalledWith(
        "ws_new",
        expect.objectContaining({
          title: "planner",
          surface: expect.objectContaining({
            kind: "terminal",
            terminal: { argv: ["sh", "-lc", "hop clone 'planner'; exec \"${SHELL:-sh}\""] },
          }),
        }),
      ),
    );
  });

  it("renders Scan onboarding when hop is unconfigured and transitions to ready", async () => {
    vi.mocked(getHopRepos).mockResolvedValue({ status: "unconfigured", repos: [] });
    vi.mocked(scanHopRepos).mockResolvedValue({
      status: "ready",
      configPath: "/home/u/.config/hop/hop.yaml",
      repos: [{ name: "alpha", path: "/home/u/code/alpha", url: "", group: "me", cloned: true }],
    });

    renderPage();
    const hop = await screen.findByTestId("host-hop-section");
    fireEvent.click(within(hop).getByRole("button", { name: "Scan with hop" }));

    await waitFor(() =>
      expect(within(screen.getByTestId("host-hop-section")).getByText("alpha")).toBeInTheDocument(),
    );
  });

  it("renders bound and unbound plan cards linking to /plan/$id", async () => {
    vi.mocked(listPlans).mockResolvedValue({
      configured: true,
      plans: [
        {
          slug_id: "573761b6c268",
          name: "HexoKit Plan",
          workspaces: ["alpha"],
          counts: {
            needs_you: 2,
            running: 1,
            in_review: 1,
            waiting_capacity: 0,
            blocked: 0,
            ai_ready: 0,
            backlog: 0,
            done: 3,
          },
        },
        {
          slug_id: "999988887777",
          name: "Unbound Plan",
          workspaces: [],
        },
      ],
    });

    renderPage();
    const plansSection = await screen.findByTestId("host-plans-section");
    expect(within(plansSection).getByTestId("host-plan-unbound-999988887777")).toBeInTheDocument();
    fireEvent.click(within(plansSection).getByTestId("host-plan-tile-573761b6c268"));
    expect(navigateMock).toHaveBeenCalledWith({
      to: "/plan/$id",
      params: { id: "573761b6c268" },
    });
  });
});
