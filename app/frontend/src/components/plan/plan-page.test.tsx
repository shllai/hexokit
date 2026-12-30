import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";
import type { BlockerCard, PlanDetail, PlanIssue } from "@/api/client";
import { _resetForTests as resetOverlayPresence, count as overlayCount } from "@/lib/overlay-presence";
import { setOperatorChatContext } from "@/lib/quake-terminal";
import { hydrateComposeDrafts } from "@/lib/compose-draft-store";
import type { ProjectSession } from "@/types";
import { PlanPage } from "./plan-page";
import { PLAN_INSPECTOR_WIDTH_STORAGE_KEY } from "./use-plan-inspector-resize";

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
  getLinearAuthStatus: vi.fn(),
  refreshPlan: vi.fn(),
  updatePlanPolicy: vi.fn(),
  updatePlanExecutionHost: vi.fn(),
  answerPlanIssue: vi.fn(),
  rejectPlanIssue: vi.fn(),
  movePlanIssue: vi.fn(),
  chartPlanIssue: vi.fn(),
  bindPlan: vi.fn(),
  servers: [] as { name: string; sessionCount: number }[],
  sessionsByServer: new Map<string, ProjectSession[]>(),
}));

vi.mock("@tanstack/react-router", () => ({
  useParams: () => mocks.params,
  useNavigate: () => mocks.navigate,
  Link: ({
    children,
    to,
    params: _params,
    ...rest
  }: {
    children: ReactNode;
    to?: string;
    params?: Record<string, string>;
    [key: string]: unknown;
  }) => (
    <a href={to ?? "/"} {...rest}>
      {children}
    </a>
  ),
}));

vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  getPlan: mocks.getPlan,
  getLinearAuthStatus: mocks.getLinearAuthStatus,
  refreshPlan: mocks.refreshPlan,
  updatePlanPolicy: mocks.updatePlanPolicy,
  updatePlanExecutionHost: mocks.updatePlanExecutionHost,
  answerPlanIssue: mocks.answerPlanIssue,
  rejectPlanIssue: mocks.rejectPlanIssue,
  movePlanIssue: mocks.movePlanIssue,
  chartPlanIssue: mocks.chartPlanIssue,
  bindPlan: mocks.bindPlan,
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

vi.mock("@/contexts/session-context", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/contexts/session-context")>()),
  useSessionContext: () => ({
    servers: mocks.servers,
    sessionsByServer: mocks.sessionsByServer,
    isConnectedByServer: new Map(),
    attachServer: vi.fn(),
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
  useOptionalToast: () => ({ addToast: mocks.addToast }),
}));

vi.mock("@/components/terminal-client", () => ({
  TerminalClient: ({ server, windowId }: { server: string; windowId: string }) => (
    <div data-testid="embedded-terminal" data-server={server} data-window-id={windowId} />
  ),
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
  window.localStorage.removeItem(PLAN_INSPECTOR_WIDTH_STORAGE_KEY);
  Object.defineProperty(window, "innerWidth", { value: 1280, configurable: true, writable: true });
  mocks.params = { id: "573761b6c268" };
  mocks.isMobile = false;
  mocks.plansGen = 0;
  mocks.servers = [
    { name: "rk-daemon", sessionCount: 1 },
    { name: "hexokit", sessionCount: 1 },
  ];
  mocks.sessionsByServer = new Map([
    [
      "rk-daemon",
      [
        {
          name: "_rk-operator",
          hidden: true,
          windows: [
            {
              index: 0,
              windowId: "@9",
              name: "operator",
              worktreePath: "/tmp",
              activity: "idle",
              isActiveWindow: true,
              activityTimestamp: 0,
              role: "operator",
              agentState: "active",
            },
          ],
        },
      ],
    ],
  ]);
  setOperatorChatContext(null);
  hydrateComposeDrafts();
  mocks.bindPlan.mockReset().mockResolvedValue({ name: "Plan to Plan" });
  mocks.getPlan.mockResolvedValue(sampleDetail("merge-auto"));
  mocks.getLinearAuthStatus.mockResolvedValue({
    configured: true,
    env_override: false,
    oauth_client_id_configured: false,
    accounts: [{ org_slug: "shllai", org_name: "shll.ai", auth_kind: "api_key", source: "accounts", removable: true }],
  });
  mocks.refreshPlan.mockResolvedValue(sampleDetail("merge-auto"));
  mocks.updatePlanPolicy.mockResolvedValue({
    project_slug: "573761b6c268",
    policy: { authority: "build", merge_mode: "stacked-prs", review_cap: 2, default_repo: "hexokit" },
    woke: [{ workspace: "plan-to-plan", loop: true }],
    unreadable: [],
  });
  mocks.updatePlanExecutionHost.mockReset();
  mocks.answerPlanIssue.mockResolvedValue({ woke: [], unreadable: [] });
  mocks.rejectPlanIssue.mockResolvedValue({ woke: [], unreadable: [] });
  mocks.movePlanIssue.mockResolvedValue({ woke: [], unreadable: [] });
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  resetOverlayPresence();
});

describe("PlanPage", () => {
  it("sets gridArea content on <main>, cleans up plan-header, and groups 9 status buckets without CONTAINER", async () => {
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-header")).toBeInTheDocument());

    const main = screen.getByRole("main");
    expect(main.style.gridArea).toBe("content");

    const header = screen.getByTestId("plan-header");
    expect(within(header).queryByText(/@rk_srv_plan_project/)).toBeNull();
    expect(within(header).queryByText("Plan:")).toBeNull();
    expect(within(header).queryByRole("heading")).toBeNull();

    const wsChip = within(header).getByTestId("plan-workspace-chip-plan-to-plan");
    expect(wsChip).toHaveTextContent("plan-to-plan");
    expect(wsChip).toHaveAttribute("title", "Bound workspace plan-to-plan (@rk_srv_plan_project)");

    expect(screen.getByTestId("plan-authority-badge")).toHaveTextContent("authority: build");
    expect(screen.getByTestId("plan-header-needs-you")).toHaveClass("text-signal-yellow");
    expect(screen.getByTestId("plan-capacity-pill")).toHaveTextContent(
      "Workers 1/4 · Review Cap 1/2",
    );

    // CONTAINER is excluded from the status filter strip; all 9 status buckets render in 3 tiers.
    expect(screen.queryByTestId("bucket-chip-CONTAINER")).toBeNull();
    expect(screen.queryByTestId("frontier-empty-toggle")).toBeNull();

    const activeGroup = screen.getByTestId("frontier-group-active");
    const queuedGroup = screen.getByTestId("frontier-group-queued");
    const terminalGroup = screen.getByTestId("frontier-group-terminal");
    expect(
      within(activeGroup)
        .getAllByRole("button")
        .map((b) => b.getAttribute("data-testid")),
    ).toEqual([
      "bucket-chip-HITL_ACTIONABLE",
      "bucket-chip-AI_RUNNING",
      "bucket-chip-IN_REVIEW",
      "bucket-chip-AI_READY",
    ]);
    expect(
      within(queuedGroup)
        .getAllByRole("button")
        .map((b) => b.getAttribute("data-testid")),
    ).toEqual([
      "bucket-chip-WAITING_CAPACITY",
      "bucket-chip-BLOCKED",
      "bucket-chip-BACKLOG",
    ]);
    expect(
      within(terminalGroup)
        .getAllByRole("button")
        .map((b) => b.getAttribute("data-testid")),
    ).toEqual(["bucket-chip-DONE", "bucket-chip-CANCELED"]);
    expect(screen.getAllByTestId("frontier-group-divider")).toHaveLength(2);

    // Filtering by a sub-issue bucket keeps its parent CONTAINER frame visible (un-dimmed).
    fireEvent.click(screen.getByTestId("bucket-chip-DONE"));
    expect(screen.getByTestId("bucket-chip-DONE")).toHaveAttribute("aria-pressed", "true");
    const cont = screen.getByTestId("container-frame-SHL-9");
    expect(cont).toHaveTextContent("1/2 sub-issues Done");
    expect(cont).toHaveClass("opacity-100");
  });

  it("hides zero-count buckets behind +N empty, preserves selected zero-count chip, and tones down Needs You (0)", async () => {
    const sparseDetail: PlanDetail = {
      ...sampleDetail("merge-auto"),
      issues: [
        makeIssue("SHL-12", { canonical_state: "In Progress", bucket: "AI_RUNNING" }),
        makeIssue("SHL-6", { canonical_state: "Done", bucket: "DONE" }),
        makeIssue("SHL-9", {
          canonical_state: "In Progress",
          bucket: "CONTAINER",
          has_sub_issues: true,
        }),
      ],
      human_queue: [],
      clear_queue: [],
    };
    mocks.getPlan.mockResolvedValue(sparseDetail);

    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("frontier-strip")).toBeInTheDocument());

    // Needs You (0) uses quiet neutral styling rather than green accent.
    const needsYouBtn = screen.getByTestId("plan-header-needs-you");
    expect(needsYouBtn).toHaveTextContent("Needs You (0)");
    expect(needsYouBtn).toHaveClass("border-border", "text-text-secondary");
    expect(needsYouBtn).not.toHaveClass("text-accent-green");

    // Only Active (AI_RUNNING) and Terminal (DONE) groups render, with 1 divider between them.
    expect(screen.getByTestId("bucket-chip-AI_RUNNING")).toBeInTheDocument();
    expect(screen.getByTestId("bucket-chip-DONE")).toBeInTheDocument();
    expect(screen.queryByTestId("frontier-group-queued")).toBeNull();
    expect(screen.queryByTestId("bucket-chip-BLOCKED")).toBeNull();
    expect(screen.queryByTestId("bucket-chip-CONTAINER")).toBeNull();
    expect(screen.getAllByTestId("frontier-group-divider")).toHaveLength(1);

    const toggle = screen.getByTestId("frontier-empty-toggle");
    expect(toggle).toHaveTextContent("+7 empty");
    expect(toggle).toHaveAttribute("aria-expanded", "false");

    // Expanding reveals all 7 zero-count status buckets in their semantic tiers (2 dividers).
    fireEvent.click(toggle);
    expect(toggle).toHaveTextContent("Hide empty");
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByTestId("frontier-group-queued")).toBeInTheDocument();
    expect(screen.getByTestId("bucket-chip-BLOCKED")).toBeInTheDocument();
    expect(screen.getAllByTestId("frontier-group-divider")).toHaveLength(2);
    expect(screen.queryByTestId("bucket-chip-CONTAINER")).toBeNull();

    // Selecting a zero-count bucket and collapsing keeps the selected chip visible.
    fireEvent.click(screen.getByTestId("bucket-chip-BLOCKED"));
    expect(screen.getByTestId("bucket-chip-BLOCKED")).toHaveAttribute("aria-pressed", "true");
    fireEvent.click(toggle);
    expect(screen.getByTestId("bucket-chip-BLOCKED")).toBeInTheDocument();
    expect(screen.queryByTestId("bucket-chip-BACKLOG")).toBeNull();
    expect(screen.getByTestId("frontier-empty-toggle")).toHaveTextContent("+6 empty");
    expect(screen.getAllByTestId("frontier-group-divider")).toHaveLength(2);
  });

  it("keeps the selected filterBucket visible when its count drops to 0 on refetch", async () => {
    const initial = sampleDetail("merge-auto");
    mocks.getPlan.mockResolvedValueOnce(initial);

    const { rerender } = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("bucket-chip-AI_RUNNING")).toBeInTheDocument());

    // Select AI_RUNNING (initially count 1)
    fireEvent.click(screen.getByTestId("bucket-chip-AI_RUNNING"));
    expect(screen.getByTestId("bucket-chip-AI_RUNNING")).toHaveAttribute("aria-pressed", "true");

    // Next refetch removes AI_RUNNING issues (count drops to 0)
    mocks.getPlan.mockResolvedValueOnce({
      ...initial,
      issues: initial.issues.filter((i) => i.bucket !== "AI_RUNNING"),
    });
    mocks.plansGen = 1;
    rerender(<PlanPage />);

    await waitFor(() =>
      expect(screen.getByTestId("bucket-chip-AI_RUNNING")).toHaveTextContent("Running 0"),
    );
    expect(screen.getByTestId("bucket-chip-AI_RUNNING")).toHaveAttribute("aria-pressed", "true");
  });

  it("tones down mobile Needs You (0) to neutral styling", async () => {
    mocks.isMobile = true;
    mocks.getPlan.mockResolvedValue({
      ...sampleDetail("merge-auto"),
      human_queue: [],
      clear_queue: [],
    });

    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("mobile-plan-pill")).toBeInTheDocument());

    const pill = screen.getByTestId("mobile-plan-pill");
    expect(pill).toHaveTextContent("Needs You (0)");
    expect(pill).toHaveClass("border-border", "text-text-secondary");
    expect(pill).not.toHaveClass("text-accent-green");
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

  it("enforces Inspector Decide-now default open without duplicate trigger, Custom answer, Retry on escalated AI, and none on CONTAINER", async () => {
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("issue-inspector")).toBeInTheDocument());

    const inspector = screen.getByTestId("issue-inspector");
    // Default selected is SHL-14 (HITL_ACTIONABLE decision): inline composer open, zero duplicate ✓ Answer button.
    expect(within(inspector).getByTestId("inspector-answer-form")).toBeInTheDocument();
    expect(within(inspector).queryByText("✓ Answer")).toBeNull();
    expect(within(inspector).queryByTestId("inspector-decide-trigger")).toBeNull();

    // Explicit Custom answer chip works directly from textarea input without selecting a preset chip.
    expect(within(inspector).getByRole("button", { name: "Custom answer" })).toHaveAttribute("aria-pressed", "true");
    fireEvent.change(
      within(inspector).getByPlaceholderText("Custom answer or rationale (no chip required)…"),
      { target: { value: "Custom inline rationale" } },
    );
    fireEvent.click(within(inspector).getByRole("button", { name: "✓ Finalize Decision → Done" }));
    await waitFor(() =>
      expect(mocks.answerPlanIssue).toHaveBeenCalledWith("573761b6c268", "SHL-14", {
        result: "- **Outcome:** Custom inline rationale",
        gist: "Custom inline rationale",
      }),
    );

    // Re-open composer via single Decide trigger and verify selecting a preset chip submits properly.
    fireEvent.click(within(inspector).getByTestId("inspector-decide-trigger"));
    fireEvent.click(within(inspector).getByText("Approve & build ★"));
    fireEvent.click(within(inspector).getByRole("button", { name: "✓ Finalize Decision → Done" }));
    await waitFor(() =>
      expect(mocks.answerPlanIssue).toHaveBeenCalledWith("573761b6c268", "SHL-14", {
        result: "- **Outcome:** Approve & build",
        gist: "Approve & build",
      }),
    );

    // Select escalated AI build SHL-13 -> no Answer composer, yes Retry → Ready
    fireEvent.click(screen.getByTestId("dag-node-SHL-13"));
    expect(within(inspector).queryByTestId("inspector-answer-form")).toBeNull();
    expect(within(inspector).getByRole("button", { name: "↺ Retry → Ready" })).toBeInTheDocument();

    // Select CONTAINER SHL-9 via its title bar -> shows Sub-Issues, omits leaf Ready/Backlog/Cancel/Answer
    fireEvent.click(screen.getByTestId("container-header-SHL-9"));
    expect(within(inspector).getByText("Sub-Issues (1/2 Done)")).toBeInTheDocument();
    expect(within(inspector).queryByTestId("inspector-answer-form")).toBeNull();
    fireEvent.click(within(inspector).getByTestId("inspector-more-actions-btn"));
    expect(within(inspector).queryByRole("menuitem", { name: /Cancel issue/ })).toBeNull();
  });

  it("hides single Decide trigger on BLOCKED decision when opened and restores it on Cancel", async () => {
    const base = sampleDetail("merge-auto");
    base.issues.push(
      makeIssue("SHL-30", {
        kind: "decision",
        actor: "human",
        canonical_state: "Ready",
        bucket: "BLOCKED",
        blocked_by: ["SHL-12"],
        unmet_blockers: ["SHL-12"],
      }),
    );
    mocks.getPlan.mockResolvedValue(base);

    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("dag-node-SHL-30")).toBeInTheDocument());

    fireEvent.click(screen.getByTestId("dag-node-SHL-30"));
    const inspector = screen.getByTestId("issue-inspector");
    expect(within(inspector).queryByTestId("inspector-answer-form")).toBeNull();
    const trigger = within(inspector).getByTestId("inspector-decide-trigger");
    expect(trigger).toHaveTextContent("✓ Decide now");

    fireEvent.click(trigger);
    expect(within(inspector).getByTestId("inspector-answer-form")).toBeInTheDocument();
    expect(within(inspector).queryByTestId("inspector-decide-trigger")).toBeNull();

    fireEvent.click(within(inspector).getByRole("button", { name: "Cancel" }));
    expect(within(inspector).queryByTestId("inspector-answer-form")).toBeNull();
    expect(within(inspector).getByTestId("inspector-decide-trigger")).toBeInTheDocument();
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

    // Select gate SHL-18 -> shows distinct Approve Gate → Done and Reject → Canceled, omits Cancel issue
    fireEvent.click(screen.getByTestId("dag-node-SHL-18"));
    expect(within(inspector).getByRole("button", { name: "✓ Approve Gate → Done" })).toBeInTheDocument();
    expect(within(inspector).getByTestId("inspector-reject-btn")).toBeInTheDocument();
    fireEvent.click(within(inspector).getByTestId("inspector-more-actions-btn"));
    expect(within(inspector).queryByRole("menuitem", { name: /Cancel issue/ })).toBeNull();
    fireEvent.keyDown(document, { key: "Escape" });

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

  it("handles unbound Discuss with Operator draft, disabled Chart in Tab hint, More actions transient overlay, stuck pane tail, and Gate Artifact Preview", async () => {
    const base = sampleDetail("merge-auto");
    base.workspaces = [];
    base.issues = [
      makeIssue("SHL-20", {
        kind: "prototype",
        canonical_state: "Done",
        bucket: "DONE",
        result: {
          comment_id: "c-20",
          body: "Study: `docs/wiki/host-operator-studies.html`",
          hash: "h-20",
          updated_at: "2026-12-26T10:00:00Z",
        },
      }),
      makeIssue("SHL-18", {
        kind: "gate",
        actor: "human",
        repo: "",
        canonical_state: "Ready",
        bucket: "HITL_ACTIONABLE",
        unlock_count: 1,
        blocked_by: ["SHL-20"],
      }),
      makeIssue("SHL-13", {
        kind: "build",
        actor: "ai",
        canonical_state: "Needs Input",
        bucket: "HITL_ACTIONABLE",
        unlock_count: 1,
        reason: "worker escalated",
        tabs: [
          {
            server: "ws",
            session: "main",
            window_id: "@64",
            name: "shl-13",
            agent_state: "waiting",
            idle_duration: "9m",
            pane_tail: "FAIL internal/operator/state_test.go:118\nBody Timeout Error",
          },
        ],
      }),
    ];
    base.human_queue = ["SHL-18", "SHL-13"];
    base.clear_queue = [
      {
        key: "SHL-18",
        title: "Approve study",
        url: "https://linear.app/x/issue/SHL-18",
        kind: "gate",
        type: "gate",
        unlock_count: 1,
        reason: "unblocked gate",
        question: "Review study",
        options: [],
        upstream: [
          {
            key: "SHL-20",
            title: "Design study",
            url: "https://linear.app/x/issue/SHL-20",
            result: "Study: `docs/wiki/host-operator-studies.html`",
          },
        ],
        actions: ["answer", "reject", "chart"],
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
    mocks.getPlan.mockResolvedValue(base);

    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("issue-inspector")).toBeInTheDocument());
    const inspector = screen.getByTestId("issue-inspector");

    // Unbound plan disables Chart in Tab with explicit inline hint, while Discuss with Operator stays enabled.
    const chartBtn = within(inspector).getByRole("button", { name: "◆ Chart in Tab" });
    expect(chartBtn).toBeDisabled();
    expect(within(inspector).getByTestId("inspector-unbound-chart-hint")).toHaveTextContent(
      "Bind a workspace to chart in tab — Discuss with Operator works now.",
    );

    // Command palette includes Plan: Discuss with Operator, Preview artifact, and tab switches.
    const lastPaletteCall = mocks.registerPalette.mock.calls.at(-1)?.[0] as Array<{ label: string }>;
    expect(lastPaletteCall.map((a) => a.label)).toContain("Plan: Discuss with Operator");
    expect(lastPaletteCall.map((a) => a.label)).toContain("Plan: Preview artifact");
    expect(lastPaletteCall.map((a) => a.label)).toContain("Plan: Switch to DAG view");
    expect(lastPaletteCall.map((a) => a.label)).toContain("Plan: Switch to Operator tab");

    // Preview Artifact opens modal with modal overlay presence and iframe src.
    fireEvent.click(within(inspector).getByTestId("inspector-preview-artifact-btn"));
    const modal = screen.getByTestId("artifact-preview-modal");
    expect(modal).toBeInTheDocument();
    expect(overlayCount("modal")).toBe(1);
    const iframe = within(modal).getByTitle("Preview host-operator-studies.html");
    expect(iframe).toHaveAttribute(
      "src",
      "/api/plans/573761b6c268/artifacts/docs/wiki/host-operator-studies.html?repo=hexokit&source=SHL-20",
    );
    expect(iframe).toHaveAttribute("sandbox", "allow-scripts allow-same-origin allow-forms allow-popups");
    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByTestId("artifact-preview-modal")).toBeNull();
    expect(overlayCount("modal")).toBe(0);

    // Select stuck_agent SHL-13 -> shows live pane tail + collapse toggle + More actions transient overlay.
    fireEvent.click(screen.getByTestId("dag-node-SHL-13"));
    const tailBox = within(inspector).getByTestId("stuck-pane-tail");
    expect(tailBox).toHaveTextContent("LIVE PANE TAIL (ws/@64 · idle 9m)");
    expect(within(tailBox).getByTestId("stuck-pane-tail-pre")).toHaveTextContent("Body Timeout Error");
    const toggleTail = within(tailBox).getByRole("button", { name: /Hide tail/ });
    expect(toggleTail).toHaveAttribute("aria-expanded", "true");
    fireEvent.click(toggleTail);
    expect(within(tailBox).queryByTestId("stuck-pane-tail-pre")).toBeNull();

    // ⋯ More actions popover registers transient overlay presence and houses Ready ↔ Backlog + 2-step Cancel.
    fireEvent.click(within(inspector).getByTestId("inspector-more-actions-btn"));
    expect(within(inspector).getByTestId("inspector-more-menu")).toBeInTheDocument();
    expect(overlayCount("transient")).toBe(1);
    fireEvent.click(within(inspector).getByRole("menuitem", { name: "✕ Cancel issue…" }));
    expect(overlayCount("transient")).toBe(0);
    expect(within(inspector).getByRole("group", { name: "Confirm cancel" })).toBeInTheDocument();

    // Discuss with Operator switches into the embedded Operator tab, pre-fills draft, and keeps unbound Wave 0 usable.
    const discussBtn = within(inspector).getByRole("button", { name: "Discuss with Operator" });
    expect(discussBtn).toBeEnabled();
    fireEvent.click(discussBtn);
    const pane = await screen.findByTestId("plan-operator-pane");
    expect(pane).toBeInTheDocument();
    expect(screen.queryByTestId("frontier-strip")).toBeNull();
    expect(screen.getByTestId("plan-operator-unbound-banner")).toBeInTheDocument();
    expect(screen.getByTestId("embedded-terminal")).toHaveAttribute("data-server", "rk-daemon");
    const input = screen.getByTestId("plan-operator-compose-input") as HTMLTextAreaElement;
    expect(input.value).toBe("Let's discuss SHL-13 (Title SHL-13) in plan Plan to Plan (573761b6c268).");
    expect(input).toHaveFocus();
  });

  it("supports desktop DAG | Operator tab switching, unbound Bind workspace, and mobile Frontier | Graph | Operator", async () => {
    const unbound = { ...sampleDetail("merge-auto"), workspaces: [] };
    mocks.getPlan.mockResolvedValue(unbound);

    const { unmount } = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-view-tabs")).toBeInTheDocument());
    expect(screen.getByTestId("plan-tab-dag")).toHaveAttribute("aria-selected", "true");
    expect(screen.getByTestId("plan-tab-operator")).toHaveAttribute("aria-selected", "false");

    fireEvent.click(screen.getByTestId("plan-tab-operator"));
    expect(screen.getByTestId("plan-tab-operator")).toHaveAttribute("aria-selected", "true");
    expect(screen.getByTestId("plan-operator-unbound-banner")).toBeInTheDocument();
    expect(screen.getByTestId("quake-terminal-context")).toHaveTextContent("Plan: Plan to Plan");

    fireEvent.click(screen.getByTestId("plan-operator-bind-workspace"));
    fireEvent.click(within(screen.getByTestId("plan-operator-bind-menu")).getByRole("button", { name: "hexokit" }));
    await waitFor(() => expect(mocks.bindPlan).toHaveBeenCalledWith("573761b6c268", "hexokit"));

    // Switch back to DAG tab.
    fireEvent.click(screen.getByTestId("plan-tab-dag"));
    expect(screen.getByTestId("frontier-strip")).toBeInTheDocument();
    unmount();

    // Mobile 375px Frontier | Graph | Operator + Discuss handoff from mobile inspector sheet.
    mocks.isMobile = true;
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("mobile-plan-view-tabs")).toBeInTheDocument());
    expect(screen.getByTestId("mobile-plan-tab-operator")).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("mobile-plan-tab-operator"));
    expect(screen.getByTestId("plan-operator-pane")).toBeInTheDocument();
    expect(screen.getByTestId("plan-operator-unbound-banner")).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("mobile-plan-tab-frontier"));
    fireEvent.click(screen.getAllByText(/SHL-14/)[0]);
    const sheet = screen.getByTestId("mobile-issue-inspector");
    fireEvent.click(within(sheet).getByRole("button", { name: "Discuss with Operator" }));
    await waitFor(() => expect(screen.queryByTestId("mobile-issue-inspector")).toBeNull());
    expect(screen.getByTestId("mobile-plan-tab-operator")).toHaveAttribute("aria-selected", "true");
    const mobileInput = screen.getByTestId("plan-operator-compose-input") as HTMLTextAreaElement;
    expect(mobileInput.value).toContain("SHL-14");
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

  it("hides CANCELED issues by default, toggles via Show canceled (N), auto-reveals on Canceled chip and Inspector links, and falls back selection", async () => {
    const base = sampleDetail("merge-auto");
    // Link SHL-6 (Done) -> SHL-19 (Canceled) via blocked_by so SHL-19 is hidden by default
    // (terminal-only dependent) yet clickable from SHL-6's Blocked By section in Inspector.
    const shl6 = base.issues.find((i) => i.identifier === "SHL-6")!;
    shl6.blocked_by = ["SHL-19"];
    const shl19 = base.issues.find((i) => i.identifier === "SHL-19")!;
    shl19.blocks = ["SHL-6"];
    mocks.getPlan.mockResolvedValue(base);

    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("frontier-strip")).toBeInTheDocument());

    // Hidden by default; Show canceled (1) rendered with aria-pressed="false".
    expect(screen.queryByTestId("dag-node-SHL-19")).toBeNull();
    const toggle = screen.getByTestId("frontier-show-canceled-toggle");
    expect(toggle).toHaveTextContent("Show canceled (1)");
    expect(toggle).toHaveAttribute("aria-pressed", "false");

    // Toggle on -> SHL-19 appears; select SHL-19 -> toggle off -> selection falls back to visible issue.
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByTestId("dag-node-SHL-19")).toBeInTheDocument();

    fireEvent.click(screen.getByTestId("dag-node-SHL-19"));
    expect(screen.getByTestId("issue-inspector")).toHaveTextContent("SHL-19");

    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    expect(screen.queryByTestId("dag-node-SHL-19")).toBeNull();
    expect(screen.getByTestId("issue-inspector")).toHaveTextContent("SHL-14");

    // Clicking the Canceled bucket filter chip auto-enables showCanceled.
    fireEvent.click(screen.getByTestId("bucket-chip-CANCELED"));
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByTestId("bucket-chip-CANCELED")).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByTestId("dag-node-SHL-19")).toBeInTheDocument();

    // Toggling Show canceled off while filtered to CANCELED resets filterBucket to ALL.
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByTestId("bucket-chip-CANCELED")).toHaveAttribute("aria-pressed", "false");
    expect(screen.queryByTestId("dag-node-SHL-19")).toBeNull();

    // Clicking a hidden canceled reference in Inspector Blocked By auto-enables showCanceled and selects it.
    fireEvent.click(screen.getByTestId("dag-node-SHL-6"));
    const inspector = screen.getByTestId("issue-inspector");
    fireEvent.click(within(inspector).getByRole("button", { name: /SHL-19 · Canceled/ }));
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByTestId("dag-node-SHL-19")).toBeInTheDocument();
    expect(screen.getByTestId("issue-inspector")).toHaveTextContent("Title SHL-19");
  });

  it("omits Show canceled toggle when no canceled issues exist and handles all-canceled plans cleanly", async () => {
    const noCanceled: PlanDetail = {
      ...sampleDetail("merge-auto"),
      issues: [
        makeIssue("SHL-6", { canonical_state: "Done", bucket: "DONE" }),
      ],
      human_queue: [],
      clear_queue: [],
    };
    mocks.getPlan.mockResolvedValueOnce(noCanceled);

    const { unmount } = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("frontier-strip")).toBeInTheDocument());
    expect(screen.queryByTestId("frontier-show-canceled-toggle")).toBeNull();
    unmount();

    const allCanceled: PlanDetail = {
      ...sampleDetail("merge-auto"),
      issues: [
        makeIssue("SHL-19", { canonical_state: "Canceled", bucket: "CANCELED" }),
      ],
      human_queue: [],
      clear_queue: [],
    };
    mocks.getPlan.mockResolvedValueOnce(allCanceled);

    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("frontier-strip")).toBeInTheDocument());
    expect(
      screen.getByText("All issues in this plan are canceled. Enable Show canceled to view them."),
    ).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("frontier-show-canceled-toggle"));
    expect(screen.getByTestId("dag-node-SHL-19")).toBeInTheDocument();
  });

  it("keeps fail-closed CANCELED blockers visible by default and mirrors Show canceled (N) on mobile", async () => {
    const failClosedDetail: PlanDetail = {
      ...sampleDetail("merge-auto"),
      issues: [
        makeIssue("SHL-18", {
          kind: "gate",
          canonical_state: "Canceled",
          bucket: "CANCELED",
          blocks: ["SHL-17"],
        }),
        makeIssue("SHL-17", {
          canonical_state: "Needs Input",
          bucket: "HITL_ACTIONABLE",
          blocked_by: ["SHL-18"],
          canceled_blockers: ["SHL-18"],
        }),
        makeIssue("SHL-19", {
          canonical_state: "Canceled",
          bucket: "CANCELED",
        }),
      ],
      human_queue: ["SHL-17"],
      clear_queue: [],
    };
    mocks.getPlan.mockResolvedValue(failClosedDetail);

    const { unmount } = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("frontier-strip")).toBeInTheDocument());
    // Fail-closed SHL-18 stays visible while unlinked SHL-19 is hidden.
    expect(screen.getByTestId("dag-node-SHL-18")).toBeInTheDocument();
    expect(screen.queryByTestId("dag-node-SHL-19")).toBeNull();
    expect(screen.getByTestId("frontier-show-canceled-toggle")).toHaveTextContent(
      "Show canceled (2)",
    );
    unmount();

    // Mobile mirrors Show canceled (2) across Frontier and Graph tabs.
    mocks.isMobile = true;
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("mobile-plan-view")).toBeInTheDocument());
    const mobileToggle = screen.getByTestId("mobile-show-canceled-toggle");
    expect(mobileToggle).toHaveTextContent("Show canceled (2)");
    expect(mobileToggle).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByText("Title SHL-18")).toBeInTheDocument();
    expect(screen.queryByText("Title SHL-19")).toBeNull();

    fireEvent.click(mobileToggle);
    expect(mobileToggle).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByText("Title SHL-19")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("tab", { name: "Graph" }));
    expect(screen.getByText(/SHL-19 ·/)).toBeInTheDocument();

    fireEvent.click(mobileToggle);
    expect(screen.queryByText(/SHL-19 ·/)).toBeNull();
  });

  it("shows base_branch badge in header and under Policy (Live) in PlanMapDrawer when set, and omits when unset", async () => {
    // Unset by default: badge and drawer item omitted.
    const { unmount } = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-header")).toBeInTheDocument());
    expect(screen.queryByTestId("plan-base-branch-badge")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "☰ Map" }));
    const drawerUnset = screen.getByTestId("plan-map-drawer");
    expect(within(drawerUnset).queryByText(/base_branch:/)).toBeNull();
    unmount();

    // When policy.base_branch is set: desktop header + Map drawer + mobile strip all display it.
    const baseDetail = sampleDetail("integration-branch");
    baseDetail.project.policy = {
      ...baseDetail.project.policy!,
      base_branch: "feat/unified-op",
    };
    mocks.getPlan.mockResolvedValue(baseDetail);

    const { unmount: unmountDesktop } = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-header")).toBeInTheDocument());
    expect(screen.getByTestId("plan-base-branch-badge")).toHaveTextContent(
      "base: feat/unified-op",
    );
    fireEvent.click(screen.getByRole("button", { name: "☰ Map" }));
    const drawerSet = screen.getByTestId("plan-map-drawer");
    expect(within(drawerSet).getByText("base_branch: feat/unified-op")).toBeInTheDocument();
    unmountDesktop();

    mocks.isMobile = true;
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("mobile-plan-view")).toBeInTheDocument());
    expect(screen.getByTestId("mobile-plan-base-branch-badge")).toHaveTextContent(
      "base: feat/unified-op",
    );
  });

  it("renders a single Preview Artifact button in IssueInspector when upstream and issue repeat the same file via /present/ and repo path", async () => {
    const dupDetail = sampleDetail("merge-auto");
    dupDetail.project.policy = { ...dupDetail.project.policy!, default_repo: undefined };
    dupDetail.issues = [
      makeIssue("SHL-20", {
        kind: "prototype",
        repo: "hexokit",
        canonical_state: "Done",
        bucket: "DONE",
        result: {
          comment_id: "c-20",
          body: [
            "Presented: /present/hexokit/abc12345/gr-p1-grid-layout-prototype.html?v=1735000100",
            "Committed: `docs/wiki/gr-p1-grid-layout-prototype.html`",
          ].join("\n"),
          hash: "h20",
          updated_at: "2026-12-27T10:00:00Z",
        },
      }),
      makeIssue("SHL-21", {
        kind: "decision",
        repo: undefined,
        canonical_state: "Ready",
        bucket: "HITL_ACTIONABLE",
        blocked_by: ["SHL-20"],
        description: [
          "Review /present/hexokit/abc12345/gr-p1-grid-layout-prototype.html?v=1735000999",
          "or `docs/wiki/gr-p1-grid-layout-prototype.html`.",
        ].join("\n"),
      }),
    ];
    dupDetail.clear_queue = [];
    dupDetail.human_queue = ["SHL-21"];
    mocks.getPlan.mockResolvedValue(dupDetail);

    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("issue-inspector")).toBeInTheDocument());

    const inspector = screen.getByTestId("issue-inspector");
    const previewButtons = within(inspector).getAllByRole("button", { name: /Preview/ });
    expect(previewButtons).toHaveLength(1);
    expect(previewButtons[0]).toHaveTextContent("↗ Preview Artifact");

    fireEvent.click(previewButtons[0]);
    const iframe = within(screen.getByTestId("artifact-preview-modal")).getByTitle(
      "Preview gr-p1-grid-layout-prototype.html",
    );
    expect(iframe).toHaveAttribute(
      "src",
      "/api/plans/573761b6c268/artifacts/docs/wiki/gr-p1-grid-layout-prototype.html?repo=hexokit&source=SHL-20",
    );
  });

  it("resizes the desktop Issue Inspector via drag, keyboard, double-click, and palette with clamping and localStorage persistence", async () => {
    const { unmount } = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("issue-inspector-resize-handle")).toBeInTheDocument());

    const split = screen.getByTestId("plan-dag-split");
    const handle = screen.getByTestId("issue-inspector-resize-handle");
    expect(split.style.getPropertyValue("--plan-inspector-width")).toBe("342px");
    expect(handle).toHaveAttribute("role", "separator");
    expect(handle).toHaveAttribute("aria-orientation", "vertical");
    expect(handle).toHaveAttribute("aria-valuenow", "342");
    expect(handle).toHaveAttribute("aria-valuemin", "280");
    expect(handle).toHaveAttribute("aria-valuemax", "680");

    // Drag left by 150px -> widens right-side inspector from 342px to 492px and lights sash.
    fireEvent.pointerDown(handle, { clientX: 900, pointerId: 1, button: 0 });
    expect(handle.className).toContain("rk-sash-lit");
    expect(split.className).toContain("select-none");
    expect(overlayCount("transient")).toBeGreaterThan(0);

    fireEvent.pointerMove(document, { clientX: 750 });
    expect(split.style.getPropertyValue("--plan-inspector-width")).toBe("492px");
    expect(handle).toHaveAttribute("aria-valuenow", "492");

    // Dragging way past max clamps to 680px.
    fireEvent.pointerMove(document, { clientX: 100 });
    expect(split.style.getPropertyValue("--plan-inspector-width")).toBe("680px");

    // Dragging right past min clamps to 280px, then settle at 480px.
    fireEvent.pointerMove(document, { clientX: 1200 });
    expect(split.style.getPropertyValue("--plan-inspector-width")).toBe("280px");
    fireEvent.pointerMove(document, { clientX: 762 }); // 342 + (900 - 762) = 480
    fireEvent.pointerUp(document);

    expect(handle.className).not.toContain("rk-sash-lit");
    expect(document.body.style.cursor).toBe("");
    expect(window.localStorage.getItem(PLAN_INSPECTOR_WIDTH_STORAGE_KEY)).toBe("480");
    unmount();

    // Remount restores persisted width from localStorage.
    const second = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-dag-split")).toBeInTheDocument());
    expect(screen.getByTestId("plan-dag-split").style.getPropertyValue("--plan-inspector-width")).toBe("480px");

    // Narrowing viewport below 60% clamps rendered width without corrupting stored preference.
    act(() => {
      Object.defineProperty(window, "innerWidth", { value: 600, configurable: true, writable: true });
      window.dispatchEvent(new Event("resize"));
    });
    expect(screen.getByTestId("plan-dag-split").style.getPropertyValue("--plan-inspector-width")).toBe("360px");
    expect(window.localStorage.getItem(PLAN_INSPECTOR_WIDTH_STORAGE_KEY)).toBe("480");

    // Zero-movement click on the handle while narrowed must not overwrite the wider stored preference.
    const narrowedHandle = screen.getByTestId("issue-inspector-resize-handle");
    fireEvent.pointerDown(narrowedHandle, { clientX: 240, pointerId: 2, button: 0 });
    fireEvent.pointerUp(document);
    expect(window.localStorage.getItem(PLAN_INSPECTOR_WIDTH_STORAGE_KEY)).toBe("480");

    // Restore wide viewport -> persisted 480px resumes.
    act(() => {
      Object.defineProperty(window, "innerWidth", { value: 1280, configurable: true, writable: true });
      window.dispatchEvent(new Event("resize"));
    });
    expect(screen.getByTestId("plan-dag-split").style.getPropertyValue("--plan-inspector-width")).toBe("480px");

    // Keyboard controls: ArrowLeft widens (+24), ArrowRight narrows (-24), Home -> 280, End -> 680, Enter -> 342.
    const handle2 = screen.getByTestId("issue-inspector-resize-handle");
    fireEvent.keyDown(handle2, { key: "ArrowLeft" });
    expect(handle2).toHaveAttribute("aria-valuenow", "504");
    fireEvent.keyDown(handle2, { key: "ArrowRight", shiftKey: true });
    expect(handle2).toHaveAttribute("aria-valuenow", "456");
    fireEvent.keyDown(handle2, { key: "Home" });
    expect(handle2).toHaveAttribute("aria-valuenow", "280");
    fireEvent.keyDown(handle2, { key: "End" });
    expect(handle2).toHaveAttribute("aria-valuenow", "680");
    fireEvent.keyDown(handle2, { key: "Enter" });
    expect(handle2).toHaveAttribute("aria-valuenow", "342");

    // Widen again, then reset via double-click.
    fireEvent.keyDown(handle2, { key: "ArrowLeft", shiftKey: true });
    expect(handle2).toHaveAttribute("aria-valuenow", "390");
    fireEvent.doubleClick(handle2);
    expect(handle2).toHaveAttribute("aria-valuenow", "342");
    expect(window.localStorage.getItem(PLAN_INSPECTOR_WIDTH_STORAGE_KEY)).toBe("342");

    // Widen again, then reset via Command Palette action.
    fireEvent.keyDown(handle2, { key: "ArrowLeft", shiftKey: true });
    expect(handle2).toHaveAttribute("aria-valuenow", "390");
    const lastPalette = mocks.registerPalette.mock.calls.at(-1)?.[0] as Array<{
      id: string;
      label: string;
      onSelect: () => void;
    }>;
    const resetAction = lastPalette.find((a) => a.label === "Plan: Reset inspector width");
    expect(resetAction).toBeDefined();
    act(() => resetAction!.onSelect());
    expect(handle2).toHaveAttribute("aria-valuenow", "342");
    second.unmount();
  });

  it("handles corrupt, out-of-range, and throwing localStorage gracefully and omits resize handle on mobile", async () => {
    window.localStorage.setItem(PLAN_INSPECTOR_WIDTH_STORAGE_KEY, "not-a-number");
    const bad = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-dag-split")).toBeInTheDocument());
    expect(screen.getByTestId("plan-dag-split").style.getPropertyValue("--plan-inspector-width")).toBe("342px");
    bad.unmount();

    window.localStorage.setItem(PLAN_INSPECTOR_WIDTH_STORAGE_KEY, "9999");
    const huge = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-dag-split")).toBeInTheDocument());
    expect(screen.getByTestId("plan-dag-split").style.getPropertyValue("--plan-inspector-width")).toBe("680px");
    huge.unmount();

    const getItemSpy = vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("storage blocked");
    });
    const setItemSpy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("storage blocked");
    });
    try {
      const blocked = render(<PlanPage />);
      await waitFor(() => expect(screen.getByTestId("issue-inspector-resize-handle")).toBeInTheDocument());
      const handle = screen.getByTestId("issue-inspector-resize-handle");
      expect(handle).toHaveAttribute("aria-valuenow", "342");
      fireEvent.keyDown(handle, { key: "ArrowLeft" });
      expect(handle).toHaveAttribute("aria-valuenow", "366");
      blocked.unmount();
    } finally {
      getItemSpy.mockRestore();
      setItemSpy.mockRestore();
    }

    mocks.isMobile = true;
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("mobile-plan-view")).toBeInTheDocument());
    expect(screen.queryByTestId("issue-inspector-resize-handle")).toBeNull();
  });

  it("renders non-fatal stale rate-limited badge on desktop and mobile while keeping DAG usable", async () => {
    const staleDetail: PlanDetail = {
      ...sampleDetail(),
      stale: true,
      stale_reason: "Linear API rate-limited until 2026-12-29T12:05:00Z; showing cached data",
      rate_limited_until: "2026-12-29T12:05:00Z",
    };
    mocks.getPlan.mockResolvedValue(staleDetail);

    const desktop = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-stale-badge")).toBeInTheDocument());
    expect(screen.getByTestId("plan-stale-badge")).toHaveTextContent("Cached · rate-limited");
    expect(screen.getByTestId("dag-canvas")).toBeInTheDocument();
    desktop.unmount();

    mocks.isMobile = true;
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("mobile-plan-stale-badge")).toBeInTheDocument());
    expect(screen.getByTestId("mobile-plan-stale-badge")).toHaveTextContent("Cached · rate-limited");
  });

  it("displays subtle org_slug pill in desktop and mobile Plan DAG headers only when >1 Linear account is connected", async () => {
    const base = sampleDetail();
    const orgDetail: PlanDetail = {
      ...base,
      project: { ...base.project, org_slug: "acme", org_name: "Acme Corp" },
    };
    mocks.getPlan.mockResolvedValue(orgDetail);

    // Single connected account -> badge hidden.
    const single = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-header")).toBeInTheDocument());
    expect(screen.queryByTestId("plan-org-badge")).toBeNull();
    single.unmount();

    // Two connected accounts -> badge visible on desktop and mobile.
    mocks.getLinearAuthStatus.mockResolvedValue({
      configured: true,
      env_override: false,
      oauth_client_id_configured: true,
      accounts: [
        { org_slug: "shllai", org_name: "shll.ai", auth_kind: "oauth", source: "accounts", removable: true },
        { org_slug: "acme", org_name: "Acme Corp", auth_kind: "api_key", source: "accounts", removable: true },
      ],
    });
    const desktop = render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("plan-org-badge")).toBeInTheDocument());
    expect(screen.getByTestId("plan-org-badge")).toHaveTextContent("acme");
    desktop.unmount();

    mocks.isMobile = true;
    render(<PlanPage />);
    await waitFor(() => expect(screen.getByTestId("mobile-plan-org-badge")).toBeInTheDocument());
    expect(screen.getByTestId("mobile-plan-org-badge")).toHaveTextContent("acme");
  });

  it("shows Execution host selector, blocks switching while workers are active, switches hosts, and reverts on failure", async () => {
    const idleIssues = sampleDetail("merge-auto").issues.filter((i) => i.identifier !== "SHL-12");
    const hostOptions = [
      { name: "mac-mini", is_local: true, configured: true },
      { name: "aws-01", url: "https://aws-01.tail1234.ts.net", is_local: false, configured: true },
    ];
    const activeDetail: PlanDetail = {
      ...sampleDetail("merge-auto"),
      execution_host: {
        current: "mac-mini",
        local_host: "mac-mini",
        is_local: true,
        active_workers: ["SHL-12"],
        hosts: hostOptions,
      },
    };
    const idleLocalDetail: PlanDetail = {
      ...sampleDetail("merge-auto"),
      issues: idleIssues,
      execution_host: {
        current: "mac-mini",
        local_host: "mac-mini",
        is_local: true,
        active_workers: [],
        hosts: hostOptions,
      },
    };
    const idleRemoteDetail: PlanDetail = {
      ...idleLocalDetail,
      project: {
        ...idleLocalDetail.project,
        policy: { ...idleLocalDetail.project.policy!, owner_host: "aws-01" },
      },
      execution_host: {
        current: "aws-01",
        owner_host: "aws-01",
        local_host: "mac-mini",
        is_local: false,
        active_workers: [],
        hosts: hostOptions,
      },
    };

    // 1. Active worker disables the selector and explains that workers must finish first.
    mocks.getPlan.mockResolvedValueOnce(activeDetail);
    const activeRender = render(<PlanPage />);
    await waitFor(() =>
      expect(screen.getByTestId("plan-execution-host-select")).toBeInTheDocument(),
    );
    const lockedSelect = screen.getByTestId("plan-execution-host-select") as HTMLSelectElement;
    expect(lockedSelect.value).toBe("mac-mini");
    expect(lockedSelect).toBeDisabled();
    expect(screen.getByTestId("plan-execution-host-active-note")).toHaveTextContent(
      "Active worker (SHL-12) must finish before switching",
    );
    activeRender.unmount();

    // 2. When idle, switching to remote host posts updatePlanExecutionHost and persists across reload.
    mocks.getPlan.mockResolvedValue(idleLocalDetail);
    mocks.updatePlanExecutionHost.mockResolvedValueOnce({
      project_slug: "573761b6c268",
      owner_host: "aws-01",
      previous_owner: "mac-mini",
      workspace: "ws-remote",
      policy: idleRemoteDetail.project.policy!,
      execution_host: idleRemoteDetail.execution_host!,
    });

    const idleRender = render(<PlanPage />);
    await waitFor(() =>
      expect(screen.getByTestId("plan-execution-host-select")).not.toBeDisabled(),
    );
    const select = screen.getByTestId("plan-execution-host-select") as HTMLSelectElement;
    expect(select.value).toBe("mac-mini");
    expect(screen.queryByTestId("plan-execution-host-active-note")).toBeNull();

    mocks.getPlan.mockResolvedValueOnce(idleRemoteDetail);
    fireEvent.change(select, { target: { value: "aws-01" } });
    await waitFor(() => {
      expect(mocks.updatePlanExecutionHost).toHaveBeenCalledWith("573761b6c268", {
        host: "aws-01",
      });
      expect(select.value).toBe("aws-01");
    });

    // Map drawer shows owner_host under Policy (Live).
    fireEvent.click(screen.getByRole("button", { name: /Map/i }));
    expect(screen.getByTestId("plan-map-drawer")).toHaveTextContent("owner_host: aws-01");

    // 3. Failure (unavailable/unprepared destination) reverts selection and shows clear alert.
    mocks.updatePlanExecutionHost.mockRejectedValueOnce(
      new Error('destination host "mac-mini" is not prepared: no running workspace'),
    );
    mocks.getPlan.mockResolvedValueOnce(idleRemoteDetail);
    fireEvent.change(select, { target: { value: "mac-mini" } });
    await waitFor(() =>
      expect(screen.getByTestId("plan-execution-host-error")).toHaveTextContent(
        'destination host "mac-mini" is not prepared: no running workspace',
      ),
    );
    expect(select.value).toBe("aws-01");
    idleRender.unmount();

    // 4. Reload (fresh mount) keeps aws-01 selected and renders on mobile too.
    mocks.getPlan.mockResolvedValue(idleRemoteDetail);
    mocks.isMobile = true;
    render(<PlanPage />);
    await waitFor(() =>
      expect(screen.getByTestId("mobile-plan-execution-host-select")).toBeInTheDocument(),
    );
    expect((screen.getByTestId("mobile-plan-execution-host-select") as HTMLSelectElement).value).toBe(
      "aws-01",
    );
  });
});
