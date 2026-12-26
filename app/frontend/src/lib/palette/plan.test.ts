import { describe, expect, it, vi } from "vitest";
import type { BlockerAction } from "@/api/client";
import { buildPlanActions } from "./plan";

function labels(bound: boolean, isOpen: boolean, actions: BlockerAction[] = ["answer", "chart"]) {
  const verbs = { openQueue: vi.fn(), save: vi.fn(), skip: vi.fn(), chart: vi.fn(), retry: vi.fn(), reject: vi.fn(), cancel: vi.fn() };
  return buildPlanActions({ bound, isOpen, actions, ...verbs }).map((a) => a.label);
}

describe("buildPlanActions", () => {
  it("offers nothing without a plan", () => {
    expect(labels(false, false)).toEqual([]);
  });

  it("offers the queue for a bound workspace and the verbs while it is open", () => {
    expect(labels(true, false)).toEqual(["Plan: Clear queue"]);
    expect(labels(true, true)).toEqual([
      "Plan: Clear queue",
      "Plan: Save and next",
      "Plan: Skip blocker",
      "Plan: Chart in tab",
    ]);
  });

  it("offers retry, reject, and cancel only for a card that allows them", () => {
    expect(labels(true, true, ["retry", "cancel"]).slice(-2)).toEqual(["Plan: Retry agent", "Plan: Cancel issue"]);
    expect(labels(true, true, ["answer", "reject", "chart"]).slice(-1)).toEqual(["Plan: Reject gate"]);
    expect(labels(true, false, ["retry", "cancel"])).toEqual(["Plan: Clear queue"]);
  });
});
