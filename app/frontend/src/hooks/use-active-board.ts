import { useRouterState } from "@tanstack/react-router";

function parseActiveBoardName(pathname: string): string | null {
  if (!pathname.startsWith("/board/")) return null;
  const tail = pathname.slice("/board/".length);
  // Strip any trailing path segment (defensive — board route is currently leaf).
  const slash = tail.indexOf("/");
  const raw = slash === -1 ? tail : tail.slice(0, slash);
  if (!raw) return null;
  try {
    return decodeURIComponent(raw);
  } catch {
    return raw;
  }
}

/**
 * Detect the currently-active board from the URL pathname (`/board/<name>`).
 * Returns null when not on a board route.
 *
 * Reads from TanStack Router's reactive location state — no popstate listeners
 * or history monkey-patches. Parsing inside `select` keeps the selected value
 * strictly `null` across non-board tab switches so layout consumers bail out.
 */
export function useActiveBoardName(): string | null {
  return useRouterState({
    select: (s) => parseActiveBoardName(s.location.pathname),
  });
}
