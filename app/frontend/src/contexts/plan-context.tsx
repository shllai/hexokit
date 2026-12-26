import { createContext, useCallback, useContext, useMemo, type ReactNode } from "react";
import { useMatches, useNavigate, useSearch } from "@tanstack/react-router";
import { useSweep, type SweepController } from "@/components/plan-clear-queue/use-sweep";
import { useSessionContext } from "@/contexts/session-context";
import { usePlan, type WorkspacePlan } from "@/hooks/use-plan";
import { useTopBarMode } from "@/hooks/use-top-bar-mode";
import { PLAN_QUEUE, PLAN_SEARCH_KEY } from "@/lib/plan-address";

export type PlanQueueState = WorkspacePlan & {
  /** The workspace on screen; `null` off a workspace route. */
  server: string | null;
  isOpen: boolean;
  openQueue: () => void;
  closeQueue: () => void;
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

/** One read of the current workspace's plan, shared by the pill, the drawer
 *  and the palette. */
export function PlanProvider({ children, onOpenRequest }: {
  children: ReactNode;
  onOpenRequest?: () => void;
}) {
  const navigate = useNavigate();
  const server = useTopBarMode().serverParam ?? null;
  const search: Record<string, unknown> = useSearch({ strict: false });
  const isOpen = server !== null && search[PLAN_SEARCH_KEY] === PLAN_QUEUE;
  const { row, unknownReason, detail, detailError, refetch } = usePlan(server, isOpen);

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
  const openQueue = useCallback(() => {
    onOpenRequest?.();
    setOpen(true);
  }, [onOpenRequest, setOpen]);
  const closeQueue = useCallback(() => setOpen(false), [setOpen]);

  const currentSession = useCurrentSession(server);
  const sweep = useSweep({ row, detail, server, isOpen, currentSession });

  // Keyed on the fields: a session update must not re-render every consumer.
  const value = useMemo<PlanQueueState>(
    () => ({ row, unknownReason, detail, detailError, refetch, server, isOpen, openQueue, closeQueue, sweep }),
    [row, unknownReason, detail, detailError, refetch, server, isOpen, openQueue, closeQueue, sweep],
  );
  return <PlanQueueContext.Provider value={value}>{children}</PlanQueueContext.Provider>;
}

/** `null` outside `PlanProvider`, where nothing plan-related renders. */
export function usePlanQueue(): PlanQueueState | null {
  return useContext(PlanQueueContext);
}
