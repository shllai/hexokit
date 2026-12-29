import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { PlanRow } from "@/api/client";
import type { ReconciledHost, ReconciledHostWorkspace } from "@/types/grid";
import { PlanQueueContext, type PlanQueueState } from "@/contexts/plan-context";
import { type GridWorkspaceContextValue } from "@/contexts/grid-workspace-context";
import { NewSheetProvider, useNewSheet } from "@/contexts/new-sheet-context";
import { StandaloneSessionContextProvider } from "@/contexts/session-context";
import { ToastProvider } from "@/components/toast";
import { EMPTY_SWEEP } from "@/components/plan-clear-queue/sweep";
import { COARSE_POINTER_QUERY } from "@/hooks/use-coarse-pointer";
import { stubMatchMedia } from "@/test-utils/match-media";
import { FLYOUT_OPEN_DELAY_MS, resetFlyoutWarmState } from "./row-flyout-card";
import { PlansSection } from "./plans-section";

stubMatchMedia();

const mockBindPlan = vi.fn();
const mockFetchGridHost = vi.fn();
const mockGridContext = vi.hoisted(() => ({ current: null as GridWorkspaceContextValue | null }));

vi.mock("@/api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/client")>();
  return {
    ...actual,
    bindPlan: (...args: unknown[]) => mockBindPlan(...args),
  };
});

vi.mock("@/api/grid-client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/grid-client")>();
  return {
    ...actual,
    fetchGridHost: (...args: unknown[]) => mockFetchGridHost(...args),
  };
});

vi.mock("@/contexts/grid-workspace-context", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/contexts/grid-workspace-context")>();
  return {
    ...actual,
    useOptionalGridWorkspace: () => mockGridContext.current,
  };
});

function makeGridWorkspace(slug: string, protectedWs = false): ReconciledHostWorkspace {
  return {
    id: `ws-${slug}`,
    slug,
    name: slug,
    mux_id: slug,
    protected: protectedWs,
    store_state: "ok",
    tab_count: 1,
    mux_running: true,
  };
}

function makeGridHost(workspaces: ReconciledHostWorkspace[]): ReconciledHost {
  return {
    store_state: "ok",
    host: { schema_version: 1, rev: 1, updated_at: "", workspace_order: [], workspaces: {} },
    workspaces,
  };
}

function makePlanQueue(plans: PlanRow[], configured = true): PlanQueueState {
  return {
    row: null,
    unknownReason: null,
    detail: null,
    detailError: null,
    server: null,
    planId: null,
    plans,
    boundPlans: plans.filter((p) => p.workspaces.length > 0),
    plansConfigured: configured,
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

let capturedNewSheetReq: unknown = null;

function NewSheetObserver() {
  const { newSheetRequest } = useNewSheet();
  capturedNewSheetReq = newSheetRequest;
  return null;
}

function renderPlansSection({
  plans,
  configured = true,
  activePlanId = null,
  servers = [],
  gridHostData = makeGridHost([
    makeGridWorkspace("rk-daemon", true),
    makeGridWorkspace("_operator", true),
    makeGridWorkspace("hexokit", false),
    makeGridWorkspace("sandbox", false),
  ]),
}: {
  plans: PlanRow[];
  configured?: boolean;
  activePlanId?: string | null;
  servers?: { name: string; sessionCount: number }[];
  gridHostData?: ReconciledHost | null;
}) {
  const onOpenPlan = vi.fn();
  const onOpenPlanQueue = vi.fn();
  const onOpenWorkspace = vi.fn();
  mockGridContext.current = gridHostData
    ? ({ hostData: gridHostData } as unknown as GridWorkspaceContextValue)
    : null;
  const result = render(
    <ToastProvider>
      <NewSheetProvider>
        <NewSheetObserver />
        <StandaloneSessionContextProvider value={{ servers }}>
          <PlanQueueContext.Provider value={makePlanQueue(plans, configured)}>
            <div>
              <PlansSection
                activePlanId={activePlanId}
                onOpenPlan={onOpenPlan}
                onOpenPlanQueue={onOpenPlanQueue}
                onOpenWorkspace={onOpenWorkspace}
              />
              <button type="button" data-testid="outside-target">
                outside
              </button>
            </div>
          </PlanQueueContext.Provider>
        </StandaloneSessionContextProvider>
      </NewSheetProvider>
    </ToastProvider>,
  );
  return { ...result, onOpenPlan, onOpenPlanQueue, onOpenWorkspace };
}

function hoverPlanRow(slug: string) {
  const row = screen.getByTestId(`sidebar-plan-item-${slug}`);
  act(() => {
    fireEvent.pointerEnter(row, { pointerType: "mouse" });
    fireEvent.mouseEnter(row);
    vi.advanceTimersByTime(FLYOUT_OPEN_DELAY_MS + 50);
  });
  return row;
}

beforeEach(() => {
  localStorage.clear();
  mockBindPlan.mockReset();
  mockFetchGridHost.mockReset().mockResolvedValue(
    makeGridHost([
      makeGridWorkspace("rk-daemon", true),
      makeGridWorkspace("alpha-grid", false),
    ]),
  );
  capturedNewSheetReq = null;
  resetFlyoutWarmState();
  stubMatchMedia();
});

afterEach(() => {
  vi.useRealTimers();
  resetFlyoutWarmState();
  cleanup();
  localStorage.clear();
});

describe("PlansSection", () => {
  it("renders flush single-row plans with priority-ordered trailing indicators and zero (0) pills", () => {
    const { container, onOpenPlan, onOpenPlanQueue } = renderPlansSection({
      activePlanId: "plan-bound-needs",
      plans: [
        {
          slug_id: "plan-bound-needs",
          name: "Host-Level Unified Operator",
          workspaces: ["hexokit"],
          counts: {
            needs_you: 2,
            ai_ready: 1,
            running: 2,
            in_review: 1,
            waiting_capacity: 0,
            blocked: 1,
            backlog: 0,
            done: 3,
          },
          hitl_quiescent: false,
          plan_complete: false,
        },
        {
          slug_id: "plan-bound-progress",
          name: "In Flight Plan",
          workspaces: ["hexokit"],
          counts: {
            needs_you: 0,
            ai_ready: 1,
            running: 0,
            in_review: 0,
            waiting_capacity: 0,
            blocked: 0,
            backlog: 0,
            done: 11,
          },
          hitl_quiescent: true,
          plan_complete: false,
        },
        {
          slug_id: "plan-bound-complete",
          name: "Completed Plan",
          workspaces: ["sandbox"],
          counts: {
            needs_you: 0,
            ai_ready: 0,
            running: 0,
            in_review: 0,
            waiting_capacity: 0,
            blocked: 0,
            backlog: 0,
            done: 5,
          },
          hitl_quiescent: true,
          plan_complete: true,
        },
        {
          slug_id: "plan-bound-error",
          name: "Broken Plan",
          workspaces: ["sandbox"],
          error: "Linear API rate limited",
          counts: {
            needs_you: 0,
            ai_ready: 0,
            running: 0,
            in_review: 0,
            waiting_capacity: 0,
            blocked: 0,
            backlog: 0,
            done: 1,
          },
        },
        {
          slug_id: "plan-unbound",
          name: "Multi-Host Sync",
          workspaces: [],
          counts: {
            needs_you: 1,
            ai_ready: 0,
            running: 0,
            in_review: 0,
            waiting_capacity: 0,
            blocked: 2,
            backlog: 1,
            done: 0,
          },
          hitl_quiescent: true,
          plan_complete: false,
        },
      ],
    });

    // No divide-y hairlines and no Row 2 sub-rows or sidebar-plan-unbound badges.
    const list = container.querySelector("ul");
    expect(list).not.toBeNull();
    expect(list?.className).not.toContain("divide-y");
    expect(screen.queryByText(/→ hexokit/)).toBeNull();
    expect(screen.queryByTestId("sidebar-plan-unbound-plan-unbound")).toBeNull();

    // Header shows aggregate Needs You (2 + 1 = 3) and total count (5).
    expect(screen.getByTestId("sidebar-plans-total-needs")).toHaveTextContent("3");
    expect(screen.getByText("5", { selector: "span.text-xs" })).toBeInTheDocument();

    // Active bound row with needsYou > 0: compact yellow pill wins over done/total.
    const activeRow = screen.getByTestId("sidebar-plan-item-plan-bound-needs");
    expect(activeRow.className).toContain("bg-bg-chrome-raised");
    const activeLink = within(activeRow).getByRole("link", { name: /Host-Level Unified Operator/ });
    expect(activeLink).toHaveAttribute("aria-current", "page");
    expect(within(activeRow).getByText("◈")).toBeInTheDocument();
    expect(screen.queryByTestId("sidebar-plan-progress-plan-bound-needs")).toBeNull();

    fireEvent.click(activeLink);
    expect(onOpenPlan).toHaveBeenCalledWith("plan-bound-needs");

    const boundNeedsPill = screen.getByTestId("sidebar-plan-needs-plan-bound-needs");
    expect(boundNeedsPill).toHaveTextContent("2");
    expect(boundNeedsPill).toHaveAttribute("aria-label", "Plan Needs You (2)");
    fireEvent.click(boundNeedsPill);
    expect(onOpenPlanQueue).toHaveBeenCalledWith("plan-bound-needs");
    expect(onOpenPlan).toHaveBeenCalledTimes(1);

    // Bound in-flight row: quiet muted tabular done/total (no "done" suffix).
    const progressEl = screen.getByTestId("sidebar-plan-progress-plan-bound-progress");
    expect(progressEl).toHaveTextContent("11/12");
    expect(screen.queryByTestId("sidebar-plan-needs-plan-bound-progress")).toBeNull();

    // Completed bound row: compact green ✓ wins over done/total.
    const completeEl = screen.getByTestId("sidebar-plan-complete-plan-bound-complete");
    expect(completeEl).toHaveTextContent("✓");
    expect(completeEl).toHaveAttribute("aria-label", "Plan Complete");
    expect(screen.queryByTestId("sidebar-plan-progress-plan-bound-complete")).toBeNull();
    expect(screen.queryByTestId("sidebar-plan-needs-plan-bound-complete")).toBeNull();

    // Errored bound row: compact red ! wins over progress.
    const errorEl = screen.getByTestId("sidebar-plan-error-plan-bound-error");
    expect(errorEl).toHaveTextContent("!");
    expect(errorEl).toHaveAttribute("aria-label", "Linear API rate limited");
    expect(screen.queryByTestId("sidebar-plan-progress-plan-bound-error")).toBeNull();

    // Unbound row with needsYou > 0: hollow diamond, compact yellow pill, and hover-reveal Bind ▾.
    const unboundRow = screen.getByTestId("sidebar-plan-item-plan-unbound");
    expect(within(unboundRow).getByText("◇")).toBeInTheDocument();
    const unboundNeedsPill = screen.getByTestId("sidebar-plan-needs-plan-unbound");
    expect(unboundNeedsPill).toHaveTextContent("1");
    expect(unboundNeedsPill).toHaveAttribute("aria-label", "Plan Needs You (1)");

    const bindTrigger = screen.getByTestId("sidebar-plan-bind-plan-unbound");
    expect(bindTrigger).toHaveTextContent("Bind");
    expect(bindTrigger.className).toContain("opacity-0");
    expect(bindTrigger.className).toContain("pointer-events-none");
    expect(bindTrigger.className).toContain("group-hover/plan:opacity-100");
    expect(bindTrigger.className).toContain("group-hover/plan:pointer-events-auto");
    expect(bindTrigger.className).toContain("focus-visible:opacity-100");
    expect(bindTrigger.className).toContain("focus-visible:pointer-events-auto");
    expect(bindTrigger.className).toContain("coarse:opacity-100");
    expect(bindTrigger.className).toContain("coarse:pointer-events-auto");
    expect(bindTrigger.className).toContain("coarse:static");
  });

  it("omits header aggregate Needs You pill when total needs_you is 0", () => {
    renderPlansSection({
      plans: [
        {
          slug_id: "plan-zero",
          name: "Quiet Plan",
          workspaces: [],
          counts: {
            needs_you: 0,
            ai_ready: 1,
            running: 0,
            in_review: 0,
            waiting_capacity: 0,
            blocked: 0,
            backlog: 0,
            done: 0,
          },
        },
      ],
    });
    expect(screen.queryByTestId("sidebar-plans-total-needs")).toBeNull();
    expect(screen.queryByTestId("sidebar-plan-needs-plan-zero")).toBeNull();
  });

  it("portalled Bind popover renders in document.body, stays visible while open, excludes rk-daemon, binds existing workspace, and opens NewSheet", async () => {
    let resolveBind: (val: unknown) => void = () => {};
    mockBindPlan.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveBind = resolve;
        }),
    );

    const { container } = renderPlansSection({
      plans: [{ slug_id: "9a4f12e01234", name: "Multi-Host Sync", workspaces: [] }],
    });

    const trigger = screen.getByTestId("sidebar-plan-bind-9a4f12e01234");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    expect(trigger.className).toContain("opacity-100");
    expect(trigger.className).toContain("pointer-events-auto");

    const popover = screen.getByTestId("sidebar-plan-bind-popover-9a4f12e01234");
    // Portalled to document.body outside the list container so CollapsiblePanel never clips it.
    expect(container.querySelector("ul")?.contains(popover)).toBe(false);
    expect(document.body.contains(popover)).toBe(true);

    expect(within(popover).queryByText(/rk-daemon/)).toBeNull();
    const bindHexokit = within(popover).getByRole("button", { name: "Bind existing: hexokit" });
    expect(
      within(popover).getByRole("button", { name: "Bind existing: sandbox" }),
    ).toBeInTheDocument();

    // Pointerdown inside portalled popover must not dismiss it.
    fireEvent.pointerDown(bindHexokit);
    expect(screen.getByTestId("sidebar-plan-bind-popover-9a4f12e01234")).toBeInTheDocument();

    // Binding disables while in flight, then closes + toasts.
    fireEvent.click(bindHexokit);
    expect(mockBindPlan).toHaveBeenCalledWith("9a4f12e01234", "hexokit");
    expect(bindHexokit).toBeDisabled();

    resolveBind({
      workspace: "hexokit",
      slug_id: "9a4f12e01234",
      name: "Multi-Host Sync",
      previous: "",
    });
    await waitFor(() =>
      expect(screen.queryByTestId("sidebar-plan-bind-popover-9a4f12e01234")).toBeNull(),
    );
    expect(await screen.findByText("Bound Multi-Host Sync to hexokit")).toBeInTheDocument();

    // Re-open and click + Create workspace -> closes popover and opens NewSheet with bindPlanSlug.
    fireEvent.click(screen.getByTestId("sidebar-plan-bind-9a4f12e01234"));
    fireEvent.click(screen.getByTestId("sidebar-plan-create-ws-9a4f12e01234"));
    expect(screen.queryByTestId("sidebar-plan-bind-popover-9a4f12e01234")).toBeNull();
    expect(capturedNewSheetReq).toEqual({
      level: "workspace",
      bindPlanSlug: "9a4f12e01234",
    });
  });

  it("toasts error when bindPlan rejects and dismisses portalled popover on Escape and outside pointerdown", async () => {
    mockBindPlan.mockRejectedValueOnce(new Error("Workspace unreachable"));

    renderPlansSection({
      plans: [{ slug_id: "9a4f12e01234", name: "Multi-Host Sync", workspaces: [] }],
    });

    fireEvent.click(screen.getByTestId("sidebar-plan-bind-9a4f12e01234"));
    fireEvent.click(screen.getByRole("button", { name: "Bind existing: hexokit" }));
    expect(await screen.findByText("Workspace unreachable")).toBeInTheDocument();
    expect(screen.getByTestId("sidebar-plan-bind-popover-9a4f12e01234")).toBeInTheDocument();

    // Escape dismisses
    fireEvent.keyDown(document, { key: "Escape" });
    expect(screen.queryByTestId("sidebar-plan-bind-popover-9a4f12e01234")).toBeNull();

    // Re-open and outside pointerdown dismisses
    fireEvent.click(screen.getByTestId("sidebar-plan-bind-9a4f12e01234"));
    expect(screen.getByTestId("sidebar-plan-bind-popover-9a4f12e01234")).toBeInTheDocument();
    fireEvent.pointerDown(screen.getByTestId("outside-target"));
    expect(screen.queryByTestId("sidebar-plan-bind-popover-9a4f12e01234")).toBeNull();
  });

  it("renders row-hover flyout card for bound plans with facts, error details, and actions", () => {
    vi.useFakeTimers();
    const { onOpenPlan, onOpenPlanQueue, onOpenWorkspace } = renderPlansSection({
      plans: [
        {
          slug_id: "plan-bound",
          name: "Host-Level Unified Operator Full Title",
          workspaces: ["hexokit"],
          counts: {
            needs_you: 2,
            ai_ready: 1,
            running: 1,
            in_review: 0,
            waiting_capacity: 0,
            blocked: 0,
            backlog: 0,
            done: 6,
          },
          plan_complete: false,
        },
        {
          slug_id: "plan-err",
          name: "Errored Plan",
          workspaces: ["sandbox"],
          error: "Linear 503 upstream",
        },
      ],
    });

    expect(screen.queryByTestId("row-flyout-card")).toBeNull();
    hoverPlanRow("plan-bound");

    const card = screen.getByTestId("row-flyout-card");
    expect(within(card).getByTestId("popup-title-bar")).toHaveTextContent(
      "Plan · Host-Level Unified Operator Full Title",
    );
    expect(within(card).getByTestId("plan-flyout-facts")).toHaveTextContent(
      "workspace: hexokit · 6/10 done · 2 needs you",
    );

    fireEvent.click(within(card).getByTestId("plan-flyout-open-dag"));
    expect(onOpenPlan).toHaveBeenCalledWith("plan-bound");
    expect(screen.queryByTestId("row-flyout-card")).toBeNull();

    hoverPlanRow("plan-bound");
    fireEvent.click(screen.getByTestId("plan-flyout-clear-queue"));
    expect(onOpenPlanQueue).toHaveBeenCalledWith("plan-bound");

    hoverPlanRow("plan-bound");
    fireEvent.click(screen.getByTestId("plan-flyout-open-ws-hexokit"));
    expect(onOpenWorkspace).toHaveBeenCalledWith("hexokit");

    // Hover errored plan -> full error surfaces in flyout card facts line.
    hoverPlanRow("plan-err");
    expect(screen.getByTestId("plan-flyout-facts")).toHaveTextContent(
      "workspace: sandbox · Linear 503 upstream",
    );
  });

  it("renders unbound flyout card with Bind workspace… close-then-open handoff and + Create workspace, and suppresses flyout on coarse pointers", () => {
    vi.useFakeTimers();
    renderPlansSection({
      plans: [
        {
          slug_id: "9a4f12e01234",
          name: "Multi-Host Sync",
          workspaces: [],
          counts: {
            needs_you: 1,
            ai_ready: 0,
            running: 0,
            in_review: 0,
            waiting_capacity: 0,
            blocked: 2,
            backlog: 0,
            done: 0,
          },
        },
      ],
    });

    hoverPlanRow("9a4f12e01234");
    const card = screen.getByTestId("row-flyout-card");
    expect(within(card).getByTestId("popup-title-bar")).toHaveTextContent(
      "Plan · Multi-Host Sync",
    );
    expect(within(card).getByTestId("plan-flyout-facts")).toHaveTextContent(
      "Unbound · Linear project · 0/3 done · 1 needs you",
    );

    // Close-then-open: clicking Bind workspace… closes flyout card and opens portalled bind popover.
    fireEvent.click(within(card).getByTestId("plan-flyout-bind-action"));
    expect(screen.queryByTestId("row-flyout-card")).toBeNull();
    expect(screen.getByTestId("sidebar-plan-bind-popover-9a4f12e01234")).toBeInTheDocument();

    // While bind popover is open, hovering the row keeps flyout card suppressed.
    hoverPlanRow("9a4f12e01234");
    expect(screen.queryByTestId("row-flyout-card")).toBeNull();

    // Close bind popover, hover again, and click + Create workspace.
    fireEvent.keyDown(document, { key: "Escape" });
    hoverPlanRow("9a4f12e01234");
    fireEvent.click(screen.getByTestId("plan-flyout-create-ws"));
    expect(capturedNewSheetReq).toEqual({
      level: "workspace",
      bindPlanSlug: "9a4f12e01234",
    });

    // Coarse pointer suppresses hover flyout card completely.
    cleanup();
    stubMatchMedia((q) => q === COARSE_POINTER_QUERY);
    renderPlansSection({
      plans: [{ slug_id: "9a4f12e01234", name: "Multi-Host Sync", workspaces: [] }],
    });
    hoverPlanRow("9a4f12e01234");
    expect(screen.queryByTestId("row-flyout-card")).toBeNull();
  });

  it("renders unconfigured and empty hints", () => {
    renderPlansSection({ plans: [], configured: false });
    expect(screen.getByTestId("sidebar-plans-unconfigured")).toHaveTextContent(
      "Configure Linear API key to view plans",
    );

    cleanup();
    renderPlansSection({ plans: [], configured: true });
    expect(screen.getByTestId("sidebar-plans-empty")).toHaveTextContent("No active plans");
  });

  it("falls back to fetchGridHost when GridWorkspaceContext hostData is absent and ignores tmux SessionContext.servers", async () => {
    mockBindPlan.mockResolvedValueOnce({
      workspace: "alpha-grid",
      slug_id: "9a4f12e01234",
      name: "Fallback Plan",
      previous: "",
    });
    renderPlansSection({
      plans: [{ slug_id: "9a4f12e01234", name: "Fallback Plan", workspaces: [] }],
      servers: [{ name: "legacy-tmux-only", sessionCount: 1 }],
      gridHostData: null,
    });

    await waitFor(() => expect(mockFetchGridHost).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByTestId("sidebar-plan-bind-9a4f12e01234"));
    const popover = screen.getByTestId("sidebar-plan-bind-popover-9a4f12e01234");
    expect(within(popover).queryByText(/legacy-tmux-only/)).toBeNull();
    expect(within(popover).queryByText(/rk-daemon/)).toBeNull();

    const bindAlpha = within(popover).getByRole("button", { name: "Bind existing: alpha-grid" });
    fireEvent.click(bindAlpha);
    expect(mockBindPlan).toHaveBeenCalledWith("9a4f12e01234", "alpha-grid");
  });

  it("renders non-fatal stale rate-limited indicator while keeping plan name, counts, and Needs You pill intact", () => {
    vi.useFakeTimers();
    try {
      renderPlansSection({
        plans: [
          {
            slug_id: "plan-stale",
            name: "Rationed Plan",
            workspaces: ["work"],
            counts: {
              needs_you: 2,
              ai_ready: 1,
              running: 0,
              in_review: 0,
              waiting_capacity: 0,
              blocked: 0,
              backlog: 0,
              done: 3,
            },
            hitl_quiescent: false,
            plan_complete: false,
            stale: true,
            stale_reason: "Linear API rate-limited until 2026-12-29T12:05:00Z; showing cached data",
          },
        ],
      });

      expect(screen.getByTestId("sidebar-plan-item-plan-stale")).toHaveTextContent("Rationed Plan");
      expect(screen.getByTestId("sidebar-plan-needs-plan-stale")).toHaveTextContent("2");
      expect(screen.getByTestId("sidebar-plan-stale-plan-stale")).toBeInTheDocument();
      expect(screen.queryByTestId("sidebar-plan-error-plan-stale")).toBeNull();

      hoverPlanRow("plan-stale");
      expect(screen.getByTestId("plan-flyout-stale")).toHaveTextContent("rate-limited");
    } finally {
      vi.useRealTimers();
    }
  });
});
