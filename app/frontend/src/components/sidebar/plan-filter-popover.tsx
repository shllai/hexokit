import {
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from "react";
import { createPortal } from "react-dom";
import { useOptionalShellHosts } from "@/components/desktop-shell/shell-hosts-context";
import {
  hasActivePlanFilters,
  resolveShellHostSwatch,
  toggleFilterToken,
  type PlanFilterFacets,
  type PlanFilterState,
} from "@/lib/plan-filters";
import { useAnchoredPopoverPos } from "./anchored-popover";

const FILTER_POPOVER_WIDTH = 252;
const FILTER_POPOVER_APPROX_HEIGHT = 280;

export interface PlanFilterPopoverProps {
  open: boolean;
  anchorRef: RefObject<HTMLElement | null>;
  filter: PlanFilterState;
  facets: PlanFilterFacets;
  onChange: (next: PlanFilterState) => void;
  onClear: () => void;
  onClose: () => void;
}

function FilterFacetCheckboxRow({
  checked,
  label,
  sublabel,
  count,
  leading,
  testId,
  onToggle,
}: {
  checked: boolean;
  label: string;
  sublabel?: string;
  count: number;
  leading?: ReactNode;
  testId: string;
  onToggle: () => void;
}) {
  return (
    <button
      type="button"
      role="checkbox"
      aria-checked={checked}
      data-testid={testId}
      onClick={onToggle}
      className={`flex w-full items-center justify-between gap-2 rounded px-1.5 py-1 text-left text-[11px] font-mono transition-colors cursor-pointer min-h-[26px] coarse:min-h-[36px] ${
        checked
          ? "bg-accent-green/10 text-text-primary"
          : "text-text-secondary hover:bg-bg-chrome-raised hover:text-text-primary"
      }`}
    >
      <span className="min-w-0 flex items-center gap-1.5">
        <span
          aria-hidden="true"
          className={`inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-[3px] border text-[9px] leading-none ${
            checked
              ? "border-accent-green bg-accent-green text-bg-primary font-bold"
              : "border-border bg-bg-inset text-transparent"
          }`}
        >
          ✓
        </span>
        {leading}
        <span className="truncate">{label}</span>
        {sublabel && (
          <span className="truncate text-[10px] text-text-secondary/80">{sublabel}</span>
        )}
      </span>
      <span className="shrink-0 text-[10px] text-text-secondary tabular-nums">{count}</span>
    </button>
  );
}

function HostSwatch({ color, unassigned }: { color: string | null; unassigned?: boolean }) {
  if (unassigned) {
    return (
      <span
        aria-hidden="true"
        className="h-2.5 w-2.5 shrink-0 rounded-[2px] border border-dashed border-text-secondary/60"
      />
    );
  }
  return (
    <span
      aria-hidden="true"
      className={`h-2.5 w-2.5 shrink-0 rounded-[2px] border border-border/80 ${color ? "" : "bg-text-secondary/40"}`}
      style={color ? { backgroundColor: color } : undefined}
    />
  );
}

function FilterSectionHeading({ children }: { children: string }) {
  return (
    <div className="px-1.5 pt-1.5 pb-0.5 text-[9.5px] font-mono uppercase tracking-wider text-text-secondary">
      {children}
    </div>
  );
}

export function PlanFilterPopover({
  open,
  anchorRef,
  filter,
  facets,
  onChange,
  onClear,
  onClose,
}: PlanFilterPopoverProps) {
  const shellHosts = useOptionalShellHosts();
  const [measuredHeight, setMeasuredHeight] = useState<number>();
  const pos = useAnchoredPopoverPos(
    open,
    anchorRef,
    { width: FILTER_POPOVER_WIDTH, height: measuredHeight ?? FILTER_POPOVER_APPROX_HEIGHT },
    "end",
  );
  const wrapperRef = useRef<HTMLDivElement | null>(null);

  useLayoutEffect(() => {
    if (!open) return;
    const height = wrapperRef.current?.offsetHeight;
    if (height) setMeasuredHeight(height);
  }, [open, pos != null, facets.leads.length, facets.hosts.length, facets.orgs.length]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target;
      if (
        target instanceof Node &&
        (anchorRef.current?.contains(target) || wrapperRef.current?.contains(target))
      ) {
        return;
      }
      onClose();
    };
    document.addEventListener("keydown", onKeyDown, true);
    document.addEventListener("pointerdown", onPointerDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown, true);
      document.removeEventListener("pointerdown", onPointerDown);
    };
  }, [open, anchorRef, onClose]);

  if (!open || !pos) return null;

  const isFiltered = hasActivePlanFilters(filter);
  const showOrgs = facets.orgs.length > 1 || filter.orgs.length > 0;

  return createPortal(
    <div
      ref={wrapperRef}
      role="dialog"
      aria-label="Filter plans"
      data-testid="plan-filter-popover"
      style={{
        position: "fixed",
        top: pos.top,
        left: pos.left,
        width: FILTER_POPOVER_WIDTH,
        maxHeight: "calc(100vh - 16px)",
        zIndex: 100,
      }}
      className="flex flex-col overflow-y-auto rounded-md border border-border bg-bg-card p-1.5 shadow-lg font-mono text-[11px]"
    >
      <div className="flex items-center justify-between gap-2 border-b border-border/70 px-1.5 pb-1.5">
        <span className="text-[11px] font-semibold text-text-primary">Filter plans</span>
        <button
          type="button"
          data-testid="plan-filter-show-all"
          disabled={!isFiltered}
          onClick={() => {
            onClear();
            onClose();
          }}
          className="rounded px-1.5 py-0.5 text-[10px] text-accent-green hover:bg-accent-green/10 disabled:opacity-40 disabled:pointer-events-none transition-colors cursor-pointer min-h-[22px] coarse:min-h-[32px]"
        >
          Show all
        </button>
      </div>

      <FilterSectionHeading>Lead (Developer)</FilterSectionHeading>
      <div className="flex flex-col gap-0.5">
        {facets.leads.map((opt) => (
          <FilterFacetCheckboxRow
            key={opt.token}
            testId={`plan-filter-lead-${opt.token}`}
            checked={filter.leads.includes(opt.token)}
            label={opt.label}
            sublabel={opt.sublabel}
            count={opt.count}
            onToggle={() =>
              onChange({ ...filter, leads: toggleFilterToken(filter.leads, opt.token) })
            }
          />
        ))}
      </div>

      <FilterSectionHeading>Host (owner_host)</FilterSectionHeading>
      <div className="flex flex-col gap-0.5">
        {facets.hosts.map((opt) => {
          const swatchColor = opt.unassigned
            ? null
            : resolveShellHostSwatch(opt.label, shellHosts?.servers, opt.isSelf);
          return (
            <FilterFacetCheckboxRow
              key={opt.token}
              testId={`plan-filter-host-${opt.token}`}
              checked={filter.hosts.includes(opt.token)}
              label={opt.isSelf ? `${opt.label} (this host)` : opt.label}
              count={opt.count}
              leading={<HostSwatch color={swatchColor} unassigned={opt.unassigned} />}
              onToggle={() =>
                onChange({ ...filter, hosts: toggleFilterToken(filter.hosts, opt.token) })
              }
            />
          );
        })}
      </div>

      {showOrgs && (
        <>
          <FilterSectionHeading>Org</FilterSectionHeading>
          <div className="flex flex-col gap-0.5">
            {facets.orgs.map((opt) => (
              <FilterFacetCheckboxRow
                key={opt.slug}
                testId={`plan-filter-org-${opt.slug}`}
                checked={filter.orgs.includes(opt.slug)}
                label={opt.slug}
                sublabel={opt.label !== opt.slug ? opt.label : undefined}
                count={opt.count}
                onToggle={() =>
                  onChange({ ...filter, orgs: toggleFilterToken(filter.orgs, opt.slug) })
                }
              />
            ))}
          </div>
        </>
      )}

      <div className="mt-1 border-t border-border/70 pt-1">
        <FilterFacetCheckboxRow
          testId="plan-filter-needs-you"
          checked={filter.needsYouOnly}
          label="Needs You only"
          count={facets.needsYouCount}
          onToggle={() => onChange({ ...filter, needsYouOnly: !filter.needsYouOnly })}
        />
      </div>
    </div>,
    document.body,
  );
}
