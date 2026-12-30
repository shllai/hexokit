import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from "react";
import { useMatches, useNavigate, useSearch } from "@tanstack/react-router";
import type { PlanDetail, PlanRow } from "@/api/client";
import { LinkPlanDialog } from "@/components/plan/link-plan-dialog";
import { useSweep, type SweepController } from "@/components/plan-clear-queue/use-sweep";
import { useSessionContext } from "@/contexts/session-context";
import {
  unknownReason as deriveUnknownReason,
  usePlanDetail,
  usePlanList,
  type WorkspacePlan,
} from "@/hooks/use-plan";
import { useLinearAuthStatus } from "@/hooks/use-linear-auth";
import { useTopBarMode } from "@/hooks/use-top-bar-mode";
import { PLAN_QUEUE, PLAN_SEARCH_KEY } from "@/lib/plan-address";
import type { PlanArtifact } from "@/lib/plan-artifacts";
import {
  EMPTY_PLAN_FILTER,
  filterPlans,
  loadPlanFilter,
  normalizePlanFilter,
  savePlanFilter,
  type PlanFilterState,
} from "@/lib/plan-filters";

export type PlanQueueState = WorkspacePlan & {
  /** The workspace on screen; `null` off a workspace route. */
  server: string | null;
  /** The plan slug on `/plan/$id`; `null` off `/plan/$id`. */
  planId?: string | null;
  /** All discovered plans (bound + unbound) shared across Sidebar, Host Overview, and Cmd+K. */
  plans?: PlanRow[];
  /** Filtered plans obeying the active Lead / Host / Org / Needs You filters. */
  filteredPlans?: PlanRow[];
  /** Bound plans shared across Sidebar, Host Overview, and Cmd+K. */
  boundPlans?: PlanRow[];
  plansConfigured?: boolean;
  /** Normalized local host name reported by GET /api/plans. */
  localHost?: string;
  /** Known host names (local + configured peers) reported by GET /api/plans. */
  knownHosts?: string[];
  planFilter?: PlanFilterState;
  setPlanFilter?: (
    next: PlanFilterState | ((prev: PlanFilterState) => PlanFilterState),
  ) => void;
  clearPlanFilters?: () => void;
  filterPopoverOpen?: boolean;
  setFilterPopoverOpen?: (open: boolean | ((prev: boolean) => boolean)) => void;
  /** Number of connected Linear accounts from `/api/linear/auth/status` when known. */
  linearAccountCount?: number;
  /** True when >1 Linear account is connected (shows subtle org pills on plans). */
  multiOrg?: boolean;
  detailLoading?: boolean;
  refreshDetail?: () => Promise<PlanDetail | null>;
  setDetail?: (next: PlanDetail | null) => void;
  previewArtifact?: PlanArtifact | null;
  setPreviewArtifact?: (artifact: PlanArtifact | null) => void;
  isOpen: boolean;
  openQueue: (focusKey?: string) => void;
  closeQueue: () => void;
  openLinkPlanDialog?: () => void;
  sweep: SweepController;
};

export const PlanQueueContext = createContext<PlanQueueState | null>(null);

/** The session of the window on screen, if the route names one. */
function useCurrentSession(server: string | null): string | undefined {
  const { sessionsByServer } = useSessionContext();
  const windowId = useMatches()
    .map((m): Record<string, unknown> => m.params)
    .find((params) => typeof params.window === "string")?.window;
  if (server === null || windowId === undefined) return undefined;
  return sessionsByServer.get(server)?.find((s) => s.windows.some((w) => w.windowId === windowId))?.name;
}

/** One read of the current workspace's or `/plan/$id` route's plan, shared by
 *  the pill, the drawer, the DAG page, the sidebar, and the palette. */
export function PlanProvider({ children, onOpenRequest }: {
  children: ReactNode;
  onOpenRequest?: () => void;
}) {
  const navigate = useNavigate();
  const { serverParam, planId: routePlanId } = useTopBarMode();
  const server = serverParam ?? null;
  const planId = routePlanId ?? null;
  const search: Record<string, unknown> = useSearch({ strict: false });
  const isOpen = (server !== null || planId !== null) && search[PLAN_SEARCH_KEY] === PLAN_QUEUE;
  const [focusKey, setFocusKey] = useState<string | null>(null);
  const [previewArtifact, setPreviewArtifact] = useState<PlanArtifact | null>(null);
  const [linkPlanDialogOpen, setLinkPlanDialogOpen] = useState(false);
  const [planFilter, setPlanFilterState] = useState<PlanFilterState>(() => loadPlanFilter());
  const [filterPopoverOpen, setFilterPopoverOpen] = useState(false);

  const setPlanFilter = useCallback(
    (next: PlanFilterState | ((prev: PlanFilterState) => PlanFilterState)) => {
      setPlanFilterState((prev) => {
        const resolved = normalizePlanFilter(typeof next === "function" ? next(prev) : next);
        savePlanFilter(resolved);
        return resolved;
      });
    },
    [],
  );

  const clearPlanFilters = useCallback(() => {
    setPlanFilter(EMPTY_PLAN_FILTER);
  }, [setPlanFilter]);

  const {
    list,
    plans,
    configured: plansConfigured,
    error: listError,
  } = usePlanList(true, { includeUnbound: true });
  const localHost = list?.local_host;
  const knownHosts = list?.known_hosts;
  const filteredPlans = useMemo(
    () => filterPlans(plans, planFilter, localHost),
    [plans, planFilter, localHost],
  );
  const { status: linearAuthStatus } = useLinearAuthStatus(true);
  const linearAccountCount = linearAuthStatus?.accounts.length;
  const distinctPlanOrgs = useMemo(() => {
    const slugs = new Set<string>();
    for (const p of plans) {
      if (p.org_slug) slugs.add(p.org_slug);
    }
    return slugs.size;
  }, [plans]);
  const multiOrg =
    linearAccountCount !== undefined ? linearAccountCount > 1 : distinctPlanOrgs > 1;
  const boundPlans = useMemo(
    () => plans.filter((p) => p.workspaces.length > 0),
    [plans],
  );
  const row = useMemo(() => {
    if (planId !== null) return plans.find((p) => p.slug_id === planId) ?? null;
    if (server !== null) return boundPlans.find((p) => p.workspaces.includes(server)) ?? null;
    return null;
  }, [plans, boundPlans, planId, server]);

  const unknownReason = useMemo(
    () => (row && list ? deriveUnknownReason(list, row, listError) : null),
    [list, listError, row],
  );

  const activeSlug = planId ?? row?.slug_id ?? null;
  const {
    detail,
    loading: detailLoading,
    error: detailError,
    refresh: refreshDetail,
    setDetail,
  } = usePlanDetail(activeSlug, { enabled: planId !== null || isOpen });

  const setOpen = useCallback(
    (open: boolean) => {
      void navigate({
        // Stays on the route showing: only the search changes.
        to: ".",
        unsafeRelative: "path",
        hash: true,
        resetScroll: false,
        hashScrollIntoView: false,
        search: (previous: Record<string, unknown>) => {
          const next = { ...previous };
          if (open) next[PLAN_SEARCH_KEY] = PLAN_QUEUE;
          else delete next[PLAN_SEARCH_KEY];
          return next;
        },
        replace: !open,
      });
    },
    [navigate],
  );
  const openQueue = useCallback(
    (nextFocusKey?: string) => {
      setFocusKey(typeof nextFocusKey === "string" && nextFocusKey ? nextFocusKey : null);
      onOpenRequest?.();
      setOpen(true);
    },
    [onOpenRequest, setOpen],
  );
  const closeQueue = useCallback(() => {
    setFocusKey(null);
    setPreviewArtifact(null);
    setOpen(false);
  }, [setOpen]);
  const openLinkPlanDialog = useCallback(() => {
    onOpenRequest?.();
    setLinkPlanDialogOpen(true);
  }, [onOpenRequest]);
  const closeLinkPlanDialog = useCallback(() => {
    setLinkPlanDialogOpen(false);
  }, []);

  const targetServer = server ?? detail?.workspaces[0] ?? row?.workspaces[0] ?? null;
  const currentSession = useCurrentSession(targetServer);
  const sweep = useSweep({
    row,
    detail,
    server: targetServer,
    isOpen,
    focusKey,
    currentSession,
  });

  // Keyed on the fields: a session update must not re-render every consumer.
  const value = useMemo<PlanQueueState>(
    () => ({
      row,
      unknownReason,
      detail,
      detailError,
      detailLoading,
      refreshDetail,
      setDetail,
      previewArtifact,
      setPreviewArtifact,
      server,
      planId,
      plans,
      filteredPlans,
      boundPlans,
      plansConfigured,
      localHost,
      knownHosts,
      planFilter,
      setPlanFilter,
      clearPlanFilters,
      filterPopoverOpen,
      setFilterPopoverOpen,
      linearAccountCount,
      multiOrg,
      isOpen,
      openQueue,
      closeQueue,
      openLinkPlanDialog,
      sweep,
    }),
    [
      row,
      unknownReason,
      detail,
      detailError,
      detailLoading,
      refreshDetail,
      setDetail,
      previewArtifact,
      setPreviewArtifact,
      server,
      planId,
      plans,
      filteredPlans,
      boundPlans,
      plansConfigured,
      localHost,
      knownHosts,
      planFilter,
      setPlanFilter,
      clearPlanFilters,
      filterPopoverOpen,
      setFilterPopoverOpen,
      linearAccountCount,
      multiOrg,
      isOpen,
      openQueue,
      closeQueue,
      openLinkPlanDialog,
      sweep,
    ],
  );
  return (
    <PlanQueueContext.Provider value={value}>
      {children}
      <LinkPlanDialog
        open={linkPlanDialogOpen}
        onClose={closeLinkPlanDialog}
        multiOrg={multiOrg}
      />
    </PlanQueueContext.Provider>
  );
}

/** `null` outside `PlanProvider`, where nothing plan-related renders. */
export function usePlanQueue(): PlanQueueState | null {
  return useContext(PlanQueueContext);
}
