import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { PlanRow } from "@/api/client";
import { PlanQueueContext, type PlanQueueState } from "@/contexts/plan-context";
import { NewSheetProvider, useNewSheet } from "@/contexts/new-sheet-context";
import { StandaloneSessionContextProvider } from "@/contexts/session-context";
import { ToastProvider } from "@/components/toast";
import { EMPTY_SWEEP } from "@/components/plan-clear-queue/sweep";
import { stubMatchMedia } from "@/test-utils/match-media";
import { PlansSection } from "./plans-section";

stubMatchMedia();

const mockBindPlan = vi.fn();

vi.mock("@/api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/api/client")>();
  return {
    ...actual,
    bindPlan: (...args: unknown[]) => mockBindPlan(...args),
  };
});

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
  servers = [
    { name: "rk-daemon", sessionCount: 1 },
    { name: "hexokit", sessionCount: 2 },
    { name: "sandbox", sessionCount: 1 },
  ],
}: {
  plans: PlanRow[];
  configured?: boolean;
  activePlanId?: string | null;
  servers?: { name: string; sessionCount: number }[];
}) {
  const onOpenPlan = vi.fn();
  const onOpenPlanQueue = vi.fn();
  render(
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
  return { onOpenPlan, onOpenPlanQueue };
}

beforeEach(() => {
  localStorage.clear();
  mockBindPlan.mockReset();
  capturedNewSheetReq = null;
});

afterEach(() => {
  cleanup();
  localStorage.clear();
});

describe("PlansSection", () => {
  it("renders bound and unbound plans, strict Needs You > 0 pills, and zero (0) pills", () => {
    const { onOpenPlan, onOpenPlanQueue } = renderPlansSection({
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
          slug_id: "plan-bound-zero",
          name: "Zero Waiting Plan",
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

    // Header shows aggregate Needs You (2 + 1 = 3) and total count (3).
    expect(screen.getByTestId("sidebar-plans-total-needs")).toHaveTextContent("3");
    expect(screen.getByText("3", { selector: "span.text-xs" })).toBeInTheDocument();

    // Active bound row
    const activeRow = screen.getByTestId("sidebar-plan-item-plan-bound-needs");
    const activeLink = within(activeRow).getByRole("link", { name: /Host-Level Unified Operator/ });
    expect(activeLink).toHaveAttribute("aria-current", "page");
    expect(within(activeRow).getByText("◈")).toBeInTheDocument();
    expect(screen.getByText("→ hexokit")).toBeInTheDocument();
    expect(screen.getByText("3/10 done")).toBeInTheDocument();
    fireEvent.click(activeLink);
    expect(onOpenPlan).toHaveBeenCalledWith("plan-bound-needs");

    const boundNeedsPill = screen.getByTestId("sidebar-plan-needs-plan-bound-needs");
    expect(boundNeedsPill).toHaveTextContent("Needs You (2)");
    fireEvent.click(boundNeedsPill);
    expect(onOpenPlanQueue).toHaveBeenCalledWith("plan-bound-needs");

    // Zero-waiting bound plan: NO Needs You pill, shows Plan Complete.
    expect(screen.queryByTestId("sidebar-plan-needs-plan-bound-zero")).toBeNull();
    expect(screen.queryByText("Needs You (0)")).toBeNull();
    expect(screen.getByText("Plan Complete")).toBeInTheDocument();

    // Unbound row: hollow diamond, dashed Unbound badge, Bind / Create trigger, and Needs You (1).
    const unboundRow = screen.getByTestId("sidebar-plan-item-plan-unbound");
    expect(within(unboundRow).getByText("◇")).toBeInTheDocument();
    expect(screen.getByTestId("sidebar-plan-unbound-plan-unbound")).toHaveTextContent("Unbound");
    expect(screen.getByTestId("sidebar-plan-needs-plan-unbound")).toHaveTextContent("Needs You (1)");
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

  it("inline Bind / Create popover excludes rk-daemon, binds existing workspace, and opens NewSheet for + Create workspace", async () => {
    let resolveBind: (val: unknown) => void = () => {};
    mockBindPlan.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveBind = resolve;
        }),
    );

    renderPlansSection({
      plans: [{ slug_id: "9a4f12e01234", name: "Multi-Host Sync", workspaces: [] }],
    });

    const trigger = screen.getByTestId("sidebar-plan-bind-9a4f12e01234");
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute("aria-expanded", "true");

    const popover = screen.getByTestId("sidebar-plan-bind-popover-9a4f12e01234");
    expect(within(popover).queryByText(/rk-daemon/)).toBeNull();
    const bindHexokit = within(popover).getByRole("button", { name: "Bind existing: hexokit" });
    expect(within(popover).getByRole("button", { name: "Bind existing: sandbox" })).toBeInTheDocument();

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

  it("toasts error when bindPlan rejects and dismisses popover on Escape and outside pointerdown", async () => {
    mockBindPlan.mockRejectedValueOnce(new Error("Workspace unreachable"));

    renderPlansSection({
      plans: [{ slug_id: "9a4f12e01234", name: "Multi-Host Sync", workspaces: [] }],
    });

    fireEvent.click(screen.getByTestId("sidebar-plan-bind-9a4f12e01234"));
    fireEvent.click(screen.getByRole("button", { name: "Bind existing: hexokit" }));
    expect(await screen.findByText("Workspace unreachable")).toBeInTheDocument();
    // Popover remains open on error so user can retry or pick another option.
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

  it("renders unconfigured and empty hints", () => {
    renderPlansSection({ plans: [], configured: false });
    expect(screen.getByTestId("sidebar-plans-unconfigured")).toHaveTextContent(
      "Configure Linear API key to view plans",
    );

    cleanup();
    renderPlansSection({ plans: [], configured: true });
    expect(screen.getByTestId("sidebar-plans-empty")).toHaveTextContent("No active plans");
  });
});
