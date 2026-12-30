import { useCallback, useEffect, useRef, useState } from "react";
import {
  getPlan,
  listPlans,
  refreshPlan,
  type PlanDetail,
  type PlanList,
  type PlanRow,
} from "@/api/client";
import { usePlansGen } from "@/contexts/session-context";
import { subscribeLinearAuthChanged } from "@/hooks/use-linear-auth";

export const NO_LINEAR_KEY_REASON = "No Linear API key is configured";

export type PlanListState = {
  list: PlanList | null;
  plans: PlanRow[];
  configured: boolean;
  loading: boolean;
  error: string | null;
};

export type PlanDetailState = {
  detail: PlanDetail | null;
  loading: boolean;
  error: string | null;
  refresh: () => Promise<PlanDetail | null>;
  setDetail: (next: PlanDetail | null) => void;
};

export type WorkspacePlan = {
  /** The plan bound to the workspace; `null` when none is, or not yet known. */
  row: PlanRow | null;
  /** Why the plan's counts cannot be trusted; `null` when they can. */
  unknownReason: string | null;
  /** The bound plan's cards and issues, read only while `open`. */
  detail: PlanDetail | null;
  detailError: string | null;
};

type Loaded = { list: PlanList | null; loading: boolean; error: string | null };
type LoadedDetail = { slug: string; detail: PlanDetail | null; loading: boolean; error: string | null };

function message(error: unknown): string {
  return error instanceof Error ? error.message : String(error);
}

export function unknownReason(list: PlanList, row: PlanRow, loadError: string | null): string | null {
  if (loadError) return loadError;
  if (!list.configured) return NO_LINEAR_KEY_REASON;
  if (row.error) return row.error;
  return row.counts ? null : "The plan could not be read";
}

/** Plans across all live workspaces (plus unbound Linear projects when
 *  `includeUnbound` is true). Refetches on `/ws/state` `event: plans` and
 *  reconnect (`usePlansGen()`), never on a timer. */
export function usePlanList(
  enabled = true,
  opts?: { includeUnbound?: boolean },
): PlanListState {
  const gen = usePlansGen();
  const [authGen, setAuthGen] = useState(0);
  const includeUnbound = Boolean(opts?.includeUnbound);
  const [loaded, setLoaded] = useState<Loaded>({ list: null, loading: false, error: null });

  useEffect(() => subscribeLinearAuthChanged(() => setAuthGen((g) => g + 1)), []);

  useEffect(() => {
    if (!enabled) return;
    let current = true;
    setLoaded((prev) => ({ ...prev, loading: true }));
    listPlans(includeUnbound ? { includeUnbound: true } : undefined).then(
      (list) => current && setLoaded({ list, loading: false, error: null }),
      // The last list stays, so bound workspaces keep their pills/tiles.
      (error: unknown) =>
        current &&
        setLoaded((prev) => ({ list: prev.list, loading: false, error: message(error) })),
    );
    return () => {
      current = false;
    };
  }, [enabled, includeUnbound, gen, authGen]);

  return {
    list: loaded.list,
    plans: loaded.list?.plans ?? [],
    configured: loaded.list?.configured ?? true,
    loading: loaded.loading,
    error: loaded.error,
  };
}

/** Live detail of one Linear plan (`GET /api/plans/{id}`). Refetches on
 *  `usePlansGen()`, ignores stale responses, and exposes `refresh()` + `setDetail()`. */
export function usePlanDetail(
  slug: string | null,
  opts?: { enabled?: boolean },
): PlanDetailState {
  const enabled = (opts?.enabled ?? true) && slug !== null;
  const gen = usePlansGen();
  const [authGen, setAuthGen] = useState(0);
  const [loaded, setLoaded] = useState<LoadedDetail | null>(null);
  const reqSeqRef = useRef(0);
  const activeSlugRef = useRef<string | null>(slug);
  activeSlugRef.current = slug;

  useEffect(() => subscribeLinearAuthChanged(() => setAuthGen((g) => g + 1)), []);

  useEffect(() => {
    if (!enabled || slug === null) {
      setLoaded(null);
      return;
    }
    const seq = ++reqSeqRef.current;
    let current = true;
    setLoaded((prev) => ({
      slug,
      detail: prev?.slug === slug ? prev.detail : null,
      loading: true,
      error: prev?.slug === slug ? prev.error : null,
    }));
    getPlan(slug).then(
      (detail) => {
        if (!current || seq !== reqSeqRef.current) return;
        setLoaded({ slug, detail, loading: false, error: null });
      },
      (error: unknown) => {
        if (!current || seq !== reqSeqRef.current) return;
        setLoaded((prev) => ({
          slug,
          detail: prev?.slug === slug ? prev.detail : null,
          loading: false,
          error: message(error),
        }));
      },
    );
    return () => {
      current = false;
    };
  }, [enabled, slug, gen, authGen]);

  const refresh = useCallback(async (): Promise<PlanDetail | null> => {
    if (!slug) return null;
    const seq = ++reqSeqRef.current;
    setLoaded((prev) => ({
      slug,
      detail: prev?.slug === slug ? prev.detail : null,
      loading: true,
      error: null,
    }));
    try {
      const detail = await refreshPlan(slug);
      if (seq === reqSeqRef.current && activeSlugRef.current === slug) {
        setLoaded({ slug, detail, loading: false, error: null });
      }
      return detail;
    } catch (error: unknown) {
      if (seq === reqSeqRef.current && activeSlugRef.current === slug) {
        setLoaded((prev) => ({
          slug,
          detail: prev?.slug === slug ? prev.detail : null,
          loading: false,
          error: message(error),
        }));
      }
      return null;
    }
  }, [slug]);

  const setDetail = useCallback(
    (next: PlanDetail | null) => {
      if (!slug) return;
      ++reqSeqRef.current;
      setLoaded({ slug, detail: next, loading: false, error: null });
    },
    [slug],
  );

  const shown = loaded?.slug === slug ? loaded : null;
  return {
    detail: shown?.detail ?? null,
    loading: shown?.loading ?? false,
    error: shown?.error ?? null,
    refresh,
    setDetail,
  };
}

/** The plan of the workspace `server`. It reads again on a `plans` event and on
 *  reconnect, never on a timer, and ignores a response a newer read replaced. */
export function usePlan(server: string | null, open: boolean): WorkspacePlan {
  const { list, error: listError } = usePlanList(server !== null);
  const row =
    server === null ? null : (list?.plans.find((p) => p.workspaces.includes(server)) ?? null);
  const slug = row?.slug_id ?? null;
  const { detail, error: detailError } = usePlanDetail(slug, { enabled: open });

  return {
    row,
    unknownReason: row && list ? unknownReason(list, row, listError) : null,
    detail,
    detailError,
  };
}
