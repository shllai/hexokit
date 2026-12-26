import { controlClass } from "@/components/control";
import { usePlanQueue, type PlanQueueState } from "@/contexts/plan-context";

export type PlanPillForm = "full" | "label" | "glyph";

type Pill = { count: string; tone: string; name: string; hint: string };

/** An unknown count is neutral: green would claim nothing is waiting. */
function describePill(plan: PlanQueueState): Pill | null {
  if (!plan.row) {
    if (!plan.detail) return null;
    const count = plan.detail.clear_queue.length;
    return {
      count: String(count),
      tone: count > 0 ? "border-signal-yellow text-signal-yellow" : "border-accent-green text-accent-green",
      name: `Plan · Needs You (${count})`,
      hint: plan.detail.project.name || "Plan",
    };
  }
  const known = plan.unknownReason === null ? plan.row.counts?.needs_you : undefined;
  if (known === undefined) {
    const reason = plan.unknownReason ?? "The plan could not be read";
    return {
      count: "?",
      tone: "border-border text-text-secondary",
      name: `Plan · Needs You (unknown): ${reason}`,
      hint: reason,
    };
  }
  return {
    count: String(known),
    tone: known > 0 ? "border-signal-yellow text-signal-yellow" : "border-accent-green text-accent-green",
    name: `Plan · Needs You (${known})`,
    hint: plan.row.name ?? "Plan",
  };
}

const LABELS: Record<PlanPillForm, (count: string) => string> = {
  full: (count) => `Plan · Needs You (${count})`,
  label: (count) => `Needs You (${count})`,
  glyph: (count) => `◆${count}`,
};

/** The top bar's way into the Clear Queue. `probe` is the bar's inert
 *  measurement copy. */
export function PlanPill({ form = "full", probe = false }: { form?: PlanPillForm; probe?: boolean }) {
  const plan = usePlanQueue();
  const pill = plan && describePill(plan);
  if (!pill) return null;
  return (
    <button
      type="button"
      data-testid={probe ? undefined : "plan-pill"}
      aria-label={pill.name}
      title={pill.hint}
      onClick={() => plan.openQueue()}
      className={`${controlClass({ variant: "icon", box: "height", glint: false })} flex shrink-0 items-center whitespace-nowrap rounded border px-2 text-xs ${pill.tone}`}
    >
      {LABELS[form](pill.count)}
    </button>
  );
}

export function PlanMenuRow() {
  const plan = usePlanQueue();
  const pill = plan && describePill(plan);
  if (!pill) return null;
  return (
    <button
      type="button"
      role="menuitem"
      tabIndex={-1}
      title={pill.hint}
      onClick={() => plan.openQueue()}
      className={controlClass({ variant: "menu-row" })}
    >
      <span className="flex-1">{LABELS.full(pill.count)}</span>
    </button>
  );
}
