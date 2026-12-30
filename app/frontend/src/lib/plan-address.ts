/** `?plan=queue` opens the Clear Queue over whatever route is showing. */
export const PLAN_SEARCH_KEY = "plan";
export const PLAN_QUEUE = "queue";

/** Valid `/plan/$id` slug/id segment (`PlanPage` renders Not Found for anything else). */
export const PLAN_ID_PATTERN = /^[A-Za-z0-9-]{1,64}$/;

export function isValidPlanId(value: unknown): value is string {
  return typeof value === "string" && PLAN_ID_PATTERN.test(value);
}

export function validatePlanSearch(search: Record<string, unknown>): { plan?: typeof PLAN_QUEUE } {
  return search[PLAN_SEARCH_KEY] === PLAN_QUEUE ? { [PLAN_SEARCH_KEY]: PLAN_QUEUE } : {};
}

/** Canonical relative SPA path `/plan/<id>[?<query>][#<hash>]` for a plan route. */
export function planRoutePath(
  planId: string,
  search?: { settings?: string; plan?: typeof PLAN_QUEUE },
  hash?: string | null,
): string {
  const base = `/plan/${encodeURIComponent(planId)}`;
  const params = new URLSearchParams();
  if (search?.plan === PLAN_QUEUE) params.set(PLAN_SEARCH_KEY, PLAN_QUEUE);
  if (search?.settings !== undefined) params.set("settings", search.settings);
  const query = params.toString();
  const frag = hash?.trim().replace(/^#/, "") ?? "";
  return `${base}${query ? `?${query}` : ""}${frag ? `#${frag}` : ""}`;
}
