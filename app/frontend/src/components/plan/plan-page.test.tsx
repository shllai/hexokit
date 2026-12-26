import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import type { BlockerCard, PlanDetail, PlanIssue } from "@/api/client";
import { PlanPage } from "./plan-page";

const mocks = vi.hoisted(() => ({
  params: { id: "573761b6c268" } as { id?: string },
  navigate: vi.fn(),
  isMobile: false,
  plansGen: 0,
  openQueue: vi.fn(),
  addToast: vi.fn(),
  registerPalette: vi.fn(),
  registerTopBar: vi.fn(),
  getPlan: vi.fn(),
  refreshPlan: vi.fn(),
  updatePlanPolicy: vi.fn(),
  answerPlanIssue: vi.fn(),
  rejectPlanIssue: vi.fn(),
  movePlanIssue: vi.fn(),
  chartPlanIssue: vi.fn(),
}));

vi.mock("@tanstack/react-router", () => ({
  useParams: () => mocks.params,
  useNavigate: () => mocks.navigate,
  Link: ({ children, to }: { children: ReactNode; to?: string }) => (
    <a href={to ?? "/"}>{children}</a>
  ),
}));

vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  getPlan: mocks.getPlan,
  refreshPlan: mocks.refreshPlan,
  updatePlanPolicy: mocks.updatePlanPolicy,
  answerPlanIssue: mocks.answerPlanIssue,
  rejectPlanIssue: mocks.rejectPlanIssue,
  movePlanIssue: mocks.movePlanIssue,
  chartPlanIssue: mocks.chartPlanIssue,
}));

vi.mock("@/hooks/use-is-mobile", () => ({
  useIsMobile: () => mocks.isMobile,
}));

vi.mock("@/hooks/use-sidebar-resize", () => ({
  useSidebarResize: () => ({
    isDragging: false,
    handleCornerResizeStart: vi.fn(),
    sidebarResizeHandle: null,
  }),
}));

vi.mock("@/hooks/use-status-bar-expanded", () => ({
  useStatusBarExpanded: () => [false, vi.fn()] as const,
}));

vi.mock("@/hooks/use-create-group", () => ({
  useCreateGroup: () => ({ createGroup: vi.fn() }),
}));

vi.mock("@/hooks/use-create-tab", () => ({
  useCreateTab: () => vi.fn(),
}));

vi.mock("@/contexts/chrome-context", () => ({
  useChromeState: () => ({ sidebarOpen: true, sidebarWidth: 232 }),
  useChromeDispatch: () => ({ setSidebarOpen: vi.fn(), dismissSidebar: vi.fn() }),
}));

vi.mock("@/contexts/session-context", () => ({
  useSessionContext: () => ({
    servers: [],
    sessionsByServer: new Map(),
    isConnectedByServer: new Map(),
  }),
  usePlansGen: () => mocks.plansGen,
}));

vi.mock("@/contexts/server-dialogs-context", () => ({
  useServerDialogs: () => ({ requestKillServer: vi.fn() }),
}));

vi.mock("@/contexts/palette-actions-context", () => ({
  useRegisterPaletteActions: mocks.registerPalette,
}));

vi.mock("@/contexts/top-bar-slot-context", () => ({
  useRegisterTopBarSlot: mocks.registerTopBar,
  useSignalTopBarNotFound: vi.fn(),
}));

vi.mock("@/contexts/plan-context", () => ({
  usePlanQueue: () => null,
}));

vi.mock("@/components/toast", () => ({
  useToast: () => ({ addToast: mocks.addToast }),
}));

vi.mock("@/components/shell/shell", () => ({
  Shell: ({ children }: { children: ReactNode }) => <div data-testid="shell">{children}</div>,
}));

vi.mock("@/components/sidebar", () => ({
  Sidebar: () => <div data-testid="sidebar" />,
}));

vi.mock("@/components/status-bar", () => ({
  StatusBar: () => <div data-testid="status-bar" />,
}));

function makeIssue(identifier: string, over: Partial<PlanIssue> = {}): PlanIssue {
  return {
    identifier,
    title: `Title ${identifier}`,
    url: `https://linear.app/x/issue/${identifier}`,
    description: `Desc ${identifier}`,
    kind: "build",
    actor: "ai",
    repo: "hexokit",
    canonical_state: "Ready",
    bucket: "AI_READY",
    unlock_count: 0,
    reason: "",
    blocks: [],
    blocked_by: [],
    unmet_blockers: [],
    canceled_blockers: [],
    result: null,
    tabs: [],
    pr: null,
    ...over,
  };
}

function sampleDetail(mergeMode = "merge-auto"): PlanDetail {
  const cards: BlockerCard[] = [
    {
      key: "SHL-14",
      title: "Approve DAG mock",
      url: "https://linear.app/x/issue/SHL-14",
      kind: "decision",
      type: "decision",
      unlock_count: 2,
      reason: "unblocked decision",
      question: "Ship it?",
      options: [
        { label: "Approve & build", detail: "Proceed", recommended: true, source: "SHL-5" },
      ],
      upstream: [],
      actions: ["answer", "chart"],
    },
    {
      key: "SHL-13",
      title: "Escalated build",
      url: "https://linear.app/x/issue/SHL-13",
      kind: "build",
      type: "stuck_agent",
      unlock_count: 1,
      reason: "worker escalated",
      question: "Retry?",
      options: [],
      upstream: [],
      actions: ["retry", "cancel", "chart"],
    },
  ];

  return {
    project: {
      slug_id: "573761b6c268",
      name: "Plan to Plan",
      url: "https://linear.app/shllai/project/p-573761b6c268",
      content: "## Goal\nOrchestrate Linear plans.\n\n## Decisions So Far\n- SHL-2: Graph model",
      policy: {
        authority: "build",
        merge_mode: mergeMode,
        review_cap: 2,
        default_repo: "hexokit",
      },
    },
    workspaces: ["plan-to-plan"],
    issues: [
      makeIssue("SHL-6", { canonical_state: "Done", bucket: "DONE", blocks: ["SHL-8"] }),
      makeIssue("SHL-8", {
        canonical_state: "In Review",
        bucket: "IN_REVIEW",
        blocked_by: ["SHL-6"],
        blocks: ["SHL-7"],
        pr: { number: 1518, url: "https://github.com/x/y/pull/1518", state: "open", checks: "passing" },
      }),
      makeIssue("SHL-7", {
        canonical_state: "Ready",
        bucket: mergeMode === "stacked-prs" ? "AI_READY" : "BLOCKED",
        blocked_by: ["SHL-8"],
      }),
      makeIssue("SHL-12", {
        canonical_state: "In Progress",
        bucket: "AI_RUNNING",
        tabs: [{ server: "plan-to-plan", session: "main", window_id: "@8", name: "shl-12", agent_state: "active" }],
      }),
      makeIssue("SHL-14", {
        kind: "decision",
        actor: "human",
        repo: "",
        canonical_state: "Ready",
        bucket: "HITL_ACTIONABLE",
        unlock_count: 2,
        reason: "unblocked decision",
      }),
      makeIssue("SHL-13", {
        kind: "build",
        actor: "ai",
        canonical_state: "Needs Input",
        bucket: "HITL_ACTIONABLE",
        unlock_count: 1,
        reason: "worker escalated",
      }),
      makeIssue("SHL-22", {
        canonical_state: "Ready",
        bucket: "WAITING_CAPACITY",
        reason: "review_cap 2 reached",
        explanation: {
          why: "held by review_cap 2 reached",
          next_to_run: "merge or close an open PR to free review capacity",
        },
      }),
      makeIssue("SHL-18", {
        kind: "gate",
        actor: "human",
        repo: "",
        canonical_state: "Ready",
        bucket: "HITL_ACTIONABLE",
        unlock_count: 1,
        reason: "unblocked gate (ready for human)",
        explanation: {
          why: "unblocked gate awaiting human authorization",
          next_to_run: "human approves (xk plan answer) or rejects (xk plan reject)",
        },
      }),
      makeIssue("SHL-21", { kind: "research", canonical_state: "Ready", bucket: "AI_READY" }),
      makeIssue("SHL-9", {
        canonical_state: "In Progress",
        bucket: "CONTAINER",
        has_sub_issues: true,
        reason: "parent container",
      }),
      makeIssue("SHL-15", {
        parent_key: "SHL-9",
        canonical_state: "Done",
        bucket: "DONE",
      }),
      makeIssue("SHL-16", {
        parent_key: "SHL-9",
        canonical_state: "Backlog",
        bucket: "BACKLOG",
      }),
      makeIssue("SHL-19", {
        kind: "research",
        canonical_state: "Canceled",
        bucket: "CANCELED",
      }),
    ],
    human_queue: ["SHL-14", "SHL-13"],
    clear_queue: cards,
    hitl_quiescent: false,
    plan_complete: false,
  };
}

beforeEach(() => {
  mocks.params = { id: "573761b6c268" };
  mocks.isMobile = false;
  mocks.plansGen = 0;
  mocks.getPlan.mockResolvedValue(sampleDetail("merge-auto"));
  mocks.refreshPlan.mockResolvedValue(sampleDetail("merge-auto"));
  mocks.updatePlanPolicy.mockResolvedValue({
    project_slug: "573761b6c268",
    policy: { authority: "build", merge_mode: "stacked-prs", review_cap: 2, default_repo: "hexokit" },
    woke: [{ workspace: "plan-to-plan", loop: true }],
    unreadable: [],
  });
  mocks.answerPlanIssue.mockResolvedValue({ woke: [], unreadable: [] });
  mocks.rejectPlanIssue.mockResolvedValue({ woke: [], unreadable: [] });
  mocks.movePlanIssue.mockResolvedValue({ woke: [], unreadable: [] });
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

describe("PlanPage", () => {
  it("renders all 10 buckets, CONTAINER progress, WAITING_CAPACITY, and capacity pill", async () => {
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-header")).toBeInTheDocument());

    expect(screen.getByText("@rk_srv_plan_project · plan-to-plan")).toBeInTheDocument();
    expect(screen.getByTestId("plan-authority-badge")).toHaveTextContent("authority: build");
    expect(screen.getByTestId("plan-capacity-pill")).toHaveTextContent(
      "Workers 1/4 · Review Cap 1/2",
    );

    for (const bk of [
      "HITL_ACTIONABLE",
      "AI_READY",
      "AI_RUNNING",
      "IN_REVIEW",
      "WAITING_CAPACITY",
      "BLOCKED",
      "CONTAINER",
      "BACKLOG",
      "DONE",
      "CANCELED",
    ]) {
      expect(screen.getByTestId(`bucket-chip-${bk}`)).toBeInTheDocument();
    }

    const cont = screen.getByTestId("container-frame-SHL-9");
    expect(cont).toHaveTextContent("1/2 sub-issues Done");
  });

  it("updates merge_mode via POST /policy and reverts with an alert on failure", async () => {
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByLabelText("merge_mode policy selector")).toBeInTheDocument());

    const select = screen.getByLabelText("merge_mode policy selector") as HTMLSelectElement;
    expect(select.value).toBe("merge-auto");

    const edgeBefore = document.querySelector('[data-edge-id="SHL-8->SHL-7"]');
    expect(edgeBefore?.getAttribute("data-edge-status")).toBe("pending");

    mocks.getPlan.mockResolvedValueOnce(sampleDetail("stacked-prs"));
    fireEvent.change(select, { target: { value: "stacked-prs" } });
    await waitFor(() => {
      expect(mocks.updatePlanPolicy).toHaveBeenCalledWith("573761b6c268", {
        merge_mode: "stacked-prs",
      });
      const edgeAfter = document.querySelector('[data-edge-id="SHL-8->SHL-7"]');
      expect(edgeAfter?.getAttribute("data-edge-status")).toBe("stacked");
    });

    // Failure reverts the select and shows an accessible alert.
    mocks.updatePlanPolicy.mockRejectedValueOnce(new Error("Linear rejected policy"));
    fireEvent.change(select, { target: { value: "cherry-pick-ladder" } });
    await waitFor(() =>
      expect(screen.getByRole("alert")).toHaveTextContent("Linear rejected policy"),
    );
    expect(select.value).toBe("stacked-prs");
  });

  it("enforces Inspector backend guards: Answer only on non-terminal decision/gate, Retry on escalated AI, none on CONTAINER", async () => {
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("issue-inspector")).toBeInTheDocument());

    const inspector = screen.getByTestId("issue-inspector");
    // Default selected is SHL-14 (decision)
    expect(within(inspector).getByText("✓ Answer")).toBeInTheDocument();
    fireEvent.click(within(inspector).getByText("✓ Answer"));
    fireEvent.click(within(inspector).getByText("Approve & build ★"));
    fireEvent.click(within(inspector).getByText("Save Answer → Done"));
    await waitFor(() =>
      expect(mocks.answerPlanIssue).toHaveBeenCalledWith("573761b6c268", "SHL-14", {
        result: "- **Outcome:** Approve & build",
        gist: "Approve & build",
      }),
    );

    // Select escalated AI build SHL-13 -> no Answer button, yes Retry
    fireEvent.click(screen.getByTestId("dag-node-SHL-13"));
    expect(within(inspector).queryByText("✓ Answer")).toBeNull();
    expect(within(inspector).getByText("↺ Retry")).toBeInTheDocument();

    // Select CONTAINER SHL-9 -> shows Sub-Issues, omits leaf Ready/Backlog/Cancel/Answer
    fireEvent.click(screen.getByTestId("container-frame-SHL-9"));
    expect(within(inspector).getByText("Sub-Issues (1/2 Done)")).toBeInTheDocument();
    expect(within(inspector).queryByText("✓ Answer")).toBeNull();
    expect(within(inspector).queryByText("✕ Cancel")).toBeNull();
  });

  it("renders issue.explanation (why + next_to_run) and wires gate Approve vs Reject", async () => {
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("issue-inspector")).toBeInTheDocument());
    const inspector = screen.getByTestId("issue-inspector");

    // Select WAITING_CAPACITY node SHL-22 -> renders Why and Next to run
    fireEvent.click(screen.getByTestId("dag-node-SHL-22"));
    const exp = within(inspector).getByTestId("inspector-explanation");
    expect(exp).toHaveTextContent("Why: held by review_cap 2 reached");
    expect(exp).toHaveTextContent(
      "Next to run: merge or close an open PR to free review capacity",
    );

    // Select gate SHL-18 -> shows distinct Approve and Reject, omits redundant Cancel
    fireEvent.click(screen.getByTestId("dag-node-SHL-18"));
    expect(within(inspector).getByText("✓ Approve")).toBeInTheDocument();
    expect(within(inspector).getByTestId("inspector-reject-btn")).toBeInTheDocument();
    expect(within(inspector).queryByText("✕ Cancel")).toBeNull();

    // Open Reject form, validate non-empty reason requirement, then submit
    fireEvent.click(within(inspector).getByTestId("inspector-reject-btn"));
    const rejectForm = within(inspector).getByTestId("inspector-reject-form");
    const confirmBtn = within(rejectForm).getByRole("button", { name: "Confirm Reject" });
    expect(confirmBtn).toBeDisabled();

    fireEvent.change(within(rejectForm).getByPlaceholderText("Why is this gate denied?"), {
      target: { value: "Scope exceeds budget" },
    });
    expect(confirmBtn).toBeEnabled();
    fireEvent.click(confirmBtn);
    await waitFor(() =>
      expect(mocks.rejectPlanIssue).toHaveBeenCalledWith(
        "573761b6c268",
        "SHL-18",
        "Scope exceeds budget",
      ),
    );
  });

  it("toggles Project Map drawer and refetches on /ws/state event: plans without polling", async () => {
    const { rerender } = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-header")).toBeInTheDocument());
    expect(mocks.getPlan).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByText("☰ Map"));
    expect(screen.getByTestId("plan-map-drawer")).toHaveTextContent("Orchestrate Linear plans.");

    mocks.plansGen = 1;
    rerender(<PlanPage />);
    await waitFor(() => expect(mocks.getPlan).toHaveBeenCalledTimes(2));
  });

  it("renders recoverable error state when GET /api/plans/{id} fails", async () => {
    mocks.getPlan.mockRejectedValueOnce(new Error("Linear unavailable"));
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByRole("alert")).toBeInTheDocument());
    expect(screen.getByRole("alert")).toHaveTextContent("Could not load plan 573761b6c268");
    expect(screen.getByText("Retry")).toBeInTheDocument();
    expect(screen.getByText("← Back to Host")).toBeInTheDocument();
  });

  it("renders mobile Frontier default, Graph tab toggle, and full-screen Mobile Inspector", async () => {
    mocks.isMobile = true;
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("mobile-plan-view")).toBeInTheDocument());

    expect(screen.getByRole("tab", { name: "Frontier" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("◆ CLEAR QUEUE (2)")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "Graph" }));
    expect(screen.getByRole("tab", { name: "Graph" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByTestId("mobile-graph-waves")).toBeInTheDocument();

    fireEvent.click(screen.getByText(/SHL-14 ·/));
    const sheet = screen.getByTestId("mobile-issue-inspector");
    expect(sheet).toBeInTheDocument();
    // Gate SHL-18 / SHL-22 explanation also renders inside Mobile Inspector
    fireEvent.click(screen.getByLabelText("Close inspector"));
    await act(async () => {});
    expect(screen.queryByTestId("mobile-issue-inspector")).toBeNull();

    // Verify explanation renders in Mobile Inspector when tapping SHL-22
    fireEvent.click(screen.getByText(/SHL-22 ·/));
    const mobileSheet = screen.getByTestId("mobile-issue-inspector");
    expect(within(mobileSheet).getByTestId("inspector-explanation")).toHaveTextContent(
      "Next to run: merge or close an open PR to free review capacity",
    );
  });
});
