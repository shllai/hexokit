import { describe, expect, it, vi } from "vitest";
import type { BlockerAction } from "@/api/client";
import { buildPlanActions, buildPlanGlobalActions, buildPlanPageActions } from "./plan";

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

  it("offers retry, reject, discuss, preview, and cancel only when applicable", () => {
    expect(labels(true, true, ["retry", "cancel"]).slice(-2)).toEqual(["Plan: Retry agent", "Plan: Cancel issue"]);
    expect(labels(true, true, ["answer", "reject", "chart"]).slice(-1)).toEqual(["Plan: Reject gate"]);
    expect(labels(true, false, ["retry", "cancel"])).toEqual(["Plan: Clear queue"]);

    const onDiscuss = vi.fn();
    const onPreviewArtifact = vi.fn();
    const verbs = {
      openQueue: vi.fn(),
      save: vi.fn(),
      skip: vi.fn(),
      chart: vi.fn(),
      retry: vi.fn(),
      cancel: vi.fn(),
      onDiscuss,
      onPreviewArtifact,
    };
    const openEntries = buildPlanActions({ bound: true, isOpen: true, actions: ["answer"], ...verbs });
    expect(openEntries.map((e) => e.label)).toContain("Plan: Discuss with Operator");
    expect(openEntries.map((e) => e.label)).toContain("Plan: Preview artifact");
    openEntries.find((e) => e.label === "Plan: Discuss with Operator")?.onSelect();
    openEntries.find((e) => e.label === "Plan: Preview artifact")?.onSelect();
    expect(onDiscuss).toHaveBeenCalledTimes(1);
    expect(onPreviewArtifact).toHaveBeenCalledTimes(1);

    const closedEntries = buildPlanActions({ bound: true, isOpen: false, actions: ["answer"], ...verbs });
    expect(closedEntries.map((e) => e.label)).not.toContain("Plan: Discuss with Operator");
    expect(closedEntries.map((e) => e.label)).not.toContain("Plan: Preview artifact");
  });

  it("includes Refresh from Linear when onRefresh is supplied", () => {
    const onRefresh = vi.fn();
    const verbs = { openQueue: vi.fn(), save: vi.fn(), skip: vi.fn(), chart: vi.fn(), retry: vi.fn(), cancel: vi.fn(), onRefresh };
    const entries = buildPlanActions({ bound: true, isOpen: false, actions: [], ...verbs });
    expect(entries.map((e) => e.label)).toEqual(["Plan: Clear queue", "Plan: Refresh from Linear"]);
    entries[1].onSelect();
    expect(onRefresh).toHaveBeenCalledTimes(1);
  });
});

describe("buildPlanGlobalActions", () => {
  it("registers global Plan: Open <name> entries, Link Linear project…, and filter actions", () => {
    const onOpen = vi.fn();
    const onLinkPlan = vi.fn();
    const onFilterPlans = vi.fn();
    const onFilterMine = vi.fn();
    const onFilterSelfHost = vi.fn();
    const onClearPlanFilters = vi.fn();
    const actions = buildPlanGlobalActions(
      [{ slug_id: "573761b6c268", name: "Plan to Plan", workspaces: ["p2p"] }],
      onOpen,
      { onLinkPlan, onFilterPlans, onFilterMine, onFilterSelfHost, onClearPlanFilters },
    );
    expect(actions).toHaveLength(6);
    expect(actions[0].label).toBe("Plan: Open Plan to Plan");
    actions[0].onSelect();
    expect(onOpen).toHaveBeenCalledWith("573761b6c268");

    expect(actions[1]).toMatchObject({
      id: "plan-link-project",
      label: "Plan: Link Linear project…",
    });
    actions[1].onSelect();
    expect(onLinkPlan).toHaveBeenCalledTimes(1);

    expect(actions.slice(2).map((a) => [a.id, a.label])).toEqual([
      ["plan-filter-open", "Plan: Filter plans…"],
      ["plan-filter-mine", "Plan: Filter to my plans"],
      ["plan-filter-self-host", "Plan: Filter to this host"],
      ["plan-filter-clear", "Plan: Clear plan filters"],
    ]);
    actions[2].onSelect();
    actions[3].onSelect();
    actions[4].onSelect();
    actions[5].onSelect();
    expect(onFilterPlans).toHaveBeenCalledTimes(1);
    expect(onFilterMine).toHaveBeenCalledTimes(1);
    expect(onFilterSelfHost).toHaveBeenCalledTimes(1);
    expect(onClearPlanFilters).toHaveBeenCalledTimes(1);
  });
});

describe("buildPlanPageActions", () => {
  it("registers /plan/$id map, fit, toggle-canceled, merge-mode, discuss, and preview actions", () => {
    const onToggleMap = vi.fn();
    const onFitDag = vi.fn();
    const onToggleCanceled = vi.fn();
    const onSetMergeMode = vi.fn();
    const onDiscuss = vi.fn();
    const onPreviewArtifact = vi.fn();
    const actions = buildPlanPageActions({
      onToggleMap,
      onFitDag,
      onToggleCanceled,
      onSetMergeMode,
      onDiscuss,
      onPreviewArtifact,
    });
    expect(actions.map((a) => a.label)).toEqual([
      "Plan: Toggle project map",
      "Plan: Fit DAG",
      "Plan: Toggle canceled issues",
      "Plan: Discuss with Operator",
      "Plan: Preview artifact",
      "Plan: Set merge mode → merge-auto",
      "Plan: Set merge mode → stacked-prs",
      "Plan: Set merge mode → cherry-pick-ladder",
    ]);
    actions[0].onSelect();
    actions[1].onSelect();
    actions[2].onSelect();
    actions[3].onSelect();
    actions[4].onSelect();
    actions[6].onSelect();
    expect(onToggleMap).toHaveBeenCalledTimes(1);
    expect(onFitDag).toHaveBeenCalledTimes(1);
    expect(onToggleCanceled).toHaveBeenCalledTimes(1);
    expect(onDiscuss).toHaveBeenCalledTimes(1);
    expect(onPreviewArtifact).toHaveBeenCalledTimes(1);
    expect(onSetMergeMode).toHaveBeenCalledWith("stacked-prs");

    // Omitting onToggleCanceled omits Plan: Toggle canceled issues cleanly.
    const withoutCanceled = buildPlanPageActions({
      onToggleMap,
      onFitDag,
      onSetMergeMode,
    });
    expect(withoutCanceled.map((a) => a.id)).not.toContain("plan-toggle-canceled");
    expect(withoutCanceled.map((a) => a.id)).not.toContain("plan-reset-inspector-width");

    const onResetInspectorWidth = vi.fn();
    const withReset = buildPlanPageActions({
      onToggleMap,
      onFitDag,
      onSetMergeMode,
      onResetInspectorWidth,
    });
    expect(withReset.map((a) => a.label)).toContain("Plan: Reset inspector width");
    withReset.find((a) => a.id === "plan-reset-inspector-width")?.onSelect();
    expect(onResetInspectorWidth).toHaveBeenCalledTimes(1);
  });
});
