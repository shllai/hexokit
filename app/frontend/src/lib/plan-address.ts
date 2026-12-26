/** `?plan=queue` opens the Clear Queue over whatever route is showing. */
export const PLAN_SEARCH_KEY = "plan";
export const PLAN_QUEUE = "queue";

export function validatePlanSearch(search: Record<string, unknown>): { plan?: typeof PLAN_QUEUE } {
  return search[PLAN_SEARCH_KEY] === PLAN_QUEUE ? { [PLAN_SEARCH_KEY]: PLAN_QUEUE } : {};
}
