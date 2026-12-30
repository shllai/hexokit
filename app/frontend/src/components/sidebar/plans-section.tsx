import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from "react";
import { createPortal } from "react-dom";
import {
  bindPlan,
  DAEMON_SERVER,
  unlinkPlan,
  type PlanCounts,
  type PlanRow,
  type ServerInfo,
} from "@/api/client";
import { useOptionalNewSheet } from "@/contexts/new-sheet-context";
import { usePlanQueue } from "@/contexts/plan-context";
import { useSessionContext } from "@/contexts/session-context";
import { useOptionalShellHosts } from "@/components/desktop-shell/shell-hosts-context";
import { useOptionalToast } from "@/components/toast";
import { useCoarsePointer } from "@/hooks/use-coarse-pointer";
import {
  EMPTY_PLAN_FILTER,
  PLAN_FILTER_ME,
  PLAN_FILTER_SELF_HOST,
  deriveExtraFilterChips,
  derivePlanFilterFacets,
  filterPlans,
  hasActivePlanFilters,
  hasExtraPlanFilters,
  leadDisplayLabel,
  removeExtraFilterChip,
  resolveShellHostSwatch,
  toggleFilterToken,
  type PlanExtraFilterChip,
  type PlanFilterState,
} from "@/lib/plan-filters";
import { useAnchoredPopoverPos } from "./anchored-popover";
import { CollapsiblePanel } from "./collapsible-panel";
import {
  CloseIcon,
  ComposeIcon,
  FilterIcon,
  PlansSectionIcon,
  PlugIcon,
  PlusIcon,
  PopOutIcon,
} from "./icons";
import { PlanFilterPopover } from "./plan-filter-popover";
import { PopupTitleBar, PopupTitleBarSecondary } from "./popup-title-bar";
import { CardActionList, CardActionRow, useRowFlyout } from "./row-flyout-card";

const BIND_POPOVER_WIDTH = 216;
const BIND_POPOVER_APPROX_HEIGHT = 128;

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

function planRowClass(active: boolean, held: boolean): string {
  return `group/plan relative w-full flex items-center justify-between gap-1.5 pl-4 pr-2 py-px min-h-[24px] coarse:min-h-[36px] transition-colors ${
    active || held
      ? "bg-bg-chrome-raised text-text-primary"
      : "text-text-secondary hover:text-text-primary hover:bg-bg-chrome-raised"
  }`;
}

export type PlansSectionProps = {
  activePlanId: string | null;
  onOpenPlan: (slug: string) => void;
  onOpenPlanQueue: (slug: string) => void;
  onOpenWorkspace?: (workspace: string) => void;
  onSidebarResizeStart?: (e: React.PointerEvent<HTMLDivElement>) => void;
};

function PlanCardContent({
  plan,
  title,
  showOrgBadge,
  isBound,
  needsYou,
  onOpenPlan,
  onOpenPlanQueue,
  onOpenWorkspace,
  onOpenBindPopover,
  onCreateWorkspace,
  onUnlinkPlan,
}: {
  plan: PlanRow;
  title: string;
  showOrgBadge: boolean;
  isBound: boolean;
  needsYou: number;
  onOpenPlan: () => void;
  onOpenPlanQueue: () => void;
  onOpenWorkspace?: (workspace: string) => void;
  onOpenBindPopover: () => void;
  onCreateWorkspace: () => void;
  onUnlinkPlan: () => void;
}) {
  const segments: string[] = isBound
    ? [`workspace: ${plan.workspaces.join(", ")}`]
    : ["Unbound", "Linear project"];

  if (plan.counts) {
    const total = totalIssues(plan.counts);
    if (isBound || total > 0) {
      segments.push(`${plan.counts.done}/${total} done`);
    }
  }
  if (needsYou > 0) {
    segments.push(`${needsYou} needs you`);
  }
  if (isBound && plan.plan_complete) {
    segments.push("complete");
  }
  const leadLabel = leadDisplayLabel(plan.lead);
  if (leadLabel) {
    segments.push(`lead: ${leadLabel}`);
  }
  if (plan.owner_host?.trim()) {
    segments.push(`host: ${plan.owner_host.trim()}`);
  }

  return (
    <>
      <PopupTitleBar>
        <PopupTitleBarSecondary>Plan · </PopupTitleBarSecondary>
        {title}
        {showOrgBadge && plan.org_slug && (
          <span
            data-testid="plan-flyout-org-badge"
            title={plan.org_name ? `${plan.org_name} (${plan.org_slug})` : plan.org_slug}
            className="ml-1.5 inline-flex items-center rounded border border-border/80 bg-bg-inset px-1.5 py-px font-mono text-[9.5px] font-normal text-text-secondary align-middle"
          >
            {plan.org_slug}
          </span>
        )}
      </PopupTitleBar>
      <span data-testid="plan-flyout-facts" className="text-text-secondary break-words">
        {segments.join(" · ")}
        {plan.error ? (
          <>
            {" · "}
            <span className="text-signal-red">{plan.error}</span>
          </>
        ) : plan.stale ? (
          <>
            {" · "}
            <span data-testid="plan-flyout-stale" className="text-signal-yellow">
              {plan.stale_reason || "Cached data (Linear rate-limited)"}
            </span>
          </>
        ) : null}
      </span>
      <CardActionList>
        <CardActionRow
          icon={<PlansSectionIcon />}
          label="Open DAG"
          testid="plan-flyout-open-dag"
          onClick={onOpenPlan}
        />
        {needsYou > 0 && (
          <CardActionRow
            icon={<ComposeIcon />}
            label={`Clear Queue (${needsYou})`}
            testid="plan-flyout-clear-queue"
            onClick={onOpenPlanQueue}
          />
        )}
        {isBound &&
          onOpenWorkspace &&
          plan.workspaces.map((ws) => (
            <CardActionRow
              key={ws}
              icon={<PopOutIcon />}
              label={`Open workspace (${ws})`}
              testid={`plan-flyout-open-ws-${ws}`}
              onClick={() => onOpenWorkspace(ws)}
            />
          ))}
        {!isBound && (
          <>
            <CardActionRow
              icon={<PlugIcon />}
              label="Bind workspace…"
              testid="plan-flyout-bind-action"
              onClick={onOpenBindPopover}
            />
            <CardActionRow
              icon={<PlusIcon />}
              label="+ Create workspace"
              testid="plan-flyout-create-ws"
              onClick={onCreateWorkspace}
            />
            <CardActionRow
              icon={<CloseIcon />}
              label="Unlink plan"
              testid="plan-flyout-unlink-action"
              onClick={onUnlinkPlan}
            />
          </>
        )}
      </CardActionList>
    </>
  );
}

function AnchoredPlanBindPopover({
  plan,
  title,
  anchorRef,
  liveWorkspaces,
  isBindingAny,
  onBindExisting,
  onCreateWorkspace,
  onClose,
}: {
  plan: PlanRow;
  title: string;
  anchorRef: RefObject<HTMLElement | null>;
  liveWorkspaces: ServerInfo[];
  isBindingAny: boolean;
  onBindExisting: (workspace: string) => void;
  onCreateWorkspace: () => void;
  onClose: () => void;
}) {
  const [measuredHeight, setMeasuredHeight] = useState<number>();
  const pos = useAnchoredPopoverPos(
    true,
    anchorRef,
    { width: BIND_POPOVER_WIDTH, height: measuredHeight ?? BIND_POPOVER_APPROX_HEIGHT },
    "end",
  );
  const wrapperRef = useRef<HTMLDivElement | null>(null);

  useLayoutEffect(() => {
    const height = wrapperRef.current?.offsetHeight;
    if (height) setMeasuredHeight(height);
  }, [pos != null, liveWorkspaces.length]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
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
    document.addEventListener("keydown", onKeyDown);
    document.addEventListener("pointerdown", onPointerDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      document.removeEventListener("pointerdown", onPointerDown);
    };
  }, [anchorRef, onClose]);

  if (!pos) return null;

  return createPortal(
    <div
      ref={wrapperRef}
      data-testid={`sidebar-plan-bind-popover-${plan.slug_id}`}
      style={{
        position: "fixed",
        top: pos.top,
        left: pos.left,
        width: BIND_POPOVER_WIDTH,
        zIndex: 100,
      }}
      className="flex flex-col gap-1 rounded-md border border-border bg-bg-card p-1.5 shadow-lg font-mono text-[11px]"
    >
      <div className="truncate text-[10px] text-text-secondary">Bind &ldquo;{title}&rdquo;</div>
      {liveWorkspaces.length === 0 ? (
        <div className="text-[10px] text-text-secondary">No live workspaces</div>
      ) : (
        liveWorkspaces.map((ws) => (
          <button
            key={ws.name}
            type="button"
            disabled={isBindingAny}
            onClick={() => onBindExisting(ws.name)}
            className="w-full rounded border border-border bg-bg-inset px-2 py-1 text-left text-[11px] text-text-primary hover:border-accent-green/60 hover:text-accent-green disabled:opacity-50 transition-colors cursor-pointer min-h-[24px] coarse:min-h-[36px] truncate"
          >
            Bind existing: {ws.name}
          </button>
        ))
      )}
      <button
        type="button"
        data-testid={`sidebar-plan-create-ws-${plan.slug_id}`}
        disabled={isBindingAny}
        onClick={onCreateWorkspace}
        className="w-full rounded border border-dashed border-accent-green/60 bg-accent-green/10 px-2 py-1 text-left text-[11px] text-accent-green hover:bg-accent-green/20 disabled:opacity-50 transition-colors cursor-pointer min-h-[24px] coarse:min-h-[36px]"
      >
        + Create workspace
      </button>
    </div>,
    document.body,
  );
}

function PlanRowItem({
  plan,
  isActive,
  showOrgBadge,
  needsYou,
  bindOpen,
  isBindingAny,
  liveWorkspaces,
  onOpenPlan,
  onOpenPlanQueue,
  onOpenWorkspace,
  onToggleBindPopover,
  onOpenBindPopover,
  onCloseBindPopover,
  onBindExisting,
  onCreateWorkspace,
  onUnlinkPlan,
}: {
  plan: PlanRow;
  isActive: boolean;
  showOrgBadge: boolean;
  needsYou: number;
  bindOpen: boolean;
  isBindingAny: boolean;
  liveWorkspaces: ServerInfo[];
  onOpenPlan: (slug: string) => void;
  onOpenPlanQueue: (slug: string) => void;
  onOpenWorkspace?: (workspace: string) => void;
  onToggleBindPopover: (slug: string) => void;
  onOpenBindPopover: (slug: string) => void;
  onCloseBindPopover: () => void;
  onBindExisting: (plan: PlanRow, workspace: string) => void;
  onCreateWorkspace: (slug: string) => void;
  onUnlinkPlan: (plan: PlanRow) => void;
}) {
  const isBound = plan.workspaces.length > 0;
  const title = plan.name || plan.slug_id;
  const coarse = useCoarsePointer();
  const rowAnchorRef = useRef<HTMLDivElement | null>(null);

  const flyout = useRowFlyout({
    suppressed: coarse || bindOpen,
    content: ({ close }) => (
      <PlanCardContent
        plan={plan}
        title={title}
        showOrgBadge={showOrgBadge}
        isBound={isBound}
        needsYou={needsYou}
        onOpenPlan={() => {
          close();
          onOpenPlan(plan.slug_id);
        }}
        onOpenPlanQueue={() => {
          close();
          onOpenPlanQueue(plan.slug_id);
        }}
        onOpenWorkspace={
          onOpenWorkspace
            ? (ws) => {
                close();
                onOpenWorkspace(ws);
              }
            : undefined
        }
        onOpenBindPopover={() => {
          close();
          onOpenBindPopover(plan.slug_id);
        }}
        onCreateWorkspace={() => {
          close();
          onCreateWorkspace(plan.slug_id);
        }}
        onUnlinkPlan={() => {
          close();
          onUnlinkPlan(plan);
        }}
      />
    ),
  });

  const setRowRefs = useCallback(
    (node: HTMLDivElement | null) => {
      flyout.setReference(node);
      rowAnchorRef.current = node;
    },
    [flyout.setReference],
  );

  const bindRevealClass = bindOpen
    ? "opacity-100 pointer-events-auto"
    : "opacity-0 pointer-events-none group-hover/plan:opacity-100 group-hover/plan:pointer-events-auto focus-visible:opacity-100 focus-visible:pointer-events-auto coarse:opacity-100 coarse:pointer-events-auto";
  const bindPosClass =
    needsYou > 0
      ? "absolute right-full mr-1 top-1/2 -translate-y-1/2 coarse:static coarse:mr-0 coarse:translate-y-0"
      : "absolute right-0 top-1/2 -translate-y-1/2 coarse:static coarse:translate-y-0";

  return (
    <li>
      <div
        ref={setRowRefs}
        {...flyout.referenceProps}
        data-testid={`sidebar-plan-item-${plan.slug_id}`}
        className={planRowClass(isActive, flyout.open || bindOpen)}
      >
        <a
          href={`/plan/${encodeURIComponent(plan.slug_id)}`}
          aria-current={isActive ? "page" : undefined}
          onClick={(e) => {
            e.preventDefault();
            flyout.close();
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
          {showOrgBadge && plan.org_slug && (
            <span
              data-testid={`sidebar-plan-org-${plan.slug_id}`}
              title={plan.org_name ? `${plan.org_name} (${plan.org_slug})` : plan.org_slug}
              className="shrink-0 rounded border border-border/80 bg-bg-inset px-1 py-px font-mono text-[9.5px] leading-tight text-text-secondary"
            >
              {plan.org_slug}
            </span>
          )}
        </a>

        <div className="relative shrink-0 flex items-center gap-1">
          {!isBound && (
            <button
              type="button"
              data-testid={`sidebar-plan-bind-${plan.slug_id}`}
              aria-expanded={bindOpen}
              aria-label={`Bind workspace for ${title}`}
              onClick={(e) => {
                e.stopPropagation();
                onToggleBindPopover(plan.slug_id);
              }}
              className={`shrink-0 inline-flex items-center gap-0.5 whitespace-nowrap rounded border border-border bg-bg-chrome-raised px-1.5 py-px text-[10px] font-mono text-text-secondary hover:text-text-primary hover:border-accent-green/60 transition-opacity cursor-pointer min-h-[20px] coarse:min-h-[36px] z-10 ${bindPosClass} ${bindRevealClass}`}
            >
              <span>Bind</span>
              <span aria-hidden="true">▾</span>
            </button>
          )}

          {plan.stale && !plan.error && (
            <span
              data-testid={`sidebar-plan-stale-${plan.slug_id}`}
              role="img"
              aria-label={plan.stale_reason || "Cached plan data (Linear rate-limited)"}
              title={plan.stale_reason || "Cached plan data (Linear rate-limited)"}
              className="shrink-0 px-0.5 text-[10px] font-mono leading-none text-signal-yellow"
            >
              ◷
            </span>
          )}

          {needsYou > 0 ? (
            <button
              type="button"
              data-testid={`sidebar-plan-needs-${plan.slug_id}`}
              aria-label={`Plan Needs You (${needsYou})`}
              title="Open Clear Queue"
              onClick={(e) => {
                e.stopPropagation();
                flyout.close();
                onOpenPlanQueue(plan.slug_id);
              }}
              className="shrink-0 rounded-full border border-signal-yellow/60 bg-signal-yellow/10 px-1.5 py-0.5 text-[9.5px] font-semibold leading-none text-signal-yellow hover:bg-signal-yellow/20 transition-colors cursor-pointer tabular-nums"
            >
              {needsYou}
            </button>
          ) : isBound && plan.error ? (
            <span
              data-testid={`sidebar-plan-error-${plan.slug_id}`}
              role="img"
              aria-label={plan.error}
              title={plan.error}
              className="shrink-0 px-0.5 text-xs font-bold leading-none text-signal-red"
            >
              !
            </span>
          ) : isBound && plan.plan_complete ? (
            <span
              data-testid={`sidebar-plan-complete-${plan.slug_id}`}
              role="img"
              aria-label="Plan Complete"
              title="Plan Complete"
              className="shrink-0 px-0.5 text-xs font-semibold leading-none text-accent-green"
            >
              ✓
            </span>
          ) : isBound && plan.counts ? (
            <span
              data-testid={`sidebar-plan-progress-${plan.slug_id}`}
              className="shrink-0 text-[10.5px] font-mono text-text-secondary tabular-nums"
            >
              {plan.counts.done}/{totalIssues(plan.counts)}
            </span>
          ) : null}
        </div>
      </div>

      {!isBound && bindOpen && (
        <AnchoredPlanBindPopover
          plan={plan}
          title={title}
          anchorRef={rowAnchorRef}
          liveWorkspaces={liveWorkspaces}
          isBindingAny={isBindingAny}
          onBindExisting={(ws) => onBindExisting(plan, ws)}
          onCreateWorkspace={() => onCreateWorkspace(plan.slug_id)}
          onClose={onCloseBindPopover}
        />
      )}

      {flyout.card}
    </li>
  );
}

function PlansPresetBar({
  filter,
  localHost,
  selfSwatchColor,
  onClear,
  onToggleMine,
  onToggleSelfHost,
}: {
  filter: PlanFilterState;
  localHost?: string;
  selfSwatchColor: string | null;
  onClear: () => void;
  onToggleMine: () => void;
  onToggleSelfHost: () => void;
}) {
  const isAll = !hasActivePlanFilters(filter);
  const isMine = filter.leads.includes(PLAN_FILTER_ME);
  const isSelfHost = filter.hosts.includes(PLAN_FILTER_SELF_HOST);
  const chipBase =
    "inline-flex items-center gap-1 rounded-[3px] border px-1.5 py-px text-[10px] font-mono transition-colors cursor-pointer min-h-[20px] coarse:min-h-[30px] max-w-full truncate";
  const chipActive = "border-accent-green/60 bg-accent-green/12 text-accent-green font-medium";
  const chipIdle =
    "border-border/80 bg-bg-inset/70 text-text-secondary hover:text-text-primary hover:border-text-secondary/60";

  return (
    <div
      data-testid="sidebar-plans-preset-bar"
      className="flex flex-wrap items-center gap-1 pl-4 pr-2 pb-1.5 pt-0.5"
    >
      <button
        type="button"
        data-testid="sidebar-plans-preset-all"
        aria-pressed={isAll}
        onClick={onClear}
        className={`${chipBase} ${isAll ? chipActive : chipIdle}`}
      >
        All
      </button>
      <button
        type="button"
        data-testid="sidebar-plans-preset-mine"
        aria-pressed={isMine}
        onClick={onToggleMine}
        className={`${chipBase} ${isMine ? chipActive : chipIdle}`}
      >
        Mine
      </button>
      <button
        type="button"
        data-testid="sidebar-plans-preset-host"
        aria-pressed={isSelfHost}
        onClick={onToggleSelfHost}
        className={`${chipBase} ${isSelfHost ? chipActive : chipIdle}`}
      >
        <span
          aria-hidden="true"
          className={`h-2 w-2 shrink-0 rounded-[2px] ${selfSwatchColor ? "" : "bg-current opacity-70"}`}
          style={selfSwatchColor ? { backgroundColor: selfSwatchColor } : undefined}
        />
        <span className="truncate">{localHost || "This host"}</span>
      </button>
    </div>
  );
}

function PlansExtraChipStrip({
  chips,
  onRemove,
  onClear,
}: {
  chips: PlanExtraFilterChip[];
  onRemove: (chip: PlanExtraFilterChip) => void;
  onClear: () => void;
}) {
  if (chips.length === 0) return null;
  return (
    <div
      data-testid="sidebar-plans-active-chips"
      className="flex flex-wrap items-center gap-1 pl-4 pr-2 pb-1.5"
    >
      {chips.map((chip) => (
        <span
          key={chip.key}
          data-testid={`sidebar-plans-chip-${chip.key}`}
          className="inline-flex items-center gap-1 rounded-[3px] border border-accent-green/40 bg-accent-green/10 pl-1.5 pr-0.5 py-px text-[10px] font-mono text-text-primary max-w-full"
        >
          <span className="truncate">{chip.label}</span>
          <button
            type="button"
            aria-label={`Remove filter ${chip.label}`}
            onClick={() => onRemove(chip)}
            className="inline-flex items-center justify-center rounded px-1 text-text-secondary hover:text-text-primary cursor-pointer min-h-[18px] coarse:min-h-[28px]"
          >
            ×
          </button>
        </span>
      ))}
      <button
        type="button"
        data-testid="sidebar-plans-chips-clear"
        onClick={onClear}
        className="px-1 text-[10px] font-mono text-text-secondary hover:text-accent-green cursor-pointer min-h-[18px] coarse:min-h-[28px]"
      >
        Clear
      </button>
    </div>
  );
}

export function PlansSection({
  activePlanId,
  onOpenPlan,
  onOpenPlanQueue,
  onOpenWorkspace,
  onSidebarResizeStart,
}: PlansSectionProps) {
  const planQueue = usePlanQueue();
  const { servers } = useSessionContext();
  const shellHosts = useOptionalShellHosts();
  const newSheet = useOptionalNewSheet();
  const toast = useOptionalToast();

  const plans: PlanRow[] = planQueue?.plans ?? planQueue?.boundPlans ?? [];
  const plansConfigured = planQueue?.plansConfigured ?? true;
  const localHost = planQueue?.localHost;
  const knownHosts = planQueue?.knownHosts;

  const [fallbackFilter, setFallbackFilter] = useState<PlanFilterState>(EMPTY_PLAN_FILTER);
  const [fallbackPopoverOpen, setFallbackPopoverOpen] = useState(false);

  const activeFilter = planQueue?.planFilter ?? fallbackFilter;
  const setActiveFilter = planQueue?.setPlanFilter ?? setFallbackFilter;
  const clearFilters =
    planQueue?.clearPlanFilters ?? (() => setFallbackFilter(EMPTY_PLAN_FILTER));
  const filterPopoverOpen = planQueue?.filterPopoverOpen ?? fallbackPopoverOpen;
  const setFilterPopoverOpen = planQueue?.setFilterPopoverOpen ?? setFallbackPopoverOpen;

  const visiblePlans = useMemo(
    () =>
      planQueue?.filteredPlans !== undefined
        ? planQueue.filteredPlans
        : filterPlans(plans, activeFilter, localHost),
    [planQueue?.filteredPlans, plans, activeFilter, localHost],
  );
  const facets = useMemo(
    () => derivePlanFilterFacets(plans, localHost, knownHosts),
    [plans, localHost, knownHosts],
  );
  const extraChips = useMemo(
    () => deriveExtraFilterChips(activeFilter, facets),
    [activeFilter, facets],
  );
  const isFiltered = hasActivePlanFilters(activeFilter);
  const hasExtras = hasExtraPlanFilters(activeFilter);
  const selfSwatchColor = useMemo(
    () => resolveShellHostSwatch(localHost || "", shellHosts?.servers, true),
    [localHost, shellHosts?.servers],
  );

  const showOrgBadges = useMemo(() => {
    if (planQueue?.multiOrg !== undefined) return planQueue.multiOrg;
    const orgs = new Set<string>();
    for (const p of plans) {
      if (p.org_slug) orgs.add(p.org_slug);
    }
    return orgs.size > 1;
  }, [planQueue?.multiOrg, plans]);

  const filterBtnRef = useRef<HTMLButtonElement | null>(null);
  const [bindPopoverSlug, setBindPopoverSlug] = useState<string | null>(null);
  const [bindingSlug, setBindingSlug] = useState<string | null>(null);
  const [unlinkingSlug, setUnlinkingSlug] = useState<string | null>(null);
  const openLinkPlanDialog = planQueue?.openLinkPlanDialog;

  const totalNeedsYou = plansConfigured
    ? visiblePlans.reduce((sum, p) => sum + (!p.error && p.counts ? p.counts.needs_you : 0), 0)
    : 0;

  const liveWorkspaces = servers.filter((s) => s.name !== DAEMON_SERVER);

  const handleBindExisting = useCallback(
    async (plan: PlanRow, workspace: string) => {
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
    },
    [bindingSlug, toast],
  );

  const handleCreateWorkspace = useCallback(
    (slug: string) => {
      setBindPopoverSlug(null);
      newSheet?.openNewSheet({ level: "workspace", bindPlanSlug: slug });
    },
    [newSheet],
  );

  const handleToggleBindPopover = useCallback((slug: string) => {
    setBindPopoverSlug((prev) => (prev === slug ? null : slug));
  }, []);

  const handleOpenBindPopover = useCallback((slug: string) => {
    setBindPopoverSlug(slug);
  }, []);

  const handleCloseBindPopover = useCallback(() => {
    setBindPopoverSlug(null);
  }, []);

  const handleUnlinkPlan = useCallback(
    async (plan: PlanRow) => {
      if (unlinkingSlug !== null) return;
      setUnlinkingSlug(plan.slug_id);
      try {
        await unlinkPlan(
          plan.slug_id,
          plan.org_slug ? { account: plan.org_slug } : undefined,
        );
        toast?.addToast(`Unlinked ${plan.name || plan.slug_id}`, "info");
      } catch (err: unknown) {
        toast?.addToast(
          err instanceof Error && err.message ? err.message : "Failed to unlink plan",
          "error",
        );
      } finally {
        setUnlinkingSlug(null);
      }
    },
    [toast, unlinkingSlug],
  );

  return (
    <CollapsiblePanel
      title="Plans"
      storageKey="hexokit-panel-plans"
      defaultOpen
      resizable
      defaultHeight={160}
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
          {plans.length > 0 ? (
            <span data-testid="sidebar-plans-count" className="text-xs tabular-nums">
              {isFiltered ? `${visiblePlans.length}/${plans.length}` : plans.length}
            </span>
          ) : null}
        </span>
      }
      headerAction={
        plansConfigured ? (
          <span className="flex items-center gap-1">
            <button
              ref={filterBtnRef}
              type="button"
              data-testid="sidebar-plans-filter-btn"
              aria-label="Filter plans"
              aria-expanded={filterPopoverOpen}
              title="Filter plans…"
              onClick={(e) => {
                e.stopPropagation();
                setFilterPopoverOpen(!filterPopoverOpen);
              }}
              className={`relative min-w-[20px] min-h-[20px] coarse:min-w-[30px] coarse:min-h-[30px] rounded border transition-colors flex items-center justify-center cursor-pointer ${
                filterPopoverOpen
                  ? "border-accent-green/55 bg-accent-green/12 text-accent-green"
                  : hasExtras
                    ? "border-accent-green/40 text-accent-green hover:bg-bg-chrome-raised"
                    : "border-transparent text-text-secondary hover:text-text-primary hover:border-border hover:bg-bg-chrome-raised"
              }`}
            >
              <FilterIcon size={11} />
              {hasExtras && (
                <span
                  aria-hidden="true"
                  data-testid="sidebar-plans-filter-dot"
                  className="absolute top-0.5 right-0.5 h-1 w-1 rounded-full bg-accent-green"
                />
              )}
            </button>
            <button
              type="button"
              data-testid="sidebar-plans-link-btn"
              aria-label="Link Linear project"
              title="Link Linear project…"
              onClick={(e) => {
                e.stopPropagation();
                openLinkPlanDialog?.();
              }}
              className="rk-glint min-w-[20px] min-h-[20px] coarse:min-w-[30px] coarse:min-h-[30px] rounded border border-border text-text-secondary hover:text-text-primary hover:border-text-secondary transition-colors flex items-center justify-center cursor-pointer"
            >
              <PlusIcon size={11} />
            </button>
          </span>
        ) : undefined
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
          className="pl-5 pr-2 py-2 flex items-center justify-between gap-2 text-xs text-text-secondary"
        >
          <span>No linked plans</span>
          <button
            type="button"
            data-testid="sidebar-plans-empty-link-btn"
            onClick={() => openLinkPlanDialog?.()}
            className="shrink-0 rounded border border-border bg-bg-inset px-1.5 py-0.5 text-[10px] font-mono text-text-primary hover:border-accent-green/60 hover:text-accent-green transition-colors cursor-pointer min-h-[22px] coarse:min-h-[32px]"
          >
            Link plan…
          </button>
        </div>
      )}
      {plansConfigured && plans.length > 0 && (
        <>
          <PlansPresetBar
            filter={activeFilter}
            localHost={localHost}
            selfSwatchColor={selfSwatchColor}
            onClear={clearFilters}
            onToggleMine={() =>
              setActiveFilter({
                ...activeFilter,
                leads: toggleFilterToken(activeFilter.leads, PLAN_FILTER_ME),
              })
            }
            onToggleSelfHost={() =>
              setActiveFilter({
                ...activeFilter,
                hosts: toggleFilterToken(activeFilter.hosts, PLAN_FILTER_SELF_HOST),
              })
            }
          />
          <PlansExtraChipStrip
            chips={extraChips}
            onRemove={(chip) => setActiveFilter(removeExtraFilterChip(activeFilter, chip))}
            onClear={clearFilters}
          />
        </>
      )}
      {plansConfigured && plans.length > 0 && visiblePlans.length === 0 && (
        <div
          data-testid="sidebar-plans-filtered-empty"
          className="pl-4 pr-2 py-2 flex flex-col gap-1.5 text-xs text-text-secondary"
        >
          <span>No plans match current filters ({plans.length} hidden)</span>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              data-testid="sidebar-plans-clear-filters"
              onClick={clearFilters}
              className="rounded border border-accent-green/50 bg-accent-green/10 px-1.5 py-0.5 text-[10px] font-mono text-accent-green hover:bg-accent-green/20 transition-colors cursor-pointer min-h-[22px] coarse:min-h-[32px]"
            >
              Show all
            </button>
            <button
              type="button"
              data-testid="sidebar-plans-open-filters"
              onClick={() => setFilterPopoverOpen(true)}
              className="rounded border border-border bg-bg-inset px-1.5 py-0.5 text-[10px] font-mono text-text-primary hover:border-text-secondary transition-colors cursor-pointer min-h-[22px] coarse:min-h-[32px]"
            >
              Filters…
            </button>
          </div>
        </div>
      )}
      {visiblePlans.length > 0 && (
        <ul className="flex flex-col">
          {visiblePlans.map((plan) => {
            const needsYou =
              plansConfigured && !plan.error && plan.counts ? plan.counts.needs_you : 0;

            return (
              <PlanRowItem
                key={`${plan.org_slug ?? ""}:${plan.slug_id}`}
                plan={plan}
                isActive={plan.slug_id === activePlanId}
                showOrgBadge={showOrgBadges}
                needsYou={needsYou}
                bindOpen={bindPopoverSlug === plan.slug_id}
                isBindingAny={bindingSlug !== null}
                liveWorkspaces={liveWorkspaces}
                onOpenPlan={onOpenPlan}
                onOpenPlanQueue={onOpenPlanQueue}
                onOpenWorkspace={onOpenWorkspace}
                onToggleBindPopover={handleToggleBindPopover}
                onOpenBindPopover={handleOpenBindPopover}
                onCloseBindPopover={handleCloseBindPopover}
                onBindExisting={(p, ws) => void handleBindExisting(p, ws)}
                onCreateWorkspace={handleCreateWorkspace}
                onUnlinkPlan={(p) => void handleUnlinkPlan(p)}
              />
            );
          })}
        </ul>
      )}
      {plansConfigured && (
        <PlanFilterPopover
          open={filterPopoverOpen}
          anchorRef={filterBtnRef}
          filter={activeFilter}
          facets={facets}
          onChange={setActiveFilter}
          onClear={clearFilters}
          onClose={() => setFilterPopoverOpen(false)}
        />
      )}
    </CollapsiblePanel>
  );
}
