import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import type { PlanRow } from "@/api/client";
import { PlanQueueContext, type PlanQueueState } from "@/contexts/plan-context";
import { NewSheetProvider, useNewSheet } from "@/contexts/new-sheet-context";
import { StandaloneSessionContextProvider } from "@/contexts/session-context";
import { ToastProvider } from "@/components/toast";
import { EMPTY_SWEEP } from "@/components/plan-clear-queue/sweep";
import { COARSE_POINTER_QUERY } from "@/hooks/use-coarse-pointer";
import {
  DEFAULT_PLAN_FILTER,
  EMPTY_PLAN_FILTER,
  filterPlans,
  type PlanFilterState,
} from "@/lib/plan-filters";
import { stubMatchMedia } from "@/test-utils/match-media";
import { FLYOUT_OPEN_DELAY_MS, resetFlyoutWarmState } from "./row-flyout-card";
import { PlansSection } from "./plans-section";

stubMatchMedia();

const mockBindPlan = vi.fn();
const mockUnlinkPlan = vi.fn();

vi.mock("@/api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/client")>();
  return {
    ...actual,
    bindPlan: (...args: unknown[]) => mockBindPlan(...args),
    unlinkPlan: (...args: unknown[]) => mockUnlinkPlan(...args),
  };
});

function makePlanQueue(
  plans: PlanRow[],
  configured = true,
  multiOrg?: boolean,
  openLinkPlanDialog = vi.fn(),
): PlanQueueState {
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
    ...(multiOrg !== undefined ? { multiOrg } : {}),
    isOpen: false,
    openQueue: vi.fn(),
    closeQueue: vi.fn(),
    openLinkPlanDialog,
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
  multiOrg,
  activePlanId = null,
  servers = [
    { name: "rk-daemon", sessionCount: 1 },
    { name: "hexokit", sessionCount: 2 },
    { name: "sandbox", sessionCount: 1 },
  ],
}: {
  plans: PlanRow[];
  configured?: boolean;
  multiOrg?: boolean;
  activePlanId?: string | null;
  servers?: { name: string; sessionCount: number }[];
}) {
  const onOpenPlan = vi.fn();
  const onOpenPlanQueue = vi.fn();
  const onOpenWorkspace = vi.fn();
  const openLinkPlanDialog = vi.fn();
  const result = render(
    <ToastProvider>
      <NewSheetProvider>
        <NewSheetObserver />
        <StandaloneSessionContextProvider value={{ servers }}>
          <PlanQueueContext.Provider value={makePlanQueue(plans, configured, multiOrg, openLinkPlanDialog)}>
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
  return { ...result, onOpenPlan, onOpenPlanQueue, onOpenWorkspace, openLinkPlanDialog };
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
  mockUnlinkPlan.mockReset();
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

  it("renders unconfigured and empty hints with Link plan triggers", () => {
    renderPlansSection({ plans: [], configured: false });
    expect(screen.getByTestId("sidebar-plans-unconfigured")).toHaveTextContent(
      "Configure Linear API key to view plans",
    );
    expect(screen.queryByTestId("sidebar-plans-link-btn")).toBeNull();

    cleanup();
    const { openLinkPlanDialog } = renderPlansSection({ plans: [], configured: true });
    expect(screen.getByTestId("sidebar-plans-empty")).toHaveTextContent("No linked plans");

    fireEvent.click(screen.getByTestId("sidebar-plans-empty-link-btn"));
    expect(openLinkPlanDialog).toHaveBeenCalledTimes(1);

    // Header `+` button opens link dialog without collapsing the Plans panel.
    fireEvent.click(screen.getByTestId("sidebar-plans-link-btn"));
    expect(openLinkPlanDialog).toHaveBeenCalledTimes(2);
    expect(screen.getByTestId("sidebar-plans-empty")).toBeVisible();
  });

  it("exposes Unlink plan only on unbound flyout cards and calls unlinkPlan with toast", async () => {
    vi.useFakeTimers();
    mockUnlinkPlan.mockResolvedValue({
      slug_id: "9a4f12e01234",
      name: "Unbound Plan",
      org_slug: "acme",
      label: "plan",
      linked: false,
      changed: true,
    });
    renderPlansSection({
      plans: [
        { slug_id: "bound-1", name: "Bound Plan", workspaces: ["hexokit"] },
        { slug_id: "9a4f12e01234", name: "Unbound Plan", org_slug: "acme", workspaces: [] },
      ],
    });

    // Bound plan flyout has no Unlink plan action.
    hoverPlanRow("bound-1");
    expect(screen.queryByTestId("plan-flyout-unlink-action")).toBeNull();

    // Unbound plan flyout exposes Unlink plan, closes flyout, calls unlinkPlan, and toasts.
    hoverPlanRow("9a4f12e01234");
    const unlinkBtn = screen.getByTestId("plan-flyout-unlink-action");
    await act(async () => {
      fireEvent.click(unlinkBtn);
    });
    expect(mockUnlinkPlan).toHaveBeenCalledWith("9a4f12e01234", { account: "acme" });
    expect(screen.queryByTestId("row-flyout-card")).toBeNull();
    expect(screen.getByText("Unlinked Unbound Plan")).toBeInTheDocument();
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

  it("displays subtle org_slug pills on rows and flyouts only when >1 Linear account is connected", () => {
    vi.useFakeTimers();
    try {
      const multiPlans: PlanRow[] = [
        { slug_id: "plan-shll", org_slug: "shllai", org_name: "shll.ai", name: "HexoKit Cutover", workspaces: ["hexokit"] },
        { slug_id: "plan-acme", org_slug: "acme", org_name: "Acme Corp", name: "Acme Migration", workspaces: [] },
      ];

      // Multi-account connected -> pills visible on rows and flyout.
      renderPlansSection({ plans: multiPlans, multiOrg: true });
      expect(screen.getByTestId("sidebar-plan-org-plan-shll")).toHaveTextContent("shllai");
      expect(screen.getByTestId("sidebar-plan-org-plan-acme")).toHaveTextContent("acme");
      hoverPlanRow("plan-shll");
      expect(screen.getByTestId("plan-flyout-org-badge")).toHaveTextContent("shllai");

      // Single account connected -> no org pill clutter.
      cleanup();
      renderPlansSection({ plans: [multiPlans[0]], multiOrg: false });
      expect(screen.queryByTestId("sidebar-plan-org-plan-shll")).toBeNull();
      hoverPlanRow("plan-shll");
      expect(screen.queryByTestId("plan-flyout-org-badge")).toBeNull();
    } finally {
      vi.useRealTimers();
    }
  });

  it("renders A+C filter UI (preset bar, popover, extra chips, shown/total, filtered empty state, flyout lead/host)", () => {
    vi.useFakeTimers();
    try {
      const filterablePlans: PlanRow[] = [
        {
          slug_id: "p-me-aws1",
          name: "My AWS1 Plan",
          org_slug: "shllai",
          workspaces: ["hexokit"],
          owner_host: "aws-01",
          lead: { id: "u-me", name: "Sahil", display_name: "sahil", is_me: true },
          counts: { needs_you: 2, ai_ready: 1, running: 0, in_review: 0, waiting_capacity: 0, blocked: 0, backlog: 0, done: 1 },
        },
        {
          slug_id: "p-priya-bound",
          name: "Priya Bound Plan",
          org_slug: "shllai",
          workspaces: ["sandbox"],
          owner_host: "aws-02",
          lead: { id: "u-priya", name: "Priya", display_name: "priya", is_me: false },
          counts: { needs_you: 1, ai_ready: 0, running: 0, in_review: 0, waiting_capacity: 0, blocked: 0, backlog: 0, done: 0 },
        },
      ];

      function ControlledPlans({
        initialFilter = DEFAULT_PLAN_FILTER,
      }: {
        initialFilter?: PlanFilterState;
      }) {
        const [planFilter, setPlanFilter] = useState<PlanFilterState>(initialFilter);
        const [filterPopoverOpen, setFilterPopoverOpen] = useState(false);
        const localHost = "aws-01";
        const filteredPlans = filterPlans(filterablePlans, planFilter, localHost);
        const queue: PlanQueueState = {
          ...makePlanQueue(filterablePlans, true, false),
          localHost,
          knownHosts: ["aws-01", "aws-02"],
          planFilter,
          setPlanFilter: (next) =>
            setPlanFilter((prev) => (typeof next === "function" ? next(prev) : next)),
          clearPlanFilters: () => setPlanFilter(EMPTY_PLAN_FILTER),
          filteredPlans,
          filterPopoverOpen,
          setFilterPopoverOpen: (open) =>
            setFilterPopoverOpen((prev) => (typeof open === "function" ? open(prev) : open)),
        };
        return (
          <ToastProvider>
            <NewSheetProvider>
              <StandaloneSessionContextProvider value={{ servers: [{ name: "hexokit", sessionCount: 1 }] }}>
                <PlanQueueContext.Provider value={queue}>
                  <PlansSection
                    activePlanId={null}
                    onOpenPlan={vi.fn()}
                    onOpenPlanQueue={vi.fn()}
                  />
                </PlanQueueContext.Provider>
              </StandaloneSessionContextProvider>
            </NewSheetProvider>
          </ToastProvider>
        );
      }

      render(<ControlledPlans />);

      // Default Mine hides Priya's locally bound plan and shows 1/2 count + filtered Needs You total (2).
      expect(screen.getByTestId("sidebar-plans-count")).toHaveTextContent("1/2");
      expect(screen.getByTestId("sidebar-plans-total-needs")).toHaveTextContent("2");
      expect(screen.getByTestId("sidebar-plan-item-p-me-aws1")).toBeInTheDocument();
      expect(screen.queryByTestId("sidebar-plan-item-p-priya-bound")).toBeNull();
      expect(screen.getByTestId("sidebar-plans-preset-mine")).toHaveAttribute("aria-pressed", "true");
      expect(screen.getByTestId("sidebar-plans-preset-host")).toHaveTextContent("aws-01");
      expect(screen.queryByTestId("sidebar-plans-filter-dot")).toBeNull();
      expect(screen.queryByTestId("sidebar-plans-active-chips")).toBeNull();

      // Flyout facts include lead and host.
      hoverPlanRow("p-me-aws1");
      expect(screen.getByTestId("plan-flyout-facts")).toHaveTextContent("lead: Sahil");
      expect(screen.getByTestId("plan-flyout-facts")).toHaveTextContent("host: aws-01");

      // Opening Filter popover does NOT collapse the panel; checking Priya adds extra chip + dot + 2/2 count.
      fireEvent.click(screen.getByTestId("sidebar-plans-filter-btn"));
      expect(screen.getByTestId("plan-filter-popover")).toBeInTheDocument();
      expect(screen.getByTestId("sidebar-plans-preset-bar")).toBeVisible();

      fireEvent.click(screen.getByTestId("plan-filter-lead-u-priya"));
      expect(screen.getByTestId("sidebar-plans-count")).toHaveTextContent("2/2");
      expect(screen.getByTestId("sidebar-plans-filter-dot")).toBeInTheDocument();
      expect(screen.getByTestId("sidebar-plans-chip-lead:u-priya")).toHaveTextContent("Priya");
      expect(screen.getByTestId("sidebar-plan-item-p-priya-bound")).toBeInTheDocument();

      // Clicking chip × removes Priya; clicking aws-02 host filter triggers filtered empty state when combined with Mine.
      fireEvent.click(screen.getByLabelText("Remove filter Priya"));
      expect(screen.queryByTestId("sidebar-plans-active-chips")).toBeNull();
      expect(screen.getByTestId("sidebar-plans-count")).toHaveTextContent("1/2");

      fireEvent.click(screen.getByTestId("plan-filter-host-aws-02"));
      expect(screen.getByTestId("sidebar-plans-filtered-empty")).toHaveTextContent("2 hidden");

      // Clicking Show all resets to unfiltered 2 plans.
      fireEvent.click(screen.getByTestId("sidebar-plans-clear-filters"));
      expect(screen.getByTestId("sidebar-plans-count")).toHaveTextContent("2");
      expect(screen.getByTestId("sidebar-plans-preset-all")).toHaveAttribute("aria-pressed", "true");
    } finally {
      vi.useRealTimers();
    }
  });
});
