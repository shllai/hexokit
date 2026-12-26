import { useCallback, useEffect, useState } from "react";
import { getPlan, listPlans, type PlanDetail, type PlanList, type PlanRow } from "@/api/client";
import { usePlansGen } from "@/contexts/session-context";

export const NO_LINEAR_KEY_REASON = "No Linear API key is configured";

export type WorkspacePlan = {
  /** The plan bound to the workspace; `null` when none is, or not yet known. */
  row: PlanRow | null;
  /** Why the plan's counts cannot be trusted; `null` when they can. */
  unknownReason: string | null;
  /** The bound plan's cards and issues, read only while `open`. */
  detail: PlanDetail | null;
  detailError: string | null;
  refetch: () => void;
};

type Loaded = { list: PlanList | null; error: string | null };
type LoadedDetail = { slug: string; detail: PlanDetail | null; error: string | null };

function message(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

function unknownReason(list: PlanList, row: PlanRow, loadError: string | null): string | null {
  if (loadError) return loadError;
  if (!list.configured) return NO_LINEAR_KEY_REASON;
  if (row.error) return row.error;
  return row.counts ? null : "The plan could not be read";
}

/** The plan of the workspace `server`. It reads again on a `plans` event and on
 *  reconnect, never on a timer, and ignores a response a newer read replaced. */
export function usePlan(server: string | null, open: boolean): WorkspacePlan {
  const gen = usePlansGen();
  const [tick, setTick] = useState(0);
  const [loaded, setLoaded] = useState<Loaded>({ list: null, error: null });
  const [loadedDetail, setLoadedDetail] = useState<LoadedDetail | null>(null);
  const enabled = server !== null;

  useEffect(() => {
    if (!enabled) return;
    let current = true;
    listPlans().then(
      (list) => current && setLoaded({ list, error: null }),
      // The last list stays, so a bound workspace keeps its pill.
      (error: unknown) => current && setLoaded((prev) => ({ list: prev.list, error: message(error) })),
    );
    return () => {
      current = false;
    };
  }, [enabled, gen, tick]);

  const row =
    server === null ? null : (loaded.list?.plans.find((p) => p.workspaces.includes(server)) ?? null);
  const slug = row?.slug_id ?? null;

  useEffect(() => {
    if (!open || slug === null) {
      setLoadedDetail(null);
      return;
    }
    let current = true;
    getPlan(slug).then(
      (detail) => current && setLoadedDetail({ slug, detail, error: null }),
      (error: unknown) =>
        current &&
        setLoadedDetail((prev) => ({
          slug,
          detail: prev?.slug === slug ? prev.detail : null,
          error: message(error),
        })),
    );
    return () => {
      current = false;
    };
  }, [open, slug, gen, tick]);

  const refetch = useCallback(() => setTick((t) => t + 1), []);
  const shown = loadedDetail?.slug === slug ? loadedDetail : null;

  return {
    row,
    unknownReason: row && loaded.list ? unknownReason(loaded.list, row, loaded.error) : null,
    detail: shown?.detail ?? null,
    detailError: shown?.error ?? null,
    refetch,
  };
}
