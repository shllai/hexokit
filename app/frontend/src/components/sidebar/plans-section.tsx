import { useEffect, useRef, useState } from "react";
import { bindPlan, DAEMON_SERVER, type PlanCounts, type PlanRow } from "@/api/client";
import { useOptionalNewSheet } from "@/contexts/new-sheet-context";
import { usePlanQueue } from "@/contexts/plan-context";
import { useSessionContext } from "@/contexts/session-context";
import { useOptionalToast } from "@/components/toast";
import { CollapsiblePanel } from "./collapsible-panel";

function totalIssues(counts: PlanCounts): number {
  return (
    counts.needs_you +
    counts.ai_ready +
    counts.running +
    counts.in_review +
    counts.waiting_capacity +
    counts.blocked +
    counts.backlog +
    counts.done
  );
}

function planRowClass(active: boolean): string {
  return `w-full flex items-center justify-between gap-1.5 pl-4 pr-2 py-0.5 transition-colors ${
    active
      ? "bg-bg-chrome-raised text-text-primary"
      : "text-text-secondary hover:text-text-primary hover:bg-bg-chrome-raised"
  }`;
}

export type PlansSectionProps = {
  activePlanId: string | null;
  onOpenPlan: (slug: string) => void;
  onOpenPlanQueue: (slug: string) => void;
  onSidebarResizeStart?: (e: React.PointerEvent<HTMLDivElement>) => void;
};

export function PlansSection({
  activePlanId,
  onOpenPlan,
  onOpenPlanQueue,
  onSidebarResizeStart,
}: PlansSectionProps) {
  const planQueue = usePlanQueue();
  const { servers } = useSessionContext();
  const newSheet = useOptionalNewSheet();
  const toast = useOptionalToast();

  const plans: PlanRow[] = planQueue?.plans ?? planQueue?.boundPlans ?? [];
  const plansConfigured = planQueue?.plansConfigured ?? true;

  const [bindPopoverSlug, setBindPopoverSlug] = useState<string | null>(null);
  const [bindingSlug, setBindingSlug] = useState<string | null>(null);
  const activeItemRef = useRef<HTMLLIElement | null>(null);

  useEffect(() => {
    if (bindPopoverSlug === null) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.stopPropagation();
        setBindPopoverSlug(null);
      }
    };
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target;
      if (target instanceof Node && activeItemRef.current?.contains(target)) {
        return;
      }
      setBindPopoverSlug(null);
    };
    document.addEventListener("keydown", onKeyDown);
    document.addEventListener("pointerdown", onPointerDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener("pointerdown", onPointerDown);
    };
  }, [bindPopoverSlug]);

  const totalNeedsYou = plansConfigured
    ? plans.reduce((sum, p) => sum + (!p.error && p.counts ? p.counts.needs_you : 0), 0)
    : 0;

  const liveWorkspaces = servers.filter((s) => s.name !== DAEMON_SERVER);

  async function handleBindExisting(plan: PlanRow, workspace: string) {
    if (bindingSlug !== null) return;
    setBindingSlug(plan.slug_id);
    try {
      const res = await bindPlan(plan.slug_id, workspace);
      toast?.addToast(`Bound ${res.name || plan.name || plan.slug_id} to ${workspace}`, "info");
      setBindPopoverSlug(null);
    } catch (err: unknown) {
      toast?.addToast(
        err instanceof Error && err.message ? err.message : "Failed to bind plan",
        "error",
      );
    } finally {
      setBindingSlug(null);
    }
  }

  function handleCreateWorkspace(slug: string) {
    setBindPopoverSlug(null);
    newSheet?.openNewSheet({ level: "workspace", bindPlanSlug: slug });
  }

  return (
    <CollapsiblePanel
      title="Plans"
      storageKey="hexokit-panel-plans"
      defaultOpen
      resizable
      defaultHeight={280}
      minHeight={48}
      autoHeightWhenUnset
      onCornerPointerDown={onSidebarResizeStart}
      contentClassName=""
      headerRight={
        <span className="flex items-center gap-1.5 text-text-secondary">
          {totalNeedsYou > 0 && (
            <span
              data-testid="sidebar-plans-total-needs"
              className="rounded-full border border-signal-yellow/60 bg-signal-yellow/10 px-1.5 py-0.5 text-[9.5px] font-semibold leading-none text-signal-yellow tabular-nums"
            >
              {totalNeedsYou}
            </span>
          )}
          {plans.length > 0 ? <span className="text-xs tabular-nums">{plans.length}</span> : null}
        </span>
      }
    >
      {!plansConfigured && (
        <div
          data-testid="sidebar-plans-unconfigured"
          className="pl-5 pr-2 py-2 text-xs text-text-secondary"
        >
          Configure Linear API key to view plans
        </div>
      )}
      {plansConfigured && plans.length === 0 && (
        <div
          data-testid="sidebar-plans-empty"
          className="pl-5 pr-2 py-2 text-xs text-text-secondary"
        >
          No active plans
        </div>
      )}
      {plans.length > 0 && (
        <ul className="flex flex-col divide-y divide-border/40">
          {plans.map((plan) => {
            const isBound = plan.workspaces.length > 0;
            const isActive = plan.slug_id === activePlanId;
            const needsYou =
              plansConfigured && !plan.error && plan.counts ? plan.counts.needs_you : 0;
            const bindOpen = bindPopoverSlug === plan.slug_id;
            const isBindingThis = bindingSlug === plan.slug_id;
            const title = plan.name || plan.slug_id;

            return (
              <li
                key={plan.slug_id}
                ref={bindOpen ? activeItemRef : undefined}
                className="flex flex-col"
              >
                <div
                  data-testid={`sidebar-plan-item-${plan.slug_id}`}
                  className={planRowClass(isActive)}
                >
                  <a
                    href={`/plan/${encodeURIComponent(plan.slug_id)}`}
                    aria-current={isActive ? "page" : undefined}
                    onClick={(e) => {
                      e.preventDefault();
                      onOpenPlan(plan.slug_id);
                    }}
                    className="flex-1 min-w-0 flex items-center gap-1.5 text-left text-xs min-h-[24px] coarse:min-h-[36px]"
                  >
                    <span
                      aria-hidden="true"
                      className={`shrink-0 ${isBound ? "text-accent-green" : "text-text-secondary"}`}
                    >
                      {isBound ? "◈" : "◇"}
                    </span>
                    <span className={`truncate ${isActive ? "font-semibold" : "font-medium"}`}>
                      {title}
                    </span>
                  </a>
                  {needsYou > 0 && (
                    <button
                      type="button"
                      data-testid={`sidebar-plan-needs-${plan.slug_id}`}
                      aria-label={`Plan Needs You (${needsYou})`}
                      title="Open Clear Queue"
                      onClick={(e) => {
                        e.stopPropagation();
                        onOpenPlanQueue(plan.slug_id);
                      }}
                      className="shrink-0 rounded-full border border-signal-yellow/60 bg-signal-yellow/10 px-1.5 py-0.5 text-[9.5px] font-semibold leading-none text-signal-yellow hover:bg-signal-yellow/20 transition-colors cursor-pointer tabular-nums"
                    >
                      Needs You ({needsYou})
                    </button>
                  )}
                </div>

                {isBound ? (
                  <div className="flex items-center justify-between gap-2 pl-8 pr-2 pb-1 text-[10px] font-mono text-text-secondary">
                    <span className="truncate">→ {plan.workspaces.join(", ")}</span>
                    {plan.error ? (
                      <span className="shrink-0 truncate max-w-[120px] text-signal-red">
                        {plan.error}
                      </span>
                    ) : plan.plan_complete ? (
                      <span className="shrink-0 text-accent-green">Plan Complete</span>
                    ) : plan.counts ? (
                      <span className="shrink-0 tabular-nums">
                        {plan.counts.done}/{totalIssues(plan.counts)} done
                      </span>
                    ) : null}
                  </div>
                ) : (
                  <div className="flex items-center justify-between gap-1.5 pl-8 pr-2 pb-1 text-[10px] font-mono">
                    <span
                      data-testid={`sidebar-plan-unbound-${plan.slug_id}`}
                      className="rounded border border-dashed border-border px-1 py-px leading-tight text-text-secondary"
                    >
                      Unbound
                    </span>
                    <button
                      type="button"
                      data-testid={`sidebar-plan-bind-${plan.slug_id}`}
                      aria-expanded={bindOpen}
                      onClick={() =>
                        setBindPopoverSlug((prev) =>
                          prev === plan.slug_id ? null : plan.slug_id,
                        )
                      }
                      className="shrink-0 inline-flex items-center gap-0.5 rounded border border-border bg-bg-inset px-1.5 py-0.5 text-[10px] font-mono text-text-secondary hover:text-text-primary hover:border-accent-green/60 transition-colors cursor-pointer min-h-[20px] coarse:min-h-[36px]"
                    >
                      <span>Bind / Create</span>
                      <span aria-hidden="true">▾</span>
                    </button>
                  </div>
                )}

                {!isBound && bindOpen && (
                  <div
                    data-testid={`sidebar-plan-bind-popover-${plan.slug_id}`}
                    className="mx-2 mb-1.5 flex flex-col gap-1 rounded border border-border bg-bg-inset p-1.5 font-mono text-[11px]"
                  >
                    <div className="truncate text-[10px] text-text-secondary">
                      Bind &ldquo;{title}&rdquo;
                    </div>
                    {liveWorkspaces.length === 0 ? (
                      <div className="text-[10px] text-text-secondary">No live workspaces</div>
                    ) : (
                      liveWorkspaces.map((ws) => (
                        <button
                          key={ws.name}
                          type="button"
                          disabled={isBindingThis}
                          onClick={() => void handleBindExisting(plan, ws.name)}
                          className="w-full rounded border border-border bg-bg-card px-2 py-1 text-left text-[11px] text-text-primary hover:border-accent-green/60 hover:text-accent-green disabled:opacity-50 transition-colors cursor-pointer min-h-[24px] coarse:min-h-[36px] truncate"
                        >
                          Bind existing: {ws.name}
                        </button>
                      ))
                    )}
                    <button
                      type="button"
                      data-testid={`sidebar-plan-create-ws-${plan.slug_id}`}
                      disabled={isBindingThis}
                      onClick={() => handleCreateWorkspace(plan.slug_id)}
                      className="w-full rounded border border-dashed border-accent-green/60 bg-accent-green/10 px-2 py-1 text-left text-[11px] text-accent-green hover:bg-accent-green/20 disabled:opacity-50 transition-colors cursor-pointer min-h-[24px] coarse:min-h-[36px]"
                    >
                      + Create workspace
                    </button>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </CollapsiblePanel>
  );
}
