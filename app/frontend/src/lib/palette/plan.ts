/**
 * Command-palette entries for Plan Machine: global `Plan: Open <name>`
 * navigation, workspace Clear Queue sweep verbs, and `/plan/$id` DAG/policy
 * actions (Constitution V parity).
 */

import type { BlockerAction, PlanMergeMode, PlanRow } from "@/api/client";

export type PlanPaletteAction = {
  id: string;
  label: string;
  onSelect: () => void;
};

export type PlanPaletteOptions = {
  /** What the card on screen allows. */
  actions: BlockerAction[];
  bound: boolean;
  isOpen: boolean;
  openQueue: () => void;
  save: () => void;
  skip: () => void;
  chart: () => void;
  retry: () => void;
  reject?: () => void;
  /** Asks for the drawer's confirmation; it cancels nothing by itself. */
  cancel: () => void;
  /** Optional refresh handler when a plan is active. */
  onRefresh?: () => void;
  /** Optional Discuss with Operator handler when Clear Queue is open. */
  onDiscuss?: () => void;
  /** Optional Preview artifact handler when the active card has an artifact. */
  onPreviewArtifact?: () => void;
};

export function buildPlanActions(opts: PlanPaletteOptions): PlanPaletteAction[] {
  if (!opts.bound) return [];
  const base: PlanPaletteAction[] = [
    { id: "plan-clear-queue", label: "Plan: Clear queue", onSelect: opts.openQueue },
    ...(opts.onRefresh
      ? [{ id: "plan-refresh", label: "Plan: Refresh from Linear", onSelect: opts.onRefresh }]
      : []),
  ];
  if (!opts.isOpen) return base;
  return [
    ...base,
    { id: "plan-save-next", label: "Plan: Save and next", onSelect: opts.save },
    { id: "plan-skip-blocker", label: "Plan: Skip blocker", onSelect: opts.skip },
    { id: "plan-chart-tab", label: "Plan: Chart in tab", onSelect: opts.chart },
    ...(opts.onDiscuss
      ? [{ id: "plan-discuss-operator", label: "Plan: Discuss with Operator", onSelect: opts.onDiscuss }]
      : []),
    ...(opts.onPreviewArtifact
      ? [{ id: "plan-preview-artifact", label: "Plan: Preview artifact", onSelect: opts.onPreviewArtifact }]
      : []),
    ...(opts.actions.includes("reject") && opts.reject
      ? [{ id: "plan-reject-gate", label: "Plan: Reject gate", onSelect: opts.reject }]
      : []),
    ...(opts.actions.includes("retry")
      ? [{ id: "plan-retry-agent", label: "Plan: Retry agent", onSelect: opts.retry }]
      : []),
    ...(opts.actions.includes("cancel")
      ? [{ id: "plan-cancel-issue", label: "Plan: Cancel issue", onSelect: opts.cancel }]
      : []),
  ];
}

export function buildPlanGlobalActions(
  plans: readonly PlanRow[],
  onOpenPlan: (slug: string) => void,
  opts?: {
    onLinkPlan?: () => void;
    onFilterPlans?: () => void;
    onFilterMine?: () => void;
    onFilterSelfHost?: () => void;
    onClearPlanFilters?: () => void;
  },
): PlanPaletteAction[] {
  const nav = plans.map((plan) => ({
    id: `plan-open-${plan.slug_id}`,
    label: `Plan: Open ${plan.name ?? plan.slug_id}`,
    onSelect: () => onOpenPlan(plan.slug_id),
  }));
  if (opts?.onLinkPlan) {
    nav.push({
      id: "plan-link-project",
      label: "Plan: Link Linear project…",
      onSelect: opts.onLinkPlan,
    });
  }
  if (opts?.onFilterPlans) {
    nav.push({
      id: "plan-filter-open",
      label: "Plan: Filter plans…",
      onSelect: opts.onFilterPlans,
    });
  }
  if (opts?.onFilterMine) {
    nav.push({
      id: "plan-filter-mine",
      label: "Plan: Filter to my plans",
      onSelect: opts.onFilterMine,
    });
  }
  if (opts?.onFilterSelfHost) {
    nav.push({
      id: "plan-filter-self-host",
      label: "Plan: Filter to this host",
      onSelect: opts.onFilterSelfHost,
    });
  }
  if (opts?.onClearPlanFilters) {
    nav.push({
      id: "plan-filter-clear",
      label: "Plan: Clear plan filters",
      onSelect: opts.onClearPlanFilters,
    });
  }
  return nav;
}

export function buildPlanPageActions(opts: {
  onToggleMap: () => void;
  onFitDag: () => void;
  onToggleCanceled?: () => void;
  onSetMergeMode: (mode: PlanMergeMode) => void;
  onDiscuss?: () => void;
  onPreviewArtifact?: () => void;
  onSwitchToDag?: () => void;
  onSwitchToOperator?: () => void;
  onResetInspectorWidth?: () => void;
}): PlanPaletteAction[] {
  return [
    ...(opts.onSwitchToDag
      ? [
          {
            id: "plan-tab-dag",
            label: "Plan: Switch to DAG view",
            onSelect: opts.onSwitchToDag,
          },
        ]
      : []),
    ...(opts.onSwitchToOperator
      ? [
          {
            id: "plan-tab-operator",
            label: "Plan: Switch to Operator tab",
            onSelect: opts.onSwitchToOperator,
          },
        ]
      : []),
    {
      id: "plan-toggle-map",
      label: "Plan: Toggle project map",
      onSelect: opts.onToggleMap,
    },
    {
      id: "plan-fit-dag",
      label: "Plan: Fit DAG",
      onSelect: opts.onFitDag,
    },
    ...(opts.onResetInspectorWidth
      ? [
          {
            id: "plan-reset-inspector-width",
            label: "Plan: Reset inspector width",
            onSelect: opts.onResetInspectorWidth,
          },
        ]
      : []),
    ...(opts.onToggleCanceled
      ? [
          {
            id: "plan-toggle-canceled",
            label: "Plan: Toggle canceled issues",
            onSelect: opts.onToggleCanceled,
          },
        ]
      : []),
    ...(opts.onDiscuss
      ? [
          {
            id: "plan-discuss-operator",
            label: "Plan: Discuss with Operator",
            onSelect: opts.onDiscuss,
          },
        ]
      : []),
    ...(opts.onPreviewArtifact
      ? [
          {
            id: "plan-preview-artifact",
            label: "Plan: Preview artifact",
            onSelect: opts.onPreviewArtifact,
          },
        ]
      : []),
    {
      id: "plan-merge-mode-merge-auto",
      label: "Plan: Set merge mode → merge-auto",
      onSelect: () => opts.onSetMergeMode("merge-auto"),
    },
    {
      id: "plan-merge-mode-stacked-prs",
      label: "Plan: Set merge mode → stacked-prs",
      onSelect: () => opts.onSetMergeMode("stacked-prs"),
    },
    {
      id: "plan-merge-mode-cherry-pick-ladder",
      label: "Plan: Set merge mode → cherry-pick-ladder",
      onSelect: () => opts.onSetMergeMode("cherry-pick-ladder"),
    },
  ];
}
