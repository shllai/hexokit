import { useMatches } from "@tanstack/react-router";
import type { TopBarMode } from "@/components/top-bar";
import { useTopBarNotFound } from "@/contexts/top-bar-slot-context";

/**
 * The route-derived inputs of the top bar: its `mode` plus the route params
 * the bar renders synchronously from the URL (before any page registers into
 * the slot). Param NAMES are unique across the route tree (`id` on the plan
 * route, `workspace`/`tab` on the Grid workspace routes), so their presence
 * (and `/workspace` index match) determines the mode. The host (`/`) carries
 * no params and resolves to `host`.
 *
 * The not-found page signals its render via context and MUST win over the
 * param walk: TanStack Router's fuzzy not-found handling RETAINS the
 * partially-matched params, which alone would derive a parametric mode over
 * the not-found body.
 *
 * One derivation shared by `RootTopBar`, `PlanProvider`, and every other
 * surface that must agree with the bar (the New split button in the mobile drawer).
 */
export function useTopBarMode(): {
  mode: TopBarMode;
  serverParam: string | undefined;
  planId: string | undefined;
  workspaceParam: string | undefined;
  tabParam: string | undefined;
} {
  const matches = useMatches();
  const notFound = useTopBarNotFound();
  let planParam: string | undefined;
  let workspaceParam: string | undefined;
  let tabParam: string | undefined;
  let isWorkspaceRoute = false;

  for (let i = matches.length - 1; i >= 0; i--) {
    const m = matches[i] as
      | {
          params?: Record<string, unknown>;
          pathname?: string;
          routeId?: string;
          id?: string;
        }
      | undefined;
    const p = (m?.params ?? {}) as {
      id?: string;
      workspace?: string;
      tab?: string;
    };
    if (planParam === undefined && typeof p.id === "string") planParam = p.id;
    if (workspaceParam === undefined && typeof p.workspace === "string") workspaceParam = p.workspace;
    if (tabParam === undefined && typeof p.tab === "string") tabParam = p.tab;

    const pathname = m?.pathname;
    const routeId = m?.routeId ?? m?.id;
    if (
      pathname === "/workspace" ||
      pathname === "/workspace/" ||
      (typeof pathname === "string" && pathname.startsWith("/workspace/")) ||
      (typeof routeId === "string" &&
        (routeId === "/workspace" ||
          routeId.endsWith("/workspace") ||
          routeId.includes("/workspace/")))
    ) {
      isWorkspaceRoute = true;
    }
  }

  let mode: TopBarMode;
  if (notFound) mode = "host";
  else if (planParam !== undefined) mode = "plan";
  else if (workspaceParam !== undefined || isWorkspaceRoute) mode = "workspace";
  else mode = "host";

  return {
    mode,
    serverParam: notFound ? undefined : workspaceParam,
    planId: notFound ? undefined : planParam,
    workspaceParam: notFound ? undefined : workspaceParam,
    tabParam: notFound ? undefined : tabParam,
  };
}
