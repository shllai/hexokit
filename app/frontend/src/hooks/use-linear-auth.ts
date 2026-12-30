import { useCallback, useEffect, useState } from "react";
import {
  getLinearAuthStatus,
  type LinearAccountMetadata,
  type LinearAuthStatus,
} from "@/api/client";
import { usePlansGen } from "@/contexts/session-context";

type LinearAuthListener = (nextStatus?: LinearAuthStatus) => void;

const listeners = new Set<LinearAuthListener>();

/** Notify mounted Linear auth and plan hooks that connected accounts changed.
 *  When `nextStatus` is supplied, auth hooks adopt it immediately without a
 *  redundant GET /api/linear/auth/status round-trip. */
export function notifyLinearAuthChanged(nextStatus?: LinearAuthStatus): void {
  for (const listener of listeners) {
    listener(nextStatus);
  }
}

/** Subscribe to local Linear account mutations (add/disconnect/OAuth complete). */
export function subscribeLinearAuthChanged(listener: LinearAuthListener): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export type LinearAuthState = {
  status: LinearAuthStatus | null;
  accounts: LinearAccountMetadata[];
  loading: boolean;
  error: string | null;
  refresh: () => Promise<LinearAuthStatus | null>;
  setStatus: (next: LinearAuthStatus | null) => void;
};

/** Live snapshot of connected Linear accounts (`GET /api/linear/auth/status`).
 *  Refetches on `/ws/state` `event: plans` (`usePlansGen`) and local auth mutations. */
export function useLinearAuthStatus(enabled = true): LinearAuthState {
  const plansGen = usePlansGen();
  const [localGen, setLocalGen] = useState(0);
  const [status, setStatus] = useState<LinearAuthStatus | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    return subscribeLinearAuthChanged((nextStatus) => {
      if (nextStatus !== undefined) {
        setStatus(nextStatus);
        setError(null);
      } else {
        setLocalGen((g) => g + 1);
      }
    });
  }, []);

  const refresh = useCallback(async (): Promise<LinearAuthStatus | null> => {
    setLoading(true);
    try {
      const next = await getLinearAuthStatus();
      setStatus(next);
      setError(null);
      return next;
    } catch (err: unknown) {
      setError(err instanceof Error && err.message ? err.message : "Failed to load Linear auth status");
      return null;
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!enabled) return;
    let active = true;
    setLoading(true);
    getLinearAuthStatus().then(
      (next) => {
        if (!active) return;
        setStatus(next);
        setError(null);
        setLoading(false);
      },
      (err: unknown) => {
        if (!active) return;
        setError(err instanceof Error && err.message ? err.message : "Failed to load Linear auth status");
        setLoading(false);
      },
    );
    return () => {
      active = false;
    };
  }, [enabled, plansGen, localGen]);

  return {
    status,
    accounts: status?.accounts ?? [],
    loading,
    error,
    refresh,
    setStatus,
  };
}
