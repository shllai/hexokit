import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PlanRow } from "@/api/client";
import { EMPTY_SWEEP } from "@/components/plan-clear-queue/sweep";
import { ToastProvider } from "@/components/toast";
import { PlanQueueContext, type PlanQueueState } from "@/contexts/plan-context";
import { StandaloneSessionContextProvider } from "@/contexts/session-context";
import { notifyLocalStorageKey } from "@/lib/local-storage-subscription";
import { resetUnreadStoreForTests } from "@/lib/tab-unread";
import { stubMatchMedia } from "@/test-utils/match-media";
import type {
  ClosedEntry,
  ReconciledHost,
  ReconciledWorkspace,
  Tab,
  WorkspaceDoc,
} from "@/types/grid";
import { GRID_TAB_REORDER_MIME, GridSidebar, type GridSidebarProps } from "./grid-sidebar";

const routerMocks = vi.hoisted(() => ({
  navigate: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => routerMocks.navigate,
  useMatches: () => [],
  useParams: () => ({}),
  useLocation: () => ({ pathname: "/workspace/alpha/tab_1", hash: "" }),
}));

vi.mock("@/api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/client")>();
  return {
    ...actual,
    getHopRepos: vi.fn().mockResolvedValue({
      status: "ready",
      repos: [
        {
          name: "hexokit",
          group: "shll",
          path: "/code/hexokit",
          url: "git@github.com:shllai/hexokit.git",
          cloned: true,
        },
      ],
    }),
  };
});

vi.mock("@/lib/agent-presets", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/agent-presets")>();
  return {
    ...actual,
    loadMachineAgentPresetInfo: vi.fn().mockResolvedValue({}),
  };
});

stubMatchMedia();

function makePlanQueue(plans: PlanRow[]): PlanQueueState {
  return {
    row: null,
    unknownReason: null,
    detail: null,
    detailError: null,
    server: null,
    planId: null,
    plans,
    boundPlans: plans.filter((p) => p.workspaces.length > 0),
    plansConfigured: true,
    isOpen: false,
    openQueue: vi.fn(),
    closeQueue: vi.fn(),
    sweep: {
      state: EMPTY_SWEEP,
      current: null,
      armed: false,
      confirming: false,
      rejecting: false,
      rejectReason: "",
      setRejectReason: vi.fn(),
      chartError: null,
      choose: vi.fn(),
      setText: vi.fn(),
      save: vi.fn(),
      retry: vi.fn(),
      askReject: vi.fn(),
      cancelReject: vi.fn(),
      confirmReject: vi.fn(),
      askCancel: vi.fn(),
      keep: vi.fn(),
      cancel: vi.fn(),
      skip: vi.fn(),
      chart: vi.fn(),
    },
  };
}

function makeFixtures(opts?: { protectedWs?: boolean; agentResult?: string }) {
  const wsDoc: WorkspaceDoc = {
    schema_version: 1,
    rev: 4,
    updated_at: "2026-12-29T00:00:00Z",
    id: "ws_1",
    slug: "alpha",
    name: "Alpha",
    mux_id: "ws_1",
    default_cwd: "/code/alpha",
    protected: opts?.protectedWs,
    tag_styles: {
      urgent: { color: "#ff5555" },
    },
    tab_order: ["tab_1", "tab_2", "tab_3"],
    tabs: {
      tab_1: {
        id: "tab_1",
        title: "Main Shell",
        tags: ["urgent", "backend", "infra"],
        layout: {
          type: "stack",
          id: "stk_1",
          active_surface_id: "sfc_1",
          surface_ids: ["sfc_1", "sfc_1b"],
        },
      },
      tab_2: {
        id: "tab_2",
        title: "Claude Agent",
        layout: {
          type: "stack",
          id: "stk_2",
          active_surface_id: "sfc_2",
          surface_ids: ["sfc_2"],
        },
      },
      tab_3: {
        id: "tab_3",
        title: "Docs Preview",
        layout: {
          type: "stack",
          id: "stk_3",
          active_surface_id: "sfc_3",
          surface_ids: ["sfc_3"],
        },
      },
    },
    surfaces: {
      sfc_1: { id: "sfc_1", kind: "terminal", resource_id: "res_1", title: "Shell" },
      sfc_1b: { id: "sfc_1b", kind: "webview", resource_id: "res_3", title: "Preview" },
      sfc_2: { id: "sfc_2", kind: "terminal", resource_id: "res_2", title: "Claude" },
      sfc_3: { id: "sfc_3", kind: "webview", resource_id: "res_3", title: "Docs" },
    },
    resources: {
      res_1: {
        id: "res_1",
        kind: "terminal",
        terminal: { mux_id: "ws_1", terminal_id: 1, last_incarnation: 1 },
      },
      res_2: {
        id: "res_2",
        kind: "terminal",
        terminal: { mux_id: "ws_1", terminal_id: 2, last_incarnation: 1 },
      },
      res_3: {
        id: "res_3",
        kind: "webview",
        webview: { url: "/present/@0/docs.html" },
      },
    },
  };

  const hostData: ReconciledHost = {
    store_state: "ok",
    host: {
      schema_version: 1,
      rev: 1,
      updated_at: "2026-12-29T00:00:00Z",
      workspace_order: ["ws_1", "ws_2"],
      workspaces: {
        ws_1: { id: "ws_1", slug: "alpha", name: "Alpha", mux_id: "ws_1" },
        ws_2: { id: "ws_2", slug: "beta", name: "Beta", mux_id: "ws_2" },
      },
    },
    workspaces: [
      {
        id: "ws_1",
        slug: "alpha",
        name: "Alpha",
        mux_id: "ws_1",
        store_state: "ok",
        tab_count: 3,
        mux_running: true,
        path: "/code/alpha",
      },
      {
        id: "ws_2",
        slug: "beta",
        name: "Beta",
        mux_id: "ws_2",
        store_state: "ok",
        tab_count: 1,
        mux_running: false,
        path: "/code/beta",
      },
    ],
  };

  const workspaceData: ReconciledWorkspace = {
    store_state: "ok",
    workspace: wsDoc,
    surfaces: {
      sfc_1: {
        ...wsDoc.surfaces.sfc_1,
        terminal: {
          mux_id: "ws_1",
          terminal_id: 1,
          incarnation: 1,
          state: "live",
          foreground_comm: "zsh",
        },
      },
      sfc_2: {
        ...wsDoc.surfaces.sfc_2,
        terminal: {
          mux_id: "ws_1",
          terminal_id: 2,
          incarnation: 1,
          state: "live",
          agent: {
            mux_id: "ws_1",
            terminal_id: 2,
            state: "waiting",
            agent_session: "claude:sess-2",
            agent_result: opts?.agentResult ?? "res-1",
          },
        },
      },
      sfc_3: {
        ...wsDoc.surfaces.sfc_3,
        state: "ready",
      },
    },
    detached_resources: [
      {
        id: "res_det_1",
        kind: "terminal",
        terminal: { mux_id: "ws_1", terminal_id: 9, incarnation: 1, state: "live" },
      },
    ],
    unattached_terminals: [
      { mux_id: "ws_1", terminal_id: 12, incarnation: 1, state: "unattached" },
    ],
  };

  const closedEntries: ClosedEntry[] = [
    {
      id: "closed_1",
      closed_at: "2026-12-29T00:00:00Z",
      workspace_id: "ws_1",
      kind: "tab",
      tab: { id: "tab_old", title: "Old Tab", layout: null },
    },
  ];

  const props: GridSidebarProps = {
    hostData,
    workspaceData,
    activeTabId: "tab_1",
    hoveredDropTabId: null,
    onSelectWorkspace: vi.fn(),
    onCreateWorkspace: vi.fn(),
    onRenameWorkspace: vi.fn(),
    onDeleteWorkspace: vi.fn(),
    onSelectTab: vi.fn(),
    onCreateTab: vi.fn(),
    onReorderTabs: vi.fn(),
    onRenameTab: vi.fn(),
    onRequestCloseTab: vi.fn(),
    onAttachDetached: vi.fn(),
    onAdoptUnattached: vi.fn(),
    onTerminateDetached: vi.fn(),
    closedEntries,
    onReopenClosed: vi.fn(),
  };

  return { props, wsDoc };
}

beforeEach(() => {
  localStorage.clear();
  resetUnreadStoreForTests();
  routerMocks.navigate.mockReset();
  stubMatchMedia();
});

afterEach(() => {
  cleanup();
  localStorage.clear();
  resetUnreadStoreForTests();
  delete (window as unknown as { runkitShell?: unknown }).runkitShell;
  vi.useRealTimers();
});

describe("GridSidebar", () => {
  it("renders flush bg-bg-chrome aside without border-r, removes grip clutter, and keeps trays intact", () => {
    const { props } = makeFixtures();
    render(<GridSidebar {...props} />);

    const aside = screen.getByTestId("grid-sidebar");
    expect(aside).toHaveClass("bg-bg-chrome");
    expect(aside.className).not.toContain("border-r");
    expect(aside.textContent).not.toContain("⋮⋮");
    expect(aside.textContent).not.toContain("✎");
    expect(aside.textContent).not.toContain("×");

    // Detached & Closed trays preserved with expected testids
    fireEvent.click(screen.getByTestId("grid-attach-btn-res_det_1"));
    expect(props.onAttachDetached).toHaveBeenCalledWith("res_det_1");

    fireEvent.click(screen.getByTestId("grid-detached-terminate-btn-res_det_1"));
    expect(props.onTerminateDetached).toHaveBeenCalledWith("res_det_1");

    fireEvent.click(screen.getByTestId("grid-adopt-btn-12"));
    expect(props.onAdoptUnattached).toHaveBeenCalledWith("ws_1", 12, 1);

    fireEvent.click(screen.getByTestId("grid-reopen-btn-closed_1"));
    expect(props.onReopenClosed).toHaveBeenCalledWith("closed_1");
  });

  it("renders full-bleed clickable workspace & tab rows with compact inline tags and +N overflow", () => {
    const { props } = makeFixtures();
    render(<GridSidebar {...props} />);

    // Workspace row full-bleed button selection
    const betaRow = screen.getByTestId("grid-workspace-item-beta");
    const betaBtn = within(betaRow).getByText("Beta").closest("button")!;
    expect(betaBtn).toHaveClass("w-full", "min-h-[24px]", "coarse:min-h-[36px]");
    fireEvent.click(betaBtn);
    expect(props.onSelectWorkspace).toHaveBeenCalledWith("beta");

    // Tab row with 3 tags shows max 2 inline tags + +1 overflow inside the full-bleed button
    const tab1Row = screen.getByTestId("grid-sidebar-tab-tab_1");
    const tab1Btn = within(tab1Row).getByText("Main Shell").closest("button")!;
    expect(tab1Btn).toHaveClass("w-full", "min-h-[24px]", "coarse:min-h-[36px]");
    expect(within(tab1Btn).getByText("urgent")).toBeInTheDocument();
    expect(within(tab1Btn).getByText("backend")).toBeInTheDocument();
    expect(within(tab1Btn).queryByText("infra")).toBeNull();
    expect(within(tab1Btn).getByTestId("grid-tab-tags-overflow")).toHaveTextContent("+1");
    expect(within(tab1Btn).getByText("2")).toBeInTheDocument();

    // Clicking an inline tag inside the button selects the tab
    fireEvent.click(within(tab1Btn).getByText("urgent"));
    expect(props.onSelectTab).toHaveBeenCalledWith("tab_1");

    // Non-terminal tab renders column-aligned 15x15 glyph slot
    const tab3Row = screen.getByTestId("grid-sidebar-tab-tab_3");
    const glyphSlot = within(tab3Row).getByTestId("grid-tab-surface-glyph");
    expect(glyphSlot).toHaveClass("w-[15px]", "h-[15px]");
  });

  it("renders StatusDot execution state and R1 unread dot that clears on tab select", () => {
    const first = makeFixtures({ agentResult: "res-1" });
    const { rerender } = render(<GridSidebar {...first.props} />);

    const tab2Row = screen.getByTestId("grid-sidebar-tab-tab_2");
    const dotWrapper = within(tab2Row).getByTestId("grid-tab-status-dot");
    expect(within(dotWrapper).getByRole("img")).toHaveAttribute("data-execution", "waiting");
    expect(within(dotWrapper).getByTestId("status-cli-icon")).toHaveAttribute("data-cli", "claude");
    expect(within(tab2Row).queryByTestId("row-unread-dot")).toBeNull();

    // New agent_result arrives while tab_2 is inactive -> R1 unread dot + bold title appear
    const second = makeFixtures({ agentResult: "res-2" });
    rerender(<GridSidebar {...second.props} />);

    expect(within(tab2Row).getByTestId("row-unread-slot")).toBeInTheDocument();
    expect(within(tab2Row).getByTestId("row-unread-dot")).toBeInTheDocument();
    expect(within(tab2Row).getByText("Claude Agent")).toHaveClass("font-bold");

    // Selecting tab_2 invokes markWindowRead and clears unread immediately
    fireEvent.click(within(tab2Row).getByText("Claude Agent").closest("button")!);
    expect(second.props.onSelectTab).toHaveBeenCalledWith("tab_2");
    expect(within(tab2Row).queryByTestId("row-unread-dot")).toBeNull();
  });

  it("supports hover-reveal stroke-SVG rename/close, Shift+Click close, protected workspace guard, and zero-shift inline rename", () => {
    const { props } = makeFixtures({ protectedWs: true });
    render(<GridSidebar {...props} />);

    // Protected active workspace omits delete button; non-protected beta keeps it
    expect(screen.queryByTestId("grid-sidebar-delete-ws-alpha")).toBeNull();
    expect(screen.getByTestId("grid-sidebar-delete-ws-beta")).toBeInTheDocument();

    const tab2Row = screen.getByTestId("grid-sidebar-tab-tab_2");
    const closeBtn = screen.getByTestId("grid-sidebar-close-tab-tab_2");
    expect(closeBtn.closest("div")).toHaveClass("pointer-events-none", "group-hover:pointer-events-auto");

    // Shift+Click close passes forceConfirm = true
    fireEvent.click(closeBtn, { shiftKey: true });
    expect(props.onRequestCloseTab).toHaveBeenCalledWith(
      expect.objectContaining({ id: "tab_2" }),
      true,
    );

    // Inline tab rename: hover button -> Escape cancels without mutating
    fireEvent.click(screen.getByTestId("grid-sidebar-rename-tab-tab_2"));
    const inputEsc = within(tab2Row).getByRole("textbox", { name: /Rename tab/ });
    expect(tab2Row).toHaveAttribute("draggable", "false");
    fireEvent.change(inputEsc, { target: { value: "Changed" } });
    fireEvent.keyDown(inputEsc, { key: "Escape" });
    expect(props.onRenameTab).not.toHaveBeenCalled();

    // Double-click -> blur commits trimmed title
    fireEvent.doubleClick(within(tab2Row).getByText("Claude Agent").closest("button")!);
    const inputBlur = within(tab2Row).getByRole("textbox", { name: /Rename tab/ });
    fireEvent.change(inputBlur, { target: { value: "  Renamed Agent  " } });
    fireEvent.blur(inputBlur);
    expect(props.onRenameTab).toHaveBeenCalledWith("tab_2", "Renamed Agent");

    // Workspace inline rename: Enter commits trimmed name
    fireEvent.click(screen.getByTestId("grid-sidebar-rename-ws-alpha"));
    const wsInput = within(screen.getByTestId("grid-workspace-item-alpha")).getByRole("textbox", {
      name: /Rename workspace/,
    });
    fireEvent.change(wsInput, { target: { value: "Alpha Prime" } });
    fireEvent.keyDown(wsInput, { key: "Enter" });
    expect(props.onRenameWorkspace).toHaveBeenCalledWith("ws_1", "Alpha Prime");
  });

  it("reorders tabs via native HTML5 DnD with self-target preventDefault", () => {
    const { props } = makeFixtures();
    render(<GridSidebar {...props} />);

    const tab1 = screen.getByTestId("grid-sidebar-tab-tab_1");
    const tab3 = screen.getByTestId("grid-sidebar-tab-tab_3");

    const store: Record<string, string> = {};
    const dt = {
      effectAllowed: "none",
      dropEffect: "none",
      types: [GRID_TAB_REORDER_MIME],
      setData: (k: string, v: string) => {
        store[k] = v;
      },
      getData: (k: string) => store[k] ?? "",
    };

    fireEvent.dragStart(tab1, { dataTransfer: dt });
    const selfDragOver = fireEvent.dragOver(tab1, { dataTransfer: dt });
    expect(selfDragOver).toBe(false); // preventDefault called even on self-target

    fireEvent.dragOver(tab3, { dataTransfer: dt });
    fireEvent.drop(tab3, { dataTransfer: dt });
    expect(props.onReorderTabs).toHaveBeenCalledWith(["tab_2", "tab_3", "tab_1"]);
    fireEvent.dragEnd(tab1);
  });

  it("mounts PlansSection when SessionContext is present and respects section visibility", () => {
    const { props } = makeFixtures();
    const plans: PlanRow[] = [
      {
        slug_id: "grid-polish",
        name: "Grid UI Polish",
        workspaces: ["hexokit"],
        counts: {
          needs_you: 1,
          ai_ready: 0,
          running: 1,
          in_review: 0,
          waiting_capacity: 0,
          blocked: 0,
          backlog: 0,
          done: 2,
        },
        hitl_quiescent: false,
        plan_complete: false,
      },
    ];

    render(
      <ToastProvider>
        <StandaloneSessionContextProvider value={{ servers: [{ name: "hexokit", sessionCount: 1 }] }}>
          <PlanQueueContext.Provider value={makePlanQueue(plans)}>
            <GridSidebar {...props} />
          </PlanQueueContext.Provider>
        </StandaloneSessionContextProvider>
      </ToastProvider>,
    );

    expect(screen.getByTestId("sidebar-plan-item-grid-polish")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("sidebar-plan-needs-grid-polish"));
    expect(routerMocks.navigate).toHaveBeenCalledWith({
      to: "/plan/$id",
      params: { id: "grid-polish" },
      search: { plan: "queue" },
    });

    // Hiding plans section unmounts PlansSection
    act(() => {
      localStorage.setItem("hexokit-sidebar-section-plans", "false");
      notifyLocalStorageKey("hexokit-sidebar-section-plans", "false");
    });
    expect(screen.queryByTestId("sidebar-plan-item-grid-polish")).toBeNull();
  });

  it("wires PlansSection flyout Open workspace action to /workspace/$workspace", () => {
    vi.useFakeTimers();
    try {
      const { props } = makeFixtures();
      const plans: PlanRow[] = [
        {
          slug_id: "grid-polish",
          name: "Grid UI Polish",
          workspaces: ["hexokit"],
          counts: {
            needs_you: 0,
            ai_ready: 1,
            running: 0,
            in_review: 0,
            waiting_capacity: 0,
            blocked: 0,
            backlog: 0,
            done: 2,
          },
          hitl_quiescent: true,
          plan_complete: false,
        },
      ];

      render(
        <ToastProvider>
          <StandaloneSessionContextProvider value={{ servers: [{ name: "hexokit", sessionCount: 1 }] }}>
            <PlanQueueContext.Provider value={makePlanQueue(plans)}>
              <GridSidebar {...props} />
            </PlanQueueContext.Provider>
          </StandaloneSessionContextProvider>
        </ToastProvider>,
      );

      const row = screen.getByTestId("sidebar-plan-item-grid-polish");
      act(() => {
        fireEvent.pointerEnter(row, { pointerType: "mouse" });
        fireEvent.mouseEnter(row);
        vi.advanceTimersByTime(500);
      });
      fireEvent.click(screen.getByTestId("plan-flyout-open-ws-hexokit"));
      expect(routerMocks.navigate).toHaveBeenCalledWith({
        to: "/workspace/$workspace",
        params: { workspace: "hexokit" },
      });
    } finally {
      vi.useRealTimers();
    }
  });

  it("wires NewSplitButton (+ Workspace / + New ▾) and capture-phase Cmd+N / Cmd+T to Grid launchers", async () => {
    (window as unknown as { runkitShell?: unknown }).runkitShell = {
      version: "1.0.0",
      platform: "linux",
    };
    const { props } = makeFixtures();
    render(<GridSidebar {...props} />);

    // + Workspace opens Grid WorkspaceLauncherOverlay
    fireEvent.click(screen.getByTestId("new-split-primary"));
    expect(await screen.findByTestId("workspace-launcher-overlay")).toHaveAttribute(
      "data-phase",
      "bloomed",
    );

    // Custom workspace form reachable via WorkspaceLauncherOverlay's "New Workspace at folder…"
    fireEvent.click(screen.getByTestId("rail-__containers"));
    fireEvent.click(screen.getByText("New Workspace at folder…"));
    expect(screen.getByTestId("grid-sidebar-new-workspace-form")).toBeInTheDocument();
    fireEvent.change(screen.getByTestId("grid-new-ws-name-input"), {
      target: { value: "Gamma" },
    });
    fireEvent.submit(screen.getByTestId("grid-sidebar-new-workspace-form"));
    expect(props.onCreateWorkspace).toHaveBeenCalledWith("gamma", "Gamma");

    // + New ▾ opens Creation Triad menu and creates tabs / opens TabLauncherOverlay
    fireEvent.click(screen.getByTestId("new-split-caret"));
    const menu = screen.getByTestId("new-split-menu");
    fireEvent.click(within(menu).getByText("Web tab…"));
    expect(props.onCreateTab).toHaveBeenCalledWith("webview");

    fireEvent.click(screen.getByTestId("new-split-caret"));
    fireEvent.click(within(screen.getByTestId("new-split-menu")).getByText("New tab… (launcher)"));
    expect(await screen.findByTestId("tab-launcher-overlay")).toHaveAttribute(
      "data-phase",
      "bloomed",
    );
    fireEvent.keyDown(window, { key: "Escape" });

    // Capture-phase create-window chord tap (Shift+Ctrl+T on non-mac jsdom) creates a terminal tab
    let parentBubbled = false;
    const onParentBubble = () => {
      parentBubbled = true;
    };
    window.addEventListener("keydown", onParentBubble);

    act(() => {
      document.body.dispatchEvent(
        new KeyboardEvent("keydown", {
          code: "KeyT",
          key: "T",
          ctrlKey: true,
          shiftKey: true,
          bubbles: true,
          cancelable: true,
        }),
      );
      document.body.dispatchEvent(
        new KeyboardEvent("keyup", {
          code: "KeyT",
          key: "T",
          ctrlKey: true,
          shiftKey: true,
          bubbles: true,
        }),
      );
    });
    expect(parentBubbled).toBe(false);
    expect(props.onCreateTab).toHaveBeenCalledWith("terminal");

    // Capture-phase create-server chord tap (Shift+Ctrl+N) opens custom workspace form without bubbling
    parentBubbled = false;
    act(() => {
      document.body.dispatchEvent(
        new KeyboardEvent("keydown", {
          code: "KeyN",
          key: "N",
          ctrlKey: true,
          shiftKey: true,
          bubbles: true,
          cancelable: true,
        }),
      );
      document.body.dispatchEvent(
        new KeyboardEvent("keyup", {
          code: "KeyN",
          key: "N",
          ctrlKey: true,
          shiftKey: true,
          bubbles: true,
        }),
      );
    });
    expect(parentBubbled).toBe(false);
    expect(screen.getByTestId("grid-sidebar-new-workspace-form")).toBeInTheDocument();

    window.removeEventListener("keydown", onParentBubble);
  });
});
