/**
 * Shared route-parameter extractors for TanStack Router `useMatches({ select })`
 * selectors. Returning primitive strings lets React / TanStack Store bail out
 * on same-server tab switches (`@3` → `@4`) when a consumer only cares about
 * the workspace name or route mode.
 */

export type RouteMatchLike = { params?: unknown; search?: unknown };

export type DecodedRouteMode = {
  serverParam: string | undefined;
  hasWindow: boolean;
  boardParam: string | undefined;
};

export type TerminalTabParam = "activity" | "cron" | "tasks" | "terminal";

export type DecodedTerminalRoute = {
  serverParam: string | undefined;
  windowParam: string | undefined;
  searchPop: string | undefined;
  searchTab: TerminalTabParam | undefined;
  searchLayout: string | undefined;
  searchView: string | undefined;
  searchPanel: string | undefined;
};

function parseTerminalTabParam(raw: string | undefined): TerminalTabParam | undefined {
  if (raw === "activity" || raw === "cron" || raw === "tasks" || raw === "terminal") {
    return raw;
  }
  return undefined;
}

function strField(obj: Record<string, unknown> | undefined, key: string): string {
  const v = obj?.[key];
  return typeof v === "string" ? v : "";
}

/**
 * Collapse server/window params and terminal search keys into one primitive
 * selector string so AppShell holds a single `useMatches` subscription instead
 * of 7 separate router store hooks.
 */
export function extractTerminalRouteKey(
  matches: ReadonlyArray<RouteMatchLike>,
): string {
  const last = matches[matches.length - 1];
  const params = last?.params as Record<string, unknown> | undefined;
  const search = last?.search as Record<string, unknown> | undefined;
  return `${strField(params, "server")}\0${strField(params, "window")}\0${strField(search, "pop")}\0${strField(search, "tab")}\0${strField(search, "layout")}\0${strField(search, "view")}\0${strField(search, "panel")}`;
}

export function decodeTerminalRouteKey(key: string): DecodedTerminalRoute {
  const [srv, win, pop, tab, layout, view, panel] = key.split("\0");
  return {
    serverParam: srv || undefined,
    windowParam: win || undefined,
    searchPop: pop || undefined,
    searchTab: parseTerminalTabParam(tab),
    searchLayout: layout || undefined,
    searchView: view || undefined,
    searchPanel: panel || undefined,
  };
}

export function extractServerFromMatches(
  matches: ReadonlyArray<RouteMatchLike>,
): string | null {
  for (let i = matches.length - 1; i >= 0; i--) {
    const params = (matches[i]?.params ?? {}) as Record<string, string | undefined>;
    if (typeof params.server === "string" && params.server.length > 0) {
      return params.server;
    }
  }
  return null;
}

export function extractWindowFromMatches(
  matches: ReadonlyArray<RouteMatchLike> | undefined,
): string | undefined {
  if (!matches) return undefined;
  for (let i = matches.length - 1; i >= 0; i--) {
    const params = (matches[i]?.params ?? {}) as { window?: string };
    if (typeof params.window === "string") return params.window;
  }
  return undefined;
}

export function extractRouteModeKey(
  matches: ReadonlyArray<RouteMatchLike>,
): string {
  let serverParam = "";
  let hasWindow = false;
  let boardParam = "";
  let hasBoard = false;
  for (let i = matches.length - 1; i >= 0; i--) {
    const p = (matches[i]?.params ?? {}) as {
      server?: string;
      window?: string;
      name?: string;
    };
    if (!serverParam && typeof p.server === "string") serverParam = p.server;
    if (!hasWindow && typeof p.window === "string") hasWindow = true;
    if (!hasBoard && typeof p.name === "string") {
      boardParam = p.name;
      hasBoard = true;
    }
  }
  return `${hasBoard ? "1" : "0"}\0${hasWindow ? "1" : "0"}\0${serverParam}\0${boardParam}`;
}

export function decodeRouteModeKey(key: string): DecodedRouteMode {
  const [hasBoardStr, hasWindowStr, serverStr, boardStr] = key.split("\0");
  return {
    serverParam: serverStr || undefined,
    hasWindow: hasWindowStr === "1",
    boardParam: hasBoardStr === "1" ? boardStr : undefined,
  };
}
