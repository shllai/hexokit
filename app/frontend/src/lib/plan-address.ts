/** `?plan=queue` opens the Clear Queue over whatever route is showing. */
export const PLAN_SEARCH_KEY = "plan";
export const PLAN_QUEUE = "queue";

export function validatePlanSearch(search: Record<string, unknown>): { plan?: typeof PLAN_QUEUE } {
  return search[PLAN_SEARCH_KEY] === PLAN_QUEUE ? { [PLAN_SEARCH_KEY]: PLAN_QUEUE } : {};
}

export interface PlanTabAddressInput {
  server: string;
  window_id: string;
  workspace?: string;
  tab_id?: string;
  surface_id?: string;
  name?: string;
}

export type PlanTabNavigationTarget =
  | {
      to: "/workspace/$workspace/$tab";
      params: { workspace: string; tab: string };
      hash?: string;
      search: Record<string, never>;
    }
  | {
      to: "/$server/$window";
      params: { server: string; window: string };
      search: Record<string, never>;
    };

export function isGridPlanTab(tab: PlanTabAddressInput): boolean {
  return Boolean(tab.tab_id && tab.tab_id.length > 0) || tab.window_id.startsWith("tab_");
}

export function resolvePlanTabNavigation(tab: PlanTabAddressInput): PlanTabNavigationTarget {
  if (isGridPlanTab(tab)) {
    const workspace = tab.workspace && tab.workspace.length > 0 ? tab.workspace : tab.server;
    const tabId = tab.tab_id && tab.tab_id.length > 0 ? tab.tab_id : tab.window_id;
    const nav: PlanTabNavigationTarget = {
      to: "/workspace/$workspace/$tab",
      params: { workspace, tab: tabId },
      search: {},
    };
    if (tab.surface_id && tab.surface_id.length > 0) {
      nav.hash = tab.surface_id;
    }
    return nav;
  }
  return {
    to: "/$server/$window",
    params: { server: tab.server, window: tab.window_id },
    search: {},
  };
}

export function formatPlanTabLabel(tab: PlanTabAddressInput): string {
  if (isGridPlanTab(tab)) {
    if (tab.name && tab.name.trim().length > 0) {
      return tab.name.trim();
    }
    const tabId = tab.tab_id && tab.tab_id.length > 0 ? tab.tab_id : tab.window_id;
    if (tabId.startsWith("tab_") && tabId.length > 12) {
      return `${tabId.slice(0, 10)}…`;
    }
    return tabId;
  }
  return tab.window_id;
}
