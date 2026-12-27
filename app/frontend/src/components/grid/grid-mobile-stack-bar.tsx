import { Control } from "@/components/control";
import { surfaceKindMeta } from "@/lib/grid-layout";
import type { LayoutStackNode, Surface } from "@/types/grid";

export interface GridMobileStackBarProps {
  stacks: LayoutStackNode[];
  focusedStackId: string | null;
  surfaces: Record<string, Surface>;
  onSelectStack: (stackId: string) => void;
  onAddSurface: () => void;
  onCloseActiveSurface: () => void;
}

export function GridMobileStackBar({
  stacks,
  focusedStackId,
  surfaces,
  onSelectStack,
  onAddSurface,
  onCloseActiveSurface,
}: GridMobileStackBarProps) {
  if (stacks.length === 0) return null;

  return (
    <div
      data-testid="grid-mobile-stack-bar"
      className="shrink-0 w-full max-w-full border-t border-border bg-bg-chrome px-2 py-1 flex items-center gap-1.5 overflow-x-auto no-scrollbar font-mono text-xs"
    >
      <div className="flex items-center gap-1 min-w-0 flex-1 overflow-x-auto no-scrollbar">
        {stacks.map((stk, idx) => {
          const activeSfc = surfaces[stk.active_surface_id] ?? surfaces[stk.surface_ids[0]];
          const meta = activeSfc ? surfaceKindMeta(activeSfc.kind) : null;
          const title = activeSfc?.title || meta?.label || "Stack";
          const isSelected = stk.id === focusedStackId;

          return (
            <Control
              key={stk.id}
              variant="toggle"
              type="button"
              pressed={isSelected}
              base="px-2.5 py-1 rounded border text-[11px] font-mono shrink-0 min-h-[36px] coarse:min-h-[36px] flex items-center gap-1.5 whitespace-nowrap"
              data-testid={`grid-mobile-stack-pill-${idx}`}
              onClick={() => onSelectStack(stk.id)}
            >
              <span className="text-[10px] text-text-muted">{idx + 1}:</span>
              <span className="truncate max-w-[120px]">{title}</span>
              {stk.surface_ids.length > 1 && (
                <span className="text-[10px] text-text-muted">({stk.surface_ids.length})</span>
              )}
            </Control>
          );
        })}
      </div>

      <div className="flex items-center gap-1 shrink-0">
        <Control
          variant="icon"
          type="button"
          title="Add surface to focused stack"
          aria-label="Add surface"
          data-testid="grid-mobile-add-surface"
          onClick={onAddSurface}
          className="h-[36px] w-[36px] coarse:h-[36px] coarse:w-[36px] text-sm"
        >
          +
        </Control>
        <Control
          variant="icon"
          type="button"
          title="Close active surface"
          aria-label="Close active surface"
          data-testid="grid-mobile-close-surface"
          onClick={onCloseActiveSurface}
          className="h-[36px] w-[36px] coarse:h-[36px] coarse:w-[36px] text-sm"
        >
          ×
        </Control>
      </div>
    </div>
  );
}
