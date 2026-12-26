import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { PlanQueueContext, type PlanQueueState } from "@/contexts/plan-context";
import { PlanMenuRow, PlanPill } from "./plan-pill";
import { EMPTY_SWEEP } from "./sweep";

const counts = {
  needs_you: 3,
  ai_ready: 0,
  running: 0,
  in_review: 0,
  waiting_capacity: 0,
  blocked: 0,
  backlog: 0,
  done: 0,
};

function state(over: Partial<PlanQueueState> = {}): PlanQueueState {
  return {
    server: "p2p",
    isOpen: false,
    openQueue: vi.fn(),
    closeQueue: vi.fn(),
    row: { slug_id: "abc", workspaces: ["p2p"], name: "Plan Machine", counts },
    unknownReason: null,
    detail: null,
    detailError: null,
    sweep: {
      state: EMPTY_SWEEP,
      current: null,
      armed: false,
      confirming: false,
      rejecting: false,
      rejectReason: "",
      setRejectReason: vi.fn(),
      askReject: vi.fn(),
      cancelReject: vi.fn(),
      confirmReject: vi.fn(),
      askCancel: vi.fn(),
      keep: vi.fn(),
      chartError: null,
      choose: vi.fn(),
      setText: vi.fn(),
      save: vi.fn(),
      retry: vi.fn(),
      cancel: vi.fn(),
      skip: vi.fn(),
      chart: vi.fn(),
    },
    ...over,
  };
}

function mount(value: PlanQueueState | null) {
  return render(
    <PlanQueueContext.Provider value={value}>
      <PlanPill />
    </PlanQueueContext.Provider>,
  );
}

afterEach(cleanup);

describe("PlanPill", () => {
  it("is amber with blockers and opens the queue", () => {
    const value = state();
    mount(value);
    const pill = screen.getByRole("button", { name: "Plan · Needs You (3)" });
    expect(pill.className).toContain("text-signal-yellow");
    fireEvent.click(pill);
    expect(value.openQueue).toHaveBeenCalled();
  });

  it("is green at zero", () => {
    mount(state({ row: { slug_id: "abc", workspaces: ["p2p"], counts: { ...counts, needs_you: 0 } } }));
    expect(screen.getByTestId("plan-pill").className).toContain("text-accent-green");
  });

  it("is neutral and says why when the count is unknown, never green", () => {
    mount(state({ unknownReason: "Linear is down" }));
    const pill = screen.getByTestId("plan-pill");
    expect(pill.textContent).toBe("Plan · Needs You (?)");
    expect(pill.title).toBe("Linear is down");
    expect(pill.className).not.toContain("green");
    expect(pill.className).not.toContain("yellow");
  });

  it("renders nothing for an unbound workspace or without a provider, but falls back to detail on unbound /plan/$id", () => {
    expect(mount(state({ row: null, detail: null })).container.innerHTML).toBe("");
    cleanup();
    mount(
      state({
        row: null,
        detail: {
          project: { slug_id: "abc", name: "Unbound Plan", url: "" },
          workspaces: [],
          issues: [],
          clear_queue: [
            {
              key: "X-1",
              title: "Gate",
              url: "",
              kind: "gate",
              type: "gate",
              unlock_count: 1,
              reason: "",
              question: "Approve?",
              options: [],
              upstream: [],
              actions: ["answer"],
            },
          ],
          hitl_quiescent: false,
          plan_complete: false,
        },
      }),
    );
    const pill = screen.getByTestId("plan-pill");
    expect(pill).toHaveAccessibleName("Plan · Needs You (1)");
    expect(pill.className).toContain("text-signal-yellow");
    cleanup();
    expect(mount(null).container.innerHTML).toBe("");
  });

  it("has a labelled menu row for when the bar overflows", () => {
    render(
      <PlanQueueContext.Provider value={state()}>
        <PlanMenuRow />
      </PlanQueueContext.Provider>,
    );
    expect(screen.getByRole("menuitem", { name: "Plan · Needs You (3)" })).toBeTruthy();
  });
});
