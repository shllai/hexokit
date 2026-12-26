import { lazy, Suspense } from "react";
import { usePlanQueue } from "@/contexts/plan-context";

const ClearQueueDrawer = lazy(() => import("./drawer"));

/** Mounts the drawer, and loads it, only while `?plan=queue` is set. */
export function ClearQueueHost() {
  const plan = usePlanQueue();
  if (!plan?.isOpen) return null;
  return (
    <Suspense fallback={null}>
      <ClearQueueDrawer plan={plan} sweep={plan.sweep} />
    </Suspense>
  );
}
