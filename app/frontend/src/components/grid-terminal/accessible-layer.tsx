import { useEffect, useState } from "react";
import { gridRowToText } from "@/lib/hexomux/codec";
import type { GridRow } from "@/lib/hexomux/types";

export interface AccessibleTextLayerProps {
  rows: readonly GridRow[];
  maxVisibleRows: number;
  statusMessage: string;
  label?: string;
}

/**
 * Bounded, rAF-throttled semantic DOM text mirror (<= maxVisibleRows nodes)
 * paired with a polite live region for screen readers and accessibility tools.
 */
export function AccessibleTextLayer({
  rows,
  maxVisibleRows,
  statusMessage,
  label = "Terminal output",
}: AccessibleTextLayerProps) {
  const [lines, setLines] = useState<string[]>([]);

  useEffect(() => {
    const compute = () => {
      const limit = Math.max(0, Math.min(rows.length, maxVisibleRows));
      const next: string[] = new Array<string>(limit);
      for (let i = 0; i < limit; i++) {
        next[i] = gridRowToText(rows[i]);
      }
      setLines(next);
    };

    if (typeof requestAnimationFrame !== "function") {
      compute();
      return;
    }
    const id = requestAnimationFrame(compute);
    return () => cancelAnimationFrame(id);
  }, [rows, maxVisibleRows]);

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
