import { createContext, useContext, useState, useCallback, useEffect, useMemo, useRef } from "react";
import {
  getThemeById,
  DEFAULT_DARK_THEME,
  DEFAULT_LIGHT_THEME,
  COLOR_CSS_MAP,
  deriveUIColors,
} from "@/themes";
import type { Theme, UIColors } from "@/themes";
import { applyThemeColorMeta } from "@/instance-accent";
import { notifyLocalStorageKey, subscribeLocalStorageKey } from "@/lib/local-storage-subscription";
import {
  THEME_DARK_STORAGE_KEY,
  THEME_LIGHT_STORAGE_KEY,
  THEME_STORAGE_KEY,
} from "@/lib/viewer-prefs-cache";
import { useViewerPrefs, writeViewerPref } from "@/lib/viewer-prefs-store";

export type ResolvedTheme = "light" | "dark";

type ThemeState = {
  preference: string;
  themeDark: string;
  themeLight: string;
  resolved: ResolvedTheme;
  theme: Theme;
};

type ThemeActions = {
  setTheme: (preference: string) => void;
  previewTheme: (theme: Theme) => void;
  cancelPreview: () => void;
};

const ThemeStateContext = createContext<ThemeState | null>(null);
const ThemeActionsContext = createContext<ThemeActions | null>(null);

function validatePreference(raw: string | null | undefined): string {
  if (raw === "system") return "system";
  if (raw && getThemeById(raw)) return raw;
  return "system";
}

function validateThemeDark(raw: string | null | undefined): string {
  if (raw && getThemeById(raw)) return raw;
  return "default-dark";
}

function validateThemeLight(raw: string | null | undefined): string {
  if (raw && getThemeById(raw)) return raw;
  return "default-light";
}

function resolveThemeObject(
  preference: string,
  themeDark: string,
  themeLight: string,
  prefersDark: boolean,
): Theme {
  if (preference === "system") {
    if (prefersDark) {
      return getThemeById(themeDark) ?? DEFAULT_DARK_THEME;
    }
    return getThemeById(themeLight) ?? DEFAULT_LIGHT_THEME;
  }
  return getThemeById(preference) ?? DEFAULT_DARK_THEME;
}

function readPreference(): { preference: string; themeDark: string; themeLight: string } {
  let preference = "system";
  let themeDark = "default-dark";
  let themeLight = "default-light";
  try {
    preference = validatePreference(localStorage.getItem(THEME_STORAGE_KEY));
    themeDark = validateThemeDark(localStorage.getItem(THEME_DARK_STORAGE_KEY));
    themeLight = validateThemeLight(localStorage.getItem(THEME_LIGHT_STORAGE_KEY));
  } catch {
    // localStorage unavailable
  }
  return { preference, themeDark, themeLight };
}

function writeLocalThemeKey(key: string, value: string): void {
  try {
    localStorage.setItem(key, value);
  } catch {
    // localStorage unavailable
  }
  notifyLocalStorageKey(key, value);
}

function readOsPrefersDark(): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return true;
  return window.matchMedia("(prefers-color-scheme: dark)").matches;
}

function applyThemeToDOM(theme: Theme): void {
  const root = document.documentElement;

  // Derive the 11 UI colors from the full palette
  const uiColors: UIColors = deriveUIColors(theme.palette, theme.category);

  // Set all 11 CSS custom properties
  const colorKeys = Object.keys(COLOR_CSS_MAP) as (keyof UIColors)[];
  for (const key of colorKeys) {
    root.style.setProperty(COLOR_CSS_MAP[key], uiColors[key]);
  }

  // Set data-theme to category
  root.dataset.theme = theme.category;

  // Set color-scheme
  root.style.setProperty("color-scheme", theme.category);

  // Update meta theme-color through the shared single writer — the instance
  // accent (when resolved) wins over the bare chrome, and funneling both
  // writers through one module removes the child-vs-parent effect-ordering
  // race that would otherwise let a theme switch clobber the accent tint.
  // The chrome hex is the titlebar's truthful neighbor: the top bar paints it.
  applyThemeColorMeta(uiColors.bgChrome);
}

export function ThemeProvider({ children }: { children: React.ReactNode }) {
  const viewer = useViewerPrefs();
  const [localPrefs, setLocalPrefs] = useState(readPreference);
  const [osPrefersDark, setOsPrefersDark] = useState(readOsPrefersDark);
  const [preview, setPreview] = useState<Theme | null>(null);

  useEffect(() => {
    const sync = () => setLocalPrefs(readPreference());
    const unsubTheme = subscribeLocalStorageKey(THEME_STORAGE_KEY, sync);
    const unsubDark = subscribeLocalStorageKey(THEME_DARK_STORAGE_KEY, sync);
    const unsubLight = subscribeLocalStorageKey(THEME_LIGHT_STORAGE_KEY, sync);
    sync();
    return () => {
      unsubTheme();
      unsubDark();
      unsubLight();
    };
  }, []);

  const appWide = viewer.confirmed !== null && viewer.sharesAppearancePrefs;
  const preference = appWide
    ? validatePreference(viewer.effective.theme ?? "system")
    : localPrefs.preference;
  const themeDark = appWide
    ? validateThemeDark(viewer.effective.themeDark ?? "default-dark")
    : localPrefs.themeDark;
  const themeLight = appWide
    ? validateThemeLight(viewer.effective.themeLight ?? "default-light")
    : localPrefs.themeLight;

  // Listen to OS preference changes when in "system" mode
  useEffect(() => {
    if (preference !== "system") return;
    if (typeof window === "undefined" || typeof window.matchMedia !== "function") return;

    const mql = window.matchMedia("(prefers-color-scheme: dark)");
    setOsPrefersDark(mql.matches);
    const handler = (e: MediaQueryListEvent) => {
      setOsPrefersDark(e.matches);
    };

    mql.addEventListener("change", handler);
    return () => mql.removeEventListener("change", handler);
  }, [preference]);

  const persistedTheme = useMemo(
    () => resolveThemeObject(preference, themeDark, themeLight, osPrefersDark),
    [preference, themeDark, themeLight, osPrefersDark],
  );
  const activeTheme = preview ?? persistedTheme;

  // Apply theme to DOM whenever activeTheme changes
  useEffect(() => {
    applyThemeToDOM(activeTheme);
  }, [activeTheme]);

  const setTheme = useCallback((next: string) => {
    setPreview(null);
    if (next === "system") {
      writeViewerPref("theme", "system", () => writeLocalThemeKey(THEME_STORAGE_KEY, "system"));
      return;
    }

    const theme = getThemeById(next);
    if (!theme) {
      // Unknown theme ID, fall back to system
      writeViewerPref("theme", "system", () => writeLocalThemeKey(THEME_STORAGE_KEY, "system"));
      return;
    }

    writeViewerPref("theme", next, () => writeLocalThemeKey(THEME_STORAGE_KEY, next));
    if (theme.category === "dark") {
      writeViewerPref("themeDark", next, () => writeLocalThemeKey(THEME_DARK_STORAGE_KEY, next));
    } else {
      writeViewerPref("themeLight", next, () => writeLocalThemeKey(THEME_LIGHT_STORAGE_KEY, next));
    }
  }, []);

  const previewTheme = useCallback((theme: Theme) => {
    setPreview(theme);
  }, []);

  const cancelPreview = useCallback(() => {
    setPreview(null);
  }, []);

  const resolved: ResolvedTheme = activeTheme.category;

  const stateValue = useMemo<ThemeState>(
    () => ({ preference, themeDark, themeLight, resolved, theme: activeTheme }),
    [preference, themeDark, themeLight, resolved, activeTheme],
  );

  // Stabilize actions via ref — but update the ref when callbacks change
  const actionsRef = useRef<ThemeActions>({ setTheme, previewTheme, cancelPreview });
  actionsRef.current = { setTheme, previewTheme, cancelPreview };

  // Stable wrapper that delegates to latest ref
  const stableActions = useMemo<ThemeActions>(() => ({
    setTheme: (p: string) => actionsRef.current.setTheme(p),
    previewTheme: (t: Theme) => actionsRef.current.previewTheme(t),
    cancelPreview: () => actionsRef.current.cancelPreview(),
  }), []);

  return (
    <ThemeStateContext.Provider value={stateValue}>
      <ThemeActionsContext.Provider value={stableActions}>
        {children}
      </ThemeActionsContext.Provider>
    </ThemeStateContext.Provider>
  );
}

export function useTheme(): ThemeState {
  const state = useContext(ThemeStateContext);
  if (!state) throw new Error("useTheme must be used within ThemeProvider");
  return state;
}

export function useThemeActions(): ThemeActions {
  const actions = useContext(ThemeActionsContext);
  if (!actions) throw new Error("useThemeActions must be used within ThemeProvider");
  return actions;
}
