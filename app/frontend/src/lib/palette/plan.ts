/**
 * Command-palette entries for the Clear Queue: the way in while the workspace
 * has a plan, and the drawer's verbs while it is open.
 */

import type { BlockerAction } from "@/api/client";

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
};

export function buildPlanActions(opts: PlanPaletteOptions): PlanPaletteAction[] {
  if (!opts.bound) return [];
  const open = { id: "plan-clear-queue", label: "Plan: Clear queue", onSelect: opts.openQueue };
  if (!opts.isOpen) return [open];
  return [
    open,
    { id: "plan-save-next", label: "Plan: Save and next", onSelect: opts.save },
    { id: "plan-skip-blocker", label: "Plan: Skip blocker", onSelect: opts.skip },
    { id: "plan-chart-tab", label: "Plan: Chart in tab", onSelect: opts.chart },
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
