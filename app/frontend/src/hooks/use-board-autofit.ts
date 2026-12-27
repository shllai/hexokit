import { useCallback, useEffect, useState } from "react";

/** Per-board autofit-preference localStorage key prefix. */
export const BOARD_AUTOFIT_LOCALSTORAGE_PREFIX = "hexokit:board-autofit:";

/**
 * Stored sentinels for explicit autofit overrides. When the key is absent
 * (`null`), `readAutofit` falls back to `false` (off). Any other malformed
 * value reads as `false`.
 */
const AUTOFIT_ON = "on";
const AUTOFIT_OFF = "off";

function storageKey(board: string): string {
  return `${BOARD_AUTOFIT_LOCALSTORAGE_PREFIX}${board}`;
}

function readAutofit(board: string): boolean {
  if (typeof window === "undefined") return false;
  try {
    const raw = window.localStorage.getItem(storageKey(board));
    if (raw === null) return false;
    if (raw === AUTOFIT_ON) return true;
    if (raw === AUTOFIT_OFF) return false;
    return false;
  } catch {
    // localStorage unavailable — fall back to board default.
    return false;
  }
}

function writeAutofit(board: string, on: boolean) {
  if (typeof window === "undefined") return;
  try {
    if (!on) {
      window.localStorage.removeItem(storageKey(board));
    } else {
      window.localStorage.setItem(storageKey(board), AUTOFIT_ON);
    }
  } catch {
    // localStorage unavailable / quota exceeded — non-fatal.
  }
}

/**
 * Per-board autofit preference with localStorage persistence. Returns the
 * current `autofit` flag and a `toggleAutofit` setter that persists the flip.
 * State reloads when `board` changes (mirrors the `useEffect`-on-`board` reload
 * in `usePaneWidths`). Default when no key is stored: off (current behavior).
 */
export function useBoardAutofit(board: string): {
  autofit: boolean;
  toggleAutofit: () => void;
} {
  const [autofit, setAutofit] = useState<boolean>(() => readAutofit(board));

  // Reload when the board changes.
  useEffect(() => {
    setAutofit(readAutofit(board));
  }, [board]);

  const toggleAutofit = useCallback(() => {
    setAutofit((prev) => {
      const next = !prev;
      writeAutofit(board, next);
      return next;
    });
  }, [board]);

  return { autofit, toggleAutofit };
}
