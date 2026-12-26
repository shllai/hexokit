import { describe, expect, it, vi } from "vitest";
import { buildPlanActions } from "./plan";

function labels(bound: boolean, isOpen: boolean) {
  const verbs = { openQueue: vi.fn(), save: vi.fn(), skip: vi.fn(), chart: vi.fn() };
  return buildPlanActions({ bound, isOpen, ...verbs }).map((a) => a.label);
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
});
