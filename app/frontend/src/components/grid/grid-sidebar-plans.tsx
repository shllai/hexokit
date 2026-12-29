import { useCallback, useContext } from "react";
import { useNavigate } from "@tanstack/react-router";
import { PlansSection } from "@/components/sidebar/plans-section";
import { usePlanQueue } from "@/contexts/plan-context";
import { SessionContext } from "@/contexts/session-context";
import { useSidebarSectionVisible } from "@/hooks/use-sidebar-sections";
import { PLAN_QUEUE, PLAN_SEARCH_KEY } from "@/lib/plan-address";

export interface GridSidebarPlansProps {
  onNavigate?: () => void;
}

function GridSidebarPlansInner({ onNavigate }: GridSidebarPlansProps) {
  const planQueue = usePlanQueue();
  const navigate = useNavigate();

  const handleOpenPlan = useCallback(
    (slug: string) => {
      void navigate({ to: "/plan/$id", params: { id: slug } });
      onNavigate?.();
    },
    [navigate, onNavigate],
  );

  const handleOpenPlanQueue = useCallback(
    (slug: string) => {
      void navigate({
        to: "/plan/$id",
        params: { id: slug },
        search: { [PLAN_SEARCH_KEY]: PLAN_QUEUE },
      });
      onNavigate?.();
    },
    [navigate, onNavigate],
  );

  const handleOpenWorkspace = useCallback(
    (workspace: string) => {
      void navigate({ to: "/workspace/$workspace", params: { workspace } });
      onNavigate?.();
    },
    [navigate, onNavigate],
  );

  return (
    <PlansSection
      activePlanId={planQueue?.planId ?? null}
      onOpenPlan={handleOpenPlan}
      onOpenPlanQueue={handleOpenPlanQueue}
      onOpenWorkspace={handleOpenWorkspace}
    />
  );
}

/**
 * Mounts `main`'s real `PlansSection` inside `GridSidebar`, gated by
 * `useSidebarSectionVisible("plans")`. Degrades safely to `null` when
 * `SessionContext` is absent (such as bare unit-test renders).
 */
export function GridSidebarPlans({ onNavigate }: GridSidebarPlansProps) {
  const [plansVisible] = useSidebarSectionVisible("plans");
  const sessionCtx = useContext(SessionContext);

  if (!plansVisible || !sessionCtx) {
    return null;
  }

  return <GridSidebarPlansInner onNavigate={onNavigate} />;
}
