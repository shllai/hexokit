import { useMatches } from "@tanstack/react-router";
import type { TopBarMode } from "@/components/top-bar";
import { useTopBarNotFound } from "@/contexts/top-bar-slot-context";

/**
 * The route-derived inputs of the top bar: its `mode` plus the route params
 * the bar renders synchronously from the URL (before any page registers into
 * the slot). Param NAMES are unique across the route tree (`window` only on
 * the terminal route, `server` on the server layout, `id` on the plan route),
 * so their presence fully determines the mode — the deepest-first walk
 * `SessionContext` uses for `currentServer`. The host (`/`) carries no params
 * and resolves to `host`.
 *
 * The not-found page signals its render via context and MUST win over the
 * param walk: TanStack Router's fuzzy not-found handling RETAINS the
 * partially-matched params, which alone would derive a parametric mode over
 * the not-found body.
 *
 * One derivation shared by `RootTopBar` and every other surface that must
 * agree with the bar (the New split button in the mobile drawer).
 */
export function useTopBarMode(): {
  mode: TopBarMode;
  serverParam: string | undefined;
  planId: string | undefined;
} {
  const matches = useMatches();
  const notFound = useTopBarNotFound();
  let serverParam: string | undefined;
  let windowParam: string | undefined;
  let planParam: string | undefined;
  for (let i = matches.length - 1; i >= 0; i--) {
    const p = (matches[i]?.params ?? {}) as {
      server?: string;
      window?: string;
      id?: string;
    };
    if (serverParam === undefined && typeof p.server === "string") serverParam = p.server;
    if (windowParam === undefined && typeof p.window === "string") windowParam = p.window;
    if (planParam === undefined && typeof p.id === "string") planParam = p.id;
  }
  const effectiveNotFound = notFound || serverParam === "board";
  let mode: TopBarMode;
  if (effectiveNotFound) mode = "host";
  else if (planParam !== undefined) mode = "plan";
  else if (windowParam !== undefined) mode = "terminal";
  else if (serverParam !== undefined) mode = "server";
  else mode = "host";
  return {
    mode,
    serverParam: effectiveNotFound ? undefined : serverParam,
    planId: effectiveNotFound ? undefined : planParam,
  };
}
