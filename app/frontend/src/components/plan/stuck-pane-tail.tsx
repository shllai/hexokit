import { useState } from "react";
import type { PlanTab } from "@/api/client";
import { controlClass } from "@/components/control";
import { formatPlanTabLabel } from "@/lib/plan-address";

const BTN = `${controlClass({ variant: "wide" })} min-h-[28px] coarse:min-h-[36px] px-2 text-[10.5px]`;

export function StuckPaneTail({
  tab,
  onFocusTab,
}: {
  tab: PlanTab;
  onFocusTab: (tab: PlanTab) => void;
}) {
  const [expanded, setExpanded] = useState(true);

  if (!tab.pane_tail) return null;

  const workspace = tab.workspace ?? tab.server;
  const label = formatPlanTabLabel(tab);
  const target = `${workspace}/${label}`;
  const headerText = tab.idle_duration
    ? `LIVE PANE TAIL (${target} · idle ${tab.idle_duration})`
    : `LIVE PANE TAIL (${target})`;

  return (
    <div
      data-testid="stuck-pane-tail"
      className="flex min-w-0 flex-col gap-2 rounded-md border border-signal-red/55 bg-bg-inset p-2.5"
    >
      <div className="flex flex-wrap items-center justify-between gap-1.5">
        <span className="min-w-0 break-words font-mono text-[10px] font-bold uppercase tracking-wider text-signal-red">
          {headerText}
        </span>
        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          <button
            type="button"
            aria-expanded={expanded}
            onClick={() => setExpanded((v) => !v)}
            className={BTN}
          >
            {expanded ? "▾ Hide tail" : "▸ Show tail"}
          </button>
          <button
            type="button"
            onClick={() => onFocusTab(tab)}
            className={`${BTN} border-signal-blue/60 text-signal-blue`}
          >
            ↗ Focus {target}
          </button>
        </div>
      </div>
      {expanded && (
        <pre
          data-testid="stuck-pane-tail-pre"
          className="max-h-40 overflow-y-auto whitespace-pre-wrap break-words rounded border border-border bg-bg-primary p-2 font-mono text-[11px] leading-relaxed text-text-primary"
        >
          {tab.pane_tail}
        </pre>
      )}
    </div>
  );
}
