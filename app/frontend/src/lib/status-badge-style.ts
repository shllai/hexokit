import { useCallback, useSyncExternalStore } from "react";
import {
  notifyLocalStorageKey,
  subscribeLocalStorageKey,
} from "./local-storage-subscription";
import { STATUS_BADGE_STYLES, type StatusBadgeStyle } from "./viewer-prefs";
import { STATUS_BADGE_STYLE_KEY } from "./viewer-prefs-cache";
import { useViewerPrefs, writeViewerPref } from "./viewer-prefs-store";

export { STATUS_BADGE_STYLE_KEY, STATUS_BADGE_STYLES, type StatusBadgeStyle };

export const DEFAULT_STATUS_BADGE_STYLE: StatusBadgeStyle = "hex";

export function parseStatusBadgeStyle(raw: unknown): StatusBadgeStyle {
  if (typeof raw === "string") {
    const match = STATUS_BADGE_STYLES.find((s) => s === raw);
    if (match) return match;
  }
  return DEFAULT_STATUS_BADGE_STYLE;
}

export function readStatusBadgeStyle(): StatusBadgeStyle {
  try {
    return parseStatusBadgeStyle(localStorage.getItem(STATUS_BADGE_STYLE_KEY));
  } catch {
    return DEFAULT_STATUS_BADGE_STYLE;
  }
}

export function writeStatusBadgeStyle(style: StatusBadgeStyle): void {
  const normalized = parseStatusBadgeStyle(style);
  writeViewerPref("statusBadgeStyle", normalized, () => {
    try {
      localStorage.setItem(STATUS_BADGE_STYLE_KEY, normalized);
    } catch {
      // Storage unavailable; still notify in-page subscribers.
    }
    notifyLocalStorageKey(STATUS_BADGE_STYLE_KEY, normalized);
  });
}

function subscribe(onStoreChange: () => void): () => void {
  return subscribeLocalStorageKey(STATUS_BADGE_STYLE_KEY, onStoreChange);
}

/** Reactive viewer preference for StatusDot's execution badge style (`hex` = H1
 *  default, `matrix4` = V1 4×4 LED matrix, `matrix3` = V4 3×3 LED matrix). */
export function useStatusBadgeStyle(): [StatusBadgeStyle, (style: StatusBadgeStyle) => void] {
  const localStyle = useSyncExternalStore(
    subscribe,
    readStatusBadgeStyle,
    () => DEFAULT_STATUS_BADGE_STYLE,
  );
  const viewer = useViewerPrefs();
  const appWide = viewer.confirmed !== null && viewer.sharesAppearancePrefs;
  const style = appWide
    ? (viewer.effective.statusBadgeStyle ?? DEFAULT_STATUS_BADGE_STYLE)
    : localStyle;
  const setStyle = useCallback((next: StatusBadgeStyle) => {
    writeStatusBadgeStyle(next);
  }, []);
  return [style, setStyle];
}
