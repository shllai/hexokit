import {
  useCallback,
  useEffect,
  useImperativeHandle,
  useRef,
  useState,
  type Ref,
} from "react";
import { gridRowToText } from "@/lib/hexomux/codec";
import type { GridRow } from "@/lib/hexomux/types";

export const ACCESSIBLE_SYNC_INTERVAL_MS = 250;

export interface AccessibleTextLayerSnapshot {
  rows: readonly GridRow[];
  maxVisibleRows: number;
}

export interface AccessibleTextLayerHandle {
  scheduleSync: (immediate?: boolean) => void;
  flush: () => void;
}

export interface AccessibleTextLayerProps {
  rows?: readonly GridRow[];
  maxVisibleRows?: number;
  getSnapshot?: () => AccessibleTextLayerSnapshot | null;
  ref?: Ref<AccessibleTextLayerHandle>;
  statusMessage: string;
  label?: string;
}

function linesEqual(a: readonly string[], b: readonly string[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

/**
 * Bounded, debounced semantic DOM text mirror (<= maxVisibleRows nodes)
 * paired with a polite live region for screen readers and accessibility tools.
 * Supports pull-based imperative sync so live terminal frames never force
 * parent React reconciliation.
 */
export function AccessibleTextLayer({
  rows,
  maxVisibleRows = 24,
  getSnapshot,
  ref,
  statusMessage,
  label = "Terminal output",
}: AccessibleTextLayerProps) {
  const [lines, setLines] = useState<string[]>([]);
  const prevLinesRef = useRef<string[]>([]);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const hasSyncedDeclarativeRef = useRef(false);
  const sourceRef = useRef({ rows, maxVisibleRows, getSnapshot });
  sourceRef.current = { rows, maxVisibleRows, getSnapshot };

  const syncNow = useCallback(() => {
    const src = sourceRef.current;
    const snap = src.getSnapshot
      ? src.getSnapshot()
      : src.rows
        ? { rows: src.rows, maxVisibleRows: src.maxVisibleRows }
        : null;
    if (!snap) return;

    const limit = Math.max(0, Math.min(snap.rows.length, snap.maxVisibleRows));
    const next: string[] = new Array<string>(limit);
    for (let i = 0; i < limit; i++) {
      next[i] = gridRowToText(snap.rows[i]);
    }
    if (linesEqual(prevLinesRef.current, next)) {
      return;
    }
    prevLinesRef.current = next;
    setLines(next);
  }, []);

  const flush = useCallback(() => {
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    syncNow();
  }, [syncNow]);

  const scheduleSync = useCallback(
    (immediate = false) => {
      if (immediate) {
        flush();
        return;
      }
      if (timerRef.current !== null) {
        clearTimeout(timerRef.current);
      }
      timerRef.current = setTimeout(() => {
        timerRef.current = null;
        syncNow();
      }, ACCESSIBLE_SYNC_INTERVAL_MS);
    },
    [flush, syncNow],
  );

  useImperativeHandle(
    ref,
    () => ({
      scheduleSync,
      flush,
    }),
    [scheduleSync, flush],
  );

  // Declarative prop compatibility: flush first render promptly, debounce subsequent changes.
  useEffect(() => {
    if (getSnapshot || rows === undefined) return;
    if (!hasSyncedDeclarativeRef.current) {
      hasSyncedDeclarativeRef.current = true;
      flush();
      return;
    }
    scheduleSync(false);
  }, [rows, maxVisibleRows, getSnapshot, flush, scheduleSync]);

  // Clear pending trailing timer on unmount.
  useEffect(() => {
    return () => {
      if (timerRef.current !== null) {
        clearTimeout(timerRef.current);
        timerRef.current = null;
      }
    };
  }, []);

  return (
    <div className="sr-only pointer-events-none select-none" aria-hidden={false}>
      <div
        role="log"
        aria-label={label}
        data-testid="grid-accessible-layer"
      >
        {lines.map((text, idx) => (
          <div key={idx} data-row={idx}>
            {text}
          </div>
        ))}
      </div>
      <div
        role="status"
        aria-live="polite"
        data-testid="grid-accessible-status"
      >
        {statusMessage}
      </div>
    </div>
  );
}
